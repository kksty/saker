import { useLayoutEffect, useState } from 'react'
import type { ProjectedMessageView } from './ioa-projection'

const segmenter = new Intl.Segmenter(undefined, { granularity: 'grapheme' })

export type ConversationReveal = { key: string; body: string; startedAt: number }

export function newestIncoming(
  visible: readonly ProjectedMessageView[],
  freshKeys: ReadonlySet<string>,
): ProjectedMessageView | undefined {
  return visible.findLast(view =>
    freshKeys.has(view.key) && !view.checkpoint && view.from.id !== 'operator' &&
    view.from.id !== 'ledger' && Boolean(view.message.text?.trim()),
  )
}

export function useRevealedBody(body: string, startedAt?: number): string {
  const [frame, setFrame] = useState<{ startedAt: number; body: string; end: number }>()
  useLayoutEffect(() => {
    if (startedAt === undefined || typeof requestAnimationFrame !== 'function') return
    const start = startedAt
    const reducedMotion = window.matchMedia('(prefers-reduced-motion: reduce)')
    const duration = Math.min(1200, Math.max(240, body.length * 18))
    if (reducedMotion.matches || performance.now() >= startedAt + duration) return
    const graphemes = segmenter.segment(body)
    let request: number
    function reveal(now: number) {
      const fraction = Math.max(0, (now - start) / duration)
      const done = fraction >= 1 || reducedMotion.matches
      const index = Math.floor(fraction * body.length)
      const end = done ? body.length : (graphemes.containing(index)?.index ?? body.length)
      setFrame(current => current?.startedAt === start && current.body === body && current.end === end
        ? current
        : { startedAt: start, body, end })
      if (!done) request = requestAnimationFrame(reveal)
    }
    reveal(performance.now())
    return () => cancelAnimationFrame(request)
  }, [body, startedAt])

  return frame && frame.startedAt === startedAt && frame.body === body ? body.slice(0, frame.end) : body
}
