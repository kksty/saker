import type { BoardItem, BoardResponse } from './types.ts'

/**
 * Findings and notes are two bounded board lists. Each is ranked inside the
 * board separately: declarations before derived rows, then created_at newest
 * first. Concatenating them (findings then notes) therefore put a note recorded
 * a minute ago after a finding from hours ago; the console, the wall feed and
 * the ion board all draw the merged list, so they share this one merge.
 *
 * `created_at` is the display order. The rank the board used internally is not
 * exposed and is nearly the same for both lists, so recomputing it here would
 * be a second, drifting rule.
 */
export function recentFacts(
  board: Pick<BoardResponse, 'recent_findings' | 'recent_notes'> | undefined,
): BoardItem[] {
  if (!board) return []
  const rows = [...(board.recent_findings ?? []), ...(board.recent_notes ?? [])]
  return rows
    .map((item, index) => ({ item, index, at: Date.parse(item.created_at) }))
    .sort((a, b) => {
      // An unparsable timestamp keeps its place at the end instead of jumping
      // to the front of the operator's list.
      const at = Number.isNaN(a.at) ? 0 : a.at
      const bt = Number.isNaN(b.at) ? 0 : b.at
      if (at !== bt) return bt - at
      return a.index - b.index
    })
    .map(({ item }) => item)
}
