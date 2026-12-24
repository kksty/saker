import { useEffect, useRef, useState } from 'react'

export function useRafLoop(frame: (dt: number) => void, active = true): void {
  const latest = useRef(frame)
  latest.current = frame
  useEffect(() => {
    if (!active) return
    let id = 0
    let last = performance.now()
    const tick = (now: number) => {
      id = requestAnimationFrame(tick)
      if (document.visibilityState === 'hidden') {
        last = now
        return
      }
      const dt = Math.min(0.05, Math.max(0, (now - last) / 1000))
      last = now
      latest.current(dt)
    }
    id = requestAnimationFrame(tick)
    return () => cancelAnimationFrame(id)
  }, [active])
}

const pad = (n: number) => String(n).padStart(2, '0')

export function hms(d: Date): string {
  return `${pad(d.getHours())}:${pad(d.getMinutes())}:${pad(d.getSeconds())}`
}

export function useClock(): string
export function useClock(withDate: true): { date: string; time: string }
export function useClock(withDate?: true) {
  const [now, setNow] = useState(() => new Date())
  useEffect(() => {
    const tick = () => {
      if (document.visibilityState !== 'hidden') setNow(new Date())
    }
    const id = window.setInterval(tick, 1000)
    return () => window.clearInterval(id)
  }, [])
  return withDate ? { date: now.toLocaleDateString('zh-CN'), time: hms(now) } : hms(now)
}

export interface Fullscreen {
  active: boolean
  refused: boolean
  toggle: () => void
}

export function useFullscreen(): Fullscreen {
  const [active, setActive] = useState(() => Boolean(document.fullscreenElement))
  const [refused, setRefused] = useState(false)
  useEffect(() => {
    const changed = () => setActive(Boolean(document.fullscreenElement))
    document.addEventListener('fullscreenchange', changed)
    return () => document.removeEventListener('fullscreenchange', changed)
  }, [])
  useEffect(() => {
    if (!refused) return
    const id = window.setTimeout(() => setRefused(false), 1500)
    return () => window.clearTimeout(id)
  }, [refused])
  const toggle = () => {
    const el = document.documentElement
    try {
      if (document.fullscreenElement) {
        document.exitFullscreen().catch(() => {})
      } else if (el.requestFullscreen) {
        el.requestFullscreen().catch(() => setRefused(true))
      } else {
        setRefused(true)
      }
    } catch {
      setRefused(true)
    }
  }
  return { active, refused, toggle }
}

export function useInterval(tick: () => void, ms: number): void {
  const latest = useRef(tick)
  latest.current = tick
  useEffect(() => {
    const id = window.setInterval(() => {
      if (document.visibilityState !== 'hidden') latest.current()
    }, ms)
    return () => window.clearInterval(id)
  }, [ms])
}
