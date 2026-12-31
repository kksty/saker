package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/kksty/saker/internal/aopexec"
	"github.com/kksty/saker/internal/collab"
	"github.com/kksty/saker/internal/model"
)

type identityCtxKey struct{}

func WithIdentity(ctx context.Context, id collab.Identity) context.Context {
	return context.WithValue(ctx, identityCtxKey{}, id)
}

func identityOf(r *http.Request) (collab.Identity, bool) {
	id, ok := r.Context().Value(identityCtxKey{}).(collab.Identity)
	return id, ok
}

type agentSurfaceCtxKey struct{}

func WithAgentSurface(ctx context.Context) context.Context {
	return context.WithValue(ctx, agentSurfaceCtxKey{}, true)
}

func IsAgentSurface(ctx context.Context) bool {
	marked, _ := ctx.Value(agentSurfaceCtxKey{}).(bool)
	return marked
}

type reviewerSurfaceCtxKey struct{}

func WithReviewerSurface(ctx context.Context) context.Context {
	return context.WithValue(ctx, reviewerSurfaceCtxKey{}, true)
}

func IsReviewerSurface(ctx context.Context) bool {
	marked, _ := ctx.Value(reviewerSurfaceCtxKey{}).(bool)
	return marked
}

func harnessSession(r *http.Request) bool {
	if _, ok := identityOf(r); ok {
		return true
	}
	return IsAgentSurface(r.Context())
}

const identityFile = ".saker/identity.json"

const authFile = ".saker/auth"

func identityPath(workDir string) string {
	return filepath.Join(workDir, filepath.FromSlash(identityFile))
}

func authPath(workDir string) string {
	return filepath.Join(workDir, filepath.FromSlash(authFile))
}

func writeRunIdentity(workDir string, id collab.Identity) error {
	path := identityPath(workDir)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(id, "", "  ")
	if err != nil {
		return err
	}
	if err := writeSecretFile(path, data); err != nil {
		return err
	}
	return writeSecretFile(authPath(workDir), []byte("Authorization: Bearer "+id.Token+"\n"))
}

func writeSecretFile(path string, data []byte) error {
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	if err := os.Chmod(tmp, 0o600); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

func (s *Server) publishRunIdentity(workDir string, id collab.Identity) error {
	s.identityMu.Lock()
	defer s.identityMu.Unlock()
	in, ok := s.Store.GetIntent(id.IntentID)
	if !ok || in.RunID != id.RunID || in.Status != model.StatusRunning {
		return fmt.Errorf("run %s 已不再持有意图 %s", id.RunID, id.IntentID)
	}
	return writeRunIdentity(workDir, id)
}

func (s *Server) removeRunIdentity(intentID, runID string) {
	s.identityMu.Lock()
	defer s.identityMu.Unlock()
	path := identityPath(filepath.Join(s.CaseRoot, intentID))
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return
	}
	if err != nil {
		log.Printf("run %s: 读取待清理身份失败：%v", runID, err)
		return
	}
	var id collab.Identity
	if err := json.Unmarshal(raw, &id); err != nil {
		log.Printf("run %s: 解析待清理身份失败：%v", runID, err)
		return
	}
	if id.RunID != runID {
		return
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		log.Printf("run %s: 清理身份失败：%v", runID, err)
	}
	if err := os.Remove(authPath(filepath.Join(s.CaseRoot, intentID))); err != nil && !errors.Is(err, os.ErrNotExist) {
		log.Printf("run %s: 清理身份头失败：%v", runID, err)
	}
}

func (s *Server) runIntentFromParticipant(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	in, ok := s.Store.GetIntent(id)
	if !ok {
		writeErr(w, http.StatusNotFound, "意图不存在")
		return
	}
	if in.Status != model.StatusPending {
		writeJSON(w, http.StatusConflict, map[string]any{
			"error": "执行者只能派发待派发意图（当前状态为 " + in.Status + "）；已停放或已结束的意图由指挥官或操作员重开",
			"code":  "intent_not_pending",
		})
		return
	}
	s.runIntentAdmitted(w, r, id, false)
}

func (s *Server) AgentHandler() http.Handler { return s.agentMux }

const (
	defaultEventTailLines = 40
	maxEventTailLines     = 200
)

func (s *Server) registerAgent(mux *http.ServeMux) {
	mux.HandleFunc("PUT /api/intents/{id}/context", s.updateTaskContext)
	mux.HandleFunc("POST /api/intents", s.createIntent)
	mux.HandleFunc("POST /api/intents/{id}/run", s.runIntentFromParticipant)
	mux.HandleFunc("PUT /api/intents/{id}/parent", s.setIntentParent)
	mux.HandleFunc("POST /api/declarations", s.declareStructured)
	mux.HandleFunc("GET /api/traffic/flows", s.listHTTPFlows)
	mux.HandleFunc("GET /api/traffic/flow", s.httpFlow)
	mux.HandleFunc("GET /api/kb", s.worldKB)
	mux.HandleFunc("POST /api/kb/candidates", s.nominateWorldKB)
	mux.HandleFunc("GET /api/time", serverTime)
	s.registerActions(mux)
	s.registerResourceRoutes(mux)
	s.registerFocusRoutes(mux)
	s.registerPlatformBoundary(mux)
	mux.HandleFunc("GET /api/artifacts", s.listArtifacts)
	mux.HandleFunc("GET /api/artifacts/data", s.artifactData)
	mux.HandleFunc("GET /api/access", s.listAccess)
	mux.HandleFunc("GET /api/access/{id}/material", s.accessMaterial)
	mux.HandleFunc("POST /api/access/{id}/use", s.useAccess)
	mux.HandleFunc("POST /api/access/{id}/lease", func(w http.ResponseWriter, r *http.Request) {
		if _, ok := identityOf(r); !ok {
			writeErr(w, 401, "缺少本轮协作身份")
			return
		}
		s.browserLease(w, r)
	})
	mux.HandleFunc("POST /api/intents/{id}/operator", s.requestOperator)
	mux.HandleFunc("GET /api/participants", s.agentParticipants)
	mux.HandleFunc("GET /api/participants/self", s.agentSelf)
	mux.HandleFunc("GET /api/runs/{id}/events/tail", s.agentRunEventsTail)
	mux.HandleFunc("GET /api/runs/{id}", s.getRun)
	mux.HandleFunc("GET /api/runs/{id}/auto-evidence", s.runAutoEvidence)
	mux.HandleFunc("GET /api/workers", s.agentWorkers)
	mux.HandleFunc("POST /api/messages", s.agentSendMessage)
	mux.HandleFunc("GET /api/intents/{id}", s.agentIntent)
	mux.HandleFunc("GET /api/intents/{id}/readiness", s.getIntentReadiness)
	mux.HandleFunc("GET /api/facts", s.agentFacts)
	mux.HandleFunc("GET /api/changes", s.changes)
	mux.HandleFunc("GET /api/context", s.workingContext)
	mux.HandleFunc("GET /api/experience", s.experienceCandidates)
	mux.HandleFunc("GET /api/playbooks/{id}/history", s.playbookHistory)
	mux.HandleFunc("PATCH /api/playbooks/{id}", s.editPlaybook)
	mux.HandleFunc("POST /api/playbooks/{id}/archive", s.archivePlaybook)
	mux.HandleFunc("POST /api/playbooks/{id}/retire", s.retirePlaybook)
	mux.HandleFunc("GET /api/retrieval/status", s.retrievalStatus)
	mux.HandleFunc("POST /api/context/ack", s.acknowledgeContext)
	mux.HandleFunc("GET /api/graph", s.graphQuery)
	mux.HandleFunc("GET /api/runs/{id}/output", s.runOutput)
	mux.HandleFunc("GET /api/facts/{id}", s.getFact)
	mux.HandleFunc("POST /api/facts/{id}/withdraw", s.withdrawFact)
	mux.HandleFunc("POST /api/intents/{id}/wait", s.waitIntent)
	mux.HandleFunc("POST /api/intents/{id}/handoff", s.handoffIntent)
	mux.HandleFunc("GET /api/intents/{id}/usage", s.intentUsage)
}

type participantView struct {
	ID             string `json:"id"`
	Address        string `json:"address"`
	Kind           string `json:"kind"`
	IntentID       string `json:"intent_id,omitempty"`
	Title          string `json:"title"`
	Status         string `json:"status,omitempty"`
	Generation     int    `json:"generation,omitempty"`
	RunID          string `json:"run_id,omitempty"`
	Profile        string `json:"profile,omitempty"`
	Session        string `json:"session,omitempty"`
	ResolvedModel  string `json:"model,omitempty"`
	Tier           string `json:"tier,omitempty"`
	HandoffVersion int    `json:"handoff_version,omitempty"`
	Contactable    bool   `json:"contactable"`
	Note           string `json:"note,omitempty"`
	Delivery       string `json:"delivery,omitempty"`
	Authorized     *bool  `json:"authorized,omitempty"`
}

func participantAddressing() map[string]string {
	return map[string]string{
		"address":   "参与者 id（如 pt_in_x）：写入 IOA；即使对方正在运行也不进入当前回合，只等它下一次运行读取。已停放或已完成的意图不会因收信重开。",
		"session":   "只在对方当前 run 运行中出现在 /participants；发到这里才进入它的当前会话收件箱，下一回合读入（不打断在跑的工具）。",
		"commander": "固定参与者地址 commander，始终可发；有在跑运行则进入当前会话，否则等下一次指挥官轮次读取。",
	}
}

func (s *Server) agentParticipants(w http.ResponseWriter, r *http.Request) {
	id, ok := identityOf(r)
	if !ok {
		writeErr(w, http.StatusUnauthorized, "缺少协作身份")
		return
	}
	views := s.participantViews()
	for i := range views {
		allowed := true
		switch views[i].ID {
		case collab.CommanderID, id.ParticipantID:
		default:
			allowed = s.peerAllowed(id.ParticipantID, views[i].ID)
		}
		views[i].Authorized = &allowed
		if !allowed {
			views[i].Session = ""
			views[i].Delivery = "当前 peer 规则未授权你与它通信：不要发送；需要沟通时请通过指挥官或操作员调整授权。"
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"self": id.ParticipantID, "participants": views, "addressing": participantAddressing(),
	})
}

func (s *Server) listParticipants(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"participants": s.participantViews(), "addressing": participantAddressing()})
}

func (s *Server) participantViews() []participantView {
	commander := participantView{
		ID: collab.CommanderID, Kind: "commander", Title: "指挥官", Address: collab.CommanderID,
		Contactable: true, Note: "汇报与请示直接发 to=commander；运行中的一轮经 IOA 送入当前会话，否则等下一次指挥官轮次读取。执行者不能直接给 operator 发消息。",
		Delivery: "固定参与者地址 commander，始终可发；有在跑运行则进入当前会话，否则等下一次指挥官轮次读取。",
	}
	if run, live := s.liveCommanderRun(); live {
		commander.Session = sessionForLiveRun(s.CommanderDir(), run)
	}
	out := []participantView{commander}
	latest := s.latestRuns()
	for _, in := range s.Store.ListIntents() {
		out = append(out, s.participantOf(in, latest[in.ID]))
	}
	return out
}

type runTailView struct {
	ID              string `json:"id"`
	IntentID        string `json:"intent_id"`
	Purpose         string `json:"purpose,omitempty"`
	Status          string `json:"status"`
	Model           string `json:"model,omitempty"`
	Profile         string `json:"profile,omitempty"`
	ResolvedProfile string `json:"resolved_profile,omitempty"`
}

func (s *Server) agentRunEventsTail(w http.ResponseWriter, r *http.Request) {
	if _, ok := identityOf(r); !ok {
		writeErr(w, http.StatusUnauthorized, "缺少协作身份")
		return
	}
	runID := r.PathValue("id")
	if !isPlainID(runID) {
		writeErr(w, http.StatusNotFound, "没有这个 run："+runID)
		return
	}
	run, ok := s.Store.GetRun(runID)
	if !ok || supportPurpose(run.Purpose) {
		writeErr(w, http.StatusNotFound, "没有这个 run："+runID)
		return
	}
	lines, err := strconv.Atoi(strings.TrimSpace(r.URL.Query().Get("lines")))
	if err != nil || lines <= 0 {
		lines = defaultEventTailLines
	}
	if lines > maxEventTailLines {
		writeErr(w, http.StatusBadRequest,
			fmt.Sprintf("lines 上限 %d：一次只读事件尾部，完整日志在控制台", maxEventTailLines))
		return
	}
	events, total, err := readRunEventTail(s.DataDir, runID, lines)
	if err != nil {
		if errors.Is(err, errJournalVersion) {
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
		writeErr(w, http.StatusNotFound, "run 没有事件日志："+runID)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"run": runTailView{
			ID: run.ID, IntentID: run.IntentID, Purpose: run.Purpose, Status: run.Status,
			Model: run.Model, Profile: run.Profile, ResolvedProfile: run.ResolvedProfile,
		},
		"events":    events,
		"lines":     lines,
		"truncated": total > lines,
	})
}

func (s *Server) agentIntent(w http.ResponseWriter, r *http.Request) {
	id, ok := identityOf(r)
	if !ok {
		writeErr(w, http.StatusUnauthorized, "缺少协作身份")
		return
	}
	intentID := r.PathValue("id")
	if intentID != id.IntentID {
		writeErr(w, http.StatusForbidden, "只能读取自己的意图")
		return
	}
	in, ok := s.Store.GetIntent(intentID)
	if !ok {
		writeErr(w, http.StatusNotFound, "意图不存在")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"intent": in})
}

func (s *Server) agentSelf(w http.ResponseWriter, r *http.Request) {
	id, ok := identityOf(r)
	if !ok {
		writeErr(w, http.StatusUnauthorized, "缺少协作身份")
		return
	}
	in, found := s.Store.GetIntent(id.IntentID)
	if !found {
		writeErr(w, http.StatusNotFound, "意图不存在")
		return
	}
	latest := s.latestRuns()[in.ID]
	writeJSON(w, http.StatusOK, map[string]any{
		"identity": map[string]any{
			"project_id": id.ProjectID, "participant_id": id.ParticipantID,
			"intent_id": id.IntentID, "run_id": id.RunID, "generation": id.Generation,
			"expires_at": id.ExpiresAt,
		},
		"participant": s.participantOf(in, latest),
	})
}

func (s *Server) participantOf(in model.Intent, run model.Run) participantView {
	generation := in.Attempts
	if run.ID != "" {
		generation = run.Generation
	}
	v := participantView{
		ID: collab.ParticipantID(in.ID), Kind: "intent", IntentID: in.ID,
		Address: collab.ParticipantID(in.ID), Session: s.liveSession(in),
		Title: in.Title, Status: in.Status, Generation: generation,
		RunID: in.RunID, Profile: in.Profile, HandoffVersion: in.HandoffVersion,
	}
	if run.ID != "" {
		v.RunID = run.ID
		v.ResolvedModel = run.Model
		v.Tier = run.Tier
		if v.Profile == "" {
			v.Profile = run.ResolvedProfile
		}
	}
	switch in.Status {
	case model.StatusPending:
		v.Contactable = true
		v.Delivery = "address 写入 IOA，等这个意图下一次运行读取；当前没有活跃运行。"
	case model.StatusRunning:
		v.Contactable = true
		if v.Session != "" {
			v.Delivery = "要进入当前运行请用 session（当前会话收件箱，下一回合读入，不打断在跑的工具）。address 即使现在发也只等下一次运行读取。"
		} else {
			v.Delivery = "当前 run 在跑但尚无可用的 session；发到 address 只写入 IOA，等下一次运行读取。"
		}
	case model.StatusWaiting:
		v.Contactable = true
		v.Delivery = "当前在等待外部动作，没有活跃运行；address 写入 IOA，等待结束后的下一次运行读取。"
	case model.StatusDone:
		v.Contactable = false
		v.Note = "意图已完成；重开归指挥官或操作员，消息不会静默复活它——要它收到，先 handoff 给指挥官"
		v.Delivery = "当前不可投递：发到 address 只写入 IOA，不会重开或唤醒这个意图；重开并开始新运行后才可能展示。"
	case model.StatusParked:
		v.Contactable = false
		v.Note = "意图当前已停放；重开归指挥官或操作员，消息不会静默复活它——要它收到，先 handoff 给指挥官"
		v.Delivery = "当前已停放，没有运行会读取：发到 address 只写入 IOA；重开并开始新运行后才可能展示。"
	}
	return v
}

func (s *Server) liveSession(in model.Intent) string {
	if in.Status != model.StatusRunning || in.RunID == "" {
		return ""
	}
	run, ok := s.Store.GetRun(in.RunID)
	if !ok || run.Status != model.RunRunning {
		return ""
	}
	return sessionForLiveRun(filepath.Join(s.CaseRoot, in.ID), run)
}

func sessionForLiveRun(workDir string, run model.Run) string {
	sess, ok := aopexec.ReadSessionForRun(workDir, run.ID)
	if !ok {
		return ""
	}
	return strings.TrimSpace(sess.Session)
}

func (s *Server) latestRuns() map[string]model.Run {
	out := map[string]model.Run{}
	for _, r := range s.Store.Runs() {
		if supportPurpose(r.Purpose) {
			continue
		}
		cur, ok := out[r.IntentID]
		if !ok || r.StartedAt.After(cur.StartedAt) {
			out[r.IntentID] = r
		}
	}
	return out
}

type sendMessageReq struct {
	Durable        bool     `json:"durable"`
	To             string   `json:"to"`
	Kind           string   `json:"kind"`
	Text           string   `json:"text"`
	FactRefs       []string `json:"fact_refs"`
	InReplyTo      string   `json:"in_reply_to"`
	IdempotencyKey string   `json:"idempotency_key"`
	ToGeneration   int      `json:"to_generation"`
}

const maxMessageText = 16 << 10

func (s *Server) agentSendMessage(w http.ResponseWriter, r *http.Request) {
	id, ok := identityOf(r)
	if !ok {
		writeErr(w, http.StatusUnauthorized, "缺少协作身份")
		return
	}
	var req sendMessageReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "请求体不是 JSON")
		return
	}
	req.To = strings.TrimSpace(req.To)
	req.Text = strings.TrimSpace(req.Text)
	req.Kind = strings.TrimSpace(req.Kind)
	if req.To == "" || req.Text == "" {
		writeErr(w, http.StatusBadRequest, "to 与 text 必填")
		return
	}
	if len([]rune(req.Text)) > maxMessageText {
		writeErr(w, http.StatusBadRequest, fmt.Sprintf("消息太长（上限 %d 字）", maxMessageText))
		return
	}
	if req.To == id.ParticipantID {
		writeErr(w, http.StatusBadRequest, "不能给自己发消息")
		return
	}
	for _, ref := range req.FactRefs {
		if _, ok := s.Store.FactByID(strings.TrimSpace(ref)); !ok {
			writeErr(w, http.StatusBadRequest, "引用的事实不存在："+ref)
			return
		}
	}
	quotedAppID := strings.TrimSpace(req.InReplyTo)
	quotedID := ""
	if quotedAppID != "" {
		quoted, ok := s.resolveQuoted(quotedAppID)
		if !ok {
			writeErr(w, http.StatusBadRequest, "回复的消息不存在："+quotedAppID)
			return
		}
		betweenParties := (quoted.From == id.ParticipantID && quoted.To == req.To) ||
			(quoted.From == req.To && quoted.To == id.ParticipantID)
		if !betweenParties {
			writeErr(w, http.StatusBadRequest, "回复引用不成立：只能引用你们两人之间的一条消息")
			return
		}
		quotedID = quoted.ID
		if quoted.EventID != "" {
			quotedAppID = quoted.EventID
		} else {
			quotedAppID = quoted.ID
		}
	}
	if req.To == collab.OperatorID && id.ParticipantID != collab.CommanderID {
		writeErr(w, http.StatusForbidden, "执行者不直接联系操作员：请发给指挥官，由它决定是否上报操作员")
		return
	}
	if req.To == collab.OperatorID && req.ToGeneration != 0 {
		writeErr(w, 400, "操作员不使用 generation")
		return
	}
	if req.To == collab.CommanderID && req.ToGeneration != 0 {
		writeErr(w, http.StatusBadRequest, "指挥官不使用 generation：不要带 to_generation")
		return
	}
	eventKey := peerEventKey(id, req, req.To)
	if eventKey != "" {
		msg, replayed, err := s.replayKeyedOutgoing(outgoingMessage{
			To: req.To, From: id.ParticipantID, Kind: req.Kind, Text: req.Text,
			EventID: messageEventID(eventKey), InReplyTo: quotedAppID, ReplyTo: quotedID,
			FactRefs: req.FactRefs,
		})
		if err != nil {
			s.writeOutboundError(w, err)
			return
		}
		if replayed {
			writeJSON(w, http.StatusOK, map[string]any{"message": msg, "created": false, "delivery": msg.Status})
			return
		}
	}
	if req.To == collab.OperatorID {
		msg, created, err := s.postPeerMessage(r.Context(), id, req, collab.OperatorID, quotedID, quotedAppID)
		if err != nil {
			s.writeOutboundError(w, err)
			return
		}
		if created {
			s.appendCollabEvent(id.RunID, msg, "out", msg.Status)
		}
		writeJSON(w, sentStatus(created), map[string]any{"message": msg, "created": created, "delivery": msg.Status})
		return
	}
	if req.To == collab.CommanderID {
		msg, created, err := s.postPeerMessage(r.Context(), id, req, collab.CommanderID, quotedID, quotedAppID)
		if err != nil {
			s.writeOutboundError(w, err)
			return
		}
		if created {
			s.appendCollabEvent(id.RunID, msg, "out", msg.Status)
		}
		writeJSON(w, sentStatus(created), map[string]any{
			"message": msg, "created": created, "delivery": msg.Status,
		})
		return
	}
	targetID, ok := collab.IntentIDFromParticipant(req.To)
	if !ok {
		writeErr(w, http.StatusBadRequest, "不是可用的参与者 id："+req.To)
		return
	}
	target, found := s.Store.GetIntent(targetID)
	if !found {
		writeErr(w, http.StatusNotFound, "参与者不存在："+req.To)
		return
	}
	if !s.peerAllowed(id.ParticipantID, req.To) {
		writeJSON(w, http.StatusForbidden, map[string]any{
			"error": "未授权：项目 peer 规则不允许从 " + id.ParticipantID + " 发给 " + req.To + "；让 operator 用 PUT /api/peers 授权",
			"code":  "peer_denied",
		})
		return
	}
	targetGeneration := currentDispatchGeneration(target, s.Store.Runs())
	if req.ToGeneration != 0 && req.ToGeneration != targetGeneration {
		writeErr(w, http.StatusConflict,
			fmt.Sprintf("目标已换代（请求 %d，当前 %d）：旧 run 不能给新 holder 投递", req.ToGeneration, targetGeneration))
		return
	}
	switch target.Status {
	case model.StatusDone:
		writeErr(w, http.StatusConflict, "目标意图已完成（done）：本条消息未写入 IOA，也不会重开或唤醒它。需要它处理请把请求发给指挥官，由它决定是否重开。")
		return
	case model.StatusParked:
		writeErr(w, http.StatusConflict, "目标意图已停放（parked）：本条消息未写入 IOA，也不会重开或唤醒它。重开由指挥官或操作员决定；可把请求发给指挥官。")
		return
	}

	msg, created, err := s.postPeerMessage(r.Context(), id, req, req.To, quotedID, quotedAppID)
	if err != nil {
		s.writeOutboundError(w, err)
		return
	}
	if created {
		s.appendCollabEvent(id.RunID, msg, "out", msg.Status)
	}
	writeJSON(w, sentStatus(created), map[string]any{
		"message": msg, "created": created, "delivery": msg.Status,
	})
}

func (s *Server) postPeerMessage(ctx context.Context, id collab.Identity, req sendMessageReq, to, replyTo, quotedAppID string) (model.Message, bool, error) {
	eventKey := peerEventKey(id, req, to)
	return s.sendOutgoingWithStatus(ctx, outgoingMessage{
		To: to, From: id.ParticipantID, Kind: req.Kind, Text: req.Text,
		EventID: messageEventID(eventKey), InReplyTo: quotedAppID, ReplyTo: replyTo,
		FactRefs: req.FactRefs,
	})
}

func peerEventKey(id collab.Identity, req sendMessageReq, to string) string {
	key := strings.TrimSpace(req.IdempotencyKey)
	if key == "" {
		return ""
	}
	return "peer\x00" + id.ProjectID + "\x00" + id.ParticipantID + "\x00" + to + "\x00" + key
}

type factView struct {
	EntityRef             string              `json:"entity_ref,omitempty"`
	AppliesTo             *model.FactScope    `json:"applies_to,omitempty"`
	SourceRunID           string              `json:"source_run_id,omitempty"`
	DeclarationRef        string              `json:"declaration_ref,omitempty"`
	DeclarationID         string              `json:"declaration_id,omitempty"`
	ClaimVersion          uint64              `json:"claim_version"`
	ObservedAt            *time.Time          `json:"observed_at,omitempty"`
	EffectiveAt           *time.Time          `json:"effective_at,omitempty"`
	Withheld              *model.FactWithheld `json:"withheld,omitempty"`
	ContextRef            string              `json:"execution_context_ref,omitempty"`
	ID                    string              `json:"id"`
	IntentID              string              `json:"intent_id"`
	Kind                  string              `json:"kind"`
	Title                 string              `json:"title"`
	Summary               string              `json:"summary,omitempty"`
	DeclaredConfidence    string              `json:"declared_confidence,omitempty"`
	ClaimForm             string              `json:"claim_form,omitempty"`
	Origin                string              `json:"origin,omitempty"`
	Proof                 string              `json:"proof,omitempty"`
	ConfidenceState       string              `json:"confidence_state"`
	ProofState            string              `json:"proof_state"`
	Withdrawn             bool                `json:"withdrawn"`
	Severity              string              `json:"severity,omitempty"`
	SeverityBasis         string              `json:"severity_basis,omitempty"`
	SourceRef             string              `json:"source_ref,omitempty"`
	EvidenceIDs           []string            `json:"evidence_ids,omitempty"`
	Evidence              int                 `json:"evidence"`
	DeclaredEvidence      int                 `json:"declared_evidence,omitempty"`
	DeclaredEvidencePaths []string            `json:"declared_evidence_paths,omitempty"`
	EvidenceIncomplete    bool                `json:"evidence_incomplete,omitempty"`
	EvidenceNote          string              `json:"evidence_note,omitempty"`
	Tags                  []string            `json:"tags,omitempty"`
	Refs                  []model.Ref         `json:"refs,omitempty"`
	CreatedAt             time.Time           `json:"created_at"`
}

type factJSON struct {
	model.Fact
	Withdrawn             bool     `json:"withdrawn"`
	ConfidenceState       string   `json:"confidence_state"`
	ProofState            string   `json:"proof_state"`
	Evidence              int      `json:"evidence"`
	DeclaredEvidence      int      `json:"declared_evidence,omitempty"`
	DeclaredEvidencePaths []string `json:"declared_evidence_paths,omitempty"`
	EvidenceIncomplete    bool     `json:"evidence_incomplete,omitempty"`
	EvidenceNote          string   `json:"evidence_note,omitempty"`
}

func (v factView) MarshalJSON() ([]byte, error) {
	if v.Withheld == nil {
		type viewAlias factView
		return json.Marshal(viewAlias(v))
	}
	return json.Marshal(struct {
		ID        string              `json:"id"`
		IntentID  string              `json:"intent_id,omitempty"`
		Kind      string              `json:"kind"`
		Withdrawn bool                `json:"withdrawn"`
		Withheld  *model.FactWithheld `json:"withheld"`
	}{
		ID:        v.ID,
		IntentID:  v.IntentID,
		Kind:      v.Kind,
		Withdrawn: v.Withdrawn,
		Withheld:  v.Withheld,
	})
}

func (f factJSON) MarshalJSON() ([]byte, error) {
	if f.Fact.Withheld == nil {
		raw, err := json.Marshal(f.Fact)
		if err != nil {
			return nil, err
		}
		var obj map[string]json.RawMessage
		if err := json.Unmarshal(raw, &obj); err != nil {
			return nil, err
		}
		delete(obj, "pending_evidence")
		set := func(key string, v any) error {
			b, err := json.Marshal(v)
			if err != nil {
				return err
			}
			obj[key] = b
			return nil
		}
		for key, value := range map[string]any{
			"withdrawn":        f.Withdrawn,
			"confidence_state": f.Fact.ConfidenceState(),
			"proof_state":      f.Fact.ProofState(),
		} {
			if err := set(key, value); err != nil {
				return nil, err
			}
		}
		readout := f.Fact.EvidenceReadout()
		if err := set("evidence", readout.Evidence); err != nil {
			return nil, err
		}
		if readout.EvidenceIncomplete {
			for key, value := range map[string]any{
				"declared_evidence":       readout.DeclaredEvidence,
				"declared_evidence_paths": readout.DeclaredEvidencePaths,
				"evidence_incomplete":     readout.EvidenceIncomplete,
				"evidence_note":           readout.EvidenceNote,
			} {
				if err := set(key, value); err != nil {
					return nil, err
				}
			}
		}
		return json.Marshal(obj)
	}
	raw, err := f.Fact.MarshalJSON()
	if err != nil {
		return nil, err
	}
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(raw, &obj); err != nil {
		return nil, err
	}
	obj["withdrawn"] = json.RawMessage(strconv.FormatBool(f.Withdrawn))
	return json.Marshal(obj)
}

func factJSONOf(f model.Fact) factJSON {
	readout := f.EvidenceReadout()
	return factJSON{
		Fact: f, Withdrawn: f.Withdrawn(),
		ConfidenceState: f.ConfidenceState(), ProofState: f.ProofState(),
		Evidence: readout.Evidence, DeclaredEvidence: readout.DeclaredEvidence,
		DeclaredEvidencePaths: readout.DeclaredEvidencePaths,
		EvidenceIncomplete:    readout.EvidenceIncomplete, EvidenceNote: readout.EvidenceNote,
	}
}

func factJSONList(facts []model.Fact) []factJSON {
	out := make([]factJSON, 0, len(facts))
	for _, f := range facts {
		out = append(out, factJSONOf(f))
	}
	return out
}

func (s *Server) agentFacts(w http.ResponseWriter, r *http.Request) {
	page, err := s.searchFacts(r)
	if err != nil {
		retrievalError(w, err)
		return
	}
	out := make([]factView, 0, len(page.Facts))
	for _, f := range page.Facts {
		out = append(out, toFactView(f))
	}
	writeJSON(w, 200, map[string]any{"facts": out, "next_cursor": page.NextCursor, "has_more": page.HasMore, "total": page.Total, "snapshot_version": page.Version, "search": page.Search, "matches": page.Matches})
}

func toFactView(f model.Fact) factView {
	readout := f.EvidenceReadout()
	return factView{
		EntityRef: f.EntityRef,
		AppliesTo: f.AppliesTo,
		ID:        f.ID, IntentID: f.IntentID, Kind: f.Kind, Title: f.Title, SourceRunID: f.SourceRunID, DeclarationRef: f.DeclarationRef,
		DeclarationID: f.DeclarationID, ClaimVersion: f.ClaimVersion, ObservedAt: f.ObservedAt, ContextRef: f.ExecutionContextRef,
		EffectiveAt: f.EffectiveAt, Withheld: f.Withheld,
		Summary: f.Summary, DeclaredConfidence: f.DeclaredConfidence, ClaimForm: f.ClaimForm, Origin: f.Origin,
		Proof: f.Proof, ConfidenceState: f.ConfidenceState(), ProofState: f.ProofState(),
		Withdrawn: f.Withdrawn(), Severity: f.Severity, SeverityBasis: f.SeverityBasis, SourceRef: f.SourceRef,
		EvidenceIDs: f.EvidenceIDs,
		Evidence:    readout.Evidence, DeclaredEvidence: readout.DeclaredEvidence,
		DeclaredEvidencePaths: readout.DeclaredEvidencePaths,
		EvidenceIncomplete:    readout.EvidenceIncomplete, EvidenceNote: readout.EvidenceNote,
		Tags: f.Tags, Refs: f.Refs, CreatedAt: f.CreatedAt,
	}
}
