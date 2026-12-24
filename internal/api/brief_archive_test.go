package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"

	"github.com/kksty/saker/internal/executor"
	"github.com/kksty/saker/internal/model"
)

type briefExec struct {
	mu      sync.Mutex
	prompts []string
	fail    bool
}

func (e *briefExec) Name() string { return "brief" }

func (e *briefExec) Run(_ context.Context, req executor.Request, emit func(executor.Event)) (executor.Result, error) {
	e.mu.Lock()
	e.prompts = append(e.prompts, req.Prompt)
	e.mu.Unlock()
	emit(executor.Event{Kind: executor.KindSession, Text: "actual-model"})
	if e.fail {
		return executor.Result{ExitCode: 1, Output: "boom"}, errors.New("boom")
	}
	return executor.Result{ExitCode: 0, StopReason: "completed"}, nil
}

func (e *briefExec) promptAt(i int) string {
	e.mu.Lock()
	defer e.mu.Unlock()
	if i >= len(e.prompts) {
		return ""
	}
	return e.prompts[i]
}

func (e *briefExec) count() int {
	e.mu.Lock()
	defer e.mu.Unlock()
	return len(e.prompts)
}

func TestFreshDispatchArchivesBrief(t *testing.T) {
	s, p := newBindingServer(t)
	if err := p.SetNodeBinding([]string{"local"}, "local"); err != nil {
		t.Fatal(err)
	}
	ex := &briefExec{}
	s.Exec = ex
	in, err := p.Store.CreateIntent(model.Intent{Title: "验证 /admin", Description: "只读"})
	if err != nil {
		t.Fatal(err)
	}
	runID, err := s.StartRun(in.ID)
	if err != nil {
		t.Fatal(err)
	}
	waitRun(t, p, runID)
	run, ok := p.Store.GetRun(runID)
	if !ok {
		t.Fatal("run missing")
	}
	if run.BriefPath == "" || !strings.Contains(run.BriefPath, ".saker/briefs/"+runID+".md") {
		t.Fatalf("brief path = %q", run.BriefPath)
	}
	abs := filepath.Join(p.CaseDir, filepath.FromSlash(run.BriefPath))
	data, err := os.ReadFile(abs)
	if err != nil {
		t.Fatalf("archived brief missing: %v", err)
	}
	if string(data) != ex.promptAt(0) {
		t.Fatalf("archived brief is not the dispatched prompt:\nfile=%q\nprompt=%q", data, ex.promptAt(0))
	}
	if runtime.GOOS != "windows" {
		info, err := os.Stat(abs)
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode().Perm() != 0o600 {
			t.Fatalf("brief mode = %o, want 600", info.Mode().Perm())
		}
	}

	runs := call(t, s, http.MethodGet, "/api/runs", nil)
	if !strings.Contains(runs.Body.String(), `"brief_path"`) || !strings.Contains(runs.Body.String(), runID) {
		t.Fatalf("/api/runs does not expose brief_path: %s", runs.Body.String())
	}
	for _, e := range p.Store.Snapshot().Evidence {
		if strings.Contains(e.URI, ".saker/") {
			t.Fatalf("ingest harvested a .saker file as evidence: %+v", e)
		}
	}
}

func TestResumeArchivesTheBriefItActuallyCarried(t *testing.T) {
	s, p := newBindingServer(t)
	if err := p.SetNodeBinding([]string{"local"}, "local"); err != nil {
		t.Fatal(err)
	}
	ex := &briefExec{fail: true}
	s.Exec = ex
	in, err := p.Store.CreateIntent(model.Intent{Title: "意图"})
	if err != nil {
		t.Fatal(err)
	}
	run1ID, err := s.StartRun(in.ID)
	if err != nil {
		t.Fatal(err)
	}
	waitRun(t, p, run1ID)
	run1, _ := p.Store.GetRun(run1ID)
	if run1.BriefPath == "" {
		t.Fatal("the first dispatch did not archive its brief")
	}

	resumeID, err := s.startRunWith(in.ID, "## 续话\n继续原来的意图", run1ID, true, true)
	if err != nil {
		t.Fatal(err)
	}
	waitRun(t, p, resumeID)
	resumeRun, _ := p.Store.GetRun(resumeID)
	if resumeRun.BriefPath == "" || resumeRun.BriefPath == run1.BriefPath {
		t.Fatalf("resume brief path = %q (first %q)", resumeRun.BriefPath, run1.BriefPath)
	}
	archived, err := os.ReadFile(filepath.Join(p.CaseDir, filepath.FromSlash(resumeRun.BriefPath)))
	if err != nil {
		t.Fatalf("resume brief missing: %v", err)
	}
	for _, want := range []string{continuationBriefHeader, "## 续话", "## 事实写入"} {
		if !strings.Contains(string(archived), want) {
			t.Fatalf("resume brief lacks %q:\n%s", want, archived)
		}
	}

	run2ID, err := s.StartRun(in.ID)
	if err != nil {
		t.Fatal(err)
	}
	waitRun(t, p, run2ID)
	run2, _ := p.Store.GetRun(run2ID)
	if run2.BriefPath == "" || run2.BriefPath == run1.BriefPath {
		t.Fatalf("retry brief path = %q (first %q)", run2.BriefPath, run1.BriefPath)
	}
	for _, rel := range []string{run1.BriefPath, run2.BriefPath} {
		if _, err := os.Stat(filepath.Join(p.CaseDir, filepath.FromSlash(rel))); err != nil {
			t.Fatalf("archived brief %q missing: %v", rel, err)
		}
	}
	if ex.promptAt(0) == ex.promptAt(1) {
		t.Fatal("the two fresh dispatches had the same prompt; the fixture does not exercise multiple files")
	}
}

func TestResumeSendsTheCurrentBriefNotTheSessionCopy(t *testing.T) {
	s, p := newBindingServer(t)
	if err := p.SetNodeBinding([]string{"local"}, "local"); err != nil {
		t.Fatal(err)
	}
	ex := &briefExec{fail: true}
	s.Exec = ex
	in, err := p.Store.CreateIntent(model.Intent{Title: "意图", Eval: "旧验收：拿到 200 响应"})
	if err != nil {
		t.Fatal(err)
	}
	run1ID, err := s.StartRun(in.ID)
	if err != nil {
		t.Fatal(err)
	}
	waitRun(t, p, run1ID)
	if !strings.Contains(ex.promptAt(0), "旧验收") {
		t.Fatalf("fixture: first dispatch lacks the acceptance text:\n%s", ex.promptAt(0))
	}

	if _, err := p.Store.UpdateIntent(in.ID, func(i *model.Intent) { i.Eval = "新验收：拿到导出文件的哈希" }); err != nil {
		t.Fatal(err)
	}
	resumeID, err := s.startRunWith(in.ID, "继续原来的意图", run1ID, true, true)
	if err != nil {
		t.Fatal(err)
	}
	waitRun(t, p, resumeID)
	prompt := ex.promptAt(1)
	if !strings.HasPrefix(prompt, continuationBriefHeader) {
		t.Fatalf("continuation prompt does not lead with the authoritative header:\n%s", prompt)
	}
	if !strings.Contains(prompt, "新验收：拿到导出文件的哈希") {
		t.Fatalf("continuation prompt lacks the current acceptance text:\n%s", prompt)
	}
	if strings.Contains(prompt, "旧验收：拿到 200 响应") {
		t.Fatalf("continuation prompt re-sent the stale acceptance text:\n%s", prompt)
	}
	if !strings.Contains(prompt, "继续原来的意图") {
		t.Fatalf("continuation text lost:\n%s", prompt)
	}
}

func TestArchivedBriefRedactsKnownSecrets(t *testing.T) {
	const secret = "sk-super-secret-123456"
	s := &Server{CaseRoot: t.TempDir()}
	s.Secrets = func() []string { return []string{secret} }
	workDir := filepath.Join(s.CaseRoot, "in_1")
	rel, digest, size, err := s.archiveBrief(workDir, "r_secret", "前 "+secret+" 后")
	if err != nil {
		t.Fatal(err)
	}
	if digest == "" || size == 0 {
		t.Fatalf("archive returned digest=%q size=%d", digest, size)
	}
	data, err := os.ReadFile(filepath.Join(s.CaseRoot, filepath.FromSlash(rel)))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), secret) {
		t.Fatalf("archived brief kept a known secret: %s", data)
	}
	if !strings.Contains(string(data), "***") {
		t.Fatalf("archived brief was not redacted: %s", data)
	}
}

func TestBriefArchiveRecordsWriteFailureAndPathWritebackGap(t *testing.T) {
	s, p := newBindingServer(t)
	if err := p.SetNodeBinding([]string{"local"}, "local"); err != nil {
		t.Fatal(err)
	}
	ex := &briefExec{}
	s.Exec = ex
	in, err := p.Store.CreateIntent(model.Intent{Title: "验证 /admin", Description: "只读"})
	if err != nil {
		t.Fatal(err)
	}
	caseDir := filepath.Join(p.CaseDir, in.ID)
	if err := os.MkdirAll(filepath.Join(caseDir, ".saker"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(caseDir, ".saker", "briefs"), []byte("not a dir"), 0o644); err != nil {
		t.Fatal(err)
	}
	runID, err := s.StartRun(in.ID)
	if err != nil {
		t.Fatal(err)
	}
	waitRun(t, p, runID)
	run, _ := p.Store.GetRun(runID)
	if run.BriefArchive == nil || run.BriefArchive.Status != model.BriefArchiveWriteFailed || run.BriefArchive.Error == "" {
		t.Fatalf("write failure not recorded: %+v", run.BriefArchive)
	}
	if run.BriefPath != "" {
		t.Fatalf("a failed archive claims a path: %q", run.BriefPath)
	}

	s2, p2 := newBindingServer(t)
	if err := p2.SetNodeBinding([]string{"local"}, "local"); err != nil {
		t.Fatal(err)
	}
	s2.Exec = &briefExec{}
	in2, err := p2.Store.CreateIntent(model.Intent{Title: "验证 /admin", Description: "只读"})
	if err != nil {
		t.Fatal(err)
	}
	old := writeBriefArchivePath
	writeBriefArchivePath = func(*Server, string, string, string, int) error {
		return errors.New("ledger writeback unavailable")
	}
	defer func() { writeBriefArchivePath = old }()
	runID2, err := s2.StartRun(in2.ID)
	if err != nil {
		t.Fatal(err)
	}
	waitRun(t, p2, runID2)
	run2, _ := p2.Store.GetRun(runID2)
	if run2.BriefArchive == nil || run2.BriefArchive.Status != model.BriefArchivePending {
		t.Fatalf("path writeback gap not recorded as pending: %+v", run2.BriefArchive)
	}
	if run2.BriefPath != "" {
		t.Fatalf("a pending archive claims a committed path: %q", run2.BriefPath)
	}
	archived := filepath.Join(p2.CaseDir, in2.ID, ".saker", "briefs", runID2+".md")
	if _, err := os.Stat(archived); err != nil {
		t.Fatalf("the file the run actually read is missing from disk: %v", err)
	}
	body := call(t, s2, http.MethodGet, "/api/runs", nil).Body.String()
	if !strings.Contains(body, `"brief_archive"`) || !strings.Contains(body, model.BriefArchivePending) {
		t.Fatalf("/api/runs does not expose the archive state: %s", body)
	}
}

func TestRunBriefPathJSONCompatibility(t *testing.T) {
	var old model.Run
	if err := json.Unmarshal([]byte(`{"id":"r_old","status":"done"}`), &old); err != nil {
		t.Fatal(err)
	}
	if old.BriefPath != "" {
		t.Fatalf("old run grew a brief path: %q", old.BriefPath)
	}
	raw, err := json.Marshal(model.Run{ID: "r_plain"})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "brief_path") {
		t.Fatalf("omitempty did not drop an empty path: %s", raw)
	}
	raw, err = json.Marshal(model.Run{ID: "r_new", BriefPath: "in_1/.saker/briefs/r_new.md"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), `"brief_path":"in_1/.saker/briefs/r_new.md"`) {
		t.Fatalf("brief_path missing: %s", raw)
	}
}
