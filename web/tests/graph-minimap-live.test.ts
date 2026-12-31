import { after, afterEach, before, test } from 'node:test'
import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { fileURLToPath } from 'node:url'
import React from 'react'
import { act, create, type ReactTestRenderer } from 'react-test-renderer'
import { createTestServer } from './helpers/vite.ts'
import { factPremiseFilter } from '../src/graph/render.ts'

const original = {
  window: Object.getOwnPropertyDescriptor(globalThis, 'window'),
  raf: Object.getOwnPropertyDescriptor(globalThis, 'requestAnimationFrame'),
  caf: Object.getOwnPropertyDescriptor(globalThis, 'cancelAnimationFrame'),
}

let server: Awaited<ReturnType<typeof createTestServer>>
let GraphMinimap: React.ComponentType<any>
let MINI_LONG: number
let MINI_MIN: number
let MINI_SIZE_KEY: string
let clampMiniSize: (size: { w: number; h: number }, canvas: { w: number; h: number }) => { w: number; h: number }
let setView: (view: { camera: { x: number; y: number; k: number }; width: number; height: number; layoutRevision?: number }) => void
let renderer: ReactTestRenderer | undefined
let ops: string[] = []
let frames: number[][] = []
let edgeTargets: number[][] = []
let dotRects: number[][] = []
const windowEvents = new EventTarget()

function fakeContext() {
  const ctx: Record<string, unknown> = {}
  for (const name of [
    'setTransform',
    'clearRect',
    'fillRect',
    'strokeRect',
    'beginPath',
    'rect',
    'moveTo',
    'lineTo',
    'arc',
    'closePath',
    'fill',
    'stroke',
    'setLineDash',
    'save',
    'restore',
  ]) {
    ctx[name] = (...args: unknown[]) => {
      ops.push(name)
      if (name === 'strokeRect') frames.push(args as number[])
      if (name === 'lineTo') edgeTargets.push(args as number[])
      if (name === 'fillRect') dotRects.push(args as number[])
    }
  }
  return ctx
}

const ctx = fakeContext()
const fakeCanvas = {
  width: 0,
  height: 0,
  style: {},
  getContext: () => ctx,
  getBoundingClientRect: () => ({ left: 0, top: 0, width: 184, height: 116, right: 184, bottom: 116 }),
  addEventListener() {},
  removeEventListener() {},
}

const model = {
  nodes: [
    { id: 'f:1', type: 'fact', label: '事实', x: 0, y: 0, w: 40, h: 16, degree: 1 },
    { id: 's:1', type: 'step', label: '意图', x: 120, y: 80, w: 40, h: 16, status: 'running' },
  ],
  edges: [{ id: 'e:1', source: 'f:1', target: 's:1', kind: 'intent', status: 'running' }],
  byId: new Map(),
  edgesById: new Map(),
} as any
for (const node of model.nodes) model.byId.set(node.id, node)

function element(live: boolean) {
  return React.createElement(GraphMinimap, { model, onCenter: () => {}, onFit: () => {}, live })
}

function installHostStubs() {
  const media = {
    matches: false,
    media: '',
    addEventListener() {},
    removeEventListener() {},
  }
  const stored = new Map<string, string>()
  Object.defineProperty(globalThis, 'window', {
    configurable: true,
    value: {
      devicePixelRatio: 2,
      matchMedia: () => media,
      addEventListener: windowEvents.addEventListener.bind(windowEvents),
      removeEventListener: windowEvents.removeEventListener.bind(windowEvents),
      localStorage: {
        getItem: (key: string) => (stored.has(key) ? stored.get(key)! : null),
        setItem: (key: string, value: string) => {
          stored.set(key, String(value))
        },
        removeItem: (key: string) => {
          stored.delete(key)
        },
      },
    },
  })
  Object.defineProperty(globalThis, 'requestAnimationFrame', { configurable: true, value: () => 0 })
  Object.defineProperty(globalThis, 'cancelAnimationFrame', { configurable: true, value: () => {} })
}

function restoreHostStubs() {
  for (const [key, descriptor] of Object.entries(original)) {
    const name = key === 'raf' ? 'requestAnimationFrame' : key === 'caf' ? 'cancelAnimationFrame' : key
    if (descriptor) Object.defineProperty(globalThis, name, descriptor)
    else Reflect.deleteProperty(globalThis, name)
  }
}

before(async () => {
  server = await createTestServer({ root: fileURLToPath(new URL('..', import.meta.url)) })
  const module = await server.ssrLoadModule('/src/components/graph/GraphMinimap.tsx')
  GraphMinimap = module.GraphMinimap
  MINI_LONG = module.MINI_LONG
  MINI_MIN = module.MINI_MIN
  MINI_SIZE_KEY = module.MINI_SIZE_KEY
  clampMiniSize = module.clampMiniSize
  setView = (await server.ssrLoadModule('/src/graph/view-store.ts')).setView
  installHostStubs()
  setView({ camera: { x: 0, y: 0, k: 4 }, width: 200, height: 160 })
})

afterEach(async () => {
  await act(async () => {
    renderer?.unmount()
    renderer = undefined
  })
})

after(async () => {
  restoreHostStubs()
  await server?.close()
})

test('小地图随事实选择和开关重绘推导连线，保留其他连线', async () => {
  const nodes = [model.nodes[0], { ...model.nodes[0], id: 'f:2', x: 120, y: 80 }, { ...model.nodes[0], id: 'f:3', x: 240 }]
  const edges = [
    { id: '1-2', source: 'f:1', target: 'f:2', kind: 'premise' },
    { id: '2-3', source: 'f:2', target: 'f:3', kind: 'premise' },
    { id: '1-3', source: 'f:1', target: 'f:3', kind: 'host' },
  ]
  const graph = { nodes, edges, byId: new Map(nodes.map(n => [n.id, n])) }
  async function draw(selected: string | null, all = false) {
    edgeTargets = []
    const element = React.createElement(GraphMinimap, {
      model: graph, edgeVisible: factPremiseFilter(selected, all), onCenter() {}, onFit() {},
    })
    await act(async () => {
      if (renderer) renderer.update(element)
      else renderer = create(element, { createNodeMock: () => fakeCanvas })
    })
    return edgeTargets.length
  }
  assert.equal(await draw(null), 1)
  assert.equal(await draw('f:1'), 2)
  assert.equal(await draw(null, true), 3)
  assert.equal(await draw(null), 1)
})

test('leaving the live state repaints once and drops the breathing rings', async () => {
  ops = []
  await act(async () => {
    renderer = create(element(true), { createNodeMock: () => fakeCanvas })
  })
  assert.ok(ops.includes('clearRect'), 'the minimap painted on mount')
  assert.ok(
    ops.filter((op) => op === 'arc').length >= 2,
    'a live minimap draws a ring and a centre dot around the running direction',
  )
  assert.ok(ops.includes('lineTo'), 'the relation skeleton is drawn')
  assert.ok(ops.includes('strokeRect'), 'the viewport frame is drawn')

  ops = []
  await act(async () => {
    renderer!.update(element(false))
  })
  assert.ok(ops.includes('clearRect'), 'the minimap repainted for the new live state')
  assert.ok(!ops.includes('arc'), 'the live rings are gone from the settled frame')
  assert.ok(ops.includes('lineTo'), 'the relation skeleton survives the repaint')
  assert.ok(ops.includes('strokeRect'), 'the viewport rectangle is still drawn')
})

test('a view that already shows the whole graph hides the viewport frame', async () => {
  setView({ camera: { x: 20, y: 20, k: 1 }, width: 800, height: 600 })
  ops = []
  await act(async () => {
    renderer = create(element(false), { createNodeMock: () => fakeCanvas })
  })
  assert.ok(ops.includes('clearRect'), 'the minimap painted on mount')
  assert.ok(!ops.includes('strokeRect'), 'no viewport frame on a full-map view')
  assert.ok(ops.includes('fillRect'), 'nodes are still drawn')
})

test('a clipped viewport stays inside the card, and an off-map one still shows where the camera is', async () => {
  setView({ camera: { x: -10, y: 0, k: 1 }, width: 400, height: 400 })
  frames = []
  await act(async () => {
    renderer = create(element(false), { createNodeMock: () => fakeCanvas })
  })
  assert.ok(frames.length > 0)
  for (const [x, y, width, height] of frames) {
    assert.ok(x >= 3 && y >= 3 && x + width <= fakeCanvas.width / 2 - 3 && y + height <= fakeCanvas.height / 2 - 3)
  }

  frames = []
  await act(async () => {
    setView({ camera: { x: -1000, y: -1000, k: 1 }, width: 200, height: 160 })
  })

  ops = []
  await act(async () => { renderer!.unmount() })
  await act(async () => { renderer = create(element(false), { createNodeMock: () => fakeCanvas }) })
  for (const [x, y, width, height] of frames) {
    assert.ok(x >= 3 && y >= 3 && x + width <= fakeCanvas.width / 2 - 3 && y + height <= fakeCanvas.height / 2 - 3)
  }
  assert.ok(ops.includes('clearRect'), 'the minimap still paints when the camera is off the map')
})

test('a small graph with many relations keeps its nodes without drawing an edge mesh', async () => {
  setView({ camera: { x: 0, y: 0, k: 4 }, width: 200, height: 160 })
  const crowded = { ...model, edges: Array.from({ length: 40 }, (_, id) => ({ ...model.edges[0], id })) }
  ops = []
  await act(async () => {
    renderer = create(React.createElement(GraphMinimap, { model: crowded, onCenter: () => {}, onFit: () => {} }), {
      createNodeMock: () => fakeCanvas,
    })
  })
  assert.ok(ops.includes('fillRect'))
  assert.ok(ops.includes('strokeRect'))
  assert.ok(!ops.includes('stroke'), 'edges are omitted for the crowded miniature')
})

test('the miniature follows node movement even when the camera does not move', async () => {
  const view = { camera: { x: 0, y: 0, k: 4 }, width: 200, height: 160, layoutRevision: 1 }
  setView(view)
  edgeTargets = []
  await act(async () => {
    renderer = create(element(false), { createNodeMock: () => fakeCanvas })
  })
  const before = edgeTargets[0]
  assert.ok(before, 'the edge was drawn')

  const node = model.nodes[1]
  const previousX = node.x
  edgeTargets = []
  try {
    node.x = previousX + 180
    await act(async () => setView({ ...view, layoutRevision: 2 }))
    assert.ok(edgeTargets[0], 'layout changes repaint without a camera change')
    assert.notDeepEqual(edgeTargets[0], before, 'relations follow the moved node')
  } finally {
    node.x = previousX
  }
})

test('the card shows the whole graph whatever the camera does', async () => {
  const draw = async (camera: { x: number; y: number; k: number }, width: number, height: number) => {
    setView({ camera, width, height })
    edgeTargets = []
    dotRects = []
    await act(async () => {
      renderer?.unmount()
      renderer = create(element(false), { createNodeMock: () => fakeCanvas })
    })
    const uniq = (rows: number[][]) => [...new Set(rows.map((r) => r.join(',')))].sort()
    return JSON.stringify({
      edges: uniq(edgeTargets),
      dots: uniq(dotRects.filter(([, , w, h]) => w <= 4 && h <= 4)),
    })
  }
  const small = await draw({ x: 28, y: 20, k: 1.2 }, 200, 160)
  const huge = await draw({ x: 60, y: 24, k: 0.5 }, 240, 180)
  assert.equal(huge, small, 'the miniature must not depend on the viewport')
})

test('the chain overview leaves more vertical room for the graph', async () => {
  setView({ camera: { x: 0, y: 0, k: 4 }, width: 1200, height: 900 })
  const props = { model, onCenter() {}, onFit() {} }
  await act(async () => {
    renderer = create(React.createElement(GraphMinimap, { ...props, layout: 'force' }), { createNodeMock: () => fakeCanvas })
  })
  const dimensions = () => renderer!.root.findByProps({ 'data-testid': 'graph-minimap' }).props.style
  assert.deepEqual(dimensions(), { width: MINI_LONG, height: MINI_LONG })
  await act(async () => renderer!.update(React.createElement(GraphMinimap, { ...props, layout: 'layered' })))
  assert.deepEqual(dimensions(), { width: MINI_LONG, height: Math.round(MINI_LONG * 0.62) })
})

test('the canvas fills the card, so no dead band sits on its right', async () => {
  setView({ camera: { x: 0, y: 0, k: 4 }, width: 200, height: 160 })
  await act(async () => {
    renderer = create(element(false), { createNodeMock: () => fakeCanvas })
  })
  const canvas = renderer!.root.findByProps({ 'data-testid': 'graph-minimap' })
  const card = canvas.parent!
  const width = canvas.props.style.width
  assert.equal(card.props.style.inlineSize, width + 2, 'the card wraps the canvas plus its two 1px borders')
  assert.equal(width, MINI_MIN, 'a 200px canvas clamps the card to the 88px floor')
})

test('the live pill is gone and nothing pins the corner column to a fixed width', () => {
  const src = readFileSync(new URL('../src/components/graph/GraphPanel.tsx', import.meta.url), 'utf8')
  assert.equal(src.includes('graph-live-pill'), false, 'the live pill is removed, not hidden')
  assert.equal(src.includes('MINI_CARD'), false, 'the column no longer hardcodes a card width')
  assert.match(src, /saker-graph-corner-br[^`]*items-end/, 'the column sizes to the card, right-aligned')
})

test('a remembered size is used on the next mount', async () => {
  window.localStorage.setItem(MINI_SIZE_KEY, JSON.stringify({ w: 300, h: 220 }))
  setView({ camera: { x: 0, y: 0, k: 4 }, width: 1200, height: 900 })
  try {
    await act(async () => {
      renderer = create(element(false), { createNodeMock: () => fakeCanvas })
    })
    const canvas = renderer!.root.findByProps({ 'data-testid': 'graph-minimap' })
    assert.equal(canvas.props.style.width, 300)
    assert.equal(canvas.props.style.height, 220)
  } finally {
    window.localStorage.removeItem(MINI_SIZE_KEY)
  }
})

test('the resize grip is visible, says what it does, and works from the keyboard', async () => {
  window.localStorage.removeItem(MINI_SIZE_KEY)
  setView({ camera: { x: 0, y: 0, k: 4 }, width: 1200, height: 900 })
  await act(async () => {
    renderer = create(element(false), { createNodeMock: () => fakeCanvas })
  })
  const grip = () => renderer!.root.findByProps({ 'data-testid': 'graph-minimap-resize' })
  const canvasOf = () => renderer!.root.findByProps({ 'data-testid': 'graph-minimap' })
  const node = grip()
  assert.equal(node.props.tabIndex, 0, 'the grip is reachable from the keyboard')
  assert.match(String(node.props['aria-label']), /拖动调整大小/, 'the grip names the gesture')
  assert.match(String(node.props.title), /拖动调整大小/, 'hovering the grip says what it does')
  assert.ok(String(node.props.className).includes('h-6'), 'the hit target is 24px, not a 16px sliver')
  assert.ok(String(node.props.className).includes('cursor-nwse-resize'), 'the cursor promises a diagonal drag')

  const key = (name: string, shiftKey = false) => ({ key: name, shiftKey, preventDefault() {} })
  await act(async () => grip().props.onKeyDown(key('ArrowLeft')))
  assert.equal(canvasOf().props.style.width, MINI_LONG + 8, 'an arrow key nudges by 8px')
  await act(async () => grip().props.onKeyDown(key('ArrowLeft', true)))
  assert.equal(canvasOf().props.style.width, MINI_LONG + 40, 'shift makes one step 32px')
  for (let i = 0; i < 4; i += 1) await act(async () => grip().props.onKeyDown(key('ArrowRight', true)))
  assert.equal(canvasOf().props.style.width, MINI_MIN, 'shrinking stops at the 88px floor')
  await act(async () => grip().props.onKeyDown(key('Home')))
  assert.equal(canvasOf().props.style.width, MINI_LONG, 'Home restores the default square')
})

test('dragging the corner handle resizes the card and remembers the size', async () => {
  window.localStorage.removeItem(MINI_SIZE_KEY)
  setView({ camera: { x: 0, y: 0, k: 4 }, width: 1200, height: 900 })
  await act(async () => {
    renderer = create(element(false), { createNodeMock: () => fakeCanvas })
  })
  const handle = () => renderer!.root.findByProps({ 'data-testid': 'graph-minimap-resize' })
  const canvasOf = () => renderer!.root.findByProps({ 'data-testid': 'graph-minimap' })
  function dispatch(type: string, clientX: number, clientY: number, pointerId = 1) {
    const event = Object.assign(new Event(type, { cancelable: true }), { clientX, clientY, pointerId })
    windowEvents.dispatchEvent(event)
    return event.defaultPrevented
  }

  assert.equal(canvasOf().props.style.width, MINI_LONG, 'default size before any drag')

  await act(async () => handle().props.onPointerDown({
    clientX: 0, clientY: 0, pointerId: 1, pointerType: 'mouse', button: 0,
    preventDefault() {}, stopPropagation() {},
  }))
  await act(async () => {
    assert.equal(dispatch('pointermove', -60, -40, 2), false)
    assert.equal(canvasOf().props.style.width, MINI_LONG)
    assert.equal(dispatch('pointermove', -60, -40), true, 'the resize consumes the pointer movement')
  })
  assert.equal(canvasOf().props.style.width, MINI_LONG + 60)
  assert.equal(canvasOf().props.style.height, MINI_LONG + 40)

  await act(async () => { dispatch('pointermove', -2000, -2000) })
  assert.equal(canvasOf().props.style.width, 400)
  assert.equal(canvasOf().props.style.height, 300)

  await act(async () => { dispatch('pointerup', -2000, -2000) })
  assert.deepEqual(JSON.parse(window.localStorage.getItem(MINI_SIZE_KEY)!), { w: 400, h: 300 })
  window.localStorage.removeItem(MINI_SIZE_KEY)
})
test('a dragged size is clamped to 88 and to a third of the canvas', () => {
  assert.deepEqual(clampMiniSize({ w: MINI_LONG, h: MINI_LONG }, { w: 1280, h: 723 }), { w: 168, h: 168 })
  assert.deepEqual(clampMiniSize({ w: 40, h: 20 }, { w: 1280, h: 723 }), { w: MINI_MIN, h: MINI_MIN })
  assert.deepEqual(clampMiniSize({ w: 900, h: 900 }, { w: 1280, h: 723 }), { w: 426, h: 241 })
  assert.deepEqual(clampMiniSize({ w: 300, h: 300 }, { w: 240, h: 200 }), { w: MINI_MIN, h: MINI_MIN })
  assert.deepEqual(clampMiniSize({ w: Number.NaN, h: Number.POSITIVE_INFINITY }, { w: 1280, h: 723 }), {
    w: MINI_LONG,
    h: MINI_LONG,
  })
})

test('switching layouts preserves the chain spine and changes direction markers', async () => {
  setView({ camera: { x: 20, y: 20, k: 1 }, width: 800, height: 600 })
  const spine = { ...model.edges[0], id: 'spine', kind: 'supports' }
  const crowded = { ...model, edges: [spine, ...Array.from({ length: 40 }, (_, id) => ({ ...model.edges[0], id }))] }
  const forLayout = (layout: 'force' | 'layered') =>
    React.createElement(GraphMinimap, { model: crowded, onCenter: () => {}, onFit: () => {}, layout })

  ops = []
  await act(async () => {
    renderer = create(forLayout('force'), { createNodeMock: () => fakeCanvas })
  })
  assert.ok(ops.includes('closePath'), 'force directions use diamonds')
  assert.ok(!ops.includes('stroke'), 'the force view omits the edge mesh')

  ops = []
  await act(async () => renderer!.update(forLayout('layered')))
  assert.ok(!ops.includes('closePath'), 'chain directions use bars')
  assert.equal(ops.filter((op) => op === 'stroke').length, 1, 'only the chain spine is drawn')
})

test('a double-click recenters without jumping; a drag only positions while moving', async () => {
  const centers: [number, number][] = []
  let fits = 0
  const element = () =>
    React.createElement(GraphMinimap, {
      model,
      onCenter: (x: number, y: number) => centers.push([x, y]),
      onFit: () => {
        fits += 1
      },
    })
  await act(async () => {
    renderer = create(element(), { createNodeMock: () => fakeCanvas })
  })
  const props = () => renderer!.root.findByProps({ 'data-testid': 'graph-minimap' }).props
  const target = { ...fakeCanvas, setPointerCapture() {}, releasePointerCapture() {} }
  const ev = (clientX: number, clientY: number) => ({
    clientX,
    clientY,
    pointerId: 1,
    preventDefault() {},
    currentTarget: target,
  })
  const down = (x: number, y: number) => props().onPointerDown(ev(x, y))
  const up = (x: number, y: number) => props().onPointerUp(ev(x, y))
  const move = (x: number, y: number) => props().onPointerMove(ev(x, y))

  assert.ok(String(props()['aria-label']).includes('双击'), 'the hint names the double-click gesture')

  down(20, 20)
  up(20, 20)
  assert.equal(centers.length, 0, 'a single click waits for the double-click window')

  down(20, 20)
  up(20, 20)
  props().onDoubleClick({ preventDefault() {} })
  assert.equal(fits, 1, 'a double-click recenters the view')
  await new Promise((resolve) => setTimeout(resolve, 350))
  assert.equal(centers.length, 0, 'a double-click must not jump to the clicked point first')

  down(30, 30)
  up(30, 30)
  await new Promise((resolve) => setTimeout(resolve, 350))
  assert.equal(centers.length, 1, 'a lone click positions the view')

  down(40, 40)
  move(60, 60)
  move(80, 80)
  assert.equal(centers.length, 3, 'dragging positions the view while moving')
  up(80, 80)
  await new Promise((resolve) => setTimeout(resolve, 350))
  assert.equal(centers.length, 3, 'lifting after a drag must not add another jump')
})

test('the miniature separates current zoom, resetting scale and fitting the entire graph', async () => {
  setView({ camera: { x: 0, y: 0, k: 1.5 }, width: 1200, height: 900 })
  const actions: (number | string)[] = []
  await act(async () => {
    renderer = create(React.createElement(GraphMinimap, {
      model, onCenter() {}, onFit: () => actions.push('fit'),
      onZoom: (zoom: number) => actions.push(zoom), onReset: () => actions.push('reset'),
    }), { createNodeMock: () => fakeCanvas })
  })
  const buttons = renderer!.root.findByProps({ 'aria-label': '缩略图视图控制' }).findAllByType('button')
  assert.equal(buttons[1].children.join(''), '150%')
  for (const button of buttons) button.props.onClick()
  assert.deepEqual(actions, [0.8, 'reset', 1.25, 'fit'])
})

test('dense minimap reuses pixels on pan and redraws after layout changes', async () => {
  const nodes = Array.from({ length: 300 }, (_, i) => ({ ...model.nodes[0], id: String(i), x: i, y: i }))
  const dense = { ...model, nodes, edges: [], byId: new Map(nodes.map(n => [n.id, n])) }
  let draws = 0, copies = 0
  const canvas = {
    ...fakeCanvas,
    ownerDocument: { createElement: () => ({ getContext: () => ({ ...fakeContext(), fillRect: () => draws++ }) }) },
    getContext: () => ({ ...ctx, drawImage: () => copies++ }),
  }
  const view = { camera: { x: 0, y: 0, k: 4 }, width: 200, height: 160, layoutRevision: 10 }
  setView(view)
  await act(async () => {
    renderer = create(React.cloneElement(element(false), { model: dense }), { createNodeMock: () => canvas })
  })
  const initial = draws, frames = copies
  assert.ok(initial > 0)
  await act(async () => setView({ ...view, camera: { ...view.camera, x: -40 } }))
  assert.ok(copies > frames)
  assert.equal(draws, initial)
  await act(async () => setView({ ...view, layoutRevision: 11 }))
  assert.ok(draws > initial)
})
