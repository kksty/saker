export type FocusLayer = 'focus' | 'hot' | 'warm' | 'cold'
export type FocusTemperature = 'hot' | 'warm' | 'cold'

export interface FactScope {
  kind: string
  value: string
}

export interface FocusFact {
  id: string
  kind?: string
  applies_to?: FactScope
  entity_ref?: string
  tags?: string[]
  claim_form?: string
  declared_confidence?: string
  confidence_state?: string
  severity?: string
  title?: string
  summary?: string
  withdrawn?: boolean
  missing?: boolean
  temperature: FocusTemperature
  reasons: string[]
  claim_version?: number
  record_version?: number
  source_run_id?: string
  observed_at?: string
  query: string
}

export function focusScopeLabel(scope?: FactScope): string {
  if (!scope || !scope.kind || !scope.value) return ''
  return `${scope.kind}:${scope.value}`
}

export interface FocusPage {
  intent_id: string
  layer: FocusLayer
  facts: FocusFact[]
  hot: number
  warm: number
  cold: number
  index_query: string
  cold_query: string
  fact_query: string
  premises: string
  experience_query: string
  next_cursor?: string
  has_more: boolean
  total: number
  snapshot_version: { epoch: string; seq: number }
}

export interface FocusRequest {
  intent: string
  layer?: FocusLayer
  cursor?: string
  limit?: number
}

export const FOCUS_LAYERS: readonly { id: FocusLayer; label: string; hint: string }[] = [
  { id: 'focus', label: '焦点', hint: '热 + 温：本次派发的有界索引' },
  { id: 'hot', label: '热', hint: '必要前提、固定、参考' },
  { id: 'warm', label: '温', hint: '来源链、同一记录实体的跨分支观察' },
  { id: 'cold', label: '冷', hint: '未被本意图引用的其余事实，始终可检索' },
]

const REASON_LABELS: Record<string, string> = {
  required: '必要前提',
  pinned: '固定',
  reference: '参考',
  provenance: '来源链',
  same_recorded_entity: '同实体（跨分支）',
  same_recorded_scope: '同作用域（主机+路径）',
}

const STATUS_LABELS: Record<string, string> = {
  recorded: '已记录',
  withdrawn: '已撤回',
  missing: '缺失',
}

export function focusReasonLabel(reason: string): string {
  return REASON_LABELS[reason] ?? reason
}

export function focusFactState(fact: Pick<FocusFact, 'withdrawn' | 'missing'>): string {
  if (fact.missing) return 'missing'
  if (fact.withdrawn) return 'withdrawn'
  return 'recorded'
}

export function focusStatusLabel(status: string): string {
  return STATUS_LABELS[status] ?? status
}

export function focusLayerLabel(layer: string): string {
  return FOCUS_LAYERS.find((item) => item.id === layer)?.label ?? layer
}

export function focusLayerHint(layer: string): string {
  return FOCUS_LAYERS.find((item) => item.id === layer)?.hint ?? ''
}

export function focusSearchParams(request: FocusRequest): URLSearchParams {
  const params = new URLSearchParams()
  params.set('intent', request.intent)
  if (request.layer && request.layer !== 'focus') params.set('layer', request.layer)
  if (request.cursor) params.set('cursor', request.cursor)
  params.set('limit', String(request.limit ?? 50))
  return params
}

export function mergeFocusPages(previous: FocusPage | undefined, next: FocusPage): FocusPage {
  if (
    !previous ||
    previous.intent_id !== next.intent_id ||
    previous.layer !== next.layer ||
    previous.snapshot_version?.seq !== next.snapshot_version?.seq
  ) {
    return next
  }
  return { ...next, facts: [...previous.facts, ...next.facts] }
}

export function focusFactQueryHref(query: string, project: string): string {
  if (!query) return ''
  if (!project) return query
  return `/p/${encodeURIComponent(project)}${query}`
}

export function focusSnapshotLabel(page: FocusPage | undefined): string {
  if (!page) return ''
  return `快照 ${page.snapshot_version.epoch.slice(-8)} #${page.snapshot_version.seq}`
}

export function focusCounts(page: FocusPage | undefined): { hot: number; warm: number; cold: number } {
  return { hot: page?.hot ?? 0, warm: page?.warm ?? 0, cold: page?.cold ?? 0 }
}
