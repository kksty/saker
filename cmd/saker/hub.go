package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"mime"
	"net/http"
	"os"
	pathpkg "path"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/kksty/saker/internal/aopexec"
	"github.com/kksty/saker/internal/api"
	"github.com/kksty/saker/internal/bundle"
	"github.com/kksty/saker/internal/collab"
	"github.com/kksty/saker/internal/decider"
	"github.com/kksty/saker/internal/evidence"
	"github.com/kksty/saker/internal/executor"
	"github.com/kksty/saker/internal/fleet"
	"github.com/kksty/saker/internal/host"
	"github.com/kksty/saker/internal/ioa"
	"github.com/kksty/saker/internal/kb"
	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/node"
	"github.com/kksty/saker/internal/pocs"
	"github.com/kksty/saker/internal/project"
	"github.com/kksty/saker/internal/report"
	"github.com/kksty/saker/internal/settings"
	"github.com/kksty/saker/internal/store"
	"github.com/kksty/saker/internal/verifier"
	"github.com/kksty/saker/internal/vulnlib"
	"github.com/kksty/saker/internal/web"
)

type hubConfig struct {
	DataDir      string
	Nodes        *node.Registry
	APIBase      string
	ConsoleToken string
	Collab       *collab.Registry
	SessionEnv   string
	LocalHost    *host.Host

	IOA            *ioa.Observer
	Timeout        time.Duration
	MaxEvidence    int
	Scope          string
	Skills         []string
	SkillsDir      string
	MaxRuns        int
	MaxWorkers     int
	IdleTimeout    time.Duration
	KB             *kb.Library
	KBDir          string
	Debounce       time.Duration
	Heartbeat      time.Duration
	RoundTimeout   time.Duration
	NoDecider      bool
	DefaultProject string
}

const RecommendedMinConcurrency = 3

type kit struct {
	recoveryErr error
	proj        *project.Project
	srv         *api.Server
	mux         *http.ServeMux
	dec         *decider.Runner
	cancel      context.CancelFunc
}

type hub struct {
	auxiliaryGate  *executor.Gate
	cfg            hubConfig
	mgr            *project.Manager
	ctx            context.Context
	settings       *settings.Store
	pocs           *pocs.Store
	vulns          *vulnlib.Library
	vulnQuarantine *vulnQuarantine
	static         http.Handler
	probe          *nodeProber
	egress         *egressProber

	mu                sync.RWMutex
	kits              map[string]*kit
	dispatchMu        sync.Mutex
	transferMu        sync.Mutex
	runtimeSettingsMu sync.Mutex
	settingsApplyMu   sync.Mutex

	ioaMu             sync.Mutex
	ioaClients        map[string]*ioa.Client
	ioaSources        map[string]*ioa.Observer
	ioaChanges        ioaChangeSignal
	nativeScopeBuilds atomic.Int64

	modelLimitsMu                        sync.Mutex
	modelLimitsBase, modelLimitsProvider string
	modelLimits                          map[string]int

	localHostUpdate func(env, hubArgs, nodeArgs []string, restartRequired bool) bool
}

func newHub(ctx context.Context, cfg hubConfig, mgr *project.Manager,
	st *settings.Store, lib *pocs.Store, vulns *vulnlib.Library) *hub {
	auxCapacity := 1
	if st != nil {
		auxCapacity = st.RuntimeSettings().AuxiliaryConcurrency
	}
	return &hub{
		auxiliaryGate: executor.NewGate(auxCapacity),
		cfg:           cfg,
		mgr:           mgr,
		ctx:           ctx,
		settings:      st,
		pocs:          lib,
		vulns:         vulns,
		static:        web.Static(),
		probe:         newNodeProber(cfg.Nodes),
		egress:        newEgressProber(egressBinary(cfg.LocalHost), egressDocument(st)),
		kits:          map[string]*kit{},
		ioaClients:    map[string]*ioa.Client{},
		modelLimits:   map[string]int{},
	}
}

func egressDocument(st *settings.Store) func() ([]byte, error) {
	if st == nil {
		return nil
	}
	return st.EgressProbeDocument
}

func (h *hub) rememberModelLimits(m settings.Model, limits map[string]int) {
	h.modelLimitsMu.Lock()
	defer h.modelLimitsMu.Unlock()
	h.modelLimitsBase, h.modelLimitsProvider = m.BaseURL, m.Provider
	h.modelLimits = limits
}

func (h *hub) clampMaxTokens(m settings.Model) settings.Model {
	h.modelLimitsMu.Lock()
	defer h.modelLimitsMu.Unlock()
	if m.BaseURL != h.modelLimitsBase || m.Provider != h.modelLimitsProvider {
		return m
	}
	limit := h.modelLimits[strings.TrimSpace(m.Model)]
	if limit > 0 && m.MaxTokens > limit {
		log.Printf("settings: max_tokens %d 超过模型 %s 的上限 %d，按上限使用", m.MaxTokens, m.Model, limit)
		m.MaxTokens = limit
	}
	return m
}

func (h *hub) start() {
	for _, p := range h.mgr.All() {
		h.attachBoot(p)
	}
}

func (h *hub) attachBoot(p *project.Project) *kit {
	wasPaused := p.IsPaused()
	if !wasPaused {
		if err := p.SetPausedWithKind(true, project.PauseKindRestart); err != nil {
			log.Printf("project %s: 无法持久化启动暂停状态：%v（本进程仍按暂停启动，恢复后重写）", p.ID, err)
		}
	}
	kind := p.PauseKindOf()
	k := h.attachState(p, true, pauseKindReason(kind))
	if kind != "" {
		k.srv.RestorePauseKind(kind)
	}
	if !wasPaused || kind == project.PauseKindRestart {
		k.srv.RestorePauseKind(project.PauseKindRestart)
		if k.recoveryErr == nil {
			k.srv.ResumeAfterRestart()
		}
	}
	return k
}

func pauseKindReason(kind string) string {
	switch kind {
	case project.PauseKindCommanderStandby:
		return "指挥官请求停止项目：操作员确认后点「继续项目」"
	case project.PauseKindRestart:
		return "控制面重启：对账后自动恢复；若仍暂停，确认现场后点「继续项目」"
	case project.PauseKindNotStarted:
		return "新建项目尚未开始：点「继续项目」让指挥官跑第一轮"
	case "", "unrecorded":
		return "暂停原因未记录：确认现场后点「继续项目」"
	default:
		return "已暂停（原因码 " + kind + "）：确认现场后点「继续项目」"
	}
}

func (h *hub) attach(p *project.Project) *kit {
	paused := p.IsPaused()
	kind := ""
	reason := ""
	if paused {
		kind = p.PauseKindOf()
		reason = pauseKindReason(kind)
	}
	k := h.attachState(p, paused, reason)
	if paused {
		k.srv.RestorePauseKind(kind)
	}
	return k
}

func (h *hub) attachState(p *project.Project, paused bool, pauseReason string) *kit {
	parent := h.ctx
	if parent == nil {
		parent = context.Background()
	}
	ctx, cancel := context.WithCancel(parent)

	srv := api.New(p.Store, h.cfg.Nodes.Executor(h.cfg.Timeout), p.Dir, p.CaseDir)
	srv.Ctx = ctx
	srv.Project = p
	srv.SetPaused(paused)
	if h.cfg.Nodes != nil {
		srv.LocalNode = h.cfg.Nodes.LocalID()
	}
	if h.cfg.LocalHost != nil {
		srv.LocalHostStatus = h.cfg.LocalHost.Status
		srv.LocalBinaryPaths = h.cfg.LocalHost.BinaryPaths
		srv.ChildPeaks = h.cfg.LocalHost.ChildPeakRSS
	}
	srv.Collab = h.cfg.Collab
	if h.settings != nil {
		srv.SavedModelIdentity = h.settings.SavedModelIdentity
		srv.ModelSettings = func() (string, string, int) { m := h.settings.Effective(); return m.Provider, m.Model, m.ContextWindow }
	}

	srv.Secrets = func() []string {
		var out []string
		if token := strings.TrimSpace(h.cfg.ConsoleToken); token != "" {
			out = append(out, token)
		}
		if h.settings != nil {
			out = append(out, h.settings.SecretValues()...)
		}
		return out
	}
	srv.SetContextWindow(h.modelContext())
	srv.Timeout = h.cfg.Timeout
	srv.MaxRuns = h.cfg.MaxRuns
	srv.MaxWorkers = h.cfg.MaxWorkers
	srv.GlobalRunning = h.globalRunning
	srv.InstanceDispatch = &h.dispatchMu
	srv.IdleTimeout = h.cfg.IdleTimeout
	srv.KBDir = h.cfg.KBDir
	srv.KB = h.cfg.KB
	srv.Description = p.DescriptionText()
	srv.Scope = h.scopeOf(p)
	srv.APIBase = h.cfg.APIBase
	srv.Say = func(ctx context.Context, in model.Intent, sess aopexec.SessionInfo, text string, interrupt bool, meta api.DeliveryMeta) (string, error) {
		return h.say(ctx, p, in, sess, text, interrupt, "", false, nil, "", meta)
	}
	srv.SayEvent = func(ctx context.Context, in model.Intent, sess aopexec.SessionInfo, text string, interrupt bool, eventID string, meta api.DeliveryMeta) (string, error) {
		return h.say(ctx, p, in, sess, text, interrupt, eventID, false, nil, "", meta)
	}
	srv.SayEventReply = func(ctx context.Context, in model.Intent, sess aopexec.SessionInfo, text string, interrupt bool, eventID, replyTo string, meta api.DeliveryMeta) (string, error) {
		return h.say(ctx, p, in, sess, text, interrupt, eventID, false, nil, replyTo, meta)
	}
	srv.SayResult = func(ctx context.Context, in model.Intent, sess aopexec.SessionInfo, text, eventID string, chain []string, meta api.DeliveryMeta) (string, error) {
		return h.say(ctx, p, in, sess, text, false, eventID, true, chain, "", meta)
	}
	srv.Skills = h.cfg.Skills
	srv.SkillsDir = h.cfg.SkillsDir
	srv.POCs = h.pocs
	srv.Ingest.MaxEvidence = h.cfg.MaxEvidence
	srv.Ingest.EvidenceLimitSource = model.EvidenceLimitSourceInstance

	if h.cfg.Nodes != nil {
		admitAuxiliary := func(ctx context.Context) (func(), error) {
			return h.auxiliaryGate.Acquire(ctx)
		}
		vExec := srv.DefaultModelExecutor(h.cfg.Nodes.Executor(h.cfg.Timeout))
		vf := verifier.New(p.Store, vExec, p.CaseDir)
		vf.ScopeFor = srv.Constraints
		vf.Admit = admitAuxiliary
		vf.Scope = srv.Constraints()
		vf.Timeout = h.cfg.Timeout
		vf.Skills = h.cfg.Skills
		vf.Track = srv.TrackReviewRun
		vf.Log = srv.OpenPurposeRunLog
		vf.NoteInjected = func(runID, section string, n int) {
			srv.NoteInjected(runID, "boundary", "", n, section)
		}
		vf.NodeFor = func(f model.Fact) string { return h.factNode(p, f) }
		if h.cfg.Collab != nil {
			vf.IssueRead = func(runID string) (verifier.ReadCredential, error) {
				token, err := h.cfg.Collab.IssueReadOnly(p.ID, runID)
				if err != nil {
					return verifier.ReadCredential{}, err
				}
				return verifier.ReadCredential{APIBase: h.cfg.APIBase, ProjectID: p.ID, Token: token}, nil
			}
			vf.ReleaseRead = h.cfg.Collab.RevokeRun
		}
		srv.Verifier = vf
		srv.Reports = &report.Generator{
			ScopeFor: srv.ReportScope,
			Admit:    admitAuxiliary,
			Store:    p.Store,
			Exec:     srv.DefaultModelExecutor(h.cfg.Nodes.Executor(h.cfg.Timeout)),
			CaseRoot: p.CaseDir,
			Scope:    srv.Constraints(),
			Timeout:  h.cfg.Timeout,
			Track:    srv.TrackPurposeRun,
			Log:      srv.OpenPurposeRunLog,
			NodeFor: func() string {
				if h.cfg.Nodes == nil {
					return ""
				}
				if id := h.cfg.Nodes.LocalID(); id != "" {
					return id
				}
				return h.cfg.Nodes.Default()
			},
		}
	}

	p.Store.OnFact(func(f model.Fact, uris []string) {
		h.recordVuln(p, f, uris)
	})
	p.Store.OnReview(func(f model.Fact, _ model.Review) {
		uris := make([]string, 0, len(f.EvidenceIDs))
		for _, id := range f.EvidenceIDs {
			if e, ok := p.Store.EvidenceByID(id); ok {
				uris = append(uris, e.URI)
			}
		}
		h.recordVuln(p, f, uris)
	})
	h.backfill(p)

	mux := http.NewServeMux()
	srv.Register(mux)
	mux.HandleFunc("GET /{$}", web.Index())
	mux.HandleFunc("GET /wall", web.Wall())
	mux.HandleFunc("GET /wall/{$}", web.Wall())

	k := &kit{proj: p, srv: srv, mux: mux, cancel: cancel}

	srv.NativeInbox = func(participant, after string) ([]api.NativeMessage, error) {
		return h.nativeInbox(k, participant, after)
	}
	srv.NativeMessageLookup = func(id string) (api.NativeMessage, bool) {
		return h.lookupNativeMessage(k, id)
	}
	if h.cfg.IOA != nil {
		srv.PostMessage = func(ctx context.Context, req api.PostMessageRequest) (string, error) {
			return h.postMessage(ctx, k, req)
		}
	}

	if !h.cfg.NoDecider {
		r := decider.NewRunner(p.Store, srv.State, p.DecisionsPath())
		r.Docs = srv.CommanderDocs
		r.ModelName = h.modelName()
		r.ContextWindow = srv.ModelContext()
		if name, window := srv.CommanderModelInfo(); name != "" {
			r.ModelName = name
			r.ContextWindow = window
		}
		r.Debounce = h.cfg.Debounce
		r.Heartbeat = h.cfg.Heartbeat
		r.RoundTimeout = h.commanderRoundTimeout(p)
		r.DispatchReady = func() error {
			if h.cfg.Nodes == nil || h.cfg.Nodes.LocalID() == "" {
				return errors.New("本机执行宿主未配置，无法派发")
			}
			return srv.CheckCommanderHost()
		}
		r.Commander = func(ctx context.Context, round string, resume bool) (decider.RoundResult, error) {
			res, acts, err := srv.StartCommander(ctx, round, resume)
			return decider.RoundResult{
				RunID:         res.LedgerRunID,
				Tokens:        res.Tokens,
				Actions:       acts,
				ContextTokens: res.FinalContextTokens,
				ContextWindow: res.ContextWindow,
				Compacted:     res.Compacted,
			}, err
		}
		r.Session = srv.CommanderRoundContext
		if srv.Lifecycle != nil {
			r.Capacity = srv.Lifecycle.ProjectCapacity
			r.InstanceCapacity = srv.Lifecycle.InstanceCapacity
		}
		r.OnWake = func(reasons []string, heartbeat bool, promptBytes int) {
			if srv.Metrics != nil {
				srv.Metrics.Wake(reasons, heartbeat, promptBytes)
			}
		}
		srv.Decider = r
		if paused {
			if pauseReason == "" {
				pauseReason = "项目已暂停：等你点「继续项目」"
			}
			r.PauseFor(pauseReason)
		}
		k.dec = r
	}

	if n, err := srv.Recover(); err != nil {
		k.recoveryErr = err
		log.Printf("project %s: 对账失败，已处理 %d 条运行：%v", p.ID, n, err)
	} else if n > 0 {
		log.Printf("project %s: 对账已处理 %d 条运行", p.ID, n)
	}
	h.mu.Lock()
	h.kits[p.ID] = k
	h.mu.Unlock()
	go srv.Watch(ctx)
	if k.dec != nil {
		k.dec.Start(ctx)
	}

	return k
}

func (h *hub) factNode(p *project.Project, f model.Fact) string {
	for _, id := range f.EvidenceIDs {
		e, ok := p.Store.EvidenceByID(id)
		if !ok || e.RunID == "" {
			continue
		}
		if r, ok := p.Store.GetRun(e.RunID); ok && r.Node != "" {
			return r.Node
		}
	}
	if in, ok := p.Store.GetIntent(f.IntentID); ok && in.RunID != "" {
		if r, ok := p.Store.GetRun(in.RunID); ok {
			return r.Node
		}
	}
	return ""
}

func (h *hub) recordVuln(p *project.Project, f model.Fact, uris []string) {
	if f.Kind != "vuln" {
		h.retireVulnEntry(p, f)
		return
	}
	kept, dropped := h.vulns.KeepEvidence(p.ID, p.CaseDir, uris)
	in, _ := p.Store.GetIntent(f.IntentID)
	var review *vulnlib.Review
	if r, ok := model.LatestReviewForClaim(f, p.Store.Reviews(f.ID)); ok {
		review = &vulnlib.Review{
			Verdict:      r.Verdict,
			Notes:        r.Notes,
			VerifierRun:  r.VerifierRun,
			CreatedAt:    r.CreatedAt,
			ClaimVersion: r.ClaimVersion,
			ClaimHash:    r.ClaimHash,
		}
	}
	_, err := h.vulns.Upsert(vulnlib.Entry{
		ProjectID:          p.ID,
		Project:            p.Name,
		SourceID:           f.ID,
		IntentID:           f.IntentID,
		Intent:             in.Title,
		Title:              f.Title,
		Summary:            f.Summary,
		Doc:                f.Doc,
		ClaimVersion:       f.ClaimVersion,
		ClaimHash:          f.ClaimHash,
		DeclaredConfidence: f.DeclaredConfidence,
		ConfidenceState:    f.ConfidenceState(),
		Severity:           f.Severity,
		SeverityBasis:      f.SeverityBasis,
		Proof:              f.Proof,
		ProofState:         f.ProofState(),
		Withdrawn:          f.Withdrawn(),
		Review:             review,
		Evidence:           kept,
		Dropped:            dropped,
		CreatedAt:          f.CreatedAt,
	})
	if err != nil {
		log.Printf("vulnlib: 记录 %s 失败：%v", f.ID, err)
	}
}

func (h *hub) retireVulnEntry(p *project.Project, f model.Fact) {
	if h == nil || h.vulns == nil || p == nil {
		return
	}
	e, ok := h.vulns.Entry(p.ID, f.ID)
	if !ok {
		return
	}
	e.Title = f.Title
	e.Summary = f.Summary
	e.Doc = f.Doc
	e.ClaimVersion = f.ClaimVersion
	e.ClaimHash = f.ClaimHash
	e.DeclaredConfidence = f.DeclaredConfidence
	e.ConfidenceState = f.ConfidenceState()
	e.Severity = f.Severity
	e.SeverityBasis = f.SeverityBasis
	e.Proof = f.Proof
	e.ProofState = f.ProofState()
	e.Withdrawn = true
	e.Review = nil
	e.UpdatedAt = time.Now()
	if _, err := h.vulns.Upsert(e); err != nil {
		log.Printf("vulnlib: 退役 %s 失败：%v", f.ID, err)
	}
}

func (h *hub) backfill(p *project.Project) {
	db := p.Store.Snapshot()
	for _, f := range db.Facts {
		uris := make([]string, 0, len(f.EvidenceIDs))
		for _, id := range f.EvidenceIDs {
			if e, ok := p.Store.EvidenceByID(id); ok {
				uris = append(uris, e.URI)
			}
		}
		h.recordVuln(p, f, uris)
	}
}

func (h *hub) kit(id string) *kit {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return h.kits[id]
}

func (h *hub) globalRunning() int {
	h.mu.RLock()
	kits := make([]*kit, 0, len(h.kits))
	for _, k := range h.kits {
		kits = append(kits, k)
	}
	h.mu.RUnlock()
	n := 0
	for _, k := range kits {
		if k != nil && k.srv != nil {
			n += k.srv.RunningIntentCount()
		}
	}
	return n
}

func (h *hub) scopeOf(p *project.Project) string {
	if scope := p.ScopeText(); scope != "" {
		return scope
	}
	return h.cfg.Scope
}

func (h *hub) say(ctx context.Context, p *project.Project, in model.Intent, sess aopexec.SessionInfo, text string, interrupt bool, eventID string, taskResult bool, chain []string, replyTo string, meta api.DeliveryMeta) (string, error) {
	if h.cfg.Nodes == nil {
		return "", api.ErrSayUnavailable
	}
	attribution := ioa.MessageAttribution{From: meta.From, Kind: meta.Kind, FactRefs: meta.FactRefs, InReplyTo: meta.InReplyTo}
	projectID := ""
	if p != nil {
		projectID = p.ID
	}
	attribution.Source = senderSource(meta.From, projectID)
	send := func(spec node.Spec) (string, error) {
		client := h.ioaFor(spec)
		if taskResult {
			return client.SendResultAttributed(ctx, sess.Session, text, eventID, chain, attribution)
		}
		return client.SendEventReplyAttributed(ctx, sess.Session, text, interrupt, eventID, replyTo, attribution)
	}
	nodeID := strings.TrimSpace(in.Node)
	if nodeID == "" && h.cfg.Nodes != nil {
		nodeID = h.cfg.Nodes.LocalID()
	}
	if nodeID == "" {
		nodeID = h.cfg.Nodes.Default()
	}
	spec, ok := h.cfg.Nodes.Spec(nodeID)
	if !ok {
		return "", fmt.Errorf("意图的节点 %s 不在清单里", nodeID)
	}
	if spec.AOP == "" {
		return "", api.ErrSayUnavailable
	}
	if sess.URL != "" && !sameEndpoint(spec.AOP, sess.URL) {
		return "", fmt.Errorf("会话属于 %s，不是意图节点 %s", sess.URL, spec.AOP)
	}
	if spec.Agent != "" && sess.Agent != "" && spec.Agent != sess.Agent {
		return "", fmt.Errorf("会话跑在 agent %s 上，不是 %s", sess.Agent, spec.Agent)
	}
	msgID, err := send(spec)
	if err != nil {
		return "", fmt.Errorf("%w：%v", api.ErrSayUnavailable, err)
	}
	return msgID, nil
}

func (h *hub) ioaFor(spec node.Spec) *ioa.Client {
	key := spec.AOP + "\x00" + spec.Token + "\x00" + spec.Agent
	h.ioaMu.Lock()
	defer h.ioaMu.Unlock()
	if h.ioaClients == nil {
		h.ioaClients = map[string]*ioa.Client{}
	}
	if c := h.ioaClients[key]; c != nil {
		return c
	}
	c := ioa.New(spec.AOP, spec.Token, spec.Agent)
	h.ioaClients[key] = c
	return c
}

func sameEndpoint(a, b string) bool {
	return strings.EqualFold(strings.TrimRight(strings.TrimSpace(a), "/"), strings.TrimRight(strings.TrimSpace(b), "/"))
}

func (h *hub) modelName() string {
	if h.settings != nil {
		return h.settings.Effective().Model
	}
	return ""
}

func (h *hub) modelContext() int {
	if h.settings != nil {
		if n := h.settings.Effective().ContextWindow; n > 0 {
			return n
		}
	}
	return 0
}

func (h *hub) defaultID() string {
	if h.cfg.DefaultProject != "" && h.mgr.Get(h.cfg.DefaultProject) != nil {
		return h.cfg.DefaultProject
	}
	if p := h.mgr.First(); p != nil {
		return p.ID
	}
	return ""
}

func (h *hub) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	switch {
	case r.URL.Path == "/healthz":
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})
	case r.URL.Path == "/api/version":
		writeJSON(w, http.StatusOK, map[string]any{"version": buildVersion})
	case r.URL.Path == "/api/settings":
		h.serveSettings(w, r)
	case r.URL.Path == "/api/settings/guardrail":
		h.serveGuardrailSettings(w, r)
	case r.URL.Path == "/api/settings/gateway":
		h.serveGatewaySettings(w, r)
	case r.URL.Path == "/api/egress":
		h.serveEgress(w, r)
	case r.URL.Path == "/api/runtime-settings":
		h.serveRuntimeSettings(w, r)
	case r.URL.Path == "/api/models":
		h.serveModels(w, r)
	case r.URL.Path == "/api/settings/check":
		h.serveModelCheck(w, r)
	case r.URL.Path == "/api/fleet":
		h.serveFleet(w, r)
	case r.URL.Path == "/api/ioa/events":
		h.serveIOAEvents(w, r)
	case r.URL.Path == "/api/pocs":
		h.servePOCs(w, r)
	case r.URL.Path == "/api/pocs/import":
		h.importPOCs(w, r)
	case r.URL.Path == "/api/kb":
		h.serveKB(w, r)
	case strings.HasPrefix(r.URL.Path, "/api/kb/"):
		h.serveKBManagement(w, r)
	case r.URL.Path == "/g" || strings.HasPrefix(r.URL.Path, "/g/"):
		web.Index()(w, r)
		return
	case strings.HasPrefix(r.URL.Path, "/agent/"):
		h.serveAgent(w, r)
	case strings.HasPrefix(r.URL.Path, "/p/"):
		h.serveProject(w, r)
	case r.URL.Path == "/api/projects":
		h.serveProjects(w, r)
	case r.URL.Path == "/api/projects/import":
		h.importProject(w, r)
	case strings.HasPrefix(r.URL.Path, "/api/projects/"):
		h.serveProjectItem(w, r)
	case strings.HasPrefix(r.URL.Path, "/api/exports/"):
		h.serveExport(w, r)
	case r.URL.Path == "/api/vulns":
		h.vulns.ServeList(w, r)
	case r.URL.Path == "/api/vulns/label":
		h.vulns.ServeLabel(w, r)
	case r.URL.Path == "/api/vulns/export":
		h.vulns.ServeExport(w, r)
	case strings.HasPrefix(r.URL.Path, "/api/vulns/evidence/"):
		h.serveVulnEvidence(w, r)
	case strings.HasPrefix(r.URL.Path, "/static/"):
		h.static.ServeHTTP(w, r)
	case r.URL.Path == "/":
		http.Redirect(w, r, "/g/", http.StatusFound)
	default:
		if strings.HasPrefix(r.URL.Path, "/api/") {
			writeJSON(w, http.StatusNotFound, map[string]any{
				"error": "项目接口在 /p/<项目>/api/... 下；实例级接口有 /api/projects、/api/vulns、/api/settings、/api/fleet、/api/kb 等",
			})
			return
		}
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "未找到该路径"})
	}
}

func (h *hub) serveSettings(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		writeJSON(w, http.StatusOK, h.settings.View())
	case http.MethodPut:
		h.settingsApplyMu.Lock()
		defer h.settingsApplyMu.Unlock()
		var in settings.View
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "请求体不是 JSON"})
			return
		}
		next := settings.ApplyView(h.settings.Effective(), in)
		next = h.clampMaxTokens(next)
		if err := next.Validate(); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
		productIn := settings.ProductInput{SearchKey: in.SearchTavilyKey, ClearSearchKey: in.ClearSearchKey}
		if in.McpServers != nil {
			productIn.MCPServers = &in.McpServers
		}
		if err := h.settings.ValidateProduct(productIn); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
		productChanged, err := h.settings.ProductChanged(productIn)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
		if err := h.settings.ValidateRuntimeConfig(); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "宿主运行配置不可用：" + err.Error()})
			return
		}
		var trafficChanged bool
		if in.TrafficBodyRetentionBytes != nil {
			if err := h.settings.ValidateTrafficBodyRetention(*in.TrafficBodyRetentionBytes); err != nil {
				writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
				return
			}
			current := h.settings.TrafficRetention()
			desiredExplicit := *in.TrafficBodyRetentionBytes != 0
			trafficChanged = desiredExplicit != current.Explicit || (desiredExplicit && *in.TrafficBodyRetentionBytes != current.Bytes)
		}
		before := h.settings.Effective()
		if err := h.settings.Save(settings.File{Model: next}); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
			return
		}
		if in.McpServers != nil || strings.TrimSpace(in.SearchTavilyKey) != "" || in.ClearSearchKey {
			if err := h.settings.SaveProduct(productIn); err != nil {
				writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "模型已保存，但产品配置保存失败：" + err.Error()})
				return
			}
		}
		if in.TrafficBodyRetentionBytes != nil {
			if err := h.settings.SetTrafficBodyRetention(*in.TrafficBodyRetentionBytes); err != nil {
				writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "模型已保存，但 scan 节点捕获保留上限保存失败：" + err.Error()})
				return
			}
		}
		applied, requiresRestart, restartReason := "saved", false, ""
		after := h.settings.Effective()
		restartReasonText := ""
		switch {
		case productChanged && trafficChanged:
			restartReasonText = "MCP/search 等产品配置与 scan 节点捕获保留上限只在 scan 启动时读取，需要重启本机宿主后生效"
		case productChanged:
			restartReasonText = "MCP/search 等产品配置只在 scan 启动时读取，需要重启本机宿主后生效"
		case trafficChanged:
			restartReasonText = "scan 节点捕获保留上限只在 scan 启动时读取，需重启本机宿主后生效"
		}
		if after != before || productChanged || trafficChanged {
			applied, requiresRestart, restartReason, err = h.applyModelPath(next, true, restartReasonText)
			if err != nil {
				writeJSON(w, http.StatusInternalServerError, map[string]any{
					"error":    "设置已保存，准备宿主运行配置失败：" + err.Error(),
					"code":     "settings_saved_apply_failed",
					"settings": h.settings.View(),
				})
				return
			}
		}
		view := h.settings.View()
		view.Applied, view.RequiresRestart, view.RestartReason = applied, requiresRestart, restartReason
		writeJSON(w, http.StatusOK, view)
	default:
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "只支持 GET / PUT"})
	}
}

type runtimeSettingsView struct {
	AuxiliaryConcurrency    int `json:"auxiliary_concurrency"`
	MaxAuxiliaryConcurrency int `json:"max_auxiliary_concurrency"`
}

func (h *hub) serveRuntimeSettings(w http.ResponseWriter, r *http.Request) {
	if h.settings == nil || h.auxiliaryGate == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "运行时设置不可用：设置存储或并发闸门未初始化"})
		return
	}
	switch r.Method {
	case http.MethodGet:
		writeJSON(w, http.StatusOK, h.runtimeSettingsView())
	case http.MethodPut:
		var in struct {
			AuxiliaryConcurrency json.RawMessage `json:"auxiliary_concurrency"`
		}
		dec := json.NewDecoder(r.Body)
		dec.DisallowUnknownFields()
		if err := dec.Decode(&in); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "请求体不是合法的运行时设置：" + err.Error()})
			return
		}
		if err := dec.Decode(new(json.RawMessage)); !errors.Is(err, io.EOF) {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "请求体只能包含一个 JSON 对象"})
			return
		}
		h.runtimeSettingsMu.Lock()
		defer h.runtimeSettingsMu.Unlock()
		next := h.settings.RuntimeSettings()
		changed := false
		if len(in.AuxiliaryConcurrency) > 0 {
			if strings.TrimSpace(string(in.AuxiliaryConcurrency)) == "null" {
				writeJSON(w, http.StatusBadRequest, map[string]any{"error": "auxiliary_concurrency 不能是 null：要给一个 1 到最大值的整数"})
				return
			}
			var n int
			if err := json.Unmarshal(in.AuxiliaryConcurrency, &n); err != nil {
				writeJSON(w, http.StatusBadRequest, map[string]any{"error": "auxiliary_concurrency 必须是整数"})
				return
			}
			next.AuxiliaryConcurrency = n
			changed = true
		}
		if !changed {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "缺少要修改的字段：auxiliary_concurrency"})
			return
		}
		if err := next.Validate(); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
		if err := h.settings.SetRuntime(next); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
			return
		}
		h.auxiliaryGate.SetCapacity(next.AuxiliaryConcurrency)
		writeJSON(w, http.StatusOK, h.runtimeSettingsView())
	default:
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "只支持 GET / PUT"})
	}
}

func (h *hub) runtimeSettingsView() runtimeSettingsView {
	rt := h.settings.RuntimeSettings()
	return runtimeSettingsView{
		AuxiliaryConcurrency:    rt.AuxiliaryConcurrency,
		MaxAuxiliaryConcurrency: settings.MaxAuxiliaryConcurrency,
	}
}

func (h *hub) serveIOAEvents(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "只支持 GET"})
		return
	}
	records, err := h.nativeIOARecords()
	if err != nil {
		status := http.StatusInternalServerError
		if errors.Is(err, errNoIOAObserver) {
			status = http.StatusServiceUnavailable
		}
		writeJSON(w, status, map[string]any{"error": err.Error()})
		return
	}
	const limit = 500
	if len(records) > limit {
		records = records[len(records)-limit:]
	}
	cursor := ""
	if h.cfg.IOA != nil {
		cursor = h.cfg.IOA.Cursor()
	}
	sessions := make(map[string]string)
	h.mu.RLock()
	kits := make([]*kit, 0, len(h.kits))
	for _, k := range h.kits {
		kits = append(kits, k)
	}
	h.mu.RUnlock()
	for _, k := range kits {
		for id, label := range sessionLabels(k) {
			sessions[id] = label
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"cursor":   cursor,
		"records":  records,
		"sessions": sessions,
	})
}

func (h *hub) serveFleet(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "只支持 GET"})
		return
	}
	h.mu.RLock()
	kits := make([]*kit, 0, len(h.kits))
	for _, k := range h.kits {
		kits = append(kits, k)
	}
	h.mu.RUnlock()

	sources := make([]fleet.Source, 0, len(kits))
	for _, k := range kits {
		st := decider.Status{Enabled: false}
		if k.dec != nil {
			st = k.dec.Status()
		}
		sources = append(sources, fleet.Source{
			ID: k.proj.ID, Name: k.proj.Name, Scope: h.scopeOf(k.proj),
			Store: k.srv.Store, Decider: st,
		})
	}
	writeJSON(w, http.StatusOK, fleet.Build(time.Now(), sources, h.cfg.Nodes.Infos(), h.probe.Health(r.Context())))
}

func (h *hub) applyModel(m settings.Model) error {
	_, _, _, err := h.applyModelPath(m, false, "")
	return err
}

func (h *hub) applyModelPath(m settings.Model, onlineFirst bool, restartReason string) (string, bool, string, error) {
	m = h.clampMaxTokens(m)
	modelArgs := m.ModelArgs()
	hubArgs, args := modelArgs, modelArgs
	if h.settings != nil && (h.cfg.Nodes != nil || h.cfg.LocalHost != nil) {
		var err error
		hubArgs, args, err = runtimeHarnessArgs(h.settings, h.cfg.DataDir)
		if err != nil {
			return "", false, "", err
		}
	}
	restartRequired := strings.TrimSpace(restartReason) != ""
	if onlineFirst && !restartRequired {
		if applied, reason := h.applyModelOnline(m, hubArgs, args); applied {
			h.applyModelState(m)
			h.wakeAll("settings")
			return "online", false, "", nil
		} else {
			restartReason = reason
			restartRequired = true
			log.Printf("settings: 在线应用未生效（%s），回退重启本机宿主", reason)
		}
	}
	restarting := false
	if h.cfg.LocalHost != nil {
		env := hostEnv(m.Env(), h.cfg.SessionEnv)
		restarting = h.updateLocalHost(env, hubArgs, args, restartRequired)
	}
	h.applyModelState(m)
	if h.cfg.LocalHost == nil {
		if restartRequired {
			return "saved", false, "配置已保存；本机没有运行中的宿主，下次启动时生效", nil
		}
		return "saved", false, "", nil
	}
	if restarting {
		log.Printf("settings: 本机宿主按新配置重启中；就绪后再唤醒各项目（避免在重启窗口开轮）")
		return "restart", false, restartReason, nil
	}
	h.wakeAll("settings")
	if restartRequired {
		return "saved", true, restartReason, nil
	}
	return "saved", false, "", nil
}

func (h *hub) updateLocalHost(env, hubArgs, nodeArgs []string, restartRequired bool) bool {
	if h.localHostUpdate != nil {
		return h.localHostUpdate(env, hubArgs, nodeArgs, restartRequired)
	}
	if h.cfg.LocalHost == nil {
		return false
	}
	return h.cfg.LocalHost.Update(env, hubArgs, nodeArgs, restartRequired)
}

func (h *hub) applyModelState(m settings.Model) {
	cw := m.ContextWindow
	h.mu.RLock()
	for _, k := range h.kits {
		k.srv.SetContextWindow(cw)
		if k.dec != nil {
			name, window := k.srv.CommanderModelInfo()
			if name == "" {
				name, window = m.Model, cw
			}
			k.dec.SetModelName(name)
			k.dec.SetContextWindow(window)
		}
	}
	h.mu.RUnlock()
	if !m.Configured() {
		log.Printf("settings: 模型未配置，指挥官关闭")
	} else {
		log.Printf("settings: model=%s endpoint=%s context=%d max_tokens=%d",
			m.Model, m.BaseURL, m.ContextWindow, m.MaxTokens)
	}
}

func (h *hub) applyModelOnline(m settings.Model, hubArgs, args []string) (bool, string) {
	local := h.cfg.LocalHost
	if local == nil {
		return false, "本机没有受管宿主"
	}
	status := local.Status()
	if !status.Online {
		return false, "本机宿主不在线"
	}
	if !m.Configured() {
		return false, "模型未配置，无法在线应用"
	}
	if _, _, _, ok := h.settingsOnlineLink(); !ok {
		return false, "本机宿主没有可拨号的管理端点"
	}
	ctx, cancel := context.WithTimeout(context.Background(), host.HotApplyTimeout+5*time.Second)
	defer cancel()
	if err := host.PushRuntimeConfig(ctx, local.Endpoint(), local.Token(), m.ConnectConfig(), local.Agent(), m.Provider, m.Model, host.HotApplyTimeout); err != nil {
		return false, err.Error()
	}
	local.StageConfig(hostEnv(m.Env(), h.cfg.SessionEnv), hubArgs, args)
	return true, ""
}

func (h *hub) wakeAll(reason string) {
	h.mu.RLock()
	defer h.mu.RUnlock()
	for _, k := range h.kits {
		if k.dec != nil {
			k.dec.Wake(reason)
		}
	}
}

func (h *hub) servePOCs(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "只支持 GET"})
		return
	}
	h.pocs.ServeCatalog(w, r)
}

func (h *hub) importPOCs(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "只支持 POST"})
		return
	}
	h.pocs.ServeImport(w, r, h.cfg.DataDir)
}

func (h *hub) serveKB(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "只支持 GET"})
		return
	}
	if h.cfg.KB == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "知识库未配置"})
		return
	}
	query := r.URL.Query()
	if id := strings.TrimSpace(query.Get("id")); id != "" {
		opened, err := h.cfg.KB.Lookup(id)
		if err != nil {
			kbError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, opened)
		return
	}
	q := strings.TrimSpace(query.Get("q"))
	tags := kb.ParseTags(append(append([]string(nil), query["tags"]...), query["tag"]...))
	limit, offset, err := kb.ParsePage(query.Get("limit"), query.Get("offset"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}

	if query.Has("q") || query.Has("tags") || query.Has("tag") || query.Has("limit") || query.Has("offset") {
		page, err := h.cfg.KB.SearchBriefsPage(q, tags, limit, offset)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, page)
		return
	}
	entries := h.cfg.KB.Entries()
	writeJSON(w, http.StatusOK, map[string]any{
		"dir":               h.cfg.KBDir,
		"entries":           kbEntriesResponse(entries),
		"revisions":         kb.Revisions(entries),
		"deleted_revisions": h.cfg.KB.DeletedRevisions(),
	})
}

func (h *hub) serveAgent(w http.ResponseWriter, r *http.Request) {
	rest := strings.TrimPrefix(r.URL.Path, "/agent/")
	projectID, tail, ok := strings.Cut(rest, "/")
	if !ok || strings.TrimSpace(projectID) == "" || !strings.HasPrefix(tail, "api/") {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "协作接口路径是 /agent/<项目>/api/..."})
		return
	}
	if h.cfg.Collab == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "协作身份未启用"})
		return
	}
	token := ""
	if hdr := r.Header.Get("Authorization"); strings.HasPrefix(hdr, "Bearer ") {
		token = strings.TrimSpace(strings.TrimPrefix(hdr, "Bearer "))
	}
	ident, ok := h.cfg.Collab.Resolve(token)
	if !ok {
		writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "协作令牌无效或已过期"})
		return
	}
	if ident.ProjectID != projectID {
		writeJSON(w, http.StatusForbidden, map[string]any{"error": "协作令牌不属于这个项目"})
		return
	}
	k := h.kit(projectID)
	if k == nil {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "没有这个项目：" + projectID})
		return
	}
	r2 := r.Clone(r.Context())
	r2.URL.Path = "/" + tail
	r2.URL.RawPath = ""
	r2 = r2.WithContext(api.WithIdentity(r2.Context(), ident))
	k.srv.AgentHandler().ServeHTTP(w, r2)
}

func (h *hub) serveProject(w http.ResponseWriter, r *http.Request) {
	rest := strings.TrimPrefix(r.URL.Path, "/p/")
	id, tail, _ := strings.Cut(rest, "/")
	k := h.kit(id)
	if k == nil {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "没有这个项目：" + id})
		return
	}
	r2 := r.Clone(r.Context())
	r2.URL.Path = "/" + tail
	r2.URL.RawPath = ""
	if r2.URL.Path == "/api/ioa/events" {
		h.serveProjectIOA(w, r2, k)
		return
	}
	if r2.URL.Path == "/api/ioa/stream" {
		h.serveProjectIOAStream(w, r2, k)
		return
	}
	k.mux.ServeHTTP(w, r2)
}

type projectInfo struct {
	ID                         string    `json:"id"`
	Name                       string    `json:"name"`
	Kind                       string    `json:"kind"`
	Task                       string    `json:"task,omitempty"`
	Scope                      string    `json:"scope,omitempty"`
	Description                string    `json:"description,omitempty"`
	Created                    time.Time `json:"created"`
	Intents                    int       `json:"intents"`
	Facts                      int       `json:"facts"`
	Evidence                   int       `json:"evidence"`
	Running                    int       `json:"running"`
	MaxRuns                    *int      `json:"max_runs"`
	MaxRunsEffective           int       `json:"max_runs_effective"`
	AutoEvidenceLimit          *int      `json:"auto_evidence_limit"`
	AutoEvidenceLimitEffective int       `json:"auto_evidence_limit_effective"`
	AutoEvidenceLimitSource    string    `json:"auto_evidence_limit_source"`
	RoundTimeout               string    `json:"round_timeout,omitempty"`
}

func (h *hub) info(p *project.Project) projectInfo {
	db := p.Store.Snapshot()
	kind := p.Kind
	if kind == "" {
		kind = project.KindPentest
	}
	out := projectInfo{
		ID:               p.ID,
		Name:             p.Name,
		Kind:             kind,
		Task:             p.TaskText(),
		Scope:            p.ScopeText(),
		Description:      p.DescriptionText(),
		Created:          p.Created,
		Intents:          len(db.Intents),
		Facts:            len(db.Facts),
		Evidence:         len(db.Evidence),
		MaxRunsEffective: h.cfg.MaxRuns,
	}
	out.AutoEvidenceLimitEffective, out.AutoEvidenceLimitSource = p.EffectiveAutoEvidenceLimit(h.cfg.MaxEvidence)
	out.RoundTimeout = p.RoundTimeoutRaw()
	if v, ok := p.MaxRunsOverride(); ok {
		out.MaxRuns = &v
		out.MaxRunsEffective = v
	}
	if v, ok := p.AutoEvidenceLimitOverride(); ok {
		out.AutoEvidenceLimit = &v
	}
	for _, r := range db.Runs {
		if r.Status == "running" {
			out.Running++
		}
	}
	return out
}

func (h *hub) commanderRoundTimeout(p *project.Project) time.Duration {
	if p == nil {
		return h.cfg.RoundTimeout
	}
	d, ok, err := project.ParseRoundTimeout(p.RoundTimeoutRaw())
	if err != nil {
		log.Printf("project %s: round_timeout 非法（%v）：用实例默认 %s", p.ID, err, h.cfg.RoundTimeout)
		return h.cfg.RoundTimeout
	}
	if ok {
		return d
	}
	return h.cfg.RoundTimeout
}

type createProjectRequest struct {
	Name              string          `json:"name"`
	Task              string          `json:"task"`
	Kind              string          `json:"kind"`
	Scope             string          `json:"scope"`
	Description       string          `json:"description"`
	Goal              string          `json:"goal"`
	QuantifiedTarget  string          `json:"quantified_target"`
	Start             *bool           `json:"start"`
	MaxRuns           json.RawMessage `json:"max_runs"`
	RoundTimeout      *string         `json:"round_timeout"`
	AutoEvidenceLimit json.RawMessage `json:"auto_evidence_limit"`
}

func (r createProjectRequest) taskText() string {
	if task := strings.TrimSpace(r.Task); task != "" {
		return task
	}
	parts := make([]string, 0, 2)
	if scope := strings.TrimSpace(r.Scope); scope != "" {
		parts = append(parts, scope)
	}
	if goal := strings.TrimSpace(r.Goal); goal != "" && goal != strings.TrimSpace(r.Scope) {
		parts = append(parts, goal)
	}
	return strings.Join(parts, "\n\n")
}

func (h *hub) serveProjects(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		all := h.mgr.All()
		out := make([]projectInfo, 0, len(all))
		for _, p := range all {
			out = append(out, h.info(p))
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"projects": out, "max_runs": h.cfg.MaxRuns,
			"max_evidence":                h.cfg.MaxEvidence,
			"recommended_min_concurrency": RecommendedMinConcurrency,
			"max_workers":                 h.cfg.MaxWorkers,
			"skipped_projects":            h.mgr.Skipped(),
			"vuln_library_quarantine":     h.vulnQuarantine,
			"round_timeout_seconds":       int(h.cfg.RoundTimeout / time.Second),
		})
	case http.MethodPost:
		var req createProjectRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "请求体不是 JSON"})
			return
		}
		var limit *int
		if len(req.MaxRuns) > 0 {
			v, err := parseMaxRuns(req.MaxRuns)
			if err != nil {
				writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
				return
			}
			limit = v
		}
		var autoEvidenceLimit *int
		if len(req.AutoEvidenceLimit) > 0 {
			v, err := parseAutoEvidenceLimit(req.AutoEvidenceLimit)
			if err != nil {
				writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
				return
			}
			autoEvidenceLimit = v
		}
		if req.RoundTimeout != nil {
			if _, _, err := project.ParseRoundTimeout(*req.RoundTimeout); err != nil {
				writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
				return
			}
		}
		kind, reason := project.NormalizeKind(req.Kind)
		if reason != "" {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": reason, "code": "project_kind_invalid"})
			return
		}
		task := req.taskText()
		name := strings.TrimSpace(req.Name)
		if name == "" {
			name = projectNameFromBrief(task)
		}
		p, err := h.mgr.CreateWithKind(name, task, kind)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]any{
				"error": "项目未创建：" + err.Error(),
				"code":  "project_create_failed",
			})
			return
		}
		if err := h.commitCreatedProject(p, func() error {
			return h.applyCreateCommit(p, req, limit, autoEvidenceLimit)
		}); err != nil {
			log.Printf("project %s: 创建内容写入失败，已回滚：%v", p.ID, err)
			writeJSON(w, http.StatusInternalServerError, map[string]any{
				"error": "项目未创建：创建内容写入失败（" + err.Error() + "），已回滚",
				"code":  "project_create_failed",
			})
			return
		}
		k := h.attach(p)
		log.Printf("project: 新建 %s（%s）", p.ID, p.Name)
		if req.Start != nil && *req.Start && k != nil && k.dec != nil {
			k.dec.Wake("operator")
		}
		writeJSON(w, http.StatusCreated, h.info(p))
	default:
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "只支持 GET / POST"})
	}
}

func (h *hub) applyCreateOptions(p *project.Project, maxRuns *int, autoEvidence *int, roundTimeout *string) error {
	if maxRuns == nil && autoEvidence == nil && roundTimeout == nil {
		return nil
	}
	if err := h.mgr.UpdateSettings(p.ID, project.SettingsUpdate{
		SetMaxRuns:           maxRuns != nil,
		MaxRuns:              maxRuns,
		RoundTimeout:         roundTimeout,
		SetAutoEvidenceLimit: autoEvidence != nil,
		AutoEvidenceLimit:    autoEvidence,
	}); err != nil {
		return fmt.Errorf("项目设置: %w", err)
	}
	return nil
}

func (h *hub) commitCreatedProject(p *project.Project, commit func() error) error {
	if err := commit(); err != nil {
		h.mgr.Remove(p.ID)
		var cleanup []error
		if cerr := p.Store.Close(); cerr != nil {
			cleanup = append(cleanup, fmt.Errorf("关闭账本：%w", cerr))
		}
		if rerr := os.RemoveAll(p.Dir); rerr != nil {
			cleanup = append(cleanup, fmt.Errorf("删除目录 %s：%w", p.Dir, rerr))
		}
		return errors.Join(append([]error{err}, cleanup...)...)
	}
	return nil
}

func (h *hub) applyCreateCommit(p *project.Project, req createProjectRequest, maxRuns *int, autoEvidence *int) error {
	if desc := strings.TrimSpace(req.Description); desc != "" {
		if err := h.mgr.SetDescription(p.ID, desc); err != nil {
			return fmt.Errorf("description: %w", err)
		}
	}
	if err := h.applyCreateOptions(p, maxRuns, autoEvidence, req.RoundTimeout); err != nil {
		return err
	}
	if req.Start != nil && !*req.Start {
		if err := p.SetPausedWithKind(true, project.PauseKindNotStarted); err != nil {
			return fmt.Errorf("paused: %w", err)
		}
	}
	if task := req.taskText(); task != "" {
		if _, err := p.Store.SaveDocument(0, store.DocumentTask, task, collab.OperatorID); err != nil {
			return fmt.Errorf("task: %w", err)
		}
		if target := strings.TrimSpace(req.QuantifiedTarget); target != "" {
			if g, _, ok := p.Store.CurrentGoal(); ok {
				if err := p.Store.SetGoalQuantifiedTarget(g.ID, target, collab.OperatorID); err != nil {
					return fmt.Errorf("goal: %w", err)
				}
			}
		}
	}
	return nil
}

func (h *hub) serveProjectItem(w http.ResponseWriter, r *http.Request) {
	rest := strings.TrimPrefix(r.URL.Path, "/api/projects/")
	id, action, _ := strings.Cut(rest, "/")
	if id == "" || strings.Contains(id, "/") {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "没有这个项目"})
		return
	}
	if action != "" {
		if action == "export" {
			h.exportProject(w, r, id)
			return
		}
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "没有这个项目操作：" + action})
		return
	}
	switch r.Method {
	case http.MethodPut:
		h.updateProject(w, r, id)
	case http.MethodDelete:
		h.deleteProject(w, r, id)
	default:
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "只支持 PUT / DELETE"})
	}
}

func (h *hub) exportProject(w http.ResponseWriter, r *http.Request, id string) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "只支持 POST"})
		return
	}
	p := h.mgr.Get(id)
	k := h.kit(id)
	if p == nil || k == nil {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "没有这个项目：" + id})
		return
	}

	h.transferMu.Lock()
	defer h.transferMu.Unlock()
	p = h.mgr.Get(id)
	k = h.kit(id)
	if p == nil || k == nil {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "没有这个项目：" + id})
		return
	}
	if !p.IsPaused() {
		writeJSON(w, http.StatusConflict, map[string]any{
			"error": "导出前先暂停项目：导出需要一个不再写入的账本",
			"code":  "project_not_paused",
		})
		return
	}
	if !k.srv.WaitIdle(2 * time.Second) {
		writeJSON(w, http.StatusConflict, map[string]any{
			"error": "还有运行在收尾，等它结束后再导出",
			"code":  "project_busy",
		})
		return
	}
	k.srv.SetDeleting(true)
	defer k.srv.SetDeleting(false)

	dir := filepath.Join(h.cfg.DataDir, "exports")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "准备导出目录失败：" + err.Error()})
		return
	}
	base := fmt.Sprintf("%s-%s", id, time.Now().Format("20060102-150405"))
	name := base + ".sakerproj"
	for i := 2; ; i++ {
		_, statErr := os.Stat(filepath.Join(dir, name))
		if os.IsNotExist(statErr) {
			break
		}
		if statErr != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "检查导出文件名失败：" + statErr.Error()})
			return
		}
		if i > 1000 {
			writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "导出文件名冲突过多"})
			return
		}
		name = fmt.Sprintf("%s-%d.sakerproj", base, i)
	}
	out := filepath.Join(dir, name)
	m, err := bundle.ExportProject(p.Dir, p.Store, out, buildVersion)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "导出失败：" + err.Error()})
		return
	}
	info, _ := os.Stat(out)
	size := int64(0)
	if info != nil {
		size = info.Size()
	}
	log.Printf("project: 导出 %s → %s（%d 个文件，%d 字节，%d 条证据缺失）",
		id, name, m.Counts.Files, size, len(m.Missing))
	writeJSON(w, http.StatusOK, map[string]any{
		"name":     name,
		"url":      "/api/exports/" + name,
		"size":     size,
		"manifest": m,
	})
}

func (h *hub) serveExport(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "只支持 GET"})
		return
	}
	name := strings.TrimPrefix(r.URL.Path, "/api/exports/")
	if name == "" || strings.ContainsAny(name, `/\:`) || name == "." || name == ".." {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "没有这个导出包"})
		return
	}
	p := filepath.Join(h.cfg.DataDir, "exports", name)
	info, err := os.Stat(p)
	if err != nil || !info.Mode().IsRegular() {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "没有这个导出包"})
		return
	}
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": name}))
	w.Header().Set("X-Content-Type-Options", "nosniff")
	http.ServeFile(w, r, p)
}

const importReadDeadline = 30 * time.Minute

func pathWithin(base, target string) bool {
	rel, err := filepath.Rel(base, target)
	if err != nil || rel == ".." || filepath.IsAbs(rel) {
		return false
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(os.PathSeparator))
}

func (h *hub) importProject(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "只支持 POST"})
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxProjectImportBody)
	deadline := time.Now().Add(importReadDeadline)
	rc := http.NewResponseController(w)
	_ = rc.SetReadDeadline(deadline)
	_ = rc.SetWriteDeadline(deadline.Add(10 * time.Minute))
	src := ""
	cleanup := func() {}
	ct := strings.ToLower(strings.TrimSpace(r.Header.Get("Content-Type")))
	if strings.HasPrefix(ct, "application/json") {
		var req struct {
			Path string `json:"path"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "请求体不是 JSON：" + err.Error()})
			return
		}
		src = strings.TrimSpace(req.Path)
		if src == "" {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "需要 path：项目包文件名或路径"})
			return
		}
		dataRoot, absErr := filepath.Abs(h.cfg.DataDir)
		if absErr != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "数据目录不可用：" + absErr.Error()})
			return
		}
		if !filepath.IsAbs(src) {
			src = filepath.Join(dataRoot, filepath.FromSlash(src))
		}
		src = filepath.Clean(src)
		if !pathWithin(dataRoot, src) {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "项目包路径必须位于数据目录内"})
			return
		}
	} else {
		f, err := bundle.CreateProjectUpload(h.cfg.DataDir)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "保存上传包失败：" + err.Error()})
			return
		}
		src = f.Name()
		cleanup = func() { _ = os.Remove(src) }
		if _, err := io.Copy(f, r.Body); err != nil {
			_ = f.Close()
			cleanup()
			code := http.StatusBadRequest
			var tooLarge *http.MaxBytesError
			if errors.As(err, &tooLarge) {
				code = http.StatusRequestEntityTooLarge
			}
			writeJSON(w, code, map[string]any{"error": "上传失败：" + err.Error()})
			return
		}
		if err := f.Close(); err != nil {
			cleanup()
			writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "保存上传包失败：" + err.Error()})
			return
		}
	}
	defer cleanup()

	h.transferMu.Lock()
	defer h.transferMu.Unlock()
	m, err := bundle.ImportProject(src, h.cfg.DataDir)
	if err != nil {
		code := http.StatusBadRequest
		if strings.Contains(err.Error(), "已经存在") {
			code = http.StatusConflict
		}
		writeJSON(w, code, map[string]any{"error": err.Error()})
		return
	}
	p, err := h.mgr.Adopt(m.Project.ID)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{
			"error": "项目包已解压，但打开项目失败：" + err.Error(),
			"path":  filepath.Join(h.cfg.DataDir, "projects", m.Project.ID),
		})
		return
	}
	h.attach(p)
	log.Printf("project: 导入 %s（%s）", p.ID, p.Name)
	writeJSON(w, http.StatusCreated, map[string]any{
		"project":  h.info(p),
		"manifest": m,
	})
}

func (h *hub) updateProject(w http.ResponseWriter, r *http.Request, id string) {
	var req struct {
		MaxRuns           json.RawMessage `json:"max_runs"`
		RoundTimeout      *string         `json:"round_timeout"`
		AutoEvidenceLimit json.RawMessage `json:"auto_evidence_limit"`
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil || (req.MaxRuns == nil && req.RoundTimeout == nil && req.AutoEvidenceLimit == nil) || dec.Decode(new(json.RawMessage)) != io.EOF {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "请提交单个项目设置对象，仅填写支持的字段"})
		return
	}
	p := h.mgr.Get(id)
	if p == nil {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "项目不存在"})
		return
	}
	var limit *int
	var err error
	if len(req.MaxRuns) > 0 {
		limit, err = parseMaxRuns(req.MaxRuns)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
	}
	var autoLimit *int
	if len(req.AutoEvidenceLimit) > 0 {
		autoLimit, err = parseAutoEvidenceLimit(req.AutoEvidenceLimit)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
	}
	if req.RoundTimeout != nil {
		if _, _, err := project.ParseRoundTimeout(*req.RoundTimeout); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
	}
	unlock, locked := p.TryLockLifecycle()
	if !locked {
		writeJSON(w, http.StatusConflict, map[string]any{
			"error": "项目正在执行另一个操作（保存或删除），稍后重试",
			"code":  "project_busy",
		})
		return
	}
	defer unlock()
	if h.mgr.Get(id) != p {
		writeJSON(w, http.StatusNotFound, map[string]any{
			"error": "项目不存在（已被删除）",
			"code":  "project_deleted",
		})
		return
	}
	update := project.SettingsUpdate{
		SetMaxRuns:           len(req.MaxRuns) > 0,
		MaxRuns:              limit,
		RoundTimeout:         req.RoundTimeout,
		SetAutoEvidenceLimit: len(req.AutoEvidenceLimit) > 0,
		AutoEvidenceLimit:    autoLimit,
	}
	if update.SetMaxRuns || update.RoundTimeout != nil || update.SetAutoEvidenceLimit {
		if err := h.mgr.UpdateSettings(id, update); err != nil {
			if errors.Is(err, project.ErrProjectNotFound) {
				writeJSON(w, http.StatusNotFound, map[string]any{
					"error": "项目不存在（已被删除）",
					"code":  "project_deleted",
				})
				return
			}
			writeJSON(w, http.StatusInternalServerError, map[string]any{
				"error": "项目设置未保存（本次提交的字段都没有写入）：" + err.Error(),
				"code":  "project_settings_write_failed",
			})
			return
		}
	}
	if k := h.kit(id); k != nil {
		k.srv.SetProjectSettings(h.scopeOf(k.proj), k.proj.DescriptionText())
		if k.dec != nil {
			if name, window := k.srv.CommanderModelInfo(); name != "" {
				k.dec.SetModelName(name)
				k.dec.SetContextWindow(window)
			}
			k.dec.SetRoundTimeout(h.commanderRoundTimeout(k.proj))
		}
	}
	cur := h.mgr.Get(id)
	if cur == nil {
		writeJSON(w, http.StatusNotFound, map[string]any{
			"error": "项目不存在（已被删除）",
			"code":  "project_deleted",
		})
		return
	}
	writeJSON(w, http.StatusOK, h.info(cur))
}

func parseMaxRuns(raw json.RawMessage) (*int, error) {
	if strings.TrimSpace(string(raw)) == "null" {
		return nil, nil
	}
	var n int
	if err := json.Unmarshal(raw, &n); err != nil {
		return nil, errors.New("max_runs 必须是整数或 null")
	}
	if n < 0 {
		return nil, errors.New("max_runs 不能是负数（0 = 不限）")
	}
	return &n, nil
}

func parseAutoEvidenceLimit(raw json.RawMessage) (*int, error) {
	if strings.TrimSpace(string(raw)) == "null" {
		return nil, nil
	}
	var n int
	if err := json.Unmarshal(raw, &n); err != nil {
		return nil, errors.New("auto_evidence_limit 必须是整数或 null")
	}
	if n < 0 {
		return nil, errors.New("auto_evidence_limit 不能是负数（0 = 不自动登记）")
	}
	return &n, nil
}

func reopenDeletedLedger(p *project.Project) (*store.Store, error) {
	if _, err := os.Stat(p.LedgerPath()); err != nil {
		return nil, fmt.Errorf("账本文件已不存在（%v），未重建空账本；从备份恢复后重启 saker", err)
	}
	return store.OpenSQLitePooled(p.LedgerPath())
}

const deleteCancelReason = "删除项目：取消运行（保留原始 stop_reason，未重放外部动作）"

const deleteCancelSettleTimeout = 10 * time.Second

func (h *hub) deleteProject(w http.ResponseWriter, r *http.Request, id string) {
	if r.URL.Query().Get("confirm") != id {
		writeJSON(w, http.StatusBadRequest, map[string]any{
			"error": "删除会删掉整个项目，需要 confirm=<项目 id>",
		})
		return
	}
	p := h.mgr.Get(id)
	if p == nil {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "没有这个项目：" + id})
		return
	}
	h.transferMu.Lock()
	defer h.transferMu.Unlock()
	p = h.mgr.Get(id)
	if p == nil {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "没有这个项目：" + id})
		return
	}
	unlock := p.LockLifecycle()
	defer unlock()

	if k := h.kit(id); k != nil {
		k.srv.SetDeleting(true)
		if n := k.srv.CancelAllWithCause(model.CancelCauseProjectStop, deleteCancelReason); n > 0 {
			log.Printf("project: %s 删除取消了 %d 个运行", id, n)
		}
		if !k.srv.WaitIdle(deleteCancelSettleTimeout) {
			k.srv.SetDeleting(false)
			writeJSON(w, http.StatusConflict, map[string]any{
				"error": "还有运行没收尾，稍后重试",
			})
			return
		}
		if err := k.srv.CheckBrowserReleaseForDeletion(); err != nil {
			k.srv.SetDeleting(false)
			writeJSON(w, http.StatusConflict, map[string]any{"error": err.Error()})
			return
		}
		k.srv.RevokeCommanderIdentity()
		k.cancel()
	}

	ownership := snapshotProjectOwnership(p)
	hostSessions, warnings := h.projectHostSessions(p)
	if err := p.Store.Close(); err != nil {
		log.Printf("project: %s 关闭账本失败：%v", id, err)
	}
	if err := os.RemoveAll(p.Dir); err != nil {
		st, reopenErr := reopenDeletedLedger(p)
		if reopenErr != nil {
			log.Printf("project: %s 目录没删干净，账本也没能重开：%v / %v", id, err, reopenErr)
			writeJSON(w, http.StatusInternalServerError, map[string]any{
				"error": "目录没删干净：" + err.Error() + "；" + reopenErr.Error(),
			})
			return
		}
		p.Store = st
		if nk := h.attach(p); nk != nil {
			nk.srv.SetDeleting(false)
		}
		writeJSON(w, http.StatusInternalServerError, map[string]any{
			"error": "目录没删干净：" + err.Error(),
		})
		return
	}
	h.mu.Lock()
	delete(h.kits, id)
	h.mu.Unlock()
	h.mgr.Remove(id)

	vulnsRemoved := 0
	if h.vulns != nil {
		n, err := h.vulns.RemoveProject(id)
		vulnsRemoved = n
		if err != nil {
			warnings = append(warnings, "清理漏洞库失败："+err.Error())
		}
	}
	sessionCleanup, sessionWarnings := h.discoverProjectHostSessions(id, p.Dir, hostSessions)
	for _, session := range sessionCleanup {
		if _, exists := ownership.bySession[session.SessionID]; !exists {
			ownership.bySession[session.SessionID] = projectedParticipant{
				ID: "session:" + session.SessionID, Kind: "run", Title: "已删除项目的历史会话",
			}
		}
	}
	ioaRemoved, ioaWarnings := h.purgeDeletedProjectIOA(ownership)
	warnings = append(warnings, ioaWarnings...)
	sessionsRemoved, deleteWarnings := deleteProjectHostSessions(sessionCleanup)
	warnings = append(warnings, sessionWarnings...)
	warnings = append(warnings, deleteWarnings...)
	if len(warnings) > 0 {
		log.Printf("project: %s 已删除，但数据清理有 %d 条告警：%s", id, len(warnings), strings.Join(warnings, "；"))
	}
	log.Printf("project: 删除 %s（漏洞 %d 条、宿主会话 %d 个、IOA 观察 %d 条已清理）",
		id, vulnsRemoved, sessionsRemoved, ioaRemoved)
	writeJSON(w, http.StatusOK, map[string]any{
		"deleted":             id,
		"vulns_kept":          0,
		"vulns_removed":       vulnsRemoved,
		"sessions_removed":    sessionsRemoved,
		"ioa_records_removed": ioaRemoved,
		"cleanup_warnings":    warnings,
		"projects":            h.mgr.Len(),
	})
}

const shutdownDrainTimeout = 90 * time.Second

const shutdownCleanupGrace = shutdownDrainTimeout + 30*time.Second

const hostStopBudget = 5 * time.Second

const drainSettleTimeout = 15 * time.Second

func (h *hub) DrainAll(timeout time.Duration) int {
	if timeout <= 0 || timeout > shutdownDrainTimeout {
		timeout = shutdownDrainTimeout
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	var (
		wg       sync.WaitGroup
		mu       sync.Mutex
		canceled int
	)
	for _, p := range h.mgr.All() {
		k := h.kit(p.ID)
		if k == nil {
			continue
		}
		wg.Add(1)
		go func(k *kit, id string) {
			defer wg.Done()
			k.srv.BeginDrain()
			n, err := k.srv.DrainRunning(ctx, timeout)
			if err != nil {
				log.Printf("shutdown: %s 的收尾窗口被中断：%v", id, err)
			}
			if !k.srv.WaitIdle(drainSettleTimeout) {
				log.Printf("shutdown: %s 仍有运行未在 %s 内结束", id, drainSettleTimeout)
			}
			k.srv.RevokeCommanderIdentity()
			mu.Lock()
			canceled += n
			mu.Unlock()
		}(k, p.ID)
	}
	wg.Wait()
	return canceled
}

func (h *hub) serveVulnEvidence(w http.ResponseWriter, r *http.Request) {
	rel := strings.TrimPrefix(r.URL.Path, "/api/vulns/evidence/")
	path, ok := h.vulns.EvidencePath(rel)
	if !ok {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "没有这份证据"})
		return
	}
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if r.URL.Query().Get("download") == "1" {
		w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": pathpkg.Base(rel)}))
	} else {
		w.Header().Set("Content-Disposition", "inline")
		w.Header().Set("X-Frame-Options", "SAMEORIGIN")
		if ct, ok := evidence.DocumentType("", path); ok {
			w.Header().Set("Content-Type", ct)
			w.Header().Set("Content-Security-Policy", "sandbox")
		}
	}
	http.ServeFile(w, r, path)
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func projectNameFromBrief(brief string) string {
	for _, line := range strings.Split(brief, "\n") {
		if line = strings.TrimSpace(line); line != "" {
			r := []rune(line)
			if len(r) > 40 {
				return string(r[:40]) + "…"
			}
			return line
		}
	}
	return "未命名项目"
}
