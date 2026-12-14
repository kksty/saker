// Graph input filters and deterministic ordering.
//
// Everything here is a pure function of the snapshot arrays: filtering happens
// on the *inputs* of buildGraph, never on the built model. That is the contract
// from docs/33 §4.6/§4.7 — a hidden kind or a time window changes what is drawn,
// never what the ledger knows, and search/focus keep seeing the full model.
//
// The only subtlety is dangling references: buildGraph turns a from_fact_ids
// entry with no matching fact into a boundary node ("expand"). A fact hidden by
// a *display* filter is not missing data, so the filtered intent copy drops the
// reference instead of drawing a fake boundary. An intent whose every premise
// was filtered then starts at the project brief, which is the honest picture.

import type { Fact, Goal, Intent } from '@/lib/types'
import type { GraphModel, GraphNode } from '@/graph/model'

/** Time window for facts. `all` is the neutral default (no time filtering). */
export type GraphTimeRange = 'all' | '1h' | '24h' | '7d' | '30d'

/** Select options for the filters card; `ms` is the look-back window. */
export const GRAPH_TIME_RANGES: readonly { id: GraphTimeRange; label: string; ms: number }[] = [
  { id: 'all', label: '全部时间', ms: 0 },
  { id: '1h', label: '近 1 小时', ms: 60 * 60 * 1000 },
  { id: '24h', label: '近 24 小时', ms: 24 * 60 * 60 * 1000 },
  { id: '7d', label: '近 7 天', ms: 7 * 24 * 60 * 60 * 1000 },
  { id: '30d', label: '近 30 天', ms: 30 * 24 * 60 * 60 * 1000 },
]

/** Look-back window in ms; unknown/empty values mean "no time filtering". */
export function timeRangeMs(range: GraphTimeRange | undefined): number {
  return GRAPH_TIME_RANGES.find((item) => item.id === range)?.ms ?? 0
}

export interface GraphFilterInput {
  facts: Fact[]
  intents: Intent[]
  goals: Goal[]
}

export interface GraphFilterOptions {
  /** Fact kinds to hide (the chips in the filters card). */
  hiddenKinds?: ReadonlySet<string> | readonly string[]
  /** Fact created_at window; only facts are filtered (steps/goals carry time). */
  timeRange?: GraphTimeRange
  /** Hide finished directions and the facts they produced. */
  hideDone?: boolean
  /** Hide reference material (`note` facts) from the fact view. The intent view
   *  folds notes into their direction regardless; this is the fact view's
   *  declutter switch. Only standalone notes fold: a premise/reference/pin note
   *  stays, and the toggle reports the total note count. */
  hideNotes?: boolean
  /**
   * Nodes a deliberate selection or deep link asks to show. A display filter
   * may fold notes or a time window, but it must not make the node the operator
   * just opened disappear: keep these ids regardless of the drawing switches.
   * Ids use the render form (`f:` / `s:` / `g:`).
   */
  keepIds?: ReadonlySet<string> | null
  /**
   * 「只看这棵树」：只保留这些节点 id（`f:`/`s:`/`w:`/`g:`/`p:` 前缀）。
   * 未设或空集合 = 不筛，默认全量。集合由 `graph/chain.ts` 的 `subtree` 给出。
   */
  onlyIds?: ReadonlySet<string> | null
  /** Clock for the time window (tests inject it). */
  now?: number
}

export interface GraphFilterResult {
  facts: Fact[]
  intents: Intent[]
  goals: Goal[]
}

/**
 * A fact is in range when it has no usable timestamp (unknown time must never
 * hide a fact) or when `created_at >= now - window`. The upper bound is not
 * enforced: a clock-skewed future timestamp is not an *old* fact, and hiding
 * rows because a writer's clock is ahead would lose current work.
 */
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

/**
 * Drop references to facts that display filters removed. Returns the original
 * object when nothing changed, so untouched intents keep reference identity.
 */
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

/**
 * Filter the graph *inputs* for drawing. Never mutates the snapshot arrays and
 * never drops data anywhere but the returned copies.
 */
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
  // 空集合按「没设」处理：一次误传的空树不该把整张图清空。
  const only = options.onlyIds && options.onlyIds.size > 0 ? options.onlyIds : null
  const keep = options.keepIds && options.keepIds.size > 0 ? options.keepIds : null
  const kept = (id: string): boolean => Boolean(keep?.has(id))

  // The filtered intent set decides which notes still carry a relation. A note
  // that is a premise/reference/pin is not "reference material" the fold may
  // drop: hiding it would either orphan its direction at the project brief or
  // make the panel's context counts disagree with the ledger. Intent view folds
  // every note into its direction, so this only affects the fact map.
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
  // Facts that survive every non-note switch. The goal's drawn support line is
  // chosen from these (model.ts picks the first owner among the facts it draws),
  // so an owner outside the time window or hidden by a kind switch must not
  // keep a note the graph will never use.
  const baseFacts = input.facts.filter((fact) => {
    if (kept(`f:${fact.id}`)) return true
    if (fact.kind && hiddenKinds.has(fact.kind)) return false
    if (!factInTimeRange(fact.created_at, windowMs, now)) return false
    if (doneIntentIDs && fact.intent_id && doneIntentIDs.has(fact.intent_id)) return false
    if (only && !only.has(`f:${fact.id}`)) return false
    return true
  })
  // A goal is drawn only when met and not closed. Its support line rests on the
  // fact that owns its evidence, or on the facts the seal cited; a closed or
  // unmet goal keeps no note alive (there is no goal node to connect it to).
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
    // A deep-linked/selected node is the operator's explicit request; show it
    // even when a display switch would otherwise fold it away.
    if (kept(`f:${fact.id}`)) return true
    if (options.hideNotes && fact.kind === 'note' && !relationFacts.has(fact.id)) return false
    return true
  })
  const factIDs = new Set(facts.map((fact) => fact.id))

  const intents = visibleIntents.map((intent) => pruneIntentRefs(intent, factIDs))

  return { facts, intents, goals: visibleGoals }
}

/**
 * Deterministic list/keyboard order: shallow first, then top-to-bottom, then
 * left-to-right, then id. The id tie-break matters when nodes share a cell
 * (a step and its ghost ring) — the order must be stable across rebuilds.
 */
export function graphNodeOrder(nodes: readonly GraphNode[]): GraphNode[] {
  return nodes.toSorted((a, b) => {
    if (a.depth !== b.depth) return a.depth - b.depth
    if (a.y !== b.y) return a.y - b.y
    if (a.x !== b.x) return a.x - b.x
    return a.id < b.id ? -1 : a.id > b.id ? 1 : 0
  })
}

/** The model slice a breadcrumb needs: the built model also carries `incoming`. */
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

/**
 * The breadcrumb from the project brief to `id`: shortest upstream path, last
 * node is `id`. Returns [] when the id is unknown or no project is reachable;
 * a cycle cannot loop forever because the BFS keeps a visited set.
 */
export function breadcrumbPath(model: BreadcrumbModel, id: string | null | undefined): GraphNode[] {
  if (!id) return []
  const byId = model.byId ?? new Map(model.nodes.map((node) => [node.id, node]))
  if (!byId.has(id)) return []
  if (byId.get(id)?.type === 'project') return [byId.get(id)!]
  const incoming = incomingOf(model)
  // BFS backwards from the node. `downstream` maps parent id → child id along
  // the BFS tree, so the found project can be followed down to the target.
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
