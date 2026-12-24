import { test } from 'node:test'
import assert from 'node:assert/strict'
import { premiseBlockers, summarizeIntentFacts } from '../src/lib/intent-detail.ts'
import type { Fact } from '../src/lib/types.ts'

function fact(id: string, over: Partial<Fact> = {}): Fact {
  return {
    id,
    intent_id: 'in_access',
    kind: 'host',
    title: `FACT_${id}`,
    summary: '',
    declared_confidence: 'observed',
    created_at: '2026-11-20T09:30:00+08:00',
    ...over,
  }
}

test('counts follow the recorded states and sum only their own evidence', () => {
  const s = summarizeIntentFacts([
    fact('f_ok', { evidence_ids: ['e_1', 'e_2'], claim_version: 3 }),
    fact('f_new', { evidence_ids: ['e_3'] }),
    fact('f_gone', { withdrawn: true, evidence_ids: [] }),
  ])
  assert.equal(s.total, 3)
  assert.equal(s.listed, 3)
  assert.equal(s.active, 2)
  assert.equal(s.withdrawn, 1)
  assert.equal(s.evidence, 3)
  assert.equal(s.truncated, false)
  assert.equal(s.rows[0].withdrawn, false)
  assert.equal(s.rows[2].withdrawn, true)
  assert.equal(s.rows[0].version, 3)
})

test('a hard premise keeps its premise role even when the direction declared it', () => {
  const s = summarizeIntentFacts(
    [fact('f_p'), fact('f_d')],
    { premiseIDs: ['f_p'] },
  )
  assert.deepEqual(s.rows.map((row) => row.role), ['premise', 'declared'])
  assert.equal(s.premises, 1)
})

test('the page keeps the server order instead of ranking facts itself', () => {
  const s = summarizeIntentFacts([fact('f_z'), fact('f_a'), fact('f_m')])
  assert.deepEqual(s.rows.map((row) => row.id), ['f_z', 'f_a', 'f_m'])
})

test('a premise missing from the response is reported missing, not assumed standing', () => {
  const s = summarizeIntentFacts([fact('f_p')], {
    premiseIDs: ['f_p', 'f_absent', 'f_absent'],
    total: 9,
  })
  assert.equal(s.premises, 1)
  assert.deepEqual(s.missingPremises, ['f_absent'])
  assert.equal(s.active, 1)
  assert.equal(s.withdrawn, 0)
  assert.equal(s.total, 9)
  assert.equal(s.listed, 1)
  assert.equal(s.truncated, true)
})

test('an empty direction lists nothing and claims nothing', () => {
  const s = summarizeIntentFacts([], { premiseIDs: ['f_only_premise'] })
  assert.deepEqual(s.rows, [])
  assert.deepEqual(s.missingPremises, ['f_only_premise'])
  assert.equal(s.total, 0)
  assert.equal(s.evidence, 0)
})

test('premise blockers keep the backend reason and the openable id apart', () => {
  assert.deepEqual(
    premiseBlockers({
      id: 's_1',
      title: 't',
      ready: false,
      blocked_on: ['f_a（已撤回）', 'f_a（已撤回）', 'f_gone（不存在）', ''],
      premise_changed: ['f_b', 'f_b'],
    }),
    {
      blocked: [{ id: 'f_a', reason: '已撤回' }, { id: 'f_gone', reason: '不存在' }],
      changed: ['f_b'],
    },
  )
  assert.deepEqual(premiseBlockers({ id: 's_2', title: 't', ready: true }), { blocked: [], changed: [] })
  assert.deepEqual(premiseBlockers(undefined), { blocked: [], changed: [] })
  assert.deepEqual(premiseBlockers({ id: 's_3', title: 't', ready: false, blocked_on: ['f_plain'] }).blocked, [
    { id: 'f_plain', reason: '' },
  ])
})
