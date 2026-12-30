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

const MaxTurnsCap = 500

const (
	UsageFromTurnFinal     = "turn_final"
	UsageFromObservedCalls = "observed_calls"
)

const (
	SessionActivityActive  = "active"
	SessionActivityEnded   = "ended"
	SessionActivityUnknown = "unknown"
)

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

func StoppedCauseOf(ctx context.Context) StoppedCause {
	var stopped StoppedCause
	if errors.As(context.Cause(ctx), &stopped) {
		return stopped
	}
	return StoppedCause{}
}

func StopEndsChildren(purpose, cause string) bool {
	if purpose != "" {
		return false
	}
	return cause != model.CancelCauseSteer
}

const JournalSchemaVersion = 1

const (
	KindPrompt       = "prompt"
	KindMessage      = "message"
	KindMessageDelta = "message_delta"
	KindReasoning    = "reasoning"
	KindToolCall     = "tool_call"
	KindToolResult   = "tool_result"
	KindTurnStart    = "turn_started"
	KindTurnEnd      = "turn_ended"
	KindUsage        = "usage"
	KindError        = "error"
	KindStatus       = "status"
	KindSession      = "session_started"
	KindSessionEnd   = "session_ended"
	KindRaw          = "raw"
	KindJudgeUsage   = "judge_usage"

	KindGuardrailDecision = "guardrail_decision"
	KindGuardrailReview   = "guardrail_review"
)

const (
	JudgeJEV = "jev"
	JudgeLLM = "llm"

	EmitterGuardrail    = "guardrail"
	EmitterGuardrailLLM = "guardrail-llm"
)

func JudgeOf(emitter string) string {
	switch strings.ToLower(strings.TrimSpace(emitter)) {
	case EmitterGuardrail:
		return JudgeJEV
	case EmitterGuardrailLLM:
		return JudgeLLM
	}
	return ""
}

type Event struct {
	MessageID                 string          `json:"message_id,omitempty"`
	ID                        string          `json:"event_id,omitempty"`
	TurnID                    string          `json:"turn_id,omitempty"`
	TurnGeneration            int             `json:"turn_generation,omitempty"`
	SessionActivity           string          `json:"session_activity,omitempty"`
	ObservationCursor         string          `json:"observation_cursor,omitempty"`
	Native                    *tool.Artifact  `json:"-"`
	NativeEventID             string          `json:"-"`
	ArtifactRef               string          `json:"artifact_ref,omitempty"`
	NativeFlow                *traffic.Flow   `json:"-"`
	NativeOperation           *operation.Ref  `json:"-"`
	FlowRef                   string          `json:"flow_ref,omitempty"`
	Kind                      string          `json:"kind"`
	SessionID                 string          `json:"session_id,omitempty"`
	ParentSessionID           string          `json:"parent_session_id,omitempty"`
	ParentToolCallID          string          `json:"parent_tool_call_id,omitempty"`
	RunMode                   string          `json:"run_mode,omitempty"`
	ContextMode               string          `json:"context_mode,omitempty"`
	Compact                   *CompactInfo    `json:"compact,omitempty"`
	Emitter                   string          `json:"emitter,omitempty"`
	At                        time.Time       `json:"at"`
	Tool                      string          `json:"tool,omitempty"`
	CallID                    string          `json:"call_id,omitempty"`
	DurationMs                int             `json:"duration_ms,omitempty"`
	Role                      string          `json:"role,omitempty"`
	Text                      string          `json:"text,omitempty"`
	V                         int             `json:"v,omitempty"`
	Warning                   string          `json:"warning,omitempty"`
	OK                        *bool           `json:"ok,omitempty"`
	StopReason                string          `json:"stop_reason,omitempty"`
	State                     string          `json:"state,omitempty"`
	EvalRound                 int             `json:"eval_round,omitempty"`
	EvalMaxRounds             int             `json:"eval_max_rounds,omitempty"`
	EvalPass                  *bool           `json:"eval_pass,omitempty"`
	EvalReason                string          `json:"eval_reason,omitempty"`
	EvalError                 string          `json:"eval_error,omitempty"`
	GuardrailAction           string          `json:"guardrail_action,omitempty"`
	GuardrailReason           string          `json:"guardrail_reason,omitempty"`
	GuardrailTool             string          `json:"guardrail_tool,omitempty"`
	GuardrailState            string          `json:"guardrail_state,omitempty"`
	GuardrailCallID           string          `json:"guardrail_call_id,omitempty"`
	GuardrailOperationID      string          `json:"guardrail_operation_id,omitempty"`
	GuardrailExpiresAt        *time.Time      `json:"guardrail_expires_at,omitempty"`
	GuardrailResolutionSource string          `json:"guardrail_resolution_source,omitempty"`
	Judge                     string          `json:"judge,omitempty"`
	Input                     int             `json:"input,omitempty"`
	Output                    int             `json:"output,omitempty"`
	Total                     int             `json:"total,omitempty"`
	Tokens                    int             `json:"tokens,omitempty"`
	InputTokens               int             `json:"input_tokens,omitempty"`
	OutputTokens              int             `json:"output_tokens,omitempty"`
	CachedInputTokens         int             `json:"cached_input_tokens,omitempty"`
	CacheWriteTokens          int             `json:"cache_write_tokens,omitempty"`
	UsageRequests             int             `json:"usage_requests,omitempty"`
	UsageMissing              int             `json:"usage_missing,omitempty"`
	ContextTokens             int             `json:"context_tokens,omitempty"`
	ContextWindow             int             `json:"context_window,omitempty"`
	Raw                       json.RawMessage `json:"raw,omitempty"`
}

type Request struct {
	IntentID   string
	Prompt     string
	Goal       string
	WorkDir    string
	Node       string
	Purpose    string
	Resume     bool
	Skills     []string
	Eval       string
	EvalRounds string
	MaxTurns   int
}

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
	Default     bool   `json:"default,omitempty"`
	Transport   string `json:"transport,omitempty"`
	Endpoint    string `json:"endpoint,omitempty"`
	Bin         string `json:"bin,omitempty"`
}

type NodeAware interface {
	Nodes() []NodeInfo
	ResolveNode(requested string) string
}

type NodeDiscovery interface{ RefreshNodes(context.Context) error }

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

type TerminalNode interface {
	TerminalEndpoint(nodeID string) (baseURL, token, agent string, ok bool)
}

type Resumable interface {
	CanResume(node, workDir string) bool
}

func CanResume(ex Executor, node, workDir string) bool {
	if r, ok := ex.(Resumable); ok {
		return r.CanResume(node, workDir)
	}
	return false
}

func IsCompactionState(state string) bool {
	return strings.Contains(strings.ToLower(strings.TrimSpace(state)), "compact")
}

type JudgeUsage struct {
	Tokens       int
	InputTokens  int
	OutputTokens int
	Calls        int
}

type CompactInfo struct {
	Error        string `json:"error,omitempty"`
	KeptMessages int    `json:"kept_messages,omitempty"`
	TokensBefore int    `json:"tokens_before,omitempty"`
	TokensAfter  int    `json:"tokens_after,omitempty"`
}

type Result struct {
	LedgerRunID            string
	ExitCode               int
	Events                 int
	Output                 string
	StopReason             string
	IsError                bool
	FailureClass           string
	Tokens                 int
	InputTokens            int
	OutputTokens           int
	CachedInputTokens      int
	CacheWriteTokens       int
	UsageRequests          int
	UsageMissing           int
	UsageKnown             bool
	UsageSource            string
	EvalRounds             int
	EvalMaxRounds          int
	EvalPass               *bool
	EvalReason             string
	EvalStop               *model.EvalStop
	SessionActivity        string
	ChildUsage             ChildUsage
	Children               []ChildSession
	ObservationCursor      string
	ObservationStartCursor string
	ObservationStartKnown  bool
	ParentToolCalls        []string
	JudgeJEV               JudgeUsage
	JudgeLLM               JudgeUsage
	ContextTokens          int
	ContextWindow          int
	FinalContextTokens     int
	Compacted              bool
	CompactionUnknown      bool
	CompactBefore          int
	CompactAfter           int
	CompactKept            int
	CompactError           string
	Text                   string
	LastState              string
	ResumeGone             bool
}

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

type ChildSession struct {
	SessionID        string      `json:"session_id"`
	ParentToolCallID string      `json:"parent_tool_call_id,omitempty"`
	RunMode          string      `json:"run_mode,omitempty"`
	ContextMode      string      `json:"context_mode,omitempty"`
	Ended            bool        `json:"ended,omitempty"`
	Closed           bool        `json:"closed,omitempty"`
	Usage            ChildUsage  `json:"usage,omitempty"`
	Turns            []ChildTurn `json:"turns,omitempty"`
}

type ChildTurn struct {
	ID         string     `json:"id"`
	Generation int        `json:"generation,omitempty"`
	Ended      bool       `json:"ended,omitempty"`
	Usage      ChildUsage `json:"usage,omitempty"`
}

func (t ChildTurn) TurnKey() string {
	return t.ID + "#" + strconv.Itoa(t.Generation)
}

type Executor interface {
	Name() string
	Run(ctx context.Context, req Request, emit func(Event)) (Result, error)
}

func ResolveNode(ex Executor, requested string) string {
	if na, ok := ex.(NodeAware); ok {
		return na.ResolveNode(requested)
	}
	if strings.TrimSpace(requested) == "" {
		return "local"
	}
	return requested
}
