import { fmtTime } from './format'
import type { Intent } from './types'

export function doneDeclaredByLabel(by?: string): string {
  switch (by) {
    case 'commander':
      return '指挥官判定完成'
    case 'operator':
      return '操作员判定完成'
    default:
      return by ? '判定完成' : ''
  }
}

export function doneDeclaredByShort(by?: string): string {
  switch (by) {
    case 'commander':
      return '指挥官判定'
    case 'operator':
      return '操作员判定'
    default:
      return by ? '判定完成' : ''
  }
}

export function doneDeclaredDetail(
  done: Pick<
    Intent,
    | 'done_note'
    | 'done_fact_ids'
    | 'done_run_ids'
    | 'done_at'
    | 'done_fact_claims'
    | 'done_receipt_stale'
    | 'done_receipt_changed'
  >,
): string {
  const lines: string[] = []
  if (done.done_note) lines.push(`说明：${done.done_note}`)
  if (done.done_fact_ids?.length) {
    const claims = done.done_fact_ids.map((id) => {
      const version = done.done_fact_claims?.[id]
      const part = version ? `断言 v${version}` : '断言版本未知'
      return `${id}（${part}）`
    })
    lines.push(`证据事实：${claims.join('，')}`)
  }
  if (done.done_run_ids?.length) lines.push(`证据运行：${done.done_run_ids.join('，')}`)
  if (done.done_at) lines.push(`判定于 ${fmtTime(done.done_at)}`)
  if (done.done_receipt_stale) {
    lines.push(`依据已变化：${(done.done_receipt_changed ?? []).join('，') || '引用的断言已更新'}；原回执保留，请按 ID 重读后重新确认`)
  }
  return lines.join('\n')
}

export function doneReceiptStaleLabel(done: Pick<Intent, 'done_receipt_stale'>): string {
  return done.done_receipt_stale ? '依据已变' : ''
}
