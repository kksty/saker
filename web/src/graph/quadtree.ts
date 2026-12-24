import type { GraphNode } from './model.ts'

export const REPULSION_K = 14000
export const COLLIDE_PAD = 26
export const COLLIDE_STRENGTH = 1.1

export function radiusOf(n: GraphNode): number {
  if (n.type === 'intent') return Math.hypot(n.w, n.h) * 0.78
  if (n.type === 'goal') return Math.hypot(n.w, n.h) * 0.7
  if (n.type === 'project') return Math.hypot(n.w, n.h) * 0.72
  if (n.type === 'step') return 8
  if (n.type === 'ghost') return 7
  return 7 + Math.min(n.degree, 6) * 1.6
}

export function collideRadius(n: GraphNode): number {
  if (n.type === 'intent' || n.type === 'project' || n.type === 'goal') {
    return Math.max(radiusOf(n), n.w * 0.92)
  }
  return radiusOf(n)
}

function coincidentAngle(i: number, j: number): number {
  let h = (Math.imul(i + 1, 0x9e3779b1) ^ Math.imul(j + 1, 0x85ebca6b)) >>> 0
  h = (h ^ (h >>> 15)) >>> 0
  return (h / 4294967295) * Math.PI * 2
}

export interface QuadtreeOptions {
  theta?: number
  capacity?: number
  maxDepth?: number
}

export interface QuadNode {
  x0: number
  y0: number
  size: number
  cx: number
  cy: number
  mass: number
  maxRadius: number
  leaf: boolean
  children: QuadNode[] | null
  body: number[] | null
}

const DEFAULT_THETA = 0.7
const DEFAULT_CAPACITY = 8
const DEFAULT_MAX_DEPTH = 20

export class Quadtree {
  readonly nodes: ReadonlyArray<GraphNode>
  readonly theta: number
  readonly capacity: number
  readonly maxDepth: number
  readonly root: QuadNode
  visits = 0

  constructor(nodes: ReadonlyArray<GraphNode>, opts: QuadtreeOptions = {}) {
    this.nodes = nodes
    this.theta = opts.theta ?? DEFAULT_THETA
    this.capacity = Math.max(1, Math.floor(opts.capacity ?? DEFAULT_CAPACITY))
    this.maxDepth = Math.max(1, Math.floor(opts.maxDepth ?? DEFAULT_MAX_DEPTH))
    this.root = this.build()
  }

  resetVisits(): void {
    this.visits = 0
  }

  queryRadius(x: number, y: number, r: number): number[] {
    if (this.root.mass === 0 || !(r >= 0)) return []
    const out: number[] = []
    const r2 = r * r
    const stack: QuadNode[] = [this.root]
    while (stack.length > 0) {
      const q = stack.pop()!
      this.visits++
      if (q.mass === 0) continue
      if (minDist2(q, x, y) > r2) continue
      if (q.leaf) {
        for (const idx of q.body!) {
          this.visits++
          const n = this.nodes[idx]
          const dx = n.x - x
          const dy = n.y - y
          if (dx * dx + dy * dy <= r2) out.push(idx)
        }
      } else {
        for (const child of q.children!) stack.push(child)
      }
    }
    out.sort((a, b) => a - b)
    return out
  }

  private build(): QuadNode {
    const nodes = this.nodes
    if (nodes.length === 0) {
      return {
        x0: 0,
        y0: 0,
        size: 1,
        cx: 0,
        cy: 0,
        mass: 0,
        maxRadius: 0,
        leaf: true,
        children: null,
        body: [],
      }
    }
    let minX = Infinity
    let minY = Infinity
    let maxX = -Infinity
    let maxY = -Infinity
    for (const n of nodes) {
      if (n.x < minX) minX = n.x
      if (n.x > maxX) maxX = n.x
      if (n.y < minY) minY = n.y
      if (n.y > maxY) maxY = n.y
    }
    const span = Math.max(maxX - minX, maxY - minY)
    const size = (span > 0 ? span : 1) + 2
    const root: QuadNode = {
      x0: (minX + maxX) / 2 - size / 2,
      y0: (minY + maxY) / 2 - size / 2,
      size,
      cx: 0,
      cy: 0,
      mass: 0,
      maxRadius: 0,
      leaf: true,
      children: null,
      body: [],
    }
    for (let i = 0; i < nodes.length; i++) this.insert(root, i, 0)
    return root
  }

  private insert(q: QuadNode, idx: number, depth: number): void {
    const body = this.nodes[idx]
    const mass = q.mass + 1
    q.cx = (q.cx * q.mass + body.x) / mass
    q.cy = (q.cy * q.mass + body.y) / mass
    q.mass = mass
    const r = collideRadius(body)
    if (r > q.maxRadius) q.maxRadius = r

    if (q.leaf) {
      q.body!.push(idx)
      if (q.body!.length <= this.capacity || depth >= this.maxDepth) return
      const held = q.body!
      q.body = null
      q.leaf = false
      q.children = makeChildren(q)
      for (const heldIdx of held) this.insertIntoChild(q, heldIdx, depth)
      return
    }
    this.insertIntoChild(q, idx, depth)
  }

  private insertIntoChild(q: QuadNode, idx: number, depth: number): void {
    const body = this.nodes[idx]
    const half = q.size / 2
    const east = body.x >= q.x0 + half ? 1 : 0
    const north = body.y >= q.y0 + half ? 1 : 0
    this.insert(q.children![north * 2 + east], idx, depth + 1)
  }
}

function makeChildren(q: QuadNode): QuadNode[] {
  const half = q.size / 2
  const out: QuadNode[] = []
  for (let i = 0; i < 4; i++) {
    out.push({
      x0: q.x0 + (i % 2) * half,
      y0: q.y0 + Math.floor(i / 2) * half,
      size: half,
      cx: 0,
      cy: 0,
      mass: 0,
      maxRadius: 0,
      leaf: true,
      children: null,
      body: [],
    })
  }
  return out
}

function contains(q: QuadNode, x: number, y: number): boolean {
  return x >= q.x0 && x < q.x0 + q.size && y >= q.y0 && y < q.y0 + q.size
}

function minDist2(q: QuadNode, x: number, y: number): number {
  const dx = x < q.x0 ? q.x0 - x : x > q.x0 + q.size ? x - (q.x0 + q.size) : 0
  const dy = y < q.y0 ? q.y0 - y : y > q.y0 + q.size ? y - (q.y0 + q.size) : 0
  return dx * dx + dy * dy
}

export function buildQuadtree(
  nodes: ReadonlyArray<GraphNode>,
  opts?: QuadtreeOptions,
): Quadtree {
  return new Quadtree(nodes, opts)
}

export function repulse(
  nodes: ReadonlyArray<GraphNode>,
  tree: Quadtree,
  alpha: number,
): void {
  const bodies = tree.nodes
  const theta2 = tree.theta * tree.theta
  const stack: QuadNode[] = []
  for (let i = 0; i < nodes.length; i++) {
    const target = nodes[i]
    let sp = 0
    stack[sp++] = tree.root
    while (sp > 0) {
      const q = stack[--sp]
      tree.visits++
      if (q.mass === 0) continue
      const dx = q.cx - target.x
      const dy = q.cy - target.y
      const d2 = dx * dx + dy * dy
      if (!contains(q, target.x, target.y) && d2 > 0 && q.size * q.size < theta2 * d2) {
        const f = (REPULSION_K * alpha * q.mass) / d2
        const inv = f / Math.sqrt(d2)
        target.vx -= dx * inv
        target.vy -= dy * inv
      } else if (q.leaf) {
        for (const j of q.body!) {
          if (j === i) continue
          tree.visits++
          const other = bodies[j]
          let ex = other.x - target.x
          let ey = other.y - target.y
          let e2 = ex * ex + ey * ey
          if (e2 < 0.01) {
            const angle = coincidentAngle(i, j)
            ex = Math.cos(angle) * 2
            ey = Math.sin(angle) * 2
            e2 = 4
          }
          const d = Math.sqrt(e2)
          const f = (REPULSION_K * alpha) / e2
          target.vx -= (ex / d) * f
          target.vy -= (ey / d) * f
        }
      } else {
        for (const child of q.children!) stack[sp++] = child
      }
    }
  }
}

export function collide(
  nodes: ReadonlyArray<GraphNode>,
  tree: Quadtree,
  alpha = 1,
): void {
  const bodies = tree.nodes
  const stack: QuadNode[] = []
  for (let i = 0; i < nodes.length; i++) {
    const a = nodes[i]
    const ra = collideRadius(a)
    let sp = 0
    stack[sp++] = tree.root
    while (sp > 0) {
      const q = stack[--sp]
      tree.visits++
      if (q.mass === 0) continue
      const reach = ra + q.maxRadius + COLLIDE_PAD
      if (minDist2(q, a.x, a.y) > reach * reach) continue
      if (q.leaf) {
        for (const j of q.body!) {
          if (j <= i) continue
          tree.visits++
          const b = bodies[j]
          let dx = b.x - a.x
          let dy = b.y - a.y
          let d2 = dx * dx + dy * dy
          if (d2 < 0.01) {
            const angle = coincidentAngle(i, j)
            dx = Math.cos(angle) * 2
            dy = Math.sin(angle) * 2
            d2 = 4
          }
          const d = Math.sqrt(d2)
          const minD = ra + collideRadius(b) + COLLIDE_PAD
          if (d >= minD) continue
          const f = (minD - d) * COLLIDE_STRENGTH * alpha
          const fx = (dx / d) * f
          const fy = (dy / d) * f
          a.vx -= fx
          a.vy -= fy
          b.vx += fx
          b.vy += fy
        }
      } else {
        for (const child of q.children!) stack[sp++] = child
      }
    }
  }
}
