import { Suspense, lazy, useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { Crosshair, Download, GitBranch, LoaderCircle, Map as MapIcon, MoreHorizontal, Plus, RefreshCw, SearchX, X } from 'lucide-react'
import { Button, DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuTrigger, EmptyState } from '@cyber/ui'
import { cn } from '@cyber/theme'
import { BoardSummary, MetaRule } from '@/components/BoardCounters'
import { CommanderCard } from '@/components/CommanderCard'
import { GraphCanvas, type GraphControls } from '@/components/GraphCanvas'
import { GraphChatDock } from '@/components/GraphChatDock'
import { Page } from '@/components/Page'
import { ProjectTokens } from '@/components/TokenUsage'
import { cameraStorageKey } from '@/graph/camera'
import { useViewWidth } from '@/graph/view-store'
import { useGraphPalette } from '@/graph/use-palette'
import type { GraphNode } from '@/graph/model'
import type { LayoutMode } from '@/graph/sim'
import { intentFactIndex } from '@/graph/aggregate'
import { buildTimelineFromSnapshot, playbackCursorAt, revealedCount, timelineGate, revealedIn, timelineAnchor, timelineCursor, type TimelineAnchor } from '@/graph/timeline'
import { chainView, projectMainPath, type Chain } from '@/graph/chain'
import { graphRelations } from '@/graph/relations'
import { openGoalsForPanel } from '@/lib/dashboard'
import { fmtTime } from '@/lib/format'
import { graphEmptyKind } from '@/lib/graph-empty'
import { hasNewContent, liveReloadDelay, shouldLiveReload } from '@/lib/graph-live'
import { graphSelectionRoot } from '@/lib/graph-pages'
import { cycleSearchIndex, searchGraph } from '@/lib/graph-search'
import { useSessionState } from '@/lib/session-state'
import { api, type ChangePage } from '@/lib/api'
import type { useGraphSnapshot } from '@/lib/graph-data'
import { useDebounced, useLoad, usePoll } from '@/lib/hooks'
import type { BoardResponse, ProjectInfo } from '@/lib/types'
import { GraphFilters } from './GraphFilters'
import { GraphHoverInspector } from './GraphHoverInspector'
import { GraphLegend } from './GraphLegend'
import { GraphListView } from './GraphListView'
import { GraphMessageEffects } from './GraphMessageEffects'
import { GraphMinimap } from './GraphMinimap'
import { factPremiseFilter, focusFactLabel } from '@/graph/render'
import { GraphTimeline } from './GraphTimeline'
import { GraphToolbar } from './GraphToolbar'
import { useDockSize } from './DockResize'
import { GraphResizeHandle, useGraphCardResize } from './GraphResize'
import { defaultGraphFilters, useGraphModel, type GraphFiltersState } from './use-graph-model'
import type { GraphViewMode } from '@/lib/graph-model-cache'

export type GraphSnapshot = ReturnType<typeof useGraphSnapshot>

const TIMELINE_PLAY_MS = 60_000
const PLAYBACK_MAX_FRAME_MS = 250

const OVERLAY_GAP = 12
const NARROW_MAP_PX = 704
const INTENT_VIEW_THRESHOLD = 600
const VIEW_STORAGE_KEY = 'saker.graph.view'

const GraphNodePanel = lazy(() => import('./GraphNodePanel'))

interface GraphPanelProps {
  current: string
  project?: ProjectInfo
  board?: BoardResponse
  graph: GraphSnapshot
  selected: string | null
  onSelect: (id: string | null) => void
  onNavigate: (view: string) => void
  onOpenRun: (runID: string) => void
  onOpenParticipantConversation: (participantID: string) => void
  onCreateIntent: () => void
  onRefresh: () => void
  onError: (error: string | undefined) => void
  claimVersion?: number
  compareWith?: string
  compareWithClaim?: number
}

export function GraphPanel({
  current,
  project,
  board,
  graph,
  selected,
  onSelect,
  onNavigate,
  onOpenRun,
  onOpenParticipantConversation,
  onCreateIntent,
  onRefresh,
  onError,
  claimVersion,
  compareWith,
  compareWithClaim,
}: GraphPanelProps) {
  const canvas = useRef<GraphControls | null>(null)
  const exporting = useRef<AbortController | null>(null)
  const [exportBusy, setExportBusy] = useState(false)
  const [exportNotice, setExportNotice] = useState<{ error: boolean; text: string }>()
  useEffect(() => () => exporting.current?.abort(), [])

  async function downloadGraph() {
    if (exporting.current) return
    const controller = new AbortController()
    exporting.current = controller
    setExportBusy(true)
    setExportNotice(undefined)
    try {
      const { blob, filename } = await api.exportGraph(controller.signal)
      if (controller.signal.aborted) return
      const url = URL.createObjectURL(blob)
      const link = document.createElement('a')
      link.href = url
      link.download = filename
      document.body.append(link)
      try {
        link.click()
        setExportNotice({ error: false, text: `已发起下载 · ${filename}` })
      } finally {
        link.remove()
        window.setTimeout(() => URL.revokeObjectURL(url), 30_000)
      }
    } catch (error) {
      if (!controller.signal.aborted) {
        setExportNotice({ error: true, text: `导出全图失败：${error instanceof Error ? error.message : String(error)}` })
      }
    } finally {
      exporting.current = null
      if (!controller.signal.aborted) setExportBusy(false)
    }
  }
  useEffect(() => {
    void import('./GraphNodePanel')
  }, [])
  const stageWidth = useViewWidth()
  const palette = useGraphPalette()
  const compactMap = stageWidth > 0 && stageWidth < NARROW_MAP_PX
  const [minimapOpen, setMinimapOpen] = useState(false)
  const dock = useDockSize(stageWidth)
  const filterCard = useRef<HTMLDivElement | null>(null)
  const filterResize = useGraphCardResize('saker.graph.filterSize', 'bottom-right', filterCard)
  const bottomStack = useRef<HTMLDivElement | null>(null)
  const timelineStrip = useRef<HTMLDivElement | null>(null)
  const [timelineOpen, setTimelineOpen] = useState(false)
  const [insets, setInsets] = useState({ left: 0, bottom: 0 })
  useEffect(() => {
    const filter = filterCard.current
    const stack = bottomStack.current
    const stage = stack?.parentElement
    if (!filter || !stack || !stage) return
    const footer = timelineStrip.current
    const read = () => {
      const narrow = stage.clientWidth < NARROW_MAP_PX
      const leftEdge = (el: HTMLDivElement) => el.offsetWidth > 0 ? el.offsetLeft + el.offsetWidth + OVERLAY_GAP : 0
      const filterEdge = leftEdge(filter)
      const left = narrow ? 0 : Math.max(filterEdge, leftEdge(stack))
      const bottom = Math.max(
        ...[narrow ? stack : null, footer].map((overlay) =>
          overlay && overlay.offsetHeight > 0 ? stage.clientHeight - overlay.offsetTop + OVERLAY_GAP : 0),
      )
      setInsets((previous) =>
        previous.left === left && previous.bottom === bottom
          ? previous
          : { left, bottom })
    }
    read()
    if (typeof ResizeObserver === 'undefined') return
    const observer = new ResizeObserver(read)
    observer.observe(stage)
    observer.observe(filter)
    observer.observe(stack)
    if (footer) observer.observe(footer)
    return () => observer.disconnect()
  }, [timelineOpen])
  const runs = usePoll(api.graphRuns, 6000)
  const goalList = usePoll(api.goals, 15000)
  const connection = useLoad(api.settings, [])
  const changesSince = useRef<number | undefined>(undefined)
  const changes = usePoll(
    () => {
      const since = graph.data?.snapshot_version?.seq
      changesSince.current = since
      return since === undefined
        ? Promise.resolve<ChangePage>({
            changes: [],
            has_more: false,
            high_watermark: { epoch: '', seq: 0 },
            pending: 0,
          })
        : api.changes({ since })
    },
    6000,
    [graph.data?.snapshot_version?.seq],
  )
  const [live, setLive] = useSessionState('graph.live', true)
  const lastLiveReload = useRef(0)
  const attemptedUpdate = useRef('')

  const [savedFilters, saveFilters] = useSessionState('graph.filters', {
    ...defaultGraphFilters(),
    hiddenKinds: [] as string[],
    hideNotes: false,
    intentStatuses: [] as string[],
    intentOnlyFindings: false,
    intentFoldDone: false,
    intentFoldDepth: 0,
  })
  const filters = useMemo<GraphFiltersState>(
    () => ({ ...defaultGraphFilters(), ...savedFilters, hiddenKinds: new Set(savedFilters.hiddenKinds) }),
    [savedFilters],
  )
  const setFilters = (next: GraphFiltersState | ((previous: GraphFiltersState) => GraphFiltersState)) => {
    const value = typeof next === 'function' ? next(filters) : next
    saveFilters({
      ...value,
      hiddenKinds: [...value.hiddenKinds],
      hideNotes: value.hideNotes ?? false,
      intentStatuses: value.intentStatuses ?? [],
      intentOnlyFindings: value.intentOnlyFindings ?? false,
      intentFoldDone: value.intentFoldDone ?? false,
      intentFoldDepth: value.intentFoldDepth ?? 0,
    })
  }
  const [q, setQ] = useSessionState('graph.search', '')
  const query = useDebounced(q, 200)
  const [showLabels, setShowLabels] = useState(false)
  const [layout, setLayout] = useState<LayoutMode>(() => {
    try {
      const saved = localStorage.getItem('saker.graph.layout')
      return saved === 'force' || saved === 'orbit' ? saved : 'layered'
    } catch {
      return 'layered'
    }
  })
  const [chatDock, setChatDock] = useState(false)
  const [listView, setListView] = useState(false)
  const [timeAnchor, setTimeAnchor] = useState<TimelineAnchor | null>(null)
  const [timelinePlaying, setTimelinePlaying] = useState(false)
  const [timelineSpeed, setTimelineSpeed] = useState(1)
  const [relatedOnly, setRelatedOnly] = useSessionState('graph.relatedOnly', false)
  const [hoverPreview, setHoverPreview] = useSessionState('graph.hoverPreviewOn', true)
  const [coldDim, setColdDim] = useState(() => {
    try {
      return localStorage.getItem('graph.coldDimOn') === '1'
    } catch {
      return false
    }
  })
  const toggleColdDim = (next: boolean) => {
    setColdDim(next)
    try {
      localStorage.setItem('graph.coldDimOn', next ? '1' : '0')
    } catch {
    }
  }

  const chooseLayout = (next: LayoutMode) => {
    setLayout(next)
    try {
      localStorage.setItem('saker.graph.layout', next)
    } catch {
    }
  }

  const defaultModel = connection.data?.model ?? ''
  const [viewChoice, setViewChoice] = useState<'auto' | GraphViewMode>(() => {
    try {
      const stored = localStorage.getItem(VIEW_STORAGE_KEY)
      return stored === 'intent' || stored === 'fact' ? stored : 'auto'
    } catch {
      return 'auto'
    }
  })
  const snapshotNodeCount =
    (graph.data?.facts?.length ?? 0) + (graph.data?.intents?.length ?? 0) + (graph.data?.goals?.length ?? 0)
  const view: GraphViewMode =
    viewChoice === 'auto'
      ? snapshotNodeCount > INTENT_VIEW_THRESHOLD ? 'intent' : 'fact'
      : viewChoice
  const chooseView = (next: GraphViewMode) => {
    setViewChoice(next)
    try {
      localStorage.setItem(VIEW_STORAGE_KEY, next)
    } catch {
    }
  }
  const keepIds = useMemo(() => {
    if (!selected || selected.includes('->')) return undefined
    if (!/^[fsgw]:/.test(selected)) return undefined
    const keep = new Set<string>([selected])
    if (selected.startsWith('w:')) keep.add(`s:${selected.slice(2)}`)
    return keep
  }, [selected])
  const fullModel = useGraphModel(
    { data: graph.data, project, runs: runs.data ?? [], defaultModel },
    filters,
    view,
    keepIds,
  )
  const [pathScope, setPathScope] = useState<{ root: string; chain: Chain } | null>(null)
  const [showPathMap, setShowPathMap] = useState(false)
  const projected = useMemo(() => pathScope ? projectMainPath(fullModel, pathScope.chain) : null, [fullModel, pathScope])
  const chainRoot = pathScope?.root ?? null
  const chainActive = Boolean(projected && (!selected || selected === chainRoot
    || projected.byId.has(selected) || projected.edgesById.has(selected)))
  const model = chainActive && projected ? projected : fullModel
  const activeLayout = chainActive ? 'layered' : layout
  const canvasSelection = chainActive && selected?.startsWith('w:') ? `s:${selected.slice(2)}` : selected
  const edgeVisible = useMemo(
    () => factPremiseFilter(canvasSelection, filters.showAllFactPremises),
    [canvasSelection, filters.showAllFactPremises],
  )

  useEffect(() => {
    if (chainRoot && !chainActive) setPathScope(null)
  }, [chainRoot, chainActive])

  const frameMode = chainActive ? 'chain' : layout
  const framedMode = useRef({ frameMode, layout })
  useEffect(() => {
    const previous = framedMode.current
    framedMode.current = { frameMode, layout }
    if (previous.frameMode === frameMode) return
    if (previous.frameMode === 'chain' && previous.layout === layout) return
    const id = requestAnimationFrame(() => canvas.current?.fit({
      margin: frameMode === 'chain' ? 0.06 : 0.12,
      leftInset: frameMode === 'chain' ? 0 : undefined,
      capAtOne: true,
    }))
    return () => cancelAnimationFrame(id)
  }, [frameMode, layout])

  const framedView = useRef(view)
  useEffect(() => {
    const previous = framedView.current
    framedView.current = view
    if (viewChoice === 'auto' || previous === view) return
    const id = requestAnimationFrame(() => canvas.current?.fit({ margin: 0.08, capAtOne: true }))
    return () => cancelAnimationFrame(id)
  }, [view, viewChoice])

  useEffect(() => {
    onError(graph.error || runs.error || goalList.error)
  }, [graph.error, runs.error, goalList.error, onError])

  const chain = useMemo(() => selected ? chainView(model, canvasSelection) : null, [model, selected, canvasSelection])

  const chainFactLabels = useMemo(() => {
    if (!chain) return []
    const rows: { id: string; label: string }[] = []
    for (const id of chain.main) {
      const node = model.byId.get(id)
      if (node?.type === 'fact') rows.push({ id, label: focusFactLabel(node.label) })
    }
    return rows
  }, [chain, model])

  const factIndex = useMemo(
    () => view === 'intent' && graph.data
      ? intentFactIndex({ facts: graph.data.facts ?? [], intents: graph.data.intents ?? [] })
      : undefined,
    [view, graph.data],
  )

  useEffect(() => {
    if (view !== 'intent') return
    if (selected?.startsWith('f:') || selected?.startsWith('w:')) chooseView('fact')
  }, [view, selected])

  useEffect(() => {
    if (!graph.data || graph.loading || !selected) return
    const root = graphSelectionRoot(selected)
    if (!root) return
    if (view === 'intent' && root.startsWith('fact:')) return
    if (graph.root !== root && !fullModel.byId.has(selected)) void graph.focus(root)
  }, [graph.data, graph.loading, graph.root, selected, fullModel, view])

  const viewStats = useMemo(() => {
    const facts = graph.data?.facts ?? []
    let notes = 0
    let findings = 0
    for (const fact of facts) {
      if (fact.kind === 'note') notes++
      else if (fact.kind !== 'host') findings++
    }
    const intentNodes = model.nodes.filter((node) => node.type === 'step').length
    return {
      facts: facts.length,
      notes,
      findings,
      intents: intentNodes,
      nodes: model.nodes.length,
      edges: model.edges.filter(e => !e.layoutOnly).length,
    }
  }, [graph.data, model])

  const graphReady = !graph.loading

  const search = useMemo(
    () => searchGraph(model, query, factIndex ? { factIndex } : undefined),
    [query, model, factIndex],
  )
  const matches = search.matches
  const [activeHit, setActiveHit] = useState(-1)
  const [landedHit, setLandedHit] = useState<string | null>(null)
  useEffect(() => {
    setActiveHit(search.hits.length > 0 ? 0 : -1)
    setLandedHit(null)
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [query])
  useEffect(() => {
    setActiveHit((current) => {
      if (search.hits.length === 0) return -1
      if (current < 0) return 0
      return Math.min(current, search.hits.length - 1)
    })
  }, [search.hits.length])
  const activeMatchId = activeHit >= 0 ? search.hits[activeHit]?.node.id ?? null : null

  const openGoals = useMemo(() => openGoalsForPanel(goalList.data, board), [goalList.data, board])

  const selectedEdge = selected ? fullModel.edgesById.get(selected) : undefined
  const selectedStep = selectedEdge?.intent?.id
    ? fullModel.stepByIntent.get(selectedEdge.intent.id)
    : undefined
  const node: GraphNode | null = selectedEdge?.intent
    ? {
        id: selectedEdge.id,
        type: 'intent',
        label: selectedEdge.intent.title,
        sub: selectedEdge.intent.description,
        status: selectedEdge.intent.status,
        x: 0,
        y: 0,
        vx: 0,
        vy: 0,
        degree: 0,
        w: 0,
        h: 0,
        depth: 1,
        model: selectedStep?.model,
        origin: selectedStep?.origin,
        helpers: selectedStep?.helpers,
        meta: { intent: selectedEdge.intent },
      }
    : selected
      ? (fullModel.byId.get(selected) ?? null)
      : null
  const showNodePanel = !chatDock && Boolean(node) && !(chainActive && compactMap && showPathMap)
  const panelIntentID = node?.meta?.intent?.id
  const intentTextOmitted = useMemo(() => !!panelIntentID && graph.data?.details?.some(
    item => item.id === `intent:${panelIntentID}` && item.omitted.includes('full_text'),
  ), [graph.data?.details, panelIntentID])

  const selectedIntentID = useMemo(() => {
    if (!selected) return null
    const edge = model.edgesById.get(selected)
    if (edge?.intent?.id) return edge.intent.id
    if (selected.startsWith('s:')) return selected.slice(2)
    return model.byId.get(selected)?.meta?.intent?.id ?? null
  }, [selected, model])


  const { facts, intents, goals } = graph.data ?? {}
  const timeline = useMemo(() => buildTimelineFromSnapshot({ facts, intents, goals }), [facts, intents, goals])
  const timelineUsable = timeline.order.length > 1
  const timeCursor = timelineCursor(timeline, timeAnchor)
  const setTimeCursor = useCallback((cursor: number | null) => {
    setTimeAnchor(timelineAnchor(timeline, cursor))
  }, [timeline])
  const timeRanks = useMemo(() => {
    if (!timelineOpen) return timeline
    const rank = new Map(timeline.rank)
    for (const edge of fullModel.edges) {
      if (edge.kind !== 'delegation') continue
      const parentRank = rank.get(edge.source)
      if (parentRank !== undefined) rank.set(edge.target, parentRank)
    }
    return { ...timeline, rank }
  }, [timeline, timelineOpen, fullModel])

  useEffect(() => {
    if (!timelinePlaying) return
    const last = timeline.order.length - 1
    if (last <= 0) {
      setTimelinePlaying(false)
      return
    }
    const from = Math.max(0, Math.min(last - 1, timeCursor ?? 0))
    const duration = (Math.max(1, last - from) / last) * TIMELINE_PLAY_MS / timelineSpeed
    let raf = 0
    let elapsed = 0
    let previous = performance.now()
    let shown: number | null = from
    const frame = (now: number) => {
      elapsed += Math.min(now - previous, PLAYBACK_MAX_FRAME_MS)
      previous = now
      const next = playbackCursorAt(from, last, elapsed, duration)
      if (next !== shown) {
        shown = next
        setTimeCursor(next)
      }
      if (next === null) {
        setTimelinePlaying(false)
        return
      }
      if (elapsed >= duration) {
        setTimelinePlaying(false)
        return
      }
      raf = requestAnimationFrame(frame)
    }
    raf = requestAnimationFrame(frame)
    return () => cancelAnimationFrame(raf)
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [timelinePlaying, timelineSpeed, timeline.order.length, setTimeCursor])

  const timeGate = useMemo(
    () => timelineGate(timeRanks, timelineOpen, timeCursor),
    [timeRanks, timelineOpen, timeCursor],
  )
  const relationRoot = node?.meta?.intent ? `s:${node.meta.intent.id}` : node?.id
  const relations = useMemo(() => relationRoot ? graphRelations(
    model,
    relationRoot,
    timeGate ? id => revealedIn(timeGate.rank, timeGate.cursor, id) : undefined,
  ) : [], [model, relationRoot, timeGate])
  const relationLabels = useMemo(() => new Set(relations.flatMap(group => group.nodes.map(node => node.id))), [relations])

  const jumpToHit = useCallback((index: number) => {
    const hit = search.hits[index]
    if (!hit) return
    setActiveHit(index)
    setLandedHit(hit.node.id)
    if (hit.node.boundary) {
      void graph.focus(hit.node.boundary)
      return
    }
    if (timeGate && !revealedIn(timeGate.rank, timeGate.cursor, hit.node.id)) {
      setTimelinePlaying(false)
      setTimeCursor(null)
    }
    setChatDock(false)
    const narrow = stageWidth < NARROW_MAP_PX
    if (!narrow) onSelect(hit.node.id)
    canvas.current?.focusNode(hit.node.id, { rightInset: narrow ? 0 : dock.width })
  }, [search.hits, graph, timeGate, setTimeCursor, onSelect, dock.width, stageWidth])

  const activateHit = useCallback((backward: boolean) => {
    if (search.hits.length === 0) return
    let target = activeHit >= 0 ? activeHit : 0
    const current = search.hits[target]
    if (current && current.node.id === landedHit) {
      target = cycleSearchIndex(target, search.hits.length, backward ? -1 : 1)
    }
    jumpToHit(target)
  }, [search.hits, activeHit, landedHit, jumpToHit])
  const timelineRevealed = !timelineUsable || !timelineOpen
    ? timeline.order.length
    : timeCursor === null
      ? timeline.order.length
      : revealedCount(timeline, timeCursor)
  const timelineAt = timeline.order.length
    ? timeline.times[Math.min(timeline.order.length - 1, timeCursor ?? timeline.order.length - 1)]
    : ''

  const toggleTimeline = () => {
    if (timelinePlaying) {
      setTimelinePlaying(false)
      return
    }
    if (!timelineUsable) return
    if (timeCursor === null) setTimeCursor(0)
    setTimelinePlaying(true)
  }

  function setTimelineVisible(open: boolean) {
    if (!open) setTimelinePlaying(false)
    setTimelineOpen(open)
  }

  const pulseFor = useCallback(
    (intentID: string) => board?.running_intents.find((item) => item.id === intentID)?.pulse,
    [board],
  )

  const loadedNodes = graph.data
    && Array.isArray(graph.data.facts)
    && Array.isArray(graph.data.intents)
    && Array.isArray(graph.data.goals)
    ? graph.data.facts.length + graph.data.intents.length + graph.data.goals.length
    : undefined
  const totalNodes = graph.data?.total ?? 0
  const snapshotVersion = graph.data?.snapshot_version
  const watermark = changes.data?.high_watermark
  const probeMatchesSnapshot =
    snapshotVersion !== undefined &&
    changesSince.current !== undefined &&
    changesSince.current === snapshotVersion.seq
  const hasNewChanges = hasNewContent(
    snapshotVersion,
    watermark,
    probeMatchesSnapshot ? (changes.data?.pending ?? 0) : 0,
  )
  const updateKey = watermark && snapshotVersion
    ? JSON.stringify([current, graph.root, snapshotVersion.epoch, snapshotVersion.seq, watermark.epoch, watermark.seq])
    : ''

  useEffect(() => {
    if (!updateKey || attemptedUpdate.current === updateKey ||
      !shouldLiveReload({
        live,
        hidden: document.visibilityState === 'hidden',
        loading: graph.loading,
        hasNewChanges,
      })
    ) {
      return
    }
    const timer = window.setTimeout(() => {
      if (document.visibilityState === 'hidden') return
      attemptedUpdate.current = updateKey
      lastLiveReload.current = Date.now()
      graph.reload()
    }, liveReloadDelay(Date.now(), lastLiveReload.current))
    return () => window.clearTimeout(timer)
  }, [live, graph.loading, graph.reload, hasNewChanges, updateKey])

  function refresh() {
    goalList.reload()
    onRefresh()
  }

  function clearGraphFilters() {
    setFilters({
      ...defaultGraphFilters(),
      hideNotes: false,
      intentStatuses: [],
      intentOnlyFindings: false,
      intentFoldDone: false,
      intentFoldDepth: 0,
    })
  }

  function openFact(factID: string) {
    chooseView('fact')
    if (graph.root !== `fact:${factID}`) void graph.focus(`fact:${factID}`)
    onSelect(`f:${factID}`)
  }

  function handleCanvasSelect(id: string | null) {
    setChatDock(false)
    if (!id) {
      onSelect(null)
      return
    }
    const picked = model.byId.get(id)
    if (picked?.boundary) {
      void graph.focus(picked.boundary)
      return
    }
    setShowPathMap(false)
    onSelect(id)
  }

  const running = board?.intents.running ?? 0
  const paused = board?.project_actions?.state.paused === true
  const emptyKind = graphEmptyKind({
    hasSnapshot: Boolean(graph.data),
    root: graph.root,
    loading: graph.loading,
    error: graph.error,
    facts: graph.data?.facts?.length ?? 0,
    intents: graph.data?.intents?.length ?? 0,
    goals: graph.data?.goals ?? [],
    visible: model.nodes.some((node) => node.type !== 'project'),
  })

  return (
    <Page
      title="图谱"
      scroll={false}
      className={cn('relative saker-graph-stage', timelineOpen && 'has-timeline', chainActive && 'has-path')}
      meta={
        <div className="saker-graph-meta flex min-h-7 min-w-0 flex-wrap items-center gap-y-1 text-[11px] leading-4 text-ink-3">
          <BoardSummary board={board} running={running} loadedNodes={loadedNodes} totalNodes={totalNodes} />
          {view === 'intent' && (
            <span
              className="saker-nums ml-3 inline-flex items-center gap-1 whitespace-nowrap font-mono text-[11px] text-ink-3"
              title="意图图：每个节点是一个意图，事实折叠进所属意图（面板里按类型展开）。切换到事实图可逐条看图上的事实。"
            >
              意图图 <span className="text-ink-2">{viewStats.intents}</span>
              <span className="text-ink-3/70">/</span>
              边 <span className="text-ink-2">{viewStats.edges}</span>
              {viewStats.notes > 0 && (
                <>
                  <span className="text-ink-3/70">·</span>
                  折叠 note <span className="text-ink-2">{viewStats.notes}</span>
                </>
              )}
            </span>
          )}
          {(!live || graph.error) && hasNewChanges && !graph.loading && (
            <Button
              size="xs"
              variant="soft"
              className="ml-3 h-7"
              onClick={refresh}
              title="账本已有新变化。刷新会重取一份新快照；旧快照的页面不会被静默拼接。"
            >
              {graph.error ? '重试更新' : '有新变化，点击刷新'}
            </Button>
          )}
          {graph.root && (
            <Button
              size="xs"
              variant="ghost"
              className="ml-3 h-7"
              onClick={() => {
                onSelect(null)
                void graph.focus('')
              }}
            >
              全图概览
            </Button>
          )}
          <MetaRule className="hidden sm:block" />
          <ProjectTokens usage={board?.usage} />
          <MetaRule />
          <Button
            size="xs"
            variant="ghost"
            className="h-6 gap-1.5 px-1.5"
            aria-pressed={live}
            onClick={() => {
              attemptedUpdate.current = ''
              setLive((value) => !value)
            }}
            title={
              live
                ? '实时刷新已开：账本出现新变化时自动重取一份完整新快照（相机保留，载入进度不丢）'
                : '实时刷新已关：有新变化时只提示，手动点刷新才换快照'
            }
          >
            <span
              className={`h-1.5 w-1.5 shrink-0 rounded-full ${live ? 'motion-safe:animate-pulse bg-success' : 'bg-ink-3'}`}
            />
            实时
          </Button>
        </div>
      }
      actions={
        <>
          <Button
            type="button"
            size="sm"
            variant="outline"
            className="hidden gap-1.5 px-3 md:inline-flex"
            aria-label="导出全图"
            aria-busy={exportBusy}
            disabled={exportBusy}
            title="下载整个项目的图谱 JSON，含关系与证据索引"
            onClick={() => void downloadGraph()}
          >
            {exportBusy ? <LoaderCircle className="size-4 motion-safe:animate-spin" /> : <Download className="size-4" />}
            <span className="whitespace-nowrap">{exportBusy ? '正在导出' : '导出全图'}</span>
          </Button>
          <Button
            size="sm"
            variant="outline"
            className="hidden gap-1.5 px-3 md:inline-flex"
            aria-label="刷新"
            onClick={refresh}
            title="立即重取最新快照"
          >
            <RefreshCw className={cn('h-4 w-4', graph.loading && 'motion-safe:animate-spin')} />
            <span className="whitespace-nowrap">{graph.loading && graph.data ? '更新中' : '刷新'}</span>
          </Button>
          <DropdownMenu>
            <DropdownMenuTrigger asChild>
              <Button size="sm" variant="outline" className="px-2.5 md:hidden" aria-label="更多图谱操作">
                <MoreHorizontal className="size-4" />
              </Button>
            </DropdownMenuTrigger>
            <DropdownMenuContent align="end">
              <DropdownMenuItem disabled={exportBusy} onSelect={() => void downloadGraph()}>
                {exportBusy ? <LoaderCircle className="size-4 motion-safe:animate-spin" /> : <Download className="size-4" />}
                {exportBusy ? '正在导出' : '导出全图'}
              </DropdownMenuItem>
              <DropdownMenuItem onSelect={refresh}>
                <RefreshCw className="size-4" /> 刷新
              </DropdownMenuItem>
            </DropdownMenuContent>
          </DropdownMenu>
        </>
      }
      headerClassName="saker-graph-header min-h-10 gap-y-1 py-1.5"
    >
      <GraphCanvas
        relationLabels={relationLabels}
        ref={canvas}
        palette={palette}
        model={model}
        selected={canvasSelection}
        matches={matches}
        activeMatch={activeMatchId}
        showLabels={showLabels}
        rightInset={chatDock || showNodePanel ? dock.width : 0}
        leftInset={chainActive ? 0 : insets.left}
        bottomInset={insets.bottom}
        layout={activeLayout}
        pathMode={chainActive}
        cameraKey={cameraStorageKey(current)}
        ready={graphReady}
        showHelpers={filters.showHelpers}
        timeGate={timeGate}
        relatedOnly={relatedOnly}
        edgeVisible={edgeVisible}
        hoverPreview={hoverPreview}
        coldDim={coldDim}
        onSelect={handleCanvasSelect}
      />
      <GraphMessageEffects canvas={canvas} />

      {exportNotice && (
        <div
          role={exportNotice.error ? 'alert' : 'status'}
          className={cn(
            'saker-graph-export-notice absolute z-30 flex max-w-[calc(100%-1.5rem)] items-center gap-2 rounded-lg border bg-card py-1.5 pl-3 pr-1.5 text-[12px] shadow-lifted',
            exportNotice.error ? 'border-warning/35 text-warning' : 'border-hairline text-ink',
          )}
        >
          <span className="saker-break min-w-0">{exportNotice.text}</span>
          <Button size="icon-xs" variant="ghost" className="shrink-0" aria-label="关闭导出提示" onClick={() => setExportNotice(undefined)}>
            <X className="size-3.5" />
          </Button>
        </div>
      )}

      <div
        ref={filterCard}
        className="saker-graph-corner-tl saker-graph-filter absolute flex rounded-xl border border-hairline bg-card/95 shadow-lifted backdrop-blur"
        style={{ width: filterResize.size?.w, height: filterResize.size?.h }}
      >
        <GraphFilters
          current={current}
          q={q}
          onQueryChange={setQ}
          hits={search.hits}
          activeIndex={activeHit}
          onActiveIndex={setActiveHit}
          onOpenHit={jumpToHit}
          onActivate={activateHit}
          pending={q !== query}
          counts={board?.facts.by_kind ?? {}}
          filters={filters}
          onFiltersChange={setFilters}
          view={view}
          viewStats={viewStats}
          coldDim={coldDim}
          onToggleColdDim={toggleColdDim}
          onFocusFact={openFact}
        />
        <GraphResizeHandle resize={filterResize} label="搜索与筛选" testId="graph-filter-resize" />
      </div>

      {chainFactLabels.length > 0 && (
        <div className="sr-only" role="status" aria-live="polite" aria-label="链上事实">
          <p>链上 {chainFactLabels.length} 条事实</p>
          <ul>
            {chainFactLabels.map((row) => (
              <li key={row.id} data-fact-id={row.id}>
                {row.label}
              </li>
            ))}
          </ul>
        </div>
      )}

      <GraphTimeline
        stripRef={timelineStrip}
        open={timelineOpen}
        onClose={() => setTimelineVisible(false)}
        total={timeline.order.length}
        cursor={timeCursor}
        revealed={timelineRevealed}
        pending={timeline.order.length - timelineRevealed}
        untimed={timeline.untimed.length}
        atLabel={timelineAt ? fmtTime(timelineAt) : '—'}
        firstLabel={timelineUsable ? fmtTime(timeline.times[0]) : undefined}
        lastLabel={timelineUsable ? fmtTime(timeline.times[timeline.times.length - 1]) : undefined}
        onCursor={(next) => {
          setTimelinePlaying(false)
          setTimeCursor(next)
        }}
        playing={timelinePlaying}
        speed={timelineSpeed}
        onCycleSpeed={() => setTimelineSpeed((speed) => speed === 4 ? 1 : speed * 2)}
        onTogglePlay={toggleTimeline}
        disabledReason={
          timeline.order.length === 1
            ? '只有一条带入账时间的记录，没有可回放的顺序。'
            : '这个快照里没有可排序的入账时间，所有节点按当前顺序显示。'
        }
      />

      <GraphToolbar
        view={view}
        onView={chooseView}
        viewStats={viewStats}
        chatDock={chatDock}
        onToggleChatDock={() => {
          setChatDock((open) => !open)
          onSelect(null)
        }}
        layout={activeLayout}
        onLayout={(next) => {
          if (chainActive && next === activeLayout) return
          setPathScope(null)
          chooseLayout(next)
        }}
        showLabels={showLabels}
        onToggleLabels={() => setShowLabels((value) => !value)}
        listView={listView}
        onToggleListView={() => setListView((value) => !value)}
        onZoom={(factor) => canvas.current?.zoom(factor)}
        onFit={() => canvas.current?.fit()}
        onRelayout={() => canvas.current?.relayout()}
        timelineOpen={timelineOpen}
        onToggleTimeline={() => setTimelineVisible(!timelineOpen)}
        timelineCounts={
          timelineUsable ? `已揭示 ${timelineRevealed}/${timeline.order.length}` : undefined
        }
        relatedOnly={relatedOnly}
        hoverPreview={hoverPreview}
        onToggleRelatedOnly={() => setRelatedOnly(value => !value)}
        onToggleHoverPreview={() => setHoverPreview((value) => !value)}
      />

      {relatedOnly && !chainActive && !chatDock && !listView && (
        <div
          role="status"
          className="saker-graph-related-note saker-graph-under-toolbar absolute z-10 flex max-w-[calc(100%-2rem)] flex-wrap items-center gap-x-2 gap-y-0.5 rounded-lg border border-primary/20 bg-card/95 px-2.5 py-1.5 text-[11px] leading-4 text-ink-2 shadow-lifted backdrop-blur"
        >
          <GitBranch aria-hidden className="size-3.5 shrink-0 text-primary" />
          <span className="saker-break min-w-0">
            {node ? `仅显示「${node.label}」的相关连线` : '仅显示相关连线 · 悬停或点选节点查看与之相关的连线'}
          </span>
          <Button size="xs" variant="ghost" className="ml-auto shrink-0" onClick={() => setRelatedOnly(false)}>
            取消相关连线筛选
          </Button>
        </div>
      )}

      {chainActive && projected && !showNodePanel && (
        <div className="saker-graph-path-bar saker-graph-under-toolbar absolute z-10 flex max-w-[calc(100%-2rem)] flex-wrap items-center gap-x-2 gap-y-1 rounded-lg border border-primary/25 bg-card px-2.5 py-1.5 shadow-lifted">
          <GitBranch className="size-3.5 text-primary" aria-hidden="true" />
          <span className="text-[12px] font-medium">主路径</span>
          <span className="saker-nums text-[11px] text-ink-3">{projected.nodes.length} 个节点</span>
          <Button size="xs" variant="ghost" onClick={() => {
            setShowPathMap(false)
            if (!selected) onSelect(chainRoot)
          }}>节点详情</Button>
          <Button size="xs" variant="ghost" onClick={() => setPathScope(null)}>看全图</Button>
        </div>
      )}

      <div
        ref={bottomStack}
        className="saker-graph-corner-bl saker-graph-dock saker-graph-stack absolute flex flex-col rounded-xl"
      >
        <div className="saker-scroll flex min-h-0 flex-1 flex-col gap-1.5 overflow-y-auto">
          {openGoals.length > 0 && (
            <div className="w-full shrink-0 rounded-xl border border-hairline bg-card px-3 py-2 shadow-lifted">
              <div className="flex items-center gap-1.5">
                <Crosshair className="h-3.5 w-3.5 shrink-0 text-warning" />
                <span className="saker-section-title">目标进度</span>
                <span className="saker-nums ml-auto shrink-0 font-mono text-[11px] text-ink-3">
                  未达成 {openGoals.length}
                </span>
              </div>
              <div className="mt-1 space-y-0.5">
                {openGoals.slice(0, 2).map((g) => (
                  <div key={g.id} className="flex items-center gap-1.5">
                    <span
                      className="saker-break min-w-0 flex-1 truncate text-caption text-ink-2"
                      title={g.statement}
                    >
                      {g.statement}
                    </span>
                  </div>
                ))}
              </div>
              {openGoals.length > 2 && (
                <button
                  type="button"
                  className="mt-0.5 rounded text-left text-[10px] text-ink-3 transition-colors hover:text-ink focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring/50"
                  onClick={() => onNavigate('state')}
                  title="打开状态页查看全部未达成目标"
                >
                  另有 {openGoals.length - 2} 个未达成目标，去状态页查看 →
                </button>
              )}
              <button
                type="button"
                className="mt-0.5 rounded text-left text-[10px] text-ink-3 transition-colors hover:text-ink focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring/50"
                onClick={() => onNavigate('docs')}
                title="打开任务文档查看范围、目标与完整验收口径"
              >
                查看任务文档与完整验收口径 →
              </button>
            </div>
          )}

          <GraphLegend palette={palette} />

          <CommanderCard board={board} key={String(compactMap)} compact={compactMap} onOpen={() => onNavigate('decisions')} />
        </div>
      </div>

      <div className="saker-graph-corner-br absolute flex flex-col items-end gap-1.5">
        {!chainActive && !node && !chatDock && !listView && (
          <div className="saker-graph-minimap flex flex-col items-end gap-1.5">
            {(!compactMap || minimapOpen) && <GraphMinimap
              hideEdges={relatedOnly}
              edgeVisible={edgeVisible}
              model={model}
              palette={palette}
              layout={activeLayout}
              defaultSide={stageWidth >= 1150 ? 196 : 176}
              live={running > 0}
              matches={matches}
              timeGate={timeGate}
              onCenter={(x, y) => canvas.current?.centerOn(x, y)}
              onFit={() => canvas.current?.fit()}
              onZoom={(factor) => canvas.current?.zoom(factor)}
              onReset={() => canvas.current?.zoomTo(1)}
            />}
            {compactMap && (
              <Button size="sm" variant="outline" className="bg-card/95 shadow-lifted" aria-expanded={minimapOpen} onClick={() => setMinimapOpen((value) => !value)}>
                <MapIcon className="size-4" /> 缩略图
              </Button>
            )}
          </div>
        )}
      </div>

      {showNodePanel && node && (
        <Suspense fallback={null}>
          <GraphNodePanel
            node={node}
            intentTextOmitted={intentTextOmitted}
            relations={relations}
            onSelectRelation={id => {
              handleCanvasSelect(id)
              if (!model.byId.get(id)?.boundary) canvas.current?.focusNode(id, { rightInset: dock.width })
            }}
            facts={graph.data?.facts ?? []}
            runs={runs.data ?? []}
            dock={dock}
            onSelectFact={openFact}
            onClose={() => onSelect(null)}
            onChanged={refresh}
            onOpenRun={onOpenRun}
            onOpenParticipantConversation={onOpenParticipantConversation}
            chainCount={chainActive ? projected?.nodes.length : undefined}
            onOnlyPath={selected && chain && chain.main.length > 1 ? () => {
              setPathScope({ root: selected, chain })
              setShowPathMap(true)
            } : undefined}
            onViewPath={chainActive && compactMap ? () => setShowPathMap(true) : undefined}
            onShowAll={() => setPathScope(null)}
            claimVersion={claimVersion}
            compareWith={compareWith}
            compareWithClaim={compareWithClaim}
          />
        </Suspense>
      )}

      {hoverPreview && !chainActive && !chatDock && !listView && !node && (
        <GraphHoverInspector model={model} selected={selected} pulseFor={pulseFor} width={dock.width} />
      )}

      {chatDock && (
        <GraphChatDock
          dock={dock}
          onClose={() => setChatDock(false)}
          paused={paused}
          runningExecutors={running}
          onSent={refresh}
        />
      )}

      {listView && (
        <GraphListView
          model={model}
          timeGate={timeGate}
          selected={canvasSelection}
          matches={matches}
          activeMatch={activeMatchId}
          onSelect={handleCanvasSelect}
          onClose={() => setListView(false)}
        />
      )}

      {graph.loading && !graph.data && (
        <div className="pointer-events-none absolute inset-0 flex items-center justify-center p-4">
          <div
            role="status"
            aria-live="polite"
            className="rounded-full border border-hairline bg-card/90 px-3.5 py-1.5 text-[11px] text-ink-3 shadow-soft backdrop-blur"
          >
            正在载入全图快照…
          </div>
        </div>
      )}

      {emptyKind === 'project-empty' && (
        <div className="pointer-events-none absolute inset-0 flex items-center justify-center p-4">
          <div className="pointer-events-auto saker-panel w-[340px] rounded-xl">
            <EmptyState
              icon={Crosshair}
              title="这个项目还是空的"
              description="点「开始运行」让指挥官按任务文档推进并派发意图；任务文档和内置约束可在「项目文档」里改。"
              action={
                <div className="flex gap-2">
                  <Button size="sm" variant="outline" onClick={() => onNavigate('overview')}>
                    打开概览
                  </Button>
                  <Button size="sm" className="gap-1.5" onClick={onCreateIntent}>
                    <Plus className="h-4 w-4" />
                    新建意图
                  </Button>
                </div>
              }
            />
          </div>
        </div>
      )}

      {emptyKind === 'filtered-empty' && (
        <div className="pointer-events-none absolute inset-0 flex items-center justify-center p-4">
          <div className="pointer-events-auto saker-panel w-[360px] rounded-xl">
            <EmptyState
              icon={SearchX}
              title="当前筛选下没有可显示的节点"
              description="项目里有数据，但当前类型、时间、状态或 note 折叠把它藏起来了。清除筛选可恢复全图。"
              action={
                <Button size="sm" onClick={clearGraphFilters}>
                  清除筛选
                </Button>
              }
            />
          </div>
        </div>
      )}

      {emptyKind === 'no-drawable' && (
        <div className="pointer-events-none absolute inset-0 flex items-center justify-center p-4">
          <div className="pointer-events-auto saker-panel w-[360px] rounded-xl">
            <EmptyState
              icon={Crosshair}
              title="当前没有可绘制的节点"
              description="未达成或已关闭的目标只在目标进度与状态页显示；图上只画已达成目标、意图与事实。"
              action={
                <Button size="sm" variant="outline" onClick={() => onNavigate('state')}>
                  查看目标状态
                </Button>
              }
            />
          </div>
        </div>
      )}

      {model.nodes.some((n) => n.type !== 'project') && (graph.data?.facts ?? []).length === 0 && (
        <div className="pointer-events-none absolute bottom-16 left-1/2 -translate-x-1/2 px-3">
          <div className="rounded-full border border-hairline bg-card/90 px-3.5 py-1.5 text-center text-[11px] text-ink-3 shadow-soft backdrop-blur">
            执行者还没有交接事实：写 `.saker/facts.jsonl` 后，事实会以圆点出现在意图周围
          </div>
        </div>
      )}

    </Page>
  )
}
