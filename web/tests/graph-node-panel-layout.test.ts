// The pinned node panel answers in reading order: what a fact asserts and where
// it came from sits directly under the title, before the body and the review
// record; 意图 and 执行者 are one card family so their rows line up; and 创建 is
// visible next to 更新 in both the panel and the hover card. Loaded through the
// app's own Vite transform (there is no browser), like the other graph suites.
import { after, afterEach, before, test } from 'node:test'
import assert from 'node:assert/strict'
import { fileURLToPath } from 'node:url'
import React from 'react'
import { act, create, type ReactTestRenderer } from 'react-test-renderer'
import { createTestServer } from './helpers/vite.ts'
import type { GraphNode } from '../src/graph/model.ts'
import type { Intent, Run } from '../src/lib/types.ts'

let server: Awaited<ReturnType<typeof createTestServer>>
let NodePanel: React.ComponentType<any>
let GraphInspector: React.ComponentType<any>
let api: any
let renderer: ReactTestRenderer | undefined
let inspector: ReactTestRenderer | undefined
const originalWindow = Object.getOwnPropertyDescriptor(globalThis, 'window')
const originalDocument = Object.getOwnPropertyDescriptor(globalThis, 'document')

before(async () => {
  server = await createTestServer({ root: fileURLToPath(new URL('..', import.meta.url)) })
  NodePanel = (await server.ssrLoadModule('/src/components/graph/GraphNodePanel.tsx')).GraphNodePanel
  GraphInspector = (await server.ssrLoadModule('/src/components/GraphInspector.tsx')).GraphInspector
  api = (await server.ssrLoadModule('/src/lib/api.ts')).api
  // The panel's neighbours: nothing here is about them, they just must not fetch.
  api.facts = async () => []
  api.children = async () => []
  api.intentUsage = async () => null
  api.intentReadiness = async () => null
  api.participants = async () => [
    {
      id: 'p_exec_0123456789abcdef0123456789abcdef',
      address: 'p_exec_0123456789abcdef0123456789abcdef',
      kind: 'intent',
      intent_id: 'in_layout',
      title: '执行者',
      contactable: true,
      run_id: 'r_roster',
    },
  ]
  api.fact = async (id: string) => ({
    fact: {
      ...factRecord(id),
      doc: '复现：curl -i http://10.0.0.5/portal/login → 200',
      declaration_id: 'd_meta_0001',
      observed_at: '2026-11-20T10:00:00+08:00',
      execution_context_ref: 'run:r_meta',
      claim_hash: 'abcdef0123456789abcdef0123456789',
    },
    evidence: [],
    reviews: [],
  })
  Object.defineProperty(globalThis, 'window', {
    configurable: true,
    value: { location: { pathname: '/p/fixture/', search: '', hash: '' }, setInterval, clearInterval },
  })
  Object.defineProperty(globalThis, 'document', {
    configurable: true,
    value: {
      visibilityState: 'visible',
      addEventListener() {},
      removeEventListener() {},
      getElementById() {
        return null
      },
    },
  })
})

afterEach(async () => {
  await act(async () => {
    renderer?.unmount()
    renderer = undefined
    inspector?.unmount()
    inspector = undefined
  })
})

after(async () => {
  if (originalWindow) Object.defineProperty(globalThis, 'window', originalWindow)
  else Reflect.deleteProperty(globalThis, 'window')
  if (originalDocument) Object.defineProperty(globalThis, 'document', originalDocument)
  else Reflect.deleteProperty(globalThis, 'document')
  await server?.close()
})

const dock = { width: 360, min: 300, max: 760, resizing: false, onResizeStart() {}, onResizeKey() {} }

const panelProps = {
  facts: [],
  runs: [] as Run[],
  dock,
  onSelectFact() {},
  onClose() {},
  onChanged() {},
  onOpenRun() {},
}

function factRecord(id: string, over: Record<string, unknown> = {}) {
  return {
    id,
    intent_id: 'in_layout',
    kind: 'vuln',
    title: `事实 ${id}`,
    summary: '',
    declared_confidence: 'observed',
    proof: 'dynamic',
    created_at: '2026-11-20T10:00:00+08:00',
    claim_version: 2,
    ...over,
  }
}

/** A fact node as the graph builds it: the record, not the detail read. */
function factNode(id: string, over: Record<string, unknown> = {}): GraphNode {
  return {
    id: `f:${id}`,
    type: 'fact',
    label: `事实 ${id}`,
    sub: `摘要：${id} 的观察`,
    meta: { fact: factRecord(id, over) },
  } as GraphNode
}

function stepNode(over: Partial<GraphNode> = {}, intentOver: Partial<Intent> = {}): GraphNode {
  const intent: Intent = {
    id: 'in_layout',
    title: '整理图谱节点面板',
    description: '',
    status: 'running',
    attempts: 2,
    node: 'node-01',
    created_at: '2026-11-11T08:00:00+08:00',
    updated_at: '2026-11-12T09:30:00+08:00',
    ...intentOver,
  }
  return {
    id: `s:${intent.id}`,
    type: 'step',
    label: intent.title,
    status: intent.status,
    x: 0,
    y: 0,
    vx: 0,
    vy: 0,
    degree: 0,
    w: 60,
    h: 20,
    depth: 2,
    attempts: 2,
    model: 'claude-sonnet-4-20250514',
    meta: { intent },
    ...over,
  } as GraphNode
}

function run(over: Partial<Run> = {}): Run {
  return {
    id: 'r_0123456789abcdef0123456789abcdef',
    intent_id: 'in_layout',
    node: 'node-01',
    status: 'done',
    exit_reason: 'completed',
    started_at: '2026-11-12T09:00:00+08:00',
    ended_at: '2026-11-12T09:19:00+08:00',
    ...over,
  } as Run
}

async function flush() {
  await act(async () => {
    await new Promise((resolve) => setImmediate(resolve))
    await new Promise((resolve) => setImmediate(resolve))
  })
}

async function renderPanel(node: GraphNode, runs: Run[] = []) {
  await act(async () => {
    renderer = create(React.createElement(NodePanel, { ...panelProps, node, runs }))
  })
  await flush()
}

/** Every string in render order: labels and values come out as separate items. */
function textNodes(node: any, out: string[] = []): string[] {
  if (node == null) return out
  if (typeof node === 'string') {
    out.push(node)
    return out
  }
  if (Array.isArray(node)) {
    node.forEach((child) => textNodes(child, out))
    return out
  }
  if (node.children) textNodes(node.children, out)
  return out
}

function textOf(node: any): string {
  return textNodes(node).join('')
}

function findJson(node: any, pred: (n: any) => boolean): any {
  if (!node || typeof node !== 'object') return undefined
  if (Array.isArray(node)) {
    for (const child of node) {
      const hit = findJson(child, pred)
      if (hit) return hit
    }
    return undefined
  }
  if (pred(node)) return node
  return findJson(node.children ?? [], pred)
}

function cardWithHeading(title: string) {
  const card = renderer!.root.findAll(
    (n) =>
      typeof n.type === 'string' &&
      n.type === 'section' &&
      'data-panel-card' in n.props &&
      n.findAll((h) => h.type === 'h3').some((h) => textOf(h) === title),
  )[0]
  assert.ok(card, `the panel renders a ${title} card`)
  return card
}

/** The rows of a card: one 4rem label column, value on the right. */
function propRows(card: any) {
  return card.findAll(
    (n) =>
      typeof n.type === 'string' &&
      n.type === 'div' &&
      typeof n.props.className === 'string' &&
      n.props.className.includes('grid-cols-[4rem_minmax(0,1fr)]'),
  )
}

function rowWithLabel(card: any, label: string) {
  return propRows(card).find((row: any) => textNodes(row)[0] === label)
}

test('事实节点：摘要之后是元数据，元数据排在「详情 / 复现」之前', async () => {
  await renderPanel(factNode('order'))
  const json = renderer!.toJSON()
  // The title block keeps its summary; the metadata block follows it, and the
  // body (详情 / 复现) comes after the metadata — the old position under the
  // evidence section is gone.
  const body = findJson(json, (n) => String(n.props?.className).includes('space-y-4 p-4 text-[12px]'))
  assert.ok(body, 'the panel body renders')
  assert.equal(textOf(body.children[0]).startsWith('事实 order'), true, 'the title block comes first')
  assert.ok(textOf(body.children[0]).includes('摘要：order 的观察'), 'the summary stays under the title')
  assert.ok('data-fact-meta' in body.children[1].props, 'metadata follows the summary')
  assert.equal(
    'data-fact-meta' in body.children[1].props && 'data-fact-claim-detail' in body.children[1].props,
    false,
  )
  const texts = textNodes(json)
  const metaAt = texts.indexOf('置信')
  const docAt = texts.indexOf('详情 / 复现')
  const claimAt = texts.indexOf('断言与核验记录')
  assert.ok(metaAt >= 0, 'the metadata block renders')
  assert.ok(docAt > metaAt, 'the metadata comes before 详情 / 复现')
  assert.ok(claimAt > docAt, 'the claim record keeps its place after the body')
  // The old separately titled section is gone: the block itself says nothing.
  assert.equal(JSON.stringify(json).includes('事实元数据'), false)
})

test('事实元数据是一块完整的键值块：置信、等级、证明、创建、断言出处', async () => {
  await renderPanel(factNode('fields'))
  const block = renderer!.root.findAll((n) => typeof n.type === 'string' && 'data-fact-meta' in n.props)[0]
  assert.ok(block, 'the fact metadata block renders')
  const text = textOf(block)
  for (const label of ['置信', '等级', '证明', '创建', '声明', '观察于', '执行现场', '断言指纹']) {
    assert.ok(text.includes(label), `${label} stays inside the metadata block`)
  }
})

test('意图与执行者：同一个容器、同一套标题与标签列', async () => {
  await renderPanel(stepNode())
  const intentCard = cardWithHeading('意图')
  const executorCard = cardWithHeading('执行者')
  assert.equal(intentCard.props.className, executorCard.props.className, 'one container style')
  assert.match(String(intentCard.props.className), /rounded-lg border/)
  const intentHeading = intentCard.findAll((n: any) => n.type === 'h3')[0]
  const executorHeading = executorCard.findAll((n: any) => n.type === 'h3')[0]
  assert.equal(intentHeading.props.className, executorHeading.props.className, 'one heading scale')
  assert.equal(
    propRows(intentCard)[0].props.className,
    propRows(executorCard)[0].props.className,
    'both cards share the label column width',
  )
  // Every row of both cards is present, so the container change lost nothing.
  for (const label of ['尝试', '节点', '模型', '发起', '创建', '更新', '计划正文']) {
    assert.ok(rowWithLabel(intentCard, label), `意图 keeps ${label}`)
  }
  for (const label of ['意图 ID', '参与者 ID', '联系状态']) {
    assert.ok(rowWithLabel(executorCard, label), `执行者 keeps ${label}`)
  }
})

test('长 id 不换行：截断并在 title 里给出全文', async () => {
  const longID = 'in_0123456789abcdef0123456789abcdef'
  api.participants = async () => [
    {
      id: 'p_exec_0123456789abcdef0123456789abcdef',
      address: 'p_exec_0123456789abcdef0123456789abcdef',
      kind: 'intent',
      intent_id: longID,
      title: '执行者',
      contactable: true,
    },
  ]
  await renderPanel(stepNode({}, { id: longID }))
  const card = cardWithHeading('执行者')
  const row = rowWithLabel(card, '意图 ID')
  assert.ok(row, 'the executor card shows the intent id')
  assert.equal(row.props.title, longID, 'the full id is on the row title')
  const value = row.findAll((n: any) => n.type === 'span')[1]
  assert.match(String(value.props.className), /\btruncate\b/, 'the value ellipsizes instead of wrapping')
  const participant = rowWithLabel(card, '参与者 ID')
  assert.equal(participant.props.title, 'p_exec_0123456789abcdef0123456789abcdef')
})

test('运行信息各占一个量：id 截断、状态/时长/开始不断词、按钮右对齐', async () => {
  const recent = run()
  await renderPanel(stepNode(), [recent])
  const card = cardWithHeading('执行者')
  const lines = card.findAll(
    (n: any) =>
      typeof n.type === 'string' &&
      n.type === 'div' &&
      String(n.props.className).includes('flex flex-wrap items-center gap-x-2 gap-y-1'),
  )
  const line = lines.find((n: any) => textOf(n).includes(recent.id))
  assert.ok(line, 'the run summary line renders inside the executor card')
  const idSpan = line.findAll((n: any) => n.type === 'span' && textOf(n) === recent.id)[0]
  assert.ok(idSpan, 'the run id is shown')
  assert.match(String(idSpan.props.className), /\btruncate\b/)
  assert.equal(idSpan.props.title, recent.id)
  const quantities = line.findAll((n: any) => n.type === 'span')
  const nowrap = quantities.filter((n: any) => String(n.props.className).includes('whitespace-nowrap'))
  assert.ok(nowrap.length >= 3, '状态、时长、开始 each stay one unbreakable quantity')
  const action = line.findAll((n: any) => n.type === 'button' && textOf(n) === '运行详情 →')[0]
  assert.ok(action, 'the run ledger action stays on the line')
  assert.match(String(action.props.className), /\bml-auto\b/, 'the action is right-aligned')
})

test('固定面板：意图里创建在更新之前', async () => {
  await renderPanel(stepNode())
  const card = cardWithHeading('意图')
  const labels = textNodes(card)
  const created = labels.indexOf('创建')
  const updated = labels.indexOf('更新')
  assert.ok(created >= 0, 'the panel shows 创建')
  assert.ok(updated >= 0, 'the panel keeps 更新')
  assert.ok(created < updated, '创建 comes before 更新')
})

test('悬停卡片：意图里也有创建且在更新之前', async () => {
  await act(async () => {
    inspector = create(React.createElement(GraphInspector, { node: stepNode() }))
  })
  const texts = textNodes(inspector!.toJSON())
  const created = texts.indexOf('创建')
  const updated = texts.indexOf('更新')
  assert.ok(created >= 0, 'the hover card shows 创建')
  assert.ok(updated >= 0, 'the hover card keeps 更新')
  assert.ok(created < updated, '创建 comes before 更新')
})
