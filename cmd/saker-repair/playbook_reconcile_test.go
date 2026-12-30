package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/store"
)

func TestReconcileStoredPlaybooksPreviewsThenDemotesWithBackup(t *testing.T) {
	dir := t.TempDir()
	writeManifest(t, dir, map[string]any{"id": "p1", "name": "fixture", "paused": true})
	path := filepath.Join(dir, "ledger.sqlite")
	st, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	ev, err := st.AddEvidence(model.Evidence{IntentID: "in_1", URI: "in_1/proof.txt", Name: "proof.txt"})
	if err != nil {
		t.Fatal(err)
	}
	src, err := st.AddFact(model.Fact{Kind: "vuln", Title: "会被更正的来源", EvidenceIDs: []string{ev.ID}})
	if err != nil {
		t.Fatal(err)
	}
	book, _, err := st.UpsertPlaybook(model.Playbook{
		Title: "旧确认打法", When: "条件 A", Doc: "旧做法", Origin: model.PlaybookFromExecutor, FromFactIDs: []string{src.ID},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.UpdateFact(src.ID, func(f *model.Fact) { f.Summary = "来源结论已更正" }); err != nil {
		t.Fatal(err)
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}

	var preview bytes.Buffer
	if err := run([]string{"--project", dir, "--reconcile-playbooks"}, &preview); err != nil {
		t.Fatalf("preview: %v\n%s", err, preview.String())
	}
	var previewOut struct {
		Count     int  `json:"count"`
		Committed bool `json:"committed"`
		Changes   []struct {
			ID     string `json:"id"`
			Before string `json:"before"`
			After  string `json:"after"`
			Reason string `json:"reason"`
		} `json:"changes"`
	}
	if err := json.Unmarshal(preview.Bytes(), &previewOut); err != nil {
		t.Fatalf("decode preview: %v\n%s", err, preview.String())
	}
	if previewOut.Count != 1 || previewOut.Committed || len(previewOut.Changes) != 1 ||
		previewOut.Changes[0].ID != book.ID || previewOut.Changes[0].Before != model.PlaybookConfirmed ||
		previewOut.Changes[0].After != model.PlaybookCandidate || previewOut.Changes[0].Reason == "" {
		t.Fatalf("preview = %+v", previewOut)
	}
	before, err := store.ReadSnapshot(path)
	if err != nil {
		t.Fatal(err)
	}
	if before.Playbooks[0].Status != model.PlaybookConfirmed {
		t.Fatalf("preview changed the ledger: %+v", before.Playbooks[0])
	}

	var commit bytes.Buffer
	if err := run([]string{"--project", dir, "--reconcile-playbooks", "--commit"}, &commit); err != nil {
		t.Fatalf("commit: %v\n%s", err, commit.String())
	}
	var commitOut struct {
		Committed bool   `json:"committed"`
		Applied   int    `json:"applied"`
		Backup    string `json:"backup"`
	}
	if err := json.Unmarshal(commit.Bytes(), &commitOut); err != nil {
		t.Fatalf("decode commit: %v\n%s", err, commit.String())
	}
	if !commitOut.Committed || commitOut.Applied != 1 || commitOut.Backup == "" {
		t.Fatalf("commit = %+v", commitOut)
	}
	if _, err := os.Stat(commitOut.Backup); err != nil {
		t.Fatalf("backup missing: %v", err)
	}
	after, err := store.ReadSnapshot(path)
	if err != nil {
		t.Fatal(err)
	}
	if after.Playbooks[0].Status != model.PlaybookCandidate || len(after.Playbooks[0].Confirmations) != 1 {
		t.Fatalf("committed state = %+v", after.Playbooks[0])
	}
	if after.Playbooks[0].FromFactClaims[src.ID] != 1 {
		t.Fatalf("old confirmation binding was rewritten: %+v", after.Playbooks[0])
	}
}
