package store

import (
	"errors"
	"testing"

	"github.com/kksty/saker/internal/model"
)

func TestIntentParentCreateAndSet(t *testing.T) {
	s := open(t)
	parent, err := s.CreateIntent(model.Intent{Title: "阶段性目标"})
	if err != nil {
		t.Fatal(err)
	}
	child, err := s.CreateIntent(model.Intent{Title: "下级意图", ParentIntentID: parent.ID})
	if err != nil {
		t.Fatal(err)
	}
	got, ok := s.GetIntent(child.ID)
	if !ok || got.ParentIntentID != parent.ID {
		t.Fatalf("created parent = %+v", got)
	}
	root, err := s.SetIntentParent(child.ID, "")
	if err != nil {
		t.Fatal(err)
	}
	if root.ParentIntentID != "" {
		t.Fatalf("cleared parent = %q", root.ParentIntentID)
	}
	again, err := s.SetIntentParent(child.ID, parent.ID)
	if err != nil {
		t.Fatal(err)
	}
	if again.ParentIntentID != parent.ID {
		t.Fatalf("set parent = %q", again.ParentIntentID)
	}
}

func TestIntentParentRejectsMissingSelfAndCycles(t *testing.T) {
	s := open(t)
	if _, err := s.CreateIntent(model.Intent{Title: "缺上级", ParentIntentID: "in_missing"}); !errors.Is(err, ErrIntentParentNotFound) {
		t.Fatalf("missing parent error = %v", err)
	}
	if n := len(s.ListIntents()); n != 0 {
		t.Fatalf("failed create wrote %d intents", n)
	}
	a, err := s.CreateIntent(model.Intent{Title: "A"})
	if err != nil {
		t.Fatal(err)
	}
	b, err := s.CreateIntent(model.Intent{Title: "B", ParentIntentID: a.ID})
	if err != nil {
		t.Fatal(err)
	}
	c, err := s.CreateIntent(model.Intent{Title: "C", ParentIntentID: b.ID})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.SetIntentParent(a.ID, a.ID); !errors.Is(err, ErrIntentParentSelf) {
		t.Fatalf("self parent error = %v", err)
	}
	if _, err := s.SetIntentParent(a.ID, c.ID); !errors.Is(err, ErrIntentParentCycle) {
		t.Fatalf("cycle error = %v", err)
	}
	if _, err := s.SetIntentParent(a.ID, "in_missing"); !errors.Is(err, ErrIntentParentNotFound) {
		t.Fatalf("missing parent set error = %v", err)
	}
	got, _ := s.GetIntent(a.ID)
	if got.ParentIntentID != "" {
		t.Fatalf("failed set changed parent to %q", got.ParentIntentID)
	}
	if n := len(s.ListIntents()); n != 3 {
		t.Fatalf("intent count = %d", n)
	}
}

func TestIntentParentDoesNotChangeStatusAcceptanceOrPremises(t *testing.T) {
	s := open(t)
	parent, err := s.CreateIntent(model.Intent{Title: "阶段性目标", Eval: "父意图验收"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.AddFact(model.Fact{IntentID: parent.ID, Kind: "vuln", Title: "父意图结果"}); err != nil {
		t.Fatal(err)
	}
	child, err := s.CreateIntent(model.Intent{Title: "下级意图", ParentIntentID: parent.ID, Eval: "子意图验收"})
	if err != nil {
		t.Fatal(err)
	}
	if len(child.FromFactIDs) != 0 || child.Eval != "子意图验收" || child.Status != model.StatusPending {
		t.Fatalf("child changed by parent relation: %+v", child)
	}
	if _, err := s.UpdateIntent(child.ID, func(in *model.Intent) { in.Status = model.StatusDone }); err != nil {
		t.Fatal(err)
	}
	keptParent, _ := s.GetIntent(parent.ID)
	if keptParent.Status != model.StatusPending || keptParent.Eval != "父意图验收" {
		t.Fatalf("child completion changed parent: %+v", keptParent)
	}
	if _, err := s.UpdateIntent(parent.ID, func(in *model.Intent) { in.Status = model.StatusDone }); err != nil {
		t.Fatal(err)
	}
	lateChild, err := s.CreateIntent(model.Intent{Title: "父已完成后的下级意图", ParentIntentID: parent.ID})
	if err != nil {
		t.Fatal(err)
	}
	if lateChild.Status != model.StatusPending || lateChild.ParentIntentID != parent.ID {
		t.Fatalf("parent completion blocked or rewrote child: %+v", lateChild)
	}
	if _, err := s.UpdateIntent(lateChild.ID, func(in *model.Intent) {
		in.Status = model.StatusParked
		in.ParkReason = "子意图失败"
	}); err != nil {
		t.Fatal(err)
	}
	stillParent, _ := s.GetIntent(parent.ID)
	if stillParent.Status != model.StatusDone || stillParent.StoppedReason != "" {
		t.Fatalf("child failure changed parent: %+v", stillParent)
	}
}
