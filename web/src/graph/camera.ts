import type { Camera } from './render'

export const OPEN_ZOOM = 1
export const MIN_ZOOM = 0.001
export const MIN_OPEN_ZOOM = 0.82

export function readableCamera(saved: Camera | null): Camera | null {
  return saved && saved.k >= MIN_ZOOM && saved.k <= 4 ? saved : null
}

export interface NodeExtent {
  x: number
  y: number
  halfW: number
  halfH: number
}

export interface Bounds {
  minX: number
  minY: number
  maxX: number
  maxY: number
}

export function cameraStorageKey(projectID: string): string {
  return `saker.graph.camera:${projectID}`
}

export function parseCamera(raw: string | null): Camera | null {
  if (!raw) return null
  let value: unknown
  try {
    value = JSON.parse(raw)
  } catch {
    return null
  }
  if (!value || typeof value !== 'object') return null
  const { x, y, k } = value as Record<string, unknown>
  if (typeof x !== 'number' || typeof y !== 'number' || typeof k !== 'number') return null
  if (!Number.isFinite(x) || !Number.isFinite(y) || !Number.isFinite(k) || k <= 0) return null
  return { x, y, k }
}

export function layoutBounds(extents: NodeExtent[]): Bounds | null {
  if (extents.length === 0) return null
  let minX = Infinity
  let minY = Infinity
  let maxX = -Infinity
  let maxY = -Infinity
  for (const e of extents) {
    minX = Math.min(minX, e.x - e.halfW)
    minY = Math.min(minY, e.y - e.halfH)
    maxX = Math.max(maxX, e.x + e.halfW)
    maxY = Math.max(maxY, e.y + e.halfH)
  }
  return { minX, minY, maxX, maxY }
}

export function openCamera(
  extents: NodeExtent[],
  width: number,
  height: number,
  zoom = OPEN_ZOOM,
): Camera | null {
  if (width <= 0 || height <= 0) return null
  const b = layoutBounds(extents)
  if (!b) return null
  const cx = (b.minX + b.maxX) / 2
  const cy = (b.minY + b.maxY) / 2
  return { k: zoom, x: width / 2 - cx * zoom, y: height / 2 - cy * zoom }
}

export interface ViewportInsets {
  left?: number
  right?: number
  bottom?: number
}

export function focusCamera(
  target: { x: number; y: number },
  width: number,
  height: number,
  currentZoom: number,
  insets: ViewportInsets = {},
  minZoom = 1,
): Camera | null {
  if (!(width > 0) || !(height > 0)) return null
  if (!Number.isFinite(target.x) || !Number.isFinite(target.y)) return null
  const inset = (value: number | undefined, axis: number) => Math.min(Math.max(value ?? 0, 0), axis * 0.6)
  const left = inset(insets.left, width)
  const right = inset(insets.right, width)
  const bottom = inset(insets.bottom, height)
  const bandW = Math.max(1, width - left - right)
  const bandH = Math.max(1, height - bottom)
  const k = Math.min(4, Math.max(0.08, Math.max(minZoom, currentZoom)))
  return {
    k,
    x: left + bandW / 2 - target.x * k,
    y: bandH / 2 - target.y * k,
  }
}

export function revealNode(
  cam: Camera,
  target: NodeExtent,
  width: number,
  height: number,
  { left = 0, right = 0, bottom = 0 }: ViewportInsets,
): Camera {
  const xRoom = width - left - right
  const yRoom = height - bottom - 64
  if (xRoom < 128 || yRoom < 96) return cam
  const shift = (at: number, half: number, start: number, room: number) => {
    const margin = Math.min(half * cam.k + 24, room / 2)
    return Math.min(Math.max(at, start + margin), start + room - margin) - at
  }
  const dx = shift(cam.x + target.x * cam.k, target.halfW, left, xRoom)
  const dy = shift(cam.y + target.y * cam.k, target.halfH, 64, yRoom)
  return dx || dy ? { ...cam, x: cam.x + dx, y: cam.y + dy } : cam
}

export function orbitOpeningCamera(radii: readonly number[], width: number, height: number): Camera | null {
  const first = radii[0]
  const outer = radii.at(-1)
  if (!first || !outer || width <= 0 || height <= 0) return null
  const room = Math.max(1, Math.min(width - 96, height - 120) / 2)
  const fit = room / outer
  const k = Math.min(1, fit >= 0.5 ? fit : Math.min(MIN_OPEN_ZOOM, room / first))
  return { x: width / 2, y: height / 2, k: Math.max(0.02, k) }
}
