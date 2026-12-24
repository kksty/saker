import { useEffect, useRef, useState } from 'react'
import { cn } from '@cyber/theme'
import { freshnessOf, type FreshnessState, type FreshnessTone } from '@/lib/freshness'

const TONE_DOT: Record<FreshnessTone, string> = {
  idle: 'bg-ink-3/50',
  live: 'bg-success',
  stale: 'bg-warning',
  lost: 'bg-destructive',
}

export function FreshnessPill({
  state,
  intervalMs,
  label,
  className,
}: {
  state: FreshnessState
  intervalMs: number
  label?: string
  className?: string
}) {
  const [now, setNow] = useState(() => Date.now())
  useEffect(() => {
    const timer = window.setInterval(() => setNow(Date.now()), 1000)
    return () => window.clearInterval(timer)
  }, [])
  const freshness = freshnessOf(state, intervalMs, now)
  const live = freshness.tone === 'live'
  const [announcement, setAnnouncement] = useState('')
  const lastTone = useRef<FreshnessTone | null>(null)
  useEffect(() => {
    if (lastTone.current === freshness.tone) return
    lastTone.current = freshness.tone
    setAnnouncement(`${label ? `${label}：` : ''}${freshness.label}`)
  }, [freshness.tone, freshness.label, label])
  return (
    <span
      role="group"
      title={freshness.detail}
      className={cn(
        'flex min-w-0 items-center gap-1.5 px-1 py-0.5 text-[11px] leading-relaxed',
        freshness.tone === 'lost' || freshness.tone === 'stale' ? 'font-medium text-warning' : 'text-ink-3',
        className,
      )}
      data-testid="freshness-pill"
      data-tone={freshness.tone}
    >
      <span
        aria-hidden="true"
        className={cn('h-1.5 w-1.5 shrink-0 rounded-full', TONE_DOT[freshness.tone], live && 'motion-safe:animate-pulse')}
      />
      <span className="min-w-0 truncate">
        {label ? `${label} · ` : ''}
        {freshness.label}
      </span>
      <span className="sr-only" role="status" aria-live="polite">{announcement}</span>
    </span>
  )
}
