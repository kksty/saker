package store

import (
	"github.com/kksty/saker/internal/model"
	"testing"
)

func TestStalePreparationCannotResetClaimedIntentOrWriteRevision(t *testing.T) {
	s := open(t)
	in, err := s.CreateIntent(model.Intent{Title: "direction"})
	if err != nil {
		t.Fatal(err)
	}
	_, ok, err := s.UpdateIntentIfCurrent(in.ID, in.Status, in.RunID, func(i *model.Intent) {
		i.StoppedBy, i.StoppedReason = model.StopActorOperator, "测试停止"
	})
	if err != nil || !ok {
		t.Fatalf("prepare: %v %v", ok, err)
	}
	if _, _, err := s.StartIntentRun(in.ID, "local", "", model.Run{}); err != nil {
		t.Fatalf("claim: %v", err)
	}
	rev := s.Revision()
	_, ok, err = s.UpdateIntentIfCurrent(in.ID, in.Status, in.RunID, func(i *model.Intent) { t.Fatal("stale mutation executed") })
	if err != nil || ok || s.Revision() != rev {
		t.Fatalf("stale prepare: %v %v", ok, err)
	}
	current, _ := s.GetIntent(in.ID)
	if current.Status != model.StatusRunning {
		t.Fatal("stale preparation overwrote claim")
	}
}
