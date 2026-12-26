package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kksty/saker/internal/api"
	"github.com/kksty/saker/internal/collab"
	"github.com/kksty/saker/internal/decider"
	"github.com/kksty/saker/internal/ioa"
	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/project"
)

func seedCompletedGoal(t *testing.T, p *project.Project) model.Goal {
	t.Helper()
	e, err := p.Store.AddEvidence(model.Evidence{URI: "in_fixture/proof.txt"})
	if err != nil {
		t.Fatal(err)
	}
	f, err := p.Store.AddFact(model.Fact{Kind: "host", Title: "旧目标依据", EvidenceIDs: []string{e.ID}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.Store.ReviewFact(model.Review{FactID: f.ID, Verdict: "pass", VerifierRun: "run-fixture"}); err != nil {
		t.Fatal(err)
	}
	g, err := p.Store.AddGoal(model.Goal{Statement: "旧目标：拿到一条可复核证据"})
	if err != nil {
		t.Fatal(err)
	}
	met, err := p.Store.PinGoal(g.ID, e.ID, "已核验", []string{f.ID})
	if err != nil {
		t.Fatal(err)
	}
	return met
}

func TestBootMigratesLegacyCompletionStandbyToIdleWithoutCommanderRound(t *testing.T) {
	dir := t.TempDir()
	mgr, err := project.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	p, err := mgr.Create("acme", "acme.example")
	if err != nil {
		t.Fatal(err)
	}
	seedCompletedGoal(t, p)
	if err := p.SetPausedWithKind(true, project.PauseKindCompletionStandby); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	h := newBootHub(ctx, mgr)
	h.start()
	t.Cleanup(func() { shutdownKits(h) })

	if p.IsPaused() || p.PauseKindOf() != "" {
		t.Fatalf("boot kept legacy completion standby: paused=%v kind=%q", p.IsPaused(), p.PauseKindOf())
	}
	k := h.kits[p.ID]
	if k == nil || k.dec == nil {
		t.Fatal("boot did not attach a decider")
	}
	if k.dec.Paused() {
		t.Fatal("boot left the commander paused after completion migration")
	}
	if got := k.dec.Status().Rounds; got != 0 {
		t.Fatalf("boot migration spent %d commander rounds", got)
	}
	body := boardBody(t, k)
	if strings.Contains(body, `"project_paused":true`) {
		t.Fatalf("board still reports a pause after completion migration: %s", body)
	}
	if strings.Contains(body, `"project_pause_kind":"completion_standby"`) {
		t.Fatalf("board still reports completion_standby: %s", body)
	}
	reopened, err := project.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if reopened.Get(p.ID).IsPaused() {
		t.Fatal("legacy completion standby remained paused on disk")
	}
}

func TestCompletedIdleIgnoresMechanicalNoticeAndWakesForOperatorMessage(t *testing.T) {
	root := t.TempDir()
	mgr, err := project.Open(filepath.Join(root, "projects"))
	if err != nil {
		t.Fatal(err)
	}
	p, err := mgr.Create("acme", "acme.example")
	if err != nil {
		t.Fatal(err)
	}
	seedCompletedGoal(t, p)
	srv := api.New(p.Store, nil, root, p.CaseDir)
	r := decider.NewRunner(p.Store, nil, "")
	r.ModelName = "fixture"
	r.Debounce = 5 * time.Millisecond
	r.Heartbeat = time.Hour
	calls := make(chan struct{}, 4)
	r.Commander = func(context.Context, string, bool) (decider.RoundResult, error) {
		calls <- struct{}{}
		return decider.RoundResult{}, nil
	}
	r.Settled = srv.CompletionIdle
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	r.Start(ctx)
	h := &hub{kits: map[string]*kit{p.ID: {proj: p, srv: srv, dec: r}}}
	mail := func(id string, content map[string]any) ioa.Record {
		return ioa.Record{
			IOAMessageID: id,
			Envelope:     &ioa.Envelope{Version: 1, Event: ioa.EventMessage, Target: ioa.Address{SessionID: commanderSentinel(p.ID)}},
			Content:      content,
		}
	}

	if err := h.onNativeIOA(mail("notice-1", map[string]any{
		"text": "f_1 v2", "saker_from": model.NoticeSenderID, "kind": model.NoticeKindFact,
	})); err != nil {
		t.Fatal(err)
	}
	select {
	case <-calls:
		t.Fatal("a mechanical fact notice started a completed commander")
	case <-time.After(150 * time.Millisecond):
	}
	for _, reason := range p.Store.CommanderAttention().Reasons {
		if reason.Code == "native_request" {
			t.Fatalf("a mechanical notice created a native_request attention: %+v", reason)
		}
	}
	if err := h.onNativeIOA(mail("instruction-1", map[string]any{
		"text": "永久消息已更新", "saker_from": collab.OperatorID, "kind": "instruction",
	})); err != nil {
		t.Fatal(err)
	}
	select {
	case <-calls:
		t.Fatal("an instruction notice started a completed commander")
	case <-time.After(150 * time.Millisecond):
	}
	for _, reason := range p.Store.CommanderAttention().Reasons {
		if reason.Code == "native_request" {
			t.Fatalf("an instruction notice created a native_request attention: %+v", reason)
		}
	}

	if err := h.onNativeIOA(mail("operator-1", map[string]any{
		"text": "请再补一次只读说明", "saker_from": collab.OperatorID,
	})); err != nil {
		t.Fatal(err)
	}
	select {
	case <-calls:
	case <-time.After(5 * time.Second):
		t.Fatal("an operator message did not wake the completed commander")
	}
	time.Sleep(200 * time.Millisecond)
	select {
	case <-calls:
		t.Fatal("the supplementary operator round looped")
	default:
	}
	if got := r.Status().Rounds; got != 1 {
		t.Fatalf("commander rounds = %d, want 1", got)
	}
	if p.IsPaused() || r.Paused() {
		t.Fatal("the supplementary round paused the completed project")
	}
}

func TestLegacyCompletionStandbyOperatorMessageClearsPauseAndWakesWithoutResume(t *testing.T) {
	root := t.TempDir()
	mgr, err := project.Open(filepath.Join(root, "projects"))
	if err != nil {
		t.Fatal(err)
	}
	p, err := mgr.Create("acme", "acme.example")
	if err != nil {
		t.Fatal(err)
	}
	seedCompletedGoal(t, p)
	if err := p.SetPausedWithKind(true, project.PauseKindCompletionStandby); err != nil {
		t.Fatal(err)
	}
	srv := api.New(p.Store, nil, root, p.CaseDir)
	srv.Project = p
	srv.SetPaused(true)
	srv.RestorePauseKind(project.PauseKindCompletionStandby)
	srv.NativeInbox = func(participant, after string) ([]api.NativeMessage, error) {
		if participant != collab.CommanderID {
			return nil, nil
		}
		return []api.NativeMessage{{IOAMessageID: "m-old", EventID: "e-old", From: collab.OperatorID,
			To: participant, Text: "旧的补测说明", Status: "saved"}}, nil
	}
	r := decider.NewRunner(p.Store, nil, "")
	r.ModelName = "fixture"
	r.Debounce = 5 * time.Millisecond
	r.Heartbeat = time.Hour
	calls := make(chan struct{}, 4)
	r.Commander = func(context.Context, string, bool) (decider.RoundResult, error) {
		calls <- struct{}{}
		return decider.RoundResult{}, nil
	}
	r.Settled = srv.CompletionIdle
	srv.Decider = r
	r.PauseFor("旧完成待命")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	r.Start(ctx)
	h := &hub{kits: map[string]*kit{p.ID: {proj: p, srv: srv, dec: r}}}
	mail := ioa.Record{
		IOAMessageID: "operator-legacy",
		Envelope:     &ioa.Envelope{Version: 1, Event: ioa.EventMessage, Target: ioa.Address{SessionID: commanderSentinel(p.ID)}},
		Content:      map[string]any{"text": "再补测一次", "saker_from": collab.OperatorID},
	}
	if err := h.onNativeIOA(mail); err != nil {
		t.Fatal(err)
	}
	if p.IsPaused() || p.PauseKindOf() != "" || r.Paused() {
		t.Fatalf("operator message left legacy completion standby paused: paused=%v kind=%q decider=%v",
			p.IsPaused(), p.PauseKindOf(), r.Paused())
	}
	if reasons := p.Store.CommanderAttention().Reasons; len(reasons) == 0 {
		t.Fatal("operator message created no commander attention")
	}
	select {
	case <-calls:
	case <-time.After(5 * time.Second):
		t.Fatal("an operator message did not clear legacy completion standby and wake the commander")
	}
	time.Sleep(200 * time.Millisecond)
	select {
	case <-calls:
		t.Fatal("the legacy standby message round looped")
	default:
	}
	if p.IsPaused() || p.PauseKindOf() != "" || r.Paused() {
		t.Fatalf("legacy completion standby remained paused: paused=%v kind=%q decider=%v",
			p.IsPaused(), p.PauseKindOf(), r.Paused())
	}
	if got := r.Status().Rounds; got != 1 {
		t.Fatalf("commander rounds = %d, want 1", got)
	}
}

func TestSavingInstructionInCompletedIdleRunsOnceAndDelayedNoticeDoesNotWake(t *testing.T) {
	root := t.TempDir()
	mgr, err := project.Open(filepath.Join(root, "projects"))
	if err != nil {
		t.Fatal(err)
	}
	p, err := mgr.Create("acme", "acme.example")
	if err != nil {
		t.Fatal(err)
	}
	seedCompletedGoal(t, p)
	srv := api.New(p.Store, nil, root, p.CaseDir)
	srv.Project = p
	r := decider.NewRunner(p.Store, nil, "")
	r.ModelName = "fixture"
	r.Debounce = 5 * time.Millisecond
	r.Heartbeat = time.Hour
	calls := make(chan struct{}, 4)
	r.Commander = func(context.Context, string, bool) (decider.RoundResult, error) {
		calls <- struct{}{}
		return decider.RoundResult{}, nil
	}
	r.Settled = srv.CompletionIdle
	srv.Decider = r
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	r.Start(ctx)

	var posts []api.PostMessageRequest
	srv.PostMessage = func(_ context.Context, req api.PostMessageRequest) (string, error) {
		posts = append(posts, req)
		return "ioa-instruction", nil
	}
	mux := http.NewServeMux()
	srv.Register(mux)
	req := httptest.NewRequest(http.MethodPost, "/api/instructions", strings.NewReader(`{"text":"只读补测时保留原件","idempotency_key":"k-instruction"}`))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("save instruction = %d: %s", rec.Code, rec.Body.String())
	}
	select {
	case <-calls:
	case <-time.After(5 * time.Second):
		t.Fatal("saving an instruction did not wake the completed commander")
	}
	if len(posts) == 0 || posts[0].Kind != "instruction" || posts[0].From != collab.OperatorID || posts[0].ToParticipantID != collab.CommanderID {
		t.Fatalf("instruction notices = %+v, want one operator instruction notice to the commander", posts)
	}

	h := &hub{kits: map[string]*kit{p.ID: {proj: p, srv: srv, dec: r}}}
	notice := ioa.Record{
		IOAMessageID: "instruction-delayed",
		Envelope:     &ioa.Envelope{Version: 1, Event: ioa.EventMessage, Target: ioa.Address{SessionID: commanderSentinel(p.ID)}},
		Content: map[string]any{
			"text": posts[0].Text, "saker_from": posts[0].From, "kind": posts[0].Kind,
		},
	}
	if err := h.onNativeIOA(notice); err != nil {
		t.Fatal(err)
	}
	time.Sleep(200 * time.Millisecond)
	select {
	case <-calls:
		t.Fatal("the delayed instruction notice woke a second commander round")
	default:
	}
	if got := r.Status().Rounds; got != 1 {
		t.Fatalf("commander rounds = %d, want 1", got)
	}
}
