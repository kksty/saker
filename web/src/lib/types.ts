// Wire types for the ledger API. They mirror internal/model, internal/board and
// the handler payloads in internal/api + cmd/saker/hub.go one for one: the console
// adds no interpretation the server does not already make.

export type IntentStatus =
  | 'pending'
  | 'running'
  | 'waiting'
  | 'done'
  | 'parked'
export type RunStatus = 'running' | 'done' | 'failed' | 'canceled'

export interface AccessEntry {
  id: string; name: string; kind: 'browser' | 'state' | 'request'; origin: string; url: string
  account?: string; role?: string; tenant?: string; note?: string; session?: string; profile?: string; created_at: string
  lease?: BrowserLease
  browser_control?: { mode: 'cdp' | 'managed'; session_recorded: boolean }
  intent_id?: string
}
export interface BrowserLease {
  id: string
  owner: string
  run_id?: string
  intent_id?: string
  generation?: number
  acquired_at: string
  note?: string
  state: 'held' | 'recovery'
  busy?: boolean
}
export interface OperatorRequest {
  intent_id: string; title: string; status: IntentStatus; run_id?: string; profile?: string
  /** When the direction registered the wait; the inbox mixes every pending row by
   *  time. Absent on older servers, and such rows sort after the timed ones. */
  at?: string
  request: { id: string; request: string; access_ids?: string[]; response?: string; resolution?: 'completed' | 'unavailable'; completed_at?: string }
}

/** A project-level authorization ask (control state, not an intent wait). */
export interface AuthorizationRequest {
  id: string
  action?: string
  asset?: string
  impact?: string
  authorization?: string
  status: 'pending' | 'resolved' | 'dismissed'
  generic?: boolean
  requested_by?: string
  resolution?: string
  detail_requested?: boolean
  created_at: string
  updated_at: string
  resolved_at?: string
}

export interface OperatorInbox {
  authorization: AuthorizationRequest[]
  handoff: OperatorRequest[]
  acceptance: { goal_id: string; statement: string; receipt_changed?: string[]; at?: string }[]
  warnings: { run: string; intent_id?: string; warnings: string[]; at?: string }[]
  /** Tool-approval projection merged by the server (GET /api/operator-inbox). */
  guardrail?: OperatorInboxGuardrail
  /** Requests that are no longer pending (resolved / dismissed), newest first.
   *  Read-only history: it does NOT count toward `total` or `summary` — a closed
   *  request is not work waiting on the operator. It exists because a closed
   *  request can still carry two states that disagree (dismissed while the work
   *  resumed), and the console has to show both. */
  recent?: AuthorizationRequest[]
  total: number
  /** The same read, split by category with each category's state. The badge,
   *  the overview card and the detail list all read these counts — none of them
   *  counts rows itself, so the three can never disagree. */
  summary?: OperatorInboxSummary
}

/** One actionable inbox record, with the id the detail view uses. */
export interface OperatorInboxItem {
  kind: 'authorization' | 'handoff' | 'acceptance' | 'warning' | 'guardrail' | string
  id: string
  title?: string
}

/** `ok` / `none` are known answers; `never_checked` / `unavailable` are unknown
 *  ones, and the console must show those instead of a count of 0. */
export interface OperatorInboxCategory {
  kind: string
  state: 'ok' | 'none' | 'never_checked' | 'unavailable' | string
  reason?: string
  count: number
  items: OperatorInboxItem[]
}

export interface OperatorInboxSummary {
  categories: OperatorInboxCategory[]
  total: number
  /** False when any category's answer is unknown: then no total may be shown. */
  countable: boolean
}

/**
 * The inbox's read-only tool-approval state. It reflects the last pending read
 * (the inbox never dials the host itself): `never_checked` before the console
 * has asked once, `available` when the host answered (a zero count is valid),
 * `unavailable` with the reason the read could not happen (no guardrail/JEV,
 * no live session, host unreachable). "Unavailable" is a configuration state,
 * not an error: the console must not paint it red.
 */
export interface OperatorInboxGuardrail {
  state: 'never_checked' | 'available' | 'unavailable' | string
  reason?: string
  count: number
  checked_at?: string
  /** session id → pending count for sessions that currently have any. */
  sessions?: Record<string, number>
}

/** One intercepted tool call waiting for an operator decision. */
export interface GuardrailPendingItem {
  operation_id: string
  call_id?: string
  tool?: string
  kind?: string
  /** Provider JSON arguments, relayed verbatim when the host sent valid JSON. */
  arguments?: unknown
  /** Undecodable/non-JSON arguments, clipped by the server. */
  arguments_text?: string
  session_id: string
  state?: string
  expires_at?: string
}

/** One session's result inside a fan-out pending read. */
export interface GuardrailSessionState {
  session_id: string
  state: 'available' | 'unavailable' | string
  reason?: string
  count: number
}

/** GET /api/guardrail/pending: a 200 read projection either way. */
export interface GuardrailPending {
  state: 'available' | 'unavailable' | string
  reason?: string
  checked_at: string
  attempts: number
  count: number
  pending: GuardrailPendingItem[]
  sessions?: GuardrailSessionState[]
}

/** POST /api/guardrail/resolve answer; 409 carries the same shape as a failure. */
export interface GuardrailResolveResult {
  state: 'resolved' | 'failed' | 'unavailable' | string
  reason?: string
  session_id: string
  operation_id: string
  approve: boolean
  attempts: number
}
export interface NativeArtifact {
  ref: string; run_id: string; intent_id: string; result_id: string; event_id: string
  tool: string; kind: string; target: string; media_type: string; size: number; created_at: string
}

export interface HostRuntimeStatus {
  endpoint: string
  pid: number
  online: boolean
  ready: boolean
  restarts: number
  failed_ready: number
  unhealthy: boolean
  last_error?: string
}

export interface NodeInfo {
  local?: boolean
  agent?: string
  name?: string
  online?: boolean
  ready?: boolean
  working_dir?: string
  model?: string
  config_error?: string
  id: string
  note?: string
  /** The instance default from nodes.json (not the project default). */
  default?: boolean
  /** How a request reaches it: an AOP host (the local machine is one too), or a local cyber-audit run. */
  transport?: 'audit' | 'aop'
  /** The AOP host URL, when transport is aop. */
  endpoint?: string
  /** The audit binary; empty for an AOP node. */
  bin?: string
  /** True when the console can open a shell on it (AOP hosts only). */
  terminal?: boolean
  host?: HostRuntimeStatus
  /** True when this project may dispatch to the node. */
  bound?: boolean
  /** True when intents without an explicit node land here. */
  project_default?: boolean
}

export interface NodesResponse {
  discovery_error?: string
  nodes: NodeInfo[]
  /** Instance default from nodes.json. */
  default: string
  /** The local execution host; no per-project binding is required. */
  project_default?: string
}

/** One failed or unknown layer of the on-demand host diagnostics. */
export interface HostDiagnosticProblem {
  /**
   * Machine code: unreachable | timeout | unauthorized | endpoint_missing |
   * version_empty | decode_failed | rejected | host_unavailable | unavailable |
   * read_failed. The console groups by this code, never by the reason text.
   */
  code: string
  /** Operator-facing sentence; the server fixes it per code (no host output). */
  reason: string
  http_status?: number
  connect_code?: string
}

/**
 * GET /api/nodes/host/diagnostics: three read-only layers about one local
 * machine. It is fetched on demand by opening the panel, never polled, and a
 * failed layer does not change the host readiness shown elsewhere.
 */
interface ModelIdentity {
  available: boolean
  provider?: string
  model?: string
}

export interface HostDiagnostics {
  disk?: Partial<Record<'saker' | 'hub' | 'scan', HostDiagnosticBuild>>
  saved?: ModelIdentity
  effective?: ModelIdentity
  node: string
  checked_at: string
  /** Layer 1: the running Saker process's own build identity. */
  saker: HostDiagnosticBuild
  /** Layer 2: Hub self-report from SystemService.GetStatus. */
  hub: HostDiagnosticHub
  /** Layer 3: the product declaration GET /api/manifest, which only the Hub serves. */
  manifest: HostDiagnosticManifest
  /** What the Hub-side reads cannot say about the scan node. */
  scan: HostDiagnosticScanScope
}

export interface HostDiagnosticBuild {
  available: boolean
  source: string
  version?: string
  revision?: string
  dirty?: boolean
  go_version?: string
  build_tags?: string
  built_at?: string
  problem?: HostDiagnosticProblem
}

export interface HostDiagnosticHub {
  available: boolean
  source: string
  version?: string
  /** Undefined means the Hub did not report it (proto JSON omits false). */
  config_loaded?: boolean
  llm_available?: boolean
  llm_provider?: string
  llm_model?: string
  llm_api_key_configured?: boolean
  agents?: number
  problem?: HostDiagnosticProblem
}

export interface HostDiagnosticCapability {
  id: string
  title?: string
  version?: string
}

export interface HostDiagnosticProfile {
  id: string
  title?: string
}

export interface HostDiagnosticManifest {
  available: boolean
  source: string
  /** Always "hub": the scan node has no /api/manifest. */
  scope: string
  product?: string
  version?: string
  capabilities?: HostDiagnosticCapability[]
  profiles?: HostDiagnosticProfile[]
  problem?: HostDiagnosticProblem
}

export interface HostDiagnosticScanScope {
  /** Always false: there is no scan-side manifest route to read. */
  manifest_available: boolean
  /** Always false: the Hub's version is not the scan's version. */
  version_known: boolean
  note: string
}


/** One saved harness model configuration. The key is never part of this shape. */

export interface ToolRank {
  local?: boolean
  completed?: number
  failures?: number
  duration_ms?: number
  /** The three most frequent normalised failure labels (api/tools.go). */
  error_kinds?: ToolErrorKind[]
  tool: string
  calls: number
  runs: number
  last_at?: string
}

/** One normalised failure bucket for a tool: the journal has no error codes, so
 *  the server reads the failed result's own text ("exit code 1", "unsupported
 *  flag --tlsv1.2") and keeps at most three labels per tool. */
export interface ToolErrorKind {
  label: string
  count: number
}

/** One binary arsenal installed, with the version its manifest recorded. */
export interface ArsenalTool {
  name: string
  version?: string
  size?: number
  /** bundle / download / manual — how it got here. */
  source?: string
  managed_by?: string
  installed_at?: string
  /** Every arsenal root that has this binary (instance and/or user). */
  dirs?: string[]
}

export interface ToolsResponse {
  leaderboard: ToolRank[]
  runs_scanned: number
  arsenal: ArsenalTool[]
  arsenal_dirs?: string[]
  /** Where the console looked for local tools, and whether PATH carries it. This
   *  is the only place a "tool missing" report can be read as a *location* fact
   *  instead of a guess. */
  tool_roots?: ToolRoot[]
  tool_roots_note?: string
}

/** One directory the instance treats as a tool root (api/tools.go toolRoot). */
export interface ToolRoot {
  path: string
  /** The `<root>/bin` directory a tool would be invoked from. */
  bin: string
  /** instance | harness | user | configured */
  source: string
  /** `<root>/bin` exists. */
  exists: boolean
  /** The instance resolved this root from its own data-directory rule. */
  resolved?: boolean
  /** The directory is on the host's PATH. */
  path_injected?: boolean
  note?: string
}

export interface RuntimeCommand {
  name: string
  description?: string
  usage?: string
}

export interface RuntimeToolsResponse {
  state: 'connected' | 'unavailable'
  error?: string
  agent_id?: string
  provider?: string
  model?: string
  model_error?: string
  commands: RuntimeCommand[]
  checked_at: string
}

export interface Interjection {
  at: string
  text: string
  ref_fact?: string
  interrupt?: boolean
  message_id?: string
}

/**
 * A retry/steer remark about a direction. It is commentary for the operator and
 * the next decision, not a constraint on the executor: the dispatch brief never
 * reads it (D72).
 */
export interface IntentNote {
  at: string
  kind: 'retry' | 'steer' | string
  text: string
  ref_fact?: string
}

export interface Intent {
  /**
   * Explicit reads the direction selected (references), distinct from the facts
   * mounted in from_fact_ids: a reference is reading material only.
   */
  context_fact_ids?: string[]
  /** Pinned reads: context the operator/commander wants first in the focus view. */
  pinned_fact_ids?: string[]
  /** Recorded entity identities this direction watches (e.g. "host:10.0.0.5"). */
  interest_entity_refs?: string[]
  /** Optimistic-concurrency token of the context selection; PUT /context carries it. */
  context_version?: number
  /** Optimistic-concurrency token of the pre-dispatch plan text (title,
   *  description, eval); PATCH /api/intents/{id} carries it. */
  edit_version?: number
  /** Participant that last edited the plan text before dispatch. */
  edited_by?: string
  id: string
  title: string
  description: string
  doc?: string
  from_fact_ids?: string[]
  skills?: string[]
  node?: string
  /** Saved model configuration; empty means the instance default. */
  profile?: string
  created_by_participant_id?: string
  /** Acceptance criterion handed to the harness's own goal evaluator (-e). */
  eval?: string
  /** Evaluator pacing spec: a hard round cap (number) or "keep going" prose.
   *  Empty means the harness default (cap 20, no extra guidance). */
  eval_rounds?: string
  max_turns?: number
  handoff_version?: number
  status: IntentStatus
  attempts: number
  steer_count?: number
  say_count?: number
  interjections?: Interjection[]
  notes?: IntentNote[]
  claimed_by?: string
  park_reason?: string
  /** Premises that were unusable when the direction was parked. When every one
   *  becomes usable the console shows "前提已就绪" and the commander gets a
   *  parked_premise_ready attention instead of trusting the old prose. */
  parked_premise_fact_ids?: string[]
  /** Claim versions of those premises at park time. */
  parked_premise_claims?: Record<string, number>
  parked_at?: string
  run_id?: string
  /** Who stopped this direction and took it out of automatic dispatch:
   *  `operator` / `commander` / `watchdog`, or empty when only the last run
   *  failed. The operator's stop is not the commander's to override. */
  stopped_by?: string
  /** The reason recorded with stopped_by, or the failure of the last run when
   *  stopped_by is empty (audit context, not an instruction). A pending row
   *  carrying these fields is not auto-dispatched: an explicit run / retry /
   *  continue clears them. */
  stopped_reason?: string
  /** Business state while a direction yields for delegated children. */
  wait?: IntentWait
  /** The person or commander that declared this direction done on recorded
   *  evidence instead of a run closing it (`commander` / `operator`). Empty means
   *  the completion came from a run, so the two are never read as the same thing. */
  done_declared_by?: string
  /** The settler's own words, shown on hover next to the badge. */
  done_note?: string
  /** Facts cited as proof of the declared completion. */
  done_fact_ids?: string[]
  /** Runs cited as proof of the declared completion. */
  done_run_ids?: string[]
  done_at?: string
  /** Claim version each cited fact had when the direction was declared done.
   *  The stored receipt is never moved by a later edit. */
  done_fact_claims?: Record<string, number>
  /** Read-side observation: a cited claim was corrected or withdrawn after the
   *  receipt was written. The original note stays; the console asks for
   *  re-confirmation instead of rewriting history. */
  done_receipt_stale?: boolean
  done_receipt_changed?: string[]
  created_at: string
  updated_at: string
}

/** The persisted condition an intent is waiting on (model.Wait). */
export interface IntentWait {
  actions?: string[]
  operator?: OperatorRequest['request']
  /** all: every action settled; any: the first settled action. */
  mode?: string
  deadline?: string
  registered_at?: string
  registered_by_run?: string
  wake_pending?: boolean
  wake_reason?: string
}

/** PUT /api/intents/{id}/context: the whole selection plus the version the
 *  editor displayed. The server refuses a stale version (409) and a foreign
 *  participant (403) instead of overwriting another edit. */
export interface IntentContextRequest {
  version: number
  references: string[]
  pins: string[]
  entities: string[]
}

/** The context PUT answers with the updated direction (context_version +1). */
export type IntentContextResponse = Intent

/** PATCH /api/intents/{id}: the pre-dispatch plan text plus the edit_version the
 *  editor displayed. Only the fields present are written. The server refuses a
 *  stale version (`intent_edit_conflict`) and a direction that already has a run
 *  (`intent_not_editable`). */
export interface IntentPlanEdit {
  version: number
  title?: string
  description?: string
  eval?: string
}

// Ref is a citation the ledger kept but cannot open: a url, a tool artifact, or
// a file the run named that is gone. It is provenance, not proof (D44).
export interface Ref {
  scheme: 'file' | 'url' | 'artifact' | string
  locator: string
}

/** Why a session read projection did not show a row's assertion content. A
 *  withheld row keeps its identity and this state only; a normal record with an
 *  empty summary has no `withheld` and keeps its fields. */
export interface FactWithheld {
  reason: string
  note?: string
}

export interface Fact {
  /** Stable declaration identity from the writer (dedupes re-imports/new observations). */
  declaration_id?: string
  /** Assertion version: +1 whenever the claim content changes; a review proves one version. */
  claim_version?: number
  /** Fingerprint of the claim content the version belongs to. */
  claim_hash?: string
  /** When the observation happened (not when it was recorded). */
  observed_at?: string
  /** Document-declared effective time: when the claim takes effect. Separate
   *  from observed_at and the ledger's entry clocks; absent means the document
   *  did not provide one, and no read path fills it from another time. */
  effective_at?: string
  /** Execution-site reference the observation came from (context, not a hash). */
  execution_context_ref?: string
  id: string
  intent_id: string
  kind: string // host|service|cred|vuln|loot|artifact|note
  title: string
  summary: string
  /** Display state of this read: the summary was clipped for a prompt. Not
   *  claim content; a summary that already ended with "…" is not marked unless
   *  this read clipped it. */
  summary_truncated?: boolean
  /** Session-read placeholder: assertion content is not shown in that read. */
  withheld?: FactWithheld
  doc?: string
  /** The writer's own base, not a derived trust score: observed|inferred. A
   *  review record never changes it. Absent means the writer did not declare
   *  one (it is never defaulted to observed). */
  declared_confidence?: string
  /** Read-time provenance class of declared_confidence: declared (explicit,
   *  or old inferred which could only be explicit), legacy_unrecorded (old
   *  compatibility default), or not_recorded (empty). */
  confidence_state?: 'declared' | 'legacy_unrecorded' | 'not_recorded'
  /** The only state a fact carries: the author or operator withdrew the record.
   *  There is no verified/unverified/rejected verdict state; independent reviews
   *  are separate append-only records (GET /api/reviews?fact=). The view derives
   *  this bit from the retraction fields. */
  withdrawn?: boolean
  /** Operator-facing triage label: critical|high|medium|low, absent = unlabelled. It is a
   *  display tag like the title, not claim content: it stays out of claim_hash,
   *  so changing it never bumps claim_version or re-opens a review. The console
   *  only shows it and filters on it; it never derives or re-ranks it. */
  severity?: string
  origin?: string // declared|derived|heuristic
  /** Stable identity when the fact was translated from a known source (audit finding). */
  source_ref?: string
  /** Recorded entity identity this observation is about (e.g. "host:10.0.0.5"). */
  entity_ref?: string
  /** Optional reuse labels (playbook recall); the graph projection clears them. */
  tags?: string[]
  proof?: string // dynamic|static
  /** Read-time provenance class of proof; see confidence_state. */
  proof_state?: 'declared' | 'legacy_unrecorded' | 'not_recorded'
  /** Declared reach of the assertion; absent means no form was declared. */
  claim_form?: 'observation' | 'generalization' | 'hypothesis'
  evidence_ids?: string[]
  refs?: Ref[]
  /** Withdrawal audit: who retracted this assertion, when, and why. */
  retracted_at?: string
  retracted_by?: string
  retracted_run_id?: string
  retraction_reason?: string
  retracted_claim_version?: number
  created_at: string
}

export interface Evidence {
  id: string
  run_id: string
  intent_id: string
  name: string
  mime?: string
  size: number
  uri: string
  source_uri?: string
  /** Read-only reverse index: facts whose `EvidenceIDs` name this row. A server
   *  that has not derived it yet omits the field, and the table hides the
   *  「关联事实」 column rather than showing an empty one for every row. */
  fact_ids?: string[]
  created_at: string
}

/** Project knowledge, not a finding: a reusable tactic (D70).
 *
 * Two writers, two tiers: an executor declares one in the run that used it
 * (`confirmed`), the commander can only nominate a candidate. Neither is a
 * fact: no evidence, no review, no report.
 */
export type PlaybookStatus = 'confirmed' | 'candidate' | 'retired' | string
export type PlaybookOutcome = 'success' | 'dead_end' | string
export type PlaybookOrigin = 'executor' | 'commander' | string

/** One explicit curation of an entry: who filed it, how, when and why. Text
 *  edits, archival and retirement each append one; an executor's re-declaration
 *  appends a confirmation instead. */
export interface PlaybookCuration {
  at: string
  /** `operator`, `commander`, or a participant id (`pt_<intent>`). */
  by: string
  action: 'edit' | 'archive' | 'restore' | 'retire' | string
  reason?: string
}

export interface Playbook {
	archived?: boolean
	source_run_id?: string
	from_fact_versions?: Record<string,number>
	/** Assertion versions the confirmation accepted. A source id whose version
	 *  moved makes the old confirmation stale instead of silently re-using the
	 *  new claim. */
	from_fact_claims?: Record<string,number>
	/** Append-only confirmation receipts, oldest first. Each receipt binds the
	 *  content version it accepted and the assertion versions of its sources, so
	 *  a later rewrite or source correction is visible instead of silently
	 *  inheriting the old label. */
	confirmations?: {
		at: string
		origin?: PlaybookOrigin
		source_run_id?: string
		from_fact_ids?: string[]
		from_fact_claims?: Record<string,number>
		content_version?: number
		content_hash?: string
	}[]
	/** Append-only curation history, oldest first. */
	curations?: PlaybookCuration[]
	/** Read-side: a stored confirmation no longer rests on the current claims. */
	source_changed?: boolean
	source_change?: string
	/** Read-side: a stored confirmation was written for older content. */
	content_changed?: boolean
	content_change?: string
	/** Bumped only by substantive When/Doc/Outcome rewrites; labels never move it. */
	content_version: number
	pattern?: {nodes: {name:string;type:'fact'|'intent';kind?:string;tags?:string[];entity_var?:string}[];edges:{source:string;target:string;kind:string}[]}
  id: string
  title: string
  when: string
  doc?: string
  tags?: string[]
  outcome?: PlaybookOutcome
  origin: PlaybookOrigin
  status: PlaybookStatus
  /** Provenance for a commander nomination; executor entries carry intent_id. */
  from_fact_ids?: string[]
  intent_id?: string
  created_at: string
  updated_at: string
}

export interface PlaybooksResponse {
  playbooks: Playbook[]
  count: number
}

export interface ReceiptItem {
  /** Coverage cell key, used for waivers; empty on a material row. */
  key?: string
  /** Manifest row status: observed | missing | unattributed | excluded. Plain
   *  material rows leave it empty. */
  status?: 'observed' | 'missing' | 'unattributed' | 'excluded'
  fact?: string
  title?: string
  reason?: string
  /** The assertion version an observed row rests on. */
  fact_claim_version?: number
  /** That one observation's own originals; never a union across rows. */
  evidence_ids?: string[]
}

export interface ReceiptExclusion {
  id: string
  at: string
  entity_refs?: string[]
  summary?: string
}

/** The acceptance surface the operator declared for one goal. It is an input to
 *  the work (the coverage receipt and the universal stop line), never a verdict:
 *  an absent field or an empty list means "not declared", not "cover nothing".
 *  `waivers` are discovered blind-spot cell keys the operator excused. */
export interface GoalCoverage {
  hosts?: string[]
  /** Address prefixes; every value must start with "/". */
  path_prefixes?: string[]
  conditions?: string[]
  waivers?: string[]
}

/** One entry of an acceptance manifest saved with a goal definition. Key is
 *  stable and joinable with the coverage projection: host|selector_kind|selector.
 *  Label is display only; Condition optionally narrows to one recorded label. */
export interface CoverageMember {
  key: string
  label?: string
  condition?: string
}

/** Excuses one manifest member with a written reason. */
export interface CoverageExclusion {
  key: string
  reason: string
}

/** The acceptance list saved with a goal definition: an enumeration of the
 *  acceptance scope, not a gate. Revision is server-owned and moves only when
 *  the normalized list changes; statement/scope edits do not move it. */
export interface CoverageManifest {
  mode: 'any' | 'all'
  source: string
  revision?: number
  members?: CoverageMember[]
  excluded?: CoverageExclusion[]
}

/** The per-member answer of one stamp for the goal's manifest. mode=all walks
 *  every member (observed/missing/unattributed/excluded, zero-record members
 *  keep a missing slot); mode=any only reports observed+satisfied and defines
 *  no total. */
export interface ManifestReceipt {
  mode: 'any' | 'all'
  source?: string
  revision?: number
  total: number
  observed: number
  missing: number
  unattributed?: number
  excluded?: number
  /** mode=any only: at least one member has an attributable result. */
  satisfied?: boolean
  items?: ReceiptItem[]
  exclusions?: ReceiptItem[]
}

/** The material census written with a goal stamp. Three honest answers: a
 *  mode=all manifest is the denominator (total_known=true, manifest fills the
 *  per-member rows); a declared scope without a manifest keeps total_known=false
 *  and reports observed_cells ("已观察 N 项，验收总量未知"); prose scope stays
 *  total_unknown=false with material rows only — never a ratio. */
export interface CoverageReceipt {
  at: string
  goal_revision?: number
  scope_revision?: number
  total_known: boolean
  total?: number
  /** Discovered-surface counters (declared scope), or the manifest counters
   *  for a mode=all manifest. Never an acceptance ratio by themselves. */
  covered?: number
  untested?: number
  /** Scope-only glance: all cells discovered inside the declared range,
   *  tested or not. Absent without a declared scope. */
  observed_cells?: number
  /** Discovered cells nobody tested; carry the Key for waivers. */
  blind_spots?: ReceiptItem[]
  full_evidence?: ReceiptItem[]
  partial_material?: ReceiptItem[]
  excluded?: ReceiptExclusion[]
  /** Per-member answer when the goal saved an acceptance manifest. */
  manifest?: ManifestReceipt
  note?: string
}

export interface Goal {
  closed?: boolean
  closed_at?: string
  closed_reason?: string
  instruction_ref?: string
  id: string
  statement: string
  /** Operator-defined starting point for this goal (what is known now). Empty
   *  on the goal created with a project: the project brief is the start there. */
  start?: string
  met: boolean
  evidence_id?: string
  /** One line written at seal time: why the commander judged it met. */
  note?: string
  /** Facts the seal cited (f_ids). Provenance, not proof: the evidence is separate. */
  from?: string[]
  /** When the seal was made (RFC3339); absent on goals sealed before this field. */
  completed_at?: string
  /** Read-only, computed by the server: a completed goal's cited facts changed
   *  after the stamp. The historical receipt is intentionally kept as-is, so the
   *  console shows this warning instead of rewriting `met`. */
  receipt_stale?: boolean
  /** Read-only: the cited fact ids whose claim changed after the stamp. */
  receipt_changed?: string[]
  quantified_target?: string
  /** Written with the stamp: verified originals, partial material, operator
   *  exclusions. Nil on older stamps and on a reopened goal. */
  coverage_receipt?: CoverageReceipt
  /** Operator-declared acceptance surface. Absent means none was declared, and
   *  such a goal keeps its pre-scope behaviour. */
  coverage_scope?: GoalCoverage
  /** The acceptance list saved with this goal's definition. Absent on goals
   *  created without one (and on compact graph rows — read the full row via
   *  GET /api/goals before editing). */
  coverage_manifest?: CoverageManifest
  created_at: string
  /** Read-only: the revision an edit must carry back. Without it the server
   *  answers 409, so a save cannot silently overwrite someone else's edit. */
  revision?: number
}

/**
 * The machine-readable project state the explicit "append a goal and continue"
 * contract switches on (internal/api/goal_continue.go). The console shows copy
 * from these codes, not from the human-readable pause reason: a completion
 * stand-by, a manual pause and the commander's stop request are resumable by
 * that explicit action, a provider fault is refused until a human repairs the
 * key/profile, and waiting work is not a pause at all.
 */
export type PauseKind =
  | 'running'
  | 'waiting_human'
  | 'completion_standby'
  | 'manual_pause'
  | 'commander_standby'
  | 'restart_pause'
  /** Created with 只创建: chartered, never started. Only an explicit start ends
   *  it; the watchdog does not clear it. */
  | 'not_started'
  | 'unrecorded'
  | 'provider_fault'
  | string

/** POST /p/<project>/api/project/append-goal body. The idempotency key is
 *  required: a retry after a lost response or a failed resume must find the goal
 *  it already created instead of appending a second one. */
export interface AppendGoalRequest {
  statement: string
  /** Operator-defined starting point for the appended goal. */
  start?: string
  /** Legacy fields kept for older servers; the console no longer fills them. */
  quantified_target?: string
  note?: string
  idempotency_key: string
}

/** 200 answer of the append-goal action. `created=false` means this key already
 *  named a goal (a retry, not a duplicate); `resumed` is the explicit pause this
 *  request cleared; `note` is the server's human-readable receipt. */
export interface AppendGoalResult {
  goal: Goal
  created: boolean
  resumed: boolean
  resumed_from?: PauseKind | ''
  decider_woken: boolean
  decider_paused?: boolean
  paused_before: boolean
  pause_kind_before: PauseKind
  paused_after: boolean
  pause_kind_after: PauseKind
  pause_reason?: string
  retryable: boolean
  note?: string
}

/** Extra structured fields the append-goal endpoint attaches to its 409/500
 *  answers (ApiError.body). `needs_human` means the operator must repair the
 *  key/profile before retrying; `retryable` means the goal already exists and a
 *  retry with the same idempotency key completes the resume. */
export interface AppendGoalErrorBody {
  goal?: Goal
  code?: string
  needs_human?: boolean
  retryable?: boolean
  pause_kind?: PauseKind
  pause_kind_before?: PauseKind
  pause_kind_after?: PauseKind
  pause_reason?: string
}

/**
 * One review record in a fact's append-only review log (`GET /api/reviews`, or
 * `reviews[]` on a fact detail). It is a record, not the fact's state: a review
 * never turns a fact into "verified"/"rejected", it only binds a verdict to the
 * assertion version it actually proved. The report snapshot carries its own
 * narrow copy ({@link ReviewRecord}) — do not reuse this ledger shape there.
 */
export interface FactReview {
  /** The assertion version this verdict actually proved (0 = legacy unbound row). */
  claim_version?: number
  /** Fingerprint of the assertion the verifier proved. */
  claim_hash?: string
  id: string
  fact_id: string
  verdict: 'pass' | 'needs_evidence' | 'reject'
  notes?: string
  verifier_run?: string
  created_at: string
  /**
   * 'attempt' means the review run ended without a usable verdict: this row is
   * a record of the attempt, not the model's opinion about the assertion. Its
   * verdict field is a required placeholder and `diagnostic` carries the real
   * (platform-written) reason. Absent on every judgment row, including all
   * historical rows.
   */
  kind?: 'attempt'
  /**
   * Platform-written text about the review itself (missing/invalid verdict
   * file, refused integrity check). Never the reviewer's notes.
   */
  diagnostic?: string
}

/** One side of GET /api/facts/{id}/compare: one assertion version of one fact.
 *  A missing time or version is absent with a reason in `unknown`; the console
 *  must show that unknown, never substitute another time. */
export interface FactCompareTimes {
  observed_at?: string
  first_created_at?: string
  entered_at?: string
  declared_at?: string
  /** Effective time the document declared for this assertion version.
   *  Absent means the document did not provide one; never filled from
   *  observed_at/entered_at/declared_at. */
  effective_at?: string
  unknown?: string[]
}

/** Digest status of one original in a compare read. `not_checked` means the read
 *  had no case root; it is not "verified". */
export type FactCompareDigestStatus =
  | 'verified'
  | 'mismatch'
  | 'missing'
  | 'corrupt'
  | 'outside'
  | 'no_digest'
  | 'not_checked'
  | 'no_row'
  | 'error'

export interface FactCompareEvidence {
  id: string
  found: boolean
  name?: string
  mime?: string
  size?: number
  uri?: string
  source_uri?: string
  from?: string
  digest?: string
  digest_status: FactCompareDigestStatus
  digest_note?: string
  /** "unattributed" when the assertion cites several originals: which one
   *  supports which condition is not recorded (batch-4 contract). */
  attribution?: 'unattributed'
  attribution_note?: string
}

export interface FactCompareRetraction {
  reason?: string
  by?: string
  run_id?: string
  at?: string
  claim_version?: number
  note: string
}

export interface FactCompareLink {
  kind: 'fact' | 'intent'
  id: string
  claim_version?: number
  label?: string
}

export interface FactCompareSide {
  fact_id: string
  current_fact?: Fact
  current_claim_version: number
  requested_claim_version: number
  claim_version: number
  claim_version_known: boolean
  claim_hash?: string
  /** The content of the selected assertion version (history row for an old version). */
  assertion?: Fact
  assertion_source?: 'current_row' | 'history_row'
  withdrawn: boolean
  retraction?: FactCompareRetraction
  times: FactCompareTimes
  evidence: FactCompareEvidence[]
  missing_evidence_ids?: string[]
  refs?: Ref[]
  /** Judgments bound to this assertion version only. */
  reviews: FactReview[]
  /** Review runs that produced no judgment: never read as a verdict. */
  review_attempts: FactReview[]
  /** Judgments bound to other assertion versions: counted, never applied here. */
  reviews_other_versions?: number
  reviews_unknown_version?: number
  history: {
    query: string
    versions: number[]
    entries: number
    note?: string
  }
  links: FactCompareLink[]
  unknown?: string[]
}

/** One record whose own field names one side or both. `targets` says which:
 *  only ["left","right"] together (or `both`) is a direct comparison basis. */
export interface FactCompareMention {
  record_type:
    | 'intent'
    | 'intent_note'
    | 'notebook'
    | 'interjection'
    | 'handoff'
    | 'goal'
    | 'run'
    | 'playbook'
    | 'playbook_confirmation'
    | 'review'
  record_id: string
  label?: string
  /** Recorded writer of a note when one exists (e.g. the commander notebook);
   *  absent means the record did not record its author. Never inferred. */
  by?: string
  /** Note/message body for note-like records (notebook, intent note,
   *  interjection, handoff note). Undefined means this read carried no body. */
  text?: string
  /** The note's own revision when the record keeps one (the commander
   *  notebook); not an assertion version. Zero/absent = not recorded. */
  version?: number
  fields: string[]
  at?: string
  claim_versions?: Record<string, number>
  record_versions?: Record<string, number>
  targets: ('left' | 'right')[]
  intent_id?: string
}

export interface FactCompareDirect {
  shared: FactCompareMention[]
  left_only: FactCompareMention[]
  right_only: FactCompareMention[]
  shared_count: number
  left_only_count: number
  right_only_count: number
  truncated: boolean
  note: string
}

export interface FactComparePath {
  nodes: string[]
  edges: { source: string; target: string; kind: string }[]
  hops: number
  note?: string
}

export interface FactCompareIndirect {
  paths: FactComparePath[]
  left_impact?: { fact: string; intents: string[]; goals: string[]; intents_total: number; goals_total: number }
  right_impact?: { fact: string; intents: string[]; goals: string[]; intents_total: number; goals_total: number }
  note: string
}

/** A body that merely contains the other id. `verified` is always false: a
 *  substring in prose is a clue to check, never a recorded citation. */
export interface FactCompareHint {
  kind: 'body_id_mention'
  from: string
  text: string
  verified: boolean
  note: string
}

export type FactCompareBasis =
  | 'direct_shared_reference'
  | 'same_fact_versions'
  | 'indirect_only'
  | 'no_shared_reference'

export interface FactCompareResult {
  left: FactCompareSide
  right: FactCompareSide
  basis: FactCompareBasis
  basis_note: string
  direct_references: FactCompareDirect
  indirect?: FactCompareIndirect
  gaps: string[]
  hints?: FactCompareHint[]
  read_at: string
  snapshot_version: { epoch: string; seq: number }
}

/** GET /api/facts/{id}/revisions (operator only): every assertion version of one
 *  fact, oldest-to-newest, plus the records that name it. Because the read is
 *  single-fact, the direct references are all in `direct_references.shared`
 *  (their `claim_versions` key is the fact id). Absent versions/times stay
 *  explicit unknowns; nothing is derived or merged by title. */
export interface FactRevisionsResult {
  fact_id: string
  current_claim_version: number
  versions: FactCompareSide[]
  direct_references: FactCompareDirect
  read_at: string
  snapshot_version: { epoch: string; seq: number }
}

/** Provider-reported token accounting. Fields absent/zero are not a measured 0
 *  unless `known` is true. */
export interface TokenUsage {
  input_tokens?: number
  output_tokens?: number
  cached_input_tokens?: number
  cache_write_tokens?: number
  total_tokens?: number
  requests?: number
  missing?: number
  known: boolean
}

export interface TokenTotals {
  subagent_sessions?: { open: number; closed: number; unknown: number }
  subagent_tokens?: number
  known?: boolean
  total_tokens: number
  hour_tokens: number
  input_tokens: number
  output_tokens: number
  cached_input_tokens: number
  cache_write_tokens: number
  requests: number
  missing_usage: number
  unknown_usage_runs: number
}

export interface ExternalAction {
  id: string
  intent_id: string
  run_id: string
  generation: number
  idempotency_key: string
  name: string
  reference?: string
  state: 'started' | 'completed' | 'unknown'
  version: number
  result?: string
  result_ref?: string
  resolved_by_run?: string
  created_at: string
  updated_at: string
}


export interface UsageSummary {
  runs: number
  input_tokens: number
  output_tokens: number
  cached_input_tokens: number
  cache_write_tokens: number
  total_tokens: number
  requests: number
  missing_usage: number
  unknown_usage_runs: number
}

/** One side of the project token accounting (model-reported usage only). */
export interface UsageBucket {
  runs?: number
  /** Judge buckets count calls, not runs. */
  calls?: number
  input?: number
  output?: number
  total?: number
}

/** The pluggable guardrail judge's usage (JEV and LLM are kept apart). */
export interface JudgeUsageBreakdown {
  jev?: UsageBucket
  llm?: UsageBucket
  total?: UsageBucket
}

/**
 * GET /api/usage/breakdown: project-level token accounting.
 *
 * Buckets: commander; executor (+ support = executor_total); judge (JEV / LLM
 * separate); combined = commander + executor_total (no judge); all = combined +
 * judge. Every number is model-reported — an absent bucket/field is unknown, not
 * zero, and the console must render it as "—". `sources` optionally explains
 * which journal/ledger inputs were available.
 */
export interface UsageBreakdown {
  commander?: UsageBucket
  executor?: UsageBucket
  support?: UsageBucket
  /** Executor + review/report support runs. */
  executor_total?: UsageBucket
  judge?: JudgeUsageBreakdown
  combined?: UsageBucket
  all?: UsageBucket
  sources?: Record<string, unknown>
}

export interface NoteRef {
  version: number
  sha256: string
  writer: string
  run_id?: string
  round?: number
}

export interface Notebook {
  state: string
  path: string
  version: number
  receipt: NoteRef
  fact_versions?: Record<string, number>
  fact_claim_versions?: Record<string, number>
  stale_fact_refs?: string[]
  written_at?: string
  run_id?: string
}

/** One handoff line whose ledger write did not commit (Run.ingest.pending). */
export interface PendingDeclaration {
  declaration_id?: string
  source_ref?: string
  kind?: string
  title?: string
  /** Byte span in `.saker/facts.jsonl`, e.g. `.saker/facts.jsonl#bytes=120-180`. */
  location?: string
  reasons?: string[]
}

/** Structured result of one run's handoff settlement (`settled|partial|unavailable`). */
export interface RunIngest {
  status: 'settled' | 'partial' | 'unavailable' | string
  declared: number
  facts: number
  playbooks: number
  persisted_facts: number
  persisted_evidence: number
  persisted_playbooks: number
  cursor_before: number
  cursor_after: number
  /** False while any pending declaration keeps the consumption cursor back. */
  committed: boolean
  truncated?: boolean
  bad?: number
  pending?: PendingDeclaration[]
  /** Batch-level failures that cannot be attributed to one declaration. */
  reasons?: string[]
  recorded_at?: string
}

/** Where a satisfied wait's results stand in the delivery chain. */
export interface WaitDelivery {
  status: 'ready' | 'archived' | 'received' | string
  wait?: IntentWait
  brief_path?: string
  ready_at?: string
  archived_at?: string
  received_at?: string
}

/** The outcome of archiving one run's dispatch text. */
export interface BriefArchive {
  /** pending | archived | write_failed */
  status: string
  path?: string
  sha256?: string
  bytes?: number
  error?: string
  at?: string
}

export interface ObservedChildUsage {
  tokens?: number
  input_tokens?: number
  output_tokens?: number
  cached_input_tokens?: number
  cache_write_tokens?: number
  usage_requests?: number
  usage_missing?: number
  usage_known?: boolean
}

export interface ObservedChild {
  session_id: string
  parent_tool_call_id?: string
  run_mode?: string
  context_mode?: string
  ended?: boolean
  closed?: boolean
  turns?: { ended?: boolean }[]
  usage: ObservedChildUsage
}

interface RunObservation {
  children?: Record<string, ObservedChild>
  stopped?: string
}

export interface Run {
  configured_model?: string
  session_model?: string
  controller_revision?: string
  controller_build_state?: 'clean' | 'dirty'
  observation?: RunObservation
  live_observation?: RunObservation
  native_subagent_calls?: number
  /** Legacy: a tool-call counter from before child sessions were observed. */
  native_subagent_active?: number
  native_subagent_duration_ms?: number
  /**
   * Observed subagent session state: active | ended | unknown. Absent means the
   * run never delegated; prefer this over native_subagent_active.
   */
  session_activity?: 'active' | 'ended' | 'unknown' | string
  commander_round?: number
  note_read?: NoteRef
  note_writes?: NoteRef[]
  queued_at?: string
  execution_started_at?: string
  queue_ms?: number
  execution_ms?: number
  /** Frozen at dispatch: premise fact id → assertion version the run was based on. */
  premise_claim_versions?: Record<string, number>
  /** Frozen at dispatch: referenced/pinned fact id → ledger record revision it saw. */
  context_fact_versions?: Record<string, number>
  /** Execution-site resource references in play for this run (phase 4 projection). */
  resource_refs?: string[]
  session_id?: string
  tool_failures?: number
  id: string
  intent_id: string
  node: string
  purpose?: string
  /** Requested model configuration (empty = instance default). */
  profile?: string
  /** The saved profile that actually ran, and the binding fingerprint at dispatch. */
  resolved_profile?: string
  profile_source?: 'explicit' | 'default' | 'project_worker' | 'project_strong' | string
  provider?: string
  /** Actual model: the harness's resolved value when it reported one. */
  model?: string
  usage?: TokenUsage
  /** Non-fatal problems the run recorded (evidence paths, native subagent, stalls). */
  warnings?: string[]
  /** Non-problem handoff notes (today: expected in-batch corrections). They are
   *  deliberately not counted as warnings by the board or the next prompt. */
  infos?: string[]
  /** The operator ignored this run's non-fatal handoff warnings; the rows stay
   *  in the ledger but the status page and board stop counting them. */
  warnings_dismissed?: boolean
  /** Read-only path of the archived task brief, relative to the case root. */
  brief_path?: string
  /** How the brief archive was written. Absent on old rows; `pending` is the
   *  half-written state (file may exist, ledger path did not commit), and
   *  `write_failed` means the file itself could not be written. */
  brief_archive?: BriefArchive
  /** The run this one continued (steer/handoff/wake), if any. */
  continued_from?: string
  handoff_from?: string
  handoff_version?: number
  generation?: number
  /** The intent's plan-text version this run was dispatched with (0 = unedited). */
  intent_version?: number
  status: RunStatus
  started_at: string
  /** When the current/last turn began (a resume continues the same run). */
  last_turn_started_at?: string
  ended_at?: string
  exit_reason?: string
  /** Structured reason for a canceled run (model.CancelCause*): steer / retry /
   *  park / handoff / restart / watchdog / operator / project_stop /
   *  worker_kill / pause / operator_wait / model_stall / round_timeout. */
  cancel_cause?: string
  /** How the run died, recorded by the side that saw it die: transport (the link
   *  broke), intentional (the host closed on purpose), unknown (no reason). The
   *  console reads it; it never re-derives the class from error text. */
  failure_class?: string
  /** Transport self-heal restarts of this direction in the current episode
   *  (0 = none). Shown as "网络中断，自动重跑第 N 次（上限 3）". */
  auto_resume_attempt?: number
  events: number
  declared_facts: number
  /** Last evaluator verdict of this run (null/absent = never judged). */
  eval_pass?: boolean
  /** The verdict's reason, shown next to eval_pass in the run detail. */
  eval_reason?: string
  /** Structured settlement of this run's handoff. Absent on old rows. */
  ingest?: RunIngest
  /** A satisfied wait this run was started to carry; it is redelivered after an
   *  interrupted dispatch until the executor has confirmed receiving it. */
  wait_delivery?: WaitDelivery
  stop_reason?: string
  tokens?: number
  log_path?: string
  /** Peak context pressure of the run (running = live). */
  context_tokens?: number
  context_window?: number
  last_state?: string
}

/** One native command the run's harness session exposes (aop.ListCommands). */
export interface RunCommand {
  name: string
  aliases?: string[]
  usage?: string
  description?: string
}

/** GET /api/runs/{id}/commands: the session's command menu, read-only. */
export interface RunCommandsResponse {
  run_id: string
  session_id: string
  commands: RunCommand[]
  source: string
}

/** One host canonical event: the harness proto JSON stays raw on purpose. */
export interface NativeSessionEvent {
  cursor: string
  event: unknown
}

/** GET /api/runs/{id}/history (aop.ListEvents page). */
export interface RunHistoryPage {
  run_id: string
  session_id: string
  events: NativeSessionEvent[]
  next_cursor?: string
  has_more: boolean
  source: string
}

/**
 * What a retry would do, before it is committed (api retry-preview).
 *
 * Resume continues the harness session recorded by the failed run (memory kept);
 * a new session discards it. Both re-inject unconfirmed messages: resume only
 * the ones the failed run had already delivered, a new session every unconfirmed
 * message of the intent.
 */
export interface RetryPreview {
  intent_id: string
  status: string
  can_resume: boolean
  /** Why resume is unavailable (no session, session gone, wrong status, …). */
  resume_error?: string
  resume_session?: string
  resume_redeliver: number
  new_session_redeliver: number
}

/** Result of POST /p/<p>/api/intents/{id}/retry (202). */
export interface RetryResult {
  intent_id: string
  run_id: string
  resume: boolean
  redelivered: number
}

/** One executor recipient of an operator chat turn: a ledger row with its
 *  delivery state, or a skipped direction with the reason. */
export interface ChatItem {
  intent_id: string
  participant_id: string
  title?: string
  status?: string
  message_id?: string
  reason?: string
}

export type ChatTarget = 'commander' | 'all'

export interface Instruction {
  id: string
  intent_id?: string
  text: string
  version: number
  state: 'active' | 'revoked'
  created_by: string
  source_message_id?: string
  created_at: string
  updated_at: string
}

/** GET /api/instructions: operator rows (the console reads with state=all). */
export interface InstructionPage {
  instructions: Instruction[]
  total?: number
  has_more?: boolean
  next_cursor?: string
}

/** One ledger change of an instruction; `value` is the row at that version. */
export interface InstructionHistoryChange {
  seq: number
  operation?: string
  version: number
  at?: string
  fields?: string[]
  value?: Instruction
}

/** GET /api/instructions/<id>/history */
export interface InstructionHistoryResponse {
  history: InstructionHistoryChange[]
  total?: number
  has_more?: boolean
  next_cursor?: string
}

/** POST /api/chat: one operator sentence into the project conversation. */
export interface ChatResult {
  to: ChatTarget
  commander: { message_id: string; status: string }
  delivered: ChatItem[]
  skipped: ChatItem[]
}

/**
 * The one operator "下发" entry. The console sends a durable message only:
 * to the commander (`target: 'commander'`) or to one direction
 * (`target: 'intent'` + `intent_id`). Persistent instructions are composed by
 * the dedicated 操作员指令 surface (same endpoint, persistent=true), never by the
 * composer: a hint typed into chat must not silently become a standing rule.
 */
export type DirectiveTarget = 'commander' | 'project' | 'intent' | 'executors'
export type DirectiveKind = 'message' | 'instruction' | 'steer' | 'broadcast'

/** POST /api/directives. Invalid combinations are 400 `directive_invalid`:
 *  persistent+commander, one-shot+project, empty/overlong text; unknown intent
 *  is 404; a finished one-shot direction or a non-running steer is 409;
 *  a full recipient queue is 429 `message_backpressure`. */
export interface DirectiveRequest {
  text: string
  target: DirectiveTarget
  intent_id?: string
  persistent: boolean
  /** Only meaningful for one-shot intent targets; the server 409s if it is not running. */
  steer: boolean

  idempotency_key: string
}

/** The API view of one send. It is not a ledger row: the record lives in IOA;
 *  `id`/`event_id` are the application identity and `delivery_id` the IOA
 *  transport id. */
export interface SentMessage {
  id: string
  event_id?: string
  from_participant_id: string
  to_participant_id: string
  kind?: string
  text: string
  fact_refs?: string[]
  in_reply_to?: string
  status: string
  delivery_id?: string
  delivery_path?: string
  created_at: string
}

export interface DirectiveResponse {
  batch_id?: string
  total?: number
  failed?: number
  recipients?: {intent_id: string; message?: SentMessage; created: boolean; error?: string}[]
  kind: DirectiveKind
  target: DirectiveTarget
  persistent: boolean
  /** false when the idempotency key already named this directive (retry, no duplicate). */
  created: boolean
  intent_id?: string
  /** Present for kind=message: ioA accepted the record (not a read receipt). */
  delivery?: string
  message?: SentMessage
  /** Present for kind=instruction: the created/revived instruction row. */
  instruction?: Instruction
  /** Present for kind=steer: the new run continuing the same trajectory. */
  run_id?: string
  /** Present when the server turned a direction message into an escalation the
   *  commander has to answer. Absent means the commander was not told. */
  escalation?: { id: string; intent_id?: string }
}

/** A delegated child direction as the parent's panel shows it. */
/** Result of POST /api/intents/{id}/continue (202): the next turn on the
 *  previous run's harness session. */
export interface ContinueIntentResult {
  intent_id: string
  run_id: string
  resumed: boolean
  continued_from: string
}

export interface Participant {
  id: string
  /** What a message is sent to: the participant id, valid in every state. */
  address: string
  kind: 'intent' | 'commander' | string
  intent_id?: string
  title: string
  status?: string
  generation?: number
  run_id?: string
  profile?: string
  model?: string
  /** Live session address; present only while the participant's turn is running. */
  session?: string
  contactable: boolean
  note?: string
}

export interface Event {
	event_id?: string
	turn_id?: string
  session_id?: string
  kind: string
  at: string
  tool?: string
  role?: string
  text?: string
  ok?: boolean
  stop_reason?: string
  tokens?: number
  raw?: unknown
  /** Present on tool_result when the harness reported the call identity. */
  call_id?: string
  /** Tool execution time as the harness measured it; absent means not reported. */
  duration_ms?: number
  /** Harness status payload (compaction, context budget, …). */
  state?: string
  input_tokens?: number
  output_tokens?: number
  cached_input_tokens?: number
  cache_write_tokens?: number
  usage_requests?: number
  usage_missing?: number
  context_tokens?: number
  context_window?: number
  /** Guardrail event fields (kind guardrail_decision / guardrail_review). */
  guardrail_action?: 'record' | 'review' | 'block' | string
  guardrail_reason?: string
  guardrail_tool?: string
  guardrail_state?: 'pending' | 'approved' | 'rejected' | 'expired' | 'canceled' | string
  guardrail_operation_id?: string
  guardrail_call_id?: string
}

export interface IOARecord {
  seq: number
  ioa_message_id: string
  /** IOA node id that produced the record; an addressing fingerprint, not a participant. */
  sender?: string
  created_at?: string
  observed_at: string
  error?: string
  content?: { text?: string; [key: string]: unknown }
  envelope?: {
    id?: string
    event: string
    source?: { session_id?: string; task_id?: string; node_id?: string }
    target?: { session_id?: string; task_id?: string; node_id?: string }
    interrupt?: boolean
    chain?: string[]
    agent?: { name?: string; type?: string; mode?: string; model?: string }
    status?: string
    call_id?: string
  }
}

/** One addressable participant in the project IOA projection. A session id is
 *  opaque on the wire; the projection is the only thing that maps it to a
 *  person, so an address outside this map must stay unlabelled. */
export interface IOAProjectedParticipant {
  id: string
  kind: 'commander' | 'intent'
  intent_id?: string
  title: string
  session?: string
  run_id?: string
  generation?: number
}

/** One direct IOA message as the project projection reads it (oldest first).
 *  `from`/`to` are participant ids and stay absent when the record's address is
 *  not a project participant; the console shows the raw id instead of a guess. */
export interface IOAProjectedMessage {
  sender_node?: string
  ioa_message_id: string
  event_id?: string
  from?: string
  from_title?: string
  to?: string
  to_title?: string
  /** The raw IOA target address of a row whose target never resolved to a
   *  participant; display data, not attribution (it may be another project's). */
  to_address?: string
  text?: string
  content_type?: string
  /** Message semantics the sender declared (question/result/notice/...). */
  kind?: string
  /** Fact ids the message cites (Saker writes them into IOA content). */
  fact_refs?: string[]
  created_at?: string
  refs_messages?: string[]
  in_reply_to?: string
  /** The delivery position the control plane can prove: `saved` means the
   *  record is in IOA but the target session was not live at creation;
   *  `delivered` means a live run received it into its inbox; `undelivered`
   *  (console only) means the target resolves in no project of this instance,
   *  so nobody's inbox received it. */
  status: 'saved' | 'delivered' | 'undelivered'
  /** A later message cites this one through `refs.messages`. It is a separate
   *  marker: a reply never changes the original record's delivery status. */
  replied?: boolean
}

export interface IOAObservations {
  records: IOARecord[]
  sessions?: Record<string, string>
  /** Project participants keyed by participant id (project endpoint only). */
  participants?: Record<string, IOAProjectedParticipant>
  /** Project-scoped projection messages (project endpoint only). */
  messages?: IOAProjectedMessage[]
  cursor?: string
}

export interface BoardItem {
  id: string
  title: string
  /** Registering participant for intent rows; attribution, not permission. */
  created_by_participant_id?: string
  summary?: string
  /** Fact rows only: the author/operator withdrew the record. Board lists do not
   *  carry fact verdict states (there are none). */
  withdrawn?: boolean
  kind?: string
  origin?: string
  /** Stable external identity; historical "ioa:" records describe lifecycle observations. */
  source_ref?: string
  evidence?: number
  attempts?: number
  intent_id?: string
  created_at: string
  /** Live pulse for running intents (D57). */
  pulse?: RunPulse
}

export interface RunPulse {
  tool_failures?: number
  run: string
  started_at: string
  last_event_at?: string
  idle_seconds: number
  events: number
  declared_facts?: number
  /** Last model call's context size; the live pressure bar's numerator. */
  context_tokens?: number
  /** Configured context budget at run start. */
  context_window?: number
  /** Harness status payload (compaction / context pressure). */
  state?: string
  /** Most recent meaningful event: what the run is doing, not merely "alive". */
  last_kind?: string
  last_tool?: string
  last_text?: string
  /** Observed state of the run's subagent sessions (see session-activity.ts):
   *  'active' means a child turn is still open. Absent when the run never delegated. */
  session_activity?: string
}

export interface BoardView {
  capacity?: { running: number; limit: number; free?: number }
  generated_at: string
  case?: string
  intents: {
    total: number
    pending: number
    /** Subset of pending that carries stop fields: someone stopped it, or its
     *  last run failed. The scheduler skips it until an explicit run/retry/
     *  continue clears the fields (omitempty). */
    stopped?: number
    running: number
    /** Directions whose turn yielded for an external result or a human action. */
    waiting?: number
    done: number
    parked: number
  }
  facts: {
    notes?: number
    /** Active records of every kind and claim form, notes included; withdrawn excluded. */
    total: number
    with_evidence: number
    with_refs?: number
    with_refs_only?: number
    /** Rows the author/operator withdrew: audit material, not work. */
    withdrawn?: number
    by_kind: Record<string, number>
    /** Active records by read-time origin: declared | derived | heuristic | unknown. */
    by_origin: Record<string, number>
  }
  evidence: number
  runs: { total: number; running: number; done: number; failed: number; canceled: number }
  /** A closed goal is neither open nor met (withdrawn by the operator). */
  goals: {
    total: number
    met: number
    closed?: number
    /** Ledger-wide count of met goals whose receipt is stale (not the capped list length). */
    needs_review_total?: number
    needs_review?: GoalItem[]
    open: GoalItem[]
  }
  /** Knowledge-table size, never its text: a playbook is not a finding (D70). */
  playbooks?: { total: number; confirmed: number; candidates: number; retired?: number;archived?:number }
  open_intents: BoardItem[]
  waiting_intents?: BoardItem[]
  running_intents: BoardItem[]
  recent_findings: BoardItem[]
  recent_notes?: BoardItem[]
  done_intents: string[]
  /** Graph-as-memory: whether each open direction's premise still stands. */
  frontier?: FrontierItem[]
  /** Factual port aggregate: hosts that hold a service fact on a port. */
  ports?: PortGroup[]
  /** Known-host map: what the ledger has actually seen, not the scope text. */
  coverage?: CoverageItem[]
  /** Ledger-derived scope cells: tested has a result plus evidence, untested
   *  was only discovered. Nil on an empty ledger. */
  coverage_summary?: CoverageSummary
  /** Bounded (max 10) glance at discovered-but-untested cells; labels and the
   *  supporting fact id, never prose. Full list: GET /api/coverage. */
  coverage_blind_spots?: CoverageBlindSpot[]
  /** Pending directions that carry stop fields (a subset of the work above):
   *  someone stopped them, or their last run failed. */
  stopped_intents?: BoardItem[]
  /** Recent runs whose handoff settlement did not commit (bounded). */
  ingest_pending?: IngestPendingItem[]
}

/** One incomplete handoff settlement as the board/commander sees it. */
export interface IngestPendingItem {
  run: string
  intent_id?: string
  at: string
  status: string
  persisted: number
  declared: number
  pending?: PendingDeclaration[]
  reasons?: string[]
}

export interface CoverageItem {
  host: string
  services?: number
  /** Newest declared observation time; absent means unknown, never the entry time. */
  last_observed_at?: string
  /** Newest ledger entry time among the contributing observed facts. */
  last_entered_at?: string
  /** Contributing observed facts whose observation time is unknown. */
  observation_unknown?: number
  last_intent?: string
  open?: boolean
  running?: boolean
}

/** Counts of ledger-derived scope cells. "hosts" is hosts appearing in a cell. */
export interface CoverageSummary {
  tested: number
  untested: number
  hosts: number
}

/** One discovered-but-untested cell on the board prompt (labels + fact id). */
export interface CoverageBlindSpot {
  host: string
  selector_kind: string
  selector: string
  /** The structured condition label recorded on the cited evidence; absent
   *  when the writer recorded none (not "anonymous"). */
  condition?: string
  /** The fact row that contributed the cell. */
  fact?: string
}

/** One host × selector × condition cell from GET /api/coverage. */
export interface CoverageCell {
  /** Stable identity across rebuilds. */
  key: string
  host: string
  selector_kind: string
  selector: string
  condition?: string
  condition_known: boolean
  result?: string
  /** True only when a fact for the cell has both a result and evidence. */
  tested: boolean
  fact?: string
  evidence_ids?: string[]
  last_seen: string
}

/** Per-host summary of the cells (not the host-map coverage list). */
export interface CoverageHostSummary {
  host: string
  tested: number
  untested: number
  selectors: number
}

/**
 * GET /api/coverage. `tested`/`untested`/`hosts` describe the whole requested
 * scope; `cells` is one page of the requested layer; `blind_spots` is a
 * bounded glance (max 10). Nothing here enumerates undiscovered endpoints.
 */
export interface CoverageResponse {
  cells: CoverageCell[]
  blind_spots: CoverageCell[]
  tested: number
  untested: number
  hosts: CoverageHostSummary[]
  next_cursor?: string
  has_more: boolean
  note: string
}

export interface FrontierItem {
  id: string
  title: string
  /** Registering participant; attribution, not permission. */
  created_by_participant_id?: string
  status?: string
  /** True when the direction itself can start: it carries no stop fields.
   *  It says nothing about the mounted facts. */
  ready: boolean
  /** Mounted fact ids that are missing or withdrawn. An annotation,
   *  not a dispatch blocker. */
  blocked_on?: string[]
  last_stop?: string
  last_declared?: number
  /** Number of mounted facts (from_fact_ids) the direction cites. */
  prerequisites?: number
  /** True when the direction has no mounted fact: it can start without a prior
   *  assertion. A reference/pin is not a mounted fact and does not clear this. */
  no_premise?: boolean
  /** Mounted fact ids whose claim version changed after this direction was
   *  created. An old conclusion cannot stand in for the new assertion. */
  premise_changed?: string[]
  /** Open descendant directions below this one (the parent may be waiting). */
}

export interface OperatorFrontierItem extends FrontierItem {
  /** Who stopped this direction (operator / commander / watchdog), when it
   *  carries a stop stamp. Empty means it is queued work. */
  stopped_by?: string
  premise_issues?: { fact_id: string; reason: string }[]
  /** Premises whose original evidence is missing or damaged. Advisory only:
   *  the direction can still dispatch. */
  no_evidence_facts?: string[]
  omitted_premise_issues?: number
}

export interface GoalItem {
  id: string
  statement: string
  start?: string
  quantified_target?: string
}

export interface PortGroup {
  port: string
  hosts: string[]
  members: string[]
}

export interface DeciderStatus {
  context_tokens?: number
  context_window?: number
  context_percent?: number | null
  compacted?: boolean
  handoff_missing?: number
  handoff_released?: boolean
  no_action_rounds?: number
  enabled: boolean
  model?: string
  rounds: number
  tokens_total: number
  stalled: number
  last_round_at?: string
  last_wake?: string
  last_digest?: string
  last_error?: string
  last_fallback?: string
  last_actions?: DecisionAction[]
  last_notes?: string[]
  last_attention?: AttentionReason[]
  pending_attention?: AttentionReason[]
  attention_delivered?: boolean
  /** Live phase of the round in flight; present while idle too. */
  activity?: DeciderActivity
  /** Idle heartbeat cadence, for the live card's countdown copy. */
  heartbeat_seconds?: number
  /** Operator kill switch: no model calls while true. */
  paused?: boolean
  /** Why it is paused (operator, provider failure, completed engagement, restart). */
  paused_reason?: string
  /** Seconds since the decider loop started (unattended runs). */
  uptime_seconds?: number
  /** Tokens spent by dispatched runs in the last hour (recorded, not capped). */
  run_tokens_last_hour?: number
  /** Long-session cache size and how many old rounds were dropped (D56). */
  session_rounds?: number
  session_dropped?: number
  /** The time box the commander set for itself (PUT /api/commander/deadline); absent when it set none. */
  deadline?: CommanderDeadline
  /** Goal open, nothing in flight and a request waiting on the operator: which ones, and since when. */
  waiting_operator?: { requests: string[]; since: string }
}

/** The commander's own deadline (internal/store CommanderDeadline). */
export interface CommanderDeadline {
  due_at: string
  note?: string
  set_at: string
  set_by_run?: string
}

/** What the commander is doing right now (internal/decider Activity). */
export interface DeciderActivity {
  /** idle | debounce | board | model | tool | apply | paused | blocked */
  phase: string
  round?: number
  /** The wake that started this round: heartbeat / intent_done / operator … */
  wake?: string
  detail?: string
  tool?: string
  /** When the current phase began. */
  since?: string
}

export interface BoardResponse extends BoardView {
  operator_frontier?: OperatorFrontierItem[]
  usage?: TokenTotals
  decider: DeciderStatus
  project_paused?: boolean
  /** Who parked the project, as the server's machine code (PauseKind); only set
   *  while paused. A commander stop must not be inferred from the reason prose. */
  project_pause_kind?: PauseKind
  /** Board fingerprint for observation; durable attention controls model wakes. */
  digest?: string
  /** The watchdog's cadence and last sweep: observation, not policy (api.Watch). */
  guard?: {
    interval_seconds: number
    idle_timeout_seconds?: number
    started_at?: string
    completed_at?: string
    in_progress: boolean
    guard_canceled: number
    auto_redispatched: number
    activity?: {
      intent_id: string
      host_online?: boolean
      turn_ended?: boolean
      open_tools?: number
      facts: number
    }[]
    recent?: {
      run_id: string
      successor_run_id?: string
      reason?: string
      disposition?: { state: 'skipped' | 'failed'; reason: string }
    }[]
  }

  /** Re-dispatch beyond a direction's first attempt (retry/wake/steer/handoff). */
  redispatch?: RedispatchStats
  /** Latest runs' non-fatal problems, newest first (bounded by the server). */
  handoff_warnings?: HandoffWarning[]
  /** The operator's action contract (internal/api/project_actions.go): what
   *  pause/resume/append-goal would do right now and why. The console renders
   *  the buttons from this instead of deriving 「已收口」 from paused + goals. */
  project_actions?: ProjectActions
}

/** One project-level action and the machine code saying why it is (not) available. */
export interface ProjectAction {
  id: 'pause' | 'resume' | 'append_goal' | string
  enabled: boolean
  /** Stable code; copy may change, the code may not (`ok`, `nothing_to_continue`,
   *  `closeout_in_progress`, `paused_manual`, `paused_completion`, …). */
  reason_code: string
  /** One sentence for the operator, written by the backend. */
  reason: string
}

/** The counters the action decisions were read from — for explaining, not deciding. */
export interface ProjectActionFacts {
  has_ledger: boolean
  goals_total: number
  goals_met: number
  goals_open: number
  goals_closed?: number
  goals_active: number
  goals_stale_receipt?: number
  pending_directions: number
  stopped_directions?: number
  parked_directions?: number
  running_directions?: number
  unread_messages?: number
  closeout?: boolean
  deleting?: boolean
}

/** A two-sided truth ("all goals met" AND "three directions still open"). */
export interface ProjectNote {
  code: string
  text: string
}

export interface ProjectActions {
  state: { paused: boolean; kind: string; reason?: string; restart_recovery_error?: string }
  facts: ProjectActionFacts
  actions: ProjectAction[]
  notes?: ProjectNote[]
}



export interface RedispatchStats {
  total: number
  /** Directions that needed at least one re-dispatch. */
  directions: number
}

export interface HandoffWarning {
  run: string
  intent_id?: string
  warnings: string[]
}

export interface DecisionAction {
  kind: string // intent|steer|say|complete|noop|error
  id?: string
  text?: string
}

/** One read the decider made before acting (D54). */
export interface DecisionTool {
  tool: string
  args?: string
  ms?: number
  error?: string
}

export interface Decision {
  context_tokens?: number
  context_window?: number
  context_percent?: number | null
  compacted?: boolean
  handoff?: boolean
  handoff_missing?: number
  handoff_released?: boolean
  no_action_rounds?: number
  new_facts?: number
  run_id?: string
  note_read?: NoteRef
  handoff_receipt?: NoteRef
  at: string
  round: number
  wake: string
  board_digest: string
  model?: string
  ms: number
  tokens: number
  fallback?: string
  error?: string
  actions?: DecisionAction[]
  tools?: DecisionTool[]
  /** Long-session cache size when this round was decided (D56). */
  session_rounds?: number
  session_dropped?: number
  notes?: string[]
  attention?: AttentionReason[]
  attention_through?: number
  attention_delivered?: boolean
}

export interface AttentionReason {
  code: string
  kind: string
  id: string
  intent_id?: string
  seq?: number
  version?: number
  detail: string
}

export interface Poc {
  id: string
  name?: string
  severity?: string
  tags?: string
  author?: string
  file: string
  size: number
  // metadata_only marks a template whose header could not be parsed: it is
  // still a real file in the library, it just carries no structured fields.
  metadata_only?: boolean
  metadata_error?: string
}

/** A judgment bound to the mirrored assertion. The library copies only the
 *  newest judgment whose claim version/hash matches the entry's current
 *  assertion (the full history stays on the source fact). Older library entries
 *  predate the binding fields: absent means binding unknown, never current. */
export interface VulnReview {
  verdict: 'pass' | 'needs_evidence' | 'reject'
  notes?: string
  verifier_run?: string
  created_at: string
  /** Assertion the judgment judged; absent on old library entries = unknown. */
  claim_version?: number
  /** Assertion fingerprint the judgment judged; absent = unknown. */
  claim_hash?: string
}

/** Operator classification for a vulnerability library entry, matching
 *  `internal/vulnlib/label.go`'s `Labels` 1-to-1. It is a classification rather
 *  than a fact state: project agents cannot see it and never read it. */
export type VulnLabel =
  | 'pending'
  | 'in_progress'
  | 'confirmed'
  | 'resolved'
  | 'fixed'
  | 'false_positive'
  | 'ignored'
  | 'duplicate'
  | 'risk_accepted'

export interface VulnEntry {
  id: string
  project_id: string
  project?: string
  source_id: string
  intent_id?: string
  intent?: string
  title: string
  summary?: string
  doc?: string
  /** Assertion this entry mirrors at the time it was written; the copied
   *  review must match it to count as current. Absent on old entries =
   *  unknown, never the current version. */
  claim_version?: number
  claim_hash?: string
  /** The writer's own base copied from the source fact (observed|inferred). The
   *  library never derives or rewrites a confidence label. Absent = not
   *  declared, never a default. */
  declared_confidence?: string
  /** Read-time provenance class copied from the source fact. */
  confidence_state?: 'declared' | 'legacy_unrecorded' | 'not_recorded'
  /** Copied from the source fact when the library entry was written (the library
   *  is a projection, not a second judge): critical|high|medium|low, absent =
   *  unlabelled. */
  severity?: string
  /** dynamic|static, mirrored from the source fact only when declared; absent
   *  means no proof mode was recorded and must not be read as dynamic. */
  proof?: 'dynamic' | 'static'
  /** Read-time provenance class of proof copied from the source fact. */
  proof_state?: 'declared' | 'legacy_unrecorded' | 'not_recorded'
  /** The newest independent judgment bound to this entry's current assertion,
   *  copied from the project ledger. Absent when no judgment is bound to the
   *  current assertion. It is a record, not the entry's state. */
  review?: VulnReview
  /** The source fact was withdrawn: kept for audit, not as a conclusion. */
  withdrawn?: boolean
  /** Operator classification; always present on entries returned by the server. */
  label: VulnLabel
  /** When the current label was set; omitted while never labelled. */
  labeled_at?: string
  evidence?: string[]
  evidence_dropped?: string[]
  created_at: string
  updated_at: string
  orphaned?: boolean
}

export interface VulnListParams {
  project?: string
  q?: string
  /** One of VulnLabel; sent verbatim so the server reports invalid values as 400
   *  rather than the frontend silently dropping them. */
  label?: string
  /** critical|high|medium|low|none (none = ungraded); sent verbatim so invalid
   *  values surface as 400 from the server. */
  severity?: string
  /** time|severity; sent verbatim so invalid values surface as 400 from the server. */
  sort?: string
  page?: number
  pageSize?: number
}

export interface VulnListPage {
  vulns: VulnEntry[]
  total: number
  matched: number
  by_label: Record<string, number>
  by_severity: Record<string, number>
  page: number
  page_size: number
}

export interface VulnLabelState {
  id: string
  source_id: string
  project_id: string
  label: VulnLabel
  labeled_at?: string
}

export interface VulnLabelResult {
  changed: number
  labeled: VulnLabelState[]
}

export type VulnExportFormat = 'md' | 'csv' | 'json'

export interface ReportCheck {
  rule: string
  ok: boolean
  detail?: string
}

export interface ReportMeta {
  id: string
  /** What a reader must act on, not what was written when the report was
   *  generated: `stale` is recomputed on read (the ledger moved after the run),
   *  and only `ready` has a deliverable body. `draft` is still being written,
   *  `incomplete` finished but failed its own checks. */
  status: 'draft' | 'incomplete' | 'ready' | 'stale'
  created_at: string
  finished_at?: string
  source_digest: string
  findings: number
  run_id?: string
  checks?: ReportCheck[]
}

/**
 * The review record a report snapshot copied into one finding: the review of the
 * assertion the row describes, not the fact's state. Distinct from
 * {@link FactReview} (the ledger row): no id/fact_id, the actor is `by`, and the
 * time key is `at`.
 */
export interface ReviewRecord {
  /** pass | needs_evidence | reject — the review's own conclusion. */
  verdict: 'pass' | 'reject' | 'needs_evidence'
  notes?: string
  /** Platform text about the review (e.g. an integrity stop). A pass with no
   *  notes and no diagnostic has no stated basis: show the gap, never a reason. */
  diagnostic?: string
  /** The assertion version this record proved; the row must be that version. */
  claim_version: number
  /** When the review record was written. */
  at: string
  /** Who recorded it (operator id, or "verifier" for a verifier run). */
  by?: string
  verifier_run?: string
}

/** One assertion cited by a finding, with the supporting record. */
export interface ReportFindingCitation {
  fact: string
  /** The assertion version the row described; absent on reports written before
   *  citations carried a version (unknown, never assumed current). */
  fact_claim_version?: number
  /** Evidence file paths inside the report directory (`evidence/<id>-<name>`). */
  evidence: string[]
  /** The current assertion's review record, when one exists. */
  review?: ReviewRecord
}

/** One report entry, with additional citations when observations were merged. */
export interface ReportFinding extends ReportFindingCitation {
  title: string
  description: string
  reproduction: string
  merged?: ReportFindingCitation[]
}

/** Something the review queue accepted: how many were queued, how many were
 *  already being reviewed by a run in flight (not errors, just skipped). */
export interface VerifyPendingResult {
  queued: number
  skipped: number
}

/** One delivered report's citation of a fact. `claim_version` absent means the
 *  report predates versioned citations and cannot vouch for the current claim. */
export interface ReportCitationRef {
  report: string
  claim_version?: number
}

/** One live conclusion no delivered report cites at its current claim
 *  version (`unreported.items`). `previous` keeps the reports that cite an older
 *  (or unknown) version, so "v2 not covered" is not shown as "never mentioned". */
export interface ReportUnreportedFact {
  /** The fact id. The API names this key `fact`, not `id`. */
  fact: string
  title: string
  previous?: ReportCitationRef[]
}

/**
 * The precheck's second half. `unreadable` and `uncounted` are named report ids,
 * never zeroes: a report whose rows could not be read cannot prove that a fact
 * was *not* cited, and a report that failed its own checks is not a delivered
 * citation. Both therefore stay visible instead of being folded into a count.
 */
export interface ReportUnreported {
  /** Live (reportable, not withdrawn) facts no delivered report cites. */
  total: number
  /** How many rows the server will return at most. */
  limit: number
  items: ReportUnreportedFact[]
  /** The boundary note written where the figure is produced. */
  note?: string
  unreadable?: string[]
  uncounted?: string[]
  /** Delivered reports whose citations carry no assertion version. Their rows
   *  cannot count as coverage of the current claim. */
  unknown_version_reports?: string[]
}

export interface ReportEvidenceIssue {
  evidence?: string
  uri?: string
  fact_ids?: string[]
  /** missing | digest_mismatch | unreadable | no_ledger_row */
  kind: string
  detail?: string
}

/** The on-demand completeness answer (`?evidence=1`). `checked` separates a
 *  clean scan from a server that did not answer the field. */
export interface ReportEvidencePrecheck {
  checked: boolean
  missing?: ReportEvidenceIssue[]
  conflicts?: ReportEvidenceIssue[]
}

/** GET /p/<p>/api/reports/precheck, read before a report run starts.
 *
 * `reportable` is the number of live conclusions a report would carry;
 * `withdrawn` counts conclusions kept only for audit. `running` means a report
 * is already being written. `unreported` is optional because a server older
 * than that field simply does not answer it — absent means "not provided",
 * never "0 facts". `cited` is the matching count of live conclusions a delivered
 * report already cites at their current claim version (the server may omit it).
 * There is no verified/unverified/rejected count: a fact has no verdict state. */
export interface ReportPrecheck {
  reportable: number
  /** Withdrawn conclusions: kept in the ledger for audit, never in a report. */
  withdrawn?: number
  /** Live conclusions a delivered report already cites at their current claim. */
  cited?: number
  running: boolean
  unreported?: ReportUnreported
  /** Present only on the generation-time request (`?evidence=1`). */
  evidence?: ReportEvidencePrecheck
}

export interface ProjectInfo {
  id: string
  name: string
  scope?: string
  description?: string
  created: string
  intents: number
  facts: number
  evidence: number
  running: number
  /** This project's own concurrency cap; null = inherit the instance default. */
  max_runs?: number | null
  /** The cap dispatch actually enforces (the override, or --max-runs when none). */
  max_runs_effective: number
  /** This project's own commander round wall clock ("15m"); empty = inherit the
   *  instance --round-timeout, "0" = no cap (D91). */
  round_timeout?: string
}

/** Options accepted by project creation, applied before the first dispatch so the
 *  operator never has to "create → pause → edit settings → resume". Every key is
 *  optional: an absent key keeps the instance default for that project. */
export interface CreateProjectOptions {
  /** The 创建并开始 / 只创建 choice. `true` creates a live project and asks the
   *  commander for its first round; `false` creates it paused as not_started, so
   *  nothing runs until the operator starts it. */
  start?: boolean
  /** This project's own executor concurrency; 0 = unlimited, absent = inherit. */
  max_runs?: number
  /** Commander round wall clock ("15m", "0"); absent = inherit --round-timeout. */
  round_timeout?: string
}

/** A directory under the data root that did not load. The instance still serves
 *  every project that did load; these are listed so the operator can see which
 *  one is missing and why instead of silently losing it. The directory is never
 *  deleted or rewritten by the loader. */
export interface SkippedProject {
  id: string
  /** Absolute path of the directory that failed to load. */
  dir: string
  /** The loader's own error text, verbatim. */
  error: string
}

/** One vuln-library index that was set aside at boot because it could not be
 *  read as a valid index. The file is renamed (never truncated or deleted) and
 *  the instance keeps running with an empty library, so the operator has to learn
 *  about it from the UI, not from a log line. `null` means this boot
 *  quarantined nothing; an absent field means an older build answered, which
 *  must not be read as "nothing was quarantined". */
export interface VulnLibraryQuarantine {
  /** Absolute path the broken index was moved to (`…vulns.json.corrupt-<stamp>`). */
  path: string
  /** The parser's own error text, verbatim. */
  reason: string
  /** When the boot quarantined it (RFC 3339, instance clock). */
  quarantined_at: string
}

/** One whole-project transfer archive. Files carries a SHA-256 per entry; the
 *  console shows the summary, never the file list. */
export interface ProjectExportManifest {
  format: string
  version: number
  exported_at: string
  source_version?: string
  project: { id: string; name: string; created: string; schema_version: number }
  counts: { intents: number; facts: number; evidence: number; runs: number; files: number; bytes: number }
  files: { path: string; size: number; sha256: string }[]
  /** Evidence rows whose original was already gone when the package was made. */
  missing?: string[]
}

export interface ProjectExportResult {
  name: string
  /** Download path for the archive (attachment, console-authenticated). */
  url: string
  size: number
  manifest: ProjectExportManifest
}

export interface ProjectImportResult {
  project: ProjectInfo
  manifest: ProjectExportManifest
}

/** One MCP server declaration; wire shape of cyber-harness tools/mcp.ServerConfig. */
export interface MCPServerConfig {
  command?: string
  args?: string[]
  env?: Record<string, string>
  cwd?: string
  url?: string
  headers?: Record<string, string>
  /** nil/absent mounts every tool; an explicit empty list mounts none. */
  tools?: string[] | null
  startupTimeoutSeconds?: number
  timeoutSeconds?: number
}

/** POST /api/settings/check: one bounded connectivity probe. */
export interface SettingsCheck {
  probed?: boolean
  available: boolean
  error?: string
  returned_model?: string
  ms?: number
  models?: string[]
  /** "host" = measured by the live harness; "self" = the controller's own probe. */
  source?: 'host' | 'self' | string
}

/** GET (saved) or POST (draft) /api/models: the endpoint's catalogue, read by the controller. */
export interface ModelsCatalog {
  models: string[]
  limits: Record<string, number>
  base_url: string
  provider?: string
  source?: string
}

/**
 * Read-only projection of `guardrail` in the operator's cyber.yaml.
 * The console never edits it (the operator writes the section directly), and it
 * never sees a key: only "configured" flags and the routing metadata.
 */
export interface SettingsGuardrailSummary {
  configured: boolean
  provider: string
  mode?: string
  /** What an unavailable/failed judge does: "allow" is the explicit fail-open. */
  on_error?: string
  /** Judge and record, always allow — grey rollout. */
  shadow?: boolean
  /** Tool names narrowed by the policy; empty = every tool. */
  scope?: string[]
  allow_prefixes_count?: number
  jev_configured?: boolean
  jev_custom_endpoint?: boolean
  llm?: { configured?: boolean; model?: string; base_url?: string }
  reason?: string
}

export interface SettingsGuardrailInput {
  provider: string
  llm_base_url?: string
  llm_model?: string
  llm_api_key?: string
  jev_base_url?: string
  jev_api_key?: string
}

/** Instance-level LLM configuration; the key itself is never returned. */
export interface SettingsView {
  base_url: string
  api_key?: string
  api_key_set: boolean
  model: string
  provider?: string
  context_window?: number
  max_tokens?: number
  configured: boolean
  /** The harness profile file the form edits (~/.cyber/cyber.yaml). */
  path: string
  /** Pre-harness settings.json, kept in sync for older binaries. */
  legacy_path?: string
  /** Set when the file exists but cannot be parsed. */
  harness_error?: string
  /** Product sections the local scan reads from extensions (masked on read). */
  mcp_servers?: Record<string, MCPServerConfig>
  search_has_key?: boolean
  search_key_count?: number
  /** The stored product section exists but cannot be parsed. */
  product_error?: string
  /** Write-only: never persisted or echoed. Empty keeps the stored key. */
  search_tavily_key?: string
  /** Write-only: remove the stored Tavily keys. */
  clear_search_key?: boolean
  /** Response-only save outcome: "online" | "restart" | "saved". */
  applied?: string
  requires_restart?: boolean
  restart_reason?: string
  /**
   * The scan node's capture-directory retention cap in bytes, shared by every
   * project on that node (traffic.body_retention_bytes). 0/absent means the
   * generated default (2 GiB) applies; this is NOT a per-project body quota.
   */
  traffic_body_retention_bytes?: number
  /** Read-only judge summary (absent on servers that predate the projection). */
  guardrail?: SettingsGuardrailSummary
  guardrail_editable?: boolean
  gateway?: SettingsGatewayView
}

/**
 * The tool API gateway as the settings panel reads it. The document is the
 * masked YAML for the `gateway` section plus `cyberhub.proxy`: the harness's
 * secret fields read back as "***" and a save that posts the placeholder keeps
 * the stored value.
 */
export interface SettingsGatewayView {
  instances: number
  enabled: number
  proxy_configured: boolean
  /** A saved shape the console cannot render/edit; the file must be fixed by hand. */
  reason?: string
  /** The panel may save the section: the operator file exists and parses. */
  editable?: boolean
  document?: string
}

export interface SettingsGatewayInput {
  document: string
}

/**
 * The tool egress as the settings page reports it: the saved selection plus one
 * probe through a throwaway scan process. `probe` is a measurement (green/red);
 * `probe_error` means the check itself could not run and is not a verdict.
 */
export interface EgressStatus {
  mode: 'direct' | 'single' | 'subscription' | 'unknown'
  configured: boolean
  /** An instance name, or a proxy URL with userinfo removed. */
  egress?: string
  capture: boolean
  /** A saved shape the scan refuses at startup, or a selected instance it will
   *  not load (a disabled clash instance is accepted by name and then skipped). */
  invalid?: string
  /** The subset of `invalid` that makes the scan exit before it can dial; a
   *  probe cannot run, so the console reports a failed check, not a red probe. */
  refused?: boolean
  probe?: EgressProbe
  probe_error?: string
}

export interface EgressProbe {
  ok: boolean
  http_code?: number
  duration_ms: number
  error?: string
  at: string
  target: string
}

/** Instance-level knob that lives beside the model profile: the auxiliary gate
 *  review and report runs share. */
export interface RuntimeSettings {
  auxiliary_concurrency: number
  max_auxiliary_concurrency: number
}

export interface AssetHost {
  host: string
  ports: { port: string; summary?: string }[]
}

export interface ImportResult {
  imported?: number
  updated?: number
  skipped?: number
  ids?: string[]
  errors?: string[]
  [k: string]: unknown
}

export interface Paged<T> {
  [k: string]: T
}

// ---- 态势（GET /api/fleet）：所有项目 + 节点的一份快照 ----

/** A direction as the fleet row list needs it (identity + live pulse). */
export interface FleetTask {
  id: string
  title: string
  node?: string
  status: IntentStatus | string
  attempts: number
  run_id?: string
  created_at: string
  pulse?: RunPulse
}

/** One bar on the fleet timeline. */
export interface FleetRun {
  id: string
  intent_id: string
  title: string
  node: string
  status: RunStatus
  purpose?: string
  stop_reason?: string
  cancel_cause?: string
  started_at: string
  ended_at?: string
  events: number
  tokens?: number
  declared_facts?: number
  context_tokens?: number
  context_window?: number
}

export interface TokenPoint {
  at: string
  tokens: number
  runs?: number
  /** Which node the spend happened on (empty for an unknown/legacy run). */
  node?: string
}

export interface FleetProject {
  usage?: TokenTotals
  id: string
  name: string
  scope?: string
  decider: DeciderStatus
  intents: {
    total: number
    pending: number
    /** Pending directions that carry stop fields (omitempty). */
    stopped?: number
    running: number
    /** Directions whose turn yielded for an external result or a human action. */
    waiting?: number
    done: number
    parked: number
  }
  facts: { total: number; with_evidence: number; withdrawn?: number }
  evidence: number
  goals: { total: number; met: number; closed?: number }
  runs: { total: number; running: number; done: number; failed: number; canceled: number }
  running: FleetTask[]
  open: FleetTask[]
  recent_runs: FleetRun[]
  /** Sparse per-minute token spend for the last three hours. */
  token_series?: TokenPoint[]
  /** Sum of the run tokens carried in this snapshot. */
  tokens: number

}

export interface FleetNodeHealth {
  online: boolean
  agents?: number
  latency_ms?: number
  checked_at?: string
  error?: string
}

export interface FleetNode {
  id: string
  transport?: string
  endpoint?: string
  note?: string
  /** Directions assigned to it right now (not a health probe). */
  running: number
  health: FleetNodeHealth
}

export interface FleetResponse {
  generated_at: string
  projects: FleetProject[]
  nodes: FleetNode[]
}

export interface KBEntry {
  id: string
  title: string
  description: string
  detail: string
  commands?: string[]
  tags?: string[]
  source?: string
  created_at?: string
  applicability?: string
  source_refs?: string[]
  updated_at?: string
  /** Which layer served this copy. Built-in entries ship in the binary; instance
   *  entries live only in <data>/kb. Candidate payloads have no layer. */
  origin?: 'builtin' | 'instance'
  /** Instance entry shadowing a built-in entry with the same id. */
  covers_builtin?: boolean
}

export interface KBCandidate {
  id: string
  version: number
  entry: KBEntry
  reason: string
  origin?: string
  base_revision: string
  created_at: string
  updated_at: string
  published: boolean
}

export interface KBResponse {
  dir: string
  entries: KBEntry[]
  revisions: Record<string, string>
  deleted_revisions: Record<string, string>
}

export type KBCandidateInput = Pick<KBCandidate, 'entry' | 'reason'> & Partial<Pick<KBCandidate, 'id' | 'version' | 'base_revision'>>

export interface HTTPFlowRecord {
  ref: string
  run_id: string
  intent_id: string
  session_id?: string
  event_id: string
  flow_id: string
  method: string
  url: string
  status: number
  at: string
  complete: boolean
  error?: string
  /** The scan node never persisted the body bytes: what we show is a preview. */
  preview_only?: boolean
  /** The stored/forwarded body is shorter than the observed one. */
  truncated?: boolean
  request_bytes: number
  response_bytes: number
  operation?: {call_id?: string; operation_id?: string; resource_id?: string; correlation?: number}
}
export interface HTTPFlow {
  record: HTTPFlowRecord
  flow: {
    request?: {method?: string; url?: string; protocol?: string; headers?: {name: string; value: string}[]; body?: string}
    response?: {status_code?: number; reason_phrase?: string; headers?: {name: string; value: string}[]; body?: string}
  }
}

/** One file in the executor's case directory. */
export interface RunCaseFile {
  name: string
  size: number
}

/** One spawnable/visible worker: an intent plus the state of its latest run. */
export interface WorkerView {
  intent_id: string
  participant_id: string
  title: string
  status: string
  created_by_participant_id?: string
  node?: string
  /** Historical run metadata only: new runs no longer resolve a profile. */
  profile?: string
  resolved_profile?: string
  run_id?: string
  run_status?: string
  model?: string
  running: boolean
  /** Who stopped this direction, and why (empty when only the last run
   *  failed). Shown so a stopped row is not read as queued work. */
  stopped_by?: string
  stopped_reason?: string
  /** Why the direction was parked. Shown on the roster so a parked row is not
   *  read as queued work; empty for every non-parked row. */
  park_reason?: string
  parked_at?: string
  last_event_kind?: string
  last_event_text?: string
  last_event_at?: string
  created_at: string
  /** True while the worker may be stopped; the server decides. */
  can_kill: boolean
}

export interface WorkersResponse {
  workers: WorkerView[]
  count: number
}

export interface KillWorkerResponse {
  killed: boolean
  intent_id: string
  run_id?: string
  cancel_cause?: string
  canceled: boolean
  worker: WorkerView
}

/** One directed peer rule: From may message To (participant ids or "commander"). */
export interface PeerRule {
  from: string
  to: string
}

/** Project message-authorization policy; mode open is the default. */
export interface PeerPolicy {
  mode: 'open' | 'allowlist' | string
  allow?: PeerRule[]
}

export interface PeerPolicyResponse {
  peer_policy: PeerPolicy
  /** Effective mode, already defaulted by the server ("open" when unset). */
  mode: string
}

/** What one run was handed and what it wrote back (api/runs/{id}/context). */
export interface RunContext {
  run_id: string
  intent_id: string
  intent_title: string
  intent_status: string
  status: string
  stop_reason?: string
  tokens?: number
  prompt?: string
  steer?: string[]
  graph?: unknown
  declared?: Record<string, unknown>[]
  asks?: Record<string, unknown>[]
  files?: RunCaseFile[]
}

// ---- project documents ------------------------------------------------------
//
// A project carries three plain-text documents and nothing else: 起点 (what is
// known, who is in scope), 目标 (the falsifiable end state) and 约束 (the one
// hard line plus the cleanup obligation). They are edited whole, every save is a
// revision, and there are no entries, ids or visible/revoked states to manage.
export type DocumentKind = 'scope' | 'goal' | 'constraints'

export interface ProjectDocument {
  text: string
  /** 0 means "never edited through the API yet": the text still comes from the
   *  project (scope, built-in constraints) or the goal row, and a first save
   *  sends 0 back. */
  revision: number
  updated_at?: string
  updated_by?: string
  /** Only on `goal`: which goal this document is the statement of. The goal
   *  document has one truth (the earliest open goal), so the console can say
   *  which one an edit lands on instead of guessing. */
  goal_id?: string
}

export interface DocumentsResponse {
  documents: Record<Exclude<DocumentKind, 'goal'>, ProjectDocument> & { goal?: ProjectDocument }
}

export interface DocumentRevision {
  revision: number
  text: string
  /** The server sends `updated_at`/`updated_by`; a goal revision may only carry
   *  the time it was written. Missing means "not recorded", never a fake date. */
  updated_at?: string
  updated_by?: string
  /** Only on the goal document: which goal the statement belongs to. */
  goal_id?: string
  /** Unified diff against the previous revision when the server computes one. */
  diff?: string
}

export interface DocumentHistoryResponse {
  goal_id?: string
  revisions: DocumentRevision[]
}

export interface DocumentSaveResponse {
  revision: number
  updated_at: string
}
