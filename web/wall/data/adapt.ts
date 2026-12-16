// The wall's read of a project: pure functions from API snapshots to what a
// theme draws. Nothing here touches the DOM, the clock or a random source, so
// the Node suites import this file directly.
//
// Every number and every line comes from the board or the roster. An empty
// project reads as zeros and empty lists; nothing is filled in to look busy.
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

// Findings and notes are separate board lists; the wall reads both as one
// chronological list. Re-exported so the suite can pin the merge the wall uses.
export { recentFacts }


function ratioOf(tokens: number | undefined, window: number | undefined): number {
  if (!window || window <= 0 || !tokens || tokens <= 0) return 0
  return Math.min(1, tokens / window)
}

// ---- top rail ---------------------------------------------------------------

export interface WallMetrics {
  intents: number
  workersRunning: number
  workersTotal: number
  goals: number
  facts: number
  met: number
  /** Waiting plus pending directions. */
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

// ---- goals: the three convergence hubs --------------------------------------

/** The upstream stage has three hubs; each shows one unmet goal. */
export const HUB_COUNT = 3

export interface GoalSlots {
  /** The goal on each hub; null when there are fewer open goals than hubs. */
  hubs: (string | null)[]
  /** The goal placed on a hub last. The next one is taken after it in the open list. */
  last: string | null
  /** Counts rotations so they visit the hubs in turn. */
  turn: number
}

function fillGoalHubs(state: GoalSlots, goals: readonly GoalItem[]): GoalSlots {
  const n = goals.length
  const open = new Set(goals.map((g) => g.id))
  const shown = new Set(state.hubs.filter((id): id is string => id !== null && open.has(id)))
  const hubs = state.hubs.map((id) => (id !== null && shown.has(id) ? id : null))
  // An id, not a position: the open list changes under the wall, and a position
  // would then name a different goal than the one that was meant.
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
    // Every open goal is already on a hub.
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

/** After a new board: a goal that is no longer open leaves its hub, and the next one takes the slot. */
export function reconcileGoalSlots(prev: GoalSlots, goals: readonly GoalItem[]): GoalSlots {
  return fillGoalHubs(prev, goals)
}

/** One timed rotation: the next hub in turn gives up its goal for an unshown one. */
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

/** Open directions whose mounted facts are gone or withdrawn: the console's 「前提需要核对」 count. */
export function blockedDirections(board: BoardResponse | undefined): number {
  return (board?.frontier ?? []).filter((item) => (item.blocked_on?.length ?? 0) > 0).length
}

/** Unmet goals that are still open, read off the counters: the board's open list is bounded (20 rows by default). */
export function unmetGoals(board: BoardResponse | undefined): number {
  if (!board) return 0
  return Math.max(0, board.goals.total - (board.goals.closed ?? 0) - board.goals.met)
}

/** The second line under a hub label: the unmet goals, and the directions whose premise needs a check. */
export function hubCaption(board: BoardResponse | undefined): string {
  return `未达成 ${unmetGoals(board)} · 前提需核对 ${blockedDirections(board)}`
}

// ---- wheel band ---------------------------------------------------------------

export interface BandItem {
  id: string
  /** First line: the record's family and state, e.g. 「事实 · vuln」. */
  category: string
  /** Second line: the record's title. */
  title: string
}

/** The ledger's own kind name, as the console's graph legend and filters print it. */
export function factCategory(kind?: string): string {
  return `事实 · ${kind ?? ''}`
}

/** The working set of the ledger, most alive first: running, waiting, queued and stopped directions, then recent facts. */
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
  // Stopped directions are a list of their own, and their board rows carry no
  // stop fields: the list is what says they are stopped.
  for (const it of board.stopped_intents ?? []) add(it, '意图 · 已停止')
  for (const f of recentFacts(board)) add(f, factCategory(f.kind))
  return out
}

// ---- executors ----------------------------------------------------------------

/** Two columns of six rows, the upstream roster's size; the commander is the first. */
export const EXECUTOR_ROWS = 12

/** Characters of the intent id that name a worker in the roster (native ids are `in_` + 7). */
export const TAG_CHARS = 7

export interface Executor {
  /** Two-digit row code; `00` is the commander. */
  code: string
  /** The name column. */
  name: string
  /** Context occupancy of the live run; 0 when there is no pulse. */
  ratio: number
  /** The small line under the bar: what the run is doing, or the direction's state. */
  stage: string
  /** The rest of that line: the direction's title, or the commander's detail. It gives way when the row is narrow. */
  detail: string
  /** `stage · detail`: the whole small line. */
  status: string
  /** Hover text. */
  title: string
  /** No live run: the name column is dimmed. */
  idle: boolean
}

export type ExecutorRow = Executor | { more: string }

export interface ExecutorList {
  rows: ExecutorRow[]
  running: number
  total: number
}

/** The tail of the worker's intent id: the one identity every roster row carries. */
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

/** What the small line under a worker's bar starts with. */
function stageOf(w: WorkerView, pulse: RunPulse | undefined): string {
  if (w.running) {
    // What the live run is doing right now.
    const live = pulse?.last_tool || pulse?.last_kind || w.last_event_kind
    if (live) return live
    // No pulse yet: the run's own state, else the direction's.
    return (w.run_status ? statusLabel(w.run_status) : '') || statusLabel(w.status)
  }
  return (
    intentStopLabel({ status: w.status as IntentStatus, stopped_by: w.stopped_by, stopped_reason: w.stopped_reason }) ||
    statusLabel(w.status)
  )
}

/** The roster and board poll independently and can briefly describe different runs. */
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

/** The commander, then the roster running first. Beyond the panel's rows the rest fold into one 「另有」 line. */
export function executorRows(
  board: BoardResponse | undefined,
  workers: readonly WorkerView[] | undefined,
  limit = EXECUTOR_ROWS,
): ExecutorList {
  const list = workers ?? []
  const running = list.filter((w) => w.running).length
  // Only the commander row is read off the board; the roster stands on its own,
  // so a board that failed to load costs that one row and not the whole list.
  const rows: ExecutorRow[] = board ? [commanderRow(board)] : []
  const room = Math.max(0, limit - rows.length)
  // Array.prototype.sort is stable, so equally ranked workers keep the roster's own order.
  const ordered = sortWorkers(list)
  // The fold row takes the panel's last cell, so it costs one worker row: the
  // count it shows is everyone past the rows that are on screen.
  const fold = ordered.length > room
  const shown = ordered.slice(0, fold ? room - 1 : room)
  const pulses = new Map((board?.running_intents ?? []).map((it) => [it.id, it.pulse] as const))
  shown.forEach((w, i) => rows.push(workerRow(w, String(i + 1).padStart(2, '0'), pulses)))
  if (fold) rows.push({ more: `另有 ${ordered.length - shown.length} 个执行者` })
  return { rows, running, total: list.length }
}

// ---- ledger feed --------------------------------------------------------------

export type FeedVerb = '派发' | '落账' | '完成' | '停止' | '目标达成'

export interface FeedEvent {
  verb: FeedVerb
  text: string
  intentID?: string
  factKind?: string
}

export interface FeedRow extends FeedEvent {
  /** The feed's own running number; it counts what this page has shown, not the ledger. */
  n: number
}

/** The upstream feed keeps its last 30 entries and shows the ones that fit. */
export const FEED_CAP = 30

function timeOf(iso: string | undefined): number {
  const t = Date.parse(iso ?? '')
  return Number.isFinite(t) ? t : Number.MAX_SAFE_INTEGER
}

/**
 * First read: the facts and running directions that already exist, oldest first by
 * their recorded time. They are state, not events — the wall never saw them happen.
 */
export function seedFeed(board: BoardResponse): FeedEvent[] {
  const seeds: (FeedEvent & { at: number })[] = [
    ...board.running_intents.map((it) => ({ verb: '派发' as const, text: it.title, at: timeOf(it.created_at) })),
    ...recentFacts(board).map((f) => ({ verb: '落账' as const, text: f.title, at: timeOf(f.created_at) })),
  ]
  return seeds.sort((a, b) => a.at - b.at).map(({ verb, text }) => ({ verb, text }))
}

/** What changed between two polls. Only additions are events; a row leaving a bounded list is not. */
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
  // A bounded list can admit an older fact when a newer one is withdrawn.
  // Only report newly visible facts recorded since the prior board snapshot.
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
    // A bounded open list cannot identify which goals were met or closed.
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

// ---- project state ------------------------------------------------------------

export interface ProjectNote {
  /** `${met} / ${total} 目标已达成` */
  main: string
  /** The pause reason while paused; otherwise what the commander is doing. */
  sub: string
}

export function projectNote(board: BoardResponse): ProjectNote {
  const status = projectStatusSummary(board)!
  const phase = phaseOf(board.decider)
  const sub = status.paused
    ? status.reason || '已暂停'
    : [PHASE_LABEL[phase] ?? phase, phaseDetail(board.decider)].filter(Boolean).join(' · ')
  // The same two counters the rail's 目标 / 已达成 cells show: one screen, one pair of numbers.
  return { main: `${board.goals.met} / ${board.goals.total} 目标已达成`, sub }
}
