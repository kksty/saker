import type { EdgeKind, GraphModel, GraphNode } from './model.ts'

const RELATIONS: Partial<Record<EdgeKind, readonly [incoming: string, outgoing: string]>> = {
  premise: ['上游前提', '后续意图'],
  intent: ['来源意图', '下游结果'],
  goal: ['目标依据', '关联目标'],
  supports: ['支持事实', '关联目标'],
  reference: ['引用', '引用此条的意图'],
  pin: ['置顶参考', '置顶此条的意图'],
}

export interface GraphRelationGroup {
  label: string
  nodes: GraphNode[]
}

export function graphRelations(
  model: Pick<GraphModel, 'edges' | 'byId'>,
  selected: string,
  visible?: (id: string) => boolean,
): GraphRelationGroup[] {
  const groups = new Map<string, Map<string, GraphNode>>()
  if (visible && !visible(selected)) return []
  const selectedNode = model.byId.get(selected)
  for (const edge of model.edges) {
    const incoming = edge.target === selected
    if (!incoming && edge.source !== selected) continue
    const related = model.byId.get(incoming ? edge.source : edge.target)
    const factPremise = edge.kind === 'premise' && selectedNode?.type === 'fact' && related?.type === 'fact'
    const label = factPremise
      ? (incoming ? '推导前提' : '以它为推导前提')
      : edge.kind === 'premise' && incoming && related?.type === 'project'
        ? '任务文档'
        : RELATIONS[edge.kind]?.[incoming ? 0 : 1]
    if (!label || !related || related.type === 'ghost' || (visible && !visible(related.id))) continue
    const nodes = groups.get(label) ?? new Map<string, GraphNode>()
    nodes.set(related.id, related)
    groups.set(label, nodes)
  }
  return [...groups].map(([label, nodes]) => ({ label, nodes: [...nodes.values()] }))
}
