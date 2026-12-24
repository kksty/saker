import { useCallback, useEffect, useRef, useState } from 'react'
import type { KeyboardEvent as ReactKeyboardEvent, PointerEvent as ReactPointerEvent } from 'react'
import {
  DOCK_DEFAULT_WIDTH,
  DOCK_KEY_STEP,
  DOCK_STORAGE_KEY,
  clampDockWidth,
  dockBounds,
  dockWidthFromDrag,
  type DockBounds,
} from './dock-width'

export interface DockSize extends DockBounds {
  width: number
  resizing: boolean
  onResizeStart: (event: ReactPointerEvent<HTMLElement>) => void
  onResizeKey: (event: ReactKeyboardEvent<HTMLElement>) => void
}

function surfaceWidth(containerWidth: number | undefined): number {
  if (typeof containerWidth === 'number' && Number.isFinite(containerWidth) && containerWidth > 0) {
    return containerWidth
  }
  return typeof window === 'undefined' ? 0 : window.innerWidth || 0
}

function readStoredWidth(): number {
  try {
    const raw = window.localStorage.getItem(DOCK_STORAGE_KEY)
    const parsed = raw === null || raw.trim() === '' ? NaN : Number(raw)
    return Number.isFinite(parsed) ? parsed : DOCK_DEFAULT_WIDTH
  } catch {
    return DOCK_DEFAULT_WIDTH
  }
}

function writeStoredWidth(width: number) {
  try {
    window.localStorage.setItem(DOCK_STORAGE_KEY, String(width))
  } catch {
  }
}

export function useDockSize(containerWidth?: number): DockSize {
  const [stored, setStored] = useState(readStoredWidth)
  const [resizing, setResizing] = useState(false)
  const surfaceRef = useRef(surfaceWidth(containerWidth))
  surfaceRef.current = surfaceWidth(containerWidth)
  const width = clampDockWidth(stored, surfaceRef.current)
  const widthRef = useRef(width)
  widthRef.current = width
  const stopRef = useRef<(() => void) | null>(null)

  useEffect(() => () => stopRef.current?.(), [])

  const onResizeStart = useCallback((event: ReactPointerEvent<HTMLElement>) => {
    if (event.pointerType === 'mouse' && event.button !== 0) return
    event.preventDefault()
    const startX = event.clientX
    const startWidth = widthRef.current
    let latest = startWidth
    setResizing(true)
    const move = (e: PointerEvent) => {
      latest = dockWidthFromDrag(startWidth, startX, e.clientX, surfaceRef.current)
      setStored(latest)
    }
    const end = () => {
      window.removeEventListener('pointermove', move)
      window.removeEventListener('pointerup', end)
      window.removeEventListener('pointercancel', end)
      window.removeEventListener('blur', end)
      stopRef.current = null
      setResizing(false)
      writeStoredWidth(latest)
    }
    stopRef.current = end
    window.addEventListener('pointermove', move)
    window.addEventListener('pointerup', end)
    window.addEventListener('pointercancel', end)
    window.addEventListener('blur', end)
  }, [])

  const onResizeKey = useCallback((event: ReactKeyboardEvent<HTMLElement>) => {
    const step = event.key === 'ArrowLeft' ? DOCK_KEY_STEP : event.key === 'ArrowRight' ? -DOCK_KEY_STEP : 0
    if (step === 0) return
    event.preventDefault()
    const next = clampDockWidth(widthRef.current + step, surfaceRef.current)
    setStored(next)
    writeStoredWidth(next)
  }, [])

  return { width, resizing, ...dockBounds(surfaceRef.current), onResizeStart, onResizeKey }
}

export function DockResizeHandle({ dock }: { dock: DockSize }) {
  return (
    <div
      role="separator"
      aria-orientation="vertical"
      aria-label="调整右侧面板宽度"
      aria-valuemin={dock.min}
      aria-valuemax={dock.max}
      aria-valuenow={dock.width}
      title="左右拖动调整宽度（← → 也可）"
      tabIndex={0}
      onPointerDown={dock.onResizeStart}
      onKeyDown={dock.onResizeKey}
      className="saker-dock-handle group absolute inset-y-0 left-0 z-20 cursor-col-resize touch-none select-none outline-none"
    >
      <span
        aria-hidden="true"
        className={`absolute inset-y-1 left-0 w-0.5 rounded-full transition-colors ${
          dock.resizing ? 'bg-primary/70' : 'bg-transparent group-hover:bg-hairline group-focus-visible:bg-ring/70'
        }`}
      />
    </div>
  )
}
