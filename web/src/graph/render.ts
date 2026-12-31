import type { GraphEdge, GraphNode, IntentOrigin } from './model.ts'
import { edgeKindLabel, isFactPremiseEdge, runningEdge } from './model.ts'
import { isRevealed, revealedIn } from './timeline.ts'
import { MESSAGE_PULSE_MS, type MessagePulse } from './message-pulses.ts'
import { DEFAULT_GRAPH_PALETTE, type GraphPalette } from './palette.ts'
import { clipGraphemes, fitGraphemes, graphemeLength, graphemeList } from '../lib/graphemes.ts'

export { CANVAS } from './palette.ts'
export const { facts: FACT_COLORS, intents: INTENT_COLORS, edges: EDGE_COLORS } = DEFAULT_GRAPH_PALETTE
import { radiusOf, type DepthBand } from './sim.ts'

export interface Camera {
  x: number
  y: number
  k: number
}

function laneEnd(bands: readonly DepthBand[], index: number): number {
  const here = bands[index]
  const next = bands[index + 1]
  return next ? (here.x2 + next.x1) / 2 : here.x2 + 60
}

export function firstVisibleLane(bands: readonly DepthBand[], left: number): number {
  let start = 0
  let end = bands.length
  while (start < end) {
    const middle = (start + end) >>> 1
    if (laneEnd(bands, middle) < left) start = middle + 1
    else end = middle
  }
  return start
}

export function dotRadius(n: GraphNode, camK: number): number {
  const floor = 2 / Math.max(Number.isFinite(camK) && camK > 0 ? camK : 1, 0.001)
  const base =
    n.type === 'intent' || n.type === 'goal' || n.type === 'project'
      ? Math.min(radiusOf(n), 11)
      : radiusOf(n)
  return Math.max(base, floor)
}

export interface PaintOptions {
  palette?: GraphPalette
  ctx: CanvasRenderingContext2D
  width: number
  height: number
  dpr: number
  cam: Camera
  nodes: GraphNode[]
  edges: GraphEdge[]
  edgeVisible?: (edge: GraphEdge) => boolean
  byId: Map<string, GraphNode>
  selected: string | null
  hovered: string | null
  matches: Set<string> | null
  activeMatch?: string | null
  relationLabels?: ReadonlySet<string>
  focus: Set<string> | null
  near?: ReadonlySet<string> | null
  chainEdges?: ReadonlySet<string> | null
  coldDim?: boolean
  showLabels: boolean
  time: number
  layered: boolean
  motion: boolean
  messagePulses?: readonly MessagePulse[]
  appear: Map<string, number>
  bands: DepthBand[]
  orbits?: readonly number[]
  geometryOwner?: symbol
  settled: boolean
  pathMode?: boolean
  focusMix?: number
  keyboardFocus?: string | null
  showHelpers?: boolean
  timeGate?: { rank: ReadonlyMap<string, number>; cursor: number } | null
  rightInset?: number
  leftInset?: number
}

export const FOCUS_COLD_ALPHA = 0.3

export const FOCUS_FACT_LABEL_CHARS = 6
export const FOCUS_LABEL_MAX = 40

export function focusFactLabel(label: string): string {
  const text = (label ?? '').trim()
  const at = text.search(/[：:]/)
  const tail = at >= 0 ? text.slice(at + 1).trim() : ''
  return clipGraphemes(graphemeLength(tail) >= 2 ? tail : text, FOCUS_FACT_LABEL_CHARS)
}

export function factLabelFlip(
  screenX: number,
  textWidth: number,
  radius: number,
  canvasWidth: number,
  rightInset: number,
  leftInset = 0,
): boolean {
  const usableRight = canvasWidth - Math.max(0, rightInset)
  const usableLeft = Math.max(0, leftInset)
  const overflows = screenX + radius + 2 + textWidth + 8 > usableRight
  if (!overflows) return false
  return screenX - radius - 2 - textWidth - 8 >= usableLeft
}

export function focusColdAlpha(mix: number): number {
  const m = Math.min(1, Math.max(0, Number.isFinite(mix) ? mix : 1))
  if (m >= 1) return FOCUS_COLD_ALPHA
  if (m <= 0) return 1
  return 1 - (1 - FOCUS_COLD_ALPHA) * m
}

export function focusAlpha(
  id: string,
  o: {
    focus?: ReadonlySet<string> | null
    matches?: ReadonlySet<string> | null
    focusMix?: number
  },
): number {
  if (!o.focus) return 1
  if (o.matches?.has(id)) return 1
  return o.focus.has(id) ? 1 : focusColdAlpha(o.focusMix ?? 1)
}

export function chainDimAlpha(
  id: string,
  o: {
    focus?: ReadonlySet<string> | null
    near?: ReadonlySet<string> | null
    matches?: ReadonlySet<string> | null
    focusMix?: number
    coldDim?: boolean
  },
): number {
  if (!o.coldDim) return 1
  const alpha = focusAlpha(id, o)
  return o.near?.has(id) ? alpha + (1 - alpha) * 0.55 : alpha
}

export const FOCUS_LABEL_DIM_ALPHA = 0.78

export function selectionLabelAlpha(
  id: string,
  o: {
    width: number
    selected?: string | null
    hovered?: string | null
    keyboardFocus?: string | null
    focus?: ReadonlySet<string> | null
    matches?: ReadonlySet<string> | null
    directLabels?: ReadonlySet<string> | null
    showLabels: boolean
  },
): number {
  const readingSelection = o.width >= 800 && Boolean(o.selected && o.focus) && !o.showLabels
  if (!readingSelection) return 1
  if (
    id === o.selected ||
    id === o.hovered ||
    id === o.keyboardFocus ||
    o.focus?.has(id) ||
    o.matches?.has(id) ||
    o.directLabels?.has(id)
  )
    return 1
  return FOCUS_LABEL_DIM_ALPHA
}

export type OriginMarker = 'diamond' | 'circle' | 'double-ring' | null

export function originMarker(origin: IntentOrigin | undefined): OriginMarker {
  switch (origin) {
    case 'commander':
      return 'diamond'
    case 'executor':
      return 'circle'
    case 'operator':
      return 'double-ring'
    default:
      return null
  }
}

export function nodeColor(n: GraphNode, palette = DEFAULT_GRAPH_PALETTE): string {
  if (n.type === 'ghost' || n.type === 'step' || n.type === 'intent') {
    if (n.stopped) return palette.intents.stopped
    return palette.intents[n.status ?? ''] ?? palette.colors.ink3
  }
  if (n.type === 'subagent') return palette.colors.ai
  if (n.type === 'goal') return n.status === 'met' ? palette.goals.met : palette.goals.open
  if (n.type === 'boundary') {
    if (n.boundaryState === 'missing') return palette.boundaries.missing
    if (n.boundaryState === 'withdrawn') return palette.boundaries.withdrawn
    return palette.boundaries.not_loaded
  }
  return palette.facts[n.kind ?? ''] ?? palette.colors.ink3
}

function edgeColor(e: GraphEdge, palette: GraphPalette): string {
  if (runningEdge(e)) return palette.intents.running
  const kind = e.kind
  if (kind === 'intent') {
    if (e.stopped) return palette.intents.stopped
    return palette.intents[e.status ?? ''] ?? palette.colors.ink3
  }
  switch (kind) {
    case 'delegation':
      return palette.colors.ai
    case 'brief':
      return palette.edges.brief
    case 'host':
      return palette.edges.host
    case 'goal':
      return palette.edges.goal
    case 'premise':
      return e.blocked ? palette.edges.premiseBlocked : palette.edges.premise
    case 'reference':
      return palette.edges.reference
    case 'pin':
      return palette.edges.pin
    case 'supports':
      return palette.edges.supports
    default:
      return palette.edges.produced
  }
}

export interface EdgeStyle {
  color: string
  dashed: boolean
}

export function edgeStyle(e: GraphEdge, palette = DEFAULT_GRAPH_PALETTE): EdgeStyle {
  const intentEdge = e.kind === 'intent'
  const dashed =
    (intentEdge &&
      (e.status === 'pending' ||
        e.status === 'waiting' ||
        e.status === 'parked')) ||
    (e.kind === 'premise' && Boolean(e.blocked)) ||
    e.kind === 'reference' ||
    e.kind === 'supports' ||
    e.kind === 'delegation'
  return { color: edgeColor(e, palette), dashed }
}

export function halfExtentX(n: GraphNode, layered: boolean): number {
  if (n.type === 'fact' || n.type === 'ghost') return radiusOf(n)
  if (n.type === 'step') return layered ? Math.max(n.w, 8) : 8
  return Math.max(n.w, radiusOf(n))
}

function boundaryAlong(n: GraphNode, ux: number, uy: number, layered = false, gap = 0): number {
  const pad = Math.max(0, gap)
  if (n.type === 'fact' || n.type === 'ghost') return radiusOf(n) + pad
  if (n.type === 'step' && !layered) return 8 + pad
  const tx = Math.abs(ux) > 1e-6 ? (n.w + pad) / Math.abs(ux) : Infinity
  const ty = Math.abs(uy) > 1e-6 ? (n.h + pad) / Math.abs(uy) : Infinity
  return Math.min(tx, ty)
}

export interface EdgeAnchorGeometry {
  sourceGap?: number
  targetGap?: number
  sourceOffset?: number
  targetOffset?: number
}

export interface EdgeCurve {
  sx: number
  sy: number
  c1x: number
  c1y: number
  c2x: number
  c2y: number
  tx: number
  ty: number
}

export function edgeCurve(
  s: GraphNode,
  t: GraphNode,
  layered: boolean,
  kind: GraphEdge['kind'],
  anchor: EdgeAnchorGeometry = {},
): EdgeCurve {
  const sGap = Math.max(0, anchor.sourceGap ?? 0)
  const tGap = Math.max(0, anchor.targetGap ?? 0)
  if (layered) {
    const sy = s.y + (anchor.sourceOffset ?? 0)
    const ty = t.y + (anchor.targetOffset ?? 0)
    let sx = s.x + halfExtentX(s, true) + sGap
    let tx = t.x - halfExtentX(t, true) - tGap
    if (s.type === 'fact' || s.type === 'ghost') {
      const r = radiusOf(s) + sGap
      sx = s.x + Math.sqrt(Math.max(0, r * r - (sy - s.y) * (sy - s.y)))
    }
    if (t.type === 'fact' || t.type === 'ghost') {
      const r = radiusOf(t) + tGap
      tx = t.x - Math.sqrt(Math.max(0, r * r - (ty - t.y) * (ty - t.y)))
    }
    const dx = tx - sx
    if (dx > 16) {
      return {
        sx,
        sy,
        c1x: sx + dx * 0.45,
        c1y: sy,
        c2x: tx - dx * 0.45,
        c2y: ty,
        tx,
        ty,
      }
    }
  }
  const dx = t.x - s.x
  const dy = t.y - s.y
  const d = Math.max(Math.hypot(dx, dy), 0.001)
  const ux = dx / d
  const uy = dy / d
  const r1 = boundaryAlong(s, ux, uy, layered, sGap)
  const r2 = boundaryAlong(t, ux, uy, layered, tGap)
  const sx = s.x + ux * r1
  const sy = s.y + uy * r1
  const tx = t.x - ux * r2
  const ty = t.y - uy * r2
  const bend = kind === 'brief' ? 0.05 : 0.08
  const mx = (sx + tx) / 2
  const my = (sy + ty) / 2
  const ctrlX = mx - (ty - sy) * bend
  const ctrlY = my + (tx - sx) * bend
  return {
    sx,
    sy,
    c1x: sx + (2 / 3) * (ctrlX - sx),
    c1y: sy + (2 / 3) * (ctrlY - sy),
    c2x: tx + (2 / 3) * (ctrlX - tx),
    c2y: ty + (2 / 3) * (ctrlY - ty),
    tx,
    ty,
  }
}

export const EDGE_NODE_GAP_PX = 3
export const EDGE_PORT_PITCH = 8

export interface EdgePorts {
  source: number
  target: number
}

function portReach(n: GraphNode): number {
  if (n.type === 'fact' || n.type === 'ghost') return radiusOf(n) * 0.6
  return Math.max(0, n.h - 8)
}

export function isLayeredForward(source: GraphNode, target: GraphNode): boolean {
  return target.x - halfExtentX(target, true) - (source.x + halfExtentX(source, true)) > 16
}

export function layeredEdgePorts(
  edges: readonly GraphEdge[],
  byId: ReadonlyMap<string, GraphNode>,
  layered: boolean,
): Map<string, EdgePorts> {
  const ports = new Map<string, EdgePorts>()
  if (!layered) return ports
  const outgoing = new Map<string, GraphEdge[]>()
  const incoming = new Map<string, GraphEdge[]>()
  const add = (groups: Map<string, GraphEdge[]>, id: string, e: GraphEdge) => {
    const list = groups.get(id)
    if (list) list.push(e)
    else groups.set(id, [e])
  }
  for (const e of edges) {
    if (e.layoutOnly) continue
    const s = byId.get(e.source)
    const t = byId.get(e.target)
    if (!s || !t || !isLayeredForward(s, t)) continue
    add(outgoing, s.id, e)
    add(incoming, t.id, e)
  }
  const assign = (groups: Map<string, GraphEdge[]>, end: 'source' | 'target') => {
    for (const [id, list] of groups) {
      const node = byId.get(id)
      if (!node) continue
      const other = (e: GraphEdge) => byId.get(end === 'source' ? e.target : e.source)!
      list.sort((a, b) => {
        const oa = other(a)
        const ob = other(b)
        if (oa.y !== ob.y) return oa.y - ob.y
        if (oa.x !== ob.x) return oa.x - ob.x
        return a.id < b.id ? -1 : a.id > b.id ? 1 : 0
      })
      const reach = portReach(node)
      const pitch = list.length > 1 ? Math.min(EDGE_PORT_PITCH, (2 * reach) / (list.length - 1)) : 0
      for (let i = 0; i < list.length; i++) {
        const e = list[i]
        const p = ports.get(e.id) ?? { source: 0, target: 0 }
        p[end] = (i - (list.length - 1) / 2) * pitch
        ports.set(e.id, p)
      }
    }
  }
  assign(outgoing, 'source')
  assign(incoming, 'target')
  return ports
}

export interface EdgeRingState {
  selected?: string | null
  hovered?: string | null
  keyboardFocus?: string | null
  matches?: ReadonlySet<string> | null
  activeMatch?: string | null
}

export function edgeAnchorGap(n: GraphNode, state: EdgeRingState, camK: number): number {
  const k = Number.isFinite(camK) && camK > 0 ? camK : 1
  const px = (value: number) => value / Math.max(k, 0.35)
  const halfWidth = (value: number) => value / Math.max(k, 0.5) / 2
  const screenHalfWidth = (value: number) => value / k / 2
  let reach = 0
  if (n.id === state.selected) {
    reach = Math.max(reach, px(n.needsReview ? 7 : 3) + screenHalfWidth(n.type === 'fact' ? 1 : 1.6))
  }
  if (n.id === state.keyboardFocus) {
    reach = Math.max(reach, px(4) + halfWidth(2))
  }
  if (n.id !== state.selected) {
    if (n.id === state.hovered || n.id === state.activeMatch || state.matches?.has(n.id)) {
      reach = Math.max(reach, px(2.5) + halfWidth(n.id === state.activeMatch ? 2.2 : 1))
    }
    if (n.id === state.activeMatch) {
      reach = Math.max(reach, px(7) + halfWidth(5))
    }
  }
  if (n.type === 'fact' && n.needsReview) {
    reach = Math.max(reach, 4.5 + halfWidth(1.3))
  }
  return reach + px(EDGE_NODE_GAP_PX)
}

export function edgeHitAnchor(
  ports: ReadonlyMap<string, EdgePorts> | null | undefined,
  edgeId: string,
): EdgeAnchorGeometry {
  const port = ports?.get(edgeId)
  return {
    sourceGap: EDGE_NODE_GAP_PX,
    targetGap: EDGE_NODE_GAP_PX,
    sourceOffset: port?.source ?? 0,
    targetOffset: port?.target ?? 0,
  }
}

export function pointOnCurve(c: EdgeCurve, t: number): { x: number; y: number } {
  const inv = 1 - t
  const a = inv * inv * inv
  const b = 3 * inv * inv * t
  const d = 3 * inv * t * t
  const e = t * t * t
  return {
    x: a * c.sx + b * c.c1x + d * c.c2x + e * c.tx,
    y: a * c.sy + b * c.c1y + d * c.c2y + e * c.ty,
  }
}

export interface Viewport {
  x0: number
  y0: number
  x1: number
  y1: number
}

export const VIEWPORT_MARGIN = 80

export function viewportOf(cam: Camera, width: number, height: number): Viewport {
  const k = Math.max(cam.k, 0.001)
  return {
    x0: -cam.x / k - VIEWPORT_MARGIN,
    y0: -cam.y / k - VIEWPORT_MARGIN,
    x1: (width - cam.x) / k + VIEWPORT_MARGIN,
    y1: (height - cam.y) / k + VIEWPORT_MARGIN,
  }
}

function pointInViewport(x: number, y: number, vp: Viewport): boolean {
  return x >= vp.x0 && x <= vp.x1 && y >= vp.y0 && y <= vp.y1
}

function nodeHalfW(n: GraphNode): number {
  if (n.type === 'fact' || n.type === 'ghost') return radiusOf(n)
  return Math.max(n.w, radiusOf(n))
}

function nodeHalfH(n: GraphNode): number {
  if (n.type === 'fact' || n.type === 'ghost') return radiusOf(n)
  return Math.max(n.h, radiusOf(n))
}

export function isNodeVisible(n: GraphNode, vp: Viewport): boolean {
  return (
    n.x + nodeHalfW(n) >= vp.x0 &&
    n.x - nodeHalfW(n) <= vp.x1 &&
    n.y + nodeHalfH(n) >= vp.y0 &&
    n.y - nodeHalfH(n) <= vp.y1
  )
}

function curveInViewport(c: EdgeCurve, vp: Viewport): boolean {
  const minX = Math.min(c.sx, c.c1x, c.c2x, c.tx)
  const maxX = Math.max(c.sx, c.c1x, c.c2x, c.tx)
  if (maxX < vp.x0 || minX > vp.x1) return false
  const minY = Math.min(c.sy, c.c1y, c.c2y, c.ty)
  const maxY = Math.max(c.sy, c.c1y, c.c2y, c.ty)
  return !(maxY < vp.y0 || minY > vp.y1)
}

export function isEdgeVisible(
  s: GraphNode,
  t: GraphNode,
  kind: GraphEdge['kind'],
  layered: boolean,
  vp: Viewport,
): boolean {
  return curveInViewport(edgeCurve(s, t, layered, kind), vp)
}

export function clipNodes(nodes: readonly GraphNode[], vp: Viewport): GraphNode[] {
  return clipInto(nodes, vp, [])
}

function clipInto(nodes: readonly GraphNode[], vp: Viewport, out: GraphNode[]): GraphNode[] {
  out.length = 0
  for (const n of nodes) if (isNodeVisible(n, vp)) out.push(n)
  return out
}

const visibleBuffer: GraphNode[] = []

export const LOD_SHAPES_K = 0.22
export const LOD_FACT_LABEL_K = 1.25
const LOD_HELPER_COUNT_K = 1.05

export interface Lod {
  shapes: boolean
  factLabels: boolean
  maxLabels: number
}

export function lod(camK: number, flags: { layered: boolean; showLabels: boolean }): Lod {
  const k = Number.isFinite(camK) && camK > 0 ? camK : 1
  const shapesFrom = flags.layered ? LOD_SHAPES_K * 0.7 : LOD_SHAPES_K
  const shapes = k >= shapesFrom
  const factLabels = k >= LOD_FACT_LABEL_K
  const maxLabels = k >= 1.6 ? 160 : k >= 1.1 ? 90 : k >= 0.7 ? 48 : k >= 0.4 ? 24 : 12
  return { shapes, factLabels, maxLabels }
}

export interface Box {
  x1: number
  y1: number
  x2: number
  y2: number
}

export const BOX_CELL = 64
const MAX_BUCKET_CELLS = 256
const MAX_QUERY_CELLS = 1024

export class BoxGrid {
  private readonly cell: number
  private readonly buckets = new Map<string, Box[]>()
  private readonly wide: Box[] = []
  private readonly all: Box[] = []

  constructor(cell = BOX_CELL) {
    this.cell = Number.isFinite(cell) && cell > 0 ? cell : BOX_CELL
  }

  get size(): number {
    return this.all.length
  }

  clear(): void {
    this.buckets.clear()
    this.wide.length = 0
    this.all.length = 0
  }

  insert(box: Box): void {
    this.all.push(box)
    const c = this.cell
    if (
      !Number.isFinite(box.x1) ||
      !Number.isFinite(box.y1) ||
      !Number.isFinite(box.x2) ||
      !Number.isFinite(box.y2)
    ) {
      this.wide.push(box)
      return
    }
    const cx0 = Math.floor(box.x1 / c)
    const cx1 = Math.floor(box.x2 / c)
    const cy0 = Math.floor(box.y1 / c)
    const cy1 = Math.floor(box.y2 / c)
    if ((cx1 - cx0 + 1) * (cy1 - cy0 + 1) > MAX_BUCKET_CELLS) {
      this.wide.push(box)
      return
    }
    for (let cx = cx0; cx <= cx1; cx++) {
      for (let cy = cy0; cy <= cy1; cy++) {
        const key = `${cx},${cy}`
        const list = this.buckets.get(key)
        if (list) list.push(box)
        else this.buckets.set(key, [box])
      }
    }
  }

  overlaps(box: Box, pad = 0): boolean {
    if (this.all.length === 0) return false
    const c = this.cell
    const qx0 = box.x1 - pad
    const qy0 = box.y1 - pad
    const qx1 = box.x2 + pad
    const qy1 = box.y2 + pad
    if (!Number.isFinite(qx0) || !Number.isFinite(qy0) || !Number.isFinite(qx1) || !Number.isFinite(qy1)) {
      return this.linear(box, pad)
    }
    const cx0 = Math.floor(qx0 / c)
    const cx1 = Math.floor(qx1 / c)
    const cy0 = Math.floor(qy0 / c)
    const cy1 = Math.floor(qy1 / c)
    if ((cx1 - cx0 + 1) * (cy1 - cy0 + 1) > MAX_QUERY_CELLS) return this.linear(box, pad)
    for (let cx = cx0; cx <= cx1; cx++) {
      for (let cy = cy0; cy <= cy1; cy++) {
        const list = this.buckets.get(`${cx},${cy}`)
        if (!list) continue
        for (const b of list) if (boxesOverlap(box, b, pad)) return true
      }
    }
    for (const b of this.wide) if (boxesOverlap(box, b, pad)) return true
    return false
  }

  private linear(box: Box, pad: number): boolean {
    for (const b of this.all) if (boxesOverlap(box, b, pad)) return true
    return false
  }
}

function boxesOverlap(a: Box, b: Box, pad: number): boolean {
  return a.x1 < b.x2 + pad && a.x2 > b.x1 - pad && a.y1 < b.y2 + pad && a.y2 > b.y1 - pad
}

export class GeometryCache<V> {
  private readonly values = new Map<string, V>()
  private identity = ''

  get size(): number {
    return this.values.size
  }

  get currentIdentity(): string {
    return this.identity
  }

  has(key: string): boolean {
    return this.values.has(key)
  }

  get(key: string): V | undefined {
    return this.values.get(key)
  }

  set(key: string, value: V): void {
    this.values.set(key, value)
  }

  clear(): void {
    this.values.clear()
  }

  begin(identity: string): boolean {
    if (identity === this.identity) return false
    this.identity = identity
    this.values.clear()
    return true
  }
}

const identityMemo = new WeakMap<readonly GraphEdge[], string>()

function hashEdges(edges: readonly GraphEdge[]): string {
  let h = 2166136261
  for (const e of edges) {
    const id = e.id
    for (let i = 0; i < id.length; i++) {
      h ^= id.charCodeAt(i)
      h = Math.imul(h, 16777619)
    }
    const kind = e.kind
    for (let i = 0; i < kind.length; i++) {
      h ^= kind.charCodeAt(i)
      h = Math.imul(h, 16777619)
    }
  }
  return (h >>> 0).toString(36)
}

export function edgeSetIdentity(edges: readonly GraphEdge[], layered: boolean): string {
  let base = identityMemo.get(edges)
  if (base === undefined) {
    base = `${edges.length}:${hashEdges(edges)}`
    identityMemo.set(edges, base)
  }
  return `${layered ? 'layered' : 'force'}:${base}`
}

export function cachedEdgeCurve(
  cache: GeometryCache<EdgeCurve>,
  edge: GraphEdge,
  source: GraphNode,
  target: GraphNode,
  layered: boolean,
  reuse: boolean,
  anchor: EdgeAnchorGeometry = {},
): EdgeCurve {
  if (!reuse) return edgeCurve(source, target, layered, edge.kind, anchor)
  const hit = cache.get(edge.id)
  if (hit) return hit
  const curve = edgeCurve(source, target, layered, edge.kind, anchor)
  cache.set(edge.id, curve)
  return curve
}

const curveCache = new GeometryCache<EdgeCurve>()
let curveOwner: symbol | undefined

const BACKGROUND_GAP = 26
const patternCache = new WeakMap<CanvasRenderingContext2D, { color: string; pattern: CanvasPattern | null }>()

function dotPattern(ctx: CanvasRenderingContext2D, color: string): CanvasPattern | null {
  const cached = patternCache.get(ctx)
  if (cached?.color === color) return cached.pattern
  let pattern: CanvasPattern | null = null
  try {
    const doc = typeof document !== 'undefined' ? document : null
    if (doc) {
      const tile = doc.createElement('canvas')
      tile.width = BACKGROUND_GAP
      tile.height = BACKGROUND_GAP
      const tileCtx = tile.getContext('2d')
      if (tileCtx) {
        tileCtx.fillStyle = color
        tileCtx.fillRect(0, 0, 1, 1)
        pattern = ctx.createPattern(tile, 'repeat')
      }
    }
  } catch {
    pattern = null
  }
  patternCache.set(ctx, { color, pattern })
  return pattern
}

function paintBackground(
  ctx: CanvasRenderingContext2D,
  width: number,
  height: number,
  cam: Camera,
  palette: GraphPalette,
): void {
  const ox = cam.x % BACKGROUND_GAP
  const oy = cam.y % BACKGROUND_GAP
  ctx.fillStyle = palette.colors.background
  ctx.fillRect(0, 0, width, height)
  const pattern = dotPattern(ctx, palette.dots)
  if (pattern) {
    ctx.save()
    ctx.fillStyle = pattern
    ctx.translate(ox, oy)
    ctx.fillRect(-BACKGROUND_GAP, -BACKGROUND_GAP, width + BACKGROUND_GAP * 2, height + BACKGROUND_GAP * 2)
    ctx.restore()
    return
  }
  ctx.fillStyle = palette.dots
  for (let x = ox; x < width; x += BACKGROUND_GAP) {
    for (let y = oy; y < height; y += BACKGROUND_GAP) {
      ctx.fillRect(x, y, 1, 1)
    }
  }
}

function hashString(s: string): number {
  let h = 2166136261
  for (let i = 0; i < s.length; i++) {
    h ^= s.charCodeAt(i)
    h = Math.imul(h, 16777619)
  }
  return (h >>> 0) / 4294967295
}

const TAU = Math.PI * 2
function screenPad(camK: number, pixels: number): number {
  return pixels / Math.max(camK, 0.35)
}

function drawStatusCross(
  ctx: CanvasRenderingContext2D,
  n: GraphNode,
  radius: number,
  camK: number,
  background: string,
): void {
  const d = radius * 0.6
  ctx.beginPath()
  ctx.moveTo(n.x - d, n.y - d)
  ctx.lineTo(n.x + d, n.y + d)
  ctx.moveTo(n.x + d, n.y - d)
  ctx.lineTo(n.x - d, n.y + d)
  ctx.strokeStyle = background
  ctx.lineWidth = 1.6 / Math.max(camK, 0.5)
  ctx.stroke()
}

function nodeRing(ctx: CanvasRenderingContext2D, n: GraphNode, layered: boolean, pad: number): void {
  ctx.beginPath()
  if (n.type === 'fact' || n.type === 'ghost') {
    ctx.arc(n.x, n.y, radiusOf(n) + pad, 0, TAU)
    return
  }
  if (n.type === 'step' && !layered) {
    const half = 7 * 0.72 + pad
    ctx.save()
    ctx.translate(n.x, n.y)
    ctx.rotate(Math.PI / 4)
    roundRect(ctx, -half, -half, 2 * half, 2 * half, 3)
    ctx.restore()
    return
  }
  roundRect(ctx, n.x - n.w - pad, n.y - n.h - pad, 2 * n.w + 2 * pad, 2 * n.h + 2 * pad, 9)
}

function paintMessagePulses(o: PaintOptions, vp: Viewport, shapes: boolean, color: string) {
  const { ctx, cam, time, motion, byId } = o
  const pixel = 1 / cam.k
  const ring = (node: GraphNode, distance: number, alpha: number) => {
    if (shapes) nodeRing(ctx, node, o.layered, distance * pixel)
    else {
      ctx.beginPath()
      ctx.arc(node.x, node.y, dotRadius(node, cam.k) + distance * pixel, 0, TAU)
    }
    ctx.globalAlpha = alpha
    ctx.stroke()
  }
  ctx.save()
  ctx.setLineDash([])
  ctx.strokeStyle = color
  ctx.fillStyle = color
  ctx.lineCap = 'round'
  ctx.lineWidth = 1.65 * pixel
  for (const pulse of o.messagePulses ?? []) {
    const progress = (time - pulse.startedAt) / MESSAGE_PULSE_MS
    if (progress < 0 || progress >= 1) continue
    const source = byId.get(pulse.from)
    const target = byId.get(pulse.to)
    if (!source || !target || (!isNodeVisible(source, vp) && !isNodeVisible(target, vp))) continue
    if (!motion) {
      ring(source, 5, 0.85)
      ring(target, 5, 0.85)
      continue
    }
    if (progress < 0.36) ring(source, 4 + 11 * progress, 0.9 * (1 - progress / 0.36))
    if (progress >= 0.56) {
      const landed = (progress - 0.56) / 0.44
      ring(target, 4 + 15 * landed, 0.95 * (1 - landed))
    }
    if (progress > 0.76) continue

    const travel = Math.min(1, progress / 0.65)
    const sourceWidth = (shapes ? halfExtentX(source, o.layered) : dotRadius(source, cam.k)) + 4 * pixel
    const targetWidth = (shapes ? halfExtentX(target, o.layered) : dotRadius(target, cam.k)) + 4 * pixel
    const across = Math.abs(target.x - source.x) > sourceWidth + targetWidth
    const roomOnRight = Math.max(source.x + sourceWidth, target.x + targetWidth) + 32 * pixel < vp.x1
    const side = across ? Math.sign(target.x - source.x) : (roomOnRight ? 1 : -1)
    const sx = source.x + side * sourceWidth
    const tx = target.x + (across ? -side : side) * targetWidth
    const dx = tx - sx
    const dy = target.y - source.y
    const bend = across
      ? Math.min(0.24, 54 * pixel / Math.max(1, Math.hypot(dx, dy)))
      : -side * Math.sign(dy) * Math.min(0.5, 32 * pixel / Math.max(1, Math.abs(dy)))
    const point = (t: number) => ({
      x: sx + dx * t - dy * bend * 4 * t * (1 - t),
      y: source.y + dy * t + dx * bend * 4 * t * (1 - t),
    })
    const tailT = Math.max(0, travel - 0.21)
    const tail = point(tailT)
    const middle = point((tailT + travel) / 2)
    const head = point(travel)
    ctx.globalAlpha = 0.62 * Math.min(1, (0.76 - progress) / 0.11)
    ctx.beginPath()
    ctx.moveTo(tail.x, tail.y)
    ctx.quadraticCurveTo(2 * middle.x - (tail.x + head.x) / 2, 2 * middle.y - (tail.y + head.y) / 2, head.x, head.y)
    ctx.stroke()
    ctx.beginPath()
    ctx.arc(head.x, head.y, 2.6 * pixel, 0, TAU)
    ctx.fill()
  }
  ctx.restore()
}

function traceCurve(ctx: CanvasRenderingContext2D, c: EdgeCurve, dx = 0, dy = 0): void {
  ctx.beginPath()
  ctx.moveTo(c.sx + dx, c.sy + dy)
  ctx.bezierCurveTo(c.c1x + dx, c.c1y + dy, c.c2x + dx, c.c2y + dy, c.tx + dx, c.ty + dy)
}

const FIT_CACHE_LIMIT = 2048
const fitCache = new Map<string, string>()

export function fitText(ctx: CanvasRenderingContext2D, text: string, maxW: number): string {
  const key = `${ctx.font}\u0000${maxW}\u0000${text}`
  const cached = fitCache.get(key)
  if (cached !== undefined) return cached
  const out = fitGraphemes(text, (value) => ctx.measureText(value).width, maxW)
  if (fitCache.size >= FIT_CACHE_LIMIT) fitCache.clear()
  fitCache.set(key, out)
  return out
}

const WIDTH_CACHE_LIMIT = 4096
const widthCache = new Map<string, number>()

export function textWidth(ctx: CanvasRenderingContext2D, text: string): number {
  const key = `${ctx.font}\u0000${text}`
  const cached = widthCache.get(key)
  if (cached !== undefined) return cached
  const width = ctx.measureText(text).width
  if (widthCache.size >= WIDTH_CACHE_LIMIT) widthCache.clear()
  widthCache.set(key, width)
  return width
}

export const NODE_TEXT = {
  title: '600 13px "Inter","PingFang SC","Microsoft YaHei",sans-serif',
  model: '500 12px "Inter","PingFang SC","Microsoft YaHei",sans-serif',
  titleHeight: 18,
  modelHeight: 16,
}

export const PILL_TEXT_W = 232
export const PILL_MAX_LINES = 3

const WRAP_BREAK_BEFORE = /[，。；：、！？）】」』》]/u

export function wrapText(
  ctx: CanvasRenderingContext2D,
  text: string,
  maxW: number,
  maxLines: number,
): string[] {
  const trimmed = text.trim()
  if (!trimmed) return ['']
  if (ctx.measureText(trimmed).width <= maxW) return [trimmed]

  const tokens = trimmed.match(/[\u3000-\u303f\u3400-\u4dbf\u4e00-\u9fff\uf900-\ufaff]|[^\s\u3000-\u303f\u3400-\u4dbf\u4e00-\u9fff\uf900-\ufaff]+|\s+/gu) ?? [trimmed]
  const lines: string[] = []
  let line = ''
  const flush = () => {
    if (line.trim()) lines.push(line.trim())
    line = ''
  }
  const pushChars = (token: string) => {
    for (const ch of graphemeList(token)) {
      if (line && ctx.measureText(line + ch).width > maxW) flush()
      line += ch
    }
  }
  for (const token of tokens) {
    if (/^\s+$/u.test(token)) {
      if (line) line += ' '
      continue
    }
    if (ctx.measureText(line + token).width <= maxW) {
      line += token
      continue
    }
    if (ctx.measureText(token).width > maxW) {
      if (line) flush()
      pushChars(token)
      continue
    }
    if (WRAP_BREAK_BEFORE.test(token)) {
      if (line && ctx.measureText(line + token).width <= maxW) {
        line += token
        continue
      }
    }
    flush()
    line = token
  }
  flush()

  if (lines.length <= maxLines) return lines
  const kept = lines.slice(0, maxLines)
  kept[maxLines - 1] = fitText(ctx, lines.slice(maxLines - 1).join(''), maxW)
  return kept
}

function idleFocus(o: PaintOptions): Set<string> | null {
  if (o.matches?.size) {
    const ids = new Set<string>()
    for (const id of o.matches) if (isRevealed(o.timeGate, id)) ids.add(id)
    return ids.size ? ids : null
  }
  const ids = new Set<string>()
  for (const n of o.nodes) {
    if (!isRevealed(o.timeGate, n.id)) continue
    const running = (n.type === 'step' || n.type === 'intent') && n.status === 'running' && !n.stopped
    if (running) ids.add(n.id)
  }
  return ids.size ? ids : null
}

const edgeWidths = { background: 1.15, normal: 1.35, running: 1.6, path: 1.75, preview: 2.05, selected: 2.45, shared: 3 }
type EdgeLayer = keyof typeof edgeWidths
const edgeLayers = Object.keys(edgeWidths) as EdgeLayer[]

function edgeLayer(e: GraphEdge, o: PaintOptions, pointer: string | null, idle: Set<string> | null): EdgeLayer {
  const preview = touchesEdge(e, pointer)
  if (touchesEdge(e, o.selected)) return preview && pointer !== o.selected ? 'shared' : 'selected'
  if (preview) return 'preview'
  if (o.matches?.has(e.id)) return 'preview'
  if (o.chainEdges?.has(e.id) || idle?.has(e.source) || idle?.has(e.target)) return 'path'
  if (runningEdge(e)) return 'running'
  return e.kind === 'intent' || e.kind === 'pin' || e.kind === 'delegation' ? 'normal' : 'background'
}

export function touchesEdge(edge: Pick<GraphEdge, 'id' | 'source' | 'target'>, id?: string | null) {
  return !!id && (edge.id === id || edge.source === id || edge.target === id)
}

export function factPremiseFilter(selected: string | null, showAll = false) {
  if (showAll) return undefined
  return (edge: GraphEdge) =>
    !isFactPremiseEdge(edge) || edge.source === selected || edge.target === selected
}

export function relatedEdges(
  selected: string | null,
  pointer: string | null,
  focusEdges?: ReadonlySet<string> | null,
) {
  return (edge: GraphEdge) =>
    runningEdge(edge)
    || (focusEdges?.has(edge.id) ?? false)
    || touchesEdge(edge, selected)
    || touchesEdge(edge, pointer)
}

export function paint(o: PaintOptions) {
  const { ctx, width, height, dpr, cam, nodes, edges, byId, palette = DEFAULT_GRAPH_PALETTE } = o
  const { colors, rings } = palette
  ctx.setTransform(dpr, 0, 0, dpr, 0, 0)
  ctx.globalAlpha = 1
  paintBackground(ctx, width, height, cam, palette)

  const vp = viewportOf(cam, width, height)
  const level = lod(cam.k, { layered: o.layered, showLabels: o.showLabels })
  const readingSelection = width >= 800 && Boolean(o.selected && o.focus) && !o.showLabels
  const directLabels = readingSelection && o.relationLabels && o.relationLabels.size <= FOCUS_LABEL_MAX
    ? o.relationLabels
    : undefined
  const labelOptions = {
    width,
    selected: o.selected,
    hovered: o.hovered,
    keyboardFocus: o.keyboardFocus,
    focus: o.focus,
    matches: o.matches,
    directLabels,
    showLabels: o.showLabels,
  }

  ctx.save()
  ctx.translate(cam.x, cam.y)
  ctx.scale(cam.k, cam.k)

  const pointer = o.hovered || o.keyboardFocus || null
  const subject = o.selected || pointer
  const idle = o.coldDim && !subject && !o.focus ? idleFocus(o) : null
  const focus = o.focus ?? (subject ? new Set([subject]) : idle)
  const cold = o.coldDim && focus ? 1 - focusColdAlpha(o.focusMix ?? 1) : 0
  const adjacent = new Set<string>()
  const inChain = (id: string) => focus?.has(id) || o.near?.has(id)
  const dimOptions = { focus, near: o.near, matches: o.matches, focusMix: o.focusMix, coldDim: o.coldDim }
  const dim = (id: string): number =>
    id === pointer || id === o.keyboardFocus || id === o.selected || adjacent.has(id)
      ? 1 : chainDimAlpha(id, dimOptions)
  const labelAlpha = (id: string): number =>
    adjacent.has(id) ? 1 : Math.max(0.55, Math.min(dim(id), selectionLabelAlpha(id, labelOptions)))
  const fadeIn = (id: string) => {
    if (!o.motion) return 1
    const t = o.appear.get(id)
    if (t === undefined) return 1
    return Math.min(1, Math.max(0, (o.time - t) / 380))
  }

  const visible = clipInto(nodes, vp, visibleBuffer)
  if (o.timeGate) {
    const gate = o.timeGate
    let kept = 0
    for (const n of visible) if (revealedIn(gate.rank, gate.cursor, n.id)) visible[kept++] = n
    visible.length = kept
  }

  const orbit = Boolean(o.orbits?.length)
  if (orbit) {
    const outer = Math.hypot(Math.max(Math.abs(vp.x0), Math.abs(vp.x1)), Math.max(Math.abs(vp.y0), Math.abs(vp.y1)))
    const inner = Math.hypot(Math.max(0, vp.x0, -vp.x1), Math.max(0, vp.y0, -vp.y1))
    ctx.save()
    for (const radius of o.orbits!) {
      if (radius < inner - 10 / cam.k) continue
      if (radius > outer + 10 / cam.k) break
      ctx.beginPath()
      ctx.arc(0, 0, radius, 0, TAU)
      ctx.strokeStyle = colors.info
      ctx.globalAlpha = 0.16
      ctx.lineWidth = 1 / cam.k
      ctx.stroke()
    }
    ctx.restore()
  }

  const firstLane = o.layered ? firstVisibleLane(o.bands, vp.x0) : 0
  if (o.layered && o.bands.length > 0) {
    const top = -cam.y / Math.max(cam.k, 0.001) - 40
    const bottom = (height - cam.y) / Math.max(cam.k, 0.001) + 40
    for (let i = firstLane; i < o.bands.length; i++) {
      const left = i === 0 ? o.bands[0].x1 - 60 : laneEnd(o.bands, i - 1)
      if (left > vp.x1) break
      const right = laneEnd(o.bands, i)
      if (i % 2 === 0) {
        ctx.fillStyle = palette.band
        ctx.fillRect(left, top, right - left, bottom - top)
      }
      if (i < o.bands.length - 1) {
        ctx.strokeStyle = palette.divider
        ctx.lineWidth = 1 / Math.max(cam.k, 0.5)
        ctx.setLineDash([2 / cam.k, 8 / cam.k])
        ctx.beginPath()
        ctx.moveTo(right, top)
        ctx.lineTo(right, bottom)
        ctx.stroke()
        ctx.setLineDash([])
      }
    }
  }

  const boxes = new BoxGrid(BOX_CELL / Math.min(1, cam.k))
  if (level.shapes || !o.layered || orbit) for (const n of visible) {
    if (n.type === 'subagent' || n.type === 'project' || n.type === 'goal' || (o.layered && n.type === 'step')) {
      boxes.insert({ x1: n.x - n.w - 6, y1: n.y - n.h - 6, x2: n.x + n.w + 6, y2: n.y + n.h + 6 })
    } else if (n.type === 'fact') {
      const r = radiusOf(n)
      boxes.insert({ x1: n.x - r, y1: n.y - r, x2: n.x + r, y2: n.y + r })
    } else if (n.type === 'step') {
      boxes.insert({ x1: n.x - 10, y1: n.y - 10, x2: n.x + 10, y2: n.y + 10 })
    } else {
      boxes.insert({ x1: n.x - 9, y1: n.y - 9, x2: n.x + 9, y2: n.y + 9 })
    }
  }

  let remainingFacts = level.maxLabels
  const drawFactLabel = (n: GraphNode, alpha: number, tier: 'always' | 'focus' | 'budget'): void => {
    if (tier === 'budget' && remainingFacts <= 0) return
    const r = radiusOf(n)
    ctx.font = '500 13px "Inter","PingFang SC","Microsoft YaHei",sans-serif'
    ctx.textAlign = 'left'
    ctx.textBaseline = 'middle'
    if (o.pathMode) {
      const label = fitText(ctx, n.label, 132)
      const labelWidth = ctx.measureText(label).width
      const y = n.y + r + 24
      const box = { x1: n.x - labelWidth / 2 - 4, x2: n.x + labelWidth / 2 + 4, y1: y - 8, y2: y + 8 }
      if (tier !== 'always' && boxes.overlaps(box, 2)) return
      boxes.insert(box)
      ctx.globalAlpha = alpha * 0.92
      ctx.fillStyle = palette.labelBg
      ctx.fillRect(box.x1, box.y1, box.x2 - box.x1, box.y2 - box.y1)
      ctx.textAlign = 'center'
      ctx.fillStyle = palette.labelInk
      ctx.fillText(label, n.x, y)
      return
    }
    const text = tier === 'always' ? fitText(ctx, n.label, 260)
      : tier === 'focus' ? focusFactLabel(n.label) : clipGraphemes(n.label, 26)
    const w = textWidth(ctx, text)
    if (tier === 'always' && level.shapes) {
      const left = ((o.leftInset ?? 0) - cam.x) / cam.k
      const right = (width - (o.rightInset ?? 0) - cam.x) / cam.k
      const x = Math.max(left + w / 2 + 4, Math.min(n.x, right - w / 2 - 4))
      for (const y of [n.y - r - 18, n.y + r + 18, n.y - r - 36, n.y + r + 36]) {
        const box = { x1: x - w / 2 - 4, y1: y - 9, x2: x + w / 2 + 4, y2: y + 9 }
        if (box.x2 > right || box.y1 * cam.k + cam.y < 0 || box.y2 * cam.k + cam.y > height || boxes.overlaps(box, 2)) continue
        boxes.insert(box)
        ctx.globalAlpha = alpha
        ctx.fillStyle = palette.labelBg
        ctx.beginPath()
        roundRect(ctx, box.x1, box.y1, w + 8, 18, 4)
        ctx.fill()
        ctx.fillStyle = palette.labelInk
        ctx.textAlign = 'center'
        ctx.fillText(text, x, y)
        return
      }
    }
    const flip = factLabelFlip(n.x * cam.k + cam.x, w * cam.k, r * cam.k, width, o.rightInset ?? 0, o.leftInset ?? 0)
    const box = flip
      ? { x1: n.x - r - 2 - w - 8, y1: n.y - 10, x2: n.x - r - 2, y2: n.y + 10 }
      : { x1: n.x + r + 2, y1: n.y - 10, x2: n.x + r + 2 + w + 8, y2: n.y + 10 }
    if (tier !== 'always' && boxes.overlaps(box, 2)) return
    if (tier === 'budget') remainingFacts--
    boxes.insert(box)
    ctx.globalAlpha = alpha * 0.92
    ctx.fillStyle = palette.labelBg
    if (flip) {
      ctx.fillRect(n.x - r - 4 - w - 6, n.y - 8, w + 6, 16)
      ctx.fillStyle = palette.labelInk
      ctx.textAlign = 'right'
      ctx.fillText(text, n.x - r - 7, n.y + 0.5)
    } else {
      ctx.fillRect(n.x + r + 4, n.y - 8, w + 6, 16)
      ctx.fillStyle = palette.labelInk
      ctx.fillText(text, n.x + r + 7, n.y + 0.5)
    }
  }

  const reuse = o.settled
  if (curveOwner !== o.geometryOwner) {
    curveOwner = o.geometryOwner
    curveCache.clear()
  }
  const ringState: EdgeRingState = {
    selected: o.selected,
    hovered: o.hovered,
    keyboardFocus: o.keyboardFocus,
    matches: o.matches,
    activeMatch: o.activeMatch,
  }
  const gapCache = new Map<string, number>()
  const gapOf = (n: GraphNode): number => {
    const cached = gapCache.get(n.id)
    if (cached !== undefined) return cached
    const gap = edgeAnchorGap(n, ringState, cam.k)
    gapCache.set(n.id, gap)
    return gap
  }
  const ports = layeredEdgePorts(edges, byId, o.layered)
  const anchorOf = (e: GraphEdge, s: GraphNode, t: GraphNode): EdgeAnchorGeometry => ({
    sourceGap: gapOf(s),
    targetGap: gapOf(t),
    sourceOffset: ports.get(e.id)?.source ?? 0,
    targetOffset: ports.get(e.id)?.target ?? 0,
  })
  const matchKey = o.matches ? [...o.matches].join('\u0000') : ''
  curveCache.begin(
    `${edgeSetIdentity(edges, o.layered)}|${cam.k}|${o.selected ?? ''}|${o.hovered ?? ''}|` +
      `${o.keyboardFocus ?? ''}|${o.activeMatch ?? ''}|${matchKey}`,
  )
  if (!reuse) curveCache.clear()

  const namedEdges: GraphEdge[] = []
  const groups = new Map<EdgeLayer, GraphEdge[]>()
  for (const e of edges) {
    if (e.layoutOnly || (o.edgeVisible && !o.edgeVisible(e))) continue
    const layer = edgeLayer(e, o, pointer, idle)
    const group = groups.get(layer)
    if (group) group.push(e)
    else groups.set(layer, [e])
  }
  for (const layer of edgeLayers) {
    const group = groups.get(layer)
    if (!group) continue
    for (const e of group) drawEdge(e, layer)
  }

  function drawEdge(e: GraphEdge, layer: EdgeLayer) {
    const s = byId.get(e.source)
    const t = byId.get(e.target)
    if (!s || !t || !isRevealed(o.timeGate, s.id) || !isRevealed(o.timeGate, t.id)) return
    if (
      (s.x < vp.x0 && t.x < vp.x0) ||
      (s.x > vp.x1 && t.x > vp.x1) ||
      (s.y < vp.y0 && t.y < vp.y0) ||
      (s.y > vp.y1 && t.y > vp.y1)
    ) {
      return
    }
    const curve = cachedEdgeCurve(curveCache, e, s, t, o.layered, reuse, anchorOf(e, s, t))
    if (!curveInViewport(curve, vp)) return
    const picked = layer === 'selected' || layer === 'shared'
    const direct = picked || layer === 'preview'
    const path = layer === 'path'
    const active = direct || path || layer === 'running'
    const kind = e.kind
    if (e.id === o.selected || e.id === o.hovered) namedEdges.push(e)

    if (direct || (idle && path)) {
      adjacent.add(s.id)
      adjacent.add(t.id)
    }
    const running = runningEdge(e)
    const contrast = picked ? 1
      : layer === 'preview' ? (o.matches?.has(e.id) ? 1 : !o.selected ? 1 : o.chainEdges?.has(e.id) ? 0.94 : 0.76)
      : path ? (idle ? 1 : 0.84)
      : !focus ? (running ? 1 : e.mainLine ? 0.84 : 0.64)
      : running ? 0.58 - cold * 0.36
      : inChain(s.id) && inChain(t.id) ? 0.48 - cold * 0.16
      : 0.36 - cold * 0.29
    const alpha = contrast * Math.min(fadeIn(s.id), fadeIn(t.id))
    const intentEdge = kind === 'intent'
    const fan = intentEdge && t.type === 'fact'
    const emphasized = active || e.mainLine === true
    const lineWidth = !active && fan ? 1.05 : edgeWidths[layer]

    if (!running && (!level.shapes || ((orbit || (o.layered && cam.k < 0.55)) && !emphasized))) {
      ctx.globalAlpha = alpha * (emphasized ? 1 : orbit ? 0.45 : 0.55)
      ctx.strokeStyle = edgeColor(e, palette)
      ctx.lineWidth = active ? lineWidth / cam.k
        : orbit ? (emphasized ? 1.6 : 0.9) / cam.k : 1.1 / Math.max(cam.k, 0.5)
      ctx.setLineDash(level.shapes && edgeStyle(e, palette).dashed ? [4 / cam.k, 4 / cam.k] : [])
      ctx.lineDashOffset = 0
      traceCurve(ctx, curve)
      ctx.stroke()
      return
    }

    const style = edgeStyle(e, palette)
    const scale = running ? cam.k : Math.max(cam.k, 0.5)
    ctx.globalAlpha = alpha * (!active && kind === 'delegation' ? 0.58 : fan && !active ? 0.85 : 1)
    ctx.strokeStyle = style.color
    ctx.lineWidth = (kind === 'pin' ? (active ? lineWidth * 0.65 : 0.95) : lineWidth) / scale
    const dashed = style.dashed
    ctx.setLineDash(
      kind === 'reference'
          ? [8 / cam.k, 4 / cam.k]
          : kind === 'supports'
            ? [3 / cam.k, 4 / cam.k]
            : kind === 'premise' && e.blocked
              ? [2 / cam.k, 3 / cam.k]
              : dashed
                ? [8 / cam.k, 4 / cam.k]
                : running
                  ? [10 / cam.k, 5 / cam.k]
                  : kind === 'host'
                    ? [2 / cam.k, 3 / cam.k]
                    : [],
    )
    ctx.lineDashOffset = running && o.motion
      ? -((o.time / 45) % 15) / cam.k
      : 0
    if (kind !== 'pin') {
      traceCurve(ctx, curve)
      ctx.stroke()
    }

    if (kind === 'pin') {
      const dx = t.x - s.x
      const dy = t.y - s.y
      const len = Math.max(Math.hypot(dx, dy), 0.001)
      const off = 1.5 / Math.max(cam.k, 0.5)
      const ox = (-dy / len) * off
      const oy = (dx / len) * off
      traceCurve(ctx, curve, ox, oy)
      ctx.stroke()
      traceCurve(ctx, curve, -ox, -oy)
      ctx.stroke()
    }

    if (touchesEdge(e, pointer) && (intentEdge || kind === 'brief' || kind === 'premise' ||
        kind === 'reference' || kind === 'pin' || kind === 'supports' || kind === 'goal')) {
      const dx = curve.tx - curve.c2x
      const dy = curve.ty - curve.c2y
      const len = Math.hypot(dx, dy)
      if (len * cam.k > 3 && Math.hypot(curve.tx - curve.sx, curve.ty - curve.sy) * cam.k > 14) {
        const ux = dx / len / cam.k
        const uy = dy / len / cam.k
        const x = curve.tx
        const y = curve.ty
        ctx.beginPath()
        ctx.moveTo(x, y)
        ctx.lineTo(x - 6 * ux - 2.8 * uy, y - 6 * uy + 2.8 * ux)
        ctx.lineTo(x - 6 * ux + 2.8 * uy, y - 6 * uy - 2.8 * ux)
        ctx.closePath()
        ctx.fillStyle = style.color
        ctx.fill()
      }
    }

    if (running && o.motion) {
      const phase = (o.time / 1100 + hashString(e.id) * 0.7) % 1
      drawComet(ctx, o, curve, phase, style.color, palette.labelInk)
    }
  }
  ctx.setLineDash([])
  ctx.lineDashOffset = 0

  type Floating = {
    lx: number
    ly: number
    text: string
    width: number
    alpha: number
    priority: number
    color: string
  }
  const floaters: Floating[] = []
  ctx.font = `600 11px "Inter","PingFang SC","Microsoft YaHei",sans-serif`
  for (const e of namedEdges) {
    const kind = e.kind
    if (
      kind !== 'premise' &&
      kind !== 'reference' &&
      kind !== 'supports' &&
      kind !== 'goal' &&
      kind !== 'pin'
    )
      continue
    const isSel = e.id === o.selected
    const isHover = e.id === o.hovered
    if (!isSel && !isHover) continue
    const s = byId.get(e.source)
    const t = byId.get(e.target)
    if (!s || !t) continue
    const curve = cachedEdgeCurve(curveCache, e, s, t, o.layered, reuse, anchorOf(e, s, t))
    if (!curveInViewport(curve, vp)) continue
    const mid = pointOnCurve(curve, 0.5)
    if (!pointInViewport(mid.x, mid.y, vp)) continue
    const text = edgeKindLabel(kind, e)
    floaters.push({
      lx: mid.x,
      ly: mid.y,
      text,
      width: ctx.measureText(text).width + 10,
      alpha: Math.min(dim(s.id), dim(t.id)),
      priority: isSel ? 0 : 1,
      color: edgeStyle(e, palette).color,
    })
  }
  if (!level.shapes) {
    for (const n of visible) {
      if (n.type === 'fact' || n.type === 'step' || n.type === 'intent') continue
      const isSel = n.id === o.selected
      const isHover = n.id === o.hovered
      const isMatch = o.matches?.has(n.id) === true
      if (!isSel && !isHover && !isMatch && n.id !== o.keyboardFocus) continue
      const text = fitText(ctx, n.label, isSel || isHover ? 260 : 190)
      floaters.push({
        lx: n.x,
        ly: n.y + Math.max(n.h, radiusOf(n)) + 14,
        text,
        width: ctx.measureText(text).width + 10,
        alpha: dim(n.id),
        priority: isSel ? 0 : isHover ? 1 : 2,
        color: nodeColor(n, palette),
      })
    }
  }
  floaters.sort((a, b) => a.priority - b.priority)
  for (const label of floaters) {
    if (!pointInViewport(label.lx, label.ly, vp)) continue
    const { lx, width } = label
    const ly = label.ly
    const box = { x1: lx - width / 2, y1: ly - 9, x2: lx + width / 2, y2: ly + 9 }
    boxes.insert(box)
    ctx.globalAlpha = label.alpha
    ctx.fillStyle = colors.surface
    ctx.fillRect(lx - width / 2, ly - 9, width, 18)
    ctx.strokeStyle = label.color
    ctx.lineWidth = 0.8 / Math.max(cam.k, 0.5)
    ctx.strokeRect(lx - width / 2, ly - 9, width, 18)
    ctx.fillStyle = label.color
    ctx.textAlign = 'center'
    ctx.textBaseline = 'middle'
    ctx.fillText(label.text, lx, ly + 0.5)
  }

  for (const n of visible) {
    const color = nodeColor(n, palette)
    const alpha = dim(n.id)
    const isSel = n.id === o.selected
    const isHover = n.id === o.hovered
    const isMatch = o.matches?.has(n.id) === true
    const isActiveMatch = o.activeMatch === n.id
    const keyboard = n.id === o.keyboardFocus
    const born = o.appear.get(n.id)
    const age = o.motion && born !== undefined ? o.time - born : 9999
    const entry = o.motion && age < 360 ? 0.55 + 0.45 * (age / 360) : 1

    if (!level.shapes && n.type !== 'intent' && !(n.type === 'step' && (o.layered || (n.status === 'running' && !n.stopped)))) {
      ctx.globalAlpha = alpha * fadeIn(n.id)
      const r = orbit && !isSel && !isHover && !isMatch && !keyboard
        ? Math.max(1.35 / cam.k, Math.min(10, radiusOf(n))) : dotRadius(n, cam.k)
      ctx.beginPath()
      ctx.arc(n.x, n.y, r, 0, TAU)
      ctx.fillStyle = color
      ctx.fill()
      if (n.type === 'goal' && n.status === 'met') {
        ctx.beginPath()
        ctx.arc(n.x, n.y, r + screenPad(cam.k, 3), 0, TAU)
        ctx.strokeStyle = color
        ctx.globalAlpha = alpha * 0.55
        ctx.lineWidth = 1.6 / Math.max(cam.k, 0.5)
        ctx.stroke()
        ctx.globalAlpha = alpha * fadeIn(n.id)
      }
      if (isSel || isHover || isMatch || keyboard) {
        ctx.beginPath()
        ctx.arc(n.x, n.y, r + screenPad(cam.k, 3), 0, TAU)
        ctx.strokeStyle = keyboard
          ? rings.keyboard
          : isSel
            ? color
            : isActiveMatch
              ? rings.activeMatch
              : isMatch
                ? rings.match
                : rings.hover
        if (isSel && !keyboard) ctx.globalAlpha = 0.85
        ctx.lineWidth = (keyboard || isSel ? 1.6 : isActiveMatch ? 2.2 : 1.4) / cam.k
        ctx.stroke()
        if (isActiveMatch && !isSel) {
          ctx.beginPath()
          ctx.arc(n.x, n.y, r + screenPad(cam.k, 7), 0, TAU)
          ctx.globalAlpha = alpha * 0.35
          ctx.lineWidth = 5 / Math.max(cam.k, 0.5)
          ctx.stroke()
          ctx.globalAlpha = alpha * fadeIn(n.id)
        }
      }
      if (n.type === 'fact' && (isSel || isHover || isMatch)) drawFactLabel(n, alpha, 'always')
      if (n.type === 'fact' && n.withdrawn) {
        drawStatusCross(ctx, n, r, cam.k, colors.background)
      }
      ctx.globalAlpha = alpha
      continue
    }

    ctx.globalAlpha = alpha * fadeIn(n.id)


    if (o.motion && age < 1100 && n.type !== 'project') {
      const k = age / 1100
      const r = Math.max(radiusOf(n), 9) + k * 14
      ctx.beginPath()
      ctx.arc(n.x, n.y, r, 0, TAU)
      ctx.strokeStyle = color
      ctx.lineWidth = 1.4 / cam.k
      ctx.globalAlpha = alpha * (1 - k) * 0.32
      ctx.stroke()
      ctx.globalAlpha = alpha * fadeIn(n.id)
    }

    if (o.motion && n.type === 'fact' && age >= 0 && age < 900) {
      const t = age / 900
      ctx.beginPath()
      ctx.arc(n.x, n.y, Math.max(radiusOf(n), 7) + 8 * (1 - t), 0, TAU)
      ctx.fillStyle = color
      ctx.globalAlpha = alpha * 0.09 * (1 - t)
      ctx.fill()
      ctx.globalAlpha = alpha * fadeIn(n.id)
    }

    if (n.subagent) {
      const x = n.x - n.w
      const y = n.y - n.h
      ctx.beginPath()
      roundRect(ctx, x, y, n.w * 2, n.h * 2, 8)
      ctx.fillStyle = colors.surface
      ctx.fill()
      ctx.strokeStyle = color
      ctx.lineWidth = (isSel ? 1.45 : 1.2) / cam.k
      ctx.stroke()

      ctx.beginPath()
      ctx.arc(x + 14, n.y, 3.25, 0, TAU)
      ctx.fillStyle = n.status === 'active' ? palette.intents.running : color
      if (n.status === 'unknown') ctx.stroke()
      else ctx.fill()

      ctx.textAlign = 'left'
      ctx.textBaseline = 'middle'
      ctx.font = '600 12px Inter, "Microsoft YaHei", sans-serif'
      ctx.fillStyle = color
      ctx.fillText(n.label, x + 25, n.y - 7)
      ctx.font = '11px "Microsoft YaHei", sans-serif'
      ctx.fillStyle = colors.ink2
      ctx.fillText(fitText(ctx, n.subagent.caption, n.w * 2 - 34), x + 25, n.y + 9)
    } else if (n.type === 'intent' || n.type === 'goal' || n.type === 'project' || (o.layered && n.type === 'step')) {
      const w = n.w * 2
      const h = n.h * 2
      const x = n.x - n.w
      const y = n.y - n.h
      const r = 7
      const sealedGoal = n.type === 'goal' && n.status === 'met'
      if (sealedGoal) {
        const phase = o.motion ? 0.5 + 0.5 * Math.sin(o.time / 1600) : 0.5
        ctx.beginPath()
        roundRect(ctx, x - 9, y - 9, w + 18, h + 18, r + 8)
        ctx.strokeStyle = color
        ctx.globalAlpha = alpha * (0.07 + 0.06 * phase)
        ctx.lineWidth = 7 / cam.k
        ctx.stroke()
        ctx.beginPath()
        roundRect(ctx, x - 4, y - 4, w + 8, h + 8, r + 4)
        ctx.globalAlpha = alpha * (0.20 + 0.22 * phase)
        ctx.lineWidth = 1.6 / cam.k
        ctx.stroke()
        ctx.globalAlpha = alpha
      }
      ctx.beginPath()
      roundRect(ctx, x, y, w, h, r)
      ctx.fillStyle = sealedGoal ? palette.sealed : colors.surface
      ctx.fill()
      ctx.lineWidth = (isSel || n.mainLine ? 1.5 : 1.2) / Math.max(0.4, cam.k)
      ctx.strokeStyle = color
      ctx.stroke()
      if (n.mainLine && !isSel) {
        ctx.beginPath()
        roundRect(ctx, x + 1.6, y + 1.6, w - 3.2, h - 3.2, Math.max(2, r - 2))
        ctx.strokeStyle = color
        ctx.globalAlpha = alpha * 0.28
        ctx.lineWidth = 1 / cam.k
        ctx.stroke()
        ctx.globalAlpha = alpha * fadeIn(n.id)
      }

      if ((n.type === 'intent' || n.type === 'step') && n.status === 'running' && !n.stopped && o.motion) {
        const pulse = 0.5 + 0.5 * Math.sin(o.time / 420)
        ctx.beginPath()
        roundRect(ctx, x - 3, y - 3, w + 6, h + 6, r + 3)
        ctx.strokeStyle = color
        ctx.globalAlpha = alpha * 0.35 * pulse
        ctx.lineWidth = 2 / cam.k
        ctx.stroke()
        ctx.globalAlpha = alpha
      }

      const textAlpha = n.type === 'project' ? alpha : labelAlpha(n.id)
      ctx.globalAlpha = textAlpha
      ctx.textAlign = 'center'
      ctx.textBaseline = 'middle'
      const lines =
        n.labelLines && n.labelLines.length > 0
          ? n.labelLines
          : [fitText(ctx, n.label, w - 16)]
      const hasModel = n.type === 'step' && Boolean(n.model)
      const titleLineH = NODE_TEXT.titleHeight
      const modelLineH = NODE_TEXT.modelHeight
      const blockH = lines.length * titleLineH + (hasModel ? modelLineH : 0)
      let ty = n.y - blockH / 2 + titleLineH / 2
      ctx.font = NODE_TEXT.title
      ctx.fillStyle = color
      for (const line of lines) {
        ctx.fillText(line, n.x, ty)
        ty += titleLineH
      }
      if (hasModel) {
        ctx.font = NODE_TEXT.model
        ctx.fillStyle = colors.ink2
        ctx.fillText(fitText(ctx, n.model!, w - 16), n.x, ty)
      }
      ctx.globalAlpha = alpha
      if (sealedGoal) {
        const bx = x + w - 1
        const by = y + 1
        const br = 7
        ctx.save()
        ctx.beginPath()
        ctx.arc(bx, by, br, 0, TAU)
        ctx.fillStyle = color
        ctx.fill()
        ctx.strokeStyle = colors.background
        ctx.lineWidth = 1.4 / cam.k
        ctx.stroke()
        ctx.beginPath()
        ctx.moveTo(bx - br * 0.46, by + 0.3)
        ctx.lineTo(bx - br * 0.1, by + br * 0.42)
        ctx.lineTo(bx + br * 0.5, by - br * 0.36)
        ctx.strokeStyle = colors.background
        ctx.lineWidth = 1.8 / cam.k
        ctx.lineCap = 'round'
        ctx.lineJoin = 'round'
        ctx.stroke()
        ctx.restore()
      }
    } else if (n.type === 'step') {
      const r = (orbit ? Math.max(7, 4.5 / cam.k) : 7) * entry
      const running = n.status === 'running' && !n.stopped
      if (orbit) {
        ctx.save()
        ctx.globalAlpha *= running ? 0.22 : 0.12
        ctx.fillStyle = color
        ctx.beginPath()
        ctx.arc(n.x, n.y, r + 4 / cam.k, 0, TAU)
        ctx.fill()
        ctx.restore()
      }
      ctx.save()
      ctx.translate(n.x, n.y)
      ctx.rotate(Math.PI / 4)
      ctx.beginPath()
      ctx.rect(-r * 0.72, -r * 0.72, r * 1.44, r * 1.44)
      ctx.fillStyle = orbit ? color : colors.surface
      ctx.fill()
      ctx.strokeStyle = color
      ctx.lineWidth = (isSel ? 1.55 : 1.25) / cam.k
      ctx.stroke()
      ctx.restore()

      if (running && o.motion) {
        const pulse = 0.55 + 0.45 * Math.sin(o.time / 320)
        ctx.beginPath()
        ctx.arc(n.x, n.y, Math.max(12, 7 / cam.k), 0, TAU)
        ctx.strokeStyle = color
        ctx.lineWidth = 1.6 / cam.k
        ctx.globalAlpha = alpha * 0.4 * pulse
        ctx.stroke()
        ctx.globalAlpha = alpha
      }
    } else if (n.type === 'ghost') {
      const pulse =
        n.status === 'running' && !n.stopped && o.motion
          ? 0.55 + 0.45 * Math.sin(o.time / 320)
          : 0.7
      ctx.beginPath()
      ctx.arc(n.x, n.y, 7, 0, TAU)
      ctx.strokeStyle = color
      ctx.lineWidth = 1.6 / cam.k
      ctx.globalAlpha = alpha * pulse
      ctx.stroke()
      ctx.beginPath()
      ctx.arc(n.x, n.y, 2.4, 0, TAU)
      ctx.fillStyle = color
      ctx.fill()
      ctx.globalAlpha = alpha
    } else {
      const r = radiusOf(n) * entry
      if ((n.evidenceCount ?? 0) > 0) {
        ctx.beginPath()
        ctx.arc(n.x, n.y, r + 3, 0, TAU)
        ctx.fillStyle = color
        ctx.globalAlpha = alpha * 0.1
        ctx.fill()
        ctx.globalAlpha = alpha
      }
      ctx.beginPath()
      ctx.arc(n.x, n.y, r, 0, TAU)
      ctx.fillStyle = color
      ctx.fill()
      ctx.lineWidth = Math.min(1 / cam.k, r * 0.28)
      ctx.strokeStyle = colors.background
      ctx.stroke()
      if (n.type === 'fact' && n.needsReview) {
        ctx.beginPath()
        ctx.arc(n.x, n.y, r + 4.5, 0, TAU)
        ctx.strokeStyle = rings.review
        ctx.globalAlpha = alpha * 0.95
        ctx.lineWidth = 1.3 / Math.max(cam.k, 0.5)
        ctx.setLineDash([3 / cam.k, 3 / cam.k])
        ctx.stroke()
        ctx.setLineDash([])
        ctx.globalAlpha = alpha
      }
      if (n.type === 'fact' && n.withdrawn) {
        drawStatusCross(ctx, n, r, cam.k, colors.background)
      }
    }

    if (n.type === 'step') {
      const hw = o.layered ? n.w : 8
      const hh = o.layered ? n.h : 8
      if (n.attempts && n.attempts > 1) {
        const bx = n.x + hw - 1
        const by = n.y - hh - 1
        ctx.beginPath()
        ctx.arc(bx, by, 6, 0, TAU)
        ctx.fillStyle = colors.info
        ctx.fill()
        ctx.lineWidth = 1 / Math.max(cam.k, 0.5)
        ctx.strokeStyle = colors.background
        ctx.stroke()
        ctx.fillStyle = colors.background
        ctx.font = `700 10px "Inter","PingFang SC","Microsoft YaHei",sans-serif`
        ctx.textAlign = 'center'
        ctx.textBaseline = 'middle'
        ctx.fillText(`×${Math.min(n.attempts, 99)}`, bx, by + 0.5)
      }
      if (n.retried) {
        const top = n.y - hh - (o.layered ? 26 : 26)
        ctx.beginPath()
        ctx.moveTo(n.x - hw + 1, n.y - hh - 3)
        ctx.quadraticCurveTo(n.x, top, n.x + hw - 1, n.y - hh - 3)
        ctx.strokeStyle = color
        ctx.globalAlpha = alpha * 0.7
        ctx.lineWidth = 1.2 / cam.k
        ctx.setLineDash([3 / cam.k, 3 / cam.k])
        ctx.stroke()
        ctx.setLineDash([])
        if (o.layered || cam.k > 1.05 || isSel || isHover) {
          ctx.fillStyle = color
          ctx.font = `600 10px "Inter","PingFang SC","Microsoft YaHei",sans-serif`
          ctx.textAlign = 'center'
          ctx.textBaseline = 'bottom'
          ctx.fillText('续跑', n.x, top - 1)
        }
        ctx.globalAlpha = alpha
      }
      const aggregate = n.aggregate
      if (aggregate) {
        const bhh = o.layered ? n.h : 8
        if (aggregate.findings > 0) {
          const { x: bx, y: by } = findingBadgeAt(n, o.layered)
          ctx.beginPath()
          ctx.arc(bx, by, FINDING_RADIUS, 0, TAU)
          ctx.fillStyle = colors.caution
          ctx.fill()
          ctx.lineWidth = 1 / Math.max(cam.k, 0.5)
          ctx.strokeStyle = colors.background
          ctx.stroke()
          ctx.fillStyle = colors.background
          ctx.font = `700 10px "Inter","PingFang SC","Microsoft YaHei",sans-serif`
          ctx.textAlign = 'center'
          ctx.textBaseline = 'middle'
          ctx.fillText(String(Math.min(aggregate.findings, 99)), bx, by + 0.5)
        }
        if (aggregate.folded > 0 && (o.layered || cam.k > 0.55)) {
          ctx.fillStyle = colors.ink2
          ctx.font = `600 10px "Inter","PingFang SC","Microsoft YaHei",sans-serif`
          ctx.textAlign = 'center'
          ctx.textBaseline = 'top'
          ctx.fillText(`+${Math.min(aggregate.folded, 999)} 支`, n.x, n.y + bhh + 3)
        }
        ctx.globalAlpha = alpha
      }
    }

    if (n.type === 'step' || n.type === 'ghost') {
      const decorationAlpha = alpha * fadeIn(n.id)
      drawOriginMark(ctx, n, o.layered, cam.k, decorationAlpha, palette)
      if (o.showHelpers !== false) drawHelperSatellites(ctx, n, o, decorationAlpha, cam.k, palette.helperMarker)
    }

    if ((isHover || isMatch) && !isSel) {
      const ringPath = (pad: number) => {
        ctx.beginPath()
        if (n.type === 'step' && !o.layered) {
          const rr = 7 * entry * 0.72 + pad
          ctx.save()
          ctx.translate(n.x, n.y)
          ctx.rotate(Math.PI / 4)
          roundRect(ctx, -rr, -rr, 2 * rr, 2 * rr, 3)
          ctx.restore()
        } else if (
          n.type === 'intent' ||
          n.type === 'goal' ||
          n.type === 'project' ||
          (o.layered && n.type === 'step')
        ) {
          roundRect(
            ctx,
            n.x - n.w - pad,
            n.y - n.h - pad,
            2 * n.w + 2 * pad,
            2 * n.h + 2 * pad,
            7 + pad,
          )
        } else {
          ctx.arc(n.x, n.y, radiusOf(n) + pad, 0, TAU)
        }
      }
      ringPath(screenPad(cam.k, 2.5))
      ctx.strokeStyle = isActiveMatch ? rings.activeMatch : isMatch ? rings.match : rings.hover
      ctx.lineWidth = (isActiveMatch ? 2.2 : 1) / Math.max(cam.k, 0.5)
      ctx.stroke()
      if (isActiveMatch) {
        ringPath(screenPad(cam.k, 7))
        ctx.globalAlpha = alpha * 0.35
        ctx.lineWidth = 5 / Math.max(cam.k, 0.5)
        ctx.stroke()
        ctx.globalAlpha = alpha
      }
    }

    if (isSel) {
      nodeRing(ctx, n, o.layered, screenPad(cam.k, n.needsReview ? 7 : 3))
      ctx.strokeStyle = color
      ctx.globalAlpha = n.type === 'fact' ? 0.55 : 0.9
      ctx.lineWidth = (n.type === 'fact' ? 1 : 1.6) / cam.k
      ctx.stroke()
      ctx.globalAlpha = alpha
    }

    if (keyboard) {
      nodeRing(ctx, n, o.layered, screenPad(cam.k, 4))
      ctx.strokeStyle = rings.keyboard
      ctx.globalAlpha = alpha
      ctx.lineWidth = 2 / Math.max(cam.k, 0.5)
      ctx.stroke()
    }

    const onChain =
      n.type === 'fact' && (directLabels?.has(n.id) || o.pathMode || (o.focus?.has(n.id) && o.focus.size <= FOCUS_LABEL_MAX))
    if (
      (n.type === 'fact' || n.type === 'boundary') &&
      (isSel || isHover || isMatch || level.factLabels || onChain)
    ) {
      const tier: 'always' | 'focus' | 'budget' =
        isSel || isHover || isMatch ? 'always' : onChain ? 'focus' : 'budget'
      drawFactLabel(n, labelAlpha(n.id), tier)
    }
  }

  if (!o.layered || orbit) {
    const priority = (n: GraphNode) => n.id === o.hovered ? 0 : n.id === o.selected || n.id === o.keyboardFocus ||
      n.id === o.activeMatch ? 1 : o.focus?.has(n.id) ? 2 : n.mainLine || n.status === 'running' ? 3 : 4
    const titles = visible.filter(n => n.type === 'step')
      .sort((a, b) => priority(a) - priority(b))
    ctx.save()
    ctx.scale(1 / cam.k, 1 / cam.k)
    ctx.font = '500 13px "Inter","PingFang SC","Microsoft YaHei",sans-serif'
    ctx.textBaseline = 'middle'
    ctx.textAlign = 'center'
    if (orbit && cam.k < 0.9) {
      const root = visible.find(n => n.type === 'project')
      if (root && o.orbits![0] * cam.k > 36) {
        const x = root.x * cam.k
        const y = root.y * cam.k
        const label = fitText(ctx, root.label, Math.min(150, o.orbits![0] * cam.k * 1.3))
        const half = textWidth(ctx, label) / 2 + 12
        ctx.globalAlpha = dim(root.id)
        ctx.beginPath()
        roundRect(ctx, x - half, y - 14, half * 2, 28, 14)
        ctx.fillStyle = colors.surface
        ctx.fill()
        ctx.strokeStyle = colors.info
        ctx.lineWidth = 1
        ctx.stroke()
        ctx.fillStyle = colors.ink
        ctx.fillText(label, x, y)
        boxes.insert({ x1: (x - half) / cam.k, x2: (x + half) / cam.k, y1: (y - 14) / cam.k, y2: (y + 14) / cam.k })
      }
    }
    const placed = []
    for (const n of titles) {
      const rank = priority(n)
      const label = fitText(ctx, n.label, rank < 2 || o.showLabels ? 220 : orbit ? 132 : 190)
      const half = textWidth(ctx, label) / 2 + 8
      const anchor = n.x * cam.k
      let x = anchor
      const offset = Math.max(8, 8 * cam.k) + 17
      const sign = n.y * cam.k + cam.y + offset + 12 > height ? -1 : 1
      let y = n.y * cam.k + sign * offset
      let clear = false
      const outward = n.x >= 0 ? 1 : -1
      const slots = orbit ? 10 : 4
      for (let slot = 0; slot < slots; slot++) {
        const side = slot === 2 || slot === 3
        const cx = side ? anchor + (slot === 2 ? outward : -outward) * (half + offset - 10) : anchor
        const distance = offset + Math.max(0, Math.floor(slot / 2) - 1) * 27
        const cy = n.y * cam.k + (side ? 0 : (slot % 2 === 0 ? sign : -sign) * distance)
        if (cy + cam.y < 12 || cy + cam.y > height - 12 || cx + cam.x - half < 0 || cx + cam.x + half > width) continue
        const box = { x1: (cx - half) / cam.k, x2: (cx + half) / cam.k, y1: (cy - 11) / cam.k, y2: (cy + 11) / cam.k }
        if (boxes.overlaps(box, 2 / cam.k)) continue
        boxes.insert(box)
        x = cx
        y = cy
        clear = true
        break
      }
      if (!clear && rank > 1) {
        ctx.save()
        const scale = Math.min(1, cam.k)
        ctx.scale(scale, scale)
        ctx.globalAlpha = labelAlpha(n.id)
        ctx.fillStyle = colors.ink2
        ctx.fillText(label, x / scale, (n.y * cam.k + sign * (Math.max(2, 8 * cam.k) + 12 * scale)) / scale)
        ctx.restore()
      } else {
        const dy = y - n.y * cam.k
        if (Math.abs(dy) > offset + 1) {
          ctx.globalAlpha = dim(n.id) * 0.5
          ctx.strokeStyle = nodeColor(n, palette)
          ctx.lineWidth = 0.8
          ctx.beginPath()
          ctx.moveTo(x, n.y * cam.k + Math.sign(dy) * (offset - 14))
          ctx.lineTo(x, y - Math.sign(dy) * 11)
          ctx.stroke()
        }
        placed.push({ n, rank, x, y, half, label })
      }
    }
    for (const { n, rank, x, y, half, label } of placed.reverse()) {
      ctx.globalAlpha = labelAlpha(n.id)
      ctx.fillStyle = palette.labelBg
      ctx.beginPath()
      roundRect(ctx, x - half, y - 11, half * 2, 22, 6)
      ctx.fill()
      ctx.strokeStyle = rank < 2 ? nodeColor(n, palette) : palette.divider
      ctx.lineWidth = 1
      ctx.stroke()
      ctx.fillStyle = rank < 2 ? colors.ink : colors.ink2
      ctx.fillText(label, x, y)
    }
    ctx.restore()
  }

  for (const n of visible) {
    const count = n.warnings?.length ?? 0
    if (count === 0) continue
    const alpha = dim(n.id)
    let bx = n.x
    let by = n.y
    if (n.type === 'intent') {
      bx = n.x + n.w - 2
      by = n.y - n.h - 2
    } else if (n.type === 'ghost') {
      bx = n.x + 10
      by = n.y - 10
    } else if (n.type === 'step') {
      bx = o.layered ? n.x + n.w - 2 : n.x + 9
      by = o.layered ? n.y - n.h - 2 : n.y - 9
    } else if (n.type === 'fact') {
      const r = radiusOf(n)
      bx = n.x + r + 1
      by = n.y - r - 1
    } else {
      bx = n.x + n.w - 6
      by = n.y - n.h - 4
    }
    ctx.globalAlpha = alpha
    ctx.beginPath()
    ctx.arc(bx, by, 6, 0, TAU)
    ctx.fillStyle = colors.warning
    ctx.fill()
    ctx.lineWidth = 1 / Math.max(cam.k, 0.5)
    ctx.strokeStyle = colors.background
    ctx.stroke()
    ctx.fillStyle = colors.background
    ctx.font = `700 10px "Inter","PingFang SC","Microsoft YaHei",sans-serif`
    ctx.textAlign = 'center'
    ctx.textBaseline = 'middle'
    ctx.fillText(count > 9 ? '9+' : String(count), bx, by + 0.5)
  }

  if (!o.timeGate && o.messagePulses?.length) paintMessagePulses(o, vp, level.shapes, colors.message)
  ctx.globalAlpha = 1
  ctx.restore()

  if (o.layered && o.bands.length > 0) {
    ctx.font = `600 11px "Inter","PingFang SC","Microsoft YaHei",sans-serif`
    ctx.textAlign = 'center'
    ctx.textBaseline = 'top'
    const belowTools = height >= 440 && width >= 736
    const y = belowTools ? 80 : 16
    const left = belowTools ? 12 : Math.max(24, o.leftInset || 0)
    const right = width - Math.max(24, o.rightInset || 0)
    let lastRight = left
    for (let i = firstLane; i < o.bands.length; i++) {
      const band = o.bands[i]
      if (band.x1 > vp.x1) break
      if (band.x2 < vp.x0) continue
      const sx = cam.x + ((band.x1 + band.x2) / 2) * cam.k
      const text = depthLabel(band.depth)
      const half = Math.ceil(ctx.measureText(text).width / 2) + 10
      if (sx - half < lastRight || sx + half > right) continue
      if (!belowTools && sx + half > width - 364) continue
      if (boxes.overlaps({
        x1: (sx - half - cam.x) / cam.k, x2: (sx + half - cam.x) / cam.k,
        y1: (y - cam.y) / cam.k, y2: (y + 22 - cam.y) / cam.k,
      }, 2)) continue
      lastRight = sx + half + 8
      ctx.beginPath()
      roundRect(ctx, sx - half, y, half * 2, 22, 11)
      ctx.fillStyle = colors.surface
      ctx.fill()
      ctx.strokeStyle = palette.divider
      ctx.lineWidth = 1
      ctx.stroke()
      ctx.fillStyle = colors.ink2
      ctx.fillText(text, sx, y + 5)
    }
  }
}

const FINDING_RADIUS = 6.5

function findingBadgeAt(n: GraphNode, layered: boolean) {
  return { x: n.x - (layered ? n.w : 8) + 1, y: n.y - (layered ? n.h : 8) - 1 }
}

function originMarkAt(n: GraphNode, layered: boolean): { x: number; y: number; r: number } {
  if (n.type === 'ghost') return { x: n.x - 9, y: n.y - 9, r: 3.2 }
  const r = 4.2
  if ((n.aggregate?.findings ?? 0) > 0) {
    const badge = findingBadgeAt(n, layered)
    return { x: badge.x - FINDING_RADIUS - r - 4, y: badge.y, r }
  }
  if (layered) return { x: n.x - n.w + 1, y: n.y - n.h - 3, r }
  return { x: n.x - 11, y: n.y - 10, r }
}

function drawOriginMark(
  ctx: CanvasRenderingContext2D,
  n: GraphNode,
  layered: boolean,
  camK: number,
  alpha: number,
  palette: GraphPalette,
): void {
  const shape = originMarker(n.origin)
  if (!shape) return
  const { x, y, r } = originMarkAt(n, layered)
  ctx.save()
  ctx.globalAlpha = alpha
  ctx.strokeStyle = palette.originMarker
  ctx.fillStyle = palette.originMarker
  ctx.lineWidth = 1.3 / Math.max(camK, 0.5)
  if (shape === 'diamond') {
    ctx.beginPath()
    ctx.moveTo(x, y - r)
    ctx.lineTo(x + r, y)
    ctx.lineTo(x, y + r)
    ctx.lineTo(x - r, y)
    ctx.closePath()
    ctx.fill()
  } else if (shape === 'circle') {
    ctx.beginPath()
    ctx.arc(x, y, r, 0, TAU)
    ctx.fillStyle = palette.labelBg
    ctx.fill()
    ctx.beginPath()
    ctx.arc(x, y, r, 0, TAU)
    ctx.stroke()
  } else {
    ctx.beginPath()
    ctx.arc(x, y, r, 0, TAU)
    ctx.fillStyle = palette.labelBg
    ctx.fill()
    ctx.beginPath()
    ctx.arc(x, y, r * 0.52, 0, TAU)
    ctx.stroke()
    ctx.beginPath()
    ctx.arc(x, y, r, 0, TAU)
    ctx.stroke()
  }
  ctx.restore()
}

function drawHelperSatellites(
  ctx: CanvasRenderingContext2D,
  n: GraphNode,
  o: PaintOptions,
  alpha: number,
  camK: number,
  markerColor: string,
): void {
  const helpers = n.helpers
  if (!helpers || helpers.calls <= 0) return
  const base =
    n.type === 'ghost'
      ? { x: n.x + 10, y: n.y - 10 }
      : o.layered
        ? { x: n.x + n.w + 6, y: n.y - n.h + 2 }
        : { x: n.x + 11, y: n.y - 10 }
  const pulse = helpers.active > 0 && o.motion ? 0.45 + 0.55 * Math.sin(o.time / 900) : 0.85
  const dots = Math.min(3, helpers.calls)
  ctx.save()
  ctx.fillStyle = markerColor
  for (let i = 0; i < dots; i++) {
    ctx.globalAlpha = alpha * (helpers.active > 0 ? pulse : 0.8)
    ctx.beginPath()
    ctx.arc(base.x + i * 6, base.y + (i % 2 === 0 ? 0 : 1.5), 2.1, 0, TAU)
    ctx.fill()
  }
  if (o.layered || o.showLabels || camK >= LOD_HELPER_COUNT_K) {
    ctx.globalAlpha = alpha * pulse
    ctx.fillStyle = markerColor
    ctx.font = `600 9px "JetBrains Mono","Cascadia Code",monospace`
    ctx.textAlign = 'left'
    ctx.textBaseline = 'middle'
    ctx.fillText(`助×${helpers.calls > 99 ? '99+' : helpers.calls}`, base.x + dots * 6 + 2, base.y + 0.5)
  }
  ctx.restore()
}

function drawComet(
  ctx: CanvasRenderingContext2D,
  o: PaintOptions,
  curve: EdgeCurve,
  phase: number,
  color: string,
  coreColor: string,
) {
  const r = 3.2 / o.cam.k
  const alpha = ctx.globalAlpha
  const at = (t: number) => pointOnCurve(curve, t)
  const head = at(phase)
  ctx.beginPath()
  ctx.arc(head.x, head.y, r * 2.1, 0, TAU)
  ctx.fillStyle = color
  ctx.globalAlpha = alpha * 0.28
  ctx.fill()
  for (let i = 4; i >= 0; i--) {
    const t = phase - i * 0.016
    if (t < 0) continue
    const p = at(t)
    ctx.beginPath()
    ctx.arc(p.x, p.y, r * (0.3 + (4 - i) * 0.12), 0, TAU)
    ctx.fillStyle = coreColor
    ctx.globalAlpha = alpha * (i === 0 ? 0.95 : 0.18 + (4 - i) * 0.1)
    ctx.fill()
  }
  ctx.globalAlpha = alpha
}

function depthLabel(depth: number): string {
  return depth === 0 ? '起点' : `第 ${depth} 跳`
}

function roundRect(
  ctx: CanvasRenderingContext2D,
  x: number,
  y: number,
  w: number,
  h: number,
  r: number,
) {
  const rr = Math.min(r, w / 2, h / 2)
  ctx.moveTo(x + rr, y)
  ctx.arcTo(x + w, y, x + w, y + h, rr)
  ctx.arcTo(x + w, y + h, x, y + h, rr)
  ctx.arcTo(x, y + h, x, y, rr)
  ctx.arcTo(x, y, x + w, y, rr)
  ctx.closePath()
}
