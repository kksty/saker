import { statusLabel } from './format.ts'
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
  const commanderStatus =
    result.commander.status === 'queued'
      ? '排队，指挥官下一轮可见'
      : result.commander.status === 'accepted'
        ? '已送入指挥官现场'
        : result.commander.status
  const commander = `指挥官：${commanderStatus}（${result.commander.message_id}）`
  const live = result.delivered.filter((d) => d.status === 'accepted' || d.status === 'confirmed').length
  const queued = result.delivered.length - live
  let executors = ''
  if (chatIncludesExecutors(result.to)) {
    executors = result.delivered.length === 0
      ? '执行者：当前没有可接收的执行者'
      : `执行者：${live} 个已送达${queued > 0 ? `，${queued} 个排队（下一轮可见）` : ''}`
  }
  const names = result.skipped
    .slice(0, 3)
    .map((s) => `${s.title || s.intent_id}（${statusLabel(s.status)}）`)
  const skipped = result.skipped.length > 0
    ? `跳过 ${result.skipped.length} 个已结束/停放意图：${names.join('、')}${result.skipped.length > 3 ? '…' : ''}`
    : ''
  return { commander, executors, skipped }
}
