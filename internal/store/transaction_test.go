package store

import (
	"encoding/json"
	"errors"
	"sync"
	"testing"

	"github.com/kksty/saker/internal/model"
)

func TestFailedLedgerWritesRestoreWholeCommittedState(t *testing.T) {
	for _, failure := range []string{"BEFORE", "AFTER"} {
		t.Run(failure, func(t *testing.T) {
			s := open(t)
			parent, err := s.CreateIntent(model.Intent{Title: "durable"})
			if err != nil {
				t.Fatal(err)
			}
			before, _ := json.Marshal(s.Snapshot())
			rev := s.Revision()
			path := s.path
			if _, err := s.sqlite.db.Exec("CREATE TRIGGER fail_meta " + failure + " UPDATE ON meta BEGIN SELECT RAISE(ABORT,'fixture failure'); END"); err != nil {
				t.Fatal(err)
			}
			hooks := 0
			s.OnFact(func(model.Fact, []string) { hooks++ })
			mutations := []func() error{
				func() error { _, e := s.CreateIntent(model.Intent{Title: "phantom"}); return e },
				func() error {
					_, e := s.UpdateIntent(parent.ID, func(in *model.Intent) { in.Title = "phantom" })
					return e
				},
				func() error { _, e := s.CreateIntent(model.Intent{Title: "phantom"}); return e },
				func() error { _, e := s.AddFact(model.Fact{IntentID: parent.ID, Title: "phantom"}); return e },
				func() error { _, _, e := s.StartIntentRun(parent.ID, "local", "", model.Run{}); return e },
				func() error { _, e := s.BeginHandoff(parent.ID, 0); return e },
			}
			for i, mutate := range mutations {
				if err := mutate(); err == nil {
					t.Fatalf("mutation %d did not fail", i)
				}
				after, _ := json.Marshal(s.Snapshot())
				if string(after) != string(before) || s.Revision() != rev {
					t.Fatalf("mutation %d survived failure", i)
				}
			}
			if hooks != 0 {
				t.Fatal("failed fact reached mirror hook")
			}
			s.path = path
			if _, err := s.sqlite.db.Exec("DROP TRIGGER fail_meta"); err != nil {
				t.Fatal(err)
			}
			if _, err := s.CreateIntent(model.Intent{Title: "next durable"}); err != nil {
				t.Fatal(err)
			}
			disk, err := Open(path)
			if err != nil {
				t.Fatal(err)
			}
			if len(disk.ListIntents()) != 2 || len(disk.Messages(10)) != 0 {
				t.Fatal("later write persisted phantom data")
			}
		})
	}
}

func TestHandoffHasOneOwnerThroughSaveReleaseAndClaim(t *testing.T) {
	s := open(t)
	in, _ := s.CreateIntent(model.Intent{Title: "handoff"})
	var wg sync.WaitGroup
	results := make(chan model.Intent, 2)
	errs := make(chan error, 2)
	start := make(chan struct{})
	for range 2 {
		wg.Add(1)
		go func() { defer wg.Done(); <-start; held, e := s.BeginHandoff(in.ID, 0); results <- held; errs <- e }()
	}
	close(start)
	wg.Wait()
	close(results)
	close(errs)
	success := 0
	for err := range errs {
		if err == nil {
			success++
		} else if !errors.Is(err, ErrHandoffConflict) {
			t.Fatal(err)
		}
	}
	owner := ""
	for held := range results {
		if held.HandoffOperation != "" {
			owner = held.HandoffOperation
		}
	}
	if success != 1 || owner == "" {
		t.Fatalf("owners=%d", success)
	}
	if _, err := s.SaveHandoff(in.ID, 0, model.Handoff{}, "loser"); !errors.Is(err, ErrHandoffConflict) {
		t.Fatalf("loser save=%v", err)
	}
	if err := s.ReleaseHandoff(in.ID, "loser", "loser"); !errors.Is(err, ErrHandoffConflict) {
		t.Fatalf("loser release=%v", err)
	}
	if _, _, err := s.StartIntentRun(in.ID, "local", "", model.Run{}); !errors.Is(err, ErrHandoffConflict) {
		t.Fatalf("unowned start=%v", err)
	}
	saved, err := s.SaveHandoff(in.ID, 0, model.Handoff{ToProfile: "new"}, owner)
	if err != nil {
		t.Fatal(err)
	}
	if saved.HandoffOperation == "" {
		t.Fatal("loser released winner's handoff operation")
	}
	if _, _, err := s.StartIntentRun(in.ID, "local", owner, model.Run{}); err != nil {
		t.Fatal(err)
	}
	cur, _ := s.GetIntent(in.ID)
	if cur.HandoffOperation != "" || cur.Attempts != 1 {
		t.Fatalf("claim=%+v", cur)
	}
}

func TestInterruptedHandoffRecoveryRequiresExplicitRetry(t *testing.T) {
	s := open(t)
	in, _ := s.CreateIntent(model.Intent{Title: "handoff"})
	if _, err := s.BeginHandoff(in.ID, 0); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(s.Path())
	if err != nil {
		t.Fatal(err)
	}
	if err := reopened.RecoverHandoffs(); err != nil {
		t.Fatal(err)
	}
	cur, _ := reopened.GetIntent(in.ID)
	if cur.HandoffOperation != "" || cur.Status != model.StatusParked ||
		cur.StoppedBy != model.StopActorWatchdog || cur.StoppedReason == "" {
		t.Fatalf("recovery=%+v", cur)
	}
}

func TestOldRunSettlementCannotConsumeHandoffWait(t *testing.T) {
	for _, terminal := range []string{model.RunDone, model.RunCanceled, model.RunFailed} {
		t.Run(terminal, func(t *testing.T) {
			s := open(t)
			in, _ := s.CreateIntent(model.Intent{Title: "handoff"})
			old, err := s.AddRun(model.Run{IntentID: in.ID, Node: "local"})
			if err != nil {
				t.Fatal(err)
			}
			archiveRun(t, s, old.ID)
			_, _ = s.UpdateIntent(in.ID, func(in *model.Intent) { in.Status = model.StatusRunning; in.RunID = old.ID })
			req, err := s.RegisterOperatorWait(in.ID, old.ID, model.OperatorWait{Request: "login"})
			if err != nil {
				t.Fatal(err)
			}
			held, err := s.BeginHandoff(in.ID, 0)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := s.SettleIntentForRun(in.ID, old.ID, terminal, model.CancelCauseHandoff); err != nil {
				t.Fatal(err)
			}
			if err := s.ResolveOperatorWait(in.ID, req.ID, "anonymous only", model.OperatorUnavailable); err != nil {
				t.Fatal(err)
			}
			saved, err := s.SaveHandoff(in.ID, 0, model.Handoff{}, held.HandoffOperation)
			if err != nil {
				t.Fatal(err)
			}
			if saved.HandoffOperation == "" || saved.Wait == nil || saved.Handoff.Wait.Operator.Response != "anonymous only" {
				t.Fatalf("saved=%+v", saved)
			}
			saved.Handoff.Wait.Operator.Response = "mutated"
			cur, _ := s.GetIntent(in.ID)
			if cur.Handoff.Wait.Operator.Response != "anonymous only" {
				t.Fatal("snapshot alias")
			}
		})
	}
}
