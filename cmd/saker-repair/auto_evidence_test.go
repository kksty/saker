package main

import (
	"bytes"
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kksty/saker/internal/ledger"
	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/store"
)

func writeRepairFile(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func readRepairManifest(t *testing.T, dir, runID string) (model.AutoEvidenceHeader, []model.AutoEvidenceEntry) {
	t.Helper()
	header, entries, err := ledger.ReadAutoEvidenceManifest(ledger.AutoEvidenceManifestPath(filepath.Join(dir, "runs"), runID))
	if err != nil {
		t.Fatalf("read auto evidence manifest: %v", err)
	}
	return header, entries
}

func repairEntriesByPath(entries []model.AutoEvidenceEntry) map[string]model.AutoEvidenceEntry {
	out := make(map[string]model.AutoEvidenceEntry, len(entries))
	for _, entry := range entries {
		out[entry.Path] = entry
	}
	return out
}

func TestIngestRepairReusesRecordedEffectiveLimitOverProjectOverride(t *testing.T) {
	dir := t.TempDir()
	writeManifest(t, dir, map[string]any{"id": "p1", "name": "fixture", "paused": true, "auto_evidence_limit": 5})
	path := filepath.Join(dir, "ledger.sqlite")
	st, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	in, err := st.CreateIntent(model.Intent{Title: "修复沿用已记录上限"})
	if err != nil {
		t.Fatal(err)
	}
	pendingRun, err := st.AddRun(model.Run{IntentID: in.ID, Node: "local"})
	if err != nil {
		t.Fatal(err)
	}
	caseRoot := filepath.Join(dir, "cases")
	work := filepath.Join(caseRoot, in.ID)
	writeRepairFile(t, filepath.Join(work, "proof.txt"), "proof-body-UNIQUE")
	for _, name := range []string{"a.txt", "b.txt", "c.txt"} {
		writeRepairFile(t, filepath.Join(work, name), name+"-body-UNIQUE")
	}
	healthy := `{"declaration_id":"kept","kind":"note","title":"已写入","evidence":["proof.txt"]}` + "\n"
	blocked := `{"declaration_id":"blocked","kind":"note","title":"待补写"}` + "\n"
	writeRepairFile(t, ledger.HandoffPath(work), healthy+blocked)

	raw, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := raw.Exec(`CREATE TRIGGER fail_blocked_fact BEFORE INSERT ON objects
		WHEN NEW.kind = 'fact' AND instr(CAST(NEW.payload AS TEXT), '"declaration_id":"blocked"') > 0
		BEGIN SELECT RAISE(ABORT,'fixture write failure'); END`); err != nil {
		t.Fatal(err)
	}
	first := (&ledger.Ingestor{Store: st, MaxEvidence: 1, EvidenceLimitSource: model.EvidenceLimitSourceProject, RunsDir: filepath.Join(dir, "runs")}).
		Settle(pendingRun.ID, in.ID, caseRoot, work, pendingRun.StartedAt.Add(-time.Minute))
	if first.Committed || first.AutoEvidence == nil {
		t.Fatalf("seed settlement = %+v", first)
	}
	if first.AutoEvidence.EffectiveLimit != 1 || first.AutoEvidence.LimitSource != model.EvidenceLimitSourceProject {
		t.Fatalf("seed effective limit = %d/%q, want 1/project", first.AutoEvidence.EffectiveLimit, first.AutoEvidence.LimitSource)
	}
	if len(st.Evidence()) != 2 {
		t.Fatalf("seed evidence = %d, want declared proof + one auto", len(st.Evidence()))
	}
	if _, err := raw.Exec("DROP TRIGGER fail_blocked_fact"); err != nil {
		t.Fatal(err)
	}
	raw.Close()
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}

	var out bytes.Buffer
	if err := run([]string{"--project", dir, "--intent", in.ID, "--ingest", "--commit"}, &out); err != nil {
		t.Fatalf("repair commit: %v\n%s", err, out.String())
	}
	after, err := store.ReadSnapshot(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(after.Evidence) != 2 {
		t.Fatalf("repair evidence = %d, want 2: it must reuse the recorded limit 1, not the project override 5", len(after.Evidence))
	}
	got := after.Runs[0].Ingest
	if got == nil || !got.Committed || got.AutoEvidence == nil {
		t.Fatalf("repaired ingest = %+v", got)
	}
	if got.AutoEvidence.EffectiveLimit != 1 || got.AutoEvidence.LimitSource != model.EvidenceLimitSourceProject {
		t.Fatalf("repaired effective limit = %d/%q, want recorded 1/project", got.AutoEvidence.EffectiveLimit, got.AutoEvidence.LimitSource)
	}
	header, entries := readRepairManifest(t, dir, pendingRun.ID)
	if header.EffectiveLimit != 1 || header.LimitSource != model.EvidenceLimitSourceProject {
		t.Fatalf("repaired manifest header = %+v, want recorded 1/project", header)
	}
	byPath := repairEntriesByPath(entries)
	for path, disposition := range map[string]string{
		"proof.txt": model.AutoEvidenceDeclared,
		"a.txt":     model.AutoEvidenceAutoRegistered,
		"b.txt":     model.AutoEvidenceOmittedLimit,
		"c.txt":     model.AutoEvidenceOmittedLimit,
	} {
		if byPath[path].Disposition != disposition {
			t.Fatalf("repaired %s disposition = %q, want %q", path, byPath[path].Disposition, disposition)
		}
	}
}

func TestIngestRepairOldRunFallsBackToProjectAutoEvidenceLimit(t *testing.T) {
	dir := t.TempDir()
	writeManifest(t, dir, map[string]any{"id": "p1", "name": "fixture", "paused": true, "auto_evidence_limit": 2})
	path := filepath.Join(dir, "ledger.sqlite")
	st, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	in, err := st.CreateIntent(model.Intent{Title: "旧运行回退项目覆盖"})
	if err != nil {
		t.Fatal(err)
	}
	pendingRun, err := st.AddRun(model.Run{IntentID: in.ID, Node: "local"})
	if err != nil {
		t.Fatal(err)
	}
	if err := st.RecordRunIngest(pendingRun.ID, model.IngestOutcome{Status: model.IngestPartial}); err != nil {
		t.Fatal(err)
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	work := filepath.Join(dir, "cases", in.ID)
	for _, name := range []string{"a.txt", "b.txt", "c.txt"} {
		writeRepairFile(t, filepath.Join(work, name), name+"-body-UNIQUE")
	}

	var out bytes.Buffer
	if err := run([]string{"--project", dir, "--intent", in.ID, "--ingest", "--commit"}, &out); err != nil {
		t.Fatalf("repair commit: %v\n%s", err, out.String())
	}
	after, err := store.ReadSnapshot(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(after.Evidence) != 2 {
		t.Fatalf("repair evidence = %d, want 2 from the project override", len(after.Evidence))
	}
	got := after.Runs[0].Ingest
	if got == nil || got.AutoEvidence == nil || got.AutoEvidence.EffectiveLimit != 2 || got.AutoEvidence.LimitSource != model.EvidenceLimitSourceProject {
		t.Fatalf("old run repair summary = %+v, want fallback 2/project", got)
	}
	header, entries := readRepairManifest(t, dir, pendingRun.ID)
	if header.EffectiveLimit != 2 || header.LimitSource != model.EvidenceLimitSourceProject {
		t.Fatalf("old run manifest header = %+v, want 2/project", header)
	}
	byPath := repairEntriesByPath(entries)
	if byPath["a.txt"].Disposition != model.AutoEvidenceAutoRegistered || byPath["b.txt"].Disposition != model.AutoEvidenceAutoRegistered || byPath["c.txt"].Disposition != model.AutoEvidenceOmittedLimit {
		t.Fatalf("old run dispositions = %+v", byPath)
	}
}

func TestIngestRepairOldRunWithoutProjectOverrideRegistersNoAutoEvidence(t *testing.T) {
	dir := t.TempDir()
	writeManifest(t, dir, map[string]any{"id": "p1", "name": "fixture", "paused": true})
	path := filepath.Join(dir, "ledger.sqlite")
	st, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	in, err := st.CreateIntent(model.Intent{Title: "旧运行回退 0"})
	if err != nil {
		t.Fatal(err)
	}
	pendingRun, err := st.AddRun(model.Run{IntentID: in.ID, Node: "local"})
	if err != nil {
		t.Fatal(err)
	}
	if err := st.RecordRunIngest(pendingRun.ID, model.IngestOutcome{Status: model.IngestPartial}); err != nil {
		t.Fatal(err)
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	work := filepath.Join(dir, "cases", in.ID)
	for _, name := range []string{"a.txt", "b.txt"} {
		writeRepairFile(t, filepath.Join(work, name), name+"-body-UNIQUE")
	}

	var out bytes.Buffer
	if err := run([]string{"--project", dir, "--intent", in.ID, "--ingest", "--commit"}, &out); err != nil {
		t.Fatalf("repair commit: %v\n%s", err, out.String())
	}
	after, err := store.ReadSnapshot(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(after.Evidence) != 0 {
		t.Fatalf("old run without project override registered %d evidence, want 0", len(after.Evidence))
	}
	got := after.Runs[0].Ingest
	if got == nil || got.AutoEvidence == nil || got.AutoEvidence.EffectiveLimit != 0 || got.AutoEvidence.LimitSource != model.EvidenceLimitSourceUnset {
		t.Fatalf("old run repair summary = %+v, want 0/unset", got)
	}
	if got.AutoEvidence.Manifest != "" || got.AutoEvidence.ManifestError != "" {
		t.Fatalf("limit 0 repair summary = %+v, want no manifest", got.AutoEvidence)
	}
	if _, err := os.Stat(ledger.AutoEvidenceManifestPath(filepath.Join(dir, "runs"), pendingRun.ID)); !os.IsNotExist(err) {
		t.Fatalf("limit 0 repair wrote a manifest: %v", err)
	}
}

func TestIngestRepairRejectsInvalidProjectAutoEvidenceLimit(t *testing.T) {
	for _, value := range []any{-1, 1.5, "two"} {
		dir := t.TempDir()
		writeManifest(t, dir, map[string]any{"id": "p1", "name": "fixture", "paused": true, "auto_evidence_limit": value})
		var out bytes.Buffer
		err := run([]string{"--project", dir, "--intent", "in_1"}, &out)
		if err == nil || !strings.Contains(err.Error(), "auto_evidence_limit") {
			t.Fatalf("invalid auto_evidence_limit %v: error = %v, want it to name auto_evidence_limit", value, err)
		}
	}
}
