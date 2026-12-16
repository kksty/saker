// The overview's first block (lib/project-status.ts).
//
// The block reports what the board already says and never rules on 「已收口」:
// that verdict depends on pending directions, unread messages and a running
// closeout, so the backend owns it. These cases pin the reading order of
// "what happens next" and the fact that a pause reason is relayed, not guessed.
import { test } from 'node:test'
import assert from 'node:assert/strict'
import { pendingCount, projectStatusSummary } from '../src/lib/project-status.ts'
import type { BoardResponse } from '../src/lib/types.ts'

test('missing counts cannot describe an empty queue', () => {
  // A partial response used to propagate NaN and display the zero-queue hint.
  const partial = board()
  Reflect.deleteProperty(partial.intents, 'pending')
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
    project_paused: false,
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

test('a paused project relays the backend reason instead of inventing one', () => {
  const s = projectStatusSummary(
    board({ project_paused: true, decider: { ...board().decider, paused: true, paused_reason: '操作员暂停' } }),
  )!
  assert.equal(s.paused, true)
  assert.equal(s.reason, '操作员暂停')
  assert.match(s.nextStep, /操作员暂停/)
  assert.match(s.nextStep, /继续项目/)
})

test('a pause without a reason still says how to leave it', () => {
  const s = projectStatusSummary(board({ project_paused: true }))!
  assert.equal(s.reason, '')
  assert.match(s.nextStep, /^暂停中/)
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

test('stopped directions are not counted as waiting to be dispatched', () => {
  const s = projectStatusSummary(
    board({ intents: { total: 3, running: 0, waiting: 0, done: 0, pending: 3, stopped: 2, parked: 0 } }),
  )!
  assert.equal(s.directionsPending, 1)
})

// The backend's `pending_directions` already excludes parked directions (a
// parked direction is not an open to-do until it is explicitly reopened), so the
// console must read that number as-is. The old code subtracted
// `parked_directions` again; this fixture (pending_directions=1,
// parked_directions=2) then reported 0 and hid the one direction waiting to be
// dispatched, while a project with pending_directions=3 would have been
// under-reported as 1.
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
      // The server keeps parked directions out of the frontier; the summary
      // counts only what the frontier carries.
      frontier: [
        { id: 's_live', title: '未停放', status: 'pending', ready: true },
      ],
    }),
  )!
  assert.equal(s.directionsPending, 1, 'starting to subtract parked_directions again would report 0')
  assert.equal(s.directionsBlocked, 0)
})

test('a parked-only project is not described as having queued directions', () => {
  // pending_directions=0 with parked_directions=2 is the completion stand-by of
  // a project whose only direction is parked: no note, no queued work, and the
  // next-step line must not claim there is a 待办意图 waiting.
  const s = projectStatusSummary(
    board({
      project_actions: {
        state: { paused: true, kind: 'completion_standby' },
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
            reason_code: 'nothing_to_continue',
            reason: '项目已收口：没有未达成的目标、待办意图或待读消息；继续只会空跑一轮',
          },
        ],
        notes: [],
      },
    }),
  )!
  assert.equal(s.directionsPending, 0)
  // The resume refusal may say「没有…待办意图」; what it must not do is report a
  // positive number of queued directions.
  assert.doesNotMatch(s.nextStep, /[1-9]\d*\s*个待办意图/)
  assert.doesNotMatch(s.nextStep, /[1-9]\d*\s*个意图待派发/)
})

// board.go sets ready=false for stopped pending directions, which wait for an
// explicit run/retry/continue rather than a premise check. Only blocked_on means
// a mounted fact is missing/withdrawn/rejected.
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

// pending_directions is the resume-side count: it includes running and waiting
// directions. The next-step line says "待派发", so both must be subtracted or a
// project with three running directions and nothing queued reads as three
// directions waiting for dispatch.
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
