export const FOCUS_FADE_MS = 220

export interface FocusFadeState {
  set: Set<string> | null
  from: number
  start: number
  mix: number
}

export function initialFocusFade(): FocusFadeState {
  return { set: null, from: 0, start: 0, mix: 0 }
}

export function focusFadeMix(
  fade: FocusFadeState,
  target: Set<string> | null,
  eases: boolean,
  now: number,
): { mix: number; settledAt: number } {
  if (!eases || !target) {
    fade.set = null
    fade.mix = target ? 1 : 0
    return { mix: 1, settledAt: 0 }
  }
  if (fade.set !== target) {
    fade.from = fade.mix
    fade.set = target
    fade.start = now
    if (fade.from >= 1) {
      fade.mix = 1
      return { mix: 1, settledAt: 0 }
    }
  }
  const p = Math.min(1, (now - fade.start) / FOCUS_FADE_MS)
  const eased = 1 - Math.pow(1 - p, 3)
  fade.mix = fade.from + (1 - fade.from) * eased
  return { mix: fade.mix, settledAt: p < 1 ? fade.start + FOCUS_FADE_MS : 0 }
}
