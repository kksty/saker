package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/store"
)

func failedRetryServer(t *testing.T, withMarker bool) (*Server, *blockingExec, model.Intent, model.Run) {
	t.Helper()
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "ledger.json"))
	if err != nil {
		t.Fatal(err)
	}
	ex := &blockingExec{}
	s := New(st, ex, dir, filepath.Join(dir, "cases"))
	s.Timeout = 0
	in, err := st.CreateIntent(model.Intent{Title: "查 /admin 越权", Description: "d"})
	if err != nil {
		t.Fatal(err)
	}
	run, err := st.AddRun(model.Run{IntentID: in.ID})
	if err != nil {
		t.Fatal(err)
	}
	started := time.Now().Add(-2 * time.Minute)
	ended := time.Now().Add(-time.Minute)
	run, err = st.UpdateRun(run.ID, func(r *model.Run) {
		r.Status = model.RunFailed
		r.StopReason = "error"
		r.LastState = "context 37%"
		r.Generation = 1
		r.StartedAt = started
		r.EndedAt = &ended
		r.LastTurnStartedAt = &started
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.UpdateIntent(in.ID, func(i *model.Intent) {
		i.RunID = run.ID
		i.Attempts = 1
		i.StoppedReason = "运行失败：error"
	}); err != nil {
		t.Fatal(err)
	}
	if withMarker {
		writeSayMarker(t, filepath.Join(s.CaseRoot, in.ID))
	}
	t.Cleanup(func() {
		s.CancelAll()
		s.WaitIdle(5 * time.Second)
		time.Sleep(150 * time.Millisecond)
	})
	return s, ex, in, run
}

func TestRetryWithResumeContinuesPreviousSession(t *testing.T) {
	s, ex, in, prev := failedRetryServer(t, true)

	runID, err := s.RetryIntent(in.ID, "补上被夹住的验证", true)
	if err != nil {
		t.Fatalf("resume retry: %v", err)
	}
	waitFor(t, 5*time.Second, func() bool { return len(ex.requests()) == 1 })
	req := ex.requests()[0]
	if !req.Resume {
		t.Fatal("executor request did not continue the session")
	}
	if !strings.Contains(req.Prompt, "上一轮") || !strings.Contains(req.Prompt, "stop_reason") {
		t.Fatalf("resume prompt lacks structured failure data:\n%s", req.Prompt)
	}
	if !strings.HasPrefix(req.Prompt, continuationBriefHeader) {
		t.Fatalf("resume did not lead with the current brief:\n%s", req.Prompt)
	}
	if !strings.Contains(req.Prompt, "## 事实写入") {
		t.Fatalf("resume prompt lacks the current task contract:\n%s", req.Prompt)
	}

	run, ok := s.Store.GetRun(runID)
	if !ok {
		t.Fatal("resumed run missing")
	}
	if run.ContinuedFrom != prev.ID {
		t.Fatalf("continued_from = %q, want %q", run.ContinuedFrom, prev.ID)
	}
	if run.Generation != 2 {
		t.Fatalf("generation = %d, want 2", run.Generation)
	}
	got, _ := s.Store.GetIntent(in.ID)
	if len(got.Notes) == 0 || got.Notes[len(got.Notes)-1].Kind != model.IntentNoteRetry {
		t.Fatalf("retry note missing: %+v", got.Notes)
	}
}

func TestRetryWithResumeRefusesWithoutSession(t *testing.T) {
	s, _, in, _ := failedRetryServer(t, false)

	_, err := s.RetryIntent(in.ID, "", true)
	var re *retryError
	if !errors.As(err, &re) || re.code != "resume_unavailable" {
		t.Fatalf("err = %v, want resume_unavailable", err)
	}
	got, _ := s.Store.GetIntent(in.ID)
	if got.Status != model.StatusPending || got.StoppedReason == "" {
		t.Fatalf("refused retry changed the direction: %+v", got)
	}
	if runs := s.Store.Runs(); len(runs) != 1 {
		t.Fatalf("refused retry started a run: %d runs", len(runs))
	}
}

func TestRetryPreviewExplainsMissingSession(t *testing.T) {
	s, _, in, _ := failedRetryServer(t, false)
	req := httptest.NewRequest(http.MethodGet, "/api/intents/"+in.ID+"/retry-preview", nil)
	req.SetPathValue("id", in.ID)
	rec := httptest.NewRecorder()
	s.retryPreview(rec, req)
	var out struct {
		CanResume   bool   `json:"can_resume"`
		ResumeError string `json:"resume_error"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if out.CanResume || !strings.Contains(out.ResumeError, "会话") {
		t.Fatalf("preview = %+v", out)
	}
}

func TestResumeGoneFallsBackToFreshSession(t *testing.T) {
	s, ex, in, prev := failedRetryServer(t, true)

	s.fallbackToFreshSession(prev.ID, in.ID)
	waitFor(t, 5*time.Second, func() bool { return len(ex.requests()) == 1 })
	if req := ex.requests()[0]; req.Resume {
		t.Fatal("fallback started a resume, not a fresh session")
	}
	var fresh model.Run
	for _, r := range s.Store.Runs() {
		if r.ID != prev.ID {
			fresh = r
		}
	}
	if fresh.ID == "" || fresh.ContinuedFrom != "" || fresh.Generation != 2 {
		t.Fatalf("fallback run = %+v", fresh)
	}
	old, _ := s.Store.GetRun(prev.ID)
	if len(old.Warnings) == 0 || !strings.Contains(old.Warnings[0], "原会话") {
		t.Fatalf("fallback was silent: %+v", old.Warnings)
	}
	if got, _ := s.Store.GetIntent(in.ID); got.Status != model.StatusRunning {
		t.Fatalf("intent after fallback = %+v", got)
	}
}

func TestRetryRollbackLeavesTheRowUnchanged(t *testing.T) {
	s, _, in, _ := failedRetryServer(t, false)
	if _, err := s.Store.UpdateIntent(in.ID, func(i *model.Intent) {
		i.Node = "node-gone"
	}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.retryIntentRun(in.ID, "再试一次", false); err == nil {
		t.Fatal("retry on a missing node should fail to start")
	}
	got, _ := s.Store.GetIntent(in.ID)
	if got.Status != model.StatusPending || got.StoppedBy != "" || got.StoppedReason == "" {
		t.Fatalf("failed retry rewrote the row: %+v", got)
	}
}

func TestRetryStartFailureKeepsTheParkSnapshot(t *testing.T) {
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "ledger.json"))
	if err != nil {
		t.Fatal(err)
	}
	ex := &blockingExec{}
	s := New(st, ex, dir, filepath.Join(dir, "cases"))
	t.Cleanup(func() {
		s.CancelAll()
		s.WaitIdle(5 * time.Second)
		time.Sleep(150 * time.Millisecond)
	})
	in, err := st.CreateIntent(model.Intent{Title: "停放过的方向", Description: "d"})
	if err != nil {
		t.Fatal(err)
	}
	run, err := st.AddRun(model.Run{IntentID: in.ID, Node: "local"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.UpdateRun(run.ID, func(r *model.Run) { r.Status = model.RunFailed; r.EndedAt = nowPtr() }); err != nil {
		t.Fatal(err)
	}
	parkedAt := time.Now().Add(-time.Hour)
	if _, err := st.UpdateIntent(in.ID, func(i *model.Intent) {
		i.Status = model.StatusParked
		i.ParkReason = "等内网出口"
		i.ParkedAt = &parkedAt
		i.ParkedPremiseFactIDs = []string{"f_1"}
		i.ParkedPremiseClaims = map[string]uint64{"f_1": 3}
		i.Node = "node-gone"
	}); err != nil {
		t.Fatal(err)
	}

	if _, _, err := s.retryIntentRun(in.ID, "再试一次", false); err == nil {
		t.Fatal("retry on a missing node should fail to start")
	}
	got, _ := st.GetIntent(in.ID)
	if got.Status != model.StatusParked {
		t.Fatalf("status = %s, want still parked", got.Status)
	}
	if got.ParkReason != "等内网出口" || got.ParkedAt == nil || !got.ParkedAt.Equal(parkedAt) ||
		len(got.ParkedPremiseFactIDs) != 1 || got.ParkedPremiseFactIDs[0] != "f_1" || got.ParkedPremiseClaims["f_1"] != 3 {
		t.Fatalf("failed retry damaged the park snapshot: %+v", got)
	}
}

func nowPtr() *time.Time {
	t := time.Now()
	return &t
}
