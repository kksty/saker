package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/node"
	"github.com/kksty/saker/internal/project"
)

func TestBootRecoversProjectThatWasRunning(t *testing.T) {
	dir := t.TempDir()
	mgr, err := project.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	p, err := mgr.Create("acme", "acme.example")
	if err != nil {
		t.Fatal(err)
	}
	if p.IsPaused() {
		t.Fatal("precondition: a new project starts running")
	}
	intentID, runID := seedInterruptedRun(t, p)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	h := newBootHub(ctx, mgr)
	h.start()
	t.Cleanup(func() { shutdownKits(h) })

	if p.IsPaused() {
		t.Fatal("boot left the project paused")
	}
	reopened, err := project.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if reopened.Get(p.ID).IsPaused() || reopened.Get(p.ID).PauseKindOf() != "" {
		t.Fatalf("boot recovery left manifest paused=%v kind=%q",
			reopened.Get(p.ID).IsPaused(), reopened.Get(p.ID).PauseKindOf())
	}
	k := h.kits[p.ID]
	if k == nil || k.dec == nil {
		t.Fatal("boot did not attach a decider")
	}
	if k.dec.Paused() {
		t.Fatal("the decider stayed paused after the restart recovery")
	}
	body := boardBody(t, k)
	if !strings.Contains(body, `"project_paused":false`) {
		t.Fatalf("board reports a pause the recovery had cleared: %s", body)
	}
	if strings.Contains(body, `"project_pause_kind":"restart_pause"`) {
		t.Fatalf("board still reports the boot pause: %s", body)
	}
	if !strings.Contains(body, `"kind":"running"`) {
		t.Fatalf("resume action/state does not classify the project as running: %s", body)
	}

	run, ok := p.Store.GetRun(runID)
	if !ok || run.Status != model.RunCanceled || run.CancelCause != model.CancelCauseRestart {
		t.Fatalf("orphan run after recovery = %+v, want canceled/restart", run)
	}
	in, ok := p.Store.GetIntent(intentID)
	if !ok || in.Status != model.StatusPending {
		t.Fatalf("interrupted direction after recovery = %+v, want pending", in)
	}
}

func TestBootKeepsExplicitPauses(t *testing.T) {
	cases := []struct {
		name string
		kind string
	}{
		{"operator", project.PauseKindManualPause},
		{"commander", project.PauseKindCommanderStandby},
		{"completion", project.PauseKindCompletionStandby},
		{"not started", project.PauseKindNotStarted},
		{"cause-less", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			mgr, err := project.Open(dir)
			if err != nil {
				t.Fatal(err)
			}
			p, err := mgr.Create("acme", "acme.example")
			if err != nil {
				t.Fatal(err)
			}
			if err := p.SetPausedWithKind(true, tc.kind); err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			h := newBootHub(ctx, mgr)
			h.start()
			t.Cleanup(func() { shutdownKits(h) })

			if !p.IsPaused() {
				t.Fatalf("boot resumed a %s pause", tc.name)
			}
			reopened, err := project.Open(dir)
			if err != nil {
				t.Fatal(err)
			}
			if got := reopened.Get(p.ID).PauseKindOf(); got != tc.kind {
				t.Fatalf("boot rewrote pause kind %q to %q", tc.kind, got)
			}
			k := h.kits[p.ID]
			if k == nil || k.dec == nil {
				t.Fatal("boot did not attach a decider")
			}
			if !k.dec.Paused() {
				t.Fatalf("the decider resumed a %s pause", tc.name)
			}
			body := boardBody(t, k)
			if !strings.Contains(body, `"project_paused":true`) {
				t.Fatalf("board does not report the %s pause: %s", tc.name, body)
			}
		})
	}
}

func TestBootRetriesLeftoverRestartPause(t *testing.T) {
	dir := t.TempDir()
	mgr, err := project.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	p, err := mgr.Create("acme", "acme.example")
	if err != nil {
		t.Fatal(err)
	}
	if err := p.SetPausedWithKind(true, project.PauseKindRestart); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	h := newBootHub(ctx, mgr)
	h.start()
	t.Cleanup(func() { shutdownKits(h) })

	if p.IsPaused() || p.PauseKindOf() != "" {
		t.Fatalf("leftover restart pause not recovered: paused=%v kind=%q", p.IsPaused(), p.PauseKindOf())
	}
	if k := h.kits[p.ID]; k == nil || k.dec == nil || k.dec.Paused() {
		t.Fatal("the decider was not re-armed for the leftover restart pause")
	}
}

func TestBootRecoveryIsIdempotentAndYieldsToTheOperator(t *testing.T) {
	dir := t.TempDir()
	mgr, err := project.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	p, err := mgr.Create("acme", "acme.example")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	h := newBootHub(ctx, mgr)
	h.start()
	t.Cleanup(func() { shutdownKits(h) })
	k := h.kits[p.ID]
	if k == nil {
		t.Fatal("boot did not attach the project")
	}
	if k.dec.Paused() {
		t.Fatal("fixture: project should already be recovered")
	}

	k.srv.ResumeAfterRestart()
	if k.dec.Paused() {
		t.Fatal("a repeated recovery paused the decider")
	}

	rec := httptest.NewRecorder()
	k.mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/project/resume", nil))
	if rec.Code != http.StatusConflict {
		t.Fatalf("operator resume after recovery = %d %s, want 409", rec.Code, rec.Body.String())
	}
	var out struct {
		Code string `json:"code"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if out.Code != "already_running" {
		t.Fatalf("operator resume code = %q, want already_running", out.Code)
	}
}

func TestCommanderStandbyPauseKindSurvivesRestart(t *testing.T) {
	dir := t.TempDir()
	mgr, err := project.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	p, err := mgr.Create("acme", "acme.example")
	if err != nil {
		t.Fatal(err)
	}
	if err := p.SetPausedWithKind(true, project.PauseKindCommanderStandby); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	h := newBootHub(ctx, mgr)
	h.start()
	t.Cleanup(func() { shutdownKits(h) })

	k := h.kits[p.ID]
	if k == nil || k.dec == nil {
		t.Fatal("boot did not attach the paused project")
	}
	if !k.dec.Paused() {
		t.Fatal("commander is not paused after restart")
	}
	body := boardBody(t, k)
	if !strings.Contains(body, `"project_pause_kind":"commander_standby"`) {
		t.Fatalf("board lost the commander pause kind: %s", body)
	}
	reopened, err := project.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if got := reopened.Get(p.ID).PauseKindOf(); got != project.PauseKindCommanderStandby {
		t.Fatalf("persisted pause kind = %q after boot, want %q", got, project.PauseKindCommanderStandby)
	}
}

func TestLegacyPauseWithoutCauseIsNotReportedAsManual(t *testing.T) {
	dir := t.TempDir()
	mgr, err := project.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	p, err := mgr.Create("acme", "acme.example")
	if err != nil {
		t.Fatal(err)
	}
	if err := p.SetPaused(true); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	h := newBootHub(ctx, mgr)
	h.start()
	t.Cleanup(func() { shutdownKits(h) })

	if !p.IsPaused() {
		t.Fatal("boot resumed a pause whose cause nobody recorded")
	}
	reopened, err := project.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if got := reopened.Get(p.ID).PauseKindOf(); got != "" {
		t.Fatalf("boot rewrote a legacy pause cause to %q", got)
	}
	body := boardBody(t, h.kits[p.ID])
	if !strings.Contains(body, `"project_pause_kind":"unrecorded"`) {
		t.Fatalf("a cause-less pause was not reported as unrecorded: %s", body)
	}
	if strings.Contains(body, `"project_pause_kind":"manual_pause"`) {
		t.Fatalf("a cause-less pause was attributed to the operator: %s", body)
	}
	if strings.Contains(body, "重启") {
		t.Fatalf("a cause-less pause was explained as a restart: %s", body)
	}
	if !strings.Contains(body, `"reason":"暂停原因未记录：确认现场后点「继续项目」"`) {
		t.Fatalf("the first screen does not say the cause is unrecorded: %s", body)
	}
}

func TestRuntimeAttachKeepsManifestPauseState(t *testing.T) {
	mgr, err := project.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	p, err := mgr.Create("acme", "acme.example")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	h := newBootHub(ctx, mgr)

	k := h.attach(p)
	t.Cleanup(func() { shutdownKits(h) })
	if k == nil || k.dec == nil {
		t.Fatal("runtime attach did not build a decider")
	}
	if k.dec.Paused() {
		t.Fatal("runtime attach paused a running manifest")
	}
}

func newBootHub(ctx context.Context, mgr *project.Manager) *hub {
	return &hub{cfg: hubConfig{Nodes: &node.Registry{}}, mgr: mgr, ctx: ctx, kits: map[string]*kit{}}
}

func seedInterruptedRun(t *testing.T, p *project.Project) (intentID, runID string) {
	t.Helper()
	in, err := p.Store.CreateIntent(model.Intent{Title: "重启前在跑"})
	if err != nil {
		t.Fatal(err)
	}
	run, err := p.Store.AddRun(model.Run{IntentID: in.ID, Node: "local"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.Store.UpdateIntent(in.ID, func(i *model.Intent) {
		i.Status = model.StatusRunning
		i.RunID = run.ID
	}); err != nil {
		t.Fatal(err)
	}
	return in.ID, run.ID
}

func shutdownKits(h *hub) {
	for _, k := range h.kits {
		if k != nil && k.srv != nil {
			k.srv.BeginShutdown()
			k.srv.WaitIdle(2 * time.Second)
		}
	}
}

func boardBody(t *testing.T, k *kit) string {
	t.Helper()
	rec := httptest.NewRecorder()
	k.mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/board", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("board = %d: %s", rec.Code, rec.Body.String())
	}
	return rec.Body.String()
}

func TestBootRecoveryWriteFailureKeepsProjectPausedUntilReconciled(t *testing.T) {
	for _, phase := range []string{"run", "intent"} {
		t.Run(phase, func(t *testing.T) {
			mgr, err := project.Open(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			p, err := mgr.Create("fixture", "fixture.invalid")
			if err != nil {
				t.Fatal(err)
			}
			intentID, runID := seedInterruptedRun(t, p)
			db, err := sql.Open("sqlite", p.Store.Path())
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			if _, err := db.Exec("CREATE TRIGGER fail_boot BEFORE UPDATE ON objects WHEN NEW.kind='" + phase + "' BEGIN SELECT RAISE(ABORT,'fixture boot failure'); END"); err != nil {
				t.Fatal(err)
			}

			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			h := newBootHub(ctx, mgr)
			h.start()
			t.Cleanup(func() { shutdownKits(h) })
			k := h.kits[p.ID]
			if !p.IsPaused() || p.PauseKindOf() != project.PauseKindRestart || !k.dec.Paused() {
				t.Fatal("failed reconciliation released the restart pause")
			}
			body := boardBody(t, k)
			if !strings.Contains(body, "restart_recovery_error") || !strings.Contains(body, runID) || !strings.Contains(body, "fixture boot failure") {
				t.Fatalf("board omitted the failure: %s", body)
			}
			run, _ := p.Store.GetRun(runID)
			want := model.RunRunning
			if phase == "intent" {
				want = model.RunCanceled
			}
			if run.Status != want {
				t.Fatalf("after failed %s write, got %s, want %s", phase, run.Status, want)
			}
			resume := func() *httptest.ResponseRecorder {
				rec := httptest.NewRecorder()
				k.mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/project/resume", nil))
				return rec
			}
			if rec := resume(); rec.Code != http.StatusConflict || !p.IsPaused() || len(p.Store.Runs()) != 1 {
				t.Fatalf("resume during failure = %d %s", rec.Code, rec.Body.String())
			}
			if _, err := db.Exec("DROP TRIGGER fail_boot"); err != nil {
				t.Fatal(err)
			}
			if rec := resume(); rec.Code != http.StatusOK || p.IsPaused() {
				t.Fatalf("resume after repair = %d %s", rec.Code, rec.Body.String())
			}
			in, _ := p.Store.GetIntent(intentID)
			run, _ = p.Store.GetRun(runID)
			if in.Status != model.StatusPending || in.RunID != runID || run.Status != model.RunCanceled || len(p.Store.Runs()) != 1 {
				t.Fatalf("reconciliation after retry: intent=%+v run=%+v", in, run)
			}
		})
	}
}
