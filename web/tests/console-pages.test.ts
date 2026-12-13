import { after, afterEach, before, test } from 'node:test'
import assert from 'node:assert/strict'
import { fileURLToPath } from 'node:url'
import React from 'react'
import { act, create, type ReactTestRenderer } from 'react-test-renderer'
import { createTestServer } from './helpers/vite.ts'
import { installFormElementShim } from './helpers/dom.ts'

let server: Awaited<ReturnType<typeof createTestServer>>
let renderer: ReactTestRenderer | undefined
let api: any
const globals = ['window', 'document'] as const
const originals = globals.map(key => Object.getOwnPropertyDescriptor(globalThis, key))

before(async () => {
  installFormElementShim()
  server = await createTestServer({ root: fileURLToPath(new URL('..', import.meta.url)) })
  api = (await server.ssrLoadModule('/src/lib/api.ts')).api
  const events = { addEventListener() {}, removeEventListener() {} }
  Object.defineProperty(globalThis, 'window', { configurable: true, value: {
    ...events, setInterval, clearInterval, setTimeout, clearTimeout,
    location: new URL('http://console.test/g/'),
    sessionStorage: { getItem: () => null, setItem() {} },
  } })
  Object.defineProperty(globalThis, 'document', { configurable: true, value: { ...events, visibilityState: 'visible' } })
})

afterEach(async () => {
  await act(async () => { renderer?.unmount(); renderer = undefined })
})

after(async () => {
  globals.forEach((key, i) => {
    const previous = originals[i]
    if (previous) Object.defineProperty(globalThis, key, previous)
    else Reflect.deleteProperty(globalThis, key)
  })
  await server?.close()
})

test('an empty knowledge index has one explanation and one refresh action', async () => {
  // The list and details used to present simultaneous, conflicting empty states.
  api.kb = async () => ({ entries: [] })
  api.kbCandidates = async () => []
  const { Knowledge } = await server.ssrLoadModule('/src/views/Knowledge.tsx')
  const { ConfirmProvider, EmptyState } = await server.ssrLoadModule('@cyber/ui')
  await act(async () => { renderer = create(React.createElement(ConfirmProvider, null, React.createElement(Knowledge))) })
  assert.equal(renderer!.root.findAllByType(EmptyState).length, 1)
  assert.equal(renderer!.root.findAllByType('button').filter(b => b.children.includes('刷新列表')).length, 1)
})

for (const cited of [undefined, 0, 2]) {
  test('report progress respects the returned cited field ' + String(cited), async () => {
    // Recent report rows cannot supply this count. An absent field in older
    // servers must not draw an empty progress bar as though zero was measured.
    api.reports = async () => []
    api.runs = async () => []
    api.reportPrecheck = async () => ({ reportable: 3, running: false, cited })
    const { Reports } = await server.ssrLoadModule('/src/views/Reports.tsx')
    await act(async () => { renderer = create(React.createElement(Reports)) })
    const bars = renderer!.root.findAllByType('progress')
    assert.equal(bars.length, cited == null ? 0 : 1)
    if (cited != null) {
      assert.equal(bars[0].props.max, 3)
      assert.equal(bars[0].props.value, cited)
    }
  })
}
