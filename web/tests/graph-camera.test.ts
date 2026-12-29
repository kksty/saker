import { test } from 'node:test'
import assert from 'node:assert/strict'
import {
  OPEN_ZOOM,
  orbitOpeningCamera,
  readableCamera,
  cameraStorageKey,
  focusCamera,
  revealNode,
  layoutBounds,
  openCamera,
  parseCamera,
  type NodeExtent,
} from '../src/graph/camera.ts'

function extent(x: number, y: number, halfW = 37, halfH = 37): NodeExtent {
  return { x, y, halfW, halfH }
}

test('openCamera keeps a fixed zoom instead of shrinking a large graph to fit the canvas', () => {
  const small = [extent(0, 0), extent(120, 60)]
  const huge = [extent(0, 0), extent(9000, 4000)]
  const a = openCamera(small, 800, 600)
  const b = openCamera(huge, 800, 600)
  assert.ok(a && b)
  assert.equal(a.k, OPEN_ZOOM)
  assert.equal(b.k, OPEN_ZOOM)
})

test('openCamera centres the drawn layout in the viewport', () => {
  const cam = openCamera([extent(100, 0), extent(300, 40)], 800, 600)
  assert.ok(cam)
  assert.equal(cam.k, OPEN_ZOOM)
  assert.equal(cam.x, 800 / 2 - 200 * OPEN_ZOOM)
  assert.equal(cam.y, 600 / 2 - 20 * OPEN_ZOOM)
})

test('openCamera waits until both a layout and a canvas exist', () => {
  assert.equal(openCamera([], 800, 600), null)
  assert.equal(openCamera([extent(0, 0)], 0, 600), null)
  assert.equal(openCamera([extent(0, 0)], 800, 0), null)
})

test('layoutBounds spans every drawn extent', () => {
  const bounds = layoutBounds([extent(100, 20, 10, 5), extent(-40, -60, 8, 12)])
  assert.ok(bounds)
  assert.equal(bounds.minX, -48)
  assert.equal(bounds.maxX, 110)
  assert.equal(bounds.minY, -72)
  assert.equal(bounds.maxY, 25)
  assert.equal(layoutBounds([]), null)
})

test('parseCamera accepts only a well-formed saved view', () => {
  assert.deepEqual(parseCamera('{"x":12,"y":-3,"k":1.5}'), { x: 12, y: -3, k: 1.5 })
  assert.equal(parseCamera(null), null)
  assert.equal(parseCamera(''), null)
  assert.equal(parseCamera('not json'), null)
  assert.equal(parseCamera('null'), null)
  assert.equal(parseCamera('{"x":1,"y":2}'), null)
  assert.equal(parseCamera('{"x":1,"y":2,"k":0}'), null)
  assert.equal(parseCamera('{"x":1,"y":2,"k":-2}'), null)
  assert.equal(parseCamera('{"x":"1","y":2,"k":1}'), null)
})

test('focusCamera centres a search hit in the band the floating cards leave visible', () => {
  const cam = focusCamera({ x: 100, y: 50 }, 1000, 600, 1, { left: 200, right: 300, bottom: 100 })
  assert.ok(cam)
  assert.equal(cam.k, 1)
  assert.equal(cam.x, 450 - 100, 'the hit sits at the band centre, not the canvas centre')
  assert.equal(cam.y, 250 - 50)
})

test('focusCamera raises a zoomed-out map to a readable zoom but keeps a closer view', () => {
  assert.equal(focusCamera({ x: 0, y: 0 }, 800, 600, 0.3)?.k, 1)
  assert.equal(focusCamera({ x: 0, y: 0 }, 800, 600, 2.4)?.k, 2.4)
  assert.equal(focusCamera({ x: 0, y: 0 }, 800, 600, 9)?.k, 4, 'the canvas zoom cap still applies')
  assert.equal(focusCamera({ x: 0, y: 0 }, 800, 600, 0.01)?.k, 1, 'minZoom wins over an absurd current zoom')
})

test('focusCamera clamps insets and refuses a missing canvas', () => {
  const cam = focusCamera({ x: 0, y: 0 }, 1000, 600, 1, { left: 5000, right: 5000 })
  assert.ok(cam)
  assert.equal(cam.x, 600.5, 'left is capped at 600 and the right inset only shrinks the band')
  assert.equal(cam.y, 300)
  assert.equal(focusCamera({ x: 0, y: 0 }, 0, 600, 1), null)
  assert.equal(focusCamera({ x: 0, y: 0 }, 800, 0, 1), null)
  assert.equal(focusCamera({ x: Number.NaN, y: 0 }, 800, 600, 1), null)
})

test('cameraStorageKey keeps one camera per project', () => {
  assert.notEqual(cameraStorageKey('proj-a'), cameraStorageKey('proj-b'))
  assert.match(cameraStorageKey('proj-a'), /proj-a/)
})

test('returning to a large graph restores the full interactive zoom range', () => {
  const camera = { x: 21, y: 13, k: 0.04 }
  assert.deepEqual(readableCamera(camera), camera)
  assert.equal(readableCamera({ ...camera, k: 0.001 })?.k, 0.001)
  assert.equal(readableCamera({ ...camera, k: 0.0009 }), null)
  assert.equal(readableCamera({ ...camera, k: 5 }), null)
  assert.deepEqual(readableCamera({ ...camera, k: 1.2 }), { ...camera, k: 1.2 })
})

test('orbit opens around the hub with the first ring in view', () => {
  assert.deepEqual(orbitOpeningCamera([160, 800], 1000, 720), { x: 500, y: 360, k: 0.82 })
  assert.deepEqual(orbitOpeningCamera([600, 1200], 1000, 720), { x: 500, y: 360, k: 0.5 })
  assert.deepEqual(orbitOpeningCamera([160, 500], 1000, 720), { x: 500, y: 360, k: 0.6 })
  assert.equal(orbitOpeningCamera([], 1000, 720), null)
})

test('opening a node panel reveals the selected card without zooming or moving an already visible node', () => {
  const cam = { x: 0, y: 10, k: 1.5 }
  const insets = { left: 160, right: 404, bottom: 40 }
  const target = extent(620, 200)
  const moved = revealNode(cam, target, 1100, 600, insets)
  assert.equal(moved.k, cam.k)
  assert.equal(moved.y, cam.y)
  assert.ok(moved.x + (target.x + target.halfW) * moved.k < 1100 - 404)
  assert.equal(revealNode(moved, target, 1100, 600, insets), moved)
  assert.equal(revealNode(cam, extent(260, 200), 1100, 600, insets), cam)
  assert.equal(revealNode(cam, target, 390, 640, insets), cam)
})
