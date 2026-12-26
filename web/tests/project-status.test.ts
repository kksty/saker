import { test } from 'node:test'
import assert from 'node:assert/strict'
import { pendingCount, projectStatusSummary } from '../src/lib/project-status.ts'
import type { BoardResponse } from '../src/lib/types.ts'

test('missing counts cannot describe an empty queue', () => {
  const partial = board()
  Reflect.deleteProperty(partial.project_actions!.facts, 'pending_directions')
  partial.runs.running = 0
  const summary = projectStatusSummary(partial)
  assert.equal(summary?.directionsPending, undefined)
  assert.match(summary!.nextStep, /未上报/)
  assert.equal(pendingCount(0), 0)
  assert.equal(pendingCount(3, 1), 2)
  assert.equal(pendingCount(1, 2), 0)
  assert.equal(pendingCount(3, NaN), undefined)
})

function board(over: Partial<BoardResponse> = {}): BoardResponse {
  return {
    generated_at: '2026-11-20T09:30:00+08:00',
    case: 'fixture',
    project_actions: {
      state: { paused: false, kind: 'running' },
      facts: { goals_total: 2, goals_met: 1, pending_directions: over.intents?.pending ?? 0 },
      actions: [],
    },
    intents: { total: 4, running: 1, waiting: 0, done: 3, pending: 0, stopped: 0, parked: 0 },
    facts: { total: 6, withdrawn: 1, by_kind: {}, by_origin: {}, with_evidence: 5, notes: 1 },
    evidence: 4,
    runs: { total: 4, running: 1, done: 3, failed: 0, canceled: 0 },
    goals: { total: 2, met: 1, open: [] },
    decider: { enabled: true, paused: false, rounds: 3, tokens_total: 3200 },
    playbooks: { confirmed: 0, candidates: 0, retired: 0, archived: 0 },
    redispatch: { total: 0 },
    open_intents: [],
    running_intents: [],
    waiting_intents: [],
    recent_findings: [],
    frontier: [],
    handoff_warnings: [],
    ...over,
  } as BoardResponse
}

test('only the project action state supplies the pause and its reason', () => {
  const input = board()
  input.project_actions!.state = { paused: true, kind: 'manual_pause', reason: '操作员暂停' }
  const s = projectStatusSummary(input)!
  assert.equal(s.paused, true)
  assert.equal(s.reason, '操作员暂停')
  assert.match(s.nextStep, /操作员暂停/)
  input.decider.paused = true
  input.project_actions!.state = { paused: false, kind: 'running' }
  assert.equal(projectStatusSummary(input)!.paused, false)
  delete input.project_actions
  assert.equal(projectStatusSummary(input)!.paused, undefined)
  assert.match(projectStatusSummary(input)!.nextStep, /未收到项目状态/)
})

test('a failed run outranks queued directions in the next-step line', () => {
  const s = projectStatusSummary(
    board({
      runs: { total: 4, running: 0, done: 3, failed: 2, canceled: 0 },
      intents: { total: 4, running: 0, waiting: 0, done: 3, pending: 2, stopped: 0, parked: 0 },
    }),
  )!
  assert.equal(s.failedRuns, 2)
  assert.match(s.nextStep, /2 个失败运行/)
})

test('blocked directions are counted from the frontier, not from the intent total', () => {
  const s = projectStatusSummary(
    board({
      intents: { total: 4, running: 0, waiting: 0, done: 3, pending: 2, stopped: 0, parked: 0 },
      frontier: [
        { id: 's_1', title: '可派', ready: true },
        { id: 's_2', title: '被挡', ready: false, blocked_on: ['f_2'] },
      ],
    }),
  )!
  assert.equal(s.directionsBlocked, 1)
  assert.equal(s.directionsPending, 2)
  assert.match(s.nextStep, /1 个意图的前提需要核对/)
})

test('the contract already excludes parked directions from the working pending count', () => {
  const s = projectStatusSummary(
    board({
      project_actions: {
        state: { paused: false, kind: 'running' },
        facts: {
          has_ledger: true,
          goals_total: 1,
          goals_met: 0,
          goals_open: 1,
          goals_active: 1,
          pending_directions: 1,
          stopped_directions: 0,
          parked_directions: 2,
          running_directions: 0,
        },
        actions: [],
      },
      frontier: [
        { id: 's_live', title: '未停放', status: 'pending', ready: true },
      ],
    }),
  )!
  assert.equal(s.directionsPending, 1, 'starting to subtract parked_directions again would report 0')
  assert.equal(s.directionsBlocked, 0)
})

test('a completed idle project with parked directions is not described as having queued directions', () => {
  const s = projectStatusSummary(
    board({
      runs: { total: 1, running: 0, done: 1, failed: 0, canceled: 0 },
      project_actions: {
        state: { paused: false, kind: 'running' },
        facts: {
          has_ledger: true,
          goals_total: 1,
          goals_met: 1,
          goals_open: 0,
          goals_active: 1,
          pending_directions: 0,
          parked_directions: 2,
          running_directions: 0,
        },
        actions: [
          {
            id: 'resume',
            enabled: false,
            reason_code: 'already_running',
            reason: '项目没有暂停',
          },
        ],
        notes: [],
      },
    }),
  )!
  assert.equal(s.paused, false)
  assert.equal(s.directionsPending, 0)
  assert.doesNotMatch(s.nextStep, /[1-9]\d*\s*个待办意图/)
  assert.doesNotMatch(s.nextStep, /[1-9]\d*\s*个意图待派发/)
})

test('a stopped pending intent without a blocked premise is not reported as blocked', () => {
  const s = projectStatusSummary(
    board({
      intents: { total: 4, running: 0, waiting: 0, done: 2, pending: 2, stopped: 1, parked: 0 },
      frontier: [
        { id: 's_1', title: '上轮失败待重试', ready: false, status: 'pending' },
        { id: 's_2', title: '操作员停止', ready: false, status: 'pending' },
        { id: 's_3', title: '前提没了', ready: false, status: 'pending', blocked_on: ['f_3'] },
      ],
    }),
  )!
  assert.equal(s.directionsBlocked, 1)
  assert.match(s.nextStep, /1 个意图的前提需要核对/)
})

test('running and waiting directions are not reported as queued for dispatch', () => {
  const running = projectStatusSummary(
    board({
      intents: { total: 4, running: 3, waiting: 0, done: 1, pending: 0, stopped: 0, parked: 0 },
      project_actions: {
        state: { paused: false, kind: 'running' },
        facts: {
          has_ledger: true,
          goals_total: 1,
          goals_met: 0,
          goals_open: 1,
          goals_active: 1,
          pending_directions: 3,
          running_directions: 3,
          parked_directions: 0,
        },
        actions: [],
        notes: [],
      },
      runs: { total: 4, running: 3, done: 1, failed: 0, canceled: 0 },
    }),
  )!
  assert.equal(running.directionsPending, 0)
  assert.match(running.nextStep, /3 个 run 在跑/)

  const waiting = projectStatusSummary(
    board({
      intents: { total: 3, running: 1, waiting: 2, done: 0, pending: 0, stopped: 0, parked: 0 },
      project_actions: {
        state: { paused: false, kind: 'running' },
        facts: {
          has_ledger: true,
          goals_total: 1,
          goals_met: 0,
          goals_open: 1,
          goals_active: 1,
          pending_directions: 3,
          running_directions: 1,
          parked_directions: 0,
        },
        actions: [],
        notes: [],
      },
    }),
  )!
  assert.equal(waiting.directionsPending, 0)
  assert.equal(waiting.waiting, 2)
  assert.match(waiting.nextStep, /2 个意图在等/)
})

test('a quiet engagement says so instead of claiming progress', () => {
  const s = projectStatusSummary(
    board({
      intents: { total: 1, running: 0, waiting: 0, done: 1, pending: 0, stopped: 0, parked: 0 },
      runs: { total: 1, running: 0, done: 1, failed: 0, canceled: 0 },
    }),
  )!
  assert.match(s.nextStep, /没有排队、没有阻塞/)
})

test('no board means no summary, so the page keeps its skeleton', () => {
  assert.equal(projectStatusSummary(undefined), undefined)
  assert.equal(projectStatusSummary(null), undefined)
})
