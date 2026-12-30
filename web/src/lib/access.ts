import type {
  AccessAuditRecord,
  AccessCreateInput,
  AccessEntry,
  AccessHeaderMaterial,
  AccessSharing,
} from './types.ts'

export function canOperateBrowser(entry: AccessEntry): boolean {
  return entry.kind === 'browser' && entry.lease?.state === 'held' && entry.lease.owner === 'operator' && !entry.lease.run_id && !entry.lease.busy
}

export function browserOccupancyLabel(entry: AccessEntry): string {
  if (!entry.lease) return '空闲'
  if (entry.lease.busy) return '操作进行中'
  if (entry.lease.state === 'recovery') return '待确认恢复'
  return entry.lease.owner === 'operator' ? '操作员占用' : '执行者占用'
}

const ACCESS_KIND_LABEL: Record<string, string> = {
  browser: '浏览器现场',
  state: '登录状态文件',
  request: '已认证请求',
  headers: '多 Header 凭据',
}

export function accessKindLabel(kind: string): string {
  return ACCESS_KIND_LABEL[kind] ?? (kind || '未知材料')
}

const SHARING_MODE_LABEL: Record<string, string> = {
  project: '本项目执行者',
  intents: '指定意图',
  operator: '仅操作员',
}

export function accessSharingModeLabel(mode?: string): string {
  const value = mode?.trim() ?? ''
  if (!value) return '未声明'
  return SHARING_MODE_LABEL[value] ?? value
}

export function accessSharingLabel(entry: Pick<AccessEntry, 'sharing'>): string {
  const sharing = entry.sharing
  if (!sharing) return '未声明'
  const base = accessSharingModeLabel(sharing.mode)
  if (sharing.mode !== 'intents') return base
  const intents = (sharing.intents ?? []).map((id) => id.trim()).filter(Boolean)
  return intents.length ? `${base}（${intents.join('、')}）` : base
}

export function accessPathScopeLabel(prefixes?: string[]): string {
  const paths = (prefixes ?? []).map((prefix) => prefix.trim()).filter(Boolean)
  return paths.length ? paths.join('、') : '全部路径'
}

export function accessHeaderSummary(entry: Pick<AccessEntry, 'header_count' | 'sharing' | 'path_prefixes'>): string {
  return `${entry.header_count ?? 0} 个 Header · ${accessSharingLabel(entry)} · 路径 ${accessPathScopeLabel(entry.path_prefixes)}`
}

export function accessMaterialVersionLabel(sha?: string): string {
  const value = sha?.trim() ?? ''
  return value ? `sha256 ${value.slice(0, 12)}` : '摘要未记录'
}

const AUDIT_EVENT_LABEL: Record<string, string> = {
  use_issued: '已发放',
  use_denied: '已拒绝',
  access_deleted: '已删除',
}

export function accessAuditEventLabel(event?: string): string {
  const value = event?.trim() ?? ''
  return AUDIT_EVENT_LABEL[value] ?? (value || '未记录事件')
}

export function accessAuditTarget(record: Pick<AccessAuditRecord, 'target_origin' | 'target_path'>): string {
  const origin = record.target_origin?.trim() ?? ''
  const path = record.target_path?.trim() ?? ''
  if (!origin && !path) return '目标未记录'
  return `${origin}${path || '/'}`
}

export const MAX_HEADER_COUNT = 64
export const MAX_PATH_PREFIX_COUNT = 32
export const MAX_SHARING_INTENT_COUNT = 64

export type HeaderSharingMode = 'project' | 'intents' | 'operator'

export interface AccessHeaderRow {
  name: string
  value: string
}

export interface HeadersCredentialDraft {
  name: string
  origin: string
  pathPrefixes: string
  sharing: HeaderSharingMode
  intents: string
  headers: AccessHeaderRow[]
}

export type HeaderCredentialField = 'name' | 'origin' | 'path_prefixes' | 'sharing' | 'intents' | 'headers'

export interface HeaderCredentialProblem {
  field: HeaderCredentialField
  message: string
}

export type HeadersCredentialPayload = AccessCreateInput & {
  kind: 'headers'
  origin: string
  path_prefixes: string[]
  sharing: AccessSharing
  material: AccessHeaderMaterial
}

export type HeadersCredentialBuild =
  | { ok: true; payload: HeadersCredentialPayload }
  | { ok: false; problems: HeaderCredentialProblem[] }

const HEADER_NAME_PATTERN = /^[!#$%&'*+\-.^_`|~0-9A-Za-z]+$/
const HEADER_VALUE_FORBIDDEN = /[\x00-\x08\x0A-\x1F\x7F]/
const CONTROLLED_HEADERS = new Set([
  'host', 'content-length', 'transfer-encoding', 'connection', 'keep-alive', 'proxy-connection',
  'upgrade', 'te', 'trailer', 'expect',
])
const HEADER_NAME_EXAMPLE = "只能使用字母、数字和 !#$%&'*+-.^_`|~"

export function emptyAccessHeaderRow(): AccessHeaderRow {
  return { name: '', value: '' }
}

export function emptyHeadersCredentialDraft(): HeadersCredentialDraft {
  return {
    name: '',
    origin: '',
    pathPrefixes: '',
    sharing: 'project',
    intents: '',
    headers: [emptyAccessHeaderRow()],
  }
}

export function addHeaderRow(rows: AccessHeaderRow[]): AccessHeaderRow[] {
  return [...rows, emptyAccessHeaderRow()]
}

export function removeHeaderRow(rows: AccessHeaderRow[], index: number): AccessHeaderRow[] {
  return rows.filter((_, current) => current !== index)
}

function splitList(raw: string): string[] {
  return raw.split(/[\n,]+/).map((value) => value.trim()).filter(Boolean)
}

function uniqueList(raw: string): string[] {
  const seen = new Set<string>()
  const out: string[] = []
  for (const item of splitList(raw)) {
    if (seen.has(item)) continue
    seen.add(item)
    out.push(item)
  }
  return out
}

export function parsePathPrefixes(raw: string): string[] {
  return uniqueList(raw)
}

export function parseSharingIntents(raw: string): string[] {
  return uniqueList(raw)
}

function originProblem(raw: string): string | null {
  if (!raw) return '请填写 origin（例如 https://app.example）'
  if (/\s/.test(raw)) return 'origin 不能包含空白字符'
  if (raw.includes('?') || raw.includes('#') || raw.includes('\\')) {
    return 'origin 只接受 scheme://host[:port]，路径范围请填 path_prefixes'
  }
  if (raw.includes('@')) return 'origin 不能包含用户名或密码'
  let parsed: URL
  try {
    parsed = new URL(raw)
  } catch {
    return 'origin 必须是合法的 HTTP(S) 地址'
  }
  if (parsed.protocol !== 'http:' && parsed.protocol !== 'https:') return 'origin 必须以 http:// 或 https:// 开头'
  if (!parsed.hostname) return 'origin 缺少主机名'
  if (parsed.username || parsed.password) return 'origin 不能包含用户名或密码'
  if (parsed.pathname !== '' && parsed.pathname !== '/') {
    return 'origin 只接受 scheme://host[:port]，路径范围请填 path_prefixes'
  }
  if (parsed.search || parsed.hash) return 'origin 不能包含查询或片段'
  return null
}

function normalizedOrigin(raw: string): string {
  const parsed = new URL(raw)
  return parsed.origin
}

function pathPrefixProblem(prefix: string): string | null {
  if (!prefix.startsWith('/')) return '必须以 / 开头'
  if (/[?#\\]/.test(prefix)) return '不能包含查询（?）、片段（#）或反斜杠'
  if (/[\r\n\x00]/.test(prefix)) return '不能包含控制字符'
  return null
}

function intentProblem(intent: string): string | null {
  if (intent.length > 160) return '意图 ID 不能超过 160 字符'
  if (/[\s\u0000-\u001F\u007F-\u009F]/u.test(intent)) return '意图 ID 不能包含空白或控制字符'
  return null
}

function collectHeaderProblems(rows: AccessHeaderRow[], problems: HeaderCredentialProblem[]): AccessHeaderRow[] {
  const kept = rows.filter((row) => row.name.trim() !== '' || row.value !== '')
  if (kept.length === 0) {
    problems.push({ field: 'headers', message: '至少填写一个 Header' })
    return []
  }
  if (kept.length > MAX_HEADER_COUNT) {
    problems.push({ field: 'headers', message: `最多 ${MAX_HEADER_COUNT} 个 Header` })
  }
  return kept.map((row, index) => {
    const label = `第 ${index + 1} 个 Header`
    const name = row.name.trim()
    if (!name) {
      problems.push({ field: 'headers', message: `${label}缺少名称` })
    } else if (!HEADER_NAME_PATTERN.test(name)) {
      problems.push({ field: 'headers', message: `${label}名称无效：${HEADER_NAME_EXAMPLE}` })
    } else if (CONTROLLED_HEADERS.has(name.toLowerCase())) {
      problems.push({ field: 'headers', message: `${label}是传输层受控字段，不能存入凭据：${name}` })
    }
    if (HEADER_VALUE_FORBIDDEN.test(row.value)) {
      problems.push({ field: 'headers', message: `${label}值包含换行、NUL 或其他控制字符` })
    }
    return { name, value: row.value }
  })
}

export function buildHeadersCredential(draft: HeadersCredentialDraft): HeadersCredentialBuild {
  const problems: HeaderCredentialProblem[] = []
  const name = draft.name.trim()
  if ([...name].length > 100) problems.push({ field: 'name', message: '名称不能超过 100 字' })
  if (/[\r\n\x00]/.test(name)) problems.push({ field: 'name', message: '名称不能包含换行或 NUL' })

  const origin = draft.origin.trim()
  const originIssue = originProblem(origin)
  if (originIssue) problems.push({ field: 'origin', message: originIssue })

  const prefixes = parsePathPrefixes(draft.pathPrefixes)
  if (prefixes.length > MAX_PATH_PREFIX_COUNT) {
    problems.push({ field: 'path_prefixes', message: `path_prefixes 最多 ${MAX_PATH_PREFIX_COUNT} 项` })
  }
  for (const prefix of prefixes) {
    const issue = pathPrefixProblem(prefix)
    if (issue) problems.push({ field: 'path_prefixes', message: `路径前缀「${prefix}」${issue}` })
  }

  const sharing = draft.sharing
  if (sharing !== 'project' && sharing !== 'intents' && sharing !== 'operator') {
    problems.push({ field: 'sharing', message: '共享模式只能是 project、intents 或 operator' })
  }
  const intents = parseSharingIntents(draft.intents)
  if (sharing === 'intents') {
    if (intents.length === 0) {
      problems.push({ field: 'intents', message: '共享模式为指定意图时，至少填写一个意图 ID' })
    } else if (intents.length > MAX_SHARING_INTENT_COUNT) {
      problems.push({ field: 'intents', message: `共享意图最多 ${MAX_SHARING_INTENT_COUNT} 个` })
    }
    for (const intent of intents) {
      const issue = intentProblem(intent)
      if (issue) problems.push({ field: 'intents', message: `意图 ID「${intent}」${issue}` })
    }
  }

  const headers = collectHeaderProblems(draft.headers, problems)
  if (problems.length > 0) return { ok: false, problems }

  const payload: HeadersCredentialPayload = {
    kind: 'headers',
    origin: normalizedOrigin(origin),
    path_prefixes: prefixes,
    sharing: sharing === 'intents' ? { mode: 'intents', intents } : { mode: sharing },
    material: { schema_version: 1, headers },
  }
  if (name) payload.name = name
  return { ok: true, payload }
}
