import { GraphInspector } from '@/components/GraphInspector'
import type { GraphEdge, GraphModel } from '@/graph/model'
import { useHovered } from '@/graph/view-store'
import type { RunPulse } from '@/lib/types'

export function GraphHoverInspector({
  model,
  selected,
  pulseFor,
  width,
}: {
  model: GraphModel
  selected?: string | null
  pulseFor?: (intentID: string) => RunPulse | undefined
  width?: number
}) {
  const hovered = useHovered()
  if (!hovered) return null
  if (selected && hovered === selected) return null

  const node = model.byId.get(hovered) ?? null
  const edge: GraphEdge | null = node ? null : (model.edgesById?.get(hovered) ?? null)
  if (!node && !edge) return null

  const intent = node?.meta?.intent ?? edge?.intent
  const step = intent ? (model.stepByIntent?.get(intent.id) ?? null) : null
  const pulse = intent && pulseFor ? pulseFor(intent.id) : undefined

  return <GraphInspector node={node} edge={edge} pulse={pulse} model={node?.model ?? step?.model} width={width} />
}
