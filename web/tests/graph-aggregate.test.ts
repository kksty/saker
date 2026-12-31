import { test } from 'node:test'
import assert from 'node:assert/strict'
import {
  FINDING_FACT_KINDS,
  UNASSIGNED_ID,
  aggregateIntentGraph,
  intentFactIndex,
  isFinding,
} from '../src/graph/aggregate.ts'
import { runningEdge, stepID } from '../src/graph/model.ts'
import type { Fact, Goal, Intent } from '../src/lib/types.ts'
import type { IntentSnapshot } from '../src/graph/aggregate.ts'

function fact(id: string, intentID: string, over: Partial<Fact> = {}): Fact {
  return {
    id,
    intent_id: intentID,
    kind: 'note',
    title: `fact ${id}`,
    summary: '',
    declared_confidence: 'observed',
    created_at: '2026-11-11T00:00:00Z',
    ...over,
  }
}

function intent(id: string, over: Partial<Intent> = {}): Intent {
  return {
    id,
    title: `intent ${id}`,
    description: '',
    status: 'done',
    attempts: 1,
    created_at: '2026-11-11T00:00:00Z',
    updated_at: '2026-11-11T00:00:00Z',
    ...over,
  }
}

function goal(id: string, over: Partial<Goal> = {}): Goal {
  return { id, statement: `goal ${id}`, met: true, ...over }
}

function snapshot(over: Partial<IntentSnapshot> = {}): IntentSnapshot {
  return { facts: [], intents: [], goals: [], edges: [], ...over }
}

function edge(model: ReturnType<typeof aggregateIntentGraph>['model'], source: string, target: string) {
  return model.edges.find((row) => row.source === source && row.target === target)
}

test('produced facts are folded into their direction and counted by kind', () => {
  const { model, stats } = aggregateIntentGraph(snapshot({
    intents: [intent('in_a')],
    facts: [
      fact('f_note1', 'in_a'),
      fact('f_note2', 'in_a'),
      fact('f_vuln', 'in_a', { kind: 'vuln' }),
      fact('f_loot', 'in_a', { kind: 'loot' }),
    ],
  }))
  const node = model.byId.get(stepID('in_a'))!
  assert.equal(node.aggregate?.facts, 4, 'every produced fact is folded into the direction')
  assert.equal(node.aggregate?.findings, 2, 'vuln/loot count as findings')
  assert.equal(node.aggregate?.notes, 2, 'notes are counted, not treated as findings')
  assert.equal(model.nodes.filter((row) => row.type === 'fact').length, 0)
  assert.equal(stats.facts, 4)
  assert.equal(stats.findings, 2)
  assert.equal(stats.notes, 2)
})

test('one direction pair joined by many facts and kinds is one counted edge', () => {
  const { model } = aggregateIntentGraph(snapshot({
    intents: [
      intent('in_a', { created_at: '2026-11-11T00:00:00Z' }),
      intent('in_b', {
        created_at: '2026-11-11T01:00:00Z',
        from_fact_ids: ['f_p1', 'f_p2'],
        context_fact_ids: ['f_r1', 'f_r2'],
        pinned_fact_ids: ['f_pin'],
      }),
    ],
    facts: [
      fact('f_p1', 'in_a', { kind: 'cred' }),
      fact('f_p2', 'in_a', { kind: 'loot' }),
      fact('f_r1', 'in_a'),
      fact('f_r2', 'in_a'),
      fact('f_pin', 'in_a'),
    ],
  }))
  const rows = model.edges.filter((row) => row.source === stepID('in_a') && row.target === stepID('in_b'))
  assert.equal(rows.length, 1, 'a pair of directions is one line, not one per fact')
  assert.deepEqual(rows[0].counts, { premise: 2, reference: 2, pin: 1 })
  assert.equal(rows[0].kind, 'premise', 'the premise relation owns the paint style when present')
  assert.match(rows[0].label ?? '', /2 前提/)
  assert.match(rows[0].label ?? '', /2 引用/)
  assert.match(rows[0].label ?? '', /1 固定/)
})

test('the relation stream and the direction row describe the same premise once', () => {
  const { model } = aggregateIntentGraph(snapshot({
    intents: [
      intent('in_a'),
      intent('in_b', { created_at: '2026-11-11T01:00:00Z', from_fact_ids: ['f_x'] }),
    ],
    facts: [fact('f_x', 'in_a', { kind: 'cred' })],
    edges: [{ source: 'fact:f_x', target: 'intent:in_b', kind: 'premise' }],
  }))
  const rows = model.edges.filter((row) => row.source === stepID('in_a') && row.target === stepID('in_b'))
  assert.equal(rows.length, 1)
  assert.deepEqual(rows[0].counts, { premise: 1, reference: 0, pin: 0 })
})

test('reference and pin relations from the ledger stream aggregate too', () => {
  const { model } = aggregateIntentGraph(snapshot({
    intents: [intent('in_a'), intent('in_b', { created_at: '2026-11-11T01:00:00Z' })],
    facts: [fact('f_ref', 'in_a'), fact('f_pin', 'in_a', { kind: 'artifact' })],
    edges: [
      { source: 'fact:f_ref', target: 'intent:in_b', kind: 'reference' },
      { source: 'fact:f_pin', target: 'intent:in_b', kind: 'pin' },
    ],
  }))
  const row = edge(model, stepID('in_a'), stepID('in_b'))!
  assert.deepEqual(row.counts, { premise: 0, reference: 1, pin: 1 })
  assert.equal(row.kind, 'pin', 'pin outranks reference when no premise exists')
})

test('facts without a producer direction get one counted pseudo node', () => {
  const { model, stats } = aggregateIntentGraph(snapshot({
    intents: [intent('in_b', { from_fact_ids: ['f_orphan'] })],
    facts: [
      fact('f_orphan', '', { kind: 'vuln' }),
      fact('f_other', '', { kind: 'note' }),
    ],
    edges: [{ source: 'fact:f_orphan', target: 'intent:in_b', kind: 'premise' }],
  }))
  const pseudo = model.byId.get(UNASSIGNED_ID)!
  assert.ok(pseudo, 'unproduced facts stay visible as one node, not as silent roots')
  assert.equal(pseudo.aggregate?.facts, 2)
  assert.equal(pseudo.aggregate?.findings, 1, 'the pseudo node still tells the reader a finding has no owner')
  assert.equal(stats.unassignedFacts, 2)
  const row = edge(model, UNASSIGNED_ID, stepID('in_b'))!
  assert.deepEqual(row.counts, { premise: 1, reference: 0, pin: 0 })
  assert.equal(row.blocked, false, 'a live unproduced fact is still a usable premise')
})

test('an aggregated prerequisite is blocked only when every underlying fact is withdrawn or missing', () => {
  const { model } = aggregateIntentGraph(snapshot({
    intents: [
      intent('in_live', { from_fact_ids: ['f_note'] }),
      intent('in_gone', { from_fact_ids: ['f_withdrawn'] }),
      intent('in_missing', { from_fact_ids: ['f_missing'] }),
      intent('in_mixed', { from_fact_ids: ['f_note', 'f_withdrawn'] }),
    ],
    facts: [
      fact('f_note', '', { kind: 'note' }),
      fact('f_withdrawn', '', { withdrawn: true }),
    ],
  }))
  const gate = (target: string) => edge(model, UNASSIGNED_ID, stepID(target))!
  assert.equal(gate('in_live').blocked, false)
  assert.equal(gate('in_gone').blocked, true)
  assert.equal(gate('in_missing').blocked, true)
  assert.equal(gate('in_mixed').blocked, false, 'one live premise keeps the aggregated edge usable')
})

test('a relation to a fact the snapshot does not carry is counted, not dropped', () => {
  const { model, stats } = aggregateIntentGraph(snapshot({
    intents: [intent('in_b', { from_fact_ids: ['f_missing'] })],
  }))
  assert.equal(stats.unassignedFacts, 1)
  const row = edge(model, UNASSIGNED_ID, stepID('in_b'))!
  assert.deepEqual(row.counts, { premise: 1, reference: 0, pin: 0 })
})

test('a met goal hangs off the direction that produced its evidence', () => {
  const { model } = aggregateIntentGraph(snapshot({
    intents: [intent('in_a')],
    facts: [fact('f_ev', 'in_a', { kind: 'loot' })],
    goals: [goal('g1', { met: true, evidence_id: 'ev_1' })],
    edges: [{ source: 'fact:f_ev', target: 'goal:g1', kind: 'supports' }],
  }))
  assert.ok(model.byId.get('g:g1'), 'a met goal is a real node')
  const goalEdge = edge(model, stepID('in_a'), 'g:g1')
  assert.ok(goalEdge, 'the goal hangs off its producing direction')
  assert.equal(goalEdge.layoutOnly, true, 'the completed-goal line is placement only')
})

test('an unmet goal stays out of the intent map', () => {
  const { model } = aggregateIntentGraph(snapshot({
    intents: [intent('in_a')],
    facts: [fact('f_ev', 'in_a')],
    goals: [goal('g_open', { met: false })],
    edges: [{ source: 'fact:f_ev', target: 'goal:g_open', kind: 'supports' }],
  }))
  assert.equal(model.byId.get('g:g_open'), undefined)
})

test('direction depth counts direction hops, not fact layers', () => {
  const { model, stats } = aggregateIntentGraph(snapshot({
    intents: [
      intent('in_a', { created_at: '2026-11-11T00:00:00Z' }),
      intent('in_b', { created_at: '2026-11-11T01:00:00Z', from_fact_ids: ['f_a'] }),
      intent('in_c', { created_at: '2026-11-11T02:00:00Z', from_fact_ids: ['f_b'] }),
    ],
    facts: [
      fact('f_a', 'in_a', { kind: 'cred' }),
      fact('f_b', 'in_b', { kind: 'loot' }),
    ],
  }))
  assert.equal(model.byId.get(stepID('in_a'))?.depth, 1)
  assert.equal(model.byId.get(stepID('in_b'))?.depth, 2)
  assert.equal(model.byId.get(stepID('in_c'))?.depth, 3)
  assert.equal(stats.maxDepth, 3)
  assert.ok(edge(model, 'p:project', stepID('in_a')))
})

test('the main line marks the deepest chain', () => {
  const { model, stats } = aggregateIntentGraph(snapshot({
    intents: [
      intent('in_a', { created_at: '2026-11-11T00:00:00Z' }),
      intent('in_b', { created_at: '2026-11-11T01:00:00Z', from_fact_ids: ['f_a'] }),
      intent('in_c', { created_at: '2026-11-11T02:00:00Z', from_fact_ids: ['f_b'] }),
      intent('in_side', { created_at: '2026-11-11T03:00:00Z', from_fact_ids: ['f_a'] }),
    ],
    facts: [
      fact('f_a', 'in_a', { kind: 'cred' }),
      fact('f_b', 'in_b', { kind: 'loot' }),
    ],
  }))
  assert.equal(model.byId.get(stepID('in_a'))?.mainLine, true)
  assert.equal(model.byId.get(stepID('in_c'))?.mainLine, true)
  assert.notEqual(model.byId.get(stepID('in_side'))?.mainLine, true, 'side branches are not the main line')
  assert.equal(edge(model, stepID('in_b'), stepID('in_c'))?.mainLine, true)
  assert.equal(stats.mainLine, 3)
})

test('status filtering and done-folding hide directions but count every hidden branch', () => {
  const tree = snapshot({
    intents: [
      intent('in_root', { status: 'done' }),
      intent('in_running', { status: 'running', from_fact_ids: ['f_root'] }),
      intent('in_done_child', { status: 'done', from_fact_ids: ['f_running'] }),
    ],
    facts: [
      fact('f_root', 'in_root', { kind: 'cred' }),
      fact('f_running', 'in_running', { kind: 'loot' }),
    ],
  })
  const onlyRunning = aggregateIntentGraph(tree, { statuses: ['running'] })
  assert.equal(onlyRunning.model.byId.get(stepID('in_root')), undefined)
  assert.equal(onlyRunning.model.byId.get(stepID('in_running'))?.aggregate?.folded, 1, 'the hidden done child becomes +1 支 under its visible parent')
  assert.equal(onlyRunning.stats.intentShown, 1)
  assert.equal(onlyRunning.stats.intentHidden, 2)

  const noDone = aggregateIntentGraph(tree, { foldDone: true })
  assert.equal(noDone.model.byId.get(stepID('in_done_child')), undefined)
  assert.ok(noDone.model.byId.get(stepID('in_running')), 'a running direction is not folded by 折叠已完成')
  assert.equal(noDone.model.byId.get(stepID('in_running'))?.aggregate?.folded, 1, 'the hidden done child lands on its running parent')
  assert.equal(noDone.stats.intentShown, 1)
  assert.equal(noDone.stats.intentHidden, 2)
  assert.equal(noDone.model.byId.get('p:project')?.aggregate?.folded, 1, 'a root direction folded away lands on the brief')

  const all = aggregateIntentGraph(tree)
  assert.equal(all.stats.intentShown, 3, 'no fold option = the complete structure')
  assert.equal(all.stats.intentHidden, 0)
})

test('only-with-findings keeps the branch that produced findings', () => {
  const { model, stats } = aggregateIntentGraph(snapshot({
    intents: [
      intent('in_notes'),
      intent('in_found'),
      intent('in_empty'),
    ],
    facts: [
      fact('f_n1', 'in_notes'),
      fact('f_vuln', 'in_found', { kind: 'vuln' }),
    ],
  }), { onlyFindings: true })
  assert.ok(model.byId.get(stepID('in_found')))
  assert.equal(model.byId.get(stepID('in_notes')), undefined)
  assert.equal(model.byId.get(stepID('in_empty')), undefined)
  assert.equal(stats.intentShown, 1)
  assert.equal(stats.intentHidden, 2)
})

test('an empty ledger draws only the project node', () => {
  const { model, stats } = aggregateIntentGraph(snapshot())
  assert.deepEqual(model.nodes.map((node) => node.type), ['project'])
  assert.equal(model.edges.length, 0)
  assert.equal(stats.intentTotal, 0)
  assert.equal(stats.nodes, 1)
  assert.equal(stats.facts, 0)
})

test('a single direction is a two-node map with its brief edge', () => {
  const { model } = aggregateIntentGraph(snapshot({
    intents: [intent('in_only')],
    facts: [fact('f_one', 'in_only')],
  }))
  assert.equal(model.nodes.length, 2)
  assert.equal(model.edges.length, 1)
  assert.equal(model.edges[0].source, 'p:project')
  assert.equal(model.edges[0].target, stepID('in_only'))
  assert.equal(model.edges[0].kind, 'premise')
})

test('note and finding counters agree with the exported kind rule', () => {
  assert.equal(isFinding({ kind: 'note' }), false)
  assert.equal(isFinding({ kind: 'host' }), false, 'host is context, not a finding')
  assert.equal(isFinding({ kind: 'access' }), true, 'access is an obtained capability')
  for (const kind of FINDING_FACT_KINDS) assert.equal(isFinding({ kind }), true)
})

test('the produced-fact index only maps directions the snapshot carries', () => {
  const index = intentFactIndex({
    facts: [fact('f_a', 'in_a'), fact('f_b', 'in_missing'), fact('f_c', '')],
    intents: [intent('in_a')],
  })
  assert.deepEqual([...(index.get('in_a') ?? [])].map((row) => row.id), ['f_a'])
  assert.equal(index.has('in_missing'), false)
})

test('聚合图运行中的意图保留来自项目的红色运行连线，其他意图不显示运行特效', () => {
  const { model } = aggregateIntentGraph(snapshot({
    intents: [intent('live', { status: 'running' }), intent('idle')],
  }))
  const active = model.edges.filter(runningEdge)
  assert.deepEqual(active.map(e => e.target), [stepID('live')])
  assert.equal(runningEdge({ ...active[0], blocked: true }), false)
})
