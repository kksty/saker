import { test } from 'node:test'
import assert from 'node:assert/strict'
import {
  BOX_CELL,
  BoxGrid,
  CANVAS,
  EDGE_COLORS,
  FACT_COLORS,
  FOCUS_COLD_ALPHA,
  FOCUS_LABEL_DIM_ALPHA,
  GeometryCache,
  INTENT_COLORS,
  LOD_SHAPES_K,
  VIEWPORT_MARGIN,
  cachedEdgeCurve,
  clipNodes,
  dotRadius,
  edgeCurve,
  edgeSetIdentity,
  edgeStyle,
  fitText,
  firstVisibleLane,
  chainDimAlpha,
  focusAlpha,
  focusColdAlpha,
  isEdgeVisible,
  isNodeVisible,
  lod,
  nodeColor,
  paint,
  selectionLabelAlpha,
  textWidth,
  viewportOf,
  wrapText,
} from '../src/graph/render.ts'
import type { Box, EdgeCurve } from '../src/graph/render.ts'
import type { GraphEdge, GraphNode } from '../src/graph/model.ts'
import { DEFAULT_GRAPH_PALETTE, readGraphPalette } from '../src/graph/palette.ts'

test('swimlane culling starts at the lane intersecting the viewport gap', () => {
  const bands = [
    { depth: 0, x1: -20, x2: 20 },
    { depth: 1, x1: 80, x2: 110 },
    { depth: 2, x1: 190, x2: 240 },
  ]
  assert.equal(firstVisibleLane(bands, 40), 0)
  assert.equal(firstVisibleLane(bands, 51), 1)
  assert.equal(firstVisibleLane(bands, 200), 2)
  assert.equal(firstVisibleLane(bands, 301), bands.length)
})

function fact(id: string, x = 0, y = 0): GraphNode {
  return {
    id,
    type: 'fact',
    label: id,
    x,
    y,
    vx: 0,
    vy: 0,
    degree: 0,
    w: 6,
    h: 6,
    depth: 1,
  }
}

function pill(id: string, x = 0, y = 0, w = 86, h = 20): GraphNode {
  return { id, type: 'intent', label: id, x, y, vx: 0, vy: 0, degree: 0, w, h, depth: 1 }
}

function edge(id: string, source: string, target: string, kind: GraphEdge['kind'] = 'intent'): GraphEdge {
  return { id, source, target, kind }
}

test('viewportOf maps the camera to world coordinates with a draw margin', () => {
  const vp = viewportOf({ x: 100, y: -50, k: 2 }, 800, 600)
  assert.equal(vp.x0, -50 - VIEWPORT_MARGIN)
  assert.equal(vp.y0, 25 - VIEWPORT_MARGIN)
  assert.equal(vp.x1, 350 + VIEWPORT_MARGIN)
  assert.equal(vp.y1, 325 + VIEWPORT_MARGIN)
})

test('viewportOf survives a degenerate zoom without producing infinities', () => {
  const vp = viewportOf({ x: 0, y: 0, k: 0 }, 100, 100)
  for (const value of [vp.x0, vp.y0, vp.x1, vp.y1]) assert.ok(Number.isFinite(value))
})

test('isNodeVisible keeps nodes that straddle the edge and drops far ones', () => {
  const vp = viewportOf({ x: 0, y: 0, k: 1 }, 800, 600)
  assert.equal(isNodeVisible(fact('f:in', 400, 300), vp), true)
  assert.equal(isNodeVisible(pill('f:straddle', vp.x1 + 40, 300), vp), true)
  assert.equal(isNodeVisible(fact('f:out', vp.x1 + 200, 300), vp), false)
  assert.equal(isNodeVisible(fact('f:far', 1e6, 1e6), vp), false)
})

test('clipNodes counts zero draws for nodes outside the viewport', () => {
  const vp = viewportOf({ x: 0, y: 0, k: 1 }, 1200, 800)
  const outside = Array.from({ length: 5000 }, (_, i) => fact(`f:out:${i}`, 100000 + i, 100000))
  assert.equal(clipNodes(outside, vp).length, 0, 'a map that is entirely off-screen paints nothing')

  const inside = Array.from({ length: 10 }, (_, i) => fact(`f:in:${i}`, 600 + i, 400))
  const drew = clipNodes([...outside, ...inside], vp)
  assert.equal(drew.length, 10)
  assert.ok(drew.every((n) => n.id.startsWith('f:in:')), 'only the visible nodes are drawn')
})

test('clipping filters the draw list without touching the model', () => {
  const nodes = [fact('f:a', 0, 0), fact('f:b', 1e6, 0)]
  const vp = viewportOf({ x: 0, y: 0, k: 1 }, 800, 600)
  const before = nodes.map((n) => ({ ...n }))
  const drew = clipNodes(nodes, vp)
  assert.equal(nodes.length, 2, 'the model keeps every node')
  assert.deepEqual(nodes.map((n) => ({ ...n })), before, 'clipping never mutates a node')
  assert.equal(drew.length, 1)
})

test('isEdgeVisible keeps an edge that crosses the viewport between off-screen nodes', () => {
  const vp = viewportOf({ x: 0, y: 0, k: 1 }, 800, 600)
  assert.equal(isEdgeVisible(fact('f:s', -5000, 300), fact('f:t', 5000, 300), 'intent', false, vp), true)
  assert.equal(isEdgeVisible(fact('f:s', -5000, -5000), fact('f:t', 5000, -5000), 'intent', false, vp), false)
  assert.equal(isEdgeVisible(fact('f:s', -5000, 300), fact('f:t', 5000, 300), 'intent', true, vp), true)
})

test('lod lowers detail as the camera zooms out', () => {
  const close = lod(2, { layered: false, showLabels: false })
  assert.equal(close.shapes, true)
  assert.equal(close.factLabels, true, 'fact names are worth their box when zoomed in')
  assert.ok(close.maxLabels >= 100)

  const far = lod(0.1, { layered: false, showLabels: false })
  assert.equal(far.shapes, false, 'far out background geometry is simplified')
  assert.equal(far.factLabels, false)
  assert.equal(far.maxLabels, 12)
})

test('lod shape threshold is where the contract says it is', () => {
  assert.equal(lod(LOD_SHAPES_K, { layered: false, showLabels: false }).shapes, true)
  assert.equal(lod(LOD_SHAPES_K - 0.01, { layered: false, showLabels: false }).shapes, false)
  assert.equal(lod(LOD_SHAPES_K, { layered: true, showLabels: false }).shapes, true)
  assert.equal(lod(LOD_SHAPES_K * 0.7, { layered: true, showLabels: false }).shapes, true)
})

test('dot radius does not inherit a pill label footprint', () => {
  const goal: GraphNode = { id: 'g', type: 'goal', label: 'g', x: 0, y: 0, vx: 0, vy: 0, degree: 0, w: 140, h: 18, depth: 2 }
  const wideIntent = pill('i', 0, 0, 120, 20)
  const factNode = fact('f')
  factNode.degree = 3

  assert.ok(dotRadius(goal, 0.2) <= 11, `goal dot ${dotRadius(goal, 0.2)}`)
  assert.ok(dotRadius(wideIntent, 0.2) <= 11, `intent dot ${dotRadius(wideIntent, 0.2)}`)
  assert.ok(dotRadius(factNode, 1) >= 7)
  assert.ok(Math.abs(dotRadius(goal, 0.02) - 100) < 1e-9, `floor ${dotRadius(goal, 0.02)}`)
})

test('lod keeps a monotonic background label budget', () => {
  let previous = 0
  for (const k of [0.05, 0.2, 0.4, 0.6, 0.9, 1.2, 1.7, 3]) {
    const level = lod(k, { layered: false, showLabels: false })
    assert.ok(level.maxLabels > 0, 'a frame always gets some labels')
    assert.ok(level.maxLabels >= previous, `budget must not fall as the map gets bigger (k=${k})`)
    previous = level.maxLabels
  }
  assert.deepEqual(lod(0, { layered: false, showLabels: false }), lod(1, { layered: false, showLabels: false }))
  assert.deepEqual(lod(Number.NaN, { layered: false, showLabels: false }), lod(1, { layered: false, showLabels: false }))
})

function linearOverlaps(boxes: Box[], box: Box, pad: number): boolean {
  return boxes.some(
    (b) =>
      box.x1 < b.x2 + pad && box.x2 > b.x1 - pad && box.y1 < b.y2 + pad && box.y2 > b.y1 - pad,
  )
}

function pseudoRandom(seed: number): () => number {
  let state = seed >>> 0
  return () => {
    state = (Math.imul(state, 1664525) + 1013904223) >>> 0
    return state / 4294967296
  }
}

test('BoxGrid agrees with the linear collision check', () => {
  const rnd = pseudoRandom(0x5eed)
  const boxes: Box[] = []
  for (let i = 0; i < 200; i++) {
    const x = (rnd() - 0.5) * 4000
    const y = (rnd() - 0.5) * 4000
    boxes.push({ x1: x, y1: y, x2: x + 10 + rnd() * 260, y2: y + 10 + rnd() * 40 })
  }
  boxes.push({ x1: -3000, y1: -30, x2: 3000, y2: 30 })

  const grid = new BoxGrid()
  for (const box of boxes) grid.insert(box)
  assert.equal(grid.size, boxes.length)

  for (let q = 0; q < 400; q++) {
    const x = (rnd() - 0.5) * 4400
    const y = (rnd() - 0.5) * 4400
    const query: Box = { x1: x, y1: y, x2: x + rnd() * 240, y2: y + rnd() * 40 }
    for (const pad of [0, 3, 12, 64]) {
      assert.equal(
        grid.overlaps(query, pad),
        linearOverlaps(boxes, query, pad),
        `query ${q} pad ${pad} disagrees with the linear scan`,
      )
    }
  }
})

test('BoxGrid buckets by 64 world units and keeps clear space empty', () => {
  const grid = new BoxGrid()
  assert.equal(grid.overlaps({ x1: 0, y1: 0, x2: 10, y2: 10 }), false)
  grid.insert({ x1: 0, y1: 0, x2: 10, y2: 10 })
  assert.equal(grid.overlaps({ x1: 20, y1: 20, x2: 30, y2: 30 }), false)
  assert.equal(grid.overlaps({ x1: 20, y1: 20, x2: 30, y2: 30 }, 20), true)
  assert.equal(BOX_CELL, 64)
  grid.clear()
  assert.equal(grid.size, 0)
  assert.equal(grid.overlaps({ x1: 0, y1: 0, x2: 10, y2: 10 }), false)
})

test('settled frames reuse edge curves by id; moving frames rebuild them', () => {
  const a = fact('f:a', 0, 0)
  const b = fact('f:b', 100, 40)
  const e = edge('f:a->f:b:intent:in_1', 'f:a', 'f:b')
  const cache = new GeometryCache<EdgeCurve>()

  assert.equal(cache.begin(edgeSetIdentity([e], false)), true)
  const first = cachedEdgeCurve(cache, e, a, b, false, true)
  assert.equal(cache.size, 1)
  const again = cachedEdgeCurve(cache, e, a, b, false, true)
  assert.equal(again, first, 'a settled frame hands back the same curve object')

  b.x = 300
  b.y = -50
  const moving = cachedEdgeCurve(cache, e, a, b, false, false)
  assert.notEqual(moving, first, 'a moving node gets fresh geometry')
  assert.notEqual(moving.tx, first.tx)
  assert.equal(cache.size, 1, 'unsettled frames never write the cache')
})

test('a new edge picture drops every cached curve; the same picture keeps them', () => {
  const a = fact('f:a', 0, 0)
  const b = fact('f:b', 100, 0)
  const c = fact('f:c', 0, 100)
  const one = edge('f:a->f:b:intent:', 'f:a', 'f:b')
  const two = edge('f:a->f:c:intent:', 'f:a', 'f:c')
  const cache = new GeometryCache<EdgeCurve>()

  const base = edgeSetIdentity([one], false)
  cache.begin(base)
  cachedEdgeCurve(cache, one, a, b, false, true)
  assert.equal(cache.size, 1)

  assert.equal(cache.begin(edgeSetIdentity([one], false)), false)
  assert.equal(cache.size, 1)

  const withMore = edgeSetIdentity([one, two], false)
  assert.notEqual(withMore, base)
  assert.equal(cache.begin(withMore), true)
  assert.equal(cache.size, 0, 'a changed edge set must not reuse a stale curve')
})

test('edge set identity also separates layout modes', () => {
  const e = edge('f:a->f:b:intent:', 'f:a', 'f:b')
  assert.equal(edgeSetIdentity([e], false), edgeSetIdentity([edge(e.id, e.source, e.target)], false))
  assert.notEqual(edgeSetIdentity([e], true), edgeSetIdentity([e], false))
  assert.notEqual(edgeSetIdentity([e], false), edgeSetIdentity([], false))
  assert.notEqual(
    edgeSetIdentity([e], false),
    edgeSetIdentity([edge('f:a->f:c:intent:', 'f:a', 'f:c')], false),
  )
})

test('edgeCurve stays consistent with the cached path', () => {
  const a = fact('f:a', 10, 10)
  const b = fact('f:b', 210, 80)
  const e = edge('f:a->f:b:premise:', 'f:a', 'f:b', 'premise')
  const cache = new GeometryCache<EdgeCurve>()
  cache.begin(edgeSetIdentity([e], false))
  const cached = cachedEdgeCurve(cache, e, a, b, false, true)
  assert.deepEqual(cached, edgeCurve(a, b, false, 'premise'))
})

test('fitText caches measurements and still shortens long text', () => {
  let measured = 0
  const ctx = {
    font: '600 12px "Inter",sans-serif',
    measureText(text: string) {
      measured++
      return { width: text.length * 7 }
    },
  }

  const short = 'render-fit-short-label'
  assert.equal(fitText(ctx, short, 100000), short)
  const afterShort = measured
  assert.equal(measured, afterShort)
  assert.equal(fitText(ctx, short, 100000), short)
  assert.equal(measured, afterShort, 'a repeated (font, text, maxW) is served from the cache')

  const long = 'render-fit-long-label-'.repeat(12)
  const fitted = fitText(ctx, long, 70)
  assert.ok(fitted.endsWith('…'), 'long text is shortened')
  assert.ok(fitted.length < long.length)
  assert.ok(measured > afterShort, 'the first fit of a new string measures it')
})

test('wrapText keeps Latin words whole, breaks CJK, caps lines and ellipsises', () => {
  const ctx = {
    font: '600 12px "Inter",sans-serif',
    measureText(text: string) {
      let w = 0
      for (const ch of text) w += /[\u0000-\u007f]/u.test(ch) ? 7 : 12
      return { width: w }
    },
  }

  const latin = wrapText(ctx, 'alpha beta gamma delta epsilon', 100, 3)
  assert.ok(latin.length > 1 && latin.length <= 3, 'a long latin label wraps')
  for (const line of latin) assert.ok(ctx.measureText(line).width <= 100, `"${line}" fits the box`)
  assert.ok(latin.every((line) => !line.startsWith(' ')), 'no line starts with a space')

  const cjk = wrapText(ctx, '首轮测绘目标主机全端口与站点指纹识别', 60, 3)
  assert.ok(cjk.length > 1, 'CJK with no spaces still wraps')
  for (const line of cjk) assert.ok(ctx.measureText(line).width <= 60, `"${line}" fits the box`)

  const id = wrapText(ctx, 'r_03f938be6983c2036be3639279e17e98', 70, 3)
  assert.ok(id.length > 1)
  for (const line of id) assert.ok(ctx.measureText(line).width <= 70)

  const capped = wrapText(ctx, 'a'.repeat(200), 70, 2)
  assert.equal(capped.length, 2, 'never more lines than the cap')
  assert.ok(capped[1].endsWith('…'), 'the overflow is ellipsised, not dropped silently')

  assert.deepEqual(wrapText(ctx, '   ', 50, 2), [''], 'blank labels stay one empty line')
})

function relation(over: Partial<GraphEdge> = {}): GraphEdge {
  return { id: 'e', source: 'f:x', target: 's:in_x', kind: 'premise', ...over }
}

test('a blocked premise belongs to the non-solid family and is not painted as a running edge', () => {
  const style = edgeStyle(relation({ blocked: true }))
  assert.equal(style.dashed, true, 'a blocked gate must not be a solid line')
  assert.equal(style.color, EDGE_COLORS.premiseBlocked)
  assert.notEqual(style.color, INTENT_COLORS.running, 'live-execution red belongs to running intents')
  assert.notEqual(style.color, CANVAS.primary)
  assert.ok(EDGE_COLORS.premiseBlocked.includes(CANVAS.stopped), 'a blocked premise uses the stopped pink')
  assert.equal(EDGE_COLORS.premiseBlocked.includes(CANVAS.primary), false)
})

test('a normal premise stays solid blue', () => {
  const style = edgeStyle(relation())
  assert.equal(style.dashed, false)
  assert.equal(style.color, EDGE_COLORS.premise)
})

test('the blocked flag only dashes the premise it belongs to', () => {
  const done = edgeStyle(relation({ kind: 'intent', status: 'done', blocked: true }))
  assert.equal(done.dashed, false, 'a blocked flag must not leak into another relation')
  assert.equal(done.color, INTENT_COLORS.done)
})

test('every intent status has a colour; pre-run states share amber', () => {
  const statuses = [
    'pending',
    'waiting',
    'running',
    'done',
    'parked',
  ]
  for (const status of statuses) {
    assert.ok(INTENT_COLORS[status], `${status} must have a graph colour`)
  }
  assert.equal(INTENT_COLORS.claimed, undefined)
  assert.equal(INTENT_COLORS.failed, undefined)
  assert.equal(INTENT_COLORS.waiting, INTENT_COLORS.pending)
})

test('a waiting direction is amber, not the parked grey', () => {
  const node: GraphNode = {
    id: 's:in_wait',
    type: 'step',
    label: '等待意图',
    status: 'waiting',
    x: 0,
    y: 0,
    vx: 0,
    vy: 0,
    degree: 2,
    w: 40,
    h: 10,
    depth: 3,
  }
  assert.equal(nodeColor(node), INTENT_COLORS.waiting)
  assert.notEqual(nodeColor(node), INTENT_COLORS.parked)
})

test('a stopped pending direction is painted distinct from plain pending', () => {
  const stopped: GraphNode = {
    id: 's:in_stopped',
    type: 'step',
    label: '已停止的意图',
    status: 'pending',
    stopped: true,
    x: 0,
    y: 0,
    vx: 0,
    vy: 0,
    degree: 2,
    w: 40,
    h: 10,
    depth: 3,
  }
  assert.ok(INTENT_COLORS.stopped, 'stopped needs its own graph colour')
  assert.equal(nodeColor(stopped), INTENT_COLORS.stopped)
  assert.notEqual(nodeColor(stopped), INTENT_COLORS.pending)

  const plain: GraphNode = { ...stopped, id: 's:in_pending', stopped: false }
  assert.equal(nodeColor(plain), INTENT_COLORS.pending)

  const edge = edgeStyle(relation({ kind: 'intent', status: 'pending', stopped: true }))
  assert.equal(edge.color, INTENT_COLORS.stopped)
  assert.equal(edge.dashed, true)
})

test('pre-run, waiting and parked intent edges are dashed; done is solid', () => {
  for (const status of ['pending', 'waiting', 'parked'] as const) {
    assert.equal(edgeStyle(relation({ kind: 'intent', status })).dashed, true, status)
  }
  assert.equal(edgeStyle(relation({ kind: 'intent', status: 'done' })).dashed, false)
})

test('graph colors adopt semantic theme tokens without changing relation encoding', () => {
  const tokens: Record<string, string> = {
    '--background': '#f4f5f7', '--card': '#ffffff', '--ink-3': '#6a7280',
    '--primary': '#c92a2a', '--info': '#1f5fbf', '--success': '#147a41',
  }
  const palette = readGraphPalette({ getPropertyValue: (name) => tokens[name] ?? '' })
  assert.equal(palette.colors.background, '#f4f5f7')
  assert.equal(palette.colors.surface, '#ffffff')
  assert.match(palette.band, /#6a7280 5%/)
  assert.equal(nodeColor({ ...fact('f:example'), kind: 'vuln' }, palette), '#c92a2a')
  assert.equal(edgeStyle(relation({ kind: 'intent', status: 'done' }), palette).color, '#147a41')
  const premise = edgeStyle(relation({ kind: 'premise' }), palette)
  assert.match(premise.color, /#1f5fbf/)
  assert.equal(premise.dashed, false)
  assert.equal(edgeStyle(relation({ kind: 'premise', blocked: true }), palette).dashed, true)
})

test('no accidental duplicate colour inside one channel', () => {
  const factColors = Object.values(FACT_COLORS)
  assert.equal(new Set(factColors).size, factColors.length, 'two fact kinds share a colour')
  const edgeColors = Object.values(EDGE_COLORS)
  assert.equal(new Set(edgeColors).size, edgeColors.length, 'two relations share a colour')
  const families = ['pending', 'running', 'done', 'stopped', 'parked'].map(
    (status) => INTENT_COLORS[status],
  )
  assert.equal(new Set(families).size, families.length, 'two intent families share a colour')
})

test('focusColdAlpha eases from no dim to the cold alpha, clamped', () => {
  assert.equal(focusColdAlpha(0), 1)
  assert.equal(focusColdAlpha(1), FOCUS_COLD_ALPHA)
  const half = focusColdAlpha(0.5)
  assert.ok(half > FOCUS_COLD_ALPHA && half < 1)
  assert.equal(focusColdAlpha(-1), 1)
  assert.equal(focusColdAlpha(2), FOCUS_COLD_ALPHA)
  assert.equal(focusColdAlpha(Number.NaN), FOCUS_COLD_ALPHA)
})

test('a search hit never dims behind a selection', () => {
  const focus = new Set(['n:sel', 'n:neighbour'])
  const matches = new Set(['n:sel', 'n:hit_far_away'])
  assert.equal(focusAlpha('n:hit_far_away', { focus, matches }), 1)
  assert.equal(focusAlpha('n:sel', { focus, matches }), 1)
  assert.equal(focusAlpha('n:unrelated', { focus, matches }), FOCUS_COLD_ALPHA)
  assert.equal(focusAlpha('n:unrelated', { focus: null, matches }), 1)
})

test('the cold dim is a switch, and the chain highlight does not depend on it', () => {
  const focus = new Set(['f:main'])
  const near = new Set(['f:near'])
  const cold = FOCUS_COLD_ALPHA

  for (const id of ['f:main', 'f:near', 'f:other']) {
    assert.equal(chainDimAlpha(id, { focus, near, coldDim: false }), 1, id)
  }
  assert.equal(chainDimAlpha('f:main', { focus, near, coldDim: true }), 1)
  assert.ok(Math.abs(chainDimAlpha('f:near', { focus, near, coldDim: true }) - (cold + (1 - cold) * 0.55)) < 1e-9)
  assert.equal(chainDimAlpha('f:other', { focus, near, coldDim: true }), cold)
  assert.equal(chainDimAlpha('f:other', { coldDim: true }), 1)
  assert.equal(chainDimAlpha('f:other', { coldDim: false }), 1)
})

test('selecting an intent dims the other labels instead of skipping them', () => {
  const focus = new Set(['i:a', 'f:main'])
  const base: Parameters<typeof selectionLabelAlpha>[1] = {
    width: 1200,
    selected: 'i:a',
    focus,
    showLabels: false,
  }
  assert.equal(selectionLabelAlpha('i:a', base), 1)
  assert.equal(selectionLabelAlpha('f:main', base), 1)
  const dim = selectionLabelAlpha('i:b', base)
  assert.equal(dim, FOCUS_LABEL_DIM_ALPHA)
  assert.ok(dim > 0 && dim < 1, '链外标签必须保留文字，只是压暗')
  assert.equal(selectionLabelAlpha('i:b', { ...base, hovered: 'i:b' }), 1)
  assert.equal(selectionLabelAlpha('i:b', { ...base, keyboardFocus: 'i:b' }), 1)
  assert.equal(selectionLabelAlpha('i:b', { ...base, matches: new Set(['i:b']) }), 1)
  assert.equal(selectionLabelAlpha('i:b', { ...base, directLabels: new Set(['i:b']) }), 1)
  assert.equal(selectionLabelAlpha('i:b', { ...base, width: 799 }), 1)
  assert.equal(selectionLabelAlpha('i:b', { ...base, showLabels: true }), 1)
  assert.equal(selectionLabelAlpha('i:b', { ...base, selected: null }), 1)
  assert.equal(selectionLabelAlpha('i:b', { ...base, focus: null }), 1)
})

function labelRecorder(): { ctx: CanvasRenderingContext2D; labels: { text: string; alpha: number }[] } {
  const labels: { text: string; alpha: number }[] = []
  const target = {
    globalAlpha: 1,
    font: '',
    fillStyle: '',
    strokeStyle: '',
    lineWidth: 1,
    textAlign: 'start' as CanvasTextAlign,
    textBaseline: 'alphabetic' as CanvasTextBaseline,
    lineCap: 'butt' as CanvasLineCap,
    lineJoin: 'miter' as CanvasLineJoin,
    fillText(text: string) {
      labels.push({ text, alpha: target.globalAlpha })
    },
    measureText(text: string) {
      return { width: text.length * 7 }
    },
  }
  const ctx = new Proxy(target, {
    get(t, prop) {
      if (prop in t) return (t as Record<string | symbol, unknown>)[prop]
      return () => {}
    },
    set(t, prop, value) {
      ;(t as Record<string | symbol, unknown>)[prop] = value
      return true
    },
  })
  return { ctx: ctx as unknown as CanvasRenderingContext2D, labels }
}

test('paint draws the unselected pill label dimmed, not missing', () => {
  const nodes = [pill('sel-A', 400, 300, 80, 18), pill('off-B', 700, 300, 80, 18)]
  const { ctx, labels } = labelRecorder()
  paint({
    ctx,
    width: 1200,
    height: 800,
    dpr: 1,
    cam: { x: 0, y: 0, k: 1 },
    nodes,
    edges: [],
    byId: new Map(nodes.map((n) => [n.id, n])),
    selected: 'sel-A',
    hovered: null,
    matches: null,
    focus: new Set(['sel-A']),
    near: null,
    chainEdges: null,
    coldDim: false,
    focusMix: 1,
    showLabels: false,
    time: 0,
    layered: false,
    motion: false,
    appear: new Map(),
    bands: [],
    settled: true,
  })
  const selected = labels.find((l) => l.text === 'sel-A')
  const unselected = labels.find((l) => l.text === 'off-B')
  assert.equal(selected?.alpha, 1)
  assert.ok(unselected, '修复前 off-B 的标签被跳过：画布上只剩没有字的药丸')
  assert.ok(
    unselected.alpha > 0 && unselected.alpha < 1,
    `未选中标签应压暗但仍可见，实际 alpha=${unselected.alpha}`,
  )
})

test('long overview labels use bounded measurements and retain whole code points', () => {
  let calls = 0
  const ctx = { font: 'test', measureText(text: string) { calls++; return { width: Array.from(text).length } } }
  assert.equal(fitText(ctx as CanvasRenderingContext2D, '🪶'.repeat(4096), 7), '🪶'.repeat(6) + '…')
  assert.ok(calls <= 15)
})

test('pans reuse geometry, but moving a node with the same edge id changes the curve', () => {
  const nodes = [fact('a', 100, 100), fact('b', 250, 200)]
  const { ctx } = labelRecorder()
  const ends: number[] = []
  ctx.bezierCurveTo = (_x, _y, _u, _v, x) => ends.push(x)
  const frame = {
    ctx, width: 800, height: 500, dpr: 1, cam: { x: 0, y: 0, k: 1 },
    nodes, edges: [edge('same', 'a', 'b', 'premise')], byId: new Map(nodes.map(n => [n.id, n])),
    selected: null, hovered: null, matches: null, focus: null, showLabels: false, time: 0,
    layered: false, motion: false, appear: new Map(), bands: [], settled: true, geometryOwner: Symbol(),
  }
  paint(frame)
  frame.cam.x = 20
  paint(frame)
  assert.equal(ends[0], ends[1])
  nodes[1].x += 200
  paint({ ...frame, geometryOwner: Symbol(), orbits: [180] })
  assert.ok(ends.at(-1)! > ends[0] + 150)
})

test('a layered tree never hides a pill title while the pill is drawn', () => {
  const nodes = [pill('one', 200, 300), pill('two', 800, 300)]
  for (const n of nodes) n.type = 'step'
  const { ctx, labels } = labelRecorder()
  paint({
    ctx, width: 800, height: 500, dpr: 1, cam: { x: 0, y: 0, k: 0.25 },
    nodes, edges: [], byId: new Map(nodes.map(n => [n.id, n])), keyboardFocus: 'two',
    selected: null, hovered: null, matches: null, focus: null, showLabels: false, time: 0,
    layered: true, motion: false, appear: new Map(), bands: [], settled: true,
  })
  assert.ok(labels.some(l => l.text === 'one'), 'a background step keeps its title')
  assert.ok(labels.some(l => l.text === 'two'), 'and so does the keyboard target')
})

test('a layered backward cross-link ends on the pill border, not inside it', () => {
  const s = pill('s', 300, 100, 60, 20)
  const t = pill('t', 0, 100, 60, 20)
  s.type = 'step'
  t.type = 'step'
  const curve = edgeCurve(s, t, true, 'reference')
  assert.equal(curve.sx, 240, 'leaves the source at its left border')
  assert.equal(curve.tx, 60, 'enters the target at its right border')
})

test('screen title widths are cached per (font, text)', () => {
  let calls = 0
  const ctx = {
    font: '500 12px "Inter"',
    measureText(text: string) {
      calls++
      return { width: text.length * 7 }
    },
  } as unknown as CanvasRenderingContext2D
  assert.equal(textWidth(ctx, 'overview-title-a'), 16 * 7)
  assert.equal(textWidth(ctx, 'overview-title-a'), 16 * 7)
  assert.equal(calls, 1)
  ctx.font = '600 12px "Inter"'
  assert.equal(textWidth(ctx, 'overview-title-a'), 16 * 7)
  assert.equal(calls, 2)
})

test('a completed goal draws no relation lines into it', () => {
  const f = fact('f1', 100, 100)
  const g: GraphNode = { ...pill('g', 400, 100), type: 'goal', status: 'met' }
  const e: GraphEdge = { id: 'support', source: 'f1', target: 'g', kind: 'supports', layoutOnly: true }
  const { ctx } = labelRecorder()
  const strokes: string[] = []
  ctx.stroke = () => {
    strokes.push(ctx.strokeStyle as string)
  }
  paint({
    ctx, width: 800, height: 500, dpr: 1, cam: { x: 0, y: 0, k: 1 },
    nodes: [f, g], edges: [e], byId: new Map([[f.id, f], [g.id, g]]),
    selected: null, hovered: null, matches: null, focus: null, showLabels: false, time: 0,
    layered: true, motion: false, appear: new Map(), bands: [], settled: true,
  })
  assert.ok(!strokes.includes(DEFAULT_GRAPH_PALETTE.edges.supports), 'no support line is stroked')
  assert.ok(!strokes.includes(DEFAULT_GRAPH_PALETTE.edges.goal), 'no goal evidence line is stroked')
})

test('arrows follow the inspected edge or either endpoint, never an unrelated node', async () => {
  const { touchesEdge } = await import('../src/graph/render.ts')
  const edge = { id: 'e', source: 'step', target: 'fact' }
  assert.deepEqual([null, 'other', 'e', 'step', 'fact'].map(id => touchesEdge(edge, id)),
    [false, false, true, true, true])
})

test('selected fact keeps a fine tinted ring and leaves the adjacent pill clear', () => {
  const f = fact('a long selected title', 200, 200)
  const p: GraphNode = { ...pill('p', 345, 200, 70, 24), type: 'step' }
  const e: GraphEdge = { id: 'e', source: f.id, target: p.id, kind: 'pin' }
  const { ctx } = labelRecorder()
  let ring = false, pins = 0, arrows = 0, row = 200
  ctx.stroke = () => {
    if (ctx.strokeStyle === nodeColor(f) && ctx.lineWidth === 1 && ctx.globalAlpha === 0.55) ring = true
    if (ctx.strokeStyle === edgeStyle(e).color) pins++
  }
  ctx.fill = () => { if (ctx.fillStyle === edgeStyle(e).color) arrows++ }
  ctx.fillText = (text, _, y) => { if (text === f.label) row = y }
  const draw = (hovered: string | null) => paint({
    ctx, width: 800, height: 500, dpr: 1, cam: { x: 0, y: 0, k: 1 },
    nodes: [f, p], edges: [e], byId: new Map([[f.id, f], [p.id, p]]),
    selected: f.id, hovered, matches: null, focus: null, showLabels: false, time: 0,
    layered: true, motion: false, appear: new Map(), bands: [], settled: true,
  })
  draw(null)
  assert.ok(ring)
  assert.ok(Math.abs(row - p.y) > p.h + 9)
  assert.equal(pins, 2)
  assert.equal(arrows, 0)
  draw(f.id)
  assert.equal(arrows, 1)
})

test('every visible intent retains one title across zoom levels and dense layouts', () => {
  const nodes: GraphNode[] = Array.from({ length: 180 }, (_, i) => ({
    ...pill('name-' + i, 200 + i % 20 * 18, 180 + Math.floor(i / 20) * 20), type: 'step',
  }))
  for (const layout of [{ layered: true }, { layered: false }, { layered: false, orbits: [80] }]) {
    for (const k of [0.1, 0.5, 1.2]) {
      const { ctx, labels } = labelRecorder()
      paint({
        ctx, width: 800, height: 500, dpr: 1, cam: { x: 0, y: 0, k },
        nodes, edges: [], byId: new Map(nodes.map(n => [n.id, n])), keyboardFocus: 'name-2',
        selected: 'name-0', hovered: 'name-1', matches: null, focus: new Set(['name-0']),
        showLabels: false, time: 0, ...layout, motion: false, appear: new Map(), bands: [], settled: true,
      })
      assert.deepEqual(labels.filter(l => l.alpha > 0).map(l => l.text).sort(), nodes.map(n => n.label).sort())
    }
  }
})

test('orbit titles stagger above a crowded row without losing a name', () => {
  const nodes: GraphNode[] = Array.from({ length: 7 }, (_, i) => ({
    ...pill('orbit label ' + i, 200 + i * 36, 200), type: 'step',
  }))
  const { ctx } = labelRecorder()
  const rows = new Map<string, number>()
  ctx.fillText = (name, _, y) => { rows.set(name, y) }
  paint({
    ctx, width: 800, height: 500, dpr: 1, cam: { x: 0, y: 0, k: 1 },
    nodes, edges: [], byId: new Map(nodes.map(n => [n.id, n])), orbits: [200],
    selected: null, hovered: null, matches: null, focus: null, showLabels: false, time: 0,
    layered: false, motion: false, appear: new Map(), bands: [], settled: true,
  })
  assert.equal(rows.size, nodes.length)
  assert.ok([...rows.values()].some(y => Math.abs(y - 200) > 40))
})

test('origin marks leave the entire findings count clear at every zoom', () => {
  for (const origin of ['commander', 'executor', 'operator'] as const) {
    for (const layout of [{ layered: true }, { layered: false }, { layered: false, orbits: [100] }]) {
      for (const k of [0.25, 1, 4]) {
        const n: GraphNode = {
          ...pill('title', 125, 80), type: 'step', origin,
          aggregate: { facts: 3, findings: 3, notes: 0, children: 0, folded: 0, doneReceipt: false },
        }
        const { ctx } = labelRecorder()
        let badgeLeft = NaN, markRight = -Infinity
        let edge = NaN, left = NaN
        ctx.arc = (x, _, r) => { edge = x + r; left = x - r }
        ctx.lineTo = (x) => { edge = Math.max(edge, x) }
        ctx.beginPath = () => { edge = -Infinity }
        ctx.fill = () => {
          if (ctx.fillStyle === DEFAULT_GRAPH_PALETTE.colors.caution) badgeLeft = left
          if (ctx.fillStyle === DEFAULT_GRAPH_PALETTE.originMarker) markRight = edge
        }
        ctx.stroke = () => {
          if (ctx.strokeStyle === DEFAULT_GRAPH_PALETTE.originMarker) markRight = edge + ctx.lineWidth / 2
        }
        paint({
          ctx, width: 1000, height: 600, dpr: 1, cam: { x: 0, y: 0, k },
          nodes: [n], edges: [], byId: new Map([[n.id, n]]), selected: null, hovered: null,
          matches: null, focus: null, showLabels: false, time: 0, ...layout,
          motion: false, appear: new Map(), bands: [], settled: true,
        })
        assert.ok(Number.isFinite(markRight) && markRight < badgeLeft, origin + ' at ' + k)
      }
    }
  }
})

test('related-only mode draws a direct relation on hover or selection and hides it on exit', async () => {
  const { relatedEdges } = await import('../src/graph/render.ts')
  const f = fact('f', 120, 100)
  const p = pill('p', 440, 100)
  const e: GraphEdge = { id: 'e', source: f.id, target: p.id, kind: 'pin' }
  const { ctx } = labelRecorder()
  const draw = (selected: string | null, hovered: string | null) => {
    let drawn = false
    ctx.stroke = () => { if (ctx.strokeStyle === edgeStyle(e).color) drawn = true }
    paint({
      ctx, width: 800, height: 500, dpr: 1, cam: { x: 0, y: 0, k: 1 },
      nodes: [f, p], edges: [e], byId: new Map([[f.id, f], [p.id, p]]),
      selected, hovered, edgeVisible: relatedEdges(selected, hovered),
      matches: null, focus: null, showLabels: false, time: 0,
      layered: true, motion: false, appear: new Map(), bands: [], settled: true,
    })
    return drawn
  }
  assert.equal(draw(null, null), false)
  assert.equal(draw(null, f.id), true)
  assert.equal(draw(p.id, null), true)
  assert.equal(draw('unrelated', null), false)
})

test('相关连线保留运行流光，缩远仍可见，减弱动态只保留静态线，停止后隐藏', async () => {
  const { relatedEdges } = await import('../src/graph/render.ts')
  const p = pill('p', 100, 100)
  const f = fact('f', 500, 100)
  const e: GraphEdge = { id: 'live', source: p.id, target: f.id, kind: 'intent', status: 'running' }
  const visible = relatedEdges(null, null)
  assert.equal(visible(e), true)
  assert.equal(visible({ ...e, stopped: true }), false)
  assert.equal(visible({ ...e, status: 'done' }), false)
  assert.equal(visible({ ...e, kind: 'reference' }), false)
  for (const k of [1, 0.08]) {
    for (const motion of [false, true]) {
      const { ctx } = labelRecorder()
      const offsets: number[] = []
      ctx.stroke = () => { if (ctx.strokeStyle === INTENT_COLORS.running) offsets.push(ctx.lineDashOffset) }
      paint({
        ctx, width: 800, height: 500, dpr: 1, cam: { x: 80, y: 80, k },
        nodes: [p, f], edges: [e], byId: new Map([[f.id, f], [p.id, p]]),
        selected: null, hovered: null, edgeVisible: visible, matches: null,
        focus: null, showLabels: false, time: 450, layered: true,
        motion, appear: new Map(), bands: [], settled: true,
      })
      assert.equal(offsets[0], motion ? -10 / k : 0)
    }
  }
})

test('相关连线在选中节点后保留焦点链上的路径，而不是只剩紧贴节点的线', async () => {
  const { relatedEdges } = await import('../src/graph/render.ts')
  const edges: GraphEdge[] = [
    { id: 'a-b', source: 'a', target: 'b', kind: 'premise' },
    { id: 'b-c', source: 'b', target: 'c', kind: 'intent' },
    { id: 'c-d', source: 'c', target: 'd', kind: 'intent' },
  ]
  const visible = relatedEdges('a', null, new Set(['b-c']))
  assert.deepEqual(edges.filter(visible).map(edge => edge.id), ['a-b', 'b-c'])
})
