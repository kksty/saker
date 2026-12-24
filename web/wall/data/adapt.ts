import type {
  BoardItem,
  BoardResponse,
  DeciderStatus,
  GoalItem,
  IntentStatus,
  RunPulse,
  WorkerView,
} from '../../src/lib/types.ts'
import { intentStopLabel, oneLine, statusLabel } from '../../src/lib/format.ts'
import { PHASE_LABEL, isPhaseActive, phaseDetail, phaseOf } from '../../src/lib/decider.ts'
import { projectStatusSummary } from '../../src/lib/project-status.ts'
import { sortWorkers } from '../../src/lib/worker-order.ts'
import { recentFacts } from '../../src/lib/recent-facts.ts'

export { recentFacts }


function ratioOf(tokens: number | undefined, window: number | undefined): number {
  if (!window || window <= 0 || !tokens || tokens <= 0) return 0
  return Math.min(1, tokens / window)
}

export interface WallMetrics {
  intents: number
  workersRunning: number
  workersTotal: number
  goals: number
  facts: number
  met: number
  pending: number
}

export function wallMetrics(board: BoardResponse | undefined, workers: readonly WorkerView[] | undefined): WallMetrics {
  const list = workers ?? []
  return {
    intents: board?.intents.total ?? 0,
    workersRunning: list.filter((w) => w.running).length,
    workersTotal: list.length,
    goals: board?.goals.total ?? 0,
    facts: board?.facts.total ?? 0,
    met: board?.goals.met ?? 0,
    pending: board ? board.intents.pending + (board.intents.waiting ?? 0) : 0,
  }
}

export const HUB_COUNT = 3

export interface GoalSlots {
  hubs: (string | null)[]
  last: string | null
  turn: number
}

function fillGoalHubs(state: GoalSlots, goals: readonly GoalItem[]): GoalSlots {
  const n = goals.length
  const open = new Set(goals.map((g) => g.id))
  const shown = new Set(state.hubs.filter((id): id is string => id !== null && open.has(id)))
  const hubs = state.hubs.map((id) => (id !== null && shown.has(id) ? id : null))
  const after = goals.findIndex((g) => g.id === state.last)
  let last = after < 0 ? null : state.last
  for (let h = 0; h < hubs.length && n > 0; h++) {
    if (hubs[h] !== null) continue
    let pick = -1
    for (let k = 0; k < n; k++) {
      const i = (after + 1 + k) % n
      if (!shown.has(goals[i].id)) {
        pick = i
        break
      }
    }
    if (pick < 0) break
    hubs[h] = goals[pick].id
    shown.add(goals[pick].id)
    last = goals[pick].id
  }
  return { hubs, last, turn: state.turn }
}

export function goalSlots(goals: readonly GoalItem[]): GoalSlots {
  return fillGoalHubs({ hubs: Array.from({ length: HUB_COUNT }, () => null), last: null, turn: 0 }, goals)
}

export function reconcileGoalSlots(prev: GoalSlots, goals: readonly GoalItem[]): GoalSlots {
  return fillGoalHubs(prev, goals)
}

export function rotateGoalSlots(prev: GoalSlots, goals: readonly GoalItem[]): GoalSlots {
  if (goals.length <= HUB_COUNT) return prev
  const hub = prev.turn % HUB_COUNT
  const freed = prev.hubs.map((id, i) => (i === hub ? null : id))
  return fillGoalHubs({ hubs: freed, last: prev.last, turn: prev.turn + 1 }, goals)
}

export interface HubGoal {
  id: string
  statement: string
}

export function hubGoals(slots: GoalSlots, goals: readonly GoalItem[]): (HubGoal | null)[] {
  return slots.hubs.map((id) => {
    const goal = id === null ? undefined : goals.find((g) => g.id === id)
    return goal ? { id: goal.id, statement: goal.statement } : null
  })
}

export function blockedDirections(board: BoardResponse | undefined): number {
  return (board?.frontier ?? []).filter((item) => (item.blocked_on?.length ?? 0) > 0).length
}

export function unmetGoals(board: BoardResponse | undefined): number {
  if (!board) return 0
  return Math.max(0, board.goals.total - (board.goals.closed ?? 0) - board.goals.met)
}

export function hubCaption(board: BoardResponse | undefined): string {
  return `未达成 ${unmetGoals(board)} · 前提需核对 ${blockedDirections(board)}`
}

export interface BandItem {
  id: string
  category: string
  title: string
}

export function factCategory(kind?: string): string {
  return `事实 · ${kind ?? ''}`
}

export function bandItems(board: BoardResponse | undefined): BandItem[] {
  if (!board) return []
  const out: BandItem[] = []
  const seen = new Set<string>()
  const add = (item: Pick<BoardItem, 'id' | 'title'>, category: string) => {
    if (seen.has(item.id)) return
    seen.add(item.id)
    out.push({ id: item.id, category, title: oneLine(item.title) || item.id })
  }
  for (const it of board.running_intents) add(it, `意图 · ${statusLabel('running')}`)
  for (const it of board.waiting_intents ?? []) add(it, `意图 · ${statusLabel('waiting')}`)
  for (const it of board.open_intents) add(it, `意图 · ${statusLabel('pending')}`)
  for (const it of board.stopped_intents ?? []) add(it, '意图 · 已停止')
  for (const f of recentFacts(board)) add(f, factCategory(f.kind))
  return out
}

export const EXECUTOR_ROWS = 12

export const TAG_CHARS = 7

export interface Executor {
  code: string
  name: string
  ratio: number
  stage: string
  detail: string
  status: string
  title: string
  idle: boolean
}

export type ExecutorRow = Executor | { more: string }

export interface ExecutorList {
  rows: ExecutorRow[]
  running: number
  total: number
}

export function workerTag(w: Pick<WorkerView, 'intent_id'>): string {
  const id = w.intent_id
  return id.length > TAG_CHARS ? id.slice(id.length - TAG_CHARS) : id
}

function commanderRow(board: BoardResponse): Executor {
  const dec: DeciderStatus | undefined = board.decider
  const phase = phaseOf(dec)
  const label = PHASE_LABEL[phase] ?? phase
  const detail = phaseDetail(dec)
  const both = detail && detail !== label
  return {
    code: '00',
    name: '指挥官',
    ratio: ratioOf(dec?.context_tokens, dec?.context_window),
    stage: label,
    detail: both ? detail : '',
    status: both ? `${label} · ${detail}` : label,
    title: `指挥官 · ${label}${both ? ` · ${detail}` : ''}`,
    idle: !isPhaseActive(phase),
  }
}

function stageOf(w: WorkerView, pulse: RunPulse | undefined): string {
  if (w.running) {
    const live = pulse?.last_tool || pulse?.last_kind || w.last_event_kind
    if (live) return live
    return (w.run_status ? statusLabel(w.run_status) : '') || statusLabel(w.status)
  }
  return (
    intentStopLabel({ status: w.status as IntentStatus, stopped_by: w.stopped_by, stopped_reason: w.stopped_reason }) ||
    statusLabel(w.status)
  )
}

export function matchingRunPulse(worker: WorkerView, pulse: RunPulse | undefined): RunPulse | undefined {
  return worker.running && worker.run_id && pulse?.run === worker.run_id ? pulse : undefined
}

function workerRow(w: WorkerView, code: string, pulses: Map<string, RunPulse | undefined>): Executor {
  const pulse = matchingRunPulse(w, pulses.get(w.intent_id))
  const stage = stageOf(w, pulse)
  const title = oneLine(w.title)
  return {
    code,
    name: workerTag(w),
    ratio: ratioOf(pulse?.context_tokens, pulse?.context_window),
    stage,
    detail: title,
    status: [stage, title].filter(Boolean).join(' · '),
    title: [w.title, `意图 ${w.intent_id}`, w.run_id ? `运行 ${w.run_id}` : ''].filter(Boolean).join('\n'),
    idle: !w.running,
  }
}

export function executorRows(
  board: BoardResponse | undefined,
  workers: readonly WorkerView[] | undefined,
  limit = EXECUTOR_ROWS,
): ExecutorList {
  const list = workers ?? []
  const running = list.filter((w) => w.running).length
  const rows: ExecutorRow[] = board ? [commanderRow(board)] : []
  const room = Math.max(0, limit - rows.length)
  const ordered = sortWorkers(list)
  const fold = ordered.length > room
  const shown = ordered.slice(0, fold ? room - 1 : room)
  const pulses = new Map((board?.running_intents ?? []).map((it) => [it.id, it.pulse] as const))
  shown.forEach((w, i) => rows.push(workerRow(w, String(i + 1).padStart(2, '0'), pulses)))
  if (fold) rows.push({ more: `另有 ${ordered.length - shown.length} 个执行者` })
  return { rows, running, total: list.length }
}

export type FeedVerb = '派发' | '落账' | '完成' | '停止' | '目标达成'

export interface FeedEvent {
  verb: FeedVerb
  text: string
  intentID?: string
  factKind?: string
}

export interface FeedRow extends FeedEvent {
  n: number
}

export const FEED_CAP = 30

function timeOf(iso: string | undefined): number {
  const t = Date.parse(iso ?? '')
  return Number.isFinite(t) ? t : Number.MAX_SAFE_INTEGER
}

export function seedFeed(board: BoardResponse): FeedEvent[] {
  const seeds: (FeedEvent & { at: number })[] = [
    ...board.running_intents.map((it) => ({ verb: '派发' as const, text: it.title, at: timeOf(it.created_at) })),
    ...recentFacts(board).map((f) => ({ verb: '落账' as const, text: f.title, at: timeOf(f.created_at) })),
  ]
  return seeds.sort((a, b) => a.at - b.at).map(({ verb, text }) => ({ verb, text }))
}

export function diffFeed(prev: BoardResponse | undefined, next: BoardResponse): FeedEvent[] {
  if (!prev) return []
  const out: FeedEvent[] = []
  const wasRunning = new Map(prev.running_intents.map((it) => [it.id, it.pulse?.run]))
  for (const it of next.running_intents) {
    const oldRun = wasRunning.get(it.id)
    if (!wasRunning.has(it.id) || (oldRun && it.pulse?.run && oldRun !== it.pulse.run)) {
      out.push({ verb: '派发', text: it.title, intentID: it.id })
    }
  }
  const wasListed = new Set(recentFacts(prev).map((f) => f.id))
  const previousAt = Date.parse(prev.generated_at)
  const additions = recentFacts(next)
    .map((fact) => ({ fact, at: Date.parse(fact.created_at) }))
    .filter(({ fact, at }) => !wasListed.has(fact.id) && at > previousAt)
    .toSorted((a, b) => a.at - b.at)
  for (const { fact } of additions) {
    out.push({ verb: '落账', text: fact.title, intentID: fact.intent_id, factKind: fact.kind })
  }
  const wasStopped = new Set(prev.stopped_intents?.map((it) => it.id))
  for (const it of next.stopped_intents ?? []) {
    if (!wasStopped.has(it.id)) out.push({ verb: '停止', text: it.title, intentID: it.id })
  }
  const gained = Math.max(0, next.goals.met - prev.goals.met)
  if (gained > 0) {
    out.push({ verb: '目标达成', text: `已达成 ${next.goals.met} / ${next.goals.total}` })
  }
  return out
}

export function completedWorkers(previous: readonly WorkerView[] | undefined, next: readonly WorkerView[]): FeedEvent[] {
  if (!previous) return []
  const states = new Map(previous.map((worker) => [worker.intent_id, worker.status]))
  return next.filter((worker) => states.has(worker.intent_id) && states.get(worker.intent_id) !== 'done' && worker.status === 'done')
    .map((worker) => ({ verb: '完成', text: worker.title, intentID: worker.intent_id }))
}

export function pushFeed(rows: readonly FeedRow[], events: readonly FeedEvent[]): FeedRow[] {
  if (events.length === 0) return rows.slice()
  const last = rows.length ? rows[rows.length - 1].n : 0
  const next = [...rows, ...events.map((e, i) => ({ ...e, n: last + i + 1 }))]
  return next.length > FEED_CAP ? next.slice(next.length - FEED_CAP) : next
}

export interface ProjectNote {
  main: string
  sub: string
}

export function projectNote(board: BoardResponse): ProjectNote {
  const status = projectStatusSummary(board)!
  const phase = phaseOf(board.decider)
  const sub = status.paused
    ? status.reason || '已暂停'
    : [PHASE_LABEL[phase] ?? phase, phaseDetail(board.decider)].filter(Boolean).join(' · ')
  return { main: `${board.goals.met} / ${board.goals.total} 目标已达成`, sub }
}
