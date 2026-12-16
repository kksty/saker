// Package executor runs one intent and streams events back to the ledger.
//
// The Executor interface is the escape hatch: an intent normally runs on a
// harness host over AOP (internal/aopexec), and cyber-audit is the one local
// process left (internal/executor/audit.go). The ledger and the API do not care
// which one answered.
package executor

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/kksty/saker/internal/aop/operation"
	"github.com/kksty/saker/internal/aop/tool"
	"github.com/kksty/saker/internal/aop/traffic"
	"github.com/kksty/saker/internal/model"
)

// MaxTurnsCap bounds Request.MaxTurns. Zero means "no cap" (the harness's own
// default); the bound exists because the value travels to the transport as a
// uint32, where a negative int becomes four billion turns.
const MaxTurnsCap = 500

// UsageSource names where a run's usage came from. A turn terminal is the
// harness's own final summary; observed calls are the per-call events a turn
// emitted before it ended (or before it was canceled). Empty means a caller
// that did not report a source, which is what old rows look like.
const (
	UsageFromTurnFinal     = "turn_final"
	UsageFromObservedCalls = "observed_calls"
)

// SessionActivity is the observed state of a run's subagent sessions. It is
// derived from the sessions' own start/turn/end events, never from counting
// tool calls: "active" means a child session has a turn still open, "ended"
// means every observed child has finished its last turn, and "unknown" means a
// delegation was reported but no child session has been observed yet. Empty
// means the run never delegated. The watchdog, the console and the journal all
// read these same values.
const (
	SessionActivityActive  = "active"
	SessionActivityEnded   = "ended"
	SessionActivityUnknown = "unknown"
)

// StoppedCause is why the control plane stopped a run. The lifecycle cancels the
// run's context with it, so the executor can tell a stop from a continuation
// without a second channel: a bare context.Canceled only says the turn was
// canceled, not whether the subagents it spawned still have an owner.
type StoppedCause struct {
	Cause  string
	Reason string
}

func (c StoppedCause) Error() string {
	if c.Reason == "" {
		return "saker: 运行已停止（" + c.Cause + "）"
	}
	return "saker: 运行已停止（" + c.Cause + "）：" + c.Reason
}

// StoppedCauseOf returns the cause the control plane stopped the run with, or
// the zero value when the context ended another way (a dispatch deadline, a
// caller's own cancel).
func StoppedCauseOf(ctx context.Context) StoppedCause {
	var stopped StoppedCause
	if errors.As(context.Cause(ctx), &stopped) {
		return stopped
	}
	return StoppedCause{}
}

// StopEndsChildren reports whether a run that stopped with this cause takes its
// still-running subagent sessions with it.
//
// A subagent session outlives the turn that spawned it: the harness ends it
// only when the parent session closes. An intent run keeps its session for a
// later continuation, so a parked, canceled or timed-out run left its
// background subagents working with nobody left to read them. A steer is the
// opposite: it cancels the previous run's turn and the next run continues the
// same session, so the subagents still have an owner and keep working. The
// commander's session is likewise the unit of work — its next round reads the
// reports — and a one-shot run closes its whole session on the way out.
func StopEndsChildren(purpose, cause string) bool {
	if purpose != "" {
		return false
	}
	return cause != model.CancelCauseSteer
}

// JournalSchemaVersion is the version of one journal line. The writer stamps it
// on every line (internal/api runJournal.append) and the reader refuses a line
// whose version is missing or unknown instead of inferring the shape from which
// fields happen to be there. Bump it when a line's meaning changes; there is no
// migration path, and that is deliberate (old journals are not read).
const JournalSchemaVersion = 1

// Event kinds. They mirror the payload names of cyber-harness's AOP Event
// (aop.Event oneof), so a reader can map one to the other without guessing
// (docs/11-protocol.md).
const (
	KindMessage      = "message"       // message
	KindMessageDelta = "message_delta" // streamed token; folded into one message by runProcess
	KindToolCall     = "tool_call"     // tool_call
	KindToolResult   = "tool_result"   // tool_result
	KindTurnStart    = "turn_started"
	KindTurnEnd      = "turn_ended"
	KindUsage        = "usage"
	KindError        = "error"
	KindStatus       = "status"
	KindSession      = "session_started"
	KindSessionEnd   = "session_ended"
	KindRaw          = "raw" // not parseable as an AOP event; kept verbatim
	// KindJudgeUsage is a judge's own token usage: the harness guardrail
	// runtime (JEV) and its LLM judge publish their model calls as AOP
	// Event_Usage under EmitterGuardrail / EmitterGuardrailLLM. Those tokens
	// belong to the judge, not to the run that was judged, so the journal keeps
	// them as their own record (docs/01 §10.5 token 分账) and Result keeps them
	// in JudgeJEV/JudgeLLM instead of Tokens.
	KindJudgeUsage = "judge_usage"

	// KindGuardrailDecision / KindGuardrailReview are the harness guardrail
	// runtime's own verdicts: they arrive as an AOP Event_Extension payload
	// (cyber.guardrail.Decision / cyber.guardrail.Review), not as a core AOP
	// payload, and the raw Any is not kept in the journal. The structured
	// Guardrail* fields below are that record.
	KindGuardrailDecision = "guardrail_decision"
	KindGuardrailReview   = "guardrail_review"
)

// Judge identities and the harness emitters that report their usage. These are
// journal vocabulary, not decoration: kind=judge_usage carries judge=jev|llm and
// emitter=guardrail|guardrail-llm, and the project usage breakdown groups by the
// former while trusting the latter.
const (
	JudgeJEV = "jev"
	JudgeLLM = "llm"

	EmitterGuardrail    = "guardrail"
	EmitterGuardrailLLM = "guardrail-llm"
)

// JudgeOf names the judge an AOP event emitter belongs to: the guardrail runtime
// is the JEV judge, its LLM judge publishes under guardrail-llm. "" is returned
// for every other emitter — an unknown emitter is the run's own event or
// something this client does not classify, never a guessed judge.
func JudgeOf(emitter string) string {
	switch strings.ToLower(strings.TrimSpace(emitter)) {
	case EmitterGuardrail:
		return JudgeJEV
	case EmitterGuardrailLLM:
		return JudgeLLM
	}
	return ""
}

// Event is the smallest common shape every executor can produce.
type Event struct {
	ID     string `json:"event_id,omitempty"`
	TurnID string `json:"turn_id,omitempty"`
	// TurnGeneration distinguishes two turns that reuse the same turn id. 0 is
	// the first execution of that id; a later Start with the same id increments
	// it. The projection keys a turn by (id, generation), so a late terminal
	// from the previous generation cannot overwrite the current one.
	TurnGeneration int `json:"turn_generation,omitempty"`
	// EvalModelHash is the harness's fnv64 hash of the evaluator model from the
	// turn's usage detail. The evaluator's tokens are already in the same turn
	// total; this field never adds tokens, it only names the route.
	EvalModelHash uint64 `json:"eval_model_hash,omitempty"`
	// SessionActivity is set only on events that are about this run's subagent
	// sessions (their starts/turns/ends, or a delegation call whose child is not
	// observable). It is a state, not a counter; tool-call counts stay separate.
	SessionActivity string `json:"session_activity,omitempty"`
	// ObservationCursor is the Hub delivery cursor of an event the durable
	// projection backfilled after the parent turn settled. It is empty on
	// events the turn itself observed: those were already folded into the run
	// at settle, and the cursor is what makes the late lines replayable.
	ObservationCursor string `json:"observation_cursor,omitempty"`
	// Native is carried only between execution and capture. The journal stores
	// its opaque reference, never a second copy of potentially sensitive bytes.
	Native          *tool.Artifact `json:"-"`
	NativeEventID   string         `json:"-"`
	ArtifactRef     string         `json:"artifact_ref,omitempty"`
	NativeFlow      *traffic.Flow  `json:"-"`
	NativeOperation *operation.Ref `json:"-"`
	FlowRef         string         `json:"flow_ref,omitempty"`
	Kind            string         `json:"kind"`
	SessionID       string         `json:"session_id,omitempty"`
	// ParentSessionID / ParentToolCallID are set only on events that belong to a
	// subagent session. The event keeps the child's own SessionID/TurnID; these
	// two fields say which parent turn and tool call spawned it, so a journal
	// reader can attribute the child without guessing from timing. The Hub
	// archives child events on the parent timeline, which is why they reach the
	// executor's parent subscription at all.
	ParentSessionID  string `json:"parent_session_id,omitempty"`
	ParentToolCallID string `json:"parent_tool_call_id,omitempty"`
	// RunMode / ContextMode are the harness delegation structure carried by the
	// child's SessionStarted (sync/async and fresh/fork). Empty means the start
	// event did not report them; they are display/observation facts, never a
	// routing rule.
	RunMode     string `json:"run_mode,omitempty"`
	ContextMode string `json:"context_mode,omitempty"`
	// Compact is the typed detail of a context compaction carried by a status
	// event (cyber.agent.CompactDetail). Compact_start has none, and an older
	// harness may carry none at all; nil therefore means "not reported", not
	// "nothing was compacted". The AOP path reads this instead of matching
	// compaction words in Status.state.
	Compact *CompactInfo `json:"compact,omitempty"`
	// Emitter is the AOP event's publisher (AOP Event.emitter). It is recorded
	// for every event the transport reports; for a kind=judge_usage event it
	// says which judge (EmitterGuardrail or EmitterGuardrailLLM) spent the
	// tokens. It stays empty for local executors that have no AOP emitter.
	Emitter string    `json:"emitter,omitempty"`
	At      time.Time `json:"at"`
	// Tool is the tool name for tool_call / tool_result.
	Tool string `json:"tool,omitempty"`
	// CallID pairs a tool_result with the tool_call it answers. The AOP
	// protocol carries it (ToolResult.call_id) and every tool_result records it,
	// so a result is always matched by id, never by recorded order.
	CallID string `json:"call_id,omitempty"`
	// DurationMs is the tool's own execution time as the harness measured it
	// (ToolResult.duration_ms). 0 means it was not reported, not that the tool
	// finished instantly.
	DurationMs int `json:"duration_ms,omitempty"`
	// Role is "assistant" / "user" / "tool" for message events.
	Role string `json:"role,omitempty"`
	// Text is the human-readable payload, clipped.
	Text string `json:"text,omitempty"`
	// V is the journal schema version of the line that carries this event. The
	// writer stamps it (internal/api journal append); a line without it is a
	// format this build does not read, and the reader says so instead of
	// inferring the shape from which fields happen to be present.
	V int `json:"v,omitempty"`
	// Warning names a protocol anomaly noticed while building this event, such
	// as a tool_call whose arguments could not be decoded. It rides the same
	// journal line: the payload is still recorded, and the reason stays next to
	// it instead of being dropped.
	Warning string `json:"warning,omitempty"`
	// OK is meaningful for tool_result (is_error) and turn_ended (no error). It is
	// a pointer so "not applicable" and "failed" stay distinct in the journal: a
	// plain bool with omitempty dropped the false, so a failed tool_result was
	// indistinguishable from a text event when read as text. Absent means the kind
	// carries no outcome: only an explicit false is a failure.
	OK *bool `json:"ok,omitempty"`
	// StopReason comes from turn_ended ("completed", "canceled", "error", …).
	StopReason string `json:"stop_reason,omitempty"`
	// State is the harness's status payload (compaction, context budget, …).
	// It is not a fact; it is why the decider may decide to steer or split.
	State string `json:"state,omitempty"`
	// Evaluation detail comes from the harness evaluator's status events
	// (state eval_start/eval_end/eval_error, extension cyber.agent.EvalDetail).
	// The status text already shows the verdict, so the existing run page needs
	// no change; these fields keep it structured. EvalPass is a pointer because
	// eval_start/eval_error carry no verdict, and an old/plain eval_end without
	// EvalDetail carries none either: "not judged" must not be recorded as
	// "failed". An eval_end that does carry EvalDetail is judged; its omitted
	// proto3 false pass is decoded as an explicit false.
	EvalRound     int    `json:"eval_round,omitempty"`
	EvalMaxRounds int    `json:"eval_max_rounds,omitempty"`
	EvalPass      *bool  `json:"eval_pass,omitempty"`
	EvalReason    string `json:"eval_reason,omitempty"`
	EvalError     string `json:"eval_error,omitempty"`
	// Guardrail fields are the harness guardrail runtime's verdict on one tool
	// invocation, extracted from the AOP event's extension payload
	// (cyber.guardrail.Decision for KindGuardrailDecision, cyber.guardrail.Review
	// for KindGuardrailReview). The raw Any is deliberately not journalled, so
	// these are the programmatic record the run page reads
	// (web/src/lib/guardrail.ts). An empty field means the payload does not carry
	// it (a Decision has no tool name), not that the value is empty.
	//
	//	GuardrailAction: record | review | block | unspecified
	//	GuardrailState:  pending | approved | rejected | expired | canceled
	//	                 (review events only; a decision has no state)
	GuardrailAction      string `json:"guardrail_action,omitempty"`
	GuardrailReason      string `json:"guardrail_reason,omitempty"`
	GuardrailTool        string `json:"guardrail_tool,omitempty"`
	GuardrailState       string `json:"guardrail_state,omitempty"`
	GuardrailCallID      string `json:"guardrail_call_id,omitempty"`
	GuardrailOperationID string `json:"guardrail_operation_id,omitempty"`
	// GuardrailExpiresAt is the review deadline the host reported (nil when the
	// payload carries none). GuardrailResolutionSource is the trusted adapter
	// that resolved the review — "auto" (the runtime's own consequence
	// assessment), "cli" or "control" (an operator) — so an automatic resolution
	// is never mistaken for an approval.
	GuardrailExpiresAt        *time.Time `json:"guardrail_expires_at,omitempty"`
	GuardrailResolutionSource string     `json:"guardrail_resolution_source,omitempty"`
	// Judge / Input / Output / Total are set only on kind=judge_usage: the
	// judge's own model-reported token counts, with judge=JudgeJEV|JudgeLLM.
	// The JSON names are the documented journal contract (input/output/total);
	// they are deliberately NOT Tokens/InputTokens/... so that no reader can
	// mistake a judge's spend for the run's (docs/01 §10.5).
	Judge  string `json:"judge,omitempty"`
	Input  int    `json:"input,omitempty"`
	Output int    `json:"output,omitempty"`
	Total  int    `json:"total,omitempty"`
	// Tokens is the turn total when the event carries usage.
	Tokens int `json:"tokens,omitempty"`
	// InputTokens / OutputTokens / CachedInputTokens are the provider-reported
	// breakdown; 0 means the provider did not report that field for this event,
	// not that the call used nothing.
	InputTokens       int `json:"input_tokens,omitempty"`
	OutputTokens      int `json:"output_tokens,omitempty"`
	CachedInputTokens int `json:"cached_input_tokens,omitempty"`
	CacheWriteTokens  int `json:"cache_write_tokens,omitempty"`
	// UsageRequests / UsageMissing count model calls and calls that returned no
	// usage, so a partially reported turn stays partially unknown.
	UsageRequests int `json:"usage_requests,omitempty"`
	UsageMissing  int `json:"usage_missing,omitempty"`
	// ContextTokens is the model context size after the call (usage.detail's
	// context_tokens, or turn_ended.context_tokens). The console turns it into a
	// context-pressure bar while the run is live.
	ContextTokens int `json:"context_tokens,omitempty"`
	// ContextWindow is the model's window as the harness resolved it
	// (usage.detail's context_window). 0 means the harness did not report one;
	// the control plane then has to fall back to its own profile setting rather
	// than re-deriving the harness's model table.
	ContextWindow int             `json:"context_window,omitempty"`
	Raw           json.RawMessage `json:"raw,omitempty"`
}

// Request is one dispatch. Prompt is built by the ledger from the intent;
// Skills are skill file paths (absolute, or relative to WorkDir when the caller
// staged them inside the case); the transport carries references to those files
// without reimplementing harness skill expansion.
type Request struct {
	IntentID string
	Prompt   string
	// Goal is the short control-plane goal shown to a harness evaluator. It
	// stays short; Prompt remains the executor's full brief. The AOP transport
	// carries it as its own per-turn extension, so the evaluator never judges
	// the executor's brief.
	Goal    string
	WorkDir string
	// Node is the execution location: an id from the node registry, "" for the
	// default one (docs/14-nodes.md). The executor that receives the request
	// resolves it and reports back which node actually ran.
	Node string
	// Purpose says why the harness runs: "" for an intent, "verifier" for a
	// review, "report" for a report draft. It is not a location.
	Purpose string
	// Resume asks for a continued turn on the case's existing trajectory
	// (docs/06, D42): the prompt is then the new instruction, not the whole
	// brief, and the harness rebuilds context from session.aop.jsonl. There is
	// no silent fallback here: without a trajectory the run is refused, because
	// a lone note is not a brief (the caller degrades to a fresh dispatch).
	Resume bool
	Skills []string
	// Eval is the optional harness goal-evaluation criterion (-e). Empty keeps
	// the default stop condition (the agent stops calling tools).
	Eval string
	// EvalRounds is the optional evaluator pacing spec: a hard round number or
	// natural language the evaluator follows. Empty keeps the harness default
	// ceiling. It only means anything when Eval is set.
	EvalRounds string
	// MaxTurns is an optional AOP turn cap. Audit has no equivalent flag; a
	// transport that cannot honour it ignores it.
	MaxTurns int
}

// NodeInfo is one execution location as the console sees it.
type NodeInfo struct {
	Agent       string `json:"agent,omitempty"`
	Name        string `json:"name,omitempty"`
	Online      *bool  `json:"online,omitempty"`
	Ready       *bool  `json:"ready,omitempty"`
	WorkingDir  string `json:"working_dir,omitempty"`
	Model       string `json:"model,omitempty"`
	ConfigError string `json:"config_error,omitempty"`
	ID          string `json:"id"`
	Note        string `json:"note,omitempty"`
	// Default marks the node an unspecified request lands on.
	Default bool `json:"default,omitempty"`
	// Transport is how a request reaches this node: "aop" (a harness host,
	// which the local machine also is) or "audit" (a local cyber-audit run).
	Transport string `json:"transport,omitempty"`
	// Endpoint is the AOP host URL, when the transport is aop.
	Endpoint string `json:"endpoint,omitempty"`
	// Bin is the audit binary; empty for an AOP node.
	Bin string `json:"bin,omitempty"`
}

// NodeAware is implemented by executors that route by node id. The API uses it
// to reject an intent that names a node nobody has, instead of silently running
// it somewhere else.
type NodeAware interface {
	Nodes() []NodeInfo
	// ResolveNode maps a requested id to the id that would actually run: the
	// default node for "", and for an id that is not registered.
	ResolveNode(requested string) string
}

// NodeDiscovery refreshes native scan registrations on the existing Hub.
type NodeDiscovery interface{ RefreshNodes(context.Context) error }

// HasNode reports whether ex knows this node id. A single-location executor
// only knows "local" (or ""), which is what the first implementation was.
func HasNode(ex Executor, id string) bool {
	if na, ok := ex.(NodeAware); ok {
		if id == "" {
			return true
		}
		for _, n := range na.Nodes() {
			if n.ID == id {
				return true
			}
		}
		return false
	}
	return id == "" || id == "local"
}

// TerminalNode is implemented by executors that can open a shell on a node.
// An AOP host exposes one directly; the local machine is such a host because saker
// starts an `aiscan web` for it (D64).
type TerminalNode interface {
	TerminalEndpoint(nodeID string) (baseURL, token, agent string, ok bool)
}

// Resumable is implemented by executors that know, per node, whether a case has
// something to continue. "Something" is transport-specific: the host keeps a
// session, audit has nothing to continue (D42/D43). Asking the executor instead
// of checking one filename keeps steer working without the API knowing which
// transport is behind the node.
type Resumable interface {
	CanResume(node, workDir string) bool
}

// CanResume asks the executor. An executor that does not answer has no
// trajectory the API could name, so the answer is "no" rather than a guess.
func CanResume(ex Executor, node, workDir string) bool {
	if r, ok := ex.(Resumable); ok {
		return r.CanResume(node, workDir)
	}
	return false
}

// IsCompactionState reports whether a status payload from the legacy
// stream-json audit path is about context compaction. The AOP path no longer
// uses it: it reads the typed cyber.agent.CompactDetail on the status event, so
// a completed compaction is a measurement rather than a word match. This helper
// stays for cyber-audit's stream-json status lines, which carry no typed detail.
func IsCompactionState(state string) bool {
	return strings.Contains(strings.ToLower(strings.TrimSpace(state)), "compact")
}

// JudgeUsage is one judge's own token usage observed during a run. It is not
// part of the run's usage: a judge (the harness guardrail runtime's JEV, or its
// LLM judge) judges tool calls but produces no ledger run of its own. Calls is
// the number of usage events absorbed, not a provider request counter (the
// judge payload may not carry one).
type JudgeUsage struct {
	Tokens       int
	InputTokens  int
	OutputTokens int
	Calls        int
}

// CompactInfo is the typed detail of one context compaction. TokensBefore and
// TokensAfter are the harness's own measurements; zero without an Error means
// "not reported", never an empty context.
type CompactInfo struct {
	Error        string `json:"error,omitempty"`
	KeptMessages int    `json:"kept_messages,omitempty"`
	TokensBefore int    `json:"tokens_before,omitempty"`
	TokensAfter  int    `json:"tokens_after,omitempty"`
}

// Result is what the executor reports after the process exits.
type Result struct {
	// LedgerRunID is assigned by the control plane, never by the harness.
	LedgerRunID string
	ExitCode    int
	Events      int
	Output      string // stderr, trimmed
	// The fields below come from the AOP stream, not from the exit code: a
	// harness can exit 0 after a failed turn, and that must not read as success.
	StopReason string
	IsError    bool
	// FailureClass is set by the executor when it knows how the turn died:
	// "transport" (the link broke), "intentional" (the host closed on purpose),
	// or "unknown" (stream ended with no reason). Empty means the run did not
	// die on the AOP link, so the control plane must not infer a transport
	// failure from words in the error text.
	FailureClass string
	// Tokens is the run's total spend: the parent turn plus every child
	// session observed under it. ChildUsage keeps the child subtotal so a
	// reader can explain the total without re-summing the journal.
	Tokens int
	// Token breakdown and completeness from the harness turn_ended usage.
	InputTokens       int
	OutputTokens      int
	CachedInputTokens int
	CacheWriteTokens  int
	UsageRequests     int
	UsageMissing      int
	UsageKnown        bool
	// UsageSource is where the totals came from: the turn's final summary, its
	// observed per-call subtotal, or empty when the caller did not say (an old
	// row). It is provenance, not an extra measurement.
	UsageSource string
	// EvalModelHash is the evaluator route hash reported in the turn's usage
	// detail; EvalRounds / EvalMaxRounds are the last round the evaluator
	// judged. The evaluator's tokens are inside this run's turn total, never a
	// separate bucket.
	EvalModelHash uint64
	EvalRounds    int
	EvalMaxRounds int
	// EvalPass / EvalReason are the last eval_end verdict this run received.
	// EvalPass is a pointer because eval_start/eval_error carry no verdict: nil
	// is "not judged", never "failed". An eval_end whose wire pass field is
	// absent is a judged failure (proto3 omits false); only a journal line that
	// stored nil for an eval_end stays "not judged".
	EvalPass   *bool
	EvalReason string
	// EvalStop is the control plane's evaluator stop line: set by the dispatcher
	// (which observes the live event stream) when it ended the continuation
	// loop, then persisted by settlement. The executor never sets it.
	EvalStop *model.EvalStop
	// SessionActivity is the observed state of this run's subagent sessions at
	// settlement (active / ended / unknown / empty). It is written to the run
	// row so the watchdog and console do not infer it from tool calls.
	SessionActivity string
	// ChildUsage is the subtotal of the subagent sessions attributed to this
	// run. It is already included in Tokens/InputTokens/... above; it exists so
	// the console and tests can show the split without a second ledger row.
	ChildUsage ChildUsage
	// Children is the per-session observation record: identity, spawning parent
	// tool call, delegation mode and terminal state. Order is by session id.
	Children []ChildSession
	// ObservationCursor is the parent timeline's delivery cursor at the moment
	// this turn settled. The durable projection resumes after it, so events the
	// turn already read are never applied twice. Empty means the host did not
	// report a cursor; the projection then has to fall back to event-identity
	// dedupe alone.
	ObservationCursor string
	// ObservationStartCursor is the parent timeline cursor at the moment this
	// turn started, before its first event. A live stream can drop events that
	// belong to the root/parent alias (the harness emits the turn's tool calls
	// under the root session while the run watches a runtime continuation), so a
	// run whose live stream saw no child must let the durable projection replay
	// the turn from here instead of resuming at ObservationCursor, which is
	// already past the child SessionStarted. ObservationStartKnown distinguishes
	// an empty cursor (replay from the beginning) from "the executor did not
	// report one".
	ObservationStartCursor string
	ObservationStartKnown  bool
	// ParentToolCalls are the tool-call ids this turn saw. A subagent
	// SessionStarted is only accepted by the projection when it names one of
	// them, so a child spawned by an earlier turn of a long session is never
	// rebound to this run.
	ParentToolCalls []string
	// JudgeJEV / JudgeLLM are the harness judges' own token usage seen in the
	// turn. They are kept out of Tokens/InputTokens/... on purpose: the judge
	// judged the run, it is not the run (docs/01 §10.5). The journal has the
	// per-call detail as kind=judge_usage.
	JudgeJEV JudgeUsage
	JudgeLLM JudgeUsage
	// ContextTokens is the largest context size reported during the turn; it is
	// the peak pressure the run reached, not a completion percentage.
	ContextTokens int
	// ContextWindow is the model window the harness resolved for this turn. It
	// is the same number the harness compacts against, so the 85% handoff line
	// does not depend on a duplicated model table (D80).
	ContextWindow int
	// FinalContextTokens is the last context size the harness reported in the
	// turn. It is what the next commander round measures pressure against:
	// ContextTokens can be a pre-compaction peak and would schedule a second
	// handoff after the context was already reset.
	FinalContextTokens int
	// Compacted reports that the harness completed a context compaction during
	// this turn (a compact_end status carrying the typed detail). The next
	// commander round is then a "continue from your note" round, not a fresh
	// investigation. CompactError keeps a failed compaction distinct from one
	// that never ran.
	Compacted     bool
	CompactBefore int
	CompactAfter  int
	CompactKept   int
	CompactError  string
	// Text is the last assistant message: what the run said it did.
	Text string
	// LastState is the last status payload (compaction / context-budget
	// warnings). It is recorded on the run so a human can see why it was
	// steered or split, without replaying the whole log.
	LastState string
	// ResumeGone is set when the run asked to continue a session the host no
	// longer has (restart / DB replaced: the host answers NOT_FOUND). It is
	// structured, not parsed from prose, so dispatch can fall back to a fresh
	// session once and record that it did.
	ResumeGone bool
}

// ChildUsage is one run's subagent token subtotal. It uses the same
// reported/unknown contract as the run fields it is folded into.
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

// ChildSession is one observed subagent session under a run. It is an
// observation record, not a ledger entity: the ledger run stays the unit of
// settlement, and the journal keeps every child event with its own identity.
type ChildSession struct {
	SessionID        string `json:"session_id"`
	ParentToolCallID string `json:"parent_tool_call_id,omitempty"`
	RunMode          string `json:"run_mode,omitempty"`
	ContextMode      string `json:"context_mode,omitempty"`
	Ended            bool   `json:"ended,omitempty"`
	// Closed is the session-level terminal (session_ended). Ended only means a
	// turn finished; an async child can run another turn after it.
	Closed bool       `json:"closed,omitempty"`
	Usage  ChildUsage `json:"usage,omitempty"`
	// Turns keeps the per-turn usage behind Usage. A projection that observes
	// the child's late terminal needs the turn it belongs to: replacing the
	// same turn's total is idempotent, adding it a second time is not.
	Turns []ChildTurn `json:"turns,omitempty"`
}

// ChildTurn is one turn of a child session. Generation distinguishes a reuse of
// the same turn id: the harness may repeat ids across executions, and two turns
// that happen to share an id are still two turns.
type ChildTurn struct {
	ID         string     `json:"id"`
	Generation int        `json:"generation,omitempty"`
	Ended      bool       `json:"ended,omitempty"`
	Usage      ChildUsage `json:"usage,omitempty"`
}

// TurnKey is the identity of one turn inside a child session.
func (t ChildTurn) TurnKey() string {
	return t.ID + "#" + strconv.Itoa(t.Generation)
}

type Executor interface {
	Name() string
	Run(ctx context.Context, req Request, emit func(Event)) (Result, error)
}

// ResolveNode asks an executor which node a request would land on. Callers that
// record a run use it so the ledger says where work happened, not where it was
// hoped to happen.
func ResolveNode(ex Executor, requested string) string {
	if na, ok := ex.(NodeAware); ok {
		return na.ResolveNode(requested)
	}
	if strings.TrimSpace(requested) == "" {
		return "local"
	}
	return requested
}
