package ledger

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/store"
)

type autoEvidenceFixture struct {
	root  string
	cases string
	work  string
	st    *store.Store
	in    model.Intent
	run   model.Run
}

func newAutoEvidenceFixture(t *testing.T) *autoEvidenceFixture {
	t.Helper()
	root := t.TempDir()
	cases := filepath.Join(root, "cases")
	st, err := store.Open(filepath.Join(root, "ledger.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	in, err := st.CreateIntent(model.Intent{Title: "auto evidence"})
	if err != nil {
		t.Fatal(err)
	}
	work := filepath.Join(cases, in.ID)
	if err := os.MkdirAll(work, 0o755); err != nil {
		t.Fatal(err)
	}
	run, err := st.AddRun(model.Run{IntentID: in.ID, Node: "local"})
	if err != nil {
		t.Fatal(err)
	}
	return &autoEvidenceFixture{root: root, cases: cases, work: work, st: st, in: in, run: run}
}

func (f *autoEvidenceFixture) manifestPath(runID string) string {
	return AutoEvidenceManifestPath(filepath.Join(f.root, "runs"), runID)
}

func (f *autoEvidenceFixture) readManifest(t *testing.T, runID string) (model.AutoEvidenceHeader, []model.AutoEvidenceEntry, string) {
	t.Helper()
	path := f.manifestPath(runID)
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read manifest %s: %v", path, err)
	}
	header, entries, err := ReadAutoEvidenceManifest(path)
	if err != nil {
		t.Fatalf("parse manifest %s: %v", path, err)
	}
	return header, entries, string(raw)
}

func autoEvidenceEntriesByPath(entries []model.AutoEvidenceEntry) map[string]model.AutoEvidenceEntry {
	out := make(map[string]model.AutoEvidenceEntry, len(entries))
	for _, entry := range entries {
		out[entry.Path] = entry
	}
	return out
}

func TestAutoEvidenceManifestCoversEveryDispositionAndKeepsContentOut(t *testing.T) {
	f := newAutoEvidenceFixture(t)
	for name, body := range map[string]string{
		"declared.txt":                "declared-body-UNIQUE",
		"a-new.txt":                   "aaa-body-UNIQUE",
		"b-new-copy.txt":              "aaa-body-UNIQUE",
		"empty.txt":                   "",
		"old.txt":                     "old-body-UNIQUE",
		"nested/deep/c.txt":           "deep-body-UNIQUE",
		"z-extra.txt":                 "extra-body-UNIQUE",
		"foo.aop.jsonl":               "session-body-UNIQUE",
		"session.aop.jsonl":           "session-body-UNIQUE",
		"node_modules/x.js":           "cache-body-UNIQUE",
		".git/config":                 "git-body-UNIQUE",
		".cyber/config":               "cache-body-UNIQUE",
		".verify/verdict":             "cache-body-UNIQUE",
		".evidence/object":            "cache-body-UNIQUE",
		"__pycache__/mod.pyc":         "cache-body-UNIQUE",
		"session/turn-0001.aop.jsonl": "session-body-UNIQUE",
	} {
		writeFile(t, filepath.Join(f.work, name), body)
	}
	writeFile(t, filepath.Join(f.cases, "in_other", "sibling.txt"), "sibling-body-UNIQUE")
	writeFile(t, filepath.Join(f.work, HandoffDir, HandoffFile),
		`{"kind":"artifact","title":"显式原件","evidence":["declared.txt","../in_other/sibling.txt"]}`+"\n")
	old := time.Now().Add(-2 * time.Hour)
	if err := os.Chtimes(filepath.Join(f.work, "old.txt"), old, old); err != nil {
		t.Fatal(err)
	}
	symlinkOK := os.Symlink(filepath.Join(f.work, "a-new.txt"), filepath.Join(f.work, "link.txt")) == nil

	g := &Ingestor{Store: f.st, MaxEvidence: 2}
	out := g.Settle(f.run.ID, f.in.ID, f.cases, f.work, f.run.StartedAt.Add(-time.Second))
	if !out.Committed || out.Status != model.IngestSettled {
		t.Fatalf("outcome = %+v", out)
	}
	if out.PersistedEvidence != 4 || len(f.st.Evidence()) != 4 {
		t.Fatalf("persisted evidence = %d / %d, want 2 declared + 2 auto", out.PersistedEvidence, len(f.st.Evidence()))
	}
	if out.AutoEvidence == nil {
		t.Fatal("ingest outcome has no auto evidence summary")
	}
	if out.AutoEvidence.EffectiveLimit != 2 || out.AutoEvidence.LimitSource != model.EvidenceLimitSourceInstance {
		t.Fatalf("summary limit/source = %d/%q", out.AutoEvidence.EffectiveLimit, out.AutoEvidence.LimitSource)
	}
	if want := "runs/" + f.run.ID + ".auto-evidence.jsonl"; out.AutoEvidence.Manifest != want {
		t.Fatalf("summary manifest = %q, want %q", out.AutoEvidence.Manifest, want)
	}
	if out.AutoEvidence.ManifestError != "" {
		t.Fatalf("unexpected manifest error: %s", out.AutoEvidence.ManifestError)
	}

	header, entries, raw := f.readManifest(t, f.run.ID)
	if header.Kind != "header" || header.Run != f.run.ID || header.Intent != f.in.ID {
		t.Fatalf("header identity = %+v", header)
	}
	if header.EffectiveLimit != 2 || header.LimitSource != model.EvidenceLimitSourceInstance {
		t.Fatalf("header limit = %d/%q, want 2/instance", header.EffectiveLimit, header.LimitSource)
	}
	if header.At.IsZero() || header.Since == nil {
		t.Fatalf("header times missing: at=%v since=%v", header.At, header.Since)
	}
	if header.Total != len(entries) || header.Counts.Total != len(entries) {
		t.Fatalf("header total=%d counts.total=%d entries=%d", header.Total, header.Counts.Total, len(entries))
	}
	if header.Counts != out.AutoEvidence.Counts {
		t.Fatalf("header counts %+v differ from summary %+v", header.Counts, out.AutoEvidence.Counts)
	}
	nonRegular := 0
	if symlinkOK {
		nonRegular = 1
	}
	wantCounts := model.AutoEvidenceCounts{
		Total:           19 - (1 - nonRegular),
		Declared:        2,
		AutoRegistered:  2,
		DuplicateDigest: 1,
		OmittedLimit:    1,
		NotNew:          1,
		Empty:           1,
		NonRegular:      nonRegular,
		ExcludedDir:     8,
		ExcludedFile:    2,
	}
	if header.Counts != wantCounts {
		t.Fatalf("counts = %+v, want %+v", header.Counts, wantCounts)
	}
	byPath := autoEvidenceEntriesByPath(entries)
	for path, disposition := range map[string]string{
		"declared.txt":            model.AutoEvidenceDeclared,
		"../in_other/sibling.txt": model.AutoEvidenceDeclared,
		"a-new.txt":               model.AutoEvidenceAutoRegistered,
		"nested/deep/c.txt":       model.AutoEvidenceAutoRegistered,
		"b-new-copy.txt":          model.AutoEvidenceDuplicateDigest,
		"z-extra.txt":             model.AutoEvidenceOmittedLimit,
		"old.txt":                 model.AutoEvidenceNotNew,
		"empty.txt":               model.AutoEvidenceEmpty,
		"foo.aop.jsonl":           model.AutoEvidenceExcludedFile,
		"session.aop.jsonl":       model.AutoEvidenceExcludedFile,
		".cyber":                  model.AutoEvidenceExcludedDir,
		".evidence":               model.AutoEvidenceExcludedDir,
		".git":                    model.AutoEvidenceExcludedDir,
		".saker":                  model.AutoEvidenceExcludedDir,
		".verify":                 model.AutoEvidenceExcludedDir,
		"__pycache__":             model.AutoEvidenceExcludedDir,
		"node_modules":            model.AutoEvidenceExcludedDir,
		"session":                 model.AutoEvidenceExcludedDir,
	} {
		entry, ok := byPath[path]
		if !ok {
			t.Fatalf("manifest has no entry for %q (entries %+v)", path, entries)
		}
		if entry.Disposition != disposition {
			t.Fatalf("%s disposition = %q, want %q", path, entry.Disposition, disposition)
		}
	}
	if symlinkOK {
		if entry := byPath["link.txt"]; entry.Disposition != model.AutoEvidenceNonRegular {
			t.Fatalf("link.txt disposition = %q, want non_regular", entry.Disposition)
		}
	}
	for _, path := range []string{"node_modules/x.js", ".git/config", "session/turn-0001.aop.jsonl", ".cyber/config", ".verify/verdict", ".evidence/object", "__pycache__/mod.pyc"} {
		if _, ok := byPath[path]; ok {
			t.Fatalf("excluded dir interior %q was listed", path)
		}
	}
	for _, wantID := range []string{"declared.txt", "../in_other/sibling.txt", "a-new.txt", "nested/deep/c.txt"} {
		if byPath[wantID].EvidenceID == "" {
			t.Fatalf("%s has no evidence_id", wantID)
		}
	}
	if byPath["b-new-copy.txt"].Digest != byPath["a-new.txt"].Digest || byPath["b-new-copy.txt"].Digest == "" {
		t.Fatalf("duplicate_digest lost the shared digest: %+v", byPath["b-new-copy.txt"])
	}
	for _, marker := range []string{"body-UNIQUE", "显式原件", "facts.jsonl"} {
		if strings.Contains(raw, marker) {
			t.Fatalf("manifest contains forbidden content marker %q:\n%s", marker, raw)
		}
	}

	settled, ok := f.st.GetRun(f.run.ID)
	if !ok || settled.Ingest == nil || settled.Ingest.AutoEvidence == nil {
		t.Fatalf("run row did not persist the auto evidence summary: %+v", settled.Ingest)
	}
	if settled.Ingest.AutoEvidence.Counts != wantCounts {
		t.Fatalf("persisted summary counts = %+v, want %+v", settled.Ingest.AutoEvidence.Counts, wantCounts)
	}
}

func TestAutoEvidenceLimitZeroWritesNoManifestAndRegistersOnlyDeclared(t *testing.T) {
	f := newAutoEvidenceFixture(t)
	writeFile(t, filepath.Join(f.work, "a.txt"), "auto-body-UNIQUE")
	writeFile(t, filepath.Join(f.work, "declared.txt"), "declared-body-UNIQUE")
	writeFile(t, filepath.Join(f.work, HandoffDir, HandoffFile),
		`{"kind":"artifact","title":"显式原件","evidence":["declared.txt"]}`+"\n")

	g := &Ingestor{Store: f.st, MaxEvidence: 0, EvidenceLimitSource: model.EvidenceLimitSourceProject}
	out := g.Settle(f.run.ID, f.in.ID, f.cases, f.work, f.run.StartedAt.Add(-time.Second))
	if !out.Committed || out.PersistedEvidence != 1 || len(f.st.Evidence()) != 1 {
		t.Fatalf("limit 0 outcome = %+v, evidence=%d", out, len(f.st.Evidence()))
	}
	if _, err := os.Stat(f.manifestPath(f.run.ID)); !os.IsNotExist(err) {
		t.Fatalf("limit 0 wrote a manifest: %v", err)
	}
	if out.AutoEvidence == nil {
		t.Fatal("limit 0 outcome has no auto evidence summary")
	}
	if out.AutoEvidence.EffectiveLimit != 0 || out.AutoEvidence.LimitSource != model.EvidenceLimitSourceProject {
		t.Fatalf("summary limit/source = %d/%q, want 0/project", out.AutoEvidence.EffectiveLimit, out.AutoEvidence.LimitSource)
	}
	if out.AutoEvidence.Manifest != "" || out.AutoEvidence.ManifestError != "" || out.AutoEvidence.Counts.Total != 0 {
		t.Fatalf("limit 0 summary = %+v, want no manifest and zero counts", out.AutoEvidence)
	}
}

func TestAutoEvidenceManifestWriteFailureIsReportedNotSilent(t *testing.T) {
	f := newAutoEvidenceFixture(t)
	writeFile(t, filepath.Join(f.work, "a.txt"), "auto-body-UNIQUE")
	if err := os.WriteFile(filepath.Join(f.root, "runs"), []byte("block the runs directory"), 0o644); err != nil {
		t.Fatal(err)
	}
	g := &Ingestor{Store: f.st, MaxEvidence: 1}
	out := g.Settle(f.run.ID, f.in.ID, f.cases, f.work, f.run.StartedAt.Add(-time.Second))
	if !out.Committed || out.Status != model.IngestSettled || out.PersistedEvidence != 1 {
		t.Fatalf("manifest failure must not roll back committed evidence: %+v", out)
	}
	if len(f.st.Evidence()) != 1 {
		t.Fatalf("evidence = %d, want 1", len(f.st.Evidence()))
	}
	if out.AutoEvidence == nil || out.AutoEvidence.ManifestError == "" || out.AutoEvidence.Manifest != "" {
		t.Fatalf("manifest failure summary = %+v", out.AutoEvidence)
	}
	if !strings.Contains(out.AutoEvidence.ManifestError, "runs") && !strings.Contains(out.AutoEvidence.ManifestError, "not a directory") && !strings.Contains(out.AutoEvidence.ManifestError, "目录") {
		t.Fatalf("manifest error is not diagnosable: %q", out.AutoEvidence.ManifestError)
	}
	settled, ok := f.st.GetRun(f.run.ID)
	if !ok || settled.Ingest == nil || settled.Ingest.AutoEvidence == nil || settled.Ingest.AutoEvidence.ManifestError == "" {
		t.Fatalf("run row lost the manifest failure: %+v", settled.Ingest)
	}
	if !strings.Contains(strings.Join(settled.Warnings, " | "), "自动证据清单写入失败") {
		t.Fatalf("run warnings = %v, want the manifest write failure named", settled.Warnings)
	}
}

func TestAutoEvidenceRetryReusesRecordedLimitAndBudgetIdempotently(t *testing.T) {
	f := newAutoEvidenceFixture(t)
	for _, name := range []string{"a.txt", "b.txt", "c.txt"} {
		writeFile(t, filepath.Join(f.work, name), name+"-body-UNIQUE")
	}
	first := &Ingestor{Store: f.st, MaxEvidence: 2, EvidenceLimitSource: model.EvidenceLimitSourceProject}
	out := first.Settle(f.run.ID, f.in.ID, f.cases, f.work, f.run.StartedAt.Add(-time.Second))
	if out.PersistedEvidence != 2 {
		t.Fatalf("first settle persisted %d evidence, want 2", out.PersistedEvidence)
	}
	firstHeader, _, _ := f.readManifest(t, f.run.ID)
	if firstHeader.EffectiveLimit != 2 || firstHeader.LimitSource != model.EvidenceLimitSourceProject {
		t.Fatalf("first header = %+v", firstHeader)
	}

	second := &Ingestor{Store: f.st, MaxEvidence: 5, EvidenceLimitSource: model.EvidenceLimitSourceInstance}
	out2 := second.Settle(f.run.ID, f.in.ID, f.cases, f.work, f.run.StartedAt.Add(-time.Second))
	if out2.PersistedEvidence != 0 || len(f.st.Evidence()) != 2 {
		t.Fatalf("retry persisted %d / evidence=%d, want 0 / 2 (idempotent)", out2.PersistedEvidence, len(f.st.Evidence()))
	}
	if out2.AutoEvidence == nil || out2.AutoEvidence.EffectiveLimit != 2 || out2.AutoEvidence.LimitSource != model.EvidenceLimitSourceProject {
		t.Fatalf("retry did not reuse the recorded effective limit/source: %+v", out2.AutoEvidence)
	}
	secondHeader, secondEntries, _ := f.readManifest(t, f.run.ID)
	if secondHeader.EffectiveLimit != 2 || secondHeader.LimitSource != model.EvidenceLimitSourceProject {
		t.Fatalf("retry header = %+v, want recorded 2/project", secondHeader)
	}
	secondByPath := autoEvidenceEntriesByPath(secondEntries)
	for path, disposition := range map[string]string{
		"a.txt":  model.AutoEvidenceAutoRegistered,
		"b.txt":  model.AutoEvidenceAutoRegistered,
		"c.txt":  model.AutoEvidenceOmittedLimit,
		".saker": model.AutoEvidenceExcludedDir,
	} {
		if secondByPath[path].Disposition != disposition {
			t.Fatalf("retry %s disposition = %q, want %q", path, secondByPath[path].Disposition, disposition)
		}
	}
	if secondHeader.Counts.AutoRegistered != 2 || secondHeader.Counts.OmittedLimit != 1 || secondHeader.Counts.Total != len(secondEntries) {
		t.Fatalf("retry counts = %+v; want 2 auto_registered + 1 omitted_limit (the .saker cursor dir is excluded)", secondHeader.Counts)
	}

	writeFile(t, filepath.Join(f.work, "d.txt"), "d.txt-body-UNIQUE")
	out3 := second.Settle(f.run.ID, f.in.ID, f.cases, f.work, f.run.StartedAt.Add(-time.Second))
	if out3.PersistedEvidence != 0 || len(f.st.Evidence()) != 2 {
		t.Fatalf("retry with a new file exceeded the recorded per-run limit: persisted=%d evidence=%d", out3.PersistedEvidence, len(f.st.Evidence()))
	}
	thirdHeader, thirdEntries, _ := f.readManifest(t, f.run.ID)
	if thirdHeader.EffectiveLimit != 2 {
		t.Fatalf("third header limit = %d, want recorded 2", thirdHeader.EffectiveLimit)
	}
	thirdByPath := autoEvidenceEntriesByPath(thirdEntries)
	if thirdByPath["d.txt"].Disposition != model.AutoEvidenceOmittedLimit {
		t.Fatalf("d.txt disposition = %q, want omitted_limit", thirdByPath["d.txt"].Disposition)
	}
	if thirdHeader.Counts.AutoRegistered != 2 || thirdHeader.Counts.OmittedLimit != 2 {
		t.Fatalf("third counts = %+v, want 2 auto_registered + 2 omitted_limit", thirdHeader.Counts)
	}
}

func TestAutoEvidenceRetryWithoutPriorManifestStillConsumesBudgetFromLedger(t *testing.T) {
	f := newAutoEvidenceFixture(t)
	for _, name := range []string{"a.txt", "b.txt", "c.txt"} {
		writeFile(t, filepath.Join(f.work, name), name+"-body-UNIQUE")
	}
	if err := os.WriteFile(filepath.Join(f.root, "runs"), []byte("block the runs directory"), 0o644); err != nil {
		t.Fatal(err)
	}
	first := &Ingestor{Store: f.st, MaxEvidence: 2}
	out := first.Settle(f.run.ID, f.in.ID, f.cases, f.work, f.run.StartedAt.Add(-time.Second))
	if out.AutoEvidence == nil || out.AutoEvidence.ManifestError == "" || out.PersistedEvidence != 2 {
		t.Fatalf("first settle = %+v", out)
	}
	if _, err := os.Stat(f.manifestPath(f.run.ID)); err == nil {
		t.Fatal("manifest unexpectedly exists while runs is blocked")
	}
	if err := os.Remove(filepath.Join(f.root, "runs")); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(f.work, "d.txt"), "d.txt-body-UNIQUE")

	retry := &Ingestor{Store: f.st, MaxEvidence: 5, EvidenceLimitSource: model.EvidenceLimitSourceInstance}
	out2 := retry.Settle(f.run.ID, f.in.ID, f.cases, f.work, f.run.StartedAt.Add(-time.Second))
	if out2.PersistedEvidence != 0 || len(f.st.Evidence()) != 2 {
		t.Fatalf("retry without a prior manifest re-registered evidence: persisted=%d evidence=%d", out2.PersistedEvidence, len(f.st.Evidence()))
	}
	if out2.AutoEvidence == nil || out2.AutoEvidence.EffectiveLimit != 2 {
		t.Fatalf("retry limit = %+v, want recorded 2", out2.AutoEvidence)
	}
	header, entries, _ := f.readManifest(t, f.run.ID)
	if header.EffectiveLimit != 2 {
		t.Fatalf("retry header limit = %d, want 2", header.EffectiveLimit)
	}
	byPath := autoEvidenceEntriesByPath(entries)
	for path, disposition := range map[string]string{
		"a.txt": model.AutoEvidenceAutoRegistered,
		"b.txt": model.AutoEvidenceAutoRegistered,
		"c.txt": model.AutoEvidenceOmittedLimit,
		"d.txt": model.AutoEvidenceOmittedLimit,
	} {
		if byPath[path].Disposition != disposition {
			t.Fatalf("retry %s disposition = %q, want %q", path, byPath[path].Disposition, disposition)
		}
	}
	if header.Counts.AutoRegistered != 2 || header.Counts.OmittedLimit != 2 {
		t.Fatalf("retry counts = %+v, want 2 auto_registered + 2 omitted_limit", header.Counts)
	}
}

func TestAutoEvidenceOldRunWithoutRecordedLimitFallsBackToGivenEffectiveLimit(t *testing.T) {
	f := newAutoEvidenceFixture(t)
	for _, name := range []string{"a.txt", "b.txt", "c.txt"} {
		writeFile(t, filepath.Join(f.work, name), name+"-body-UNIQUE")
	}
	if err := f.st.RecordRunIngest(f.run.ID, model.IngestOutcome{Status: model.IngestPartial}); err != nil {
		t.Fatal(err)
	}
	g := &Ingestor{Store: f.st, MaxEvidence: 2, EvidenceLimitSource: model.EvidenceLimitSourceProject}
	out := g.Settle(f.run.ID, f.in.ID, f.cases, f.work, f.run.StartedAt.Add(-time.Second))
	if out.AutoEvidence == nil || out.AutoEvidence.EffectiveLimit != 2 || out.AutoEvidence.LimitSource != model.EvidenceLimitSourceProject {
		t.Fatalf("old run summary = %+v, want fallback 2/project", out.AutoEvidence)
	}
	if out.PersistedEvidence != 2 {
		t.Fatalf("old run fallback persisted %d, want 2", out.PersistedEvidence)
	}
	header, entries, _ := f.readManifest(t, f.run.ID)
	if header.EffectiveLimit != 2 || header.LimitSource != model.EvidenceLimitSourceProject {
		t.Fatalf("old run header = %+v, want 2/project", header)
	}
	byPath := autoEvidenceEntriesByPath(entries)
	if byPath["a.txt"].Disposition != model.AutoEvidenceAutoRegistered || byPath["b.txt"].Disposition != model.AutoEvidenceAutoRegistered || byPath["c.txt"].Disposition != model.AutoEvidenceOmittedLimit {
		t.Fatalf("old run fallback dispositions = %+v", byPath)
	}
}

func TestAutoEvidenceBudgetIsPerRunNotPerIntent(t *testing.T) {
	f := newAutoEvidenceFixture(t)
	for _, name := range []string{"a.txt", "b.txt", "c.txt"} {
		writeFile(t, filepath.Join(f.work, name), name+"-body-UNIQUE")
	}
	first := &Ingestor{Store: f.st, MaxEvidence: 2}
	out := first.Settle(f.run.ID, f.in.ID, f.cases, f.work, f.run.StartedAt.Add(-time.Second))
	if out.PersistedEvidence != 2 || len(f.st.Evidence()) != 2 {
		t.Fatalf("first run persisted %d/%d, want 2", out.PersistedEvidence, len(f.st.Evidence()))
	}

	writeFile(t, filepath.Join(f.work, "d.txt"), "d.txt-body-UNIQUE")
	secondRun, err := f.st.AddRun(model.Run{IntentID: f.in.ID, Node: "local"})
	if err != nil {
		t.Fatal(err)
	}
	second := &Ingestor{Store: f.st, MaxEvidence: 2}
	out2 := second.Settle(secondRun.ID, f.in.ID, f.cases, f.work, secondRun.StartedAt.Add(-time.Second))
	if out2.PersistedEvidence != 2 || len(f.st.Evidence()) != 4 {
		t.Fatalf("second run persisted %d / evidence=%d, want 2 new (per-run budget, not per-intent)", out2.PersistedEvidence, len(f.st.Evidence()))
	}
	header, entries, _ := f.readManifest(t, secondRun.ID)
	byPath := autoEvidenceEntriesByPath(entries)
	for path, disposition := range map[string]string{
		"a.txt": model.AutoEvidenceDuplicateDigest,
		"b.txt": model.AutoEvidenceDuplicateDigest,
		"c.txt": model.AutoEvidenceAutoRegistered,
		"d.txt": model.AutoEvidenceAutoRegistered,
	} {
		if byPath[path].Disposition != disposition {
			t.Fatalf("second run %s disposition = %q, want %q", path, byPath[path].Disposition, disposition)
		}
	}
	if header.EffectiveLimit != 2 || header.Counts.AutoRegistered != 2 || header.Counts.DuplicateDigest != 2 {
		t.Fatalf("second run header = %+v", header)
	}
}

func liveDeclaredEvidence(t *testing.T, f *autoEvidenceFixture, ing *Ingestor, declID, file string) (string, string) {
	t.Helper()
	raw, err := json.Marshal([]string{file})
	if err != nil {
		t.Fatal(err)
	}
	res, _, evidenceIDs, err := ing.DeclareStructured(f.run.ID, f.in.ID, f.cases, f.work, DeclaredFact{
		Kind: "note", Title: "live " + declID, DeclarationID: declID,
		DeclaredByRun: f.run.ID, EvidenceRaw: raw,
	})
	if err != nil {
		t.Fatalf("live declaration %s: %v", declID, err)
	}
	if res.FactID == "" || len(evidenceIDs) != 1 {
		t.Fatalf("live declaration %s = %+v evidence=%v", declID, res, evidenceIDs)
	}
	return res.FactID, evidenceIDs[0]
}

func TestAutoEvidenceLiveDeclaredEvidenceDoesNotConsumeBudgetOrGetAutoLabel(t *testing.T) {
	f := newAutoEvidenceFixture(t)
	for _, name := range []string{"live.txt", "a.txt", "b.txt"} {
		writeFile(t, filepath.Join(f.work, name), name+"-body-UNIQUE")
	}
	ing := &Ingestor{Store: f.st}
	_, liveEvidenceID := liveDeclaredEvidence(t, f, ing, "live-1", "live.txt")

	g := &Ingestor{Store: f.st, MaxEvidence: 2, EvidenceLimitSource: model.EvidenceLimitSourceProject}
	out := g.Settle(f.run.ID, f.in.ID, f.cases, f.work, f.run.StartedAt.Add(-time.Second))
	if !out.Committed {
		t.Fatalf("settle = %+v", out)
	}
	if len(f.st.Evidence()) != 3 {
		t.Fatalf("evidence = %d, want 3 (explicit + 2 auto)", len(f.st.Evidence()))
	}
	header, entries, _ := f.readManifest(t, f.run.ID)
	byPath := autoEvidenceEntriesByPath(entries)
	if byPath["live.txt"].Disposition != model.AutoEvidenceDeclared || byPath["live.txt"].EvidenceID != liveEvidenceID {
		t.Fatalf("live.txt entry = %+v, want declared %s", byPath["live.txt"], liveEvidenceID)
	}
	for _, name := range []string{"a.txt", "b.txt"} {
		if byPath[name].Disposition != model.AutoEvidenceAutoRegistered || byPath[name].EvidenceID == "" {
			t.Fatalf("%s entry = %+v, want auto_registered", name, byPath[name])
		}
	}
	if header.Counts.Declared != 1 || header.Counts.AutoRegistered != 2 || header.Counts.OmittedLimit != 0 {
		t.Fatalf("counts = %+v, want declared 1 / auto 2 / omitted 0", header.Counts)
	}
}

func TestAutoEvidenceLiveDeclaredSameDigestKeepsPerPathEvidenceID(t *testing.T) {
	f := newAutoEvidenceFixture(t)
	writeFile(t, filepath.Join(f.work, "x.txt"), "same-body-UNIQUE")
	writeFile(t, filepath.Join(f.work, "y.txt"), "same-body-UNIQUE")
	ing := &Ingestor{Store: f.st}
	_, evX := liveDeclaredEvidence(t, f, ing, "live-x", "x.txt")
	_, evY := liveDeclaredEvidence(t, f, ing, "live-y", "y.txt")
	if evX == evY {
		t.Fatalf("same-content declarations shared evidence id %s", evX)
	}

	out := (&Ingestor{Store: f.st, MaxEvidence: 2}).Settle(f.run.ID, f.in.ID, f.cases, f.work, f.run.StartedAt.Add(-time.Second))
	if !out.Committed {
		t.Fatalf("settle = %+v", out)
	}
	header, entries, _ := f.readManifest(t, f.run.ID)
	byPath := autoEvidenceEntriesByPath(entries)
	if byPath["x.txt"].Disposition != model.AutoEvidenceDeclared || byPath["x.txt"].EvidenceID != evX {
		t.Fatalf("x.txt entry = %+v, want declared %s", byPath["x.txt"], evX)
	}
	if byPath["y.txt"].Disposition != model.AutoEvidenceDeclared || byPath["y.txt"].EvidenceID != evY {
		t.Fatalf("y.txt entry = %+v, want declared %s", byPath["y.txt"], evY)
	}
	if header.Counts.Declared != 2 || header.Counts.AutoRegistered != 0 {
		t.Fatalf("counts = %+v, want declared 2 / auto 0", header.Counts)
	}
}
