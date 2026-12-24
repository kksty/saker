import { after, before, test } from 'node:test'
import assert from 'node:assert/strict'
import { fileURLToPath } from 'node:url'
import React from 'react'
import { act, create, type ReactTestRenderer } from 'react-test-renderer'
import { createTestServer } from './helpers/vite.ts'
import { DOCK_MAX_WIDTH, DOCK_MIN_WIDTH, clampDockWidth, dockBounds } from '../src/components/graph/dock-width.ts'

let server: Awaited<ReturnType<typeof createTestServer>>
let store: any
let renderer: ReactTestRenderer | undefined

before(async () => {
  server = await createTestServer({ root: fileURLToPath(new URL('..', import.meta.url)) })
  store = await server.ssrLoadModule('/src/graph/view-store.ts')
})

after(async () => {
  await act(async () => {
    renderer?.unmount()
    renderer = undefined
  })
  await server?.close()
})

test('a camera-only publish does not re-render the width consumer', async () => {
  let renders = 0
  let width = -1
  function Probe() {
    width = store.useViewWidth()
    renders++
    return null
  }
  await act(async () => {
    renderer = create(React.createElement(Probe))
  })
  const widthBefore = width
  assert.ok(widthBefore >= 0, 'the consumer sees the published width (0 before the first paint)')

  const rendersBefore = renders
  await act(async () => {
    store.setView({ camera: { x: 120, y: -40, k: 1.25 }, width: widthBefore, height: 900 })
  })
  assert.equal(renders, rendersBefore, 'panning must not re-render the dock sizing')

  await act(async () => {
    store.setView({ camera: { x: 120, y: -40, k: 1.25 }, width: widthBefore + 240, height: 900 })
  })
  assert.equal(renders, rendersBefore + 1, 'a width change re-renders the consumer exactly once')
  assert.equal(width, widthBefore + 240)

  const afterResize = renders
  await act(async () => {
    store.setView({ camera: { x: 0, y: 0, k: 2 }, width: widthBefore + 240, height: 900 })
  })
  assert.equal(renders, afterResize)
})

test('the dock is clamped against the measured map, not the window', () => {
  assert.deepEqual(dockBounds(792), { min: DOCK_MIN_WIDTH, max: 448 })
  assert.equal(clampDockWidth(DOCK_MAX_WIDTH, 792), 448)
  assert.deepEqual(dockBounds(0), { min: DOCK_MIN_WIDTH, max: DOCK_MAX_WIDTH })
})

test('fitting a very tall tree does not report zero zoom', async () => {
  let percent = 0
  function ZoomProbe() {
    percent = store.useZoomPercent()
    return null
  }
  await act(async () => {
    renderer?.unmount()
    renderer = create(React.createElement(ZoomProbe))
    store.setView({ camera: { x: 0, y: 0, k: 0.003 }, width: 800, height: 600 })
  })
  assert.equal(percent, 0.3)
})
