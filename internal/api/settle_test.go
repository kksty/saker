package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kksty/saker/internal/collab"
	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/store"
)

// newSettleServer builds a quiet project with one direction held at a chosen
// status (and stop actor, when one is given) and one recorded fact to cite;
// nothing is dispatched.
func newSettleServer(t *testing.T, status, stoppedBy string) (*Server, model.Intent, model.Fact) {
	t.Helper()
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "ledger.json"))
	if err != nil {
		t.Fatal(err)
	}
	s := New(st, &blockingExec{}, dir, filepath.Join(dir, "cases"))
	s.Timeout = 0
	in, err := st.CreateIntent(model.Intent{Title: "拿到立足点", Description: "d"})
	if err != nil {
		t.Fatal(err)
	}
	f, err := st.AddFact(model.Fact{
		IntentID: in.ID, Kind: "host", Title: "10.0.0.5 可执行命令",
		Summary: "ssh 回显",
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.UpdateIntent(in.ID, func(i *model.Intent) {
		if status == fixtureFailed {
			i.Status = model.StatusPending
			i.StoppedReason = "运行失败：fixture"
		} else {
			i.Status = status
		}
		i.StoppedBy = stoppedBy
		if stoppedBy != "" {
			i.StoppedReason = "fixture stop"
		}
	}); err != nil {
		t.Fatal(err)
	}
	got, ok := st.GetIntent(in.ID)
	if !ok {
		t.Fatal("intent disappeared")
	}
	return s, got, f
}

func settleResponse(t *testing.T, rec *httptest.ResponseRecorder) struct {
	Settled bool         `json:"settled"`
	DoneBy  string       `json:"done_by"`
	Intent  model.Intent `json:"intent"`
} {
	t.Helper()
	var resp struct {
		Settled bool         `json:"settled"`
		DoneBy  string       `json:"done_by"`
		Intent  model.Intent `json:"intent"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("body %q: %v", rec.Body.String(), err)
	}
	return resp
}

// A direction whose last run failed and whose work is visible in a recorded
// fact can be declared done, and the row carries who declared it plus what it
// rests on.
func TestSettleDeclaresDoneFromFailedPending(t *testing.T) {
	s, in, fact := newSettleServer(t, fixtureFailed, model.StopActorCommander)
	rec := call(t, s, http.MethodPost, "/api/intents/"+in.ID+"/settle", map[string]any{
		"note":     "回显已证明同权命令，后续方向可以接着走",
		"fact_ids": []string{fact.ID},
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("settle = %d %s", rec.Code, rec.Body.String())
	}
	resp := settleResponse(t, rec)
	if !resp.Settled || resp.Intent.Status != model.StatusDone {
		t.Fatalf("settle result = %+v", resp)
	}
	if resp.DoneBy != model.StopActorOperator {
		t.Fatalf("done_by = %q, want operator (console call)", resp.DoneBy)
	}
	if !resp.Intent.DoneDeclared() || resp.Intent.DoneDeclaredBy != model.StopActorOperator {
		t.Fatalf("declared provenance = %+v", resp.Intent)
	}
	if resp.Intent.DoneNote == "" || len(resp.Intent.DoneFactIDs) != 1 || resp.Intent.DoneFactIDs[0] != fact.ID {
		t.Fatalf("settle evidence = %+v", resp.Intent)
	}
	if resp.Intent.DoneAt == nil {
		t.Fatal("done_at not stamped")
	}
	// The ledger row is what later readers see, not just the response.
	stored, _ := s.Store.GetIntent(in.ID)
	if stored.Status != model.StatusDone || stored.DoneDeclaredBy != model.StopActorOperator {
		t.Fatalf("stored intent = %+v", stored)
	}
}

// An operator stop is not the commander's to flip, the same rule retry follows.
func TestSettleRefusesOperatorStop(t *testing.T) {
	s, in, fact := newSettleServer(t, fixtureFailed, model.StopActorOperator)
	rec := call(t, s, http.MethodPost, "/api/intents/"+in.ID+"/settle", map[string]any{
		"note": "我认为已经达成", "fact_ids": []string{fact.ID},
	})
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "stopped_by_operator") {
		t.Fatalf("settle on operator stop = %d %s", rec.Code, rec.Body.String())
	}
	got, _ := s.Store.GetIntent(in.ID)
	if got.Status != model.StatusPending {
		t.Fatalf("refused settle changed the row: %+v", got)
	}
}

// A live direction is the run's to close, not the commander's.
func TestSettleRefusesLiveDirection(t *testing.T) {
	s, in, fact := newSettleServer(t, model.StatusRunning, "")
	rec := call(t, s, http.MethodPost, "/api/intents/"+in.ID+"/settle", map[string]any{
		"note": "抢跑", "fact_ids": []string{fact.ID},
	})
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "settle_conflict") {
		t.Fatalf("settle on running = %d %s", rec.Code, rec.Body.String())
	}
}

// The judgement must say why and cite something; an empty declaration is the
// board-cleaning behaviour this action is meant to be distinguishable from.
func TestSettleRequiresNoteAndEvidence(t *testing.T) {
	s, in, fact := newSettleServer(t, fixtureFailed, model.StopActorCommander)
	for _, body := range []map[string]any{
		{"fact_ids": []string{fact.ID}},
		{"note": "完成", "fact_ids": []string{}},
	} {
		rec := call(t, s, http.MethodPost, "/api/intents/"+in.ID+"/settle", body)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("settle %v = %d %s", body, rec.Code, rec.Body.String())
		}
	}
}

// A withdrawn fact cannot support a completion, and a missing id is refused
// rather than silently dropped.
func TestSettleRefusesUnusableOrMissingEvidence(t *testing.T) {
	s, in, fact := newSettleServer(t, fixtureFailed, model.StopActorCommander)
	if _, err := s.Store.WithdrawFact(fact.ID, "operator", "", "撤回"); err != nil {
		t.Fatal(err)
	}
	rec := call(t, s, http.MethodPost, "/api/intents/"+in.ID+"/settle", map[string]any{
		"note": "用被撤回的事实收口", "fact_ids": []string{fact.ID},
	})
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "evidence_unusable") {
		t.Fatalf("settle with withdrawn fact = %d %s", rec.Code, rec.Body.String())
	}
	rec = call(t, s, http.MethodPost, "/api/intents/"+in.ID+"/settle", map[string]any{
		"note": "引用不存在的事实", "fact_ids": []string{"f_nope"},
	})
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("settle with missing fact = %d %s", rec.Code, rec.Body.String())
	}
}

// The commander surface records itself, and with reviews on the completion is a
// claim until the cited facts have verdicts.
// A declared completion belongs to the turn it closed: once the direction is
// continued (the path back to a live turn for a done row), the old badge must
// not ride along; the settle note stays in Notes as history.
func TestSettleFieldsClearedOnContinue(t *testing.T) {
	// A finished turn to continue: run done, session marker in place, and the
	// direction itself a failed pending row the settle endpoint accepts.
	s, ex, in, _ := finishedServer(t, fixtureFailed, model.RunDone, true)
	t.Cleanup(func() {
		s.BeginShutdown()
		s.WaitIdle(5 * time.Second)
		time.Sleep(150 * time.Millisecond)
	})
	f, err := s.Store.AddFact(model.Fact{
		IntentID: in.ID, Kind: "host", Title: "10.0.0.5 可执行命令",
		Summary: "ssh 回显",
	})
	if err != nil {
		t.Fatal(err)
	}
	rec := call(t, s, http.MethodPost, "/api/intents/"+in.ID+"/settle", map[string]any{
		"note": "按已记录的事实收口", "fact_ids": []string{f.ID},
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("settle = %d %s", rec.Code, rec.Body.String())
	}
	runID, _, err := s.continueIntentRun(in.ID, "补上被夹住的验证")
	if err != nil {
		t.Fatalf("continue a declared-done direction: %v", err)
	}
	if runID == "" {
		t.Fatal("continue started no run")
	}
	got, _ := s.Store.GetIntent(in.ID)
	if got.Status != model.StatusRunning {
		t.Fatalf("continued intent = %s, want running", got.Status)
	}
	if got.DoneDeclared() || got.DoneNote != "" || got.DoneFactIDs != nil || got.DoneAt != nil {
		t.Fatalf("continue kept the declared completion: %+v", got)
	}
	waitFor(t, 5*time.Second, func() bool { return len(ex.requests()) == 1 })
}

// A declared completion freezes the claim version it accepted. A later
// correction keeps the original receipt and marks it for re-confirmation; a
// display-only edit neither bumps the claim nor makes the receipt look stale.
func TestSettleReceiptBindsClaimVersionAndMarksOnlyClaimChanges(t *testing.T) {
	s, in, fact := newSettleServer(t, fixtureFailed, model.StopActorCommander)
	rec := call(t, s, http.MethodPost, "/api/intents/"+in.ID+"/settle", map[string]any{
		"note": "按 v1 的 ssh 回显收口", "fact_ids": []string{fact.ID},
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("settle = %d %s", rec.Code, rec.Body.String())
	}
	settled, _ := s.Store.GetIntent(in.ID)
	if settled.DoneFactClaims[fact.ID] != fact.ClaimVersion {
		t.Fatalf("receipt claim = %v, want v%d", settled.DoneFactClaims, fact.ClaimVersion)
	}

	// A display edit (title) is outside the claim hash: same version, same
	// receipt, no false staleness.
	if _, err := s.Store.UpdateFact(fact.ID, func(f *model.Fact) { f.Title = "10.0.0.5 已拿到命令执行" }); err != nil {
		t.Fatal(err)
	}
	display, _ := s.Store.GetIntent(in.ID)
	if display.DoneReceiptStale || len(display.DoneReceiptChanged) != 0 {
		t.Fatalf("display edit marked the receipt stale: %+v", display)
	}
	if display.DoneNote != settled.DoneNote || display.DoneFactClaims[fact.ID] != fact.ClaimVersion {
		t.Fatalf("display edit rewrote the receipt: %+v", display)
	}

	// A correction starts a new assertion version. The receipt keeps v1 and the
	// row asks for re-confirmation.
	corrected, err := s.Store.UpdateFact(fact.ID, func(f *model.Fact) { f.Summary = "回显来自另一台主机" })
	if err != nil {
		t.Fatal(err)
	}
	if corrected.ClaimVersion == fact.ClaimVersion {
		t.Fatal("fixture did not bump the claim version")
	}
	changed, _ := s.Store.GetIntent(in.ID)
	if !changed.DoneReceiptStale || len(changed.DoneReceiptChanged) != 1 || changed.DoneReceiptChanged[0] != fact.ID {
		t.Fatalf("changed receipt = stale:%v changed:%v", changed.DoneReceiptStale, changed.DoneReceiptChanged)
	}
	if changed.DoneFactClaims[fact.ID] != fact.ClaimVersion {
		t.Fatalf("receipt was rewritten after the fact moved: %+v", changed)
	}
	if changed.DoneNote != "按 v1 的 ssh 回显收口" {
		t.Fatalf("settle note lost: %q", changed.DoneNote)
	}
}

func TestCommanderSettleStampsActorAndUnreviewedFact(t *testing.T) {
	s, in, _ := newSettleServer(t, fixtureFailed, model.StopActorCommander)
	// A recorded conclusion with no review record: completion is a declared
	// judgement, not a verdict the ledger must carry.
	unreviewedFact, err := s.Store.AddFact(model.Fact{
		IntentID: in.ID, Kind: "vuln", Title: "疑似越权", Summary: "待核",
	})
	if err != nil {
		t.Fatal(err)
	}
	body := strings.NewReader(`{"note":"先按已记录的事实收口","fact_ids":["` + unreviewedFact.ID + `"]}`)
	req := httptest.NewRequest(http.MethodPost, "/api/intents/"+in.ID+"/settle", body)
	req.Header.Set("Content-Type", "application/json")
	// The auth gate stamps this header for a commander session; the test calls
	// the handler directly, so it reproduces that half. Without it the actor is
	// the operator, which is the same signature rule park uses.
	req.Header.Set("X-Saker-Actor", collab.CommanderID)
	req = req.WithContext(WithAgentSurface(req.Context()))
	rec := httptest.NewRecorder()
	mux := http.NewServeMux()
	s.Register(mux)
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("commander settle = %d %s", rec.Code, rec.Body.String())
	}
	resp := settleResponse(t, rec)
	if resp.DoneBy != model.StopActorCommander || resp.Intent.DoneDeclaredBy != model.StopActorCommander {
		t.Fatalf("actor = %q / %q", resp.DoneBy, resp.Intent.DoneDeclaredBy)
	}
}

// Settling a direction that still owns unstarted children must not leave them
// queued for a parent that will never read their results: the same sweep park
// runs applies here.
// A parent waiting on a child wakes when the commander declares that child done:
// a declared completion is a terminal result like any other.
// A parent kill must not become a way to seize the operator's stop: the guard
// runs in the same store transaction as the write, and the row keeps its holder.
