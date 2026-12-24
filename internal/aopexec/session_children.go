package aopexec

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
	sessionTimelinePageSize = 500
	sessionTimelineMaxPages = 40
)

func OpenChildren(ctx context.Context, client *aop.Client, parentSession string) ([]string, error) {
	raw, err := pageSessionTimeline(ctx, client, parentSession)
	if err != nil {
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

const childCloseWait = 2 * time.Second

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

func openChildSessions(events []*pb.Event, parent string) []string {
	open := map[string]bool{}
	running := map[string]bool{}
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

type timelineIncomplete struct {
	sessionID string
	reason    string
}

func (e *timelineIncomplete) Error() string {
	return fmt.Sprintf("会话 %s 的时间线未能确认已读完：%s", e.sessionID, e.reason)
}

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
		if result.NextCursor == cursor {
			return nil, &timelineIncomplete{sessionID, fmt.Sprintf("第 %d 页后游标未推进（%q），无法确认已到末尾", page+1, cursor)}
		}
		cursor = result.NextCursor
	}
	return nil, &timelineIncomplete{sessionID, fmt.Sprintf(
		"已读到 %d 页（每页最多 %d 条）仍未确认末页，不能把已读部分当作全部",
		sessionTimelineMaxPages, sessionTimelinePageSize)}
}
