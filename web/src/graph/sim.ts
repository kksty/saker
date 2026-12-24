import type { GraphEdge, GraphModel, GraphNode } from './model'
import {
  COLLIDE_PAD,
  COLLIDE_STRENGTH,
  REPULSION_K,
  buildQuadtree,
  collide,
  collideRadius,
  radiusOf,
  repulse,
} from './quadtree.ts'

export { radiusOf }

export type LayoutMode = 'force' | 'layered' | 'orbit'

export interface SimOptions {
  mode?: LayoutMode
  previousLayered?: ForceSim
  animate?: boolean
  pathMode?: boolean
}

export interface SimSnapshot {
  mode: LayoutMode
  nodes: ReadonlyArray<{ id: string }>
}

const INITIAL_WARM_BASE = 520
const INITIAL_WARM_PER_NODE = 6
const INITIAL_WARM_MAX = 900

const REBUILD_WARM_BASE = 24
const REBUILD_WARM_PER_ADDED = 8
export const REBUILD_WARM_MAX = 180

export function initialWarmTicks(nodeCount: number): number {
  return Math.min(INITIAL_WARM_MAX, INITIAL_WARM_BASE + nodeCount * INITIAL_WARM_PER_NODE)
}

export function warmTicks(
  prev: SimSnapshot | null,
  model: Pick<GraphModel, 'nodes'>,
  layout: LayoutMode,
): number {
  if (!prev || prev.mode !== layout) return initialWarmTicks(model.nodes.length)
  const known = new Set(prev.nodes.map((n) => n.id))
  let kept = 0
  let added = 0
  for (const n of model.nodes) {
    if (known.has(n.id)) kept++
    else added++
  }
  if (added === 0) return 0
  if (kept === 0) return initialWarmTicks(model.nodes.length)
  return Math.min(REBUILD_WARM_MAX, REBUILD_WARM_BASE + added * REBUILD_WARM_PER_ADDED)
}

export interface DepthBand {
  depth: number
  x1: number
  x2: number
}

export interface MoveCoalescer {
  move(x: number, y: number): void
  cancel(): void
}

export function createMoveCoalescer(
  onFrame: (x: number, y: number) => void,
  schedule: (cb: () => void) => number = (cb) => requestAnimationFrame(cb),
  cancel: (handle: number) => void = (handle) => cancelAnimationFrame(handle),
): MoveCoalescer {
  let frame = 0
  let pending: { x: number; y: number } | null = null
  const run = () => {
    frame = 0
    const at = pending
    pending = null
    if (at) onFrame(at.x, at.y)
  }
  return {
    move(x, y) {
      pending = { x, y }
      if (frame === 0) frame = schedule(run)
    },
    cancel() {
      if (frame !== 0) cancel(frame)
      frame = 0
      pending = null
    },
  }
}

export const WARM_BUDGET_MS = 24

export const SETTLE_ALPHA = 0.015

export const BH_MIN_NODES = 256

const BH_THETA = 0.7

export interface WarmWithinOptions {
  budgetMs?: number
  maxTicks?: number
  minAlpha?: number
  now?: () => number
}

export interface WarmWithinResult {
  ticks: number
  spentMs: number
}

export function warmWithin(sim: ForceSim, opts: WarmWithinOptions = {}): WarmWithinResult {
  const budgetMs = opts.budgetMs ?? WARM_BUDGET_MS
  const maxTicks = opts.maxTicks === undefined ? Infinity : Math.max(0, Math.floor(opts.maxTicks))
  const minAlpha = opts.minAlpha ?? SETTLE_ALPHA
  if (budgetMs <= 0 || maxTicks <= 0) return { ticks: 0, spentMs: 0 }
  const now =
    opts.now ??
    (() => (typeof performance !== 'undefined' ? performance.now() : Date.now()))
  const start = now()
  let ticks = 0
  let spentMs = 0
  while (ticks < maxTicks && sim.alpha > minAlpha) {
    sim.tick()
    ticks++
    spentMs = now() - start
    if (spentMs >= budgetMs) break
  }
  return { ticks, spentMs }
}

const COLUMN_GAP = 104
const PATH_COLUMN_GAP = 64
const ROW_H = 22
const SIBLING_GAP = 10
const BAND_PAD = 18
const CARD_CLEAR = 8

function isCard(n: GraphNode): boolean {
  return n.type === 'subagent' || n.type === 'step' || n.type === 'intent' || n.type === 'goal' || n.type === 'project'
}

const INTENT_COLUMN_GAP = 120
const INTENT_ROW_GAP = 22

export class ForceSim {
  nodes: GraphNode[]
  edges: GraphEdge[]
  alpha = 1
  mode: LayoutMode
  readonly orbits: number[] = []
  readonly depthBands: DepthBand[] = []
  private index = new Map<string, GraphNode>()
  private anchors = new Map<string, { x: number; y: number }>()
  private readonly columnGap: number

  constructor(model: GraphModel, opts: SimOptions = {}) {
    this.nodes = model.nodes
    this.edges = model.edges
    this.mode = opts.mode ?? 'force'
    this.columnGap = opts.pathMode ? PATH_COLUMN_GAP : COLUMN_GAP
    for (const n of model.nodes) this.index.set(n.id, n)
    if (this.mode === 'force') return
    const previous = opts.previousLayered
    if (previous && previous.mode === this.mode && this.samePlacement(previous)) {
      for (const r of previous.orbits) this.orbits.push(r)
      for (const band of previous.depthBands) this.depthBands.push(band)
      this.anchors = new Map(previous.anchors)
      this.alpha = previous.alpha
      this.copyPositions(previous)
      return
    }
    this.placeAnchors()
    this.alpha = 0
    if (previous && opts.animate && this.copyPositions(previous)) this.reheat(1)
  }

  private samePlacement(previous: ForceSim): boolean {
    return this.columnGap === previous.columnGap
      && this.nodes.length === previous.nodes.length
      && this.edges.length === previous.edges.length
      && this.nodes.every((node, i) => {
        const old = previous.nodes[i]
        return node.id === old.id && node.type === old.type && node.label === old.label
          && node.mainLine === old.mainLine && node.orderTime === old.orderTime && node.depth === old.depth
          && node.h === old.h && node.w === old.w && radiusOf(node) === radiusOf(old)
      })
      && this.edges.every((edge, i) => {
        const old = previous.edges[i]
        return edge.source === old.source && edge.target === old.target && edge.kind === old.kind
      })
  }

  private copyPositions(previous: ForceSim): boolean {
    let moved = false
    for (const node of this.nodes) {
      const old = previous.index.get(node.id)
      if (!old) continue
      moved ||= node.x !== old.x || node.y !== old.y
      node.x = old.x
      node.y = old.y
    }
    return moved
  }

  private placeAnchors() {
    this.placeLayered()
    if (this.mode !== 'orbit') return
    this.depthBands.length = 0
    this.orbits.length = 0
    const center = this.nodes.find(n => n.type === 'project') ?? this.nodes[0]
    if (!center) return

    const columns = new Map<number, GraphNode[]>()
    for (const n of this.nodes) {
      if (n === center) continue
      const column = columns.get(n.x) ?? []
      column.push(n)
      columns.set(n.x, column)
    }
    const parent = new Map<string, GraphNode>()
    for (const e of this.edges) {
      if (!['intent', 'premise', 'goal', 'delegation', 'brief'].includes(e.kind)) continue
      const from = this.index.get(e.source)
      const to = this.index.get(e.target)
      if (from && to && from.x < to.x && from.x > (parent.get(to.id)?.x ?? -Infinity)) {
        parent.set(to.id, from)
      }
    }
    const extent = (n: GraphNode) => isCard(n) && n.type !== 'step'
      ? Math.hypot(n.w, n.h) : radiusOf(n)
    const rings = [...columns.keys()].sort((a, b) => a - b).map(x => columns.get(x)!)
    const children = new Map<GraphNode, GraphNode[]>()
    let outer = extent(center)
    const gaps: number[] = []
    const turn = 2 * Math.PI
    for (const ring of rings) {
      let max = 0
      let perimeter = 0
      for (const n of ring.sort((a, b) => a.y - b.y)) {
        const owner = parent.get(n.id) ?? center
        const siblings = children.get(owner) ?? []
        siblings.push(n)
        children.set(owner, siblings)
        max = Math.max(max, extent(n))
        perimeter += 2 * extent(n) + 16
      }
      const gap = outer - (this.orbits.at(-1) ?? 0) + 88 + max
      const radius = Math.max(outer + 88 + max, perimeter / turn + max)
      gaps.push(gap)
      this.orbits.push(radius)
      outer = radius + max
    }
    const pitch = (this.orbits.at(-1) ?? 0) / Math.max(1, rings.length)
    for (let i = rings.length - 2; i >= 0; i--) {
      const limit = this.orbits[i + 1] - gaps[i + 1]
      this.orbits[i] = Math.max(this.orbits[i], Math.min(limit, (i + 1) * pitch))
    }

    const spans = new Map<GraphNode, number>()
    const sum = (list: GraphNode[]) => list.reduce((total, n) => total + spans.get(n)!, 0)
    for (let i = rings.length - 1; i >= 0; i--) {
      for (const n of rings[i]) {
        const own = 2 * Math.asin((extent(n) + 8) / this.orbits[i])
        spans.set(n, Math.max(own, sum(children.get(n) ?? [])))
      }
    }
    const scale = Math.max(1, sum(children.get(center) ?? []) / turn)
    const angles = new Map<GraphNode, number>()
    const distribute = (node: GraphNode, angle: number, span: number) => {
      const list = children.get(node)
      if (!list) return
      const unit = span / sum(list)
      let start = angle - span / 2
      for (const child of list) {
        const width = spans.get(child)! * unit
        angles.set(child, start + width / 2)
        spans.set(child, width)
        start += width
      }
    }
    center.x = center.y = 0
    this.anchors.set(center.id, { x: 0, y: 0 })
    distribute(center, 0, turn)
    for (const [i, ring] of rings.entries()) {
      const radius = this.orbits[i] * scale
      this.orbits[i] = radius
      for (const n of ring) {
        const angle = angles.get(n)!
        n.x = Math.cos(angle) * radius
        n.y = Math.sin(angle) * radius
        this.anchors.set(n.id, { x: n.x, y: n.y })
        distribute(n, angle, spans.get(n)!)
      }
    }
  }

  private placeLayered() {
    const project = this.nodes.find((n) => n.type === 'project') ?? this.nodes[0]
    if (!project) return
    if (this.edges.some((edge) => edge.kind === 'premise' && this.index.get(edge.source)?.type === 'step')) {
      this.placeIntentColumns(project)
      return
    }

    const children = new Map<string, GraphNode[]>()
    const parentOf = new Map<string, string>()
    const addChild = (child: GraphNode, parent: GraphNode) => {
      if (child === parent || parentOf.has(child.id)) return
      parentOf.set(child.id, parent.id)
      const list = children.get(parent.id) ?? []
      list.push(child)
      children.set(parent.id, list)
    }
    const nodeOf = (id: string) => this.index.get(id)

    for (const e of this.edges) {
      if (e.kind !== 'intent') continue
      const s = nodeOf(e.source)
      const t = nodeOf(e.target)
      if (!s || !t) continue
      if (s.type === 'step' && (t.type === 'fact' || t.type === 'ghost')) addChild(t, s)
    }
    const stepParent = new Map<string, GraphNode>()
    for (const e of this.edges) {
      if (e.kind !== 'premise') continue
      const s = nodeOf(e.source)
      const t = nodeOf(e.target)
      if (!s || !t) continue
      if (t.type !== 'step') continue
      if (s.type !== 'fact' && s.type !== 'boundary' && s.type !== 'project' && s.type !== 'step') continue
      const held = stepParent.get(t.id)
      if (!held || s.depth > held.depth) stepParent.set(t.id, s)
    }
    for (const [id, parent] of stepParent) {
      const step = nodeOf(id)
      if (step) addChild(step, parent)
    }
    for (const e of this.edges) {
      if (e.kind !== 'goal') continue
      const s = nodeOf(e.source)
      const t = nodeOf(e.target)
      if (s && t && t.type === 'goal') addChild(t, s)
    }
    for (const e of this.edges) {
      if (e.kind !== 'brief' && e.kind !== 'delegation') continue
      const s = nodeOf(e.source)
      const t = nodeOf(e.target)
      if (s && t) addChild(t, s)
    }
    for (const n of this.nodes) {
      if (n !== project && !parentOf.has(n.id)) addChild(n, project)
    }

    const rank = (n: GraphNode) => (n.type === 'step' ? 0 : n.type === 'goal' ? 2 : n.type === 'subagent' ? 3 : 1)
    for (const list of children.values()) {
      list.sort((a, b) => {
        const at = a.orderTime ?? ''
        const bt = b.orderTime ?? ''
        if (at !== bt) return at < bt ? -1 : 1
        const ra = rank(a)
        const rb = rank(b)
        if (ra !== rb) return ra - rb
        if (a.label !== b.label) return a.label < b.label ? -1 : 1
        return a.id < b.id ? -1 : a.id > b.id ? 1 : 0
      })
    }

    const column = new Map<string, number>()
    const ordered: GraphNode[] = []
    const roots: GraphNode[] = []
    const treeChildren = new Map<string, GraphNode[]>()
    for (const root of [project, ...this.nodes]) {
      if (column.has(root.id)) continue
      roots.push(root)
      const stack: { node: GraphNode; parent?: GraphNode; col: number }[] = [{ node: root, col: 0 }]
      while (stack.length) {
        const { node, parent, col } = stack.pop()!
        if (column.has(node.id)) continue
        column.set(node.id, col)
        ordered.push(node)
        if (parent) {
          const siblings = treeChildren.get(parent.id)
          if (siblings) siblings.push(node)
          else treeChildren.set(parent.id, [node])
        }
        const kids = children.get(node.id) ?? []
        for (let i = kids.length - 1; i >= 0; i--) stack.push({ node: kids[i], parent: node, col: col + 1 })
      }
    }

    const blocks = new Map<string, { height: number; center: number; childOffset: number }>()
    for (let i = ordered.length - 1; i >= 0; i--) {
      const node = ordered[i]
      const half = node.type === 'fact' || node.type === 'ghost'
        ? Math.max(node.h, radiusOf(node))
        : node.h + (isCard(node) ? CARD_CLEAR : 0)
      const own = Math.max(ROW_H, 2 * half)
      const kids = treeChildren.get(node.id) ?? []
      if (kids.length === 0) {
        blocks.set(node.id, { height: own, center: own / 2, childOffset: 0 })
        continue
      }
      let bottom = 0
      let first = 0
      let last = 0
      for (const [index, kid] of kids.entries()) {
        if (index > 0) bottom += SIBLING_GAP
        const block = blocks.get(kid.id)!
        last = bottom + block.center
        if (index === 0) first = last
        bottom += block.height
      }
      const center = (first + last) / 2
      const childOffset = Math.max(0, half - center)
      blocks.set(node.id, {
        height: Math.max(own, bottom + childOffset, center + childOffset + half),
        center: center + childOffset,
        childOffset,
      })
    }

    const tops = new Map<string, number>()
    let rootTop = 0
    for (const root of roots) {
      tops.set(root.id, rootTop)
      rootTop += blocks.get(root.id)!.height + SIBLING_GAP
    }
    for (const node of ordered) {
      const top = tops.get(node.id)!
      const block = blocks.get(node.id)!
      node.y = top + block.center
      let childTop = top + block.childOffset
      for (const child of treeChildren.get(node.id) ?? []) {
        tops.set(child.id, childTop)
        childTop += blocks.get(child.id)!.height + SIBLING_GAP
      }
    }

    let minY = Infinity
    let maxY = -Infinity
    for (const n of this.nodes) {
      minY = Math.min(minY, n.y)
      maxY = Math.max(maxY, n.y)
    }
    const shift = (minY + maxY) / 2

    const halfWidth = (n: GraphNode) => {
      if (n.type === 'fact' || n.type === 'ghost') return radiusOf(n)
      return Math.max(n.w, 8)
    }
    const widest = new Map<number, number>()
    let lastColumn = 0
    for (const n of this.nodes) {
      const col = column.get(n.id) ?? 0
      widest.set(col, Math.max(widest.get(col) ?? 0, halfWidth(n)))
      lastColumn = Math.max(lastColumn, col)
    }
    const columnX: number[] = [0]
    for (let col = 1; col <= lastColumn; col++) {
      columnX[col] =
        columnX[col - 1] + (widest.get(col - 1) ?? 0) + this.columnGap + (widest.get(col) ?? 0)
    }
    const span = maxY - minY
    const rowScale = span > 0 && this.columnGap === COLUMN_GAP
      ? Math.max(1, Math.min(3, columnX[lastColumn] / (3 * span)))
      : 1
    for (const n of this.nodes) {
      n.y = (n.y - shift) * rowScale
      n.x = columnX[column.get(n.id) ?? 0]
      n.vx = 0
      n.vy = 0
      this.anchors.set(n.id, { x: n.x, y: n.y })
    }
    for (let col = 0; col <= lastColumn; col++) {
      const half = widest.get(col) ?? 0
      this.depthBands.push({
        depth: col,
        x1: columnX[col] - half - BAND_PAD,
        x2: columnX[col] + half + BAND_PAD,
      })
    }
  }

  private placeIntentColumns(project: GraphNode) {
    const columns = new Map<number, GraphNode[]>()
    for (const node of this.nodes) {
      if (node === project) continue
      const depth = Math.max(1, node.depth)
      const list = columns.get(depth) ?? []
      list.push(node)
      columns.set(depth, list)
    }
    for (const list of columns.values()) {
      list.sort((a, b) => {
        const am = a.mainLine === true ? 0 : 1
        const bm = b.mainLine === true ? 0 : 1
        if (am !== bm) return am - bm
        const at = a.orderTime ?? ''
        const bt = b.orderTime ?? ''
        if (at !== bt) return at < bt ? -1 : 1
        return a.id < b.id ? -1 : a.id > b.id ? 1 : 0
      })
    }
    const depths = [...columns.keys()].sort((a, b) => a - b)
    const halfWidth = (node: GraphNode) => Math.max(node.w, 8)
    const xs = new Map<number, number>()
    const source = new Map<string, GraphNode>()
    for (const edge of this.edges) {
      if (edge.kind !== 'premise') continue
      const parent = this.index.get(edge.source)
      const child = this.index.get(edge.target)
      if (parent && child && parent.depth < child.depth && parent.depth > (source.get(child.id)?.depth ?? -1)) {
        source.set(child.id, parent)
      }
    }
    let right = halfWidth(project)
    for (const depth of depths) {
      const list = columns.get(depth)!
      let half = 0
      for (const node of list) half = Math.max(half, halfWidth(node))
      const x = right + INTENT_COLUMN_GAP + half
      xs.set(depth, x)
      right = x + half
    }
    project.x = 0
    project.y = 0
    project.vx = 0
    project.vy = 0
    this.anchors.set(project.id, { x: 0, y: 0 })
    for (const depth of depths) {
      const list = columns.get(depth)!
      const cx = xs.get(depth)!
      list.sort((a, b) => (source.get(a.id)?.y ?? 0) - (source.get(b.id)?.y ?? 0))
      let bottom = 0
      for (const node of list) {
        const half = Math.max(node.h, 8)
        node.x = cx
        node.y = bottom + half
        bottom = node.y + half + INTENT_ROW_GAP
        node.vx = node.vy = 0
      }
      const shift = (bottom - INTENT_ROW_GAP) / 2
      for (const node of list) {
        node.y -= shift
        this.anchors.set(node.id, { x: node.x, y: node.y })
      }
    }
    for (const depth of depths) {
      const list = columns.get(depth)!
      let half = 0
      for (const node of list) half = Math.max(half, halfWidth(node))
      this.depthBands.push({ depth, x1: xs.get(depth)! - half - BAND_PAD, x2: xs.get(depth)! + half + BAND_PAD })
    }
    this.depthBands.unshift({
      depth: 0,
      x1: project.x - halfWidth(project) - BAND_PAD,
      x2: project.x + halfWidth(project) + BAND_PAD,
    })
    this.alpha = 0
  }

  reheat(alpha = 0.85) {
    this.alpha = Math.max(this.alpha, alpha)
  }

  holdAt(id: string, x: number, y: number) {
    if (this.mode === 'force') return
    const node = this.index.get(id)
    if (!node) return
    node.x = x
    node.y = y
    node.vx = 0
    node.vy = 0
    this.anchors.set(id, { x, y })
  }

  relayout() {
    if (this.mode !== 'force') {
      const painted = this.nodes.map((n) => ({ id: n.id, x: n.x, y: n.y }))
      this.depthBands.length = 0
      this.anchors.clear()
      this.placeAnchors()
      for (const p of painted) {
        const node = this.index.get(p.id)
        if (!node) continue
        node.x = p.x
        node.y = p.y
        node.vx = 0
        node.vy = 0
      }
    }
    this.reheat(1)
  }

  get running() {
    return this.alpha > SETTLE_ALPHA
  }

  get tickStrategy(): 'exact' | 'barnes-hut' {
    return this.mode === 'force' && this.nodes.length >= BH_MIN_NODES
      ? 'barnes-hut'
      : 'exact'
  }

  tick() {
    if (this.mode !== 'force') {
      const a = this.alpha
      this.alpha *= 0.985
      for (const n of this.nodes) {
        const anchor = this.anchors.get(n.id)
        if (anchor) {
          if (this.running) {
            n.x += (anchor.x - n.x) * 0.12 * a
            n.y += (anchor.y - n.y) * 0.12 * a
          } else {
            n.x = anchor.x
            n.y = anchor.y
          }
        }
        n.vx = 0
        n.vy = 0
      }
      return
    }

    const nodes = this.nodes
    const n = nodes.length
    if (n === 0) return
    const a = this.alpha

    if (this.tickStrategy === 'barnes-hut') {
      const tree = buildQuadtree(nodes, { theta: BH_THETA })
      repulse(nodes, tree, a)
      collide(nodes, tree, a)
    } else {
      for (let i = 0; i < n; i++) {
        const A = nodes[i]
        for (let j = i + 1; j < n; j++) {
          const B = nodes[j]
          let dx = B.x - A.x
          let dy = B.y - A.y
          let d2 = dx * dx + dy * dy
          if (d2 < 0.01) {
            dx = (Math.random() - 0.5) * 2
            dy = (Math.random() - 0.5) * 2
            d2 = dx * dx + dy * dy
          }
          const d = Math.sqrt(d2)
          const minD = collideRadius(A) + collideRadius(B) + COLLIDE_PAD
          let f = (REPULSION_K * a) / d2
          if (d < minD) f += (minD - d) * COLLIDE_STRENGTH * a
          const fx = (dx / d) * f
          const fy = (dy / d) * f
          A.vx -= fx
          A.vy -= fy
          B.vx += fx
          B.vy += fy
        }
      }
    }

    for (const e of this.edges) {
      const s = this.index.get(e.source)
      const t = this.index.get(e.target)
      if (!s || !t) continue
      const dx = t.x - s.x
      const dy = t.y - s.y
      const d = Math.max(Math.sqrt(dx * dx + dy * dy), 0.01)
      const rest = restOf(e.kind)
      const f = (d - rest) * 0.011 * a
      const fx = (dx / d) * f
      const fy = (dy / d) * f
      s.vx += fx
      s.vy += fy
      t.vx -= fx
      t.vy -= fy
    }

    const gravity = 0.0012
    for (const node of nodes) {
      node.vx -= node.x * gravity * a
      node.vy -= node.y * gravity * a
      node.vx *= 0.82
      node.vy *= 0.82
      const v = Math.hypot(node.vx, node.vy)
      const cap = 30
      if (v > cap) {
        node.vx = (node.vx / v) * cap
        node.vy = (node.vy / v) * cap
      }
      node.x += node.vx
      node.y += node.vy
    }

    this.alpha *= 0.985
  }
}

function restOf(kind: GraphEdge['kind']): number {
  switch (kind) {
    case 'brief':
      return 300
    case 'intent':
    case 'premise':
      return 220
    case 'reference':
      return 260
    case 'supports':
      return 230
    case 'host':
      return 175
    case 'goal':
      return 230
    default:
      return 190
  }
}
