import type { Fact, Goal, Intent, ProjectInfo, Run, ObservedChild } from '@/lib/types'
import { helperActiveCount } from '../lib/session-activity.ts'
import { intentStopped } from './status.ts'

export type NodeType = 'boundary' | 'fact' | 'intent' | 'step' | 'goal' | 'project' | 'ghost' | 'subagent'

export interface GraphNode {
  subagent?: ObservedChild & { runID: string; mode?: 'sync' | 'async' | 'fork'; statusLabel: string; caption: string; gap?: string }
  boundary?: string
  boundaryState?: string
  id: string
  type: NodeType
  label: string
  sub?: string
  kind?: string
  status?: string
  withdrawn?: boolean
  stopped?: boolean
  severity?: string
  x: number
  y: number
  vx: number
  vy: number
  degree: number
  w: number
  h: number
  labelLines?: string[]
  depth: number
  attempts?: number
  retried?: boolean
  orderTime?: string
  warnings?: string[]
  model?: string
  origin?: IntentOrigin
  helpers?: { calls: number; active: number; durationMs: number }
  needsReview?: boolean
  reviewedClaimVersion?: number
  evidenceCount?: number
  refCount?: number
  aggregate?: {
    facts: number
    findings: number
    notes: number
    children: number
    folded: number
    doneReceipt: boolean
  }
  mainLine?: boolean
  meta?: { fact?: Fact; intent?: Intent; goal?: Goal; project?: ProjectInfo }
}

export type IntentOrigin = 'commander' | 'operator' | 'executor' | 'unknown'

export function intentOrigin(it: Pick<Intent, 'created_by_participant_id'>): IntentOrigin {
  const by = (it.created_by_participant_id ?? '').trim()
  if (by === 'commander') return 'commander'
  if (by === 'operator') return 'operator'
  if (by.startsWith('pt_') && by.length > 3) return 'executor'
  return 'unknown'
}

export function originLabel(origin: IntentOrigin | undefined): string {
  switch (origin) {
    case 'commander':
      return '指挥官'
    case 'operator':
      return '操作员'
    case 'executor':
      return '执行者'
    default:
      return '未记录'
  }
}

export type EdgeKind =
  | 'intent'
  | 'premise'
  | 'reference'
  | 'pin'
  | 'supports'
  | 'brief'
  | 'host'
  | 'goal'
  | 'delegation'

export function nodeTypeLabel(type: NodeType, factKind?: string): string {
  switch (type) {
    case 'step':
    case 'intent':
    case 'ghost':
      return '意图'
    case 'fact':
      return factKind || '事实'
    case 'goal':
      return '目标'
    case 'project':
      return '项目'
    case 'subagent':
      return 'Subagent'
    case 'boundary':
      return '引用'
    default:
      return type
  }
}

export function isFactPremiseEdge(edge: Pick<GraphEdge, 'source' | 'target' | 'kind'>): boolean {
  if (edge.kind !== 'premise') return false
  const factID = (id: string) => id.startsWith('f:') || id.startsWith('fact:')
  return factID(edge.source) && factID(edge.target)
}

export function edgeKindLabel(kind: EdgeKind, edge?: Pick<GraphEdge, 'source' | 'target'>): string {
  switch (kind) {
    case 'premise':
      return edge && isFactPremiseEdge({ ...edge, kind }) ? '推导前提' : '必要前提'
    case 'reference':
      return '引用'
    case 'pin':
      return '固定'
    case 'supports':
      return '支持目标'
    case 'brief':
      return '任务文档'
    case 'host':
      return '宿主机'
    case 'goal':
      return '目标证据'
    case 'delegation':
      return '委派'
    default:
      return ''
  }
}

export function runningEdge(edge: GraphEdge): boolean {
  return (edge.kind === 'intent' || edge.kind === 'premise') &&
    edge.status === 'running' && !edge.stopped && !edge.blocked && !edge.layoutOnly
}

export interface GraphEdge {
  id: string
  source: string
  target: string
  kind: EdgeKind
  intent?: Intent
  label?: string
  status?: string
  stopped?: boolean
  blocked?: boolean
  counts?: {
    premise: number
    reference: number
    pin: number
  }
  mainLine?: boolean
  layoutOnly?: boolean
}

export const REVIEWABLE_FACT_KINDS: ReadonlySet<string> = new Set([
  'host',
  'service',
  'vuln',
  'cred',
  'loot',
  'artifact',
  'access',
])

export interface FactMeta {
  id: string
  needs_review: boolean
  reviewed_claim_version: number
  evidence_count: number
  ref_count: number
}

export interface GraphModel {
  nodes: GraphNode[]
  edges: GraphEdge[]
  byId: Map<string, GraphNode>
  maxDepth: number
  edgesById: Map<string, GraphEdge>
  stepByIntent: Map<string, GraphNode>
  factsById: Map<string, Fact>
  incoming: Map<string, string[]>
  outgoing: Map<string, string[]>
}

function hash(s: string): number {
  let h = 2166136261
  for (let i = 0; i < s.length; i++) {
    h ^= s.charCodeAt(i)
    h = Math.imul(h, 16777619)
  }
  return (h >>> 0) / 4294967295
}

function place(n: GraphNode, i: number, total: number) {
  const angle = (i / Math.max(total, 1)) * Math.PI * 2
  const ring = 150 + Math.sqrt(i + 1) * 74
  const jitter = (hash(n.id + 'x') - 0.5) * 90
  const jitter2 = (hash(n.id + 'y') - 0.5) * 90
  n.x = Math.cos(angle) * ring + jitter
  n.y = Math.sin(angle) * ring + jitter2
  n.vx = 0
  n.vy = 0
}

export const stepID = (intentID: string) => `s:${intentID}`
export const ghostID = (intentID: string) => `w:${intentID}`

function clipFactTitle(title: string): string {
  const trimmed = title.trim()
  const runes = Array.from(trimmed)
  return runes.length <= 80 ? trimmed : runes.slice(0, 80).join('') + '…'
}

function warningsForFact(all: string[] | undefined, title: string): string[] | undefined {
  if (!all || all.length === 0) return undefined
  const prefix = `事实「${clipFactTitle(title)}」`
  const own = all.filter((w) => w.startsWith(prefix))
  return own.length > 0 ? own : undefined
}

function rawHostOfFact(f: Fact): string {
  const token = (f.title ?? '').trim().split(/\s+/, 1)[0] ?? ''
  if (!token) return ''
  if (token.startsWith('[')) {
    const end = token.indexOf(']')
    if (end < 2) return ''
    const rest = token.slice(end + 1)
    if (f.kind === 'service') {
      if (!/^:\d+$/.test(rest)) return ''
      const port = Number(rest.slice(1))
      if (port < 1 || port > 65535) return ''
    } else if (rest && !/^:\d+$/.test(rest)) {
      return ''
    }
    return token.slice(1, end).toLowerCase()
  }
  const firstColon = token.indexOf(':')
  if (f.kind === 'service') {
    if (firstColon <= 0 || token.indexOf(':', firstColon + 1) >= 0 || !/^\d+$/.test(token.slice(firstColon + 1))) return ''
    const port = Number(token.slice(firstColon + 1))
    if (port < 1 || port > 65535) return ''
    return token.slice(0, firstColon).toLowerCase()
  }
  if (firstColon > 0 && firstColon === token.lastIndexOf(':') && /^\d+$/.test(token.slice(firstColon + 1))) {
    return token.slice(0, firstColon).toLowerCase()
  }
  return token.toLowerCase()
}

export function buildGraph(
  facts: Fact[],
  intents: Intent[],
  goals: Goal[],
  project?: ProjectInfo,
  runs: Run[] = [],
  defaultModel = '',
  boundaries: {id:string;state:string}[] = [],
  sourceEdges: {source:string;target:string;kind:string}[] = [],
  details: {id:string;omitted:string[]}[] = [],
  factMeta: FactMeta[] = [],
  showSubagents = true,
  onlyIds?: ReadonlySet<string> | null,
): GraphModel {
  const nodes: GraphNode[] = []
  const edges: GraphEdge[] = []
  const byId = new Map<string, GraphNode>()

  const warningsByIntent = new Map<string, string[]>()
  const latestRun = new Map<string, Run>()
  const helpersByIntent = new Map<string, { calls: number; active: number; durationMs: number }>()
  const helperRunAt = new Map<string, string>()
  const runByID = new Map<string, Run>()
  const modeledRun = new Map<string, Run>()
  for (const r of runs) {
    runByID.set(r.id, r)
    if (!r.intent_id) continue
    const prev = latestRun.get(r.intent_id)
    if (!prev || (r.started_at ?? '') > (prev.started_at ?? '')) latestRun.set(r.intent_id, r)
    if ((r.model ?? '').trim() || r.resolved_profile) {
      const mprev = modeledRun.get(r.intent_id)
      if (!mprev || (r.started_at ?? '') > (mprev.started_at ?? '')) modeledRun.set(r.intent_id, r)
    }
    for (const w of r.warnings ?? []) {
      const list = warningsByIntent.get(r.intent_id) ?? []
      if (!list.includes(w)) list.push(w)
      warningsByIntent.set(r.intent_id, list)
    }
    if (r.purpose || (r.native_subagent_calls ?? 0) <= 0 || r.observation?.children || r.live_observation?.children) continue
    const at = r.started_at ?? ''
    if (helperRunAt.has(r.intent_id) && at <= (helperRunAt.get(r.intent_id) ?? '')) continue
    helperRunAt.set(r.intent_id, at)
    helpersByIntent.set(r.intent_id, {
      calls: r.native_subagent_calls ?? 0,
      active: helperActiveCount(r),
      durationMs: r.native_subagent_duration_ms ?? 0,
    })
  }
  const addNode = (n: GraphNode) => {
    nodes.push(n)
    byId.set(n.id, n)
  }

  const projectID = project ? `p:${project.id}` : 'p:project'
  addNode({
    id: projectID,
    type: 'project',
    label: project?.name ?? '项目',
    sub: project?.task || project?.scope || project?.description,
    status: project ? 'project' : undefined,
    x: 0,
    y: 0,
    vx: 0,
    vy: 0,
    degree: 0,
    w: 86,
    h: 20,
    depth: 0,
    meta: { project },
  })

  const factsOutByIntent = new Map<string, Fact[]>()
  for (const f of facts) {
    if (!f.intent_id) continue
    const list = factsOutByIntent.get(f.intent_id) ?? []
    list.push(f)
    factsOutByIntent.set(f.intent_id, list)
  }
  const factIDs = new Set(facts.map((f) => f.id))
  const intentByID = new Map(intents.map((it) => [it.id, it]))
  const factMetaByID = new Map(factMeta.map((m) => [m.id, m]))
  const omittedFromFacts = new Set(
    details.filter((d) => d.omitted.includes('from_fact_ids')).map((d) => d.id),
  )
  const ordered = intents.toSorted((a, b) => {
    const at = a.created_at ?? ''
    const bt = b.created_at ?? ''
    if (at !== bt) return at < bt ? -1 : 1
    return a.id < b.id ? -1 : a.id > b.id ? 1 : 0
  })

  const sourcesOf = (it: Intent): string[] => {
    const context = (it.from_fact_ids ?? [])
      .map((id) => `f:${id}`)

    if (omittedFromFacts.has(`intent:${it.id}`)) return context
    return context.length ? context : [projectID]
  }

  const factDepth = new Map<string, number>()
  const stepDepth = new Map<string, number>()
  for (const it of ordered) {
    const sources = sourcesOf(it)
    let depth = 1
    for (const s of sources) {
      const srcDepth = s.startsWith('f:') ? factDepth.get(s.slice(2)) ?? 1 : 0
      depth = Math.max(depth, srcDepth + 1)
    }
    stepDepth.set(it.id, depth)
    for (const f of factsOutByIntent.get(it.id) ?? []) {
      if (!factDepth.has(f.id)) factDepth.set(f.id, depth + 1)
    }
  }

  for (const f of facts) {
    const fm = factMetaByID.get(f.id)
    addNode({
      id: `f:${f.id}`,
      type: 'fact',
      label: f.title,
      sub: f.summary,
      kind: f.kind,
      withdrawn: Boolean(f.withdrawn),
      severity: f.severity,
      x: 0,
      y: 0,
      vx: 0,
      vy: 0,
      degree: 0,
      w: 6,
      h: 6,
      depth: factDepth.get(f.id) ?? 1,
      orderTime: f.created_at,
      warnings: f.intent_id ? warningsForFact(warningsByIntent.get(f.intent_id), f.title) : undefined,
      ...(fm
        ? {
            needsReview: fm.needs_review,
            reviewedClaimVersion: fm.reviewed_claim_version,
            evidenceCount: fm.evidence_count,
            refCount: fm.ref_count,
          }
        : {}),
      meta: { fact: f },
    })
  }

  const stepByIntent = new Map<string, GraphNode>()
  for (const it of ordered) {
    const depth = stepDepth.get(it.id) ?? 1
    const run = latestRun.get(it.id)
    const modelRun = modeledRun.get(it.id)
    const factsOut = factsOutByIntent.get(it.id) ?? []
    const ranModel = (modelRun?.model ?? '').trim()
    const step: GraphNode = {
      id: stepID(it.id),
      type: 'step',
      label: it.title,
      sub: it.description,
      status: it.status,
      stopped: intentStopped(it),
      x: 0,
      y: 0,
      vx: 0,
      vy: 0,
      degree: 0,
      w: 7,
      h: 7,
      depth,
      attempts: it.attempts,
      retried: Boolean(run?.continued_from) || (it.attempts ?? 0) > 1,
      orderTime: it.created_at,
      warnings: warningsByIntent.get(it.id),
      model: ranModel || defaultModel,
      origin: intentOrigin(it),
      ...(helpersByIntent.has(it.id) ? { helpers: helpersByIntent.get(it.id)! } : {}),
      meta: { intent: it },
    }
    addNode(step)
    stepByIntent.set(it.id, step)
    if (factsOut.length === 0) {
      addNode({
        id: ghostID(it.id),
        type: 'ghost',
        label: it.title,
        sub: it.description,
        status: it.status,
        stopped: intentStopped(it),
        x: 0,
        y: 0,
        vx: 0,
        vy: 0,
        degree: 0,
        w: 9,
        h: 9,
        depth: depth + 1,
        orderTime: it.created_at,
        warnings: warningsByIntent.get(it.id),
        model: step.model,
        origin: step.origin,
        ...(step.helpers ? { helpers: step.helpers } : {}),
        meta: { intent: it },
      })
    }
  }

  const maxFactDepth = factDepth.size ? Math.max(...factDepth.values()) : 0
  const goalDepth = facts.length ? maxFactDepth + 1 : 1
  for (const g of goals) {
    if (!g.met || g.closed) continue
    addNode({
      id: `g:${g.id}`,
      type: 'goal',
      label: g.statement,
      sub: g.start || g.quantified_target,
      status: 'met',
      x: 0,
      y: 0,
      vx: 0,
      vy: 0,
      degree: 0,
      w: 70,
      h: 16,
      depth: goalDepth,
      orderTime: (g as Goal & { created_at?: string }).created_at,
      meta: { goal: g },
    })
  }

  const boundaryState = new Map(boundaries.map(b => [b.id,b.state]))
  const boundaryWhy = (state: string | undefined): string => {
    switch (state) {
      case 'missing':
        return '引用缺失'
      case 'withdrawn':
        return '已撤回'
      case 'not_loaded':
        return '未载入'
      default:
        return '展开'
    }
  }
  const loadedRefIDs = new Set<string>([
    ...facts.map(f => `fact:${f.id}`),
    ...intents.map(it => `intent:${it.id}`),
    ...goals.map(g => `goal:${g.id}`),
  ])
  const pendingRefs = new Set<string>()
  for (const b of boundaries) if (!loadedRefIDs.has(b.id)) pendingRefs.add(b.id)
  for(const edge of sourceEdges){pendingRefs.add(edge.source);pendingRefs.add(edge.target)}
  for (const it of intents) for(const id of it.from_fact_ids ?? []) if(!factIDs.has(id)) pendingRefs.add(`fact:${id}`)
  for (const f of facts) if(f.intent_id && !intentByID.has(f.intent_id)) pendingRefs.add(`intent:${f.intent_id}`)
  const nodeID = (id:string) => id.startsWith('fact:') ? `f:${id.slice(5)}` : id.startsWith('intent:') ? stepID(id.slice(7)) : id.startsWith('goal:') ? `g:${id.slice(5)}` : id
  for (const id of pendingRefs) {
    if (loadedRefIDs.has(id)) continue
    if(!byId.has(nodeID(id))) {
      const state = boundaryState.get(id)
      const why = boundaryWhy(state)
      addNode({id:nodeID(id),type:'boundary',label:`${id} · ${why}`,boundary:id,boundaryState:state,x:0,y:0,vx:0,vy:0,degree:0,w:9,h:9,depth:1})
    }
  }

  const premiseSourceBlocked = (a: GraphNode): boolean => {
    if (a.type === 'boundary') return true
    if (a.type !== 'fact') return false
    return !REVIEWABLE_FACT_KINDS.has(a.kind ?? '') || Boolean(a.meta?.fact?.withdrawn)
  }
  const link = (
    source: string,
    target: string,
    kind: EdgeKind,
    intent?: Intent,
    label?: string,
    countDegree = true,
  ) => {
    const a = byId.get(source)
    const b = byId.get(target)
    if (!a || !b || source === target) return
    const blocked = kind === 'premise' && b.type !== 'fact' && premiseSourceBlocked(a)
    edges.push({
      id: `${source}->${target}:${kind}:${intent?.id ?? ''}`,
      source,
      target,
      kind,
      intent,
      label,
      status: intent?.status,
      stopped: intentStopped(intent),
      blocked,
    })
    if (!countDegree) return
    a.degree++
    b.degree++
  }

  for (const it of ordered) {
    const sid = stepID(it.id)
    for (const src of sourcesOf(it)) link(src, sid, 'premise', it)
    const factsOut = factsOutByIntent.get(it.id) ?? []
    if (factsOut.length === 0) {
      link(sid, ghostID(it.id), 'intent', it)
    } else {
      for (const f of factsOut) link(sid, `f:${f.id}`, 'intent', it)
    }
  }

  const sourceKind = (kind: string): EdgeKind => {
    switch (kind) {
      case 'premise':
        return 'premise'
      case 'reference':
        return 'reference'
      case 'pin':
        return 'pin'
      case 'supports':
        return 'supports'
      default:
        return 'intent'
    }
  }
  const intentAt = (nodeID: string): Intent | undefined => {
    const prefix = 'intent:'
    return nodeID.startsWith(prefix) ? intentByID.get(nodeID.slice(prefix.length)) : undefined
  }
  const linkedEdges = new Set(edges.map(e => `${e.source}/${e.target}/${e.kind}`))
  for (const e of sourceEdges) {
    const source = nodeID(e.source), target = nodeID(e.target)
    const kind = sourceKind(e.kind)
    if (!linkedEdges.has(`${source}/${target}/${kind}`)) {
      link(source, target, kind, intentAt(e.target) ?? intentAt(e.source))
      linkedEdges.add(`${source}/${target}/${kind}`)
    }
  }

  const hostByHost = new Map<string, Fact>()
  for (const f of facts) {
    if (f.kind !== 'host') continue
    const host = rawHostOfFact(f)
    if (host && !hostByHost.has(host)) hostByHost.set(host, f)
  }
  for (const f of facts) {
    if (f.kind !== 'service') continue
    const host = rawHostOfFact(f)
    const hostFact = host ? hostByHost.get(host) : undefined
    if (hostFact) link(`f:${hostFact.id}`, `f:${f.id}`, 'host')
  }

  const evidenceOwner = new Map<string, Fact>()
  for (const f of facts) {
    for (const ev of f.evidence_ids ?? []) {
      if (!evidenceOwner.has(ev)) evidenceOwner.set(ev, f)
    }
  }
  for (const g of goals) {
    if (!g.met || g.closed) continue
    if (g.evidence_id) {
      const owner = evidenceOwner.get(g.evidence_id)
      if (owner) link(`f:${owner.id}`, `g:${g.id}`, 'goal')
    }
    if (!edges.some((e) => e.kind === 'goal' && e.target === `g:${g.id}`)) {
      link(projectID, `g:${g.id}`, 'brief')
    }
  }

  if (showSubagents) {
    for (const run of runs) {
      const observation = run.live_observation ?? run.observation
      const parent = run.intent_id ? stepByIntent.get(run.intent_id) : byId.get(projectID)
      if (!parent || !observation?.children) continue
      const children = Object.values(observation.children).sort((a, b) => a.session_id.localeCompare(b.session_id))
      for (const child of children) {
        const id = `subagent:${JSON.stringify([run.id, child.session_id])}`
        if (onlyIds?.size && !onlyIds.has(id)) continue
        const mode = child.context_mode === 'fork' ? 'fork'
          : child.run_mode === 'background' && child.context_mode === 'fresh' ? 'async'
            : child.run_mode === 'foreground' && child.context_mode === 'fresh' ? 'sync' : undefined
        const status = child.closed ? 'closed'
          : observation.stopped ? 'unknown'
            : child.ended ? 'idle'
              : child.turns?.some(turn => !turn.ended) ? 'active' : 'started'
        const statusLabel = { closed: '会话已结束', unknown: '状态未知', idle: '本轮已结束', active: '运行中', started: '已启动' }[status]
        const tokens = child.usage.usage_known ? (child.usage.tokens ?? 0).toLocaleString('zh-CN') : '—'
        addNode({
          id, type: 'subagent', label: `Subagent · ${mode ?? '模式未知'}`, status,
          subagent: { ...child, runID: run.id, mode, statusLabel, caption: `${statusLabel} · ${tokens} tok`, gap: observation.stopped },
          orderTime: run.started_at, depth: parent.depth + 1,
          x: 0, y: 0, vx: 0, vy: 0,
          w: 80, h: 22, degree: 0,
        })
        link(parent.id, id, 'delegation')
      }
    }
  }

  const factsN = nodes.filter((n) => n.type === 'fact')
  const goalsN = nodes.filter((n) => n.type === 'goal')
  const ghostsN = nodes.filter((n) => n.type === 'ghost')
  const stepsN = nodes.filter((n) => n.type === 'step')
  factsN.forEach((n, i) => place(n, i, factsN.length))
  goalsN.forEach((n, i) => place(n, i, goalsN.length))
  ghostsN.forEach((n, i) => place(n, i, ghostsN.length))
  stepsN.forEach((n, i) => place(n, i, stepsN.length))
  const childCounts = new Map<string, number>()
  for (const edge of edges) {
    if (edge.kind !== 'delegation') continue
    const parent = byId.get(edge.source)!
    const child = byId.get(edge.target)!
    const index = childCounts.get(parent.id) ?? 0
    childCounts.set(parent.id, index + 1)
    child.x = parent.x + 170
    child.y = parent.y + 58 * (index + 1)
  }

  return indexGraph(nodes, edges, byId, stepByIntent, new Map(facts.map((f) => [f.id, f])))
}

export function indexGraph(
  nodes: GraphNode[],
  edges: GraphEdge[],
  byId = new Map(nodes.map((node) => [node.id, node])),
  stepByIntent = new Map(nodes.flatMap((node) =>
    node.type === 'step' && node.meta?.intent ? [[node.meta.intent.id, node] as const] : [])),
  factsById = new Map(nodes.flatMap((node) => node.meta?.fact ? [[node.meta.fact.id, node.meta.fact] as const] : [])),
): GraphModel {
  for (const e of edges) {
    if (byId.get(e.target)?.type === 'goal') e.layoutOnly = true
  }
  const edgesById = new Map(edges.map((e) => [e.id, e]))
  const incoming = new Map<string, string[]>()
  const outgoing = new Map<string, string[]>()
  let maxDepth = 0
  for (const node of nodes) maxDepth = Math.max(maxDepth, node.depth)
  for (const e of edges) {
    if (!byId.has(e.source) || !byId.has(e.target)) continue
    const targets = outgoing.get(e.source)
    if (targets) targets.push(e.target)
    else outgoing.set(e.source, [e.target])
    const sources = incoming.get(e.target)
    if (sources) sources.push(e.source)
    else incoming.set(e.target, [e.source])
  }
  return { nodes, edges, byId, maxDepth, edgesById, stepByIntent, factsById, incoming, outgoing }
}

export function focusTarget(
  selected: string | null,
  hovered: string | null,
): string | null {
  return selected ?? hovered
}

export function edgeFocus(edge: Pick<GraphEdge, 'source' | 'target'>): Set<string> {
  return new Set([edge.source, edge.target])
}

const CHAIN_KINDS: ReadonlySet<EdgeKind> = new Set<EdgeKind>(['premise', 'intent'])

interface ChainGraph {
  byId: Map<string, GraphNode>
  up: Map<string, string[]>
  down: Map<string, string[]>
}

function chainGraph(g: Pick<GraphModel, 'nodes' | 'edges'>): ChainGraph {
  const byId = new Map(g.nodes.map((n) => [n.id, n]))
  const up = new Map<string, Set<string>>()
  const down = new Map<string, Set<string>>()
  for (const e of g.edges) {
    if (!CHAIN_KINDS.has(e.kind)) continue
    if (!byId.has(e.source) || !byId.has(e.target)) continue
    if (byId.get(e.target)?.type === 'ghost' || byId.get(e.source)?.type === 'ghost') continue
    const upSet = up.get(e.target) ?? new Set<string>()
    upSet.add(e.source)
    up.set(e.target, upSet)
    const downSet = down.get(e.source) ?? new Set<string>()
    downSet.add(e.target)
    down.set(e.source, downSet)
  }
  const flatten = (m: Map<string, Set<string>>) =>
    new Map([...m].map(([k, v]) => [k, [...v]] as [string, string[]]))
  return { byId, up: flatten(up), down: flatten(down) }
}

function chainSeed(byId: Map<string, GraphNode>, id: string): string | null {
  const node = byId.get(id)
  if (!node) return null
  if (node.type !== 'ghost') return id
  const step = `s:${id.slice(2)}`
  return byId.has(step) ? step : null
}

function chainOrder(a: GraphNode, b: GraphNode): number {
  const ta = a.orderTime ? Date.parse(a.orderTime) : Number.NaN
  const tb = b.orderTime ? Date.parse(b.orderTime) : Number.NaN
  const ha = !Number.isNaN(ta)
  const hb = !Number.isNaN(tb)
  if (ha && hb && ta !== tb) return tb - ta
  if (ha !== hb) return ha ? -1 : 1
  return a.id < b.id ? -1 : a.id > b.id ? 1 : 0
}

function chainDepth(adj: Map<string, string[]>, byId: Map<string, GraphNode>) {
  const memo = new Map<string, number>()
  const visiting = new Set<string>()
  return (id: string): number => {
    const hit = memo.get(id)
    if (hit !== undefined) return hit
    const stack = [{ id, children: adj.get(id) ?? [], index: 0, best: 0 }]
    visiting.add(id)
    while (stack.length) {
      const frame = stack[stack.length - 1]
      if (frame.index >= frame.children.length) {
        visiting.delete(frame.id)
        memo.set(frame.id, frame.best)
        stack.pop()
        const parent = stack.at(-1)
        if (parent) parent.best = Math.max(parent.best, 1 + frame.best)
        continue
      }
      const child = frame.children[frame.index++]
      if (!byId.has(child)) continue
      const known = memo.get(child)
      if (known !== undefined || visiting.has(child)) {
        frame.best = Math.max(frame.best, 1 + (known ?? 0))
        continue
      }
      visiting.add(child)
      stack.push({ id: child, children: adj.get(child) ?? [], index: 0, best: 0 })
    }
    return memo.get(id)!
  }
}

function deepestNext(
  id: string,
  adj: Map<string, string[]>,
  byId: Map<string, GraphNode>,
  depth: (id: string) => number,
): string | null {
  let best: string | null = null
  let bestDepth = -1
  for (const next of adj.get(id) ?? []) {
    const node = byId.get(next)
    if (!node) continue
    const d = depth(next)
    if (d > bestDepth) {
      best = next
      bestDepth = d
      continue
    }
    if (d === bestDepth && best) {
      const incumbent = byId.get(best)
      if (incumbent && chainOrder(node, incumbent) < 0) best = next
    }
  }
  return best
}

export function mainPath(
  g: Pick<GraphModel, 'nodes' | 'edges'>,
  id: string | null,
): string[] | null {
  if (!id) return null
  const { byId, up, down } = chainGraph(g)
  const seed = chainSeed(byId, id)
  if (!seed) return null
  const depthUp = chainDepth(up, byId)
  const depthDown = chainDepth(down, byId)
  const seen = new Set<string>([seed])
  const path = [seed]
  let cur: string = seed
  for (;;) {
    const next = deepestNext(cur, up, byId, depthUp)
    if (!next || seen.has(next)) break
    seen.add(next)
    path.push(next)
    cur = next
  }
  path.reverse()
  cur = seed
  for (;;) {
    const next: string | null = deepestNext(cur, down, byId, depthDown)
    if (!next || seen.has(next)) break
    seen.add(next)
    path.push(next)
    cur = next
  }
  return path
}
