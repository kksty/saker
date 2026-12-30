import assert from 'node:assert/strict'
import { after, test } from 'node:test'
import { fileURLToPath } from 'node:url'
import React from 'react'
import { act, create, type ReactTestRenderer } from 'react-test-renderer'
import { createTestServer } from './helpers/vite.ts'

const server = await createTestServer({ root: fileURLToPath(new URL('..', import.meta.url)) })
const { Workbench } = await server.ssrLoadModule('/src/views/Workbench.tsx')
const { IOAStreamProvider } = await server.ssrLoadModule('/src/lib/ioa-stream.tsx')
const { api } = await server.ssrLoadModule('/src/lib/api.ts')

after(async () => { await server.close() })

interface TrialView {
  schema_version: number
  session: {
    schema_version: number
    id: string
    reader: string
    recipient: string
    intent_id: string
    created_at: string
    updated_at: string
    view?: string
    history_missing: boolean
    history_note?: string
    notes?: string[]
  }
  view: string
  materials: unknown[]
  deferred_judgment_count: number
  judgment_groups: unknown[]
  shared_originals: unknown[]
  saved_judgments: unknown[]
  first_judgment_state: string
  selections: unknown[]
  displays: unknown[]
  deliveries: unknown[]
  delivery_state: string
  delivery_note: string
  prior_displays: string
  blind_read: { claimed: boolean; state: string; note: string }
  unknowns: unknown[]
}

function trialView(id: string, view: string, historyMissing = false): TrialView {
  return {
    schema_version: 1,
    session: {
      schema_version: 1,
      id,
      reader: 'pt_in_a',
      recipient: 'pt_in_a',
      intent_id: 'in_a',
      created_at: '2026-01-01T00:00:00Z',
      updated_at: '2026-01-01T00:00:00Z',
      view: view || undefined,
      history_missing: historyMissing,
      history_note: historyMissing ? '缺历史记录，先前展示未知。' : undefined,
      notes: [],
    },
    view,
    materials: [],
    deferred_judgment_count: 0,
    judgment_groups: [],
    shared_originals: [],
    saved_judgments: [],
    first_judgment_state: 'unknown',
    selections: [],
    displays: [],
    deliveries: [],
    delivery_state: 'unavailable',
    delivery_note: '',
    prior_displays: 'unknown',
    blind_read: { claimed: false, state: 'not_claimed', note: '未声明盲读。' },
    unknowns: [],
  }
}

function respond(payload: unknown, status = 200): Response {
  return new Response(JSON.stringify(payload), { status, headers: { 'Content-Type': 'application/json' } })
}

interface HeldGet {
  session: string
  resolve: () => void
}

interface World {
  sessions: Map<string, TrialView>
  counter: number
  holdGetFor: string | null
  heldGets: HeldGet[]
  holdStatusNext: boolean
  heldStatus?: () => void
}

function createWorld(): World {
  return { sessions: new Map(), counter: 0, holdGetFor: null, heldGets: [], holdStatusNext: false }
}

async function readingFetch(world: World, url: string, init?: RequestInit): Promise<Response> {
  const path = new URL(url, 'http://localhost').pathname.replace(/^\/p\/demo\/?/, '/')
  const method = (init?.method ?? 'GET').toUpperCase()
  if (path === '/api/reading/status' && method === 'GET') {
    const payload = { enabled: true, trial: true, operator_only: true, agent_surface: false, auto_enter: false, note: '', trial_switch_env: 'SAKER_READING_TRIAL' }
    if (world.holdStatusNext) {
      world.holdStatusNext = false
      return new Promise<Response>(resolve => {
        world.heldStatus = () => resolve(respond(payload))
      })
    }
    return respond(payload)
  }
  if (path === '/api/reading/sessions' && method === 'POST') {
    const body = JSON.parse(String(init?.body ?? '{}')) as { resume?: boolean }
    const id = `sess-${++world.counter}`
    const view = trialView(id, '', body.resume === true)
    world.sessions.set(id, view)
    return respond(view, 201)
  }
  const session = /^\/api\/reading\/sessions\/([^/]+)$/.exec(path)
  if (session && method === 'GET') {
    const id = decodeURIComponent(session[1])
    const snapshot = JSON.stringify(world.sessions.get(id))
    if (world.holdGetFor === id) {
      return new Promise<Response>(resolve => {
        world.heldGets.push({ session: id, resolve: () => resolve(respond(JSON.parse(snapshot))) })
      })
    }
    return respond(JSON.parse(snapshot))
  }
  const reveal = /^\/api\/reading\/sessions\/([^/]+)\/reveal$/.exec(path)
  if (reveal && method === 'POST') {
    const id = decodeURIComponent(reveal[1])
    const body = JSON.parse(String(init?.body ?? '{}')) as { view?: string }
    const current = world.sessions.get(id)!
    current.view = body.view ?? ''
    current.session.view = body.view || undefined
    return respond(JSON.parse(JSON.stringify(current)))
  }
  throw new Error(`unexpected reading request: ${method} ${path}`)
}

interface Harness {
  renderer: ReactTestRenderer
  world: World
  timers: Map<number, () => void>
  click(label: string): Promise<void>
  press(text: string): Promise<void>
  text(): string
  flush(): Promise<void>
}

async function mountHarness(t: { after(fn: () => void | Promise<void>): void }): Promise<Harness> {
  const world = createWorld()
  const timers = new Map<number, () => void>()
  const storage = new Map<string, string>()
  const browser = Object.assign(new EventTarget(), {
    sessionStorage: {
      getItem: (key: string) => storage.get(key) ?? null,
      setItem: (key: string, value: string) => { storage.set(key, value) },
    },
    location: { pathname: '/p/demo/' },
    setInterval(fn: () => void, ms: number) { timers.set(ms, fn); return ms },
    clearInterval(ms: number) { timers.delete(ms) },
  })
  const globals: Record<string, unknown> = {
    window: browser,
    document: new EventTarget(),
    EventSource: class extends EventTarget { close() {} },
    fetch: (url: string | URL, init?: RequestInit) => readingFetch(world, String(url), init),
  }
  const previous = new Map<string, PropertyDescriptor | undefined>()
  for (const [key, value] of Object.entries(globals)) {
    previous.set(key, Object.getOwnPropertyDescriptor(globalThis, key))
    Object.defineProperty(globalThis, key, { configurable: true, value })
  }
  api.intents = async () => [{ id: 'in_a', status: 'running', title: '记录', updated_at: '2026-01-01T00:00:00Z' }]
  let renderer: ReactTestRenderer | undefined
  t.after(() => {
    if (renderer) {
      try { renderer.unmount() } catch { /* already unmounted */ }
    }
    for (const [key, old] of previous) {
      if (old) Object.defineProperty(globalThis, key, old)
      else Reflect.deleteProperty(globalThis, key)
    }
  })
  await act(async () => {
    renderer = create(React.createElement(IOAStreamProvider, null,
      React.createElement(Workbench, {
        thread: 'in_a', section: 'chat',
        onChange: () => {}, onGraph: () => {}, onFact: () => {}, onRun: () => {}, onConversation: () => {},
        paused: false, running: 0, onRefresh: () => {},
      })))
  })
  const root = () => renderer!.root
  const content = () => renderedText(renderer!.toJSON())
  const flush = async () => {
    for (let i = 0; i < 4; i++) {
      await act(async () => { await new Promise<void>(resolve => setTimeout(resolve, 0)) })
    }
  }
  const click = async (label: string) => {
    const button = root().findByProps({ 'aria-label': label })
    await act(async () => { button.props.onClick() })
    await flush()
  }
  const press = async (label: string) => {
    const button = root().findAllByType('button').find(node => textOf(node).includes(label))
    if (!button) throw new Error(`button not found: ${label}`)
    await act(async () => { button.props.onClick() })
    await flush()
  }
  await click('阅读材料（试验）')
  return { renderer: renderer!, world, timers, click, press, text: content, flush }
}

function textOf(node: { children: unknown[] }): string {
  return node.children.map(child => typeof child === 'string' ? child : textOf(child as { children: unknown[] })).join('')
}

function renderedText(node: unknown): string {
  if (node == null) return ''
  if (typeof node === 'string') return node
  if (Array.isArray(node)) return node.map(renderedText).join('')
  return renderedText((node as { children?: unknown }).children)
}

test('reading trial keeps the new-record and resume notices after sessionID reloads the session', async t => {
  const h = await mountHarness(t)
  await h.press('新建记录')
  assert.match(h.text(), /已新建阅读记录：请选择「先看原件」或「查看已有判断」/)
  assert.match(h.text(), /记录 sess-2 ·/)

  await h.press('恢复缺历史')
  assert.match(h.text(), /已新建「恢复缺历史」记录：先前展示保持未知，不能声称完成盲读/)
  assert.match(h.text(), /记录 sess-3 ·/)
})

test('a stale reading poll cannot overwrite a newer session or view, and is safe after unmount', async t => {
  const h = await mountHarness(t)
  assert.match(h.text(), /记录 sess-1 ·/)

  // 1) A poll is in flight for sess-1 while the operator creates a new session.
  await h.press('先看原件')
  assert.match(h.text(), /展示项目原文、内置约束、授权边界、本轮意图与验收、选定原件与来源；暂缓他人总结、意见或笔记。/)
  h.world.holdGetFor = 'sess-1'
  await act(async () => { h.timers.get(6000)!() })
  await act(async () => { await new Promise<void>(resolve => setTimeout(resolve, 0)) })
  assert.equal(h.world.heldGets.length, 1, 'the session poll should be in flight')

  await h.press('新建记录')
  assert.match(h.text(), /记录 sess-2 ·/)
  assert.doesNotMatch(h.text(), /记录 sess-1 ·/)
  await act(async () => { h.world.heldGets.shift()!.resolve() })
  await h.flush()
  assert.match(h.text(), /记录 sess-2 ·/, 'the old session response must not replace the new session')
  assert.doesNotMatch(h.text(), /记录 sess-1 ·/)
  assert.match(h.text(), /请选择一种阅读方式/, 'the new session is still waiting for its own view selection')

  // 2) A poll with the old read-only view is in flight when the operator switches to originals.
  h.world.holdGetFor = 'sess-2'
  await act(async () => { h.timers.get(6000)!() })
  await act(async () => { await new Promise<void>(resolve => setTimeout(resolve, 0)) })
  assert.equal(h.world.heldGets.length, 1, 'the view poll should be in flight')
  await h.press('先看原件')
  assert.match(h.text(), /展示项目原文、内置约束、授权边界、本轮意图与验收、选定原件与来源；暂缓他人总结、意见或笔记。/)
  assert.doesNotMatch(h.text(), /请选择一种阅读方式/)
  await act(async () => { h.world.heldGets.shift()!.resolve() })
  await h.flush()
  assert.match(h.text(), /展示项目原文、内置约束、授权边界、本轮意图与验收、选定原件与来源；暂缓他人总结、意见或笔记。/, 'the old view response must not revert the selected view')
  assert.doesNotMatch(h.text(), /请选择一种阅读方式/)

  // 3) A poll still in flight when the panel unmounts resolves without touching the unmounted component.
  await act(async () => { h.timers.get(6000)!() })
  await act(async () => { await new Promise<void>(resolve => setTimeout(resolve, 0)) })
  assert.equal(h.world.heldGets.length, 1, 'the last poll should be in flight')
  const held = h.world.heldGets.shift()!
  await act(async () => { h.renderer.unmount() })
  await act(async () => { held.resolve(); await new Promise<void>(resolve => setTimeout(resolve, 0)) })
  assert.equal(h.world.heldGets.length, 0)
})

test('a slow reading init keeps the poll from invalidating its status request', async t => {
  const h = await mountHarness(t)
  assert.match(h.text(), /记录 sess-1 ·/)

  h.world.holdStatusNext = true
  await h.press('新建记录')
  assert.match(h.text(), /记录 sess-2 ·/)
  assert.ok(h.world.heldStatus, 'the reloaded session init should be waiting for status')

  h.world.holdGetFor = 'sess-2'
  await act(async () => { h.timers.get(6000)!() })
  await act(async () => { await new Promise<void>(resolve => setTimeout(resolve, 0)) })
  assert.equal(h.world.heldGets.length, 0, 'the poll must not run while init has not settled')

  await act(async () => { h.world.heldStatus!() })
  await h.flush()
  assert.equal(h.world.heldGets.length, 1, 'init should proceed to read the session after status settles')
  await act(async () => { h.world.heldGets.shift()!.resolve() })
  await h.flush()
})
