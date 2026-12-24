import { before, test } from 'node:test'
import assert from 'node:assert/strict'
import { fileURLToPath } from 'node:url'
import React from 'react'
import { act, create, type ReactTestRenderer } from 'react-test-renderer'
import react from '@vitejs/plugin-react-swc'
import { createTestServer } from './helpers/vite.ts'

let server: Awaited<ReturnType<typeof createTestServer>>
let BoardSummary: any

const listeners = new Map<string, Set<(event: any) => void>>()
const documentStub = {
  addEventListener(type: string, fn: (event: any) => void) {
    if (!listeners.has(type)) listeners.set(type, new Set())
    listeners.get(type)!.add(fn)
  },
  removeEventListener(type: string, fn: (event: any) => void) {
    listeners.get(type)?.delete(fn)
  },
}
function dispatch(type: string, event: any) {
  for (const fn of listeners.get(type) ?? []) fn(event)
}

before(async () => {
  Object.defineProperty(globalThis, 'document', { configurable: true, value: documentStub })
  server = await createTestServer({
    configFile: false,
    root: fileURLToPath(new URL('..', import.meta.url)),
    plugins: [react()],
    esbuild: false,
    resolve: {
      alias: [{ find: '@', replacement: fileURLToPath(new URL('../src', import.meta.url)) }],
      dedupe: ['react', 'react-dom', 'react/jsx-runtime', 'react/jsx-dev-runtime'],
    },
  })
  BoardSummary = (await server.ssrLoadModule('/src/components/BoardCounters.tsx')).BoardSummary
})

const board = {
  intents: { total: 88, running: 0 },
  facts: { total: 468 },
  evidence: 7027,
} as any

function mount(): ReactTestRenderer {
  let renderer: ReactTestRenderer | undefined
  act(() => {
    renderer = create(
      React.createElement(BoardSummary, { board, running: 0, loadedNodes: 559, totalNodes: 559 }),
    )
  })
  assert.ok(renderer)
  return renderer
}

const panelClass = (renderer: ReactTestRenderer) =>
  String(renderer.root.findByProps({ 'data-testid': 'board-counts-panel' }).props.className)
const trigger = (renderer: ReactTestRenderer) => renderer.root.findByType('button')
const wrapper = (renderer: ReactTestRenderer) => renderer.root.findByProps({ 'data-testid': 'board-counts' })

test('a touch pointerdown opens the panel and the clicks that follow do not close it', () => {
  const renderer = mount()
  assert.match(panelClass(renderer), /\bopacity-0\b/)

  act(() => {
    trigger(renderer).props.onPointerDown({ pointerType: 'touch' })
  })
  assert.match(panelClass(renderer), /\bopacity-100\b/, 'the touch press must open the panel')
  assert.doesNotMatch(panelClass(renderer), /\bopacity-0\b/)
  assert.equal(trigger(renderer).props['aria-expanded'], undefined)

  act(() => {
    trigger(renderer).props.onClick({})
  })
  act(() => {
    trigger(renderer).props.onClick({})
  })
  assert.match(panelClass(renderer), /\bopacity-100\b/, 'trailing clicks must be ignored')
})

test('a mouse click toggles the panel, and CSS focus-within is wired as a second path', () => {
  const renderer = mount()
  assert.match(panelClass(renderer), /group-focus-within:opacity-100/)

  act(() => {
    trigger(renderer).props.onClick({})
  })
  assert.match(panelClass(renderer), /\bopacity-100\b/, 'a mouse click opens it')

  act(() => {
    trigger(renderer).props.onClick({})
  })
  assert.match(panelClass(renderer), /pointer-events-none opacity-0$/, 'a second click also overrides focus')
})

test('the mouse can reveal the ledger again after clicking outside or pressing Escape', () => {
  const renderer = mount()
  const mouse = { pointerType: 'mouse' }
  act(() => dispatch('pointerdown', {}))
  act(() => wrapper(renderer).props.onPointerEnter({ pointerType: 'touch' }))
  assert.match(panelClass(renderer), /pointer-events-none opacity-0$/, 'touch movement does not open the panel')
  act(() => wrapper(renderer).props.onPointerEnter(mouse))
  assert.match(panelClass(renderer), /\bopacity-100\b/)
  act(() => dispatch('keydown', { key: 'Escape' }))
  assert.match(panelClass(renderer), /pointer-events-none opacity-0$/)
  act(() => wrapper(renderer).props.onPointerLeave(mouse))
  act(() => wrapper(renderer).props.onPointerEnter(mouse))
  assert.match(panelClass(renderer), /\bopacity-100\b/)
  act(() => wrapper(renderer).props.onPointerLeave(mouse))
  assert.match(panelClass(renderer), /\bopacity-0\b/)
})

test('Escape suppresses the panel and the next focus brings it back', () => {
  const renderer = mount()
  act(() => {
    trigger(renderer).props.onPointerDown({ pointerType: 'touch' })
  })
  act(() => {
    dispatch('keydown', { key: 'Escape' })
  })
  assert.equal(
    renderer.root.findByProps({ 'data-testid': 'board-counts' }).props['data-suppressed'],
    'true',
  )
  assert.match(panelClass(renderer), /\bopacity-0\b/)

  act(() => {
    renderer.root.findByProps({ 'data-testid': 'board-counts' }).props.onFocus()
  })
  assert.equal(
    renderer.root.findByProps({ 'data-testid': 'board-counts' }).props['data-suppressed'],
    undefined,
  )
})

test('five real rows and the sr-only snapshot line the acceptance scripts read', () => {
  const renderer = mount()
  const panel = renderer.root.findByProps({ 'data-testid': 'board-counts-panel' })
  assert.equal(panel.props.role, 'group')
  assert.equal(trigger(renderer).props['aria-haspopup'], undefined, 'it is not a popup')
  assert.equal(trigger(renderer).props['aria-describedby'], panel.props.id)
  const text = panel
    .findAllByType('span')
    .map((n) => n.props.children)
    .flat()
    .join(' ')
  assert.ok(text.includes('7,027'), 'evidence must come from board.evidence')
  assert.ok(text.includes('559/559 节点'), 'snapshot must come from loadedNodes/totalNodes')
  const srOnly = renderer.root
    .findAll((n) => n.type === 'span' && n.props.className === 'sr-only')
    .map((n) => n.props.children)
  assert.equal(srOnly.length, 1)
  assert.equal(srOnly[0][0], '快照已载 ')
})
