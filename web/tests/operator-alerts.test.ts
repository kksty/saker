import { test } from 'node:test'
import assert from 'node:assert/strict'
import { fileURLToPath } from 'node:url'
import React from 'react'
import { act, create, type ReactTestRenderer } from 'react-test-renderer'
import { createTestServer } from './helpers/vite.ts'

// Remount with no local receipts just like a browser refresh. The snapshot
// contributes to the title, but only subsequent new IDs may raise an alert.
test('initial operator history is silent, live alerts survive reordering without replay', async t => {
  const server = await createTestServer({ root: fileURLToPath(new URL('..', import.meta.url)) })
  let view!: ReactTestRenderer
  let stream!: EventTarget
  const win = Object.assign(new EventTarget(), { location: { pathname: '/p/demo/', search: '', hash: '' } })
  const doc = Object.assign(new EventTarget(), { hidden: false, title: 'Demo', querySelector: () => null })
  const globals = {
    window: win, document: doc,
    MutationObserver: class { observe() {} disconnect() {} },
    EventSource: class extends EventTarget {
      constructor() { super(); stream = this }
      close() {}
    },
  }
  for (const [name, value] of Object.entries(globals)) {
    const original = Object.getOwnPropertyDescriptor(globalThis, name)
    Object.defineProperty(globalThis, name, { configurable: true, value })
    t.after(() => {
      if (original) Object.defineProperty(globalThis, name, original)
      else Reflect.deleteProperty(globalThis, name)
    })
  }
  const { IOAStreamProvider } = await server.ssrLoadModule('/src/lib/ioa-stream.tsx')
  const { OperatorAlerts } = await server.ssrLoadModule('/src/components/OperatorAlerts.tsx')
  const mount = () => act(async () => {
    view = create(React.createElement(IOAStreamProvider, null, React.createElement(OperatorAlerts, { projectID: 'demo' })))
  })
  const emit = (...ids: string[]) => act(async () => {
    const messages = ids.map(id => ({ to: 'operator', event_id: id, text: id }))
    stream.dispatchEvent(new MessageEvent('snapshot', { data: JSON.stringify({ messages }) }))
  })
  try {
    await mount()
    await emit('old')
    assert.equal(view.toJSON(), null)
    assert.equal(doc.title, '(1) Demo')
    await emit('fresh', 'old')
    assert.match(JSON.stringify(view.toJSON()), /fresh/)
    assert.doesNotMatch(JSON.stringify(view.toJSON()), /"old"/)
    await act(async () => { view.root.findByProps({ 'aria-label': '收起提醒，稍后仍可在通信页查看' }).props.onClick() })
    await emit('old', 'fresh')
    assert.equal(view.toJSON(), null)
    await act(async () => { view.unmount() })
    await mount()
    await emit('old', 'fresh')
    assert.equal(view.toJSON(), null)
    await emit('old', 'fresh', 'next')
    assert.match(JSON.stringify(view.toJSON()), /next/)
    win.location.search = '?view=messages'
    await act(async () => { win.dispatchEvent(new Event('popstate')) })
    assert.equal(view.toJSON(), null)
    assert.equal(doc.title, 'Demo')
  } finally {
    await act(async () => { view?.unmount() })
    await server.close()
  }
})
