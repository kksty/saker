import assert from 'node:assert/strict'
import { test } from 'node:test'
import { fileURLToPath } from 'node:url'
import React from 'react'
import { act, create, type ReactTestRenderer } from 'react-test-renderer'
import { createTestServer } from './helpers/vite.ts'

test('workbench follows tool results without a chat message, hides details until expanded and isolates runs and ledger searches on navigation', async t => {
  const server = await createTestServer({ root: fileURLToPath(new URL('..', import.meta.url)) })
  let renderer: ReactTestRenderer | undefined
  const { Workbench } = await server.ssrLoadModule('/src/views/Workbench.tsx')
  const { IOAStreamProvider } = await server.ssrLoadModule('/src/lib/ioa-stream.tsx')
  const { api } = await server.ssrLoadModule('/src/lib/api.ts')
  const timers = new Map<number, () => void>()
  const storage = new Map<string, string>()
  const browser = Object.assign(new EventTarget(), {
    sessionStorage: {
      getItem: (key: string) => storage.get(key),
      setItem: (key: string, value: string) => storage.set(key, value),
    },
    location: { pathname: '/p/demo/' },
    setInterval(fn: () => void, ms: number) { timers.set(ms, fn); return ms },
    clearInterval(ms: number) { timers.delete(ms) },
  })
  const globals = {
    window: browser, document: new EventTarget(),
    EventSource: class extends EventTarget { close() {} },
  }
  for (const [key, value] of Object.entries(globals)) {
    const old = Object.getOwnPropertyDescriptor(globalThis, key)
    Object.defineProperty(globalThis, key, { configurable: true, value })
    t.after(() => old ? Object.defineProperty(globalThis, key, old) : Reflect.deleteProperty(globalThis, key))
  }
  let id = 'r1'
  let finished = false
  api.intents = async () => [{ id: 'in_a', status: 'running', title: '记录' }]
  api.graphRuns = async () => [{ id, status: 'running', purpose: 'commander' }, { id: 'r3', status: 'running', intent_id: 'in_a' }]
  api.events = async (run: string, limit: number, inputs: boolean) => {
    assert.equal(inputs, false)
    assert.equal(limit, 100)
    if (run === 'r2' || run === 'r3') return [{ kind: 'message', role: 'assistant', text: '新运行发言' }]
    return [
      { kind: 'reasoning', role: 'assistant', at: '2026-01-01T00:00:00Z', text: '先核对证据再行动' },
      { kind: 'tool_call', tool: 'read', call_id: 'a', raw: { arguments: { name: 'sample' } } },
      ...(finished ? [{ kind: 'tool_result', call_id: 'a', ok: true, text: '返回内容' }] : []),
    ]
  }
  try {
    await act(async () => {
      renderer = create(React.createElement(IOAStreamProvider, null,
        React.createElement(Workbench, { thread: 'commander', section: 'chat' })))
    })
    const content = () => JSON.stringify(renderer!.toJSON())
    assert.match(content(), /尚未看到返回/)
    assert.match(content(), /先核对证据再行动/)
    const thinking = renderer!.root.findByProps({ 'aria-label': '显示思考链' }).props
    await act(async () => thinking.onClick())
    assert.doesNotMatch(content(), /先核对证据再行动/)
    await act(async () => thinking.onClick())
    assert.match(content(), /先核对证据再行动/)
    finished = true
    await act(async () => { timers.get(3000)!() })
    assert.match(content(), /成功/)
    assert.doesNotMatch(content(), /返回内容|sample/)
    await act(async () => renderer!.root.findByType('details').props.onToggle({ currentTarget: { open: true } }))
    assert.match(content(), /返回内容/)
    assert.match(content(), /sample/)
    id = 'r2'
    await act(async () => { timers.get(4000)!() })
    assert.match(content(), /新运行发言/)
    assert.match(content(), /指挥官发言/)
    assert.doesNotMatch(content(), /助手发言|执行者发言/)
    await act(async () => {
      renderer!.update(React.createElement(IOAStreamProvider, null,
        React.createElement(Workbench, { thread: 'in_a', section: 'chat' })))
    })
    assert.match(content(), /执行者发言/)
    assert.doesNotMatch(content(), /助手发言|指挥官发言/)
    assert.doesNotMatch(content(), /返回内容|sample/)
    await act(async () => renderer!.root.findByProps({ 'aria-label': '显示工作动态' }).props.onClick())
    assert.doesNotMatch(content(), /新运行发言/)
    assert.equal(timers.has(3000), false)

    api.factsPage = async ({ cursor }: { cursor: string }) => cursor ? {
      facts: [
        { id: 'f2', intent_id: 'in_a', kind: 'note', title: '本条线索' },
        { id: 'f3', intent_id: 'in_b', kind: 'fact', title: '其他意图' },
      ],
    } : {
      facts: [{ id: 'f1', intent_id: 'in_a', kind: 'fact', title: '本条事实' }],
      has_more: true, next_cursor: 'page2',
    }
    const section = (section: string) => act(async () => {
      renderer!.update(React.createElement(IOAStreamProvider, null,
        React.createElement(Workbench, { thread: 'in_a', section })))
    })
    await section('facts')
    assert.match(content(), /本条事实/)
    assert.doesNotMatch(content(), /本条线索|其他意图/)
    const search = (label: string) => renderer!.root.findByProps({ 'aria-label': label }).props
    await act(async () => search('搜索事实').onChange({ target: { value: 'f1' } }))
    await section('notes')
    assert.equal(search('搜索已登记线索').value, '')
    assert.match(content(), /本条线索/)
    assert.doesNotMatch(content(), /本条事实|其他意图/)
    await section('facts')
    assert.equal(search('搜索事实').value, 'f1')

    const historyCalls: string[] = []
    const runs = [
      { id: 'review', purpose: 'verifier', intent_id: 'in_a', started_at: '2026-01-03', status: 'running' },
      { id: 'worker', intent_id: 'in_a', started_at: '2026-01-02', status: 'running' },
    ]
    api.runs = async () => [...runs]
    api.runHistory = async (run_id: string) => {
      historyCalls.push(run_id)
      return { run_id, session_id: run_id, events: [], has_more: false }
    }
    await section('history')
    assert.deepEqual(historyCalls, ['worker'])
    assert.match(content(), /复核/)
    const choose = (value: string) => act(async () => search('选择运行').onChange({ target: { value } }))
    await choose('review')
    runs.unshift({ id: 'new', intent_id: 'in_a', started_at: '2026-01-04', status: 'running' })
    await act(async () => { timers.get(15000)!() })
    assert.deepEqual(historyCalls, ['worker', 'review'])
    await choose('')
    assert.deepEqual(historyCalls, ['worker', 'review', 'new'])
  } finally {
    await act(async () => renderer?.unmount())
    await server.close()
  }
})
