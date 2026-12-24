export const GRAPH_CANVAS_TESTID = 'graph-canvas'

export function focusGraphCanvas(): void {
  if (typeof window === 'undefined') return
  window.requestAnimationFrame(() => {
    document
      .querySelector<HTMLElement>(`[data-testid="${GRAPH_CANVAS_TESTID}"]`)
      ?.focus({ preventScroll: true })
  })
}

export function isTypingTarget(target: EventTarget | null): boolean {
  if (typeof HTMLElement === 'undefined' || !(target instanceof HTMLElement)) return false
  const tag = target.tagName
  if (tag === 'INPUT' || tag === 'TEXTAREA' || tag === 'SELECT') return true
  return target.isContentEditable
}

export function isEscapeToClose(event: {
  key: string
  defaultPrevented: boolean
  target: EventTarget | null
}): boolean {
  return event.key === 'Escape' && !event.defaultPrevented && !isTypingTarget(event.target)
}

export function closeAndFocusCanvas(close: () => void): void {
  close()
  focusGraphCanvas()
}
