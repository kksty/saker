import { after, afterEach, before, test } from 'node:test'
import assert from 'node:assert/strict'
import { fileURLToPath } from 'node:url'
import React from 'react'
import { act, create, type ReactTestRenderer } from 'react-test-renderer'
import { createTestServer } from './helpers/vite.ts'

let server: Awaited<ReturnType<typeof createTestServer>>
let Overview: any
let ConfirmProvider: any
let api: any
let renderer: ReactTestRenderer | undefined
const timers = new Map<number, () => void>()
let timerID = 0
const storage = new Map<string, string>()
const oldWindow = Object.getOwnPropertyDescriptor(globalThis, 'window')
const oldDocument = Object.getOwnPropertyDescriptor(globalThis, 'document')
const oldFormElement = Object.getOwnPropertyDescriptor(globalThis, 'HTMLFormElement')

before(async () => {
  server = await createTestServer({ root: fileURLToPath(new URL('..', import.meta.url)) })
  Overview = (await server.ssrLoadModule('/src/views/Overview.tsx')).Overview
  ConfirmProvider = (await server.ssrLoadModule('@cyber/ui')).ConfirmProvider
  api = (await server.ssrLoadModule('/src/lib/api.ts')).api
  Object.defineProperty(globalThis, 'window', { configurable: true, value: {
    location: { pathname: '/p/alpha/', search: '', hash: '', origin: 'http://console.test', assign() {} },
    history: { replaceState() {}, pushState() {} },
    sessionStorage: { getItem: (k: string) => storage.get(k) ?? null, setItem: (k: string, v: string) => void storage.set(k, v) },
    setInterval: (fn: () => void) => { timers.set(++timerID, fn); return timerID },
    clearInterval: (id: number) => void timers.delete(id),
    setTimeout, clearTimeout,
    matchMedia: () => ({ matches: false, addEventListener() {}, removeEventListener() {} }),
    addEventListener() {}, removeEventListener() {}, dispatchEvent() {},
  } })
  Object.defineProperty(globalThis, 'document', { configurable: true, value: { title: '', visibilityState: 'visible', addEventListener() {}, removeEventListener() {} } })
  Object.defineProperty(globalThis, 'HTMLFormElement', { configurable: true, value: class {} })
})

afterEach(async () => {
  await act(async () => { renderer?.unmount(); renderer = undefined })
  timers.clear(); storage.clear()
})
after(async () => {
  if (oldWindow) Object.defineProperty(globalThis, 'window', oldWindow); else Reflect.deleteProperty(globalThis, 'window')
  if (oldDocument) Object.defineProperty(globalThis, 'document', oldDocument); else Reflect.deleteProperty(globalThis, 'document')
  if (oldFormElement) Object.defineProperty(globalThis, 'HTMLFormElement', oldFormElement); else Reflect.deleteProperty(globalThis, 'HTMLFormElement')
  await server.close()
})

const goal = { id: 'g1', statement: '覆盖 G1 的全部验收条件', met: false, created_at: '2026-12-26T00:00:00Z' }
const localNode = { id: 'local', bound: true, terminal: true }
function board(over: Record<string, unknown> = {}): any {
  return {
    generated_at: '2026-12-26T00:00:00Z', project_paused: false, digest: '', decider: { enabled: false, paused: false, phase: 'idle', tokens_total: 0 },
    intents: { total: 0, pending: 0, stopped: 0, running: 0, done: 0, waiting: 0, parked: 0 },
    facts: { total: 0, with_evidence: 0, withdrawn: 0, notes: 0 },
    runs: { total: 0, running: 0, done: 0, failed: 0, canceled: 0 }, goals: { total: 0, met: 0 }, evidence: 0,
    playbooks: { confirmed: 0, candidates: 0, retired: 0, archived: 0 }, frontier: [], waiting_intents: [], recent_findings: [], running_intents: [], ports: [], coverage: [], handoff_warnings: [], ...over,
  }
}
const inbox = { data: { total: 0 }, loading: false, refreshing: false, error: undefined, updatedAt: Date.now(), reload() {}, setData() {} }
const project = { id: 'alpha', name: '甲', task: '任务文档正文', created: '2026-12-26T00:00:00Z', intents: 0, facts: 0, evidence: 0, running: 0, max_runs: null, max_runs_effective: 3 }
const nodesOK = async () => ({ nodes: [localNode], default: 'local', project_default: 'local' })

function contentText(node: any): string {
  if (node == null) return ''
  if (typeof node === 'string' || typeof node === 'number') return String(node)
  if (Array.isArray(node)) return node.map(contentText).join('')
  return typeof node === 'object' ? contentText(node.props?.children ?? node.children) : ''
}
function button(label: string) {
  return renderer!.root.findAllByType('button').find((node) => contentText(node.props.children).trim() === label)!
}
const pageText = () => contentText(renderer!.toJSON())
async function settle() {
  for (let i = 0; i < 3; i++) await act(async () => { await Promise.resolve() })
  await act(async () => { for (const tick of timers.values()) tick() })
  for (let i = 0; i < 4; i++) await act(async () => { await new Promise((resolve) => setImmediate(resolve)) })
}
async function mount(b: any) {
  await act(async () => {
    renderer = create(React.createElement(ConfirmProvider, null, React.createElement(Overview, {
      current: 'alpha', projects: [project], board: b, inbox, onRefresh() {},
    })))
  })
  await settle()
}

test('a failed goals read is unknown even when the board has no goal yet', async () => {
  api.goals = async () => { throw new Error('GOALS_DOWN') }
  api.runs = async () => []
  api.nodes = nodesOK
  api.usageBreakdown = async () => null
  await mount(board())
  assert.equal(pageText().includes('从这里开始'), false, 'failed goals must not be rendered as a never-started project')
  assert.match(pageText(), /目标读取失败/)
  assert.match(pageText(), /GOALS_DOWN/)
  api.goals = async () => []
  await act(async () => { button('重试读取目标').props.onClick() })
  await settle()
  assert.match(pageText(), /从这里开始/, 'only a successful empty goals read confirms the project is unstarted')
  assert.equal(pageText().includes('目标读取失败'), false)
})

test('a failed goals read with an existing goal marks the panel unknown and does not show onboarding', async () => {
  api.goals = async () => { throw new Error('GOALS_DOWN') }
  api.runs = async () => []
  api.nodes = nodesOK
  api.usageBreakdown = async () => null
  await mount(board({ goals: { total: 1, met: 0, open: [{ id: 'g1', statement: goal.statement }] } }))
  assert.equal(pageText().includes('从这里开始'), false)
  assert.match(pageText(), /目标读取失败/)
  api.goals = async () => [goal]
  await act(async () => { button('重试读取目标').props.onClick() })
  await settle()
  assert.match(pageText(), /覆盖 G1 的全部验收条件/)
  assert.equal(pageText().includes('目标读取失败'), false)
})

test('a pending goals read is shown as loading, never as an empty project', async () => {
  api.goals = () => new Promise(() => {})
  api.runs = async () => []
  api.nodes = nodesOK
  api.usageBreakdown = async () => null
  await mount(board())
  assert.equal(pageText().includes('从这里开始'), false)
  assert.match(pageText(), /正在读取目标/)
  assert.doesNotMatch(pageText(), /还没有未收口的目标/)
})

test('a failed nodes read is unknown, retryable, and does not disable start', async () => {
  api.goals = async () => []
  api.runs = async () => []
  api.nodes = async () => { throw new Error('NODES_DOWN') }
  api.usageBreakdown = async () => null
  await mount(board())
  const page = pageText()
  assert.match(page, /从这里开始/)
  assert.equal(page.includes('还没有启用执行节点'), false, 'a node read failure must not claim no node is enabled')
  assert.match(page, /节点状态未读出/)
  assert.match(page, /NODES_DOWN/)
  assert.notEqual(button('开始运行').props.disabled, true, 'an unknown node list must not disable starting')
  api.nodes = nodesOK
  await act(async () => { button('重试读取节点').props.onClick() })
  await settle()
  assert.match(pageText(), /local/)
  assert.equal(pageText().includes('节点状态未读出'), false)
  assert.notEqual(button('开始运行').props.disabled, true)
})
