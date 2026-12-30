export type ReadingView = 'originals' | 'judgments'

export type ReadingCategory = 'task' | 'constraints' | 'authorization' | 'intent' | 'original' | 'judgment' | 'correction'

export type ReadingShownState = 'shown' | 'not_shown_in_session' | 'unknown' | 'not_applicable'

export interface ReadingMaterial {
  id: string
  key?: string
  category: ReadingCategory
  title: string
  source: string
  version: string
  order: number
  text?: string
  state: string
  state_note?: string
  author?: string
  at?: string
  cited_by?: string[]
  cited_facts?: string[]
  fact_id?: string
  evidence_id?: string
  digest?: string
  origin_uri?: string
  verified?: boolean
  truncated?: boolean
  shown_state: ReadingShownState
  first_shown_at?: string
  shown_order?: number
}

export interface ReadingSelection {
  seq: number
  kind: string
  view?: ReadingView
  material_ids?: string[]
  at: string
}

export interface ReadingDisplay {
  seq: number
  material_id: string
  title?: string
  category: ReadingCategory
  version: string
  order: number
  shown_at: string
  trigger: string
}

export interface ReadingCitation {
  material_id: string
  category: ReadingCategory
  version: string
  order: number
  source: string
}

export interface ReadingJudgment {
  id: string
  author: string
  kind: 'first' | 'revise' | string
  text: string
  reason?: string
  supersedes?: string
  based_on?: string[]
  citations: ReadingCitation[]
  citations_note?: string
  saved_at: string
}

export interface ReadingJudgmentGroup {
  author: string
  judgments: ReadingMaterial[]
}

export interface ReadingSharedOriginal {
  material_id: string
  source: string
  version: string
  cited_by: string[]
  cited_facts: string[]
  citation_count: number
  citation_note: string
}

export interface ReadingDelivery {
  order: number
  ioa_message_id?: string
  message_id: string
  event_id?: string
  from?: string
  to?: string
  kind?: string
  content_type?: string
  sent_at?: string
  first_seen_at: string
  text?: string
  receipt: string
  body_shown: string
  note?: string
}

export interface ReadingUnknown {
  key: string
  note: string
}

export interface ReadingSessionMeta {
  schema_version: number
  id: string
  reader: string
  recipient?: string
  intent_id?: string
  fact_ids?: string[]
  created_at: string
  updated_at: string
  view?: ReadingView
  history_missing: boolean
  history_note?: string
  notes?: string[]
}

export interface ReadingSessionResponse {
  schema_version: number
  session: ReadingSessionMeta
  view: ReadingView | ''
  materials: ReadingMaterial[]
  deferred_judgment_count: number
  judgment_groups: ReadingJudgmentGroup[]
  shared_originals: ReadingSharedOriginal[]
  saved_judgments: ReadingJudgment[]
  first_judgment_state: 'unknown' | 'saved' | string
  current_judgment?: ReadingJudgment
  selections: ReadingSelection[]
  displays: ReadingDisplay[]
  deliveries: ReadingDelivery[]
  delivery_state?: string
  delivery_note?: string
  prior_displays: string
  blind_read: { claimed: boolean; state: string; note: string }
  unknowns: ReadingUnknown[]
}

export interface ReadingStatus {
  enabled: boolean
  trial: boolean
  operator_only: boolean
  agent_surface: boolean
  auto_enter: boolean
  store?: string
  note: string
  trial_switch_env?: string
  trial_switch_note?: string
}

export interface ReadingStartInput {
  intent_id?: string
  fact_ids?: string[]
  reader?: string
  recipient?: string
  view?: ReadingView
  resume?: boolean
  history_note?: string
}

export interface ReadingJudgmentInput {
  text: string
  reason?: string
  based_on?: string[]
}

export interface ReadingMaterialsResponse {
  requested_facts: string[]
  facts: string[]
  materials: ReadingMaterial[]
  judgment_groups: ReadingJudgmentGroup[]
  shared_originals: ReadingSharedOriginal[]
  note: string
}

export const readingViews: { id: ReadingView; label: string; hint: string }[] = [
  {
    id: 'originals',
    label: '先看原件',
    hint: '展示项目原文、内置约束、授权边界、本轮意图与验收、选定原件与来源；暂缓他人总结、意见或笔记。',
  },
  {
    id: 'judgments',
    label: '查看已有判断',
    hint: '展示已有记录与来源；共同原件只列一次，各方判断分别保留，结论分歧不合并。',
  },
]

export const readingCategoryLabels: Record<ReadingCategory, string> = {
  task: '项目原文',
  constraints: '内置约束',
  authorization: '授权边界',
  intent: '本轮意图与验收',
  original: '选定原件与来源',
  judgment: '已有判断',
  correction: '账本更正',
}

export function readingCategoryLabel(category: string): string {
  return readingCategoryLabels[category as ReadingCategory] ?? category
}

export function readingViewLabel(view: string | undefined): string {
  return readingViews.find(item => item.id === view)?.label ?? '尚未选择阅读操作'
}

export function readingBase(): string {
  if (typeof window === 'undefined') return ''
  const match = /^\/p\/([^/]+)/.exec(window.location.pathname)
  if (!match) return ''
  let id = match[1]
  try {
    id = decodeURIComponent(id)
  } catch {
    // keep the raw path segment when decoding fails
  }
  return `/p/${encodeURIComponent(id)}`
}

export class ReadingError extends Error {
  status: number
  code?: string
  constructor(status: number, message: string, code?: string) {
    super(message)
    this.status = status
    this.code = code
  }
}

export function readingErrorText(error: unknown): string {
  if (error instanceof ReadingError) {
    switch (error.code) {
      case 'reading_trial_disabled': return '独立阅读试验未启用（SAKER_READING_TRIAL=0）'
      case 'reading_session_not_found': return '阅读记录不存在或已清理；可新建一次阅读记录。'
      case 'reading_judgment_exists': return error.message || '已有首次判断；改变判断请使用「改变判断」并填写理由。'
      case 'reading_judgment_missing': return error.message || '还没有可改判的首次判断。'
      case 'reading_reason_required': return '改判必须填写改判理由。'
      default: return error.message || `HTTP ${error.status}`
    }
  }
  return error instanceof Error ? error.message : String(error)
}

async function readingRequest<T>(method: string, path: string, body?: unknown, signal?: AbortSignal): Promise<T> {
  const res = await fetch(`${readingBase()}/api/reading${path}`, {
    method,
    signal,
    cache: 'no-store',
    headers: body === undefined ? undefined : { 'Content-Type': 'application/json' },
    body: body === undefined ? undefined : JSON.stringify(body),
  })
  const text = await res.text()
  let payload: unknown = null
  if (text) {
    try {
      payload = JSON.parse(text)
    } catch {
      payload = text
    }
  }
  if (!res.ok) {
    const obj = payload && typeof payload === 'object' ? payload as { error?: unknown; code?: unknown } : {}
    const message = typeof obj.error === 'string' ? obj.error : `HTTP ${res.status}`
    const code = typeof obj.code === 'string' ? obj.code : undefined
    throw new ReadingError(res.status, message, code)
  }
  return payload as T
}

export function readingStatus(signal?: AbortSignal): Promise<ReadingStatus> {
  return readingRequest<ReadingStatus>('GET', '/status', undefined, signal)
}

export function startReadingSession(input: ReadingStartInput, signal?: AbortSignal): Promise<ReadingSessionResponse> {
  return readingRequest<ReadingSessionResponse>('POST', '/sessions', input, signal)
}

export function getReadingSession(id: string, signal?: AbortSignal): Promise<ReadingSessionResponse> {
  return readingRequest<ReadingSessionResponse>('GET', `/sessions/${encodeURIComponent(id)}`, undefined, signal)
}

export function revealReadingSession(
  id: string,
  body: { view?: ReadingView; material_ids?: string[] },
  signal?: AbortSignal,
): Promise<ReadingSessionResponse> {
  return readingRequest<ReadingSessionResponse>('POST', `/sessions/${encodeURIComponent(id)}/reveal`, body, signal)
}

export function saveReadingJudgment(id: string, body: ReadingJudgmentInput, signal?: AbortSignal): Promise<ReadingSessionResponse> {
  return readingRequest<ReadingSessionResponse>('POST', `/sessions/${encodeURIComponent(id)}/judgment`, body, signal)
}

export function reviseReadingJudgment(id: string, body: ReadingJudgmentInput, signal?: AbortSignal): Promise<ReadingSessionResponse> {
  return readingRequest<ReadingSessionResponse>('POST', `/sessions/${encodeURIComponent(id)}/revise`, body, signal)
}

export function readingMaterials(facts: string | string[], signal?: AbortSignal): Promise<ReadingMaterialsResponse> {
  const ids = Array.isArray(facts) ? facts : [facts]
  const search = ids.map(id => `fact=${encodeURIComponent(id)}`).join('&')
  return readingRequest<ReadingMaterialsResponse>('GET', `/materials?${search}`, undefined, signal)
}

export function nonJudgmentMaterials(view: ReadingSessionResponse): ReadingMaterial[] {
  return view.materials.filter(material => material.category !== 'judgment')
}

export function deferredJudgmentHint(view: ReadingSessionResponse): string | undefined {
  if (view.view !== 'originals' || view.deferred_judgment_count <= 0) return undefined
  return `已有判断、意见与笔记 ${view.deferred_judgment_count} 条暂缓展示；可切换到「查看已有判断」或按需展开。`
}

export function judgmentMode(view: ReadingSessionResponse): 'first' | 'revise' {
  return view.first_judgment_state === 'saved' && view.saved_judgments.length > 0 ? 'revise' : 'first'
}

export function validateJudgmentDraft(
  draft: { text: string; reason: string },
  mode: 'first' | 'revise',
  currentText = '',
): string | undefined {
  const text = draft.text.trim()
  if (!text) return '判断正文不能为空'
  if (mode === 'revise') {
    if (!draft.reason.trim()) return '改判必须填写改判理由'
    if (currentText && text === currentText) return '改判正文与当前判断相同；如只是补充理由，请在新的判断正文中说明'
  }
  return undefined
}

export function parseBasedOn(raw: string): string[] {
  const out: string[] = []
  for (const part of raw.split(/[\s,，;；]+/)) {
    const value = part.trim()
    if (value && !out.includes(value)) out.push(value)
  }
  return out
}

export function displayTriggerLabel(trigger: string): string {
  switch (trigger) {
    case 'reveal': return '切换阅读操作时展示'
    case 'expand': return '主动展开时展示'
    case 'refresh': return '刷新时展示（更正/新判断）'
    default: return trigger || '展示'
  }
}

export function deliveryBodyStateLabel(state: string): string {
  switch (state) {
    case 'unknown': return '未知（不能证明正文已展示给模型）'
    case 'shown': return '已展示'
    case 'not_shown': return '未展示'
    default: return state || '未知'
  }
}

export function materialStateLabel(state: string): string {
  switch (state) {
    case 'visible': return '可见'
    case 'missing': return '缺失'
    case 'unavailable': return '不可读（未内联）'
    case 'withdrawn': return '已撤回'
    case 'superseded': return '已被更正（历史）'
    case 'not_applicable': return '不适用'
    default: return state
  }
}

export function sharedOriginalSummary(original: ReadingSharedOriginal): string {
  const authors = original.cited_by.length ? original.cited_by.join('、') : '未记录'
  return `共同原件只列一次；引用它的判断来自：${authors}（${original.citation_count} 条引用）。引用次数不代表可信度或票数。`
}
