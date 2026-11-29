package api

// B (stigmergy) application surface: autonomous registration, claim/release,
// explicit subscriptions, and the ledger read model.
//
// This file is deliberately a thin layer over store/swarm. Registration is one
// CreateIntent transaction (a claimed row when the caller asks to claim in the
// same step); claim/release are the store's atomic reservations; the detail is
// the swarm package's read-only projection. Nothing here dispatches a run: the
// supervisor in swarm_loop.go materialises a claim into a run, and the operator's
// dispatch entry stays available as the manual path. The one goal write on this
// face belongs to the closer (a SwarmAssess direction), not to every executor.

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/kksty/saker/internal/collab"
	"github.com/kksty/saker/internal/ledger"
	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/store"
	"github.com/kksty/saker/internal/swarm"
)

// swarmEnabled answers the feature flag at request time. A project that has not
// opted in answers as if these routes did not exist, the same shape the agent
// surface uses for an absent route.
func (s *Server) swarmEnabled(w http.ResponseWriter) bool {
	if s.SwarmEnabled() {
		return true
	}
	writeJSON(w, http.StatusNotFound, map[string]any{
		"error": "项目未启用痕迹协作（B 模式）",
		"code":  "swarm_disabled",
	})
	return false
}

// swarmRegisterRequest is the autonomous registration body. A registration must
// carry a source, an acceptance criterion and the applicable constraints. The
// claimant is the authenticated participant, never a body field: Claim merges
// the claim into the same transaction, and an unclaimed registration records no
// claimant until one is made.
type swarmRegisterRequest struct {
	Title       string `json:"title"`
	Description string `json:"description"`
	Doc         string `json:"doc"`
	Eval        string `json:"eval"`
	Constraints string `json:"constraints"`

	Sources            []model.IntentSource `json:"sources"`
	FromFactIDs        []string             `json:"from_fact_ids"`
	ContextFactIDs     []string             `json:"context_fact_ids"`
	PinnedFactIDs      []string             `json:"pinned_fact_ids"`
	InterestEntityRefs []string             `json:"interest_entity_refs"`
	SubscribeIntentIDs []string             `json:"subscribe_intent_ids"`
	// Claim merges registration and claim in one ledger transaction. It is
	// false when omitted: registering a step is not the same decision as saying
	// "I will do it next".
	Claim bool `json:"claim"`
}

func (s *Server) swarmListIntents(w http.ResponseWriter, r *http.Request) {
	if !s.swarmEnabled(w) {
		return
	}
	query := r.URL.Query()
	status := strings.TrimSpace(query.Get("status"))
	limit := 100
	if raw := strings.TrimSpace(query.Get("limit")); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n <= 0 {
			writeErr(w, http.StatusBadRequest, "limit 必须是正整数")
			return
		}
		limit = n
	}
	ledger, err := swarm.BuildLedger(s.Store, s.ReviewsDisabled(), status, query.Get("cursor"), limit)
	if err != nil {
		if strings.HasPrefix(err.Error(), "invalid_cursor") || strings.HasPrefix(err.Error(), "cursor_expired") {
			retrievalError(w, err)
			return
		}
		writeErr(w, http.StatusInternalServerError, "读取痕迹账本失败："+err.Error())
		return
	}
	writeJSON(w, http.StatusOK, ledger)
}

func (s *Server) swarmGetIntent(w http.ResponseWriter, r *http.Request) {
	if !s.swarmEnabled(w) {
		return
	}
	id := r.PathValue("id")
	identity, participant := identityOf(r)
	includeProjectDocumentText := !participant || identity.ParticipantID == collab.CommanderID
	detail, ok, err := swarm.BuildDetail(s.Store, id, s.ReviewsDisabled(), includeProjectDocumentText)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "读取意图详情失败："+err.Error())
		return
	}
	if !ok {
		writeErr(w, http.StatusNotFound, "意图不存在")
		return
	}
	writeJSON(w, http.StatusOK, detail)
}

func (s *Server) swarmRegisterIntent(w http.ResponseWriter, r *http.Request) {
	if !s.swarmEnabled(w) {
		return
	}
	ident, ok := identityOf(r)
	if !ok {
		writeErr(w, http.StatusUnauthorized, "登记意图需要本轮协作身份")
		return
	}
	if s.swarmAssessorRefuses(w, ident) {
		return
	}
	var req swarmRegisterRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "请求体不是 JSON")
		return
	}
	req.Title = strings.TrimSpace(req.Title)
	req.Description = strings.TrimSpace(req.Description)
	req.Doc = strings.TrimSpace(req.Doc)
	req.Eval = strings.TrimSpace(req.Eval)
	req.Constraints = strings.TrimSpace(req.Constraints)
	if req.Title == "" {
		writeErr(w, http.StatusBadRequest, "登记意图必须写标题")
		return
	}
	if req.Eval == "" {
		writeErr(w, http.StatusBadRequest, "登记意图必须写验收标准（eval）：没有验收标准就无法判断这一步是否完成")
		return
	}
	if req.Constraints == "" {
		writeErr(w, http.StatusBadRequest, "登记意图必须写适用约束（constraints）：写清这一步沿用哪些项目约束")
		return
	}
	sources, err := s.normalizeSwarmSources(req.Sources)
	if err != nil {
		writeSwarmInvalid(w, err)
		return
	}
	if len(sources) == 0 {
		writeSwarmInvalid(w, errors.New("登记意图必须带来源：已有事实/线索、证据，或项目文档依据"))
		return
	}
	fromFacts, err := s.normalizeSwarmFactRefs(req.FromFactIDs, "from_fact_ids")
	if err != nil {
		writeSwarmInvalid(w, err)
		return
	}
	for _, id := range fromFacts {
		f, ok := s.Store.FactByID(id)
		if !ok {
			writeSwarmInvalid(w, &swarmInvalidError{Code: "fact_ref_missing", Message: "from_fact_ids 引用的事实不存在：" + id})
			return
		}
		if issue := s.premiseIssue(f, s.ReviewsDisabled()); issue != "" {
			writeSwarmInvalid(w, &swarmInvalidError{Code: "premise_unverified", Message: "from_fact_ids 的 " + id + " 不能作为必要前提：" + issue})
			return
		}
	}
	contextFacts, err := s.normalizeSwarmFactRefs(req.ContextFactIDs, "context_fact_ids")
	if err != nil {
		writeSwarmInvalid(w, err)
		return
	}
	pinnedFacts, err := s.normalizeSwarmFactRefs(req.PinnedFactIDs, "pinned_fact_ids")
	if err != nil {
		writeSwarmInvalid(w, err)
		return
	}
	subscribe, err := s.normalizeSwarmIntentRefs(req.SubscribeIntentIDs)
	if err != nil {
		writeSwarmInvalid(w, err)
		return
	}
	// Source facts are also reading context: the registrant named them as the
	// basis, so the next session must be able to open them without the detail
	// page. They do not become necessary premises.
	for _, source := range sources {
		if source.Kind == model.IntentSourceFact {
			contextFacts = appendUniqueString(contextFacts, source.ID)
		}
	}
	entities := normalizeStrings(req.InterestEntityRefs)
	node := ""
	if current, ok := s.Store.GetIntent(ident.IntentID); ok {
		node = current.Node
	}
	created, err := s.Store.CreateIntent(model.Intent{
		Title:               req.Title,
		Description:         req.Description,
		Doc:                 req.Doc,
		Eval:                req.Eval,
		Constraints:         req.Constraints,
		Sources:             sources,
		FromFactIDs:         fromFacts,
		ContextFactIDs:      contextFacts,
		PinnedFactIDs:       pinnedFacts,
		InterestEntityRefs:  entities,
		SubscribedIntentIDs: subscribe,
		Node:                node,
		CreatedBy:           ident.ParticipantID,
		ClaimedBy:           claimedBy(req.Claim, ident.ParticipantID),
	})
	if err != nil {
		if errors.Is(err, store.ErrFactRefMissing) {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error(), "code": "fact_ref_missing"})
			return
		}
		writeErr(w, http.StatusInternalServerError, "登记意图失败："+err.Error())
		return
	}
	// Registration is a ledger change related directions should hear about.
	s.routeAndDeliver()
	// A claim is the trace that authorises the next run in B; let the
	// scheduler materialise it without waiting for the operator.
	go s.pump()
	writeJSON(w, http.StatusCreated, map[string]any{
		"intent": created,
		"detail": "/api/swarm/intents/" + created.ID,
		"note":   "登记是痕迹，不是执行许可；认领会由项目调度落实成 run（需项目在运行），操作员的派发入口也仍然可用。",
	})
}

// Claim reserves a direction for this participant. The claim itself does not
// start a run and does not clear an operator/commander hold: the store refuses a
// row that is not claimable. B's scheduler materialises the claim into a run on
// its next pass (once the claimant's current direction has ended), and the
// operator's explicit dispatch entry keeps working.
func (s *Server) swarmClaimIntent(w http.ResponseWriter, r *http.Request) {
	if !s.swarmEnabled(w) {
		return
	}
	ident, ok := identityOf(r)
	if !ok {
		writeErr(w, http.StatusUnauthorized, "认领意图需要本轮协作身份")
		return
	}
	if s.swarmAssessorRefuses(w, ident) {
		return
	}
	id := r.PathValue("id")
	current, exists := s.Store.GetIntent(id)
	if !exists {
		writeErr(w, http.StatusNotFound, "意图不存在")
		return
	}
	if !store.ClaimableWork(current) {
		writeJSON(w, http.StatusConflict, map[string]any{
			"error":  "意图当前不可认领（状态 " + current.Status + "；认领者 " + current.ClaimedBy + "）",
			"code":   "claim_unavailable",
			"intent": current,
		})
		return
	}
	claimed, ok, err := s.Store.ClaimIntentForWork(id, ident.ParticipantID)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "认领失败："+err.Error())
		return
	}
	if !ok {
		latest, _ := s.Store.GetIntent(id)
		writeJSON(w, http.StatusConflict, map[string]any{
			"error":  "意图已被其他参与者认领或状态已改变",
			"code":   "claim_unavailable",
			"intent": latest,
		})
		return
	}
	s.routeAndDeliver()
	// A claim is the trace that authorises the next run in B; let the
	// scheduler materialise it without waiting for the operator.
	go s.pump()
	writeJSON(w, http.StatusOK, map[string]any{"intent": claimed})
}

// Release gives the claim back to the pending queue. Only the recorded claimant
// may release it; sources and produced facts stay untouched.
func (s *Server) swarmReleaseIntent(w http.ResponseWriter, r *http.Request) {
	if !s.swarmEnabled(w) {
		return
	}
	ident, ok := identityOf(r)
	if !ok {
		writeErr(w, http.StatusUnauthorized, "释放认领需要本轮协作身份")
		return
	}
	if s.swarmAssessorRefuses(w, ident) {
		return
	}
	id := r.PathValue("id")
	if _, exists := s.Store.GetIntent(id); !exists {
		writeErr(w, http.StatusNotFound, "意图不存在")
		return
	}
	released, ok, err := s.Store.ReleaseIntentClaim(id, ident.ParticipantID)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "释放认领失败："+err.Error())
		return
	}
	if !ok {
		latest, _ := s.Store.GetIntent(id)
		writeJSON(w, http.StatusConflict, map[string]any{
			"error":  "只能释放自己持有的认领；当前认领者是 " + latest.ClaimedBy,
			"code":   "claim_not_held",
			"intent": latest,
		})
		return
	}
	s.routeAndDeliver()
	// A release returns the direction to the queue; let the scheduler re-read
	// the ledger instead of waiting for the next watchdog sweep.
	go s.pump()
	writeJSON(w, http.StatusOK, map[string]any{"intent": released})
}

// swarmSubscribeRequest adds explicit edges to the caller's own direction.
type swarmSubscribeRequest struct {
	IntentIDs  []string `json:"intent_ids"`
	FactIDs    []string `json:"fact_ids"`
	EntityRefs []string `json:"entity_refs"`
}

// Subscribe records explicit subscriptions on the caller's own direction. It is
// how a direction says "tell me when this other step or record changes" without
// turning the target into a necessary premise.
func (s *Server) swarmSubscribeIntent(w http.ResponseWriter, r *http.Request) {
	if !s.swarmEnabled(w) {
		return
	}
	ident, ok := identityOf(r)
	if !ok {
		writeErr(w, http.StatusUnauthorized, "订阅需要本轮协作身份")
		return
	}
	id := r.PathValue("id")
	if id != ident.IntentID {
		writeErr(w, http.StatusForbidden, "只能订阅自己当前意图的收件关系")
		return
	}
	var req swarmSubscribeRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "请求体不是 JSON")
		return
	}
	intentIDs, err := s.normalizeSwarmIntentRefs(req.IntentIDs)
	if err != nil {
		writeSwarmInvalid(w, err)
		return
	}
	for _, target := range intentIDs {
		if target == id {
			writeErr(w, http.StatusBadRequest, "不能订阅自己")
			return
		}
	}
	factIDs, err := s.normalizeSwarmFactRefs(req.FactIDs, "fact_ids")
	if err != nil {
		writeSwarmInvalid(w, err)
		return
	}
	entities := normalizeStrings(req.EntityRefs)
	if len(intentIDs) == 0 && len(factIDs) == 0 && len(entities) == 0 {
		writeErr(w, http.StatusBadRequest, "至少给一个订阅对象：intent_ids / fact_ids / entity_refs")
		return
	}
	updated, ok, err := s.Store.SubscribeIntent(id, intentIDs, factIDs, entities)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "写入订阅失败："+err.Error())
		return
	}
	if !ok {
		writeErr(w, http.StatusConflict, "当前意图已结束，不能再增加订阅")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"intent": updated})
}

// ---- validation helpers ----

type swarmInvalidError struct {
	Code    string
	Message string
}

func (e *swarmInvalidError) Error() string { return e.Message }

func writeSwarmInvalid(w http.ResponseWriter, err error) {
	var invalid *swarmInvalidError
	if errors.As(err, &invalid) {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": invalid.Message, "code": invalid.Code})
		return
	}
	writeErr(w, http.StatusBadRequest, err.Error())
}

func claimedBy(claim bool, participant string) string {
	if claim {
		return participant
	}
	return ""
}

// normalizeSwarmSources validates and dedupes the explicit basis. A source is a
// reference to a record that exists now: a made-up id would turn provenance
// into decoration, so unknown facts/evidence/documents are refused here.
func (s *Server) normalizeSwarmSources(input []model.IntentSource) ([]model.IntentSource, error) {
	seen := map[string]bool{}
	out := make([]model.IntentSource, 0, len(input))
	for _, raw := range input {
		source := model.IntentSource{
			Kind:     strings.ToLower(strings.TrimSpace(raw.Kind)),
			ID:       strings.TrimSpace(raw.ID),
			Document: strings.ToLower(strings.TrimSpace(raw.Document)),
			Note:     strings.TrimSpace(raw.Note),
		}
		var key string
		switch source.Kind {
		case model.IntentSourceFact:
			if source.ID == "" {
				return nil, &swarmInvalidError{Code: "source_invalid", Message: "fact 来源缺少 id"}
			}
			if _, ok := s.Store.FactByID(source.ID); !ok {
				return nil, &swarmInvalidError{Code: "source_missing", Message: "来源事实不存在：" + source.ID}
			}
			key = source.Kind + "\x00" + source.ID
		case model.IntentSourceEvidence:
			if source.ID == "" {
				return nil, &swarmInvalidError{Code: "source_invalid", Message: "evidence 来源缺少 id"}
			}
			if _, ok := s.Store.EvidenceByID(source.ID); !ok {
				return nil, &swarmInvalidError{Code: "source_missing", Message: "来源证据不存在：" + source.ID}
			}
			key = source.Kind + "\x00" + source.ID
		case model.IntentSourceDocument:
			switch source.Document {
			case store.DocumentScope, store.DocumentGoal, store.DocumentConstraints:
			default:
				return nil, &swarmInvalidError{Code: "source_invalid", Message: "document 来源必须是 scope / goal / constraints"}
			}
			if _, ok := s.Store.Document(source.Document); !ok {
				return nil, &swarmInvalidError{Code: "source_missing", Message: "项目文档不存在：" + source.Document}
			}
			key = source.Kind + "\x00" + source.Document
		default:
			return nil, &swarmInvalidError{Code: "source_invalid", Message: "来源 kind 只能是 fact / evidence / document"}
		}
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, source)
	}
	return out, nil
}

func (s *Server) normalizeSwarmFactRefs(input []string, field string) ([]string, error) {
	out := make([]string, 0, len(input))
	for _, raw := range input {
		id := strings.TrimSpace(raw)
		if id == "" {
			continue
		}
		if _, ok := s.Store.FactByID(id); !ok {
			return nil, &swarmInvalidError{Code: "fact_ref_missing", Message: field + " 引用的事实不存在：" + id}
		}
		out = appendUniqueString(out, id)
	}
	return out, nil
}

func (s *Server) normalizeSwarmIntentRefs(input []string) ([]string, error) {
	out := make([]string, 0, len(input))
	for _, raw := range input {
		id := strings.TrimSpace(raw)
		if id == "" {
			continue
		}
		if _, ok := s.Store.GetIntent(id); !ok {
			return nil, &swarmInvalidError{Code: "intent_ref_missing", Message: "订阅意图不存在：" + id}
		}
		out = appendUniqueString(out, id)
	}
	return out, nil
}

func normalizeStrings(input []string) []string {
	out := make([]string, 0, len(input))
	for _, raw := range input {
		out = appendUniqueString(out, strings.TrimSpace(raw))
	}
	return out
}

func appendUniqueString(list []string, value string) []string {
	if value == "" {
		return list
	}
	for _, existing := range list {
		if existing == value {
			return list
		}
	}
	return append(list, value)
}

// registerSwarmReadRoutes is mounted on both faces: an agent or the commander
// may read the shared ledger, while writes stay on the participant face.
func (s *Server) registerSwarmReadRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/swarm/intents", s.swarmListIntents)
	mux.HandleFunc("GET /api/swarm/intents/{id}", s.swarmGetIntent)
}

// registerSwarmRoutes is the participant face: registration, claim, release,
// subscribe plus the shared reads. The shared mailbox is part of this face, not
// only the console: an executor that joins late must be able to look back at
// records no one was notified about, and at the work still waiting for a claim
// or a dispatch, from its own session.
func (s *Server) registerSwarmRoutes(mux *http.ServeMux) {
	s.registerSwarmReadRoutes(mux)
	mux.HandleFunc("GET /api/swarm/feed", s.swarmFeed)
	mux.HandleFunc("GET /api/swarm/queue", s.swarmQueue)
	mux.HandleFunc("POST /api/swarm/intents", s.swarmRegisterIntent)
	mux.HandleFunc("POST /api/swarm/intents/{id}/claim", s.swarmClaimIntent)
	mux.HandleFunc("POST /api/swarm/intents/{id}/release", s.swarmReleaseIntent)
	mux.HandleFunc("POST /api/swarm/intents/{id}/subscribe", s.swarmSubscribeIntent)
	// The closer's one write. It is a dedicated path instead of opening
	// /api/goals/{id}/complete to every executor: a producer must not be able to
	// stamp its own endpoint.
	mux.HandleFunc("POST /api/swarm/assess/complete", s.swarmAssessComplete)
}

// swarmAssessorRefuses turns away the closer on the directions it must not
// change. It answers true when the response has already been written.
func (s *Server) swarmAssessorRefuses(w http.ResponseWriter, ident collab.Identity) bool {
	in, ok := s.Store.GetIntent(ident.IntentID)
	if !ok || !in.SwarmAssess {
		return false
	}
	writeJSON(w, http.StatusForbidden, map[string]any{
		"error": "收官判定轮不登记、不认领、不释放：本轮只判定目标是否达成",
		"code":  "assessor_read_only",
	})
	return true
}

// swarmAssessComplete stamps one goal with cited facts. Only the closer may call
// it: the handler re-reads the caller's direction instead of trusting a body
// field, and the ledger still enforces the completion rules (cited facts, a
// written reason, the project's premise policy).
func (s *Server) swarmAssessComplete(w http.ResponseWriter, r *http.Request) {
	if !s.swarmEnabled(w) {
		return
	}
	ident, ok := identityOf(r)
	if !ok {
		writeErr(w, http.StatusUnauthorized, "缺少本轮协作身份")
		return
	}
	in, ok := s.Store.GetIntent(ident.IntentID)
	if !ok || !in.SwarmAssess {
		writeJSON(w, http.StatusForbidden, map[string]any{
			"error": "只有收官判定轮可以盖章；执行者请把事实落账，由收官轮判定",
			"code":  "assessor_only",
		})
		return
	}
	var req struct {
		GoalID string   `json:"goal_id"`
		From   []string `json:"from"`
		Note   string   `json:"note"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "请求体不是 JSON")
		return
	}
	g, err := ledger.CompleteGoalByRunGate(s.Store, req.GoalID, req.From, req.Note, ident.RunID,
		store.GoalGate{ReviewsOff: s.ReviewsDisabled()}, s.premisePolicy())
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	s.recordAction("complete", g.ID, g.Note)
	// The stamp is what makes WorkFinished true; a pass lets the settlement
	// pause the project without waiting for the next watchdog tick.
	go s.pump()
	writeJSON(w, http.StatusOK, map[string]any{"goal": g})
}
