import type { Intent, IntentStatus, Run } from './types'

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
