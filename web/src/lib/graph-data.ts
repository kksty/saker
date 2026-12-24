import { startTransition, useCallback, useEffect, useRef, useState } from 'react'
import { api, type GraphRead } from './api.ts'
import {
  GRAPH_ALL_MAX_PAGES,
  GRAPH_FOCUS_MAX_PAGES,
  GRAPH_PAGE_LIMIT,
  GRAPH_PAGE_MAX_BYTES,
  graphHasRoot,
  graphPageKey,
  collectGraphPages,
} from './graph-pages.ts'

export { graphPageKey, mergeGraphPages } from './graph-pages.ts'

const GRAPH_PAGE_TIMEOUT_MS = 30_000

export function useGraphSnapshot(active: boolean, project: string) {
  const [data, setData] = useState<GraphRead>()
  const [loading, setLoading] = useState(true)
  const [error, setError] = useState<string>()
  const [root, setRoot] = useState('')
  const generation = useRef(0)
  const loaded = useRef(false)
  const committed = useRef<{ root: string; complete: boolean } | null>(null)
  const projectRef = useRef(project)
  const inFlight = useRef<AbortController | null>(null)

  const load = useCallback(
    async (nextRoot: string) => {
      const request = ++generation.current
      inFlight.current?.abort()
      const controller = new AbortController()
      inFlight.current = controller
      setLoading(true)
      setError(undefined)
      setRoot(nextRoot)
      try {
        const maxPages = nextRoot ? GRAPH_FOCUS_MAX_PAGES : GRAPH_ALL_MAX_PAGES
        const pages: GraphRead[] = []
        let failure: unknown
        let snapshot = ''
        let cursor = ''
        for (let page = 0; page < maxPages; page++) {
          let next: GraphRead
          try {
            next = await api.graph(
              {
                ...(nextRoot ? { root: nextRoot } : {}),
                ...(cursor ? { cursor } : {}),
                limit: GRAPH_PAGE_LIMIT,
                max_bytes: GRAPH_PAGE_MAX_BYTES,
                order: 'structural',
                projection: 'graph',
              },
              { signal: controller.signal, timeoutMs: GRAPH_PAGE_TIMEOUT_MS },
            )
          } catch (e) {
            if (generation.current !== request) return
            failure = e instanceof Error && e.name === 'TimeoutError'
              ? new Error('图谱读取超时（30 秒），已停止等待；刷新可重试')
              : e
            break
          }
          if (generation.current !== request) return
          const key = graphPageKey(next)
          if (page === 0) snapshot = key
          else if (key !== snapshot) break
          pages.push(next)
          if (!next.has_more) break
          if (nextRoot && graphHasRoot(next, nextRoot)) break
          const nextCursor = (next.next_cursor ?? '').trim()
          if (nextCursor === cursor) {
            failure = new Error('图谱快照游标没有前进，已停止读取')
            break
          }
          cursor = nextCursor
          if (!cursor) break
        }
        if (generation.current !== request) return
        const [first, ...rest] = pages
        if (!first) throw failure ?? new Error('graph snapshot is empty')
        const next = collectGraphPages([first, ...rest])
        const readError = failure
          ? (failure instanceof Error ? failure.message : String(failure))
          : !nextRoot && next.has_more ? `快照未读完：已载入 ${pages.length} 页，刷新可重试` : undefined
        if (readError && committed.current?.root === nextRoot && committed.current.complete) {
          setError(`${readError}。继续显示上次完整快照。`)
          return
        }
        setError(readError)
        const publish = () => setData(next)
        if (loaded.current) startTransition(publish)
        else publish()
        loaded.current = true
        committed.current = { root: nextRoot, complete: !readError }
      } catch (e) {
        if (generation.current === request) {
          setError(e instanceof Error ? e.message : String(e))
        }
      } finally {
        if (inFlight.current === controller) inFlight.current = null
        if (generation.current === request) {
          setLoading(false)
        }
      }
    },
    [],
  )

  useEffect(() => {
    const switched = projectRef.current !== project
    if (switched) {
      projectRef.current = project
      generation.current++
      loaded.current = false
      committed.current = null
      setData(undefined)
      setRoot('')
      setError(undefined)
    }
    if (!active) {
      setLoading(false)
      return
    }
    if (switched || !loaded.current) void load('')
  }, [active, project, load])

  useEffect(() => () => {
    generation.current++
    inFlight.current?.abort()
    inFlight.current = null
  }, [])

  const reload = useCallback(() => {
    void load(root)
  }, [load, root])

  return { data, loading, error, root, reload, focus: load }
}
