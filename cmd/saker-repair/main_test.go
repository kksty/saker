package main

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/kksty/saker/internal/ledger"
	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/store"
)

func TestRunRejectsUnsafeArguments(t *testing.T) {
	dir := t.TempDir()
	for _, tc := range []struct {
		name string
		args []string
	}{
		{"no flags", nil},
		{"relative project", []string{"--project", "data/projects/p1", "--intent", "in_1"}},
		{"missing intent", []string{"--project", dir, "--intent", ""}},
		{"intent path", []string{"--project", dir, "--intent", "in_1/raw"}},
		{"dot intent", []string{"--project", dir, "--intent", "."}},
		{"dotdot intent", []string{"--project", dir, "--intent", ".."}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var out bytes.Buffer
			err := run(tc.args, &out)
			if err == nil || !strings.Contains(err.Error(), "必须提供 --project 和精确的 --intent") {
				t.Fatalf("run(%v) = %v, want the argument error", tc.args, err)
			}
			if out.Len() != 0 {
				t.Fatalf("rejected run printed a plan: %q", out.String())
			}
		})
	}
}

func TestRunRequiresLedgerSnapshot(t *testing.T) {
	dir := t.TempDir()
	writeManifest(t, dir, map[string]any{"id": "p1", "name": "fixture", "paused": true})
	var out bytes.Buffer
	if err := run([]string{"--project", dir, "--intent", "in_1"}, &out); err == nil {
		t.Fatal("a paused project without its ledger must not plan a repair")
	}
}

func TestRunRefusesProjectThatIsNotPaused(t *testing.T) {
	dir := t.TempDir()
	writeManifest(t, dir, map[string]any{"id": "p1", "name": "fixture", "paused": false})
	var out bytes.Buffer
	err := run([]string{"--project", dir, "--intent", "in_1"}, &out)
	if err == nil || !strings.Contains(err.Error(), "项目必须暂停") {
		t.Fatalf("run = %v, want the paused-project refusal", err)
	}
}

func TestRunPreviewsPlanAndRefusesEmptyCommit(t *testing.T) {
	dir := t.TempDir()
	writeManifest(t, dir, map[string]any{"id": "p1", "name": "fixture", "paused": true})
	intentID := seedLedger(t, filepath.Join(dir, "ledger.sqlite"))
	work := filepath.Join(dir, "cases", intentID)
	if err := os.MkdirAll(filepath.Join(work, ledger.HandoffDir), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(work, ledger.HandoffDir, ledger.HandoffFile), nil, 0o600); err != nil {
		t.Fatal(err)
	}

	var out bytes.Buffer
	if err := run([]string{"--project", dir, "--intent", intentID}, &out); err != nil {
		t.Fatalf("preview: %v", err)
	}
	var plan ledger.CursorRepair
	if err := json.Unmarshal(out.Bytes(), &plan); err != nil {
		t.Fatalf("preview is not a plan: %v %s", err, out.String())
	}
	if plan.Before != 0 || plan.Through != 0 || len(plan.Problems) != 0 {
		t.Fatalf("unexpected empty plan: %+v", plan)
	}

	if err := run([]string{"--project", dir, "--intent", intentID, "--commit"}, &bytes.Buffer{}); err == nil || !strings.Contains(err.Error(), "没有待修复游标") {
		t.Fatalf("commit = %v, want the empty-cursor refusal", err)
	}
}

func TestRunRefusesUnknownIntent(t *testing.T) {
	dir := t.TempDir()
	writeManifest(t, dir, map[string]any{"id": "p1", "name": "fixture", "paused": true})
	seedLedger(t, filepath.Join(dir, "ledger.sqlite"))
	err := run([]string{"--project", dir, "--intent", "in_missing"}, &bytes.Buffer{})
	if err == nil || !strings.Contains(err.Error(), "项目中没有意图") {
		t.Fatalf("run = %v, want the unknown-intent refusal", err)
	}
}

func TestCursorPreviewLocatesFailedFactAfterPartialSettlement(t *testing.T) {
	dir := t.TempDir()
	writeManifest(t, dir, map[string]any{"id": "p1", "name": "fixture", "paused": true})
	path := filepath.Join(dir, "ledger.sqlite")
	intentID := seedLedger(t, path)
	st, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	caseRoot := filepath.Join(dir, "cases")
	work := filepath.Join(caseRoot, intentID)
	handoff := filepath.Join(work, ledger.HandoffDir)
	if err := os.MkdirAll(handoff, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(work, "proof.txt"), []byte("fixture evidence"), 0o600); err != nil {
		t.Fatal(err)
	}
	first := `{"declaration_id":"kept","kind":"note","title":"observation with evidence","evidence":["proof.txt"]}` + "\n"
	second := `{"declaration_id":"missing","kind":"note","title":"uncommitted observation"}` + "\n"
	if err := os.WriteFile(filepath.Join(handoff, ledger.HandoffFile), []byte(first+second), 0o600); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	_, err = db.Exec(`CREATE TRIGGER fail_fixture_fact BEFORE INSERT ON objects
		WHEN NEW.kind = 'fact' AND instr(CAST(NEW.payload AS TEXT), '"declaration_id":"missing"') > 0
		BEGIN SELECT RAISE(ABORT,'fixture write failure'); END`)
	if err != nil {
		t.Fatal(err)
	}
	(&ledger.Ingestor{Store: st}).OnFinish("fixture-run", intentID, caseRoot, work, time.Now().Add(time.Hour))
	before, err := store.ReadSnapshot(path)
	if err != nil {
		t.Fatal(err)
	}

	var out bytes.Buffer
	if err := run([]string{"--project", dir, "--intent", intentID}, &out); err != nil {
		t.Fatal(err)
	}
	var plan ledger.CursorRepair
	if err := json.Unmarshal(out.Bytes(), &plan); err != nil {
		t.Fatal(err)
	}
	if plan.Persisted != 1 || plan.Matched != 1 || plan.Before != 0 || plan.Through != int64(len(first)+len(second)) || len(plan.Pending) != 1 {
		t.Fatalf("incorrect partial batch: %+v", plan)
	}
	pending := plan.Pending[0]
	wantLocation := fmt.Sprintf(".saker/facts.jsonl#bytes=%d-%d", len(first), len(first)+len(second))
	if pending.DeclarationID != "missing" || pending.Location != wantLocation || len(pending.Reasons) != 1 || !strings.Contains(pending.Reasons[0], "匹配 0") {
		t.Fatalf("incorrect pending declaration: %+v", pending)
	}
	if _, err := os.Stat(filepath.Join(handoff, ledger.HandoffOffset)); !os.IsNotExist(err) {
		t.Fatalf("preview wrote a cursor: %v", err)
	}
	after, err := store.ReadSnapshot(path)
	if err != nil || !reflect.DeepEqual(before, after) {
		t.Fatalf("preview changed the ledger: %v", err)
	}
}

func TestIngestRepairReplaysOnlyTheUncommittedBatch(t *testing.T) {
	dir := t.TempDir()
	writeManifest(t, dir, map[string]any{"id": "p1", "name": "fixture", "paused": true})
	path := filepath.Join(dir, "ledger.sqlite")
	st, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	in, err := st.CreateIntent(model.Intent{Title: "收口失败"})
	if err != nil {
		t.Fatal(err)
	}
	dispatchedRun, err := st.AddRun(model.Run{IntentID: in.ID, Node: "local"})
	if err != nil {
		t.Fatal(err)
	}
	caseRoot := filepath.Join(dir, "cases")
	work := filepath.Join(caseRoot, in.ID)
	if err := os.MkdirAll(filepath.Join(work, ledger.HandoffDir), 0o700); err != nil {
		t.Fatal(err)
	}
	first := `{"declaration_id":"kept","kind":"note","title":"已写入"}` + "\n"
	second := `{"declaration_id":"blocked","kind":"note","title":"待补写"}` + "\n"
	if err := os.WriteFile(filepath.Join(work, ledger.HandoffDir, ledger.HandoffFile), []byte(first+second), 0o600); err != nil {
		t.Fatal(err)
	}
	raw, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := raw.Exec(`CREATE TRIGGER fail_blocked_fact BEFORE INSERT ON objects
		WHEN NEW.kind = 'fact' AND instr(CAST(NEW.payload AS TEXT), '"declaration_id":"blocked"') > 0
		BEGIN SELECT RAISE(ABORT,'fixture write failure'); END`); err != nil {
		t.Fatal(err)
	}
	outcome := (&ledger.Ingestor{Store: st, MaxEvidence: 200}).Settle(dispatchedRun.ID, in.ID, caseRoot, work, time.Now().Add(-time.Minute))
	if outcome.Committed || len(outcome.Pending) != 1 {
		t.Fatalf("seed settlement = %+v", outcome)
	}
	if _, err := raw.Exec("DROP TRIGGER fail_blocked_fact"); err != nil {
		t.Fatal(err)
	}
	raw.Close()
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}

	var preview bytes.Buffer
	if err := run([]string{"--project", dir, "--intent", in.ID, "--ingest"}, &preview); err != nil {
		t.Fatalf("preview: %v", err)
	}
	if !strings.Contains(preview.String(), dispatchedRun.ID) || !strings.Contains(preview.String(), `"blocked"`) {
		t.Fatalf("preview does not locate the pending run/declaration:\n%s", preview.String())
	}
	var committed bytes.Buffer
	if err := run([]string{"--project", dir, "--intent", in.ID, "--ingest", "--commit"}, &committed); err != nil {
		t.Fatalf("commit: %v", err)
	}
	if !strings.Contains(committed.String(), `"status": "settled"`) {
		t.Fatalf("commit outcome:\n%s", committed.String())
	}
	after, err := store.ReadSnapshot(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(after.Runs) != 1 {
		t.Fatalf("repair started another run: %+v", after.Runs)
	}
	var facts int
	for _, f := range after.Facts {
		if f.IntentID == in.ID {
			facts++
		}
	}
	if facts != 2 {
		t.Fatalf("facts after repair = %d, want 2", facts)
	}
	if after.Runs[0].Ingest == nil || !after.Runs[0].Ingest.Committed || after.Runs[0].Ingest.Status != model.IngestSettled {
		t.Fatalf("run ingest after repair = %+v", after.Runs[0].Ingest)
	}
	if consumed := ledger.Consumed(work); consumed != int64(len(first)+len(second)) {
		t.Fatalf("cursor after repair = %d", consumed)
	}
}

func writeManifest(t *testing.T, dir string, content map[string]any) {
	t.Helper()
	raw, err := json.Marshal(content)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "project.json"), raw, 0o600); err != nil {
		t.Fatal(err)
	}
}

func seedLedger(t *testing.T, path string) string {
	t.Helper()
	st, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	in, err := st.CreateIntent(model.Intent{Title: "fixture"})
	if err != nil {
		st.Close()
		t.Fatal(err)
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	return in.ID
}

func reclassifyPlanItem(t *testing.T, plan ledger.ServiceReclassifyPlan, factID string) ledger.ServiceReclassifyItem {
	t.Helper()
	for _, item := range plan.Items {
		if item.FactID == factID {
			return item
		}
	}
	t.Fatalf("plan has no item for fact %s", factID)
	return ledger.ServiceReclassifyItem{}
}

func TestReclassifyServiceDryRunPrintsPlanAndDoesNotWrite(t *testing.T) {
	dir := t.TempDir()
	writeManifest(t, dir, map[string]any{"id": "p1", "name": "fixture", "paused": true})
	path := filepath.Join(dir, "ledger.sqlite")
	st, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	auto, err := st.AddFact(model.Fact{
		IntentID: "in_1", Kind: "service", Title: "10.0.0.9:8080 管理端",
		AppliesTo: &model.FactScope{Kind: model.ScopeEndpoint, Value: "/admin"},
	})
	if err != nil {
		t.Fatal(err)
	}
	keep, err := st.AddFact(model.Fact{
		IntentID: "in_1", Kind: "service", Title: "10.0.0.5:443 TLS",
		AppliesTo: &model.FactScope{Kind: model.ScopeService, Value: "443"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	before, err := store.ReadSnapshot(path)
	if err != nil {
		t.Fatal(err)
	}

	var out bytes.Buffer
	if err := run([]string{"--project", dir, "--reclassify-service"}, &out); err != nil {
		t.Fatalf("dry-run: %v", err)
	}
	var plan ledger.ServiceReclassifyPlan
	if err := json.Unmarshal(out.Bytes(), &plan); err != nil {
		t.Fatalf("dry-run output is not a plan: %v\n%s", err, out.String())
	}
	if plan.Counts.Total != 2 || plan.Counts.Keep != 1 || plan.Counts.Reclassify != 1 || plan.Counts.Review != 0 {
		t.Fatalf("plan counts = %+v", plan.Counts)
	}
	if item := reclassifyPlanItem(t, plan, auto.ID); item.Action != ledger.ServiceReclassifyActionReclassify || item.ProposedKind != ledger.ServiceReclassifyProposedNote || item.Review || !strings.Contains(item.Reason, "kind=endpoint") {
		t.Fatalf("auto item = %+v", item)
	}
	if item := reclassifyPlanItem(t, plan, keep.ID); item.Action != ledger.ServiceReclassifyActionKeep || item.ProposedKind != "" || item.Review {
		t.Fatalf("keep item = %+v", item)
	}

	after, err := store.ReadSnapshot(path)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(before, after) {
		t.Fatal("dry-run changed the ledger")
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), "ledger-before-reclassify-") || entry.Name() == "migrations" {
			t.Fatalf("dry-run wrote backup or audit: %s", entry.Name())
		}
	}
}

type reclassifyCommitOutput struct {
	Committed            bool                           `json:"committed"`
	Counts               ledger.Counts                  `json:"counts"`
	Applied              []string                       `json:"applied"`
	Skipped              []ledger.ServiceReclassifyItem `json:"skipped"`
	Backup               string                         `json:"backup"`
	Audit                string                         `json:"audit"`
	AuditID              string                         `json:"audit_id"`
	PlaybooksToReconfirm []string                       `json:"playbooks_to_reconfirm"`
}

type reclassifyAuditOutput struct {
	At                   time.Time                      `json:"at"`
	Plan                 ledger.ServiceReclassifyPlan   `json:"plan"`
	Decisions            map[string]string              `json:"decisions"`
	IncludeReview        bool                           `json:"include_review"`
	Applied              []string                       `json:"applied"`
	Skipped              []ledger.ServiceReclassifyItem `json:"skipped"`
	Backup               string                         `json:"backup"`
	PlaybooksToReconfirm []string                       `json:"playbooks_to_reconfirm"`
}

func readReclassifyAudit(t *testing.T, path string) reclassifyAuditOutput {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read audit %s: %v", path, err)
	}
	var out reclassifyAuditOutput
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("decode audit %s: %v\n%s", path, err, raw)
	}
	return out
}

func TestReclassifyServiceCommitBacksUpAuditsAndSkipsReviewByDefault(t *testing.T) {
	dir := t.TempDir()
	writeManifest(t, dir, map[string]any{"id": "p1", "name": "fixture", "paused": true})
	path := filepath.Join(dir, "ledger.sqlite")
	st, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	auto, err := st.AddFact(model.Fact{
		IntentID: "in_1", Kind: "service", Title: "10.0.0.9:8080 管理端",
		AppliesTo: &model.FactScope{Kind: model.ScopeEndpoint, Value: "/admin"},
	})
	if err != nil {
		t.Fatal(err)
	}
	reviewed, err := st.AddFact(model.Fact{
		IntentID: "in_1", Kind: "service", Title: "根路径统一拒绝", Summary: "端点行为",
		AppliesTo: &model.FactScope{Kind: model.ScopeService, Value: "443"},
		Tags:      []string{"result:200"},
	})
	if err != nil {
		t.Fatal(err)
	}
	keepHost, err := st.AddFact(model.Fact{
		IntentID: "in_1", Kind: "service", Title: "10.0.0.5:443 TLS",
		AppliesTo: &model.FactScope{Kind: model.ScopeHost, Value: "10.0.0.5"},
	})
	if err != nil {
		t.Fatal(err)
	}
	book, _, err := st.UpsertPlaybook(model.Playbook{
		Title: "来源打法", When: "当服务根路径被统一拒绝", Doc: "记录来源事实",
		Origin: model.PlaybookFromExecutor, FromFactIDs: []string{reviewed.ID},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}

	var first bytes.Buffer
	if err := run([]string{"--project", dir, "--reclassify-service", "--commit"}, &first); err != nil {
		t.Fatalf("commit: %v\n%s", err, first.String())
	}
	var firstOut reclassifyCommitOutput
	if err := json.Unmarshal(first.Bytes(), &firstOut); err != nil {
		t.Fatalf("decode commit: %v\n%s", err, first.String())
	}
	if !firstOut.Committed || firstOut.Counts.Total != 3 || firstOut.Counts.Keep != 1 || firstOut.Counts.Reclassify != 2 || firstOut.Counts.Review != 1 || firstOut.Counts.PlaybooksAffected != 1 {
		t.Fatalf("commit output = %+v", firstOut)
	}
	if !reflect.DeepEqual(firstOut.Applied, []string{auto.ID}) {
		t.Fatalf("default commit applied = %v, want [%s]", firstOut.Applied, auto.ID)
	}
	if len(firstOut.Skipped) != 1 || firstOut.Skipped[0].FactID != reviewed.ID {
		t.Fatalf("default commit skipped = %+v, want review item %s", firstOut.Skipped, reviewed.ID)
	}
	if len(firstOut.PlaybooksToReconfirm) != 0 {
		t.Fatalf("default commit playbooks_to_reconfirm = %v, want none", firstOut.PlaybooksToReconfirm)
	}
	if firstOut.Backup == "" || firstOut.Audit == "" {
		t.Fatalf("commit did not report backup/audit: %+v", firstOut)
	}
	backupBefore, err := store.ReadSnapshot(firstOut.Backup)
	if err != nil {
		t.Fatalf("backup unreadable: %v", err)
	}
	if len(backupBefore.Facts) != 3 || backupBefore.Facts[0].Kind != "service" {
		t.Fatalf("backup does not preserve pre-commit ledger: %+v", backupBefore.Facts)
	}
	firstAudit := readReclassifyAudit(t, firstOut.Audit)
	if firstAudit.At.IsZero() || firstAudit.Backup != firstOut.Backup || firstAudit.IncludeReview {
		t.Fatalf("audit header = %+v", firstAudit)
	}
	if firstAudit.Plan.Counts != firstOut.Counts || len(firstAudit.Plan.Items) != 3 {
		t.Fatalf("audit plan = %+v", firstAudit.Plan)
	}
	if firstAudit.Decisions == nil || len(firstAudit.Decisions) != 0 {
		t.Fatalf("audit decisions = %+v, want empty object", firstAudit.Decisions)
	}
	if !reflect.DeepEqual(firstAudit.Applied, []string{auto.ID}) || len(firstAudit.Skipped) != 1 || firstAudit.Skipped[0].FactID != reviewed.ID {
		t.Fatalf("audit applied/skipped = %v / %+v", firstAudit.Applied, firstAudit.Skipped)
	}
	if len(firstAudit.PlaybooksToReconfirm) != 0 {
		t.Fatalf("audit playbooks_to_reconfirm = %v", firstAudit.PlaybooksToReconfirm)
	}
	assertReclassifyFacts(t, path, map[string]string{
		auto.ID: "note", reviewed.ID: "service", keepHost.ID: "service",
	})

	decisionsPath := filepath.Join(t.TempDir(), "decisions.json")
	decisionsRaw, err := json.Marshal(map[string]string{keepHost.ID: "host"})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(decisionsPath, decisionsRaw, 0o600); err != nil {
		t.Fatal(err)
	}
	var second bytes.Buffer
	if err := run([]string{"--project", dir, "--reclassify-service", "--include-review", "--decisions", decisionsPath, "--commit"}, &second); err != nil {
		t.Fatalf("include-review commit: %v\n%s", err, second.String())
	}
	var secondOut reclassifyCommitOutput
	if err := json.Unmarshal(second.Bytes(), &secondOut); err != nil {
		t.Fatalf("decode include-review commit: %v\n%s", err, second.String())
	}
	if !secondOut.Committed || secondOut.Counts.Total != 2 || secondOut.Counts.Keep != 1 || secondOut.Counts.Reclassify != 1 || secondOut.Counts.Review != 1 {
		t.Fatalf("second commit output = %+v", secondOut)
	}
	if !reflect.DeepEqual(secondOut.Applied, []string{reviewed.ID, keepHost.ID}) {
		t.Fatalf("include-review applied = %v, want [%s %s]", secondOut.Applied, reviewed.ID, keepHost.ID)
	}
	if len(secondOut.Skipped) != 0 {
		t.Fatalf("include-review skipped = %+v", secondOut.Skipped)
	}
	if !reflect.DeepEqual(secondOut.PlaybooksToReconfirm, []string{book.ID}) {
		t.Fatalf("playbooks_to_reconfirm = %v, want [%s]", secondOut.PlaybooksToReconfirm, book.ID)
	}
	if secondOut.Backup == "" || secondOut.Audit == "" || secondOut.Backup == firstOut.Backup || secondOut.Audit == firstOut.Audit {
		t.Fatalf("second commit backup/audit = %s / %s, want new files", secondOut.Backup, secondOut.Audit)
	}
	secondAudit := readReclassifyAudit(t, secondOut.Audit)
	if !secondAudit.IncludeReview || !reflect.DeepEqual(secondAudit.Decisions, map[string]string{keepHost.ID: "host"}) {
		t.Fatalf("second audit decisions = %+v include_review=%v", secondAudit.Decisions, secondAudit.IncludeReview)
	}
	if !reflect.DeepEqual(secondAudit.Applied, secondOut.Applied) || len(secondAudit.Skipped) != 0 || secondAudit.Backup != secondOut.Backup {
		t.Fatalf("second audit result = %+v", secondAudit)
	}
	if !reflect.DeepEqual(secondAudit.PlaybooksToReconfirm, []string{book.ID}) {
		t.Fatalf("second audit playbooks_to_reconfirm = %v", secondAudit.PlaybooksToReconfirm)
	}
	assertReclassifyFacts(t, path, map[string]string{
		auto.ID: "note", reviewed.ID: "note", keepHost.ID: "host",
	})
}

func assertReclassifyFacts(t *testing.T, path string, want map[string]string) {
	t.Helper()
	snap, err := store.ReadSnapshot(path)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, f := range snap.Facts {
		got[f.ID] = f.Kind
	}
	for id, kind := range want {
		if got[id] != kind {
			t.Fatalf("fact %s kind = %q, want %q (all=%v)", id, got[id], kind, got)
		}
	}
}

func TestRunRejectsReclassifyFlagCombinationsAndMissingPieces(t *testing.T) {
	dir := t.TempDir()
	writeManifest(t, dir, map[string]any{"id": "p1", "name": "fixture", "paused": true})
	seedLedger(t, filepath.Join(dir, "ledger.sqlite"))
	for _, tc := range []struct {
		name string
		args []string
		want string
	}{
		{"reclassify with ingest", []string{"--project", dir, "--reclassify-service", "--ingest"}, "--reclassify-service 不能与 --ingest"},
		{"reclassify with reconcile", []string{"--project", dir, "--reclassify-service", "--reconcile-playbooks"}, "--reclassify-service 不能与 --reconcile-playbooks"},
		{"include-review without reclassify", []string{"--project", dir, "--reconcile-playbooks", "--include-review"}, "--include-review 只能与 --reclassify-service"},
		{"decisions without reclassify", []string{"--project", dir, "--intent", "in_1", "--decisions", filepath.Join(dir, "d.json")}, "--decisions 只能与 --reclassify-service"},
		{"reclassify missing project", []string{"--reclassify-service"}, "绝对路径 --project"},
		{"reclassify relative project", []string{"--project", "relative/project", "--reclassify-service"}, "绝对路径 --project"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var out bytes.Buffer
			err := run(tc.args, &out)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("run(%v) = %v, want %q", tc.args, err, tc.want)
			}
			if out.Len() != 0 {
				t.Fatalf("rejected run wrote to stdout: %q", out.String())
			}
		})
	}

	unpaused := t.TempDir()
	writeManifest(t, unpaused, map[string]any{"id": "p2", "name": "fixture", "paused": false})
	seedLedger(t, filepath.Join(unpaused, "ledger.sqlite"))
	if err := run([]string{"--project", unpaused, "--reclassify-service"}, &bytes.Buffer{}); err == nil || !strings.Contains(err.Error(), "项目必须暂停") {
		t.Fatalf("unpaused project run = %v, want paused refusal", err)
	}

	missingLedger := t.TempDir()
	writeManifest(t, missingLedger, map[string]any{"id": "p3", "name": "fixture", "paused": true})
	if err := run([]string{"--project", missingLedger, "--reclassify-service"}, &bytes.Buffer{}); err == nil {
		t.Fatal("project without ledger must not plan a reclassify")
	}

	badDecisions := filepath.Join(t.TempDir(), "bad.json")
	if err := os.WriteFile(badDecisions, []byte(`["not","an","object"]`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := run([]string{"--project", dir, "--reclassify-service", "--decisions", badDecisions}, &bytes.Buffer{}); err == nil || !strings.Contains(err.Error(), "decisions 文件") {
		t.Fatalf("bad decisions run = %v, want decisions-file error", err)
	}
}

func TestReclassifyServiceCommitPreflightFailureWritesNoBackupAndNoLedgerChange(t *testing.T) {
	dir := t.TempDir()
	writeManifest(t, dir, map[string]any{"id": "p1", "name": "fixture", "paused": true})
	path := filepath.Join(dir, "ledger.sqlite")
	st, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	badHost, err := st.AddFact(model.Fact{
		IntentID: "in_1", Kind: "service", Title: "根路径统一拒绝",
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.AddFact(model.Fact{
		IntentID: "in_1", Kind: "service", Title: "10.0.0.2:80 HTTP",
		AppliesTo: &model.FactScope{Kind: model.ScopeEndpoint, Value: "/b"},
	}); err != nil {
		t.Fatal(err)
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	before, err := store.ReadSnapshot(path)
	if err != nil {
		t.Fatal(err)
	}
	decisionsPath := filepath.Join(t.TempDir(), "decisions.json")
	raw, err := json.Marshal(map[string]string{badHost.ID: "host"})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(decisionsPath, raw, 0o600); err != nil {
		t.Fatal(err)
	}

	var out bytes.Buffer
	err = run([]string{"--project", dir, "--reclassify-service", "--decisions", decisionsPath, "--commit"}, &out)
	if err == nil || !strings.Contains(err.Error(), "不能改为 host") {
		t.Fatalf("commit = %v, want host-shape preflight refusal", err)
	}
	if out.Len() != 0 {
		t.Fatalf("failed commit wrote stdout: %q", out.String())
	}
	after, err := store.ReadSnapshot(path)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(before, after) {
		t.Fatal("preflight failure changed the ledger")
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), "ledger-before-reclassify-") || entry.Name() == "migrations" {
			t.Fatalf("preflight failure wrote backup or audit: %s", entry.Name())
		}
	}
}

func TestReclassifyServiceAuditCanBeReexportedFromLedger(t *testing.T) {
	dir := t.TempDir()
	writeManifest(t, dir, map[string]any{"id": "p1", "name": "fixture", "paused": true})
	path := filepath.Join(dir, "ledger.sqlite")
	st, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	fact, err := st.AddFact(model.Fact{
		IntentID: "in_1", Kind: "service", Title: "10.0.0.9:8080 管理端",
		AppliesTo: &model.FactScope{Kind: model.ScopeEndpoint, Value: "/admin"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	var first bytes.Buffer
	if err := run([]string{"--project", dir, "--reclassify-service", "--commit"}, &first); err != nil {
		t.Fatalf("commit: %v\n%s", err, first.String())
	}
	var out reclassifyCommitOutput
	if err := json.Unmarshal(first.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if out.AuditID == "" || len(out.Applied) != 1 || out.Applied[0] != fact.ID {
		t.Fatalf("commit output missing ledger audit id: %+v", out)
	}
	if err := os.Remove(out.Audit); err != nil {
		t.Fatal(err)
	}
	var exported bytes.Buffer
	if err := run([]string{"--project", dir, "--export-migration-audit", out.AuditID}, &exported); err != nil {
		t.Fatalf("re-export audit: %v\n%s", err, exported.String())
	}
	var exportedOut struct {
		Audit string `json:"audit"`
		ID    string `json:"id"`
	}
	if err := json.Unmarshal(exported.Bytes(), &exportedOut); err != nil {
		t.Fatal(err)
	}
	if exportedOut.ID != out.AuditID || exportedOut.Audit == "" {
		t.Fatalf("re-export output = %+v", exportedOut)
	}
	reAudit := readReclassifyAudit(t, exportedOut.Audit)
	if !reflect.DeepEqual(reAudit.Applied, []string{fact.ID}) || reAudit.Backup != out.Backup {
		t.Fatalf("re-exported audit = %+v", reAudit)
	}
	var latest bytes.Buffer
	if err := run([]string{"--project", dir, "--export-migration-audit", "latest"}, &latest); err != nil {
		t.Fatalf("export latest audit: %v", err)
	}
	if !strings.Contains(latest.String(), out.AuditID) {
		t.Fatalf("latest export did not report audit id %s: %s", out.AuditID, latest.String())
	}
}

func TestRepairHostTitlesPreviewsCommitsAndRewritesOnlyUnambiguousFormats(t *testing.T) {
	dir := t.TempDir()
	writeManifest(t, dir, map[string]any{"id": "p1", "name": "fixture", "paused": true})
	path := filepath.Join(dir, "ledger.sqlite")
	st, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	auto, err := st.AddFact(model.Fact{Kind: "host", Title: "10.0.0.5(Ubuntu)"})
	if err != nil {
		t.Fatal(err)
	}
	review, err := st.AddFact(model.Fact{Kind: "host", Title: "10.0.0.8,10.0.0.9"})
	if err != nil {
		t.Fatal(err)
	}
	keep, err := st.AddFact(model.Fact{Kind: "host", Title: "10.0.0.5 (Ubuntu)"})
	if err != nil {
		t.Fatal(err)
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	before, err := store.ReadSnapshot(path)
	if err != nil {
		t.Fatal(err)
	}
	var preview bytes.Buffer
	if err := run([]string{"--project", dir, "--repair-host-titles"}, &preview); err != nil {
		t.Fatalf("preview: %v\n%s", err, preview.String())
	}
	var plan ledger.HostTitleRepairPlan
	if err := json.Unmarshal(preview.Bytes(), &plan); err != nil {
		t.Fatal(err)
	}
	if plan.Counts.Total != 3 || plan.Counts.Keep != 1 || plan.Counts.Repair != 1 || plan.Counts.Review != 1 {
		t.Fatalf("plan counts = %+v", plan.Counts)
	}
	afterPreview, err := store.ReadSnapshot(path)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(before, afterPreview) {
		t.Fatal("host preview changed the ledger")
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), "ledger-before-host-repair-") || entry.Name() == "migrations" {
			t.Fatalf("host preview wrote backup or audit: %s", entry.Name())
		}
	}

	var committed bytes.Buffer
	if err := run([]string{"--project", dir, "--repair-host-titles", "--commit"}, &committed); err != nil {
		t.Fatalf("commit: %v\n%s", err, committed.String())
	}
	var out hostTitleRepairCommitResult
	if err := json.Unmarshal(committed.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if !out.Committed || len(out.Applied) != 1 || out.Applied[0].FactID != auto.ID || out.AuditID == "" || out.Backup == "" || out.Audit == "" {
		t.Fatalf("commit output = %+v", out)
	}
	if len(out.Skipped) != 1 || out.Skipped[0].FactID != review.ID {
		t.Fatalf("commit skipped = %+v", out.Skipped)
	}
	snap, err := store.ReadSnapshot(path)
	if err != nil {
		t.Fatal(err)
	}
	facts := map[string]model.Fact{}
	for _, fact := range snap.Facts {
		facts[fact.ID] = fact
	}
	if got := facts[auto.ID]; got.Title != "10.0.0.5 (Ubuntu)" || got.ClaimVersion != auto.ClaimVersion {
		t.Fatalf("auto fact after commit = %+v", got)
	}
	if got := facts[review.ID]; got.Title != review.Title {
		t.Fatalf("review fact changed: %+v", got)
	}
	if got := facts[keep.ID]; got.Title != keep.Title {
		t.Fatalf("keep fact changed: %+v", got)
	}
	backup, err := store.ReadSnapshot(out.Backup)
	if err != nil {
		t.Fatal(err)
	}
	foundOriginal := false
	for _, fact := range backup.Facts {
		if fact.ID == auto.ID && fact.Title == "10.0.0.5(Ubuntu)" {
			foundOriginal = true
		}
	}
	if !foundOriginal {
		t.Fatalf("backup did not preserve the original title: %+v", backup.Facts)
	}
	rawAudit, err := os.ReadFile(out.Audit)
	if err != nil {
		t.Fatal(err)
	}
	var auditOut ledger.HostTitleRepairAudit
	if err := json.Unmarshal(rawAudit, &auditOut); err != nil {
		t.Fatal(err)
	}
	if auditOut.ID != out.AuditID || auditOut.Backup != out.Backup || len(auditOut.Applied) != 1 ||
		auditOut.Applied[0].OriginalTitle != "10.0.0.5(Ubuntu)" || auditOut.Applied[0].RepairedTitle != "10.0.0.5 (Ubuntu)" {
		t.Fatalf("audit = %+v", auditOut)
	}
	// The external JSON is only a copy: removing it must not remove the audit
	// stored with the transaction, and the export command rebuilds it.
	if err := os.Remove(out.Audit); err != nil {
		t.Fatal(err)
	}
	var exported bytes.Buffer
	if err := run([]string{"--project", dir, "--export-migration-audit", out.AuditID}, &exported); err != nil {
		t.Fatalf("re-export host audit: %v\n%s", err, exported.String())
	}
	var exportedOut struct {
		Audit string `json:"audit"`
		ID    string `json:"id"`
	}
	if err := json.Unmarshal(exported.Bytes(), &exportedOut); err != nil {
		t.Fatal(err)
	}
	if exportedOut.ID != out.AuditID {
		t.Fatalf("re-export output = %+v", exportedOut)
	}
	rawReexported, err := os.ReadFile(exportedOut.Audit)
	if err != nil {
		t.Fatalf("re-exported host audit not written at the reported path: %v", err)
	}
	var reexported ledger.HostTitleRepairAudit
	if err := json.Unmarshal(rawReexported, &reexported); err != nil || reexported.ID != out.AuditID || len(reexported.Applied) != 1 {
		t.Fatalf("re-exported host audit = %+v err=%v", reexported, err)
	}
}
