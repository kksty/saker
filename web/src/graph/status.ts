import type { Intent } from '../lib/types.ts'

export const INTENT_STATUS_TINT: Record<string, string> = {
  pending: 'border-warning/20 bg-warning/12 text-warning',
  waiting: 'border-warning/20 bg-warning/12 text-warning',
  running: 'border-primary/25 bg-primary/12 text-primary',
  done: 'border-success/20 bg-success/12 text-success',
  parked: 'border-border bg-surface-2 text-ink-3',
}

export const INTENT_STATUS_DOT: Record<string, string> = {
  pending: 'bg-warning',
  waiting: 'bg-warning',
  running: 'bg-primary',
  done: 'bg-success',
  parked: 'bg-ink-3',
}

const INTENT_STOPPED_TINT = 'border-stopped/25 bg-stopped/12 text-stopped'
const INTENT_STOPPED_DOT = 'bg-stopped'

export const INTENT_STOPPED_LABEL = '已停止'

export function intentStopped(
  intent?: Pick<Intent, 'status' | 'stopped_by' | 'stopped_reason'>,
): boolean {
  return intent?.status === 'pending' && Boolean(intent.stopped_by || intent.stopped_reason)
}

export function intentStatusTint(status?: string, stopped?: boolean): string | undefined {
  if (!status) return undefined
  if (stopped && status === 'pending') return INTENT_STOPPED_TINT
  return INTENT_STATUS_TINT[status]
}

export function intentStatusDot(status?: string, stopped?: boolean): string | undefined {
  if (!status) return undefined
  if (stopped && status === 'pending') return INTENT_STOPPED_DOT
  return INTENT_STATUS_DOT[status]
}
