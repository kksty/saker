import { useEffect, useLayoutEffect, useRef, type RefObject } from 'react'

const STORAGE_KEY = 'saker.viewMemory.v1'
const SCROLL_SCOPE = 'scroll'
const RESTORE_FRAMES = 150

type MemoryStore = Record<string, Record<string, unknown>>

function sessionStore(): Storage | null {
  try {
    return typeof window === 'undefined' ? null : window.sessionStorage
  } catch {
    return null
  }
}

function readStore(): MemoryStore {
  const storage = sessionStore()
  if (!storage) return {}
  try {
    const raw = storage.getItem(STORAGE_KEY)
    if (!raw) return {}
    const parsed: unknown = JSON.parse(raw)
    if (!parsed || typeof parsed !== 'object' || Array.isArray(parsed)) return {}
    return parsed as MemoryStore
  } catch {
    return {}
  }
}

function writeStore(store: MemoryStore): void {
  const storage = sessionStore()
  if (!storage) return
  try {
    storage.setItem(STORAGE_KEY, JSON.stringify(store))
  } catch {
  }
}

export function readViewMemory<T>(scope: string, key: string): T | undefined {
  if (!scope || !key) return undefined
  const bucket = readStore()[scope]
  return bucket ? (bucket[key] as T | undefined) : undefined
}

export function writeViewMemory<T>(scope: string, key: string, value: T): void {
  if (!scope || !key) return
  const store = readStore()
  const bucket = store[scope] ?? {}
  bucket[key] = value
  store[scope] = bucket
  writeStore(store)
}

export function useScrollMemory<T extends HTMLElement>(): RefObject<T> {
  const key = typeof window === 'undefined' ? '' : `${window.location.pathname}${window.location.search}`
  return useScrollMemoryOn<T>(key)
}

export function useScrollMemoryOn<T extends HTMLElement>(
  key: string,
  resolveElement?: (element: T) => HTMLElement | null,
  defaultPosition: 'start' | 'end' = 'start',
): RefObject<T> {
  const ref = useRef<T>(null)

  const finalTop = useRef(0)
  useLayoutEffect(() => {
    const el = ref.current && (resolveElement ? resolveElement(ref.current) : ref.current)
    if (!el) return
    finalTop.current = el.scrollTop
    return () => {
      if (el.isConnected) finalTop.current = el.scrollTop
    }
  }, [key, resolveElement])

  useEffect(() => {
    const el = ref.current && (resolveElement ? resolveElement(ref.current) : ref.current)
    if (!el || !key) return

    const saved = readViewMemory<number>(SCROLL_SCOPE, key)
    const remembered = typeof saved === 'number' && Number.isFinite(saved) && saved > 0
    const target = remembered
      ? saved
      : defaultPosition === 'end'
        ? Math.max(0, el.scrollHeight - el.clientHeight)
        : 0

    let restoreTimer: ReturnType<typeof setTimeout> | undefined
    let saveFrame = 0
    let disposed = false
    let restoring = target > 0
    let restored = target === 0
    let userMoved = false
    let attempts = 0
    let lastTop = el.scrollTop

    const currentTop = () => {
      if (el.isConnected) lastTop = el.scrollTop
      return lastTop
    }

    const persist = () => {
      if (disposed || restoring) return
      writeViewMemory(SCROLL_SCOPE, key, currentTop())
    }

    const frameRestore = () => {
      restoreTimer = undefined
      if (disposed || !restoring) return
      attempts += 1
      el.scrollTop = target
      lastTop = el.scrollTop
      finalTop.current = lastTop
      if (Math.abs(el.scrollTop - target) <= 1) {
        restoring = false
        restored = true
        return
      }
      if (attempts >= RESTORE_FRAMES) {
        restoring = false
        return
      }
      restoreTimer = setTimeout(frameRestore, 16)
    }

    const stopRestore = () => {
      userMoved = true
      if (restoring) restoring = false
    }

    const onScroll = () => {
      lastTop = el.scrollTop
      finalTop.current = lastTop
      if (restoring || saveFrame) return
      saveFrame = requestAnimationFrame(() => {
        saveFrame = 0
        persist()
      })
    }

    const onPageHide = () => {
      if (saveFrame) {
        cancelAnimationFrame(saveFrame)
        saveFrame = 0
      }
      persist()
    }

    const inputEvents = ['wheel', 'touchstart', 'pointerdown', 'keydown'] as const
    if (restoring) restoreTimer = setTimeout(frameRestore, 0)
    el.addEventListener('scroll', onScroll, { passive: true })
    for (const type of inputEvents) {
      window.addEventListener(type, stopRestore, { capture: true, passive: true })
    }
    window.addEventListener('pagehide', onPageHide)

    return () => {
      disposed = true
      if (restoreTimer !== undefined) clearTimeout(restoreTimer)
      if (saveFrame) cancelAnimationFrame(saveFrame)
      el.removeEventListener('scroll', onScroll)
      for (const type of inputEvents) {
        window.removeEventListener(type, stopRestore, { capture: true })
      }
      window.removeEventListener('pagehide', onPageHide)
      if (restored || userMoved) writeViewMemory(SCROLL_SCOPE, key, finalTop.current)
    }
  }, [key, resolveElement, defaultPosition])

  return ref
}

