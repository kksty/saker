import { fmtTime } from './format.ts'
import type { ProjectedMessageView } from './ioa-projection'

export type ConversationEntry =
  | { kind: 'message'; key: string; day: string; view: ProjectedMessageView }
  | { kind: 'notices'; key: string; day: string; views: ProjectedMessageView[] }

export function conversationEntries(views: readonly ProjectedMessageView[]): ConversationEntry[] {
  const entries: ConversationEntry[] = []
  for (const view of views) {
    const day = view.message.created_at ? fmtTime(view.message.created_at).slice(0, 5) : ''
    if (view.from.id !== 'ledger' || view.checkpoint) {
      entries.push({ kind: 'message', key: view.key, day, view })
      continue
    }
    const last = entries.at(-1)
    if (last?.kind === 'notices' && last.day === day) {
      last.views.push(view)
    } else {
      entries.push({ kind: 'notices', key: view.key, day, views: [view] })
    }
  }
  return entries
}
