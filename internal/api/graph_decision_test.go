package api

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/store"
)

func TestDecisionDBKeepsEveryLiveFactAndDropsWithdrawn(t *testing.T) {
	withdrawnAt := time.Now()
	db := store.DB{Facts: []model.Fact{
		{ID: "f_live", Kind: "vuln", Title: "SQLi"},
		{ID: "f_note", Kind: "note", Title: "lead"},
		{ID: "f_withdrawn", Kind: "note", Title: "retracted", RetractedAt: &withdrawnAt},
	}}
	kept := decisionDB(db)
	if len(kept.Facts) != 2 {
		t.Fatalf("decisionDB kept %+v, want the two live rows", kept.Facts)
	}
	for _, f := range kept.Facts {
		if f.ID == "f_withdrawn" {
			t.Fatal("decisionDB kept a withdrawn row")
		}
	}
	if len(db.Facts) != 3 {
		t.Fatalf("decisionDB mutated the input: %d rows left", len(db.Facts))
	}
}

func TestTaskManifestMarksPremisesRecordedWithdrawnMissing(t *testing.T) {
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "ledger.json"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	proof, err := st.AddEvidence(model.Evidence{URI: "in_1/raw/proof.txt", Digest: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", Size: 12, Name: "proof.txt"})
	if err != nil {
		t.Fatal(err)
	}

	live, err := st.AddFact(model.Fact{Kind: "service", Title: "10.0.0.7:443", EvidenceIDs: []string{proof.ID}})
	if err != nil {
		t.Fatal(err)
	}
	bare, err := st.AddFact(model.Fact{Kind: "service", Title: "10.0.0.7:8443"})
	if err != nil {
		t.Fatal(err)
	}
	note, err := st.AddFact(model.Fact{Kind: "note", Title: "抓到的一段流量"})
	if err != nil {
		t.Fatal(err)
	}
	retracted, err := st.AddFact(model.Fact{Kind: "note", Title: "撤回的观察"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.WithdrawFact(retracted.ID, "operator", "", "判断不成立"); err != nil {
		t.Fatal(err)
	}
	in, err := st.CreateIntent(model.Intent{
		Title:       "接着打 443",
		FromFactIDs: []string{live.ID, bare.ID, note.ID, retracted.ID, "f_missing"},
	})
	if err != nil {
		t.Fatal(err)
	}

	db := st.Snapshot()
	work := t.TempDir()
	if err := writeTaskManifest(work, "", db, in.ID); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(work, ".saker", "context", "premises-0001.json"))
	if err != nil {
		t.Fatal(err)
	}
	var rows []map[string]any
	if err := json.Unmarshal(raw, &rows); err != nil {
		t.Fatal(err)
	}
	for _, row := range rows {
		if len(row) != 3 {
			t.Fatalf("premise row carries more than id/version/state: %v", row)
		}
		for _, key := range []string{"id", "version", "state"} {
			if _, ok := row[key]; !ok {
				t.Fatalf("premise row missing %q: %v", key, row)
			}
		}
	}
	states := map[string]string{}
	for _, row := range rows {
		id, _ := row["id"].(string)
		state, _ := row["state"].(string)
		states[id] = state
	}
	for _, id := range []string{live.ID, bare.ID, note.ID} {
		if states[id] != premiseRecorded {
			t.Fatalf("live premise %s = %q, want %q", id, states[id], premiseRecorded)
		}
	}
	if states[retracted.ID] != premiseWithdrawn {
		t.Fatalf("withdrawn note = %q, want %q", states[retracted.ID], premiseWithdrawn)
	}
	if states["f_missing"] != premiseMissing {
		t.Fatalf("absent premise = %q, want %q", states["f_missing"], premiseMissing)
	}
}
