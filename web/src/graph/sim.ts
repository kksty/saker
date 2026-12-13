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

// Node geometry lives with the quadtree (the collide pass needs the same radii);
// it is re-exported here because render.ts and the canvas read it from the sim.
export { radiusOf }

/**
 * Three layouts over one graph. Orbit wraps the same columns around the project.
 *
 * force    — the original map: nodes settle on springs, the brief near the
 *            centre. Good for "what is connected to what".
 * layered  — 链路树 / 递进分层: one column per hop, left to right. An intent
 *            step is a labelled pill, the facts it produced are packed in the
 *            column immediately to its right, and a step that consumes several
 *            facts sits one column after the *deepest* of them: a direction
 *            cannot start before the last premise exists. The tree is laid out
 *            deterministically (tidy-tree packing), so no edge has to cross a
 *            neighbouring fan to reach its node: reading left→right is reading
 *            the engagement's progression, and every intent step is a visible
 *            stop instead of a spoke.
 */
export type LayoutMode = 'force' | 'layered' | 'orbit'

export interface SimOptions {
  mode?: LayoutMode
  previousLayered?: ForceSim
  animate?: boolean
  pathMode?: boolean
}

/** What a rebuild needs to know about the simulation it replaces. Only the mode
 *  and the node ids matter: the previous x/y are read by the canvas itself. */
export interface SimSnapshot {
  mode: LayoutMode
  nodes: ReadonlyArray<{ id: string }>
}

// An opening picture must already look like a graph before its first paint (a
// background tab may never get an animation frame), so it is warmed generously.
const INITIAL_WARM_BASE = 520
const INITIAL_WARM_PER_NODE = 6
const INITIAL_WARM_MAX = 900

// A poll that kept the settled force-map picture only has to pull its new nodes
// in; the frame loop finishes the settle. Bounded so one huge poll cannot freeze
// the main thread the way a full warm does (the force tick is O(n²)).
const REBUILD_WARM_BASE = 24
const REBUILD_WARM_PER_ADDED = 8
/** Bound on the rebuild warm: one huge poll cannot stall the main thread. */
export const REBUILD_WARM_MAX = 180

/** Ticks needed to warm a picture with no usable previous positions. */
export function initialWarmTicks(nodeCount: number): number {
  return Math.min(INITIAL_WARM_MAX, INITIAL_WARM_BASE + nodeCount * INITIAL_WARM_PER_NODE)
}

/**
 * How many synchronous settle ticks a (re)build needs before the first paint.
 *
 * Rebuilding after every poll used to re-run the opening warm — hundreds of
 * force ticks, each O(n²) — even though the operator was already looking at a
 * settled picture. The old positions survive a poll, so only the nodes the poll
 * introduced need the simulation to move anything; with none, zero ticks keep
 * the picture exactly still. A layout switch, or a model that shares no node
 * with the previous one (another project's ledger), has no usable previous
 * layout and is warmed like the opening picture.
 */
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
  // Nothing recognisable survived: this is a new picture, not this layout with
  // a few extra nodes, so it needs the opening warm to look like a graph.
  if (kept === 0) return initialWarmTicks(model.nodes.length)
  return Math.min(REBUILD_WARM_MAX, REBUILD_WARM_BASE + added * REBUILD_WARM_PER_ADDED)
}

/** One depth column's horizontal span, for the canvas depth bands. */
export interface DepthBand {
  depth: number
  x1: number
  x2: number
}

export interface MoveCoalescer {
  /** Record the pointer position; the hit test runs at most once per frame. */
  move(x: number, y: number): void
  /** Drop a pending test (pointer left the canvas, or the canvas unmounted). */
  cancel(): void
}

/**
 * Collapse pointer moves to at most one hit test per animation frame.
 *
 * A pointermove fires several times per frame, and each hover test walked every
 * node and sampled every intent/brief edge sixteen times; on a large map that
 * was the hottest path while the operator pointed at something. Only the last
 * position of a frame can be drawn anyway, so the intermediate samples are
 * dropped. This lives beside the simulation because both ride the canvas's one
 * animation-frame clock (and render.ts stays free of DOM/clock calls); the
 * scheduler is injectable so the rule is testable without a DOM.
 */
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
    // A cancel() after the frame was queued leaves nothing to test.
    if (at) onFrame(at.x, at.y)
  }
  return {
    move(x, y) {
      // Latest wins: the frame only needs to know where the pointer ended up.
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

/** Synchronous warm budget before the first paint (docs/33 §4.4). */
export const WARM_BUDGET_MS = 24

/** Alpha at or below which a simulation counts as settled. */
export const SETTLE_ALPHA = 0.015

/** Node count at which the force tick switches to Barnes–Hut repulsion.
 *
 *  256, measured on 2026-11-22 (`_research/algo-20261121`, 16 cores, 22–28%
 *  busy, interleaved exact/quadtree pairs, five rounds each): 192 → −65.8%,
 *  256 → −70.3%, 320 → −69.1%, all 5/5 rounds in the same direction; 256 is the
 *  first size where the absolute saving is worth an approximation (2.29 ms per
 *  tick). The measured crossing is ~40–64, but it is not the threshold: at 48
 *  the difference is 0.02–0.03 ms per tick, which is the measurement's own
 *  resolution. The live graph is 553 nodes / 786 edges; there the paired run
 *  went 7.846 → 2.745 ms (2.86×), i.e. 7.35 → ~2.6–2.75 ms — that factor, not
 *  the 5.62× on the synthetic chain graph, is what this threshold buys.
 *
 *  What it buys, in the unit that is actually comparable — the tick, not the
 *  frame: both implementations settle in exactly 278 ticks (alpha decays ×0.985
 *  per tick, independent of the force), and one page frame runs 1–8 of them
 *  (`TICK_FRAME_BUDGET_MS = 12`, `MAX_TICKS_PER_FRAME = 8` in GraphCanvas), so a
 *  frame's cost is not one implementation's cost against the other's.
 *  Offline, same initial layout, run to alpha ≤ 0.015: 278 ticks cost
 *  3152.4 ms exact vs 786.3 ms Barnes–Hut — 4.0×, same direction as the 2.86×
 *  on the 563-node live graph. Layout quality is equivalent: edge length
 *  p50/p95 within 1.2%, bounding box within 1.5%, 0 overlaps on both sides
 *  (both measured with the model's degenerate w/h, so "overlap" is coarse).
 *
 *  Never read the 2.86× or the 4.0× as "saves N ms per frame": neither number is
 *  a frame. They are per-tick costs, and the page's tick-per-frame rule means a
 *  frame can contain 1–8 of them. */
export const BH_MIN_NODES = 256

/** Opening angle of the Barnes–Hut approximation: smaller = more accurate. */
const BH_THETA = 0.7

export interface WarmWithinOptions {
  /** Wall-clock budget for the synchronous warm. Defaults to WARM_BUDGET_MS. */
  budgetMs?: number
  /** Hard cap on ticks, on top of the budget. Unlimited by default. */
  maxTicks?: number
  /** Stop once alpha is at or below this. Defaults to SETTLE_ALPHA. */
  minAlpha?: number
  /** Injectable clock so the budget rule is testable without real waiting. */
  now?: () => number
}

export interface WarmWithinResult {
  ticks: number
  spentMs: number
}

/**
 * Run synchronous settle ticks until the frame budget, the tick cap or the
 * settled alpha is reached, whichever comes first.
 *
 * The old warm ran a fixed number of ticks: on a large map that was hundreds of
 * milliseconds of blocked main thread before the first paint, and a poll that
 * brought in sixty new nodes cost another frozen frame. The budget makes the
 * warm a *bounded stall*: the frame loop finishes whatever the budget could not,
 * and because the picture is already drawn (and the sim resumes from the same
 * positions) stopping mid-settle is invisible.
 *
 * `now` is injectable; the tests use a fake clock and never wait for real time.
 */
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

// Chain-tree layout constants (layered mode). The renderer only needs the
// resulting bands; everything else is private to the placement below.
// One notch tighter than the first version: a six-hop brief used to need a fit
// before the whole chain was readable, so the initial span now leans compact and
// the operator zooms in to read instead of zooming out to find the end.
const COLUMN_GAP = 104 // clear space between two columns' drawn extents
const PATH_COLUMN_GAP = 64
const ROW_H = 22 // vertical slot of one leaf (a fact or ghost dot)
const SIBLING_GAP = 10 // between two stacked subtrees
const BAND_PAD = 18
/**
 * Clearance reserved above and below a drawn box (a step/ intent/ goal/ project
 * pill), in world units. A box is centred on its children, so a step with one
 * produced fact sits near the top of its block; without this the next sibling's
 * box would start inside it. The slot therefore keeps half the gap on each side
 * and the block is expanded around the card instead of clipped to the fan.
 */
const CARD_CLEAR = 8

/** Whether the node is drawn as a labelled box rather than a dot/diamond. */
function isCard(n: GraphNode): boolean {
  return n.type === 'subagent' || n.type === 'step' || n.type === 'intent' || n.type === 'goal' || n.type === 'project'
}

/** Column / row spacing of the intent map's compact layered placement. The
 *  tree placement would give one direction per row (288 rows on a real ledger),
 *  which fits to ~1% zoom — a blank canvas. Columns stay readable at fit. */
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

    // Keep the tree's column order. Within a ring, siblings occupy adjacent
    // slots. Detached roots share the first ring without inventing an edge.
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
    // A broad leaf level determines fit zoom. Use the available interior
    // for the ancestors, respecting the minimum gap on both sides of a card.
    const pitch = (this.orbits.at(-1) ?? 0) / Math.max(1, rings.length)
    for (let i = rings.length - 2; i >= 0; i--) {
      const limit = this.orbits[i + 1] - gaps[i + 1]
      this.orbits[i] = Math.max(this.orbits[i], Math.min(limit, (i + 1) * pitch))
    }

    // Measure angular clearance from the outside in. A partial final ring
    // stays inside its own branch instead of sending spokes across the hub.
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

  /**
   * Deterministic chain-tree placement.
   *
   * The tree edges are the ones the ledger already implies: a step produces its
   * facts, a fact is context for the next step, an achieved goal is anchored to
   * the fact that carries its evidence. Cross-links (extra context facts, host
   * edges, goal support) stay on the canvas but do not own a slot, so they can
   * never bend the columns.
   */
  private placeLayered() {
    const project = this.nodes.find((n) => n.type === 'project') ?? this.nodes[0]
    if (!project) return
    // The intent map is a layered graph, not a tree. Use compact columns.
    if (this.edges.some((edge) => edge.kind === 'premise' && this.index.get(edge.source)?.type === 'step')) {
      this.placeIntentColumns(project)
      return
    }

    // ---- layout tree: every node hangs off exactly one parent ----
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

    // Output first: step → the fact (or ghost) it produced.
    for (const e of this.edges) {
      if (e.kind !== 'intent') continue
      const s = nodeOf(e.source)
      const t = nodeOf(e.target)
      if (!s || !t) continue
      if (s.type === 'step' && (t.type === 'fact' || t.type === 'ghost')) addChild(t, s)
    }
    // Context: a step hangs off the premise that decides its hop — the deepest
    // one. Taking the first premise in from_fact_ids put a direction that waited
    // for a hop-4 credential in the column right after its hop-2 injection fact:
    // it read as 第 3 跳 while the ledger's own depth said 第 5 跳. References/pins
    // are cross-links and must not pull a step into a lane as if they were a gate.
    // The losing premises still draw as long blue gate lines, which is the point:
    // the direction could not start until the last of them existed.
    const stepParent = new Map<string, GraphNode>()
    for (const e of this.edges) {
      if (e.kind !== 'premise') continue
      const s = nodeOf(e.source)
      const t = nodeOf(e.target)
      if (!s || !t) continue
      if (t.type !== 'step') continue
      // Intent map: the premise of a direction is another direction. The fact
      // graph's premise source is a fact/boundary/brief; both are gates, so the
      // same "deepest gate owns the slot" rule applies.
      if (s.type !== 'fact' && s.type !== 'boundary' && s.type !== 'project' && s.type !== 'step') continue
      const held = stepParent.get(t.id)
      if (!held || s.depth > held.depth) stepParent.set(t.id, s)
    }
    for (const [id, parent] of stepParent) {
      const step = nodeOf(id)
      if (step) addChild(step, parent)
    }
    // An achieved goal is a leaf of the fact that carries its evidence. Unmet
    // goals are not map nodes at all, so there is nothing to attach.
    for (const e of this.edges) {
      if (e.kind !== 'goal') continue
      const s = nodeOf(e.source)
      const t = nodeOf(e.target)
      if (s && t && t.type === 'goal') addChild(t, s)
    }
    // A goal with no evidence edge, or any fact the operator wrote directly,
    // hangs off the brief so it still appears on the map (connected, not loose).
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

    // Keep traversal iterative. A long chain should cost one visit per node,
    // even when a tall ancestor shifts the entire subtree down.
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

    // Measure each subtree from its own top. Placement then adds the parent's
    // offset once, instead of revisiting every descendant for each shift.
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

    // Centre the whole tree on y = 0 so "fit to canvas" keeps it in the middle.
    let minY = Infinity
    let maxY = -Infinity
    for (const n of this.nodes) {
      minY = Math.min(minY, n.y)
      maxY = Math.max(maxY, n.y)
    }
    const shift = (minY + maxY) / 2

    // ---- x: columns sized by what is actually drawn in them ----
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
    // A wide tree with just a few branches used to compress its captions into
    // one horizontal strip. Spread only the row centres, keeping tall trees,
    // single rows and the compact path view at their measured spacing.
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

  /**
   * Compact layered placement for the intent map: one column per direction
   * depth, directions stacked inside their column, siblings grouped by parent so "how did the engagement actually go" reads left to right.
   *
   * Depth comes from the aggregated direction hops (graph/aggregate.ts), not
   * from the tree recursion: a direction's branch width is not what decides its
   * column, its hop distance from the brief is. Cross-links (reference/pin
   * counts on the same edge) never bend a column.
   */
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
      // Stable sort keeps the time order among siblings. The previous
      // column has already been placed, so adjacent families needn't cross.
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

  /**
   * Keep a dropped node where the operator put it.
   *
   * The layered tick springs every node back to its anchor, so a drag that only
   * changed x/y was undone on the next tick — dragging a second node visibly
   * reset the first one. Moving the anchor too is what makes a drop stick until
   * `relayout()`. (The force map has no anchors; its springs still settle.)
   */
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

  /**
   * Discard manual drops and rebuild the deterministic chain tree — the
   * toolbar's 重新布局. Merely re-heating would spring every anchor (including
   * the dropped ones) back to where it already is and change nothing.
   */
  relayout() {
    if (this.mode !== 'force') {
      // Remember where the nodes are painted, rebuild the slots, then put the
      // positions back: the springs carry them home, so a dropped node glides
      // back instead of teleporting.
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

  /**
   * Which repulsion the next force tick uses. Read-only and derived from the
   * model, so a test can pin the threshold without watching timings.
   *
   * `layered` never repels at all (the tree layout is the picture), so it reports
   * `exact`: neither approximation is in play there.
   */
  get tickStrategy(): 'exact' | 'barnes-hut' {
    return this.mode === 'force' && this.nodes.length >= BH_MIN_NODES
      ? 'barnes-hut'
      : 'exact'
  }

  tick() {
    if (this.mode !== 'force') {
      // The tree layout is the picture; there is nothing to settle. A drag can
      // still lift a node off its slot, so a gentle spring returns it once the
      // pointer lets go (the same elastic feel the force map has).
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

    // Repulsion + short-range separation.
    if (this.tickStrategy === 'barnes-hut') {
      // n ≥ BH_MIN_NODES (256): above that the pairwise sum is the frame. Aggregate distant cells as one
      // weighted centre of mass, but keep the same two terms — 1/d² repulsion
      // and the overlap push that keeps wide pills from sitting on each other.
      // The collision pass is exact (it only looks within a footprint), so this
      // is an approximation of the forces' *aggregation*, not of the clearance.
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
          // Long titles make pills wide; separating only by the circle radius
          // let neighbouring pills/facts overlap horizontally.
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

    // Springs.
    for (const e of this.edges) {
      // 发起边 is derived provenance, not a work hop: it is drawn and hit-tested
      // but never pulls two directions together (its length is the creator's
      // arbitrary position, and it would drag the force map around).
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

    // Gravity so disconnected islands do not drift to infinity.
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

// radiusOf/collideRadius live in quadtree.ts now: the collide pass needs exactly
// the same footprints, and two copies would drift. `radiusOf` is re-exported
// above so render.ts and the canvas keep their import site.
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
