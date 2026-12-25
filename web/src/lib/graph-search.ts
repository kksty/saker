import type { GraphEdge, GraphModel, GraphNode } from '@/graph/model'
import { graphNodeOrder } from './graph-filter.ts'
import { graphemeClusters, type GraphemeCluster } from './graphemes.ts'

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

function foldedMatch(text: string, query: string): {
  clusters: GraphemeCluster[]
  start: number
  end: number
  startCluster: number
  endCluster: number
} | null {
  const clusters = graphemeClusters(text)
  let folded = ''
  const boundary: number[] = [0]
  for (const cluster of clusters) {
    folded += cluster.text.toLocaleLowerCase()
    boundary.push(folded.length)
  }
  const needle = query.toLocaleLowerCase()
  if (!needle) return null
  const at = folded.indexOf(needle)
  if (at < 0) return null
  let startCluster = 0
  while (startCluster + 1 < boundary.length && boundary[startCluster + 1] <= at) startCluster++
  let endBoundary = startCluster + 1
  const endAt = at + needle.length
  while (endBoundary < boundary.length && boundary[endBoundary] < endAt) endBoundary++
  const endCluster = endBoundary - 1
  return {
    clusters,
    start: clusters[startCluster].start,
    end: clusters[endCluster].end,
    startCluster,
    endCluster,
  }
}

export function matchSegments(text: string, rawQuery: string): MatchSegment[] {
  const query = rawQuery.trim()
  if (!query) return [{ text, hit: false }]
  const match = foldedMatch(text, query)
  if (!match) return [{ text, hit: false }]
  const segments: MatchSegment[] = []
  if (match.start > 0) segments.push({ text: text.slice(0, match.start), hit: false })
  segments.push({ text: text.slice(match.start, match.end), hit: true })
  if (match.end < text.length) segments.push({ text: text.slice(match.end), hit: false })
  return segments
}

export function matchSnippet(
  text: string,
  rawQuery: string,
  options: { head?: number; before?: number; after?: number } = {},
): MatchSegment[] {
  const query = rawQuery.trim()
  if (!query) return [{ text, hit: false }]
  const match = foldedMatch(text, query)
  if (!match) return [{ text, hit: false }]
  const head = Math.max(0, options.head ?? 3)
  const before = Math.max(0, options.before ?? 2)
  const after = Math.max(0, options.after ?? 2)
  if (match.startCluster <= head + before) return matchSegments(text, query)
  const from = Math.max(0, match.startCluster - before)
  const to = Math.min(match.clusters.length, match.endCluster + 1 + after)
  const excerpt = match.clusters.slice(from, to).map((cluster) => cluster.text).join('')
  return [
    { text: match.clusters.slice(0, Math.min(head, match.clusters.length)).map((cluster) => cluster.text).join(''), hit: false },
    { text: '…', hit: false },
    ...matchSegments(excerpt, query),
  ]
}
