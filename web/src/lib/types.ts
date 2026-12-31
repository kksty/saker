export type IntentStatus =
  | 'pending'
  | 'running'
  | 'waiting'
  | 'done'
  | 'parked'
export type RunStatus = 'running' | 'done' | 'failed' | 'canceled'

export interface AccessSharing {
  mode: 'project' | 'intents' | 'operator' | string
  intents?: string[]
}
export interface AccessHeader {
  name: string
  value: string
}
export interface AccessHeaderMaterial {
  schema_version: 1
  headers: AccessHeader[]
}
export interface AccessEntry {
  id: string; name: string; kind: 'browser' | 'state' | 'request' | 'headers'; origin: string; url: string
  account?: string; role?: string; tenant?: string; note?: string; session?: string; profile?: string; created_at: string
  lease?: BrowserLease
  browser_control?: { mode: 'cdp' | 'managed'; session_recorded: boolean }
  intent_id?: string
  path_prefixes?: string[]
  sharing?: AccessSharing
  header_count?: number
  material_sha256?: string
  headers?: AccessHeader[]
}
export interface AccessCreateInput {
  name?: string
  kind: string
  origin?: string
  note?: string
  cdp_url?: string
  intent_id?: string
  request_id?: string
  path_prefixes?: string[]
  sharing?: AccessSharing
  material?: unknown
}
export interface AccessAuditRecord {
  at: string
  event: string
  use_id?: string
  access_id: string
  material_sha256?: string
  participant_id?: string
  run_id?: string
  intent_id?: string
  generation?: number
  target_origin?: string
  target_path?: string
  sharing?: string
  purpose?: string
  reason?: string
  deleted_by?: string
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
  at?: string
  request: { id: string; request: string; access_ids?: string[]; response?: string; resolution?: 'completed' | 'unavailable'; completed_at?: string }
}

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
  guardrail?: OperatorInboxGuardrail
  recent?: AuthorizationRequest[]
  total: number
  summary?: OperatorInboxSummary
}

export interface OperatorInboxItem {
  kind: 'authorization' | 'handoff' | 'acceptance' | 'warning' | 'guardrail' | string
  id: string
  title?: string
}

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
  countable: boolean
}

export interface OperatorInboxGuardrail {
  state: 'never_checked' | 'available' | 'unavailable' | string
  reason?: string
  count: number
  checked_at?: string
  sessions?: Record<string, number>
}

export interface GuardrailPendingItem {
  operation_id: string
  call_id?: string
  tool?: string
  kind?: string
  arguments?: unknown
  arguments_text?: string
  session_id: string
  state?: string
  expires_at?: string
}

export interface GuardrailSessionState {
  session_id: string
  state: 'available' | 'unavailable' | string
  reason?: string
  count: number
}

export interface GuardrailPending {
  state: 'available' | 'unavailable' | string
  reason?: string
  checked_at: string
  attempts: number
  count: number
  pending: GuardrailPendingItem[]
  sessions?: GuardrailSessionState[]
}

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
  default?: boolean
  transport?: 'audit' | 'aop'
  endpoint?: string
  bin?: string
  terminal?: boolean
  host?: HostRuntimeStatus
  bound?: boolean
  project_default?: boolean
}

export interface NodesResponse {
  discovery_error?: string
  nodes: NodeInfo[]
  default: string
  project_default?: string
}

export interface HostDiagnosticProblem {
  code: string
  reason: string
  http_status?: number
  connect_code?: string
}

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
  saker: HostDiagnosticBuild
  hub: HostDiagnosticHub
  manifest: HostDiagnosticManifest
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
  scope: string
  product?: string
  version?: string
  capabilities?: HostDiagnosticCapability[]
  profiles?: HostDiagnosticProfile[]
  problem?: HostDiagnosticProblem
}

export interface HostDiagnosticScanScope {
  manifest_available: boolean
  version_known: boolean
  note: string
}


export interface ToolRank {
  local?: boolean
  completed?: number
  failures?: number
  duration_ms?: number
  error_kinds?: ToolErrorKind[]
  tool: string
  calls: number
  runs: number
  last_at?: string
}

export interface ToolErrorKind {
  label: string
  count: number
}

export interface ArsenalTool {
  name: string
  version?: string
  size?: number
  source?: string
  managed_by?: string
  installed_at?: string
  dirs?: string[]
}

export interface ToolsResponse {
  leaderboard: ToolRank[]
  runs_scanned: number
  arsenal: ArsenalTool[]
  arsenal_dirs?: string[]
  tool_roots?: ToolRoot[]
  tool_roots_note?: string
}

export interface ToolRoot {
  path: string
  bin: string
  source: string
  exists: boolean
  resolved?: boolean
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

export interface IntentNote {
  at: string
  kind: 'retry' | 'steer' | string
  text: string
  ref_fact?: string
}

export interface Intent {
  context_fact_ids?: string[]
  pinned_fact_ids?: string[]
  interest_entity_refs?: string[]
  context_version?: number
  edit_version?: number
  edited_by?: string
  id: string
  title: string
  description: string
  doc?: string
  parent_intent_id?: string
  from_fact_ids?: string[]
  skills?: string[]
  node?: string
  profile?: string
  created_by_participant_id?: string
  eval?: string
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
  parked_premise_fact_ids?: string[]
  parked_premise_claims?: Record<string, number>
  parked_at?: string
  run_id?: string
  stopped_by?: string
  stopped_reason?: string
  wait?: IntentWait
  done_declared_by?: string
  done_note?: string
  done_fact_ids?: string[]
  done_run_ids?: string[]
  done_at?: string
  done_fact_claims?: Record<string, number>
  done_receipt_stale?: boolean
  done_receipt_changed?: string[]
  created_at: string
  updated_at: string
}

export interface IntentWait {
  actions?: string[]
  operator?: OperatorRequest['request']
  mode?: string
  deadline?: string
  registered_at?: string
  registered_by_run?: string
  wake_pending?: boolean
  wake_reason?: string
}

export interface IntentContextRequest {
  version: number
  references: string[]
  pins: string[]
  entities: string[]
}

export type IntentContextResponse = Intent

export interface IntentPlanEdit {
  version: number
  title?: string
  description?: string
  eval?: string
}

export interface Ref {
  scheme: 'file' | 'url' | 'artifact' | string
  locator: string
}

export interface FactWithheld {
  reason: string
  note?: string
}

export interface FactPremise {
  fact_id: string
  claim_version: number
}

export interface Fact {
  declaration_id?: string
  claim_version?: number
  claim_hash?: string
  observed_at?: string
  effective_at?: string
  execution_context_ref?: string
  id: string
  intent_id: string
  kind: string
  title: string
  summary: string
  summary_truncated?: boolean
  withheld?: FactWithheld
  doc?: string
  declared_confidence?: string
  confidence_state?: 'declared' | 'legacy_unrecorded' | 'not_recorded'
  withdrawn?: boolean
  severity?: string
  severity_basis?: string
  origin?: string
  source_ref?: string
  entity_ref?: string
  tags?: string[]
  proof?: string
  proof_state?: 'declared' | 'legacy_unrecorded' | 'not_recorded'
  claim_form?: 'observation' | 'generalization' | 'hypothesis'
  evidence_ids?: string[]
  premises?: FactPremise[]
  premises_recorded?: boolean
  refs?: Ref[]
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
  fact_ids?: string[]
  created_at: string
}

export type PlaybookStatus = 'confirmed' | 'candidate' | 'retired' | string
export type PlaybookOutcome = 'success' | 'dead_end' | string
export type PlaybookOrigin = 'executor' | 'commander' | string

export interface PlaybookCuration {
  at: string
  by: string
  action: 'edit' | 'archive' | 'restore' | 'retire' | string
  reason?: string
}

export interface Playbook {
	archived?: boolean
	source_run_id?: string
	from_fact_versions?: Record<string,number>
	from_fact_claims?: Record<string,number>
	confirmations?: {
		at: string
		origin?: PlaybookOrigin
		source_run_id?: string
		from_fact_ids?: string[]
		from_fact_claims?: Record<string,number>
		content_version?: number
		content_hash?: string
	}[]
	curations?: PlaybookCuration[]
	source_changed?: boolean
	source_change?: string
	content_changed?: boolean
	content_change?: string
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
  key?: string
  status?: 'observed' | 'missing' | 'unattributed' | 'excluded'
  fact?: string
  title?: string
  reason?: string
  fact_claim_version?: number
  evidence_ids?: string[]
}

export interface ReceiptExclusion {
  id: string
  at: string
  entity_refs?: string[]
  summary?: string
}

export interface GoalCoverage {
  hosts?: string[]
  path_prefixes?: string[]
  conditions?: string[]
  waivers?: string[]
}

export interface CoverageMember {
  key: string
  label?: string
  condition?: string
}

export interface CoverageExclusion {
  key: string
  reason: string
}

export interface CoverageManifest {
  mode: 'any' | 'all'
  source: string
  revision?: number
  members?: CoverageMember[]
  excluded?: CoverageExclusion[]
}

export interface ManifestReceipt {
  mode: 'any' | 'all'
  source?: string
  revision?: number
  total: number
  observed: number
  missing: number
  unattributed?: number
  excluded?: number
  satisfied?: boolean
  items?: ReceiptItem[]
  exclusions?: ReceiptItem[]
}

export interface CoverageReceipt {
  at: string
  goal_revision?: number
  scope_revision?: number
  total_known: boolean
  total?: number
  covered?: number
  untested?: number
  observed_cells?: number
  blind_spots?: ReceiptItem[]
  full_evidence?: ReceiptItem[]
  partial_material?: ReceiptItem[]
  excluded?: ReceiptExclusion[]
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
  start?: string
  met: boolean
  evidence_id?: string
  note?: string
  from?: string[]
  completed_at?: string
  receipt_stale?: boolean
  receipt_changed?: string[]
  quantified_target?: string
  coverage_receipt?: CoverageReceipt
  coverage_scope?: GoalCoverage
  coverage_manifest?: CoverageManifest
  created_at: string
  revision?: number
}

export type PauseKind =
  | 'running'
  | 'waiting_human'
  | 'waiting_other'
  | 'waiting_action'
  | 'waiting_resume'
  | 'manual_pause'
  | 'commander_standby'
  | 'restart_pause'
  | 'not_started'
  | 'unrecorded'
  | 'provider_fault'

export interface FactReview {
  claim_version?: number
  claim_hash?: string
  id: string
  fact_id: string
  verdict: 'pass' | 'needs_evidence' | 'reject'
  notes?: string
  verifier_run?: string
  created_at: string
  kind?: 'attempt'
  diagnostic?: string
}

export interface FactCompareTimes {
  observed_at?: string
  first_created_at?: string
  entered_at?: string
  declared_at?: string
  effective_at?: string
  unknown?: string[]
}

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

export interface FactComparePremise {
  fact_id: string
  claim_version: number
  current_claim_version?: number
  state: 'current' | 'changed' | 'withdrawn' | 'missing_fact' | 'missing_version' | string
  note?: string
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
  assertion?: Fact
  assertion_source?: 'current_row' | 'history_row'
  withdrawn: boolean
  retraction?: FactCompareRetraction
  times: FactCompareTimes
  evidence: FactCompareEvidence[]
  missing_evidence_ids?: string[]
  refs?: Ref[]
  reviews: FactReview[]
  review_attempts: FactReview[]
  reviews_other_versions?: number
  reviews_unknown_version?: number
  premises?: FactComparePremise[]
  premises_recorded?: boolean
  premises_note?: string
  history: {
    query: string
    versions: number[]
    entries: number
    note?: string
  }
  links: FactCompareLink[]
  unknown?: string[]
}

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
    | 'fact_premise'
  record_id: string
  label?: string
  by?: string
  text?: string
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
  node_claim_versions?: number[]
  node_states?: string[]
  gaps?: string[]
}

export interface FactCompareIndirect {
  paths: FactComparePath[]
  premise_paths?: FactComparePath[]
  left_impact?: { fact: string; intents: string[]; goals: string[]; intents_total: number; goals_total: number }
  right_impact?: { fact: string; intents: string[]; goals: string[]; intents_total: number; goals_total: number }
  note: string
}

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

export interface FactRevisionsResult {
  fact_id: string
  current_claim_version: number
  versions: FactCompareSide[]
  direct_references: FactCompareDirect
  read_at: string
  snapshot_version: { epoch: string; seq: number }
}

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

export interface UsageBucket {
  runs?: number
  calls?: number
  input?: number
  output?: number
  total?: number
  unknown_usage_runs?: number
  missing_usage?: number
  missing_totals?: number
}

export interface JudgeUsageBreakdown {
  jev?: UsageBucket
  llm?: UsageBucket
  total?: UsageBucket
}

export interface UsageBreakdown {
  commander?: UsageBucket
  executor?: UsageBucket
  support?: UsageBucket
  executor_total?: UsageBucket
  judge?: JudgeUsageBreakdown
  combined?: UsageBucket
  all?: UsageBucket
  sources?: Record<string, unknown>
  unavailable?: string[]
}

export interface LedgerHealth {
  records: number
  evidence: number
  unreferenced_evidence: number
  duplicate_evidence: number
}

export interface DelaySummary {
  samples: number
  p50_ms: number
  p90_ms: number
  p99_ms: number
  max_ms: number
}

export interface MetricsSummary {
  messages_sent: number
  send_to_prompt_built: DelaySummary
  send_to_session_message_observed: DelaySummary
  file: string
  requests: number
  by_class: Record<string, number>
  by_purpose: Record<string, number>
  cache_read_sum: number
  window_samples: number
  context_percent_p50: number
  context_percent_p90: number
  context_p50: number
  context_p90: number
  first_cache_p50: number
  first_cache_p90: number
  wakes: number
  wake_reasons: Record<string, number>
  heartbeats: number
  cancels: Record<string, number>
}

export interface Phase1Summary {
  enabled: boolean
  ledger: LedgerHealth
  reason?: string
  summary?: MetricsSummary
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

export interface PendingDeclaration {
  declaration_id?: string
  source_ref?: string
  kind?: string
  title?: string
  location?: string
  reasons?: string[]
}

export interface AutoEvidenceCounts {
  total: number
  declared?: number
  auto_registered?: number
  duplicate_digest?: number
  omitted_limit?: number
  not_new?: number
  empty?: number
  non_regular?: number
  excluded_dir?: number
  excluded_file?: number
  error?: number
}

export interface AutoEvidenceOutcome {
  effective_limit: number
  limit_source: string
  manifest?: string
  manifest_error?: string
  manifest_at?: string
  counts?: AutoEvidenceCounts
}

export interface AutoEvidenceHeader {
  kind: string
  run: string
  intent?: string
  effective_limit: number
  limit_source: string
  since?: string
  at: string
  total: number
  counts: AutoEvidenceCounts
}

export interface AutoEvidenceEntry {
  kind?: string
  path: string
  disposition: string
  evidence_id?: string
  digest?: string
  size?: number
  mod_time?: string
  error?: string
}

export interface AutoEvidenceDetail {
  run_id: string
  intent_id?: string
  manifest?: string
  header: AutoEvidenceHeader
  summary?: AutoEvidenceOutcome
  counts: AutoEvidenceCounts
  total: number
  entries: AutoEvidenceEntry[]
}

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
  committed: boolean
  truncated?: boolean
  bad?: number
  pending?: PendingDeclaration[]
  reasons?: string[]
  auto_evidence?: AutoEvidenceOutcome
  recorded_at?: string
}

export interface WaitDelivery {
  status: 'ready' | 'archived' | 'received' | string
  wait?: IntentWait
  brief_path?: string
  ready_at?: string
  archived_at?: string
  received_at?: string
}

export interface BriefArchive {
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
  native_subagent_active?: number
  native_subagent_duration_ms?: number
  session_activity?: 'active' | 'ended' | 'unknown' | string
  commander_round?: number
  note_read?: NoteRef
  note_writes?: NoteRef[]
  queued_at?: string
  execution_started_at?: string
  queue_ms?: number
  execution_ms?: number
  premise_claim_versions?: Record<string, number>
  context_fact_versions?: Record<string, number>
  resource_refs?: string[]
  session_id?: string
  tool_failures?: number
  id: string
  intent_id: string
  node: string
  purpose?: string
  profile?: string
  resolved_profile?: string
  profile_source?: 'explicit' | 'default' | 'project_worker' | 'project_strong' | string
  provider?: string
  model?: string
  usage?: TokenUsage
  warnings?: string[]
  infos?: string[]
  warnings_dismissed?: boolean
  brief_path?: string
  brief_archive?: BriefArchive
  continued_from?: string
  handoff_from?: string
  handoff_version?: number
  generation?: number
  intent_version?: number
  status: RunStatus
  started_at: string
  last_turn_started_at?: string
  ended_at?: string
  exit_reason?: string
  cancel_cause?: string
  failure_class?: string
  auto_resume_attempt?: number
  events: number
  declared_facts: number
  eval_pass?: boolean
  eval_reason?: string
  ingest?: RunIngest
  wait_delivery?: WaitDelivery
  stop_reason?: string
  tokens?: number
  log_path?: string
  context_tokens?: number
  context_window?: number
  last_state?: string
}

export interface RunCommand {
  name: string
  aliases?: string[]
  usage?: string
  description?: string
}

export interface RunCommandsResponse {
  run_id: string
  session_id: string
  commands: RunCommand[]
  source: string
}

export interface NativeSessionEvent {
  cursor: string
  event: unknown
}

export interface RunHistoryPage {
  run_id: string
  session_id: string
  events: NativeSessionEvent[]
  next_cursor?: string
  has_more: boolean
  source: string
}

export interface RetryPreview {
  intent_id: string
  status: string
  can_resume: boolean
  resume_error?: string
  resume_session?: string
  resume_redeliver: number
  new_session_redeliver: number
}

export interface RetryResult {
  intent_id: string
  run_id: string
  resume: boolean
  redelivered: number
}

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

export interface InstructionPage {
  instructions: Instruction[]
  total?: number
  has_more?: boolean
  next_cursor?: string
}

export interface InstructionHistoryChange {
  seq: number
  operation?: string
  version: number
  at?: string
  fields?: string[]
  value?: Instruction
}

export interface InstructionHistoryResponse {
  history: InstructionHistoryChange[]
  total?: number
  has_more?: boolean
  next_cursor?: string
}

export interface ChatResult {
  to: ChatTarget
  commander: { message_id: string; status: string }
  delivered: ChatItem[]
  skipped: ChatItem[]
}

export type DirectiveTarget = 'commander' | 'project' | 'intent' | 'executors'
export type DirectiveKind = 'message' | 'instruction' | 'steer' | 'broadcast'

export interface DirectiveRequest {
  text: string
  target: DirectiveTarget
  intent_id?: string
  persistent: boolean
  steer: boolean

  idempotency_key: string
}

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
  created: boolean
  intent_id?: string
  delivery?: string
  message?: SentMessage
  instruction?: Instruction
  run_id?: string
  escalation?: { id: string; intent_id?: string }
}

export interface ContinueIntentResult {
  intent_id: string
  run_id: string
  resumed: boolean
  continued_from: string
}

export interface Participant {
  id: string
  address: string
  kind: 'intent' | 'commander' | string
  intent_id?: string
  title: string
  status?: string
  generation?: number
  run_id?: string
  profile?: string
  model?: string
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
  call_id?: string
  duration_ms?: number
  state?: string
  input_tokens?: number
  output_tokens?: number
  cached_input_tokens?: number
  cache_write_tokens?: number
  usage_requests?: number
  usage_missing?: number
  context_tokens?: number
  context_window?: number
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

export interface IOAProjectedParticipant {
  id: string
  kind: 'commander' | 'intent'
  intent_id?: string
  title: string
  session?: string
  run_id?: string
  generation?: number
}

export interface MessageInputCheck {
  status: string
  detail?: string
  run_id?: string
  recorded_at?: string
  checked_runs?: string[]
  scanned?: number
  carried?: number
}

export interface ProjectedHostReceipt {
  status: string
  run_id?: string
  at?: string
  detail?: string
}

export interface IOAProjectedMessage {
  sender_node?: string
  ioa_message_id: string
  event_id?: string
  from?: string
  from_title?: string
  to?: string
  to_title?: string
  to_address?: string
  text?: string
  content_type?: string
  kind?: string
  fact_refs?: string[]
  created_at?: string
  refs_messages?: string[]
  in_reply_to?: string
  status: 'saved' | 'delivered' | 'undelivered'
  replied?: boolean
  observed_at?: string
  target_address?: string
  target_task_id?: string
  send_run_id?: string
  recipient_run_ids?: string[]
  recipient_status?: string
  next_run_id?: string
  input_check?: MessageInputCheck
  host_receipt?: ProjectedHostReceipt
}

export interface IOAObservations {
  records: IOARecord[]
  sessions?: Record<string, string>
  participants?: Record<string, IOAProjectedParticipant>
  messages?: IOAProjectedMessage[]
  cursor?: string
}

export interface BoardItem {
  id: string
  title: string
  parent_intent_id?: string
  created_by_participant_id?: string
  summary?: string
  withdrawn?: boolean
  kind?: string
  origin?: string
  source_ref?: string
  evidence?: number
  attempts?: number
  intent_id?: string
  created_at: string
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
  context_tokens?: number
  context_window?: number
  state?: string
  last_kind?: string
  last_tool?: string
  last_text?: string
  session_activity?: string
}

export interface BoardView {
  capacity?: {
    running: number
    limit: number
    free?: number
    instance_limit?: number
    instance_running?: number
    instance_free?: number
  }
  generated_at: string
  case?: string
  intents: {
    total: number
    pending: number
    stopped?: number
    running: number
    waiting?: number
    done: number
    parked: number
  }
  facts: {
    notes?: number
    total: number
    with_evidence: number
    with_refs?: number
    with_refs_only?: number
    withdrawn?: number
    by_kind: Record<string, number>
    by_origin: Record<string, number>
  }
  evidence: number
  runs: { total: number; running: number; done: number; failed: number; canceled: number }
  goals: {
    total: number
    met: number
    closed?: number
    current_goal_id?: string
    needs_review_total?: number
    needs_review?: GoalItem[]
    open: GoalItem[]
  }
  playbooks?: { total: number; confirmed: number; candidates: number; needs_reconfirmation?: number; retired?: number; archived?: number }
  open_intents: BoardItem[]
  waiting_intents?: BoardItem[]
  running_intents: BoardItem[]
  recent_findings: BoardItem[]
  recent_notes?: BoardItem[]
  done_intents: string[]
  frontier?: FrontierItem[]
  ports?: PortGroup[]
  coverage?: CoverageItem[]
  coverage_summary?: CoverageSummary
  coverage_blind_spots?: CoverageBlindSpot[]
  stopped_intents?: BoardItem[]
  ingest_pending?: IngestPendingItem[]
}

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
  last_observed_at?: string
  last_entered_at?: string
  observation_unknown?: number
  last_intent?: string
  open?: boolean
  running?: boolean
}

export interface CoverageSummary {
  tested: number
  untested: number
  hosts: number
}

export interface CoverageBlindSpot {
  host: string
  selector_kind: string
  selector: string
  condition?: string
  fact?: string
}

export interface CoverageCell {
  key: string
  host: string
  selector_kind: string
  selector: string
  condition?: string
  condition_known: boolean
  result?: string
  tested: boolean
  fact?: string
  evidence_ids?: string[]
  last_seen: string
}

export interface CoverageHostSummary {
  host: string
  tested: number
  untested: number
  selectors: number
}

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
  parent_intent_id?: string
  created_by_participant_id?: string
  status?: string
  ready: boolean
  blocked_on?: string[]
  last_stop?: string
  last_declared?: number
  prerequisites?: number
  no_premise?: boolean
  premise_changed?: string[]
}

export interface OperatorFrontierItem extends FrontierItem {
  stopped_by?: string
  premise_issues?: { fact_id: string; reason: string }[]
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
  activity?: DeciderActivity
  heartbeat_seconds?: number
  paused?: boolean
  paused_reason?: string
  uptime_seconds?: number
  run_tokens_last_hour?: number
  session_rounds?: number
  session_dropped?: number
  deadline?: CommanderDeadline
  waiting_operator?: { requests: string[]; since: string }
}

export interface CommanderDeadline {
  due_at: string
  note?: string
  set_at: string
  set_by_run?: string
}

export interface DeciderActivity {
  phase: string
  round?: number
  wake?: string
  detail?: string
  tool?: string
  since?: string
}

export interface BoardResponse extends BoardView {
  operator_frontier?: OperatorFrontierItem[]
  usage?: TokenTotals
  decider: DeciderStatus
  digest?: string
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

  redispatch?: RedispatchStats
  handoff_warnings?: HandoffWarning[]
  project_actions?: ProjectActions
}

export interface ProjectAction {
  id: 'pause' | 'resume' | string
  enabled: boolean
  reason_code: string
  reason: string
}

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
  unread_messages_unknown?: boolean
  completion_ready?: boolean
  completion_idle?: boolean
  closeout?: boolean
  deleting?: boolean
}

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
  directions: number
}

export interface HandoffWarning {
  run: string
  intent_id?: string
  warnings: string[]
}

export interface DecisionAction {
  kind: string
  id?: string
  text?: string
}

export interface DecisionTool {
  tool: string
  args?: string
  ms?: number
  error?: string
}

export interface Decision {
  board_bytes?: number
  prompt_bytes?: number
  note_bytes?: number
  recent_rows?: number
  recent_repeated?: number
  recent_truncated?: number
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
  metadata_only?: boolean
  metadata_error?: string
}

export interface VulnReview {
  verdict: 'pass' | 'needs_evidence' | 'reject'
  notes?: string
  verifier_run?: string
  created_at: string
  claim_version?: number
  claim_hash?: string
}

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
  claim_version?: number
  claim_hash?: string
  declared_confidence?: string
  confidence_state?: 'declared' | 'legacy_unrecorded' | 'not_recorded'
  severity?: string
  severity_basis?: string
  proof?: 'dynamic' | 'static'
  proof_state?: 'declared' | 'legacy_unrecorded' | 'not_recorded'
  review?: VulnReview
  withdrawn?: boolean
  label: VulnLabel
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
  label?: string
  severity?: string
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
  status: 'draft' | 'incomplete' | 'ready' | 'stale'
  created_at: string
  finished_at?: string
  source_digest: string
  findings: number
  run_id?: string
  checks?: ReportCheck[]
  history_available?: boolean
  delivery_available?: boolean
  latest?: boolean
  consistent?: boolean
  integrity?: string
  reason?: string
  detail?: string
  counts?: ReportPrecheckMaterial
}

export type ReportIntegrityStatus = 'ok' | 'modified' | 'missing' | 'unverifiable' | 'failed_checks' | 'draft'

export interface ReportIntegrityIssue {
  code?: string
  rule?: string
  detail?: string
  path?: string
  fact?: string
  title?: string
}

export interface ReportDeliveryDigest {
  ok?: boolean
  expected?: string
  actual?: string
  detail?: string
}

export interface ReportSnapshotIntegrity {
  present?: boolean
  readable?: boolean
  error?: string
  facts?: number
  basis_facts?: number
}

export interface ReportChecksIntegrity {
  present?: boolean
  ok?: boolean
  total?: number
  failed_rules?: string[]
  error?: string
}

export interface ReportEvidenceIntegrity {
  path: string
  expected_digest?: string
  actual_digest?: string
  state: 'ok' | 'modified' | 'missing' | 'unverified' | string
  fact_ids?: string[]
  detail?: string
}

export interface ReportHistoryIntegrity {
  ok: boolean
  status: ReportIntegrityStatus | string
  detail?: string
  issues?: (string | ReportIntegrityIssue)[]
  delivery?: ReportDeliveryDigest
  snapshot?: ReportSnapshotIntegrity
  checks?: ReportChecksIntegrity
  evidence?: ReportEvidenceIntegrity[]
  missing?: string[]
}

export interface ReportHistoryAvailability {
  available?: boolean
  readable?: boolean
  reason?: string
  detail?: string
  files?: string[]
}

export interface ReportHistoryCurrent {
  available: boolean
  deliverable: boolean
  latest: boolean
  consistent: boolean
  state: 'ready' | 'stale' | 'incomplete' | 'draft' | string
  status: string
  reasons: string[]
  reason?: string
  detail?: string
  affected?: string[]
}

export type ReportChangeKind =
  | 'corrected'
  | 'withdrawn'
  | 'missing'
  | 'evidence_changed'
  | 'original_changed'
  | 'original_missing'
  | 'original_unverifiable'

export interface ReportChangeSide {
  claim_version?: number
  title?: string
  summary?: string
  state?: string
  evidence_digests?: Record<string, string>
  reason?: string
}

export interface ReportCitedFactChange {
  fact: string
  title: string
  kind: string
  change: ReportChangeKind | string
  old?: ReportChangeSide
  new?: ReportChangeSide
  affects_current: boolean
  detail: string
}

export interface ReportReviewUpdate {
  fact: string
  title: string
  claim_version: number
  change: 'added' | 'updated' | 'cleared' | string
  old: ReviewRecord | null
  new: ReviewRecord | null
  affects_current: boolean
  detail: string
}

export interface ReportPremiseChange {
  fact: string
  title: string
  relation: 'direct' | 'indirect' | string
  premise_fact: string
  premise_title: string
  premise_claim_version: number
  change: ReportChangeKind | string
  old?: ReportChangeSide
  new?: ReportChangeSide
  path: string[]
  via: string[]
  affects_current: boolean
  detail: string
}

export interface ReportNewFinding {
  fact: string
  title: string
  kind: string
  claim_version: number
  status: 'not_included' | string
  affects_current: boolean
  detail: string
}

export interface ReportNewMaterial {
  fact: string
  title: string
  kind: string
  claim_version: number
  role: 'basis' | 'clue' | string
  status: 'not_included' | string
  affects_current: boolean
  detail: string
}

export interface ReportNewIntent {
  intent: string
  title: string
  status?: string
  created_at?: string
  affects_current: boolean
  detail: string
}

export interface ReportUnknownChange {
  code: string
  detail: string
  fact?: string
  title?: string
}

export interface ReportScopeChange {
  changed: boolean
  affects_current: boolean
  old_digest?: string
  new_digest?: string
  old_text?: string
  new_text?: string
  old_task_revision?: number
  new_task_revision?: number
  old_constraints_revision?: number
  new_constraints_revision?: number
  detail?: string
}

export interface ReportGoalChange {
  goal: string
  change: 'added' | 'updated' | 'removed' | string
  old?: unknown
  new?: unknown
  affects_current: boolean
  detail?: string
}

export interface ReportHistoryChanges {
  scope: ReportScopeChange
  goals: ReportGoalChange[]
  cited_facts: ReportCitedFactChange[]
  review_updates: ReportReviewUpdate[]
  premises: ReportPremiseChange[]
  new_findings: ReportNewFinding[]
  new_materials: ReportNewMaterial[]
  new_intents?: ReportNewIntent[]
  unknown: ReportUnknownChange[]
}

export interface ReportHistorySummary {
  integrity_ok: boolean
  current_deliverable: boolean
  current_latest: boolean
  basis_changed: boolean
  new_findings: number
  new_materials: number
  unknown: number
  history_readable: boolean
}

export interface ReportHistory {
  report_id: string
  status: string
  generated_at: string
  meta: ReportMeta
  integrity: ReportHistoryIntegrity
  history: ReportHistoryAvailability
  current: ReportHistoryCurrent
  changes: ReportHistoryChanges
  summary: ReportHistorySummary
}

export interface ReviewRecord {
  verdict: 'pass' | 'reject' | 'needs_evidence'
  notes?: string
  diagnostic?: string
  claim_version: number
  at: string
  by?: string
  verifier_run?: string
}

export interface ReportFindingCitation {
  fact: string
  fact_claim_version?: number
  evidence: string[]
  review?: ReviewRecord
}

export interface ReportFinding extends ReportFindingCitation {
  title: string
  description: string
  reproduction: string
  merged?: ReportFindingCitation[]
}

export interface VerifyPendingResult {
  queued: number
  skipped: number
}

export interface ReportCitationRef {
  report: string
  claim_version?: number
}

export interface ReportUnreportedFact {
  fact: string
  title: string
  previous?: ReportCitationRef[]
}

export interface ReportUnreported {
  total: number
  limit: number
  items: ReportUnreportedFact[]
  note?: string
  unreadable?: string[]
  uncounted?: string[]
  unknown_version_reports?: string[]
}

export interface ReportEvidenceIssue {
  evidence?: string
  uri?: string
  fact_ids?: string[]
  kind: string
  detail?: string
}

export interface ReportEvidencePrecheck {
  checked: boolean
  missing?: ReportEvidenceIssue[]
  conflicts?: ReportEvidenceIssue[]
}

export interface ReportPrecheckMaterial {
  findings: number
  basis: number
  clues: number
  withdrawn: number
  finding_candidates: number
  basis_eligible: number
  total: number
}

export interface ReportPrecheckGap {
  fact: string
  title: string
  kind: string
  state: string
  code: string
  reason: string
}

export interface ReportPrecheck {
  reportable: number
  withdrawn?: number
  cited?: number
  running: boolean
  unreported?: ReportUnreported
  evidence?: ReportEvidencePrecheck
  can_generate?: boolean
  blocked_reason?: string
  block_code?: string
  material?: ReportPrecheckMaterial
  gaps?: ReportPrecheckGap[]
}

export interface ProjectInfo {
  id: string
  name: string
  kind?: string
  task?: string
  scope?: string
  description?: string
  created: string
  intents: number
  facts: number
  evidence: number
  running: number
  max_runs?: number | null
  max_runs_effective: number
  round_timeout?: string
  auto_evidence_limit?: number | null
  auto_evidence_limit_effective?: number
  auto_evidence_limit_source?: string
}

export interface CreateProjectOptions {
  start?: boolean
  kind?: 'pentest'
  max_runs?: number
  round_timeout?: string
}

export interface SkippedProject {
  id: string
  dir: string
  error: string
}

export interface VulnLibraryQuarantine {
  path: string
  reason: string
  quarantined_at: string
}

export interface ProjectExportManifest {
  format: string
  version: number
  exported_at: string
  source_version?: string
  project: { id: string; name: string; created: string; schema_version: number }
  counts: { intents: number; facts: number; evidence: number; runs: number; files: number; bytes: number }
  files: { path: string; size: number; sha256: string }[]
  missing?: string[]
}

export interface ProjectExportResult {
  name: string
  url: string
  size: number
  manifest: ProjectExportManifest
}

export interface ProjectImportResult {
  project: ProjectInfo
  manifest: ProjectExportManifest
}

export interface MCPServerConfig {
  command?: string
  args?: string[]
  env?: Record<string, string>
  cwd?: string
  url?: string
  headers?: Record<string, string>
  tools?: string[] | null
  startupTimeoutSeconds?: number
  timeoutSeconds?: number
}

export interface SettingsCheck {
  probed?: boolean
  available: boolean
  error?: string
  returned_model?: string
  ms?: number
  models?: string[]
  source?: 'host' | 'self' | string
}

export interface ModelsCatalog {
  models: string[]
  limits: Record<string, number>
  base_url: string
  provider?: string
  source?: string
}

export interface SettingsGuardrailSummary {
  configured: boolean
  provider: string
  mode?: string
  on_error?: string
  shadow?: boolean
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

export interface SettingsView {
  base_url: string
  api_key?: string
  api_key_set: boolean
  model: string
  provider?: string
  context_window?: number
  max_tokens?: number
  configured: boolean
  path: string
  harness_error?: string
  mcp_servers?: Record<string, MCPServerConfig>
  search_has_key?: boolean
  search_key_count?: number
  product_error?: string
  search_tavily_key?: string
  clear_search_key?: boolean
  applied?: string
  requires_restart?: boolean
  restart_reason?: string
  traffic_body_retention_bytes?: number
  guardrail?: SettingsGuardrailSummary
  guardrail_editable?: boolean
  gateway?: SettingsGatewayView
}

export interface SettingsGatewayView {
  instances: number
  enabled: number
  proxy_configured: boolean
  reason?: string
  editable?: boolean
  document?: string
}

export interface SettingsGatewayInput {
  document: string
}

export interface EgressStatus {
  mode: 'direct' | 'single' | 'subscription' | 'unknown'
  configured: boolean
  egress?: string
  capture: boolean
  invalid?: string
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
    stopped?: number
    running: number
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
  token_series?: TokenPoint[]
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
  aliases?: string[]
  source?: string
  created_at?: string
  applicability?: string
  source_refs?: string[]
  license?: string
  updated_at?: string
  origin?: 'builtin' | 'instance'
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
  preview_only?: boolean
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

export interface RunCaseFile {
  name: string
  size: number
}

export interface WorkerView {
  intent_id: string
  participant_id: string
  title: string
  status: string
  created_by_participant_id?: string
  node?: string
  profile?: string
  resolved_profile?: string
  run_id?: string
  run_status?: string
  model?: string
  running: boolean
  stopped_by?: string
  stopped_reason?: string
  park_reason?: string
  parked_at?: string
  last_event_kind?: string
  last_event_text?: string
  last_event_at?: string
  created_at: string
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

export interface PeerRule {
  from: string
  to: string
}

export interface PeerPolicy {
  mode: 'open' | 'allowlist' | string
  allow?: PeerRule[]
}

export interface PeerPolicyResponse {
  peer_policy: PeerPolicy
  mode: string
}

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

export type DocumentKind = 'task' | 'constraints'

export interface ProjectDocument {
  text: string
  revision: number
  updated_at?: string
  updated_by?: string
}

export interface DocumentsResponse {
  documents: Record<DocumentKind, ProjectDocument>
}

export interface DocumentRevision {
  revision: number
  text: string
  updated_at?: string
  updated_by?: string
  diff?: string
}

export interface DocumentHistoryResponse {
  revisions: DocumentRevision[]
}

export interface DocumentSaveResponse {
  revision: number
  updated_at: string
}
