package api

import (
	"testing"

	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/store"
)

func proofFixture(t *testing.T, st *store.Store, f model.Fact) model.Fact {
	t.Helper()
	created, err := st.AddFact(f)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.ReviewFact(model.Review{FactID: created.ID, Verdict: "pass", VerifierRun: "run-fixture"}); err != nil {
		t.Fatal(err)
	}
	got, ok := st.FactByID(created.ID)
	if !ok {
		t.Fatalf("fact %s vanished after review", created.ID)
	}
	return got
}
