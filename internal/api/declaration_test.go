package api

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/kksty/saker/internal/collab"
	"github.com/kksty/saker/internal/executor"
	"github.com/kksty/saker/internal/ledger"
	"github.com/kksty/saker/internal/model"
)

type declarationFixture struct {
	server *Server
	intent model.Intent
	run    model.Run
	id     collab.Identity
	work   string
}

func newDeclarationFixture(t *testing.T) *declarationFixture {
	t.Helper()
	s, p := newBindingServer(t)
	s.Collab = collab.NewRegistry(time.Hour)
	in, err := p.Store.CreateIntent(model.Intent{Title: "结构化声明"})
	if err != nil {
		t.Fatal(err)
	}
	in, run, err := p.Store.StartIntentRun(in.ID, "local", "", model.Run{SessionID: "sess-root", Node: "local"})
	if err != nil {
		t.Fatal(err)
	}
	work := filepath.Join(p.CaseDir, in.ID)
	if err := os.MkdirAll(work, 0o755); err != nil {
		t.Fatal(err)
	}
	path := writeJournalFile(t, s.DataDir, run.ID,
		executor.Event{Kind: executor.KindSession, SessionID: "sess-root", V: executor.JournalSchemaVersion},
		executor.Event{Kind: executor.KindTurnStart, SessionID: "sess-root", TurnID: "turn-1", V: executor.JournalSchemaVersion},
		executor.Event{Kind: executor.KindToolCall, SessionID: "sess-root", TurnID: "turn-1", CallID: "call-1", Tool: "bash", V: executor.JournalSchemaVersion},
	)
	run, err = p.Store.UpdateRun(run.ID, func(r *model.Run) { r.LogPath = path })
	if err != nil {
		t.Fatal(err)
	}
	id, err := s.Collab.Issue(collab.Identity{
		ProjectID: p.ID, ParticipantID: collab.ParticipantID(in.ID),
		IntentID: in.ID, RunID: run.ID, Generation: in.Attempts,
	})
	if err != nil {
		t.Fatal(err)
	}
	return &declarationFixture{server: s, intent: in, run: run, id: id, work: work}
}

func (f *declarationFixture) post(t *testing.T, body map[string]any) *httptest.ResponseRecorder {
	t.Helper()
	raw, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, "/api/declarations", bytes.NewReader(raw))
	req = req.WithContext(WithIdentity(req.Context(), f.id))
	rec := httptest.NewRecorder()
	f.server.AgentHandler().ServeHTTP(rec, req)
	return rec
}

func (f *declarationFixture) declare(t *testing.T, extra map[string]any) map[string]any {
	t.Helper()
	body := map[string]any{
		"session_id": "sess-root", "turn_id": "turn-1", "call_id": "call-1",
		"declaration_id": "decl-1", "kind": "vuln", "title": "SQL 注入",
		"summary": "id 参数可注入", "confidence": "observed", "proof": "dynamic",
	}
	for key, value := range extra {
		body[key] = value
	}
	rec := f.post(t, body)
	if rec.Code != http.StatusOK {
		t.Fatalf("declaration = %d %s", rec.Code, rec.Body.String())
	}
	var out map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestStructuredDeclarationCommitsAndDedupes(t *testing.T) {
	f := newDeclarationFixture(t)
	first := f.declare(t, nil)
	factID, _ := first["fact_id"].(string)
	if factID == "" || first["changed"] != true {
		t.Fatalf("first response = %+v", first)
	}
	fact, ok := f.server.Store.FactByID(factID)
	if !ok {
		t.Fatal("fact missing")
	}
	if fact.Invocation == nil || fact.Invocation.RunID != f.run.ID ||
		fact.Invocation.SessionID != "sess-root" || fact.Invocation.TurnID != "turn-1" || fact.Invocation.CallID != "call-1" {
		t.Fatalf("fact invocation = %+v", fact.Invocation)
	}
	if fact.SourceRunID != f.run.ID || fact.ClaimVersion != 1 {
		t.Fatalf("fact provenance = run %q version %d", fact.SourceRunID, fact.ClaimVersion)
	}

	again := f.declare(t, nil)
	if again["changed"] != false || again["fact_id"] != factID {
		t.Fatalf("duplicate changed the ledger: %+v", again)
	}
	unchanged, _ := f.server.Store.FactByID(factID)
	if unchanged.ClaimVersion != 1 || len(f.server.Store.ListFacts(f.intent.ID, 0)) != 1 {
		t.Fatalf("duplicate bumped version or added a fact: version=%d facts=%d",
			unchanged.ClaimVersion, len(f.server.Store.ListFacts(f.intent.ID, 0)))
	}

	corrected := f.declare(t, map[string]any{"summary": "id 与 sort 参数可注入"})
	if corrected["changed"] != true || corrected["fact_id"] != factID {
		t.Fatalf("correction = %+v", corrected)
	}
	updated, _ := f.server.Store.FactByID(factID)
	if updated.ClaimVersion != 2 || updated.Summary != "id 与 sort 参数可注入" {
		t.Fatalf("corrected fact = version %d summary %q", updated.ClaimVersion, updated.Summary)
	}
}

func TestStructuredDeclarationSeparatesDeclarationsInOneCall(t *testing.T) {
	f := newDeclarationFixture(t)
	first := f.declare(t, nil)
	second := f.declare(t, map[string]any{"declaration_id": "decl-2", "title": "另一个观察"})
	if first["fact_id"] == second["fact_id"] {
		t.Fatalf("two declarations collapsed into one fact: %v / %v", first, second)
	}
	if n := len(f.server.Store.ListFacts(f.intent.ID, 0)); n != 2 {
		t.Fatalf("facts = %d, want 2", n)
	}
}

func TestStructuredDeclarationRejectsChildSessionInvocation(t *testing.T) {
	f := newDeclarationFixture(t)
	path := writeJournalFile(t, f.server.DataDir, f.run.ID,
		executor.Event{Kind: executor.KindSession, SessionID: "sess-root", V: executor.JournalSchemaVersion},
		executor.Event{Kind: executor.KindTurnStart, SessionID: "sess-root", TurnID: "turn-1", V: executor.JournalSchemaVersion},
		executor.Event{Kind: executor.KindSession, SessionID: "child-1", ParentSessionID: "sess-root",
			ParentToolCallID: "call-parent", V: executor.JournalSchemaVersion},
		executor.Event{Kind: executor.KindToolCall, SessionID: "child-1", TurnID: "child-turn",
			CallID: "child-call", Tool: "bash", V: executor.JournalSchemaVersion},
	)
	if _, err := f.server.Store.UpdateRun(f.run.ID, func(r *model.Run) { r.LogPath = path }); err != nil {
		t.Fatal(err)
	}
	rec := f.post(t, map[string]any{
		"session_id": "child-1", "turn_id": "child-turn", "call_id": "child-call",
		"declaration_id": "decl-child", "kind": "vuln", "title": "子会话观察",
		"summary": "子会话只返回材料", "confidence": "observed", "proof": "dynamic",
	})
	if rec.Code != http.StatusConflict {
		t.Fatalf("child declaration = %d %s", rec.Code, rec.Body.String())
	}
	var out map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if out["code"] != "child_session_declaration" || !strings.Contains(out["error"].(string), "子会话只返回材料") {
		t.Fatalf("child refusal = %v", out)
	}
}

func TestStructuredDeclarationPreservesEvidence(t *testing.T) {
	f := newDeclarationFixture(t)
	if err := os.WriteFile(filepath.Join(f.work, "proof.txt"), []byte("id=1' or '1'='1"), 0o600); err != nil {
		t.Fatal(err)
	}
	out := f.declare(t, map[string]any{"evidence": []string{"proof.txt"}})
	ids, _ := out["evidence_ids"].([]any)
	if len(ids) != 1 {
		t.Fatalf("evidence ids = %+v", out)
	}
	fact, _ := f.server.Store.FactByID(out["fact_id"].(string))
	if len(fact.EvidenceIDs) != 1 || fact.EvidenceIDs[0] != ids[0] {
		t.Fatalf("fact evidence = %+v", fact.EvidenceIDs)
	}
	if ev, ok := f.server.Store.EvidenceByID(ids[0].(string)); !ok || ev.Digest == "" {
		t.Fatalf("evidence not preserved: %+v", ev)
	}
	again := f.declare(t, map[string]any{"evidence": []string{"proof.txt"}})
	if again["changed"] != false || again["fact_id"] != out["fact_id"] {
		t.Fatalf("evidence resubmission changed the fact: %+v", again)
	}
	reloaded, _ := f.server.Store.FactByID(out["fact_id"].(string))
	if reloaded.ClaimVersion != 1 || len(reloaded.EvidenceIDs) != 1 {
		t.Fatalf("resubmission bumped the claim: version=%d evidence=%+v", reloaded.ClaimVersion, reloaded.EvidenceIDs)
	}
}

func TestStructuredDeclarationRejectsUnrecordedInvocation(t *testing.T) {
	f := newDeclarationFixture(t)
	oldWait := declarationInvocationWait
	declarationInvocationWait = 30 * time.Millisecond
	t.Cleanup(func() { declarationInvocationWait = oldWait })
	rec := f.post(t, map[string]any{
		"session_id": "sess-root", "turn_id": "turn-1", "call_id": "call-forged",
		"declaration_id": "decl-1", "kind": "vuln", "title": "伪造调用",
	})
	if rec.Code != http.StatusConflict || !bytes.Contains(rec.Body.Bytes(), []byte("invocation_mismatch")) {
		t.Fatalf("forged invocation = %d %s", rec.Code, rec.Body.String())
	}
	if n := len(f.server.Store.ListFacts(f.intent.ID, 0)); n != 0 {
		t.Fatalf("forged invocation wrote %d facts", n)
	}
}

func TestStructuredDeclarationRejectsLateSubmission(t *testing.T) {
	f := newDeclarationFixture(t)
	if _, err := f.server.Store.UpdateRun(f.run.ID, func(r *model.Run) {
		r.Status = model.RunCanceled
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.server.Store.UpdateIntent(f.intent.ID, func(i *model.Intent) {
		i.Status = model.StatusParked
	}); err != nil {
		t.Fatal(err)
	}
	rec := f.post(t, map[string]any{
		"session_id": "sess-root", "turn_id": "turn-1", "call_id": "call-1",
		"declaration_id": "decl-1", "kind": "vuln", "title": "迟到声明",
	})
	if rec.Code != http.StatusConflict {
		t.Fatalf("late declaration = %d %s", rec.Code, rec.Body.String())
	}
}

func TestStructuredDeclarationRequiresAnIdentity(t *testing.T) {
	f := newDeclarationFixture(t)
	rec := f.post(t, map[string]any{
		"session_id": "sess-root", "turn_id": "turn-1", "call_id": "call-1",
		"kind": "vuln", "title": "无身份",
	})
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("missing identity = %d %s", rec.Code, rec.Body.String())
	}
}

func TestStructuredDeclarationInvocationIsNotAssertion(t *testing.T) {
	f := newDeclarationFixture(t)
	out := f.declare(t, nil)
	path := writeJournalFile(t, f.server.DataDir, f.run.ID,
		executor.Event{Kind: executor.KindSession, SessionID: "sess-root", V: executor.JournalSchemaVersion},
		executor.Event{Kind: executor.KindTurnStart, SessionID: "sess-root", TurnID: "turn-1", V: executor.JournalSchemaVersion},
		executor.Event{Kind: executor.KindToolCall, SessionID: "sess-root", TurnID: "turn-1", CallID: "call-1", V: executor.JournalSchemaVersion},
		executor.Event{Kind: executor.KindToolCall, SessionID: "sess-root", TurnID: "turn-1", CallID: "call-2", V: executor.JournalSchemaVersion},
	)
	if _, err := f.server.Store.UpdateRun(f.run.ID, func(r *model.Run) { r.LogPath = path }); err != nil {
		t.Fatal(err)
	}
	second := f.declare(t, map[string]any{"call_id": "call-2"})
	if second["fact_id"] != out["fact_id"] {
		t.Fatalf("same declaration became a new fact: %+v / %+v", out, second)
	}
	fact, _ := f.server.Store.FactByID(out["fact_id"].(string))
	if fact.ClaimVersion != 1 || fact.Invocation == nil || fact.Invocation.CallID != "call-2" {
		t.Fatalf("invocation update moved the claim: version=%d invocation=%+v", fact.ClaimVersion, fact.Invocation)
	}
}

func TestStructuredDeclarationKeepsMissingProofAsCitation(t *testing.T) {
	f := newDeclarationFixture(t)
	out := f.declare(t, map[string]any{"evidence": []string{"missing.txt"}})
	warnings, _ := out["warnings"].([]any)
	if len(warnings) == 0 {
		t.Fatalf("partial failure was silent: %+v", out)
	}
	fact, _ := f.server.Store.FactByID(out["fact_id"].(string))
	if len(fact.EvidenceIDs) != 0 || len(fact.Refs) != 1 ||
		fact.Refs[0].Scheme != model.RefFile || !strings.Contains(fact.Refs[0].Locator, "missing.txt") {
		t.Fatalf("missing proof = refs %+v ids=%+v", fact.Refs, fact.EvidenceIDs)
	}
}

func TestStructuredDeclarationCommitsPlaybook(t *testing.T) {
	f := newDeclarationFixture(t)
	fact := f.declare(t, nil)
	factID, _ := fact["fact_id"].(string)

	out := f.declare(t, map[string]any{
		"declaration_id": "pb-1", "kind": "playbook", "title": "批量枚举端点",
		"summary": "目标允许出错且端点有序时", "doc": "for i in $(seq 1 20); do curl -s /$i; done",
		"tags": []string{"technique:enum"}, "outcome": "success",
		"from_fact_ids": []string{"decl-1"},
	})
	playbookID, _ := out["playbook_id"].(string)
	if playbookID == "" || out["fact_id"] != nil {
		t.Fatalf("playbook response = %+v", out)
	}
	var stored model.Playbook
	for _, pb := range f.server.Store.Playbooks() {
		if pb.ID == playbookID {
			stored = pb
		}
	}
	if stored.Title != "批量枚举端点" || stored.SourceRunID != f.run.ID ||
		len(stored.FromFactIDs) != 1 || stored.FromFactIDs[0] != factID ||
		stored.When != "目标允许出错且端点有序时" || stored.Outcome != model.PlaybookSuccess {
		t.Fatalf("stored playbook = %+v", stored)
	}
	if n := len(f.server.Store.ListFacts(f.intent.ID, 0)); n != 1 {
		t.Fatalf("playbook leaked into facts: %d", n)
	}

	again := f.declare(t, map[string]any{
		"declaration_id": "pb-1", "kind": "playbook", "title": "批量枚举端点",
		"summary": "目标允许出错且端点有序时", "doc": "for i in $(seq 1 20); do curl -s /$i; done",
		"tags": []string{"technique:enum"}, "outcome": "success",
		"from_fact_ids": []string{"decl-1"},
	})
	if again["changed"] != false || again["playbook_id"] != playbookID {
		t.Fatalf("repeat changed the playbook: %+v", again)
	}
	if n := len(f.server.Store.Playbooks()); n != 1 {
		t.Fatalf("repeat added a playbook: %d", n)
	}
}

func TestCreationReceiptSameClockTick(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newDeclarationFixture(t)
		body := map[string]any{"declaration_id": "same-time", "kind": "playbook", "title": "文档版本核对", "summary": "测试", "doc": "比较版本号"}
		first := f.declare(t, body)
		again := f.declare(t, body)
		if first["created"] != true || again["created"] != nil || again["changed"] != false || first["playbook_id"] != again["playbook_id"] {
			t.Fatalf("same-tick receipts: first=%v repeat=%v", first, again)
		}
	})
}

func TestStructuredDeclarationRejectsPlaybookWithUnknownSource(t *testing.T) {
	f := newDeclarationFixture(t)
	rec := f.post(t, map[string]any{
		"session_id": "sess-root", "turn_id": "turn-1", "call_id": "call-1",
		"declaration_id": "pb-bad", "kind": "playbook", "title": "无来源打法",
		"summary": "何时用", "doc": "步骤", "from_fact_ids": []string{"f_missing"},
	})
	if rec.Code != http.StatusUnprocessableEntity || !bytes.Contains(rec.Body.Bytes(), []byte("来源事实无法解析")) {
		t.Fatalf("unknown source = %d %s", rec.Code, rec.Body.String())
	}
	if n := len(f.server.Store.Playbooks()); n != 0 {
		t.Fatalf("rejected playbook was stored: %d", n)
	}
}

func TestStructuredDeclarationContinuesAFileDeclaration(t *testing.T) {
	f := newDeclarationFixture(t)
	line := `{"kind":"vuln","declaration_id":"legacy-1","title":"旧观察","summary":"旧摘要"}` + "\n"
	if err := os.MkdirAll(filepath.Join(f.work, ".saker"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(f.work, ".saker", "facts.jsonl"), []byte(line), 0o644); err != nil {
		t.Fatal(err)
	}
	decl, err := ledger.ReadDeclaredFrom(f.server.CaseRoot, f.work, 0)
	if err != nil {
		t.Fatal(err)
	}
	var legacyID string
	for _, df := range decl.Facts {
		res, err := ledger.ApplyDeclaration(f.server.Store, f.intent.ID, f.run.ID, df, nil)
		if err != nil {
			t.Fatal(err)
		}
		legacyID = res.FactID
	}
	if legacyID == "" {
		t.Fatal("legacy file declaration did not commit")
	}

	out := f.declare(t, map[string]any{"declaration_id": "legacy-1", "summary": "新摘要"})
	if out["changed"] != true || out["fact_id"] != legacyID {
		t.Fatalf("structured correction = %+v, legacy fact = %s", out, legacyID)
	}
	fact, ok := f.server.Store.FactByID(legacyID)
	if !ok || fact.ClaimVersion != 2 || fact.Summary != "新摘要" ||
		fact.Invocation == nil || fact.Invocation.CallID != "call-1" {
		t.Fatalf("continued declaration = %+v", fact)
	}
	if n := len(f.server.Store.ListFacts(f.intent.ID, 0)); n != 1 {
		t.Fatalf("cross-transport correction duplicated the fact: %d", n)
	}
}

func TestStructuredDeclarationSeverityBasisContract(t *testing.T) {
	f := newDeclarationFixture(t)
	out := f.declare(t, map[string]any{"severity_basis": "  scanner: template #42  "})
	factID, _ := out["fact_id"].(string)
	fact, ok := f.server.Store.FactByID(factID)
	if !ok || fact.SeverityBasis != "scanner: template #42" || fact.Severity != "" || fact.ClaimVersion != 1 {
		t.Fatalf("created fact = %+v", fact)
	}

	blank := f.declare(t, map[string]any{"severity_basis": "   "})
	if blank["changed"] != false {
		t.Fatalf("whitespace-only basis changed the fact: %+v", blank)
	}
	fact, _ = f.server.Store.FactByID(factID)
	if fact.SeverityBasis != "scanner: template #42" {
		t.Fatalf("whitespace-only correction cleared the basis: %q", fact.SeverityBasis)
	}

	omitted := f.declare(t, map[string]any{"summary": "更正后的摘要"})
	if omitted["changed"] != true {
		t.Fatalf("summary correction = %+v", omitted)
	}
	fact, _ = f.server.Store.FactByID(factID)
	if fact.SeverityBasis != "scanner: template #42" || fact.ClaimVersion != 2 {
		t.Fatalf("omission cleared the basis or version: %+v", fact)
	}

	updated := f.declare(t, map[string]any{"summary": "更正后的摘要", "severity_basis": "verified impact: order export"})
	if updated["changed"] != true {
		t.Fatalf("basis-only update = %+v", updated)
	}
	fact, _ = f.server.Store.FactByID(factID)
	if fact.SeverityBasis != "verified impact: order export" || fact.Severity != "" || fact.ClaimVersion != 2 {
		t.Fatalf("nonempty basis update = %+v", fact)
	}

	over := strings.Repeat("等", model.MaxSeverityBasisRunes+1)
	ignored := f.declare(t, map[string]any{
		"summary": "更正后的摘要", "severity": model.SeverityHigh, "severity_basis": over,
	})
	warnings, _ := ignored["warnings"].([]any)
	joined := ""
	for _, w := range warnings {
		joined += fmt.Sprint(w)
	}
	if !strings.Contains(joined, "severity_basis") || !strings.Contains(joined, "500") {
		t.Fatalf("over-limit basis was silent: %+v", ignored)
	}
	fact, _ = f.server.Store.FactByID(factID)
	if fact.Severity != model.SeverityHigh || fact.SeverityBasis != "verified impact: order export" || fact.ClaimVersion != 2 {
		t.Fatalf("over-limit basis corrupted the fact: %+v", fact)
	}

	list := declSessionCall(t, f, http.MethodGet, "/api/facts?intent="+f.intent.ID, nil)
	if list.Code != http.StatusOK {
		t.Fatalf("participant fact list = %d %s", list.Code, list.Body.String())
	}
	for _, want := range []string{`"severity":"high"`, `"severity_basis":"verified impact: order export"`} {
		if !strings.Contains(list.Body.String(), want) {
			t.Fatalf("participant fact list lost %s: %s", want, list.Body.String())
		}
	}
	detail := declSessionCall(t, f, http.MethodGet, "/api/facts/"+factID, nil)
	if detail.Code != http.StatusOK {
		t.Fatalf("participant fact detail = %d %s", detail.Code, detail.Body.String())
	}
	for _, want := range []string{`"severity":"high"`, `"severity_basis":"verified impact: order export"`} {
		if !strings.Contains(detail.Body.String(), want) {
			t.Fatalf("participant fact detail lost %s: %s", want, detail.Body.String())
		}
	}
	operator := call(t, f.server, http.MethodGet, "/api/facts/"+factID, nil)
	if operator.Code != http.StatusOK || !strings.Contains(operator.Body.String(), `"severity_basis":"verified impact: order export"`) {
		t.Fatalf("operator fact detail lost severity_basis: %d %s", operator.Code, operator.Body.String())
	}

	withdraw := declSessionCall(t, f, http.MethodPost, "/api/facts/"+factID+"/withdraw", map[string]any{"reason": "测试撤回：依据不再展示"})
	if withdraw.Code != http.StatusOK {
		t.Fatalf("withdraw = %d %s", withdraw.Code, withdraw.Body.String())
	}
	hidden := declSessionCall(t, f, http.MethodGet, "/api/facts/"+factID, nil)
	if hidden.Code != http.StatusOK || !strings.Contains(hidden.Body.String(), `"withheld"`) {
		t.Fatalf("withdrawn detail = %d %s", hidden.Code, hidden.Body.String())
	}
	for _, leaked := range []string{"severity_basis", "verified impact", "template #42"} {
		if strings.Contains(hidden.Body.String(), leaked) {
			t.Fatalf("withdrawn participant view leaked %q: %s", leaked, hidden.Body.String())
		}
	}
}
