import { test } from 'node:test'
import assert from 'node:assert/strict'
import React from 'react'
import { act, create, type ReactTestRenderer } from 'react-test-renderer'
import {
  LATEST_THRESHOLD_PX,
  countNewRows,
  scrollViewportToLatest,
  useLatestScroll,
  viewportAtLatest,
} from '../src/lib/latest-scroll.ts'

test('new messages are counted even when a bounded stream drops its oldest row', () => {
  const previous = new Set(['one', 'two', 'three'])
  assert.equal(countNewRows(previous, ['two', 'three', 'four']), 1)
  assert.equal(countNewRows(previous, ['one', 'two', 'three']), 0)
})

class FakeViewport {
  scrollHeight = 1000
  clientHeight = 400
  scrollTop = 0
  calls: ScrollToOptions[] = []
  scrollTo(options: ScrollToOptions) {
    this.calls.push(options)
    this.scrollTop = Number(options.top ?? 0)
  }
}

test('the latest position is the bottom edge within a small threshold', () => {
  const viewport = new FakeViewport()
  assert.equal(viewportAtLatest(viewport), false)
  viewport.scrollTop = 600
  assert.equal(viewportAtLatest(viewport), true)
  viewport.scrollTop = 600 - LATEST_THRESHOLD_PX
  assert.equal(viewportAtLatest(viewport), true, 'a few pixels off is still reading the newest row')
  viewport.scrollTop = 600 - LATEST_THRESHOLD_PX - 1
  assert.equal(viewportAtLatest(viewport), false)
  assert.equal(viewportAtLatest(null), true, 'an unmounted pane is not "away" from the latest row')
})

test('jumping scrolls the viewport itself and can request a smooth animation', () => {
  const viewport = new FakeViewport()
  scrollViewportToLatest(viewport)
  assert.deepEqual(viewport.calls, [{ top: 1000, behavior: 'auto' }])
  assert.equal(viewport.scrollTop, 1000)
  scrollViewportToLatest(viewport, 'smooth')
  assert.deepEqual(viewport.calls.at(-1), { top: 1000, behavior: 'smooth' })
})

test('the viewport helper tolerates an element without scrollTo (SSR test doubles)', () => {
  const viewport = { scrollHeight: 90, clientHeight: 20, scrollTop: 0 } as unknown as HTMLElement
  scrollViewportToLatest(viewport)
  assert.equal(viewport.scrollTop, 90)
})

test('scrolling away immediately after jumping still counts the next stream row', async () => {
  const element = new EventTarget()
  const viewport = Object.assign(element, {
    scrollHeight: 1000, clientHeight: 400, scrollTop: 0,
    scrollTo({ top }: ScrollToOptions) { this.scrollTop = Math.min(Number(top), 600) },
  })
  let latest: ReturnType<typeof useLatestScroll<HTMLDivElement>>
  function Timeline({ keys }: { keys: string[] }) {
    latest = useLatestScroll<HTMLDivElement>(keys.length, 'conversation', undefined, undefined, keys)
    return React.createElement('div', { ref: latest.ref })
  }
  let renderer!: ReactTestRenderer
  await act(async () => {
    renderer = create(React.createElement(Timeline, { keys: ['old', 'current'] }), { createNodeMock: () => viewport })
  })
  try {
    act(() => latest.jump())
    assert.equal(viewport.scrollTop, 600)
    act(() => {
      viewport.scrollTop = 200
      viewport.dispatchEvent(new Event('scroll'))
    })
    assert.equal(latest!.pinned, false)
    act(() => renderer.update(React.createElement(Timeline, { keys: ['current', 'new'] })))
    assert.equal(viewport.scrollTop, 200)
    assert.equal(latest!.unread, 1)
  } finally {
    act(() => renderer.unmount())
  }
})

test('remembered conversations restore before a quick unmount and save the current position on pagehide', () => {
  const original = Object.getOwnPropertyDescriptor(globalThis, 'window')
  const store = new Map<string, string>()
  const browser = Object.assign(new EventTarget(), { sessionStorage: {
    getItem: (key: string) => store.get(key), setItem: (key: string, value: string) => store.set(key, value),
  } })
  Object.defineProperty(globalThis, 'window', { configurable: true, value: browser })
  const viewport = Object.assign(new EventTarget(), { scrollHeight: 1000, clientHeight: 400, scrollTop: 0 })
  function Conversation() {
    const latest = useLatestScroll(2, 'test', undefined, undefined, ['1', '2'], undefined, true)
    return React.createElement('div', { ref: latest.ref })
  }
  let renderer!: ReactTestRenderer
  const mount = () => act(() => {
    renderer = create(React.createElement(Conversation), { createNodeMock: () => viewport })
  })
  try {
    mount()
    assert.equal(viewport.scrollTop, 1000)
    viewport.scrollTop = 235
    browser.dispatchEvent(new Event('pagehide'))
    viewport.clientHeight = 0
    act(() => renderer.unmount())
    viewport.clientHeight = 400
    viewport.scrollTop = 0
    mount()
    assert.equal(viewport.scrollTop, 235)
  } finally {
    act(() => renderer.unmount())
    if (original) Object.defineProperty(globalThis, 'window', original)
    else Reflect.deleteProperty(globalThis, 'window')
  }
})

test('expanding tool details holds the reading position until collapse or jumping back to latest', () => {
  const viewport = Object.assign(new EventTarget(), { scrollHeight: 800, clientHeight: 400, scrollTop: 400 })
  let latest!: ReturnType<typeof useLatestScroll<HTMLDivElement>>
  function Conversation({ count }: { count: number }) {
    latest = useLatestScroll<HTMLDivElement>(count, 'details')
    return React.createElement('div', { ref: latest.ref })
  }
  let renderer!: ReactTestRenderer
  act(() => {
    renderer = create(React.createElement(Conversation, { count: 1 }), { createNodeMock: () => viewport })
  })
  try {
    viewport.scrollHeight = 1100
    act(() => latest.measure())
    act(() => renderer.update(React.createElement(Conversation, { count: 2 })))
    assert.equal(viewport.scrollTop, 400)
    assert.equal(latest.unread, 1)
    viewport.scrollHeight = 840
    act(() => latest.measure())
    assert.equal(latest.pinned, true)
    assert.equal(latest.unread, 0)
  } finally {
    act(() => renderer.unmount())
  }
})
