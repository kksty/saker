import { test } from 'node:test'
import assert from 'node:assert/strict'
import {
  buildTimeline,
  buildTimelineFromSnapshot,
  cursorAt,
  cursorFraction,
  playbackCursorAt,
  hasVisiblePulse,
  revealedCount,
  revealedIn,
  timelineAnchor,
  timelineCursor,
  timelineGate,
  timelineUsable,
  visibleAt,
} from '../src/graph/timeline.ts'

test('a live refresh keeps the historical cutoff on the same ledger record', () => {
  const first = node('f:a', '2026-11-20T10:00:00Z')
  const picked = node('f:c', '2026-11-20T10:00:02Z')
  const inserted = node('f:b', '2026-11-20T10:00:01Z')
  const future = node('s:future', '2026-11-20T10:00:03Z', 'step')
  const anchor = timelineAnchor(buildTimeline([first, picked, future]), 1)
  const refreshed = buildTimeline([first, picked, future, inserted])
  assert.equal(timelineCursor(refreshed, anchor), 2)
  assert.equal(visibleAt(refreshed, 'w:future', 2), false, 'a ghost ring follows its unrevealed intent')
  assert.equal(timelineCursor(buildTimeline([first, inserted, future]), anchor), 1, 'a removed row leaves the preceding cutoff')
  assert.equal(timelineCursor(refreshed, null), null, 'latest keeps following new rows')
})
import type { GraphNode } from '../src/graph/model.ts'

function node(id: string, orderTime?: string, type: GraphNode['type'] = 'fact'): GraphNode {
  return {
    id,
    type,
    label: id,
    ...(orderTime ? { orderTime } : {}),
    x: 0,
    y: 0,
    vx: 0,
    vy: 0,
    degree: 0,
    w: 6,
    h: 6,
    depth: 1,
  }
}

test('the axis is created_at order, then id, so a reload never reshuffles', () => {
  const t = buildTimeline([
    node('f:c', '2026-11-20T10:00:02Z'),
    node('f:a', '2026-11-20T10:00:00Z'),
    node('f:d', '2026-11-20T10:00:02Z'),
    node('f:b', '2026-11-20T10:00:01Z'),
  ])
  assert.deepEqual(t.order, ['f:a', 'f:b', 'f:c', 'f:d'])
  assert.equal(t.rank.get('f:d'), 3)
})

test('an undated row is counted and never hidden', () => {
  const t = buildTimeline([
    node('f:a', '2026-11-20T10:00:00Z'),
    node('f:x'),
    node('f:y', 'not-a-date'),
    node('f:b', '2026-11-20T10:00:01Z'),
  ])
  assert.deepEqual(t.order, ['f:a', 'f:b'])
  assert.deepEqual(t.untimed, ['f:x', 'f:y'])
  assert.equal(visibleAt(t, 'f:b', 0), false)
  assert.equal(visibleAt(t, 'f:x', 0), true)
  assert.equal(visibleAt(t, 'f:y', 0), true)
})

test('the brief and boundary leaves are not on the axis at all', () => {
  const t = buildTimeline([
    node('p:project', undefined, 'project'),
    node('b:ref', undefined, 'boundary'),
    node('f:a', '2026-11-20T10:00:00Z'),
  ])
  assert.deepEqual(t.order, ['f:a'])
  assert.deepEqual(t.untimed, [])
  assert.equal(visibleAt(t, 'p:project', 0), true)
})

test('cursor and fraction round-trip, clamped at both ends', () => {
  const t = buildTimeline([
    node('f:a', '2026-11-20T10:00:00Z'),
    node('f:b', '2026-11-20T10:00:01Z'),
    node('f:c', '2026-11-20T10:00:02Z'),
    node('f:d', '2026-11-20T10:00:03Z'),
    node('f:e', '2026-11-20T10:00:04Z'),
  ])
  assert.equal(cursorAt(t, 0), 0)
  assert.equal(cursorAt(t, 1), 4)
  assert.equal(cursorAt(t, 0.5), 2)
  assert.equal(cursorAt(t, -3), 0)
  assert.equal(cursorAt(t, 9), 4)
  assert.equal(cursorFraction(t, 2), 0.5)
  assert.equal(cursorFraction(t, 99), 1)
})

test('an empty or single-row axis is not usable', () => {
  const empty = buildTimeline([])
  assert.equal(empty.order.length, 0)
  assert.equal(cursorAt(empty, 1), null)
  assert.equal(timelineUsable(empty), false)
  const one = buildTimeline([node('f:a', '2026-11-20T10:00:00Z')])
  assert.equal(timelineUsable(one), false)
  const two = buildTimeline([node('f:a', '2026-11-20T10:00:00Z'), node('f:b', '2026-11-20T10:00:01Z')])
  assert.equal(timelineUsable(two), true)
})

test('revealed count includes the cursor row and never exceeds the axis', () => {
  const t = buildTimeline([
    node('f:a', '2026-11-20T10:00:00Z'),
    node('f:b', '2026-11-20T10:00:01Z'),
    node('f:c', '2026-11-20T10:00:02Z'),
  ])
  assert.equal(revealedCount(t, 0), 1)
  assert.equal(revealedCount(t, 2), 3)
  assert.equal(revealedCount(t, 99), 3)
  assert.equal(revealedCount(buildTimeline([]), 0), 0)
})

test('the gate is rank <= cursor, and an unranked id always passes', () => {  const rank = new Map([
    ['f:a', 0],
    ['f:b', 1],
  ])
  assert.equal(revealedIn(rank, 0, 'f:a'), true)
  assert.equal(revealedIn(rank, 0, 'f:b'), false)
  assert.equal(revealedIn(rank, 1, 'f:b'), true)
  assert.equal(revealedIn(rank, 0, 'p:project'), true)
  assert.equal(revealedIn(rank, 0, 'f:undated'), true)
})

test('the snapshot axis keeps every row when the drawing is filtered', () => {
  const snapshot = {
    facts: [{ id: 'a', created_at: '2026-11-20T10:00:00Z' }, { id: 'b', created_at: '2026-11-20T10:01:00Z' }],
    intents: [{ id: 'i1', created_at: '2026-11-20T10:02:00Z' }],
    goals: [{ id: 'g1', created_at: '2026-11-20T10:03:00Z' }],
  }
  const axis = buildTimelineFromSnapshot(snapshot)
  assert.deepEqual(axis.order, ['f:a', 'f:b', 's:i1', 'g:g1'])
  assert.equal(timelineUsable(axis), true)
  assert.deepEqual(axis.untimed, [])
})

test('a snapshot row without a usable time is counted, not ordered', () => {
  const axis = buildTimelineFromSnapshot({
    facts: [{ id: 'a', created_at: '2026-11-20T10:00:00Z' }, { id: 'no-time' }, { id: 'bad', created_at: 'x' }],
  })
  assert.deepEqual(axis.order, ['f:a'])
  assert.deepEqual(axis.untimed, ['f:no-time', 'f:bad'])
})

test('closing the axis drops the gate, so every node draws again', () => {
  const axis = buildTimeline([
    node('f:a', '2026-11-20T10:00:00Z'),
    node('f:b', '2026-11-20T10:00:01Z'),
    node('f:c', '2026-11-20T10:00:02Z'),
  ])
  const ids = ['f:a', 'f:b', 'f:c', 'p:project']
  const visible = (gate: ReturnType<typeof timelineGate>) =>
    ids.filter((id) => (gate ? revealedIn(gate.rank, gate.cursor, id) : true)).length

  const open = timelineGate(axis, true, 1)
  assert.notEqual(open, null)
  assert.equal(visible(open), 3)

  assert.equal(timelineGate(axis, false, 1), null)
  assert.equal(visible(timelineGate(axis, false, 1)), ids.length)
})

test('playback advances row by row and stops at latest', () => {
  const last = 9
  const duration = 60_000
  assert.equal(playbackCursorAt(0, last, 0, duration), 0, 'first row at t=0')
  assert.equal(playbackCursorAt(0, last, 30_000, duration), 5, 'halfway through the axis is half its rows')
  assert.equal(playbackCursorAt(0, last, 59_999, duration), null, 'the last row is the bar’s "latest" state')
  assert.equal(playbackCursorAt(0, last, 60_000, duration), null)
})

test('playback resumes from the paused row and clamps bad inputs', () => {
  const duration = 30_000
  assert.equal(playbackCursorAt(4, 9, 0, duration), 4, 'the starting row stays visible at t=0')
  assert.equal(playbackCursorAt(4, 9, 3_000, duration), 5)
  assert.equal(playbackCursorAt(4, 9, 30_000, duration), null)
  assert.equal(playbackCursorAt(-3, 9, 0, duration), 0, 'negative start clamps to the first row')
  assert.equal(playbackCursorAt(99, 9, 0, duration), 8, 'a stale cursor clamps to the last row')
  assert.equal(playbackCursorAt(0, 0, 0, duration), null, 'a one-row axis has nothing to play')
  assert.equal(playbackCursorAt(0, 9, 0, 0), null, 'a zero duration finishes immediately')
})

test('hidden timeline records and disabled helper markers cannot keep a settled canvas animating', () => {
  const gate = { rank: new Map([['s:a', 0], ['s:b', 1]]), cursor: 0 }
  const future = { ...node('s:b', undefined, 'step'), status: 'running' }
  const edge = { id: 'ab', source: 's:a', target: 's:b', status: 'running', kind: 'intent' as const }
  assert.equal(hasVisiblePulse([future], [edge], gate, true), false)
  assert.equal(hasVisiblePulse([future], [], null, false), true)
  assert.equal(hasVisiblePulse([], [edge], { ...gate, cursor: 1 }, false), true)
  assert.equal(hasVisiblePulse([], [{ ...edge, layoutOnly: true }], null, false), false)
  const helper = { ...node('w:b'), helpers: { active: 1, calls: 1 } } as GraphNode
  assert.equal(hasVisiblePulse([helper], [], gate, true), false)
  assert.equal(hasVisiblePulse([helper], [], null, false), false)
  assert.equal(hasVisiblePulse([helper], [], null, true), true)
})
