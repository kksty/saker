package store

import (
	"testing"

	"github.com/kksty/saker/internal/model"
)

func TestRunIdentityPreservesConfiguredAlias(t *testing.T) {
	s := open(t)
	r, err := s.AddRun(model.Run{ConfiguredModel: "alias", Model: "alias", SessionModel: "stale"})
	if err != nil || r.ConfiguredModel != "alias" || r.SessionModel != "" {
		t.Fatal(r, err)
	}
	_, err = s.UpdateRun(r.ID, func(row *model.Run) { row.Model = "reported"; row.SessionModel = "reported" })
	got, ok := s.GetRun(r.ID)
	if err != nil || !ok || got.ConfiguredModel != "alias" || got.SessionModel != "reported" || got.ControllerRevision != controllerRevision {
		t.Fatal(got, err)
	}
}

func TestRunIdentityDoesNotInferConfiguredFromModel(t *testing.T) {
	s := open(t)
	in, err := s.CreateIntent(model.Intent{Title: "sample"})
	if err != nil {
		t.Fatal(err)
	}
	_, r, err := s.StartIntentRun(in.ID, "local", "", model.Run{Model: "node-declared"})
	if err != nil {
		t.Fatal(err)
	}
	saved, ok := s.GetRun(r.ID)
	if !ok || saved.ConfiguredModel != "" {
		t.Fatalf("configured model = %q, want empty (nothing was configured)", saved.ConfiguredModel)
	}
	if saved.Model != "node-declared" {
		t.Fatalf("display model = %q, want the node-declared value kept as display", saved.Model)
	}
}

func TestRunIdentityAtClaim(t *testing.T) {
	s := open(t)
	in, err := s.CreateIntent(model.Intent{Title: "sample"})
	if err != nil {
		t.Fatal(err)
	}
	_, r, err := s.StartIntentRun(in.ID, "local", "", model.Run{ConfiguredModel: "configured", Model: "node-reported"})
	if err != nil {
		t.Fatal(err)
	}
	saved, ok := s.GetRun(r.ID)
	if !ok || saved.ConfiguredModel != "configured" || saved.SessionModel != "" {
		t.Fatal(saved)
	}
}
