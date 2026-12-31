import type {
  FactCompareBasis,
  FactCompareDigestStatus,
  FactCompareDirect,
  FactCompareEvidence,
  FactCompareMention,
  FactComparePath,
  FactCompareSide,
} from './types.ts'

const RECORD_TYPE_LABELS: Record<string, string> = {
  intent: '意图',
  intent_note: '意图笔记',
  notebook: '指挥官笔记',
  interjection: '运行中投递的消息',
  handoff: '执行者交接',
  goal: '目标完成回执',
  run: '运行冻结输入',
  playbook: '战场知识',
  playbook_confirmation: '打法确认回执',
  review: '核验记录',
  fact_premise: '显式推导前提',
}

export function compareRecordTypeLabel(type: string): string {
  return RECORD_TYPE_LABELS[type] ?? type
}

export function compareBasisLabel(basis: FactCompareBasis): string {
  switch (basis) {
    case 'direct_shared_reference':
      return '有直接对照依据'
    case 'same_fact_versions':
      return '同一事实的断言对照'
    case 'indirect_only':
      return '只有间接关联'
    case 'no_shared_reference':
      return '没有共同引用'
  }
}

export function compareBasisTone(basis: FactCompareBasis): 'warning' | 'muted' | 'primary' {
  switch (basis) {
    case 'direct_shared_reference':
      return 'primary'
    case 'same_fact_versions':
      return 'primary'
    case 'indirect_only':
      return 'warning'
    case 'no_shared_reference':
      return 'muted'
  }
}

export function compareMentionNamesBoth(mention: Pick<FactCompareMention, 'targets'>): boolean {
  return mention.targets.includes('left') && mention.targets.includes('right')
}

export function compareMentionTargetsLabel(mention: Pick<FactCompareMention, 'targets'>): string {
  const left = mention.targets.includes('left')
  const right = mention.targets.includes('right')
  if (left && right) return '双方'
  return left ? '左侧' : '右侧'
}

export function compareMentionVersionText(mention: Pick<FactCompareMention, 'claim_versions'>, factID: string): string {
  const version = mention.claim_versions?.[factID]
  if (version && version > 0) return `引用断言 v${version}`
  return '引用断言版本未记录'
}

export function compareMentionKey(mention: Pick<FactCompareMention, 'record_type' | 'record_id'>): string {
  return `${mention.record_type}\u0000${mention.record_id}`
}

export function compareMentionIsNoteLike(mention: Pick<FactCompareMention, 'record_type'>): boolean {
  return mention.record_type === 'notebook' || mention.record_type === 'intent_note' || mention.record_type === 'interjection'
}

export function compareMentionAuthorText(mention: Pick<FactCompareMention, 'by'>): string {
  const by = mention.by?.trim()
  return by ? by : '作者未记录'
}

export function compareMentionAuthorLine(mention: Pick<FactCompareMention, 'by'>): string {
  const by = mention.by?.trim()
  return by ? `作者：${by}` : '作者未记录'
}

export function compareMentionWrittenAtText(
  mention: Pick<FactCompareMention, 'at'>,
  format: (iso: string) => string = (iso) => iso,
): string {
  return mention.at ? format(mention.at) : '时间未记录'
}

export function compareMentionNoteVersionText(mention: Pick<FactCompareMention, 'version'>): string {
  return mention.version && mention.version > 0 ? `笔记版本 v${mention.version}` : ''
}

export function compareMentionTextLabel(type: string): string {
  switch (type) {
    case 'notebook':
    case 'intent_note':
      return '笔记正文'
    case 'interjection':
      return '消息正文'
    case 'handoff':
      return '交接说明'
    default:
      return '正文'
  }
}

export interface CompareEffectiveDate {
  kind: 'provided' | 'not_provided' | 'unknown'
  at?: string
}

export function compareEffectiveDate(side: Pick<FactCompareSide, 'assertion' | 'times'>): CompareEffectiveDate {
  if (!side.assertion || side.assertion.withheld) return { kind: 'unknown' }
  const at = side.times?.effective_at
  if (at) return { kind: 'provided', at }
  return { kind: 'not_provided' }
}

export function compareEffectiveDateText(
  side: Pick<FactCompareSide, 'assertion' | 'times'>,
  format: (iso: string) => string = (iso) => iso,
): string {
  const state = compareEffectiveDate(side)
  if (state.kind === 'provided' && state.at) return format(state.at)
  return state.kind === 'not_provided' ? '未提供' : '未知'
}

export function compareMentionFieldsText(mention: Pick<FactCompareMention, 'fields'>): string {
  return mention.fields.length > 0 ? mention.fields.join('、') : '字段未记录'
}

export function compareSideTitle(side: FactCompareSide): string {
  const version = side.claim_version_known ? `断言 v${side.claim_version}` : `断言 v${side.claim_version}（内容未知）`
  return `${side.fact_id} · ${version}`
}

export function compareSideIsOldVersion(side: FactCompareSide): boolean {
  return side.claim_version_known && side.claim_version < side.current_claim_version
}

export function compareFactDeepLink(
  pathname: string,
  side: Pick<FactCompareSide, 'fact_id' | 'claim_version'>,
  other?: Pick<FactCompareSide, 'fact_id' | 'claim_version'>,
): string {
  const params = new URLSearchParams()
  params.set('view', 'graph')
  params.set('fact', side.fact_id)
  if (side.claim_version > 0) params.set('claim', String(side.claim_version))
  if (other) {
    params.set('compare', other.fact_id)
    if (other.claim_version > 0) params.set('compare_claim', String(other.claim_version))
  }
  return `${pathname}?${params.toString()}`
}

export function compareIntentDeepLink(pathname: string, intentID: string): string {
  return `${pathname}?view=graph#${encodeURIComponent(`s:${intentID}`)}`
}

export function comparePathNodes(path: Pick<FactComparePath, 'nodes'>): { kind: 'fact' | 'intent' | 'goal' | 'other'; id: string }[] {
  return path.nodes.map((node) => {
    if (node.startsWith('fact:')) return { kind: 'fact' as const, id: node.slice(5) }
    if (node.startsWith('intent:')) return { kind: 'intent' as const, id: node.slice(7) }
    if (node.startsWith('goal:')) return { kind: 'goal' as const, id: node.slice(5) }
    return { kind: 'other' as const, id: node }
  })
}

export function comparePathLabel(path: Pick<FactComparePath, 'nodes' | 'node_claim_versions'>): string {
  return path.nodes.map((node, index) => {
    const version = path.node_claim_versions?.[index]
    return version ? `${node}@v${version}` : node
  }).join(' → ')
}

export function compareEvidenceStatusLabel(status: FactCompareDigestStatus): string {
  switch (status) {
    case 'verified':
      return '摘要校验通过'
    case 'mismatch':
      return '摘要不符'
    case 'missing':
      return '文件已不存在'
    case 'corrupt':
      return '保全副本损坏'
    case 'outside':
      return '路径越界'
    case 'no_digest':
      return '未登记摘要'
    case 'not_checked':
      return '本次未校验'
    case 'no_row':
      return '账本无原件行'
    case 'error':
      return '校验失败'
  }
}

export function compareEvidenceTone(status: FactCompareDigestStatus): 'success' | 'warning' | 'muted' | 'primary' {
  switch (status) {
    case 'verified':
      return 'success'
    case 'mismatch':
    case 'missing':
    case 'corrupt':
    case 'outside':
    case 'no_row':
      return 'warning'
    default:
      return 'muted'
  }
}

export function compareSideUnknownLines(side: FactCompareSide): string[] {
  return [...(side.times.unknown ?? []), ...(side.unknown ?? [])]
}

export function compareDirectGroups(direct: FactCompareDirect): { key: 'shared' | 'left' | 'right'; label: string; note: string; rows: FactCompareMention[] }[] {
  return [
    {
      key: 'shared',
      label: '同时引用双方（直接对照依据）',
      note: '只有这些记录可以支持「双方对照」；每条记录的字段与引用版本可见。',
      rows: direct.shared,
    },
    { key: 'left', label: '只引用左侧', note: '单侧引用，不能作为双方对照的依据。', rows: direct.left_only },
    { key: 'right', label: '只引用右侧', note: '单侧引用，不能作为双方对照的依据。', rows: direct.right_only },
  ]
}

export function compareReferenceGroups(direct: FactCompareDirect): ReturnType<typeof compareDirectGroups> {
  return compareDirectGroups(direct).map((group) => ({
    ...group,
    rows: group.rows.filter((row) => row.record_type !== 'fact_premise'),
  }))
}

export function comparePremiseMentions(direct: FactCompareDirect): FactCompareMention[] {
  const seen = new Set<string>()
  const rows: FactCompareMention[] = []
  for (const mention of [...(direct.shared ?? []), ...(direct.left_only ?? []), ...(direct.right_only ?? [])]) {
    if (!mention || mention.record_type !== 'fact_premise') continue
    const key = compareMentionKey(mention)
    if (seen.has(key)) continue
    seen.add(key)
    rows.push(mention)
  }
  return rows
}

export interface ComparePremiseItem {
  fact_id: string
  claim_version?: number
  version_label: string
}

export function comparePremiseItems(mention: Pick<FactCompareMention, 'claim_versions'>): ComparePremiseItem[] {
  return Object.entries(mention.claim_versions ?? {})
    .sort(([a], [b]) => a.localeCompare(b))
    .map(([fact_id, version]) => ({
      fact_id,
      claim_version: version && version > 0 ? version : undefined,
      version_label: version && version > 0 ? `${fact_id}@v${version}` : `${fact_id}@v?（版本未记录）`,
    }))
}

export function comparePremiseOwnerLabel(
  mention: Pick<FactCompareMention, 'record_id'>,
  leftID: string,
  rightID: string,
): string {
  const id = mention.record_id
  if (id === leftID && id === rightID) return `事实 ${id}（双方）`
  if (id === leftID) return `左（${id}）`
  if (id === rightID) return `右（${id}）`
  return `事实 ${id}`
}

export type ComparePathEdgeKind =
  | 'fact_premise'
  | 'intent_premise'
  | 'produces'
  | 'reference'
  | 'pin'
  | 'supports'
  | 'host'
  | 'brief'
  | 'goal'
  | 'delegation'
  | 'other'

export function comparePathEdgeKind(edge: Pick<FactComparePath['edges'][number], 'source' | 'target' | 'kind'>): ComparePathEdgeKind {
  switch (edge.kind) {
    case 'premise':
      return edge.source.startsWith('fact:') && edge.target.startsWith('fact:') ? 'fact_premise' : 'intent_premise'
    case 'produces':
    case 'intent':
      return 'produces'
    case 'reference':
    case 'pin':
    case 'supports':
    case 'host':
    case 'brief':
    case 'goal':
    case 'delegation':
      return edge.kind
    default:
      return 'other'
  }
}

export function comparePathEdgeLabel(edge: Pick<FactComparePath['edges'][number], 'source' | 'target' | 'kind'>): string {
  switch (comparePathEdgeKind(edge)) {
    case 'fact_premise':
      return '推导前提'
    case 'intent_premise':
      return '意图前提'
    case 'produces':
      return '意图产出'
    case 'reference':
      return '引用'
    case 'pin':
      return '固定'
    case 'supports':
      return '支持目标'
    case 'host':
      return '宿主机'
    case 'brief':
      return '任务文档'
    case 'goal':
      return '目标证据'
    case 'delegation':
      return '委派'
    default:
      return edge.kind || '关联'
  }
}

export function compareHasSharedReference(direct: Pick<FactCompareDirect, 'shared_count' | 'shared'>): boolean {
  return direct.shared_count > 0 || direct.shared.length > 0
}

export function compareEvidenceNeedsAttention(evidence: Pick<FactCompareEvidence, 'digest_status' | 'found' | 'attribution'>): boolean {
  if (!evidence.found) return true
  if (evidence.attribution === 'unattributed') return true
  return evidence.digest_status !== 'verified' && evidence.digest_status !== 'not_checked'
}

export function compareEvidenceNotChecked(evidence: Pick<FactCompareEvidence, 'digest_status'>): boolean {
  return evidence.digest_status === 'not_checked'
}
