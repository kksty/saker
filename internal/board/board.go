// Package board builds the decider's fixed-shape view of the engagement.
//
// The board's output is bounded: counts plus a bounded top-N. Depth comes
// from explicit queries (see /api/facts, /api/evidence), never from stuffing
// the whole graph into a prompt. This is what replaces Tessera's hot/cold
// projection budgets.
package board

import (
	"fmt"
	"net"
	"sort"
	"strings"
	"time"

	"github.com/kksty/saker/internal/coverage"
	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/store"
)

type View struct {
	ContentHash string `json:"-"`
	// Supervision retains all live intent pulses before the presentation top-N.
	Supervision []RunPulse `json:"-"`
	GeneratedAt time.Time  `json:"generated_at"`
	// Revision is the ledger's durable-write counter. It is not part of the
	// console's board (json:"-"), only of the wake-up digest: counts cannot see
	// a fact's title/doc/summary being rewritten, or a row edited after it fell
	// out of the top-N, so the digest asks the store "has anything been written"
	// instead of inferring it from the shape (D79). See store.Revision.
	Revision uint64    `json:"-"`
	Intents  Counts    `json:"intents"`
	Facts    FactStats `json:"facts"`
	Evidence int       `json:"evidence"`
	Runs     RunCounts `json:"runs"`
	Goals    GoalStats `json:"goals"`
	Open     []Item    `json:"open_intents"`
	// Stopped are pending directions that carry stop fields: someone stopped
	// them, or their last run failed. They stay visible (the work still
	// exists) but the scheduler skips them until an explicit run/retry/
	// continue clears the stop.
	Stopped []Item `json:"stopped_intents,omitempty"`
	// Waiting are directions whose turn yielded for an external result or a
	// human action. They are not
	// in Open (nothing should dispatch them) but the commander still needs to
	// see what the project is blocked on.
	Waiting []Item `json:"waiting_intents,omitempty"`
	Running []Item `json:"running_intents"`
	// RunAttention is the live "consider replacing or closing out this run"
	// note for runs whose session crossed a health threshold. One row per
	// triggered run; it is visible material for the commander, never an
	// automatic stop or rotation.
	RunAttention []RunAttention `json:"run_attention,omitempty"`
	// RecentFindings and RecentNotes split the old mixed recent_facts list: a
	// project with hundreds of notes used to push its findings out of the top
	// 20 the prompt shows. Findings carry a clipped summary; notes keep only
	// title and result polarity.
	RecentFindings []Item `json:"recent_findings"`
	RecentNotes    []Item `json:"recent_notes"`
	// Done is titles only: the decider needs to know what has already been
	// covered, not the details of it.
	Done []string `json:"done_intents"`
	// Frontier is the graph as memory: each open direction names the facts it is
	// built on and which of them no longer stand. Blocked_on is an annotation
	// for the decider's judgement, not a dispatch refusal.
	Frontier []FrontierItem `json:"frontier,omitempty"`
	// Ports is what the ledger observed: which hosts hold a service fact on a
	// given port. It is an aggregate, not a family judgment — two hosts on the
	// same port are not necessarily one product, and one product may sit on
	// several ports. Deciding that is the decider's job, from facts (D54).
	Ports []PortGroup `json:"ports,omitempty"`
	// Coverage is the known-host map: which hosts the ledger has seen, how many
	// services, when, and whether any open/running direction mentions them. It
	// is derived from facts, not from the scope text: the program does not
	// parse scope (D59), it only shows what was actually observed.
	Coverage []CoverageItem `json:"coverage,omitempty"`
	// CoverageSummary counts the ledger-derived scope cells: how many were
	// tested (a result plus evidence) and how many were only discovered.
	// Nil on an empty ledger, so the existing board JSON is unchanged there.
	CoverageSummary *CoverageSummary `json:"coverage_summary,omitempty"`
	// CoverageBlindSpots is the bounded glance at the discovered-but-untested
	// cells. It carries labels and the supporting fact id, never prose. The
	// full list is read on demand through /api/coverage.
	CoverageBlindSpots []CoverageBlindSpot `json:"coverage_blind_spots,omitempty"`
	// Coordination is the cross-direction occupancy view: which recorded entities
	// several running directions are on, and which completed external actions
	// changed an entity without a fact recording the new state. It is read-only:
	// no lease, no gate, no dispatch refusal. See coordination.go.
	Coordination *Coordination `json:"coordination,omitempty"`
	// Playbooks is the size of the project's knowledge table, never its text.
	// It is not a fact count: a playbook is not a finding, is never verified
	// and never enters a report (D70). Candidates are shown because the
	// commander is the only one who can dedupe or promote them.
	Playbooks PlaybookStats `json:"playbooks"`
	// Redispatch counts starts beyond a direction's first attempt: retries,
	// wake/steer resumes and post-handoff generations. It is "the taskbook was
	// sent again" made observable, and unlike a bare run count it does not
	// inflate on purpose runs (verifier/report), which never claim an intent.
	Redispatch RedispatchStats `json:"redispatch"`
	// Progress is the last counted decision round's three counters. It is a
	// pointer so a ledger that has not run a decision round yet omits it
	// instead of claiming three zeros. Activity is motion, Knowledge is new
	// shared memory (dead ends included), Acceptance is new acceptance evidence;
	// only Acceptance can end a dry episode. All three come from the ledger's
	// write order (created_at), never from a backfillable observed_at.
	Progress *ProgressStats `json:"progress,omitempty"`
	// IngestPending lists recent intent runs whose handoff settlement did not
	// commit. It is separate from the run's own outcome: a done run can still
	// owe facts/evidence, and the operator needs the declaration IDs and byte
	// spans to repair the batch without rerunning the executor.
	IngestPending []IngestPendingItem `json:"ingest_pending,omitempty"`
	// PromptDigest is set only on the commander round prompt's copy of the view
	// (ForPrompt). It labels the lists above as bounded top-N digests and gives
	// the complete enumeration entries, so a model cannot read a 20-row list as
	// the whole ledger. Build leaves it nil: the API/console board keeps its
	// exact existing shape.
	PromptDigest *PromptDigest `json:"prompt_digest,omitempty"`
	// Capacity is the project's live concurrency reading. The API handler fills
	// it from the same accessor admission uses; Build leaves it nil because the
	// ledger alone cannot answer "is another run admissible". Limit 0 means
	// uncapped, and then Free is absent instead of invented.
	Capacity *Capacity `json:"capacity,omitempty"`
}

// Capacity is one reading of the project's intent slots.
type Capacity struct {
	Limit   int  `json:"limit"`
	Running int  `json:"running"`
	Free    *int `json:"free,omitempty"`
}

// CapacityOf builds the board view from the running/limit pair admission
// compares. A cap lowered below the live count reports 0 free, never a
// negative slot.
func CapacityOf(running, limit int) *Capacity {
	c := &Capacity{Limit: limit, Running: running}
	if limit > 0 {
		free := limit - running
		if free < 0 {
			free = 0
		}
		c.Free = &free
	}
	return c
}

// IngestPendingItem is one run with an incomplete handoff settlement.
type IngestPendingItem struct {
	Run      string    `json:"run"`
	IntentID string    `json:"intent_id,omitempty"`
	At       time.Time `json:"at"`
	// Status is settled/partial/unavailable from the run's own settlement.
	Status string `json:"status"`
	// Persisted/Declared count declarations (facts + playbooks), not evidence
	// objects: the board's X/Y must not exceed 1:1 because one fact preserved
	// two files.
	// Persisted is the number of persisted declarations; Pending locates the rest.
	Persisted int                        `json:"persisted"`
	Declared  int                        `json:"declared"`
	Pending   []model.PendingDeclaration `json:"pending,omitempty"`
	Reasons   []string                   `json:"reasons,omitempty"`
}

// RedispatchStats is how much re-dispatch a project has paid for. Directions
// counts intents that needed at least one re-dispatch; Total sums the extra
// attempts across them (Attempts-1, since the first attempt is not a resend).
type RedispatchStats struct {
	Total      int `json:"total"`
	Directions int `json:"directions"`
}

// ProgressStats is the three-counter reading of the last counted decision
// round. It exists because "there is motion" and "there is progress" used to be
// the same board number: a run retrying the same dead end, or writing one
// "卡点 note", looked as productive as one producing acceptance evidence
// (b-02, 2026-11-24).
type ProgressStats struct {
	Activity   int        `json:"activity"`
	Knowledge  int        `json:"knowledge"`
	Acceptance int        `json:"acceptance"`
	At         *time.Time `json:"at,omitempty"`
}

// PlaybookStats is how much reusable knowledge the project has accumulated.
// Confirmed counts the derived label (sources verified and evidenced), not the
// writer's declaration, so it always matches the playbook list's rows.
type PlaybookStats struct {
	Archived   int `json:"archived,omitempty"`
	Total      int `json:"total"`
	Confirmed  int `json:"confirmed"`
	Candidates int `json:"candidates"`
	Retired    int `json:"retired,omitempty"`
}

// FrontierItem is one open direction plus how its mounted facts stand.
type FrontierItem struct {
	ID    string `json:"id"`
	Title string `json:"title"`
	// CreatedBy is the participant that registered the direction. A commander can
	// tell an executor-registered pending direction from its own/operator-created
	// one without retaining a separate intent query. It is attribution only.
	CreatedBy string `json:"created_by_participant_id,omitempty"`
	// Status is pending: the frontier is the queued working view, and a
	// direction carrying stop fields is shown with Ready false — it needs an
	// explicit run/retry, not the auto-dispatcher.
	Status string `json:"status,omitempty"`
	// Ready only says the direction itself can start: it carries no stop
	// fields. It says nothing about the facts the direction is built on;
	// Blocked_on names those, and dispatch does not refuse on them.
	Ready   bool     `json:"ready"`
	Blocked []string `json:"blocked_on,omitempty"`
	// Prerequisites is how many from_fact_ids the direction names. NoPremise
	// marks a direction that mounts no fact: mounting is no condition for
	// registering or starting one, and the graph simply has no edge to it. It
	// is shown so a reader sees that instead of discovering it later.
	Prerequisites int  `json:"prerequisites"`
	NoPremise     bool `json:"no_premise,omitempty"`
	// PremiseChanged lists premises whose claim version differs from the
	// snapshot taken when the direction was created. It is a judgement input
	// ("re-read that fact before relying on it"), never an automatic block.
	PremiseChanged []string `json:"premise_changed,omitempty"`
	// PremiseOutOfScope lists mounted facts whose recorded entity belongs to a
	// different target than this direction. It is a hint ("analogy only, not
	// this target's evidence"), never a dispatch refusal: the direction still
	// runs, and the reader decides whether the premise actually helps.
	PremiseOutOfScope []string `json:"premise_out_of_scope,omitempty"`
	// Descendants is the number of open descendant directions. It makes a
	// parent direction's real weight visible without pulling the whole tree.
	// LastStop and Declared summarise the previous attempt: what the harness
	// said (completed / canceled / error) and how many facts it declared. They
	// are what the evidence ladder keys on — not the attempt count.
	LastStop string `json:"last_stop,omitempty"`
	Declared int    `json:"last_declared,omitempty"`
	// EvalPass / EvalReason / EvalRounds are the latest run's evaluator verdict.
	// LastStop only says how the harness turn ended (completed / canceled /
	// error); an evaluator that judged the work unfinished is a different
	// statement, and hiding it left directions that still had a way forward
	// reading as completed. A run without a verdict keeps all three absent:
	// EvalPass is a pointer so "no judgement" never reads as "not passed".
	EvalPass   *bool  `json:"eval_pass,omitempty"`
	EvalReason string `json:"eval_reason,omitempty"`
	EvalRounds int    `json:"eval_rounds,omitempty"`
}

// PortGroup is one port and the hosts that have an observed service fact on
// it. Members are the service titles of those observed facts. Withdrawn rows
// and rows whose claim form does not count as an observation (an empty form, a
// hypothesis, or a generalization that is not enumerated) are absent; the
// facts counters still count all active records.
type PortGroup struct {
	Port    string   `json:"port"`
	Hosts   []string `json:"hosts"`
	Members []string `json:"members"`
}

// CoverageItem is one host with an observed service or host fact. Open/Running
// are derived from intent text mentioning the host, not from a target
// assignment: the program does not decide what a run is aimed at (D58/D59).
type CoverageItem struct {
	Host     string `json:"host"`
	Services int    `json:"services,omitempty"`
	// LastObservedAt is the newest usable declared observation time among this
	// host's observed service/host facts. Nil means the observation time is
	// unknown (absent, or contradicted by the entry record); the entry time is
	// never substituted here.
	LastObservedAt *time.Time `json:"last_observed_at,omitempty"`
	// LastEnteredAt is the newest ledger entry time (created_at) among those
	// facts: entry order, not an observation time or an observation-order claim.
	LastEnteredAt *time.Time `json:"last_entered_at,omitempty"`
	// ObservationUnknown counts those facts without a usable observation time;
	// they cannot prove observation order.
	ObservationUnknown int `json:"observation_unknown,omitempty"`
	// LastIntent is the intent that produced the most recently recorded
	// (created_at) observed fact for this host.
	LastIntent string `json:"last_intent,omitempty"`
	// Open means a pending direction mentions it; Running means a live run
	// does. Neither is a lease.
	Open    bool `json:"open,omitempty"`
	Running bool `json:"running,omitempty"`
}

// CoverageBlindSpotLimit bounds the blind-spot list on the board and in the
// commander prompt. The full enumeration stays behind /api/coverage.
const CoverageBlindSpotLimit = 10

// CoverageSummary is the ledger-derived cell count: "tested" means the cell
// carries an attributable observation whose claim form counts as a test —
// one result pointing at the original that supports it. Unattributed originals
// never count as support. "hosts" counts the hosts that appear in at least one
// cell.
type CoverageSummary struct {
	Tested   int `json:"tested"`
	Untested int `json:"untested"`
	Hosts    int `json:"hosts"`
}

// CoverageBlindSpot is one discovered cell nobody has tested yet. It is a
// pointer at the evidence, not a conclusion: Host/Selector/Condition are the
// recorded structured fields and Fact is the row that contributed the cell.
type CoverageBlindSpot struct {
	Host         string `json:"host"`
	SelectorKind string `json:"selector_kind"`
	Selector     string `json:"selector"`
	Condition    string `json:"condition,omitempty"`
	Fact         string `json:"fact,omitempty"`
}

type Counts struct {
	Total   int `json:"total"`
	Pending int `json:"pending"`
	// Stopped counts pending directions that carry stop fields: someone
	// stopped them, or their last run failed. They wait for a decision, so
	// they are a subset of Pending, not separate work.
	Stopped int `json:"stopped,omitempty"`
	Running int `json:"running"`
	Waiting int `json:"waiting,omitempty"`
	Done    int `json:"done"`
	Parked  int `json:"parked"`
}

type FactStats struct {
	// Total counts every current (not withdrawn) record, of every kind and
	// claim form: notes, observations, generalizations, hypotheses and rows
	// that declared no form. It is not an observation count.
	Total int `json:"total"`
	// WithEvidence counts active records that cite at least one evidence id
	// (notes included). It is a citation count, not a claim that the original
	// is registered or intact.
	WithEvidence int `json:"with_evidence"`
	// WithRefs counts facts that cited something the ledger cannot open (a url,
	// an artifact, a file that is gone). They are not evidence, but the
	// distinction matters to the decider: "cited but unbacked" is a candidate
	// for one capture run, "no citation at all" usually is not (D44).
	WithRefs int `json:"with_refs,omitempty"`
	// WithRefsOnly counts active facts with references and no evidence IDs.
	WithRefsOnly int `json:"with_refs_only,omitempty"`
	// Withdrawn counts rows that were withdrawn: audit material, not work. It is
	// part of the digest so the decider sees that the usable fact base shrank.
	// Withdrawn rows are excluded from Total, Notes, ByKind and ByOrigin.
	// GET /api/facts without a status filter includes withdrawn rows, so its
	// total differs from Total by exactly Withdrawn (use ?status=active to match).
	Withdrawn int `json:"withdrawn,omitempty"`
	// Notes counts active kind=note rows; they are included in Total and ByKind.
	Notes int `json:"notes"`
	// ByKind counts every active row by kind, including note.
	ByKind map[string]int `json:"by_kind"`
	// ByOrigin counts every active row by read-time origin label
	// (declared|derived|heuristic|unknown), notes included. Empty stored origins
	// count as unknown; historical heuristic values stay heuristic.
	ByOrigin map[string]int `json:"by_origin"`
}

type RunCounts struct {
	Total    int `json:"total"`
	Running  int `json:"running"`
	Done     int `json:"done"`
	Failed   int `json:"failed"`
	Canceled int `json:"canceled"`
}

// GoalStats keeps unmet goals visible: the decider's first question is "is the
// goal satisfied", and answering it needs the goal id it may name in a
// `complete`, not just a count.
type GoalStats struct {
	NeedsReview []GoalItem `json:"needs_review,omitempty"`
	// NeedsReviewTotal is the ledger-wide count of met-not-closed goals whose
	// completion receipt is stale (a cited fact changed, was withdrawn or is
	// missing since the stamp). NeedsReview above is a bounded top-N, so its
	// length is not the count past the limit. Zero is omitted from JSON (the
	// same convention as Closed); a non-zero count is always emitted, and Build
	// computes it from the same snapshot as the list, so the count can never be
	// smaller than the rows shown.
	NeedsReviewTotal int        `json:"needs_review_total,omitempty"`
	Total            int        `json:"total"`
	Closed           int        `json:"closed,omitempty"`
	Met              int        `json:"met"`
	Open             []GoalItem `json:"open"`
}

// GoalItem is one unmet goal: the id is what a complete action names, Start is
// where the operator said this goal begins, and Statement is the falsifiable
// end state the model must judge against observations.
type GoalItem struct {
	ChangedFacts []string `json:"changed_facts,omitempty"`
	ID           string   `json:"id"`
	Statement    string   `json:"statement"`
	Start        string   `json:"start,omitempty"`
	// Legacy quantified criterion from older consoles; new goals have no
	// quantified target, but existing ledgers still carry one.
	Quantified string `json:"quantified_target,omitempty"`
}

// Item is the L1/L2 projection row: identity, label, gist. Never a full doc.
type Item struct {
	ID    string `json:"id"`
	Title string `json:"title"`
	// CreatedBy is the registering participant for intent rows, empty for fact
	// rows. It records who published the direction; it is not permission.
	CreatedBy string `json:"created_by_participant_id,omitempty"`
	Summary   string `json:"summary,omitempty"`
	// SummaryTruncated marks that a prompt/session projection actually clipped
	// Summary to PromptSummaryRunes. It is derived display state, never stored:
	// Build leaves it false so the operator board keeps the full text, and a
	// summary the author already ended with "…" is not marked unless this
	// projection cut it. See clipItemSummary.
	SummaryTruncated bool `json:"summary_truncated,omitempty"`
	// LatestFactID rides a running intent: the newest recorded, not withdrawn
	// fact produced under it. The full description is gone from running rows —
	// it is the assignment, not a live status — while open rows keep it so an
	// executor can decide whether to take the next step.
	LatestFactID string `json:"latest_fact_id,omitempty"`
	// Status is the intent state for direction items; fact items leave it empty
	// (a fact has no state beyond its withdrawal flag).
	Status string `json:"status,omitempty"`
	// Withdrawn marks a fact row the author or operator retracted. Withdrawn
	// facts are audit material and are not listed; the field exists for the rows
	// that keep a display state after projection.
	Withdrawn bool   `json:"withdrawn,omitempty"`
	Kind      string `json:"kind,omitempty"`
	Origin    string `json:"origin,omitempty"`
	// SourceRef is the fact's stable external identity (an audit finding, or an
	// IOA event projected from a subagent record). The console uses the "ioa:"
	// prefix to mark facts whose session lives outside the ledger.
	SourceRef string `json:"source_ref,omitempty"`
	Evidence  int    `json:"evidence,omitempty"`
	// AppliesTo is the tested scope of a fact row (nil for intent rows and for
	// facts declared before scopes existed). It is the claim's own boundary:
	// a reader must not widen it into a host-wide premise.
	AppliesTo *model.FactScope `json:"applies_to,omitempty"`
	// Tags are the recorded labels of a fact row. The prompt projection keeps
	// the result:* polarity on clue rows, so a dead end stays recognisable
	// instead of collapsing into "线索" with no outcome.
	Tags []string `json:"tags,omitempty"`
	// ClaimForm is the declared reach of the assertion (observation,
	// generalization, hypothesis), shown as declared; a legacy row without the
	// field stays empty.
	ClaimForm string `json:"claim_form,omitempty"`
	// Refs is how many citations this fact made that have no bytes. It is not
	// folded into Evidence: the two answer different questions (D44).
	Refs      int       `json:"refs,omitempty"`
	Attempts  int       `json:"attempts,omitempty"`
	IntentID  string    `json:"intent_id,omitempty"`
	CreatedAt time.Time `json:"created_at"`
	// Profile/Tier are read-only history from the retired model-profile layer:
	// a running direction may report the binding an old run froze, and a
	// not-yet-started one may report the profile it asked for. New directions
	// never set either (the external gateway owns routing), so they are always
	// empty here (omitempty).
	Profile string `json:"profile,omitempty"`
	Tier    string `json:"tier,omitempty"`
	// Pulse is attached to running intents only: how long the run has been
	// quiet tells the decider whether it is thinking or stuck (D56).
	Pulse *RunPulse `json:"pulse,omitempty"`
}

// RunPulse is the live heartbeat of one run. IdleSeconds is measured from the
// last executor event (or the run start when there has been none yet).
type RunPulse struct {
	Run           string     `json:"run"`
	StartedAt     time.Time  `json:"started_at"`
	LastEventAt   *time.Time `json:"last_event_at,omitempty"`
	IdleSeconds   int        `json:"idle_seconds"`
	Events        int        `json:"events"`
	DeclaredFacts int        `json:"declared_facts,omitempty"`
	ToolFailures  int        `json:"tool_failures,omitempty"`
	// ContextTokens is the last model call's context size; ContextWindow is the
	// configured budget. Together they are the only honest live "progress" a run
	// has: the harness exposes no completion percentage.
	ContextTokens int `json:"context_tokens,omitempty"`
	ContextWindow int `json:"context_window,omitempty"`
	// State is the last harness status payload (compaction / context budget);
	// empty until the harness reports one.
	State string `json:"state,omitempty"`
	// Compactions is how many completed compactions this session has seen
	// through this run (a continuation inherits its predecessor's count).
	// Compaction is lossy, so a run that keeps going after two of them is
	// working with a memory that has already been clipped twice; that is a
	// progress fact the token/context bar alone cannot show.
	Compactions int `json:"compactions,omitempty"`
	// LastCompactionAt is when the newest of those compactions completed.
	LastCompactionAt *time.Time `json:"last_compaction_at,omitempty"`
	// LastAcceptanceAt is when the harness's acceptance evaluator last returned
	// a verdict for this session. Nil means no verdict was observed (no eval,
	// or the evaluator never reported), not that the run failed.
	LastAcceptanceAt *time.Time `json:"last_acceptance_at,omitempty"`
	// DryEvalRounds counts consecutive eval_end verdicts that did not accept.
	// It is the evaluator's own "another round" signal made countable; a
	// passing verdict resets it.
	DryEvalRounds int `json:"dry_eval_rounds,omitempty"`
	// HandoffRecommended is the durable session-health recommendation recorded
	// on the run. It never stops the run; it tells the commander that replacing
	// the session is worth considering.
	HandoffRecommended bool `json:"handoff_recommended,omitempty"`
	// LastKind / LastTool / LastText are the most recent meaningful event: the
	// one-line glance at what the run is doing. Without them the decider only
	// knows that a run moved, not whether it is exploiting or stuck in a
	// retry loop; the full tail is the run_events tool (D57).
	LastKind string `json:"last_kind,omitempty"`
	LastTool string `json:"last_tool,omitempty"`
	LastText string `json:"last_text,omitempty"`
	// OpenTools is how many tool calls the run has started without a result.
	// A long bash command emits only its start event, so IdleSeconds grows
	// while the run is working: this is the signal that explains the silence
	// without making the reader infer it from target-side file mtimes.
	OpenTools int `json:"open_tools,omitempty"`
	// SessionActivity is the observed state of the run's subagent sessions
	// (model.Run.SessionActivity): "active" means a child turn is still open.
	// The run row already carried it, but the pulse did not, so a parent held on
	// a live child read as "parked in inbox_wait": last_tool showed the wait and
	// nothing showed what it was waiting for, and the commander told it to stop
	// waiting and wrap up (r_ubdgfto, 2026-12-11). Empty means the run never
	// delegated.
	SessionActivity string `json:"session_activity,omitempty"`
}

// RunAttention is one visible suggestion about a live run's session health. It
// is derived only from counters the run row already carries; it never stops the
// run, cancels a turn or rotates the session. The commander reads it as
// material and decides.
type RunAttention struct {
	Run      string `json:"run"`
	IntentID string `json:"intent_id,omitempty"`
	// Reasons are the deterministic triggers that fired, in a stable order:
	// model.HandoffReasonCompactions, model.HandoffReasonDryEvalRounds and
	// "acceptance_stale". Machine values, not display text.
	Reasons []string `json:"reasons,omitempty"`
	// Detail renders those triggers in one line for the commander.
	Detail string `json:"detail"`
}

// AcceptanceStaleReason is the board-side trigger for "no acceptance verdict
// for too long". It is not a handoff-recommendation reason: a run with no eval
// never produces one, so this is a visibility signal only.
const AcceptanceStaleReason = "acceptance_stale"

// runAttentionOf is the single attention rule. It fires when the session has
// been compacted twice, when the evaluator kept asking for another round, or
// when no acceptance verdict has been seen for model.AcceptanceStaleAfter. All
// three are "this run may be running on a memory that can no longer converge"
// signals; none of them is a decision, so the text always says so.
func runAttentionOf(in model.Intent, p RunPulse, now time.Time) *RunAttention {
	var reasons, parts []string
	if p.Compactions >= model.HandoffCompactions {
		reasons = append(reasons, model.HandoffReasonCompactions)
		parts = append(parts, fmt.Sprintf("本会话已压缩 %d 次（记忆有损）", p.Compactions))
	}
	if p.DryEvalRounds >= model.HandoffDryEvalRounds {
		reasons = append(reasons, model.HandoffReasonDryEvalRounds)
		parts = append(parts, fmt.Sprintf("连续 %d 轮验收未通过", p.DryEvalRounds))
	}
	// A run with no verdict at all has no acceptance clock: measure from its
	// start, so "no eval configured" is not silently exempt from the signal.
	since := p.StartedAt
	if p.LastAcceptanceAt != nil {
		since = *p.LastAcceptanceAt
	}
	if !since.IsZero() && now.Sub(since) >= model.AcceptanceStaleAfter {
		reasons = append(reasons, AcceptanceStaleReason)
		parts = append(parts, fmt.Sprintf("已 %d 分钟没有验收评估结论", int(now.Sub(since)/time.Minute)))
	}
	if len(reasons) == 0 {
		return nil
	}
	return &RunAttention{
		Run:      p.Run,
		IntentID: in.ID,
		Reasons:  reasons,
		Detail:   strings.Join(parts, "；") + "。可考虑换执行者接手或收口；不自动停止。",
	}
}

// settledRunAttention echoes a handoff recommendation after its run settled.
// The counters and the recorded reasons are the run's; this only re-renders
// them for the direction's next decision (continue on the lossy session, or
// replace it). It is not a stop and it never re-derives a trigger.
func settledRunAttention(in model.Intent, r model.Run) RunAttention {
	reasons := append([]string(nil), r.HandoffReasons...)
	var parts []string
	if r.Compactions >= model.HandoffCompactions {
		parts = append(parts, fmt.Sprintf("该会话已压缩 %d 次（记忆有损）", r.Compactions))
	}
	if r.DryEvalRounds >= model.HandoffDryEvalRounds {
		parts = append(parts, fmt.Sprintf("连续 %d 轮验收未通过", r.DryEvalRounds))
	}
	detail := "上一轮 run " + r.ID + " 已记录交接建议"
	if len(parts) > 0 {
		detail += "（" + strings.Join(parts, "；") + "）"
	}
	return RunAttention{
		Run:      r.ID,
		IntentID: in.ID,
		Reasons:  reasons,
		Detail:   detail + "。可考虑换执行者接手或收口；不自动停止。",
	}
}

func pulseOf(r model.Run) *RunPulse {
	last := r.StartedAt
	if r.LastEventAt != nil {
		last = *r.LastEventAt
	}
	idle := int(time.Since(last).Seconds())
	if idle < 0 {
		idle = 0
	}
	return &RunPulse{
		Run:           r.ID,
		StartedAt:     r.StartedAt,
		LastEventAt:   r.LastEventAt,
		IdleSeconds:   idle,
		Events:        r.Events,
		DeclaredFacts: r.DeclaredFacts,
		ToolFailures:  r.ToolFailures,
		ContextTokens: r.ContextTokens,
		ContextWindow: r.ContextWindow,
		State:         r.LastState,
		// Session-health counters ride the pulse so the commander sees the
		// lossy-memory and dry-eval signals while the run is still live, not
		// only after settlement.
		Compactions:        r.Compactions,
		LastCompactionAt:   r.LastCompactionAt,
		LastAcceptanceAt:   r.LastAcceptanceAt,
		DryEvalRounds:      r.DryEvalRounds,
		HandoffRecommended: r.HandoffRecommended,
		LastKind:           r.LastEventKind,
		LastTool:           r.LastEventTool,
		LastText:           r.LastEventText,
		OpenTools:          len(r.OpenToolCalls),
		SessionActivity:    r.SessionActivity,
	}
}

// HasIdleRun reports whether a running intent has been quiet for at least d.
// It is why a stalled decider still wakes up: silence from a live run is a
// signal, unlike an unchanged board with nothing running.
func (v View) HasIdleRun(d time.Duration) bool {
	for _, it := range v.Running {
		if it.Pulse != nil && time.Duration(it.Pulse.IdleSeconds)*time.Second >= d {
			return true
		}
	}
	return false
}

// PromptSummaryRunes is the one-line budget for a free-text summary in the
// commander's round prompt. The ledger's summaries are model-written and can be
// pages long; the prompt carries the gist, and the full text stays behind the
// fact/intent API (docs/17 §3.1: title → summary → doc, the doc never rides a
// prompt). The commander sees a compact board and reads details on demand.
const PromptSummaryRunes = 240

// ForPrompt returns the summary-layer copy of the view for the commander's round
// prompt: same shape, counts and ids, but the prose fields are clipped. The API
// and the console keep serving the untouched View, so what the operator reads is
// still complete; slots are copied per item so the input view is not mutated.
func ForPrompt(v View) View {
	out := ForSession(v)
	// ForSession already clipped RecentFindings and RecentNotes and dropped the
	// assignment from Running rows; clipping those lists a second time would
	// cut the ellipsis again and could not report which projection actually
	// truncated (a 240-rune summary plus this path's ellipsis is 241 runes).
	// Only the intent lists that ForSession leaves whole are clipped here.
	out.Open = promptItems(out.Open)
	out.Stopped = promptItems(out.Stopped)
	out.Waiting = promptItems(out.Waiting)
	// The interface view keeps the evaluator's full reason; the round prompt
	// carries the gist, and the run/intent APIs hold the rest.
	out.Frontier = promptFrontier(v.Frontier)
	// Blind spots are label rows (host/selector/condition plus the fact id),
	// so there is no prose to clip. Keep the bounded list and the counts; the
	// full enumeration is a read, not part of the round prompt.
	if v.CoverageSummary != nil {
		summary := *v.CoverageSummary
		out.CoverageSummary = &summary
	}
	out.CoverageBlindSpots = promptBlindSpots(v.CoverageBlindSpots)
	out.PromptDigest = promptDigest(out)
	return out
}

// promptBlindSpots copies at most CoverageBlindSpotLimit rows. Build already
// caps the list; the clip here keeps a hand-built View from widening the
// prompt, without mutating the input.
func promptBlindSpots(spots []CoverageBlindSpot) []CoverageBlindSpot {
	if len(spots) == 0 {
		return nil
	}
	if len(spots) > CoverageBlindSpotLimit {
		spots = spots[:CoverageBlindSpotLimit]
	}
	return append([]CoverageBlindSpot(nil), spots...)
}

// ForSession projects the fact-derived fields a session may read. Active
// non-note rows keep their text; a note keeps its title, scope and result
// polarity but not its body, because a clue is reference material, not a
// conclusion — and an anonymous "线索" row made every dead end unreadable.
// Coverage (the host map) and ports aggregate the operator's whole ledger and
// are omitted for sessions. The derived scope cells stay: they are labels and
// fact ids, never prose, and they are the same bounded material the commander
// prompt carries.
func ForSession(v View) View {
	v.Facts.WithRefsOnly = 0
	v.RecentFindings = decisionFacts(v.RecentFindings)
	v.RecentNotes = decisionFacts(v.RecentNotes)
	if len(v.Running) > 0 {
		running := make([]Item, len(v.Running))
		copy(running, v.Running)
		for i := range running {
			// A running row is a live status, not the assignment: the
			// description stays on the open row and on the intent API. Copy the
			// slice first — the caller's view keeps its text.
			running[i].Summary = ""
			// No summary is displayed, so no truncation is claimed.
			running[i].SummaryTruncated = false
		}
		v.Running = running
	}
	v.Coverage, v.Ports = nil, nil
	for i := range v.IngestPending {
		pending := append([]model.PendingDeclaration(nil), v.IngestPending[i].Pending...)
		for j := range pending {
			pending[j].Title = ""
			pending[j].Reasons = append([]string(nil), pending[j].Reasons...)
		}
		v.IngestPending[i].Pending = pending
	}
	return v
}

func decisionFacts(items []Item) []Item {
	if len(items) == 0 {
		return items
	}
	out := make([]Item, len(items))
	for i, it := range items {
		if it.Kind != "note" {
			clipItemSummary(&it)
			it.Tags = append([]string(nil), it.Tags...)
		} else {
			// A clue is reference material, so its body stays out of the
			// decision context. Its title and result polarity do not: dropping
			// both turned every dead end into the same anonymous line, and the
			// next round had no way to see that a route was already tried
			// (f_3uyhqjz was re-probed across intents).
			it.Summary = "线索：正文不进入决策上下文"
			// The fixed clue sentence is not a clipped summary of the note.
			it.SummaryTruncated = false
			it.Tags = resultTags(it.Tags)
		}
		out[i] = it
	}
	return out
}

// resultTags keeps only the recorded outcome labels of a clue row. Other tags
// stay out of the decision context: they are retrieval labels, not conclusions,
// and the projection exists to keep a clue an index entry.
func resultTags(tags []string) []string {
	var out []string
	for _, tag := range tags {
		if strings.HasPrefix(tag, model.ResultPrefix) {
			out = append(out, tag)
		}
	}
	return out
}

// promptFrontier copies the frontier and clips the evaluator's reason. The
// verdict itself (pass/rounds) is short and stays exact.
func promptFrontier(items []FrontierItem) []FrontierItem {
	if len(items) == 0 {
		return items
	}
	out := make([]FrontierItem, len(items))
	for i, it := range items {
		it.EvalReason = promptClip(it.EvalReason, PromptSummaryRunes)
		out[i] = it
	}
	return out
}

func promptItems(items []Item) []Item {
	if len(items) == 0 {
		return items
	}
	out := make([]Item, len(items))
	for i, it := range items {
		clipItemSummary(&it)
		out[i] = it
	}
	return out
}

// clipItemSummary clips one row's summary to the prompt budget and records
// whether this projection actually cut it. The flag is recomputed from the
// current text: a summary within budget — including one the author already
// ended with "…" — is not marked, and a longer one is marked only because this
// call removed runes. Failure here would make an intact summary ending in an
// author's ellipsis indistinguishable from a clipped one, or hide the cut from
// the reader.
func clipItemSummary(it *Item) {
	truncated := len([]rune(it.Summary)) > PromptSummaryRunes
	it.Summary = promptClip(it.Summary, PromptSummaryRunes)
	it.SummaryTruncated = truncated
}

func promptClip(s string, n int) string {
	r := []rune(s)
	if n <= 0 || len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}

func Build(s *store.Store, limit int) View {
	return BuildFromDB(s.Snapshot(), limit)
}

// BuildFromDB builds the same view from a ledger clone a caller already froze.
// A report's snapshot, source digest and validation must all describe one input
// moment; a second Snapshot() would be "the same view, one transaction later" —
// exactly the race the one-freeze path exists to close.
//
// A clone from Store.PreparePurposeInput carries the ledger's content-revision
// watermark on Memory rather than DB.ContentHash (Snapshot lifts it for its
// callers), so lift it the same way here. Without this a report would store a
// count-based fingerprint while the report list compares the content watermark,
// and every fresh report would read as stale the moment it was listed.
func BuildFromDB(db store.DB, limit int) View {
	if limit <= 0 {
		limit = 20
	}
	if db.ContentHash == "" && db.Memory != nil {
		db.ContentHash = db.Memory.ContentHash
	}
	factsByID := make(map[string]model.Fact, len(db.Facts))
	for _, f := range db.Facts {
		factsByID[f.ID] = f
	}
	runsByID := make(map[string]model.Run, len(db.Runs))
	for _, r := range db.Runs {
		runsByID[r.ID] = r
	}
	// Newest recorded fact per intent (write order; withdrawn rows do not
	// count). Running rows name it instead of repeating the assignment.
	latestFact := make(map[string]string, len(db.Facts))
	for _, f := range db.Facts {
		if f.Withdrawn() {
			continue
		}
		latestFact[f.IntentID] = f.ID
	}
	now := time.Now()
	v := View{
		ContentHash:    db.ContentHash,
		GeneratedAt:    now,
		Revision:       db.ReadRevision,
		Facts:          FactStats{ByKind: map[string]int{}, ByOrigin: map[string]int{}},
		Goals:          GoalStats{Open: []GoalItem{}},
		Open:           []Item{},
		Stopped:        []Item{},
		Waiting:        []Item{},
		Running:        []Item{},
		RecentFindings: []Item{},
		RecentNotes:    []Item{},
		Done:           []string{},
		Frontier:       []FrontierItem{},
		Ports:          []PortGroup{},
		Coverage:       []CoverageItem{},
	}
	// The board shows exactly the reading the decision stall used (store
	// keeps it with the episode state). A ledger with no counted round yet has
	// no reading; three zeros would be a claim it never made.
	if mem := db.Memory; mem != nil && mem.LastRoundAt != nil {
		at := *mem.LastRoundAt
		v.Progress = &ProgressStats{
			Activity:   mem.LastRoundActivity,
			Knowledge:  mem.LastRoundKnowledge,
			Acceptance: mem.LastRoundAcceptance,
			At:         &at,
		}
	}
	// An incomplete settlement is a delivery state, not a run outcome: keep it
	// separate from the intent lists and bounded like every other board digest.
	settlementRuns := append([]model.Run(nil), db.Runs...)
	sort.SliceStable(settlementRuns, func(i, j int) bool { return settlementRuns[i].StartedAt.After(settlementRuns[j].StartedAt) })
	for _, r := range settlementRuns {
		if r.Purpose != "" || r.Ingest == nil || r.Ingest.Committed {
			continue
		}
		if len(v.IngestPending) >= 5 {
			break
		}
		v.IngestPending = append(v.IngestPending, IngestPendingItem{
			Run:       r.ID,
			IntentID:  r.IntentID,
			At:        r.StartedAt,
			Status:    r.Ingest.Status,
			Persisted: r.Ingest.PersistedFacts + r.Ingest.PersistedPlaybooks,
			Declared:  r.Ingest.Declared,
			Pending:   append([]model.PendingDeclaration(nil), r.Ingest.Pending...),
			Reasons:   append([]string(nil), r.Ingest.Reasons...),
		})
	}

	// Coverage is derived once from this frozen snapshot. The summary cells and
	// the observed-fact rule used by the port and known-host aggregates must
	// come from the same build, so a hypothesis or undeclared row cannot be
	// presented as an observed service/host while coverage refuses to count it.
	cov := coverage.Build(db)
	countedObservations := coverageCountedObservations(cov, factsByID)

	for _, in := range db.Intents {
		v.Intents.Total++
		if in.Attempts > 1 {
			v.Redispatch.Total += in.Attempts - 1
			v.Redispatch.Directions++
		}
		switch in.Status {
		case model.StatusPending:
			v.Intents.Pending++
			if in.StoppedBy != "" || in.StoppedReason != "" {
				v.Intents.Stopped++
			}
		case model.StatusRunning:
			v.Intents.Running++
		case model.StatusWaiting:
			v.Intents.Waiting++
		case model.StatusDone:
			v.Intents.Done++
		case model.StatusParked:
			v.Intents.Parked++
		}
	}

	// Newest first for bounded lists.
	limitDone := limit / 2
	if limitDone < 5 {
		limitDone = 5
	}
	for i := len(db.Intents) - 1; i >= 0 && (len(v.Open) < limit || len(v.Stopped) < limit || len(v.Waiting) < limit || len(v.Running) < limit || len(v.Done) < limitDone); i-- {
		in := db.Intents[i]
		it := Item{
			ID:        in.ID,
			Title:     in.Title,
			CreatedBy: in.CreatedBy,
			Summary:   in.Description,
			Status:    in.Status,
			Attempts:  in.Attempts,
			IntentID:  in.ID,
			CreatedAt: in.CreatedAt,
		}
		if in.Wait != nil && in.Wait.Operator != nil {
			it.Summary = "等待操作员：" + in.Wait.Operator.Request
			if in.Wait.Operator.CompletedAt != nil {
				it.Summary = "操作员已完成，等待继续；尚未验证现场"
				if in.Wait.Operator.Resolution == model.OperatorUnavailable {
					it.Summary = "人工操作无法完成，等待继续评估；登录前提未满足"
				}
			}
		}
		if in.Status == model.StatusRunning {
			// The assignment text belongs to open rows; a running row names the
			// newest fact instead, so a long description is not repeated in
			// every board read.
			it.Summary = ""
			it.LatestFactID = latestFact[in.ID]
			if r, ok := runsByID[in.RunID]; ok {
				it.Pulse = pulseOf(r)
				v.Supervision = append(v.Supervision, *it.Pulse)
				// The run row is the binding an old run froze before the
				// single-gateway refactor; new runs leave it empty, so this is
				// history display only.
				it.Profile = r.ResolvedProfile
				it.Tier = r.Tier
			}
		}
		if it.Profile == "" {
			// Not started yet (or the run row is gone): show the profile an old
			// direction asked for. New directions never set one.
			it.Profile = in.Profile
		}
		switch in.Status {
		case model.StatusPending:
			if in.StoppedBy != "" || in.StoppedReason != "" {
				if len(v.Stopped) < limit {
					v.Stopped = append(v.Stopped, it)
				}
			} else if len(v.Open) < limit {
				v.Open = append(v.Open, it)
			}
		case model.StatusRunning:
			if len(v.Running) < limit {
				v.Running = append(v.Running, it)
			}
		case model.StatusWaiting:
			if len(v.Waiting) < limit {
				v.Waiting = append(v.Waiting, it)
			}
		case model.StatusDone:
			if len(v.Done) < limitDone {
				v.Done = append(v.Done, in.Title)
			}
		}
	}

	// The frontier: open directions and how their mounted facts stand. Blocked_on
	// annotates the facts that are gone or no longer stand; it is judgement
	// input for the decider, not a dispatch refusal.
	for i := len(db.Intents) - 1; i >= 0 && len(v.Frontier) < limit; i-- {
		in := db.Intents[i]
		if in.Status != model.StatusPending {
			continue
		}
		// Ready is the start flag: no stop fields. A stopped direction stays
		// visible with its stop reason, but advertising it as ready made the
		// decider wait for work it had itself stopped.
		fi := FrontierItem{
			ID: in.ID, Title: in.Title, Status: in.Status,
			CreatedBy:      in.CreatedBy,
			Ready:          in.StoppedBy == "" && in.StoppedReason == "",
			Prerequisites:  len(in.FromFactIDs),
			NoPremise:      len(in.FromFactIDs) == 0,
			PremiseChanged: store.PremiseClaimsChanged(in, factsByID),
		}
		target := TargetEntityRefs(in, factsByID)
		for _, id := range in.FromFactIDs {
			f, ok := factsByID[id]
			switch {
			case !ok:
				fi.Blocked = append(fi.Blocked, id+"（不存在）")
			case f.Withdrawn():
				fi.Blocked = append(fi.Blocked, id+"（已撤回）")
			case FactEntityScope(f, target) == EntityScopeOther:
				fi.PremiseOutOfScope = append(fi.PremiseOutOfScope, id)
			}
		}
		if r, ok := runsByID[in.RunID]; ok {
			fi.LastStop = r.StopReason
			fi.Declared = r.DeclaredFacts
			if r.EvalPass != nil {
				pass := *r.EvalPass
				fi.EvalPass = &pass
				fi.EvalReason = r.EvalReason
				fi.EvalRounds = r.EvalRounds
			}
		}
		v.Frontier = append(v.Frontier, fi)
	}

	// Declared facts lead regardless of age: a heuristic row is a trace, a
	// declared row is evidence of work (docs/06, D18). Unknown origin ranks
	// after both: it is not promoted to declared work and not folded into
	// heuristic.
	type ranked struct {
		it   Item
		rank int
	}
	all := make([]ranked, 0, len(db.Facts))
	for _, f := range db.Facts {
		// A withdrawn row is audit material, not work: keeping it in the counts
		// and the recent list is exactly the noise the withdrawal exists to
		// remove. The fact API and its history still expose it.
		if f.Withdrawn() {
			v.Facts.Withdrawn++
			continue
		}
		// Total/ByKind/ByOrigin count every active record, including notes,
		// hypotheses and rows that declared no claim form; they answer "how
		// many current records are there", not "how many observations".
		v.Facts.Total++
		if f.Kind == "note" {
			v.Facts.Notes++
		}
		v.Facts.ByKind[f.Kind]++
		v.Facts.ByOrigin[originOf(f.Origin)]++
		if len(f.EvidenceIDs) > 0 {
			v.Facts.WithEvidence++
		}
		if len(f.Refs) > 0 {
			v.Facts.WithRefs++
			if len(f.EvidenceIDs) == 0 {
				v.Facts.WithRefsOnly++
			}
		}
		all = append(all, ranked{
			rank: originRank(f.Origin),
			it: Item{
				ID:        f.ID,
				Title:     f.Title,
				Summary:   f.Summary,
				Kind:      f.Kind,
				Origin:    originOf(f.Origin),
				SourceRef: f.SourceRef,
				AppliesTo: f.AppliesTo,
				Tags:      append([]string(nil), f.Tags...),
				ClaimForm: f.ClaimForm,
				Evidence:  len(f.EvidenceIDs),
				Refs:      len(f.Refs),
				IntentID:  f.IntentID,
				CreatedAt: f.CreatedAt,
			},
		})
	}
	sort.SliceStable(all, func(i, j int) bool {
		if all[i].rank != all[j].rank {
			return all[i].rank < all[j].rank
		}
		return all[i].it.CreatedAt.After(all[j].it.CreatedAt)
	})
	for i := 0; i < len(all); i++ {
		it := all[i].it
		if it.Kind == "note" {
			if len(v.RecentNotes) >= limit {
				continue
			}
			v.RecentNotes = append(v.RecentNotes, it)
			continue
		}
		if len(v.RecentFindings) >= limit {
			continue
		}
		v.RecentFindings = append(v.RecentFindings, it)
	}

	v.Evidence = len(db.Evidence)

	for _, g := range db.Goals {
		v.Goals.Total++
		if g.Closed {
			v.Goals.Closed++
			continue
		}
		if g.Met {
			v.Goals.Met++
			if g.ReceiptStale {
				// Count every stale receipt, then keep the bounded list.
				v.Goals.NeedsReviewTotal++
				if len(v.Goals.NeedsReview) < limit {
					v.Goals.NeedsReview = append(v.Goals.NeedsReview, GoalItem{ID: g.ID, Statement: g.Statement, Start: g.Start, Quantified: g.QuantifiedTarget, ChangedFacts: append([]string(nil), g.ReceiptChanged...)})
				}
			}
			continue
		}
		if len(v.Goals.Open) < limit {
			v.Goals.Open = append(v.Goals.Open, GoalItem{
				ID:         g.ID,
				Statement:  g.Statement,
				Start:      g.Start,
				Quantified: g.QuantifiedTarget,
			})
		}
	}
	facts := model.FactIndex(db.Facts)
	for _, p := range db.Playbooks {
		v.Playbooks.Total++
		if p.Archived {
			v.Playbooks.Archived++
			continue
		}
		// Count the derived label, never the raw declaration: the board's number
		// and the list's rows must agree, so a confirmed declaration whose sources
		// do not qualify is a candidate here too.
		switch {
		case p.Status == model.PlaybookRetired:
			v.Playbooks.Retired++
		case p.Confirmed(facts):
			v.Playbooks.Confirmed++
		default:
			v.Playbooks.Candidates++
		}
	}
	for _, r := range db.Runs {
		v.Runs.Total++
		switch r.Status {
		case model.RunRunning:
			v.Runs.Running++
		case model.RunDone:
			v.Runs.Done++
		case model.RunCanceled:
			v.Runs.Canceled++
		default:
			v.Runs.Failed++
		}
	}

	// Session-health attention is a separate pass, not part of the bounded
	// presentation loop: a run outside the top-N still owes the commander this
	// signal, and the pulse is exactly the projection the running list shows.
	for _, in := range db.Intents {
		if in.Status != model.StatusRunning {
			continue
		}
		r, ok := runsByID[in.RunID]
		if !ok {
			continue
		}
		if a := runAttentionOf(in, *pulseOf(r), now); a != nil {
			v.RunAttention = append(v.RunAttention, *a)
		}
	}
	// The recorded recommendation outlives the run that produced it. A pending
	// or waiting direction whose last run crossed the threshold keeps the note
	// in the next round; without this echo the commander would only see it if a
	// round happened to run while the worker was still alive. A done direction
	// is settled and an operator-stopped one is the operator's decision, so
	// neither is echoed.
	for _, in := range db.Intents {
		if in.Status != model.StatusPending && in.Status != model.StatusWaiting {
			continue
		}
		if in.StoppedBy == model.StopActorOperator {
			continue
		}
		r, ok := runsByID[in.RunID]
		if !ok || !r.HandoffRecommended {
			continue
		}
		v.RunAttention = append(v.RunAttention, settledRunAttention(in, r))
	}

	// Port aggregate: the observed service facts, grouped by port. "Observed"
	// means an explicit observation, or a generalization that coverage counts
	// as tested by enumeration; withdrawn rows and hypothesis/undeclared forms
	// are not observations and do not appear here. This is an observation the
	// decider can start from, not a conclusion it can reuse: same port ≠ same
	// product, and one product may span ports (D54). Any judgment about what
	// belongs together is made from facts, with the decider's read tools, never
	// here.
	type portGroup struct {
		hosts   map[string]bool
		members []string
	}
	byPort := make(map[string]*portGroup, 8)
	for _, f := range db.Facts {
		if f.Kind != "service" || !observedFact(f, countedObservations) {
			continue
		}
		host, port, ok := serviceHostPort(f.Title)
		if !ok {
			continue
		}
		g := byPort[port]
		if g == nil {
			g = &portGroup{hosts: map[string]bool{}}
			byPort[port] = g
		}
		g.hosts[host] = true
		if len(g.members) < 12 {
			g.members = append(g.members, f.Title)
		}
	}
	for port, g := range byPort {
		hosts := make([]string, 0, len(g.hosts))
		for h := range g.hosts {
			hosts = append(hosts, h)
		}
		sort.Strings(hosts)
		sort.Strings(g.members)
		v.Ports = append(v.Ports, PortGroup{Port: port, Hosts: hosts, Members: g.members})
	}
	sort.Slice(v.Ports, func(i, j int) bool { return v.Ports[i].Port < v.Ports[j].Port })
	if len(v.Ports) > 12 {
		v.Ports = v.Ports[:12]
	}

	// Known-host coverage. It is derived from observed host/service facts (the
	// same observation rule as the port aggregate: explicit observation or an
	// enumerated generalization; withdrawn/hypothesis/undeclared rows are not
	// observations) and from intent text, not from a scope parser: the program
	// does not decide what is in scope (D59), it only highlights hosts nobody is
	// working on. Observation time and entry time stay separate: LastObservedAt
	// is nil when no usable observation time was declared, never filled from
	// CreatedAt.
	type covStat struct {
		services           int
		lastEntered        time.Time
		lastObserved       *time.Time
		observationUnknown int
		lastIntent         string
		open               bool
		running            bool
	}
	byHost := make(map[string]*covStat, 16)
	addHost := func(host string, f model.Fact) {
		host = strings.TrimSpace(host)
		if host == "" {
			return
		}
		c := byHost[host]
		if c == nil {
			c = &covStat{}
			byHost[host] = c
		}
		if f.CreatedAt.After(c.lastEntered) {
			c.lastEntered = f.CreatedAt
			c.lastIntent = f.IntentID
		}
		if at, ok := model.FactObservationOrder(f); ok {
			if c.lastObserved == nil || at.After(*c.lastObserved) {
				v := at
				c.lastObserved = &v
			}
		} else {
			c.observationUnknown++
		}
	}
	for _, f := range db.Facts {
		if !observedFact(f, countedObservations) {
			continue
		}
		switch f.Kind {
		case "service":
			if host, _, ok := serviceHostPort(f.Title); ok {
				c := byHost[host]
				if c == nil {
					c = &covStat{}
					byHost[host] = c
				}
				c.services++
				addHost(host, f)
			}
		case "host":
			addHost(f.Title, f)
		}
	}
	for _, in := range db.Intents {
		running := in.Status == model.StatusRunning
		open := in.Status == model.StatusPending
		if !running && !open {
			continue
		}
		text := in.Title + "\n" + in.Description + "\n" + in.Doc
		for host := range byHost {
			if !hostMention(text, host) {
				continue
			}
			c := byHost[host]
			if running {
				c.running = true
			} else {
				c.open = true
			}
		}
	}
	for host, c := range byHost {
		item := CoverageItem{
			Host:               host,
			Services:           c.services,
			ObservationUnknown: c.observationUnknown,
			LastIntent:         c.lastIntent,
			Open:               c.open,
			Running:            c.running,
		}
		if !c.lastEntered.IsZero() {
			at := c.lastEntered
			item.LastEnteredAt = &at
		}
		if c.lastObserved != nil {
			at := *c.lastObserved
			item.LastObservedAt = &at
		}
		v.Coverage = append(v.Coverage, item)
	}
	sort.SliceStable(v.Coverage, func(i, j int) bool {
		if v.Coverage[i].Running != v.Coverage[j].Running {
			return !v.Coverage[i].Running
		}
		if v.Coverage[i].Open != v.Coverage[j].Open {
			return !v.Coverage[i].Open
		}
		// Oldest ledger entry first, matching the previous "least recent first"
		// order without claiming an observation time. A missing entry time sorts
		// before a recorded one; equal times are ordered by host for a stable
		// result.
		a, b := v.Coverage[i].LastEnteredAt, v.Coverage[j].LastEnteredAt
		switch {
		case a == nil && b != nil:
			return true
		case a != nil && b == nil:
			return false
		case a != nil && b != nil && !a.Equal(*b):
			return a.Before(*b)
		}
		return v.Coverage[i].Host < v.Coverage[j].Host
	})
	if len(v.Coverage) > 30 {
		v.Coverage = v.Coverage[:30]
	}
	// The cross-direction projection closes the build: it reads the same frozen
	// snapshot, so its counts and the board's counts describe one moment.
	v.Coordination = coordinationOf(db, limit)
	// Scope-cell coverage: same snapshot, same "what was actually observed"
	// rule as the port and host aggregates above (one shared coverage build). An
	// empty ledger leaves both fields nil so the existing board JSON keeps its
	// shape; the API still reports zero cells.
	if len(cov.Cells) > 0 {
		v.CoverageSummary = &CoverageSummary{
			Tested:   cov.Tested,
			Untested: cov.Untested,
			Hosts:    len(cov.Hosts),
		}
		for _, c := range cov.BlindSpots {
			if len(v.CoverageBlindSpots) >= CoverageBlindSpotLimit {
				break
			}
			v.CoverageBlindSpots = append(v.CoverageBlindSpots, CoverageBlindSpot{
				Host:         c.Host,
				SelectorKind: c.SelectorKind,
				Selector:     c.Selector,
				Condition:    c.Condition,
				Fact:         c.Fact,
			})
		}
	}
	return v
}

// hostMention matches an address on a label boundary so 10.0.0.5 does not
// match 10.0.0.50. It is a text heuristic, not a target assignment.
func hostMention(text, host string) bool {
	text, host = strings.ToLower(text), strings.ToLower(host)
	if host == "" {
		return false
	}
	for from := 0; from+len(host) <= len(text); {
		i := strings.Index(text[from:], host)
		if i < 0 {
			return false
		}
		i += from
		end := i + len(host)
		beforeOK := i == 0 || !hostByte(text[i-1])
		afterOK := end == len(text) || !hostByte(text[end])
		if beforeOK && afterOK {
			return true
		}
		from = i + 1
	}
	return false
}

func hostByte(b byte) bool {
	return b == '.' || b == '-' || b == '_' ||
		(b >= '0' && b <= '9') || (b >= 'a' && b <= 'z')
}

// serviceHostPort splits "10.0.0.5:8080" (or "[::1]:22", or a URL someone put
// in a service title) into host and port.
func serviceHostPort(title string) (string, string, bool) {
	t := strings.TrimSpace(title)
	if i := strings.Index(t, "://"); i >= 0 {
		t = t[i+3:]
	}
	if i := strings.IndexAny(t, "/?#"); i >= 0 {
		t = t[:i]
	}
	if h, p, err := net.SplitHostPort(t); err == nil && p != "" {
		return h, p, true
	}
	if i := strings.LastIndex(t, ":"); i > 0 && i < len(t)-1 {
		return t[:i], t[i+1:], true
	}
	return "", "", false
}

// coverageCountedObservations returns the generalization fact IDs that satisfy
// coverage's enumeration rule: their host×selector group has at least two
// distinct non-empty conditions carrying attributable observations. Explicit
// observations count without this map (see observedFact). A generalization in
// the same cell as a tested explicit observation does not become enumerated
// merely because the cell is tested.
func coverageCountedObservations(cov coverage.Coverage, facts map[string]model.Fact) map[string]bool {
	selectorKey := func(c coverage.Cell) string {
		return c.Host + "\x00" + c.SelectorKind + "\x00" + c.Selector
	}
	conditions := make(map[string]map[string]bool)
	for _, cell := range cov.Cells {
		if len(cell.Observations) == 0 || cell.Condition == "" {
			continue
		}
		key := selectorKey(cell)
		if conditions[key] == nil {
			conditions[key] = make(map[string]bool)
		}
		conditions[key][cell.Condition] = true
	}
	counted := make(map[string]bool)
	for _, cell := range cov.Cells {
		if len(cell.Observations) == 0 || len(conditions[selectorKey(cell)]) < 2 {
			continue
		}
		for _, obs := range cell.Observations {
			if facts[obs.Fact].ClaimForm == model.ClaimFormGeneralization {
				counted[obs.Fact] = true
			}
		}
	}
	return counted
}

// observedFact reports whether a fact may be presented as an observed service
// or host in the board aggregates: active, with an explicit observation form or
// a generalization coverage counts as tested. Empty forms and hypotheses never
// count; neither do withdrawn rows.
func observedFact(f model.Fact, counted map[string]bool) bool {
	if f.Withdrawn() {
		return false
	}
	switch f.ClaimForm {
	case model.ClaimFormObservation:
		return true
	case model.ClaimFormGeneralization:
		return counted[f.ID]
	default:
		return false
	}
}

// originOf maps a stored origin to the read-time label without inferring:
// declared/derived/heuristic stay as recorded; empty and unrecognized values
// read as unknown. A historical "heuristic" is never re-read as unknown, and
// unknown is never folded into heuristic.
func originOf(o string) string { return model.OriginLabel(o) }

// originRank orders fact rows for the board's bounded lists: declared work
// leads, derived next, historical heuristic traces after them, and rows whose
// origin was not recorded last. Unknown is not promoted to declared work and
// not treated as heuristic; the rank is display order only.
func originRank(o string) int {
	switch originOf(o) {
	case model.OriginDeclared:
		return 0
	case model.OriginDerived:
		return 1
	case model.OriginHeuristic:
		return 2
	default:
		return 3
	}
}
