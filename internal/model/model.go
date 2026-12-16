// Package model defines the ledger objects of Saker.
//
// Every object here is intentionally small and plain: no hashes, no CVSS, no
// version numbers, no leases. See docs/06-decisions.md for why.
package model

import (
	"fmt"
	"strings"
	"time"
)

// Severity values. A conclusion may carry an optional operator-facing grade.
// It is a label, like the display title, never part of the assertion: changing
// it neither rewrites the claim nor invalidates a review (store.claimHash does
// not include it). Empty means ungraded, and an unknown value is not guessed
// into a neighbouring tier on read.
const (
	SeverityCritical = "critical"
	SeverityHigh     = "high"
	SeverityMedium   = "medium"
	SeverityLow      = "low"
)

// NormalizeSeverity is the single write-time normaliser for a declared grade.
// The three input paths that can carry one (a fact declaration, an imported
// audit finding, and a re-declaration) all go through it, so no read path has
// to re-map a value. Anything outside the four grades becomes ungraded.
func NormalizeSeverity(raw string) string {
	switch v := strings.ToLower(strings.TrimSpace(raw)); v {
	case SeverityCritical, SeverityHigh, SeverityMedium, SeverityLow:
		return v
	}
	return ""
}

// SeverityRank orders the grades for display and sorting; 0 is ungraded and
// sorts last when the caller asks for severity order.
func SeverityRank(sev string) int {
	switch strings.ToLower(strings.TrimSpace(sev)) {
	case SeverityCritical:
		return 4
	case SeverityHigh:
		return 3
	case SeverityMedium:
		return 2
	case SeverityLow:
		return 1
	}
	return 0
}

// Intent status values. An intent is the unit of offensive work dispatched to
// an executor. Starting a run claims it atomically in the same ledger
// transaction that writes the run row (store.StartIntentRun), so pending goes
// straight to running and there is no separate claimed state. A failed run is
// not a state either: the intent returns to pending with the failure recorded
// on StoppedReason, and only parked and done end a direction.
const (
	StatusPending = "pending"
	StatusRunning = "running"
	// StatusWaiting is a business state: the direction's current turn yielded
	// because it is waiting for an external result, a human action, or a wake. It
	// has no live run, so the watchdog must not "recover" it and dispatch must not
	// claim it; only its wait condition (or its deadline) moves it back to pending.
	StatusWaiting = "waiting"
	StatusDone    = "done"
	StatusParked  = "parked"
)

// Run status values. A cancellation is our decision, not the executor's
// failure, so it must not feed the escalation ladder (docs/06, D19).
const (
	RunRunning  = "running"
	RunDone     = "done"
	RunFailed   = "failed"
	RunCanceled = "canceled"
)

// Run cancel causes. Canceled is one status but several very different events:
// a steer is a continuation, a restart is deployment, a park is a decision, and
// a watchdog kill is supervision. Keeping the cause structured lets the console
// say "转续话" without re-parsing the free-text exit_reason.
const (
	CancelCauseSteer = "steer"
	CancelCauseRetry = "retry"
	// CancelCausePark is the one-step park of a running direction: the control
	// plane stops the live run so the direction can settle as parked — "ended by
	// a decision" (superseded, waiting on a premise, not to be done) — instead of
	// wearing a failure that reads like a real stop.
	CancelCausePark = "park"
	// CancelCauseHandoff is a planned replacement: the direction continues in a
	// new session with a handoff, so it must not read as a failure or steer.
	CancelCauseHandoff  = "handoff"
	CancelCauseRestart  = "restart"
	CancelCauseWatchdog = "watchdog"
	CancelCauseOperator = "operator"
	// CancelCauseProjectStop is an administrative project stop (delete) rather
	// than a deployment restart: the delete cancels live runs immediately, with
	// no evidence window, and the ledger/metrics must not report it as a process
	// shutdown.
	CancelCauseProjectStop = "project_stop"
	// CancelCauseWorkerKill is a participant stopping a worker it created (or a
	// descendant of its own direction): the direction is over, but the ledger
	// says it was a kill, not a failure or an operator cancel.
	CancelCauseWorkerKill = "worker_kill"
	// CancelCausePause is the whole-project switch. It is not the operator
	// canceling one direction: it stops every live intent run and the report
	// runs that dispatch never started.
	CancelCausePause = "pause"
	// OperatorWait yields a turn to a persisted human condition, preserving
	// the session and wait without running the model/evaluator while waiting.
	CancelCauseOperatorWait = "operator_wait"
	// CancelCauseModelStall is the liveness stop: a weak model kept answering
	// with empty assistant messages (each followed by another llm_request) and
	// never called a tool or ended the turn. It is not a task verdict: the
	// direction stops at pending under the watchdog's stop, not marked done or
	// failed by the model's opinion (docs/17 §3.6 liveness, final-e2e I1).
	CancelCauseModelStall = "model_stall"
	// CancelCauseRoundTimeout is the commander round's wall-clock limit: the
	// decision did not finish in time, so the round was cut. It is neither a
	// project stop nor the model's verdict — the round's actions are recorded,
	// the harness session survives, and the next wake decides again (D91).
	CancelCauseRoundTimeout = "round_timeout"
	// CancelCauseEvalNoProgress is the control plane's evaluator stop line: the
	// harness evaluator asked for another round K times in a row while the run
	// added no acceptance evidence. It is a stop, not a verdict: the run settles
	// canceled and the direction stays pending for the commander.
	CancelCauseEvalNoProgress = "eval_no_progress"
	// CancelCauseEvalBudget is the evaluator's cumulative budget: the intent's
	// eval_rounds number (the hard ceiling) or a stated wall-clock/token budget
	// is used up. The budget is cumulative across eval rounds and is never reset
	// when a new round starts.
	CancelCauseEvalBudget = "eval_budget"
	// CancelCauseEvalError is the evaluator's own failure (eval_error): the
	// round cannot be judged, so the run must settle instead of reading as
	// "still evaluating" with no terminal.
	CancelCauseEvalError = "eval_failed"
)

// Fact origins. Declared facts come from <workdir>/.saker/facts.jsonl, derived
// facts are computed by the ledger from the filesystem, heuristic facts are the
// historical fallback extraction. Those are the three values a writer may
// record; the board ranks declared above derived above heuristic (docs/06, D18).
//
// OriginUnknown is a read-time label only: it stands for an origin that was not
// recorded (empty) or is not one of the three known values. No write path turns
// an empty origin into heuristic and no read path turns unknown into heuristic;
// historical rows that already store "heuristic" stay heuristic. Origin is
// provenance, not part of claimHash, so this read label never changes a stored
// row.
const (
	OriginDeclared  = "declared"
	OriginDerived   = "derived"
	OriginHeuristic = "heuristic"
	OriginUnknown   = "unknown"
)

// OriginLabel is the one read-time origin label. Empty and unrecognized stored
// values read as OriginUnknown instead of being promoted or demoted to
// heuristic; the three recorded values are returned as stored.
func OriginLabel(raw string) string {
	switch raw {
	case OriginDeclared, OriginDerived, OriginHeuristic:
		return raw
	default:
		return OriginUnknown
	}
}

// Interjection is one message a human or the commander delivered into a live
// run. MessageID is the IOA message id; delivery is best-effort from the
// control plane's point of view (the harness has no end-to-end ack for this
// path), so the UI calls it "accepted" rather than "read" (D69).
type Interjection struct {
	At      time.Time `json:"at"`
	Text    string    `json:"text"`
	RefFact string    `json:"ref_fact,omitempty"`
	// RefFactIDs is the list form of RefFact. Both are kept so an old row and a
	// caller written before the list form decode the same way; the send path
	// merges them and validates every id against the ledger.
	RefFactIDs []string `json:"ref_fact_ids,omitempty"`
	Interrupt  bool     `json:"interrupt,omitempty"`
	MessageID  string   `json:"message_id,omitempty"`
}

// Intent notes are commentary about a direction, not constraints on it. They
// are recorded on the intent for the operator and the next decision; the
// executor brief never reads this field, because a note is written by the
// decider (which saw the run's internals) about the executor, not to it.
const (
	IntentNoteRetry = "retry"
	IntentNoteSteer = "steer"
	// IntentNoteOrphan explains a child that was failed because its parent
	// direction ended before it ever started. It is a note, not a park: the
	// child is not promoted to an independent direction, and an explicit retry
	// still works.
	IntentNoteOrphan = "orphan"
	// IntentNoteRestart is the audit note a parent writes when it restarts a
	// worker it owns; it is a restart, not a re-scoped retry.
	IntentNoteRestart = "restart"
	// IntentNoteSettle is the audit note for a completion the commander
	// declared on recorded evidence (POST /api/intents/{id}/settle). It is not
	// a run result: DoneDeclaredBy keeps that distinction on the row.
	IntentNoteSettle = "settle"
)

// StopActor* values live on Intent.StoppedBy: who stopped the direction and
// took it out of automatic dispatch. The operator's stop is not the commander's
// to override.
const (
	StopActorOperator  = "operator"
	StopActorCommander = "commander"
	StopActorWatchdog  = "watchdog"
)

// IntentNote is one retry/steer remark kept next to the direction it explains.
// It used to be appended to Doc under a heading, which made the note part of
// the executor's constraint section and forced BuildPrompt to strip a heading by
// name — a content-shape patch that any "## " in the note could walk around.
type IntentNote struct {
	At      time.Time `json:"at"`
	Kind    string    `json:"kind"` // retry|steer
	Text    string    `json:"text"`
	RefFact string    `json:"ref_fact,omitempty"`
	// RefFactIDs is the list form of RefFact, kept alongside it for the same
	// reason as on Interjection: the citation shape widens, old rows still read.
	RefFactIDs []string `json:"ref_fact_ids,omitempty"`
}

// Intent is one direction of offensive work.
type Intent struct {
	// ContextFactIDs are explicit references the direction reads: recorded
	// observations that inform the work without being mounted as its basis.
	// FromFactIDs is the mounted basis; a reference never blocks a dispatch,
	// and the two are different edges in the graph.
	ContextFactIDs []string `json:"context_fact_ids,omitempty"`
	// PinnedFactIDs are references the operator wants kept in the hot layer
	// regardless of age or relevance ranking. They change focus, not validity.
	PinnedFactIDs []string `json:"pinned_fact_ids,omitempty"`
	// InterestEntityRefs names recorded entity identities (entity_ref values,
	// never prose) whose other observations should surface for this direction.
	InterestEntityRefs []string `json:"interest_entity_refs,omitempty"`
	// ContextVersion is the optimistic concurrency token of the selection above.
	ContextVersion uint64 `json:"context_version"`
	// EditVersion is the optimistic-concurrency token of the pre-dispatch plan
	// text (title, description, eval). Only a text edit bumps it, so a status
	// transition or a context edit does not invalidate an editor's token. It is
	// frozen once a run exists: the text that run was dispatched with belongs to
	// that run's archived brief, not to this row.
	EditVersion uint64 `json:"edit_version"`
	// EditedBy records the participant that last edited the plan text before it
	// was dispatched. Empty means nobody edited it.
	EditedBy    string   `json:"edited_by,omitempty"`
	ID          string   `json:"id"`
	Title       string   `json:"title"`
	Description string   `json:"description"`
	Doc         string   `json:"doc,omitempty"`
	FromFactIDs []string `json:"from_fact_ids,omitempty"`
	// FromFactClaims records the claim version of each mounted fact when the
	// direction was created. A later revision of a mounted fact is surfaced in
	// the board frontier as "premise_changed": it is a judgement input for the
	// commander, not an automatic block.
	FromFactClaims map[string]uint64 `json:"from_fact_claims,omitempty"`
	// Skills selects additional instance skills for this intent: a name under
	// <data>/skills/ or an absolute SKILL.md path (docs/06, D23). The harness's
	// own skill catalog is visible to every session already; those names are not
	// part of this selection.
	Skills []string `json:"skills,omitempty"`
	// Eval is the optional acceptance criterion for the harness's own goal
	// evaluator (-e). Empty means "stop when the agent stops calling tools";
	// a criterion lets a long run keep going until it is actually met.
	Eval string `json:"eval,omitempty"`
	// EvalRounds is the optional pacing spec the harness hands its evaluator:
	// a number is the hard round cap, prose is the "keep going" judgement. Empty
	// means the harness default (cap 20, no extra guidance).
	EvalRounds string `json:"eval_rounds,omitempty"`
	// MaxTurns is an optional cap on the harness agent loop. 0 means the
	// harness default; audit has no equivalent flag.
	MaxTurns int `json:"max_turns,omitempty"`
	// Node is the execution location this direction belongs on; empty means the
	// registry's default node (docs/14-nodes.md). The run records where it
	// actually ran, which may differ if the node disappeared.
	Node string `json:"node,omitempty"`
	// Profile is the saved model configuration this direction should run on;
	// empty means the instance default. Only the local node can honour it (a
	// remote host has its own configuration); the run freezes the resolved
	// profile and revision so a later edit cannot rewrite history.
	Profile string `json:"profile,omitempty"`
	// CreatedBy records the participant that registered the intent.
	CreatedBy string `json:"created_by_participant_id,omitempty"`
	// Wait is set while the direction is waiting for children. It is business
	// state, not a sleep: the run ends, the slot is released, and a result event
	// (or the deadline) moves the direction back to pending.
	Wait *Wait `json:"wait,omitempty"`
	// HandoffVersion is the optimistic-concurrency version of Handoff. A
	// replacement request names the version it saw; an old run cannot overwrite a
	// newer handoff.
	HandoffVersion   int      `json:"handoff_version,omitempty"`
	HandoffOperation string   `json:"handoff_operation,omitempty"`
	Handoff          *Handoff `json:"handoff,omitempty"`
	Status           string   `json:"status"`
	// StoppedBy is who stopped this direction and left it out of automatic
	// dispatch: an actor constant (StopActor*), or empty when only the last run
	// failed. A pending direction carries the fields too: automatic paths (the
	// scheduler, auto-resume, redispatch) skip it until an explicit run/retry/
	// continue clears them, and the operator's stop is not the commander's to
	// override.
	StoppedBy string `json:"stopped_by,omitempty"`
	// StoppedReason is the short text recorded with StoppedBy, or the failure
	// of the last run when StoppedBy is empty. Audit context, not an instruction.
	StoppedReason string `json:"stopped_reason,omitempty"`
	Attempts      int    `json:"attempts"`
	SteerCount    int    `json:"steer_count,omitempty"`
	// SayCount records mid-flight messages independently of continuations.
	// Neither counter is an admission or fee limit.
	SayCount int `json:"say_count,omitempty"`
	// Interjections is the audit trail of messages delivered into this
	// direction while it was running. It is deliberately not a fact: it is an
	// instruction, not an observation.
	Interjections []Interjection `json:"interjections,omitempty"`
	// Notes is the retry/steer commentary about this direction. It is shown in
	// the console and read by the decider; BuildPrompt never reads it, so a
	// note cannot become an executor constraint (D72).
	Notes      []IntentNote `json:"notes,omitempty"`
	ClaimedBy  string       `json:"claimed_by,omitempty"`
	ParkReason string       `json:"park_reason,omitempty"`
	// ParkedPremiseFactIDs is the snapshot of the mounted facts that were
	// withdrawn, rejected, or missing when the direction was parked. It is empty
	// for a park that was not premise-blocked. The control plane uses it to tell
	// a stale park reason from a still blocked direction: when every recorded
	// fact is present and not withdrawn or rejected, the parked direction gets a
	// parked_premise_ready attention (and the console offers a reopen) instead
	// of leaving the old prose in place forever.
	ParkedPremiseFactIDs []string `json:"parked_premise_fact_ids,omitempty"`
	// ParkedPremiseClaims records the claim version each blocked premise had at
	// park time, so the notice can say the blocker actually changed rather than
	// merely being re-read.
	ParkedPremiseClaims map[string]uint64 `json:"parked_premise_claims,omitempty"`
	ParkedAt            *time.Time        `json:"parked_at,omitempty"`
	// DoneDeclaredBy is the actor that declared this direction done without a
	// run closing it (commander/operator settle). Empty means the run produced
	// the completion, which is the only kind that carries a run's outcome.
	DoneDeclaredBy string     `json:"done_declared_by,omitempty"`
	DoneNote       string     `json:"done_note,omitempty"`
	DoneFactIDs    []string   `json:"done_fact_ids,omitempty"`
	DoneRunIDs     []string   `json:"done_run_ids,omitempty"`
	DoneAt         *time.Time `json:"done_at,omitempty"`
	// DoneFactClaims freezes what the settler actually accepted: the claim
	// version each cited fact had at settlement time. It is written once and
	// never moved by a later edit, so "what did we accept then" stays answerable
	// after the assertion changes.
	DoneFactClaims map[string]uint64 `json:"done_fact_claims,omitempty"`
	// DoneReceiptStale and DoneReceiptChanged are read-side observations: the
	// stored receipt is left as stamped, and a cited claim that has since been
	// corrected or withdrawn is named here so the console can ask for
	// re-confirmation.
	DoneReceiptStale   bool      `json:"done_receipt_stale,omitempty"`
	DoneReceiptChanged []string  `json:"done_receipt_changed,omitempty"`
	RunID              string    `json:"run_id,omitempty"`
	CreatedAt          time.Time `json:"created_at"`
	UpdatedAt          time.Time `json:"updated_at"`
}

// DoneDeclared reports a completion written by a person/commander judgement
// rather than by a run. Surfaces that answer "did the executor finish this?"
// must use this to keep the two apart.
func (in Intent) DoneDeclared() bool { return in.DoneDeclaredBy != "" }

// ClearDoneDeclared drops the declared-completion provenance. It belongs to the
// completed turn it described: once a retry, continue or reopen puts the
// direction back on the queue, the row must not keep claiming somebody declared
// it done (the settle note stays in Notes as history).
func (in *Intent) ClearDoneDeclared() {
	in.DoneDeclaredBy = ""
	in.DoneNote = ""
	in.DoneFactIDs = nil
	in.DoneRunIDs = nil
	in.DoneAt = nil
	in.DoneFactClaims = nil
	in.DoneReceiptStale = false
	in.DoneReceiptChanged = nil
}

// Wait is the persisted condition a direction yielded on. Evaluation, the
// transition to pending, and the wake flag all happen under the store lock, so a
// child that finishes just before registration cannot be lost: RegisterWait
// evaluates once while holding the same lock and returns ready immediately.
type Wait struct {
	// Actions is mutually exclusive with Operator. Only these explicitly selected
	// external operations can release the waiting turn.
	Actions []string `json:"actions,omitempty"`
	// Operator is an external condition, completed only by an operator receipt.
	// It is mutually exclusive with Actions and has no automatic deadline.
	Operator *OperatorWait `json:"operator,omitempty"`
	// Mode is all (every action settled) or any (the first settled action).
	Mode string `json:"mode,omitempty"`
	// Deadline is optional. A ticker wakes the parent with a timeout result
	// instead of leaving it waiting forever.
	Deadline     *time.Time `json:"deadline,omitempty"`
	RegisteredAt time.Time  `json:"registered_at"`
	// RegisteredByRun is the run whose turn yielded. A later run's completion
	// must not consume this wait.
	RegisteredByRun string `json:"registered_by_run,omitempty"`
	// WakePending means the condition is satisfied (or the deadline fired) but
	// the parent has not been re-dispatched yet. The scheduler consumes it.
	WakePending bool   `json:"wake_pending,omitempty"`
	WakeReason  string `json:"wake_reason,omitempty"`
	// Results is the structured result event the parent wakes with. It is
	// persisted so a restart can rebuild the wake prompt.
	Results []WaitResult `json:"results,omitempty"`
}

// OperatorWait keeps a human handoff distinct from evidence and child results.
// A receipt distinguishes a completed action from an unavailable prerequisite;
// neither verifies login or any security claim.
type OperatorWait struct {
	ID          string     `json:"id"`
	Request     string     `json:"request"`
	AccessIDs   []string   `json:"access_ids,omitempty"`
	Response    string     `json:"response,omitempty"`
	Resolution  string     `json:"resolution,omitempty"` // completed|unavailable; empty on old completed receipts
	CompletedAt *time.Time `json:"completed_at,omitempty"`
}

const (
	OperatorCompleted   = "completed"
	OperatorUnavailable = "unavailable"
)

// OperatorRequest is a project-level ask for the operator. It is control
// state, not a fact and not an intent: the operator inbox reads it, and the
// commander may fill in the concrete action/asset/impact/authorization fields
// when the operator asks for details. Generic requests are created by the
// control plane when the goal is open and no direction is in flight, so the
// console always has something to show even if the model writes nothing.
type OperatorRequest struct {
	ID string `json:"id"`
	// Action/Asset/Impact/Authorization are the concrete ask. A generic request
	// carries only Action and Authorization; the commander fills the rest.
	Action        string `json:"action,omitempty"`
	Asset         string `json:"asset,omitempty"`
	Impact        string `json:"impact,omitempty"`
	Authorization string `json:"authorization,omitempty"`
	Status        string `json:"status"`
	// Generic marks the control-plane fallback. It becomes false when the
	// commander submits concrete fields.
	Generic bool `json:"generic,omitempty"`
	// RequestedBy is "decider" for the fallback or "commander" after a detail
	// update; it is provenance, not authorization.
	RequestedBy string `json:"requested_by,omitempty"`
	// Resolution is the operator's receipt text.
	Resolution string `json:"resolution,omitempty"`
	// DetailRequested is the operator's one-shot "让指挥官列明细" action. The
	// commander prompt carries the request id once, then the flag is cleared.
	DetailRequested bool       `json:"detail_requested,omitempty"`
	CreatedAt       time.Time  `json:"created_at"`
	UpdatedAt       time.Time  `json:"updated_at"`
	ResolvedAt      *time.Time `json:"resolved_at,omitempty"`
}

const (
	OperatorRequestPending   = "pending"
	OperatorRequestResolved  = "resolved"
	OperatorRequestDismissed = "dismissed"

	OperatorRequestFromDecider   = "decider"
	OperatorRequestFromCommander = "commander"
	OperatorRequestFromOperator  = "operator"
)

// Wait modes and wake reasons.
const (
	WaitAll = "all"
	WaitAny = "any"

	WaitReasonTimeout = "timeout"
)

// WaitResult is one settled outcome of a wait. Status is the settled state of
// the awaited operation; StopReason is the harness stop reason of the run that
// produced it.
type WaitResult struct {
	ActionID    string    `json:"action_id,omitempty"`
	Result      string    `json:"result,omitempty"`
	ResultRef   string    `json:"result_ref,omitempty"`
	Status      string    `json:"status"`
	RunID       string    `json:"run_id,omitempty"`
	StopReason  string    `json:"stop_reason,omitempty"`
	FactIDs     []string  `json:"fact_ids,omitempty"`
	EvidenceIDs []string  `json:"evidence_ids,omitempty"`
	At          time.Time `json:"at"`
}

// Settled reports whether a status is terminal for waiting purposes. Waiting is
// deliberately not settled: a direction that is itself waiting is still open
// work. A pending direction whose last run failed is not settled either — it
// carries the failure on StoppedReason and waits for a decision.
func Settled(status string) bool {
	switch status {
	case StatusDone, StatusParked:
		return true
	}
	return false
}

// Fact is a recorded observation or conclusion produced by one intent.
//
// The row records what the writer observed and how it was obtained; it carries
// no verification verdict. Independent reviews are append-only Review records
// bound to one assertion version, so how far a claim can be trusted is read
// from the fact, its evidence and its reviews together. A withdrawn row stays
// readable but cannot support a premise, a receipt or a report finding.
// DeclarationInvocation is the trusted tool-call identity a structured
// declaration was submitted under. Saker verifies it against the run journal
// before the ledger write; it is never taken from model prose.
type DeclarationInvocation struct {
	RunID     string `json:"run_id,omitempty"`
	SessionID string `json:"session_id,omitempty"`
	TurnID    string `json:"turn_id,omitempty"`
	CallID    string `json:"call_id,omitempty"`
}

// FactScope is where an assertion applies. It is part of the claim: two
// observations with the same summary but different scopes are different
// claims, and a scope-free fact cannot be mounted as a premise for an endpoint
// it never observed.
//
// Kind names the granularity the writer actually tested:
//
//	endpoint — one concrete route ("/web/pw/base/getCroProvMedTreatment")
//	prefix   — every route under a path prefix ("/web/pw/")
//	host     — the whole recorded entity, the level EntityRef already expressed
//
// Value is a path (for endpoint/prefix) or a host identity (for host). It is
// recorded exactly as the writer declared it: the ledger never widens a scope,
// never normalises a path into a prefix, and never infers a missing scope from
// prose or from the title.
type FactScope struct {
	Kind  string `json:"kind"`
	Value string `json:"value"`
}

// Scope kinds.
const (
	ScopeEndpoint = "endpoint"
	ScopePrefix   = "prefix"
	ScopeHost     = "host"
)

// NormalizeScope validates one declared scope and returns it trimmed, or a
// reason why it is unusable. An unusable scope is not silently dropped or
// widened: the caller rejects the declaration, because a writer that meant a
// narrow scope must not end up with a host-wide one.
func NormalizeScope(s *FactScope) (*FactScope, string) {
	if s == nil {
		return nil, ""
	}
	kind := strings.ToLower(strings.TrimSpace(s.Kind))
	value := strings.TrimSpace(s.Value)
	switch kind {
	case ScopeEndpoint, ScopePrefix:
		if value == "" || !strings.HasPrefix(value, "/") {
			return nil, fmt.Sprintf("scope 无效：kind=%s 的 value 必须是以 / 开头的路径（value=%q）", kind, value)
		}
	case ScopeHost:
		if value == "" {
			return nil, "scope 无效：kind=host 的 value 不能为空"
		}
	default:
		return nil, fmt.Sprintf("scope 无效：kind 只能是 endpoint|prefix|host（kind=%q）", s.Kind)
	}
	return &FactScope{Kind: kind, Value: value}, ""
}

// Label renders a scope for prompt and console rows: "endpoint:/x", "host:h".
func (s *FactScope) Label() string {
	if s == nil {
		return ""
	}
	return s.Kind + ":" + s.Value
}

// Result returns the first result:* tag value, or "" when none is recorded.
// It reads the recorded tag only; nothing is inferred from the summary.
func (f Fact) Result() string {
	for _, tag := range f.Tags {
		if strings.HasPrefix(tag, ResultPrefix) {
			return strings.TrimSpace(strings.TrimPrefix(tag, ResultPrefix))
		}
	}
	return ""
}

type Fact struct {
	// DeclarationID is the writer's stable identity for this observation: the
	// same id re-declared means "the same observation, updated"; a different id
	// is a different observation even with the same title. It defaults to the
	// facts.jsonl byte range, which makes re-reading a settled file idempotent.
	DeclarationID string `json:"declaration_id,omitempty"`
	// Invocation records the verified tool invocation that produced a structured
	// declaration: run, session, turn and call. It is provenance, not part of the
	// claim fingerprint, so re-declaring the same observation from a later call
	// does not bump the assertion version. A nil value is a file declaration from
	// before the structured entry existed.
	Invocation *DeclarationInvocation `json:"invocation,omitempty"`
	// ClaimVersion starts at 1 and increments whenever the assertion changes
	// (summary/doc/evidence/tags/proof/context or observation time). Reviews
	// bind to the version they proved; a changed claim returns to unverified.
	// The display title and the review status are not part of the claim.
	ClaimVersion uint64 `json:"claim_version"`
	// ClaimEnteredAt mirrors the journal time of a correction, never a title edit.
	ClaimEnteredAt *time.Time `json:"claim_entered_at,omitempty"`
	// ClaimHash fingerprints the proven assertion, so a review can detect that
	// it judged different content even when the version was not supplied.
	ClaimHash string `json:"claim_hash"`
	// ObservedAt is when the writer says it observed the thing; empty means
	// "when it was recorded". It is part of the claim: a redated observation is
	// a new assertion version.
	ObservedAt *time.Time `json:"observed_at,omitempty"`
	// EffectiveAt is when the thing takes effect, as declared by the document
	// or writer. It is deliberately separate from ObservedAt (when it was seen)
	// and from the ledger's writer/entry clocks: no read path fills one from
	// another. Absent means the document did not provide an effective time.
	EffectiveAt *time.Time `json:"effective_at,omitempty"`
	// ExecutionContextRef is the explicit site the observation came from (a
	// browser resource, a run context). It is recorded identity, never inferred
	// from prose, and it is part of the claim fingerprint.
	ExecutionContextRef string `json:"execution_context_ref,omitempty"`
	EntityRef           string `json:"entity_ref,omitempty"`
	// AppliesTo is the tested scope of this assertion (see FactScope). It is
	// part of the claim and part of claimHash: a narrower or wider scope is a
	// different assertion, and a reader must never widen it on the way out.
	AppliesTo      *FactScope `json:"applies_to,omitempty"`
	SourceRunID    string     `json:"source_run_id,omitempty"`
	DeclarationRef string     `json:"declaration_ref,omitempty"`
	ID             string     `json:"id"`
	IntentID       string     `json:"intent_id"`
	Kind           string     `json:"kind"` // host|service|cred|vuln|loot|artifact|note
	Title          string     `json:"title"`
	Summary        string     `json:"summary"`
	// SummaryTruncated is set by the read projection when Summary was actually
	// clipped for a prompt. It is display state, not claim content: the stored
	// summary and its claim hash are unchanged. A summary that already ended
	// with "…" is not marked unless this read clipped it.
	SummaryTruncated bool `json:"summary_truncated,omitempty"`
	// Withheld is set only on a session read projection for a row whose content
	// is not shown (the assertion changed, the row was withdrawn, or it is
	// missing from the current ledger). It is never written to the ledger; the
	// JSON projection emits only the known identity and this state. A normal
	// record with an empty summary has Withheld == nil and keeps its fields.
	Withheld *FactWithheld `json:"withheld,omitempty"`
	Doc      string        `json:"doc,omitempty"`
	// DeclaredConfidence is the writer's own claim about how this was obtained:
	// observed (something was seen) or inferred (read off, guessed, derived), or
	// empty when the writer did not declare a base. Empty is never defaulted to
	// observed; the store preserves what was explicitly supplied. It is part of
	// the assertion fingerprint, so re-declaring a different base is a new claim
	// version.
	DeclaredConfidence string `json:"declared_confidence,omitempty"`
	// ConfidenceSource records whether a non-empty DeclaredConfidence was
	// explicitly supplied by the write path: "declared" when it was, empty when
	// the value was omitted or the row predates this field. It is provenance for
	// readers only, never part of claimHash, and a read never backfills it.
	ConfidenceSource string `json:"confidence_source,omitempty"`
	// ClaimForm says how far the assertion reaches: observation,
	// generalization (a pattern stated across conditions) or hypothesis (not yet
	// confirmed). Empty means no form was declared (legacy rows and omissions);
	// no read path turns it into observation. The form is part of store.claimHash,
	// so declaring or changing it starts a new claim version; a read never
	// rewrites the stored value.
	ClaimForm string `json:"claim_form,omitempty"`
	// Origin is writer-declared provenance: declared|derived|heuristic. Empty
	// means the writer did not record one; a reader labels it unknown and never
	// infers heuristic. Historical heuristic values stay as written.
	Origin string `json:"origin,omitempty"`
	// Severity is an optional label: critical|high|medium|low, empty = ungraded.
	// It is bookkeeping, not part of the assertion — it is deliberately absent
	// from store.claimHash, so re-grading a proven conclusion keeps its version
	// and its review. The writer may declare it; no read path re-maps it.
	Severity string `json:"severity,omitempty"`
	// SourceRef is the stable identity of the thing this fact was translated
	// from, when the writer knows it: an audit finding is
	// "report:<reportID>#<findingID>". Two findings that cite the same file are
	// different findings; before this, the importer deduped by evidence overlap
	// and silently dropped the second one (D74).
	SourceRef string `json:"source_ref,omitempty"`
	// Proof says how the conclusion is reproduced, when the writer declared it:
	// "dynamic" re-runs the attack, "static" replays the command over the same
	// artifact. Empty means no proof mode was declared, never a default. A static
	// finding has no live surface to attack, so re-running an exploit would
	// reject it for the wrong reason (D35).
	Proof string `json:"proof,omitempty"` // dynamic|static
	// ProofSource mirrors ConfidenceSource for Proof: "declared" when a
	// non-empty value was explicitly supplied, empty when omitted or legacy.
	// Provenance only, excluded from claimHash, never backfilled on read.
	ProofSource string   `json:"proof_source,omitempty"`
	EvidenceIDs []string `json:"evidence_ids,omitempty"`
	// PendingEvidence is the retained resolvable-file declaration path set while
	// a declaration is not confirmed fully registered (still running, or
	// settlement failed to preserve one or more declared file paths). It is NOT
	// the complete set of citations the writer declared: files that were already
	// missing at declaration time, URLs and artifact ids never enter it; they
	// are recorded in Refs and are never counted as evidence. The legacy field
	// name and JSON key are kept for storage/old-JSON compatibility; it is NOT a
	// list of only-unregistered paths and its length is NOT a pending count:
	// already registered items may appear in it. Read projections expose
	// declared_evidence/declared_evidence_paths plus the registered count and
	// evidence_incomplete instead. It is display state, not part of the
	// assertion: excluded from claimHash, never counts as evidence, and a fully
	// registered settlement clears it.
	PendingEvidence []string `json:"pending_evidence,omitempty"`
	// Tags are optional labels for reuse: playbooks use them for recall
	// (`product:thinkphp`, `technique:rce`, `port:8080`). They are not an
	// enum and never gate a write; the brief uses them to decide which
	// playbooks to put in front of the next run.
	Tags []string `json:"tags,omitempty"`
	// Refs are the citations this fact made that the ledger has no bytes for:
	// a URL (only a human can open it), a tool artifact (waiting for the
	// artifact store), or a file the run named that is gone. They are recorded
	// instead of dropping the fact: a finding whose only support was a live URL
	// still deserves a line in "scope and limitations" (D44). They are separate
	// from PendingEvidence/declared evidence: never registered, never counted as
	// evidence, never part of the declared original path set, and read surfaces
	// must present them as citations without a registered original.
	Refs []Ref `json:"refs,omitempty"`
	// The withdrawal bookkeeping below records that the authoring direction or
	// the operator said "this record should not stand". Withdrawn is the only
	// state a fact has: a withdrawn fact is unusable as a premise or a report
	// finding, but the row, its evidence and its version history stay readable.
	// The fields bind to RetractedClaimVersion; a later correction starts a new
	// assertion version and clears them (store.UpdateFact), so withdrawal can
	// never be used to launder new content under an old id.
	RetractedAt           *time.Time `json:"retracted_at,omitempty"`
	RetractedBy           string     `json:"retracted_by,omitempty"` // participant id
	RetractedRunID        string     `json:"retracted_run_id,omitempty"`
	RetractionReason      string     `json:"retraction_reason,omitempty"`
	RetractedClaimVersion uint64     `json:"retracted_claim_version,omitempty"`
	CreatedAt             time.Time  `json:"created_at"`
}

// Withdrawn reports whether the current assertion was withdrawn. Withdrawal is
// an authorship statement ("this record should not have been made"), recorded
// on the row itself; it is the only state a fact carries beyond its claim.
func (f Fact) Withdrawn() bool { return f.RetractedAt != nil }

// Unusable reports that the row must not support a premise, a goal receipt, a
// handoff or a report finding. A fact is unusable exactly when it was
// withdrawn; the row itself stays in the ledger for audit.
func (f Fact) Unusable() bool { return f.Withdrawn() }

// AssumptionLabel marks an assertion whose declared base is inference instead of
// observation. It states what the row is, not what to do with it: the reader
// decides. The label is derived at read time and never stored, so it cannot
// drift from the declaration.
const AssumptionLabel = "假设（推断）"

// Assumption reports whether the writer declared this assertion as inferred
// rather than observed. DeclaredConfidence is the writer's own claim; the write
// path preserves it and no longer fills an omitted base with observed.
func (f Fact) Assumption() bool { return f.DeclaredConfidence == "inferred" }

// ValueSourceDeclared is the only value this build writes into
// ConfidenceSource/ProofSource: the non-empty value was explicitly supplied by
// the write path. Empty source is the absence of that provenance (omitted or
// legacy rows); it is never backfilled on read.
const ValueSourceDeclared = "declared"

// Read-time provenance states for declared_confidence and proof. They are
// derived, never stored, and distinguish an explicit declaration from a value
// written by the old compatibility default.
const (
	// ValueStateNotRecorded: the stored value is empty (undeclared).
	ValueStateNotRecorded = "not_recorded"
	// ValueStateDeclared: the value was explicitly supplied, or is one the old
	// rules could only have produced from an explicit declaration
	// (old confidence=inferred, old proof=static).
	ValueStateDeclared = "declared"
	// ValueStateLegacyUnrecorded: the value is non-empty but its provenance is
	// unknown; under the old rules it may be the compatibility default
	// (confidence=observed, proof=dynamic) rather than a writer declaration.
	ValueStateLegacyUnrecorded = "legacy_unrecorded"
)

// valueSourceState derives the read-time provenance class of one optional
// field. necessarilyExplicit is the value that the old write rules could only
// have stored when the writer explicitly named it.
func valueSourceState(value, source, necessarilyExplicit string) string {
	if value == "" {
		return ValueStateNotRecorded
	}
	if source == ValueSourceDeclared || value == necessarilyExplicit {
		return ValueStateDeclared
	}
	return ValueStateLegacyUnrecorded
}

// ConfidenceState reports whether the stored confidence base was declared,
// omitted, or is a non-empty legacy value whose provenance cannot be told.
func (f Fact) ConfidenceState() string {
	return valueSourceState(f.DeclaredConfidence, f.ConfidenceSource, "inferred")
}

// ProofState reports the read-time provenance class of the stored proof mode.
func (f Fact) ProofState() string {
	return valueSourceState(f.Proof, f.ProofSource, "static")
}

// ConfidenceStateLabel is the reader-facing reminder for a confidence base
// that is absent or whose provenance cannot be confirmed. Explicitly declared
// values add no label (inferred already carries AssumptionLabel). A label is
// display text only and never changes what was stored.
func (f Fact) ConfidenceStateLabel() string {
	switch f.ConfidenceState() {
	case ValueStateNotRecorded:
		return "基础值未声明"
	case ValueStateLegacyUnrecorded:
		return "基础值：" + f.DeclaredConfidence + "（历史兼容，未确认显式声明）"
	default:
		return ""
	}
}

// ProofStateLabel is the reader-facing reminder for an unrecorded proof mode or
// one whose provenance cannot be confirmed. Explicitly declared static/dynamic
// values keep their existing rendering.
func (f Fact) ProofStateLabel() string {
	switch f.ProofState() {
	case ValueStateNotRecorded:
		return "复现方式未记录"
	case ValueStateLegacyUnrecorded:
		return "复现方式：" + f.Proof + "（历史兼容，未确认显式声明）"
	default:
		return ""
	}
}

// Claim forms. They label how far a recorded assertion reaches; none of them is
// a verification state, and no read path converts one into another.
const (
	ClaimFormObservation    = "observation"
	ClaimFormGeneralization = "generalization"
	ClaimFormHypothesis     = "hypothesis"
)

// NormalizeClaimForm is the single write-time normaliser for a declared form.
// It returns the trimmed lowercase value and, for a value that cannot be
// recorded as written, an empty value plus the reason. An empty input is not an
// error: it means the line did not declare a form. Nothing is silently
// downgraded to observation, and no read path turns empty into observation.
func NormalizeClaimForm(raw string) (string, string) {
	value := strings.ToLower(strings.TrimSpace(raw))
	switch value {
	case "", ClaimFormObservation, ClaimFormGeneralization, ClaimFormHypothesis:
		return value, ""
	}
	return "", fmt.Sprintf("claim_form 只能是 observation|generalization|hypothesis（得到 %q）", raw)
}

// Ref is where a claim says its support lives, when that place is not a file
// the ledger can open. Scheme is one of the Ref* constants below.
type Ref struct {
	Scheme  string `json:"scheme"`
	Locator string `json:"locator"`
}

// Reference schemes. Only "file" can produce bytes today; "artifact" will when
// there is an artifact store, and "url" never will — fetching it at report time
// would attack the target again, outside any authorised run.
const (
	RefFile     = "file"
	RefURL      = "url"
	RefArtifact = "artifact"
)

// Playbook is project knowledge, not a finding: a reusable tactic that outlived
// the run which discovered it. It is a separate table because a fact is an
// observation with evidence, while a playbook is a recipe with provenance — it
// is never verified, never reported, never counted as coverage (D70).
//
// Two writers, two tiers:
//   - the executor that used the tactic writes the confirmed row in the same
//     run (Origin=executor, Status=confirmed);
//   - the commander may only nominate a candidate (Origin=commander,
//     Status=candidate), and it must cite the facts it inferred it from.
//
// Curation is not declaration. The operator, the commander and any executor may
// rewrite an entry's text, archive or restore it, retire it, and each act
// appends one PlaybookCuration. Confirmation belongs to a content version: every
// confirmation receipt binds the ContentVersion/ContentHash it accepted, and a
// substantive rewrite (When/Doc/Outcome) bumps ContentVersion and can only be
// confirmed again by citing evidence for the new content. A formatting-only
// rewrite (tags, whitespace, line endings) leaves the version and the label
// alone. The curator's role is audit (PlaybookCuration.By), never a reason to
// confirm or demote.
//
// Status is the writer's declaration, not a verdict: only Confirmed(facts)
// answers "may this be called confirmed", from a non-empty provenance whose
// every source exists, is not withdrawn, carries evidence and matches the claim
// version the confirmation bound, and from a newest receipt bound to the current
// content. It is re-derived on every read, so a later withdrawal or rewrite
// downgrades the row without rewriting the stored declaration or its history.
//
// Doc is prompt text handed to a later executor. It is never executed, and it
// is treated as untrusted: the brief says "核对再用".
type Playbook struct {
	Archived         bool              `json:"archived,omitempty"`
	SourceRunID      string            `json:"source_run_id,omitempty"`
	FromFactVersions map[string]uint64 `json:"from_fact_versions,omitempty"`
	// FromFactClaims binds the confirmation to the assertion versions it was
	// accepted from. A source fact can keep its id while its claim changes; the
	// version check is what makes the old confirmation visibly stale instead of
	// silently re-using a different assertion.
	FromFactClaims map[string]uint64 `json:"from_fact_claims,omitempty"`
	// Confirmations is the append-only receipt history: each explicit
	// confirmation records when, by whom/what run, which claim versions and which
	// content version it accepted. A later re-confirmation appends; it never
	// rewrites an older one. Only the newest receipt can carry the current label.
	Confirmations []PlaybookConfirmation `json:"confirmations,omitempty"`
	// ContentVersion counts substantive rewrites of the asserted text
	// (When/Doc/Outcome). It starts at 0 and only the store bumps it; archival,
	// restore, retirement and formatting-only edits leave it alone, so a
	// confirmation receipt can name the exact content it accepted.
	ContentVersion uint64 `json:"content_version"`
	// Curations is the append-only curation history: each explicit text edit,
	// archival, restore or retirement records when, by whom, and (for a
	// retirement) why. Like Confirmations, it only ever appends.
	Curations []PlaybookCuration `json:"curations,omitempty"`
	// SourceChanged/SourceChange are computed on read. They say that a stored
	// confirmation no longer rests on the current source claims; the row and its
	// confirmation history are left exactly as written.
	SourceChanged bool   `json:"source_changed,omitempty"`
	SourceChange  string `json:"source_change,omitempty"`
	// ContentChanged/ContentChange are computed on read. They say that the newest
	// confirmation receipt was written for older content: the row now asserts a
	// different applicability, body or result than the one that was confirmed.
	ContentChanged bool               `json:"content_changed,omitempty"`
	ContentChange  string             `json:"content_change,omitempty"`
	Pattern        *ExperiencePattern `json:"pattern,omitempty"`
	RequiredTags   []string           `json:"required_tags,omitempty"`
	ID             string             `json:"id"`
	Title          string             `json:"title"`
	// When is one line: what this buys you and when it applies.
	When string `json:"when"`
	// Doc is steps/commands/limits, written by whoever ran it.
	Doc  string   `json:"doc,omitempty"`
	Tags []string `json:"tags,omitempty"`
	// Outcome is success (try it) or dead_end (do not retry without a new
	// premise). A dead end is knowledge too.
	Outcome string `json:"outcome,omitempty"`
	Origin  string `json:"origin"` // executor|commander
	// Status is what the writer declared (confirmed|candidate|retired). It is
	// not the confirmation label: readers must ask Confirmed(facts), because the
	// declaration cannot see whether its sources or its content still match what
	// was confirmed.
	Status string `json:"status"`
	// FromFactIDs is provenance. A commander nomination without at least one
	// existing fact is refused: no observation, no knowledge.
	FromFactIDs []string  `json:"from_fact_ids,omitempty"`
	IntentID    string    `json:"intent_id,omitempty"`
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
}

// PlaybookConfirmation is one explicit confirmation of a reusable tactic. It
// is a receipt, not a verdict: the row's confirmed label is re-derived from the
// current sources and current content, while this record says which assertion
// versions and which content version were accepted at the time. An empty
// FromFactClaims means a legacy receipt that did not bind source versions; an
// empty ContentHash means a legacy receipt that did not bind content (see
// Playbook.ContentProblem for how both are read).
type PlaybookConfirmation struct {
	At             time.Time         `json:"at"`
	Origin         string            `json:"origin,omitempty"`
	SourceRunID    string            `json:"source_run_id,omitempty"`
	FromFactIDs    []string          `json:"from_fact_ids"`
	FromFactClaims map[string]uint64 `json:"from_fact_claims,omitempty"`
	// ContentVersion/ContentHash name the asserted content (When/Doc/Outcome)
	// this receipt accepted. Both are written by the store from the row it
	// confirmed; no request shape can set them.
	ContentVersion uint64 `json:"content_version"`
	ContentHash    string `json:"content_hash,omitempty"`
}

// PlaybookCuration is one explicit curation of a playbook entry: who filed it
// how, when, and why. Text edits, archival and retirement each leave one; an
// executor's re-declaration leaves a confirmation instead.
type PlaybookCuration struct {
	At     time.Time `json:"at"`
	By     string    `json:"by"`     // operator | commander | participant id
	Action string    `json:"action"` // edit | archive | restore | retire
	Reason string    `json:"reason,omitempty"`
}

// ExperiencePattern describes recorded relationships to look up. Variable
// names and entity bindings are authored explicitly, never inferred from titles.
type ExperiencePattern struct {
	Nodes []PatternNode `json:"nodes"`
	Edges []PatternEdge `json:"edges"`
}
type PatternNode struct {
	Name      string   `json:"name"`
	Type      string   `json:"type"`
	Kind      string   `json:"kind,omitempty"`
	Tags      []string `json:"tags,omitempty"`
	EntityVar string   `json:"entity_var,omitempty"`
}
type PatternEdge struct {
	Source string `json:"source"`
	Target string `json:"target"`
	Kind   string `json:"kind"`
}

// Playbook origins and tiers. They are not fact origins: a playbook is never
// "declared evidence", so mixing the two vocabularies would blur the line this
// table exists to draw.
const (
	PlaybookFromExecutor  = "executor"
	PlaybookFromCommander = "commander"

	PlaybookConfirmed = "confirmed"
	PlaybookCandidate = "candidate"
	PlaybookRetired   = "retired"

	PlaybookSuccess = "success"
	PlaybookDeadEnd = "dead_end"
)

// Curation actions. One explicit act appends one PlaybookCuration; an executor's
// re-declaration of the tactic appends a confirmation instead.
const (
	PlaybookCurateEdit    = "edit"
	PlaybookCurateArchive = "archive"
	PlaybookCurateRestore = "restore"
	PlaybookCurateRetire  = "retire"
)

// Message is the API view of one message send, and the decode shape of a legacy
// ledger row. New messages are stored only in IOA; the ledger never gains a row
// for one. The fields the control plane actually reads are ID/EventID (the
// application identity), DeliveryID (the IOA transport id), the endpoint ids,
// Kind/Text/FactRefs/InReplyTo, Interrupt/Chain and the timestamps. The
// delivery-lifecycle fields below them exist only so an old ledger can still be
// decoded and inspected; nothing writes or advances them any more.
//
// Participants are derived from intents (one logical participant per intent,
// stable across run generations); the ids are assigned by the control plane, not
// supplied by the caller.
// MessageDelivery is a legacy delivery-attempt record: no current code appends
// one. It stays only to decode old rows.
type MessageDelivery struct {
	DeliveryID string    `json:"delivery_id,omitempty"`
	RunID      string    `json:"run_id,omitempty"`
	Path       string    `json:"path,omitempty"`
	At         time.Time `json:"at"`
	Error      string    `json:"error,omitempty"`
}

type Message struct {
	GoalInstruction     bool     `json:"goal_instruction,omitempty"`
	DirectiveRecipients []string `json:"directive_recipients,omitempty"`
	NoticeIntentID      string   `json:"notice_intent_id,omitempty"`
	NoticeFactID        string   `json:"notice_fact_id,omitempty"`
	NoticeVersion       uint64   `json:"notice_version,omitempty"`
	Coalesced           int      `json:"coalesced,omitempty"`
	// Durable messages survive the ordinary chat queue retention policy.
	Durable            bool   `json:"durable,omitempty"`
	InstructionID      string `json:"instruction_id,omitempty"`
	InstructionVersion uint64 `json:"instruction_version,omitempty"`
	ID                 string `json:"id"`
	Seq                uint64 `json:"seq"`

	ProjectID string `json:"project_id"`

	FromParticipantID string `json:"from_participant_id"`
	FromRunID         string `json:"from_run_id,omitempty"`
	FromGeneration    int    `json:"from_generation,omitempty"`

	ToParticipantID string `json:"to_participant_id"`
	// ToGeneration is the recipient generation the sender addressed. It is
	// rejected when the target has moved on, so an old run cannot deliver into
	// a new holder of the same intent.
	ToGeneration int `json:"to_generation,omitempty"`

	// Kind describes semantics, not a role. A task result defaults to durable
	// retention; other kinds can explicitly request Durable without text parsing.
	Kind string `json:"kind,omitempty"`
	Text string `json:"text"`

	FactRefs  []string `json:"fact_refs,omitempty"`
	InReplyTo string   `json:"in_reply_to,omitempty"`

	// Interrupt is the old say's interrupt flag carried as a message property:
	// it asks the harness to stop the current model request instead of draining
	// the text before the next one (D69). It is only meaningful for a message
	// delivered into a live turn.
	Interrupt bool `json:"interrupt,omitempty"`

	IdempotencyKey string `json:"idempotency_key,omitempty"`

	// EventID is the application-level identity of this message. It is assigned
	// once when the message enters the queue and is reused by every retry and
	// every process restart, so the harness can dedupe a redelivery by id
	// instead of guessing from retry counts. Empty on rows written before the
	// field existed; the delivery path fills it from ID on first claim.
	EventID string `json:"event_id,omitempty"`
	// Chain is the delivery chain for result semantics (task.result v1). It is
	// empty for ordinary messages, which the protocol forbids from carrying it.
	Chain []string `json:"chain,omitempty"`

	// Status is the delivery lifecycle: queued (stored, not delivered),
	// accepted (IOA accepted, or the next run carried it in its prompt; the
	// model may not have read it yet), confirmed (the recipient acknowledged
	// it), or unknown (the send timed out; it may or may not have arrived —
	// never retry automatically). A withdrawn or swept message is gone, not a
	// status: there is no retracted/expired row.
	Status string `json:"status"`
	// DeliveryID is the IOA message id, when there was one, or the synthetic
	// "prompt:<run>" marker when the run's prompt carried the text.
	DeliveryID string `json:"delivery_id,omitempty"`
	// DeliveredRunID is the run this message was handed to: the prompt that
	// carried it (DeliveryPath=prompt) or the live run it was said into
	// (DeliveryPath=ioa). Empty means never delivered. It is how a failed
	// run's possibly-unread messages are found and requeued.
	DeliveredRunID string `json:"delivered_run_id,omitempty"`
	// DeliveryPath says how the bytes reached the recipient: "prompt" (the
	// run's prompt/inbox section) or "ioa" (said into the live session). The
	// redelivery rules use it: an IOA message may still be only in the live
	// session's in-memory inbox, while a prompt message is already part of the
	// session transcript and comes back with a resume.
	DeliveryPath string `json:"delivery_path,omitempty"`
	// CurrentDeliveryRunID is the run the in-flight delivery attempt is for.
	// DeliveredRunID is the last confirmed target and may still point at the
	// previous attempt until FinishMessageDelivery returns; a receipt is checked
	// against this field so a late acknowledgement cannot confirm a redelivery.
	CurrentDeliveryRunID string `json:"current_delivery_run_id,omitempty"`
	// Deliveries is the append-only attempt history: each redelivery keeps its
	// run, transport id, path and error, while the fields above stay current.
	Deliveries []MessageDelivery `json:"deliveries,omitempty"`
	// Redeliveries counts how many times the control plane put this message
	// back on the queue after a failed run. >0 makes the injected text carry a
	// [重投] marker so the model can dedupe by message_id instead of acting
	// twice on the same instruction.
	Redeliveries int `json:"redeliveries,omitempty"`
	// Error is the transport failure, kept verbatim for the operator.
	Error string `json:"error,omitempty"`

	CreatedAt time.Time  `json:"created_at"`
	UpdatedAt time.Time  `json:"updated_at"`
	AckedAt   *time.Time `json:"acked_at,omitempty"`
	// AckedDeliveryID/AckedRunID bind the receipt to the attempt it confirmed.
	// They are set once, with AckedAt, and never rewritten by a duplicate ack.
	AckedDeliveryID string `json:"acked_delivery_id,omitempty"`
	AckedRunID      string `json:"acked_run_id,omitempty"`
}

// Message delivery states. Sending is persisted before transport I/O; a crash
// leaves an unknown outcome. Accepted is transport acceptance, confirmed is a
// recipient receipt. Only queued messages can still be retracted or swept.
const (
	MessageQueued    = "queued"
	MessageSending   = "sending"
	MessageAccepted  = "accepted"
	MessageConfirmed = "confirmed"
	MessageUnknown   = "unknown"
)

// Message kinds used by the JSON contract and the console. They are labels,
// not an enum: a participant may send any short kind.
const (
	MessageQuestion = "question"
	MessageUpdate   = "update"
	MessageResult   = "result"
	MessageNote     = "note"
)

// EvidenceConditions is the condition vector one capture was taken under. It
// answers "same route, which credential?" from recorded fields instead of
// prose: auth is the credential class, Principal is the recorded identity (a
// role name, a user id, an account label), and Request is the fingerprint of
// the call that produced the bytes.
//
// The ledger records these and never gates on them: an anonymous capture and a
// token capture of the same route coexist as two rows, and deciding what that
// comparison means stays with the reader.
type EvidenceConditions struct {
	// Auth is the credential class: anonymous|token|role. Empty means the
	// writer did not record one (not "anonymous").
	Auth      string           `json:"auth,omitempty"`
	Principal string           `json:"principal,omitempty"`
	Request   *EvidenceRequest `json:"request,omitempty"`
}

// EvidenceRequest is the request fingerprint of a capture: the method, the
// path, and the parameter names that were exercised (values are evidence, not
// identity, and are not copied here).
type EvidenceRequest struct {
	Method string   `json:"method,omitempty"`
	Path   string   `json:"path,omitempty"`
	Params []string `json:"params,omitempty"`
}

// Auth condition values. They are labels, not an enum the write path
// reinterprets: an unknown value is reported and dropped rather than coerced
// to "anonymous".
const (
	AuthAnonymous = "anonymous"
	AuthToken     = "token"
	AuthRole      = "role"
)

// NormalizeConditions validates and trims one declared condition vector.
// It returns nil when nothing was declared, and a reason when a declared value
// cannot be recorded as written (an unknown auth class). The caller drops the
// bad field with a warning; it never becomes "anonymous".
func NormalizeConditions(c *EvidenceConditions) (*EvidenceConditions, string) {
	if c == nil {
		return nil, ""
	}
	out := &EvidenceConditions{
		Auth:      strings.ToLower(strings.TrimSpace(c.Auth)),
		Principal: strings.TrimSpace(c.Principal),
	}
	switch out.Auth {
	case "", AuthAnonymous, AuthToken, AuthRole:
	default:
		return nil, fmt.Sprintf("auth 只能是 anonymous|token|role（得到 %q）", c.Auth)
	}
	if c.Request != nil {
		req := &EvidenceRequest{
			Method: strings.ToUpper(strings.TrimSpace(c.Request.Method)),
			Path:   strings.TrimSpace(c.Request.Path),
		}
		seen := map[string]bool{}
		for _, p := range c.Request.Params {
			p = strings.TrimSpace(p)
			if p == "" || seen[p] {
				continue
			}
			seen[p] = true
			req.Params = append(req.Params, p)
		}
		if req.Method != "" || req.Path != "" || len(req.Params) > 0 {
			out.Request = req
		}
	}
	if out.Auth == "" && out.Principal == "" && out.Request == nil {
		return nil, ""
	}
	return out, ""
}

// Equal reports whether two condition vectors record the same conditions. Nil
// and an all-empty vector are different: nil means "not recorded", while an
// explicitly empty object declared nothing either, so both compare equal only
// when both are nil or both carry a field.
func (c *EvidenceConditions) Equal(other *EvidenceConditions) bool {
	if c == nil || other == nil {
		return c == nil && other == nil
	}
	if c.Auth != other.Auth || c.Principal != other.Principal {
		return false
	}
	if (c.Request == nil) != (other.Request == nil) {
		return false
	}
	if c.Request == nil {
		return true
	}
	if c.Request.Method != other.Request.Method || c.Request.Path != other.Request.Path {
		return false
	}
	if len(c.Request.Params) != len(other.Request.Params) {
		return false
	}
	for i := range c.Request.Params {
		if c.Request.Params[i] != other.Request.Params[i] {
			return false
		}
	}
	return true
}

// Label renders the recorded condition for a row: "auth=anonymous principal=…".
func (c *EvidenceConditions) Label() string {
	if c == nil {
		return ""
	}
	parts := make([]string, 0, 3)
	if c.Auth != "" {
		parts = append(parts, "auth="+c.Auth)
	}
	if c.Principal != "" {
		parts = append(parts, "principal="+c.Principal)
	}
	if c.Request != nil {
		req := strings.TrimSpace(strings.TrimSpace(c.Request.Method + " " + c.Request.Path))
		if req != "" {
			parts = append(parts, "request="+req)
		}
		if len(c.Request.Params) > 0 {
			parts = append(parts, "params="+strings.Join(c.Request.Params, ","))
		}
	}
	return strings.Join(parts, " ")
}

// Evidence is an original artifact. New rows point URI at a byte-for-byte
// preserved copy under the case root and record its Digest, so a later rewrite
// of the working path cannot silently change what the ledger proves. Rows
// written before preservation have no Digest: for those URI is whatever the
// working path held when they were admitted, and that limitation is explicit
// rather than repaired by a startup scan (docs/06 D150).
type Evidence struct {
	ID       string `json:"id"`
	RunID    string `json:"run_id"`
	IntentID string `json:"intent_id"`
	Name     string `json:"name"`
	Mime     string `json:"mime,omitempty"`
	Size     int64  `json:"size"`
	URI      string `json:"uri"`
	// Conditions records the auth state, principal and request fingerprint the
	// capture was taken under. It is structured so "the same endpoint under a
	// different credential" is a join over evidence rows instead of prose the
	// platform cannot compare. Nil means the writer recorded none — it is not
	// "anonymous", and a later reader must not fill it in.
	Conditions *EvidenceConditions `json:"conditions,omitempty"`
	// Digest is the SHA-256 (hex) of the preserved bytes URI opens. Empty means
	// the row predates preservation or the source had no stable bytes.
	Digest string `json:"digest,omitempty"`
	// SourceURI is where the bytes were found when admitted (case-relative
	// working path, or the original imported/captured file). It is provenance,
	// not an address: readers open URI, never SourceURI.
	SourceURI string `json:"source_uri,omitempty"`
	// From records where the bytes came from when the executor declared a source:
	// "url:<u>" or "artifact:<id>". Empty for a plain file. It is provenance, not
	// an address: the ledger still opens URI (D44).
	From      string    `json:"from,omitempty"`
	CreatedAt time.Time `json:"created_at"`
}

// Receipt item statuses for acceptance-manifest rows. A row is observed when
// an attributable observation points at its original, missing when the ledger
// has nothing for it, unattributed when material exists but no condition-level
// result can be tied to an original, and excluded when the manifest itself
// excuses the member.
const (
	ReceiptObserved     = "observed"
	ReceiptMissing      = "missing"
	ReceiptUnattributed = "unattributed"
	ReceiptExcluded     = "excluded"
)

// Coverage modes of an acceptance manifest. "all" walks every member one by
// one; "any" only asks whether at least one member has a result and defines no
// total.
const (
	CoverageModeAny = "any"
	CoverageModeAll = "all"
)

// CoverageMember is one entry of an acceptance manifest. Key is stable and
// joinable with the coverage projection: host|selector_kind|selector. Label is
// display only and never matches; Condition optionally narrows the member to
// one recorded condition label.
type CoverageMember struct {
	Key       string `json:"key"`
	Label     string `json:"label,omitempty"`
	Condition string `json:"condition,omitempty"`
}

// CoverageExclusion excuses one manifest member with a written reason.
type CoverageExclusion struct {
	Key    string `json:"key"`
	Reason string `json:"reason"`
}

// CoverageManifest is the acceptance list saved with a goal definition: an
// enumeration of the acceptance scope, not a gate. Revision is server-owned
// and increments only when the normalized manifest changes; statement and
// coverage-scope edits do not move it. Source is a reference the writer gave
// ("goal-document@v3"); the prose is never parsed.
type CoverageManifest struct {
	Revision uint64              `json:"revision,omitempty"`
	Mode     string              `json:"mode"`
	Source   string              `json:"source"`
	Members  []CoverageMember    `json:"members,omitempty"`
	Excluded []CoverageExclusion `json:"excluded,omitempty"`
}

// ManifestReceipt is the per-member answer of one stamp for the goal's
// manifest. Observed+Missing+Unattributed+Excluded equals Total for mode=all;
// mode=any only reports Observed with Satisfied and defines no total
// (Total stays 0).
type ManifestReceipt struct {
	Mode         string `json:"mode"`
	Source       string `json:"source,omitempty"`
	Revision     uint64 `json:"revision,omitempty"`
	Total        int    `json:"total"`
	Observed     int    `json:"observed"`
	Missing      int    `json:"missing"`
	Unattributed int    `json:"unattributed,omitempty"`
	Excluded     int    `json:"excluded,omitempty"`
	// Satisfied is only meaningful for mode=any: at least one member has an
	// attributable result.
	Satisfied  bool          `json:"satisfied,omitempty"`
	Items      []ReceiptItem `json:"items,omitempty"`
	Exclusions []ReceiptItem `json:"exclusions,omitempty"`
}

// CoverageReceipt is the material census written with a goal stamp. It answers
// the question a boolean "met" hides: which items rest on a verified original,
// which only have partial material, which the operator explicitly removed, and
// whether the acceptance scope can be enumerated at all.
//
// It is a receipt, not a gate: the stamp still belongs to the operator or the
// commander. The scope question has three honest answers: a goal with a
// manifest gets the per-member ManifestReceipt (TotalKnown=true for mode=all);
// a goal with only a declared CoverageScope gets the discovered-surface counts
// plus ObservedCells with TotalKnown=false ("observed N cells, acceptance
// total unknown"); a goal with prose scope only keeps TotalKnown=false and
// Total=0 — "total unknown" is the honest value, not a guessed percentage.
// The receipt never rewrites itself; it records the revisions it was computed
// against so a later reader can tell what was actually accepted.
type CoverageReceipt struct {
	At            time.Time `json:"at"`
	GoalRevision  uint64    `json:"goal_revision,omitempty"`
	ScopeRevision uint64    `json:"scope_revision,omitempty"`
	// TotalKnown is true only when the goal carries a mode=all manifest: the
	// member list is the denominator. Scope-only and prose goals keep it false.
	TotalKnown bool `json:"total_known"`
	Total      int  `json:"total,omitempty"`
	// Covered/Untested are surface-cell counts for a declared scope, or the
	// manifest counters for a mode=all manifest. With a scope they are the
	// discovered surface, never an acceptance ratio and never the whole site.
	Covered  int `json:"covered,omitempty"`
	Untested int `json:"untested,omitempty"`
	// ObservedCells is the scope-only "observed N cells" glance: all cells the
	// projection discovered inside the declared range, tested or not. Without a
	// declared scope it stays 0.
	ObservedCells int `json:"observed_cells,omitempty"`
	// Full are facts whose originals are present and verifiable.
	Full []ReceiptItem `json:"full_evidence,omitempty"`
	// Partial are facts whose support is not a verified original: a citation
	// with no bytes, declared evidence that never settled, or an original that
	// no longer matches its digest.
	Partial []ReceiptItem `json:"partial_material,omitempty"`
	// BlindSpots are declared surface cells the work did not test. They are
	// recorded, not subtracted from Covered/Untested: the scorer would otherwise
	// have to infer what "untested" means from the material list.
	BlindSpots []ReceiptItem `json:"blind_spots,omitempty"`
	// Excluded are operator-scope stop entries that explicitly removed entities
	// or directions from the work. They are listed with their reason, never
	// silently subtracted from a total.
	Excluded []ReceiptExclusion `json:"excluded,omitempty"`
	// Manifest is the per-member answer when the goal saved an acceptance
	// manifest with its definition; nil means the goal has none.
	Manifest *ManifestReceipt `json:"manifest,omitempty"`
	Note     string           `json:"note,omitempty"`
}

// ReceiptItem is one material row in a coverage receipt. Fact is empty for a
// row that is not a fact (for example a whole intent that produced no evidence).
type ReceiptItem struct {
	// Key is the stable cell identity this row belongs to, when the row names
	// one (host/path/condition). Waivers reference these keys and de-duplication
	// uses them; it is not derived from the title.
	Key string `json:"key,omitempty"`
	// Status is the manifest row's answer: observed|missing|unattributed|
	// excluded. Plain material rows leave it empty.
	Status string `json:"status,omitempty"`
	Fact   string `json:"fact,omitempty"`
	Title  string `json:"title,omitempty"`
	Reason string `json:"reason,omitempty"`
	// FactClaimVersion is the assertion version the observed row rests on;
	// EvidenceIDs are that one observation's own originals, never a union.
	FactClaimVersion uint64   `json:"fact_claim_version,omitempty"`
	EvidenceIDs      []string `json:"evidence_ids,omitempty"`
}

// GoalCoverage is the declared acceptance surface of a goal: which hosts, path
// prefixes and conditions the operator expects to be covered. Every list is
// optional and empty means "not declared", never "cover nothing". Waivers name
// ReceiptItem.Key values the operator explicitly excused. The field records the
// scope; it does not decide whether the goal is met.
type GoalCoverage struct {
	Hosts        []string `json:"hosts,omitempty"`
	PathPrefixes []string `json:"path_prefixes,omitempty"`
	Conditions   []string `json:"conditions,omitempty"`
	// Waivers are ReceiptItem.Key values the operator explicitly excused. They
	// are kept as written, not expanded into the other lists.
	Waivers []string `json:"waivers,omitempty"`
}

// ReceiptExclusion is one operator decision that removed work from the accepted
// scope. The entry id and time are the source record.
type ReceiptExclusion struct {
	ID       string    `json:"id"`
	At       time.Time `json:"at"`
	Entities []string  `json:"entity_refs,omitempty"`
	Summary  string    `json:"summary,omitempty"`
}

// Goal is an operator-defined endpoint: Start is where the work begins (the
// known assets and what has already been proven), Statement is the falsifiable
// end state. Both are prose, never scored by the program.
//
// met=true requires an evidence_id that resolves to a real evidence row: a
// claim nobody can click through is not a finding (docs/03, iron rule 4).
//
// A stamp is also a decision someone has to be able to read later, so it
// carries its receipt: Note is the one-line reason, From is the cited facts and
// CompletedAt is when it was closed. Without them the console can only say
// "已达成" — which is exactly the question ("why?") the operator asks next.
type Goal struct {
	Closed         bool       `json:"closed,omitempty"`
	ClosedAt       *time.Time `json:"closed_at,omitempty"`
	ClosedReason   string     `json:"closed_reason,omitempty"`
	InstructionRef string     `json:"instruction_ref,omitempty"`
	CreatedByRun   string     `json:"created_by_run_id,omitempty"`
	// UpdatedBy is who wrote this revision of the statement: "operator" or the
	// run id of the commander round that did. It exists because the console
	// credential is shared, so "the request was authenticated" never said which
	// of the two wrote the words — and an audit column that reads "operator" for
	// a model's write is worse than no column. Each goal version is a ledger
	// snapshot, so the value is per-revision like CreatedByRun.
	UpdatedBy string `json:"updated_by,omitempty"`
	ID        string `json:"id"`
	Statement string `json:"statement"`
	// Start is the operator's starting point for this goal (what is known now).
	// Empty on the goal created together with a project: there the project brief
	// is the start, so repeating it would only duplicate the brief in prompts.
	Start             string            `json:"start,omitempty"`
	Met               bool              `json:"met"`
	EvidenceID        string            `json:"evidence_id,omitempty"`
	Note              string            `json:"note,omitempty"`
	From              []string          `json:"from,omitempty"`
	FromClaimVersions map[string]uint64 `json:"from_claim_versions,omitempty"`
	CompletedAt       *time.Time        `json:"completed_at,omitempty"`
	// MetByRun is the commander run that stamped this goal. Empty means the
	// operator pinned it by hand — including every goal stamped before this
	// field existed — and only the operator may withdraw such a stamp. Without
	// the distinction a commander session could erase the operator's judgement
	// (and its one-line reason) with a single reopen call.
	MetByRun string `json:"met_by_run_id,omitempty"`
	// QuantifiedTarget is the legacy quantified criterion written by older
	// consoles. Operator-defined goals carry Start + Statement now; the field is
	// kept so existing ledgers load and read exactly as before.
	QuantifiedTarget string    `json:"quantified_target,omitempty"`
	CreatedAt        time.Time `json:"created_at"`
	// ReceiptStale/ReceiptChanged are computed, never persisted: they say that a
	// fact the completion cited has changed since the stamp, so the operator (or
	// commander) must re-judge the goal. The stamp itself is never rewritten
	// automatically — history keeps what was actually claimed then.
	ReceiptStale   bool     `json:"receipt_stale,omitempty"`
	ReceiptChanged []string `json:"receipt_changed,omitempty"`
	// Coverage is the material census written with this stamp. Nil on goals
	// stamped before receipts existed, on a reopened goal, and on a goal whose
	// definition or manifest was edited after the stamp (the edit withdraws the
	// stamp, because the receipt describes a decision that no longer stands).
	// It is never recomputed on read.
	Coverage *CoverageReceipt `json:"coverage_receipt,omitempty"`
	// CoverageScope is the acceptance surface the operator declared for this
	// goal. Nil means none was declared; it is an input to the work, not a
	// verdict, and no read path computes coverage from it here.
	CoverageScope *GoalCoverage `json:"coverage_scope,omitempty"`
	// CoverageManifest is the acceptance list saved with the goal definition:
	// an enumeration of the acceptance scope, not a gate. Revision is
	// server-owned and increments only when the normalized manifest changes;
	// statement and scope edits do not move it.
	CoverageManifest *CoverageManifest `json:"coverage_manifest,omitempty"`
	// IdempotencyKey makes an explicit "append a goal and continue" retry-safe:
	// a repeated request with the same key returns the goal it already created
	// instead of appending a second one. Empty on goals created by the commander
	// or by the plain create endpoint.
	IdempotencyKey string `json:"idempotency_key,omitempty"`
}

// ReviewKindAttempt marks a review record that did NOT produce a judgment: the
// run ended but left no readable verdict (missing/invalid review.json), or the
// verdict it wrote was unusable. Such a record keeps the attempt and the
// platform's diagnostic; it must never be read as the model's opinion about the
// assertion. An empty Kind on a record means a judgment — that includes every
// historical row, so old ledgers decode unchanged.
const ReviewKindAttempt = "attempt"

// Review is one independent review record on one fact. It is append-only: it
// says who looked, when, at which assertion version, with what verdict and
// notes. It never rewrites the fact — a review is evidence about a claim, not
// a state of the ledger row.
type Review struct {
	// ClaimVersion/ClaimHash are the assertion the verdict actually proved. An
	// asynchronous verifier carries the version it started with; if the claim
	// changed meanwhile the store refuses the stale verdict. A zero version on
	// input means a synchronous human verdict recorded under the store lock.
	ClaimVersion uint64 `json:"claim_version"`
	ClaimHash    string `json:"claim_hash"`
	ID           string `json:"id"`
	FactID       string `json:"fact_id"`
	// Kind is empty for a judgment record and ReviewKindAttempt for a record of
	// an attempt that produced no judgment. Readers that answer "what did the
	// review conclude" must skip attempts; the attempt's cause lives in
	// Diagnostic, not in Notes.
	Kind string `json:"kind,omitempty"`
	// Verdict is the judgment enum. On an attempt record it is only the store's
	// required placeholder (needs_evidence) and is NOT a conclusion; use
	// IsJudgment to decide whether it means anything.
	Verdict string `json:"verdict"` // pass|needs_evidence|reject
	// Notes is the reviewer's own text. Empty on a pass means the pass was
	// recorded without a stated basis — a gap to show, not a reason to invent.
	Notes string `json:"notes,omitempty"`
	// Diagnostic is platform-written text about the review itself: a missing or
	// invalid verdict file, or a refused integrity check. It is never presented
	// as the model's opinion and never replaces Notes.
	Diagnostic  string    `json:"diagnostic,omitempty"`
	VerifierRun string    `json:"verifier_run,omitempty"`
	CreatedAt   time.Time `json:"created_at"`
}

// IsJudgment reports whether the record states a conclusion. Historical rows
// (empty Kind) are judgments; a failed/absent verdict attempt is not.
func (r Review) IsJudgment() bool { return r.Kind != ReviewKindAttempt }

// Usage is the token accounting of one turn. Known=false means the harness did
// not report usage at all (do not print 0 as if it were measured); Missing counts
// model calls inside the turn that returned no usage.
type Usage struct {
	InputTokens       int  `json:"input_tokens,omitempty"`
	OutputTokens      int  `json:"output_tokens,omitempty"`
	CachedInputTokens int  `json:"cached_input_tokens,omitempty"`
	CacheWriteTokens  int  `json:"cache_write_tokens,omitempty"`
	TotalTokens       int  `json:"total_tokens,omitempty"`
	Requests          int  `json:"requests,omitempty"`
	Missing           int  `json:"missing,omitempty"`
	Known             bool `json:"known"`
}

// ReportedTokenTotal preserves the reported total when present and otherwise
// sums recorded input and output. Cache counters overlap those measurements.
func ReportedTokenTotal(total, input, output int) int {
	if total == 0 {
		return input + output
	}
	return total
}

// Handoff is a task handover snapshot: what a replacement model needs to
// continue without copying the old conversation. It is history/state, not an
// operator constraint and not a fact; the new session reads it as a brief.
type Handoff struct {
	ID      string `json:"id"`
	Version int    `json:"version"`

	FromRun        string `json:"from_run,omitempty"`
	FromProfile    string `json:"from_profile,omitempty"`
	FromGeneration int    `json:"from_generation,omitempty"`
	ToProfile      string `json:"to_profile,omitempty"`
	ToGeneration   int    `json:"to_generation,omitempty"`

	// Note is the caller's short account of what the next model should know.
	// It is history, not an executor constraint.
	Note string `json:"note,omitempty"`
	// Facts are confirmed/evidenced fact ids; Evidence are their case-relative
	// files. Attempts are prior run stop reasons, newest first.
	Facts             []string          `json:"facts,omitempty"`
	FactVersions      map[string]uint64 `json:"fact_versions,omitempty"`
	FactClaimVersions map[string]uint64 `json:"fact_claim_versions,omitempty"`
	Evidence          []string          `json:"evidence,omitempty"`
	Attempts          []string          `json:"attempts,omitempty"`
	Wait              *Wait             `json:"wait,omitempty"`
	CreatedAt         time.Time         `json:"created_at"`
}

// MaxRunWarnings bounds one run's diagnostic list. A run that keeps failing must
// not grow its warning banner for the life of the process: the console renders
// the whole list, the board quotes it and the next attempt's prompt carries it.
// Both writers — the API's appendRunWarning and the ledger's handoff merge —
// stop here, so this is the one number; do not restate it in either package.
const MaxRunWarnings = 20

// Session-health handoff triggers. They make a *recommendation* visible to the
// commander and the board; they never stop a run, cancel a turn or rotate a
// session on their own.
const (
	// HandoffCompactions is how many lossy compactions in one session make a
	// replacement session worth considering. Two compactions mean the early
	// reasoning and tool output have been discarded twice.
	HandoffCompactions = 2
	// HandoffDryEvalRounds is how many consecutive non-accepting eval verdicts
	// make a replacement session worth considering.
	HandoffDryEvalRounds = 2
)

// HandoffReasons are the recorded trigger names on Run.HandoffReasons. They are
// stable machine values, not display text: a reader counts them instead of
// re-deriving the threshold from counters that kept changing.
const (
	HandoffReasonCompactions   = "compactions"
	HandoffReasonDryEvalRounds = "dry_eval_rounds"
)

// AcceptanceStaleAfter is how long a live run may go without an acceptance
// verdict before the board suggests reviewing it. A run without an eval never
// produces one, so its clock starts at the run's start; this is a visibility
// line, not a policy that stops anything.
const AcceptanceStaleAfter = 30 * time.Minute

// Ingest status values. They describe the handoff settlement separately from the
// run's own outcome: a run can be done while its declared facts/evidence are
// still pending.
const (
	// IngestSettled means every parsed declaration was persisted and the
	// consumption cursor advanced: the next run reads only newer lines.
	IngestSettled = "settled"
	// IngestPartial means at least one parsed declaration could not be persisted;
	// the cursor stayed where it was so a replay can retry exactly that batch.
	IngestPartial = "partial"
	// IngestUnavailable means the handoff itself could not be read (or no run
	// row exists), so the ledger cannot even name what is pending.
	IngestUnavailable = "unavailable"
)

// PendingDeclaration locates one handoff line whose ledger write did not commit.
// DeclarationID is the writer's identity when it supplied one; Location is the
// byte span in .saker/facts.jsonl, so an operator can open the exact line
// without replaying the executor.
type PendingDeclaration struct {
	DeclarationID string   `json:"declaration_id,omitempty"`
	SourceRef     string   `json:"source_ref,omitempty"`
	Kind          string   `json:"kind,omitempty"`
	Title         string   `json:"title,omitempty"`
	Location      string   `json:"location,omitempty"`
	Reasons       []string `json:"reasons,omitempty"`
}

// IngestOutcome is the structured result of settling one run's handoff. It is
// persisted on the run row, so the console and the commander can tell "the run
// finished" apart from "its delivery was written" without reading the log.
type IngestOutcome struct {
	Status string `json:"status"`
	// Declared is the number of valid lines read, the same contract metric as
	// the run's declared_facts. Facts and Playbooks split it by destination.
	Declared  int `json:"declared"`
	Facts     int `json:"facts"`
	Playbooks int `json:"playbooks"`
	// Persisted* count the writes this settlement committed (an idempotent
	// replay of an already written row still counts as persisted).
	PersistedFacts     int `json:"persisted_facts"`
	PersistedEvidence  int `json:"persisted_evidence"`
	PersistedPlaybooks int `json:"persisted_playbooks"`
	// CursorBefore is the offset the batch started at; CursorAfter is the
	// committed offset (equal to CursorBefore when the batch is incomplete).
	CursorBefore int64 `json:"cursor_before"`
	CursorAfter  int64 `json:"cursor_after"`
	// Committed means the consumption cursor advanced past this batch. It is
	// false while any Pending declaration remains.
	Committed bool `json:"committed"`
	// Truncated/Bad mirror the handoff reader: the cap stopped before the tail,
	// or the named number of lines could not be parsed (those lines were
	// consumed and are not pending — they need a fresh declaration).
	Truncated bool `json:"truncated,omitempty"`
	Bad       int  `json:"bad,omitempty"`
	// Pending locates every declaration that kept the cursor from advancing.
	Pending []PendingDeclaration `json:"pending,omitempty"`
	// Reasons are batch-level failures that cannot be tied to one declaration
	// (handoff unreadable, cursor write failed, evidence harvest failed).
	Reasons []string `json:"reasons,omitempty"`
	// RecordedAt is when the settlement attempted the write.
	RecordedAt time.Time `json:"recorded_at"`
}

// Wait delivery status values. The result set moves through confirmable nodes;
// an interrupted dispatch is retried from the last confirmed node without
// redoing the external action that produced the result.
const (
	// WaitDeliveryReady means the satisfied wait's results are bound to the run
	// together with its creation, before any prompt is built.
	WaitDeliveryReady = "ready"
	// WaitDeliveryArchived means the turn's input (including the results) has
	// been archived at run.BriefPath.
	WaitDeliveryArchived = "archived"
	// WaitDeliveryReceived means the executor's session produced evidence that
	// it started the turn; the result no longer needs redelivery.
	WaitDeliveryReceived = "received"
)

// WaitDelivery is the durable hand-off of one satisfied wait into a run. The
// wait itself is consumed by the claim, so without this copy a crash between
// the claim commit and the executor receiving the prompt lost the results.
type WaitDelivery struct {
	Status string `json:"status"`
	// Wait is the consumed condition: results, mode, reason and (for an
	// operator handoff) the request/response. It is copied, not referenced, so
	// later ledger edits cannot change what this run was promised.
	Wait *Wait `json:"wait,omitempty"`
	// BriefPath is the archived prompt that carried the results; set when
	// Status is archived or received.
	BriefPath string `json:"brief_path,omitempty"`
	// ReadyAt/ArchivedAt/ReceivedAt are the observed delivery nodes. Nil means
	// that node was never confirmed.
	ReadyAt    *time.Time `json:"ready_at,omitempty"`
	ArchivedAt *time.Time `json:"archived_at,omitempty"`
	ReceivedAt *time.Time `json:"received_at,omitempty"`
}

// Settled reports whether the delivery has reached the executor.
func (d *WaitDelivery) Settled() bool {
	return d == nil || d.Status == WaitDeliveryReceived
}

// Brief archive states. They are recorded on the run itself, so an operator can
// tell an unarchived run from a half-written archive without consulting the log.
const (
	// BriefArchivePending means the file may exist but the ledger path was not
	// committed (the process stopped, or the run-row write failed). This is the
	// "file written, path not written back" state.
	BriefArchivePending = "pending"
	// BriefArchiveArchived means the file was written, hashed and its path
	// committed to the run in the same update.
	BriefArchiveArchived = "archived"
	// BriefArchiveWriteFailed means the archive file itself could not be written.
	BriefArchiveWriteFailed = "write_failed"
)

// BriefArchive is the outcome of archiving one run's dispatch text. Path is the
// stable case-relative reference to what the model was actually given; SHA256 is
// the digest of the redacted bytes, so a later reader can tell whether the file
// is still the one this run wrote.
type BriefArchive struct {
	Status string    `json:"status"`
	Path   string    `json:"path,omitempty"`
	SHA256 string    `json:"sha256,omitempty"`
	Bytes  int       `json:"bytes,omitempty"`
	Error  string    `json:"error,omitempty"`
	At     time.Time `json:"at,omitempty"`
}

// EvalStop is the evaluator stop line's decision for one run. It is written
// when the control plane ends a continuation loop (docs/01 §4): the run row
// says why the loop stopped, with the cumulative counters that decided it, so a
// later reader does not have to replay the journal. A run without an eval stop
// leaves the field nil.
type EvalStop struct {
	// Cause is the structured cause: eval_no_progress (K judged rounds without
	// new acceptance evidence), eval_budget (cumulative round/wall-clock/token
	// ceiling used up) or eval_failed (the evaluator reported eval_error).
	Cause  string `json:"cause"`
	Reason string `json:"reason"`
	// Rounds is the cumulative number of eval rounds the control plane observed
	// in this run. It never rewinds when the harness numbers a new round from 1.
	Rounds int `json:"rounds"`
	// DryRounds is how many consecutive judged rounds added no acceptance
	// evidence at the moment of the stop.
	DryRounds int `json:"dry_rounds"`
	// RoundCap is the hard ceiling that applied (the intent's eval_rounds
	// number, lowered by the harness's reported max_rounds). 0 means no stated
	// ceiling.
	RoundCap int `json:"round_cap,omitempty"`
	// Tokens / ElapsedMs are the cumulative run totals the stop line measured;
	// 0 tokens means the harness did not report usage, not a measured zero.
	Tokens    int   `json:"tokens,omitempty"`
	ElapsedMs int64 `json:"elapsed_ms,omitempty"`
	// UnmeasuredRounds counts judged rounds whose acceptance evidence could not
	// be read completely (a legacy run declaring through .saker/facts.jsonl,
	// whose rows reach the ledger only at settlement). Such rounds never counted
	// as dry, and saying so keeps "no evidence" from looking measured.
	UnmeasuredRounds int `json:"unmeasured_rounds,omitempty"`
	// UnjudgedRounds counts eval_end events that carried no structured verdict
	// (an old/plain status event without EvalDetail). They are neither failed
	// nor dry: only the cumulative round ceiling and a later eval_start decide
	// whether another round may run.
	UnjudgedRounds int       `json:"unjudged_rounds,omitempty"`
	At             time.Time `json:"at"`
}

// Run is one executor invocation for one intent.
type Run struct {
	// Creation-time settings and session observations are independent. Model
	// remains the compatibility display field for older clients.
	ConfiguredModel      string `json:"configured_model,omitempty"`
	SessionModel         string `json:"session_model,omitempty"`
	ControllerRevision   string `json:"controller_revision,omitempty"`
	ControllerBuildState string `json:"controller_build_state,omitempty"`
	NativeSubagentCalls  int    `json:"native_subagent_calls,omitempty"`
	// NativeSubagentActive is history from before actual session state was
	// observed: it counted subagent tool calls without results. New runs do not
	// update it; readers should prefer SessionActivity and fall back to this
	// only for old rows.
	NativeSubagentActive     int             `json:"native_subagent_active,omitempty"`
	OpenToolCalls            map[string]bool `json:"open_tool_calls,omitempty"`
	HarnessTurnEnded         bool            `json:"harness_turn_ended,omitempty"`
	NativeSubagentDurationMS int64           `json:"native_subagent_duration_ms,omitempty"`
	// SessionActivity is the observed state of this run's subagent sessions:
	// active (a child turn is open), ended (every observed child finished), or
	// unknown (a delegation was reported but no child session is observable).
	// Empty means the run never delegated. The watchdog, console and journal all
	// use this value instead of inferring an active count from tool calls.
	SessionActivity string    `json:"session_activity,omitempty"`
	CommanderRound  int       `json:"commander_round,omitempty"`
	NoteRead        *NoteRef  `json:"note_read,omitempty"`
	NoteWrites      []NoteRef `json:"note_writes,omitempty"`
	// Queue time is distinct from execution; nil means it was not measured.
	QueuedAt           *time.Time `json:"queued_at,omitempty"`
	ExecutionStartedAt *time.Time `json:"execution_started_at,omitempty"`
	QueueMS            *int64     `json:"queue_ms,omitempty"`
	ExecutionMS        *int64     `json:"execution_ms,omitempty"`
	// ContextFactVersions records the record revisions of the intent's explicit
	// references/pins at the moment this run's input was frozen. It is not an
	// assertion-version map and does not cover every fact the turn later reads
	// through tools: a later change is resolved against the fact history, not
	// written back here.
	ContextFactVersions map[string]uint64 `json:"context_fact_versions,omitempty"`
	// PremiseClaimVersions records the assertion versions of the required
	// premises, so a reviewer or the operator can tell whether the conclusion
	// was based on the claim that still stands.
	PremiseClaimVersions map[string]uint64 `json:"premise_claim_versions,omitempty"`
	// ResourceRefs names the registered execution-site resources this run
	// referenced (browser/action/wait/session projections). It is a reference
	// list, not ownership: the resource's live state and holder are read from
	// its own owner record.
	ResourceRefs        []string          `json:"resource_refs,omitempty"`
	InstructionVersions map[string]uint64 `json:"instruction_versions,omitempty"`
	InstructionNotices  map[string]uint64 `json:"instruction_notices,omitempty"`
	InstructionAcks     map[string]uint64 `json:"instruction_acks,omitempty"`
	DeclarationStart    *int64            `json:"declaration_start,omitempty"`
	PremiseVersions     map[string]uint64 `json:"premise_versions,omitempty"`
	CleanupPhase        string            `json:"cleanup_phase,omitempty"`
	ID                  string            `json:"id"`
	IntentID            string            `json:"intent_id"`
	// Node is the execution location that actually ran (not the one requested):
	// a vanished node must be visible in the ledger, not silently substituted.
	Node string `json:"node"`
	// Purpose is "" for an intent run, "verifier" for a review, "report" for a
	// report draft. It used to be encoded in Node, which stopped being true once
	// there was more than one node.
	Purpose string `json:"purpose,omitempty"`
	// Profile/ResolvedProfile/Tier/ProfileSource are read-only history from the
	// retired model-profile layer: they let old ledger rows keep saying which
	// binding ran. New runs never write them (the external gateway owns routing),
	// and a run without one simply omits the field.
	Profile         string `json:"profile,omitempty"`
	ResolvedProfile string `json:"resolved_profile,omitempty"`
	Tier            string `json:"tier,omitempty"`
	Provider        string `json:"provider,omitempty"`
	Model           string `json:"model,omitempty"`
	ProfileSource   string `json:"profile_source,omitempty"`
	// Usage records provider token observations. The ledger counts tokens only:
	// it has no price or cost field, and a row that carries the retired keys in
	// JSON keeps them out of the model as unknown fields.
	Usage Usage `json:"usage,omitempty"`
	// UsageSource says whether Usage is the harness's final turn summary
	// (turn_final) or the per-call subtotal observed before the turn ended
	// (observed_calls). Empty is a row from before the distinction existed, not
	// a claim that the total is final.
	UsageSource string `json:"usage_source,omitempty"`
	// EvalModelHash / EvalRounds / EvalMaxRounds attribute the harness goal
	// evaluator that ran inside this turn. Its tokens are already included in
	// Usage/ChildUsage exactly once; these fields name the route and round, not
	// an additional amount. 0/empty means the turn was not evaluated or the
	// harness did not report it.
	EvalModelHash uint64 `json:"eval_model_hash,omitempty"`
	EvalRounds    int    `json:"eval_rounds,omitempty"`
	EvalMaxRounds int    `json:"eval_max_rounds,omitempty"`
	// EvalPass / EvalReason carry the last evaluator verdict this run received,
	// so a reader can tell "still working" from "the executor stopped and the
	// evaluator asked for another round" without re-parsing the run log's status
	// text. EvalPass is a pointer because a run without a verdict (no eval, or
	// the harness never reported eval_end) is not "failed": nil means no verdict,
	// and omitempty keeps that absence out of the JSON.
	EvalPass   *bool  `json:"eval_pass,omitempty"`
	EvalReason string `json:"eval_reason,omitempty"`
	// EvalStop records the control plane's evaluator stop line when it ended
	// this run's continuation loop (no new acceptance evidence for K rounds, a
	// cumulative eval budget, or eval_error). Nil means the loop was not
	// stopped by the control plane: the run either had no evaluator, passed, or
	// ended for its own reason.
	EvalStop *EvalStop `json:"eval_stop,omitempty"`
	// HandoffFrom / HandoffVersion record that this run started as a replacement
	// session after a handoff, and which snapshot it consumed.
	HandoffFrom    string `json:"handoff_from,omitempty"`
	HandoffVersion int    `json:"handoff_version,omitempty"`
	// Generation is the intent's claim count at this run (matches the participant
	// token generation); a later replacement session increments it.
	Generation int `json:"generation,omitempty"`
	// IntentVersion is the pre-dispatch plan-text version (Intent.EditVersion)
	// this run was dispatched with. It is stamped in the same claim transaction
	// as the run row, so an edit racing a dispatch cannot leave a run claiming a
	// version it never read. 0 means the intent was dispatched unedited; the
	// field is always present so "v0" is not confused with "not recorded".
	IntentVersion uint64     `json:"intent_version"`
	Status        string     `json:"status"` // running|done|failed|canceled
	StartedAt     time.Time  `json:"started_at"`
	EndedAt       *time.Time `json:"ended_at,omitempty"`
	ExitReason    string     `json:"exit_reason,omitempty"`
	// CancelCause is structured only when Status is canceled: steer / retry /
	// park / restart / watchdog / operator / worker_kill / pause /
	// review_pause. Empty for old rows.
	CancelCause string `json:"cancel_cause,omitempty"`
	Events      int    `json:"events"`
	// SessionID is the native harness identity, independent of this run ID.
	SessionID string `json:"session_id,omitempty"`
	// SessionURL / SessionAgent / SessionTurn / SessionCursor are the durable
	// trajectory locator for that native session: which host owned it, which
	// agent served it, the last turn and the committed delivery cursor. The case
	// file (.saker/aop-session.json) is now the transport-local cache; it can be
	// rehydrated from these fields after a restart or a lost case directory. A
	// new run on the same direction overwrites them, which is the rotation rule.
	SessionURL    string `json:"session_url,omitempty"`
	SessionAgent  string `json:"session_agent,omitempty"`
	SessionTurn   string `json:"session_turn,omitempty"`
	SessionCursor string `json:"session_cursor,omitempty"`
	// ToolFailures counts structured failed tool results, never prose matches.
	ToolFailures int `json:"tool_failures,omitempty"`
	// ObservedResults counts the run's own tool results (successful or failed).
	// A denied/blocked result is still an observation: it is exactly the
	// dead-end a note records. The watchdog compares it with LastFactAt to tell
	// "this run saw things" from "this run wrote them down".
	ObservedResults int `json:"observed_results,omitempty"`
	// FirstObservationAt is when the first tool result of the current
	// unledgered stretch was seen. It is the clock the ledger-lag hint uses when
	// no fact exists yet; LastFactAt restarts the stretch.
	FirstObservationAt *time.Time `json:"first_observation_at,omitempty"`
	// LastFactAt is the ledger creation time of the newest fact this run
	// declared. It is the write time (created_at), never the writer-supplied
	// observed_at: a late declaration can backfill the observed time, but the
	// fact still arrived only now.
	LastFactAt *time.Time `json:"last_fact_at,omitempty"`
	// LedgerNudgeAt is when the control plane last asked this run to ledger its
	// confirmed observations. One hint per unledgered stretch: a fact written
	// after it reopens the comparison, so the next stretch can earn one more.
	LedgerNudgeAt *time.Time `json:"ledger_nudge_at,omitempty"`
	// LastAcceptanceAt is the newest acceptance signal observed for this run:
	// an eval_end verdict (pass or fail) or acceptance evidence the run
	// contributed (today, a goal receipt). It is a pulse, not proof; it is the
	// ledger creation time, never the writer-supplied observed_at. Nil means no
	// signal was observed.
	LastAcceptanceAt *time.Time `json:"last_acceptance_at,omitempty"`
	// LastEventAt is a live pulse, not bookkeeping history: it is touched in
	// memory as events arrive so the board can tell a thinking run from a dead
	// one. The authoritative Events count is written when the run settles.
	LastEventAt *time.Time `json:"last_event_at,omitempty"`
	// LastTurnStartedAt is when the control plane saw this run's last
	// turn_started event. A failed run uses it to decide which messages were
	// delivered after the last turn began and may therefore not have been
	// drained/read yet (accepted messages UpdatedAt >= this time). Zero means the run
	// never started a turn: nothing it carried could have been read.
	LastTurnStartedAt *time.Time `json:"last_turn_started_at,omitempty"`
	DeclaredFacts     int        `json:"declared_facts"`
	// Ingest is the structured settlement of this run's handoff. A nil value is
	// a run from before this field existed (or a purpose run with no handoff),
	// not a claim that nothing was declared.
	Ingest *IngestOutcome `json:"ingest,omitempty"`
	// WaitDelivery is the satisfied wait this run was started to carry. It is
	// written in the same claim transaction as the run row and advances through
	// ready -> archived -> received, so a crash before the executor saw the
	// prompt can redeliver exactly this result.
	WaitDelivery *WaitDelivery `json:"wait_delivery,omitempty"`
	// StopReason is the harness's own verdict on the turn (completed / canceled
	// / error). It sits next to the exit code because a harness can exit 0 after
	// a failed turn (docs/11-protocol.md).
	StopReason string `json:"stop_reason,omitempty"`
	// FailureClass is how the run died, recorded by the side that saw it die:
	// transport (the link broke), intentional (the host closed on purpose),
	// unknown (stream ended with no reason). It answers "was this the link?"
	// from what happened, not from words found in the error text.
	FailureClass string `json:"failure_class,omitempty"`
	// AutoResumeAttempt counts the transport self-heal restarts of this
	// direction in the current episode (0 = none). The console reads it to say
	// "the link dropped, rerun #N" instead of showing a bare failure.
	AutoResumeAttempt int `json:"auto_resume_attempt,omitempty"`
	// LastState is the last harness status payload (compaction, context
	// budget). It is diagnostic, not a ledger fact.
	LastState string `json:"last_state,omitempty"`
	// Compacted records that the harness compressed this run's session context
	// during the turn. Compaction is lossy, so a later continue treats the
	// session's memory as clipped and leans on `.saker/worker-note.md` and facts.
	Compacted bool `json:"compacted,omitempty"`
	// Compactions is how many completed harness context compactions this
	// session has seen through this run. It is a session-health counter, not a
	// per-run event count: a continuation inherits the previous run's value and
	// adds its own typed compact_end events, because the same lossy session is
	// still the thing doing the work. 0 means none was observed (an old row, or
	// a harness that reports only the Compacted boolean).
	Compactions int `json:"compactions,omitempty"`
	// LastCompactionAt is when the newest of those compactions completed. Nil
	// means none was reported.
	LastCompactionAt *time.Time `json:"last_compaction_at,omitempty"`
	// DryEvalRounds counts consecutive eval_end verdicts that did not accept,
	// since the last accepting verdict (or the start of this session). It is
	// what "the harness evaluator asked for another round" looks like from the
	// ledger; a passing verdict resets it, and 0 means no dry round. Only typed
	// eval verdicts count: eval_start / eval_error carry none and are not
	// judgements.
	DryEvalRounds int `json:"dry_eval_rounds,omitempty"`
	// HandoffRecommended records that this session crossed a session-health
	// threshold where a replacement session is worth considering
	// (Compactions >= HandoffCompactions or DryEvalRounds >=
	// HandoffDryEvalRounds). It is a recorded recommendation for the commander,
	// not an action: nothing rotates, cancels or stops the run because of it.
	HandoffRecommended bool `json:"handoff_recommended,omitempty"`
	// HandoffReasons names the triggers behind HandoffRecommended, so a later
	// reader does not have to re-derive them from counters that kept changing.
	HandoffReasons []string `json:"handoff_reasons,omitempty"`
	// LastEventKind / LastEventTool / LastEventText are the most recent
	// meaningful executor event, touched in memory as events arrive. They are
	// the board's one-line glance ("it is calling bash, not stuck"); the whole
	// tail is the run_events read tool. Usage/delta events do not overwrite
	// them: "still alive" is not "doing something" (D57).
	LastEventKind string `json:"last_event_kind,omitempty"`
	LastEventTool string `json:"last_event_tool,omitempty"`
	LastEventText string `json:"last_event_text,omitempty"`
	// Warnings are non-fatal handoff problems the control plane noticed while
	// settling the run — a declared evidence path that is out of bounds or does
	// not exist, for example. They are operator diagnostics and the next
	// round's hint; they never change the run's outcome, they are deduped and
	// capped, and old rows simply have none (omitempty). They do not replace
	// the run event log: each one is also a `warning` event there.
	Warnings []string `json:"warnings,omitempty"`
	// Infos are non-fatal handoff notes the control plane noticed while settling
	// the run and deliberately does not count as warnings: today, a declaration
	// the writer corrected by re-declaring the same identity in the same batch.
	// They are still shown on the run, but they neither enter the board's
	// handoff_warnings nor the next round's "previous handoff problems" section.
	Infos []string `json:"infos,omitempty"`
	// WarningsDismissed records the operator's "ignore" on a finished run's
	// non-fatal handoff warnings. The rows stay in the ledger and the run detail
	// can still show them; the board's handoff_warnings and the status-page count
	// skip them. A dismissed row is not rewritten: the original diagnostics
	// remain auditable.
	WarningsDismissed bool `json:"warnings_dismissed,omitempty"`
	Tokens            int  `json:"tokens,omitempty"`
	// ContextTokens is the model's context size after the last call, touched in
	// memory while the run is live and written when it settles. ContextWindow
	// is the budget it is measured against, captured when the run starts.
	ContextTokens int `json:"context_tokens,omitempty"`
	// FinalContextTokens is the last context size the harness itself reported in
	// the turn (usage.detail.context_tokens / turn_ended.context_tokens). After
	// a harness compaction it is the post-compaction size while ContextTokens
	// keeps the pre-compaction peak; a continuation must budget against this
	// number because it is what the harness session still holds. 0 means the
	// harness did not report one (unknown, not an empty session).
	FinalContextTokens int `json:"final_context_tokens,omitempty"`
	// HandoffDone is the commander pressure cycle's state at the end of this
	// round: the note has already been rewritten by a verified handoff and the
	// session must keep working until the harness compacts. It is persisted
	// because the in-memory decider flag dies with the process: seeding the
	// peak of a session whose cycle already closed made the first round after a
	// restart a spurious handoff round, and a handoff round dispatches nothing
	// (D80). A continuation round records the flag it inherited; a rotation or
	// a compaction round records false because both start a new cycle.
	HandoffDone   bool   `json:"handoff_done,omitempty"`
	ContextWindow int    `json:"context_window,omitempty"`
	LogPath       string `json:"log_path,omitempty"`
	// BriefPath is the archived snapshot of the dispatch prompt, relative to the
	// case root (`<case>/.saker/briefs/<runID>.md`). Every run that dispatches
	// text to a model writes one — a fresh dispatch, a resume/wake, a steer
	// continuation and a handoff run alike — because "what did this run actually
	// read" is the only evidence a later reader can trust, and a handoff is now
	// refused when the run it replaces has none. Old rows have none (omitempty).
	// Known credentials are redacted before the file is written.
	BriefPath string `json:"brief_path,omitempty"`
	// BriefArchive records how that archive was written. A nil value is a run
	// from before this state existed; an explicit state keeps "file written but
	// the ledger path was not committed" distinguishable from "the file write
	// failed", instead of both looking like a run with no archive.
	BriefArchive *BriefArchive `json:"brief_archive,omitempty"`
	// ContinuedFrom is the run this one continues (a steer), "" for a fresh
	// dispatch. Two runs on one intent are otherwise indistinguishable from two
	// independent attempts in the ledger (D42).
	ContinuedFrom         string                 `json:"continued_from,omitempty"`
	AutoRedispatchedFrom  string                 `json:"auto_redispatched_from,omitempty"`
	RedispatchDisposition *RedispatchDisposition `json:"redispatch_disposition,omitempty"`
	// LiveObservation is a transient console projection of the current run.
	LiveObservation *RunObservation `json:"live_observation,omitempty"`
	// Observation is the durable projection of this run's subagent sessions.
	// A nil value means there is no recorded per-session projection.
	Observation *RunObservation `json:"observation,omitempty"`
	// ChildUsage is the subagent subtotal already included in Tokens/Usage. It
	// is nil for runs that predate the split; Usage.Known stays the parent's
	// coverage and is never flipped by a child.
	ChildUsage *ChildUsage `json:"child_usage,omitempty"`
}

// RedispatchDisposition is why an automatically redispatched run replaced the
// previous one.
type RedispatchDisposition struct {
	State  string `json:"state"`
	Reason string `json:"reason"`
}

// RunObservation is the durable projection of one run's subagent sessions. It
// is separate from the business settlement: the parent turn settles when it
// ends, and a late child terminal is folded in later without changing the run's
// status.
//
// The journal of the run is the authority for the late events (each backfilled
// line carries its ObservationCursor). This value is the cached projection the
// console and the usage roll-up read; after a crash it is rebuilt by replaying
// the journal from SettledChildUsage.
type RunObservation struct {
	// Cursor is the parent timeline's delivery cursor after the last applied
	// event. An event is applied only after its journal line was written, so
	// cursor and projection cannot drift past the on-disk record.
	Cursor string `json:"cursor,omitempty"`
	// ToolCalls are the parent tool-call ids the settled turn saw. A late
	// SessionStarted is accepted only when it names one of them.
	ToolCalls []string `json:"tool_calls,omitempty"`
	// Children is the per-session record, keyed by the child's session id.
	Children map[string]ObservedChild `json:"children,omitempty"`
	// Applied lists the event identities already folded in, so a replay of the
	// same page does not add the same usage twice.
	Applied []string `json:"applied,omitempty"`
	// ChildUsage is the current child subtotal; SettledChildUsage is what the
	// run row already included at settle. Their difference is the backfill.
	ChildUsage        ChildUsage `json:"child_usage"`
	SettledChildUsage ChildUsage `json:"settled_child_usage"`
	// SettledTokens / SettledUsage are the run row's values at settlement. The
	// observer republishes them plus the delta, so replay is absolute rather
	// than additive and cannot compound.
	SettledTokens int   `json:"settled_tokens"`
	SettledUsage  Usage `json:"settled_usage"`
	// SettledEvents is the run's event count at settlement; BackfilledEvents
	// counts the late child events journaled afterwards.
	SettledEvents    int `json:"settled_events,omitempty"`
	BackfilledEvents int `json:"backfilled_events,omitempty"`
	// Complete means every observed child is terminal and the timeline was
	// drained. Stopped records why an incomplete projection ended (idle window,
	// host unreachable); it is a gap, never a guessed terminal.
	Complete      bool       `json:"complete,omitempty"`
	Stopped       string     `json:"stopped,omitempty"`
	StartedAt     time.Time  `json:"started_at"`
	LastAppliedAt *time.Time `json:"last_applied_at,omitempty"`
}

// ObservedChild is one subagent session in the run's durable projection.
type ObservedChild struct {
	SessionID        string     `json:"session_id"`
	ParentToolCallID string     `json:"parent_tool_call_id,omitempty"`
	RunMode          string     `json:"run_mode,omitempty"`
	ContextMode      string     `json:"context_mode,omitempty"`
	Ended            bool       `json:"ended,omitempty"`
	Closed           bool       `json:"closed,omitempty"`
	Usage            ChildUsage `json:"usage"`
	// Turns is keyed by turn id and generation, so a reused id stays a distinct
	// execution instead of overwriting the earlier total.
	Turns []ObservedTurn `json:"turns,omitempty"`
}

// ObservedTurn is one turn of an observed child.
type ObservedTurn struct {
	ID         string     `json:"id"`
	Generation int        `json:"generation,omitempty"`
	Ended      bool       `json:"ended,omitempty"`
	Usage      ChildUsage `json:"usage"`
}

// ChildUsage is a subagent token subtotal. The run row keeps its own Known flag
// as the parent session's coverage; this value carries the children's coverage
// separately.
type ChildUsage struct {
	Tokens            int  `json:"tokens,omitempty"`
	InputTokens       int  `json:"input_tokens,omitempty"`
	OutputTokens      int  `json:"output_tokens,omitempty"`
	CachedInputTokens int  `json:"cached_input_tokens,omitempty"`
	CacheWriteTokens  int  `json:"cache_write_tokens,omitempty"`
	UsageRequests     int  `json:"usage_requests,omitempty"`
	UsageMissing      int  `json:"usage_missing,omitempty"`
	UsageKnown        bool `json:"usage_known,omitempty"`
}
