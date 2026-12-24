import { test } from 'node:test'
import assert from 'node:assert/strict'
import type { GraphRead } from '../src/lib/api.ts'
import type { Fact, Goal, Intent } from '../src/lib/types.ts'
import {
  graphHasRoot,
  graphNodeCount,
  graphPageKey,
  graphSelectionRoot,
  mergeGraphPages,
} from '../src/lib/graph-pages.ts'

function fact(id: string, over: Partial<Fact> = {}): Fact {
  return {
    id,
    intent_id: 'in_1',
    kind: 'note',
    title: id,
    summary: '',
    declared_confidence: 'observed',
    created_at: '2026-11-11T00:00:00Z',
    ...over,
  }
}

function intent(id: string): Intent {
  return {
    id,
    title: id,
    description: '',
    status: 'running',
    attempts: 1,
    created_at: '2026-11-11T00:00:00Z',
    updated_at: '2026-11-11T00:00:00Z',
  }
}

function goal(id: string): Goal {
  return {
    id,
    statement: id,
    met: true,
    created_at: '2026-11-11T00:00:00Z',
  }
}

function page(over: Partial<GraphRead> = {}): GraphRead {
  return {
    facts: [],
    intents: [],
    goals: [],
    edges: [],
    boundary: [],
    has_more: false,
    total: 0,
    snapshot_version: { epoch: 'epoch-1', seq: 7 },
    ...over,
  }
}

test('mergeGraphPages merges the four streams by identity and lets the later page win', () => {
  const a = page({
    facts: [fact('f1', { title: 'old' }), fact('f2')],
    intents: [intent('in_1')],
    goals: [goal('g_1')],
    edges: [{ source: 'f:f1', target: 's:in_1', kind: 'reference' }],
    boundary: [{ id: 'fact:gone', state: 'missing' }],
    details: [{ id: 'fact:f1', query: 'q', omitted: ['doc'] }],
    fact_meta: [
      { id: 'f1', needs_review: false, reviewed_claim_version: 0, evidence_count: 0, ref_count: 0 },
    ],
    next_cursor: 'c1',
    has_more: true,
    total: 2,
  })
  const b = page({
    facts: [fact('f1', { title: 'new' }), fact('f3')],
    intents: [intent('in_1'), intent('in_2')],
    goals: [],
    edges: [
      { source: 'f:f1', target: 's:in_1', kind: 'pin' },
      { source: 'f:f1', target: 's:in_1', kind: 'reference' },
    ],
    boundary: [{ id: 'fact:gone', state: 'rejected' }],
    details: [{ id: 'fact:f3', query: 'q3', omitted: [] }],
    fact_meta: [
      { id: 'f1', needs_review: true, reviewed_claim_version: 3, evidence_count: 2, ref_count: 1 },
    ],
    next_cursor: 'c2',
    has_more: false,
    total: 3,
    snapshot_version: { epoch: 'epoch-1', seq: 7 },
  })
  const merged = mergeGraphPages(a, b)

  assert.deepEqual(merged.facts.map((f) => f.id), ['f1', 'f2', 'f3'])
  assert.equal(merged.facts[0].title, 'new', 'the later page refreshes a row')
  assert.deepEqual(merged.intents.map((i) => i.id), ['in_1', 'in_2'])
  assert.deepEqual(merged.goals.map((g) => g.id), ['g_1'])
  assert.deepEqual(
    merged.edges.map((e) => e.kind).sort(),
    ['pin', 'reference'],
    'edges dedupe by source/target/kind',
  )
  assert.equal(merged.edges.find((e) => e.kind === 'reference')?.source, 'f:f1')
  assert.deepEqual(merged.boundary, [{ id: 'fact:gone', state: 'rejected' }])
  assert.deepEqual(merged.details?.map((d) => d.id), ['fact:f1', 'fact:f3'])
  assert.deepEqual(merged.fact_meta, [
    { id: 'f1', needs_review: true, reviewed_claim_version: 3, evidence_count: 2, ref_count: 1 },
  ])
  assert.equal(merged.has_more, false)
  assert.equal(merged.next_cursor, 'c2')
  assert.equal(merged.total, 3)
  assert.equal(graphPageKey(merged), 'epoch-1:7')
  assert.equal(graphNodeCount(merged), 6)
  assert.equal(a.facts[0].title, 'old')
  assert.equal(a.edges.length, 1)
})

test('mergeGraphPages keeps totals the later page omitted (older server)', () => {
  const a = page({ intents_total: 9, facts_total: 40, goals_total: 2, edges_total: 50, boundary_total: 3 })
  const b = page({ intents_total: 9, facts_total: undefined })
  const merged = mergeGraphPages(a, b)
  assert.equal(merged.intents_total, 9)
  assert.equal(merged.facts_total, 40)
  assert.equal(merged.goals_total, 2)
  assert.equal(merged.edges_total, 50)
  assert.equal(merged.boundary_total, 3)
})

test('graphPageKey identifies one fixed snapshot', () => {
  assert.equal(graphPageKey(page()), 'epoch-1:7')
  assert.notEqual(
    graphPageKey(page()),
    graphPageKey(page({ snapshot_version: { epoch: 'epoch-2', seq: 7 } })),
  )
})

test('graphHasRoot locates the deep-link target without guessing', () => {
  const p = page({
    facts: [fact('f1')],
    intents: [intent('in_1')],
    goals: [goal('g_1')],
    boundary: [{ id: 'fact:old', state: 'missing' }],
  })
  assert.equal(graphHasRoot(p, 'fact:f1'), true)
  assert.equal(graphHasRoot(p, 'intent:in_1'), true)
  assert.equal(graphHasRoot(p, 'goal:g_1'), true)
  assert.equal(graphHasRoot(p, 'fact:old'), true, 'a boundary root is still a root')
  assert.equal(graphHasRoot(p, 'fact:f2'), false)
  assert.equal(graphHasRoot(p, ''), false)
  assert.equal(graphHasRoot(p, 'f:1'), false, 'wire roots are not node ids')
})

test('a graph selection only re-roots the snapshot for a node id', () => {
  assert.equal(graphSelectionRoot('f:f_1'), 'fact:f_1')
  assert.equal(graphSelectionRoot('s:in_1'), 'intent:in_1')
  assert.equal(graphSelectionRoot('g:g_1'), '')
  assert.equal(graphSelectionRoot(null), '')
  assert.equal(graphSelectionRoot(''), '')
  assert.equal(graphSelectionRoot('f:f_1->s:in_1:premise:in_1'), '')
  assert.equal(graphSelectionRoot('s:in_1->f:f_1:intent:in_1'), '')
  assert.equal(graphSelectionRoot('f:f_1->f:f_2:reference:'), '')
})
