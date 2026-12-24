import { test } from 'node:test'
import assert from 'node:assert/strict'
import {
  buildGraph,
  edgeKindLabel,
  ghostID,
  intentOrigin,
  originLabel,
  stepID,
} from '../src/graph/model.ts'
import type { GraphNode } from '../src/graph/model.ts'
import { originMarker } from '../src/graph/render.ts'
import { ForceSim } from '../src/graph/sim.ts'
import type { Intent, Run } from '../src/lib/types.ts'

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

function run(over: Partial<Run> = {}): Run {
  return {
    id: 'r_task',
    intent_id: 'in_task',
    node: 'local',
    status: 'done',
    started_at: '2026-11-11T00:00:00Z',
    events: 0,
    declared_facts: 0,
    ...over,
  }
}

function laidOut(model: ReturnType<typeof buildGraph>): string {
  return JSON.stringify(model.nodes.map((n) => [n.id, n.depth, n.degree]))
}

test('intentOrigin reads only created_by and never guesses a fourth role', () => {
  assert.equal(intentOrigin(intent({ created_by_participant_id: 'commander' })), 'commander')
  assert.equal(intentOrigin(intent({ created_by_participant_id: 'operator' })), 'operator')
  assert.equal(intentOrigin(intent({ created_by_participant_id: 'pt_in_abc123' })), 'executor')
  assert.equal(intentOrigin(intent({})), 'unknown')
  assert.equal(intentOrigin(intent({ created_by_participant_id: '' })), 'unknown')
  assert.equal(intentOrigin(intent({ created_by_participant_id: '   ' })), 'unknown')
  assert.equal(intentOrigin(intent({ created_by_participant_id: 'pt_' })), 'unknown')
  assert.equal(intentOrigin(intent({ created_by_participant_id: 'someone' })), 'unknown')
  assert.equal(originLabel('commander'), '指挥官')
  assert.equal(originLabel('operator'), '操作员')
  assert.equal(originLabel('executor'), '执行者')
  assert.equal(originLabel('unknown'), '未记录')
  assert.equal(originLabel(undefined), '未记录')
})

test('the second channel is shape, and unknown/legacy draws nothing', () => {
  assert.equal(originMarker('commander'), 'diamond')
  assert.equal(originMarker('executor'), 'circle')
  assert.equal(originMarker('operator'), 'double-ring')
  assert.equal(originMarker('unknown'), null)
  assert.equal(originMarker(undefined), null)
})


function originEdges(model: ReturnType<typeof buildGraph>) {
  return model.edges.filter((e) => e.kind === 'origin')
}





test('helper aggregates come from the latest executor run that actually called one', () => {
  const runs = [
    run({
      id: 'r_old',
      intent_id: 'in_task',
      started_at: '2026-11-11T00:00:00Z',
      native_subagent_calls: 2,
      native_subagent_active: 0,
      native_subagent_duration_ms: 1500,
    }),
    run({ id: 'r_new_empty', intent_id: 'in_task', started_at: '2026-11-12T00:00:00Z' }),
    run({
      id: 'r_verifier',
      intent_id: 'in_task',
      purpose: 'verifier',
      started_at: '2026-11-13T00:00:00Z',
      native_subagent_calls: 9,
      native_subagent_active: 9,
      native_subagent_duration_ms: 9000,
    }),
  ]
  const graph = buildGraph([], [intent()], [], undefined, runs)
  const step = graph.byId.get(stepID('in_task'))!
  assert.deepEqual(step.helpers, { calls: 2, active: 0, durationMs: 1500 })
  assert.deepEqual(graph.byId.get(ghostID('in_task'))!.helpers, step.helpers)

  const live = buildGraph(
    [],
    [intent()],
    [],
    undefined,
    [
      ...runs,
      run({
        id: 'r_live',
        intent_id: 'in_task',
        started_at: '2026-11-14T00:00:00Z',
        native_subagent_calls: 3,
        native_subagent_active: 1,
        native_subagent_duration_ms: 400,
      }),
    ],
  )
  assert.deepEqual(live.byId.get(stepID('in_task'))!.helpers, { calls: 3, active: 1, durationMs: 400 })
})

test('observed child state drives the pulse even when the legacy counter is zero', () => {
  const graph = buildGraph(
    [],
    [intent()],
    [],
    undefined,
    [
      run({
        id: 'r_live_state',
        intent_id: 'in_task',
        started_at: '2026-11-15T00:00:00Z',
        native_subagent_calls: 2,
        native_subagent_active: 0,
        session_activity: 'active',
        native_subagent_duration_ms: 300,
      }),
      run({
        id: 'r_old_state',
        intent_id: 'in_task',
        started_at: '2026-11-10T00:00:00Z',
        native_subagent_calls: 5,
        native_subagent_active: 5,
        session_activity: 'ended',
      }),
    ],
  )
  assert.deepEqual(graph.byId.get(stepID('in_task'))!.helpers, { calls: 2, active: 1, durationMs: 300 })
})

test('no helper record means no field at all — nothing is invented', () => {
  const graph = buildGraph(
    [],
    [intent()],
    [],
    undefined,
    [
      run({ id: 'r_plain', intent_id: 'in_task' }),
      run({ id: 'r_verifier', intent_id: 'in_task', purpose: 'verifier', native_subagent_calls: 4 }),
    ],
  )
  for (const node of graph.nodes as GraphNode[]) {
    assert.equal(node.helpers, undefined, `${node.id} must not carry an empty helper block`)
  }
  assert.equal(JSON.stringify(graph.nodes).includes('helpers'), false)
})
