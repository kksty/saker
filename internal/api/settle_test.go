package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/store"
)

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
	stored, _ := s.Store.GetIntent(in.ID)
	if stored.Status != model.StatusDone || stored.DoneDeclaredBy != model.StopActorOperator {
		t.Fatalf("stored intent = %+v", stored)
	}
}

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

func TestSettleRefusesLiveDirection(t *testing.T) {
	s, in, fact := newSettleServer(t, model.StatusRunning, "")
	rec := call(t, s, http.MethodPost, "/api/intents/"+in.ID+"/settle", map[string]any{
		"note": "抢跑", "fact_ids": []string{fact.ID},
	})
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "settle_conflict") {
		t.Fatalf("settle on running = %d %s", rec.Code, rec.Body.String())
	}
}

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

func TestSettleFieldsClearedOnContinue(t *testing.T) {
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
	unreviewedFact, err := s.Store.AddFact(model.Fact{
		IntentID: in.ID, Kind: "vuln", Title: "疑似越权", Summary: "待核",
	})
	if err != nil {
		t.Fatal(err)
	}
	body := strings.NewReader(`{"note":"先按已记录的事实收口","fact_ids":["` + unreviewedFact.ID + `"]}`)
	req := httptest.NewRequest(http.MethodPost, "/api/intents/"+in.ID+"/settle", body)
	req.Header.Set("Content-Type", "application/json")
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
