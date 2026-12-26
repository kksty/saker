import { after, afterEach, before, test } from 'node:test'
import assert from 'node:assert/strict'
import { fileURLToPath } from 'node:url'
import React from 'react'
import { act, create, type ReactTestRenderer } from 'react-test-renderer'
import { createTestServer } from './helpers/vite.ts'

let server: Awaited<ReturnType<typeof createTestServer>>
let NodePanel: React.ComponentType<any>
let api: any
let renderer: ReactTestRenderer | undefined
const originalWindow = Object.getOwnPropertyDescriptor(globalThis, 'window')
const originalDocument = Object.getOwnPropertyDescriptor(globalThis, 'document')

before(async () => {
  server = await createTestServer({ root: fileURLToPath(new URL('..', import.meta.url)) })
  NodePanel = (await server.ssrLoadModule('/src/components/graph/GraphNodePanel.tsx')).GraphNodePanel
  api = (await server.ssrLoadModule('/src/lib/api.ts')).api
  api.facts = async () => []
  api.children = async () => []
  api.intentUsage = async () => null
  api.intentReadiness = async () => null
  Object.defineProperty(globalThis, 'window', { configurable: true, value: { location: { pathname: '/p/fixture/', search: '', hash: '' }, setInterval, clearInterval } })
  Object.defineProperty(globalThis, 'document', { configurable: true, value: { visibilityState: 'visible', addEventListener() {}, removeEventListener() {}, getElementById() { return null } } })
})

afterEach(async () => { await act(async () => { renderer?.unmount(); renderer = undefined }) })
after(async () => {
  if (originalWindow) Object.defineProperty(globalThis, 'window', originalWindow)
  else Reflect.deleteProperty(globalThis, 'window')
  if (originalDocument) Object.defineProperty(globalThis, 'document', originalDocument)
  await server.close()
})

const dock = { width: 360, min: 300, max: 760, resizing: false, onResizeStart() {}, onResizeKey() {} }
const panelProps = { facts: [], runs: [], dock, onSelectFact() {}, onClose() {}, onChanged() {} }

function factRecord(id: string, over: Record<string, unknown> = {}) {
  return { id, title: '初始标题', kind: 'vuln', claim_version: 1, declared_confidence: 'observed', created_at: '', summary: '初始摘要', ...over }
}

function factNode(id: string, over: Record<string, unknown> = {}, nodeOver: Record<string, unknown> = {}) {
  return { id: `f:${id}`, type: 'fact', label: '新标题', meta: { fact: factRecord(id, over) }, ...nodeOver }
}

function contentText(node: any): string {
  if (node == null) return ''
  if (typeof node === 'string' || typeof node === 'number') return String(node)
  if (Array.isArray(node)) return node.map(contentText).join('')
  if (typeof node === 'object') return contentText(node.props?.children ?? node.children)
  return ''
}

function button(label: string) {
  return renderer!.root.findAllByType('button').find((node) => contentText(node.props.children).trim() === label)!
}

async function flush() {
  for (let i = 0; i < 4; i++) await act(async () => { await new Promise((resolve) => setImmediate(resolve)) })
}

const page = () => JSON.stringify(renderer!.toJSON())

test('a verifier review refresh reaches the open fact detail without a claim bump', async () => {
  let reads = 0
  const reviews: any[] = []
  const record = factRecord('f1')
  api.fact = async () => { reads++; return { fact: record, evidence: [], reviews: [...reviews] } }
  const fresh = { ...factNode('f1'), needsReview: true, reviewedClaimVersion: 0, evidenceCount: 1, refCount: 0 }
  await act(async () => { renderer = create(React.createElement(NodePanel, { ...panelProps, node: fresh })) })
  await flush()
  assert.equal(reads, 1)
  reviews.push({ id: 'rev1', fact_id: 'f1', verdict: 'pass', notes: 'REVIEW_NOTE', created_at: '2026-12-26T00:00:00Z', claim_version: 1 })
  const refreshed = { ...fresh, needsReview: false, reviewedClaimVersion: 1 }
  await act(async () => { renderer!.update(React.createElement(NodePanel, { ...panelProps, node: refreshed })) })
  await flush()
  assert.equal(reads, 2, 'fact_meta review state must reload the detail')
  assert.ok(page().includes('REVIEW_NOTE'), 'the review record must appear in the open panel')
})

test('a severity or severity_basis update reloads the open fact detail without a claim bump', async () => {
  let reads = 0
  const records = [
    factRecord('f1', { severity: 'high', severity_basis: 'OLD_BASIS', claim_version: 1 }),
    factRecord('f1', { severity: 'high', severity_basis: 'NEW_BASIS', claim_version: 1 }),
    factRecord('f1', { severity: 'critical', severity_basis: 'NEW_BASIS', claim_version: 1 }),
  ]
  api.fact = async () => {
    const fact = records[Math.min(reads, records.length - 1)]
    reads++
    return { fact, evidence: [], reviews: [] }
  }
  const node = (over: Record<string, unknown>) => factNode('f1', over)
  await act(async () => { renderer = create(React.createElement(NodePanel, { ...panelProps, node: node({ severity: 'high', severity_basis: 'OLD_BASIS' }) })) })
  await flush()
  assert.equal(reads, 1)
  assert.ok(page().includes('OLD_BASIS'), 'the initial basis is shown')

  await act(async () => { renderer!.update(React.createElement(NodePanel, { ...panelProps, node: node({ severity: 'high', severity_basis: 'NEW_BASIS' }) })) })
  await flush()
  assert.equal(reads, 2, 'a severity_basis-only change must reload the detail cache')
  assert.ok(page().includes('NEW_BASIS'), 'the refreshed basis must replace the cached one')
  assert.equal(page().includes('OLD_BASIS'), false, 'the stale basis must not linger after the reload')

  await act(async () => { renderer!.update(React.createElement(NodePanel, { ...panelProps, node: node({ severity: 'critical', severity_basis: 'NEW_BASIS' }) })) })
  await flush()
  assert.equal(reads, 3, 'a severity-only change must reload the detail cache')
  assert.ok(page().includes('严重'), 'the refreshed grade must reach the open panel')
  assert.equal(page().includes('高危'), false, 'the stale grade must not linger after the reload')
})

test('a failed detail for a newer claim retires the old claim and remains retryable', async () => {
  let reads = 0
  let failSecond: (error: Error) => void = () => {}
  api.fact = async () => {
    reads++
    if (reads === 1) return { fact: factRecord('f1', { title: 'V1_OLD_TITLE', summary: 'V1_OLD_SUMMARY' }), evidence: [{ id: 'e1', uri: 'old-evidence.txt', name: 'old-evidence.txt', size: 1 }], reviews: [] }
    if (reads === 2) return new Promise((_, reject) => { failSecond = reject })
    return { fact: factRecord('f1', { title: 'V2_NEW_TITLE', summary: 'V2_NEW_SUMMARY', claim_version: 2 }), evidence: [{ id: 'e2', uri: 'new-evidence.txt', name: 'new-evidence.txt', size: 2 }], reviews: [] }
  }
  await act(async () => { renderer = create(React.createElement(NodePanel, { ...panelProps, node: factNode('f1', { title: 'V1_OLD_TITLE', summary: 'V1_OLD_SUMMARY' }) })) })
  await flush()
  assert.ok(page().includes('V1_OLD_SUMMARY'))
  const next = factNode('f1', { title: 'V2_NEW_TITLE', summary: 'V2_NEW_SUMMARY', claim_version: 2 })
  await act(async () => { renderer!.update(React.createElement(NodePanel, { ...panelProps, node: next })) })
  await flush()
  assert.equal(reads, 2)
  assert.equal(page().includes('V1_OLD_TITLE'), false, 'old title must be retired while v2 is pending')
  assert.equal(page().includes('V1_OLD_SUMMARY'), false, 'old summary must be retired while v2 is pending')
  assert.equal(page().includes('old-evidence.txt'), false, 'old evidence must be retired while v2 is pending')
  assert.ok(page().includes('正在读取这条事实的详情'), 'the pending v2 read needs an explicit state')
  await act(async () => { failSecond(new Error('DETAIL_V2_FAILED')) })
  await flush()
  assert.equal(page().includes('V1_OLD_SUMMARY'), false)
  assert.equal(page().includes('old-evidence.txt'), false)
  assert.ok(page().includes('DETAIL_V2_FAILED'), 'the failed read must surface its error')
  await act(async () => { button('重试读取').props.onClick() })
  await flush()
  assert.ok(page().includes('V2_NEW_SUMMARY'), 'retry resolves the new claim')
  assert.ok(page().includes('new-evidence.txt'))
  assert.equal(page().includes('DETAIL_V2_FAILED'), false)
})

test('a same-claim reload failure keeps the prior detail, shows the error, and can retry', async () => {
  let reads = 0
  api.fact = async () => {
    reads++
    if (reads === 1) return { fact: factRecord('f1', { title: '初始标题', summary: '初始摘要' }), evidence: [], reviews: [] }
    if (reads === 2) throw new Error('RELOAD_FAILED')
    return { fact: factRecord('f1', { title: '初始标题', summary: '刷新后的摘要' }), evidence: [], reviews: [] }
  }
  api.verifyFact = async () => ({ queued: true })
  await act(async () => { renderer = create(React.createElement(NodePanel, { ...panelProps, node: factNode('f1') })) })
  await flush()
  await act(async () => { button('核验').props.onClick() })
  await flush()
  assert.ok(page().includes('RELOAD_FAILED'), 'the error must stay visible even with prior detail data')
  assert.ok(page().includes('初始摘要'), 'the last current detail remains available while the error is shown')
  assert.ok(button('重试读取'))
  await act(async () => { button('重试读取').props.onClick() })
  await flush()
  assert.ok(page().includes('刷新后的摘要'))
  assert.equal(page().includes('RELOAD_FAILED'), false)
})

test('a newer intent revision never shows the previous full description during loading or after failure', async () => {
  let reject!: (e: Error) => void
  let reads = 0
  api.intent = async () => ++reads === 1
    ? { intent: { id: 'i', edit_version: 1, title: '旧标题', description: '旧版全文' } }
    : new Promise((_, fail) => { reject = fail })
  const panel = (version: number) => React.createElement(NodePanel, {
    ...panelProps, intentTextOmitted: true,
    node: { id: 's:i', type: 'step', label: '当前标题', sub: '快照说明',
      meta: { intent: { id: 'i', status: 'done', attempts: 1, edit_version: version } } },
  })
  await act(async () => { renderer = create(panel(1)) })
  await flush()
  assert.ok(page().includes('旧版全文'))
  await act(async () => { renderer!.update(panel(2)) })
  await flush()
  assert.ok(!page().includes('旧版全文'))
  assert.ok(page().includes('正在读取完整说明'))
  await act(async () => { reject(new Error('加载失败')) })
  await flush()
  assert.ok(!page().includes('旧版全文'))
  assert.ok(page().includes('快照说明'))
  assert.ok(page().includes('完整说明读取失败'))
})
