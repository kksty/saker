export const DOCK_MIN_WIDTH = 300
export const DOCK_MAX_WIDTH = 760
export const DOCK_DEFAULT_WIDTH = 360
export const DOCK_KEY_STEP = 24
const DOCK_EDGE_GAP = 24
const DOCK_MIN_MAP_WIDTH = 320
export const DOCK_STORAGE_KEY = 'saker.graph.dockWidth'

export interface DockBounds {
  min: number
  max: number
}

export function dockBounds(containerWidth: number): DockBounds {
  const room = containerWidth > 0 ? containerWidth - DOCK_EDGE_GAP - DOCK_MIN_MAP_WIDTH : DOCK_MAX_WIDTH
  return {
    min: DOCK_MIN_WIDTH,
    max: Math.min(DOCK_MAX_WIDTH, Math.max(DOCK_MIN_WIDTH, room)),
  }
}

export function clampDockWidth(width: number, containerWidth: number): number {
  const { min, max } = dockBounds(containerWidth)
  if (!Number.isFinite(width)) return Math.round(Math.min(max, Math.max(min, DOCK_DEFAULT_WIDTH)))
  return Math.round(Math.min(max, Math.max(min, width)))
}

export function dockWidthFromDrag(
  startWidth: number,
  startX: number,
  clientX: number,
  containerWidth: number,
): number {
  return clampDockWidth(startWidth + (startX - clientX), containerWidth)
}
