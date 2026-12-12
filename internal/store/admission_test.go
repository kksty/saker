package store

import (
	"errors"
	"testing"

	"github.com/kksty/saker/internal/model"
)

// The operator's stop is enforced at the claim, under the same lock that clears
// the stop fields: the API handlers' read is only the early refusal, and a stop
// landing after that read used to be cleared by the claim (a parked row was
// started by the peer that passed the read). Boundary: the operator's own start
// still clears the mark; the scheduler and auto-redispatch never reach a
// stopped row (they skip it before the claim).
func TestClaimRefusesTheOperatorsStop(t *testing.T) {
	s := open(t)
	in, err := s.CreateIntent(model.Intent{Title: "操作员停下的意图"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.UpdateIntent(in.ID, func(i *model.Intent) {
		i.StoppedBy, i.StoppedReason = model.StopActorOperator, "操作员停测"
	}); err != nil {
		t.Fatal(err)
	}

	if _, _, err := s.StartIntentRun(in.ID, "local", "", model.Run{StartedBy: "pt_a"}); !errors.Is(err, ErrOperatorStopped) {
		t.Fatalf("participant claim = %v, want ErrOperatorStopped", err)
	}
	got, _ := s.GetIntent(in.ID)
	if got.Status != model.StatusPending || got.StoppedBy != model.StopActorOperator || got.StoppedReason != "操作员停测" {
		t.Fatalf("the refused claim changed the row: %+v", got)
	}

	if _, _, err := s.StartIntentRun(in.ID, "local", "", model.Run{StartedBy: model.StopActorOperator}); err != nil {
		t.Fatalf("operator claim: %v", err)
	}
	got, _ = s.GetIntent(in.ID)
	if got.Status != model.StatusRunning || got.StoppedBy != "" {
		t.Fatalf("the operator's claim did not clear the stop: %+v", got)
	}
}
