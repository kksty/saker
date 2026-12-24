package board

import (
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/store"
)

func TestBuildFromDBSameViewAsBuild(t *testing.T) {
	root := t.TempDir()
	st, err := store.Open(filepath.Join(root, "ledger.json"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.CreateIntent(model.Intent{Title: "查 /admin"}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.AddFact(model.Fact{IntentID: "in_1", Kind: "vuln", Title: "越权"}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.AddEvidence(model.Evidence{IntentID: "in_1", URI: "in_1/a.txt", Name: "a.txt"}); err != nil {
		t.Fatal(err)
	}

	live := Build(st, 20)
	frozen := BuildFromDB(st.Snapshot(), 20)
	live.GeneratedAt, frozen.GeneratedAt = time.Time{}, time.Time{}
	if !reflect.DeepEqual(live, frozen) {
		t.Fatalf("BuildFromDB differs from Build for the same ledger:\nlive=%+v\nfrozen=%+v", live, frozen)
	}
	if got, want := ContentDigest(frozen), ContentDigest(live); got != want {
		t.Fatalf("source digest = %q, want %q", got, want)
	}
}

func TestBuildFromDBFrozenPurposeInputKeepsContentDigest(t *testing.T) {
	root := t.TempDir()
	st, err := store.Open(filepath.Join(root, "ledger.json"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.AddFact(model.Fact{IntentID: "in_1", Kind: "vuln", Title: "越权"}); err != nil {
		t.Fatal(err)
	}
	run, err := st.AddRun(model.Run{Purpose: "report", Node: "local"})
	if err != nil {
		t.Fatal(err)
	}
	db, _, err := st.PreparePurposeInput(run.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := ContentDigest(BuildFromDB(db, 20)), ContentDigest(Build(st, 20)); got != want {
		t.Fatalf("frozen digest = %q, live digest = %q (the run row must not change content)", got, want)
	}
}
