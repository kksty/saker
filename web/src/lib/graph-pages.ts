// Pure page algebra for the graph snapshot reader.
//
// Kept free of React and of the `api` runtime module so `node --test` can load
// it directly (Node strips the type-only import). The hook in graph-data.ts
// owns effects and requests; everything that can be decided from page data
// alone lives here and is tested in tests/graph-data.test.ts.

import type { GraphRead } from './api.ts'

/**
 * Rows one page asks for, per stream (nodes / edges / boundary references).
 * The server clamps at 3000 rows for `projection=graph` (500 for every other
 * read) *and* bounds every page by a byte budget, so a page can come back
 * shorter than this; the reader must therefore page until the snapshot reports
 * `has_more: false`, never until the row count adds up.
 */
export const GRAPH_PAGE_LIMIT = 3000
/**
 * Byte budget one page asks the server for. The server bounds every page by
 * rows *and* bytes; with `projection=graph` (body fields already dropped) it
 * accepts up to 4 MiB, so a whole engagement is a handful of requests instead
 * of dozens of 128 KiB pages. The reader still pages until `has_more: false`:
 * the budget only decides where a page is cut, not whether the read is whole.
 */
export const GRAPH_PAGE_MAX_BYTES = 4 << 20
/**
 * Safety cap for the full-snapshot read. The map shows the whole ledger, so the
 * reader keeps paging until the snapshot is exhausted; this only stops a
 * pathological (or buggy) server from looping forever.
 */
export const GRAPH_ALL_MAX_PAGES = 200
/** A deep link is located with at most two pages: it asks for one neighborhood. */
export const GRAPH_FOCUS_MAX_PAGES = 2

/** Merge a complete read (or its consistent prefix) in one pass. */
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

/** Merge a pair of pages of the same snapshot. The later row wins by identity. */
export function mergeGraphPages(a: GraphRead, b: GraphRead): GraphRead {
  return collectGraphPages([a, b])
}

/** Snapshot identity of a page: pages of one snapshot share this key. */
export function graphPageKey(page: Pick<GraphRead, 'snapshot_version'>): string {
  return `${page.snapshot_version.epoch}:${page.snapshot_version.seq}`
}

/** Nodes a graph page contributes: facts + intents + goals (steps are derived). */
export function graphNodeCount(
  page: Pick<GraphRead, 'facts' | 'intents' | 'goals'>,
): number {
  return page.facts.length + page.intents.length + page.goals.length
}

/**
 * The snapshot root a graph selection asks the reader to focus, or '' for "do
 * not re-root".
 *
 * A selection is either a node id (`f:<fact>` / `s:<intent>`) or an edge id
 * (`<source>-><target>:<kind>:<intent>`). Only a node can be a root. An edge id
 * starts with its source's node id, so parsing it by prefix turned every edge
 * click into a fetch for a bogus `fact:f_…->s:…` focus root; the server has no
 * such record, and the whole map was swapped for the empty neighborhood around
 * it — a black canvas until 全图概览 was clicked.
 */
export function graphSelectionRoot(selected: string | null | undefined): string {
  // The edge id embeds its arrow; a node id never does.
  if (!selected || selected.includes('->')) return ''
  if (selected.startsWith('f:')) return `fact:${selected.slice(2)}`
  if (selected.startsWith('s:')) return `intent:${selected.slice(2)}`
  return ''
}

/**
 * Whether a deep-link root (`fact:<id>` / `intent:<id>` / `goal:<id>`) is on
 * the merged pages. Used to stop the two-page focus fetch as soon as the target
 * has been located.
 */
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
  // Boundary references keep the wire form (`fact:old`), which is also a root
  // the operator can deep-link to.
  return page.boundary.some((b) => b.id === root)
}


