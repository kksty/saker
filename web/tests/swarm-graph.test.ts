import assert from 'node:assert/strict'
import { fileURLToPath } from 'node:url'
import { test } from 'node:test'
import React, { useState } from 'react'
import { act, create, type ReactTestRenderer } from 'react-test-renderer'
import { createTestServer } from './helpers/vite.ts'

// A related intent can sit outside the current queue page. Its link must still
// change the center of the diagram, and opening a fact must use its ledger ID.
test('the B graph pages the feed and navigates relationships by record ID', async (t) => {
  const hadWindow = Object.getOwnPropertyDescriptor(globalThis, 'window')
  const hadDocument = Object.getOwnPropertyDescriptor(globalThis, 'document')
  const window = new EventTarget()
  Object.assign(window, { location: { pathname: '/p/test/', search: '?view=graph' }, setInterval, clearInterval })
  Object.defineProperty(globalThis, 'window', { configurable: true, value: window })
  Object.defineProperty(globalThis, 'document', { configurable: true, value: new EventTarget() })
  const server = await createTestServer({ root: fileURLToPath(new URL('..', import.meta.url)) })
  let renderer: ReactTestRenderer | undefined
  t.after(async () => {
    await act(async () => { renderer?.unmount() })
    await server.close()
    if (hadWindow) Object.defineProperty(globalThis, 'window', hadWindow)
    else Reflect.deleteProperty(globalThis, 'window')
    if (hadDocument) Object.defineProperty(globalThis, 'document', hadDocument)
    else Reflect.deleteProperty(globalThis, 'document')
  })
  const { SwarmGraph } = await server.ssrLoadModule('/src/views/SwarmGraph.tsx')
  const { api } = await server.ssrLoadModule('/src/lib/api.ts')
  const cursors: (string | undefined)[] = []
  const selected: string[] = []
  const facts: string[] = []
  const dispatched: string[] = []
  const openedRuns: string[] = []
  let admitted = false
  const basePage = { total: 2, snapshot_version: { epoch: 'fixture', seq: 5 } }
  api.swarmFeed = async (cursor?: string) => {
    cursors.push(cursor)
    return cursor ? {
      ...basePage, has_more: false, records: [{ id: 'f_older', title: '较早发布', review_label: '已核验' }],
    } : {
      ...basePage, has_more: true, next_cursor: 'page2',
      records: [{ id: 'f_1', title: '共享线索', intent_id: 'in_1', review_label: '线索（note 不复核）' }],
    }
  }
  api.swarmQueue = async (queue: string) => {
    assert.equal(queue, 'claimed')
    return { ...basePage, has_more: false, intents: [{ id: 'in_1', title: '待派发意图', claimed_by: 'participant', acceptance: '保留原件' }] }
  }
  api.swarmIntent = async (id: string) => {
    selected.push(id)
    return {
      id, status: 'claimed', title: id === 'in_1' ? '中心意图' : '另一意图详情', claimed_by: 'participant',
      awaiting_dispatch: id === 'in_1',
      attempts: 1,
      acceptance: '保留原件',
      sources: [{ id: 'f_1', kind: 'fact', title: '来源记录', roles: ['basis'], review_label: '线索（note 不复核）' }],
      outputs: [{ id: 'f_placeholder', title: '', review_label: '未核验（复核关闭）' }],
      related_intents: id === 'in_1' ? [{
        intent_id: 'in_2', title: '另一意图', status: 'pending', reasons: [{ kind: 'shared_premise', value: 'f_1' }],
      }] : [],
    }
  }
  api.runIntent = async (id: string) => {
    dispatched.push(id)
    if (!admitted) throw new Error('前提需要复核')
    return { run_id: 'r_test' }
  }

  function Harness() {
    const [intentID, setIntentID] = useState('')
    return React.createElement(SwarmGraph, {
      intentID, paused: false, onSelectIntent: setIntentID, onOpenFact: (id: string) => facts.push(id),
      onOpenIntent: () => {}, onOpenRun: (id: string) => openedRuns.push(id), onOpenFullGraph: () => {},
      onChanged: () => {},
    })
  }
  await act(async () => { renderer = create(React.createElement(Harness)) })
  const view = () => JSON.stringify(renderer!.toJSON())
  const click = async (label: string) => {
    const button = renderer!.root.findAllByType('button').find((node) => node.children.includes(label))
    assert.ok(button, `missing button: ${label}`)
    await act(async () => button.props.onClick())
  }

  await click('下一页')
  assert.match(view(), /较早发布/)
  assert.doesNotMatch(view(), /共享线索/)
  await click('上一页')
  assert.deepEqual(cursors, [undefined, 'page2', undefined])
  await click('待派发')
  assert.match(view(), /待派发意图/)
  const queueRow = renderer!.root.findAllByType('button').find((node) => node.props['aria-pressed'] === false && node.props.className.includes('w-full space-y'))
  assert.ok(queueRow)
  await act(async () => queueRow.props.onClick())
  assert.match(view(), /保留原件/)
  assert.match(view(), /未核验（复核关闭）/)
  assert.match(view(), /共同必要前提/)
  assert.deepEqual(dispatched, [], 'viewing a reservation must not dispatch')
  await click('派发')
  assert.match(view(), /前提需要复核/)
  admitted = true
  await click('派发')
  assert.match(view(), /已派发/)
  await click('打开运行')
  assert.deepEqual(dispatched, ['in_1', 'in_1'])
  assert.deepEqual(openedRuns, ['r_test'])
  await click('f_placeholder')
  assert.deepEqual(facts, ['f_placeholder'])
  await click('另一意图')
  assert.match(view(), /另一意图详情/)
  assert.deepEqual(selected, ['in_1', 'in_1', 'in_2'])
})
