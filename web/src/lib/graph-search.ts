import type { GraphEdge, GraphModel, GraphNode } from '@/graph/model'
import { graphNodeOrder } from './graph-filter.ts'

export type GraphSearchField = 'label' | 'sub' | 'id' | 'fact'

export interface GraphSearchHit {
  node: GraphNode
  rank: 0 | 1 | 2 | 3 | 4
  field: GraphSearchField
}

export interface GraphSearchResult {
  query: string
  hits: GraphSearchHit[]
  matches: Set<string> | null
}

type SearchableModel = Pick<GraphModel, 'nodes' | 'edges'>

function matchNode(node: GraphNode, needle: string): Pick<GraphSearchHit, 'rank' | 'field'> | null {
  const label = node.label.toLocaleLowerCase()
  if (label === needle) return { rank: 0, field: 'label' }
  if (label.startsWith(needle)) return { rank: 1, field: 'label' }
  if (label.includes(needle)) return { rank: 2, field: 'label' }
  if ((node.sub ?? '').toLocaleLowerCase().includes(needle)) return { rank: 3, field: 'sub' }
  if (node.id.toLocaleLowerCase().includes(needle)) return { rank: 4, field: 'id' }
  return null
}

function edgeMatches(edge: GraphEdge, needle: string): boolean {
  return Boolean(edge.label && edge.label.toLocaleLowerCase().includes(needle))
}

export interface GraphSearchExtras {
  factIndex?: ReadonlyMap<string, readonly { id: string; title?: string; summary?: string }[]>
}

export function searchGraph(model: SearchableModel, rawQuery: string, extras?: GraphSearchExtras): GraphSearchResult {
  const query = rawQuery.trim()
  if (!query) return { query: '', hits: [], matches: null }
  const needle = query.toLocaleLowerCase()
  const matches = new Set<string>()
  const ordered = graphNodeOrder(model.nodes.filter((node) => node.type !== 'ghost'))
  const hits: GraphSearchHit[] = []
  for (const node of ordered) {
    const hit = matchNode(node, needle)
    if (!hit) continue
    matches.add(node.id)
    hits.push({ node, ...hit })
  }
  for (const node of model.nodes) {
    if (node.type === 'ghost' && matchNode(node, needle)) matches.add(node.id)
  }
  for (const edge of model.edges) {
    if (edgeMatches(edge, needle)) matches.add(edge.id)
  }
  hits.sort((a, b) => a.rank - b.rank)
  return { query, hits, matches }
}

export function moveSearchIndex(current: number, count: number, delta: 1 | -1): number {
  if (count <= 0) return -1
  if (current < 0 || current >= count) return delta > 0 ? 0 : count - 1
  return Math.min(count - 1, Math.max(0, current + delta))
}

export function cycleSearchIndex(current: number, count: number, delta: 1 | -1): number {
  if (count <= 0) return -1
  if (current < 0 || current >= count) return delta > 0 ? 0 : count - 1
  return (current + delta + count) % count
}

export function searchHitKind(node: GraphNode): string {
  switch (node.type) {
    case 'fact':
      return node.kind || '事实'
    case 'step':
    case 'intent':
      return '意图'
    case 'goal':
      return '目标'
    case 'project':
      return '项目'
    case 'boundary':
      return '边界'
    default:
      return node.type
  }
}

export interface MatchSegment {
  text: string
  hit: boolean
}

export function matchSegments(text: string, rawQuery: string): MatchSegment[] {
  const query = rawQuery.trim()
  if (!query) return [{ text, hit: false }]
  const at = text.toLocaleLowerCase().indexOf(query.toLocaleLowerCase())
  if (at < 0) return [{ text, hit: false }]
  const segments: MatchSegment[] = []
  if (at > 0) segments.push({ text: text.slice(0, at), hit: false })
  segments.push({ text: text.slice(at, at + query.length), hit: true })
  if (at + query.length < text.length) segments.push({ text: text.slice(at + query.length), hit: false })
  return segments
}

export function matchSnippet(
  text: string,
  rawQuery: string,
  options: { head?: number; before?: number; after?: number } = {},
): MatchSegment[] {
  const query = rawQuery.trim()
  if (!query) return [{ text, hit: false }]
  const at = text.toLocaleLowerCase().indexOf(query.toLocaleLowerCase())
  if (at < 0) return [{ text, hit: false }]
  const head = Math.max(0, options.head ?? 3)
  const before = Math.max(0, options.before ?? 2)
  const after = Math.max(0, options.after ?? 2)
  if (at <= head + before) return matchSegments(text, query)
  const from = Math.max(0, at - before)
  const to = Math.min(text.length, at + query.length + after)
  return [
    { text: text.slice(0, head), hit: false },
    { text: '…', hit: false },
    ...matchSegments(text.slice(from, to), query),
  ]
}
