import { useSyncExternalStore } from 'react'
import type { Camera } from './render'

export interface GraphView {
  camera: Camera
  width: number
  height: number
  layoutRevision?: number
}

const EMPTY_VIEW: GraphView = { camera: { x: 0, y: 0, k: 1 }, width: 0, height: 0 }

let hovered: string | null = null
let view: GraphView = EMPTY_VIEW

const hoverListeners = new Set<() => void>()
const viewListeners = new Set<() => void>()

function notify(listeners: Set<() => void>) {
  for (const listener of [...listeners]) listener()
}

function subscribeHover(listener: () => void): () => void {
  hoverListeners.add(listener)
  return () => {
    hoverListeners.delete(listener)
  }
}

function subscribeView(listener: () => void): () => void {
  viewListeners.add(listener)
  return () => {
    viewListeners.delete(listener)
  }
}

const readHovered = () => hovered
const readView = () => view

export function setHovered(id: string | null): void {
  if (id === hovered) return
  hovered = id
  notify(hoverListeners)
}

export function useHovered(): string | null {
  return useSyncExternalStore(subscribeHover, readHovered, readHovered)
}

function sameView(a: GraphView, b: GraphView): boolean {
  return (
    a.width === b.width &&
    a.height === b.height &&
    a.layoutRevision === b.layoutRevision &&
    a.camera.x === b.camera.x &&
    a.camera.y === b.camera.y &&
    a.camera.k === b.camera.k
  )
}

export function setView(next: GraphView): void {
  const snapshot: GraphView = {
    camera: { x: next.camera.x, y: next.camera.y, k: next.camera.k },
    width: next.width,
    height: next.height,
    layoutRevision: next.layoutRevision,
  }
  if (sameView(view, snapshot)) return
  view = snapshot
  notify(viewListeners)
}

export function useView(): GraphView {
  return useSyncExternalStore(subscribeView, readView, readView)
}

const readViewWidth = () => view.width

export function useViewWidth(): number {
  return useSyncExternalStore(subscribeView, readViewWidth, readViewWidth)
}

const readZoomPercent = () => view.camera.k < 0.01
  ? Math.round(view.camera.k * 1000) / 10
  : Math.round(view.camera.k * 100)

export function useZoomPercent(): number {
  return useSyncExternalStore(subscribeView, readZoomPercent, readZoomPercent)
}

export interface FramePublisher<T> {
  publish(value: T): void
  cancel(): void
  flush(): void
}

export function createFramePublisher<T>(
  publish: (value: T) => void,
  schedule: (cb: () => void) => number = (cb) => requestAnimationFrame(cb),
  cancelFrame: (handle: number) => void = (handle) => cancelAnimationFrame(handle),
): FramePublisher<T> {
  let frame = 0
  let pending: { value: T } | null = null
  const run = () => {
    frame = 0
    const at = pending
    pending = null
    if (at) publish(at.value)
  }
  return {
    publish(value) {
      pending = { value }
      if (frame === 0) frame = schedule(run)
    },
    cancel() {
      if (frame !== 0) cancelFrame(frame)
      frame = 0
      pending = null
    },
    flush() {
      if (frame !== 0) cancelFrame(frame)
      frame = 0
      const at = pending
      pending = null
      if (at) publish(at.value)
    },
  }
}
