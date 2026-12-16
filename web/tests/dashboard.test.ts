import test from 'node:test'
import assert from 'node:assert/strict'
import { fleetLane, runningSummary, capacityReading, cumulativeTokens, minuteUsage, orderProjects, remainingGoals, runDistribution, sumCounts } from '../src/lib/dashboard.ts'
import type { FleetProject, ProjectInfo, TokenTotals } from '../src/lib/types.ts'

test('the fleet counts neither met nor closed goals as outstanding', () => {
  // Closed goals are separate from met. Go omits closed when it is zero.
  assert.equal(remainingGoals({ total: 5, met: 2, closed: 2 }), 1)
  assert.equal(remainingGoals({ total: 5, met: 2 }), 3)
  assert.equal(remainingGoals({ total: 1, met: 2 }), undefined)
})

test('project totals distinguish a reported zero from a missing counter', () => {
  // A partial response used to poison the whole grid with NaN.
  assert.equal(sumCounts([0, 0]), 0)
  assert.equal(sumCounts([1, undefined]), undefined)
  assert.equal(sumCounts([1, NaN]), undefined)
})

test('cumulative usage comes from ledger totals and respects unknown usage', () => {
  // tokens covers only the recent slice, even if the server also has a total.
  const project = { tokens: 14, usage: { total_tokens: 800, known: true } as TokenTotals }
  assert.equal(cumulativeTokens(project), 800)
  assert.equal(cumulativeTokens({ usage: { ...project.usage, known: false } }), undefined)
  assert.equal(cumulativeTokens({}), undefined)
  assert.equal(cumulativeTokens({ usage: { ...project.usage, total_tokens: 0 } }), 0)
})

test('live capacity overrides stale project settings, including an uncapped zero', () => {
  // The board ledger can lag the lifecycle. Do not mix the two readings.
  const runs = { total: 5, running: 1, done: 4, failed: 0, canceled: 0 }
  const project = { max_runs_effective: 5 }
  const capacity = { running: 2, limit: 0 }
  assert.deepEqual(capacityReading({ runs, capacity }, project), capacity)
  assert.equal(capacityReading({ runs }, project).limit, 5)
  assert.equal(capacityReading({ runs }).limit, undefined)
  assert.equal(capacityReading({ runs, capacity: { running: 2, limit: 1, free: 0 } }).free, 0)
})

test('run chart uses complete project counters, independent of recent rows', () => {
  // Partial or inconsistent counters cannot define the arcs of a whole.
  const runs = { total: 8, running: 1, done: 4, failed: 1, canceled: 2 }
  const result = runDistribution([{ runs }, { runs }])
  assert.equal(result?.total, 16)
  assert.deepEqual(result?.parts.map(p => p.value), [8, 2, 2, 4])
  assert.equal(runDistribution([{ runs: { ...runs, total: 9 } }]), undefined)
})

test('sparse per-node usage is bucketed on the server clock across projects', () => {
  // Include the partially elapsed minute, drop older buckets and other nodes.
  const time = '2026-01-01T13:00:15Z'
  const point = { at: '2026-01-01T13:00:00Z', node: 'a', tokens: 30 }
  const projects = [{ token_series: [point, { ...point, node: 'b' }, { ...point, at: '2026-01-01T12:30:00Z' }] },
    { token_series: [point, { ...point, at: '2026-01-01T12:31:00Z' }] }]
  const selected = minuteUsage(projects, time, 30, 'a')
  assert.equal(selected?.values[0], 30)
  assert.equal(selected?.values[29], 60)
  assert.equal(selected?.total, 90)
  assert.equal(minuteUsage(projects, time, 60, '')?.total, 150)
  assert.equal(minuteUsage(projects, time, 60, 'c'), undefined)
  assert.equal(minuteUsage(projects, 'invalid', 60, ''), undefined)
})

test('sorting does not mutate the shared project index or reorder ties', () => {
  // Switching back to default, and the rail, both use the same index.
  const projects = [{ name: 'P10', running: 1 }, { name: 'P2', running: 1 }, { name: 'P3', running: 3 }] as ProjectInfo[]
  assert.deepEqual(orderProjects(projects, 'running').map(p => p.name), ['P3', 'P10', 'P2'])
  assert.deepEqual(orderProjects(projects, 'name').map(p => p.name), ['P2', 'P3', 'P10'])
  assert.deepEqual(orderProjects(projects, 'default').map(p => p.name), ['P10', 'P2', 'P3'])
})

test('running totals survive a truncated fleet snapshot and node counts are bounded', () => {
  // Board.Build caps running rows. There may be more matches on any node.
  const project = {
    intents: { running: 25 }, running: Array.from({ length: 20 }, () => ({ node: 'a' })), recent_runs: [],
  } as FleetProject
  assert.deepEqual(runningSummary([fleetLane(project, '')]), { count: 25, limited: false })
  assert.deepEqual(runningSummary([fleetLane(project, 'a')]), { count: 20, limited: true })
  assert.deepEqual(runningSummary([fleetLane(project, 'b')]), { count: 0, limited: true })
  project.intents.running = 20
  assert.deepEqual(runningSummary([fleetLane(project, 'b')]), { count: 0, limited: false })
  assert.equal(project.running.length, 20)
})
