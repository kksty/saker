// Contract rules for the force simulation (docs/33 §4.4).
//
// Two things are pinned here:
//   * warmWithin — the budgeted synchronous warm. A fixed tick count used to
//     block the main thread for hundreds of milliseconds before the first paint;
//     the warm now stops at a wall-clock budget (injectable clock, no waiting),
//     a tick cap, or the settled alpha, whichever comes first.
//   * the Barnes–Hut tick — above 600 nodes the pairwise repulsion is summed
//     against a quadtree. The approximation must stay a *force* approximation:
//     same direction, close magnitude, deterministic, no NaN, and the short-range
//     collision separation must survive or wide pills start overlapping again.
//
// No absolute-time assertions: the cost rule is "visits grow sub-quadratically",
// and the accuracy rule is "close to the pairwise sum", both measured on a fixed
// deterministic input.
import { test } from 'node:test'
import assert from 'node:assert/strict'
import {
  BH_MIN_NODES,
  ForceSim,
  SETTLE_ALPHA,
  WARM_BUDGET_MS,
  warmWithin,
} from '../src/graph/sim.ts'
import {
  COLLIDE_PAD,
  COLLIDE_STRENGTH,
  REPULSION_K,
  buildQuadtree,
  collide,
  collideRadius,
  radiusOf,
  repulse,
  type QuadNode,
  type Quadtree,
} from '../src/graph/quadtree.ts'
import { buildGraph, stepID } from '../src/graph/model.ts'
import type { GraphEdge, GraphModel, GraphNode } from '../src/graph/model.ts'
import type { Fact, Intent } from '../src/lib/types.ts'

// A deterministic scatter: tests must not depend on Math.random's output, and a
// failing assertion should reproduce byte for byte.
function rng(seed: number): () => number {
  let s = seed >>> 0
  return () => {
    s = (Math.imul(s, 1664525) + 1013904223) >>> 0
    return s / 4294967296
  }
}

function makeNode(id: string, x: number, y: number, over: Partial<GraphNode> = {}): GraphNode {
  return { id, type: 'fact', label: id, x, y, vx: 0, vy: 0, degree: 2, w: 6, h: 6, depth: 1, ...over }
}

/** `count` nodes in a square of `spread`; every `dupEvery`-th sits on its predecessor. */
function scatter(count: number, spread = 2400, seed = 123456789, dupEvery = 0): GraphNode[] {
  const r = rng(seed)
  const nodes: GraphNode[] = []
  for (let i = 0; i < count; i++) {
    const duplicate = dupEvery > 0 && i > 0 && i % dupEvery === 0
    const prev = nodes[i - 1]
    nodes.push(
      makeNode(`f:${i}`, duplicate ? prev.x : (r() - 0.5) * spread, duplicate ? prev.y : (r() - 0.5) * spread),
    )
  }
  return nodes
}

function makeModel(nodes: GraphNode[], edges: GraphEdge[] = []): GraphModel {
  return { nodes, edges, byId: new Map(nodes.map((n) => [n.id, n])), maxDepth: 1 }
}

test('sparse layered branches leave space for captions and remain centred', () => {
  // Two fact rows once sat only 32px apart even when the tree was hundreds of pixels wide.
  const nodes = ['root', 'a', 'b', 'left', 'right'].map((id, i) =>
    makeNode(id, 0, 0, { type: i === 0 ? 'project' : i === 2 ? 'step' : 'fact' }))
  const edges = ['root', 'a', 'b', 'b'].map((source, i): GraphEdge => ({
    source, target: nodes[i + 1].id, id: nodes[i + 1].id, kind: i === 1 ? 'premise' : 'intent',
  }))
  new ForceSim(makeModel(nodes, edges), { mode: 'layered' })
  assert.ok(Math.abs(nodes[3].y - nodes[4].y) >= 60)
  assert.equal(nodes[3].y, -nodes[4].y)
  assert.equal(nodes[0].y, 0)
})

test('swimlane placement handles long chains without recursive subtree shifts', () => {
  // A long branch with tall cards used to overflow the call stack while laying out.
  const nodes = Array.from({ length: 12_000 }, (_, i) => makeNode(`n:${i}`, 0, 0, {
    type: i === 0 ? 'project' : i % 2 === 0 ? 'fact' : 'step',
    h: i % 2 === 0 ? 10 : 65,
  }))
  const edges = nodes.slice(1).map((node, i): GraphEdge => ({
    id: node.id, source: nodes[i].id, target: node.id, kind: i % 2 === 0 ? 'premise' : 'intent',
  }))
  const sim = new ForceSim(makeModel(nodes, edges), { mode: 'layered' })
  assert.equal(sim.depthBands.length, nodes.length)
  assert.ok(nodes.every((node, i) => Number.isFinite(node.y) && (i === 0 || node.x > nodes[i - 1].x)))
})

test('metadata refresh preserves swimlane placement and a structural refresh can glide', () => {
  const nodes = [makeNode('root', 0, 0, { type: 'project' }), makeNode('first', 0, 0, { type: 'step' })]
  const edges: GraphEdge[] = [{ id: 'first', source: 'root', target: 'first', kind: 'premise' }]
  const old = new ForceSim(makeModel(nodes, edges), { mode: 'layered' })
  old.holdAt('first', 420, 300)
  const corrected = nodes.map((node) => ({ ...node, status: 'done', x: 0, y: 0 }))
  const refreshed = new ForceSim(makeModel(corrected, edges), { mode: 'layered', previousLayered: old, animate: true })
  assert.deepEqual([corrected[1].x, corrected[1].y], [420, 300])
  assert.equal(refreshed.running, false)

  const wider = [...corrected.map((node) => ({ ...node })), makeNode('second', 0, 0, { type: 'step' })]
  const extended = new ForceSim(makeModel(wider, edges), { mode: 'layered', previousLayered: refreshed, animate: true })
  assert.deepEqual([wider[1].x, wider[1].y], [420, 300], 'the first frame starts from its visible position')
  assert.equal(extended.running, true)
  extended.tick()
  assert.notEqual(wider[1].y, 300, 'subsequent frames move toward the newly placed lane')
})

/** The pairwise 1/d² repulsion the tree path approximates, for comparison. */
function bruteRepulse(nodes: GraphNode[], alpha = 1): void {
  for (let i = 0; i < nodes.length; i++) {
    const a = nodes[i]
    for (let j = i + 1; j < nodes.length; j++) {
      const b = nodes[j]
      const dx = b.x - a.x
      const dy = b.y - a.y
      const d2 = dx * dx + dy * dy
      if (d2 < 1e-12) continue
      const d = Math.sqrt(d2)
      const f = (REPULSION_K * alpha) / d2
      a.vx -= (dx / d) * f
      a.vy -= (dy / d) * f
      b.vx += (dx / d) * f
      b.vy += (dy / d) * f
    }
  }
}

/** The pairwise collision push the tree path must reproduce exactly. */
function bruteCollide(nodes: GraphNode[], alpha = 1): void {
  for (let i = 0; i < nodes.length; i++) {
    const a = nodes[i]
    for (let j = i + 1; j < nodes.length; j++) {
      const b = nodes[j]
      const dx = b.x - a.x
      const dy = b.y - a.y
      const d = Math.sqrt(dx * dx + dy * dy)
      const minD = collideRadius(a) + collideRadius(b) + COLLIDE_PAD
      if (d >= minD) continue
      const f = (minD - d) * COLLIDE_STRENGTH * alpha
      a.vx -= (dx / d) * f
      a.vy -= (dy / d) * f
      b.vx += (dx / d) * f
      b.vy += (dy / d) * f
    }
  }
}

function velocities(nodes: GraphNode[]): number[] {
  return nodes.flatMap((n) => [n.vx, n.vy])
}

function fakeClock(stepMs: number, start = 1000): () => number {
  let at = start
  return () => {
    const now = at
    at += stepMs
    return now
  }
}

/** Walk every cell: mass adds up, centre of mass is the weighted mean. */
function checkCell(tree: Quadtree, q: QuadNode): void {
  if (q.leaf) {
    assert.equal(q.mass, q.body!.length, 'leaf mass is its body count')
    if (q.mass === 0) return
    let sx = 0
    let sy = 0
    let maxRadius = 0
    for (const idx of q.body!) {
      const n = tree.nodes[idx]
      sx += n.x
      sy += n.y
      maxRadius = Math.max(maxRadius, collideRadius(n))
      assert.ok(n.x >= q.x0 && n.x <= q.x0 + q.size, 'body x is inside its cell')
      assert.ok(n.y >= q.y0 && n.y <= q.y0 + q.size, 'body y is inside its cell')
    }
    assert.ok(Math.abs(q.cx - sx / q.mass) < 1e-6, 'leaf centre of mass is the mean')
    assert.ok(Math.abs(q.cy - sy / q.mass) < 1e-6, 'leaf centre of mass is the mean')
    assert.ok(Math.abs(q.maxRadius - maxRadius) < 1e-6, 'leaf keeps the widest footprint')
    return
  }
  assert.ok(Math.abs(q.size / 2 - q.children![0].size) < 1e-9, 'children are half the cell')
  let mass = 0
  let sx = 0
  let sy = 0
  let maxRadius = 0
  for (const child of q.children!) {
    checkCell(tree, child)
    mass += child.mass
    sx += child.cx * child.mass
    sy += child.cy * child.mass
    maxRadius = Math.max(maxRadius, child.maxRadius)
  }
  assert.equal(q.mass, mass, 'cell mass is the sum of its children')
  if (mass > 0) {
    assert.ok(Math.abs(q.cx - sx / mass) < 1e-6, 'cell centre of mass is the weighted mean')
    assert.ok(Math.abs(q.cy - sy / mass) < 1e-6, 'cell centre of mass is the weighted mean')
  }
  assert.ok(Math.abs(q.maxRadius - maxRadius) < 1e-6, 'cell keeps the widest footprint')
}

// ---------------------------------------------------------------------------
// quadtree.ts
// ---------------------------------------------------------------------------

test('the quadtree covers every body, with the true centre of mass', () => {
  const nodes = scatter(500)
  const tree = buildQuadtree(nodes)
  assert.equal(tree.root.mass, nodes.length)
  for (const n of nodes) {
    assert.ok(n.x >= tree.root.x0 && n.x <= tree.root.x0 + tree.root.size)
    assert.ok(n.y >= tree.root.y0 && n.y <= tree.root.y0 + tree.root.size)
  }
  const meanX = nodes.reduce((sum, n) => sum + n.x, 0) / nodes.length
  const meanY = nodes.reduce((sum, n) => sum + n.y, 0) / nodes.length
  assert.ok(Math.abs(tree.root.cx - meanX) < 1e-6)
  assert.ok(Math.abs(tree.root.cy - meanY) < 1e-6)
  assert.equal(tree.root.maxRadius, Math.max(...nodes.map(collideRadius)))
  checkCell(tree, tree.root)
})

test('a radius query returns exactly what a linear scan returns', () => {
  const nodes = scatter(800, 2400, 99)
  const tree = buildQuadtree(nodes)
  const r = rng(424242)
  for (let q = 0; q < 40; q++) {
    const x = (r() - 0.5) * 2800
    const y = (r() - 0.5) * 2800
    const radius = r() * 500
    const expected: number[] = []
    for (let i = 0; i < nodes.length; i++) {
      const dx = nodes[i].x - x
      const dy = nodes[i].y - y
      if (dx * dx + dy * dy <= radius * radius) expected.push(i)
    }
    assert.deepEqual(tree.queryRadius(x, y, radius), expected, `query ${q}`)
  }
  // A point sits on its own body: a zero radius still finds it.
  const first = nodes[0]
  assert.ok(tree.queryRadius(first.x, first.y, 0).includes(0))
  assert.deepEqual(tree.queryRadius(1e9, 1e9, 10), [])
})

test('with a zero opening angle the tree repulsion is the exact pairwise sum', () => {
  const nodes = scatter(250, 2000, 5)
  const exact = nodes.map((n) => ({ ...n }))
  bruteRepulse(exact)
  const tree = buildQuadtree(nodes, { theta: 0 })
  repulse(nodes, tree, 1)
  let worst = 0
  for (let i = 0; i < nodes.length; i++) {
    const magnitude = Math.hypot(exact[i].vx, exact[i].vy)
    assert.ok(magnitude > 0)
    worst = Math.max(
      worst,
      Math.hypot(nodes[i].vx - exact[i].vx, nodes[i].vy - exact[i].vy) / magnitude,
    )
  }
  assert.ok(worst < 1e-9, `theta=0 must not approximate (worst error ${worst})`)
})

test('Barnes–Hut repulsion tracks the exact sum closely', () => {
  const nodes = scatter(400, 2400, 123456789)
  const exact = nodes.map((n) => ({ ...n }))
  bruteRepulse(exact)
  const tree = buildQuadtree(nodes, { theta: 0.7 })
  repulse(nodes, tree, 1)

  const errors: number[] = []
  let minDot = 1
  for (let i = 0; i < nodes.length; i++) {
    const exactMagnitude = Math.hypot(exact[i].vx, exact[i].vy)
    const approxMagnitude = Math.hypot(nodes[i].vx, nodes[i].vy)
    assert.ok(Number.isFinite(nodes[i].vx) && Number.isFinite(nodes[i].vy), 'no NaN')
    if (exactMagnitude < 1e-6) continue
    errors.push(
      Math.hypot(nodes[i].vx - exact[i].vx, nodes[i].vy - exact[i].vy) / exactMagnitude,
    )
    if (approxMagnitude > 1e-9) {
      minDot = Math.min(
        minDot,
        (nodes[i].vx * exact[i].vx + nodes[i].vy * exact[i].vy) /
          (approxMagnitude * exactMagnitude),
      )
    }
  }
  errors.sort((a, b) => a - b)
  const at = (q: number) => errors[Math.min(errors.length - 1, Math.floor(q * errors.length))]
  assert.ok(errors.length > 0)
  assert.ok(at(0.5) < 0.1, `median error ${at(0.5)}`)
  assert.ok(at(0.9) < 0.25, `p90 error ${at(0.9)}`)
  assert.ok(minDot > 0.7, `force direction stays aligned (min dot ${minDot})`)
})

test('the tree path is deterministic, even for coincident bodies', () => {
  const nodes = scatter(64, 800, 7, 5) // duplicates use a deterministic nudge
  const run = () => {
    const copy = nodes.map((n) => ({ ...n }))
    const tree = buildQuadtree(copy, { theta: 0.7 })
    repulse(copy, tree, 1)
    collide(copy, tree, 1)
    return velocities(copy)
  }
  const first = run()
  const second = run()
  assert.deepEqual(second, first, 'same input, same output')
  assert.ok(first.every(Number.isFinite), 'coincident bodies do not produce NaN')
})

test('tree collision equals the pairwise collision', () => {
  // Small spread, wide pills: many overlapping pairs for the exact comparison.
  const r = rng(2024)
  const nodes: GraphNode[] = []
  for (let i = 0; i < 300; i++) {
    const wide = i % 9 === 0
    nodes.push(
      makeNode(
        `f:${i}`,
        (r() - 0.5) * 500,
        (r() - 0.5) * 500,
        wide ? { type: 'intent', w: 150, h: 16 } : {},
      ),
    )
  }
  const exact = nodes.map((n) => ({ ...n }))
  bruteCollide(exact)
  const tree = buildQuadtree(nodes, { theta: 0.7 })
  collide(nodes, tree, 1)
  for (let i = 0; i < nodes.length; i++) {
    assert.ok(
      Math.hypot(nodes[i].vx - exact[i].vx, nodes[i].vy - exact[i].vy) < 1e-6,
      `node ${i} collision matches the pairwise pass`,
    )
  }
})

test('cell visits grow sub-quadratically from 1000 to 4000 nodes', () => {
  const measure = (count: number) => {
    const nodes = scatter(count, 2400, 31)
    const tree = buildQuadtree(nodes, { theta: 0.7 })
    tree.resetVisits()
    repulse(nodes, tree, 1)
    const repulseVisits = tree.visits
    tree.resetVisits()
    collide(nodes, tree, 1)
    return { repulseVisits, collideVisits: tree.visits }
  }
  const small = measure(1000)
  const large = measure(4000)
  assert.ok(small.repulseVisits > 0 && large.repulseVisits > small.repulseVisits)
  assert.ok(small.collideVisits > 0 && large.collideVisits > small.collideVisits)
  // 4× the nodes: a pairwise pass costs 16×. Barnes–Hut must stay well under it.
  assert.ok(
    large.repulseVisits < small.repulseVisits * 8,
    `repulse visits ${large.repulseVisits} vs ${small.repulseVisits}`,
  )
  assert.ok(
    large.collideVisits < small.collideVisits * 8,
    `collide visits ${large.collideVisits} vs ${small.collideVisits}`,
  )
  // And absolutely: fewer visits than a quarter of the 4000-node pair count.
  assert.ok(large.repulseVisits < (4000 * 3999) / 2 / 4)
})

// ---------------------------------------------------------------------------
// ForceSim: strategy threshold, BH forces, collision survival, layered untouched
// ---------------------------------------------------------------------------

// The threshold is a measured choice, not a guess (2026-11-22, 16 cores,
// 22–28% busy, interleaved pairs, 5 rounds each): 192 → −65.8%, 256 → −70.3%,
// 320 → −69.1%, all 5/5 in the same direction. The measured crossing really is
// ~40–64, but at 48 the gap is 0.02–0.03 ms per tick — the measurement's own
// resolution, so it must not pick the threshold; 256 is the first size where the
// absolute saving (2.29 ms/tick) is worth an approximation. The live graph is
// 553 nodes / 786 edges: paired 7.846 → 2.745 ms (2.86×), i.e. 7.35 → ~2.6–2.75
// ms. The 5.62× on the synthetic chain graph is topology-specific — never quote
// it for the live map. And compare in ticks, not frames: both implementations
// settle in exactly 278 ticks (alpha ×0.985 per tick, independent of the force)
// while one page frame runs 1–8 ticks (TICK_FRAME_BUDGET_MS = 12,
// MAX_TICKS_PER_FRAME = 8). Offline, same initial layout, to alpha ≤ 0.015:
// 278 ticks = 3152.4 ms exact vs 786.3 ms Barnes–Hut (4.0×), terminal layout
// equivalent (edge p50/p95 within 1.2%, bounding box within 1.5%, 0 overlaps
// both sides — measured with the model's degenerate w/h, so overlaps are
// coarse). Never read 2.86× or 4.0× as "ms saved per frame"; neither is a frame.
test('the force tick switches to Barnes–Hut at 256 nodes', () => {
  assert.equal(BH_MIN_NODES, 256)
  const below = new ForceSim(makeModel(scatter(255, 1200, 3)))
  assert.equal(below.tickStrategy, 'exact', '255 nodes keep the exact pairwise tick')
  const atThreshold = new ForceSim(makeModel(scatter(256, 1200, 3)))
  assert.equal(atThreshold.tickStrategy, 'barnes-hut', '256 nodes use the tree')
  // The live map (553 nodes) used to fall below the old 600 and run O(n²) with
  // the quadtree as dead code; this is the regression guard for that.
  const liveSize = new ForceSim(makeModel(scatter(553, 1200, 3)))
  assert.equal(liveSize.tickStrategy, 'barnes-hut', 'the 553-node live map must take the tree')
})

test('the layered tree layout is untouched by the Barnes–Hut path', () => {
  const nodes: GraphNode[] = [
    makeNode('p:1', 0, 0, { type: 'project', label: 'p', w: 86, h: 20, depth: 0 }),
  ]
  for (let i = 0; i < 599; i++) nodes.push(makeNode(`f:${i}`, 0, 0, { label: 'fact' }))
  const edges: GraphEdge[] = nodes
    .slice(1)
    .map((n, i) => ({ id: `e${i}`, source: 'p:1', target: n.id, kind: 'brief' as const }))
  const sim = new ForceSim(makeModel(nodes, edges), { mode: 'layered' })
  assert.equal(sim.tickStrategy, 'exact', 'the chain tree never repels')
  const bands = sim.depthBands.map((b) => ({ ...b }))
  assert.ok(bands.length >= 2)
  const before = nodes.map((n) => ({ x: n.x, y: n.y }))
  sim.tick()
  const moved = nodes.filter((n, i) => n.x !== before[i].x || n.y !== before[i].y)
  assert.equal(moved.length, 0, 'a settled tree tick is a no-op')
  assert.deepEqual(
    sim.depthBands.map((b) => ({ ...b })),
    bands,
    'depth bands stay where the tree put them',
  )
})

test('a Barnes–Hut tick pushes two clusters apart', () => {
  // Two small clusters at x=±50, with 596 far bodies (radius 1e6) so the graph
  // is past the 600-node threshold while the only force that matters is the one
  // between the clusters. Pairs inside a cluster are 60 apart — outside their
  // footprint — so the measured velocity is the repulsion, not the cap.
  const nodes: GraphNode[] = []
  for (let i = 0; i < 596; i++) {
    nodes.push(makeNode(`far:${i}`, Math.cos(i) * 1e6, Math.sin(i) * 1e6, { degree: 0 }))
  }
  nodes.push(
    makeNode('la', -50, -30),
    makeNode('lb', -50, 30),
    makeNode('ra', 50, -30),
    makeNode('rb', 50, 30),
  )
  const sim = new ForceSim(makeModel(nodes))
  assert.equal(sim.tickStrategy, 'barnes-hut')
  const cluster = (prefix: string) => nodes.filter((n) => n.id.startsWith(prefix))
  const meanX = (prefix: string) => {
    const list = cluster(prefix)
    return list.reduce((sum, n) => sum + n.x, 0) / list.length
  }
  const meanVx = (prefix: string) => {
    const list = cluster(prefix)
    return list.reduce((sum, n) => sum + n.vx, 0) / list.length
  }
  const leftBefore = meanX('la')
  const rightBefore = meanX('ra')
  assert.ok(leftBefore < 0 && rightBefore > 0)
  sim.tick()
  assert.ok(meanVx('la') < -1 && meanVx('lb') < -1, 'the left cluster is pushed left')
  assert.ok(meanVx('ra') > 1 && meanVx('rb') > 1, 'the right cluster is pushed right')
  assert.ok(meanX('la') < leftBefore, 'the left cluster actually moved left')
  assert.ok(meanX('ra') > rightBefore, 'the right cluster actually moved right')
  assert.ok(nodes.every((n) => Number.isFinite(n.x) && Number.isFinite(n.y)))
})

test('the collision separation survives the Barnes–Hut path', () => {
  // Wide pills 297 units apart: their footprints need 138+138+26 = 302. The
  // 1/d² repulsion at that distance is ~0.16, the overlap push is ~5.5 — so a
  // velocity of a few units after one tick proves the collision term ran.
  const nodes: GraphNode[] = []
  for (let i = 0; i < 598; i++) {
    nodes.push(makeNode(`far:${i}`, Math.cos(i) * 1e6, Math.sin(i) * 1e6, { degree: 0 }))
  }
  const a = makeNode('intent:a', -148.5, 0, { type: 'intent', w: 150, h: 16 })
  const b = makeNode('intent:b', 148.5, 0, { type: 'intent', w: 150, h: 16 })
  nodes.push(a, b)
  const distance = () => Math.hypot(b.x - a.x, b.y - a.y)
  assert.ok(distance() < 300, 'the pills start overlapping')

  const sim = new ForceSim(makeModel(nodes))
  assert.equal(sim.tickStrategy, 'barnes-hut')
  sim.tick()
  assert.ok(a.vx < -2, `the left pill is pushed left (vx ${a.vx})`)
  assert.ok(b.vx > 2, `the right pill is pushed right (vx ${b.vx})`)
  assert.ok(distance() > 300, 'one tick already opens the gap')

  // Keep the pressure on: the pair settles just outside the required clearance.
  for (let i = 0; i < 20; i++) {
    sim.alpha = Math.max(sim.alpha, 0.85)
    sim.tick()
  }
  assert.ok(distance() > 300, `the gap is held (${distance()})`)
  assert.ok(Number.isFinite(distance()))
})

test('Barnes–Hut ticks stay finite and bounded by the velocity cap', () => {
  const nodes = scatter(600, 2400, 77, 17)
  const sim = new ForceSim(makeModel(nodes))
  assert.equal(sim.tickStrategy, 'barnes-hut')
  let furthestStep = 0
  for (let tick = 0; tick < 10; tick++) {
    const before = nodes.map((n) => ({ x: n.x, y: n.y }))
    sim.tick()
    for (let i = 0; i < nodes.length; i++) {
      assert.ok(Number.isFinite(nodes[i].x) && Number.isFinite(nodes[i].y), 'no NaN')
      furthestStep = Math.max(
        furthestStep,
        Math.hypot(nodes[i].x - before[i].x, nodes[i].y - before[i].y),
      )
    }
  }
  // tick() caps the velocity at 30 world units; nothing may fly further.
  assert.ok(furthestStep <= 30.5, `furthest step ${furthestStep}`)
})

// ---------------------------------------------------------------------------
// warmWithin: budget, tick cap, settled alpha, injectable clock
// ---------------------------------------------------------------------------

test('the warm budget is 24ms and the settle alpha is the running threshold', () => {
  assert.equal(WARM_BUDGET_MS, 24)
  const sim = new ForceSim(makeModel(scatter(4)))
  assert.equal(sim.alpha, 1)
  assert.equal(SETTLE_ALPHA, 0.015)
  assert.equal(sim.running, true)
})

test('a warm stops when the wall-clock budget is spent', () => {
  const sim = new ForceSim(makeModel(scatter(40, 800, 21)))
  // 5ms per tick: after five ticks 25ms have passed, past the 24ms budget.
  const result = warmWithin(sim, { now: fakeClock(5) })
  assert.equal(result.ticks, 5)
  assert.equal(result.spentMs, 25)
  assert.ok(result.spentMs >= WARM_BUDGET_MS, 'the warm actually filled the budget')
})

test('a warm never runs past maxTicks, even with budget left', () => {
  const sim = new ForceSim(makeModel(scatter(40, 800, 22)))
  // The clock advances 1ms per read, so the budget cannot be what stops it.
  const result = warmWithin(sim, { maxTicks: 3, now: fakeClock(1) })
  assert.equal(result.ticks, 3)
  assert.equal(result.spentMs, 3)
})

test('a warm stops at the settled alpha instead of the budget', () => {
  const sim = new ForceSim(makeModel(scatter(20, 600, 23)))
  const result = warmWithin(sim, { now: fakeClock(0) }) // never spends wall time
  assert.ok(result.ticks > 0)
  assert.ok(sim.alpha <= SETTLE_ALPHA, `alpha ${sim.alpha} is settled`)
  assert.ok(sim.running === false)
  // A second warm on a settled simulation does nothing at all.
  assert.deepEqual(warmWithin(sim, { now: fakeClock(0) }), { ticks: 0, spentMs: 0 })
})

test('a warm honours a custom minAlpha', () => {
  const sim = new ForceSim(makeModel(scatter(8)))
  sim.alpha = 0.5
  assert.deepEqual(warmWithin(sim, { minAlpha: 0.6, now: fakeClock(0) }), { ticks: 0, spentMs: 0 })
  sim.alpha = 1
  assert.deepEqual(warmWithin(sim, { minAlpha: 1, now: fakeClock(0) }), { ticks: 0, spentMs: 0 })
})

test('a zero budget or a zero tick cap warms nothing', () => {
  const sim = new ForceSim(makeModel(scatter(8)))
  assert.deepEqual(warmWithin(sim, { budgetMs: 0, now: fakeClock(5) }), { ticks: 0, spentMs: 0 })
  assert.deepEqual(warmWithin(sim, { maxTicks: 0, now: fakeClock(5) }), { ticks: 0, spentMs: 0 })
  assert.equal(sim.alpha, 1, 'nothing moved')
})

test('a warm reports the wall time it actually spent', () => {
  const sim = new ForceSim(makeModel(scatter(12)))
  // 10ms per tick: two ticks fit inside 24ms, the third crosses it.
  const result = warmWithin(sim, { now: fakeClock(10) })
  assert.equal(result.ticks, 3)
  assert.equal(result.spentMs, 30)
})

test('a warm on a layered simulation only relaxes the tree springs', () => {
  const nodes: GraphNode[] = [
    makeNode('p:1', 0, 0, { type: 'project', label: 'p', w: 86, h: 20, depth: 0 }),
    makeNode('f:1', 0, 0, { label: 'fact' }),
  ]
  const sim = new ForceSim(makeModel(nodes), { mode: 'layered' })
  const before = nodes.map((n) => ({ x: n.x, y: n.y }))
  // The canvas pins layered layouts to alpha=0; warmWithin must accept that.
  sim.alpha = 0
  assert.deepEqual(warmWithin(sim, { now: fakeClock(0) }), { ticks: 0, spentMs: 0 })
  const result = warmWithin(sim, { minAlpha: -1, maxTicks: 2, now: fakeClock(0) })
  assert.equal(result.ticks, 2)
  assert.ok(nodes.every((n) => Number.isFinite(n.x) && Number.isFinite(n.y)))
  assert.deepEqual(
    nodes.map((n, i) => (n.x === before[i].x && n.y === before[i].y ? 'same' : 'moved')),
    ['same', 'same'],
    'no repulsion in layered mode: settled anchors mean no motion',
  )
})

// ---------------------------------------------------------------------------
// Chain-tree placement: the hop a step is drawn on, and manually dropped nodes
// ---------------------------------------------------------------------------

function chainFact(id: string, intentID: string, created: string): Fact {
  return {
    id,
    intent_id: intentID,
    kind: 'host',
    title: id,
    summary: '',
    declared_confidence: 'observed',
    claim_version: 1,
    created_at: created,
  }
}

function chainIntent(id: string, created: string, from: string[] = []): Intent {
  return {
    id,
    title: id,
    description: '',
    status: 'done',
    attempts: 1,
    created_at: created,
    updated_at: created,
    from_fact_ids: from,
  }
}

/**
 * in_probe(1) → f_inject/f_swagger(2) → in_dig(3) → f_cred(4) → in_waits(5).
 * `in_waits` lists the shallow premise first, exactly as the ledger does; its
 * hop is still the last premise's hop + 1, not the first one's.
 */
function chainModel(): GraphModel {
  return buildGraph(
    [
      chainFact('f_inject', 'in_probe', '2026-11-11T00:00:01Z'),
      chainFact('f_swagger', 'in_probe', '2026-11-11T00:00:02Z'),
      chainFact('f_cred', 'in_dig', '2026-11-11T00:00:04Z'),
    ],
    [
      chainIntent('in_probe', '2026-11-11T00:00:01Z'),
      chainIntent('in_dig', '2026-11-11T00:00:02Z', ['f_inject']),
      chainIntent('in_waits', '2026-11-11T00:00:03Z', ['f_inject', 'f_cred']),
    ],
    [],
  )
}

test('a step is drawn after its deepest premise, not its first one', () => {
  const graph = chainModel()
  assert.equal(graph.byId.get(stepID('in_dig'))?.depth, 3)
  assert.equal(graph.byId.get('f:f_cred')?.depth, 4)
  assert.equal(graph.byId.get(stepID('in_waits'))?.depth, 5, 'the model already called this hop 5')

  const sim = new ForceSim(graph, { mode: 'layered' })
  const columnOf = (id: string): number | undefined => {
    const node = graph.byId.get(id)
    if (!node) return undefined
    return sim.depthBands.find((band) => node.x >= band.x1 && node.x <= band.x2)?.depth
  }
  assert.equal(columnOf('f:f_inject'), 2)
  assert.equal(columnOf('f:f_cred'), 4)
  // The first premise (hop 2) used to own the step's column, drawing the
  // direction at 第 3 跳 beside work it was still waiting for.
  assert.equal(columnOf(stepID('in_waits')), 5)
  assert.equal(columnOf(stepID('in_waits')), graph.byId.get(stepID('in_waits'))?.depth)
})

test('stacked step pills keep clearance when a short fan is shorter than the card', () => {
  // A step is centred on its produced facts. Three facts make a tall fan, one
  // fact makes a short one, and a three-line pill is taller than that fan: the
  // card used to reach above its own block and sit on the sibling above it.
  const project = makeNode('p:project', 0, 0, {
    type: 'project',
    label: 'brief',
    w: 86,
    h: 20,
    depth: 0,
  })
  const stepA = makeNode('s:A', 0, 0, { type: 'step', label: 'A', w: 120, h: 28.5, depth: 1 })
  const stepB = makeNode('s:B', 0, 0, { type: 'step', label: 'B', w: 120, h: 36.5, depth: 1 })
  const stepC = makeNode('s:C', 0, 0, { type: 'step', label: 'C', w: 120, h: 28.5, depth: 1 })
  const facts = ['f:A1', 'f:A2', 'f:A3', 'f:B1'].map((id, i) =>
    makeNode(id, 0, 0, { type: 'fact', label: id, w: 6, h: 6, depth: 2, orderTime: `2026-11-11T00:00:0${i}Z` }),
  )
  const edges = [
    { id: 'e:A1', source: stepA.id, target: 'f:A1', kind: 'intent' as const },
    { id: 'e:A2', source: stepA.id, target: 'f:A2', kind: 'intent' as const },
    { id: 'e:A3', source: stepA.id, target: 'f:A3', kind: 'intent' as const },
    { id: 'e:B1', source: stepB.id, target: 'f:B1', kind: 'intent' as const },
  ]
  const sim = new ForceSim(makeModel([project, stepA, stepB, stepC, ...facts], edges), { mode: 'layered' })

  const cards = sim.nodes
    .filter((n) => n.type === 'step')
    .map((n) => ({ id: n.id, top: n.y - n.h, bottom: n.y + n.h, x: n.x }))
    .sort((a, b) => a.top - b.top)
  for (let i = 1; i < cards.length; i++) {
    const above = cards[i - 1]
    const below = cards[i]
    assert.equal(above.x, below.x, 'the steps are stacked in one hop column')
    assert.ok(
      below.top - above.bottom >= 16,
      `${above.id}/${below.id} overlap or touch: gap ${(below.top - above.bottom).toFixed(1)}px`,
    )
  }
})

test('a dropped node holds its place until the explicit re-layout', () => {
  const graph = chainModel()
  const sim = new ForceSim(graph, { mode: 'layered' })
  const first = graph.byId.get(stepID('in_dig'))!
  const second = graph.byId.get(stepID('in_waits'))!
  const firstHome = { x: first.x, y: first.y }
  const secondHome = { x: second.x, y: second.y }
  const firstDrop = { x: first.x + 40, y: first.y - 90 }
  const secondDrop = { x: second.x, y: second.y + 120 }

  // The operator drops `first`, then drags `second`. The old anchors sprang the
  // first node back while the second one moved.
  sim.holdAt(first.id, firstDrop.x, firstDrop.y)
  sim.holdAt(second.id, secondDrop.x, secondDrop.y)
  sim.reheat(1)
  for (let i = 0; i < 120; i++) sim.tick()
  assert.deepEqual({ x: first.x, y: first.y }, firstDrop, 'the first drop is not reset')
  assert.deepEqual({ x: second.x, y: second.y }, secondDrop, 'the second drop sticks')

  // 重新布局 is the one action that discards the drops. It rebuilds the slots
  // and lets the springs carry the nodes home.
  sim.relayout()
  for (let i = 0; i < 400; i++) sim.tick()
  assert.ok(Math.abs(first.x - firstHome.x) < 0.1 && Math.abs(first.y - firstHome.y) < 0.1)
  assert.ok(Math.abs(second.x - secondHome.x) < 0.1 && Math.abs(second.y - secondHome.y) < 0.1)
  const bands = sim.depthBands.map((band) => ({ ...band }))
  sim.tick()
  assert.deepEqual(
    sim.depthBands.map((band) => ({ ...band })),
    bands,
    're-layout rebuilt the columns once, not appended duplicates',
  )
})

test('intent columns reserve both card extents and keep sibling families together', () => {
  // Alternating rows by twice the new height overlapped a short card with its
  // taller predecessor. Multiple main-line cards also shared the same centre.
  const root = makeNode('root', 0, 0, { type: 'project', w: 80 })
  const steps = ['a', 'b', 'c', 'd', 'e', 'f'].map((id, i) => makeNode(id, 0, 0, {
    type: 'step', w: i < 2 ? 140 : 46, h: i % 2 ? 12 : 48,
    depth: i < 2 ? 1 : 2, mainLine: i < 2,
  }))
  const edges = steps.slice(2).map(({ id }, i) => ({
    id, source: i % 2 ? 'b' : 'a', target: id, kind: 'premise' as const,
  }))
  const sim = new ForceSim(makeModel([root, ...steps], edges), { mode: 'layered' })
  assert.deepEqual(sim.depthBands.map(b => b.depth), [0, 1, 2])
  assert.ok(steps[0].x - steps[0].w > root.w)
  for (const col of [steps.slice(0, 2), steps.slice(2)]) {
    col.sort((a, b) => a.y - b.y)
    for (let i = 1; i < col.length; i++) {
      assert.ok(col[i].y - col[i].h > col[i - 1].y + col[i - 1].h)
    }
  }
  assert.ok(steps[4].y < steps[3].y)
})

test('orbit leaves a partial outer layer in its parent sector, including after refresh', () => {
  // Distributing every ring independently sent a lone child across the hub.
  const nodes = ['root', 'a', 'b', 'c', 'd'].map((id, i) => makeNode(id, 0, 0, {
    type: i ? 'step' : 'project', depth: i === 4 ? 2 : i ? 1 : 0,
  }))
  const edges: GraphEdge[] = [{ id: 'e', source: 'a', target: 'd', kind: 'premise' }]
  const sim = new ForceSim(makeModel(nodes, edges), { mode: 'orbit' })
  assert.equal(sim.running, false)
  assert.equal(sim.orbits.length, 2)
  assert.deepEqual([nodes[0].x, nodes[0].y], [0, 0])
  const angle = (node: GraphNode) => Math.atan2(node.y, node.x)
  assert.ok(Math.abs(angle(nodes[1]) - angle(nodes[4])) < 1e-8)
  assert.ok(sim.orbits[0] < sim.orbits[1])
  const old = nodes.map(n => [n.x, n.y])
  const copy = nodes.map(n => ({ ...n, x: 0, y: 0 }))
  const refreshed = new ForceSim(makeModel(copy, edges), { mode: 'orbit', previousLayered: sim })
  assert.deepEqual(refreshed.orbits, sim.orbits)
  assert.deepEqual(copy.map(n => [n.x, n.y]), old)
  refreshed.holdAt('a', 20, 30)
  refreshed.relayout()
  while (refreshed.running) refreshed.tick()
  assert.deepEqual(copy.map(n => [n.x, n.y]), old)
})

test('a broad final ring preserves inner spacing and every node', () => {
  // Fit zoom once compressed the ancestors into a single dot at the centre.
  const root = makeNode('root', 0, 0, { type: 'project' })
  const step = makeNode('s', 0, 0, { type: 'step' })
  const leaves = scatter(3000)
  const edges = leaves.map(n => ({ id: n.id, source: 's', target: n.id, kind: 'intent' as const }))
  const sim = new ForceSim(makeModel([root, step, ...leaves], edges), { mode: 'orbit' })
  assert.ok(sim.orbits[0] >= sim.orbits[1] / 2)
  const sorted = leaves.sort((a, b) => Math.atan2(a.y, a.x) - Math.atan2(b.y, b.x))
  for (const [i, n] of sorted.entries()) {
    const next = sorted[(i + 1) % sorted.length]
    assert.ok(Math.hypot(n.x - next.x, n.y - next.y) > radiusOf(n) + radiusOf(next))
  }
})
