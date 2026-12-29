import { useCallback, useLayoutEffect, useRef, useState, type RefObject } from 'react'
import { readViewMemory, writeViewMemory } from './view-memory.ts'

export const LATEST_THRESHOLD_PX = 56

export function viewportAtLatest(viewport: HTMLElement | null, threshold = LATEST_THRESHOLD_PX): boolean {
  if (!viewport) return true
  return viewport.scrollHeight - viewport.scrollTop - viewport.clientHeight <= threshold
}

export function countNewRows(previous: ReadonlySet<string>, next: readonly string[]): number {
  return next.reduce((total, key) => total + Number(!previous.has(key)), 0)
}

export function scrollViewportToLatest(
  viewport: HTMLElement | null,
  behavior: ScrollBehavior = 'auto',
): void {
  if (!viewport) return
  if (typeof viewport.scrollTo === 'function') {
    viewport.scrollTo({ top: viewport.scrollHeight, behavior })
    return
  }
  viewport.scrollTop = viewport.scrollHeight
}

function sameViewport<T extends HTMLElement>(node: T): T {
  return node
}

export interface LatestScroll<T extends HTMLElement> {
  ref: RefObject<T>
  pinned: boolean
  unread: number
  jump: () => void
}

export function useLatestScroll<T extends HTMLElement>(
  itemCount: number,
  resetKey: string,
  resolveViewport: (node: T) => HTMLElement | null = sameViewport,
  externalRef?: RefObject<T>,
  itemKeys?: readonly string[],
  growingContent?: RefObject<HTMLElement>,
  remember = false,
): LatestScroll<T> {
  const memoryKey = remember ? resetKey : undefined
  const ownRef = useRef<T>(null)
  const ref = externalRef ?? ownRef
  const [pinned, setPinned] = useState(true)
  const [unread, setUnread] = useState(0)
  const pinnedRef = useRef(true)
  const previousCount = useRef(itemCount)
  const previousKeys = useRef(new Set(itemKeys))
  const resolve = useCallback(
    () => (ref.current ? resolveViewport(ref.current) : null),
    [ref, resolveViewport],
  )

  const jump = useCallback(() => {
    const viewport = resolve()
    if (!viewport) return
    pinnedRef.current = true
    setPinned(true)
    setUnread(0)
    scrollViewportToLatest(viewport, 'auto')
  }, [resolve])

  useLayoutEffect(() => {
    const viewport = resolve()
    if (!viewport) return
    const update = () => {
      if (memoryKey && !viewport.clientHeight) return
      const atLatest = viewportAtLatest(viewport)
      if (atLatest) {
        if (!pinnedRef.current) {
          pinnedRef.current = true
          setPinned(true)
        }
        setUnread(0)
        return
      }
      if (pinnedRef.current) {
        pinnedRef.current = false
        setPinned(false)
      }
    }
    const save = () => {
      if (memoryKey && viewport.clientHeight) writeViewMemory('latest', memoryKey, viewportAtLatest(viewport) ? null : viewport.scrollTop)
    }
    if (memoryKey) window.addEventListener('pagehide', save)
    update()
    viewport.addEventListener('scroll', update, { passive: true })
    return () => {
      viewport.removeEventListener('scroll', update)
      if (memoryKey) window.removeEventListener('pagehide', save)
      save()
    }
  }, [resetKey, resolve, memoryKey])

  useLayoutEffect(() => {
    previousCount.current = itemCount
    previousKeys.current = new Set(itemKeys)
    pinnedRef.current = true
    setPinned(true)
    setUnread(0)
    const run = () => {
      const viewport = resolve()
      const saved = memoryKey && readViewMemory<number>('latest', memoryKey)
      if (viewport && typeof saved === 'number') {
        viewport.scrollTop = saved
        pinnedRef.current = viewportAtLatest(viewport)
        setPinned(pinnedRef.current)
      } else if (viewport) scrollViewportToLatest(viewport)
    }
    if (memoryKey) return run()
    if (typeof requestAnimationFrame === 'function') {
      const frame = requestAnimationFrame(run)
      return () => cancelAnimationFrame(frame)
    }
    const timer = setTimeout(run, 0)
    return () => clearTimeout(timer)
  }, [resetKey, resolve, memoryKey])

  useLayoutEffect(() => {
    const delta = itemKeys ? countNewRows(previousKeys.current, itemKeys) : itemCount - previousCount.current
    previousCount.current = itemCount
    if (itemKeys) previousKeys.current = new Set(itemKeys)
    if (delta <= 0) return
    if (pinnedRef.current) {
      const viewport = resolve()
      if (viewport) scrollViewportToLatest(viewport)
      return
    }
    setUnread((current) => current + delta)
  }, [itemCount, itemKeys, resolve])

  useLayoutEffect(() => {
    const content = growingContent?.current
    const viewport = resolve()
    if (!content || !viewport || typeof ResizeObserver === 'undefined') return
    const observer = new ResizeObserver(() => {
      if (pinnedRef.current) scrollViewportToLatest(viewport)
    })
    observer.observe(content)
    observer.observe(viewport)
    return () => observer.disconnect()
  }, [growingContent, resolve])

  return { ref, pinned, unread, jump }
}
