package api

// Participant API: the surface a running executor uses to talk to its peers and
// to read the live project graph.
//
// It is mounted under /agent/<project>/api/ and authenticated by a collab token,
// not by the console token: the console token is an instance credential that
// every local process could inherit and that says nothing about which run is
// calling. The hub resolves the token to an Identity and puts it in the request
// context; every handler below derives sender/project from that identity and
// never from the body.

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

// WithIdentity attaches the resolved caller to an agent request. The hub is the
// only writer; handlers must treat a missing identity as unauthenticated.
func WithIdentity(ctx context.Context, id collab.Identity) context.Context {
	return context.WithValue(ctx, identityCtxKey{}, id)
}

func identityOf(r *http.Request) (collab.Identity, bool) {
	id, ok := r.Context().Value(identityCtxKey{}).(collab.Identity)
	return id, ok
}

type agentSurfaceCtxKey struct{}

// WithAgentSurface marks a request that authenticated with the harness session
// credential (cmd/saker's roleAgent) instead of the operator's console token. The
// credential can carry a per-session identity, but the gate mounts it only on
// the routes whose handler needs the run; this marker is what tells every other
// handler that the caller is still a session. Handlers must not infer the role
// from anything the model can send.
func WithAgentSurface(ctx context.Context) context.Context {
	return context.WithValue(ctx, agentSurfaceCtxKey{}, true)
}

// IsAgentSurface reports whether the auth gate marked ctx as a harness session
// request. It is the read half of WithAgentSurface for tests and for callers
// that need the role without a *http.Request (harnessSession adds the
// participant identity check).
func IsAgentSurface(ctx context.Context) bool {
	marked, _ := ctx.Value(agentSurfaceCtxKey{}).(bool)
	return marked
}

type reviewerSurfaceCtxKey struct{}

// WithReviewerSurface marks a request authenticated by a review run's read-only
// credential (cmd/saker's roleVerifier). A reviewer is deliberately not a harness
// session: it carries no identity and no intent, so it cannot speak for a
// direction. The marker exists for the opposite reason — the handlers that keep
// support runs (report/verifier) absent from a session's view must answer the
// same 404 here, or a reviewer could read the previous review's journal and turn
// an independent recomputation into agreement.
func WithReviewerSurface(ctx context.Context) context.Context {
	return context.WithValue(ctx, reviewerSurfaceCtxKey{}, true)
}

// IsReviewerSurface reports whether the auth gate marked ctx as a review
// credential's read. Handlers use it next to harnessSession; the support-run
// narrowing is the part that applies, the intent narrowing is not (a reviewer
// has no intent).
func IsReviewerSurface(ctx context.Context) bool {
	marked, _ := ctx.Value(reviewerSurfaceCtxKey{}).(bool)
	return marked
}

// harnessSession reports whether the caller is a harness session (commander or
// executor) rather than the operator. The participant mux authenticates an
// executor with a per-run collab identity; the commander uses its own session
// credential on the project mux, where the gate mounts that identity only on the
// note, goal-definition and operator-inbox writes. Every other commander route
// is deliberately unscoped, so the gate marks the surface here as well.
// Report/verification ("support") runs and their output are operator-side
// post-processing and must stay absent from either session's API view
// (docs/01-architecture.md §8).
func harnessSession(r *http.Request) bool {
	if _, ok := identityOf(r); ok {
		return true
	}
	return IsAgentSurface(r.Context())
}

// identityFile is the case-relative credential a run uses to call the
// participant API. It exists only for the lifetime of the turn (the dispatcher
// revokes the token and removes the file when the run settles) and grants
// nothing beyond this project's collaboration/fact surface.
const identityFile = ".saker/identity.json"

// authFile is the same credential as one ready-to-use Authorization header line.
// A session shells out once per command, so a line it can `cat` is less work and
// less error-prone than parsing the JSON with sed. The host's shell init exports
// it as $SAKER_AUTH at shell start, so a model normally never touches the file; it
// is the fallback for a shell that did not source the init.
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

// writeSecretFile replaces path atomically with 0600 content.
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

// runIntentFromParticipant is the participant face's dispatch. It narrows the
// shared handler to pending directions: a parked or finished row carries a stop
// decision (commander park, operator stop, settlement), and reviving one is a
// commander/operator action (reopen/retry), not a peer's. Inside that bound it
// calls the same handler as the project face, so the paused/closing/deleting
// gates, project capacity and the CAS claim are identical.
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
	s.runIntent(w, r)
}

// AgentHandler is the mux the hub mounts for participant calls.
func (s *Server) AgentHandler() http.Handler { return s.agentMux }

// Defaults and ceiling for the agent's read-only event tail. The default is the
// same 40 lines the operator's peek shows; the ceiling stops one curl from
// pulling a whole run log into a model's context.
const (
	defaultEventTailLines = 40
	maxEventTailLines     = 200
)

// registerAgent is the route table of the participant face
// (/agent/<p>/api/...): what actually exists there. It does not decide what an
// agent identity may see on the project face (/p/<id>/api/...) — that is
// agentRouteHidden in cmd/saker/auth.go — and it does not mount or authenticate
// the face, which is hub.serveAgent in cmd/saker/hub.go.
//
// Maintenance: when adding or removing a route here, check that allowlist too,
// and the reverse. The project board is only on the project surface.
func (s *Server) registerAgent(mux *http.ServeMux) {
	mux.HandleFunc("PUT /api/intents/{id}/context", s.updateTaskContext)
	// An executor registers its next step the same way the commander does: a
	// pending intent through the same handler, with the participant identity the
	// hub resolved as its author. The row is plan and trace, not a dispatch, so
	// registering never starts a run.
	//
	// The pending row is dispatchable from this face too: the run that found the
	// next step (or a peer that sees it) may start it instead of waiting for a
	// commander round. It is the same handler as the project face, so the
	// paused/closing/deleting gates, project capacity and the CAS claim are
	// identical; a second caller gets the same 409, and the concurrency cap
	// stays real. Rewriting, merging and parking stay on the project face.
	mux.HandleFunc("POST /api/intents", s.createIntent)
	mux.HandleFunc("POST /api/intents/{id}/run", s.runIntentFromParticipant)
	mux.HandleFunc("POST /api/declarations", s.declareStructured)
	mux.HandleFunc("GET /api/traffic/flows", s.listHTTPFlows)
	mux.HandleFunc("GET /api/traffic/flow", s.httpFlow)
	mux.HandleFunc("GET /api/kb", s.worldKB)
	mux.HandleFunc("POST /api/kb/candidates", s.nominateWorldKB)
	s.registerActions(mux)
	s.registerResourceRoutes(mux)
	s.registerFocusRoutes(mux)
	// Read-only isolation boundary: executors must see that process/network
	// sandboxing is unsupported, the same answer the operator gets (P0-6).
	s.registerPlatformBoundary(mux)
	mux.HandleFunc("GET /api/artifacts", s.listArtifacts)
	mux.HandleFunc("GET /api/artifacts/data", s.artifactData)
	mux.HandleFunc("GET /api/access", s.listAccess)
	mux.HandleFunc("GET /api/access/{id}/material", s.accessMaterial)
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
	// Model discovery: the same sanitized view the console has, so a run can
	// choose a profile it can actually start instead of guessing an id.
	// Read-only tail of any run in this project: the participant-side "peek".
	mux.HandleFunc("GET /api/runs/{id}/events/tail", s.agentRunEventsTail)
	// The handoff source-run pointer: a participant reads its own direction's
	// frozen input maps without scanning the whole run list. Visibility is the
	// same authorizeRunRead rule as the journal reads.
	mux.HandleFunc("GET /api/runs/{id}", s.getRun)
	// Ownership gates controls for recorded workers.
	mux.HandleFunc("GET /api/workers", s.agentWorkers)
	mux.HandleFunc("POST /api/messages", s.agentSendMessage)
	mux.HandleFunc("GET /api/intents/{id}", s.agentIntent)
	mux.HandleFunc("GET /api/intents/{id}/readiness", s.getIntentReadiness)
	mux.HandleFunc("GET /api/facts", s.agentFacts)
	mux.HandleFunc("GET /api/changes", s.changes)
	mux.HandleFunc("GET /api/context", s.workingContext)
	mux.HandleFunc("GET /api/experience", s.experienceCandidates)
	mux.HandleFunc("GET /api/playbooks/{id}/history", s.playbookHistory)
	// Curation of the project's knowledge table: a tactic is shared between
	// intents, so these act on every entry, not only the ones this run
	// declared. Confirmation is decided by content version plus evidence, not
	// by the caller's role; that rule lives in the store. Deletion and
	// nominating an entry as world knowledge stay on the project face.
	mux.HandleFunc("PATCH /api/playbooks/{id}", s.editPlaybook)
	mux.HandleFunc("POST /api/playbooks/{id}/archive", s.archivePlaybook)
	mux.HandleFunc("POST /api/playbooks/{id}/retire", s.retirePlaybook)
	// Neither a fact's version history nor index building is a direction's
	// call: factHistory and indexFacts refuse a participant identity, so the
	// routes are not registered here.
	mux.HandleFunc("GET /api/retrieval/status", s.retrievalStatus)
	mux.HandleFunc("POST /api/context/ack", s.acknowledgeContext)
	mux.HandleFunc("GET /api/graph", s.graphQuery)
	mux.HandleFunc("GET /api/runs/{id}/output", s.runOutput)
	mux.HandleFunc("GET /api/facts/{id}", s.getFact)
	// A direction may retract its own assertion; the commander is refused, and
	// the operator may retract any fact. The handler enforces the authorship.
	mux.HandleFunc("POST /api/facts/{id}/withdraw", s.withdrawFact)
	// Participants can inspect recorded children and wait for their own external actions.
	mux.HandleFunc("POST /api/intents/{id}/wait", s.waitIntent)
	mux.HandleFunc("POST /api/intents/{id}/handoff", s.handoffIntent)
	mux.HandleFunc("GET /api/intents/{id}/usage", s.intentUsage)
}

// participantView is one addressable participant. contactable means "a message
// sent now will either reach a live run or be queued for its next run"; a
// finished direction is listed with contactable=false and must be reopened
// explicitly.
type participantView struct {
	// Address is what a message is sent to: the participant id (ID again,
	// named by its use), valid in every state a message can be sent in. It is
	// never delivered into a running turn; the participant reads it on its
	// next run. It is spelled out because the roster's other id, run_id, read
	// as an address: on 2026-12-11 peers in p-v4f5ph sent twenty messages to
	// run ids and nobody received them.
	ID         string `json:"id"`
	Address    string `json:"address"`
	Kind       string `json:"kind"` // intent|commander
	IntentID   string `json:"intent_id,omitempty"`
	Title      string `json:"title"`
	Status     string `json:"status,omitempty"`
	Generation int    `json:"generation,omitempty"`
	// RunID locates the participant's run for reading its events; it is not an
	// address.
	RunID   string `json:"run_id,omitempty"`
	Profile string `json:"profile,omitempty"`
	// Session is the live address, present only while the participant's turn is
	// running: a message sent there enters that turn. The harness cannot route
	// to a session that is not running, so a participant without a running
	// turn offers Address alone.
	Session       string `json:"session,omitempty"`
	ResolvedModel string `json:"model,omitempty"`
	// Tier is the routing tier frozen on this direction's current run
	// ("strong" / "worker"), empty when there is no run or the run predates the
	// field. It is how a peer learns whether it is talking to a strong or a
	// worker direction without knowing any role name; the profile catalogue is
	// still the place to look up what a tier means (omitempty on old rows).
	Tier           string `json:"tier,omitempty"`
	HandoffVersion int    `json:"handoff_version,omitempty"`
	Contactable    bool   `json:"contactable"`
	Note           string `json:"note,omitempty"`
	// Authorized answers "may I send this participant a message right now"
	// under the project's peer policy. It is only filled on the participant's
	// own roster (the agent view); the console roster leaves it nil, because the
	// operator is not subject to peer rules.
	Authorized *bool `json:"authorized,omitempty"`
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
			// The commander is the operator's channel and is exempt from peer
			// policy; a participant cannot message itself (the send path
			// refuses it before authorization is consulted).
		default:
			allowed = s.peerAllowed(id.ParticipantID, views[i].ID)
		}
		views[i].Authorized = &allowed
		if !allowed {
			// A row the caller may not message does not come with the address
			// that skips the queue: the native send path is not checked against
			// the peer policy, so the roster does not point it there.
			views[i].Session = ""
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"self": id.ParticipantID, "participants": views,
	})
}

// listParticipants is the console's roster. It has no "self": the operator is
// not a participant, and the commander is listed as a non-messageable row.
func (s *Server) listParticipants(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"participants": s.participantViews()})
}

func (s *Server) participantViews() []participantView {
	commander := participantView{
		ID: collab.CommanderID, Kind: "commander", Title: "指挥官", Address: collab.CommanderID,
		Contactable: true, Note: "可以直接发消息：正在跑的一轮经 IOA 送入，否则排队并在下一轮提示词里注入",
	}
	if _, live := s.liveCommanderRun(); live {
		if sess, ok := aopexec.ReadSession(s.CommanderDir()); ok {
			commander.Session = strings.TrimSpace(sess.Session)
		}
	}
	out := []participantView{commander}
	latest := s.latestRuns()
	for _, in := range s.Store.ListIntents() {
		out = append(out, s.participantOf(in, latest[in.ID]))
	}
	return out
}

// runTailView is the run card shown next to an event tail. It carries only the
// identity/status fields a peer needs to make sense of the events; the full run
// row (usage, exit reason, log path) stays on the console.
type runTailView struct {
	ID              string `json:"id"`
	IntentID        string `json:"intent_id"`
	Purpose         string `json:"purpose,omitempty"`
	Status          string `json:"status"`
	Model           string `json:"model,omitempty"`
	Profile         string `json:"profile,omitempty"`
	ResolvedProfile string `json:"resolved_profile,omitempty"`
}

// agentRunEventsTail is the participant-side peek: the last N events of any run
// in this project, read-only. It is the primitive behind "look at what a peer or
// a child is doing", and it is deliberately not "only my own run": a run looking
// at its own tail is what gives it a chance to check its next step, but the
// useful case is the peer.
//
// Scope: the Store is this project's ledger, so a run from another project is
// simply not found (404). The id is one path segment (isPlainID) because it is
// also a file name; the journal path is built from it in readRunEventTail.
//
// Report/verification runs are operator-side support work. A verifier run keeps
// the reviewed fact's intent id and is listed in coverage/readiness, so a
// session can learn its id without guessing: it must not be able to read that
// run's events. Same 404 as a missing run, so the surface gives nothing away.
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

// agentIntent lets a run read its own intent, including handoff_version for the
// optimistic-concurrency check.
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
	v := participantView{
		ID: collab.ParticipantID(in.ID), Kind: "intent", IntentID: in.ID,
		Address: collab.ParticipantID(in.ID), Session: s.liveSession(in),
		Title: in.Title, Status: in.Status, Generation: in.Attempts,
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
	case model.StatusPending, model.StatusRunning:
		// A pending direction whose last run failed still has a worker to
		// message: it is queued work, not a closed row.
		v.Contactable = true
	case model.StatusDone, model.StatusParked:
		v.Contactable = false
		v.Note = "意图已结束；重开归指挥官或操作员，消息不会静默复活它——要它收到，先 handoff 给指挥官"
	}
	return v
}

// liveSession is the address that reaches a participant's running turn, or ""
// when it has none. It is the decision the hub makes when it resolves a send
// (cmd/saker/hub_post_message.go, liveIntent): the intent runs on its current
// run and the case holds a session marker. A session that is not running is
// not offered: the harness cannot route to it, and a message sent there sits
// in IOA the way one sent to a run id does.
func (s *Server) liveSession(in model.Intent) string {
	if in.Status != model.StatusRunning || in.RunID == "" {
		return ""
	}
	run, ok := s.Store.GetRun(in.RunID)
	if !ok || run.Status != model.RunRunning {
		return ""
	}
	sess, ok := aopexec.ReadSession(filepath.Join(s.CaseRoot, in.ID))
	if !ok {
		return ""
	}
	return strings.TrimSpace(sess.Session)
}

// latestRuns maps intent id to its newest run. The intent only stores the
// current run; the map is for the model/revision display when that pointer is
// stale or empty.
//
// Report/verification runs are skipped: a verifier run inherits the reviewed
// fact's intent id, and otherwise it would be reported as the direction's
// current holder (its run id, model and profile are operator-side support
// work). The intent's own run is the newest run that actually is the direction.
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
	// References are checked before the target branch: they name ledger rows
	// that either exist or do not, whether the recipient is an intent or the
	// commander.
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
		// A reply is a correlation claim, not a free-form annotation: it must
		// join the two parties of this send, in either direction. A result may
		// legitimately quote the acceptance the same participant just sent (the
		// thread reads request -> acceptance -> result), so requiring the other
		// party's message only would break the closed loop. Letting it name an
		// arbitrary third-party message would make the request/acceptance/result
		// view attributable to a conversation that never happened.
		betweenParties := (quoted.From == id.ParticipantID && quoted.To == req.To) ||
			(quoted.From == req.To && quoted.To == id.ParticipantID)
		if !betweenParties {
			writeErr(w, http.StatusBadRequest, "回复引用不成立：只能引用你们两人之间的一条消息")
			return
		}
		// The IOA edge needs the transport id; the application id the prompt
		// showed rides in content so a compacted reader can still name it.
		quotedID = quoted.ID
	}
	// The commander is a participant like an intent is (98 §6.2): a message
	// addressed to it is stored the same way and delivered by the same service,
	// so a round that is not live still gets it in its next prompt.
	//
	// The operator sits above the commander, not beside the executors: a run that
	// wants a human decision asks the commander, which decides whether it is
	// worth the operator's attention. Before this guard an executor could post
	// straight to the console page, which produced operator-visible chatter the
	// loop never saw and nobody was watching.
	if req.To == collab.OperatorID && id.ParticipantID != collab.CommanderID {
		writeErr(w, http.StatusForbidden, "执行者不直接联系操作员：请发给指挥官，由它决定是否上报操作员")
		return
	}
	if req.To == collab.OperatorID {
		if req.ToGeneration != 0 {
			writeErr(w, 400, "操作员不使用 generation")
			return
		}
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
		if req.ToGeneration != 0 {
			writeErr(w, http.StatusBadRequest, "指挥官不使用 generation：不要带 to_generation")
			return
		}
		msg, created, err := s.postPeerMessage(r.Context(), id, req, collab.CommanderID, quotedID, quotedAppID)
		if err != nil {
			s.writeOutboundError(w, err)
			return
		}
		// The sender's own event stream records the outgoing message too, so a
		// peek at that run can tell what it said, to whom, and when.
		s.appendCollabEvent(id.RunID, msg, "out", msg.Status)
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
	// Authorization comes before the target's state is reported: in allowlist
	// mode an unauthorised direction must not learn whether the target is live,
	// finished or on which generation. The commander branch above is exempt
	// (it is the operator's channel).
	if !s.peerAllowed(id.ParticipantID, req.To) {
		writeJSON(w, http.StatusForbidden, map[string]any{
			"error": "未授权：项目 peer 规则不允许从 " + id.ParticipantID + " 发给 " + req.To + "；让 operator 用 PUT /api/peers 授权",
			"code":  "peer_denied",
		})
		return
	}
	if req.ToGeneration != 0 && req.ToGeneration != target.Attempts {
		writeErr(w, http.StatusConflict,
			fmt.Sprintf("目标已换代（请求 %d，当前 %d）：旧 run 不能给新 holder 投递", req.ToGeneration, target.Attempts))
		return
	}
	// Refuse a finished direction instead of writing a message its holder will
	// never see; reopening is an explicit retry/reopen.
	switch target.Status {
	case model.StatusDone, model.StatusParked:
		writeErr(w, http.StatusConflict, "目标意图已结束（"+target.Status+"）：消息不能复活它。重开归指挥官或操作员——把请求 handoff 给指挥官，由它决定 continue 还是 retry")
		return
	}

	msg, created, err := s.postPeerMessage(r.Context(), id, req, req.To, quotedID, quotedAppID)
	if err != nil {
		s.writeOutboundError(w, err)
		return
	}
	s.appendCollabEvent(id.RunID, msg, "out", msg.Status)
	writeJSON(w, sentStatus(created), map[string]any{
		"message": msg, "created": created, "delivery": msg.Status,
	})
}

// postPeerMessage writes one participant-to-participant message into IOA. Only
// a supplied key makes the send idempotent: the key is folded into the
// application id so a retried request reuses the same event, while an ordinary
// message gets a fresh id. The replay/conflict answer comes from sendOutgoing's
// single projection check, which also reports whether this call created a
// record.
func (s *Server) postPeerMessage(ctx context.Context, id collab.Identity, req sendMessageReq, to, replyTo, quotedAppID string) (model.Message, bool, error) {
	eventKey := ""
	if key := strings.TrimSpace(req.IdempotencyKey); key != "" {
		eventKey = "peer\x00" + id.ProjectID + "\x00" + id.ParticipantID + "\x00" + to + "\x00" + key
	}
	return s.sendOutgoingWithStatus(ctx, outgoingMessage{
		To: to, From: id.ParticipantID, Kind: req.Kind, Text: req.Text,
		EventID: messageEventID(eventKey), InReplyTo: quotedAppID, ReplyTo: replyTo,
		FactRefs: req.FactRefs,
	})
}

// factView is the participant's summary shape: enough to decide whether to read
// the full fact. Doc and evidence bodies are the depth path, not the list. The
// row has no verification status; withdrawn is derived from the retraction
// fields and is the only state it carries.
type factView struct {
	EntityRef string `json:"entity_ref,omitempty"`
	// AppliesTo is the claim's tested scope (endpoint|prefix|host). A reader
	// of the participant fact list needs it for the same reason the task book
	// prints it: a route-level observation is not a host-wide premise.
	AppliesTo      *model.FactScope `json:"applies_to,omitempty"`
	SourceRunID    string           `json:"source_run_id,omitempty"`
	DeclarationRef string           `json:"declaration_ref,omitempty"`
	DeclarationID  string           `json:"declaration_id,omitempty"`
	ClaimVersion   uint64           `json:"claim_version"`
	ObservedAt     *time.Time       `json:"observed_at,omitempty"`
	EffectiveAt    *time.Time       `json:"effective_at,omitempty"`
	// Withheld is set on a session read whose assertion content is not shown
	// (changed, withdrawn or missing). A withheld row emits only its known
	// identity, withdrawal state and this marker, never zero business values.
	Withheld           *model.FactWithheld `json:"withheld,omitempty"`
	ContextRef         string              `json:"execution_context_ref,omitempty"`
	ID                 string              `json:"id"`
	IntentID           string              `json:"intent_id"`
	Kind               string              `json:"kind"`
	Title              string              `json:"title"`
	Summary            string              `json:"summary,omitempty"`
	DeclaredConfidence string              `json:"declared_confidence,omitempty"`
	// ClaimForm is the declared reach of the assertion (observation,
	// generalization, hypothesis); the row states what was declared and never
	// rewrites a legacy empty value into one of the named forms.
	ClaimForm string `json:"claim_form,omitempty"`
	Origin    string `json:"origin,omitempty"`
	Proof     string `json:"proof,omitempty"`
	// ConfidenceState/ProofState are the derived read-time provenance classes
	// (not_recorded | declared | legacy_unrecorded). They let a reader see
	// whether a non-empty value was explicitly declared or may be an old
	// compatibility default; they are never stored or written back.
	ConfidenceState string   `json:"confidence_state"`
	ProofState      string   `json:"proof_state"`
	Withdrawn       bool     `json:"withdrawn"`
	Severity        string   `json:"severity,omitempty"`
	SourceRef       string   `json:"source_ref,omitempty"`
	EvidenceIDs     []string `json:"evidence_ids,omitempty"`
	// Evidence is the registered evidence count. When the row retains a full
	// resolvable-file declaration path set without confirmed complete
	// preservation, DeclaredEvidence/DeclaredEvidencePaths expose that retained
	// set (the paths may already include registered entries — it is NOT a
	// pending-path list, and NOT the complete declared citation set: missing
	// files/URLs/artifacts are in Refs), EvidenceIncomplete marks it, and
	// EvidenceNote states that the specific unregistered items are not
	// recorded. Refs are citations without a registered original and never
	// count as evidence. The legacy stored pending_evidence list is never
	// emitted on read surfaces.
	Evidence              int      `json:"evidence"`
	DeclaredEvidence      int      `json:"declared_evidence,omitempty"`
	DeclaredEvidencePaths []string `json:"declared_evidence_paths,omitempty"`
	EvidenceIncomplete    bool     `json:"evidence_incomplete,omitempty"`
	EvidenceNote          string   `json:"evidence_note,omitempty"`
	Tags                  []string `json:"tags,omitempty"`
	// Refs are the citations that have no registered original (missing file,
	// URL, artifact). They are shown separately and never counted as evidence.
	Refs      []model.Ref `json:"refs,omitempty"`
	CreatedAt time.Time   `json:"created_at"`
}

// factJSON is one ledger row as the HTTP read views show it: the stored fact
// plus the withdrawal bit derived from its retraction fields. A fact has no
// verification status to serialize, so this derived bit is the whole state.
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

// MarshalJSON keeps the participant view's withheld shape distinct from a
// normal row with an empty summary: a withheld row carries identity, the
// withdrawn bit and `withheld` only; it does not emit claim_version:0,
// created_at:"0001-…" or empty title fields as if they were values.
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

// MarshalJSON keeps the derived withdrawal bit while preserving the Fact
// projection's withheld-shape rules. Without this method the embedded
// model.Fact.MarshalJSON would be promoted and the withdrawn bit would vanish.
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
		// The persisted field name is kept for old-JSON compatibility, but it
		// names the retained resolvable-file declaration path set, not
		// unregistered paths and not missing/URL/artifact citations (those stay
		// in refs). Read projections carry the derived fields instead.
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
		Withdrawn: f.Withdrawn(), Severity: f.Severity, SourceRef: f.SourceRef,
		EvidenceIDs: f.EvidenceIDs,
		Evidence:    readout.Evidence, DeclaredEvidence: readout.DeclaredEvidence,
		DeclaredEvidencePaths: readout.DeclaredEvidencePaths,
		EvidenceIncomplete:    readout.EvidenceIncomplete, EvidenceNote: readout.EvidenceNote,
		Tags: f.Tags, Refs: f.Refs, CreatedAt: f.CreatedAt,
	}
}
