import { test } from 'node:test'
import assert from 'node:assert/strict'
import { groupRunHistory, participantsByIntent, runExecutor, runSelectionQuery, selectRunHistory } from '../src/lib/run-history.ts'
import type { Intent, Participant, Run } from '../src/lib/types.ts'

function run(id: string, seconds: number, fields: Partial<Run> = {}): Run {
  return {
    id, intent_id: 'intent-a', node: 'local', status: 'done', events: 0, declared_facts: 0,
    started_at: new Date(Date.UTC(2026, 10, 10, 0, 0, seconds)).toISOString(),
    ...fields,
  }
}

test('executor restarts and continuations share an intent history across sessions and models', () => {
  const old = run('old', 0, { session_id: 'session-old', generation: 1 })
  const latest = run('latest', 20, { session_id: 'session-new', generation: 2, model: 'new-model', continued_from: 'old' })
  const other = run('other', 10, { intent_id: 'intent-b' })
  const input = [old, latest, other]
  const groups = groupRunHistory(input)
  assert.deepEqual(groups.map(g => g.runs.map(r => r.id)), [['latest', 'old'], ['other']])
  assert.deepEqual(input.map(r => r.id), ['old', 'latest', 'other'])
})

test('commander restarts share one history despite synthetic intent ids; support roles stay separate', () => {
  const groups = groupRunHistory([
    run('commander-old', 0, { purpose: 'commander', intent_id: 'round-1' }),
    run('executor', 1),
    run('commander-new', 5, { purpose: 'commander', intent_id: 'round-2' }),
    run('verifier', 3, { purpose: 'verifier' }),
    run('report', 2, { purpose: 'report' }),
  ])
  assert.equal(groups.length, 4)
  assert.equal(groups[0].key, 'purpose:commander')
  assert.deepEqual(groups[0].runs.map(r => r.id), ['commander-new', 'commander-old'])
})

test('unattributed runs remain individually accessible', () => {
  assert.equal(groupRunHistory([
    run('a', 0, { intent_id: '' }), run('b', 1, { intent_id: '' }),
  ]).length, 2)
})

test('running groups move above newer finished groups without changing their histories or selection', () => {
  // Recent completions used to bury live executors. A support role may also
  // have a live run alongside a newer completed attempt.
  const previous = [run('executor', 10), run('other', 30, { intent_id: 'intent-b' })]
  const selected = groupRunHistory(previous)[0].key
  const groups = groupRunHistory([
    ...previous,
    run('executor-live', 15, { status: 'running' }),
    run('report-live', 5, { purpose: 'report', status: 'running' }),
    run('report-finished', 20, { purpose: 'report' }),
    run('old-finished', 1, { intent_id: 'intent-c' }),
  ])
  assert.deepEqual(groups.map(group => group.key), ['purpose:report', 'intent:intent-a', 'intent:intent-b', 'intent:intent-c'])
  assert.deepEqual(groups[0].runs.map(attempt => attempt.id), ['report-finished', 'report-live'])
  assert.equal(selectRunHistory(groups, null, selected).run?.id, 'other')
})

test('group selection follows the latest on refresh while explicit historical links stay pinned', () => {
  const initial = groupRunHistory([run('old', 0)])
  const refreshed = groupRunHistory([run('old', 0), run('new', 10)])
  const key = initial[0].key
  assert.equal(selectRunHistory(initial, null, null).run?.id, 'old')
  assert.equal(selectRunHistory(refreshed, null, key).run?.id, 'new')
  const pinned = selectRunHistory(refreshed, 'old', 'purpose:commander')
  assert.equal(pinned.run?.id, 'old')
  assert.equal(pinned.group?.key, key)
  const withAnotherExecutor = groupRunHistory([run('old', 0), run('new', 10), run('other', 20, { intent_id: 'intent-b' })])
  assert.equal(selectRunHistory(withAnotherExecutor, null, key).run?.id, 'new')
})

test('missing explicit links never silently display an unrelated run', () => {
  const groups = groupRunHistory([run('a', 0)])
  assert.equal(selectRunHistory(groups, 'missing', null).run, null)
  assert.equal(selectRunHistory(groups, null, 'intent:missing').run, null)
  assert.equal(selectRunHistory([], null, null).run, null)
})

test('failure order uses recorded finish time across timestamp offsets', () => {
  // A long run can fail after a later-started run, and offsets make raw string
  // ordering unreliable for choosing the most recent failure.
  const groups = groupRunHistory([
    run('later-start', 20, { status: 'failed', ended_at: '2026-11-10T08:01:00+08:00' }),
    run('last-failed', 0, { status: 'failed', ended_at: '2026-11-10T00:02:00Z', intent_id: 'intent-b' }),
  ], row => row.ended_at || row.started_at)
  assert.equal(selectRunHistory(groups, null, null).run?.id, 'last-failed')
})

const people: Participant[] = [
  { id: 'commander', kind: 'commander', title: '指挥官', contactable: true },
  { id: 'pt_in_a484fc1d', kind: 'intent', intent_id: 'in_a484fc1d', title: '侦察与资产测绘：portal.example', contactable: false },
]

const intent: Intent = {
  id: 'in_a484fc1d',
  title: '侦察与资产测绘：portal.example',
  description: '',
  status: 'done',
  attempts: 1,
  created_at: '2026-11-11T00:00:00Z',
  updated_at: '2026-11-11T00:00:00Z',
}

test('the runs list names the executor the commander dispatched to, with participant and session ids', () => {
  const executor = runExecutor(
    run('r_fad3362e', 0, { intent_id: 'in_a484fc1d', session_id: '9da4e9bb76501b6b364c7345664e6c5a' }),
    intent,
    participantsByIntent(people),
  )
  assert.equal(executor.kind, 'executor')
  assert.equal(executor.label, '侦察与资产测绘：portal.example')
  assert.equal(executor.participantID, 'pt_in_a484fc1d')
  assert.equal(executor.sessionID, '9da4e9bb76501b6b364c7345664e6c5a')
  assert.equal(executor.detail, '执行者 pt_in_a484fc1d · 会话 9da4e9bb76…')
  // Participants may load after runs: the executor id is still derivable from
  // the intent id, and the missing title falls back honestly.
  const early = runExecutor(run('r2', 0, { intent_id: 'in_a484fc1d', session_id: '' }), undefined, new Map())
  assert.equal(early.participantID, 'pt_in_a484fc1d')
  assert.equal(early.label, 'in_a484fc1d')
  assert.equal(early.detail, '执行者 pt_in_a484fc1d')
})

test('commander and support runs are named by role, not by a synthetic intent', () => {
  const commander = runExecutor(
    run('r_cmd', 0, { purpose: 'commander', intent_id: '', session_id: '194adc7aca2b87015f6d4c5c472b242e' }),
    undefined,
    new Map(),
  )
  assert.equal(commander.kind, 'commander')
  assert.equal(commander.label, '指挥官会话')
  assert.equal(commander.detail, '会话 194adc7aca…')
  const verifier = runExecutor(run('r_v', 0, { purpose: 'verifier' }), undefined, new Map())
  assert.equal(verifier.kind, 'verifier')
  assert.equal(verifier.participantID, '')
  assert.equal(verifier.detail, '复核运行')
})

test('participants are indexed by the intent they execute', () => {
  const byIntent = participantsByIntent(people)
  assert.equal(byIntent.get('in_a484fc1d')?.id, 'pt_in_a484fc1d')
  assert.equal(byIntent.size, 1, 'the commander has no intent and is not an executor entry')
})

// A leftover session overrode a newly chosen group. Preserve independent filters.
test('switching groups clears the previous deep link', () => {
  const query = runSelectionQuery('?view=runs&run_status=failed&run=a&session=s&call=c', { group: 'b/2' })
  assert.deepEqual(Object.fromEntries(new URLSearchParams(query)), {
    view: 'runs', run_status: 'failed', run_group: 'b/2',
  })
})

// Consuming a call used to drop the historical selection on the next render.
test('consuming a session call pins the exact historical run', () => {
  const query = runSelectionQuery('?session=s&call=c&run_group=g', { run: 'old' })
  assert.equal(query, 'run=old')
  const groups = groupRunHistory([run('latest', 20), run('old', 0)])
  assert.equal(selectRunHistory(groups, new URLSearchParams(query).get('run'), null).run?.id, 'old')
})

// Session links must not fall through to the newest attempt when the session is missing.
test('session history resolves an older attempt or shows no selection', () => {
  const groups = groupRunHistory([run('latest', 20), run('old', 0, { session_id: 's' })])
  assert.equal(selectRunHistory(groups, null, null, 's').run?.id, 'old')
  assert.equal(selectRunHistory(groups, null, null, 'missing').run, null)
  assert.equal(selectRunHistory(groups, 'latest', null, 's').run?.id, 'latest')
})

test('a secondary participant for the same intent cannot replace the stable executor address', () => {
  // Imported participant lists can contain more than one address for an intent.
  // Both response orders must show the same worker as the executor roster.
  const owner = people[1]
  const alias = { ...owner, id: 'other' }
  for (const rows of [[owner, alias], [alias, owner]]) {
    assert.equal(participantsByIntent(rows).get(intent.id)?.id, owner.id)
  }
})
