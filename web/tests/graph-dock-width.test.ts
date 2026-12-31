import { test } from 'node:test'
import assert from 'node:assert/strict'
import {
  DOCK_DEFAULT_WIDTH,
  DOCK_MAX_WIDTH,
  DOCK_MIN_WIDTH,
  clampDockWidth,
  dockBounds,
  dockWidthFromDrag,
} from '../src/components/graph/dock-width.ts'

test('the dock leaves room for the map and never gets unreadably narrow', () => {
  assert.deepEqual(dockBounds(1920), { min: DOCK_MIN_WIDTH, max: DOCK_MAX_WIDTH })
  assert.deepEqual(dockBounds(900), { min: DOCK_MIN_WIDTH, max: 900 - 24 - 320 })
  assert.deepEqual(dockBounds(600), { min: DOCK_MIN_WIDTH, max: DOCK_MIN_WIDTH })
  assert.deepEqual(dockBounds(0), { min: DOCK_MIN_WIDTH, max: DOCK_MAX_WIDTH })
})

test('a width is clamped into the bounds, garbage falls back to the default', () => {
  assert.equal(DOCK_DEFAULT_WIDTH, 330)
  assert.equal(clampDockWidth(404, 1440), 404)
  assert.equal(clampDockWidth(360, 1440), 360)
  assert.equal(clampDockWidth(120, 1440), DOCK_MIN_WIDTH)
  assert.equal(clampDockWidth(4000, 1440), DOCK_MAX_WIDTH)
  assert.equal(clampDockWidth(700, 900), 556)
  assert.equal(clampDockWidth(Number.NaN, 1440), DOCK_DEFAULT_WIDTH)
  assert.equal(clampDockWidth(Number.POSITIVE_INFINITY, 1440), DOCK_DEFAULT_WIDTH)
  assert.equal(clampDockWidth(360.4, 1440), 360)
})

test('dragging the left edge widens when the pointer moves left', () => {
  assert.equal(dockWidthFromDrag(360, 1000, 900, 1440), 460)
  assert.equal(dockWidthFromDrag(460, 1000, 1100, 1440), 360)
  assert.equal(dockWidthFromDrag(360, 1000, 1100, 1440), DOCK_MIN_WIDTH)
  assert.equal(dockWidthFromDrag(360, 1000, 1200, 1440), DOCK_MIN_WIDTH)
  assert.equal(dockWidthFromDrag(740, 1000, -1000, 1440), DOCK_MAX_WIDTH)
  assert.equal(dockWidthFromDrag(740, 1000, -1000, 900), 556)
})
