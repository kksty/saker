import { test } from 'node:test'
import assert from 'node:assert/strict'
import { discussionFeed, discussionRun, groupThreads, sectionFor, threadRuns } from '../src/lib/workbench.ts'
import type { Event, Intent, Run } from '../src/lib/types.ts'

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

test('discussion follows only its own running instance and falls back to its newest finished run', () => {
  const runs = [
    { id: 'review', intent_id: 'in_a', purpose: 'verifier', status: 'running', started_at: '2026-01-06' },
    { id: 'foreign', intent_id: 'in_aa', status: 'running', started_at: '2026-01-05' },
    { id: 'finished', intent_id: 'in_a', status: 'done', started_at: '2026-01-04' },
    { id: 'current', intent_id: 'in_a', status: 'running', started_at: '2026-01-03' },
    { id: 'c', purpose: 'commander', status: 'running', started_at: '2026-01-02' },
  ] as Run[]
  assert.equal(discussionRun(runs, 'in_a')?.id, 'current')
  assert.equal(discussionRun(runs.slice(0, 3), 'in_a')?.id, 'finished')
  assert.equal(discussionRun(runs, 'commander')?.id, 'c')
})

test('discussion merges assistant updates and reasoning with messages, pairs only same-turn tool results, and keeps prompts out', () => {
  const events = [
    { kind: 'prompt', text: 'private' },
    { kind: 'message', role: 'system', text: 'private' },
    { kind: 'reasoning', at: '2026-01-01', role: 'assistant', text: '先核对证据' },
    { kind: 'message', role: 'assistant', at: '2026-01-01', text: '进度说明' },
    { kind: 'tool_call', call_id: 'a', at: '2026-01-02' },
    { kind: 'tool_result', call_id: 'a', at: '2026-01-04', ok: false },
    { kind: 'turn_started', at: '2026-01-05' },
    { kind: 'tool_result', call_id: 'a', at: '2026-01-06' },
  ] as Event[]
  const messages = [{ key: 'm', message: { created_at: '2026-01-03' } }] as Parameters<typeof discussionFeed>[0]
  const rows = discussionFeed(messages, 'one', events)
  assert.deepEqual(rows.map(row => 'view' in row ? row.view.key : row.event.kind),
    ['reasoning', 'message', 'm', 'tool_call', 'turn_started', 'tool_result'])
  assert.ok('result' in rows[3] && rows[3].result?.ok === false)
  assert.notEqual(rows[0].key, discussionFeed([], 'two', events)[0].key)
})
