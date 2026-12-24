package store

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/kksty/saker/internal/model"
)

func TestPrepareRunInputRefusesHandoffWithoutArchivedBrief(t *testing.T) {
	st, err := Open(filepath.Join(t.TempDir(), "ledger.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	in, err := st.CreateIntent(model.Intent{Title: "接手的意图", Description: "d"})
	if err != nil {
		t.Fatal(err)
	}
	_, run, err := st.StartIntentRun(in.ID, "local", "", model.Run{})
	if err != nil {
		t.Fatal(err)
	}

	missing := *inHandoffOn(t, st, in.ID, &model.Handoff{FromRun: "r_missing", Note: "旧的"})
	if _, _, err := st.PrepareRunInput(run.ID, missing); err == nil ||
		!strings.Contains(err.Error(), "交接缺少下发归档") {
		t.Fatalf("handoff with a missing source run = %v, want the archive refusal", err)
	}

	bare, err := st.AddRun(model.Run{IntentID: in.ID, Node: "local", Status: model.RunDone})
	if err != nil {
		t.Fatal(err)
	}
	unarchived := *inHandoffOn(t, st, in.ID, &model.Handoff{FromRun: bare.ID, Note: "旧的"})
	if _, _, err := st.PrepareRunInput(run.ID, unarchived); err == nil ||
		!strings.Contains(err.Error(), "交接缺少下发归档") {
		t.Fatalf("handoff from an unarchived run = %v, want the archive refusal", err)
	}

	if _, err := st.UpdateRun(bare.ID, func(r *model.Run) { r.BriefPath = ".saker/briefs/" + r.ID + ".md" }); err != nil {
		t.Fatal(err)
	}
	archived := *inHandoffOn(t, st, in.ID, &model.Handoff{FromRun: bare.ID, Note: "旧的"})
	if _, _, err := st.PrepareRunInput(run.ID, archived); err != nil {
		t.Fatalf("handoff with an archived source = %v, want success", err)
	}

	plain, _ := st.GetIntent(in.ID)
	plain.Handoff = nil
	if _, _, err := st.PrepareRunInput(run.ID, plain); err != nil {
		t.Fatalf("plain dispatch = %v, want success", err)
	}
}

func inHandoffOn(t *testing.T, st *Store, id string, h *model.Handoff) *model.Intent {
	t.Helper()
	updated, err := st.UpdateIntent(id, func(i *model.Intent) { i.Handoff = h })
	if err != nil {
		t.Fatal(err)
	}
	return &updated
}
