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

// The pure page algebra also lives in graph-pages.ts (testable without React);
// re-exported here so callers that already import this module keep one entry.
export { graphPageKey, mergeGraphPages } from './graph-pages.ts'

// The graph page is a fixed snapshot: the whole ledger is read once, and new
// content is admitted only by reloading a whole snapshot (manual refresh, or the
// 实时 probe in GraphPanel), so a live write can never move the cursor
// underneath it. Pages of two versions are never merged.
//
// The map shows the whole engagement — there is no "load more" affordance to
// click — so the reader pages until the snapshot reports `has_more: false`. The
// server bounds every page by rows *and* by a byte budget, so the page count is
// data-dependent; stopping early would silently draw a partial map. The merged
// snapshot is written once at the end: calling setData per page would rebuild
// the model — and re-run the layout — while nothing is on screen to look at.
//
// Leaving the page keeps the data: only a refresh or a project switch swaps the
// snapshot.

/** One graph page may not hang the map for ever. */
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
  // The page read in flight. A newer load (live reload, manual refresh, project
  // switch) aborts it: the generation check already drops its result, but the
  // server work and the browser connection would otherwise run to completion and
  // a busy engagement could stack several whole-snapshot reads on top of each
  // other — the map then spends its time parsing snapshots nobody will see.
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
        // A deep link (`nextRoot`) is a neighborhood, not the whole ledger: it
        // stops as soon as the root is on hand. Everything else reads to the
        // end of the snapshot.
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
              // A page that never answers must not leave the map loading for
              // ever; the timeout turns it into the same honest partial read a
              // failed page already produces.
              { signal: controller.signal, timeoutMs: GRAPH_PAGE_TIMEOUT_MS },
            )
          } catch (e) {
            // A superseded read returns quietly; its result is not the map's.
            if (generation.current !== request) return
            // A mid-read failure still hands over the pages already on hand;
            // that partial snapshot is reported below, never passed off as whole.
            failure = e instanceof Error && e.name === 'TimeoutError'
              ? new Error('图谱读取超时（30 秒），已停止等待；刷新可重试')
              : e
            break
          }
          if (generation.current !== request) return
          const key = graphPageKey(next)
          if (page === 0) snapshot = key
          // The snapshot moved between pages: keep the consistent prefix.
          else if (key !== snapshot) break
          pages.push(next)
          if (!next.has_more) break
          if (nextRoot && graphHasRoot(next, nextRoot)) break
          const nextCursor = (next.next_cursor ?? '').trim()
          // A cursor that does not advance refetches the same page until the
          // page cap — a busy loop that reads as a frozen map. Stop and say so.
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
        // Honest partial reads: a page that failed, a snapshot that moved
        // between pages, or a ledger so large the page budget ran out all leave
        // `has_more` set. Say it, so the node counter ("快照已载 x/y") and the map
        // never disagree silently. A deep-link focus is partial by design (it is
        // one neighborhood), so it is not an error.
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
      // A different project is a different ledger: drop the old snapshot even
      // while the page is inactive, so the first activation cannot show it.
      projectRef.current = project
      generation.current++
      loaded.current = false
      committed.current = null
      setData(undefined)
      setRoot('')
      setError(undefined)
    }
    if (!active) {
      // Leaving the page keeps the snapshot; only the loading flag settles.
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
