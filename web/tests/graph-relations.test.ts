import { test } from 'node:test'
import assert from 'node:assert/strict'
import { buildGraph, edgeKindLabel } from '../src/graph/model.ts'
import { graphRelations } from '../src/graph/relations.ts'
import type { Fact, Goal, Intent } from '../src/lib/types.ts'

function fact(id: string, over: Partial<Fact> = {}): Fact {
  return {
    id,
    intent_id: 'in_src',
    kind: 'note',
    title: id,
    summary: '',
    declared_confidence: 'observed',
    claim_version: 1,
    created_at: '2026-11-11T00:00:00Z',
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
    created_at: '2026-11-11T00:00:00Z',
    updated_at: '2026-11-11T00:00:00Z',
    ...over,
  }
}

test('a hard prerequisite and a reference are drawn as different relations', () => {
  const task = intent({ from_fact_ids: ['f_hard'] })
  const graph = buildGraph(
    [fact('f_hard'), fact('f_ref')],
    [task],
    [],
    undefined,
    [],
    '',
    [],
    [
      { source: 'fact:f_hard', target: 'intent:in_task', kind: 'premise' },
      { source: 'fact:f_ref', target: 'intent:in_task', kind: 'reference' },
    ],
  )
  const hard = graph.edges.filter((e) => e.source === 'f:f_hard' && e.target === 's:in_task')
  assert.equal(hard.length, 1, 'the repeated premise edge is deduped, not doubled')
  assert.equal(hard[0].kind, 'premise')
  const ref = graph.edges.find((e) => e.source === 'f:f_ref' && e.target === 's:in_task')
  assert.equal(ref?.kind, 'reference')
  assert.notEqual(ref?.kind, hard[0].kind)
  assert.equal(hard[0].intent?.id, 'in_task')
  assert.equal(ref?.intent?.id, 'in_task')
})

test('inspector relation groups keep prerequisites, results and references separate', () => {
  const graph = buildGraph(
    [fact('f_hard'), fact('f_ref'), fact('f_result', { intent_id: 'in_task' })],
    [intent({ from_fact_ids: ['f_hard'] }), intent({ id: 'in_no_result', from_fact_ids: ['f_result'] })],
    [], undefined, [], '', [],
    [{ source: 'fact:f_ref', target: 'intent:in_task', kind: 'reference' }],
  )
  const labels = (id: string, visible?: (id: string) => boolean) => Object.fromEntries(
    graphRelations(graph, id, visible).map(group => [group.label, group.nodes.map(node => node.id)]),
  )
  assert.deepEqual(labels('s:in_task'), { 上游前提: ['f:f_hard'], 下游结果: ['f:f_result'], 引用: ['f:f_ref'] })
  assert.deepEqual(labels('f:f_result'), { 来源意图: ['s:in_task'], 后续意图: ['s:in_no_result'] })
  assert.deepEqual(labels('s:in_no_result'), { 上游前提: ['f:f_result'] }, 'an empty output slot is not a result')
  assert.deepEqual(labels('s:in_task', id => id !== 'f:f_result'), { 上游前提: ['f:f_hard'], 引用: ['f:f_ref'] })
})


test('a fact that supports a goal is its own relation, not an intent fan', () => {
  const goal: Goal = {
    id: 'g_1',
    statement: '达成目标',
    met: true,
    evidence_id: 'e_evidence',
    from: ['f_goal'],
    created_at: '2026-11-11T00:00:00Z',
  }
  const graph = buildGraph(
    [fact('f_goal')],
    [],
    [goal],
    undefined,
    [],
    '',
    [],
    [{ source: 'fact:f_goal', target: 'goal:g_1', kind: 'supports' }],
  )
  const support = graph.edges.find((e) => e.source === 'f:f_goal' && e.target === 'g:g_1')
  assert.equal(support?.kind, 'supports')
  assert.equal(support?.intent, undefined, 'a support edge names no direction to open')
})

test('relation labels say what each edge means, and the produced fan stays unlabelled', () => {
  assert.equal(edgeKindLabel('premise'), '必要前提')
  assert.equal(edgeKindLabel('reference'), '引用')
  assert.equal(edgeKindLabel('pin'), '固定')
  assert.equal(edgeKindLabel('supports'), '支持目标')
  assert.equal(edgeKindLabel('goal'), '目标证据')
  assert.equal(edgeKindLabel('brief'), '任务文档')
  assert.equal(edgeKindLabel('host'), '宿主机')
  assert.equal(edgeKindLabel('intent'), '')
})

test('a pinned read is its own relation, not a plain reference', () => {
  const graph = buildGraph(
    [fact('f_ref'), fact('f_pin')],
    [intent({ from_fact_ids: [] })],
    [],
    undefined,
    [],
    '',
    [],
    [
      { source: 'fact:f_ref', target: 'intent:in_task', kind: 'reference' },
      { source: 'fact:f_pin', target: 'intent:in_task', kind: 'pin' },
    ],
  )
  const ref = graph.edges.find((e) => e.source === 'f:f_ref' && e.target === 's:in_task')
  const pin = graph.edges.find((e) => e.source === 'f:f_pin' && e.target === 's:in_task')
  assert.equal(ref?.kind, 'reference')
  assert.equal(pin?.kind, 'pin')
  assert.notEqual(ref?.kind, pin?.kind)
})

test('an unknown ledger edge kind stays the neutral intent edge it used to be', () => {
  const graph = buildGraph(
    [fact('f_produced')],
    [intent()],
    [],
    undefined,
    [],
    '',
    [],
    [{ source: 'intent:in_task', target: 'fact:f_produced', kind: 'whatever' }],
  )
  const produced = graph.edges.find((e) => e.source === 's:in_task' && e.target === 'f:f_produced')
  assert.equal(produced?.kind, 'intent')
})
