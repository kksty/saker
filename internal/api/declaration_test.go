package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kksty/saker/internal/collab"
	"github.com/kksty/saker/internal/executor"
	"github.com/kksty/saker/internal/model"
)

// declarationFixture is one live run with a journal it actually wrote: root
// turn and tool call, plus an optional child session under it.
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

// A verified tool call commits one fact with its invocation provenance; the
// same submission is idempotent (no new fact, no claim-version bump), while a
// correction under the same declaration id updates the row.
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

// Two observations in one tool call are two declarations: identity comes from
// declaration_id, not from the call or the display text.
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

// A child session's tool call is this run's work: the journal's child start plus
// the child tool call is enough to prove it.
func TestStructuredDeclarationAcceptsChildSessionInvocation(t *testing.T) {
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
	out := f.declare(t, map[string]any{
		"session_id": "child-1", "turn_id": "child-turn", "call_id": "child-call",
	})
	fact, _ := f.server.Store.FactByID(out["fact_id"].(string))
	if fact.Invocation == nil || fact.Invocation.SessionID != "child-1" {
		t.Fatalf("child invocation = %+v", fact.Invocation)
	}
}

// Structured declarations preserve the declared evidence immediately: the tool
// has the bytes now, and the ledger row points at the preserved original.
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
	// Re-submitting the same declaration with the same proof must reuse the
	// preserved evidence and leave the assertion version alone.
	again := f.declare(t, map[string]any{"evidence": []string{"proof.txt"}})
	if again["changed"] != false || again["fact_id"] != out["fact_id"] {
		t.Fatalf("evidence resubmission changed the fact: %+v", again)
	}
	reloaded, _ := f.server.Store.FactByID(out["fact_id"].(string))
	if reloaded.ClaimVersion != 1 || len(reloaded.EvidenceIDs) != 1 {
		t.Fatalf("resubmission bumped the claim: version=%d evidence=%+v", reloaded.ClaimVersion, reloaded.EvidenceIDs)
	}
}

// A call id that the run's journal never recorded is rejected: the credential
// proves which run spoke, the journal proves which invocation.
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

// A declaration that arrives after the run is no longer current (cancel or
// rotation) is refused even with a token that still resolves.
func TestStructuredDeclarationRejectsLateSubmission(t *testing.T) {
	f := newDeclarationFixture(t)
	if _, err := f.server.Store.UpdateRun(f.run.ID, func(r *model.Run) {
		r.Status = model.RunCanceled
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.server.Store.UpdateIntent(f.intent.ID, func(i *model.Intent) {
		i.Status = model.StatusFailed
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

// Without a writer identity two observations in one call would be
// indistinguishable; the structured entry asks for one instead of guessing.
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

// Invocation provenance is not the assertion: re-declaring the same observation
// from a later tool call updates the source identity but keeps the claim version
// and review binding.
func TestStructuredDeclarationInvocationIsNotAssertion(t *testing.T) {
	f := newDeclarationFixture(t)
	out := f.declare(t, nil)
	// A second call in the same turn, recorded by the run's own journal.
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

// A declared path that no longer exists is a partial failure: the observation
// still commits, the response says which proof did not register, and the path
// survives as a citation instead of silently becoming "no evidence".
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
