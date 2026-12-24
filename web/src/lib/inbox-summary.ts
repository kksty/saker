import type { OperatorInboxSummary } from './types.ts'

export type InboxBadgeKind = 'count' | 'lower' | 'unknown'

export interface InboxBadge {
  text: string
  kind: InboxBadgeKind
  title: string
}

const KIND_LABEL: Record<string, string> = {
  authorization: '授权请求',
  handoff: '交接',
  acceptance: '验收回执',
  warning: '运行告警',
  guardrail: '工具审批',
}

function unknownHeading(summary: OperatorInboxSummary): { text: InboxBadge['text']; title: string } {
  const unknown = (summary.categories ?? []).filter(
    (category) => category.state === 'never_checked' || category.state === 'unavailable',
  )
  const labels = unknown.map((category) => KIND_LABEL[category.kind] ?? category.kind)
  if (unknown.some((category) => category.state === 'unavailable')) {
    const reason = unknown.find((category) => category.state === 'unavailable')?.reason
    return {
      text: '不可用',
      title: `这些类别读不到：${labels.join('、')}${reason ? `（${reason}）` : ''}。不可用不等于没有待办。`,
    }
  }
  return {
    text: '未查询',
    title: `这些类别还没有查询过：${labels.join('、')}。未查询不等于没有待办。`,
  }
}

export function inboxBadge(summary: OperatorInboxSummary | undefined): InboxBadge | undefined {
  if (!summary) return undefined
  if (summary.countable) {
    if (summary.total <= 0) return undefined
    return { text: String(summary.total), kind: 'count', title: `待你处理 ${summary.total} 项（授权 / 交接 / 验收 / 告警 / 审批）` }
  }
  const unknown = unknownHeading(summary)
  if (summary.total > 0) {
    return {
      text: `${summary.total}+`,
      kind: 'lower',
      title: `已知 ${summary.total} 项待处理，但还有类别没读到，数字是下限。${unknown.title}`,
    }
  }
  return { text: unknown.text, kind: 'unknown', title: unknown.title }
}
