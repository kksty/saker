import type { Event, WorkerView } from '../../src/lib/types.ts'
import { oneLine } from '../../src/lib/format.ts'
import { graphemeLength, graphemeList } from '../../src/lib/graphemes.ts'

export interface LineSeg {
  text: string
  tone: 'kw' | 'str' | 'cm' | ''
}

export interface EventLine {
  no: number
  segs: LineSeg[]
  length: number
}

export const TEXT_CAP = 160

function clockOf(iso: string | undefined): string {
  const d = new Date(iso ?? '')
  if (Number.isNaN(d.getTime())) return ''
  const p = (n: number) => String(n).padStart(2, '0')
  return `${p(d.getHours())}:${p(d.getMinutes())}:${p(d.getSeconds())}`
}

export function eventLines(events: readonly Event[], total: number): EventLine[] {
  const first = Math.max(1, total - events.length + 1)
  return events.map((e, i) => {
    const parts: LineSeg[] = []
    const clock = clockOf(e.at)
    if (clock) parts.push({ text: clock, tone: 'cm' })
    if (e.kind) parts.push({ text: e.kind, tone: 'kw' })
    const who = e.tool || e.role
    if (who) parts.push({ text: who, tone: 'str' })
    const text = oneLine(e.text, TEXT_CAP)
    if (text) parts.push({ text, tone: '' })
    const segs = parts.map((seg, k) => (k < parts.length - 1 ? { text: `${seg.text} `, tone: seg.tone } : seg))
    return { no: first + i, segs, length: segs.reduce((n, seg) => n + graphemeLength(seg.text), 0) }
  })
}

export interface TyperState {
  lines: EventLine[]
  line: number
  col: number
  pause: number
  hold: number
}

export const TYPE_HOLD = 60
export const TYPE_LINE_PAUSE = 5
export const TYPE_INTRO = 6
export const TYPE_KEEP = 80

export const EMPTY_TYPER: TyperState = { lines: [], line: -1, col: 0, pause: 0, hold: 0 }

function trimmed(state: TyperState): TyperState {
  if (state.line <= TYPE_KEEP) return state
  const cut = state.line - TYPE_KEEP
  return { ...state, lines: state.lines.slice(cut), line: TYPE_KEEP }
}

export function typerStart(lines: readonly EventLine[], intro = TYPE_INTRO, settled = false): TyperState {
  if (lines.length === 0) return EMPTY_TYPER
  const line = Math.max(0, lines.length - Math.max(1, intro))
  return { lines: lines.slice(), line, col: settled ? lines[line].length : 0, pause: 0, hold: 0 }
}

export function typerFeed(prev: TyperState, lines: readonly EventLine[]): TyperState {
  const last = prev.lines.length ? prev.lines[prev.lines.length - 1].no : 0
  const fresh = lines.filter((l) => l.no > last)
  if (fresh.length === 0) return prev
  return trimmed({ ...prev, lines: [...prev.lines, ...fresh], line: prev.line < 0 ? 0 : prev.line })
}

export function typerTick(prev: TyperState, step: number): TyperState {
  if (prev.line < 0) return prev
  const s: TyperState = { ...prev }
  if (s.pause > 0) {
    s.pause--
    return s
  }
  if (s.hold > 0) {
    s.hold--
    if (s.hold > 0) return s
    if (s.line + 1 < s.lines.length) {
      s.line++
      s.col = 0
    } else {
      s.hold = TYPE_HOLD
    }
    return trimmed(s)
  }
  const full = s.lines[s.line].length
  s.col = Math.min(full, s.col + step)
  if (s.col < full) return s
  if (s.line + 1 < s.lines.length) {
    s.line++
    s.col = 0
    s.pause = TYPE_LINE_PAUSE
  } else {
    s.hold = TYPE_HOLD
  }
  return trimmed(s)
}

export interface TyperRow {
  line: EventLine
  typed: number
  current: boolean
}

export function typerRows(state: TyperState, fit: number): TyperRow[] {
  const rows: TyperRow[] = []
  for (let i = Math.max(0, state.line - Math.max(1, fit) + 1); i <= state.line; i++) {
    const line = state.lines[i]
    rows.push({ line, typed: i === state.line ? state.col : line.length, current: i === state.line })
  }
  return rows
}

export function typedSegs(line: EventLine, n: number): LineSeg[] {
  const out: LineSeg[] = []
  let left = n
  for (const seg of line.segs) {
    if (left <= 0) break
    const chars = graphemeList(seg.text)
    out.push(left < chars.length ? { text: chars.slice(0, left).join(''), tone: seg.tone } : seg)
    left -= chars.length
  }
  return out
}

export const RUN_STICK_MS = 15_000

function eventTime(iso: string | undefined): number {
  const t = Date.parse(iso ?? '')
  return Number.isFinite(t) ? t : 0
}

export function latestFinishedRun(runs: readonly Pick<import('../../src/lib/types.ts').Run, 'id' | 'ended_at'>[] | undefined) {
  let id: string | undefined
  let latest = -Infinity
  for (const run of runs ?? []) {
    const ended = Date.parse(run.ended_at ?? '')
    if (ended > latest) {
      latest = ended
      id = run.id
    }
  }
  return id
}

export function activeRunID(
  workers: readonly WorkerView[] | undefined,
  current: string | undefined,
  now: number,
): string | undefined {
  let best: WorkerView | undefined
  for (const w of workers ?? []) {
    if (!w.running || !w.run_id) continue
    if (!best || eventTime(w.last_event_at) > eventTime(best.last_event_at)) best = w
  }
  if (current) {
    const shown = (workers ?? []).find((w) => w.run_id === current)
    if (shown?.running && now - eventTime(shown.last_event_at) < RUN_STICK_MS) return current
  }
  return best?.run_id
}
