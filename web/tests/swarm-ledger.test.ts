import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { fileURLToPath } from 'node:url'
import test from 'node:test'
import React from 'react'
import { act, create, type ReactTestRenderer } from 'react-test-renderer'
import { installFormElementShim } from './helpers/dom.ts'
import { createTestServer } from './helpers/vite.ts'
import {
  swarmCountLine,
  swarmEvidenceTone,
  swarmReasonLabel,
  swarmReviewTone,
  swarmRoleLabel,
  swarmSourceKindLabel,
  swarmStatusLabel,
} from '../src/lib/swarm.ts'

function source(path: string): string {
  return readFileSync(fileURLToPath(new URL(`../src/${path}`, import.meta.url)), 'utf8')
}

test('swarm labels keep a closed-review assertion unverified', () => {
  assert.equal(swarmReviewTone('已核验'), 'success')
  assert.equal(swarmReviewTone('未核验（复核关闭）'), 'warning')
  assert.equal(swarmReviewTone('线索（note 不复核）'), 'warning')
  assert.equal(swarmReviewTone('已撤回'), 'muted')
})

test('swarm labels distinguish missing digest from a missing evidence row', () => {
  assert.equal(swarmEvidenceTone('preserved'), 'success')
  assert.equal(swarmEvidenceTone('missing_digest'), 'warning')
  assert.equal(swarmEvidenceTone('missing_row'), 'muted')
})

test('swarm vocabulary names the four source roles and the ledger statuses', () => {
  assert.equal(swarmStatusLabel('claimed'), '已认领')
  assert.equal(swarmStatusLabel('review_failed'), '复核未通过')
  assert.equal(swarmSourceKindLabel('fact'), '事实/线索')
  assert.equal(swarmRoleLabel('premise'), '必要前提')
  assert.equal(swarmReasonLabel('subscribed_intent'), '显式订阅')
  assert.equal(
    swarmCountLine({ sources: 2, premises: 1, output_facts: 3, evidence: 4 }),
    '来源 2 · 前提 1 · 产出 3 · 证据 4',
  )
})

test('the rail entry is B-only and reads the project flag', () => {
  const shell = source('views/GraphView.tsx')
  assert.match(shell, /\{ id: 'swarm', label: '蜂群账本'/, 'the nav entry names the B ledger')
  assert.match(shell, /id === 'swarm' && !project\?\.swarm/, 'the entry is hidden while the project flag is off')
  assert.match(shell, /view === 'swarm'/)
  assert.match(shell, /<SwarmLedger key=\{current\}/, 'switching projects must discard the previous project snapshot')
})

test('the ledger page reads the swarm API and never invents a review verdict', () => {
  const view = source('views/SwarmLedger.tsx')
  assert.match(view, /api\.swarmLedger\(/)
  assert.match(view, /api\.swarmIntent\(/)
  assert.match(view, /机械通知只带 ID 与记录版本/)
  assert.match(view, /记录版本 v\{detail\.record_version\}/)
  assert.match(view, /swarmReviewTone\(output\.review_label\)/)
  const api = source('lib/api.ts')
  assert.match(api, /swarmLedger: /)
  assert.match(api, /swarmIntent: /)
})

test('the project settings card owns the default-off swarm switch', () => {
  const card = source('components/ProjectSettingsCard.tsx')
  assert.match(card, /痕迹协作（B，实验）/)
  assert.match(card, /api\.updateProject\(project\.id, \{ swarm: on \}\)/)
  assert.match(card, /默认关闭/)
})

// The shared load hook retains its last result while another request is
// pending. A new selection must never show the preceding intent's evidence.
test('selecting a different intent clears the previous detail while loading', async (t) => {
  const hadWindow = Object.getOwnPropertyDescriptor(globalThis, 'window')
  const hadFormElement = Object.getOwnPropertyDescriptor(globalThis, 'HTMLFormElement')
  Object.defineProperty(globalThis, 'window', {
    configurable: true,
    value: { location: { pathname: '/p/test/', search: '?view=swarm' }, clearTimeout },
  })
  installFormElementShim()
  const server = await createTestServer({ root: fileURLToPath(new URL('..', import.meta.url)) })
  let renderer: ReactTestRenderer | undefined
  t.after(async () => {
    await act(async () => { renderer?.unmount() })
    await server.close()
    if (hadWindow) Object.defineProperty(globalThis, 'window', hadWindow)
    else Reflect.deleteProperty(globalThis, 'window')
    if (hadFormElement) Object.defineProperty(globalThis, 'HTMLFormElement', hadFormElement)
    else Reflect.deleteProperty(globalThis, 'HTMLFormElement')
  })
  const { SwarmLedger } = await server.ssrLoadModule('/src/views/SwarmLedger.tsx')
  const { api } = await server.ssrLoadModule('/src/lib/api.ts')
  const first = { id: 'in_first', title: '第一条意图', status: 'pending', record_version: 1 }
  const second = { id: 'in_second', title: '第二条意图', status: 'pending', record_version: 1 }
  const third = { id: 'in_third', title: '第二页意图', status: 'pending', record_version: 1 }
  const cursors: (string | undefined)[] = []
  api.swarmLedger = async (_status: string, _limit: number, cursor?: string) => {
    cursors.push(cursor)
    return cursor === 'page-2'
      ? { total: 3, intents: [third], previous_cursor: 'snapshot-first' }
      : { total: 3, intents: [first, second], next_cursor: 'page-2' }
  }
  const details = {
    record_version: 1,
    sources: [], outputs: [], evidence: [], subscriptions: [], related_intents: [],
  }
  let resolveSecond: (detail: unknown) => void = () => { throw new Error('second detail not requested') }
  api.swarmIntent = (id: string) => {
    if (id === first.id) return Promise.resolve({ ...first, ...details, acceptance: '第一条独有验收标准' })
    if (id === third.id) return Promise.resolve({ ...third, ...details, acceptance: '第二页验收标准' })
    return new Promise((resolve) => { resolveSecond = resolve })
  }

  await act(async () => { renderer = create(React.createElement(SwarmLedger)) })
  const view = () => JSON.stringify(renderer!.toJSON())
  assert.match(view(), /第一条独有验收标准/)
  const row = renderer!.root.findAllByType('button').find((button) =>
    button.findAllByType('span').some((span) => span.children.includes(second.title)))
  assert.ok(row)
  await act(async () => row.props.onClick())
  assert.doesNotMatch(view(), /第一条独有验收标准/)
  await act(async () => resolveSecond({ ...second, ...details, acceptance: '第二条独有验收标准' }))
  assert.match(view(), /第二条独有验收标准/)

  const clickPageButton = async (label: string) => {
    const button = renderer!.root.findAllByType('button').find((node) =>
      node.children.some((child) => typeof child === 'string' && child.trim() === label))
    assert.ok(button)
    await act(async () => button.props.onClick())
  }
  const pageNumber = () => renderer!.root.findAllByType('span')
    .map((node) => node.children.join(''))
    .find((text) => text.startsWith('第 ') && text.includes(' 页'))
  await clickPageButton('下一页')
  assert.equal(pageNumber(), '第 2 页 · 共 3 条')
  assert.match(view(), /第二页验收标准/)
  assert.doesNotMatch(view(), /第二条独有验收标准/)
  await clickPageButton('上一页')
  assert.equal(pageNumber(), '第 1 页 · 共 3 条')
  await clickPageButton('下一页')
  await clickPageButton('刷新')
  assert.equal(pageNumber(), '第 1 页 · 共 3 条')
  assert.deepEqual(cursors, [undefined, 'page-2', 'snapshot-first', 'page-2', undefined])
})
