// The wall's React panels for one API snapshot, rendered with react-test-renderer
// the way the console's views are (fa5-legacy-arrays-views): the top rail, the
// executor roster and the ledger feed, plus the console entry that opens the wall.
// The canvases (stage, solver, run log) draw through the DOM and are not rendered here.
import { after, afterEach, before, test } from 'node:test'
import assert from 'node:assert/strict'
import { fileURLToPath } from 'node:url'
import React from 'react'
import { act, create, type ReactTestRenderer } from 'react-test-renderer'
import { createTestServer } from './helpers/vite.ts'
import type { BoardItem, BoardResponse, WorkerView } from '../src/lib/types.ts'
import { executorRows } from '../wall/data/adapt.ts'

let server: Awaited<ReturnType<typeof createTestServer>>
let renderer: ReactTestRenderer | undefined
let OpsTopRail: any, OpsAgentsPanel: any, OpsFeedPanel: any, Overview: any, ConfirmProvider: any, api: any

let timerID = 0
const intervals = new Map<number, { ms: number; tick: () => void }>()
const storage = new Map<string, string>()
const saved = new Map<string, PropertyDescriptor | undefined>()

function stub(name: string, value: unknown): void {
  saved.set(name, Object.getOwnPropertyDescriptor(globalThis, name))
  Object.defineProperty(globalThis, name, { configurable: true, writable: true, value })
}

before(async () => {
  server = await createTestServer({ root: fileURLToPath(new URL('..', import.meta.url)) })
  OpsTopRail = (await server.ssrLoadModule('/wall/themes/ops/TopRail.tsx')).OpsTopRail
  OpsAgentsPanel = (await server.ssrLoadModule('/wall/themes/ops/Panels.tsx')).OpsAgentsPanel
  OpsFeedPanel = (await server.ssrLoadModule('/wall/themes/ops/Panels.tsx')).OpsFeedPanel
  Overview = (await server.ssrLoadModule('/src/views/Overview.tsx')).Overview
  ConfirmProvider = (await server.ssrLoadModule('@cyber/ui')).ConfirmProvider
  api = (await server.ssrLoadModule('/src/lib/api.ts')).api

  stub('window', {
    location: { pathname: '/p/qa01/', search: '', hash: '', origin: 'http://console.test', assign() {} },
    history: { replaceState() {}, pushState() {} },
    sessionStorage: {
      getItem: (key: string) => storage.get(key) ?? null,
      setItem: (key: string, value: string) => void storage.set(key, value),
    },
    // Timers are kept by their period, so a test can advance the rail's 4.5 s
    // cadence without touching the 1 s clock.
    setInterval: (tick: () => void, ms: number) => {
      intervals.set(++timerID, { ms, tick })
      return timerID
    },
    clearInterval: (id: number) => void intervals.delete(id),
    setTimeout,
    clearTimeout,
    matchMedia: () => ({ matches: false, addEventListener() {}, removeEventListener() {} }),
    addEventListener() {},
    removeEventListener() {},
    dispatchEvent() {},
  })
  stub('document', { title: '', visibilityState: 'visible', addEventListener() {}, removeEventListener() {} })
  stub('HTMLFormElement', class {})
  // The feed panel measures itself in the browser; there is no layout here.
  stub('ResizeObserver', class {
    observe() {}
    unobserve() {}
    disconnect() {}
  })
  stub('IS_REACT_ACT_ENVIRONMENT', true)
})

afterEach(async () => {
  await unmount()
  intervals.clear()
  storage.clear()
})

after(async () => {
  await server.close()
  for (const [name, descriptor] of saved) {
    if (descriptor) Object.defineProperty(globalThis, name, descriptor)
    else Reflect.deleteProperty(globalThis, name)
  }
  saved.clear()
})

async function unmount(): Promise<void> {
  await act(async () => {
    renderer?.unmount()
    renderer = undefined
  })
}

async function mount(element: React.ReactElement): Promise<void> {
  await unmount()
  await act(async () => {
    renderer = create(element)
  })
  // Let every resource the view mounts resolve.
  for (let i = 0; i < 3; i++) await act(async () => { await Promise.resolve() })
}

/** Text of a rendered subtree; an element's own attributes are not part of it. */
const text = (node: any): string => {
  if (node == null || typeof node === 'boolean') return ''
  if (typeof node === 'string' || typeof node === 'number') return String(node)
  if (Array.isArray(node)) return node.map(text).join('')
  return text(node.children)
}

// ---- one snapshot of a live project ---------------------------------------------

const at = (second = 0) => `2026-12-10T09:00:${String(second).padStart(2, '0')}+08:00`

function board(over: Partial<BoardResponse> = {}): BoardResponse {
  return {
    generated_at: at(),
    project_paused: false,
    intents: { total: 0, running: 0, waiting: 0, done: 0, pending: 0, stopped: 0, parked: 0 },
    facts: { total: 0, by_kind: {}, by_origin: {}, with_evidence: 0 },
    evidence: 0,
    runs: { total: 0, running: 0, done: 0, failed: 0, canceled: 0 },
    goals: { total: 0, met: 0, open: [] },
    decider: { enabled: true, rounds: 0, tokens_total: 0, stalled: 0 },
    redispatch: { total: 0 },
    open_intents: [],
    running_intents: [],
    waiting_intents: [],
    recent_findings: [],
    done_intents: [],
    frontier: [],
    ...over,
  } as BoardResponse
}

function item(id: string, extra: Partial<BoardItem> = {}): BoardItem {
  return { id, title: `方向 ${id}`, created_at: at(), ...extra }
}

function worker(intent: string, over: Partial<WorkerView> = {}): WorkerView {
  return {
    intent_id: intent,
    participant_id: `pt_${intent}`,
    title: `方向 ${intent}`,
    status: 'pending',
    running: false,
    created_at: at(),
    can_kill: true,
    ...over,
  }
}

const pulse = (tokens?: number, window?: number, tool?: string) => ({
  run: 'run_live',
  started_at: at(),
  idle_seconds: 0,
  events: 3,
  context_tokens: tokens,
  context_window: window,
  last_tool: tool,
})
const live = { status: 'running', running: true, run_id: 'run_live', created_at: at() }
const stopped = { stopped_by: 'operator', stopped_reason: '范围外' }

function snapshot() {
  const goals = ['g1', 'g2', 'g3', 'g4'].map((id) => ({ id, statement: `目标 ${id}` }))
  return {
    board: board({
      intents: { total: 12, running: 4, waiting: 1, done: 5, pending: 2, stopped: 0, parked: 0 },
      facts: { total: 30, by_kind: {}, by_origin: {}, with_evidence: 20 },
      goals: { total: 6, met: 2, open: goals },
      decider: { enabled: true, rounds: 4, tokens_total: 900, stalled: 0, context_tokens: 50000, context_window: 200000, activity: { phase: 'model', detail: '拆解目标' } },
      running_intents: [
        item('in_LIVE001', { pulse: pulse(40000, 100000, 'bash') as BoardItem['pulse'] }),
        item('in_LIVE002', { pulse: pulse(5000, 200000, 'curl') as BoardItem['pulse'] }),
        item('in_LIVE003'),
        item('in_LIVE004', { pulse: pulse(120000, 100000, 'read_file') as BoardItem['pulse'] }),
      ],
    }),
    // Fourteen workers, in no particular order: the panel puts the running ones
    // first, the most recently created among them at the top.
    workers: [
      worker('in_QUEUE01'),
      worker('in_LIVE002', { ...live, created_at: at(10) }),
      worker('in_DONE001', { status: 'done' }),
      worker('in_STOP001', stopped),
      worker('in_LIVE001', live),
      worker('in_QUEUE02'),
      worker('in_WAIT001', { status: 'waiting' }),
      worker('in_LIVE003', { ...live, last_event_kind: 'tool_result', created_at: at(20) }),
      worker('in_STOP002', stopped),
      worker('in_QUEUE03'),
      worker('in_LIVE004', { ...live, created_at: at(30) }),
      worker('in_STOP003', stopped),
      worker('in_QUEUE04'),
      worker('in_QUEUE05'),
    ],
  }
}

// ---- top rail -------------------------------------------------------------------

const railCells = () => renderer!.root.findAll((node: any) => typeof node.props.className === 'string' && /^ops-cell ops-stat/.test(node.props.className))
const values = () => railCells().map((cell) => text(cell.findByProps({ className: 'ops-v' })))
const labels = () => railCells().map((cell) => text(cell.findByProps({ className: 'ops-k' })))

test('the rail shows the six counters of one snapshot, in the upstream order', async () => {
  const { board: b, workers } = snapshot()
  await mount(React.createElement(OpsTopRail, { board: b, workers, projectName: '内网演练' }))
  assert.deepEqual(
    labels(),
    ['INTENTS意图', 'EXECUTORS执行者', 'GOALS目标', 'FACTS事实', 'MET已达成', 'PENDING待处理'],
  )
  assert.deepEqual(values(), ['12', '4 / 14', '6', '30', '2', '3'])
  assert.equal(text(renderer!.root.findByType('h1')), 'SAKER / 作战大屏')
  // The subtitle is the project and the wall clock; upstream's sample-data badge is gone.
  assert.match(text(renderer!.root.findByType('p')), /^内网演练 · \d\d:\d\d:\d\d$/)
})

test('before the first read the counters are unknown; an empty project reads zero', async () => {
  await mount(React.createElement(OpsTopRail, { board: undefined, workers: undefined, projectName: 'qa01' }))
  assert.deepEqual(values(), ['—', '—', '—', '—', '—', '—'])
  assert.match(text(renderer!.root.findByType('p')), /^qa01 · \d\d:\d\d:\d\d$/, 'the project id stands in until the name arrives')
  await mount(React.createElement(OpsTopRail, { board: board(), workers: [], projectName: '空项目' }))
  assert.deepEqual(values(), ['0', '0 / 0', '0', '0', '0', '0'])
})

test('one cell is underlined at a time, and every 4.5 s the underline moves on', async () => {
  const { board: b, workers } = snapshot()
  await mount(React.createElement(OpsTopRail, { board: b, workers, projectName: '内网演练' }))
  const underlined = () => text(renderer!.root.findByProps({ className: 'ops-cell ops-stat ops-on' }).findByProps({ className: 'ops-k' }))
  assert.equal(renderer!.root.findAllByProps({ className: 'ops-cell ops-stat ops-on' }).length, 1)
  assert.equal(underlined(), 'EXECUTORS执行者', 'upstream starts on the second cell')
  const cadence = [...intervals.values()].filter((timer) => timer.ms === 4500)
  assert.equal(cadence.length, 1, 'the rail keeps one 4.5 s timer')
  assert.equal([...intervals.values()].filter((timer) => timer.ms === 1000).length, 1, 'beside the 1 s clock')
  const order = ['GOALS目标', 'FACTS事实', 'MET已达成', 'PENDING待处理', 'INTENTS意图', 'EXECUTORS执行者']
  for (const expected of order) {
    await act(async () => { cadence[0].tick() })
    assert.equal(underlined(), expected)
  }
})

// ---- executor roster --------------------------------------------------------------

const roster = () => renderer!.root.findByType('ul').findAllByType('li')
const row = (li: any) => ({
  code: text(li.findByProps({ className: 'ops-n' })),
  name: text(li.findByProps({ className: 'ops-r' })),
  bar: li.findByType('i').props.style.width,
  small: text(li.findByProps({ className: 'ops-st' })),
  detail: text(li.findByProps({ className: 'ops-dt' })),
  idle: /\bops-idle\b/.test(li.props.className),
  title: li.props.title,
})

test('the roster panel: the commander, ten workers running first, and one line for the rest', async () => {
  const { board: b, workers } = snapshot()
  await mount(React.createElement(OpsAgentsPanel, { list: executorRows(b, workers) }))
  const article = renderer!.root.findByType('article')
  assert.equal(text(article.findByType('h2')), '14 EXECUTORS / DISPATCH调度')
  assert.equal(text(article.findByProps({ className: 'ops-ph' }).findByType('span')), '10 空闲')
  assert.equal(text(article.findByProps({ className: 'ops-pf' })), '意图 + 最近一次运行 / 共享同一账本')

  const rows = roster()
  assert.equal(rows.length, 12)
  assert.deepEqual(
    rows.slice(0, -1).map((li) => { const r = row(li); return [r.code, r.name, r.bar, r.small] }),
    [
      ['00', '指挥官', '25%', '思考中'],
      ['01', 'LIVE004', '100%', 'read_file'],
      ['02', 'LIVE003', '0%', 'tool_result'],
      ['03', 'LIVE002', '4%', 'curl'],
      ['04', 'LIVE001', '40%', 'bash'],
      ['05', 'STOP001', '0%', '已停止（操作员）'],
      ['06', 'STOP002', '0%', '已停止（操作员）'],
      ['07', 'STOP003', '0%', '已停止（操作员）'],
      ['08', 'WAIT001', '0%', '等待结果'],
      ['09', 'QUEUE01', '0%', '待办'],
      ['10', 'QUEUE02', '0%', '待办'],
    ],
  )
  // The last cell speaks for the four workers that are not on screen.
  assert.equal(text(rows.at(-1)), '另有 4 个执行者')
  assert.deepEqual(rows.slice(0, -1).map((li) => row(li).idle), [false, false, false, false, false, true, true, true, true, true, true])
  const commander = row(rows[0])
  assert.deepEqual([commander.detail, commander.title], ['拆解目标', '指挥官 · 思考中 · 拆解目标'])
  const running = row(rows[1])
  assert.deepEqual([running.detail, running.title], ['方向 in_LIVE004', '方向 in_LIVE004\n意图 in_LIVE004\n运行 run_live'])
})

test('the roster panel of an empty project is the commander alone', async () => {
  await mount(React.createElement(OpsAgentsPanel, { list: executorRows(board(), []) }))
  const article = renderer!.root.findByType('article')
  assert.equal(text(article.findByType('h2')), '0 EXECUTORS / DISPATCH调度')
  assert.equal(text(article.findByProps({ className: 'ops-ph' }).findByType('span')), '0 空闲')
  assert.equal(roster().length, 1)
  assert.deepEqual([row(roster()[0]).code, row(roster()[0]).name, row(roster()[0]).bar], ['00', '指挥官', '0%'])
})

// ---- ledger feed ----------------------------------------------------------------

test('the feed shows the newest rows that fit, each with its own number', async () => {
  const rows = Array.from({ length: 6 }, (_, i) => ({ verb: (i % 2 ? '落账' : '派发') as '落账' | '派发', text: `第 ${i + 1} 条`, n: i + 1 }))
  await mount(React.createElement(OpsFeedPanel, { rows, facts: 30, intents: 12 }))
  const article = renderer!.root.findByType('article')
  assert.equal(text(article.findByType('h2')), 'LEDGER FEED账本动态')
  assert.equal(text(article.findByProps({ className: 'ops-ph' }).findByType('span')), '30 事实 · 12 意图')
  // react-test-renderer has no layout: the panel keeps the upstream minimum of four rows.
  assert.deepEqual(
    renderer!.root.findByType('ol').findAllByType('li').map(text),
    ['003派发第 3 条', '004落账第 4 条', '005派发第 5 条', '006落账第 6 条'],
  )
  // Before the first board there is nothing to list and no counts to show.
  await mount(React.createElement(OpsFeedPanel, { rows: [], facts: undefined, intents: undefined }))
  assert.equal(renderer!.root.findByType('ol').findAllByType('li').length, 0)
  assert.equal(text(renderer!.root.findByProps({ className: 'ops-ph' }).findByType('span')), '')
})

// ---- the console entry -------------------------------------------------------------

test('the overview header opens the wall of the project in view, beside the page', async () => {
  api.goals = async () => []
  api.runs = async () => []
  api.nodes = async () => ({ nodes: [], project_default: '' })
  api.usageBreakdown = async () => null
  const { board: b } = snapshot()
  await mount(
    React.createElement(
      ConfirmProvider,
      null,
      React.createElement(Overview, {
        current: 'qa01',
        projects: [],
        inbox: { data: { total: 0 }, loading: false, refreshing: false, error: undefined, updatedAt: Date.now(), reload() {}, setData() {} },
        board: b,
        onRefresh() {},
      }),
    ),
  )
  // The page header, not the section headers below it.
  const header = renderer!.root.find((node: any) => node.type === 'header' && /\bsaker-page-header\b/.test(node.props.className))
  const wall = header.findAllByType('a').find((a) => a.props.target === '_blank')
  assert.ok(wall, 'the header has a link that opens a new tab')
  assert.deepEqual([wall.props.href, wall.props.rel, text(wall), wall.props.title], [
    '/p/qa01/wall',
    'noreferrer',
    '大屏',
    '作战大屏（新标签页打开）',
  ])
  // An outlined button before the page's one primary action, not a second primary one.
  assert.match(wall.props.className, /(?:^|\s)border(?:\s|$)/)
  assert.doesNotMatch(wall.props.className, /bg-primary-solid/)
  assert.ok(text(header).indexOf('大屏') < text(header).indexOf('新建目标'))
})
