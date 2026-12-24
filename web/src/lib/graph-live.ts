export interface GraphVersion {
  epoch: string
  seq: number
}

export const LIVE_RELOAD_MIN_MS = 3000
export const LIVE_RELOAD_DELAY_MS = 800

export function hasNewContent(
  snapshot?: GraphVersion,
  watermark?: GraphVersion,
  pending = 0,
): boolean {
  if (!snapshot || !watermark || !watermark.epoch) return false
  if (watermark.epoch !== snapshot.epoch) return true
  return watermark.seq > snapshot.seq && pending > 0
}

export function shouldLiveReload(input: {
  live: boolean
  hidden: boolean
  loading: boolean
  hasNewChanges: boolean
}): boolean {
  return input.live && !input.hidden && !input.loading && input.hasNewChanges
}

export function liveReloadDelay(
  now: number,
  lastReloadAt: number,
  minInterval = LIVE_RELOAD_MIN_MS,
  settle = LIVE_RELOAD_DELAY_MS,
): number {
  return Math.max(settle, minInterval - (now - lastReloadAt))
}
