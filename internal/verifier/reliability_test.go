package verifier

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/kksty/saker/internal/executor"
	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/store"
)

type gatedExec struct {
	started chan struct{}
	once    sync.Once
	block   chan struct{}
	body    string
	result  executor.Result
	hook    func(executor.Request)
}

func (e *gatedExec) Name() string { return "gated" }

func (e *gatedExec) Run(ctx context.Context, req executor.Request, emit func(executor.Event)) (executor.Result, error) {
	if e.hook != nil {
		e.hook(req)
	}
	if e.body != "" {
		if err := os.WriteFile(filepath.Join(req.WorkDir, VerdictPath), []byte(e.body), 0o600); err != nil {
			return executor.Result{ExitCode: -1}, err
		}
	}
	if e.started != nil {
		e.once.Do(func() { close(e.started) })
	}
	if e.block != nil {
		select {
		case <-e.block:
		case <-ctx.Done():
			return executor.Result{ExitCode: -1, StopReason: "canceled"}, ctx.Err()
		}
	}
	return e.result, nil
}

func TestTimedOutReviewCannotReuseAnEarlierPass(t *testing.T) {
	st, f, root := setup(t)
	pass := &stubExec{body: `{"verdict":"pass","notes":"original claim"}`}
	if _, err := New(st, pass, root).Run(context.Background(), f.ID); err != nil {
		t.Fatal(err)
	}
	firstDir := pass.lastReq.WorkDir
	if _, err := st.UpdateFact(f.ID, func(f *model.Fact) { f.Summary = "changed claim" }); err != nil {
		t.Fatal(err)
	}
	ex := &gatedExec{block: make(chan struct{})}
	v := New(st, ex, root)
	v.Timeout = 20 * time.Millisecond
	_, err := v.Run(context.Background(), f.ID)
	if err == nil {
		t.Fatal("a timed-out review reported a verdict")
	}
	reviews := st.Reviews(f.ID)
	if len(reviews) != 1 || reviews[0].ClaimVersion != 1 {
		t.Fatalf("timed-out review wrote a verdict: %+v", reviews)
	}
	got, _ := st.FactByID(f.ID)
	if got.Withdrawn() || got.ClaimVersion != 2 {
		t.Fatalf("timed-out review changed the fact: %+v", got)
	}
	var run model.Run
	for _, r := range st.Runs() {
		if r.Purpose == "verifier" {
			run = r
		}
	}
	if run.Status != model.RunFailed {
		t.Fatalf("timed-out review run = %+v", run)
	}
	newDir := filepath.Join(root, f.IntentID, ".verify", f.ID, run.ID)
	if newDir == firstDir {
		t.Fatalf("review reused the old run directory: %q", newDir)
	}
	if _, err := os.Stat(filepath.Join(newDir, VerdictPath)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("timed-out run left a consumable receipt: %v", err)
	}
}

func TestCanceledReviewWritesNoVerdict(t *testing.T) {
	st, f, root := setup(t)
	release := make(chan struct{})
	ex := &gatedExec{block: release, started: make(chan struct{})}
	go func() {
		<-ex.started
		close(release)
	}()
	v := New(st, ex, root)
	v.Track = func(string, context.CancelFunc) func() string {
		return func() string { return model.CancelCauseRestart }
	}
	if _, err := v.Run(context.Background(), f.ID); err == nil {
		t.Fatal("a canceled review reported success")
	}
	if reviews := st.Reviews(f.ID); len(reviews) != 0 {
		t.Fatalf("canceled review wrote %d verdict(s): %+v", len(reviews), reviews)
	}
	got, _ := st.FactByID(f.ID)
	if got.Withdrawn() || got.ClaimVersion != f.ClaimVersion {
		t.Fatalf("canceled review changed the fact: %+v", got)
	}
	var verifierRun model.Run
	for _, r := range st.Runs() {
		if r.Purpose == "verifier" {
			verifierRun = r
		}
	}
	if verifierRun.Status != model.RunCanceled || verifierRun.CancelCause != model.CancelCauseRestart {
		t.Fatalf("canceled review run = %+v", verifierRun)
	}
}

func TestClaimCorrectedDuringReviewRejectsTheVerdict(t *testing.T) {
	st, f, root := setup(t)
	ex := &gatedExec{
		body: `{"verdict":"pass","notes":"proved the old row"}`,
		hook: func(executor.Request) {
			if _, err := st.UpdateFact(f.ID, func(fact *model.Fact) {
				fact.Summary = "corrected while the verifier ran"
			}); err != nil {
				t.Errorf("update fact: %v", err)
			}
		},
	}
	_, err := New(st, ex, root).Run(context.Background(), f.ID)
	if !errors.Is(err, store.ErrReviewConflict) {
		t.Fatalf("verdict for a changed claim = %v, want ErrReviewConflict", err)
	}
	if reviews := st.Reviews(f.ID); len(reviews) != 0 {
		t.Fatalf("stale verdict was stored: %+v", reviews)
	}
	got, _ := st.FactByID(f.ID)
	if got.Withdrawn() || got.Summary != "corrected while the verifier ran" {
		t.Fatalf("fact after rejected verdict = %+v", got)
	}
}

func TestErrorTerminalAfterWritingPassIsNotConsumed(t *testing.T) {
	st, f, root := setup(t)
	ex := &failedReceiptExec{result: executor.Result{IsError: true, StopReason: "error"}}
	review, err := New(st, ex, root).Run(context.Background(), f.ID)
	if err == nil {
		t.Fatalf("a failed run reported a verdict: %+v", review)
	}
	if reviews := st.Reviews(f.ID); len(reviews) != 0 {
		t.Fatalf("a failed run's leftover pass became a verdict: %+v", reviews)
	}
	if got, _ := st.FactByID(f.ID); got.Withdrawn() || got.ClaimVersion != f.ClaimVersion {
		t.Fatalf("failed review changed the fact: %+v", got)
	}
	var run model.Run
	for _, r := range st.Runs() {
		if r.Purpose == "verifier" {
			run = r
		}
	}
	if run.Status != model.RunFailed {
		t.Fatalf("run status = %q, want failed", run.Status)
	}
}

func TestStaleReviewVersionIsRefusedAtTheStore(t *testing.T) {
	st, f, root := setup(t)
	_ = root
	if _, err := st.UpdateFact(f.ID, func(f *model.Fact) { f.Summary = "current" }); err != nil {
		t.Fatal(err)
	}
	stale := model.Review{FactID: f.ID, Verdict: "pass", ClaimVersion: f.ClaimVersion, ClaimHash: f.ClaimHash}
	if _, err := st.UpdateFact(f.ID, func(f *model.Fact) { f.Summary = "moved on" }); err != nil {
		t.Fatal(err)
	}
	if _, err := st.ReviewFact(stale); !errors.Is(err, store.ErrReviewConflict) {
		t.Fatalf("stale verdict = %v, want ErrReviewConflict", err)
	}
	if got, _ := st.FactByID(f.ID); got.Withdrawn() || got.Summary != "moved on" {
		t.Fatalf("stale verdict changed the fact: %+v", got)
	}
}
