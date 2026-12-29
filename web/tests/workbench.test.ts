import { test } from 'node:test'
import assert from 'node:assert/strict'
import { groupThreads, sectionFor, threadRuns } from '../src/lib/workbench.ts'
import type { Intent, Run } from '../src/lib/types.ts'

test('a pinned intent has one row across multiple runs and filters by title or ID', () => {
  const intents = [
    { id: 'in_a', title: '文档', status: 'running', updated_at: '2026-04-01' },
    { id: 'in_b', title: '记录', status: 'running', updated_at: '2026-04-02' },
    { id: 'in_c', title: '文档', status: 'parked', updated_at: '2026-04-03' },
  ] as Intent[]
  assert.deepEqual(groupThreads(intents, ['in_c'], '').map(g => [g.key, g.rows.map(row => row.id)]),
    [['favorites', ['in_c']], ['running', ['in_b', 'in_a']]])
  assert.deepEqual(groupThreads(intents, [], ' IN_B ').flatMap(g => g.rows), [intents[1]])
  assert.deepEqual(groupThreads(intents, [], '文档').flatMap(g => g.rows), [intents[0], intents[2]])
})

test('run selection uses exact ownership even for shared sessions and similarly named intents', () => {
  const runs = [
    { id: 'a', intent_id: 'in_a', started_at: '2026-01-01', session_id: 'same' },
    { id: 'b', intent_id: 'in_a', started_at: '2026-01-02', session_id: 'same' },
    { id: 'c', intent_id: 'in_aa', started_at: '2026-01-03' },
    { id: 'd', purpose: 'commander', started_at: '2026-01-04' },
  ] as Run[]
  assert.deepEqual(threadRuns(runs, 'in_a').map(r => r.id), ['b', 'a'])
  assert.deepEqual(threadRuns(runs, 'commander').map(r => r.id), ['d'])
  assert.deepEqual(threadRuns(runs, 'missing'), [])
})

test('a stale intent-only section never opens ledger rows for the commander', () => {
  assert.equal(sectionFor('facts', true), 'chat')
  assert.equal(sectionFor('history', true), 'history')
  assert.equal(sectionFor('notes', false), 'notes')
  assert.equal(sectionFor('constructor', false), 'chat')
})
