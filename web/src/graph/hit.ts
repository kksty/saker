import type { GraphEdge, GraphNode } from './model.ts'
import {
  edgeCurve,
  edgeHitAnchor,
  halfExtentX,
  layeredEdgePorts,
  pointOnCurve,
  type EdgePorts,
} from './render.ts'
import { radiusOf } from './sim.ts'

export const HOVERABLE_EDGE_KINDS: ReadonlySet<GraphEdge['kind']> = new Set([
  'intent',
  'premise',
  'reference',
  'pin',
  'supports',
  'goal',
  'brief',
])

const EDGE_SEGMENTS = 16

const MIN_CELL = 32

const MAX_CELLS_PER_QUERY = 4096

const KEY_BIAS = 1 << 20
const KEY_SPAN = 1 << 21

export interface GraphIndexStats {
  nodeCandidates: number
  edgeCandidates: number
  queries: number
}

function distToSegment(
  px: number,
  py: number,
  x1: number,
  y1: number,
  x2: number,
  y2: number,
): number {
  const dx = x2 - x1
  const dy = y2 - y1
  const len = dx * dx + dy * dy
  if (len <= 0.0001) return Math.hypot(px - x1, py - y1)
  let t = ((px - x1) * dx + (py - y1) * dy) / len
  t = Math.max(0, Math.min(1, t))
  return Math.hypot(px - (x1 + t * dx), py - (y1 + t * dy))
}

interface HalfExtent {
  halfW: number
  halfH: number
}

function drawnExtent(n: GraphNode, layered: boolean): HalfExtent {
  const dot = n.type === 'fact' || n.type === 'ghost'
  return {
    halfW: dot ? radiusOf(n) : halfExtentX(n, layered),
    halfH: dot ? radiusOf(n) : n.h,
  }
}

function nearestHit(
  nodes: readonly GraphNode[],
  x: number,
  y: number,
  pad: number,
  layered: boolean,
  accept: (n: GraphNode) => boolean,
): GraphNode | null {
  let best: GraphNode | null = null
  let bestD = Infinity
  for (const n of nodes) {
    if (!accept(n)) continue
    const { halfW, halfH } = drawnExtent(n, layered)
    const w = halfW + pad
    const h = halfH + pad
    const dx = x - n.x
    const dy = y - n.y
    if (Math.abs(dx) > w || Math.abs(dy) > h) continue
    const d = Math.hypot(dx / Math.max(w, 0.001), dy / Math.max(h, 0.001))
    if (d < bestD) {
      best = n
      bestD = d
    }
  }
  return best
}

export function nodeHitTest(
  nodes: readonly GraphNode[],
  x: number,
  y: number,
  pad: number,
  layered: boolean,
  gate?: TimelineGate | null,
): GraphNode | null {
  return nearestHit(nodes, x, y, pad, layered, (n) => n.type !== 'ghost' && isRevealed(gate, n.id))
}

export function ghostHitTest(
  nodes: readonly GraphNode[],
  x: number,
  y: number,
  pad: number,
  layered: boolean,
  gate?: TimelineGate | null,
): GraphNode | null {
  return nearestHit(nodes, x, y, pad, layered, (n) => n.type === 'ghost' && isRevealed(gate, n.id))
}

type EdgeFilter = (edge: GraphEdge) => boolean

export function edgeHitTest(
  edges: readonly GraphEdge[],
  byId: ReadonlyMap<string, GraphNode>,
  x: number,
  y: number,
  tol: number,
  layered: boolean,
  gate?: TimelineGate | null,
  visible?: EdgeFilter,
  ports?: ReadonlyMap<string, EdgePorts> | null,
): GraphEdge | null {
  let best: GraphEdge | null = null
  let bestD = Infinity
  const sharedPorts = ports ?? (layered ? layeredEdgePorts(edges, byId, layered) : null)
  for (const e of edges) {
    if (visible && !visible(e)) continue
    if (e.layoutOnly || !HOVERABLE_EDGE_KINDS.has(e.kind) || !isRevealed(gate, e.source) || !isRevealed(gate, e.target)) continue
    const s = byId.get(e.source)
    const t = byId.get(e.target)
    if (!s || !t) continue
    const curve = edgeCurve(s, t, layered, e.kind, edgeHitAnchor(sharedPorts, e.id))
    let prev = pointOnCurve(curve, 0)
    for (let i = 1; i <= EDGE_SEGMENTS; i++) {
      const at = pointOnCurve(curve, i / EDGE_SEGMENTS)
      const d = distToSegment(x, y, prev.x, prev.y, at.x, at.y)
      if (d < tol && d < bestD) {
        best = e
        bestD = d
      }
      prev = at
    }
  }
  return best
}

export interface GraphPick {
  node: GraphNode | null
  ghost: GraphNode | null
  edge: GraphEdge | null
}

export function pickAt(
  nodes: readonly GraphNode[],
  edges: readonly GraphEdge[],
  byId: ReadonlyMap<string, GraphNode>,
  x: number,
  y: number,
  pad: number,
  tol: number,
  layered: boolean,
  gate?: TimelineGate | null,
  visible?: EdgeFilter,
): GraphPick {
  const node = nodeHitTest(nodes, x, y, pad, layered, gate)
  if (node) return { node, ghost: null, edge: null }
  const ghost = ghostHitTest(nodes, x, y, pad, layered, gate)
  if (ghost) return { node: null, ghost, edge: null }
  return { node: null, ghost: null, edge: edgeHitTest(edges, byId, x, y, tol, layered, gate, visible) }
}

class UniformGrid {
  private readonly cellX: number
  private readonly cellY: number
  private readonly ox: number
  private readonly oy: number
  private readonly buckets = new Map<number, number[]>()

  constructor(indexes: readonly number[], boxes: readonly number[], density = indexes.length) {
    const count = indexes.length
    let minX = Infinity
    let minY = Infinity
    let maxX = -Infinity
    let maxY = -Infinity
    for (let i = 0; i < count; i++) {
      const b = i * 4
      if (boxes[b] < minX) minX = boxes[b]
      if (boxes[b + 1] < minY) minY = boxes[b + 1]
      if (boxes[b + 2] > maxX) maxX = boxes[b + 2]
      if (boxes[b + 3] > maxY) maxY = boxes[b + 3]
    }
    if (count === 0 || !Number.isFinite(minX) || !Number.isFinite(maxX)) {
      this.cellX = this.cellY = MIN_CELL
      this.ox = 0
      this.oy = 0
      return
    }
    const divisions = Math.ceil(Math.sqrt(Math.max(1, density)))
    this.cellX = Math.max(MIN_CELL, (maxX - minX) / divisions)
    this.cellY = Math.max(MIN_CELL, (maxY - minY) / divisions)
    this.ox = minX
    this.oy = minY
    for (let i = 0; i < count; i++) {
      const b = i * 4
      const index = indexes[i]
      this.insert(index, boxes[b], boxes[b + 1], boxes[b + 2], boxes[b + 3])
    }
  }

  private insert(index: number, minX: number, minY: number, maxX: number, maxY: number) {
    const ix0 = Math.floor((minX - this.ox) / this.cellX)
    const ix1 = Math.floor((maxX - this.ox) / this.cellX)
    const iy0 = Math.floor((minY - this.oy) / this.cellY)
    const iy1 = Math.floor((maxY - this.oy) / this.cellY)
    for (let ix = ix0; ix <= ix1; ix++) {
      for (let iy = iy0; iy <= iy1; iy++) {
        const key = (ix + KEY_BIAS) * KEY_SPAN + (iy + KEY_BIAS)
        const list = this.buckets.get(key)
        if (list) {
          if (list[list.length - 1] !== index) list.push(index)
        } else {
          this.buckets.set(key, [index])
        }
      }
    }
  }

  query(minX: number, minY: number, maxX: number, maxY: number): number[] {
    if (!Number.isFinite(minX) || !Number.isFinite(minY) || !Number.isFinite(maxX) || !Number.isFinite(maxY)) {
      return []
    }
    const ix0 = Math.floor((Math.min(minX, maxX) - this.ox) / this.cellX)
    const ix1 = Math.floor((Math.max(minX, maxX) - this.ox) / this.cellX)
    const iy0 = Math.floor((Math.min(minY, maxY) - this.oy) / this.cellY)
    const iy1 = Math.floor((Math.max(minY, maxY) - this.oy) / this.cellY)
    const seen = new Set<number>()
    const cells = (ix1 - ix0 + 1) * (iy1 - iy0 + 1)
    if (cells > MAX_CELLS_PER_QUERY) {
      for (const list of this.buckets.values()) for (const i of list) seen.add(i)
    } else {
      for (let ix = ix0; ix <= ix1; ix++) {
        const row = (ix + KEY_BIAS) * KEY_SPAN
        for (let iy = iy0; iy <= iy1; iy++) {
          const list = this.buckets.get(row + (iy + KEY_BIAS))
          if (!list) continue
          for (const i of list) seen.add(i)
        }
      }
    }
    return [...seen].sort((a, b) => a - b)
  }
}

interface FlatBoxes {
  indexes: number[]
  boxes: number[]
}

export class GraphIndex {
  private readonly layered: boolean
  private readonly byId: Map<string, GraphNode>
  private readonly nodeList: GraphNode[] = []
  private readonly edgeList: GraphEdge[] = []
  private readonly ports: Map<string, EdgePorts>
  private readonly nodeGrid: UniformGrid
  private readonly edgeGrid: UniformGrid
  readonly stats: GraphIndexStats = { nodeCandidates: 0, edgeCandidates: 0, queries: 0 }

  constructor(nodes: readonly GraphNode[], edges: readonly GraphEdge[], opts: { layered: boolean }) {
    this.layered = opts.layered
    this.byId = new Map(nodes.map((n) => [n.id, n]))
    this.ports = layeredEdgePorts(edges, this.byId, this.layered)

    const nodeData: FlatBoxes = { indexes: [], boxes: [] }
    for (const n of nodes) {
      const { halfW, halfH } = drawnExtent(n, this.layered)
      nodeData.indexes.push(this.nodeList.length)
      this.nodeList.push(n)
      nodeData.boxes.push(n.x - halfW, n.y - halfH, n.x + halfW, n.y + halfH)
    }
    this.nodeGrid = new UniformGrid(nodeData.indexes, nodeData.boxes)

    const edgeData: FlatBoxes = { indexes: [], boxes: [] }
    for (const e of edges) {
      if (e.layoutOnly || !HOVERABLE_EDGE_KINDS.has(e.kind)) continue
      const s = this.byId.get(e.source)
      const t = this.byId.get(e.target)
      if (!s || !t) continue
      const index = this.edgeList.length
      this.edgeList.push(e)
      const curve = edgeCurve(s, t, this.layered, e.kind, edgeHitAnchor(this.ports, e.id))
      let prev = pointOnCurve(curve, 0)
      for (let i = 1; i <= EDGE_SEGMENTS; i++) {
        const at = pointOnCurve(curve, i / EDGE_SEGMENTS)
        edgeData.indexes.push(index)
        edgeData.boxes.push(
          Math.min(prev.x, at.x),
          Math.min(prev.y, at.y),
          Math.max(prev.x, at.x),
          Math.max(prev.y, at.y),
        )
        prev = at
      }
    }
    this.edgeGrid = new UniformGrid(edgeData.indexes, edgeData.boxes, this.edgeList.length)
  }

  nodeAt(x: number, y: number, pad: number, gate?: TimelineGate | null): GraphNode | null {
    this.stats.queries++
    if (this.nodeList.length === 0) return null
    const r = Math.max(pad, 0)
    const hits = this.nodeGrid.query(x - r, y - r, x + r, y + r)
    this.stats.nodeCandidates += hits.length
    if (hits.length === 0) return null
    const candidates = hits.map((i) => this.nodeList[i])
    return nodeHitTest(candidates, x, y, pad, this.layered, gate)
  }

  ghostAt(x: number, y: number, pad: number, gate?: TimelineGate | null): GraphNode | null {
    this.stats.queries++
    if (this.nodeList.length === 0) return null
    const r = Math.max(pad, 0)
    const hits = this.nodeGrid.query(x - r, y - r, x + r, y + r)
    this.stats.nodeCandidates += hits.length
    if (hits.length === 0) return null
    const candidates = hits.map((i) => this.nodeList[i])
    return ghostHitTest(candidates, x, y, pad, this.layered, gate)
  }

  pickAt(x: number, y: number, pad: number, tol: number, gate?: TimelineGate | null, visible?: EdgeFilter): GraphPick {
    const node = this.nodeAt(x, y, pad, gate)
    if (node) return { node, ghost: null, edge: null }
    const ghost = this.ghostAt(x, y, pad, gate)
    if (ghost) return { node: null, ghost, edge: null }
    return { node: null, ghost: null, edge: this.edgeAt(x, y, tol, gate, visible) }
  }

  edgeAt(x: number, y: number, tol: number, gate?: TimelineGate | null, visible?: EdgeFilter): GraphEdge | null {
    this.stats.queries++
    if (this.edgeList.length === 0) return null
    const r = Math.max(tol, 0)
    const hits = this.edgeGrid.query(x - r, y - r, x + r, y + r)
    this.stats.edgeCandidates += hits.length
    if (hits.length === 0) return null
    const candidates = hits.map((i) => this.edgeList[i])
    return edgeHitTest(candidates, this.byId, x, y, tol, this.layered, gate, visible, this.ports)
  }
}
import { isRevealed, type TimelineGate } from './timeline.ts'
