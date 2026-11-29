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
    return { ...basePage, has_more: false, intents: [{ id: 'in_1', title: '出口记录整理', status: 'claimed', claimed_by: 'participant', acceptance: '保留原件' }] }
  }
  api.swarmIntent = async (id: string) => {
    selected.push(id)
    return {
      id, status: id === 'in_1' ? 'claimed' : 'waiting', title: id === 'in_1' ? '中心意图' : '另一意图详情',
      claimed_by: id === 'in_1' ? 'participant' : 'node_internal',
      awaiting_dispatch: id === 'in_1',
      attempts: 1,
      acceptance: '保留原件',
      sources: [
        { id: 'f_1', kind: 'fact', title: '来源记录', roles: ['basis'], review_label: '线索（note 不复核）', record_version: 7, evidence_ids: ['ev_source'] },
        ...['f_2', 'f_3', 'f_4', 'f_5'].map((id) => ({ id, kind: 'fact', roles: ['reference'] })),
      ],
      outputs: [{ id: 'f_placeholder', title: '', review_label: '未核验（复核关闭）', claim_version: 3, record_version: 9, evidence_ids: ['ev_missing'] }],
      evidence: [
        { id: 'ev_source', name: '来源原件', status: 'preserved', label: '已保全（摘要已记录）' },
        { id: 'ev_missing', status: 'missing_row', missing: true, label: '证据记录缺失' },
      ],
      related_intents: id === 'in_1' ? [{
        intent_id: 'in_2', title: '另一意图', status: 'waiting', reasons: [{ kind: 'shared_premise', value: 'f_1', title: '共同来源记录' }],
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
    const button = renderer!.root.findAllByType('button').find((node) => node.props['aria-label'] === label
      || node.children.some((child) => typeof child === 'string' && child.trim() === label))
    assert.ok(button, `missing button: ${label}`)
    await act(async () => button.props.onClick())
  }

  await click('下一页')
  assert.match(view(), /较早发布/)
  assert.doesNotMatch(view(), /共享线索/)
  await click('上一页')
  assert.deepEqual(cursors, [undefined, 'page2', undefined])
  await click('待派发')
  assert.match(view(), /出口记录整理/)
  assert.match(view(), /已认领/)
  const queueRow = renderer!.root.findAllByType('button').find((node) => node.props['aria-pressed'] === false && node.props.className.includes('w-full space-y'))
  assert.ok(queueRow)
  await act(async () => queueRow.props.onClick())
  assert.match(view(), /保留原件/)
  assert.match(view(), /未核验（复核关闭）/)
  assert.match(view(), /共同必要前提/)
  const textIn = (tag: string) => renderer!.root.findAllByType(tag).map((node) => node.children.join(''))
  assert.ok(textIn('span').includes('断言 v3'))
  assert.ok(textIn('span').includes('记录 v9'))
  assert.ok(textIn('summary').includes('其余 1 条来源'))
  assert.ok(textIn('summary').includes('1 条证据'))
  assert.match(view(), /证据记录缺失/)
  const evidenceLinks = renderer!.root.findAllByType('a').map((node) => node.props.href)
  assert.ok(evidenceLinks.includes('/p/test/api/evidence/ev_source'))
  assert.ok(!evidenceLinks.some((href) => href.includes('ev_missing')))
  await click('共同来源记录')
  assert.deepEqual(facts, ['f_1'])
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
  assert.deepEqual(facts, ['f_1', 'f_placeholder'])
  await click('另一意图')
  assert.match(view(), /另一意图详情/)
  assert.match(view(), /等待中/)
  assert.doesNotMatch(view(), /node_internal/)
  assert.deepEqual(selected, ['in_1', 'in_1', 'in_2'])

  // Refreshing the focused relationship must leave a historical mailbox page
  // in place. Even an explicit mailbox refresh reads that same cursor.
  await click('共享动态')
  await click('下一页')
  const beforeRefresh = [...cursors]
  await click('刷新关系')
  assert.deepEqual(cursors, beforeRefresh)
  assert.match(view(), /较早发布/)
  await click('刷新信箱')
  assert.deepEqual(cursors, [...beforeRefresh, 'page2'])
  assert.match(view(), /较早发布/)
  await click('回到第一页')
  assert.match(view(), /共享线索/)
})
