import type { GraphNode, GraphEdge } from './model'

export interface GraphTimeline {
  order: string[]
  times: string[]
  rank: Map<string, number>
  untimed: string[]
}

function undatedByType(type: GraphNode['type']): boolean {
  return type === 'project' || type === 'boundary'
}

export function ledgerTime(iso: string | undefined): number | null {
  if (!iso) return null
  const at = Date.parse(iso)
  return Number.isFinite(at) ? at : null
}

export function buildTimeline(nodes: readonly GraphNode[]): GraphTimeline {
  const rows: { id: string; iso: string | undefined }[] = []
  for (const n of nodes) {
    if (undatedByType(n.type)) continue
    rows.push({ id: n.id, iso: n.orderTime })
  }
  return axisFromRows(rows)
}

export interface TimelineSnapshot {
  facts?: readonly { id: string; created_at?: string }[]
  intents?: readonly { id: string; created_at?: string }[]
  goals?: readonly { id: string; created_at?: string }[]
}

export function buildTimelineFromSnapshot(snapshot: TimelineSnapshot): GraphTimeline {
  return axisFromRows([
    ...(snapshot.facts ?? []).map((f) => ({ id: `f:${f.id}`, iso: f.created_at })),
    ...(snapshot.intents ?? []).map((i) => ({ id: `s:${i.id}`, iso: i.created_at })),
    ...(snapshot.goals ?? []).map((g) => ({ id: `g:${g.id}`, iso: g.created_at })),
  ])
}

function axisFromRows(rows: readonly { id: string; iso: string | undefined }[]): GraphTimeline {
  const timed: { id: string; at: number; iso: string }[] = []
  const untimed: string[] = []
  for (const row of rows) {
    const at = ledgerTime(row.iso)
    const iso = (row.iso ?? '').trim()
    if (at === null || !iso) {
      untimed.push(row.id)
      continue
    }
    timed.push({ id: row.id, at, iso })
  }
  timed.sort((a, b) => (a.at !== b.at ? a.at - b.at : a.id < b.id ? -1 : a.id > b.id ? 1 : 0))
  const rank = new Map<string, number>()
  for (const [i, row] of timed.entries()) rank.set(row.id, i)
  return { order: timed.map((r) => r.id), times: timed.map((r) => r.iso), rank, untimed }
}

export function cursorAt(timeline: GraphTimeline, fraction: number): number | null {
  const last = timeline.order.length - 1
  if (last < 0) return null
  const clamped = Math.min(1, Math.max(0, fraction))
  return Math.round(clamped * last)
}

export function cursorFraction(timeline: GraphTimeline, cursor: number): number {
  const last = timeline.order.length - 1
  if (last <= 0) return 1
  return Math.min(1, Math.max(0, cursor / last))
}

export interface TimelineAnchor {
  id: string
  at: number
}

export function timelineAnchor(timeline: GraphTimeline, index: number | null): TimelineAnchor | null {
  if (index === null || index < 0 || index >= timeline.order.length) return null
  return { id: timeline.order[index], at: Date.parse(timeline.times[index]) }
}

export function timelineCursor(timeline: GraphTimeline, anchor: TimelineAnchor | null): number | null {
  if (!anchor || timeline.order.length === 0) return null
  const rank = timeline.rank.get(anchor.id)
  if (rank !== undefined) return rank
  let first = 0
  let end = timeline.order.length
  while (first < end) {
    const index = (first + end) >>> 1
    const at = Date.parse(timeline.times[index])
    if (at < anchor.at || (at === anchor.at && timeline.order[index] < anchor.id)) first = index + 1
    else end = index
  }
  return Math.max(0, first - 1)
}

export function playbackCursorAt(
  from: number,
  last: number,
  elapsed: number,
  duration: number,
): number | null {
  if (last <= 0) return null
  const start = Math.min(last - 1, Math.max(0, from))
  const remaining = Math.max(1, last - start)
  const progress = duration > 0 ? Math.min(1, Math.max(0, elapsed / duration)) : 1
  const next = Math.min(last, start + Math.round(remaining * progress))
  return next >= last ? null : next
}

export function revealedCount(timeline: GraphTimeline, cursor: number): number {
  if (timeline.order.length === 0) return 0
  return Math.min(timeline.order.length, Math.max(0, cursor + 1))
}

export function timelineUsable(timeline: GraphTimeline): boolean {
  return timeline.order.length > 1
}

export function revealedIn(
  rank: ReadonlyMap<string, number>,
  cursor: number,
  id: string,
): boolean {
  const at = rank.get(id) ?? (id.startsWith('w:') ? rank.get(`s:${id.slice(2)}`) : undefined)
  return at === undefined || at <= cursor
}

export function visibleAt(timeline: GraphTimeline, id: string, cursor: number): boolean {
  return revealedIn(timeline.rank, cursor, id)
}

export interface TimelineGate {
  rank: ReadonlyMap<string, number>
  cursor: number
}

export function isRevealed(gate: TimelineGate | null | undefined, id: string): boolean {
  return !gate || revealedIn(gate.rank, gate.cursor, id)
}

export function timelineGate(timeline: GraphTimeline, open: boolean, cursor: number | null): TimelineGate | null {
  if (!open || cursor === null || !timelineUsable(timeline)) return null
  return { rank: timeline.rank, cursor }
}

export function hasVisiblePulse(
  nodes: readonly GraphNode[],
  edges: readonly GraphEdge[],
  gate: TimelineGate | null | undefined,
  showHelpers: boolean,
): boolean {
  return edges.some(edge => !edge.layoutOnly && edge.kind === 'intent' && edge.status === 'running'
    && isRevealed(gate, edge.source) && isRevealed(gate, edge.target))
    || nodes.some(node => isRevealed(gate, node.id) && (
      ((node.type === 'step' || node.type === 'intent') && node.status === 'running')
      || (showHelpers && !!node.helpers && node.helpers.calls > 0 && node.helpers.active > 0)
    ))
}
