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
	raw, complete, err := pageSessionTimeline(ctx, client, parentSession)
	if err != nil {
		return nil, err
	}
	if !complete {
		// A list cut at the page bound could hide the very session this is
		// looking for, so it is not returned as if it were the whole timeline.
		return nil, fmt.Errorf("会话 %s 的时间线超过 %d 个事件，没能读完", parentSession, sessionTimelinePageSize*sessionTimelineMaxPages)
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

// endChildSessions closes the subagent sessions a stopped run leaves running on
// the host: first the ones this turn spawned, from the run's own observation,
// then, on a continued session, the ones an earlier turn spawned that the
// timeline still shows running. Their terminals are journaled like any other
// child event, so the run ends with its subagents observed as ended rather than
// as still working. The returned error names what could not be done.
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
		drain(conn, ours, func(*pb.Event) bool {
			for id := range waiting {
				if !children[id].Closed {
					return false
				}
			}
			return true
		}, 2*time.Second, emit)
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
	for _, ev := range events {
		id := ev.GetSessionId()
		if started := ev.GetSessionStarted(); started != nil {
			if started.GetParentSessionId() == parent && id != "" && id != parent && started.GetParentToolCallId() != "" {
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

// pageSessionTimeline reads a session's whole timeline. complete is false when
// the page bound was reached before the end of the timeline.
func pageSessionTimeline(ctx context.Context, client *aop.Client, sessionID string) (events []json.RawMessage, complete bool, err error) {
	cursor := ""
	for page := 0; page < sessionTimelineMaxPages; page++ {
		readCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
		result, readErr := client.Events(readCtx, sessionID, cursor, sessionTimelinePageSize)
		cancel()
		if readErr != nil {
			return nil, false, readErr
		}
		for _, event := range result.Events {
			if len(event.Event) > 0 {
				events = append(events, event.Event)
			}
		}
		if result.NextCursor == "" || result.NextCursor == cursor || len(result.Events) == 0 {
			return events, true, nil
		}
		cursor = result.NextCursor
	}
	return events, false, nil
}
