import type { Run } from './types.ts'

export interface WatchdogCancel {
  run: Run
  canceledAt: number
}

export interface WatchdogRedispatch {
  run: Run
  successor: Run
  at: number
}

export interface WatchdogEvents {
  canceled: WatchdogCancel[]
  redispatched: WatchdogRedispatch[]
}

function parseTime(value?: string): number | null {
  if (!value) return null
  const at = Date.parse(value)
  return Number.isFinite(at) ? at : null
}

export function watchdogEvents(runs: readonly Run[]): WatchdogEvents {
  const canceled: WatchdogCancel[] = []
  for (const run of runs) {
    if (run.cancel_cause !== 'watchdog') continue
    canceled.push({ run, canceledAt: parseTime(run.ended_at) ?? 0 })
  }
  canceled.sort((a, b) => b.canceledAt - a.canceledAt || a.run.id.localeCompare(b.run.id))

  const redispatched: WatchdogRedispatch[] = []
  for (const item of canceled) {
    const canceledAt = parseTime(item.run.ended_at)
    if (canceledAt === null) continue
    let successor: Run | undefined
    let successorAt = Number.POSITIVE_INFINITY
    for (const run of runs) {
      if (run.id === item.run.id || run.intent_id !== item.run.intent_id) continue
      const at = parseTime(run.started_at)
      if (at === null || at <= canceledAt || at >= successorAt) continue
      successor = run
      successorAt = at
    }
    if (successor) redispatched.push({ run: item.run, successor, at: successorAt })
  }
  redispatched.sort((a, b) => b.at - a.at || a.successor.id.localeCompare(b.successor.id))
  return { canceled, redispatched }
}
