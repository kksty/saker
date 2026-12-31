import { after, before, test } from 'node:test'
import assert from 'node:assert/strict'
import { fileURLToPath } from 'node:url'
import React from 'react'
import { act, create, type ReactTestRenderer } from 'react-test-renderer'
import { createTestServer } from './helpers/vite.ts'
import type { Fact, FactCompareResult, FactCompareSide } from '../src/lib/types.ts'

let server: Awaited<ReturnType<typeof createTestServer>>
let FactClaimDetail: any
let FactCompare: any
let api: any
let renderer: ReactTestRenderer | undefined
const oldWindow = Object.getOwnPropertyDescriptor(globalThis, 'window')
const oldDocument = Object.getOwnPropertyDescriptor(globalThis, 'document')

function fact(id: string, over: Partial<Fact> = {}): Fact {
  return {
    id,
    intent_id: 'in_src',
    kind: 'vuln',
    title: `标题 ${id}`,
    summary: '摘要',
    claim_version: 1,
    created_at: '2026-12-01T00:00:00Z',
    ...over,
  }
}

function textOf(node: any): string {
  if (node == null) return ''
  if (typeof node === 'string' || typeof node === 'number') return String(node)
  if (Array.isArray(node)) return node.map(textOf).join('')
  return textOf(node.children)
}

before(async () => {
  server = await createTestServer({ root: fileURLToPath(new URL('..', import.meta.url)) })
  FactClaimDetail = (await server.ssrLoadModule('/src/components/FactClaimDetail.tsx')).FactClaimDetail
  FactCompare = (await server.ssrLoadModule('/src/components/FactCompare.tsx')).FactCompare
  api = (await server.ssrLoadModule('/src/lib/api.ts')).api
  Object.defineProperty(globalThis, 'window', { configurable: true, value: {
    location: { pathname: '/p/fixture/', search: '', hash: '' },
    setInterval, clearInterval, addEventListener() {}, removeEventListener() {},
  } })
  Object.defineProperty(globalThis, 'document', { configurable: true, value: {
    visibilityState: 'visible', addEventListener() {}, removeEventListener() {}, getElementById() { return null },
  } })
})

after(async () => {
  if (renderer) await act(async () => { renderer?.unmount() })
  if (oldWindow) Object.defineProperty(globalThis, 'window', oldWindow)
  else Reflect.deleteProperty(globalThis, 'window')
  if (oldDocument) Object.defineProperty(globalThis, 'document', oldDocument)
  else Reflect.deleteProperty(globalThis, 'document')
  await server.close()
})

async function flush(): Promise<void> {
  await act(async () => {
    await new Promise((resolve) => setImmediate(resolve))
    await new Promise((resolve) => setImmediate(resolve))
  })
}

test('fact detail shows unknown, explicit empty and recorded premise versions with current-version differences', async () => {
  await act(async () => { renderer = create(React.createElement(FactClaimDetail, { fact: fact('f_old'), reviews: [] })) })
  assert.ok(renderer!.root.findByProps({ 'data-premise-state': 'unknown' }))
  let rendered = textOf(renderer!.toJSON())
  assert.ok(rendered.includes('未记录推导依据'))
  assert.ok(rendered.includes('不能当作“没有前提”'))
  assert.ok(!rendered.includes('@v'))

  await act(async () => {
    renderer!.update(React.createElement(FactClaimDetail, {
      fact: fact('f_empty', { premises: [], premises_recorded: true }),
      reviews: [],
    }))
  })
  assert.ok(renderer!.root.findByProps({ 'data-premise-state': 'explicit_empty' }))
  rendered = textOf(renderer!.toJSON())
  assert.ok(rendered.includes('明确未记前提'))
  assert.ok(rendered.includes('作者明确声明本条不把其他断言作为推导前提'))

  await act(async () => {
    renderer!.update(React.createElement(FactClaimDetail, {
      fact: fact('f_d', { claim_version: 2, premises: [{ fact_id: 'f_a', claim_version: 1 }], premises_recorded: true }),
      reviews: [],
      currentFacts: [fact('f_a', { claim_version: 3 })],
    }))
  })
  assert.ok(renderer!.root.findByProps({ 'data-premise-state': 'recorded' }))
  rendered = textOf(renderer!.toJSON())
  for (const expected of ['已记录 1 条显式前提', 'f_a@v1', '当前 v3', '显示的是引用时的断言版本']) {
    assert.ok(rendered.includes(expected), `expected fact detail text: ${expected}`)
  }
  const premiseLink = renderer!.root.findAllByType('a').find((node: any) => String(node.props.href) === '?view=graph&fact=f_a&claim=1')
  assert.ok(premiseLink, 'recorded premises link to the cited assertion version, not to the latest')
})

test('compare renders declared fact premises with versions and separates explicit premise paths from generic graph paths', async () => {
  const side = (over: Partial<FactCompareSide>): FactCompareSide => ({
    fact_id: 'f_a',
    current_claim_version: 2,
    requested_claim_version: 0,
    claim_version: 1,
    claim_version_known: true,
    withdrawn: false,
    times: {},
    evidence: [],
    reviews: [],
    review_attempts: [],
    history: { query: '/api/facts/f_a/history', versions: [1, 2], entries: 2 },
    links: [],
    ...over,
  })
  const result: FactCompareResult = {
    left: side({
      fact_id: 'f_a',
      premises_recorded: true,
      premises: [{ fact_id: 'f_x', claim_version: 1, current_claim_version: 2, state: 'changed', note: '当前已更正' }],
    }),
    right: side({
      fact_id: 'f_d',
      claim_version: 2,
      current_claim_version: 2,
      premises_recorded: true,
      premises_note: '直接前提 A 引用时为 v1，当前已到 v2',
      premises: [{ fact_id: 'f_a', claim_version: 1, current_claim_version: 2, state: 'changed', note: '当前已更正' }],
    }),
    basis: 'direct_shared_reference',
    basis_note: '存在同时命名双方的记录。',
    direct_references: {
      shared: [{
        record_type: 'fact_premise',
        record_id: 'f_d',
        label: '推导前提：标题 f_d',
        fields: ['premises'],
        claim_versions: { f_a: 1 },
        targets: ['left', 'right'],
      }],
      left_only: [],
      right_only: [],
      shared_count: 1,
      left_only_count: 0,
      right_only_count: 0,
      truncated: false,
      note: '同时命名双方的记录按记录类型与字段列出。',
    },
    indirect: {
      paths: [{
        nodes: ['fact:f_a', 'intent:in_1', 'fact:f_d'],
        edges: [
          { source: 'fact:f_a', target: 'intent:in_1', kind: 'premise' },
          { source: 'intent:in_1', target: 'fact:f_d', kind: 'produces' },
        ],
        hops: 2,
        note: '图谱可达，不等于已知推导依赖',
      }],
      premise_paths: [{
        nodes: ['fact:f_a', 'fact:f_d'],
        edges: [{ source: 'fact:f_a', target: 'fact:f_d', kind: 'premise' }],
        hops: 1,
        note: '只沿显式推导前提',
        node_claim_versions: [1, 1],
        node_states: ['current', 'current'],
        gaps: ['路径缺口：示例缺口'],
      }],
      note: '间接关联说明两条事实在图上的可达路径，不代表双方互相抵触。',
      left_impact: { fact: 'f_a', intents: [], goals: [], intents_total: 0, goals_total: 0 },
      right_impact: { fact: 'f_d', intents: [], goals: [], intents_total: 0, goals_total: 0 },
    },
    gaps: ['直接前提 f_a 引用时为 v1，当前已到 v2'],
    read_at: '2026-12-02T00:00:00Z',
    snapshot_version: { epoch: 'e', seq: 9 },
  }
  api.factCompare = async () => result
  await act(async () => { renderer = create(React.createElement(FactCompare, { fact: fact('f_a') })) })
  await flush()
  const input = renderer!.root.findAllByType('input').find((node: any) => String(node.props.placeholder).includes('f_…'))
  assert.ok(input)
  await act(async () => { input.props.onChange({ target: { value: 'f_d' } }) })
  const submit = () => renderer!.root.findAllByType('button').find((node: any) => String(node.children.join('')) === '对照')
  await act(async () => { submit().props.onClick() })
  await flush()
  const rendered = textOf(renderer!.toJSON())
  for (const expected of [
    '显式推导前提（声明版本，直接依据）',
    '右（f_d） 的声明前提',
    '推导前提：标题 f_d',
    'f_a@v1',
    '直接声明：仅列出作者写明的推导前提及版本',
    '已记录 1 条显式前提',
    '当前 v2',
    '当前已更正',
    '直接前提 A 引用时为 v1，当前已到 v2',
    '显式推导路径（已知依赖，只沿 fact→fact 前提边）',
    '按所选断言的 fact_id@claim_version 逐跳读取',
    'fact:f_a@v1 → fact:f_d@v1',
    '路径缺口：示例缺口',
    '经显式推导前提，间接',
    '当前影响范围（按当前账本关系，不随所选历史断言版本）',
    '图谱可达路径（可能经意图挂载/产出，不代表已知推导依赖）',
    '意图前提',
    '意图产出',
    '只沿显式推导前提',
  ]) {
    assert.ok(rendered.includes(expected), `expected compare text: ${expected}`)
  }
  assert.ok(!rendered.includes('同时引用双方'), 'fact_premise mentions are not repeated in the generic reference groups')
  assert.ok(!rendered.includes('只引用左侧'))
})

test('a same-fact deep link that changes claim resets the compare inputs and drops the prior result', async () => {
  const calls: Array<{ with: string; claim?: number; with_claim?: number }> = []
  const compareSide = (over: Partial<FactCompareSide>): FactCompareSide => ({
    fact_id: 'f_a',
    current_claim_version: 2,
    requested_claim_version: 0,
    claim_version: 2,
    claim_version_known: true,
    withdrawn: false,
    times: {},
    evidence: [],
    reviews: [],
    review_attempts: [],
    history: { query: '/api/facts/f_a/history', versions: [1, 2], entries: 2 },
    links: [],
    ...over,
  })
  api.factCompare = async (_id: string, params: { with: string; claim?: number; with_claim?: number }) => {
    calls.push(params)
    const claim = params.claim ?? 2
    return {
      left: compareSide({ fact_id: 'f_a', claim_version: claim, assertion: fact('f_a', { claim_version: claim, title: `LEFT_V${claim}` }) }),
      right: compareSide({ fact_id: 'f_b', current_claim_version: 3, claim_version: 3, assertion: fact('f_b', { claim_version: 3, title: 'RIGHT_V3' }) }),
      basis: 'direct_shared_reference',
      basis_note: `RESULT_FOR_CLAIM_${claim}`,
      direct_references: {
        shared: [], left_only: [], right_only: [], shared_count: 0, left_only_count: 0, right_only_count: 0,
        truncated: false, note: 'none',
      },
      gaps: [],
      read_at: '2026-12-02T00:00:00Z',
      snapshot_version: { epoch: 'e', seq: 9 },
    } as FactCompareResult
  }
  await act(async () => {
    await renderer?.unmount()
    renderer = create(React.createElement(FactCompare, {
      fact: fact('f_a', { claim_version: 2 }), claimVersion: 2, initialWith: 'f_b', initialWithClaim: 3,
    }))
  })
  await flush()
  const inputs = () => renderer!.root.findAllByType('input').map((node: any) => node.props.value)
  assert.deepEqual(inputs(), ['f_b', '2', '3'])
  assert.deepEqual(calls, [{ with: 'f_b', claim: 2, with_claim: 3 }])
  assert.ok(textOf(renderer!.toJSON()).includes('RESULT_FOR_CLAIM_2'))

  await act(async () => {
    renderer!.update(React.createElement(FactCompare, {
      fact: fact('f_a', { claim_version: 2 }), claimVersion: 1, initialWith: 'f_b', initialWithClaim: 3,
    }))
  })
  await flush()
  await flush()
  assert.deepEqual(inputs(), ['f_b', '1', '3'], 'the new deep-link claim version replaces the previous input')
  assert.equal(calls.length, 2, 'the old request must not be repeated')
  assert.deepEqual(calls[1], { with: 'f_b', claim: 1, with_claim: 3 })
  const rendered = textOf(renderer!.toJSON())
  assert.ok(rendered.includes('RESULT_FOR_CLAIM_1'))
  assert.ok(!rendered.includes('RESULT_FOR_CLAIM_2'), 'the previous version result must be cleared')
})
