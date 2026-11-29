// Display helpers for the B (stigmergy) ledger. Pure functions so the page and
// the node tests share one vocabulary; they never decide whether an assertion
// is true, only how the ledger's own state is labelled.

const INTENT_STATUS: Record<string, string> = {
  pending: '待认领',
  claimed: '已认领',
  running: '运行中',
  waiting: '等待中',
  reviewing: '复核中',
  done: '已完成',
  failed: '失败',
  review_failed: '复核未通过',
  parked: '已停放',
}

export function swarmStatusLabel(status: string): string {
  return INTENT_STATUS[status] ?? status ?? '未知'
}

export function swarmStatusTone(status: string): 'success' | 'warning' | 'caution' | 'muted' {
  switch (status) {
    case 'claimed':
    case 'running':
    case 'waiting':
    case 'reviewing':
      return 'warning'
    case 'done':
      return 'success'
    case 'failed':
    case 'review_failed':
      return 'caution'
    default:
      return 'muted'
  }
}

const SOURCE_KIND: Record<string, string> = {
  fact: '事实/线索',
  evidence: '证据',
  document: '项目文档',
}

export function swarmSourceKindLabel(kind: string): string {
  return SOURCE_KIND[kind] ?? kind
}

const ROLE: Record<string, string> = {
  basis: '登记来源',
  premise: '必要前提',
  reference: '参考',
  pinned: '置顶参考',
}

export function swarmRoleLabel(role: string): string {
  return ROLE[role] ?? role
}

const REASON: Record<string, string> = {
  shared_premise: '共同必要前提',
  shared_entity: '同一实体',
  subscribed_intent: '显式订阅',
  subscribed_by: '对方订阅了本意图',
}

export function swarmReasonLabel(reason: string): string {
  return REASON[reason] ?? reason
}

/** A review label is authoritative backend text. The tone only says how much
 *  weight the console gives it; "已核验" is never inferred from a status number
 *  on the client. */
export function swarmReviewTone(label: string | undefined): 'success' | 'warning' | 'muted' {
  if (label === '已核验') return 'success'
  if (!label) return 'muted'
  if (label.startsWith('线索') || label === '未核验（复核关闭）' || label === '未核验') return 'warning'
  return 'muted'
}

export function swarmEvidenceTone(status: string | undefined): 'success' | 'warning' | 'muted' {
  if (status === 'preserved') return 'success'
  if (status === 'missing_digest') return 'warning'
  return 'muted'
}

/** "来源 N · 产出 M · 证据 K" — counts are summaries, not the whole ledger. */
export function swarmCountLine(entry: {
  sources: number
  premises: number
  output_facts: number
  evidence: number
}): string {
  const parts = [`来源 ${entry.sources}`, `前提 ${entry.premises}`, `产出 ${entry.output_facts}`, `证据 ${entry.evidence}`]
  return parts.join(' · ')
}
