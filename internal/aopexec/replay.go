package aopexec

import (
	"strings"

	pb "github.com/kksty/saker/internal/aop/pb"
	"github.com/kksty/saker/internal/executor"
)

func Replay(events []*pb.Event, turnID string) (executor.Result, bool, string) {
	var res executor.Result
	finalized, lastID := ReplayInto(&res, events, turnID)
	return res, finalized, lastID
}

func ReplayInto(res *executor.Result, events []*pb.Event, turnID string) (finalized bool, lastID string) {
	if res == nil {
		return false, ""
	}
	turnID = strings.TrimSpace(turnID)
	if turnID == "" {
		turnID = latestClosedTurn(events)
		if turnID == "" {
			return false, ""
		}
	}
	for _, ev := range events {
		if ev.GetTurnId() != turnID {
			continue
		}
		if id := ev.GetId(); id != "" {
			lastID = id
		}
		res.Events++
		absorb(res, event(ev))
		if ev.GetTurnEnded() != nil {
			finalized = true
		}
	}
	return finalized, lastID
}

func latestClosedTurn(events []*pb.Event) string {
	open, closed := "", ""
	for _, ev := range events {
		id := ev.GetTurnId()
		if id == "" {
			continue
		}
		switch ev.GetPayload().(type) {
		case *pb.Event_TurnStarted:
			open = id
		case *pb.Event_TurnEnded:
			if open == id {
				open = ""
			}
			closed = id
		}
	}
	if open != "" {
		return ""
	}
	return closed
}
