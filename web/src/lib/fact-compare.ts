// Helpers for the 对照 (comparison) section of the fact detail panel.
//
// The server read (GET /api/facts/{id}/compare) keeps three answers apart on
// purpose: records that explicitly name both sides (direct comparison basis),
// relations reachable only through the recorded graph (indirect), and a gap
// where neither exists. This module only turns that shape into labels and deep
// links; it never derives a relation of its own, never guesses a missing
// version or time, and never upgrades a body mention to a citation.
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

/** Badge tone for the basis. A gap is informational, not a failure verdict. */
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

/** Is this mention one record naming both sides (the only direct basis)? */
export function compareMentionNamesBoth(mention: Pick<FactCompareMention, 'targets'>): boolean {
  return mention.targets.includes('left') && mention.targets.includes('right')
}

/** Human label for which side a record names. */
export function compareMentionTargetsLabel(mention: Pick<FactCompareMention, 'targets'>): string {
  const left = mention.targets.includes('left')
  const right = mention.targets.includes('right')
  if (left && right) return '双方'
  return left ? '左侧' : '右侧'
}

/** The assertion version a record bound for one fact id, or an explicit unknown. */
export function compareMentionVersionText(mention: Pick<FactCompareMention, 'claim_versions'>, factID: string): string {
  const version = mention.claim_versions?.[factID]
  if (version && version > 0) return `引用断言 v${version}`
  return '引用断言版本未记录'
}

/**
 * Stable identity of one mention: record type + record id. A title, label or
 * prose that happens to match another record is never part of the key, so
 * same-named records stay separate rows.
 */
export function compareMentionKey(mention: Pick<FactCompareMention, 'record_type' | 'record_id'>): string {
  return `${mention.record_type}\u0000${mention.record_id}`
}

/**
 * Records whose own body is a note the reader checks against a version: the
 * commander notebook, intent notes and in-run interjections. A handoff carries
 * a note body too but is listed with the other direct references; its text is
 * still shown, without inventing an author.
 */
export function compareMentionIsNoteLike(mention: Pick<FactCompareMention, 'record_type'>): boolean {
  return mention.record_type === 'notebook' || mention.record_type === 'intent_note' || mention.record_type === 'interjection'
}

/** The recorded author of a note, or an explicit unknown. Never inferred. */
export function compareMentionAuthorText(mention: Pick<FactCompareMention, 'by'>): string {
  const by = mention.by?.trim()
  return by ? by : '作者未记录'
}

/** Display line for a note's writer: "作者：X", or the explicit "作者未记录". */
export function compareMentionAuthorLine(mention: Pick<FactCompareMention, 'by'>): string {
  const by = mention.by?.trim()
  return by ? `作者：${by}` : '作者未记录'
}

/** When a note was written (its own `at`), or an explicit unknown; never
 *  another clock such as an assertion's observed/entered time. */
export function compareMentionWrittenAtText(
  mention: Pick<FactCompareMention, 'at'>,
  format: (iso: string) => string = (iso) => iso,
): string {
  return mention.at ? format(mention.at) : '时间未记录'
}

/** The note's own revision when it keeps one (e.g. the commander notebook).
 *  This is not the assertion version the note references. */
export function compareMentionNoteVersionText(mention: Pick<FactCompareMention, 'version'>): string {
  return mention.version && mention.version > 0 ? `笔记版本 v${mention.version}` : ''
}

/** Label for a mention's body, so a note and a handoff note are not mixed up. */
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

/**
 * Where a side's effective date stands. `provided` only when the assertion
 * content exists and the read carries `times.effective_at`; otherwise the gap
 * is named ("not_provided" when the version exists without one, "unknown" when
 * the version content itself is unknown). It is never filled from observed_at,
 * entered_at or declared_at.
 */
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

/** Display text for the effective date: the recorded value, or "未提供"/"未知". */
export function compareEffectiveDateText(
  side: Pick<FactCompareSide, 'assertion' | 'times'>,
  format: (iso: string) => string = (iso) => iso,
): string {
  const state = compareEffectiveDate(side)
  if (state.kind === 'provided' && state.at) return format(state.at)
  return state.kind === 'not_provided' ? '未提供' : '未知'
}

/** "from_fact_ids、context_fact_ids" — fields are the record's own vocabulary. */
export function compareMentionFieldsText(mention: Pick<FactCompareMention, 'fields'>): string {
  return mention.fields.length > 0 ? mention.fields.join('、') : '字段未记录'
}

export function compareSideTitle(side: FactCompareSide): string {
  const version = side.claim_version_known ? `断言 v${side.claim_version}` : `断言 v${side.claim_version}（内容未知）`
  return `${side.fact_id} · ${version}`
}

/** Is the shown side an older assertion version of its fact? */
export function compareSideIsOldVersion(side: FactCompareSide): boolean {
  return side.claim_version_known && side.claim_version < side.current_claim_version
}

/**
 * Deep link to one assertion version on the fact map. `compare` makes the target
 * panel reopen the same side-by-side read, so a link taken from a comparison
 * returns to that comparison instead of the live row.
 */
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

/** Deep link to an intent on the intent map (graph hash `s:<id>`). */
export function compareIntentDeepLink(pathname: string, intentID: string): string {
  return `${pathname}?view=graph#${encodeURIComponent(`s:${intentID}`)}`
}

/** The prefixed node ids an indirect path touches, for the two graph readings. */
export function comparePathNodes(path: Pick<FactComparePath, 'nodes'>): { kind: 'fact' | 'intent' | 'goal' | 'other'; id: string }[] {
  return path.nodes.map((node) => {
    if (node.startsWith('fact:')) return { kind: 'fact' as const, id: node.slice(5) }
    if (node.startsWith('intent:')) return { kind: 'intent' as const, id: node.slice(7) }
    if (node.startsWith('goal:')) return { kind: 'goal' as const, id: node.slice(5) }
    return { kind: 'other' as const, id: node }
  })
}

export function comparePathLabel(path: Pick<FactComparePath, 'nodes'>): string {
  return path.nodes.join(' → ')
}

/** How a kept original can be checked in this read. It is not a verdict. */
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

/** The unknown list a side shows, times included: unknown stays unknown. */
export function compareSideUnknownLines(side: FactCompareSide): string[] {
  return [...(side.times.unknown ?? []), ...(side.unknown ?? [])]
}

/** Direct-reference groups in display order: shared first, then one-sided. */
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

/** True when no record names both sides, and the read says so explicitly. */
export function compareHasSharedReference(direct: Pick<FactCompareDirect, 'shared_count' | 'shared'>): boolean {
  return direct.shared_count > 0 || direct.shared.length > 0
}

/** Evidence rows that a reader must not treat as a verified original. */
export function compareEvidenceNeedsAttention(evidence: Pick<FactCompareEvidence, 'digest_status' | 'found' | 'attribution'>): boolean {
  if (!evidence.found) return true
  if (evidence.attribution === 'unattributed') return true
  return evidence.digest_status !== 'verified' && evidence.digest_status !== 'not_checked'
}

/** True when this read kept an original whose digest was not re-checked. */
export function compareEvidenceNotChecked(evidence: Pick<FactCompareEvidence, 'digest_status'>): boolean {
  return evidence.digest_status === 'not_checked'
}
