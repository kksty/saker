import assert from 'node:assert/strict'
import { test } from 'node:test'
import { createElement, Fragment } from 'react'
import { act, create, type ReactTestRenderer } from 'react-test-renderer'
import { useFleetClock } from '../src/lib/fleet-clock.ts'

test('live cells share one timer, park while hidden, and update without rerendering their page', (t) => {
  const visibility = Object.assign(new EventTarget(), { visibilityState: 'visible' })
  const timers = new Map<number, () => void>()
  let nextTimer = 0
  Object.defineProperty(globalThis, 'window', { configurable: true, value: {
    setInterval(tick: () => void) {
      const id = ++nextTimer
      timers.set(id, tick)
      return id
    },
    clearInterval(id: number) { timers.delete(id) },
  } })
  Object.defineProperty(globalThis, 'document', { configurable: true, value: visibility })
  t.after(() => {
    Reflect.deleteProperty(globalThis, 'window')
    Reflect.deleteProperty(globalThis, 'document')
  })
  let now = Date.now() + 1000
  t.mock.method(Date, 'now', () => now)
  let pageRenders = 0
  function Cell({ active }: { active: boolean }) {
    return createElement('time', null, useFleetClock(active))
  }
  function Dashboard() {
    pageRenders++
    return createElement(Fragment, null,
      createElement(Cell, { active: true }),
      createElement(Cell, { active: true }),
      createElement(Cell, { active: false }),
    )
  }

  let renderer!: ReactTestRenderer
  act(() => { renderer = create(createElement(Dashboard)) })
  const readTimes = () => renderer.root.findAllByType('time').map(node => Number(node.children[0]))
  try {
    assert.equal(timers.size, 1)
    const inactiveTime = readTimes()[2]
    now += 1000
    act(() => { timers.forEach(tick => tick()) })
    assert.deepEqual(readTimes(), [now, now, inactiveTime])
    assert.equal(pageRenders, 1)

    act(() => {
      visibility.visibilityState = 'hidden'
      visibility.dispatchEvent(new Event('visibilitychange'))
    })
    assert.equal(timers.size, 0)
    now += 5000
    act(() => {
      visibility.visibilityState = 'visible'
      visibility.dispatchEvent(new Event('visibilitychange'))
    })
    assert.deepEqual(readTimes(), [now, now, inactiveTime])
    assert.equal(timers.size, 1)
  } finally {
    act(() => renderer.unmount())
  }
  assert.equal(timers.size, 0)
})
