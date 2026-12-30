import { test } from 'node:test'
import assert from 'node:assert/strict'
import { buildGraph, edgeKindLabel, isFactPremiseEdge } from '../src/graph/model.ts'
import { graphRelations } from '../src/graph/relations.ts'
import {
  comparePathEdgeKind,
  comparePathEdgeLabel,
  comparePremiseItems,
  comparePremiseMentions,
  comparePremiseOwnerLabel,
  compareRecordTypeLabel,
  compareReferenceGroups,
} from '../src/lib/fact-compare.ts'
import {
  comparePremiseStateLabel,
  compareSidePremisesView,
  factPremisesView,
  premiseVersionDiffs,
} from '../src/lib/fact-premises.ts'
import { graphModelSignature } from '../src/lib/graph-model-cache.ts'
import type { Fact, FactCompareDirect, FactCompareSide, Goal, Intent } from '../src/lib/types.ts'

function fact(id: string, over: Partial<Fact> = {}): Fact {
  return {
    id,
    intent_id: 'in_src',
    kind: 'note',
    title: id,
    summary: '',
    claim_version: 1,
    created_at: '2026-12-01T00:00:00Z',
    ...over,
  }
}

function intent(over: Partial<Intent> = {}): Intent {
  return {
    id: 'in_task',
    title: 'task',
    description: '',
    status: 'running',
    attempts: 1,
    created_at: '2026-12-01T00:00:00Z',
    updated_at: '2026-12-01T00:00:00Z',
    ...over,
  }
}

test('absent premise fields mean unknown, an explicit empty list means no premises, and recorded items carry versions', () => {
  const unknown = factPremisesView(fact('f_old'))
  assert.equal(unknown.state, 'unknown')
  assert.equal(unknown.label, '未记录推导依据')
  assert.deepEqual(unknown.items, [])
  assert.equal(unknown.invalid, 0)
  assert.equal(factPremisesView(undefined).state, 'unknown')

  const explicitEmpty = factPremisesView(fact('f_empty', { premises: [], premises_recorded: true }))
  assert.equal(explicitEmpty.state, 'explicit_empty')
  assert.equal(explicitEmpty.label, '明确未记前提')
  assert.deepEqual(explicitEmpty.items, [])

  const recorded = factPremisesView(fact('f_d', {
    premises_recorded: true,
    premises: [
      { fact_id: 'f_b', claim_version: 3 },
      { fact_id: 'f_a', claim_version: 1 },
      { fact_id: 'f_a', claim_version: 1 },
      { fact_id: '', claim_version: 1 },
      { fact_id: 'f_bad', claim_version: 0 },
    ],
  }))
  assert.equal(recorded.state, 'recorded')
  assert.equal(recorded.label, '已记录 2 条显式前提')
  assert.deepEqual(recorded.items, [
    { fact_id: 'f_b', claim_version: 3, version_label: 'f_b@v3', href: '?view=graph&fact=f_b&claim=3' },
    { fact_id: 'f_a', claim_version: 1, version_label: 'f_a@v1', href: '?view=graph&fact=f_a&claim=1' },
  ])
  assert.equal(recorded.invalid, 2)

  const legacyShape = factPremisesView(fact('f_legacy', { premises: [{ fact_id: 'f_a', claim_version: 2 }] }))
  assert.equal(legacyShape.state, 'recorded')
  assert.equal(legacyShape.items[0].version_label, 'f_a@v2')

  const malformed = factPremisesView({ premises: 'bad' as never })
  assert.equal(malformed.state, 'unknown')
  assert.equal(malformed.label, '未记录推导依据')
})

test('premise version diffs flag changed and withdrawn current facts without inventing missing ones', () => {
  const items = [
    { fact_id: 'f_a', claim_version: 1 },
    { fact_id: 'f_b', claim_version: 2 },
    { fact_id: 'f_c', claim_version: 2 },
    { fact_id: 'f_unknown', claim_version: 1 },
  ]
  const diffs = premiseVersionDiffs(items, [
    fact('f_a', { claim_version: 2 }),
    fact('f_b', { claim_version: 2 }),
    fact('f_c', { claim_version: 2, withdrawn: true }),
  ])
  assert.deepEqual(diffs, [
    { fact_id: 'f_a', cited: 1, current: 2, withdrawn: false, changed: true },
    { fact_id: 'f_b', cited: 2, current: 2, withdrawn: false, changed: false },
    { fact_id: 'f_c', cited: 2, current: 2, withdrawn: true, changed: true },
  ])
  assert.deepEqual(premiseVersionDiffs(items, undefined), [])
})

test('compare side premises distinguish unknown from explicit empty and label changed versions', () => {
  const unknown = compareSidePremisesView({ premises: [], premises_recorded: false })
  assert.equal(unknown.state, 'unknown')
  assert.equal(unknown.label, '未记录推导依据')
  assert.equal(unknown.items.length, 0)
  assert.equal(compareSidePremisesView(undefined).state, 'unknown')

  const empty = compareSidePremisesView({ premises: [], premises_recorded: true, premises_note: '作者明确声明没有前提' })
  assert.equal(empty.state, 'explicit_empty')
  assert.equal(empty.label, '明确未记前提')
  assert.equal(empty.note, '作者明确声明没有前提')

  const recorded = compareSidePremisesView({
    premises_recorded: true,
    premises_note: '直接前提 A 引用时为 v1，当前已到 v2',
    premises: [
      { fact_id: 'f_a', claim_version: 1, current_claim_version: 2, state: 'changed', note: '当前已更正' },
      { fact_id: 'f_b', claim_version: 2, state: 'current' },
      { fact_id: 'f_c', claim_version: 1, state: 'withdrawn' },
      { fact_id: 'f_d', claim_version: 1, state: 'missing_fact' },
      { fact_id: 'f_e', claim_version: 1, state: 'missing_version' },
    ],
  })
  assert.equal(recorded.state, 'recorded')
  assert.equal(recorded.label, '已记录 5 条显式前提')
  assert.equal(recorded.note, '直接前提 A 引用时为 v1，当前已到 v2')
  assert.deepEqual(recorded.items.map((row) => [row.version_label, row.state_label]), [
    ['f_a@v1', '当前 v2'],
    ['f_b@v2', '当前'],
    ['f_c@v1', '当前已撤回'],
    ['f_d@v1', '当前记录缺失'],
    ['f_e@v1', '该版本缺失'],
  ])
  assert.equal(recorded.items[0].href, '?view=graph&fact=f_a&claim=1')
  assert.equal(recorded.items[0].note, '当前已更正')
  assert.equal(comparePremiseStateLabel('current'), '当前')
  assert.equal(comparePremiseStateLabel('weird'), 'weird')
})

test('fact_premise mentions are direct declared premises, not plain citations', () => {
  const direct: FactCompareDirect = {
    shared: [
      {
        record_type: 'fact_premise',
        record_id: 'f_d',
        label: '推导前提：管理端口暴露',
        fields: ['premises'],
        claim_versions: { f_b: 1, f_a: 1 },
        targets: ['left', 'right'],
      },
      { record_type: 'intent', record_id: 'in_shared', fields: ['from_fact_ids'], targets: ['left', 'right'] },
    ],
    left_only: [
      { record_type: 'fact_premise', record_id: 'f_other', fields: ['premises'], claim_versions: { f_c: 2 }, targets: ['left'] },
    ],
    right_only: [],
    shared_count: 1,
    left_only_count: 1,
    right_only_count: 0,
    truncated: false,
    note: 'n',
  }
  const mentions = comparePremiseMentions(direct)
  assert.equal(mentions.length, 2)
  assert.equal(mentions[0].record_id, 'f_d')
  assert.equal(mentions[1].record_id, 'f_other')
  assert.equal(mentions[0].label, '推导前提：管理端口暴露')
  assert.equal(compareRecordTypeLabel('fact_premise'), '显式推导前提')
  const items = comparePremiseItems(mentions[0])
  assert.deepEqual(items.map((row) => row.version_label), ['f_a@v1', 'f_b@v1'])
  assert.deepEqual(comparePremiseItems(mentions[1]).map((row) => row.version_label), ['f_c@v2'])
  assert.deepEqual(comparePremiseItems({ claim_versions: {} }), [])
  assert.equal(comparePremiseOwnerLabel(mentions[0], 'f_a', 'f_d'), '右（f_d）')
  assert.equal(comparePremiseOwnerLabel(mentions[0], 'f_d', 'f_d'), '事实 f_d（双方）')
  assert.equal(comparePremiseOwnerLabel({ record_id: 'f_x' }, 'f_a', 'f_d'), '事实 f_x')

  const groups = compareReferenceGroups(direct)
  assert.deepEqual(groups.map((group) => group.rows.map((row) => row.record_id)), [['in_shared'], [], []])
  assert.equal(comparePremiseMentions({ ...direct, shared: [direct.left_only[0]] })[0].record_id, 'f_other')
})

test('fact-to-fact premise edges are labelled separately from intent prerequisites and never marked blocked', () => {
  const graph = buildGraph(
    [fact('f_a', { kind: 'source' }), fact('f_d', { kind: 'vuln' })],
    [],
    [],
    undefined,
    [],
    '',
    [],
    [{ source: 'fact:f_a', target: 'fact:f_d', kind: 'premise' }],
  )
  const edge = graph.edges.find((e) => e.source === 'f:f_a' && e.target === 'f:f_d')
  assert.ok(edge)
  assert.equal(edge.kind, 'premise')
  assert.equal(edge.blocked, false, 'a source-kind fact can still be a declared premise of another fact')
  assert.equal(edge.intent, undefined, 'fact premise has no intent to open')
  assert.equal(isFactPremiseEdge(edge), true)
  assert.equal(isFactPremiseEdge({ source: 'f:f_a', target: 's:in_task', kind: 'premise' }), false)
  assert.equal(isFactPremiseEdge({ source: 'intent:in_task', target: 'fact:f_d', kind: 'produces' }), false)
  assert.equal(edgeKindLabel('premise', edge), '推导前提')
  assert.equal(edgeKindLabel('premise'), '必要前提')
  assert.equal(edgeKindLabel('premise', { source: 'f:f_a', target: 's:in_task' }), '必要前提')

  const labels = (id: string) => Object.fromEntries(
    graphRelations(graph, id).map((group) => [group.label, group.nodes.map((node) => node.id)]),
  )
  assert.deepEqual(labels('f:f_d'), { 推导前提: ['f:f_a'] })
  assert.deepEqual(labels('f:f_a'), { 以它为推导前提: ['f:f_d'] })
})

test('intent prerequisite blocking still applies when the premise fact is not reviewable', () => {
  const graph = buildGraph(
    [fact('f_src', { kind: 'source' })],
    [intent({ from_fact_ids: ['f_src'] })],
    [],
  )
  const edge = graph.edges.find((e) => e.source === 'f:f_src' && e.target === 's:in_task')
  assert.ok(edge)
  assert.equal(edge.kind, 'premise')
  assert.equal(edge.blocked, true)
  assert.equal(edgeKindLabel('premise', edge), '必要前提')
  const labels = Object.fromEntries(graphRelations(graph, 's:in_task').map((group) => [group.label, group.nodes.map((node) => node.id)]))
  assert.deepEqual(labels, { 上游前提: ['f:f_src'] })
})

test('compare paths name fact premise hops as derived premises and other hops by their graph role', () => {
  const factPremise = { source: 'fact:f_a', target: 'fact:f_d', kind: 'premise' }
  assert.equal(comparePathEdgeKind(factPremise), 'fact_premise')
  assert.equal(comparePathEdgeLabel(factPremise), '推导前提')
  const intentPremise = { source: 'fact:f_a', target: 'intent:in_task', kind: 'premise' }
  assert.equal(comparePathEdgeKind(intentPremise), 'intent_premise')
  assert.equal(comparePathEdgeLabel(intentPremise), '意图前提')
  const produces = { source: 'intent:in_task', target: 'fact:f_d', kind: 'produces' }
  assert.equal(comparePathEdgeKind(produces), 'produces')
  assert.equal(comparePathEdgeLabel(produces), '意图产出')
  const reference = { source: 'fact:f_a', target: 'intent:in_task', kind: 'reference' }
  assert.equal(comparePathEdgeLabel(reference), '引用')
  const unknown = { source: 'fact:f_a', target: 'fact:f_d', kind: 'weird' }
  assert.equal(comparePathEdgeKind(unknown), 'other')
  assert.equal(comparePathEdgeLabel(unknown), 'weird')
})

test('the graph signature notices premise changes even when claim_version stays the same', () => {
  const source = { data: undefined, project: undefined, runs: [], defaultModel: '' }
  const legacy = graphModelSignature(source, { facts: [fact('f_d')], intents: [], goals: [] })
  const recorded = graphModelSignature(source, {
    facts: [fact('f_d', { premises: [{ fact_id: 'f_a', claim_version: 1 }], premises_recorded: true })],
    intents: [],
    goals: [],
  })
  const explicitEmpty = graphModelSignature(source, {
    facts: [fact('f_d', { premises: [], premises_recorded: true })],
    intents: [],
    goals: [],
  })
  assert.notEqual(legacy, recorded)
  assert.notEqual(recorded, explicitEmpty)
  assert.notEqual(legacy, explicitEmpty)
})

test('compare-side fixtures without premise fields remain compatible with the new optional selectors', () => {
  const side: FactCompareSide = {
    fact_id: 'f_left',
    current_claim_version: 1,
    requested_claim_version: 0,
    claim_version: 1,
    claim_version_known: true,
    withdrawn: false,
    times: {},
    evidence: [],
    reviews: [],
    review_attempts: [],
    history: { query: 'q', versions: [1], entries: 1 },
    links: [],
  }
  assert.equal(compareSidePremisesView(side).state, 'unknown')
  const goals: Goal[] = []
  assert.equal(goals.length, 0)
})
