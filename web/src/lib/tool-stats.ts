export interface ToolStatRow {
  tool: string
  local?: boolean
  calls: number
  runs: number
  completed?: number
  failures?: number
  duration_ms?: number
  error_kinds?: { label: string; count: number }[]
  last_at?: string
}

export type ToolSort = 'calls' | 'failures' | 'duration' | 'recent'

export interface ToolSortOption {
  id: ToolSort
  label: string
}

export const TOOL_SORTS: readonly ToolSortOption[] = [
  { id: 'calls', label: '调用次数' },
  { id: 'failures', label: '失败率' },
  { id: 'duration', label: '平均耗时' },
  { id: 'recent', label: '最近调用' },
]

export function failureRate(row: ToolStatRow): number | null {
  const done = row.completed ?? 0
  if (done <= 0) return null
  return (row.failures ?? 0) / done
}

export function averageMs(row: ToolStatRow): number | null {
  const done = row.completed ?? 0
  const total = row.duration_ms ?? 0
  if (done <= 0 || total <= 0) return null
  return total / done
}

export function formatRate(rate: number | null): string {
  if (rate === null) return '—'
  const pct = rate * 100
  return `${pct >= 10 ? Math.round(pct) : pct.toFixed(1)}%`
}

export function formatMs(ms: number | null): string {
  if (ms === null) return '—'
  if (ms < 1) return '<1ms'
  if (ms < 1000) return `${Math.round(ms)}ms`
  if (ms < 60_000) return `${(ms / 1000).toFixed(ms < 10_000 ? 1 : 0)}s`
  const minutes = Math.floor(ms / 60_000)
  const seconds = Math.round((ms % 60_000) / 1000)
  return seconds ? `${minutes}m${String(seconds).padStart(2, '0')}s` : `${minutes}m`
}

function lastAt(row: ToolStatRow): number {
  if (!row.last_at) return Number.NEGATIVE_INFINITY
  const at = Date.parse(row.last_at)
  return Number.isFinite(at) ? at : Number.NEGATIVE_INFINITY
}

export function sortToolRows(rows: readonly ToolStatRow[], sort: ToolSort): ToolStatRow[] {
  const byName = (a: ToolStatRow, b: ToolStatRow) => (a.tool < b.tool ? -1 : a.tool > b.tool ? 1 : 0)
  const tie = (a: ToolStatRow, b: ToolStatRow) => {
    if (a.calls !== b.calls) return b.calls - a.calls
    return byName(a, b)
  }
  return [...rows].sort((a, b) => {
    switch (sort) {
      case 'failures': {
        const ra = failureRate(a)
        const rb = failureRate(b)
        if (ra === null && rb === null) return tie(a, b)
        if (ra === null) return 1
        if (rb === null) return -1
        if (ra !== rb) return rb - ra
        return tie(a, b)
      }
      case 'duration': {
        const da = averageMs(a)
        const db = averageMs(b)
        if (da === null && db === null) return tie(a, b)
        if (da === null) return 1
        if (db === null) return -1
        if (da !== db) return db - da
        return tie(a, b)
      }
      case 'recent': {
        const ta = lastAt(a)
        const tb = lastAt(b)
        if (ta !== tb) return tb - ta
        return tie(a, b)
      }
      default:
        return tie(a, b)
    }
  })
}

export const TOOL_ROWS_VISIBLE = 10
