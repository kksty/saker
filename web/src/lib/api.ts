import { decodeLocationPart, locationPath } from './navigation.ts'
import { focusSearchParams } from './focus.ts'
import type { FocusPage, FocusRequest } from './focus.ts'

import type {
  ExternalAction,
  AccessAuditRecord, AccessCreateInput, AccessEntry, BrowserLease, OperatorRequest, AuthorizationRequest, OperatorInbox, NativeArtifact,
  AutoEvidenceDetail,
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
  Phase1Summary,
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
  ReportHistory,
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
  fact_meta?: GraphFactMeta[]
  intents_total?: number
  facts_total?: number
  goals_total?: number
  edges_total?: number
  boundary_total?: number
}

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
  code?: string
  body?: unknown
  constructor(status: number, message: string, code?: string, body?: unknown) {
    super(message)
    this.status = status
    this.code = code
    this.body = body
  }
}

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

export interface RequestOptions {
  signal?: AbortSignal
  timeoutMs?: number
}

export function abortSignalFor(options?: RequestOptions): AbortSignal | undefined {
  const timeout =
    options?.timeoutMs && options.timeoutMs > 0 ? AbortSignal.timeout(options.timeoutMs) : undefined
  if (!options?.signal) return timeout
  return timeout && typeof AbortSignal.any === 'function'
    ? AbortSignal.any([options.signal, timeout])
    : options.signal
}

function queryString(params: Record<string, string | number | boolean | undefined>): string {
  const search = new URLSearchParams()
  for (const [key, value] of Object.entries(params)) {
    if (value === undefined || value === '') continue
    search.set(key, String(value))
  }
  const text = search.toString()
  return text ? `?${text}` : ''
}

export function projectID(): string {
  const m = /^\/p\/([^/]+)/.exec(window.location.pathname)
  return m ? decodeLocationPart(m[1]) : ''
}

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
    const code =
      body && typeof body === 'object' && typeof (body as { code?: unknown }).code === 'string'
        ? (body as { code: string }).code
        : undefined
    throw new ApiError(res.status, msg, code, body)
  }
  return body as T
}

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
const upload = <T>(url: string, file: Blob) =>
  request<T>(url, { method: 'POST', body: file, headers: { 'Content-Type': 'application/zip' } }, false)

export const api = {
  externalActions: () => get<{actions: ExternalAction[]}>(`${pbase()}/api/actions`),
  resolveAction: (id: string, body: {version:number;state:'completed'|'unknown';result:string;result_ref?:string}) =>
    post<ExternalAction>(`${pbase()}/api/actions/${encodeURIComponent(id)}/result`, body),
  access: () => get<{ access: AccessEntry[] }>(`${pbase()}/api/access`).then(r => r.access),
  accessAudit: () => get<{ access: AccessEntry[]; audit: AccessAuditRecord[] }>(`${pbase()}/api/access?audit=1`).then(r => r.audit ?? []),
  createAccess: (body: AccessCreateInput) => post<AccessEntry>(`${pbase()}/api/access`, body),
  deleteAccess: (id: string) => del<{deleted: boolean}>(`${pbase()}/api/access/${encodeURIComponent(id)}`),
  browserAction: (id: string, action: 'open' | 'inspect' | 'save' | 'detach', lease_id: string) => post<{returned: boolean; output: string; verified: boolean; access?: AccessEntry}>(`${pbase()}/api/access/${encodeURIComponent(id)}/browser`, {action, lease_id}),
  browserLease: (id: string, body: {action: 'acquire' | 'release' | 'recover'; lease_id?: string; note?: string; confirmed_idle?: boolean}) => post<{lease?: BrowserLease; released?: boolean}>(`${pbase()}/api/access/${encodeURIComponent(id)}/lease`, body),
  operatorRequests: () => get<{requests: OperatorRequest[]}>(`${pbase()}/api/operator-requests`).then(r => r.requests),
  operatorInbox: () => get<OperatorInbox>(`${pbase()}/api/operator-inbox`),
  guardrailPending: (session = '', options?: RequestOptions) =>
    get<GuardrailPending>(`${pbase()}/api/guardrail/pending${queryString({ session })}`, options),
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

  settings: () => get<SettingsView>('/api/settings'),
  saveSettings: (body: Partial<SettingsView>) => put<SettingsView>('/api/settings', body),
  saveGuardrail: (body: SettingsGuardrailInput) => put<SettingsView>('/api/settings/guardrail', body),
  saveGateway: (body: SettingsGatewayInput) => put<SettingsView>('/api/settings/gateway', body),
  egress: (mode: 'cached' | 'probe' = 'cached') => get<EgressStatus>(`/api/egress${mode === 'probe' ? '?probe=1' : ''}`),
  runtimeSettings: () => get<RuntimeSettings>('/api/runtime-settings'),
  saveRuntimeSettings: (body: { auxiliary_concurrency?: number }) =>
    put<RuntimeSettings>('/api/runtime-settings', body),
  checkModel: (draft: ModelConnectionInput, options?: RequestOptions) =>
    post<SettingsCheck>('/api/settings/check', draft, options),
  models: (draft: ModelConnectionInput, options?: RequestOptions) =>
    post<ModelsCatalog>('/api/models', draft, options),

  projectIndex: () =>
    get<{
      projects: ProjectInfo[]
      max_runs: number
      max_evidence: number
      recommended_min_concurrency: number
      max_workers?: number
      round_timeout_seconds: number
      skipped_projects?: SkippedProject[]
      vuln_library_quarantine?: VulnLibraryQuarantine | null
    }>('/api/projects'),
  projects: () => api.projectIndex().then((r) => r.projects),
  fleet: () => get<FleetResponse>('/api/fleet'),
  createProject: (
    name: string,
    task: string,
    description = '',
    options: CreateProjectOptions = {},
  ) => post<ProjectInfo>('/api/projects', { name, task, description, ...options }),
  updateProject: (
    id: string,
    body: {
      max_runs?: number | null
      round_timeout?: string
      auto_evidence_limit?: number | null
    },
  ) => put<ProjectInfo>(`/api/projects/${encodeURIComponent(id)}`, body),
  deleteProject: (id: string) =>
    del<{
      deleted: string
      vulns_kept: number
      vulns_removed: number
      sessions_removed: number
      ioa_records_removed: number
      cleanup_warnings?: string[]
      projects: number
    }>(
      `/api/projects/${encodeURIComponent(id)}${queryString({ confirm: id })}`,
    ),
  exportProject: (id: string) =>
    post<ProjectExportResult>(`/api/projects/${encodeURIComponent(id)}/export`),
  projectExportURL: (name: string) => `/api/exports/${encodeURIComponent(name)}`,
  importProject: (file: File) => upload<ProjectImportResult>('/api/projects/import', file),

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
  vulnEvidenceDownloadURL: (path: string) => `${api.vulnEvidenceURL(path)}${queryString({ download: 1 })}`,

  nodes: () => get<NodesResponse>(`${pbase()}/api/nodes`),
  hostDiagnostics: () => get<HostDiagnostics>(`${pbase()}/api/nodes/host/diagnostics`),
	nodeJoin: () => get<{server_url:string;args:string[];workspace:string;note:string}>(`${pbase()}/api/nodes/join`),
  setNodes: (nodes: string[], def: string) =>
    put<NodesResponse>(`${pbase()}/api/nodes`, { nodes, default: def }),

  workers: () => get<WorkersResponse>(`${pbase()}/api/workers`),
  killWorker: (id: string) =>
    post<KillWorkerResponse>(`${pbase()}/api/workers/${encodeURIComponent(id)}/kill`),
  peers: () => get<PeerPolicyResponse>(`${pbase()}/api/peers`),
  savePeers: (body: PeerPolicy) => put<PeerPolicyResponse>(`${pbase()}/api/peers`, body),

  board: () => get<BoardResponse>(`${pbase()}/api/board`),
  phase1Summary: (options?: RequestOptions) =>
    get<Phase1Summary>(`${pbase()}/api/phase1/summary`, options),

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
  intent: (id: string) =>
    get<{ intent: Intent; facts: Fact[]; facts_total?: number; facts_has_more?: boolean }>(
      `${pbase()}/api/intents/${encodeURIComponent(id)}`,
    ),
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
  intentReadiness: (id: string, opts?: { verifyBytes?: boolean }) => get<{
    intent_id: string
    premises: {
      id: string
      title?: string
      claim_version?: number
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
  editIntent: (id: string, body: IntentPlanEdit) =>
    patch<Intent>(`${pbase()}/api/intents/${encodeURIComponent(id)}`, body),
  runIntent: (id: string) =>
    post<{ run_id: string; intent_id: string }>(`${pbase()}/api/intents/${encodeURIComponent(id)}/run`),
  steerIntent: (id: string, note: string, refFact = '') =>
    post<{ run_id: string; intent_id: string; resumed: boolean }>(
      `${pbase()}/api/intents/${encodeURIComponent(id)}/steer`,
      { note, ref_fact: refFact },
    ),
  sayIntent: (id: string, text: string, interrupt = false, refFact = '') =>
    post<{ message_id: string; intent_id: string; accepted: boolean }>(
      `${pbase()}/api/intents/${encodeURIComponent(id)}/say`,
      { text, interrupt, ref_fact: refFact },
    ),
  chat: (body: { to: ChatTarget; text: string; idempotency_key?: string }) =>
    post<ChatResult>(`${pbase()}/api/chat`, body),
  directive: (body: DirectiveRequest) =>
    post<DirectiveResponse>(`${pbase()}/api/directives`, body),

  instructions: (state: 'active' | 'all' = 'all', limit = 200) =>
    get<InstructionPage>(`${pbase()}/api/instructions${queryString({ state, limit })}`),
  instructionHistory: (id: string, limit = 100) =>
    get<InstructionHistoryResponse>(
      `${pbase()}/api/instructions/${encodeURIComponent(id)}/history${queryString({ limit })}`,
    ),
  updateInstruction: (
    id: string,
    body: { version: number; text: string; state: Instruction['state'] },
  ) => put<Instruction>(`${pbase()}/api/instructions/${encodeURIComponent(id)}`, body),
  revokeInstruction: (id: string, body: { version: number; text: string; state: 'revoked' }) =>
    put<Instruction>(`${pbase()}/api/instructions/${encodeURIComponent(id)}`, body),

  documents: () => get<DocumentsResponse>(`${pbase()}/api/documents`),
  projectDocuments: (id: string) =>
    get<DocumentsResponse>(`/p/${encodeURIComponent(id)}/api/documents`),
  documentHistory: (kind: DocumentKind, limit = 20) =>
    get<DocumentHistoryResponse>(`${pbase()}/api/documents/${kind}/history${queryString({ limit })}`),
  saveDocument: (kind: DocumentKind, body: { text: string; revision: number }) =>
    put<DocumentSaveResponse>(`${pbase()}/api/documents/${kind}`, body),

  parkIntent: (id: string, reason: string) => {
    const text = reason.trim()
    if (!text) {
      return Promise.reject(new ApiError(400, '停放必须写理由：没有理由的停放等于丢工作'))
    }
    return post<Intent>(`${pbase()}/api/intents/${encodeURIComponent(id)}/park`, { reason: text })
  },
  reopenIntent: (id: string) =>
    post<Intent>(`${pbase()}/api/intents/${encodeURIComponent(id)}/reopen`),

  retryPreview: (id: string) =>
    get<RetryPreview>(`${pbase()}/api/intents/${encodeURIComponent(id)}/retry-preview`),
  retryIntent: (id: string, opts: { note?: string; resume: boolean }) =>
    post<RetryResult>(`${pbase()}/api/intents/${encodeURIComponent(id)}/retry`, {
      note: opts.note || undefined,
      resume: opts.resume,
    }),

  retrievalStatus: () => get<{configured:boolean;model?:string}>(`${pbase()}/api/retrieval/status`),
  indexFacts: (cursor = '') => post<ReadPage & {indexed_this_page:number;remaining_to_visit:number}>(`${pbase()}/api/retrieval/index`,{cursor}),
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
  graph: (params: {root?:string;cursor?:string;limit?:number;max_bytes?:number;depth?:number;order?:'structural'|'recent';projection?:'full'|'graph'} = {}, options?: RequestOptions) =>
    get<GraphRead>(`${pbase()}/api/graph${queryString(params)}`, options),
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
  factCompare: (id: string, params: { with: string; claim?: number; with_claim?: number }) =>
    get<FactCompareResult>(
      `${pbase()}/api/facts/${encodeURIComponent(id)}/compare${queryString({
        with: params.with,
        claim: params.claim || undefined,
        with_claim: params.with_claim || undefined,
      })}`,
    ),
  factRevisions: (id: string) =>
    get<FactRevisionsResult>(`${pbase()}/api/facts/${encodeURIComponent(id)}/revisions`),
  verifyFact: (id: string) =>
    post<{ queued: boolean; fact_id: string }>(`${pbase()}/api/facts/${encodeURIComponent(id)}/verify`),
  verifyFactInProject: (projectId: string, factId: string) =>
    post<{ queued: boolean; fact_id: string }>(
      `/p/${encodeURIComponent(projectId)}/api/facts/${encodeURIComponent(factId)}/verify`,
    ),
  verifyPendingFacts: (projectId: string) =>
    post<VerifyPendingResult>(
      `/p/${encodeURIComponent(projectId)}/api/facts/verify-pending`,
    ),
  reviewFact: (id: string, verdict: 'reject' | 'needs_evidence', notes: string, claimVersion?: number) =>
    post<{ review: FactReview }>(`${pbase()}/api/facts/${encodeURIComponent(id)}/review`, {
      verdict,
      notes,
      ...(claimVersion ? { claim_version: claimVersion } : {}),
    }),
  withdrawFact: (id: string, reason: string) =>
    post<{ fact: Fact }>(`${pbase()}/api/facts/${encodeURIComponent(id)}/withdraw`, { reason }),
  reviews: (fact?: string) =>
    get<{ reviews: FactReview[] }>(`${pbase()}/api/reviews${queryString({ fact })}`).then(
      (r) => r.reviews ?? [],
    ),

  playbooksPage: (params: {q?:string;tag?:string;status?:string;archived?:string;cursor?:string}={}) => {
    const suffix = queryString({ limit: 50, ...params })
    return get<ReadPage & PlaybooksResponse & {counts:Record<string,number>}>(`${pbase()}/api/playbooks${suffix}`)
  },
  archivePlaybook: (p:Playbook,archived:boolean) => post<Playbook>(`${pbase()}/api/playbooks/${encodeURIComponent(p.id)}/archive`,{updated_at:p.updated_at,archived}),
  playbookHistory: (id:string,cursor='') => get<ReadPage & {history:{seq:number;version:number;operation:string;at:string;value?:Playbook}[]}>(`${pbase()}/api/playbooks/${encodeURIComponent(id)}/history${queryString({ limit: 20, cursor })}`),
  retirePlaybook: (p: Playbook, reason: string) =>
    post<Playbook>(`${pbase()}/api/playbooks/${encodeURIComponent(p.id)}/retire`, { updated_at: p.updated_at, reason: reason.trim() }),
  deletePlaybook: (id: string, updated_at: string) => request<{deleted: boolean}>(`${pbase()}/api/playbooks/${encodeURIComponent(id)}`, {method:'DELETE', body:JSON.stringify({updated_at})}),

  evidencePage: (params: { limit: number; cursor?: string; intent?: string; run?: string; referenced?: boolean }) =>
    get<unknown>(`${pbase()}/api/evidence${queryString(params)}`).then(readEvidencePage),
  evidenceURL: (id: string) => `${pbase()}/api/evidence/${encodeURIComponent(id)}`,
  evidenceDownloadURL: (id: string) =>
    `${pbase()}/api/evidence/${encodeURIComponent(id)}${queryString({ download: 1 })}`,

  goals: () => get<{ goals: Goal[] }>(`${pbase()}/api/goals`).then((r) => r.goals ?? []),

  state: () => get<Notebook>(`${pbase()}/api/state`),
  putState: (state: string, version: number) => put<{ saved: boolean; bytes: number; version: number; receipt: NoteRef; projection_warning?: string }>(`${pbase()}/api/state`, { state, version }),

  decisions: (limit = 50) =>
    get<{ decisions: Decision[] }>(`${pbase()}/api/decisions${queryString({ limit })}`).then(
      (r) => r.decisions ?? [],
    ),
  decide: (reason = 'operator') => post<{ queued: boolean }>(`${pbase()}/api/decide`, { reason }),
  pauseDecider: () => post<DeciderStatus>(`${pbase()}/api/decider/pause`),
  resumeDecider: () => post<DeciderStatus>(`${pbase()}/api/decider/resume`),
  closeoutProject: () => post<{ paused: boolean; completed: boolean }>(`${pbase()}/api/project/closeout`),
  pauseProject: () =>
    post<{ paused: boolean; canceled: number }>(`${pbase()}/api/project/pause`),
  resumeProject: (goal_id?: string) =>
    post<{ paused: boolean; scope_goal_id?: string }>(
      `${pbase()}/api/project/resume`,
      goal_id ? { goal_id } : {},
    ),

  runs: () => get<{ runs: Run[] }>(`${pbase()}/api/runs`).then((r) => r.runs ?? []),
  graphRuns: () => get<{ runs: Run[] }>(`${pbase()}/api/runs?projection=graph`).then((r) => r.runs ?? []),
  usageBreakdown: (options?: RequestOptions) =>
    get<UsageBreakdown>(`${pbase()}/api/usage/breakdown`, options),

  ioaObservations: () => get<IOAObservations>(`${pbase()}/api/ioa/events`),
  ioaStreamURL: () => `${pbase()}/api/ioa/stream`,
  instanceIOAObservations: () => get<IOAObservations>('/api/ioa/events'),
  participants: () =>
    get<{ participants: Participant[] }>(`${pbase()}/api/participants`).then(
      (r) => r.participants ?? [],
    ),

  runContext: (id: string, options?: RequestOptions) =>
    get<RunContext>(`${pbase()}/api/runs/${encodeURIComponent(id)}/context`, options),

  tools: () => get<ToolsResponse>(`${pbase()}/api/tools`),
  runtimeTools: () => get<RuntimeToolsResponse>(`${pbase()}/api/tools/runtime`),
  events: (id: string, limit = 300, includeInput = false, options?: RequestOptions) =>
    get<{ events: Event[] }>(
      `${pbase()}/api/runs/${encodeURIComponent(id)}/events${queryString({ limit, include_input: includeInput })}`,
      options,
    ).then((r) => r.events ?? []),
  cancelRun: (id: string) =>
    post<{ canceled: string }>(`${pbase()}/api/runs/${encodeURIComponent(id)}/cancel`),
  runHistory: (id: string, afterCursor = '', limit = 100, sessionID?: string) =>
    get<RunHistoryPage>(
      `${pbase()}/api/runs/${encodeURIComponent(id)}/history${queryString({ after_cursor: afterCursor, limit, session_id: sessionID })}`,
    ),
  runCommands: (id: string) =>
    get<RunCommandsResponse>(`${pbase()}/api/runs/${encodeURIComponent(id)}/commands`),
  autoEvidence: (id: string) =>
    get<AutoEvidenceDetail>(`${pbase()}/api/runs/${encodeURIComponent(id)}/auto-evidence`),
  runMediaURL: (id: string, name: string) =>
    `${pbase()}/api/runs/${encodeURIComponent(id)}/media/${encodeURIComponent(name)}`,
  dismissRunWarnings: (id: string) =>
    post<Run>(`${pbase()}/api/runs/${encodeURIComponent(id)}/warnings/dismiss`),

  reports: () => get<{ reports: ReportMeta[] }>(`${pbase()}/api/reports`).then((r) => r.reports ?? []),
  reportPrecheck: () => get<ReportPrecheck>(`${pbase()}/api/reports/precheck`),
  reportPrecheckEvidence: () => get<ReportPrecheck>(`${pbase()}/api/reports/precheck?evidence=1`),
  createReport: () => post<{ queued: boolean; run_id: string }>(`${pbase()}/api/reports`),
  report: (id: string) => get<ReportMeta>(`${pbase()}/api/reports/${encodeURIComponent(id)}`),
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
  reportFindings: async (id: string, options?: RequestOptions): Promise<ReportFinding[]> => {
    const url = `${pbase()}/api/reports/${encodeURIComponent(id)}/file${queryString({ path: 'findings.json' })}`
    const res = await fetch(url, { signal: abortSignalFor(options) })
    if (!res.ok) throw await refusal(res, '无法读取 findings.json')
    const body = await res.json().catch(() => null)
    return Array.isArray(body) ? (body as ReportFinding[]) : []
  },

  reportHistory: (id: string, options?: RequestOptions) =>
    get<ReportHistory>(`${pbase()}/api/reports/${encodeURIComponent(id)}/history`, options),
  reportHistoryFileText: async (id: string, path: string, options?: RequestOptions) => {
    const url = `${pbase()}/api/reports/${encodeURIComponent(id)}/history/file${queryString({ path })}`
    const res = await fetch(url, { signal: abortSignalFor(options) })
    if (!res.ok) throw await refusal(res, `无法读取历史文件 ${path}`)
    return res.text()
  },
  reportHistoryFileURL: (id: string, path: string) =>
    `${pbase()}/api/reports/${encodeURIComponent(id)}/history/file${queryString({ path })}`,
  reportHistorySnapshot: async (id: string, options?: RequestOptions): Promise<unknown> => {
    const url = `${pbase()}/api/reports/${encodeURIComponent(id)}/history/file${queryString({ path: 'snapshot.json' })}`
    const res = await fetch(url, { signal: abortSignalFor(options) })
    if (!res.ok) throw await refusal(res, '无法读取历史报告快照')
    return res.json()
  },
  reportHistoryFindings: async (id: string, options?: RequestOptions): Promise<ReportFinding[]> => {
    const url = `${pbase()}/api/reports/${encodeURIComponent(id)}/history/file${queryString({ path: 'findings.json' })}`
    const res = await fetch(url, { signal: abortSignalFor(options) })
    if (!res.ok) throw await refusal(res, '无法读取历史 findings.json')
    const body = await res.json().catch(() => null)
    return Array.isArray(body) ? (body as ReportFinding[]) : []
  },

  pocs: (params: { q?: string; severity?: string; offset?: number; limit?: number } = {}) => {
    const suffix = queryString({
      q: params.q,
      severity: params.severity,
      offset: params.offset || undefined,
      limit: params.limit || undefined,
    })
    return get<{ dir: string; pocs: Poc[]; total: number; matched: number; severities: Record<string, number> }>(
      `/api/pocs${suffix}`,
    )
  },
  importPocs: (path: string) => post<ImportResult>('/api/pocs/import', { path }),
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

export function gotoProject(id: string) {
  window.location.assign(`/p/${encodeURIComponent(id)}/`)
}
