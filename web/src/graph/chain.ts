import {
  indexGraph,
  mainPath,
  type EdgeKind,
  type GraphEdge,
  type GraphModel,
  type GraphNode,
} from './model.ts'

export type HopRelation = 'premise' | 'produce'

export interface ChainHop {
  index: number
  id: string
  type: GraphNode['type']
  title: string
  kind?: string
  status?: string
  at?: string
  relation: HopRelation | null
  edges: string[]
  otherUses: { id: string; title: string }[]
}

export interface Chain {
  hops: ChainHop[]
  main: string[]
  near: Set<string>
  mainEdges: Set<string>
  nearEdges: Set<string>
}

const CHAIN_KINDS: ReadonlySet<EdgeKind> = new Set<EdgeKind>(['premise', 'intent'])

export function premiseConsumers(model: Pick<GraphModel, 'edges' | 'byId'>, factID: string): string[] {
  const out: string[] = []
  for (const e of model.edges) {
    if (e.kind !== 'premise' || e.source !== factID) continue
    const target = model.byId.get(e.target)
    if (!target || (target.type !== 'step' && target.type !== 'intent')) continue
    if (!out.includes(e.target)) out.push(e.target)
  }
  return out
}

export function chainView(model: GraphModel, id: string | null): Chain | null {
  const path = mainPath(model, id)
  if (!path || path.length === 0) return null
  const main = new Set(path)

  const incident = new Map<string, GraphEdge[]>()
  for (const e of model.edges) {
    if (!CHAIN_KINDS.has(e.kind) && e.kind !== 'delegation') continue
    if (!model.byId.has(e.source) || !model.byId.has(e.target)) continue
    for (const end of [e.source, e.target]) {
      const rows = incident.get(end)
      if (rows) rows.push(e)
      else incident.set(end, [e])
    }
  }

  const hopEdges: string[][] = path.map(() => [])
  const hopRelations: (HopRelation | null)[] = path.map(() => null)
  const mainEdges = new Set<string>()
  for (let i = 1; i < path.length; i++) {
    const a = path[i - 1]
    const b = path[i]
    const between = (incident.get(a) ?? []).filter(
      (edge) => edge.source === a && edge.target === b && CHAIN_KINDS.has(edge.kind),
    )
    if (between.length === 0) continue
    hopEdges[i] = between.map((e) => e.id)
    hopRelations[i] = between[0].kind === 'premise' ? 'premise' : 'produce'
    for (const e of between) mainEdges.add(e.id)
  }

  const near = new Set<string>()
  const addNear = (candidate: string) => {
    if (main.has(candidate) || !model.byId.has(candidate)) return
    near.add(candidate)
  }
  for (const nodeID of path) {
    if (model.byId.get(nodeID)?.type === 'project') continue
    for (const e of incident.get(nodeID) ?? []) addNear(e.source === nodeID ? e.target : e.source)
  }
  for (const nodeID of [...near]) {
    const node = model.byId.get(nodeID)
    if (!node || (node.type !== 'step' && node.type !== 'intent')) continue
    for (const e of incident.get(nodeID) ?? []) addNear(e.source === nodeID ? e.target : e.source)
  }

  const nearEdges = new Set<string>()
  for (const id of [...path, ...near]) {
    if (model.byId.get(id)?.type === 'project') continue
    for (const edge of incident.get(id) ?? []) {
      if (!mainEdges.has(edge.id)) nearEdges.add(edge.id)
    }
  }

  const hops: ChainHop[] = path.map((nodeID, i) => {
    const node = model.byId.get(nodeID)
    const others =
      node?.type === 'fact'
        ? [...new Set((incident.get(nodeID) ?? [])
            .filter((e) => e.kind === 'premise' && e.source === nodeID)
            .map((e) => e.target))]
            .filter((id) => ['step', 'intent'].includes(model.byId.get(id)?.type ?? ''))
            .filter((intentID) => !main.has(intentID))
            .map((intentID) => ({ id: intentID, title: model.byId.get(intentID)?.label ?? intentID }))
        : []
    return {
      index: i + 1,
      id: nodeID,
      type: node?.type ?? 'fact',
      title: node?.label ?? nodeID,
      kind: node?.kind,
      status: node?.status,
      at: node?.orderTime,
      relation: hopRelations[i],
      edges: hopEdges[i],
      otherUses: others,
    }
  })

  return {
    hops,
    main: path,
    near,
    mainEdges,
    nearEdges,
  }
}

export function projectMainPath(model: GraphModel, chain: Pick<Chain, 'main' | 'hops'>): GraphModel | null {
  const nodes: GraphNode[] = []
  const edges: GraphEdge[] = []
  for (const [i, id] of chain.main.entries()) {
    const node = model.byId.get(id)
    if (!node) return null
    nodes.push({ ...node, depth: i, degree: 0 })
    if (i === 0) continue
    const edge = chain.hops[i].edges.map((edgeID) => model.edgesById.get(edgeID)).find(Boolean)
    if (!edge) return null
    edges.push(edge)
  }
  const path = indexGraph(nodes, edges)
  for (const edge of edges) {
    path.byId.get(edge.source)!.degree++
    path.byId.get(edge.target)!.degree++
  }
  return path
}

function chainNeighbours(model: Pick<GraphModel, 'nodes' | 'edges' | 'byId'>): {
  up: Map<string, string[]>
  down: Map<string, string[]>
} {
  const up = new Map<string, string[]>()
  const down = new Map<string, string[]>()
  const push = (map: Map<string, string[]>, key: string, value: string) => {
    const rows = map.get(key)
    if (rows) {
      if (!rows.includes(value)) rows.push(value)
    } else map.set(key, [value])
  }
  for (const e of model.edges) {
    if (!CHAIN_KINDS.has(e.kind) && e.kind !== 'delegation') continue
    if (!model.byId.has(e.source) || !model.byId.has(e.target)) continue
    push(down, e.source, e.target)
    push(up, e.target, e.source)
  }
  return { up, down }
}

export function subtree(model: GraphModel, id: string | null, down = 2): Set<string> | null {
  if (!id) return null
  const ghostStep = id.startsWith('w:') ? `s:${id.slice(2)}` : null
  const seed = ghostStep && model.byId.has(ghostStep) ? ghostStep : model.byId.has(id) ? id : null
  if (!seed) return null
  const { up, down: successors } = chainNeighbours(model)
  const out = new Set<string>([seed])
  const queue = [...(up.get(seed) ?? [])]
  const seen = new Set<string>([seed])
  while (queue.length > 0) {
    const cur = queue.shift()!
    if (seen.has(cur) || !model.byId.has(cur)) continue
    seen.add(cur)
    out.add(cur)
    for (const parent of up.get(cur) ?? []) if (!seen.has(parent)) queue.push(parent)
  }
  let frontier = [seed]
  for (let depth = 0; depth < down; depth++) {
    const next: string[] = []
    for (const cur of frontier) {
      for (const child of successors.get(cur) ?? []) {
        if (out.has(child) || !model.byId.has(child)) continue
        out.add(child)
        next.push(child)
      }
    }
    frontier = next
    if (frontier.length === 0) break
  }
  for (const id of [...out]) {
    if (!id.startsWith('s:')) continue
    const produced = (successors.get(id) ?? []).filter((child) => out.has(child) && model.byId.get(child)?.type !== 'subagent')
    if (produced.length === 0) out.add(`w:${id.slice(2)}`)
  }
  return out
}
