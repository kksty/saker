package verifier

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kksty/saker/internal/executor"
	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/store"
)

// dialFailExec models "the host was not reachable": the executor is called but
// no model turn happens, exactly like the 1-second connectex failure that hit
// the real instance. It returns an error instead of a result.
type dialFailExec struct {
	called bool
}

func (e *dialFailExec) Name() string { return "dial-fail" }

func (e *dialFailExec) Run(ctx context.Context, req executor.Request, emit func(executor.Event)) (executor.Result, error) {
	e.called = true
	return executor.Result{}, errors.New("aop: 连接 ws://127.0.0.1:18799/cyber.rpc: connectex: 连接尝试失败")
}

// "We never asked" and "we asked and could not tell" are different facts about
// the ledger. A review whose model turn never started must not write a verdict:
// needs_evidence is terminal for the automatic queue, so one dropped loopback
// SYN would permanently retire a real finding from review.
func TestReviewThatNeverStartedWritesNoVerdict(t *testing.T) {
	st, factID, cases := reviewFixture(t)
	ex := &dialFailExec{}

	review, err := New(st, ex, cases).Run(context.Background(), factID)
	if err == nil {
		t.Fatalf("a review that never started reported a verdict: %+v", review)
	}
	if !ex.called {
		t.Fatal("the executor was never asked: the fixture does not exercise a transport failure")
	}

	// 1. No verdict for this fact at any version.
	for _, r := range st.Snapshot().Reviews {
		if r.FactID == factID {
			t.Fatalf("a review that never ran wrote a verdict: %+v", r)
		}
	}
	// 2. The fact stays review-eligible and unchanged, and the run carries the
	// reason. Eligibility is a recorded fact (active vuln/cred), not a status.
	got, _ := st.FactByID(factID)
	if !store.ReviewEligible(got) {
		t.Fatalf("fact is no longer review-eligible after a transport failure: %+v", got)
	}
	if got.Withdrawn() || got.ClaimVersion != 1 {
		t.Fatalf("transport failure changed the fact: %+v", got)
	}
	run := lastVerifierRun(t, st)
	if run.Status != model.RunFailed {
		t.Fatalf("run status = %q, want failed", run.Status)
	}
	if !strings.Contains(run.ExitReason, "connectex") {
		t.Fatalf("run exit reason lost the transport cause: %q", run.ExitReason)
	}
}

// The other half of the rule: a run that DID end normally but left no usable
// verdict is an attempt, not a judgment about the assertion. "The reviewer did
// not hand in" must not read as "the model judged the evidence insufficient".
func TestReviewThatEndedWithoutAVerdictRecordsAnAttemptNotAJudgment(t *testing.T) {
	st, factID, cases := reviewFixture(t)
	ex := &stubExec{} // exits 0, writes no verdict file

	review, err := New(st, ex, cases).Run(context.Background(), factID)
	if err != nil {
		t.Fatalf("a normal end without a verdict should record the attempt, got error: %v", err)
	}
	if review.Kind != model.ReviewKindAttempt || review.IsJudgment() {
		t.Fatalf("review kind = %q, want an attempt record: %+v", review.Kind, review)
	}
	// The cause is platform text, not a reviewer's note: it must not be quoted
	// as the model's opinion.
	if review.Notes != "" {
		t.Fatalf("system diagnosis leaked into the reviewer's notes: %q", review.Notes)
	}
	if !strings.Contains(review.Diagnostic, "没有给出可用判定") || !strings.Contains(review.Diagnostic, VerdictPath) {
		t.Fatalf("diagnostic = %q, want the missing-verdict reason and file name", review.Diagnostic)
	}
	if reviews := st.Reviews(factID); len(reviews) != 1 || reviews[0].Kind != model.ReviewKindAttempt {
		t.Fatalf("attempt record = %+v", reviews)
	}
	// Every judgment reader skips it: the assertion still has no valid judgment.
	f, _ := st.FactByID(factID)
	if _, ok := model.LatestReviewForClaim(f, st.Reviews(factID)); ok {
		t.Fatal("an attempt was returned as the latest valid judgment")
	}
}

// An invalid verdict file is the same kind of attempt: the run finished, the
// file cannot be used, and the platform says why without inventing a judgment.
func TestReviewInvalidVerdictFileRecordsAnAttempt(t *testing.T) {
	for _, body := range []string{"not json", `{"verdict":"approved"}`, `{"verdict":"reject"}`} {
		st, factID, cases := reviewFixture(t)
		review, err := New(st, &stubExec{body: body}, cases).Run(context.Background(), factID)
		if err != nil {
			t.Fatalf("body %q: %v", body, err)
		}
		if review.Kind != model.ReviewKindAttempt || !strings.Contains(review.Diagnostic, "没有给出可用判定") {
			t.Fatalf("body %q: review = %+v", body, review)
		}
		if review.Notes != "" {
			t.Fatalf("body %q: notes carry the platform diagnostic: %q", body, review.Notes)
		}
	}
}

// A pass with no notes/proof is still a judgment the model delivered; the gap
// is "no stated basis". The platform records it as-is (empty notes), never fills
// a reason in and never turns it into a non-judgment.
func TestReviewPassWithoutBasisIsAJudgmentWithAnEmptyReason(t *testing.T) {
	st, factID, cases := reviewFixture(t)
	review, err := New(st, &stubExec{body: `{"verdict":"pass"}`}, cases).Run(context.Background(), factID)
	if err != nil {
		t.Fatal(err)
	}
	if !review.IsJudgment() || review.Verdict != "pass" {
		t.Fatalf("review = %+v, want a pass judgment", review)
	}
	if review.Notes != "" || review.Diagnostic != "" {
		t.Fatalf("a basis-less pass had text invented for it: notes=%q diagnostic=%q", review.Notes, review.Diagnostic)
	}
	f, _ := st.FactByID(factID)
	if got, ok := model.LatestReviewForClaim(f, st.Reviews(factID)); !ok || got.Verdict != "pass" {
		t.Fatalf("latest judgment = %+v ok=%v, want the pass", got, ok)
	}
}

// The masking case from the review note: one reasoned judgment first, then an
// attempt that handed in nothing. The attempt must not hide the judgment.
func TestReviewAttemptDoesNotMaskTheEarlierJudgment(t *testing.T) {
	st, factID, cases := reviewFixture(t)
	v := New(st, &stubExec{body: `{"verdict":"pass","notes":"重跑一致，200 可见全部订单"}`}, cases)
	if _, err := v.Run(context.Background(), factID); err != nil {
		t.Fatal(err)
	}
	attempt, err := New(st, &stubExec{}, cases).Run(context.Background(), factID)
	if err != nil {
		t.Fatal(err)
	}
	if attempt.Kind != model.ReviewKindAttempt {
		t.Fatalf("second run kind = %q", attempt.Kind)
	}
	f, _ := st.FactByID(factID)
	latest, ok := model.LatestReviewForClaim(f, st.Reviews(factID))
	if !ok || latest.Verdict != "pass" || !strings.Contains(latest.Notes, "200") {
		t.Fatalf("latest valid judgment = %+v ok=%v, want the earlier reasoned pass", latest, ok)
	}
	lastAttempt, ok := model.LatestAttemptForClaim(f, st.Reviews(factID))
	if !ok || lastAttempt.Kind != model.ReviewKindAttempt {
		t.Fatalf("latest attempt = %+v ok=%v, want the failed attempt", lastAttempt, ok)
	}
}

func reviewFixture(t *testing.T) (*store.Store, string, string) {
	t.Helper()
	root := t.TempDir()
	cases := filepath.Join(root, "cases")
	if err := os.MkdirAll(filepath.Join(cases, "in_1"), 0o755); err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(filepath.Join(root, "ledger.json"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	// The reviewer is given the cited bytes: a finding with no preserved evidence
	// is never admitted to review at all (the store refuses a pass without it), so
	// a fixture that wants to exercise run mechanics must cite material.
	if err := os.WriteFile(filepath.Join(cases, "in_1", "proof.txt"), []byte("GET /admin -> 200\nadmin password: redacted"), 0o644); err != nil {
		t.Fatal(err)
	}
	ev, err := st.AddEvidence(model.Evidence{IntentID: "in_1", URI: "in_1/proof.txt", Name: "proof.txt"})
	if err != nil {
		t.Fatal(err)
	}
	f, err := st.AddFact(model.Fact{
		IntentID:    "in_1",
		Kind:        "vuln",
		Title:       "操作日志明文记录管理员登录口令",
		EvidenceIDs: []string{ev.ID},
		Origin:      model.OriginDeclared,
	})
	if err != nil {
		t.Fatal(err)
	}
	return st, f.ID, cases
}

func lastVerifierRun(t *testing.T, st *store.Store) model.Run {
	t.Helper()
	var last model.Run
	found := false
	for _, r := range st.Snapshot().Runs {
		if r.Purpose == "verifier" {
			last = r
			found = true
		}
	}
	if !found {
		t.Fatal("no verifier run recorded")
	}
	return last
}
