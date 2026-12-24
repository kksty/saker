import type { BoardItem, BoardResponse } from './types.ts'

export function recentFacts(
  board: Pick<BoardResponse, 'recent_findings' | 'recent_notes'> | undefined,
): BoardItem[] {
  if (!board) return []
  const rows = [...(board.recent_findings ?? []), ...(board.recent_notes ?? [])]
  return rows
    .map((item, index) => ({ item, index, at: Date.parse(item.created_at) }))
    .sort((a, b) => {
      const at = Number.isNaN(a.at) ? 0 : a.at
      const bt = Number.isNaN(b.at) ? 0 : b.at
      if (at !== bt) return bt - at
      return a.index - b.index
    })
    .map(({ item }) => item)
}
