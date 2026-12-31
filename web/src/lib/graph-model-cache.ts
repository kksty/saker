import { buildGraph, type GraphModel } from '../graph/model.ts'
import { aggregateIntentGraph, type IntentGraphOptions } from '../graph/aggregate.ts'
import { filterGraphInputs, type GraphTimeRange } from './graph-filter.ts'
import type { GraphRead } from '@/lib/api'
import type { Fact, Goal, Intent, ProjectInfo, Run } from '@/lib/types'

export interface GraphFiltersState {
  hiddenKinds: Set<string>
  timeRange: GraphTimeRange
  hideDone: boolean
  hideNotes?: boolean
  showAllFactPremises?: boolean
  intentStatuses?: string[]
  intentOnlyFindings?: boolean
  intentFoldDone?: boolean
  intentFoldDepth?: number
  onlyIds?: ReadonlySet<string>
  showHelpers: boolean
}

export type GraphViewMode = 'intent' | 'fact'

export function defaultGraphFilters(): GraphFiltersState {
  return {
    hiddenKinds: new Set(),
    timeRange: 'all',
    hideDone: false,
    hideNotes: false,
    showAllFactPremises: false,
    showHelpers: true,
  }
}

export interface GraphModelSource {
  data?: GraphRead
  project?: ProjectInfo
  runs: Run[]
  defaultModel: string
}

export interface GraphModelMemo {
  sig: string
  model: GraphModel
}

function digest(text: string): string {
  let h = 0x811c9dc5
  for (let i = 0; i < text.length; i++) {
    h ^= text.charCodeAt(i)
    h = Math.imul(h, 0x01000193)
  }
  return (h >>> 0).toString(16)
}

function factSignature(f: Fact): string {
  const claim =
    f.claim_version && f.claim_version > 0
      ? `v${f.claim_version}`
      :
        `h${digest(
          [
            f.summary ?? '',
            f.doc ?? '',
            (f.evidence_ids ?? []).join(','),
            (f.tags ?? []).join(','),
            f.proof ?? '',
            f.observed_at ?? '',
            f.execution_context_ref ?? '',
          ].join('\u0000'),
        )}`
  return JSON.stringify([
    f.id,
    f.intent_id,
    claim,
    f.title,
    f.kind,
    f.withdrawn ?? false,
    f.declared_confidence ?? '',
    f.severity ?? '',
    f.severity_basis ?? '',
    f.proof ?? '',
    f.entity_ref ?? '',
    f.origin ?? '',
    f.source_ref ?? '',
    f.claim_hash ?? '',
    f.created_at,
    f.evidence_ids ?? [],
    f.premises_recorded === true ? 1 : 0,
    (f.premises ?? []).map((p) => `${p.fact_id}@${p.claim_version}`),
    (f.refs ?? []).map((r) => `${r.scheme}:${r.locator}`),
    f.tags ?? [],
  ])
}

function goalSignature(g: Goal): string {
  return JSON.stringify([
    g.id,
    g.statement,
    g.met,
    g.closed ?? false,
    g.closed_reason ?? '',
    g.closed_at ?? '',
    g.note ?? '',
    g.evidence_id ?? '',
    g.from ?? [],
    g.start ?? '',
    g.quantified_target ?? '',
    g.completed_at ?? '',
    g.created_at,
    g.receipt_stale ? 1 : 0,
    g.receipt_changed ?? [],
  ])
}

function intentSignature(i: Intent): string {
  return JSON.stringify([
    i.id,
    i.title,
    i.description,
    i.doc ?? '',
    i.eval ?? '',
    i.status,
    i.attempts,
    i.created_at,
    i.updated_at,
    i.created_by_participant_id ?? '',
    i.profile ?? '',
    i.context_version ?? 0,
    i.handoff_version ?? 0,
    i.run_id ?? '',
    i.park_reason ?? '',
    i.steer_count ?? 0,
    i.say_count ?? 0,
    i.stopped_by ?? '',
    i.stopped_reason ?? '',
    i.from_fact_ids ?? [],
    i.context_fact_ids ?? [],
    i.pinned_fact_ids ?? [],
    i.interest_entity_refs ?? [],
    (i.notes ?? []).map((n) => `${n.at}:${n.kind}:${n.text}`),
    (i.interjections ?? []).map((n) => `${n.at}:${n.text}`),
  ])
}

function runSignature(r: Run): string {
  const observation = r.live_observation ?? r.observation
  return JSON.stringify([
    r.id,
    r.intent_id,
    r.purpose ?? '',
    r.status,
    r.model ?? '',
    r.resolved_profile ?? '',
    r.started_at ?? '',
    r.continued_from ?? '',
    r.warnings ?? [],
    r.native_subagent_calls ?? 0,
    r.native_subagent_active ?? 0,
    r.native_subagent_duration_ms ?? 0,
    observation?.children,
    observation?.stopped,
  ])
}

export function graphModelSignature(
  source: GraphModelSource,
  inputs: { facts: Fact[]; intents: Intent[]; goals: Goal[] },
): string {
  const { data, project, runs, defaultModel } = source
  return JSON.stringify([
    [
      project?.id ?? '',
      project?.name ?? '',
      project?.task ?? project?.scope ?? '',
      project?.description ?? '',
      project?.intents ?? 0,
      project?.facts ?? 0,
    ],
    inputs.facts.map(factSignature),
    inputs.intents.map(intentSignature),
    inputs.goals.map(goalSignature),
    runs.map(runSignature),
    defaultModel,
    (data?.edges ?? []).map((e) => [e.source, e.target, e.kind]),
    (data?.boundary ?? []).map((b) => [b.id, b.state]),
    (data?.details ?? []).map((d) => [d.id, d.query, d.omitted]),
    (data?.fact_meta ?? []).map((m) => [
      m.id,
      m.needs_review ? 1 : 0,
      m.reviewed_claim_version,
      m.evidence_count,
      m.ref_count,
    ]),
  ])
}

function renderNodeID(raw: string): string {
  if (raw.startsWith('fact:')) return `f:${raw.slice(5)}`
  if (raw.startsWith('intent:')) return `s:${raw.slice(7)}`
  if (raw.startsWith('goal:')) return `g:${raw.slice(5)}`
  return raw
}

function filterGraphLinks(
  data: GraphRead | undefined,
  inputs: { facts: Fact[]; intents: Intent[]; goals: Goal[] },
  onlyIds?: ReadonlySet<string>,
  keepIds?: ReadonlySet<string>,
): { edges: { source: string; target: string; kind: string }[]; boundary: { id: string; state: string }[] } {
  if (!data) return { edges: [], boundary: [] }
  const only = onlyIds && onlyIds.size > 0 ? onlyIds : null
  const keep = keepIds && keepIds.size > 0 ? keepIds : null
  const rawFacts = new Set((data.facts ?? []).map((f) => `f:${f.id}`))
  const rawIntents = new Set((data.intents ?? []).map((i) => `s:${i.id}`))
  const rawGoals = new Set((data.goals ?? []).map((g) => `g:${g.id}`))
  const keptFacts = new Set(inputs.facts.map((f) => `f:${f.id}`))
  const keptIntents = new Set(inputs.intents.map((i) => `s:${i.id}`))
  const keptGoals = new Set(inputs.goals.map((g) => `g:${g.id}`))
  const filteredOut = (raw: string): boolean => {
    const id = renderNodeID(raw)
    if (rawFacts.has(id)) return !keptFacts.has(id)
    if (rawIntents.has(id)) return !keptIntents.has(id)
    if (rawGoals.has(id)) return !keptGoals.has(id)
    return false
  }
  const inTree = (raw: string): boolean => {
    const id = renderNodeID(raw)
    return !only || keep?.has(id) === true || only.has(id)
  }
  return {
    edges: (data.edges ?? []).filter(
      (e) => !filteredOut(e.source) && !filteredOut(e.target) && inTree(e.source) && inTree(e.target),
    ),
    boundary: (data.boundary ?? []).filter((b) => !filteredOut(b.id) && inTree(b.id)),
  }
}

function build(
  source: GraphModelSource,
  inputs: { facts: Fact[]; intents: Intent[]; goals: Goal[] },
  links: { edges: { source: string; target: string; kind: string }[]; boundary: { id: string; state: string }[] },
  filters: GraphFiltersState,
): GraphModel {
  return buildGraph(
    inputs.facts,
    inputs.intents,
    inputs.goals,
    source.project,
    source.runs,
    source.defaultModel,
    links.boundary,
    links.edges,
    source.data?.details ?? [],
    source.data?.fact_meta ?? [],
    filters.showHelpers,
    filters.onlyIds,
  )
}

function withLedgerIntents(model: GraphModel, intents: readonly Intent[]): GraphModel {
  if (intents.length === 0) return model
  const ledger = new Map(intents.map((intent) => [intent.id, intent]))
  for (const node of model.nodes) {
    const intent = node.meta?.intent
    if (!intent) continue
    const original = ledger.get(intent.id)
    if (original && original !== intent) node.meta = { ...node.meta, intent: original }
  }
  for (const edge of model.edges) {
    const intent = edge.intent
    if (!intent) continue
    const original = ledger.get(intent.id)
    if (original && original !== intent) edge.intent = original
  }
  return model
}

function ledgerRefsSignature(inputs: readonly Intent[], raw: readonly Intent[]): string {
  const byID = new Map(raw.map((intent) => [intent.id, intent]))
  return JSON.stringify(inputs.map((intent) => {
    const original = byID.get(intent.id) ?? intent
    return [
      intent.id,
      original.from_fact_ids ?? [],
      original.context_fact_ids ?? [],
      original.pinned_fact_ids ?? [],
      original.interest_entity_refs ?? [],
    ]
  }))
}

export function carryNodePositions(previous: GraphModel | null | undefined, next: GraphModel): GraphModel {
  if (!previous) return next
  const prior = new Map(previous.nodes.map((node) => [node.id, node]))
  for (const node of next.nodes) {
    const old = prior.get(node.id)
    if (!old) continue
    node.x = old.x
    node.y = old.y
    node.vx = 0
    node.vy = 0
  }
  return next
}

export function intentGraphOptions(filters: GraphFiltersState): IntentGraphOptions {
  return {
    statuses: filters.intentStatuses ?? [],
    onlyFindings: filters.intentOnlyFindings === true,
    foldDone: filters.intentFoldDone === true,
    foldDepth: filters.intentFoldDepth ?? 0,
  }
}

export function resolveGraphModelMemo(
  prev: GraphModelMemo | null,
  source: GraphModelSource,
  filters: GraphFiltersState,
  now: number,
  view: GraphViewMode = 'fact',
  keepIds?: ReadonlySet<string> | null,
): GraphModelMemo {
  const raw = {
    facts: source.data?.facts ?? [],
    intents: source.data?.intents ?? [],
    goals: source.data?.goals ?? [],
  }
  if (view === 'intent') {
    const options = intentGraphOptions(filters)
    const sig = `intent:${JSON.stringify([options, source.project?.id ?? '', source.project?.name ?? '', source.defaultModel])}:${graphModelSignature(source, raw)}`
    if (prev?.sig === sig) return prev
    const { model } = aggregateIntentGraph(
      {
        ...raw,
        edges: source.data?.edges ?? [],
        project: source.project,
        runs: source.runs,
        defaultModel: source.defaultModel,
      },
      options,
    )
    return { sig, model: carryNodePositions(prev?.model ?? null, model) }
  }
  const inputs = filterGraphInputs(raw, {
    hiddenKinds: filters.hiddenKinds,
    timeRange: filters.timeRange,
    hideDone: filters.hideDone,
    hideNotes: filters.hideNotes,
    onlyIds: filters.onlyIds,
    keepIds,
    now,
  })
  const selectedSubagents = [...(filters.onlyIds ?? [])].filter(id => id.startsWith('subagent:')).sort()
  const sig = `${filters.showHelpers}:${JSON.stringify(selectedSubagents)}:${graphModelSignature(source, inputs)}:${ledgerRefsSignature(inputs.intents, raw.intents)}`
  if (prev?.sig === sig) return prev
  const model = withLedgerIntents(
    build(source, inputs, filterGraphLinks(source.data, inputs, filters.onlyIds, keepIds ?? undefined), filters),
    raw.intents,
  )
  return {
    sig,
    model: carryNodePositions(prev?.model ?? null, model),
  }
}
