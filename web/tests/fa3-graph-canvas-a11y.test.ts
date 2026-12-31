import { after, afterEach, before, test } from 'node:test'
import assert from 'node:assert/strict'
import { fileURLToPath } from 'node:url'
import React from 'react'
import { act, create, type ReactTestRenderer } from 'react-test-renderer'
import { createTestServer } from './helpers/vite.ts'

const original = {
  window: Object.getOwnPropertyDescriptor(globalThis, 'window'),
  document: Object.getOwnPropertyDescriptor(globalThis, 'document'),
  raf: Object.getOwnPropertyDescriptor(globalThis, 'requestAnimationFrame'),
  caf: Object.getOwnPropertyDescriptor(globalThis, 'cancelAnimationFrame'),
}

let server: Awaited<ReturnType<typeof createTestServer>>
let GraphCanvas: React.ComponentType<any>
let renderer: ReactTestRenderer | undefined

const model = {
  nodes: [
    {
      id: 's:in_1',
      type: 'step',
      label: '验证边界',
      status: 'running',
      x: 0,
      y: 0,
      vx: 0,
      vy: 0,
      degree: 1,
      w: 60,
      h: 20,
      depth: 1,
    },
  ],
  edges: [],
  byId: new Map(),
  edgesById: new Map(),
} as any
model.byId.set('s:in_1', model.nodes[0])

function installHostStubs() {
  const media = {
    matches: false,
    media: '',
    onchange: null,
    addEventListener() {},
    removeEventListener() {},
    addListener() {},
    removeListener() {},
    dispatchEvent: () => false,
  }
  Object.defineProperty(globalThis, 'window', {
    configurable: true,
    value: {
      clearTimeout,
      setTimeout,
      devicePixelRatio: 2,
      innerWidth: 1440,
      innerHeight: 900,
      matchMedia: () => media,
      addEventListener() {},
      removeEventListener() {},
      localStorage: { getItem: () => null, setItem() {}, removeItem() {} },
      location: { protocol: 'http:', host: '127.0.0.1:1' },
    },
  })
  Object.defineProperty(globalThis, 'document', {
    configurable: true,
    value: {
      visibilityState: 'visible',
      addEventListener() {},
      removeEventListener() {},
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
  GraphCanvas = (await server.ssrLoadModule('/src/components/GraphCanvas.tsx')).GraphCanvas
  installHostStubs()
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

async function mountCanvas(overrides: Record<string, unknown> = {}, canvas: object | null = null) {
  await act(async () => {
    renderer = create(
      React.createElement(GraphCanvas, {
        model,
        selected: null,
        matches: null,
        showLabels: false,
        layout: 'layered',
        onSelect: () => {},
        ...overrides,
      }),
      { createNodeMock: el => el.type === 'canvas' ? canvas : null },
    )
  })
}

function canvasProps(): any {
  const node = renderer!.root.findAll((candidate) => candidate.type === ('canvas' as any))[0]
  assert.ok(node, 'the canvas is rendered')
  return node!.props
}

test('the canvas is focusable, named, and described by the shortcut help', async () => {
  await mountCanvas()
  const props = canvasProps()
  assert.equal(props.tabIndex, 0, 'the canvas is a tab stop')
  assert.equal(props.role, 'application', 'the map is a keyboard-operable application surface')
  assert.equal(props['aria-roledescription'], '交互式图谱')
  assert.equal(props['data-testid'], 'graph-canvas')
  assert.match(props['aria-label'], /1 个节点/)
  assert.match(props['aria-label'], /当前未选中节点/)
  assert.ok(props['aria-describedby'], 'shortcuts are an accessible description')
  const help = renderer!.root.findAll((candidate) => candidate.type === ('p' as any))
  const helpNode = help.find((candidate) => candidate.props.id === props['aria-describedby'])
  assert.ok(helpNode, 'the described-by target exists')
  const helpText = String(JSON.stringify(helpNode!.children.join('')))
  assert.match(helpText, /方向键/)
  assert.match(helpText, /Enter/)
  assert.match(helpText, /Escape/)
  assert.match(props['aria-keyshortcuts'], /ArrowRight/)
  assert.match(props['aria-keyshortcuts'], /Home/)
  assert.match(props['aria-keyshortcuts'], /Escape/)
  assert.match(props.className, /focus-visible:outline/)
})

test('a polite live region reports the keyboard ring position', async () => {
  await mountCanvas()
  const live = renderer!.root.findAll((candidate) => candidate.props['aria-live'] === 'polite')
  assert.equal(live.length, 1, 'exactly one live region (screen-reader chatter stays bounded)')
  assert.equal(live[0].props['aria-atomic'], 'true')
  assert.equal(String(live[0].props.className).includes('sr-only'), true, 'visually hidden, not removed')
})

test('the selected node is reflected in the canvas name', async () => {
  await mountCanvas({ selected: 's:in_1' })
  assert.match(canvasProps()['aria-label'], /当前选中：验证边界/)
})

test('a selected intent edge names its intent in the canvas name', async () => {
  const step = { ...model.nodes[0], id: 's:in_1', type: 'step' }
  const fact = { ...model.nodes[0], id: 'f:out', type: 'fact', label: '产出', w: 6, h: 6 }
  const edge = {
    id: 'e:intent', kind: 'intent', source: step.id, target: fact.id,
    intent: { id: 'in_1', title: '验证边界' },
  }
  const selectedModel = {
    nodes: [step, fact],
    edges: [edge],
    byId: new Map([[step.id, step], [fact.id, fact]]),
    edgesById: new Map([[edge.id, edge]]),
  }
  await mountCanvas({ model: selectedModel, selected: edge.id })
  assert.match(canvasProps()['aria-label'], /当前选中关系：验证边界/)
})

test('dragging from a dense bundle pans without opening a relation', async () => {
  const a = { ...model.nodes[0], type: 'project', id: 'p', w: 40 }
  const b = { ...model.nodes[0], id: 'b', w: 50 }
  const edge = { id: 'e', kind: 'premise', source: 'p', target: 'b', intent: { id: 'b' } }
  const selected: unknown[] = []
  await mountCanvas({
    model: { nodes: [a, b], edges: [edge], byId: new Map([[a.id, a], [b.id, b]]), edgesById: new Map([['e', edge]]) },
    onSelect: (id: string) => selected.push(id),
  })
  const props = canvasProps()
  const ev = (dx: number) => ({
    pointerId: 1, pointerType: 'mouse', clientX: (a.x + b.x) / 2 + dx, clientY: a.y,
    currentTarget: { setPointerCapture() {}, focus() {} },
  })
  props.onPointerDown(ev(0))
  props.onPointerMove(ev(30))
  props.onPointerUp(ev(30))
  assert.deepEqual(selected, [])
  props.onPointerDown(ev(30))
  props.onPointerMove(ev(31))
  props.onPointerUp(ev(31))
  assert.deepEqual(selected, ['e'])
})

test('small pointer jitter clicks a tree node without moving it', async () => {
  const selected: unknown[] = []
  await mountCanvas({ onSelect: (id: string) => selected.push(id) })
  const props = canvasProps()
  const node = model.nodes[0]
  const x = node.x
  const ev = { pointerId: 2, pointerType: 'mouse', clientX: x, clientY: node.y, currentTarget: { focus() {} } }
  props.onPointerDown(ev)
  props.onPointerMove({ ...ev, clientX: x + 1 })
  props.onPointerUp(ev)
  assert.equal(node.x, x)
  assert.deepEqual(selected, [node.id])
})

test('wheel anchors and clicks follow the live CSS box at high DPI across a remount', async () => {
  const box = { left: 80, top: 45 }
  const canvas = { getContext: () => null, getBoundingClientRect: () => ({ ...box }) }
  const selected: string[] = []
  let saved = JSON.stringify({ x: 200, y: 150, k: 0.25 })
  const storage = window.localStorage
  window.localStorage = { getItem: () => saved, setItem: (_, value) => { saved = value } }
  try {
    const options = { cameraKey: 'p', onSelect: (id: string) => selected.push(id) }
    await mountCanvas(options, canvas)
    const props = canvasProps()
    assert.match(props.className, /h-full w-full/)
    const point = () => ({
      clientX: box.left + 200 + model.nodes[0].x / 4,
      clientY: box.top + 150 + model.nodes[0].y / 4,
      pointerType: 'mouse', pointerId: 1, currentTarget: { focus() {} },
    })
    props.onWheel({ ...point(), deltaY: -200, preventDefault() {} })
    box.left += 250
    box.top += 120
    props.onPointerDown(point())
    props.onPointerUp(point())
    await act(async () => renderer!.unmount())
    assert.ok(Math.abs(JSON.parse(saved).k - 0.25 * Math.exp(0.3)) < 1e-9)
    await mountCanvas(options, canvas)
    canvasProps().onPointerDown(point())
    canvasProps().onPointerUp(point())
    assert.deepEqual(selected, [model.nodes[0].id, model.nodes[0].id])
  } finally {
    window.localStorage = storage
  }
})
