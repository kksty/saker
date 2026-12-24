import type { GraphRead } from './api.ts'

export const GRAPH_PAGE_LIMIT = 3000
export const GRAPH_PAGE_MAX_BYTES = 4 << 20
export const GRAPH_ALL_MAX_PAGES = 200
export const GRAPH_FOCUS_MAX_PAGES = 2

export function collectGraphPages(pages: readonly [GraphRead, ...GraphRead[]]): GraphRead {
  if (pages.length === 1) return pages[0]
  const last = pages[pages.length - 1]
  const merge = <T>(read: (page: GraphRead) => readonly T[] | undefined, key: (row: T) => string): T[] => {
    const rows = new Map<string, T>()
    for (const page of pages) {
      for (const row of read(page) ?? []) rows.set(key(row), row)
    }
    return [...rows.values()]
  }
  const id = (row: { id: string }) => row.id
  const total = (key: 'intents_total' | 'facts_total' | 'goals_total' | 'edges_total' | 'boundary_total') =>
    pages.findLast((page) => page[key] !== undefined)?.[key]
  return {
    ...last,
    facts: merge((page) => page.facts, id),
    intents: merge((page) => page.intents, id),
    goals: merge((page) => page.goals, id),
    edges: merge((page) => page.edges, (e) => JSON.stringify([e.source, e.target, e.kind])),
    boundary: merge((page) => page.boundary, id),
    details: pages.some((page) => page.details) ? merge((page) => page.details, id) : undefined,
    fact_meta: pages.some((page) => page.fact_meta) ? merge((page) => page.fact_meta, id) : undefined,
    intents_total: total('intents_total'),
    facts_total: total('facts_total'),
    goals_total: total('goals_total'),
    edges_total: total('edges_total'),
    boundary_total: total('boundary_total'),
  }
}

export function mergeGraphPages(a: GraphRead, b: GraphRead): GraphRead {
  return collectGraphPages([a, b])
}

export function graphPageKey(page: Pick<GraphRead, 'snapshot_version'>): string {
  return `${page.snapshot_version.epoch}:${page.snapshot_version.seq}`
}

export function graphNodeCount(
  page: Pick<GraphRead, 'facts' | 'intents' | 'goals'>,
): number {
  return page.facts.length + page.intents.length + page.goals.length
}

export function graphSelectionRoot(selected: string | null | undefined): string {
  if (!selected || selected.includes('->')) return ''
  if (selected.startsWith('f:')) return `fact:${selected.slice(2)}`
  if (selected.startsWith('s:')) return `intent:${selected.slice(2)}`
  return ''
}

export function graphHasRoot(
  page: Pick<GraphRead, 'facts' | 'intents' | 'goals' | 'boundary'>,
  root: string,
): boolean {
  const sep = root.indexOf(':')
  if (sep <= 0) return root ? page.boundary.some((b) => b.id === root) : false
  const kind = root.slice(0, sep)
  const id = root.slice(sep + 1)
  if (!id) return false
  if (kind === 'fact' && page.facts.some((f) => f.id === id)) return true
  if (kind === 'intent' && page.intents.some((it) => it.id === id)) return true
  if (kind === 'goal' && page.goals.some((g) => g.id === id)) return true
  return page.boundary.some((b) => b.id === root)
}


