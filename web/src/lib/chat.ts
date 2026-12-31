import { statusLabel } from './format.ts'
import { deliveryLabel } from './message-delivery.ts'
import type { ChatResult, ChatTarget } from './types'

export function chatIncludesExecutors(target: ChatTarget): boolean {
  return target === 'all'
}

export interface ChatSummary {
  commander: string
  executors: string
  skipped: string
}

export function chatSummary(result: ChatResult): ChatSummary {
  const commander = `指挥官 · ${deliveryLabel(result.commander.status)}（${result.commander.message_id}）`
  let executors = ''
  if (chatIncludesExecutors(result.to)) {
    const counts = new Map<string, number>()
    for (const item of result.delivered) {
      const label = deliveryLabel(item.status)
      counts.set(label, (counts.get(label) ?? 0) + 1)
    }
    executors = result.delivered.length === 0
      ? '执行者：当前没有可接收的执行者'
      : `执行者 · ${[...counts].map(([label, count]) => `${label} ${count} 条`).join('，')}`
  }
  const names = result.skipped
    .slice(0, 3)
    .map((s) => `${s.title || s.intent_id}（${statusLabel(s.status)}）`)
  const skipped = result.skipped.length > 0
    ? `跳过 ${result.skipped.length} 个已结束/停放意图：${names.join('、')}${result.skipped.length > 3 ? '…' : ''}`
    : ''
  return { commander, executors, skipped }
}
