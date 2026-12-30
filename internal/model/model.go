package model

import (
	"fmt"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	SeverityCritical = "critical"
	SeverityHigh     = "high"
	SeverityMedium   = "medium"
	SeverityLow      = "low"
)

func NormalizeSeverity(raw string) string {
	switch v := strings.ToLower(strings.TrimSpace(raw)); v {
	case SeverityCritical, SeverityHigh, SeverityMedium, SeverityLow:
		return v
	}
	return ""
}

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

const MaxSeverityBasisRunes = 500

func NormalizeSeverityBasis(raw string) (string, bool) {
	value := strings.TrimSpace(raw)
	if value == "" {
		return "", true
	}
	if utf8.RuneCountInString(value) > MaxSeverityBasisRunes {
		return "", false
	}
	return value, true
}

const (
	StatusPending = "pending"
	StatusRunning = "running"
	StatusWaiting = "waiting"
	StatusDone    = "done"
	StatusParked  = "parked"
)

const (
	RunRunning  = "running"
	RunDone     = "done"
	RunFailed   = "failed"
	RunCanceled = "canceled"
)

const (
	CancelCauseSteer          = "steer"
	CancelCauseRetry          = "retry"
	CancelCausePark           = "park"
	CancelCauseHandoff        = "handoff"
	CancelCauseRestart        = "restart"
	CancelCauseWatchdog       = "watchdog"
	CancelCauseOperator       = "operator"
	CancelCauseProjectStop    = "project_stop"
	CancelCauseWorkerKill     = "worker_kill"
	CancelCausePause          = "pause"
	CancelCauseOperatorWait   = "operator_wait"
	CancelCauseModelStall     = "model_stall"
	CancelCauseRoundTimeout   = "round_timeout"
	CancelCauseEvalNoProgress = "eval_no_progress"
	CancelCauseEvalBudget     = "eval_budget"
	CancelCauseEvalError      = "eval_failed"
)

const (
	OriginDeclared  = "declared"
	OriginDerived   = "derived"
	OriginHeuristic = "heuristic"
	OriginUnknown   = "unknown"
)

func OriginLabel(raw string) string {
	switch raw {
	case OriginDeclared, OriginDerived, OriginHeuristic:
		return raw
	default:
		return OriginUnknown
	}
}

type Interjection struct {
	At         time.Time `json:"at"`
	Text       string    `json:"text"`
	RefFact    string    `json:"ref_fact,omitempty"`
	RefFactIDs []string  `json:"ref_fact_ids,omitempty"`
	Interrupt  bool      `json:"interrupt,omitempty"`
	MessageID  string    `json:"message_id,omitempty"`
}

const (
	IntentNoteRetry  = "retry"
	IntentNoteSteer  = "steer"
	IntentNoteSettle = "settle"
)

const (
	StopActorOperator  = "operator"
	StopActorCommander = "commander"
	StopActorWatchdog  = "watchdog"
)

type IntentNote struct {
	At         time.Time `json:"at"`
	Kind       string    `json:"kind"`
	Text       string    `json:"text"`
	RefFact    string    `json:"ref_fact,omitempty"`
	RefFactIDs []string  `json:"ref_fact_ids,omitempty"`
}

type Intent struct {
	ContextFactIDs       []string          `json:"context_fact_ids,omitempty"`
	PinnedFactIDs        []string          `json:"pinned_fact_ids,omitempty"`
	InterestEntityRefs   []string          `json:"interest_entity_refs,omitempty"`
	ContextVersion       uint64            `json:"context_version"`
	EditVersion          uint64            `json:"edit_version"`
	EditedBy             string            `json:"edited_by,omitempty"`
	ID                   string            `json:"id"`
	Title                string            `json:"title"`
	Description          string            `json:"description"`
	Doc                  string            `json:"doc,omitempty"`
	ParentIntentID       string            `json:"parent_intent_id,omitempty"`
	FromFactIDs          []string          `json:"from_fact_ids,omitempty"`
	FromFactClaims       map[string]uint64 `json:"from_fact_claims,omitempty"`
	Skills               []string          `json:"skills,omitempty"`
	Eval                 string            `json:"eval,omitempty"`
	EvalRounds           string            `json:"eval_rounds,omitempty"`
	MaxTurns             int               `json:"max_turns,omitempty"`
	Node                 string            `json:"node,omitempty"`
	Profile              string            `json:"profile,omitempty"`
	CreatedBy            string            `json:"created_by_participant_id,omitempty"`
	Wait                 *Wait             `json:"wait,omitempty"`
	HandoffVersion       int               `json:"handoff_version,omitempty"`
	HandoffOperation     string            `json:"handoff_operation,omitempty"`
	Handoff              *Handoff          `json:"handoff,omitempty"`
	Status               string            `json:"status"`
	StoppedBy            string            `json:"stopped_by,omitempty"`
	StoppedReason        string            `json:"stopped_reason,omitempty"`
	Attempts             int               `json:"attempts"`
	SteerCount           int               `json:"steer_count,omitempty"`
	SayCount             int               `json:"say_count,omitempty"`
	Interjections        []Interjection    `json:"interjections,omitempty"`
	Notes                []IntentNote      `json:"notes,omitempty"`
	ClaimedBy            string            `json:"claimed_by,omitempty"`
	ParkReason           string            `json:"park_reason,omitempty"`
	ParkedPremiseFactIDs []string          `json:"parked_premise_fact_ids,omitempty"`
	ParkedPremiseClaims  map[string]uint64 `json:"parked_premise_claims,omitempty"`
	ParkedAt             *time.Time        `json:"parked_at,omitempty"`
	DoneDeclaredBy       string            `json:"done_declared_by,omitempty"`
	DoneNote             string            `json:"done_note,omitempty"`
	DoneFactIDs          []string          `json:"done_fact_ids,omitempty"`
	DoneRunIDs           []string          `json:"done_run_ids,omitempty"`
	DoneAt               *time.Time        `json:"done_at,omitempty"`
	DoneFactClaims       map[string]uint64 `json:"done_fact_claims,omitempty"`
	DoneReceiptStale     bool              `json:"done_receipt_stale,omitempty"`
	DoneReceiptChanged   []string          `json:"done_receipt_changed,omitempty"`
	RunID                string            `json:"run_id,omitempty"`
	CreatedAt            time.Time         `json:"created_at"`
	UpdatedAt            time.Time         `json:"updated_at"`
}

func (in Intent) DoneDeclared() bool { return in.DoneDeclaredBy != "" }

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

type Wait struct {
	Actions         []string      `json:"actions,omitempty"`
	Operator        *OperatorWait `json:"operator,omitempty"`
	Mode            string        `json:"mode,omitempty"`
	Deadline        *time.Time    `json:"deadline,omitempty"`
	RegisteredAt    time.Time     `json:"registered_at"`
	RegisteredByRun string        `json:"registered_by_run,omitempty"`
	WakePending     bool          `json:"wake_pending,omitempty"`
	WakeReason      string        `json:"wake_reason,omitempty"`
	Results         []WaitResult  `json:"results,omitempty"`
}

type OperatorWait struct {
	ID          string     `json:"id"`
	Request     string     `json:"request"`
	AccessIDs   []string   `json:"access_ids,omitempty"`
	Response    string     `json:"response,omitempty"`
	Resolution  string     `json:"resolution,omitempty"`
	CompletedAt *time.Time `json:"completed_at,omitempty"`
}

const (
	OperatorCompleted   = "completed"
	OperatorUnavailable = "unavailable"
)

type OperatorRequest struct {
	ID              string     `json:"id"`
	Action          string     `json:"action,omitempty"`
	Asset           string     `json:"asset,omitempty"`
	Impact          string     `json:"impact,omitempty"`
	Authorization   string     `json:"authorization,omitempty"`
	Status          string     `json:"status"`
	Generic         bool       `json:"generic,omitempty"`
	RequestedBy     string     `json:"requested_by,omitempty"`
	Resolution      string     `json:"resolution,omitempty"`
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

const (
	WaitAll = "all"
	WaitAny = "any"

	WaitReasonTimeout = "timeout"
)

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

func Settled(status string) bool {
	switch status {
	case StatusDone, StatusParked:
		return true
	}
	return false
}

type DeclarationInvocation struct {
	RunID     string `json:"run_id,omitempty"`
	SessionID string `json:"session_id,omitempty"`
	TurnID    string `json:"turn_id,omitempty"`
	CallID    string `json:"call_id,omitempty"`
}

type FactScope struct {
	Kind  string `json:"kind"`
	Value string `json:"value"`
}

const (
	ScopeEndpoint = "endpoint"
	ScopePrefix   = "prefix"
	ScopeHost     = "host"
	ScopeService  = "service"
	ScopeRepo     = "repo"
	ScopeFile     = "file"
	ScopeCommit   = "commit"
)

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
	case ScopeService, ScopeRepo, ScopeFile, ScopeCommit:
		if value == "" {
			return nil, fmt.Sprintf("scope 无效：kind=%s 的 value 不能为空", kind)
		}
		if strings.ContainsAny(value, "\r\n\t\x00") {
			return nil, fmt.Sprintf("scope 无效：kind=%s 的 value 不能包含换行或制表符", kind)
		}
	default:
		return nil, fmt.Sprintf("scope 无效：kind 只能是 endpoint|prefix|host|service|repo|file|commit（kind=%q）", s.Kind)
	}
	return &FactScope{Kind: kind, Value: value}, ""
}

func (s *FactScope) Label() string {
	if s == nil {
		return ""
	}
	return s.Kind + ":" + s.Value
}

func (f Fact) Result() string {
	for _, tag := range f.Tags {
		if strings.HasPrefix(tag, ResultPrefix) {
			return strings.TrimSpace(strings.TrimPrefix(tag, ResultPrefix))
		}
	}
	return ""
}

const (
	FactTitleRunes   = 24
	FactSummaryRunes = 400
)

type Fact struct {
	DeclarationID         string                 `json:"declaration_id,omitempty"`
	Invocation            *DeclarationInvocation `json:"invocation,omitempty"`
	ClaimVersion          uint64                 `json:"claim_version"`
	ClaimEnteredAt        *time.Time             `json:"claim_entered_at,omitempty"`
	ClaimHash             string                 `json:"claim_hash"`
	ObservedAt            *time.Time             `json:"observed_at,omitempty"`
	EffectiveAt           *time.Time             `json:"effective_at,omitempty"`
	ExecutionContextRef   string                 `json:"execution_context_ref,omitempty"`
	EntityRef             string                 `json:"entity_ref,omitempty"`
	AppliesTo             *FactScope             `json:"applies_to,omitempty"`
	SourceRunID           string                 `json:"source_run_id,omitempty"`
	DeclarationRef        string                 `json:"declaration_ref,omitempty"`
	ID                    string                 `json:"id"`
	IntentID              string                 `json:"intent_id"`
	Kind                  string                 `json:"kind"`
	Title                 string                 `json:"title"`
	Summary               string                 `json:"summary"`
	SummaryTruncated      bool                   `json:"summary_truncated,omitempty"`
	Withheld              *FactWithheld          `json:"withheld,omitempty"`
	Doc                   string                 `json:"doc,omitempty"`
	DeclaredConfidence    string                 `json:"declared_confidence,omitempty"`
	ConfidenceSource      string                 `json:"confidence_source,omitempty"`
	ClaimForm             string                 `json:"claim_form,omitempty"`
	Origin                string                 `json:"origin,omitempty"`
	Severity              string                 `json:"severity,omitempty"`
	SeverityBasis         string                 `json:"severity_basis,omitempty"`
	SourceRef             string                 `json:"source_ref,omitempty"`
	Proof                 string                 `json:"proof,omitempty"`
	ProofSource           string                 `json:"proof_source,omitempty"`
	EvidenceIDs           []string               `json:"evidence_ids,omitempty"`
	PendingEvidence       []string               `json:"pending_evidence,omitempty"`
	Premises              []Premise              `json:"premises,omitempty"`
	PremisesRecorded      bool                   `json:"premises_recorded,omitempty"`
	Tags                  []string               `json:"tags,omitempty"`
	Refs                  []Ref                  `json:"refs,omitempty"`
	RetractedAt           *time.Time             `json:"retracted_at,omitempty"`
	RetractedBy           string                 `json:"retracted_by,omitempty"`
	RetractedRunID        string                 `json:"retracted_run_id,omitempty"`
	RetractionReason      string                 `json:"retraction_reason,omitempty"`
	RetractedClaimVersion uint64                 `json:"retracted_claim_version,omitempty"`
	CreatedAt             time.Time              `json:"created_at"`
}

func (f Fact) Withdrawn() bool { return f.RetractedAt != nil }

type Premise struct {
	FactID       string `json:"fact_id"`
	ClaimVersion uint64 `json:"claim_version"`
}

func (f Fact) Unusable() bool { return f.Withdrawn() }

const AssumptionLabel = "假设（推断）"

func (f Fact) Assumption() bool { return f.DeclaredConfidence == "inferred" }

const ValueSourceDeclared = "declared"

const (
	ValueStateNotRecorded      = "not_recorded"
	ValueStateDeclared         = "declared"
	ValueStateLegacyUnrecorded = "legacy_unrecorded"
)

func valueSourceState(value, source, necessarilyExplicit string) string {
	if value == "" {
		return ValueStateNotRecorded
	}
	if source == ValueSourceDeclared || value == necessarilyExplicit {
		return ValueStateDeclared
	}
	return ValueStateLegacyUnrecorded
}

func (f Fact) ConfidenceState() string {
	return valueSourceState(f.DeclaredConfidence, f.ConfidenceSource, "inferred")
}

func (f Fact) ProofState() string {
	return valueSourceState(f.Proof, f.ProofSource, "static")
}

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

const (
	ClaimFormObservation    = "observation"
	ClaimFormGeneralization = "generalization"
	ClaimFormHypothesis     = "hypothesis"
)

func NormalizeClaimForm(raw string) (string, string) {
	value := strings.ToLower(strings.TrimSpace(raw))
	switch value {
	case "", ClaimFormObservation, ClaimFormGeneralization, ClaimFormHypothesis:
		return value, ""
	}
	return "", fmt.Sprintf("claim_form 只能是 observation|generalization|hypothesis（得到 %q）", raw)
}

type Ref struct {
	Scheme  string `json:"scheme"`
	Locator string `json:"locator"`
}

const (
	RefFile     = "file"
	RefURL      = "url"
	RefArtifact = "artifact"
)

type Playbook struct {
	Archived         bool                   `json:"archived,omitempty"`
	SourceRunID      string                 `json:"source_run_id,omitempty"`
	FromFactVersions map[string]uint64      `json:"from_fact_versions,omitempty"`
	FromFactClaims   map[string]uint64      `json:"from_fact_claims,omitempty"`
	Confirmations    []PlaybookConfirmation `json:"confirmations,omitempty"`
	ContentVersion   uint64                 `json:"content_version"`
	Curations        []PlaybookCuration     `json:"curations,omitempty"`
	SourceChanged    bool                   `json:"source_changed,omitempty"`
	SourceChange     string                 `json:"source_change,omitempty"`
	ContentChanged   bool                   `json:"content_changed,omitempty"`
	ContentChange    string                 `json:"content_change,omitempty"`
	Pattern          *ExperiencePattern     `json:"pattern,omitempty"`
	RequiredTags     []string               `json:"required_tags,omitempty"`
	ID               string                 `json:"id"`
	Title            string                 `json:"title"`
	When             string                 `json:"when"`
	Doc              string                 `json:"doc,omitempty"`
	Tags             []string               `json:"tags,omitempty"`
	Outcome          string                 `json:"outcome,omitempty"`
	Origin           string                 `json:"origin"`
	Status           string                 `json:"status"`
	FromFactIDs      []string               `json:"from_fact_ids,omitempty"`
	IntentID         string                 `json:"intent_id,omitempty"`
	CreatedAt        time.Time              `json:"created_at"`
	UpdatedAt        time.Time              `json:"updated_at"`
}

type PlaybookConfirmation struct {
	At             time.Time         `json:"at"`
	Origin         string            `json:"origin,omitempty"`
	SourceRunID    string            `json:"source_run_id,omitempty"`
	FromFactIDs    []string          `json:"from_fact_ids"`
	FromFactClaims map[string]uint64 `json:"from_fact_claims,omitempty"`
	ContentVersion uint64            `json:"content_version"`
	ContentHash    string            `json:"content_hash,omitempty"`
}

type PlaybookCuration struct {
	At     time.Time `json:"at"`
	By     string    `json:"by"`
	Action string    `json:"action"`
	Reason string    `json:"reason,omitempty"`
}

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

const (
	PlaybookFromExecutor  = "executor"
	PlaybookFromCommander = "commander"

	PlaybookConfirmed = "confirmed"
	PlaybookCandidate = "candidate"
	PlaybookRetired   = "retired"

	PlaybookSuccess = "success"
	PlaybookDeadEnd = "dead_end"
)

const (
	PlaybookCurateEdit    = "edit"
	PlaybookCurateArchive = "archive"
	PlaybookCurateRestore = "restore"
	PlaybookCurateRetire  = "retire"
)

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
	Durable             bool     `json:"durable,omitempty"`
	InstructionID       string   `json:"instruction_id,omitempty"`
	InstructionVersion  uint64   `json:"instruction_version,omitempty"`
	ID                  string   `json:"id"`
	Seq                 uint64   `json:"seq"`

	ProjectID string `json:"project_id"`

	FromParticipantID string `json:"from_participant_id"`
	FromRunID         string `json:"from_run_id,omitempty"`
	FromGeneration    int    `json:"from_generation,omitempty"`

	ToParticipantID string `json:"to_participant_id"`
	ToGeneration    int    `json:"to_generation,omitempty"`

	Kind string `json:"kind,omitempty"`
	Text string `json:"text"`

	FactRefs  []string `json:"fact_refs,omitempty"`
	InReplyTo string   `json:"in_reply_to,omitempty"`

	Interrupt bool `json:"interrupt,omitempty"`

	IdempotencyKey string `json:"idempotency_key,omitempty"`

	EventID string   `json:"event_id,omitempty"`
	Chain   []string `json:"chain,omitempty"`

	Status               string            `json:"status"`
	DeliveryID           string            `json:"delivery_id,omitempty"`
	DeliveredRunID       string            `json:"delivered_run_id,omitempty"`
	DeliveryPath         string            `json:"delivery_path,omitempty"`
	CurrentDeliveryRunID string            `json:"current_delivery_run_id,omitempty"`
	Deliveries           []MessageDelivery `json:"deliveries,omitempty"`
	Redeliveries         int               `json:"redeliveries,omitempty"`
	Error                string            `json:"error,omitempty"`

	CreatedAt       time.Time  `json:"created_at"`
	UpdatedAt       time.Time  `json:"updated_at"`
	AckedAt         *time.Time `json:"acked_at,omitempty"`
	AckedDeliveryID string     `json:"acked_delivery_id,omitempty"`
	AckedRunID      string     `json:"acked_run_id,omitempty"`
}

const (
	MessageQueued    = "queued"
	MessageSending   = "sending"
	MessageAccepted  = "accepted"
	MessageConfirmed = "confirmed"
	MessageUnknown   = "unknown"
)

const (
	MessageQuestion = "question"
	MessageUpdate   = "update"
	MessageResult   = "result"
	MessageNote     = "note"
)

type EvidenceConditions struct {
	Auth      string           `json:"auth,omitempty"`
	Principal string           `json:"principal,omitempty"`
	Request   *EvidenceRequest `json:"request,omitempty"`
}

type EvidenceRequest struct {
	Method string   `json:"method,omitempty"`
	Path   string   `json:"path,omitempty"`
	Params []string `json:"params,omitempty"`
}

const (
	AuthAnonymous = "anonymous"
	AuthToken     = "token"
	AuthRole      = "role"
)

func NormalizeConditions(c *EvidenceConditions) (*EvidenceConditions, string) {
	if c == nil {
		return nil, ""
	}
	out := &EvidenceConditions{
		Auth:      strings.ToLower(strings.TrimSpace(c.Auth)),
		Principal: strings.TrimSpace(c.Principal),
	}
	var warning string
	switch out.Auth {
	case "", AuthAnonymous, AuthToken, AuthRole:
	default:
		out.Auth = ""
		warning = "auth 不是 anonymous、token 或 role，未记录此字段，其他有效条件保留"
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
		return nil, warning
	}
	return out, warning
}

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

type Evidence struct {
	ID         string              `json:"id"`
	RunID      string              `json:"run_id"`
	IntentID   string              `json:"intent_id"`
	Name       string              `json:"name"`
	Mime       string              `json:"mime,omitempty"`
	Size       int64               `json:"size"`
	URI        string              `json:"uri"`
	Conditions *EvidenceConditions `json:"conditions,omitempty"`
	Digest     string              `json:"digest,omitempty"`
	SourceURI  string              `json:"source_uri,omitempty"`
	From       string              `json:"from,omitempty"`
	CreatedAt  time.Time           `json:"created_at"`
}

const (
	ReceiptObserved     = "observed"
	ReceiptMissing      = "missing"
	ReceiptUnattributed = "unattributed"
	ReceiptExcluded     = "excluded"
)

const (
	CoverageModeAny = "any"
	CoverageModeAll = "all"
)

type CoverageMember struct {
	Key       string `json:"key"`
	Label     string `json:"label,omitempty"`
	Condition string `json:"condition,omitempty"`
}

type CoverageExclusion struct {
	Key    string `json:"key"`
	Reason string `json:"reason"`
}

type CoverageManifest struct {
	Revision uint64              `json:"revision,omitempty"`
	Mode     string              `json:"mode"`
	Source   string              `json:"source"`
	Members  []CoverageMember    `json:"members,omitempty"`
	Excluded []CoverageExclusion `json:"excluded,omitempty"`
}

type ManifestReceipt struct {
	Mode         string        `json:"mode"`
	Source       string        `json:"source,omitempty"`
	Revision     uint64        `json:"revision,omitempty"`
	Total        int           `json:"total"`
	Observed     int           `json:"observed"`
	Missing      int           `json:"missing"`
	Unattributed int           `json:"unattributed,omitempty"`
	Excluded     int           `json:"excluded,omitempty"`
	Satisfied    bool          `json:"satisfied,omitempty"`
	Items        []ReceiptItem `json:"items,omitempty"`
	Exclusions   []ReceiptItem `json:"exclusions,omitempty"`
}

type CoverageReceipt struct {
	At            time.Time          `json:"at"`
	GoalRevision  uint64             `json:"goal_revision,omitempty"`
	ScopeRevision uint64             `json:"scope_revision,omitempty"`
	TotalKnown    bool               `json:"total_known"`
	Total         int                `json:"total,omitempty"`
	Covered       int                `json:"covered,omitempty"`
	Untested      int                `json:"untested,omitempty"`
	ObservedCells int                `json:"observed_cells,omitempty"`
	Full          []ReceiptItem      `json:"full_evidence,omitempty"`
	Partial       []ReceiptItem      `json:"partial_material,omitempty"`
	BlindSpots    []ReceiptItem      `json:"blind_spots,omitempty"`
	Excluded      []ReceiptExclusion `json:"excluded,omitempty"`
	Manifest      *ManifestReceipt   `json:"manifest,omitempty"`
	Note          string             `json:"note,omitempty"`
}

type ReceiptItem struct {
	Key              string   `json:"key,omitempty"`
	Status           string   `json:"status,omitempty"`
	Fact             string   `json:"fact,omitempty"`
	Title            string   `json:"title,omitempty"`
	Reason           string   `json:"reason,omitempty"`
	ReasonCode       string   `json:"reason_code,omitempty"`
	ClaimForm        string   `json:"claim_form,omitempty"`
	Assumption       bool     `json:"assumption,omitempty"`
	AssumptionLabel  string   `json:"assumption_label,omitempty"`
	FactClaimVersion uint64   `json:"fact_claim_version,omitempty"`
	EvidenceIDs      []string `json:"evidence_ids,omitempty"`
}

type GoalCoverage struct {
	Hosts        []string `json:"hosts,omitempty"`
	PathPrefixes []string `json:"path_prefixes,omitempty"`
	Conditions   []string `json:"conditions,omitempty"`
	Waivers      []string `json:"waivers,omitempty"`
}

type ReceiptExclusion struct {
	ID       string    `json:"id"`
	At       time.Time `json:"at"`
	Entities []string  `json:"entity_refs,omitempty"`
	Summary  string    `json:"summary,omitempty"`
}

type Goal struct {
	Closed            bool              `json:"closed,omitempty"`
	ClosedAt          *time.Time        `json:"closed_at,omitempty"`
	ClosedReason      string            `json:"closed_reason,omitempty"`
	InstructionRef    string            `json:"instruction_ref,omitempty"`
	CreatedByRun      string            `json:"created_by_run_id,omitempty"`
	UpdatedBy         string            `json:"updated_by,omitempty"`
	ID                string            `json:"id"`
	Statement         string            `json:"statement"`
	Start             string            `json:"start,omitempty"`
	Met               bool              `json:"met"`
	EvidenceID        string            `json:"evidence_id,omitempty"`
	Note              string            `json:"note,omitempty"`
	From              []string          `json:"from,omitempty"`
	FromClaimVersions map[string]uint64 `json:"from_claim_versions,omitempty"`
	CompletedAt       *time.Time        `json:"completed_at,omitempty"`
	MetByRun          string            `json:"met_by_run_id,omitempty"`
	QuantifiedTarget  string            `json:"quantified_target,omitempty"`
	CreatedAt         time.Time         `json:"created_at"`
	ReceiptStale      bool              `json:"receipt_stale,omitempty"`
	ReceiptChanged    []string          `json:"receipt_changed,omitempty"`
	Coverage          *CoverageReceipt  `json:"coverage_receipt,omitempty"`
	CoverageScope     *GoalCoverage     `json:"coverage_scope,omitempty"`
	CoverageManifest  *CoverageManifest `json:"coverage_manifest,omitempty"`
	IdempotencyKey    string            `json:"idempotency_key,omitempty"`
}

const ReviewKindAttempt = "attempt"

type Review struct {
	ClaimVersion uint64    `json:"claim_version"`
	ClaimHash    string    `json:"claim_hash"`
	ID           string    `json:"id"`
	FactID       string    `json:"fact_id"`
	Kind         string    `json:"kind,omitempty"`
	Verdict      string    `json:"verdict"`
	Notes        string    `json:"notes,omitempty"`
	Diagnostic   string    `json:"diagnostic,omitempty"`
	VerifierRun  string    `json:"verifier_run,omitempty"`
	CreatedAt    time.Time `json:"created_at"`
}

func (r Review) IsJudgment() bool { return r.Kind != ReviewKindAttempt }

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

func ReportedTokenTotal(total, input, output int) int {
	if total == 0 {
		return input + output
	}
	return total
}

type Handoff struct {
	ID      string `json:"id"`
	Version int    `json:"version"`

	FromRun        string `json:"from_run,omitempty"`
	FromProfile    string `json:"from_profile,omitempty"`
	FromGeneration int    `json:"from_generation,omitempty"`
	ToProfile      string `json:"to_profile,omitempty"`
	ToGeneration   int    `json:"to_generation,omitempty"`

	Note              string            `json:"note,omitempty"`
	Facts             []string          `json:"facts,omitempty"`
	FactVersions      map[string]uint64 `json:"fact_versions,omitempty"`
	FactClaimVersions map[string]uint64 `json:"fact_claim_versions,omitempty"`
	Evidence          []string          `json:"evidence,omitempty"`
	Attempts          []string          `json:"attempts,omitempty"`
	Wait              *Wait             `json:"wait,omitempty"`
	CreatedAt         time.Time         `json:"created_at"`
}

const MaxRunWarnings = 20

const (
	HandoffCompactions   = 2
	HandoffDryEvalRounds = 2
)

const (
	HandoffReasonCompactions   = "compactions"
	HandoffReasonDryEvalRounds = "dry_eval_rounds"
)

const AcceptanceStaleAfter = 30 * time.Minute

const (
	IngestSettled     = "settled"
	IngestPartial     = "partial"
	IngestUnavailable = "unavailable"
)

type PendingDeclaration struct {
	DeclarationID string   `json:"declaration_id,omitempty"`
	SourceRef     string   `json:"source_ref,omitempty"`
	Kind          string   `json:"kind,omitempty"`
	Title         string   `json:"title,omitempty"`
	Location      string   `json:"location,omitempty"`
	Reasons       []string `json:"reasons,omitempty"`
}

const (
	EvidenceLimitSourceProject  = "project"
	EvidenceLimitSourceInstance = "instance"
	EvidenceLimitSourceUnset    = "unset"
)

const (
	AutoEvidenceDeclared        = "declared"
	AutoEvidenceAutoRegistered  = "auto_registered"
	AutoEvidenceDuplicateDigest = "duplicate_digest"
	AutoEvidenceOmittedLimit    = "omitted_limit"
	AutoEvidenceNotNew          = "not_new"
	AutoEvidenceEmpty           = "empty"
	AutoEvidenceNonRegular      = "non_regular"
	AutoEvidenceExcludedDir     = "excluded_dir"
	AutoEvidenceExcludedFile    = "excluded_file"
	AutoEvidenceError           = "error"
)

type AutoEvidenceCounts struct {
	Total           int `json:"total"`
	Declared        int `json:"declared"`
	AutoRegistered  int `json:"auto_registered"`
	DuplicateDigest int `json:"duplicate_digest"`
	OmittedLimit    int `json:"omitted_limit"`
	NotNew          int `json:"not_new"`
	Empty           int `json:"empty"`
	NonRegular      int `json:"non_regular"`
	ExcludedDir     int `json:"excluded_dir"`
	ExcludedFile    int `json:"excluded_file"`
	Error           int `json:"error"`
}

func (c *AutoEvidenceCounts) Add(disposition string) {
	c.Total++
	switch disposition {
	case AutoEvidenceDeclared:
		c.Declared++
	case AutoEvidenceAutoRegistered:
		c.AutoRegistered++
	case AutoEvidenceDuplicateDigest:
		c.DuplicateDigest++
	case AutoEvidenceOmittedLimit:
		c.OmittedLimit++
	case AutoEvidenceNotNew:
		c.NotNew++
	case AutoEvidenceEmpty:
		c.Empty++
	case AutoEvidenceNonRegular:
		c.NonRegular++
	case AutoEvidenceExcludedDir:
		c.ExcludedDir++
	case AutoEvidenceExcludedFile:
		c.ExcludedFile++
	case AutoEvidenceError:
		c.Error++
	}
}

type AutoEvidenceEntry struct {
	Kind        string     `json:"kind"`
	Path        string     `json:"path"`
	Disposition string     `json:"disposition"`
	EvidenceID  string     `json:"evidence_id,omitempty"`
	Digest      string     `json:"digest,omitempty"`
	Size        *int64     `json:"size,omitempty"`
	ModTime     *time.Time `json:"mod_time,omitempty"`
	Error       string     `json:"error,omitempty"`
}

type AutoEvidenceHeader struct {
	Kind           string             `json:"kind"`
	Run            string             `json:"run"`
	Intent         string             `json:"intent"`
	EffectiveLimit int                `json:"effective_limit"`
	LimitSource    string             `json:"limit_source"`
	Since          *time.Time         `json:"since,omitempty"`
	At             time.Time          `json:"at"`
	Total          int                `json:"total"`
	Counts         AutoEvidenceCounts `json:"counts"`
}

type AutoEvidenceOutcome struct {
	EffectiveLimit int                `json:"effective_limit"`
	LimitSource    string             `json:"limit_source"`
	Manifest       string             `json:"manifest,omitempty"`
	ManifestError  string             `json:"manifest_error,omitempty"`
	ManifestAt     *time.Time         `json:"manifest_at,omitempty"`
	Counts         AutoEvidenceCounts `json:"counts"`
}

type IngestOutcome struct {
	Status             string               `json:"status"`
	Declared           int                  `json:"declared"`
	Facts              int                  `json:"facts"`
	Playbooks          int                  `json:"playbooks"`
	PersistedFacts     int                  `json:"persisted_facts"`
	PersistedEvidence  int                  `json:"persisted_evidence"`
	PersistedPlaybooks int                  `json:"persisted_playbooks"`
	CursorBefore       int64                `json:"cursor_before"`
	CursorAfter        int64                `json:"cursor_after"`
	Committed          bool                 `json:"committed"`
	Truncated          bool                 `json:"truncated,omitempty"`
	Bad                int                  `json:"bad,omitempty"`
	Pending            []PendingDeclaration `json:"pending,omitempty"`
	Reasons            []string             `json:"reasons,omitempty"`
	AutoEvidence       *AutoEvidenceOutcome `json:"auto_evidence,omitempty"`
	RecordedAt         time.Time            `json:"recorded_at"`
}

const (
	WaitDeliveryReady    = "ready"
	WaitDeliveryArchived = "archived"
	WaitDeliveryReceived = "received"
)

type WaitDelivery struct {
	Status     string     `json:"status"`
	Wait       *Wait      `json:"wait,omitempty"`
	BriefPath  string     `json:"brief_path,omitempty"`
	ReadyAt    *time.Time `json:"ready_at,omitempty"`
	ArchivedAt *time.Time `json:"archived_at,omitempty"`
	ReceivedAt *time.Time `json:"received_at,omitempty"`
}

func (d *WaitDelivery) Settled() bool {
	return d == nil || d.Status == WaitDeliveryReceived
}

const (
	BriefArchivePending     = "pending"
	BriefArchiveArchived    = "archived"
	BriefArchiveWriteFailed = "write_failed"
)

type BriefArchive struct {
	Status string    `json:"status"`
	Path   string    `json:"path,omitempty"`
	SHA256 string    `json:"sha256,omitempty"`
	Bytes  int       `json:"bytes,omitempty"`
	Error  string    `json:"error,omitempty"`
	At     time.Time `json:"at,omitempty"`
}

type EvalStop struct {
	Cause            string    `json:"cause"`
	Reason           string    `json:"reason"`
	Rounds           int       `json:"rounds"`
	DryRounds        int       `json:"dry_rounds"`
	RoundCap         int       `json:"round_cap,omitempty"`
	Tokens           int       `json:"tokens,omitempty"`
	ElapsedMs        int64     `json:"elapsed_ms,omitempty"`
	UnmeasuredRounds int       `json:"unmeasured_rounds,omitempty"`
	UnjudgedRounds   int       `json:"unjudged_rounds,omitempty"`
	At               time.Time `json:"at"`
}

type Run struct {
	ConfiguredModel          string                 `json:"configured_model,omitempty"`
	SessionModel             string                 `json:"session_model,omitempty"`
	ControllerRevision       string                 `json:"controller_revision,omitempty"`
	ControllerBuildState     string                 `json:"controller_build_state,omitempty"`
	NativeSubagentCalls      int                    `json:"native_subagent_calls,omitempty"`
	NativeSubagentActive     int                    `json:"native_subagent_active,omitempty"`
	OpenToolCalls            map[string]bool        `json:"open_tool_calls,omitempty"`
	HarnessTurnEnded         bool                   `json:"harness_turn_ended,omitempty"`
	NativeSubagentDurationMS int64                  `json:"native_subagent_duration_ms,omitempty"`
	SessionActivity          string                 `json:"session_activity,omitempty"`
	CommanderRound           int                    `json:"commander_round,omitempty"`
	NoteRead                 *NoteRef               `json:"note_read,omitempty"`
	NoteWrites               []NoteRef              `json:"note_writes,omitempty"`
	QueuedAt                 *time.Time             `json:"queued_at,omitempty"`
	ExecutionStartedAt       *time.Time             `json:"execution_started_at,omitempty"`
	QueueMS                  *int64                 `json:"queue_ms,omitempty"`
	ExecutionMS              *int64                 `json:"execution_ms,omitempty"`
	ContextFactVersions      map[string]uint64      `json:"context_fact_versions,omitempty"`
	PremiseClaimVersions     map[string]uint64      `json:"premise_claim_versions,omitempty"`
	ResourceRefs             []string               `json:"resource_refs,omitempty"`
	InstructionVersions      map[string]uint64      `json:"instruction_versions,omitempty"`
	InstructionNotices       map[string]uint64      `json:"instruction_notices,omitempty"`
	InstructionAcks          map[string]uint64      `json:"instruction_acks,omitempty"`
	DeclarationStart         *int64                 `json:"declaration_start,omitempty"`
	PremiseVersions          map[string]uint64      `json:"premise_versions,omitempty"`
	CleanupPhase             string                 `json:"cleanup_phase,omitempty"`
	ID                       string                 `json:"id"`
	IntentID                 string                 `json:"intent_id"`
	Node                     string                 `json:"node"`
	Purpose                  string                 `json:"purpose,omitempty"`
	Profile                  string                 `json:"profile,omitempty"`
	ResolvedProfile          string                 `json:"resolved_profile,omitempty"`
	Tier                     string                 `json:"tier,omitempty"`
	Provider                 string                 `json:"provider,omitempty"`
	Model                    string                 `json:"model,omitempty"`
	ProfileSource            string                 `json:"profile_source,omitempty"`
	Usage                    Usage                  `json:"usage,omitempty"`
	UsageSource              string                 `json:"usage_source,omitempty"`
	EvalRounds               int                    `json:"eval_rounds,omitempty"`
	EvalMaxRounds            int                    `json:"eval_max_rounds,omitempty"`
	EvalPass                 *bool                  `json:"eval_pass,omitempty"`
	EvalReason               string                 `json:"eval_reason,omitempty"`
	EvalStop                 *EvalStop              `json:"eval_stop,omitempty"`
	HandoffFrom              string                 `json:"handoff_from,omitempty"`
	HandoffVersion           int                    `json:"handoff_version,omitempty"`
	Generation               int                    `json:"generation,omitempty"`
	IntentVersion            uint64                 `json:"intent_version"`
	DispatchedBy             string                 `json:"dispatched_by,omitempty"`
	Status                   string                 `json:"status"`
	StartedAt                time.Time              `json:"started_at"`
	EndedAt                  *time.Time             `json:"ended_at,omitempty"`
	ExitReason               string                 `json:"exit_reason,omitempty"`
	CancelCause              string                 `json:"cancel_cause,omitempty"`
	Events                   int                    `json:"events"`
	SessionID                string                 `json:"session_id,omitempty"`
	SessionURL               string                 `json:"session_url,omitempty"`
	SessionAgent             string                 `json:"session_agent,omitempty"`
	SessionTurn              string                 `json:"session_turn,omitempty"`
	SessionCursor            string                 `json:"session_cursor,omitempty"`
	ToolFailures             int                    `json:"tool_failures,omitempty"`
	ObservedResults          int                    `json:"observed_results,omitempty"`
	FirstObservationAt       *time.Time             `json:"first_observation_at,omitempty"`
	LastFactAt               *time.Time             `json:"last_fact_at,omitempty"`
	LedgerNudgeAt            *time.Time             `json:"ledger_nudge_at,omitempty"`
	LastAcceptanceAt         *time.Time             `json:"last_acceptance_at,omitempty"`
	LastEventAt              *time.Time             `json:"last_event_at,omitempty"`
	LastTurnStartedAt        *time.Time             `json:"last_turn_started_at,omitempty"`
	DeclaredFacts            int                    `json:"declared_facts"`
	Ingest                   *IngestOutcome         `json:"ingest,omitempty"`
	WaitDelivery             *WaitDelivery          `json:"wait_delivery,omitempty"`
	StopReason               string                 `json:"stop_reason,omitempty"`
	FailureClass             string                 `json:"failure_class,omitempty"`
	AutoResumeAttempt        int                    `json:"auto_resume_attempt,omitempty"`
	LastState                string                 `json:"last_state,omitempty"`
	Compacted                bool                   `json:"compacted,omitempty"`
	CompactionUnknown        bool                   `json:"compaction_unknown,omitempty"`
	Compactions              int                    `json:"compactions,omitempty"`
	LastCompactionAt         *time.Time             `json:"last_compaction_at,omitempty"`
	DryEvalRounds            int                    `json:"dry_eval_rounds,omitempty"`
	HandoffRecommended       bool                   `json:"handoff_recommended,omitempty"`
	HandoffReasons           []string               `json:"handoff_reasons,omitempty"`
	LastEventKind            string                 `json:"last_event_kind,omitempty"`
	LastEventTool            string                 `json:"last_event_tool,omitempty"`
	LastEventText            string                 `json:"last_event_text,omitempty"`
	Warnings                 []string               `json:"warnings,omitempty"`
	Infos                    []string               `json:"infos,omitempty"`
	WarningsDismissed        bool                   `json:"warnings_dismissed,omitempty"`
	Tokens                   int                    `json:"tokens,omitempty"`
	ContextTokens            int                    `json:"context_tokens,omitempty"`
	FinalContextTokens       int                    `json:"final_context_tokens,omitempty"`
	HandoffDone              bool                   `json:"handoff_done,omitempty"`
	HandoffCycle             *HandoffCycle          `json:"handoff_cycle,omitempty"`
	ContextWindow            int                    `json:"context_window,omitempty"`
	LogPath                  string                 `json:"log_path,omitempty"`
	BriefPath                string                 `json:"brief_path,omitempty"`
	BriefArchive             *BriefArchive          `json:"brief_archive,omitempty"`
	ContinuedFrom            string                 `json:"continued_from,omitempty"`
	AutoRedispatchedFrom     string                 `json:"auto_redispatched_from,omitempty"`
	RedispatchDisposition    *RedispatchDisposition `json:"redispatch_disposition,omitempty"`
	LiveObservation          *RunObservation        `json:"live_observation,omitempty"`
	Observation              *RunObservation        `json:"observation,omitempty"`
	ChildUsage               *ChildUsage            `json:"child_usage,omitempty"`
}

type HandoffCycle struct {
	Done          bool `json:"done,omitempty"`
	Forced        bool `json:"forced,omitempty"`
	Missing       int  `json:"missing,omitempty"`
	Released      bool `json:"released,omitempty"`
	Churned       bool `json:"churned,omitempty"`
	Repeats       int  `json:"repeats,omitempty"`
	RotatePending bool `json:"rotate_pending,omitempty"`
	LastCompacted bool `json:"last_compacted,omitempty"`
}

type RedispatchDisposition struct {
	State  string `json:"state"`
	Reason string `json:"reason"`
}

type RunObservation struct {
	Cursor            string                   `json:"cursor,omitempty"`
	ToolCalls         []string                 `json:"tool_calls,omitempty"`
	Children          map[string]ObservedChild `json:"children,omitempty"`
	Applied           []string                 `json:"applied,omitempty"`
	ChildUsage        ChildUsage               `json:"child_usage"`
	SettledChildUsage ChildUsage               `json:"settled_child_usage"`
	SettledTokens     int                      `json:"settled_tokens"`
	SettledUsage      Usage                    `json:"settled_usage"`
	SettledEvents     int                      `json:"settled_events,omitempty"`
	BackfilledEvents  int                      `json:"backfilled_events,omitempty"`
	Complete          bool                     `json:"complete,omitempty"`
	Stopped           string                   `json:"stopped,omitempty"`
	StartedAt         time.Time                `json:"started_at"`
	LastAppliedAt     *time.Time               `json:"last_applied_at,omitempty"`
}

type ObservedChild struct {
	SessionID        string         `json:"session_id"`
	ParentToolCallID string         `json:"parent_tool_call_id,omitempty"`
	RunMode          string         `json:"run_mode,omitempty"`
	ContextMode      string         `json:"context_mode,omitempty"`
	Ended            bool           `json:"ended,omitempty"`
	Closed           bool           `json:"closed,omitempty"`
	Usage            ChildUsage     `json:"usage"`
	Turns            []ObservedTurn `json:"turns,omitempty"`
}

type ObservedTurn struct {
	ID         string     `json:"id"`
	Generation int        `json:"generation,omitempty"`
	Ended      bool       `json:"ended,omitempty"`
	Usage      ChildUsage `json:"usage"`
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
