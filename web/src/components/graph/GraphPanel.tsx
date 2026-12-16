// The graph page body (T6, docs/33 §4.6). Everything the old GraphView rendered
// inside its `<Page>` lives here: canvas, filters, toolbar, legend, goals card,
// hover/pinned inspectors, chat dock, empty states. The shell (GraphView.tsx)
// keeps the rail, the other panels, project chrome, selection + hash deep link
// and the create-intent dialog.
//
// The snapshot itself is owned by the shell (`useGraphSnapshot(graphActive,
// current)`) because it must survive leaving the page without refetching; this
// component receives it as a prop. Leaving the page unmounts GraphPanel, so all
// polls (runs/changes) stop with the map, as before.

import { Suspense, lazy, useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { Crosshair, Download, GitBranch, LoaderCircle, Map as MapIcon, MoreHorizontal, Plus, RefreshCw, X } from 'lucide-react'
import { Button, DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuTrigger, EmptyState } from '@cyber/ui'
import { cn } from '@cyber/theme'
import { BoardSummary, MetaRule } from '@/components/BoardCounters'
import { CommanderCard } from '@/components/CommanderCard'
import { GoalEditorDialog, type EditableGoal } from '@/components/GoalEditorDialog'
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
import { fmtTime } from '@/lib/format'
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
import { focusFactLabel } from '@/graph/render'
import { GraphTimeline } from './GraphTimeline'
import { GraphToolbar } from './GraphToolbar'
import { useDockSize } from './DockResize'
import { GraphResizeHandle, useGraphCardResize } from './GraphResize'
import { defaultGraphFilters, useGraphModel, type GraphFiltersState } from './use-graph-model'
import type { GraphViewMode } from '@/lib/graph-model-cache'

/** The ledger snapshot lives in the shell; props stay structural so this file
 *  does not need to re-export T2's hook type. */
export type GraphSnapshot = ReturnType<typeof useGraphSnapshot>

/** The whole axis plays in this long; one click is one replay, no speed control. */
const TIMELINE_PLAY_MS = 60_000
/**
 * Longest frame gap playback may consume. A hidden tab stops requestAnimationFrame,
 * and without the cap the first frame after the operator returns would treat the
 * whole absence as playback time and jump to the last row. Capped, playback
 * simply resumes where it paused.
 */
const PLAYBACK_MAX_FRAME_MS = 250

/** Breathing room between a floating card's edge and the map content. */
const OVERLAY_GAP = 12
/** 44rem in CSS px: the same narrow-map breakpoint app.css uses for the cards. */
const NARROW_MAP_PX = 704
/**
 * Snapshot size at which the map opens as the intent graph instead of the fact
 * graph. Below it (a small project) the fact map is already readable and keeping
 * it preserves the familiar hand. Above it the fact map is not a picture: this
 * project's real ledger is 1474 fact-level nodes for 288 directions.
 */
const INTENT_VIEW_THRESHOLD = 600
/** Where the operator's explicit view choice is kept (same habit as layout). */
const VIEW_STORAGE_KEY = 'saker.graph.view'

// The pinned node panel is ~800 lines of detail/actions. Lazy loading it keeps
// the GraphView chunk inside the P1-c budget; the map is usable before it lands.
// The chunk is warmed as soon as the map mounts (below), so the download is a
// background detail rather than something the first node click waits on.
const GraphNodePanel = lazy(() => import('./GraphNodePanel'))

interface GraphPanelProps {
  current: string
  project?: ProjectInfo
  board?: BoardResponse
  graph: GraphSnapshot
  selected: string | null
  /** Shell-owned selection: writes the hash deep link. */
  onSelect: (id: string | null) => void
  /** Switch the shell to another panel (overview / messages / decisions …). */
  onNavigate: (view: string) => void
  /** Cross-page link: open one run in the run ledger (`?view=runs&run=…`). */
  onOpenRun: (runID: string) => void
  onOpenParticipantConversation: (participantID: string) => void
  onCreateIntent: () => void
  /** Shell refresh: reload the snapshot and the shared board/projects chrome. */
  onRefresh: () => void
  /** Runs poll errors are part of the page chrome; the shell shows them. */
  onError: (error: string | undefined) => void
  /** Deep link: assertion version named by `?claim=` on the fact panel. */
  claimVersion?: number
  /** Deep link: comparison carried by `?compare=` / `?compare_claim=`. */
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
  // Warm the node inspector's chunk while the operator is still reading the map.
  // A click on a node must open the dock in the same frame; before this, the
  // first pin suspended on a download whose fallback is `null` (see below), so
  // the click looked ignored until the file landed.
  useEffect(() => {
    void import('./GraphNodePanel')
  }, [])
  // The right side of the map (pinned node panel, 下发 dock, hover card) shares
  // one width; the operator sets it by dragging the panel's left edge. It lives
  // here, above all three, because they take turns occupying the same corner.
  // The width is clamped against the *map* (published by the canvas), not the
  // window: the rail and the dock itself leave far less room than innerWidth.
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
    // Wide maps have space beside the left stack. Narrow maps keep the map
    // above it so the remaining horizontal band stays usable.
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
  // The runs poll is the only source of per-direction warnings, the resolved
  // profile and the model each direction actually ran on. It stops with the
  // page (this component unmounts when the rail moves to another view). It asks
  // for the graph projection: the same rows minus the journal/usage payload the
  // map never draws, which at ~900 runs is most of the response.
  const runs = usePoll(api.graphRuns, 6000)
  const connection = useLoad(api.settings, [])
  // A graph can change while the operator reads it. The changes probe is a
  // *notice*, never a merge: a new ledger version must be admitted by reloading
  // a fresh snapshot, because pages of two snapshots cannot be mixed. 实时 turns
  // that notice into an automatic whole-snapshot reload (docs/33 §4.6). The
  // probe asks `since=<snapshot seq>`, so run/message bookkeeping (which moves
  // the durable seq without a versions row) does not trigger a reload.
  const changesSince = useRef<number | undefined>(undefined)
  const changes = usePoll(
    () => {
      const since = graph.data?.snapshot_version?.seq
      changesSince.current = since
      // Before the first snapshot lands there is no seq to compare against; a
      // placeholder keeps the poll quiet instead of reading the whole journal.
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
  // 实时 is on by default: the operator asked to see facts as they land. The
  // switch lets a reader freeze the map while inspecting a large or running
  // engagement; the snapshot contract itself does not change either way.
  const [live, setLive] = useSessionState('graph.live', true)
  const lastLiveReload = useRef(0)
  const attemptedUpdate = useRef('')

  const [savedFilters, saveFilters] = useSessionState('graph.filters', {
    ...defaultGraphFilters(),
    hiddenKinds: [] as string[],
    // The fact map opens with reference material folded away: 84% of a real
    // ledger's facts are notes, and they are what made the full map unreadable.
    hideNotes: true,
    intentStatuses: [] as string[],
    intentOnlyFindings: false,
    intentFoldDone: false,
    intentFoldDepth: 0,
  })
  // A session saved before a switch existed must not read as "off": merge over the
  // defaults so old persisted filters gain the new drawing switches as on.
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
  // Layered is the reading view (facts → step → next fact, left to right); the
  // force map stays one click away for "what is connected to what".
  const [layout, setLayout] = useState<LayoutMode>(() => {
    try {
      const saved = localStorage.getItem('saker.graph.layout')
      return saved === 'force' || saved === 'orbit' ? saved : 'layered'
    } catch {
      return 'layered'
    }
  })
  // 下发 lives on the 图谱 page's right dock: intervention next to the map. The
  // full conversation record stays in the 通信 page.
  const [chatDock, setChatDock] = useState(false)
  // The inspector asks GraphPanel to open the child dialog for the direction the
  // operator is looking at; the dialog lives here because it belongs to the map,
  // not to the project shell.
  // The 终点 card is the goal's home on this page, so an unmet goal can be
  // redefined here instead of sending the operator back to 概览. The dialog is
  // the same one that page uses: it writes through the operator-scoped goal API
  // (a change to a met goal withdraws its receipt — the dialog says so).
  const [editingGoal, setEditingGoal] = useState<EditableGoal | null>(null)
  // Bumped after a child is created so the inspector's (otherwise static) child
  // list reloads without waiting for the operator to reselect the node.
  const [listView, setListView] = useState(false)
  // Time axis. The cursor is ephemeral on purpose: opening the map means "show me
  // the whole thing", and a half-scrubbed map that survived a reload would hide
  // facts for no stated reason. `null` = latest = everything revealed.
  const [timeAnchor, setTimeAnchor] = useState<TimelineAnchor | null>(null)
  const [timelinePlaying, setTimelinePlaying] = useState(false)
  const [timelineSpeed, setTimelineSpeed] = useState(1)
  // The time axis strip is opened from the map toolbar and starts closed: a
  // graph screen pays nothing for a tool the operator reaches for occasionally.
  // 悬停预览：默认开。开着时指针碰到节点/线就高亮并弹右侧卡片，与点击走同一套集合
  // （graph/chain.ts）；工具条上那个开关是用来**关掉**它的，关掉后只有点击才是操作。
  // 键名带 On：旧键 `graph.hoverPreview`（默认关那版）里存过的 false 会盖住新默认值，
  // 不复用。
  const [hoverPreview, setHoverPreview] = useSessionState('graph.hoverPreviewOn', true)
  // 冷热压暗：默认关。默认显示是「当前链路高亮」（chainView 的主干 + 一跳旁支），
  // 这一档只是把链路外再压暗的可选加深；按几何记忆那一类持久化（localStorage）。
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
      /* 隐私模式：这一档只是记不住 */
    }
  }

  const chooseLayout = (next: LayoutMode) => {
    setLayout(next)
    try {
      localStorage.setItem('saker.graph.layout', next)
    } catch {
      /* private mode: the choice just does not persist */
    }
  }

  const defaultModel = connection.data?.model ?? ''
  // ---- view: intent map (readable default on a large snapshot) or fact map ----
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
      /* private mode: the choice just does not persist */
    }
  }
  // A selected/deep-linked node is an explicit "show me this" request. Display
  // filters fold notes and narrow the time window, but they must never hide the
  // node whose panel the operator just opened (or a `?fact=` link landed on).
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
  // A click within the path opens that node without changing the path that was
  // framed. Links outside the path return to the full map.
  const chainActive = Boolean(projected && (!selected || selected === chainRoot
    || projected.byId.has(selected) || projected.edgesById.has(selected)))
  const model = chainActive && projected ? projected : fullModel
  const activeLayout = chainActive ? 'layered' : layout
  const canvasSelection = chainActive && selected?.startsWith('w:') ? `s:${selected.slice(2)}` : selected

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

  // A view is a different picture, so the camera that was right for the other
  // one can leave most of this one off-screen (the intent map is 17 columns
  // wide). Fit once per explicit view switch; the initial camera keeps the
  // per-project memory the 相机 contract gives it.
  const framedView = useRef(view)
  useEffect(() => {
    if (framedView.current === view) return
    framedView.current = view
    const id = requestAnimationFrame(() => canvas.current?.fit({ margin: 0.08, capAtOne: true }))
    return () => cancelAnimationFrame(id)
  }, [view])

  useEffect(() => {
    onError(graph.error || runs.error)
  }, [graph.error, runs.error, onError])

  const chain = useMemo(() => selected ? chainView(model, canvasSelection) : null, [model, selected, canvasSelection])

  /*
   * 链上事实的短标签同时进 DOM。画布上的节点文字读屏与自动化都取不到，而
   * “这条链上是哪几条事实”正是读图的入口；可见的短标签仍画在 canvas 上，两边
   * 共用 focusFactLabel，截断规则一致。读屏按画布上的编号顺序读出事实。
   */
  const chainFactLabels = useMemo(() => {
    if (!chain) return []
    const rows: { id: string; label: string }[] = []
    for (const id of chain.main) {
      const node = model.byId.get(id)
      if (node?.type === 'fact') rows.push({ id, label: focusFactLabel(node.label) })
    }
    return rows
  }, [chain, model])

  // The intent map has no fact nodes, so search has to know which direction owns
  // a fact title: a hit in the fact list locates the direction that produced it.
  const factIndex = useMemo(
    () => view === 'intent' && graph.data
      ? intentFactIndex({ facts: graph.data.facts ?? [], intents: graph.data.intents ?? [] })
      : undefined,
    [view, graph.data],
  )

  // Deep link to a fact must open the fact map: the fact is folded away on the
  // intent map, and a link that silently pointed at nothing would be a broken
  // link. The switch is explicit (persisted like any view choice), so the next
  // fact deep link lands in the same view.
  useEffect(() => {
    if (view !== 'intent') return
    if (selected?.startsWith('f:') || selected?.startsWith('w:')) chooseView('fact')
  }, [view, selected])

  // Deep link: a hash naming a node that is not in the snapshot (yet) asks the
  // snapshot for the neighborhood around it. The shell owns the hash; this is
  // just the read side that turns it into a focused page. An edge selection
  // names a panel subject, not a snapshot root: `graphSelectionRoot` keeps it
  // from re-rooting the map at a nonexistent `fact:…->s:…` record. A fact root
  // is a fact-map read: the view switch above handles it before this read.
  useEffect(() => {
    if (!graph.data || graph.loading || !selected) return
    const root = graphSelectionRoot(selected)
    if (!root) return
    if (view === 'intent' && root.startsWith('fact:')) return
    if (graph.root !== root && !fullModel.byId.has(selected)) void graph.focus(root)
  }, [graph.data, graph.loading, graph.root, selected, fullModel, view])

  // Counters the toolbar and the page meta line read for the active view. They
  // are derived, never stored: the snapshot rows are the only source of truth.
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
      edges: model.edges.length,
    }
  }, [graph.data, model])

  // The three ledger polls that shaped the old graph are now one snapshot, so
  // "settled" is simply "the snapshot request finished". Settled (not "has
  // data") on purpose: a failed load must still release the camera instead of
  // leaving the map parked at the origin.
  const graphReady = !graph.loading

  // Node search runs over the drawn model (lib/graph-search.ts): the ranking,
  // the keyboard cycle and the canvas highlight all read the same result. On the
  // intent map the produced-fact index lets a fact title locate its direction.
  const search = useMemo(
    () => searchGraph(model, query, factIndex ? { factIndex } : undefined),
    [query, model, factIndex],
  )
  const matches = search.matches
  // The row the keyboard/pointer is on. The canvas paints it with a stronger
  // ring so ↑↓ gives feedback even before Enter opens the panel.
  const [activeHit, setActiveHit] = useState(-1)
  // The hit Enter opened last; the next Enter advances instead of reopening it.
  const [landedHit, setLandedHit] = useState<string | null>(null)
  useEffect(() => {
    // A new query starts at its strongest hit. `search.hits` belongs to
    // `query`, which is already debounced here.
    setActiveHit(search.hits.length > 0 ? 0 : -1)
    setLandedHit(null)
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [query])
  useEffect(() => {
    // A live snapshot can remove rows under a standing query; keep the active
    // row inside the new list instead of pointing past its end.
    setActiveHit((current) => {
      if (search.hits.length === 0) return -1
      if (current < 0) return 0
      return Math.min(current, search.hits.length - 1)
    })
  }, [search.hits.length])
  const activeMatchId = activeHit >= 0 ? search.hits[activeHit]?.node.id ?? null : null

  // An unmet goal has no completed work to stand on, so it is not a map node
  // and owns no edge: the compact 终点 card states the target instead. A met
  // goal becomes a real node attached to its evidence fact (buildGraph).
  //
  // The snapshot keeps goals last and a read can stop short of them (a failed
  // page, or a snapshot the page budget could not finish). The card is therefore
  // not allowed to depend on that page set alone: the board always carries the
  // project's open goals, and is the fallback when the goal was not in this
  // snapshot.
  const openGoals = useMemo(() => {
    const loaded = (graph.data?.goals ?? []).filter((g) => !g.closed && !g.met)
    if (loaded.length > 0) return loaded
    return board?.goals?.open ?? []
  }, [graph.data, board])

  // Selection lookup goes through the model indexes (T2): no linear scans on a
  // 5k-node graph, and an edge id resolves to the direction it stands for.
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
        // Provenance and helper decorations live on the step; carry them so an
        // edge selection opens the same panel a node selection does.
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

  /** The intent a selection names, for the focus overlay. Edges and step/goal
   *  nodes all resolve to the direction whose work they describe. */
  const selectedIntentID = useMemo(() => {
    if (!selected) return null
    // Resolve an edge id before the `s:` prefix: a step→fact edge id also
    // starts with `s:` and would otherwise name a bogus intent.
    const edge = model.edgesById.get(selected)
    if (edge?.intent?.id) return edge.intent.id
    if (selected.startsWith('s:')) return selected.slice(2)
    return model.byId.get(selected)?.meta?.intent?.id ?? null
  }, [selected, model])


  // Filters and path mode leave the ledger axis intact. Helper satellites
  // follow their parent only in the drawing gate.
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

  // Playback resumes from the same ledger record after a refresh. Frame gaps
  // are capped so a background tab does not jump to the end on return.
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
      // React bails out on the same value, so a row that lasts several frames
      // costs nothing; the paint only runs when the cursor actually moves.
      if (next !== shown) {
        shown = next
        setTimeCursor(next)
      }
      // `null` is the last row ("latest"): the replay is over the moment it is
      // revealed, not one duration later with the strip still showing "pause".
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
    // `timeCursor` is the start row, captured once by the click; re-running on
    // every tick would restart the clock.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [timelinePlaying, timelineSpeed, timeline.order.length, setTimeCursor])

  // 门只在时间轴开着时生效：关掉时间轴 = 看完整张图，光标留着也不算数（否则收起
  // 时间轴后图还停在被截断的那一帧，操作员看到的与「已收起」不符）。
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

  // Locate one search hit: a boundary is a reference the snapshot does not
  // carry, so it expands the neighborhood instead of pinning a missing record;
  // everything else is selected (which opens its panel) and framed inside the
  // strip the panel leaves visible.
  const jumpToHit = useCallback((index: number) => {
    const hit = search.hits[index]
    if (!hit) return
    setActiveHit(index)
    setLandedHit(hit.node.id)
    if (hit.node.boundary) {
      void graph.focus(hit.node.boundary)
      return
    }
    // A row hidden behind the time cursor is not on the map; locating it means
    // revealing the axis (the cursor itself is an explicit stop, so move the
    // slider to latest rather than silently centring on nothing).
    if (timeGate && !revealedIn(timeGate.rank, timeGate.cursor, hit.node.id)) {
      // Revealing the hit means going back to "latest"; leaving playback on
      // would re-hide it on the very next frame, so the locate would look
      // broken. Scrubbing is a stop for the same reason.
      setTimelinePlaying(false)
      setTimeCursor(null)
    }
    setChatDock(false)
    // On a narrow map the search card and the node panel cannot coexist (the
    // card is hidden whenever a dock is open). Opening the panel here would take
    // the box the operator is typing in away on the first result; locate the
    // node without the dock instead, and let a tap on the located node open it.
    const narrow = stageWidth < NARROW_MAP_PX
    if (!narrow) onSelect(hit.node.id)
    canvas.current?.focusNode(hit.node.id, { rightInset: narrow ? 0 : dock.width })
  }, [search.hits, graph, timeGate, setTimeCursor, onSelect, dock.width, stageWidth])

  // Enter walks the results: the first press locates the active hit, later
  // presses advance from the one already located (Shift reverses).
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
    // Play from the cursor, or replay the whole axis when it was already at the end.
    if (timeCursor === null) setTimeCursor(0)
    setTimelinePlaying(true)
  }

  function setTimelineVisible(open: boolean) {
    if (!open) setTimelinePlaying(false)
    setTimelineOpen(open)
  }

  // Hover pulse for the inspector: a running direction shows idle time/context
  // pressure while the pointer rests on it.
  const pulseFor = useCallback(
    (intentID: string) => board?.running_intents.find((item) => item.id === intentID)?.pulse,
    [board],
  )

  // A snapshot page can arrive partial (a cut read, an older server). Counting
  // the rows it did carry would understate the map without saying so, and
  // `.length` on a missing list used to throw; the counter says 未读全 instead.
  const loadedNodes = graph.data
    && Array.isArray(graph.data.facts)
    && Array.isArray(graph.data.intents)
    && Array.isArray(graph.data.goals)
    ? graph.data.facts.length + graph.data.intents.length + graph.data.goals.length
    : undefined
  const totalNodes = graph.data?.total ?? 0
  const snapshotVersion = graph.data?.snapshot_version
  const watermark = changes.data?.high_watermark
  // A stale probe response from an older snapshot cannot speak for the one on
  // screen: only count its pending rows when it was asked with this snapshot's
  // seq, so switching snapshots does not replay an old "new changes" verdict.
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

  // 实时: a newer ledger watermark with content rows swaps in a whole new
  // snapshot; it never merges pages of two versions and never touches the
  // operator's camera. The throttle keeps a busy run from re-reading the whole
  // ledger on every poll.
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

  // The shell's refresh already reloads the snapshot whenever the map is on
  // screen (GraphPanel only renders then), so this must not reload it a second
  // time: one click, one snapshot request.
  function refresh() {
    onRefresh()
  }

  /**
   * Open one fact from anywhere the operator can name it (a direction's produced
   * list, the whole-ledger search, a preview link). A fact lives on the fact map:
   * switch there, and only re-root the snapshot when this read does not carry the
   * row. Deep links keep working because they go through the same path.
   */
  function openFact(factID: string) {
    chooseView('fact')
    // Entering a fact from a direction (or from search) is a "show me this"
    // read: focus the fact's neighborhood instead of swapping in the whole map,
    // so the one hop around it stays readable. 全图概览 is always one click away.
    if (graph.root !== `fact:${factID}`) void graph.focus(`fact:${factID}`)
    onSelect(`f:${factID}`)
  }

  function handleCanvasSelect(id: string | null) {
    // Opening a node means "show me this", so the chat dock yields the right
    // side instead of sitting on top of the inspector.
    setChatDock(false)
    if (!id) {
      onSelect(null)
      return
    }
    // A boundary node is a not-yet-loaded reference: ask the snapshot for its
    // neighborhood instead of pinning a node the model does not have.
    const picked = model.byId.get(id)
    if (picked?.boundary) {
      void graph.focus(picked.boundary)
      return
    }
    setShowPathMap(false)
    onSelect(id)
  }

  const running = board?.intents.running ?? 0
  // The dock's composer uses the same paused/running hints as 概览 and 通信; the
  // board is the shell's read, so no extra poll lives here.
  const paused = Boolean(board?.project_paused || board?.decider.paused)

  return (
    <Page
      title="图谱"
      scroll={false}
      className={cn('relative saker-graph-stage', timelineOpen && 'has-timeline', chainActive && 'has-path')}
      meta={
        // 一条状态线：账本计数（收纳成下拉）→ 用量 → 实时。整行 28px 高、垂直居中，
        // 组间只用同一条 1px 竖线（两侧各 10px），不再混字符 `|`；数字全部
        // tabular-nums。计数与快照节点都收在同一个下拉里，窄窗口也不隐藏。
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
          {/* The one place the project token total lives now (docs/34 §3): the
              whole project, including cached input, reported by the model. */}
          <ProjectTokens usage={board?.usage} />
          {/* 实时呼吸灯紧贴 tokens 右侧：同一行、同一高度（h-6，与 tokens 胶囊一致），
              中间用同一条 1px 分隔线，间距与其它组一致；窄屏也不换行、不挤压计数。 */}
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
        // 页头动作共用紧凑按钮尺寸，只有「新建意图」用
        // accent（primary），其余 ghost / outline——一条横幅里只有一个主操作。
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
            <span className="rounded bg-surface-2 px-1 font-mono text-[10px] text-ink-3">JSON</span>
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
      {/* The canvas is the first and only full-bleed child of the page body. At
          390px the other cards wrap around it instead of taking its place. */}
      <GraphCanvas
        relationLabels={relationLabels}
        ref={canvas}
        palette={palette}
        model={model}
        selected={canvasSelection}
        matches={matches}
        activeMatch={activeMatchId}
        // Intent names are always drawn now (in screen space when zoomed out);
        // the old "show all labels" switch is gone, so selection dimming uses
        // the default reading mode.
        showLabels={false}
        // The dock (node panel / 下发) covers the right edge; hand its width to
        // the canvas so a label flips to the other side instead of hiding.
        rightInset={chatDock || showNodePanel ? dock.width : 0}
        leftInset={chainActive ? 0 : insets.left}
        bottomInset={insets.bottom}
        layout={activeLayout}
        pathMode={chainActive}
        // One camera per project: a reload or a visit to another panel comes
        // back to the same pan/zoom instead of the opening centre.
        cameraKey={cameraStorageKey(current)}
        ready={graphReady}
        showHelpers={filters.showHelpers}
        timeGate={timeGate}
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
          // Scrubbing is a deliberate stop: leaving playback running would fight
          // the pointer for the same cursor.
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
        hoverPreview={hoverPreview}
        onToggleHoverPreview={() => setHoverPreview((value) => !value)}
      />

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

      {/* The bottom-anchored stack scrolls if the open cards outgrow its space. */}
      <div
        ref={bottomStack}
        className="saker-graph-corner-bl saker-graph-dock saker-graph-stack absolute flex flex-col rounded-xl"
      >
        <div className="saker-scroll flex min-h-0 flex-1 flex-col gap-1.5 overflow-y-auto">
          {/* Order is deliberate: the target and the legend come first; the live
              commander state sits at the bottom where it stays whole and pinned
              while the legend's own body scrolls above it. */}
          {openGoals.length > 0 && (
            <div className="w-full shrink-0 rounded-xl border border-hairline bg-card px-3 py-2 shadow-lifted">
              <div className="flex items-center gap-1.5">
                <Crosshair className="h-3.5 w-3.5 shrink-0 text-warning" />
                <span className="saker-section-title">终点</span>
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
                    <Button
                      size="xs"
                      variant="ghost"
                      className="shrink-0 px-1 text-[11px] text-ink-3 hover:text-ink"
                      onClick={() => setEditingGoal(g)}
                      title="修改这个目标的起点和终点"
                    >
                      管理
                    </Button>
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
            </div>
          )}

          <GraphLegend palette={palette} />

          <CommanderCard board={board} key={String(compactMap)} compact={compactMap} onOpen={() => onNavigate('decisions')} />
        </div>
      </div>

      {/* The minimap shares its corner with the pinned inspector and chat dock. */}
      <div className="saker-graph-corner-br absolute flex flex-col items-end gap-1.5">
        {!chainActive && !node && !chatDock && !listView && (
          <div className="saker-graph-minimap flex flex-col items-end gap-1.5">
            {(!compactMap || minimapOpen) && <GraphMinimap
              model={model}
              palette={palette}
              layout={activeLayout}
              defaultSide={stageWidth >= 2000 ? 184 : stageWidth >= 1150 ? 160 : undefined}
              live={running > 0}
              matches={matches}
              timeGate={timeGate}
              onCenter={(x, y) => canvas.current?.centerOn(x, y)}
              onFit={() => canvas.current?.fit()}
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

      {/* Hover is published by the canvas (T5's view-store) and subscribed only
          by this inspector: moving the pointer no longer re-renders GraphPanel.
          When a node is pinned the right side belongs to its full NodePanel, so
          hovering other nodes must not cover it with a second card. 悬停预览关着
          时整张卡片也不存在：右侧栏只由点击打开。 */}
      {hoverPreview && !chainActive && !chatDock && !listView && !node && (
        <GraphHoverInspector model={model} selected={selected} pulseFor={pulseFor} width={dock.width} />
      )}

      {/* The composer posts the directive itself; the page only refreshes the
          board/snapshot after the server accepted it. */}
      {chatDock && (
        <GraphChatDock
          dock={dock}
          onClose={() => setChatDock(false)}
          paused={paused}
          runningExecutors={running}
          onSent={refresh}
        />
      )}

      {/* List view is the accessible equivalent of the canvas. It overlays the
          canvas (its own root is absolute inset-0) instead of replacing it, so
          the camera/simulation survive the toggle and Esc can return focus to
          the still-mounted main canvas. */}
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

      {/* First open: the whole ledger is being read, so the map is empty by
          definition. Say that instead of flashing the "empty project" card,
          which is only true once a completed read found nothing. */}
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

      {!graph.loading && !graph.error && !model.nodes.some((n) => n.type !== 'project') && (
        <div className="pointer-events-none absolute inset-0 flex items-center justify-center p-4">
          <div className="pointer-events-auto saker-panel w-[340px] rounded-xl">
            <EmptyState
              icon={Crosshair}
              title="这个项目还是空的"
              description="点「开始运行」让指挥官按项目简报推进并派发意图；目标由你在项目创建或「新建目标」里定义，简报和内置约束可在「概览」里补改。"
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

      {model.nodes.some((n) => n.type !== 'project') && (graph.data?.facts ?? []).length === 0 && (
        <div className="pointer-events-none absolute bottom-16 left-1/2 -translate-x-1/2 px-3">
          <div className="rounded-full border border-hairline bg-card/90 px-3.5 py-1.5 text-center text-[11px] text-ink-3 shadow-soft backdrop-blur">
            执行者还没有交接事实：写 `.saker/facts.jsonl` 后，事实会以圆点出现在意图周围
          </div>
        </div>
      )}

      {/* Goal editor opened from the 终点 card. Saving re-reads the snapshot and
          the board so the card and the map agree with the new definition. */}
      <GoalEditorDialog
        goal={editingGoal}
        onClose={() => setEditingGoal(null)}
        onSaved={() => {
          setEditingGoal(null)
          refresh()
        }}
      />

    </Page>
  )
}
