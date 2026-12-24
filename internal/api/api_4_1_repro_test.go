package api

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/kksty/saker/internal/model"
)

func TestVerifyOnlyAppendsRecordAndNeverWakesCommander(t *testing.T) {
	ex := &batchExec{body: `{"verdict":"pass","notes":"重跑一致","proof":"p"}`}
	s, st, mux := newBatchServer(t, ex)
	obs := startWakeObserver(t, s)
	t.Cleanup(func() { s.WaitIdle(5 * time.Second) })

	f := addVerifyFact(t, st, "vuln")
	before, _ := st.FactByID(f.ID)

	code, out := doPost(t, mux, "/api/facts/"+f.ID+"/verify")
	if code != http.StatusAccepted {
		t.Fatalf("single verify = %d %v, want 202", code, out)
	}
	waitFor(t, 5*time.Second, func() bool { return len(st.Reviews(f.ID)) == 1 })
	if got, _ := st.FactByID(f.ID); got.Withdrawn() || got.ClaimVersion != before.ClaimVersion || got.ClaimHash != before.ClaimHash {
		t.Fatalf("核验改了事实：%+v -> %+v", before, got)
	}
	obs.quiet(t)

	second := addVerifyFact(t, st, "cred")
	code, out = doPost(t, mux, "/api/facts/verify-pending")
	if code != http.StatusAccepted {
		t.Fatalf("batch = %d %v, want 202", code, out)
	}
	waitFor(t, 5*time.Second, func() bool {
		s.verifyBatchMu.Lock()
		defer s.verifyBatchMu.Unlock()
		return !s.verifyBatch
	})
	if got := st.Reviews(second.ID); len(got) != 1 {
		t.Fatalf("批量为第二条写了 %d 条记录，want 1", len(got))
	}
	obs.quiet(t)
}

func TestMountRefusesWithdrawnAndAcceptsRejectRecord(t *testing.T) {
	s, p := newBindingServer(t)

	withdrawn, err := p.Store.AddFact(model.Fact{Kind: "host", Title: "已撤回的主机"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.Store.WithdrawFact(withdrawn.ID, "operator", "", "判断不成立"); err != nil {
		t.Fatal(err)
	}
	rejectedRecord, err := p.Store.AddFact(model.Fact{Kind: "host", Title: "有一条驳回记录的主机"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.Store.ReviewFact(model.Review{FactID: rejectedRecord.ID, Verdict: "reject", Notes: "复核未复现"}); err != nil {
		t.Fatal(err)
	}

	rec := call(t, s, http.MethodPost, "/api/intents", map[string]any{
		"title":         "挂在已撤回事实上的方向",
		"from_fact_ids": []string{withdrawn.ID},
	})
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "fact_ref_unusable") {
		t.Fatalf("mounting a withdrawn fact = %d %s, want 400 fact_ref_unusable", rec.Code, rec.Body.String())
	}
	rec = call(t, s, http.MethodPost, "/api/intents", map[string]any{
		"title":         "挂在不存在事实上的方向",
		"from_fact_ids": []string{"f_absent"},
	})
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "fact_ref_missing") {
		t.Fatalf("mounting a missing fact = %d %s, want 400 fact_ref_missing", rec.Code, rec.Body.String())
	}
	rec = call(t, s, http.MethodPost, "/api/intents", map[string]any{
		"title":         "挂在有驳回记录事实上的方向",
		"from_fact_ids": []string{rejectedRecord.ID},
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("mounting a reject-recorded fact = %d %s, want 201 (a record is not a state)", rec.Code, rec.Body.String())
	}
	var created model.Intent
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}
	if len(created.FromFactIDs) != 1 || created.FromFactIDs[0] != rejectedRecord.ID {
		t.Fatalf("mounted premise not recorded: %+v", created.FromFactIDs)
	}
}

func TestAuthorWithdrawsOwnFactEvenWithAPassRecord(t *testing.T) {
	f := newAgentFixture(t)
	ev, err := f.p.Store.AddEvidence(model.Evidence{IntentID: f.src.ID, URI: f.src.ID + "/proof.txt", Name: "proof.txt"})
	if err != nil {
		t.Fatal(err)
	}
	fact, err := f.p.Store.AddFact(model.Fact{IntentID: f.src.ID, Kind: "vuln", Title: "有通过记录", EvidenceIDs: []string{ev.ID}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.p.Store.ReviewFact(model.Review{FactID: fact.ID, Verdict: "pass", VerifierRun: "run-fixture"}); err != nil {
		t.Fatal(err)
	}
	rec := f.call(t, f.srcID, http.MethodPost, "/api/facts/"+fact.ID+"/withdraw", map[string]any{"reason": "作者撤回自己的记录"})
	if rec.Code != http.StatusOK {
		t.Fatalf("author withdraw of a pass-recorded fact = %d %s, want 200 (4.1 前是 409)", rec.Code, rec.Body.String())
	}
	got, _ := f.p.Store.FactByID(fact.ID)
	if !got.Withdrawn() {
		t.Fatal("撤回没有落到事实行上")
	}
	if revs := f.p.Store.Reviews(fact.ID); len(revs) != 1 || revs[0].Verdict != "pass" {
		t.Fatalf("撤回改动了复核记录：%+v", revs)
	}
}
