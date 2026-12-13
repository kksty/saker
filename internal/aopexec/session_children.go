package aopexec

// Subagent sessions a stopped run leaves behind.
//
// The harness ends a subagent session only when its parent session closes, not
// when the parent's turn is canceled, and an intent run keeps its session for a
// later continuation. A parked, canceled or timed-out run therefore has to end
// the subagents it leaves running itself (executor.StopEndsChildren says which
// stops do). Two sources name them, and neither can stand in for the other:
//
//   - the run's own observation (children.go): every subagent a tool call of
//     this turn spawned;
//   - the session's timeline on the host: the subagents still running that an
//     earlier turn of the same session spawned. A continuation subscribes after
//     its cursor and never sees their start, so only the timeline knows them.
//
// The timeline is read the way WatchEvents replays it: the hub archives a
// child's events on its parent's timeline, so the parent's ListEvents carries
// the child's SessionStarted (naming the parent and the spawning tool call),
// its turn terminals and its SessionEnded.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"google.golang.org/protobuf/encoding/protojson"

	"github.com/kksty/saker/internal/aop"
	pb "github.com/kksty/saker/internal/aop/pb"
)

const (
	// sessionTimelinePageSize and sessionTimelineMaxPages bound one read of a
	// session's timeline.
	sessionTimelinePageSize = 500
	sessionTimelineMaxPages = 40
)

// OpenChildren returns the subagent sessions of parentSession that still have a
// turn in flight, read off the session's timeline on the host.
func OpenChildren(ctx context.Context, client *aop.Client, parentSession string) ([]string, error) {
	raw, err := pageSessionTimeline(ctx, client, parentSession)
	if err != nil {
		// A list cut at the page bound could hide the very session this is
		// looking for, so a read the host did not confirm as complete is
		// reported with its reason instead of returned as the whole timeline.
		return nil, err
	}
	events := make([]*pb.Event, 0, len(raw))
	for _, line := range raw {
		ev := new(pb.Event)
		if err := (protojson.UnmarshalOptions{DiscardUnknown: true}).Unmarshal(line, ev); err != nil {
			return nil, fmt.Errorf("会话 %s 的时间线事件无法解码：%w", parentSession, err)
		}
		events = append(events, ev)
	}
	return openChildSessions(events, parentSession), nil
}

// childCloseWait bounds how long a stop waits for the subagent sessions it asked
// the host to close. The close is a request: the harness ends a subagent session
// only when its parent session closes, so a background subagent can accept the
// request and keep working. The wait is deliberately short (the run is ending)
// and its expiry is reported, never assumed to mean the subagent stopped.
const childCloseWait = 2 * time.Second

// endChildSessions closes the subagent sessions a stopped run leaves running on
// the host: first the ones this turn spawned, from the run's own observation,
// then, on a continued session, the ones an earlier turn spawned that the
// timeline still shows running. Their terminals are journaled like any other
// child event, so the run ends with its subagents observed as ended rather than
// as still working. The returned error names what could not be done — including
// a session the host accepted a close for but never ended: on 2026-12-12 run
// r_ubdgfto was parked while a background analysis kept working for 541s after
// settlement, and the journal said nothing because the close wait expired
// silently.
func endChildSessions(ctx context.Context, client *aop.Client, conn *aop.Conn, ours func(*pb.Event) bool, parent string, earlierTurns bool, children map[string]*childSession, reason string, emit func(*pb.Event)) error {
	ids := runningChildren(children)
	var errs []error
	if earlierTurns {
		inherited, err := OpenChildren(ctx, client, parent)
		if err != nil {
			errs = append(errs, fmt.Errorf("没能读会话时间线核对更早回合留下的子会话：%w", err))
		}
		for _, id := range inherited {
			if children[id] == nil {
				ids = append(ids, id)
			}
		}
	}
	sort.Strings(ids)
	// waiting is the subset this run observed, as each close is accepted. The
	// session end is the terminal that says a subagent is gone — a turn end only
	// says it stopped working and could still be sent a message — so the drain
	// below waits for that one.
	waiting := map[string]bool{}
	for _, id := range ids {
		if err := conn.CloseSession(ctx, id, reason); err != nil {
			errs = append(errs, fmt.Errorf("子会话 %s：%w", id, err))
			continue
		}
		if children[id] != nil {
			waiting[id] = true
		}
	}
	if len(waiting) > 0 {
		// The wait's expiry is a finding, not a no-op: record the last child
		// event the stream delivered while waiting, so the run can name how long
		// it waited and what the subagent was still doing.
		lastEvent := map[string]time.Time{}
		tracked := func(ev *pb.Event) {
			if id := ev.GetSessionId(); id != "" && waiting[id] {
				lastEvent[id] = time.Now()
			}
			emit(ev)
		}
		drain(conn, ours, func(*pb.Event) bool {
			for id := range waiting {
				if !children[id].Closed {
					return false
				}
			}
			return true
		}, childCloseWait, tracked)
		var unclosed []string
		for id := range waiting {
			if !children[id].Closed {
				detail := id + "（等待期内没有子会话事件）"
				if at, ok := lastEvent[id]; ok {
					detail = fmt.Sprintf("%s（等待期内最后一条子会话事件 %s）", id, at.Format("15:04:05"))
				}
				unclosed = append(unclosed, detail)
			}
		}
		if len(unclosed) > 0 {
			sort.Strings(unclosed)
			errs = append(errs, fmt.Errorf(
				"停止请求已发给子会话但 %s 内没有收到会话结束：%s；这些子会话在 run 结算后仍在工作，其报告已没有读取方",
				childCloseWait, strings.Join(unclosed, "、")))
		}
	}
	return errors.Join(errs...)
}

// openChildSessions folds a session timeline into the ids of its subagent
// sessions with a turn in flight. A subagent start names its parent and the
// tool call that spawned it; the runtime sessions the harness files under a
// root session carry no tool call and are not subagents.
func openChildSessions(events []*pb.Event, parent string) []string {
	open := map[string]bool{}
	running := map[string]bool{}
	// The hub archives every descendant's events on the root timeline. A
	// grandchild's SessionStarted names its native parent, not the root, so
	// matching only ParentSessionId == parent would never see nested subagents
	// and a park would leave them running. Walk the archived chain instead.
	known := map[string]bool{parent: true}
	for _, ev := range events {
		id := ev.GetSessionId()
		if started := ev.GetSessionStarted(); started != nil {
			if known[started.GetParentSessionId()] && id != "" && id != parent && started.GetParentToolCallId() != "" {
				known[id] = true
				open[id] = true
			}
			continue
		}
		if !open[id] {
			continue
		}
		switch ev.GetPayload().(type) {
		case *pb.Event_TurnStarted:
			running[id] = true
		case *pb.Event_TurnEnded:
			delete(running, id)
		case *pb.Event_SessionEnded:
			delete(open, id)
			delete(running, id)
		}
	}
	ids := make([]string, 0, len(running))
	for id := range running {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}

// timelineIncomplete is a timeline read the host did not confirm as the whole
// timeline. It is an error rather than a short list: the callers rebuild a
// session's transcript or list the subagents still working, and a run cut at
// the page bound is not evidence that nothing follows. reason names what
// stopped the read, so the run can report the gap instead of guessing.
type timelineIncomplete struct {
	sessionID string
	reason    string
}

func (e *timelineIncomplete) Error() string {
	return fmt.Sprintf("会话 %s 的时间线未能确认已读完：%s", e.sessionID, e.reason)
}

// pageSessionTimeline reads a session's whole timeline. A read that reaches the
// page bound without the host saying this was the last page returns
// timelineIncomplete with nil events: the page bound is not an event count, so
// neither the pages nor their total may be presented as the timeline.
func pageSessionTimeline(ctx context.Context, client *aop.Client, sessionID string) ([]json.RawMessage, error) {
	var events []json.RawMessage
	cursor := ""
	for page := 0; page < sessionTimelineMaxPages; page++ {
		readCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
		result, readErr := client.Events(readCtx, sessionID, cursor, sessionTimelinePageSize)
		cancel()
		if readErr != nil {
			return nil, readErr
		}
		for _, event := range result.Events {
			if len(event.Event) > 0 {
				events = append(events, event.Event)
			}
		}
		if result.NextCursor == "" {
			return events, nil
		}
		// The client already refuses a cursor that did not advance; this keeps
		// the same distinction here for a caller that hands in its own client.
		if result.NextCursor == cursor {
			return nil, &timelineIncomplete{sessionID, fmt.Sprintf("第 %d 页后游标未推进（%q），无法确认已到末尾", page+1, cursor)}
		}
		cursor = result.NextCursor
	}
	return nil, &timelineIncomplete{sessionID, fmt.Sprintf(
		"已读到 %d 页（每页最多 %d 条）仍未确认末页，不能把已读部分当作全部",
		sessionTimelineMaxPages, sessionTimelinePageSize)}
}
