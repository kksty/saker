import assert from 'node:assert/strict'
import { test } from 'node:test'
import { appendContextSample, contextHeat } from '../src/lib/context-history.ts'
import type { BoardResponse, WorkerView } from '../src/lib/types.ts'
import { EMPTY_SLOTS, reconcileWorkers, scenePulses, sceneWorkers } from '../wall/data/scene.ts'
import { latestFinishedRun } from '../wall/data/typer.ts'
import { executorRows, type Executor } from '../wall/data/adapt.ts'

function worker(id: string, running = false): WorkerView {
  return { intent_id: id, participant_id: `pt_${id}`, title: id, created_at: '', status: running ? 'running' : 'pending', running, can_kill: false }
}

test('a reorder keeps current workers at their desks and admits a newly running worker into a freed slot', () => {
  const workers = Array.from({ length: 13 }, (_, i) => worker(String(i)))
  const initial = reconcileWorkers(EMPTY_SLOTS, workers)
  const updated = reconcileWorkers(initial, [worker('12', true), worker('1', true), ...workers.filter((w) => !['12', '1'].includes(w.intent_id))])
  assert.deepEqual(updated, [...initial.slice(0, 11), '12'])
  assert.deepEqual(reconcileWorkers(updated, [workers[1]]), [null, '1', ...Array(10).fill(null)])
})

test('context heat records same-run growth, ages out old readings and blanks inactive workers', () => {
  const at = (second: number, context_tokens: number, run = 'run1') => ({
    generated_at: new Date(second * 1000).toISOString(),
    running_intents: [{ id: 'intent', pulse: { context_tokens, run } }],
  }) as BoardResponse
  let samples = appendContextSample([], undefined, at(1, 500))
  samples = appendContextSample(samples, at(1, 500), at(6, 580))
  samples = appendContextSample(samples, at(6, 580), at(11, 5))
  samples = appendContextSample(samples, at(11, 5), at(16, 1500, 'run2'))
  assert.deepEqual(contextHeat(samples, 'run1', 16000), [0, 0, 0, 80, 0, 0])
  assert.deepEqual(contextHeat(samples, 'run2', 16000), [0, 0, 0, 0, 0, 0])
  assert.deepEqual(contextHeat(samples, undefined, 16000), [0, 0, 0, 0, 0, 0])
  assert.deepEqual(contextHeat(samples, 'run1', 36000), [0, 0, 0, 0, 0, 0])
})

test('the worker roster and scene omit context from a different run of the same intent', () => {
  const current = { ...worker('intent', true), run_id: 'new' }
  const stale = { running_intents: [{ id: 'intent', pulse: {
    run: 'old', context_tokens: 32000, context_window: 64000, last_kind: 'old event',
  } }] } as BoardResponse
  const slot = sceneWorkers(stale, [current], ['intent'])[0]
  assert.deepEqual([slot?.pulse, slot?.tokens, slot?.ratio], [undefined, undefined, null])
  const row = executorRows(stale, [current]).rows[1] as Executor
  assert.deepEqual([row.ratio, row.stage], [0, '运行中'])

  const fresh = { ...stale, running_intents: [{ id: 'intent', pulse: {
    ...stale.running_intents[0].pulse!, run: 'new',
  } }] } as BoardResponse
  assert.equal(sceneWorkers(fresh, [current], ['intent'])[0]?.ratio, 0.5)
  assert.equal((executorRows(fresh, [current]).rows[1] as Executor).ratio, 0.5)
})

test('a theme mount never replays history and a later stop drives a pulse', () => {
  const history = [{ n: 1, verb: '落账' as const, text: 'old' }]
  const stop = { n: 2, verb: '停止' as const, text: 'same title', intentID: 'intent' }
  assert.deepEqual(scenePulses([...history, stop], 1), [stop])
  assert.deepEqual(scenePulses([...history, stop], 2), [])
})

test('the latest historical run is selected by settlement, ignoring runs without an end', () => {
  const runs = [
    { id: 'live' },
    { id: 'newer-start', ended_at: '2026-12-10T03:00:00Z' },
    { id: 'latest-end', ended_at: '2026-12-10T03:15:00+00:00' },
  ]
  assert.equal(latestFinishedRun(runs), 'latest-end')
  assert.equal(latestFinishedRun([runs[0]]), undefined)
})
