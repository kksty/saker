package api

import (
	"context"
	"testing"

	"github.com/kksty/saker/internal/executor"
	"github.com/kksty/saker/internal/model"
)

type commanderChildExec struct{ *commanderExec }

func (e *commanderChildExec) Run(ctx context.Context, req executor.Request, emit func(executor.Event)) (executor.Result, error) {
	res, err := e.commanderExec.Run(ctx, req, emit)
	if err != nil {
		return res, err
	}
	child := executor.ChildSession{
		SessionID:        "child-1",
		ParentToolCallID: "call-1",
		RunMode:          "background",
		ContextMode:      "fresh",
		Usage:            executor.ChildUsage{Tokens: 5, UsageKnown: true},
		Turns:            []executor.ChildTurn{{ID: "turn-1", Usage: executor.ChildUsage{Tokens: 5, UsageKnown: true}}},
	}
	res.ObservationCursor = "cursor-0"
	res.ParentToolCalls = []string{"call-1"}
	res.Children = []executor.ChildSession{child}
	res.ChildUsage = child.Usage
	return res, nil
}

func TestCommanderRoundProjectsObservedChildrenForLateBackfill(t *testing.T) {
	s, _, st := newCommanderServer(t)
	s.Exec = &commanderChildExec{commanderExec: &commanderExec{}}
	if _, _, err := s.StartCommander(context.Background(), withBoardAnchor("## 本轮\nboard"), false); err != nil {
		t.Fatal(err)
	}
	var commander model.Run
	found := false
	for _, run := range st.Runs() {
		if run.Purpose == "commander" {
			commander, found = run, true
			break
		}
	}
	if !found {
		t.Fatal("commander run missing")
	}
	if commander.Observation == nil {
		t.Fatalf("commander run has no child projection: %+v", commander)
	}
	if len(commander.Observation.Children) != 1 || commander.Observation.Children["child-1"].SessionID != "child-1" {
		t.Fatalf("projection children = %+v", commander.Observation.Children)
	}
	if commander.ChildUsage == nil || commander.ChildUsage.Tokens != 5 {
		t.Fatalf("child usage = %+v", commander.ChildUsage)
	}
}
