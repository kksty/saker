// Intent-level graph: the readable view of a large engagement.
//
// At this project's scale the fact graph is not a picture. A real ledger has
// 1474 fact-level nodes (1185 facts, 288 directions, 1 goal) and 2408 edges, 33
// chain layers deep, and 84% of the facts are `note` — the shape of the work
// drowns in reference material. The unit that *is* readable is the direction:
// "which intent led to which, where is the break, where did something get
// found". So the map draws directions and folds their produced facts into the
// direction node, and the fact graph stays one click away for the detail.
//
// This module is pure: it takes the snapshot rows the page already received and
// returns a GraphModel the existing canvas/layout/panels already know how to
// draw. No backend field is invented and no row is dropped silently — every
// hidden fact is still reachable through its direction's panel, the fact view,
// or its deep link.
//
// The aggregation contract (the tests in tests/graph-aggregate.test.ts pin it):
//
//   produces   intent → its produced facts (fact.intent_id). Counted on the
//              direction node, never drawn as an edge: it is the node's payload.
//   premise    a fact the direction mounted (from_fact_ids) or a ledger premise
//              relation → producer intent → consuming intent. The hard gate.
//   reference  a read-only relation (context_fact_ids / ledger reference) →
//              producer intent → consuming intent. Same edge, own count.
//   pin        a pinned read (pinned_fact_ids / ledger pin) → same edge, own
//              count. A pair of intents joined by several facts is ONE edge
//              carrying per-kind fact counts, not N lines.
//   supports   a fact → goal support relation → producer intent → goal.
//
// Facts without a producer direction (no intent_id, or an intent the snapshot
// does not carry) are folded into one pseudo node so their references are not
// silently turned into roots: the edge is still drawn, the count is visible, and
// the fact view remains the place to inspect them.

import type { Fact, Goal, Intent, ProjectInfo, Run } from '@/lib/types'
import {
  intentOrigin,
  stepID,
  type EdgeKind,
  type GraphEdge,
  type GraphModel,
  type GraphNode,
  type IntentOrigin,
} from './model.ts'
import { intentStopped } from './status.ts'

/** Fact kinds that count as a finding on the intent node (everything the
 *  operator would open a case for). `note` is reference material and `host` is
 *  engagement context, so neither is a finding. */
export const FINDING_FACT_KINDS: ReadonlySet<string> = new Set([
  'vuln',
  'cred',
  'loot',
  'artifact',
  'service',
])

/** The unassigned-fact pseudo node. Not a ledger id: it exists only on the
 *  intent map, so it can never be deep-linked or expanded. */
export const UNASSIGNED_ID = 'u:unassigned'

/** One snapshot row of the relation stream (`/api/graph` edges). */
export interface RelationRow {
  source: string
  target: string
  kind: string
}

export interface IntentSnapshot {
  facts: readonly Fact[]
  intents: readonly Intent[]
  goals: readonly Goal[]
  /** Ledger relation rows (`fact:`/`intent:`/`goal:` prefixed ids). */
  edges?: readonly RelationRow[]
  project?: ProjectInfo
  /** Runs are only read for the per-direction warnings/model badges. */
  runs?: readonly Run[]
  defaultModel?: string
}

/** Drawing-only options of the intent graph. The ledger is never cut. */
export interface IntentGraphOptions {
  /** Direction statuses to keep. Empty/undefined = every status. */
  statuses?: readonly string[]
  /** Keep only directions that produced at least one finding. */
  onlyFindings?: boolean
  /** Fold finished directions into their upstream direction. */
  foldDone?: boolean
  /** Fold directions deeper than this layer (0 = no depth fold). */
  foldDepth?: number
}

/** Counters the page shows next to the view switch and in the legend. */
export interface IntentGraphStats {
  /** Directions in the snapshot. */
  intentTotal: number
  /** Directions drawn on the map. */
  intentShown: number
  /** Directions folded away (still reachable by turning the fold off). */
  intentHidden: number
  /** Direction→direction edges drawn (aggregated). */
  edges: number
  /** Facts folded into the direction nodes. */
  facts: number
  findings: number
  notes: number
  /** Facts with no producer direction, drawn on the pseudo node. */
  unassignedFacts: number
  /** Nodes actually drawn. */
  nodes: number
  /** Hops of the highlighted main chain. */
  mainLine: number
  maxDepth: number
}

export interface IntentGraphResult {
  model: GraphModel
  stats: IntentGraphStats
}

/** Relation kinds one aggregated intent→intent edge can carry. */
interface RelationCounts {
  premise: number
  reference: number
  pin: number
}

interface Bucket {
  premise: Set<string>
  reference: Set<string>
  pin: Set<string>
}

/** Priority used to pick the one kind an aggregated edge is painted as. The
 *  counts stay on `edge.counts` so the hover card can show all of them. */
const EDGE_KIND_PRIORITY: readonly EdgeKind[] = ['premise', 'pin', 'reference']

function newBucket(): Bucket {
  return { premise: new Set(), reference: new Set(), pin: new Set() }
}

/** True when this fact is a finding (drives the node badge and 只看有发现). */
export function isFinding(fact: Pick<Fact, 'kind'>): boolean {
  return FINDING_FACT_KINDS.has(fact.kind ?? '')
}

/** A direction was closed on a recorded receipt rather than by a run result. */
export function hasDoneReceipt(intent: Pick<Intent, 'done_declared_by' | 'done_note' | 'done_fact_ids' | 'done_run_ids'>): boolean {
  return Boolean(
    (intent.done_declared_by ?? '').trim()
      || (intent.done_note ?? '').trim()
      || (intent.done_fact_ids ?? []).length
      || (intent.done_run_ids ?? []).length,
  )
}

function warningsByIntent(runs: readonly Run[]): Map<string, string[]> {
  const out = new Map<string, string[]>()
  for (const run of runs) {
    if (!run.intent_id || !run.warnings?.length) continue
    const list = out.get(run.intent_id) ?? []
    for (const warning of run.warnings) if (!list.includes(warning)) list.push(warning)
    out.set(run.intent_id, list)
  }
  return out
}

function latestModelByIntent(runs: readonly Run[]): Map<string, string> {
  const out = new Map<string, string>()
  const at = new Map<string, string>()
  for (const run of runs) {
    if (!run.intent_id || !run.model?.trim()) continue
    const started = run.started_at ?? ''
    if (out.has(run.intent_id) && started <= (at.get(run.intent_id) ?? '')) continue
    out.set(run.intent_id, run.model.trim())
    at.set(run.intent_id, started)
  }
  return out
}

/** intent id of the direction that produced `fact`, or undefined when the
 *  snapshot cannot name one (the fact view draws those as boundary "expand"
 *  leaves; the intent map folds them into the unassigned node). */
function producerOf(factID: string, facts: ReadonlyMap<string, Fact>, intents: ReadonlyMap<string, Intent>): string | undefined {
  const fact = facts.get(factID)
  const intent = fact?.intent_id
  return intent && intents.has(intent) ? intent : undefined
}

/**
 * Aggregate direction→direction relations from the snapshot rows.
 *
 * The same pair of directions can be joined by many facts and by several
 * relation kinds; the bucket keeps the *fact ids* per kind, so the count on the
 * edge is "how many distinct facts", and a fact that is both a reference and a
 * pin of the same direction counts once in each kind instead of swallowing the
 * other (the same rule as the fact graph's own edge dedupe).
 */
function collectRelations(
  snapshot: IntentSnapshot,
  facts: ReadonlyMap<string, Fact>,
  intents: ReadonlyMap<string, Intent>,
): {
  buckets: Map<string, Bucket>
  supports: Map<string, Set<string>>
  unassignedFacts: Set<string>
} {
  const buckets = new Map<string, Bucket>()
  const supports = new Map<string, Set<string>>()
  const unassignedFacts = new Set<string>()
  // Every fact the snapshot cannot attribute to a direction is counted here, so
  // the pseudo node reports the real orphan count even when nothing references
  // the row (a note written directly into the ledger).
  for (const fact of facts.values()) {
    if (!fact.intent_id || !intents.has(fact.intent_id)) unassignedFacts.add(fact.id)
  }
  const bucket = (src: string, dst: string): Bucket | null => {
    if (!src || !dst || src === dst) return null
    const key = `${src}\u0000${dst}`
    const held = buckets.get(key)
    if (held) return held
    const created = newBucket()
    buckets.set(key, created)
    return created
  }
  const add = (producer: string | undefined, dst: string, kind: keyof Bucket, factID: string): void => {
    const src = producer ? stepID(producer) : UNASSIGNED_ID
    if (!producer) unassignedFacts.add(factID)
    const held = bucket(src, dst)
    if (held) held[kind].add(factID)
  }
  const intentOf = (rowID: string): string | undefined => {
    const prefix = 'intent:'
    return rowID.startsWith(prefix) ? rowID.slice(prefix.length) : undefined
  }
  const factOf = (rowID: string): string | undefined => {
    const prefix = 'fact:'
    return rowID.startsWith(prefix) ? rowID.slice(prefix.length) : undefined
  }

  // Mounted premises and context selections are on the direction row itself; the
  // relation stream repeats some of them, so the fact-id sets dedupe the pair.
  for (const intent of intents.values()) {
    const dst = stepID(intent.id)
    for (const id of intent.from_fact_ids ?? []) add(producerOf(id, facts, intents), dst, 'premise', id)
    for (const id of intent.context_fact_ids ?? []) add(producerOf(id, facts, intents), dst, 'reference', id)
    for (const id of intent.pinned_fact_ids ?? []) add(producerOf(id, facts, intents), dst, 'pin', id)
  }
  for (const edge of snapshot.edges ?? []) {
    const kind = edge.kind === 'premise' ? 'premise' : edge.kind === 'reference' ? 'reference' : edge.kind === 'pin' ? 'pin' : undefined
    if (!kind) continue
    const source = factOf(edge.source)
    const consumer = intentOf(edge.target)
    if (!source || !consumer || !intents.has(consumer)) continue
    add(producerOf(source, facts, intents), stepID(consumer), kind, source)
  }
  // A fact can support a goal; the direction that produced it owns that line on
  // the intent map, not the fact (the fact is folded into the direction).
  for (const edge of snapshot.edges ?? []) {
    if (edge.kind !== 'supports') continue
    const source = factOf(edge.source)
    const goal = edge.target.startsWith('goal:') ? edge.target.slice(5) : undefined
    if (!source || !goal) continue
    const producer = producerOf(source, facts, intents)
    if (!producer) {
      unassignedFacts.add(source)
      continue
    }
    const held = supports.get(producer) ?? new Set<string>()
    held.add(goal)
    supports.set(producer, held)
  }
  return { buckets, supports, unassignedFacts }
}

/**
 * Direction chain depth: one hop per direction, not per fact.
 *
 * The fact graph's depth counts the premise fact as its own layer, so an intent
 * chain of 33 directions shows as 66 columns. The intent map measures hops
 * between directions: a root direction is 1, a direction gated by another
 * direction's output is parent+1. Relaxation is bounded (a malformed ledger can
 * contain a relation cycle) and deterministic (created_at order tie-break), so
 * the layout does not shuffle between polls.
 */
function intentDepths(intents: readonly Intent[], buckets: Map<string, Bucket>): Map<string, number> {
  const ids = new Map(intents.map((intent) => [intent.id, intent]))
  const depth = new Map<string, number>()
  for (const intent of intents) depth.set(intent.id, 1)
  // Direction→direction premise hops only: references/pins are cross-links and
  // deliberately do not move a direction into a deeper lane (same rule the
  // fact-graph layout uses for cross-links).
  const hops: [string, string][] = []
  for (const [key, bucket] of buckets) {
    if (bucket.premise.size === 0) continue
    const [src, dst] = key.split('\u0000')
    if (!src.startsWith('s:') || !dst.startsWith('s:')) continue
    hops.push([src.slice(2), dst.slice(2)])
  }
  for (let pass = 0; pass < Math.min(64, intents.length + 1); pass++) {
    let changed = false
    for (const [src, dst] of hops) {
      if (!ids.has(src) || !ids.has(dst)) continue
      const next = (depth.get(src) ?? 1) + 1
      if (next > (depth.get(dst) ?? 1)) {
        depth.set(dst, next)
        changed = true
      }
    }
    if (!changed) break
  }
  return depth
}

/** Direct child directions of every direction (premise hops only). */
function childrenOf(buckets: Map<string, Bucket>): Map<string, string[]> {
  const out = new Map<string, string[]>()
  for (const [key, bucket] of buckets) {
    if (bucket.premise.size === 0) continue
    const [src, dst] = key.split('\u0000')
    const held = out.get(src) ?? []
    held.push(dst)
    out.set(src, held)
  }
  return out
}

/** Pick the "main line": the deepest direction, then follow the deepest
 *  premise producer back to the project. Ties break on creation order, so the
 *  same snapshot always highlights the same chain. */
function mainLineOf(
  intents: readonly Intent[],
  depth: Map<string, number>,
  buckets: Map<string, Bucket>,
  projectID: string,
): { nodes: Set<string>; edges: Set<string> } {
  const byId = new Map(intents.map((intent) => [intent.id, intent]))
  let deepest: Intent | undefined
  for (const intent of intents) {
    if (!deepest) {
      deepest = intent
      continue
    }
    const a = depth.get(intent.id) ?? 1
    const b = depth.get(deepest.id) ?? 1
    if (a > b || (a === b && (intent.created_at ?? '') < (deepest.created_at ?? ''))) deepest = intent
  }
  const nodes = new Set<string>()
  const edges = new Set<string>()
  const seen = new Set<string>()
  let cursor: string | undefined = deepest?.id
  nodes.add(projectID)
  while (cursor && !seen.has(cursor)) {
    seen.add(cursor)
    const nodeID = stepID(cursor)
    nodes.add(nodeID)
    let parent: string | undefined
    let parentDepth = -1
    for (const [key, bucket] of buckets) {
      if (bucket.premise.size === 0) continue
      const [src, dst] = key.split('\u0000')
      if (dst !== nodeID) continue
      if (!src.startsWith('s:')) continue
      const candidate = src.slice(2)
      if (!byId.has(candidate)) continue
      const candidateDepth = depth.get(candidate) ?? 1
      if (candidateDepth > parentDepth) {
        parent = candidate
        parentDepth = candidateDepth
      }
    }
    if (!parent) break
    edges.add(`${stepID(parent)}\u0000${nodeID}`)
    cursor = parent
  }
  return { nodes, edges }
}

function edgeLabel(counts: RelationCounts): string | undefined {
  const parts: string[] = []
  if (counts.premise > 0) parts.push(`${counts.premise} 前提`)
  if (counts.pin > 0) parts.push(`${counts.pin} 固定`)
  if (counts.reference > 0) parts.push(`${counts.reference} 引用`)
  return parts.length > 1 ? parts.join(' · ') : undefined
}

function relationKind(bucket: Bucket): EdgeKind {
  for (const kind of EDGE_KIND_PRIORITY) if (bucket[kind as keyof Bucket].size > 0) return kind
  return 'premise'
}

function countsOf(bucket: Bucket): RelationCounts {
  return { premise: bucket.premise.size, reference: bucket.reference.size, pin: bucket.pin.size }
}

/** Index of a direction's produced facts (intent node id → facts). Used by the
 *  search box ("a fact title finds its direction") and the direction panel. */
export function intentFactIndex(
  snapshot: Pick<IntentSnapshot, 'facts' | 'intents'>,
  onlyIntentIDs?: ReadonlySet<string>,
): Map<string, Fact[]> {
  const known = new Set(snapshot.intents.map((intent) => intent.id))
  const out = new Map<string, Fact[]>()
  for (const fact of snapshot.facts) {
    const owner = fact.intent_id
    if (!owner || !known.has(owner)) continue
    if (onlyIntentIDs && !onlyIntentIDs.has(owner)) continue
    const held = out.get(owner) ?? []
    held.push(fact)
    out.set(owner, held)
  }
  return out
}

/**
 * Build the direction-level GraphModel.
 *
 * Pure: the same snapshot and options always produce the same nodes, edges and
 * depths. The caller decides the view; this function never touches the DOM.
 */
export function aggregateIntentGraph(snapshot: IntentSnapshot, options: IntentGraphOptions = {}): IntentGraphResult {
  const facts = new Map(snapshot.facts.map((fact) => [fact.id, fact]))
  const intents = new Map(snapshot.intents.map((intent) => [intent.id, intent]))
  const produced = intentFactIndex(snapshot)
  const { buckets, supports, unassignedFacts } = collectRelations(snapshot, facts, intents)
  const depthOf = intentDepths(snapshot.intents, buckets)
  const children = childrenOf(buckets)

  const countsFor = (intentID: string): { facts: number; findings: number; notes: number } => {
    const producedFacts = produced.get(intentID) ?? []
    let findings = 0
    let notes = 0
    for (const fact of producedFacts) {
      if (fact.kind === 'note') notes++
      else if (isFinding(fact)) findings++
    }
    return { facts: producedFacts.length, findings, notes }
  }
  const warnings = warningsByIntent(snapshot.runs ?? [])
  const models = latestModelByIntent(snapshot.runs ?? [])
  const statuses = options.statuses && options.statuses.length > 0 ? new Set(options.statuses) : null
  const foldDepth = options.foldDepth && options.foldDepth > 0 ? options.foldDepth : 0
  const projectID = snapshot.project ? `p:${snapshot.project.id}` : 'p:project'

  // ---- visibility (drawing only; every fold is counted, never silent) ----
  const visible = new Set<string>()
  for (const intent of snapshot.intents) {
    if (statuses && !statuses.has(intent.status)) continue
    if (options.foldDone && intent.status === 'done') continue
    const depth = depthOf.get(intent.id) ?? 1
    if (foldDepth > 0 && depth > foldDepth) continue
    if (options.onlyFindings && countsFor(intent.id).findings === 0) continue
    visible.add(intent.id)
  }
  // Folded branches attach to their nearest visible upstream direction; a
  // branch whose whole ancestry is hidden attaches to the project node.
  const foldedBy = new Map<string, number>()
  const addFold = (onto: string) => foldedBy.set(onto, (foldedBy.get(onto) ?? 0) + 1)
  for (const intent of snapshot.intents) {
    if (visible.has(intent.id)) continue
    let cursor = intent.id
    let landed = projectID
    const seen = new Set<string>([cursor])
    for (let hop = 0; hop < snapshot.intents.length; hop++) {
      const key = `s:${cursor}`
      let parent: string | undefined
      let parentDepth = -1
      for (const [pair, bucket] of buckets) {
        if (bucket.premise.size === 0) continue
        const [src, dst] = pair.split('\u0000')
        if (dst !== key || !src.startsWith('s:')) continue
        const candidate = src.slice(2)
        if (!intents.has(candidate) || seen.has(candidate)) continue
        const candidateDepth = depthOf.get(candidate) ?? 1
        if (candidateDepth > parentDepth) {
          parent = candidate
          parentDepth = candidateDepth
        }
      }
      if (!parent) break
      seen.add(parent)
      if (visible.has(parent)) {
        landed = stepID(parent)
        break
      }
      cursor = parent
    }
    addFold(landed)
  }

  // ---- nodes ----
  const nodes: GraphNode[] = []
  const byId = new Map<string, GraphNode>()
  const addNode = (node: GraphNode) => {
    nodes.push(node)
    byId.set(node.id, node)
  }
  const emptyAggregate = (folded: number, kids: number) => ({
    facts: 0,
    findings: 0,
    notes: 0,
    children: kids,
    folded,
    doneReceipt: false,
  })
  const visibleChildren = (intentID: string): number =>
    (children.get(stepID(intentID)) ?? []).filter((id) => id.startsWith('s:') && visible.has(id.slice(2))).length

  addNode({
    id: projectID,
    type: 'project',
    label: snapshot.project?.name ?? '项目',
    sub: snapshot.project?.scope || snapshot.project?.description,
    status: snapshot.project ? 'project' : undefined,
    x: 0,
    y: 0,
    vx: 0,
    vy: 0,
    degree: 0,
    w: 86,
    h: 20,
    depth: 0,
    orderTime: snapshot.project?.created ? String(snapshot.project.created) : undefined,
    aggregate: emptyAggregate(foldedBy.get(projectID) ?? 0, visible.size),
    meta: { project: snapshot.project },
  })

  const stepByIntent = new Map<string, GraphNode>()
  for (const intent of snapshot.intents) {
    if (!visible.has(intent.id)) continue
    const counts = countsFor(intent.id)
    const node: GraphNode = {
      id: stepID(intent.id),
      type: 'step',
      label: intent.title,
      sub: intent.description,
      status: intent.status,
      stopped: intentStopped(intent),
      x: 0,
      y: 0,
      vx: 0,
      vy: 0,
      degree: 0,
      w: 7,
      h: 7,
      depth: depthOf.get(intent.id) ?? 1,
      attempts: intent.attempts,
      retried: (intent.attempts ?? 0) > 1,
      orderTime: intent.created_at,
      warnings: warnings.get(intent.id),
      model: models.get(intent.id) || snapshot.defaultModel,
      origin: intentOrigin(intent) as IntentOrigin,
      meta: { intent },
      aggregate: {
        ...counts,
        children: visibleChildren(intent.id),
        folded: foldedBy.get(stepID(intent.id)) ?? 0,
        doneReceipt: hasDoneReceipt(intent),
      },
    }
    addNode(node)
    stepByIntent.set(intent.id, node)
  }

  // Facts the snapshot cannot attribute to a direction get one pseudo node, so
  // their references stay visible as edges instead of becoming invisible roots.
  if (unassignedFacts.size > 0) {
    addNode({
      id: UNASSIGNED_ID,
      type: 'boundary',
      label: `未归属事实 · ${unassignedFacts.size}`,
      sub: '没有产出意图的事实（外部引用/旧记录）；在事实图里可逐条查看',
      x: 0,
      y: 0,
      vx: 0,
      vy: 0,
      degree: 0,
      w: 60,
      h: 16,
      depth: 1,
      aggregate: {
        facts: unassignedFacts.size,
        findings: [...unassignedFacts].filter((id) => isFinding(facts.get(id) ?? { kind: '' })).length,
        notes: [...unassignedFacts].filter((id) => facts.get(id)?.kind === 'note').length,
        children: 0,
        folded: 0,
        doneReceipt: false,
      },
    })
  }

  // ---- goals: a met goal is a real node, an unmet one lives in the 终点 card ----
  const goalNodeIDs = new Set<string>()
  let deepest = 1
  for (const depth of depthOf.values()) deepest = Math.max(deepest, depth)
  const goalDepth = deepest + 1
  for (const goal of snapshot.goals) {
    if (!goal.met || goal.closed) continue
    addNode({
      id: `g:${goal.id}`,
      type: 'goal',
      label: goal.statement,
      sub: goal.start || goal.quantified_target,
      status: 'met',
      x: 0,
      y: 0,
      vx: 0,
      vy: 0,
      degree: 0,
      w: 70,
      h: 16,
      depth: goalDepth,
      orderTime: (goal as Goal & { created_at?: string }).created_at,
      meta: { goal },
    })
    goalNodeIDs.add(goal.id)
  }

  // ---- edges ----
  const edges: GraphEdge[] = []
  const edgesById = new Map<string, GraphEdge>()
  const addEdge = (source: string, target: string, kind: EdgeKind, counts: RelationCounts, intent?: Intent): GraphEdge | undefined => {
    const a = byId.get(source)
    const b = byId.get(target)
    if (!a || !b || source === target) return undefined
    const edge: GraphEdge = {
      id: `${source}->${target}:agg`,
      source,
      target,
      kind,
      intent,
      label: edgeLabel(counts),
      counts,
    }
    a.degree++
    b.degree++
    edges.push(edge)
    edgesById.set(edge.id, edge)
    return edge
  }
  const main = mainLineOf(snapshot.intents, depthOf, buckets, projectID)
  for (const [pair, bucket] of buckets) {
    const [source, target] = pair.split('\u0000')
    if (!byId.has(source) || !byId.has(target)) continue
    if (target.startsWith('g:')) continue
    const targetIntent = target.startsWith('s:') ? intents.get(target.slice(2)) : undefined
    const edge = addEdge(source, target, relationKind(bucket), countsOf(bucket), targetIntent)
    if (!edge) continue
    if (main.edges.has(pair)) edge.mainLine = true
    edge.blocked = edge.kind === 'premise' && source.startsWith('u:')
  }
  for (const [producer, goals] of supports) {
    for (const goal of goals) {
      const intent = intents.get(producer)
      // A goal only stands on work that is actually on the map.
      if (!intent || !stepByIntent.has(producer) || !goalNodeIDs.has(goal)) continue
      addEdge(stepID(producer), `g:${goal}`, 'goal', { premise: 0, reference: 0, pin: 0 }, intent)
    }
  }
  // A direction with no incoming premise (the project brief is its only context)
  // hangs off the project node, exactly like the fact graph's root steps.
  const havePremiseTarget = new Set(edges.filter((edge) => edge.kind === 'premise').map((edge) => edge.target))
  for (const intent of snapshot.intents) {
    if (!visible.has(intent.id)) continue
    const id = stepID(intent.id)
    if (havePremiseTarget.has(id)) continue
    addEdge(projectID, id, 'premise', { premise: 0, reference: 0, pin: 0 }, intent)
  }
  // A met goal with no visible support line still hangs off the brief, so the
  // layout keeps a slot for it. Goal edges are layoutOnly: the canvas marks the
  // finished goal node instead of drawing lines into it.
  const haveTarget = new Set(edges.map((edge) => edge.target))
  for (const goal of goalNodeIDs) {
    const id = `g:${goal}`
    if (haveTarget.has(id)) continue
    addEdge(projectID, id, 'brief', { premise: 0, reference: 0, pin: 0 })
  }
  // Completed goals are endpoint markers: their support/goal lines stay in the
  // model for relations and layout, but the canvas does not draw them.
  for (const edge of edges) {
    if (byId.get(edge.target)?.type === 'goal') edge.layoutOnly = true
  }
  for (const node of nodes) if (main.nodes.has(node.id)) node.mainLine = true

  // ---- derived indexes the canvas/panels read ----
  const incoming = new Map<string, string[]>()
  const outgoing = new Map<string, string[]>()
  for (const edge of edges) {
    const outs = outgoing.get(edge.source) ?? []
    outs.push(edge.target)
    outgoing.set(edge.source, outs)
    const ins = incoming.get(edge.target) ?? []
    ins.push(edge.source)
    incoming.set(edge.target, ins)
  }
  const factsById = new Map(snapshot.facts.map((fact) => [fact.id, fact]))
  let maxDepth = 0
  for (const node of nodes) maxDepth = Math.max(maxDepth, node.depth)
  let findings = 0
  let notes = 0
  for (const fact of snapshot.facts) {
    if (fact.kind === 'note') notes++
    else if (isFinding(fact)) findings++
  }
  const totalFacts = snapshot.facts.length
  const model: GraphModel = {
    nodes,
    edges,
    byId,
    maxDepth,
    edgesById,
    stepByIntent,
    factsById,
    incoming,
    outgoing,
  }
  const stats: IntentGraphStats = {
    intentTotal: snapshot.intents.length,
    intentShown: visible.size,
    intentHidden: snapshot.intents.length - visible.size,
    // Goal links are placement-only now; the count must match the lines drawn.
    edges: edges.filter((edge) => !edge.layoutOnly).length,
    facts: totalFacts,
    findings,
    notes,
    unassignedFacts: unassignedFacts.size,
    nodes: nodes.length,
    mainLine: [...main.nodes].filter((id) => id.startsWith('s:')).length,
    maxDepth,
  }
  return { model, stats }
}
