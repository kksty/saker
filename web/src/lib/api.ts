// One thin client over the HTTP API. Two namespaces, exactly as the server
// mounts them: instance-level endpoints (/api/projects, /api/vulns, …) and the
// project namespace (/p/<id>/api/…). See cmd/saker/hub.go and internal/api/api.go.

import { decodeLocationPart, locationPath } from './navigation.ts'
import { focusSearchParams } from './focus.ts'
import type { FocusPage, FocusRequest } from './focus.ts'

import type {
  ExternalAction,
  AccessEntry, BrowserLease, OperatorRequest, AuthorizationRequest, OperatorInbox, NativeArtifact,
  AppendGoalRequest, AppendGoalResult,
  AssetHost,
  BoardResponse,
  ChatResult,
  ChatTarget,
  ContinueIntentResult,
  Decision,
  DeciderStatus,
  DocumentHistoryResponse,
  DocumentKind,
  DocumentSaveResponse,
  DocumentsResponse,
  DirectiveRequest,
  DirectiveResponse,
  Evidence,
  Event,
  Fact,
  FactCompareResult,
  FactRevisionsResult,
  FleetResponse,
  Goal,
  GoalCoverage,
  CoverageManifest,
  GuardrailPending,
  GuardrailResolveResult,
  HostDiagnostics,
  ImportResult,
  IOAObservations,
  Intent,
  IntentPlanEdit,
  Instruction,
  InstructionHistoryResponse,
  InstructionPage,
  KBResponse,
  HTTPFlow,
  HTTPFlowRecord,
  KBEntry,
  KBCandidate,
  KBCandidateInput,
  KillWorkerResponse,
  ModelsCatalog,
  NodesResponse,
  Participant,
  PeerPolicy,
  PeerPolicyResponse,
  Playbook,
  PlaybooksResponse,
  Poc,
  ProjectExportResult,
  ProjectImportResult,
  ProjectInfo,
  SkippedProject,
  VulnLibraryQuarantine,
  CreateProjectOptions,
  ReportMeta,
  ReportFinding,
  ReportPrecheck,
  FactReview,
  RetryPreview,
  RetryResult,
  Run,
  RunCommandsResponse,
  RunHistoryPage,
  Notebook,
  NoteRef,
  RunContext,
  RuntimeSettings,
  EgressStatus,
  SettingsCheck,
  SettingsView,
  SettingsGuardrailInput,
  SettingsGatewayInput,
  ToolsResponse,
  RuntimeToolsResponse,
  UsageSummary,
  UsageBreakdown,
  VerifyPendingResult,
  VulnEntry,
  VulnExportFormat,
  VulnLabel,
  VulnLabelResult,
  VulnListPage,
  VulnListParams,
  WorkersResponse,
} from './types'

export interface ReadPage { next_cursor?: string; has_more: boolean; total: number; snapshot_version: {epoch: string; seq: number} }

/** Per-fact counters carried with a projected page (the fact body omits
 *  evidence_ids/refs there, so the counts are the only honest source). */
export interface GraphFactMeta {
  id: string
  needs_review: boolean
  reviewed_claim_version: number
  evidence_count: number
  ref_count: number
}

export interface GraphRead extends ReadPage {
  facts: Fact[]
  intents: Intent[]
  goals: Goal[]
  edges: { source: string; target: string; kind: string }[]
  boundary: { id: string; state: string }[]
  details?: { id: string; query: string; omitted: string[] }[]
  /** Only covers the facts returned on this page. */
  fact_meta?: GraphFactMeta[]
  intents_total?: number
  facts_total?: number
  goals_total?: number
  edges_total?: number
  boundary_total?: number
}

/** GET /api/changes: the journal window after a snapshot watermark, used to
 *  tell the operator "there are new changes, refresh" without polling the graph. */
export interface ChangePage {
  changes: { seq: number; kind: string; id: string; at: string }[]
  next_cursor?: string
  has_more: boolean
  high_watermark: { epoch: string; seq: number }
  pending: number
}

export interface FactRead extends ReadPage { facts: Fact[] }

export class ApiError extends Error {
  status: number
  /** Structured error code from the server (`{"error": "...", "code": "peer_denied"}`). */
  code?: string
  /** Parsed JSON body, for endpoints whose errors carry more than a message/code
   *  (append-goal: needs_human / retryable / pause_reason). */
  body?: unknown
  constructor(status: number, message: string, code?: string, body?: unknown) {
    super(message)
    this.status = status
    this.code = code
    this.body = body
  }
}

/**
 * Operator-facing message for an intent action refusal. `stopped_by_operator`
 * is the server's 409 fence for an operator-stopped direction: surface its
 * code and text so the caller knows why the entry was refused.
 */
export function formatIntentActionError(error: unknown): string {
  if (error instanceof ApiError) {
    if (error.code === 'stopped_by_operator') {
      return `操作员停止拦截（stopped_by_operator）：${error.message || '该意图已由操作员停止，需由操作员决定是否继续或重试。'}`
    }
    return error.message
  }
  return error instanceof Error ? error.message : String(error)
}

type ModelConnectionInput = Pick<SettingsView, 'base_url' | 'api_key' | 'model' | 'provider'>

/**
 * Optional transport controls for one API read or write.
 *
 * `signal` cancels the request (fetch rejects with the signal's reason, an
 * `AbortError`); `timeoutMs` adds a deadline for that one request. Existing
 * callers pass neither and keep the current behavior exactly.
 */
export interface RequestOptions {
  signal?: AbortSignal
  timeoutMs?: number
}

/**
 * One AbortSignal from the caller's options.
 *
 * `AbortSignal.timeout()` aborts with a `TimeoutError`, not an `AbortError`, and
 * `AbortSignal.any()` is only Newly Available (Chrome 116+): when it is missing
 * the caller's signal wins and the deadline degrades to "no deadline" instead of
 * losing cancellation. No timer is created unless `timeoutMs` is requested, so
 * debounced/streamed reads keep their existing lifetime.
 */
export function abortSignalFor(options?: RequestOptions): AbortSignal | undefined {
  const timeout =
    options?.timeoutMs && options.timeoutMs > 0 ? AbortSignal.timeout(options.timeoutMs) : undefined
  if (!options?.signal) return timeout
  return timeout && typeof AbortSignal.any === 'function'
    ? AbortSignal.any([options.signal, timeout])
    : options.signal
}

/** `?a=1&b=2` suffix for one request; absent/empty values are omitted and values
 *  are form-encoded by URLSearchParams instead of being concatenated by hand. */
function queryString(params: Record<string, string | number | boolean | undefined>): string {
  const search = new URLSearchParams()
  for (const [key, value] of Object.entries(params)) {
    if (value === undefined || value === '') continue
    search.set(key, String(value))
  }
  const text = search.toString()
  return text ? `?${text}` : ''
}

/** The project this page is looking at: /p/<id>/…, or "" before one is chosen. */
export function projectID(): string {
  const m = /^\/p\/([^/]+)/.exec(window.location.pathname)
  return m ? decodeLocationPart(m[1]) : ''
}

/** Base of the project namespace, "" when the URL carries no project. */
function pbase(): string {
  const id = projectID()
  return id ? `/p/${encodeURIComponent(id)}` : ''
}

export function redirectToLogin(): void {
  const params = new URLSearchParams({ next: locationPath() })
  window.location.assign(`/login?${params}`)
}

async function request<T>(
  url: string,
  init?: RequestInit,
  json = true,
  options?: RequestOptions,
): Promise<T> {
  const res = await fetch(url, {
    ...init,
    signal: abortSignalFor(options) ?? init?.signal,
    headers: json ? { 'Content-Type': 'application/json', ...(init?.headers ?? {}) } : init?.headers,
  })
  const text = await res.text()
  let body: unknown = null
  if (text) {
    try {
      body = JSON.parse(text)
    } catch {
      body = text
    }
  }
  if (!res.ok) {
    if (res.status === 401) {
      redirectToLogin()
      throw new ApiError(401, '需要登录')
    }
    const msg =
      body && typeof body === 'object' && 'error' in body
        ? String((body as { error: unknown }).error)
        : `HTTP ${res.status}`
    // The collaboration endpoints attach a machine-readable code (peer_denied,
    // worker_forbidden, ...) so the console can show the reason instead of
    // guessing from the prose.
    const code =
      body && typeof body === 'object' && typeof (body as { code?: unknown }).code === 'string'
        ? (body as { code: string }).code
        : undefined
    throw new ApiError(res.status, msg, code, body)
  }
  return body as T
}

/**
 * Why a body read was refused. The server explains itself in `{"error": "..."}`
 * — a report body is withheld while its checks fail or the ledger moved, and
 * that reason is what the operator has to see. Falling back to "could not read"
 * would hide the gate behind a transport-looking failure.
 */
async function refusal(res: Response, fallback: string): Promise<ApiError> {
  const body: unknown = await res.json().catch(() => null)
  const reason =
    body && typeof body === 'object' && 'error' in body ? String((body as { error: unknown }).error) : ''
  return new ApiError(res.status, reason || fallback, undefined, body)
}

const get = <T>(url: string, options?: RequestOptions) => request<T>(url, undefined, true, options)

interface EvidencePage {
  evidence: Evidence[]
  total: number
  total_bytes: number
  next_cursor?: string
}

function readEvidencePage(body: unknown): EvidencePage {
  const page = body as Partial<EvidencePage> | null
  if (
    !page || !Array.isArray(page.evidence) ||
    typeof page.total !== 'number' || typeof page.total_bytes !== 'number' ||
    (page.next_cursor !== undefined && typeof page.next_cursor !== 'string') ||
    !page.evidence.every((row) =>
      row && typeof row.id === 'string' && typeof row.name === 'string' &&
      typeof row.uri === 'string' && typeof row.intent_id === 'string' &&
      typeof row.run_id === 'string' && typeof row.size === 'number' &&
      typeof row.created_at === 'string' && (row.mime === undefined || typeof row.mime === 'string') &&
      (row.source_uri === undefined || typeof row.source_uri === 'string') &&
      (row.fact_ids === undefined ||
        (Array.isArray(row.fact_ids) && row.fact_ids.every((id) => typeof id === 'string'))),
    )
  ) {
    throw new Error('证据列表响应格式异常')
  }
  return page as EvidencePage
}
const post = <T>(url: string, body?: unknown, options?: RequestOptions) =>
  request<T>(url, { method: 'POST', body: body === undefined ? undefined : JSON.stringify(body) }, true, options)
const put = <T>(url: string, body?: unknown, options?: RequestOptions) =>
  request<T>(url, { method: 'PUT', body: JSON.stringify(body) }, true, options)
const patch = <T>(url: string, body?: unknown, options?: RequestOptions) =>
  request<T>(url, { method: 'PATCH', body: JSON.stringify(body) }, true, options)
const del = <T>(url: string, options?: RequestOptions) =>
  request<T>(url, { method: 'DELETE' }, true, options)
// The archive is the request body, not a JSON field: a project can be hundreds
// of MB, and decoding it as base64 would add a third copy in the page.
const upload = <T>(url: string, file: Blob) =>
  request<T>(url, { method: 'POST', body: file, headers: { 'Content-Type': 'application/zip' } }, false)

// ---- instance: projects, vuln library, health ----

export const api = {
  externalActions: () => get<{actions: ExternalAction[]}>(`${pbase()}/api/actions`),
  resolveAction: (id: string, body: {version:number;state:'completed'|'unknown';result:string;result_ref?:string}) =>
    post<ExternalAction>(`${pbase()}/api/actions/${encodeURIComponent(id)}/result`, body),
  access: () => get<{ access: AccessEntry[] }>(`${pbase()}/api/access`).then(r => r.access),
  createAccess: (body: {name?: string; kind: string; origin?: string; note?: string; cdp_url?: string; intent_id?: string; request_id?: string; material?: unknown}) => post<AccessEntry>(`${pbase()}/api/access`, body),
  deleteAccess: (id: string) => del<{deleted: boolean}>(`${pbase()}/api/access/${encodeURIComponent(id)}`),
  browserAction: (id: string, action: 'open' | 'inspect' | 'save' | 'detach', lease_id: string) => post<{returned: boolean; output: string; verified: boolean; access?: AccessEntry}>(`${pbase()}/api/access/${encodeURIComponent(id)}/browser`, {action, lease_id}),
  browserLease: (id: string, body: {action: 'acquire' | 'release' | 'recover'; lease_id?: string; note?: string; confirmed_idle?: boolean}) => post<{lease?: BrowserLease; released?: boolean}>(`${pbase()}/api/access/${encodeURIComponent(id)}/lease`, body),
  operatorRequests: () => get<{requests: OperatorRequest[]}>(`${pbase()}/api/operator-requests`).then(r => r.requests),
  operatorInbox: () => get<OperatorInbox>(`${pbase()}/api/operator-inbox`),
  // Tool approval is project-level and operator-only (a harness session gets
  // 403): the host holds the intercepted call until the operator answers. The
  // pending read is a 200 projection with state "available" | "unavailable", so
  // "no guardrail configured" renders as a state instead of an error.
  guardrailPending: (session = '', options?: RequestOptions) =>
    get<GuardrailPending>(`${pbase()}/api/guardrail/pending${queryString({ session })}`, options),
  // A 409 (state "failed" | "unavailable") is an answer, not a transport error:
  // it still carries the host's reason and the console shows it in place.
  guardrailResolve: async (body: { session_id: string; operation_id: string; approve: boolean; reason?: string }) => {
    try {
      return await post<GuardrailResolveResult>(`${pbase()}/api/guardrail/resolve`, body)
    } catch (e) {
      if (e instanceof ApiError && e.status === 409 && e.body && typeof e.body === 'object' && 'state' in e.body) {
        return e.body as GuardrailResolveResult
      }
      throw e
    }
  },
  updateOperatorRequest: (id: string, body: {action: string; asset: string; impact: string; authorization: string}) =>
    put<{request: AuthorizationRequest}>(`${pbase()}/api/operator-requests/${encodeURIComponent(id)}`, body).then(r => r.request),
  resolveOperatorRequest: (id: string, resolution: string) =>
    post<{request: AuthorizationRequest}>(`${pbase()}/api/operator-requests/${encodeURIComponent(id)}/resolve`, {resolution}).then(r => r.request),
  requestOperatorDetails: (id: string) =>
    post<{request: AuthorizationRequest; woken: boolean}>(`${pbase()}/api/operator-requests/${encodeURIComponent(id)}/request-details`, {}),
  completeOperator: (intent: string, request_id: string, response: string, resolution: 'completed' | 'unavailable' = 'completed') => post<{accepted: boolean}>(`${pbase()}/api/intents/${encodeURIComponent(intent)}/operator/complete`, {request_id, response, resolution}),
  artifacts: (query = '') => get<{artifacts: NativeArtifact[]}>(`${pbase()}/api/artifacts${queryString({ q: query, limit: 100 })}`).then(r => r.artifacts),
  artifactURL: (ref: string) => `${pbase()}/api/artifacts/data${queryString({ ref })}`,
  health: (options?: RequestOptions) => get<{ ok: boolean; executor: string }>(`${pbase()}/api/health`, options),
  version: () => get<{ version: string }>('/api/version'),

  // The offline knowledge library is instance-level: every project reads the
  // same world knowledge, so it is not under /p/<id>/ either.
  kb: () => get<KBResponse>('/api/kb'),
  kbCandidates: () => get<{candidates: KBCandidate[]}>('/api/kb/candidates').then(r => r.candidates),
  saveKBCandidate: (body: KBCandidateInput) => body.id
    ? put<KBCandidate>(`/api/kb/candidates/${encodeURIComponent(body.id)}`, body)
    : post<KBCandidate>('/api/kb/candidates', body),
  publishKB: (id: string, version: number) => post<KBEntry>(`/api/kb/candidates/${encodeURIComponent(id)}/publish`, {version}),
  reloadKB: () => post<{entries: KBEntry[]}>('/api/kb/reload'),
  deleteKB: (id: string, revision: string) => request<{deleted: boolean}>(`/api/kb/entries/${encodeURIComponent(id)}`, {method:'DELETE', body:JSON.stringify({revision})}),
  deleteKBCandidate: (id: string, version: number) => request<{deleted: boolean}>(`/api/kb/candidates/${encodeURIComponent(id)}`, {method:'DELETE', body:JSON.stringify({version})}),
  playbookSource: (project: string, id: string) => get<Playbook>(`/p/${encodeURIComponent(project)}/api/playbooks/${encodeURIComponent(id)}`),
  nominatePlaybookKB: (project: string, id: string, body: KBCandidateInput & {source_updated_at: string}) => post<KBCandidate>(`/p/${encodeURIComponent(project)}/api/playbooks/${encodeURIComponent(id)}/kb-candidate`, body),

  // The LLM settings are instance-level: the decider and every local harness
  // run read them, so they are not under /p/<id>/.
  settings: () => get<SettingsView>('/api/settings'),
  saveSettings: (body: Partial<SettingsView>) => put<SettingsView>('/api/settings', body),
  saveGuardrail: (body: SettingsGuardrailInput) => put<SettingsView>('/api/settings/guardrail', body),
  // The tool API gateway: the `gateway` section plus `cyberhub.proxy` as YAML.
  // Secrets read back masked; a changed save needs the host restart.
  saveGateway: (body: SettingsGatewayInput) => put<SettingsView>('/api/settings/gateway', body),
  // The tool egress: saved selection plus the last probe through a throwaway
  // scan process. `cached` never starts work (the rail chip polls it on every
  // page); `probe` runs one now (the settings panel's mount and 检测 button).
  // Operator-only; a harness session gets 404.
  egress: (mode: 'cached' | 'probe' = 'cached') => get<EgressStatus>(`/api/egress${mode === 'probe' ? '?probe=1' : ''}`),
  // The instance-level gate shared by verifier and report runs. It is not a
  // project setting: one value bounds every project's auxiliary calls.
  runtimeSettings: () => get<RuntimeSettings>('/api/runtime-settings'),
  // Both fields are optional and independent: an omitted one keeps its stored
  // value (a PUT body is never a full replacement).
  saveRuntimeSettings: (body: { auxiliary_concurrency?: number }) =>
    put<RuntimeSettings>('/api/runtime-settings', body),
  // Explicit draft checks do not write the profile. The saved key stays on
  // the server and draft credentials travel in the POST body only.
  checkModel: (draft: ModelConnectionInput, options?: RequestOptions) =>
    post<SettingsCheck>('/api/settings/check', draft, options),
  models: (draft: ModelConnectionInput, options?: RequestOptions) =>
    post<ModelsCatalog>('/api/models', draft, options),

  // The instance default for --max-runs rides along so the project-concurrency
  // form can show "inherit N" instead of guessing; round_timeout_seconds is the
  // same thing for --round-timeout (0 = unlimited).
  projectIndex: () =>
    get<{
      projects: ProjectInfo[]
      max_runs: number
      round_timeout_seconds: number
      /** Data-root directories that did not load: the instance keeps serving the
       *  rest, so this is how "a project is missing" becomes visible. */
      skipped_projects?: SkippedProject[]
      /** A vuln-library index set aside at boot. `null` = nothing quarantined this
       *  boot; the console shows it so an empty search is not mistaken for an
       *  empty library. */
      vuln_library_quarantine?: VulnLibraryQuarantine | null
    }>('/api/projects'),
  projects: () => api.projectIndex().then((r) => r.projects),
  // The 态势 page: one instance-wide snapshot instead of N board requests.
  fleet: () => get<FleetResponse>('/api/fleet'),
  // An operator-authored engagement: 起点 becomes the project brief (scope),
  // 终点 becomes the single endpoint goal. The commander does not derive either.
  //
  // `start` is the 创建并开始 / 只创建 choice: true asks the control plane for the
  // first commander round as part of creation; false creates the engagement
  // paused as not_started, so nothing runs until the operator starts it.
  //
  // The options are applied before the first dispatch, so a project can start with
  // its own concurrency/timeout instead of "create, pause,
  // edit settings, resume". Omitted keys keep today's behaviour exactly (empty
  // object spreads to no fields); `max_runs: 0` means unlimited, and an empty
  // `round_timeout` means "inherit the instance flag".
  createProject: (
    name: string,
    start: string,
    end = '',
    description = '',
    options: CreateProjectOptions = {},
  ) => post<ProjectInfo>('/api/projects', { name, scope: start, goal: end, description, ...options }),
  // Every field is optional server-side: omitted keeps the current value, and
  // max_runs: null restores the instance default.
  // round_timeout: "" inherits --round-timeout, "15m"/"0" set
  // the project's own commander round wall clock (0 = unlimited).
  // The brief and the constraint document are NOT editable here any more: they are
  // the `scope`/`constraints` documents (PUT /api/documents/{kind} with a
  // revision), and the server answers 400 document_write_moved for them. Retired
  // fields are rejected with 400, not silently ignored.
  updateProject: (
    id: string,
    body: {
      max_runs?: number | null
      round_timeout?: string
    },
  ) => put<ProjectInfo>(`/api/projects/${encodeURIComponent(id)}`, body),
  deleteProject: (id: string) =>
    del<{ deleted: string; vulns_kept: number; projects: number }>(
      `/api/projects/${encodeURIComponent(id)}${queryString({ confirm: id })}`,
    ),
  // Whole-project transfer. Export refuses a running project server-side: the
  // archive must describe one committed state, so the button first tells the
  // operator to pause. Import is an upload of the .sakerproj file.
  exportProject: (id: string) =>
    post<ProjectExportResult>(`/api/projects/${encodeURIComponent(id)}/export`),
  projectExportURL: (name: string) => `/api/exports/${encodeURIComponent(name)}`,
  importProject: (file: File) => upload<ProjectImportResult>('/api/projects/import', file),

  // The instance library. `total` is the whole library; `matched` is how many
  // rows satisfy all active filters (the pagination total). `by_label` and
  // `by_severity` are counted over the project+q scope only. The project page
  // reads the same endpoint with a fixed project.
  vulns: (params: VulnListParams = {}) =>
    get<VulnListPage>(
      `/api/vulns${queryString({
        project: params.project,
        q: params.q,
        label: params.label,
        severity: params.severity,
        sort: params.sort,
        page: params.page,
        page_size: params.pageSize,
      })}`,
    ),
  labelVulns: (ids: string[], label: VulnLabel) =>
    post<VulnLabelResult>('/api/vulns/label', { ids, label }),
  vulnExportURL: (params: Omit<VulnListParams, 'page' | 'pageSize'>, format: VulnExportFormat) =>
    `/api/vulns/export${queryString({ ...params, format })}`,
  vulnEvidenceURL: (path: string) => `/api/vulns/evidence/${path.split('/').map(encodeURIComponent).join('/')}`,
  // Saving a library evidence copy is an explicit second request: the plain URL
  // answers inline (preview), this one asks the server for an attachment.
  vulnEvidenceDownloadURL: (path: string) => `${api.vulnEvidenceURL(path)}${queryString({ download: 1 })}`,

  // ---- project: execution locations and their binding (docs/14-nodes.md) ----

  nodes: () => get<NodesResponse>(`${pbase()}/api/nodes`),
  // On-demand, read-only host diagnostics: opened by the operator, never
  // polled; each layer carries its own failure reason.
  hostDiagnostics: () => get<HostDiagnostics>(`${pbase()}/api/nodes/host/diagnostics`),
	nodeJoin: () => get<{server_url:string;args:string[];workspace:string;note:string}>(`${pbase()}/api/nodes/join`),
  setNodes: (nodes: string[], def: string) =>
    put<NodesResponse>(`${pbase()}/api/nodes`, { nodes, default: def }),

  // ---- project: execution supervision and peer policy ----
  //
  // A worker is an intent with a run; the operator sees the whole project's
  // roster and may stop anything still active.

  workers: () => get<WorkersResponse>(`${pbase()}/api/workers`),
  killWorker: (id: string) =>
    post<KillWorkerResponse>(`${pbase()}/api/workers/${encodeURIComponent(id)}/kill`),
  // Who may message whom. Open is the default; allowlist is directional.
  peers: () => get<PeerPolicyResponse>(`${pbase()}/api/peers`),
  savePeers: (body: PeerPolicy) => put<PeerPolicyResponse>(`${pbase()}/api/peers`, body),

  // ---- project namespace ----

  board: () => get<BoardResponse>(`${pbase()}/api/board`),

  // The task-scoped hot/warm/cold projection. It is an index, not a second
  // ledger: cold rows stay readable through layer="cold" and the premise
  // directory in the run's case remains complete. The server scopes a
  // participant to its own direction and refuses a different intent.
  focus: (request: FocusRequest) =>
    get<FocusPage>(`${pbase()}/api/focus?${focusSearchParams(request).toString()}`),

  intents: async () => {
    const out: Intent[] = []; let cursor = ''; const seen = new Set<string>()
    do { const page = await get<ReadPage & {intents: Intent[]}>(`${pbase()}/api/intents${queryString({ limit: 500, cursor })}`)
      out.push(...(page.intents ?? [])); if (!page.has_more) break
      if (!page.next_cursor || seen.has(page.next_cursor)) throw new Error('意图分页没有推进')
      cursor = page.next_cursor; seen.add(cursor)
    } while (cursor)
    return out
  },
  // One direction plus the facts it declared (server-side `intent_id` filter).
  // `facts_total` is the full count; the array is one page of at most 200 rows,
  // so the detail must say "共 N 条，这里列出 M 条" instead of hiding the cap.
  intent: (id: string) =>
    get<{ intent: Intent; facts: Fact[]; facts_total?: number; facts_has_more?: boolean }>(
      `${pbase()}/api/intents/${encodeURIComponent(id)}`,
    ),
  // Continue a finished direction on the harness session its last run left
  // behind: the brief is not re-sent, only how the previous turn ended. 409 with
  // code continue_unavailable means there is no session left and a fresh retry
  // is the way forward (ApiError.code carries it through).
  continueIntent: (id: string, note?: string) => {
    const text = note?.trim()
    return post<ContinueIntentResult>(
      `${pbase()}/api/intents/${encodeURIComponent(id)}/continue`,
      text ? { note: text } : {},
    )
  },
  intentUsage: (id: string) =>
    get<{ direct: UsageSummary }>(
      `${pbase()}/api/intents/${encodeURIComponent(id)}/usage`,
    ),
  // verifyBytes re-hashes every original behind the mounted facts. It is opt-in:
  // a list or a poll cannot afford the read, while the panel that shows each
  // fact's current state answers with the same predicate the freeze records.
  intentReadiness: (id: string, opts?: { verifyBytes?: boolean }) => get<{
    intent_id: string
    premises: {
      id: string
      title?: string
      claim_version?: number
      /** The three-state ledger view: recorded (present, not withdrawn),
       *  withdrawn, or missing. There is no verification state. */
      status: 'recorded' | 'withdrawn' | 'missing'
      observed_at?: string
      integrity: string
      reason?: string
      notice?: string
      review_id?: string
      verifier_run?: string
    }[]
  }>(`${pbase()}/api/intents/${encodeURIComponent(id)}/readiness${opts?.verifyBytes ? '?verify_bytes=1' : ''}`),
  handoffIntent: (id: string, note: string, expectedVersion: number) =>
    post<{ intent: Intent; run_id: string }>(
      `${pbase()}/api/intents/${encodeURIComponent(id)}/handoff`,
      { note, expected_version: expectedVersion },
    ),
  createIntent: (body: {
    title: string
    description: string
    doc?: string
    eval?: string
    from_fact_ids?: string[]
    skills?: string[]
    node?: string
  }) => post<Intent>(`${pbase()}/api/intents`, body),
  // Plan text is editable only before the first dispatch: the server refuses a
  // direction with a run and returns a stable code, so the editor can explain
  // the lock instead of turning it into a generic failure.
  editIntent: (id: string, body: IntentPlanEdit) =>
    patch<Intent>(`${pbase()}/api/intents/${encodeURIComponent(id)}`, body),
  runIntent: (id: string) =>
    post<{ run_id: string; intent_id: string }>(`${pbase()}/api/intents/${encodeURIComponent(id)}/run`),
  // steer cancels the current run and resumes the same trajectory as a new
  // turn. It is the advanced "stop, then redirect" path; say is the default.
  steerIntent: (id: string, note: string, refFact = '') =>
    post<{ run_id: string; intent_id: string; resumed: boolean }>(
      `${pbase()}/api/intents/${encodeURIComponent(id)}/steer`,
      { note, ref_fact: refFact },
    ),
  // say delivers into the live run through the host's IOA bridge. It does not
  // cancel or replace the run; accepted means IOA took the message, not that
  // the model has already read it (D69).
  sayIntent: (id: string, text: string, interrupt = false, refFact = '') =>
    post<{ message_id: string; intent_id: string; accepted: boolean }>(
      `${pbase()}/api/intents/${encodeURIComponent(id)}/say`,
      { text, interrupt, ref_fact: refFact },
    ),
  // chat is the operator side of the project conversation, typed in the 通信
  // page: one sentence to the commander alone, or to the commander plus every
  // executor that can still receive it. The commander's next round reads it and
  // finished directions are skipped instead of revived.
  chat: (body: { to: ChatTarget; text: string; idempotency_key?: string }) =>
    post<ChatResult>(`${pbase()}/api/chat`, body),
  // One operator directive entry: a durable message to the commander or to one
  // direction. The 通信 page's composer never composes a lifetime, so it always
  // sends persistent=false / steer=false; the 操作员指令 surface composes
  // persistent=true through this same endpoint (a persistent directive is a
  // versioned instruction, not a message).
  directive: (body: DirectiveRequest) =>
    post<DirectiveResponse>(`${pbase()}/api/directives`, body),

  // Operator instructions: versioned guidance injected into every later
  // dispatch. The list returns active rows unless state=all (the console asks
  // for all so revoked rows stay auditable); revocation is an update carrying
  // the version and the text this page read, so a stale write is refused.
  instructions: (state: 'active' | 'all' = 'all', limit = 200) =>
    get<InstructionPage>(`${pbase()}/api/instructions${queryString({ state, limit })}`),
  instructionHistory: (id: string, limit = 100) =>
    get<InstructionHistoryResponse>(
      `${pbase()}/api/instructions/${encodeURIComponent(id)}/history${queryString({ limit })}`,
    ),
  // Editing the body and revoking are the same versioned update: the version
  // and state this page read travel back, so a stale write is refused (409)
  // instead of overwriting what another window changed.
  updateInstruction: (
    id: string,
    body: { version: number; text: string; state: Instruction['state'] },
  ) => put<Instruction>(`${pbase()}/api/instructions/${encodeURIComponent(id)}`, body),
  revokeInstruction: (id: string, body: { version: number; text: string; state: 'revoked' }) =>
    put<Instruction>(`${pbase()}/api/instructions/${encodeURIComponent(id)}`, body),

  // The three project documents. One call returns all three with their revision;
  // a save carries the revision it read, so a newer write cannot be overwritten
  // silently (the server answers 409 document_conflict).
  documents: () => get<DocumentsResponse>(`${pbase()}/api/documents`),
  /** The same three documents of another project, read from the instance-wide
   *  project list: `documents()` follows the URL's project, so a row in that list
   *  needs its own read. Read-only — the write path stays on the project's page. */
  projectDocuments: (id: string) =>
    get<DocumentsResponse>(`/p/${encodeURIComponent(id)}/api/documents`),
  documentHistory: (kind: DocumentKind, limit = 20) =>
    get<DocumentHistoryResponse>(`${pbase()}/api/documents/${kind}/history${queryString({ limit })}`),
  saveDocument: (kind: DocumentKind, body: { text: string; revision: number; goal_id?: string }) =>
    put<DocumentSaveResponse>(`${pbase()}/api/documents/${kind}`, body),

  // Stop / park a direction. Reason is mandatory on both sides: an unexplained
  // park loses work, so an empty reason never reaches the wire. For a running
  // intent the server cancels the live run (202) and settlement moves it to
  // parked; for a quiet intent it settles parked directly (200).
  parkIntent: (id: string, reason: string) => {
    const text = reason.trim()
    if (!text) {
      return Promise.reject(new ApiError(400, '停放必须写理由：没有理由的停放等于丢工作'))
    }
    return post<Intent>(`${pbase()}/api/intents/${encodeURIComponent(id)}/park`, { reason: text })
  },
  reopenIntent: (id: string) =>
    post<Intent>(`${pbase()}/api/intents/${encodeURIComponent(id)}/reopen`),

  // Retry has two shapes, chosen from a preview: resume the failed run's harness
  // session (memory kept) or start a fresh session (memory dropped). Both
  // re-inject unconfirmed messages; the preview says how many each would redeliver.
  retryPreview: (id: string) =>
    get<RetryPreview>(`${pbase()}/api/intents/${encodeURIComponent(id)}/retry-preview`),
  retryIntent: (id: string, opts: { note?: string; resume: boolean }) =>
    post<RetryResult>(`${pbase()}/api/intents/${encodeURIComponent(id)}/retry`, {
      note: opts.note || undefined,
      resume: opts.resume,
    }),

  retrievalStatus: () => get<{configured:boolean;model?:string}>(`${pbase()}/api/retrieval/status`),
  indexFacts: (cursor = '') => post<ReadPage & {indexed_this_page:number;remaining_to_visit:number}>(`${pbase()}/api/retrieval/index`,{cursor}),
  // Light journal probe: the page is a fixed snapshot, so the console compares
  // high_watermark with data.snapshot_version instead of merging live writes in.
  // `since` asks "did any ledger *content* change after this seq?" (run/message
  // bookkeeping advances the durable seq without a versions row, so a raw
  // watermark comparison would report changes that never touched the graph).
  changes: (params: {cursor?:string;limit?:number;since?:number} = {}) =>
    get<ChangePage>(`${pbase()}/api/changes${queryString(params)}`),
  exportGraph: async (signal: AbortSignal) => {
    const response = await fetch(`${pbase()}/api/graph/export`, { signal, cache: 'no-store' })
    if (response.status === 401 || (response.redirected && new URL(response.url).pathname === '/login')) {
      redirectToLogin()
      throw new ApiError(401, '需要登录')
    }
    if (!response.ok) throw await refusal(response, `导出失败（HTTP ${response.status}）`)
    if (!response.headers.get('Content-Type')?.toLowerCase().startsWith('application/json')) {
      throw new Error('服务端返回的文件格式不是 JSON')
    }
    const blob = await response.blob()
    if (!blob.size) throw new Error('服务端返回了空文件')
    const disposition = response.headers.get('Content-Disposition') ?? ''
    const filename = /(?:^|;)\s*filename="?([a-z0-9._-]+\.json)"?(?:;|$)/i.exec(disposition)?.[1] ?? 'saker-graph.json'
    return { blob, filename }
  },
  // order/projection are explicit optimizations for the map's snapshot read
  // (structural ids + graph projection); omitting them keeps the legacy page.
  // max_bytes raises the server's per-page byte budget: with projection=graph
  // the server accepts up to 4 MiB, so the whole snapshot arrives in one read.
  graph: (params: {root?:string;cursor?:string;limit?:number;max_bytes?:number;depth?:number;order?:'structural'|'recent';projection?:'full'|'graph'} = {}, options?: RequestOptions) =>
    get<GraphRead>(`${pbase()}/api/graph${queryString(params)}`, options),
  // The remaining fact filter keeps the `status` query name but its only values
  // are `active|withdrawn` (internal/api/retrieval.go factQuery): withdrawn rows
  // are audit material, active rows are everything still in the ledger. There is
  // no verification-status filter any more.
  factsPage: (params: {mode?:string;q?:string;kind?:string;intent?:string;status?:'active'|'withdrawn';tag?:string;cursor?:string;limit?:number} = {}, options?: RequestOptions) =>
    get<FactRead>(`${pbase()}/api/facts${queryString(params)}`, options),
  facts: (params: { q?: string; kind?: string; intent?: string; limit?: number } = {}) => {
    const suffix = queryString({
      q: params.q,
      kind: params.kind,
      intent: params.intent,
      limit: params.limit || undefined,
    })
    return get<{ facts: Fact[] }>(`${pbase()}/api/facts${suffix}`).then((r) => r.facts ?? [])
  },
  fact: (id: string) =>
    get<{ fact: Fact; version?: number; evidence: Evidence[]; reviews: FactReview[] }>(
      `${pbase()}/api/facts/${encodeURIComponent(id)}`,
    ),
  // Read-only side-by-side read of two recorded assertions (docs/03 §7 batch 6).
  // claim/with_claim select one assertion version per side; omitted = current.
  // The answer separates direct shared citations, indirect graph reach, and the
  // gap; it never turns a body mention or a similar title into a relation.
  factCompare: (id: string, params: { with: string; claim?: number; with_claim?: number }) =>
    get<FactCompareResult>(
      `${pbase()}/api/facts/${encodeURIComponent(id)}/compare${queryString({
        with: params.with,
        claim: params.claim || undefined,
        with_claim: params.with_claim || undefined,
      })}`,
    ),
  // Operator-side revision read for one fact: every assertion version
  // oldest-to-newest plus the records that name it (the commander notebook
  // among them). Notes keep the assertion version they recorded; unknown or
  // absent versions stay explicit. Read-only; harness sessions get 404.
  factRevisions: (id: string) =>
    get<FactRevisionsResult>(`${pbase()}/api/facts/${encodeURIComponent(id)}/revisions`),
  // Verification is an append-only record: the 202 queues a real verifier run
  // and the verdict lands in reviews[]; no fact field changes.
  verifyFact: (id: string) =>
    post<{ queued: boolean; fact_id: string }>(`${pbase()}/api/facts/${encodeURIComponent(id)}/verify`),
  // The vulnerability library is instance-level, so its rows carry project_id
  // and the URL has no /p/ prefix: these two take the project explicitly instead
  // of reading it from the address bar.
  verifyFactInProject: (projectId: string, factId: string) =>
    post<{ queued: boolean; fact_id: string }>(
      `/p/${encodeURIComponent(projectId)}/api/facts/${encodeURIComponent(factId)}/verify`,
    ),
  // Queue a verifier run for every eligible (withdrawn rows excluded) vuln/cred
  // of the project. 202 and {queued, skipped}; 409 when a batch is already
  // running, 503 when no verifier is configured. The verdicts are appended
  // records, so the batch changes no fact and wakes no direction.
  verifyPendingFacts: (projectId: string) =>
    post<VerifyPendingResult>(
      `/p/${encodeURIComponent(projectId)}/api/facts/verify-pending`,
    ),
  // A human verdict is an append-only record too: it says who judged which
  // assertion version with what notes. The fact row and its version stay as
  // written. A human verdict binds to the assertion version the operator
  // actually read: the server refuses (409) when the claim changed meanwhile, so
  // a stale page cannot silently judge a conclusion nobody saw.
  reviewFact: (id: string, verdict: 'reject' | 'needs_evidence', notes: string, claimVersion?: number) =>
    post<{ review: FactReview }>(`${pbase()}/api/facts/${encodeURIComponent(id)}/review`, {
      verdict,
      notes,
      ...(claimVersion ? { claim_version: claimVersion } : {}),
    }),
  // Withdrawal is neither a delete nor a verdict: the row stays in the ledger,
  // and a reason is mandatory. It is the only state a fact records.
  withdrawFact: (id: string, reason: string) =>
    post<{ fact: Fact }>(`${pbase()}/api/facts/${encodeURIComponent(id)}/withdraw`, { reason }),
  reviews: (fact?: string) =>
    get<{ reviews: FactReview[] }>(`${pbase()}/api/reviews${queryString({ fact })}`).then(
      (r) => r.reviews ?? [],
    ),

  // Project knowledge, not facts: an executor declares the tactic in the run
  // that used it (confirmed); the commander can only nominate a candidate, and
  // a same-titled declaration promotes it (D70). There is no create here on
  // purpose — a human writes through a run, not by typing a recipe.
  playbooksPage: (params: {q?:string;tag?:string;status?:string;archived?:string;cursor?:string}={}) => {
    const suffix = queryString({ limit: 50, ...params })
    return get<ReadPage & PlaybooksResponse & {counts:Record<string,number>}>(`${pbase()}/api/playbooks${suffix}`)
  },
  archivePlaybook: (p:Playbook,archived:boolean) => post<Playbook>(`${pbase()}/api/playbooks/${encodeURIComponent(p.id)}/archive`,{updated_at:p.updated_at,archived}),
  playbookHistory: (id:string,cursor='') => get<ReadPage & {history:{seq:number;version:number;operation:string;at:string;value?:Playbook}[]}>(`${pbase()}/api/playbooks/${encodeURIComponent(id)}/history${queryString({ limit: 20, cursor })}`),
  retirePlaybook: (id: string) =>
    post<Playbook>(`${pbase()}/api/playbooks/${encodeURIComponent(id)}/retire`),
  deletePlaybook: (id: string, updated_at: string) => request<{deleted: boolean}>(`${pbase()}/api/playbooks/${encodeURIComponent(id)}`, {method:'DELETE', body:JSON.stringify({updated_at})}),

  evidencePage: (params: { limit: number; cursor?: string; intent?: string; run?: string; referenced?: boolean }) =>
    get<unknown>(`${pbase()}/api/evidence${queryString(params)}`).then(readEvidencePage),
  // Opening this URL previews (Content-Disposition: inline); saving the original
  // is a separate, explicit request. The distinction matters for binary captures
  // that the browser would otherwise dump straight into the download tray.
  evidenceURL: (id: string) => `${pbase()}/api/evidence/${encodeURIComponent(id)}`,
  evidenceDownloadURL: (id: string) =>
    `${pbase()}/api/evidence/${encodeURIComponent(id)}${queryString({ download: 1 })}`,

  goals: () => get<{ goals: Goal[] }>(`${pbase()}/api/goals`).then((r) => r.goals ?? []),
  // The statement is the `goal` document, so an edit must carry the revision it
  // read; without one the server answers 409 instead of overwriting a newer save.
  // coverage_manifest is the three-state field: omit the key to keep the saved
  // list, send null to clear it, send an object to replace it. The list's own
  // revision is server-owned and never travels from here.
	updateGoal: (id: string, statement: string, start: string, revision: number, coverageManifestPatch?: CoverageManifest | null) => post<Goal>(`${pbase()}/api/goals/${encodeURIComponent(id)}/update`, coverageManifestPatch === undefined ? {statement,start,revision} : {statement,start,revision,coverage_manifest:coverageManifestPatch}),
	closeGoal: (id: string, reason: string) => post<Goal>(`${pbase()}/api/goals/${encodeURIComponent(id)}/close`, {reason}),
  // The declared acceptance surface is a plain recorded selection, so it is a
  // full replacement instead of a versioned document edit: an all-empty scope
  // clears it back to "not declared". No goal revision travels with it, and no
  // manifest field either — the acceptance list belongs to the goal definition
  // (POST /api/goals/{id}/update), and this endpoint refuses the key.
  setGoalCoverage: (id: string, scope: GoalCoverage) =>
    put<Goal>(`${pbase()}/api/goals/${encodeURIComponent(id)}/coverage`, scope),
  // Operator-defined endpoint: 起点 (where we start) + 终点 (falsifiable end
  // state). There is no quantified-criterion input any more. An acceptance
  // manifest rides on the create when given; undefined means no list.
  createGoal: (statement: string, start: string, coverageManifest?: CoverageManifest) =>
    post<Goal>(`${pbase()}/api/goals`, coverageManifest === undefined ? { statement, start } : { statement, start, coverage_manifest: coverageManifest }),

  state: () => get<Notebook>(`${pbase()}/api/state`),
  putState: (state: string, version: number) => put<{ saved: boolean; bytes: number; version: number; receipt: NoteRef; projection_warning?: string }>(`${pbase()}/api/state`, { state, version }),

  decisions: (limit = 50) =>
    get<{ decisions: Decision[] }>(`${pbase()}/api/decisions${queryString({ limit })}`).then(
      (r) => r.decisions ?? [],
    ),
  decide: (reason = 'operator') => post<{ queued: boolean }>(`${pbase()}/api/decide`, { reason }),
  pauseDecider: () => post<DeciderStatus>(`${pbase()}/api/decider/pause`),
  resumeDecider: () => post<DeciderStatus>(`${pbase()}/api/decider/resume`),
  // The whole-project switch: pause the commander and cancel every live run.
  // Canceled directions go back to pending, so Resume lets the commander pick
  // them up again.
  closeoutProject: () => post<{ paused: boolean; completed: boolean }>(`${pbase()}/api/project/closeout`),
  pauseProject: () =>
    post<{ paused: boolean; canceled: number }>(`${pbase()}/api/project/pause`),
  // goal_id attaches the open goal to the next commander round: the explicit
  // "continue current goal" scope. It is not a new goal and not a chat message.
  resumeProject: (goal_id?: string) =>
    post<{ paused: boolean; scope_goal_id?: string }>(
      `${pbase()}/api/project/resume`,
      goal_id ? { goal_id } : {},
    ),
  // The explicit operator action for a finished or parked engagement: append a
  // new independent goal and, when the project is in a resumable stand-by
  // (completion or manual pause), clear the pause and wake the commander. It is
  // NOT ordinary chat: a plain message never resumes a paused project. The
  // idempotency_key is required so a retry (lost response / failed resume) finds
  // the goal it already created instead of appending a second one.
  appendGoal: (body: AppendGoalRequest) =>
    post<AppendGoalResult>(`${pbase()}/api/project/append-goal`, body),

  runs: () => get<{ runs: Run[] }>(`${pbase()}/api/runs`).then((r) => r.runs ?? []),
  // The map's runs poll: the same rows without the journal/usage payload the
  // graph never draws (`projection=graph`, see internal/api listRuns). Every
  // other page keeps the full read above: a run's evidence and token detail is
  // still served by /api/runs and /api/runs/{id}.
  graphRuns: () => get<{ runs: Run[] }>(`${pbase()}/api/runs?projection=graph`).then((r) => r.runs ?? []),
  // Project-level token accounting: commander / executor(+support) / judge,
  // plus the combined and all-in totals. Absent fields are unknown, not zero.
  usageBreakdown: (options?: RequestOptions) =>
    get<UsageBreakdown>(`${pbase()}/api/usage/breakdown`, options),

  // Participant conversation is IOA-native: the console reads the project
  // projection, not a ledger message table. There is no queue or ack cursor.
  ioaObservations: () => get<IOAObservations>(`${pbase()}/api/ioa/events`),
  ioaStreamURL: () => `${pbase()}/api/ioa/stream`,
  instanceIOAObservations: () => get<IOAObservations>('/api/ioa/events'),
  participants: () =>
    get<{ participants: Participant[] }>(`${pbase()}/api/participants`).then(
      (r) => r.participants ?? [],
    ),

  // The executor's view: the brief, the graph it was handed, and what it
  // declared/asked. Read from the case dir, nothing extra is stored.
  runContext: (id: string, options?: RequestOptions) =>
    get<RunContext>(`${pbase()}/api/runs/${encodeURIComponent(id)}/context`, options),

  // Tool-call leaderboard + installed arsenal binaries (api/tools.go).
  tools: () => get<ToolsResponse>(`${pbase()}/api/tools`),
  runtimeTools: () => get<RuntimeToolsResponse>(`${pbase()}/api/tools/runtime`),
  events: (id: string, limit = 300, includeInput = false, options?: RequestOptions) =>
    get<{ events: Event[] }>(
      `${pbase()}/api/runs/${encodeURIComponent(id)}/events${queryString({ limit, include_input: includeInput })}`,
      options,
    ).then((r) => r.events ?? []),
  cancelRun: (id: string) =>
    post<{ canceled: string }>(`${pbase()}/api/runs/${encodeURIComponent(id)}/cancel`),
  // Read-only native-session projections: the harness session, not the ledger,
  // is the authority for what the model actually did. 409 no_native_session /
  // 503 host_unavailable / 502 host_read_failed say why a read could not happen.
  runHistory: (id: string, afterCursor = '', limit = 100, sessionID?: string) =>
    get<RunHistoryPage>(
      `${pbase()}/api/runs/${encodeURIComponent(id)}/history${queryString({ after_cursor: afterCursor, limit, session_id: sessionID })}`,
    ),
  runCommands: (id: string) =>
    get<RunCommandsResponse>(`${pbase()}/api/runs/${encodeURIComponent(id)}/commands`),
  // Playable/previewable URL of one preserved medium. The name is generated by
  // aopexec.PreserveMedia (one path element), so a path is reduced to its
  // basename; the server rejects anything that is not a plain file name.
  runMediaURL: (id: string, name: string) =>
    `${pbase()}/api/runs/${encodeURIComponent(id)}/media/${encodeURIComponent(name)}`,
  // Operator "ignore" for a finished direction's non-fatal handoff warnings.
  // The run rows stay in the ledger; the status-page count and board stop
  // counting this run. Refused by the server for a still-running/failed intent.
  dismissRunWarnings: (id: string) =>
    post<Run>(`${pbase()}/api/runs/${encodeURIComponent(id)}/warnings/dismiss`),

  reports: () => get<{ reports: ReportMeta[] }>(`${pbase()}/api/reports`).then((r) => r.reports ?? []),
  // Advisory precheck run before a report is queued: how many live conclusions
  // would land, how many were withdrawn, and whether a report is already being
  // written (D100). There is no verification count: a fact has no verdict state.
  reportPrecheck: () => get<ReportPrecheck>(`${pbase()}/api/reports/precheck`),
  /** Generation-time check: the same evidence verification the report itself
   *  runs, so a missing original or altered digest is shown before the run. */
  reportPrecheckEvidence: () => get<ReportPrecheck>(`${pbase()}/api/reports/precheck?evidence=1`),
  createReport: () => post<{ queued: boolean; run_id: string }>(`${pbase()}/api/reports`),
  report: (id: string) => get<ReportMeta>(`${pbase()}/api/reports/${encodeURIComponent(id)}`),
  // A body is only served for a report that passed its own checks and still
  // matches the ledger; anything else comes back as 409 with the reason, which
  // is shown as-is. checks.json is readable in every state.
  reportFileText: async (id: string, path: string, options?: RequestOptions) => {
    const url = `${pbase()}/api/reports/${encodeURIComponent(id)}/file${queryString({ path })}`
    const res = await fetch(url, { signal: abortSignalFor(options) })
    if (!res.ok) throw await refusal(res, `无法读取 ${path}`)
    return res.text()
  },
  reportFileURL: (id: string, path: string) =>
    `${pbase()}/api/reports/${encodeURIComponent(id)}/file${queryString({ path })}`,
  reportSnapshot: async (id: string, options?: RequestOptions): Promise<unknown> => {
    const url = `${pbase()}/api/reports/${encodeURIComponent(id)}/file${queryString({ path: 'snapshot.json' })}`
    const res = await fetch(url, { signal: abortSignalFor(options) })
    if (!res.ok) throw await refusal(res, '无法读取报告快照')
    return res.json()
  },
  // The narrowed rows a ready report actually carries — description,
  // reproduction, evidence paths and the assertion's review record — read from
  // the same deliverable file the operator can download. The console shows those
  // four and does not grade. Only a ready report has this file readable (the
  // delivery gate returns 409 otherwise), so callers gate on status before asking.
  reportFindings: async (id: string, options?: RequestOptions): Promise<ReportFinding[]> => {
    const url = `${pbase()}/api/reports/${encodeURIComponent(id)}/file${queryString({ path: 'findings.json' })}`
    const res = await fetch(url, { signal: abortSignalFor(options) })
    if (!res.ok) throw await refusal(res, '无法读取 findings.json')
    const body = await res.json().catch(() => null)
    return Array.isArray(body) ? (body as ReportFinding[]) : []
  },

  // The template library is read server-side filtered/paged: total is the whole
  // library, matched is how many rows satisfy q/severity (before offset/limit),
  // and severities counts the whole library by tier. Omit every param to get the
  // whole list, which is what older callers expect.
  pocs: (params: { q?: string; severity?: string; offset?: number; limit?: number } = {}) => {
    const suffix = queryString({
      q: params.q,
      severity: params.severity,
      // 0 is the default page: keep it off the wire exactly as before.
      offset: params.offset || undefined,
      limit: params.limit || undefined,
    })
    return get<{ dir: string; pocs: Poc[]; total: number; matched: number; severities: Record<string, number> }>(
      `/api/pocs${suffix}`,
    )
  },
  importPocs: (path: string) => post<ImportResult>('/api/pocs/import', { path }),
  // Upload is the same endpoint as path import: the files travel as multipart
  // form data instead of naming a server-side directory.
  uploadPocs: (files: File[]) => {
    const body = new FormData()
    for (const file of files) body.append('files', file)
    return request<ImportResult>('/api/pocs/import', { method: 'POST', body }, false)
  },
  importTraffic: (path: string) => post<ImportResult>(`${pbase()}/api/traffic/import`, { path }),
  httpFlows: (q = '', offset = 0, options?: RequestOptions) =>
    get<{flows: HTTPFlowRecord[]; total: number}>(
      `${pbase()}/api/traffic/flows${queryString({ q, offset, limit: 100 })}`,
      options,
    ),
  httpFlow: (ref: string) => get<HTTPFlow>(`${pbase()}/api/traffic/flow${queryString({ ref })}`),
  httpFlowURL: (ref: string) =>
    `${pbase()}/api/traffic/flow${queryString({ ref, download: 1 })}`,
  importAssets: (path: string) => post<ImportResult>(`${pbase()}/api/assets/import`, { path }),

  assets: () => get<{ hosts: AssetHost[] }>(`${pbase()}/api/assets`).then((r) => r.hosts ?? []),

  exportBundle: () =>
    post<{ name: string; path: string; size: number; files: number; missing: number }>(
      `${pbase()}/api/bundles/export`,
    ),
  bundleURL: (name: string) => `${pbase()}/api/bundles/${encodeURIComponent(name)}`,
}

/** Switch the page to another project. A full navigation keeps one source of
 *  truth: the project lives in the URL, not in client state. */
export function gotoProject(id: string) {
  window.location.assign(`/p/${encodeURIComponent(id)}/`)
}
