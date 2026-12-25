import { test } from 'node:test'
import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { fileURLToPath } from 'node:url'
import { openGoalsForPanel } from '../src/lib/dashboard.ts'
import type { BoardResponse, Goal } from '../src/lib/types.ts'

function goal(id: string, over: Partial<Goal> = {}): Goal {
  return { id, statement: `目标 ${id}`, met: false, created_at: '2026-12-26T00:00:00Z', ...over }
}

test('a rooted graph with one open goal cannot narrow the project goal list to one', () => {
  const full = [goal('g1'), goal('g2')]
  const rootedGraphGoals = [full[0]]
  const board = {
    goals: {
      total: 2,
      met: 0,
      current_goal_id: 'g2',
      open: [{ id: 'g1', statement: '目标 g1' }, { id: 'g2', statement: '目标 g2' }],
    },
  } as Pick<BoardResponse, 'goals'>
  assert.equal(rootedGraphGoals.length, 1)
  assert.deepEqual(openGoalsForPanel(full, board).map((item) => item.id), ['g2', 'g1'], 'all open goals are listed and the current goal leads')
  assert.deepEqual(openGoalsForPanel(full).map((item) => item.id), ['g1', 'g2'], 'without current_goal_id the project list order is preserved')
})

test('the board open list is only a fallback before the full goal read lands', () => {
  const board = {
    goals: {
      total: 3,
      met: 1,
      current_goal_id: 'g2',
      open: [{ id: 'g1', statement: '目标 g1' }, { id: 'g2', statement: '目标 g2' }],
    },
  } as Pick<BoardResponse, 'goals'>
  assert.deepEqual(openGoalsForPanel(undefined, board).map((item) => item.id), ['g2', 'g1'])
  assert.deepEqual(openGoalsForPanel([], board), [], 'an empty full read is authoritative')
})

test('met and closed goals stay out of the graph progress card', () => {
  const full = [goal('g_open'), goal('g_met', { met: true }), goal('g_closed', { closed: true })]
  assert.deepEqual(openGoalsForPanel(full, undefined).map((item) => item.id), ['g_open'])
})

test('GraphPanel reads the project goal list instead of rooted graph rows', () => {
  const source = readFileSync(fileURLToPath(new URL('../src/components/graph/GraphPanel.tsx', import.meta.url)), 'utf8')
  assert.match(source, /const goalList = usePoll\(api\.goals, 15000\)/)
  assert.match(source, /openGoalsForPanel\(goalList\.data, board\)/)
  assert.doesNotMatch(source, /const loaded = \(graph\.data\?\.goals \?\? \[\]\)\.filter/)
})
