import { groupRunEvents } from './run-events.ts'
import type { ProjectedMessageView } from './ioa-projection.ts'
import type { Event, Intent, IntentStatus, Run } from './types'

export const sections = { chat: '对话', history: '轨迹', facts: '事实', notes: '线索', overview: '概览' }
export type Section = keyof typeof sections
export function sectionFor(value: string | null, commander: boolean): Section {
  if (!value || !Object.hasOwn(sections, value)) return 'chat'
  if (commander && value !== 'history') return 'chat'
  return value as Section
}

const order: IntentStatus[] = ['running', 'waiting', 'pending', 'parked', 'done']

export function groupThreads(intents: Intent[], favorites: string[], search: string) {
  const query = search.trim().toLowerCase()
  const pins = new Set(favorites)
  const groups = new Map<string, Intent[]>(['favorites', ...order].map(key => [key, []]))
  for (const intent of intents) {
    if (query && ![intent.id, intent.title].some(s => s.toLowerCase().includes(query))) continue
    const key = pins.has(intent.id) ? 'favorites' : intent.status
    if (!groups.has(key)) groups.set(key, [])
    groups.get(key)!.push(intent)
  }
  return [...groups].filter(([, rows]) => rows.length).map(([key, rows]) => ({
    key, rows: rows.sort((a, b) => Date.parse(b.updated_at) - Date.parse(a.updated_at) || a.id.localeCompare(b.id)),
  }))
}

export function threadRuns(runs: Run[], thread: string) {
  return runs.filter(r => thread === 'commander' ? r.purpose === 'commander' : r.intent_id === thread)
    .sort((a, b) => Date.parse(b.started_at) - Date.parse(a.started_at))
}

export function discussionRun(runs: Run[], thread: string) {
  const rows = threadRuns(runs, thread).filter(run => thread === 'commander' || !run.purpose)
  return rows.find(row => row.status === 'running') ?? rows[0]
}

type FeedItem = { key: string; at?: string } & (
  | { view: ProjectedMessageView }
  | { event: Event; result?: Event }
)

export function discussionFeed(messages: ProjectedMessageView[], runID: string, events: Event[]): FeedItem[] {
  const items: FeedItem[] = messages.map(view => ({ key: 'message:' + view.key, at: view.message.created_at, view }))
  for (const group of groupRunEvents(events)) {
    const event = events[group.indices[0]]
    const assistant = event.kind === 'message' && event.role === 'assistant' && event.text
    if (!assistant && !['reasoning', 'tool_call', 'tool_result', 'status', 'warning', 'error', 'turn_started', 'turn_ended'].includes(event.kind)) continue
    items.push({ key: JSON.stringify([runID, group.key]), at: group.result?.at || event.at, event, result: group.result })
  }
  const timestamp = (item: FeedItem) => Date.parse(item.at ?? '') || 0
  return items.sort((a, b) => timestamp(a) - timestamp(b))
}
