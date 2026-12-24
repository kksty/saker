import type { Fact, Goal, Intent } from '@/lib/types'
import type { GraphModel, GraphNode } from '@/graph/model'

export type GraphTimeRange = 'all' | '1h' | '24h' | '7d' | '30d'

export const GRAPH_TIME_RANGES: readonly { id: GraphTimeRange; label: string; ms: number }[] = [
  { id: 'all', label: '全部时间', ms: 0 },
  { id: '1h', label: '近 1 小时', ms: 60 * 60 * 1000 },
  { id: '24h', label: '近 24 小时', ms: 24 * 60 * 60 * 1000 },
  { id: '7d', label: '近 7 天', ms: 7 * 24 * 60 * 60 * 1000 },
  { id: '30d', label: '近 30 天', ms: 30 * 24 * 60 * 60 * 1000 },
]

export function timeRangeMs(range: GraphTimeRange | undefined): number {
  return GRAPH_TIME_RANGES.find((item) => item.id === range)?.ms ?? 0
}

export interface GraphFilterInput {
  facts: Fact[]
  intents: Intent[]
  goals: Goal[]
}

export interface GraphFilterOptions {
  hiddenKinds?: ReadonlySet<string> | readonly string[]
  timeRange?: GraphTimeRange
  hideDone?: boolean
  hideNotes?: boolean
  keepIds?: ReadonlySet<string> | null
  onlyIds?: ReadonlySet<string> | null
  now?: number
}

export interface GraphFilterResult {
  facts: Fact[]
  intents: Intent[]
  goals: Goal[]
}

export function factInTimeRange(createdAt: string | undefined, windowMs: number, now: number): boolean {
  if (windowMs <= 0) return true
  if (!createdAt) return true
  const at = Date.parse(createdAt)
  if (!Number.isFinite(at)) return true
  return at >= now - windowMs
}

function keepOnly(ids: string[] | undefined, keep: ReadonlySet<string>): string[] | undefined {
  if (!ids) return undefined
  const next = ids.filter((id) => keep.has(id))
  return next.length === ids.length ? ids : next
}

function pruneIntentRefs(intent: Intent, factIDs: ReadonlySet<string>): Intent {
  const from = keepOnly(intent.from_fact_ids, factIDs)
  const context = keepOnly(intent.context_fact_ids, factIDs)
  const pinned = keepOnly(intent.pinned_fact_ids, factIDs)
  if (from === intent.from_fact_ids && context === intent.context_fact_ids && pinned === intent.pinned_fact_ids) {
    return intent
  }
  return {
    ...intent,
    from_fact_ids: from,
    context_fact_ids: context,
    pinned_fact_ids: pinned,
  }
}

export function filterGraphInputs(
  input: GraphFilterInput,
  options: GraphFilterOptions = {},
): GraphFilterResult {
  const hiddenKinds = new Set<string>(options.hiddenKinds ?? [])
  const windowMs = timeRangeMs(options.timeRange)
  const now = options.now ?? Date.now()
  const doneIntentIDs = options.hideDone
    ? new Set(input.intents.filter((intent) => intent.status === 'done').map((intent) => intent.id))
    : null
  const only = options.onlyIds && options.onlyIds.size > 0 ? options.onlyIds : null
  const keep = options.keepIds && options.keepIds.size > 0 ? options.keepIds : null
  const kept = (id: string): boolean => Boolean(keep?.has(id))

  const visibleIntents = input.intents.filter((intent) => {
    if (kept(`s:${intent.id}`)) return true
    if (doneIntentIDs?.has(intent.id)) return false
    if (only && !only.has(`s:${intent.id}`) && !only.has(`w:${intent.id}`)) return false
    return true
  })
  const visibleGoals = input.goals.filter((goal) => kept(`g:${goal.id}`) || !only || only.has(`g:${goal.id}`))
  const relationFacts = new Set<string>()
  for (const intent of visibleIntents) {
    for (const id of intent.from_fact_ids ?? []) relationFacts.add(id)
    for (const id of intent.context_fact_ids ?? []) relationFacts.add(id)
    for (const id of intent.pinned_fact_ids ?? []) relationFacts.add(id)
  }
  const baseFacts = input.facts.filter((fact) => {
    if (kept(`f:${fact.id}`)) return true
    if (fact.kind && hiddenKinds.has(fact.kind)) return false
    if (!factInTimeRange(fact.created_at, windowMs, now)) return false
    if (doneIntentIDs && fact.intent_id && doneIntentIDs.has(fact.intent_id)) return false
    if (only && !only.has(`f:${fact.id}`)) return false
    return true
  })
  const evidenceOwner = new Map<string, string>()
  for (const fact of baseFacts) {
    for (const evidenceID of fact.evidence_ids ?? []) {
      if (!evidenceOwner.has(evidenceID)) evidenceOwner.set(evidenceID, fact.id)
    }
  }
  for (const goal of visibleGoals) {
    if (!goal.met || goal.closed) continue
    for (const id of goal.from ?? []) relationFacts.add(id)
    const owner = goal.evidence_id ? evidenceOwner.get(goal.evidence_id) : undefined
    if (owner) relationFacts.add(owner)
  }

  const facts = baseFacts.filter((fact) => {
    if (kept(`f:${fact.id}`)) return true
    if (options.hideNotes && fact.kind === 'note' && !relationFacts.has(fact.id)) return false
    return true
  })
  const factIDs = new Set(facts.map((fact) => fact.id))

  const intents = visibleIntents.map((intent) => pruneIntentRefs(intent, factIDs))

  return { facts, intents, goals: visibleGoals }
}

export function graphNodeOrder(nodes: readonly GraphNode[]): GraphNode[] {
  return nodes.toSorted((a, b) => {
    if (a.depth !== b.depth) return a.depth - b.depth
    if (a.y !== b.y) return a.y - b.y
    if (a.x !== b.x) return a.x - b.x
    return a.id < b.id ? -1 : a.id > b.id ? 1 : 0
  })
}

export type BreadcrumbModel = Pick<GraphModel, 'nodes' | 'edges'> & {
  byId?: ReadonlyMap<string, GraphNode>
  incoming?: ReadonlyMap<string, string[]>
}

function incomingOf(model: BreadcrumbModel): ReadonlyMap<string, string[]> {
  if (model.incoming) return model.incoming
  const byId = model.byId ?? new Map(model.nodes.map((node) => [node.id, node]))
  const incoming = new Map<string, string[]>()
  for (const edge of model.edges) {
    if (!byId.has(edge.source) || !byId.has(edge.target)) continue
    const list = incoming.get(edge.target)
    if (list) list.push(edge.source)
    else incoming.set(edge.target, [edge.source])
  }
  return incoming
}

export function breadcrumbPath(model: BreadcrumbModel, id: string | null | undefined): GraphNode[] {
  if (!id) return []
  const byId = model.byId ?? new Map(model.nodes.map((node) => [node.id, node]))
  if (!byId.has(id)) return []
  if (byId.get(id)?.type === 'project') return [byId.get(id)!]
  const incoming = incomingOf(model)
  const downstream = new Map<string, string>()
  const seen = new Set<string>([id])
  const queue: string[] = [id]
  let projectID: string | null = null
  while (queue.length > 0 && !projectID) {
    const current = queue.shift()!
    const parents = (incoming.get(current) ?? []).toSorted()
    for (const parent of parents) {
      if (seen.has(parent)) continue
      seen.add(parent)
      downstream.set(parent, current)
      if (byId.get(parent)?.type === 'project') {
        projectID = parent
        break
      }
      queue.push(parent)
    }
  }
  if (!projectID) return []
  const path: GraphNode[] = []
  let cursor: string | undefined = projectID
  while (cursor) {
    const node = byId.get(cursor)
    if (node) path.push(node)
    cursor = downstream.get(cursor)
  }
  return path
}
