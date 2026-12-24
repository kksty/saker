import { useMemo, useRef } from 'react'
import type { GraphModel } from '@/graph/model'
import {
  resolveGraphModelMemo,
  type GraphFiltersState,
  type GraphModelMemo,
  type GraphModelSource,
  type GraphViewMode,
} from '@/lib/graph-model-cache'

export { defaultGraphFilters } from '@/lib/graph-model-cache'
export type { GraphFiltersState, GraphModelSource } from '@/lib/graph-model-cache'

export function useGraphModel(
  source: GraphModelSource,
  filters: GraphFiltersState,
  view: GraphViewMode = 'fact',
  keepIds?: ReadonlySet<string> | null,
): GraphModel {
  const memoRef = useRef<GraphModelMemo | null>(null)
  const { data, project, runs, defaultModel } = source
  return useMemo(() => {
    const next = resolveGraphModelMemo(memoRef.current, source, filters, Date.now(), view, keepIds)
    memoRef.current = next
    return next.model
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [data, project, runs, defaultModel, filters, view, keepIds])
}
