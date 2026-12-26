import { test } from 'node:test'
import assert from 'node:assert/strict'
import { projectCloseoutGoal, projectWorkState } from '../src/lib/project-controls.ts'
import type { BoardResponse } from '../src/lib/types.ts'

test('closeout remains available after commander stop, accidental continue, and manual pause', () => {
  const goal = {id: 'g_open', statement: 'unfinished goal'}
  const board = {project_paused: true, project_pause_kind: 'commander_standby', goals: {total: 1, met: 0, open: [goal]}} as BoardResponse
  assert.equal(projectCloseoutGoal(board), goal)
  assert.equal(projectCloseoutGoal({...board, project_paused: false, project_pause_kind: 'running'}), undefined)
  assert.equal(projectCloseoutGoal({...board, project_pause_kind: 'manual_pause'}), goal)
  assert.equal(projectCloseoutGoal({...board, goals: {total: 1, met: 1, open: []}}), undefined)
  assert.equal(projectCloseoutGoal(undefined), undefined)
})

test('the current goal wins over list order for closeout and continue', () => {
  const first = { id: 'g_first', statement: 'first open goal' }
  const current = { id: 'g_current', statement: 'current open goal' }
  const board = {
    project_paused: true,
    project_pause_kind: 'commander_standby',
    goals: { total: 2, met: 0, current_goal_id: current.id, open: [first, current] },
  } as BoardResponse
  assert.equal(projectCloseoutGoal(board), current)
  assert.deepEqual(projectCloseoutGoal({ ...board, goals: { ...board.goals, current_goal_id: 'g_outside_bounded_open' } }), {
    id: 'g_outside_bounded_open',
    statement: '',
  }, 'a current id outside the bounded open list is still the target continue must send')
  assert.equal(projectCloseoutGoal({ ...board, goals: { total: 2, met: 0, open: [first, current] } }), first)
})

test('completion idle is derived from goals and intents, not from a pause kind', () => {
  const completed = {
    project_paused: false,
    decider: { paused: false },
    goals: { total: 2, met: 1, closed: 1, open: [] },
    intents: { total: 2, pending: 0, stopped: 0, running: 0, waiting: 0, done: 2, parked: 0 },
    runs: { total: 2, running: 0, done: 2, failed: 0, canceled: 0 },
  } as BoardResponse
  assert.deepEqual(projectWorkState(completed), { completed: true, idle: true })

  assert.equal(projectWorkState({ ...completed, intents: { ...completed.intents, pending: 1 } }).idle, false)
  assert.equal(projectWorkState({ ...completed, intents: { ...completed.intents, running: 1 } }).idle, false)
  assert.equal(projectWorkState({ ...completed, intents: { ...completed.intents, waiting: 1 } }).idle, false)
  assert.equal(projectWorkState({ ...completed, intents: { ...completed.intents, parked: 2 } }).idle, true)
  assert.equal(projectWorkState({ ...completed, runs: { ...completed.runs, running: 1 } }).idle, false)
  assert.equal(projectWorkState({ ...completed, goals: { ...completed.goals, needs_review_total: 1 } }).completed, false)
  assert.equal(projectWorkState({ ...completed, goals: { total: 1, met: 1, closed: 1, open: [] } }).completed, false)

  const withMessages = {
    ...completed,
    project_actions: {
      state: { paused: false, kind: 'running' },
      facts: {
        has_ledger: true,
        goals_total: 2,
        goals_met: 1,
        goals_closed: 1,
        goals_open: 0,
        goals_active: 1,
        pending_directions: 0,
        running_directions: 0,
        parked_directions: 0,
        unread_messages: 1,
        completion_ready: true,
        completion_idle: false,
      },
      actions: [],
    },
  } as BoardResponse
  assert.equal(projectWorkState(withMessages).completed, true)
  assert.equal(projectWorkState(withMessages).idle, false)
  const unknownQueue = {
    ...withMessages,
    project_actions: {
      ...withMessages.project_actions!,
      facts: {
        ...withMessages.project_actions!.facts,
        unread_messages: 0,
        unread_messages_unknown: true,
        completion_idle: false,
      },
    },
  } as BoardResponse
  assert.equal(projectWorkState(unknownQueue).idle, false)

  const backendIdle = {
    ...completed,
    project_actions: {
      state: { paused: false, kind: 'running' },
      facts: {
        has_ledger: true,
        goals_total: 2,
        goals_met: 1,
        goals_closed: 1,
        goals_open: 0,
        goals_active: 1,
        pending_directions: 0,
        completion_ready: true,
        completion_idle: true,
      },
      actions: [],
    },
  } as BoardResponse
  assert.deepEqual(projectWorkState(backendIdle), { completed: true, idle: true })

  const backendNotIdle = {
    ...backendIdle,
    project_actions: {
      ...backendIdle.project_actions!,
      facts: { ...backendIdle.project_actions!.facts, completion_idle: false },
    },
  } as BoardResponse
  assert.deepEqual(projectWorkState(backendNotIdle), { completed: true, idle: false })
})
