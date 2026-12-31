import { forwardRef, useEffect, useId, useImperativeHandle, useRef } from 'react'
import { edgeFocus, edgeKindLabel, focusTarget, type GraphEdge, type GraphModel, type GraphNode } from '@/graph/model'
import { chainView } from '@/graph/chain'
import { hasVisiblePulse, isRevealed, type TimelineGate } from '@/graph/timeline'
import {
  ForceSim,
  createMoveCoalescer,
  radiusOf,
  warmTicks,
  warmWithin,
  type LayoutMode,
  type MoveCoalescer,
} from '@/graph/sim'
import { NODE_TEXT, PILL_MAX_LINES, PILL_TEXT_W, fitText, halfExtentX, paint, relatedEdges, wrapText, type Camera } from '@/graph/render'
import type { GraphPalette } from '@/graph/palette'
import { layoutBounds, MIN_ZOOM, MIN_OPEN_ZOOM, orbitOpeningCamera, readableCamera, openCamera, parseCamera, focusCamera, revealNode, type NodeExtent } from '@/graph/camera'
import { focusFadeMix, initialFocusFade } from '@/graph/focus-fade'
import { MESSAGE_PULSE_MS, queueMessagePulses, type MessagePair, type MessagePulse } from '@/graph/message-pulses'
import { GraphIndex, edgeHitTest, pickAt as pickLinear, type GraphPick } from '@/graph/hit'
import {
  createFramePublisher,
  setHovered,
  setView,
  type FramePublisher,
  type GraphView,
} from '@/graph/view-store'

export interface GraphControls {
  fit: (options?: {
    margin?: number
    capAtOne?: boolean
    rightInset?: number
    leftInset?: number
    bottomInset?: number
  }) => void
  relayout: () => void
  zoom: (factor: number) => void
  centerOn: (x: number, y: number) => void
  focusNode: (id: string, options?: { rightInset?: number }) => void
  zoomTo: (k: number) => void
  playMessagePulses: (pairs: readonly MessagePair[]) => void
}

const HIT_PAD_PX = 6
const DRAG_THRESHOLD_PX = 3
const HIT_EDGE_TOL_PX = 12
const TOUCH_HIT_SCALE = 2.2
const BREATHING_FRAME_MS = 33
const TICK_FRAME_BUDGET_MS = 12
const MAX_TICKS_PER_FRAME = 8
const RIPPLE_MS = 1100
const REDUCED_SETTLE_MS = 120
const REDUCED_SETTLE_TICKS = 600

interface Props {
  model: GraphModel
  palette?: GraphPalette
  selected: string | null
  matches: Set<string> | null
  activeMatch?: string | null
  relationLabels?: ReadonlySet<string>
  showLabels: boolean
  layout: LayoutMode
  pathMode?: boolean
  showHelpers?: boolean
  rightInset?: number
  leftInset?: number
  bottomInset?: number
  cameraKey?: string
  ready?: boolean

  timeGate?: TimelineGate | null
  relatedOnly?: boolean
  edgeVisible?: (edge: GraphEdge) => boolean
  hoverPreview?: boolean
  coldDim?: boolean
  onSelect: (id: string | null) => void
}

interface DisplayFocus {
  focus: Set<string> | null
  near: ReadonlySet<string> | null
  edges: ReadonlySet<string> | null
  related: ReadonlySet<string> | null
}

interface DragState {
  mode: 'pan' | 'node' | null
  id?: string
  sx: number
  sy: number
  cx: number
  cy: number
  moved: boolean
  inert?: boolean
  edge?: string
}

const NO_DRAG: DragState = { mode: null, sx: 0, sy: 0, cx: 0, cy: 0, moved: false }

export const GraphCanvas = forwardRef<GraphControls, Props>(function GraphCanvas(
  { model, palette, selected, matches, activeMatch = null, relationLabels, showLabels, layout, pathMode = false, cameraKey, ready = true, timeGate, relatedOnly = false, edgeVisible, hoverPreview = true, onSelect, showHelpers = true, rightInset = 0, leftInset = 0, bottomInset = 0, coldDim = false },
  ref,
) {
  const wrapRef = useRef<HTMLDivElement | null>(null)
  const canvasRef = useRef<HTMLCanvasElement | null>(null)
  const simRef = useRef<ForceSim | null>(null)
  const camRef = useRef<Camera>({ x: 0, y: 0, k: 1 })
  const rafRef = useRef(0)
  const paintRafRef = useRef(0)
  const publishRef = useRef<FramePublisher<GraphView> | null>(null)
  const layoutRevision = useRef(0)
  const geometryOwner = useRef(Symbol())
  const lastPaintRef = useRef(0)
  const perfFrames = useRef<number[]>([])
  const perfTotals = useRef<number[]>([])
  const simMsRef = useRef(0)
  const perfPublishedAt = useRef(0)
  const firstPaintMs = useRef(0)
  const firstTotalMs = useRef(0)
  const centeredRef = useRef(false)
  const sizeRef = useRef({ w: 0, h: 0, dpr: 1 })
  const syncRafRef = useRef(0)
  const pausedRef = useRef(false)
  const settlePendingRef = useRef(false)
  const cursorRef = useRef('')
  const liveRef = useRef<HTMLDivElement | null>(null)
  const saveTimerRef = useRef(0)
  const saveDirtyRef = useRef(false)
  const appearRef = useRef(new Map<string, number>())
  const focusFadeRef = useRef(initialFocusFade())
  const focusFadeUntilRef = useRef(0)
  const rippleUntilRef = useRef(0)
  const messagePulses = useRef<MessagePulse[]>([])
  const messageExpiryTimer = useRef(0)
  const motionRef = useRef(true)
  const coarseRef = useRef(false)
  const lastPointerTypeRef = useRef('mouse')
  const hoverRef = useRef<string | null>(null)
  const keyboardFocusRef = useRef<string | null>(null)
  const dragRef = useRef<DragState>(NO_DRAG)
  const manualRef = useRef(new Map<string, { x: number; y: number }>())
  const pathManualRef = useRef(new Map<string, { x: number; y: number }>())
  const appliedPath = useRef(pathMode)
  const fullCamera = useRef<Camera | null>(null)
  const manualPositions = pathMode ? pathManualRef : manualRef
  const stateRef = useRef({ palette, selected, matches, activeMatch, relationLabels, showLabels, showHelpers, timeGate, relatedOnly, edgeVisible, hoverPreview, rightInset, leftInset, bottomInset, coldDim })
  stateRef.current = { palette, selected, matches, activeMatch, relationLabels, showLabels, showHelpers, timeGate, relatedOnly, edgeVisible, hoverPreview, rightInset, leftInset, bottomInset, coldDim }
  const modelRef = useRef(model)
  modelRef.current = model
  const touchesRef = useRef(new Map<number, { x: number; y: number }>())
  const pinchRef = useRef<{ dist: number; worldX: number; worldY: number; baseK: number } | null>(null)

  const hoverMoveRef = useRef<MoveCoalescer | null>(null)
  const derivedRef = useRef<{
    sim: ForceSim | null
    byId: Map<string, GraphNode>
    focusID: string | null
    display: DisplayFocus | null
  }>({ sim: null, byId: new Map(), focusID: null, display: null })
  const measureRef = useRef(new Map<string, { w: number; h: number; lines: string[] }>())
  const indexRef = useRef<{ sim: ForceSim; index: GraphIndex } | null>(null)
  const pulseRef = useRef<{ sim: ForceSim; gate?: TimelineGate | null; show: boolean; active: boolean }>()
  const keyboardOrderRef = useRef<{ sim: ForceSim | null; nodes: GraphNode[] }>({ sim: null, nodes: [] })

  if (hoverMoveRef.current === null) {
    hoverMoveRef.current = createMoveCoalescer((x, y) => applyHover(x, y))
  }
  if (publishRef.current === null) {
    publishRef.current = createFramePublisher<GraphView>((view) => setView(view))
  }

  useEffect(() => {
    const prev = simRef.current
    const scopeChanged = appliedPath.current !== pathMode
    if (scopeChanged && pathMode) {
      if (saveDirtyRef.current) saveCamera()
      fullCamera.current = { ...camRef.current }
    } else if (scopeChanged && fullCamera.current) {
      camRef.current = fullCamera.current
      fullCamera.current = null
    }
    appliedPath.current = pathMode
    const prevNodes = prev && prev.mode === layout && !scopeChanged ? prev.nodes : null
    if (scopeChanged) pathManualRef.current.clear()
    else if (prev && prev.mode !== layout) manualPositions.current.clear()
    measureNodes(model)
    const prior = prevNodes ? new Set(prevNodes.map((n) => n.id)) : null
    const kept = new Map<string, { x: number; y: number }>()
    if (prevNodes && layout === 'force') {
      for (const n of prevNodes) kept.set(n.id, { x: n.x, y: n.y })
    }
    const sim = new ForceSim(model, {
      mode: layout,
      pathMode,
      previousLayered: layout !== 'force' && prevNodes ? prev ?? undefined : undefined,
      animate: motionRef.current,
    })
    if (kept.size > 0) {
      for (const n of sim.nodes) {
        const old = kept.get(n.id)
        if (old) {
          n.x = old.x
          n.y = old.y
          n.vx = 0
          n.vy = 0
        }
      }
    }
    if (layout !== 'force') {
      for (const [id, at] of manualPositions.current) {
        if (model.byId.has(id)) sim.holdAt(id, at.x, at.y)
      }
    }
    const added = prior
      ? sim.nodes.reduce((count, n) => count + (prior.has(n.id) ? 0 : 1), 0)
      : sim.nodes.length
    const now = performance.now()
    const seen = appearRef.current
    const next = new Map<string, number>()
    let rippleUntil = 0
    for (const n of model.nodes) {
      const at = prev && !scopeChanged ? seen.get(n.id) ?? now : 0
      next.set(n.id, at)
      if (at > 0 && at + RIPPLE_MS > rippleUntil) rippleUntil = at + RIPPLE_MS
    }
    appearRef.current = next
    rippleUntilRef.current = rippleUntil

    simRef.current = sim
    invalidateIndex()
    derivedRef.current = { sim: null, byId: new Map(), focusID: null, display: null }
    keyboardOrderRef.current = { sim: null, nodes: [] }

    const highlightOnly = prior !== null && added === 0
    if (layout === 'force' && highlightOnly) sim.alpha = 0
    else if (layout === 'force') {
      const warm = warmTicks(prev, model, layout)
      if (warm <= 0) sim.alpha = 0
      else warmWithin(sim, { maxTicks: warm })
    }
    if (!motionRef.current) {
      settlePendingRef.current = true
      settleWithoutMotion()
    }

    if (!centeredRef.current) centeredRef.current = openingCamera()
    start()
    requestPublish()
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [model, layout, pathMode])

  useEffect(
    () => () => {
      hoverMoveRef.current?.cancel()
      window.clearTimeout(messageExpiryTimer.current)
      cancelAnimationFrame(rafRef.current)
      rafRef.current = 0
      if (paintRafRef.current) cancelAnimationFrame(paintRafRef.current)
      paintRafRef.current = 0
      if (syncRafRef.current) cancelAnimationFrame(syncRafRef.current)
      syncRafRef.current = 0
      publishRef.current?.cancel()
      if (hoverRef.current !== null) {
        hoverRef.current = null
        setHovered(null)
      }
    },
    [],
  )

  useEffect(() => {
    const mq = window.matchMedia('(prefers-reduced-motion: reduce)')
    const sync = () => {
      motionRef.current = !mq.matches
      if (mq.matches) {
        settlePendingRef.current = true
        settleWithoutMotion()
      } else {
        start()
      }
      paintOnce()
    }
    sync()
    mq.addEventListener('change', sync)
    return () => mq.removeEventListener('change', sync)
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [])

  useEffect(() => {
    const mq = window.matchMedia?.('(pointer: coarse)')
    if (!mq) return
    const sync = () => {
      coarseRef.current = mq.matches
    }
    sync()
    mq.addEventListener('change', sync)
    return () => mq.removeEventListener('change', sync)
  }, [])

  useEffect(() => {
    const el = wrapRef.current
    if (!el) return
    const sync = () => scheduleSizeSync()
    const ro = new ResizeObserver(sync)
    ro.observe(el)
    window.addEventListener('resize', sync)
    window.visualViewport?.addEventListener('resize', sync)
    let mq: MediaQueryList | null = null
    const watchDpr = () => {
      mq?.removeEventListener('change', watchDpr)
      mq = window.matchMedia(`(resolution: ${window.devicePixelRatio || 1}dppx)`)
      mq.addEventListener('change', watchDpr)
      syncSize()
    }
    watchDpr()
    return () => {
      ro.disconnect()
      window.removeEventListener('resize', sync)
      window.visualViewport?.removeEventListener('resize', sync)
      mq?.removeEventListener('change', watchDpr)
      if (syncRafRef.current) cancelAnimationFrame(syncRafRef.current)
      syncRafRef.current = 0
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [])

  useEffect(() => {
    const el = wrapRef.current
    const setPaused = (paused: boolean) => {
      if (pausedRef.current === paused) return
      pausedRef.current = paused
      if (paused) {
        cancelAnimationFrame(rafRef.current)
        rafRef.current = 0
        cancelAnimationFrame(paintRafRef.current)
        paintRafRef.current = 0
        return
      }
      paintOnce()
      start()
    }
    let intersecting = true
    const onVisibility = () => setPaused(!intersecting || document.visibilityState === 'hidden')
    document.addEventListener('visibilitychange', onVisibility)
    onVisibility()
    let observer: IntersectionObserver | null = null
    if (el && typeof IntersectionObserver !== 'undefined') {
      observer = new IntersectionObserver((entries) => {
        const entry = entries[entries.length - 1]
        if (!entry) return
        intersecting = entry.isIntersecting
        onVisibility()
      })
      observer.observe(el)
    }
    return () => {
      document.removeEventListener('visibilitychange', onVisibility)
      observer?.disconnect()
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [])

  useEffect(() => {
    const flush = () => {
      if (saveTimerRef.current) {
        window.clearTimeout(saveTimerRef.current)
        saveTimerRef.current = 0
      }
      if (saveDirtyRef.current) saveCamera()
    }
    window.addEventListener('pagehide', flush)
    return () => {
      window.removeEventListener('pagehide', flush)
      flush()
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [cameraKey])

  useEffect(() => {
    if (!ready || centeredRef.current) return
    centeredRef.current = openingCamera()
    paintOnce()
    requestPublish()
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [ready])

  useEffect(() => {
    paintOnce()
    if (focusFadeUntilRef.current > performance.now()) start()
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [palette, selected, matches, activeMatch, relationLabels, showLabels, showHelpers, relatedOnly, edgeVisible, hoverPreview, rightInset, leftInset, coldDim])

  useEffect(() => {
    start()
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [timeGate, showHelpers])

  useEffect(() => {
    const sim = simRef.current
    if (!sim || !selected || !rightInset || !ready) return
    const node = indexOf(sim).get(selected)
    if (!node) return
    const { w, h } = sizeRef.current
    const [extent] = nodeExtents([node], sim.mode === 'layered')
    const next = revealNode(camRef.current, extent, w, h, { left: leftInset, right: rightInset, bottom: bottomInset })
    if (next === camRef.current) return
    camRef.current = next
    paintOnce()
    requestPublish()
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [selected, rightInset, leftInset, bottomInset, ready])

  function scheduleSizeSync() {
    if (syncRafRef.current) return
    syncRafRef.current = requestAnimationFrame(() => {
      syncRafRef.current = 0
      syncSize()
    })
  }

  function syncSize() {
    const el = wrapRef.current
    const c = canvasRef.current
    if (!el || !c) return
    const rect = el.getBoundingClientRect()
    if (rect.width < 1 || rect.height < 1) return
    const dpr = Math.max(1, Math.min(window.devicePixelRatio || 1, 3))
    const prev = sizeRef.current
    const bw = Math.max(1, Math.round(rect.width * dpr))
    const bh = Math.max(1, Math.round(rect.height * dpr))
    sizeRef.current = { w: rect.width, h: rect.height, dpr }
    if (c.width !== bw || c.height !== bh) {
      c.width = bw
      c.height = bh
    }
    if (prev.w > 0 && (prev.w !== rect.width || prev.h !== rect.height)) {
      camRef.current.x += (rect.width - prev.w) / 2
      camRef.current.y += (rect.height - prev.h) / 2
      saveCameraSoon()
    }
    if (!centeredRef.current) centeredRef.current = openingCamera()
    paintOnce()
    requestPublish()
  }

  function settleWithoutMotion() {
    settlePendingRef.current = false
    const sim = simRef.current
    if (!sim || !sim.running) return
    warmWithin(sim, { budgetMs: REDUCED_SETTLE_MS, maxTicks: REDUCED_SETTLE_TICKS })
    sim.alpha = 0
    invalidateIndex()
  }

  function indexOf(sim: ForceSim): Map<string, GraphNode> {
    const derived = derivedRef.current
    if (derived.sim !== sim) {
      derived.sim = sim
      derived.byId = new Map(sim.nodes.map((n) => [n.id, n]))
      derived.focusID = null
      derived.display = null
    }
    return derived.byId
  }

  function focusDisplay(
    sim: ForceSim,
    selectedID: string | null,
    hoveredID: string | null,
  ): DisplayFocus | null {
    const derived = derivedRef.current
    indexOf(sim)
    const model = modelRef.current
    const selectedEdge = selectedID ? model.edgesById.get(selectedID) : undefined
    const subject = selectedEdge ? selectedID : focusTarget(selectedID, hoveredID)
    const hoveredEdge = !selectedEdge && subject && subject !== selectedID ? model.edgesById.get(subject) : undefined
    const key = selectedEdge ? `edge:${subject}` : hoveredEdge ? `hover:${subject}` : `chain:${subject ?? ''}`
    if (derived.focusID !== key || derived.sim !== sim) {
      derived.focusID = key
      if (selectedEdge || hoveredEdge) {
        derived.display = {
          focus: edgeFocus((selectedEdge ?? hoveredEdge)!),
          near: null,
          edges: null,
          related: null,
        }
      } else {
        const chain = subject ? chainView(model, subject) : null
        derived.display = chain
          ? {
              focus: new Set(chain.main),
              near: chain.near,
              edges: chain.mainEdges,
              related: new Set([...chain.mainEdges, ...chain.nearEdges]),
            }
          : null
      }
    }
    return derived.display
  }

  function selectionFocusMix(
    target: Set<string> | null,
    eases: boolean,
    now: number,
  ): { mix: number; settledAt: number } {
    return focusFadeMix(focusFadeRef.current, target, eases, now)
  }

  function pulseActive(sim: ForceSim): boolean {
    const { timeGate: gate, showHelpers: show } = stateRef.current
    const cached = pulseRef.current
    if (cached?.sim === sim && cached.gate === gate && cached.show === show) return cached.active
    const active = hasVisiblePulse(sim.nodes, sim.edges, gate, show)
    pulseRef.current = { sim, gate, show, active }
    return active
  }

  function isSettled(): boolean {
    const sim = simRef.current
    const drag = dragRef.current
    return !!sim && !sim.running && !(drag.mode === 'node' && drag.moved)
  }

  function invalidateIndex() {
    indexRef.current = null
    layoutRevision.current++
    geometryOwner.current = Symbol()
    requestPublish()
  }

  function ensureIndex(sim: ForceSim): GraphIndex {
    const cached = indexRef.current
    if (cached && cached.sim === sim) return cached.index
    const index = new GraphIndex(sim.nodes, sim.edges, { layered: sim.mode === 'layered' })
    indexRef.current = { sim, index }
    return index
  }

  function edgeFilter() {
    const { relatedOnly, selected, edgeVisible } = stateRef.current
    if (!relatedOnly) return edgeVisible
    const pointer = hoverRef.current || keyboardFocusRef.current
    const sim = simRef.current
    const display = sim ? focusDisplay(sim, selected, pointer) : null
    const related = relatedEdges(selected, pointer, display?.related)
    return edgeVisible ? (edge: GraphEdge) => edgeVisible(edge) && related(edge) : related
  }

  function paintOnce() {
    if (pausedRef.current) return
    if (paintRafRef.current) {
      cancelAnimationFrame(paintRafRef.current)
      paintRafRef.current = 0
    }
    const canvas = canvasRef.current
    const ctx = canvas?.getContext('2d')
    const sim = simRef.current
    if (!canvas || !ctx || !sim) return
    const { w, h, dpr } = sizeRef.current
    if (w === 0 || h === 0) return
    const now = performance.now()
    const state = stateRef.current
    const settled = isSettled()
    const cursor =
      dragRef.current.mode === 'pan' ? 'grabbing' : hoverRef.current ? 'pointer' : 'grab'
    if (cursor !== cursorRef.current) {
      cursorRef.current = cursor
      canvas.style.cursor = cursor
    }
    const display = state.selected ? focusDisplay(sim, state.selected, null) : null
    const pointer = hoverRef.current || keyboardFocusRef.current
    const focus = display?.focus ?? (pointer ? new Set([pointer]) : null)
    const focusFade = selectionFocusMix(focus, Boolean(state.selected && state.coldDim && motionRef.current), now)
    focusFadeUntilRef.current = focusFade.settledAt
    const paintStart = performance.now()
    paint({
      ctx,
      palette: state.palette,
      width: w,
      height: h,
      dpr,
      cam: camRef.current,
      nodes: sim.nodes,
      edges: sim.edges,
      edgeVisible: edgeFilter(),
      byId: indexOf(sim),
      selected: state.selected,
      hovered: hoverRef.current,
      matches: state.matches,
      activeMatch: state.activeMatch,
      relationLabels: state.relationLabels,
      focus,
      near: display?.near ?? null,
      chainEdges: display?.edges ?? null,
      coldDim: state.coldDim,
      focusMix: focusFade.mix,
      showLabels: state.showLabels,
      time: now,
      layered: sim.mode === 'layered',
      motion: motionRef.current,
      appear: appearRef.current,
      bands: sim.depthBands,
      orbits: sim.orbits,
      geometryOwner: geometryOwner.current,
      settled,
      pathMode: appliedPath.current,
      keyboardFocus: keyboardFocusRef.current,
      showHelpers: state.showHelpers,
      timeGate: state.timeGate,
      rightInset: state.rightInset,
      leftInset: state.leftInset,
      messagePulses: messagePulses.current,
    })
    lastPaintRef.current = now
    const cost = performance.now() - paintStart
    if (firstPaintMs.current === 0) firstPaintMs.current = cost
    const frameCost = cost + simMsRef.current
    simMsRef.current = 0
    if (firstTotalMs.current === 0) firstTotalMs.current = frameCost
    const perf = perfFrames.current
    perf.push(cost)
    if (perf.length > 180) perf.shift()
    const totals = perfTotals.current
    totals.push(frameCost)
    if (totals.length > 180) totals.shift()
    if (now - perfPublishedAt.current > 500) {
      perfPublishedAt.current = now
      const at = (list: number[], q: number) => {
        const sorted = [...list].sort((a, b) => a - b)
        return sorted[Math.min(sorted.length - 1, Math.floor(sorted.length * q))]
      }
      canvas.dataset.frameMs = JSON.stringify({
        n: perf.length,
        firstPaint: Math.round(firstPaintMs.current * 100) / 100,
        firstTotal: Math.round(firstTotalMs.current * 100) / 100,
        paintP50: Math.round(at(perf, 0.5) * 100) / 100,
        paintP95: Math.round(at(perf, 0.95) * 100) / 100,
        totalP50: Math.round(at(totals, 0.5) * 100) / 100,
        totalP95: Math.round(at(totals, 0.95) * 100) / 100,
      })
    }
  }

  function requestPublish() {
    publishRef.current?.publish({
      camera: camRef.current,
      width: sizeRef.current.w,
      height: sizeRef.current.h,
      layoutRevision: layoutRevision.current,
    })
  }

  function schedulePaint() {
    if (pausedRef.current || paintRafRef.current) return
    paintRafRef.current = requestAnimationFrame(() => {
      paintRafRef.current = 0
      paintOnce()
    })
  }

  function start() {
    if (pausedRef.current || rafRef.current) return
    rafRef.current = requestAnimationFrame(loop)
  }

  function scheduleMessageExpiry() {
    window.clearTimeout(messageExpiryTimer.current)
    const first = messagePulses.current[0]
    if (!first) return
    const remaining = first.startedAt + MESSAGE_PULSE_MS - performance.now()
    messageExpiryTimer.current = window.setTimeout(() => {
      messagePulses.current = queueMessagePulses(messagePulses.current, [], performance.now())
      scheduleMessageExpiry()
      start()
    }, Math.max(1, Math.ceil(remaining)))
  }

  function loop() {
    rafRef.current = 0
    const sim = simRef.current
    if (!sim || pausedRef.current) return
    if (!motionRef.current && settlePendingRef.current) settleWithoutMotion()
    const now = performance.now()
    simMsRef.current = 0
    const pulse = motionRef.current && pulseActive(sim)
    const rippling = motionRef.current && now < rippleUntilRef.current
    const dragging = dragRef.current.mode === 'node' && sim.mode === 'force'
    const focusFading = now < focusFadeUntilRef.current
    const messageMoving = motionRef.current && !stateRef.current.timeGate && messagePulses.current.length > 0
    if (!sim.running && !dragging && !pulse && !rippling && !focusFading && !messageMoving) {
      paintOnce()
      return
    }
    if (sim.running || dragging) {
      const tickStart = performance.now()
      const deadline = tickStart + TICK_FRAME_BUDGET_MS
      let ticks = 0
      while (sim.running && ticks < MAX_TICKS_PER_FRAME && performance.now() < deadline) {
        sim.tick()
        ticks++
      }
      if (ticks === 0 && sim.running) sim.tick()
      simMsRef.current = performance.now() - tickStart
      invalidateIndex()
    }
    const idlePulse = !sim.running && !dragging && !rippling
    if (idlePulse && now - lastPaintRef.current < BREATHING_FRAME_MS) {
      rafRef.current = requestAnimationFrame(loop)
      return
    }
    paintOnce()
    rafRef.current = requestAnimationFrame(loop)
  }

  function measureNodes(model: GraphModel) {
    const ctx = canvasRef.current?.getContext('2d')
    if (!ctx) return
    const cache = measureRef.current
    if (cache.size > 4096) cache.clear()
    const { title: TITLE_FONT, model: MODEL_FONT, titleHeight: LINE_H, modelHeight: MODEL_H } = NODE_TEXT
    const V_PAD = 16
    for (const n of model.nodes) {
      if (n.type === 'fact' || n.type === 'ghost') continue
      if (layout !== 'layered' && n.type === 'step') {
        n.w = n.h = radiusOf(n)
        continue
      }
      if (n.type === 'subagent') continue
      const key = `${n.type}\u0000${n.label}\u0000${n.type === 'step' ? (n.model ?? '') : ''}`
      const cached = cache.get(key)
      if (cached) {
        n.w = cached.w
        n.h = cached.h
        n.labelLines = cached.lines
        continue
      }
      ctx.font = TITLE_FONT
      const wraps = n.type === 'step' || n.type === 'intent' || n.type === 'goal' || n.type === 'project'
      const lines = wraps ? wrapText(ctx, n.label, PILL_TEXT_W, PILL_MAX_LINES) : [n.label]
      let maxLineW = 0
      for (const line of lines) maxLineW = Math.max(maxLineW, ctx.measureText(line).width)
      const hasModel = n.type === 'step' && Boolean(n.model)
      if (hasModel) {
        ctx.font = MODEL_FONT
        maxLineW = Math.max(maxLineW, ctx.measureText(fitText(ctx, n.model!, PILL_TEXT_W)).width)
      }
      if (n.type === 'step') {
        n.w = Math.max(40, Math.min(maxLineW / 2 + 12, 140))
        n.h = (lines.length * LINE_H + (hasModel ? MODEL_H : 0) + V_PAD) / 2
      } else {
        n.w = Math.max(46, Math.min(maxLineW / 2 + 12, 140))
        n.h = (lines.length * LINE_H + V_PAD) / 2
      }
      n.labelLines = lines
      cache.set(key, { w: n.w, h: n.h, lines })
    }
  }

  function nodeExtents(nodes: GraphNode[], layered: boolean): NodeExtent[] {
    return nodes.map((n) => {
      const halfW = Math.max(radiusOf(n), halfExtentX(n, layered))
      const halfH = Math.max(radiusOf(n), n.type === 'fact' || n.type === 'ghost' ? radiusOf(n) : n.h)
      return { x: n.x, y: n.y, halfW: halfW + 30, halfH: halfH + 30 }
    })
  }

  function centerOnOpen(): boolean {
    const sim = simRef.current
    const { w, h } = sizeRef.current
    if (!sim) return false
    const orbit = sim.mode === 'orbit' && orbitOpeningCamera(sim.orbits, w, h)
    if (orbit) {
      camRef.current = orbit
      return true
    }
    const extents = nodeExtents(sim.nodes, sim.mode === 'layered')
    const bounds = layoutBounds(extents)
    if (!bounds) return false
    const k = Math.max(MIN_OPEN_ZOOM, Math.min(1,
      (w - 80) / Math.max(1, bounds.maxX - bounds.minX),
      (h - 96) / Math.max(1, bounds.maxY - bounds.minY)))
    const cam = openCamera(extents, w, h, k)
    if (!cam) return false
    camRef.current = cam
    return true
  }

  function openingCamera(): boolean {
    const saved = readableCamera(readSavedCamera())
    if (saved) {
      camRef.current = saved
      return true
    }
    if (!ready) return false
    return centerOnOpen()
  }

  function readSavedCamera(): Camera | null {
    if (!cameraKey) return null
    try {
      return parseCamera(window.localStorage.getItem(cameraKey))
    } catch {
      return null
    }
  }

  function saveCamera() {
    if (appliedPath.current || !cameraKey || !centeredRef.current) return
    saveDirtyRef.current = false
    try {
      window.localStorage.setItem(cameraKey, JSON.stringify(camRef.current))
    } catch {
    }
  }

  function saveCameraSoon() {
    if (appliedPath.current || !cameraKey || !centeredRef.current) return
    saveDirtyRef.current = true
    if (saveTimerRef.current) window.clearTimeout(saveTimerRef.current)
    saveTimerRef.current = window.setTimeout(() => {
      saveTimerRef.current = 0
      saveCamera()
    }, 180)
  }

  function fit(
    options: {
      margin?: number
      capAtOne?: boolean
      rightInset?: number
      leftInset?: number
      bottomInset?: number
    } = {},
  ) {
    const sim = simRef.current
    const { w, h } = sizeRef.current
    if (!sim || w === 0) return
    const b = layoutBounds(nodeExtents(sim.nodes, sim.mode === 'layered'))
    if (!b) return
    const outer = sim.orbits.at(-1)
    if (outer) {
      b.minX = Math.min(b.minX, -outer)
      b.maxX = Math.max(b.maxX, outer)
      b.minY = Math.min(b.minY, -outer)
      b.maxY = Math.max(b.maxY, outer)
    }
    const margin = Math.min(Math.max(options.margin ?? 0, 0), 0.3)
    const right = Math.min(Math.max(options.rightInset ?? stateRef.current.rightInset, 0), w * 0.6)
    const left = Math.min(Math.max(options.leftInset ?? stateRef.current.leftInset, 0), w * 0.6)
    const bottom = Math.min(Math.max(options.bottomInset ?? stateRef.current.bottomInset, 0), h * 0.6)
    const band = Math.max(1, w - left - right)
    const top = w < 704 ? Math.min(124, h * 0.25) : 0
    const bandH = Math.max(1, h - bottom - top)
    const availW = Math.max(1, margin > 0 ? band * (1 - margin * 2) : band - 60)
    const availH = Math.max(1, margin > 0 ? bandH * (1 - margin * 2) : bandH - 60)
    const k = Math.min(availW / Math.max(b.maxX - b.minX, 1), availH / Math.max(b.maxY - b.minY, 1), 2)
    let kk = Math.max(MIN_ZOOM, k)
    if (options.capAtOne && kk > 1) kk = 0.9
    camRef.current = {
      k: kk,
      x: (left + w - right) / 2 - ((b.minX + b.maxX) / 2) * kk,
      y: top + bandH / 2 - ((b.minY + b.maxY) / 2) * kk,
    }
    paintOnce()
    saveCamera()
    requestPublish()
  }

  function zoomAroundCentre(factor: number) {
    const { w, h } = sizeRef.current
    const cam = camRef.current
    applyZoom(cam, w / 2, h / 2, factor)
  }

  function applyZoom(cam: Camera, mx: number, my: number, factor: number) {
    const k = Math.min(4, Math.max(MIN_ZOOM, cam.k * factor))
    cam.x = mx - ((mx - cam.x) / cam.k) * k
    cam.y = my - ((my - cam.y) / cam.k) * k
    cam.k = k
  }

  useImperativeHandle(ref, () => ({
    fit,
    playMessagePulses: pairs => {
      if (pausedRef.current || document.hidden || stateRef.current.timeGate) return
      const sim = simRef.current
      if (!sim) return
      const nodes = indexOf(sim)
      const onMap = pairs.filter(({ from, to }) => nodes.has(from) && nodes.has(to))
      if (!onMap.length) return
      messagePulses.current = queueMessagePulses(messagePulses.current, onMap, performance.now())
      scheduleMessageExpiry()
      start()
    },
    relayout: () => {
      manualPositions.current.clear()
      simRef.current?.relayout()
      invalidateIndex()
      start()
    },
    zoom: (factor: number) => {
      zoomAroundCentre(factor)
      paintOnce()
      saveCamera()
      requestPublish()
    },
    centerOn: (x: number, y: number) => {
      const { w, h } = sizeRef.current
      if (w === 0 || h === 0) return
      const cam = camRef.current
      cam.x = w / 2 - x * cam.k
      cam.y = h / 2 - y * cam.k
      paintOnce()
      saveCamera()
      requestPublish()
    },
    focusNode: (id: string, options: { rightInset?: number } = {}) => {
      const sim = simRef.current
      const { w, h } = sizeRef.current
      if (!sim || w === 0 || h === 0) return
      const node = indexOf(sim).get(id)
      if (!node) return
      const cam = focusCamera(node, w, h, camRef.current.k, {
        left: stateRef.current.leftInset,
        right: options.rightInset ?? stateRef.current.rightInset,
        bottom: stateRef.current.bottomInset,
      })
      if (!cam) return
      camRef.current = cam
      paintOnce()
      saveCamera()
      requestPublish()
    },
    zoomTo: (k: number) => {
      const { w, h } = sizeRef.current
      if (w === 0 || h === 0) return
      const cam = camRef.current
      const target = Math.min(4, Math.max(MIN_ZOOM, k))
      cam.x = w / 2 - ((w / 2 - cam.x) / cam.k) * target
      cam.y = h / 2 - ((h / 2 - cam.y) / cam.k) * target
      cam.k = target
      paintOnce()
      saveCamera()
      requestPublish()
    },
  }))

  function canvasBox(): { left: number; top: number } {
    return canvasRef.current?.getBoundingClientRect() ?? { left: 0, top: 0 }
  }

  function toWorld(clientX: number, clientY: number) {
    const rect = canvasBox()
    const cam = camRef.current
    return {
      x: (clientX - rect.left - cam.x) / cam.k,
      y: (clientY - rect.top - cam.y) / cam.k,
    }
  }

  function hitScale(): number {
    return coarseRef.current || lastPointerTypeRef.current === 'touch' ? TOUCH_HIT_SCALE : 1
  }

  function edgeTolerance(): number {
    return (HIT_EDGE_TOL_PX / Math.max(camRef.current.k, 0.4)) * hitScale()
  }

  function pickAt(clientX: number, clientY: number): GraphPick {
    const sim = simRef.current
    if (!sim) return { node: null, ghost: null, edge: null }
    const p = toWorld(clientX, clientY)
    const pad = (HIT_PAD_PX / camRef.current.k) * hitScale()
    const gate = stateRef.current.timeGate
    if (isSettled()) return ensureIndex(sim).pickAt(p.x, p.y, pad, edgeTolerance(), gate, edgeFilter())
    return pickLinear(sim.nodes, sim.edges, indexOf(sim), p.x, p.y, pad, edgeTolerance(), sim.mode === 'layered', gate, edgeFilter())
  }

  function edgeAt(clientX: number, clientY: number): GraphEdge | null {
    const sim = simRef.current
    if (!sim) return null
    const p = toWorld(clientX, clientY)
    const gate = stateRef.current.timeGate
    if (isSettled()) return ensureIndex(sim).edgeAt(p.x, p.y, edgeTolerance(), gate, edgeFilter())
    return edgeHitTest(sim.edges, indexOf(sim), p.x, p.y, edgeTolerance(), sim.mode === 'layered', gate, edgeFilter())
  }

  function onWheel(e: React.WheelEvent) {
    if (e.ctrlKey || e.metaKey) return
    e.preventDefault()
    const rect = canvasBox()
    applyZoom(camRef.current, e.clientX - rect.left, e.clientY - rect.top, Math.exp(-e.deltaY * 0.0015))
    schedulePaint()
    saveCameraSoon()
    requestPublish()
  }

  function onPointerDown(e: React.PointerEvent<HTMLCanvasElement>) {
    try {
      e.currentTarget.setPointerCapture(e.pointerId)
    } catch {
    }
    e.currentTarget.focus({ preventScroll: true })
    const touch = e.pointerType === 'touch'
    lastPointerTypeRef.current = e.pointerType || 'mouse'
    if (touch) {
      touchesRef.current.set(e.pointerId, { x: e.clientX, y: e.clientY })
      if (touchesRef.current.size === 2) {
        dragRef.current = NO_DRAG
        hoverMoveRef.current?.cancel()
        beginPinch()
        return
      }
      if (touchesRef.current.size > 2) return
    }
    hoverMoveRef.current?.cancel()
    const pick = pickAt(e.clientX, e.clientY)
    if (pick.node) {
      const node = pick.node
      dragRef.current = {
        mode: 'node',
        id: node.id,
        sx: e.clientX,
        sy: e.clientY,
        cx: node.x,
        cy: node.y,
        moved: false,
      }
      if (simRef.current?.mode === 'force') {
        invalidateIndex()
        simRef.current.reheat(0.35)
        if (!motionRef.current) settlePendingRef.current = true
      }
    } else {
      dragRef.current = {
        mode: 'pan',
        sx: e.clientX,
        sy: e.clientY,
        cx: camRef.current.x,
        cy: camRef.current.y,
        moved: false,
        inert: Boolean(pick.ghost),
        edge: pick.edge?.intent ? pick.edge.id : undefined,
      }
    }
    paintOnce()
    start()
  }

  function beginPinch() {
    const points = [...touchesRef.current.values()]
    if (points.length < 2 || !canvasRef.current) return
    const rect = canvasBox()
    const [a, b] = points
    const mx = (a.x + b.x) / 2 - rect.left
    const my = (a.y + b.y) / 2 - rect.top
    const cam = camRef.current
    pinchRef.current = {
      dist: Math.max(Math.hypot(a.x - b.x, a.y - b.y), 1),
      worldX: (mx - cam.x) / cam.k,
      worldY: (my - cam.y) / cam.k,
      baseK: cam.k,
    }
  }

  function updatePinch(): boolean {
    const pinch = pinchRef.current
    if (!pinch || !canvasRef.current) return false
    const points = [...touchesRef.current.values()]
    if (points.length < 2) return false
    const rect = canvasBox()
    const [a, b] = points
    const mx = (a.x + b.x) / 2 - rect.left
    const my = (a.y + b.y) / 2 - rect.top
    const dist = Math.max(Math.hypot(a.x - b.x, a.y - b.y), 1)
    const cam = camRef.current
    cam.k = Math.min(4, Math.max(MIN_ZOOM, (pinch.baseK * dist) / pinch.dist))
    cam.x = mx - pinch.worldX * cam.k
    cam.y = my - pinch.worldY * cam.k
    schedulePaint()
    requestPublish()
    return true
  }

  function onPointerMove(e: React.PointerEvent<HTMLCanvasElement>) {
    const touch = e.pointerType === 'touch'
    if (touch) {
      if (touchesRef.current.has(e.pointerId)) {
        touchesRef.current.set(e.pointerId, { x: e.clientX, y: e.clientY })
      }
      if (pinchRef.current && updatePinch()) return
    }
    lastPointerTypeRef.current = e.pointerType || 'mouse'
    const d = dragRef.current
    if (d.mode === 'node' && d.id) {
      const sim = simRef.current
      const node = sim ? indexOf(sim).get(d.id) : undefined
      if (node && sim) {
        if (!d.moved && Math.hypot(e.clientX - d.sx, e.clientY - d.sy) < DRAG_THRESHOLD_PX) return
        const cam = camRef.current
        node.x = d.cx + (e.clientX - d.sx) / cam.k
        node.y = d.cy + (e.clientY - d.sy) / cam.k
        node.vx = 0
        node.vy = 0
        d.moved = true
        invalidateIndex()
        if (!motionRef.current || sim.mode !== 'force') schedulePaint()
      }
      return
    }
    if (d.mode === 'pan') {
      if (!d.moved && Math.hypot(e.clientX - d.sx, e.clientY - d.sy) < DRAG_THRESHOLD_PX) return
      d.moved = true
      camRef.current.x = d.cx + (e.clientX - d.sx)
      camRef.current.y = d.cy + (e.clientY - d.sy)
      schedulePaint()
      requestPublish()
      return
    }
    if (!stateRef.current.hoverPreview) return
    hoverMoveRef.current?.move(e.clientX, e.clientY)
  }

  useEffect(() => {
    if (hoverPreview) return
    hoverMoveRef.current?.cancel()
    if (hoverRef.current !== null) {
      hoverRef.current = null
      setHovered(null)
      paintOnce()
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [hoverPreview])

  function applyHover(clientX: number, clientY: number) {
    if (!stateRef.current.hoverPreview) return
    const pick = pickAt(clientX, clientY)
    const id = pick.node?.id ?? pick.edge?.id ?? null
    if (id === hoverRef.current) return
    hoverRef.current = id
    setHovered(id)
    paintOnce()
  }

  function onPointerUp(e: React.PointerEvent<HTMLCanvasElement>) {
    const touch = e.pointerType === 'touch'
    if (touch) {
      touchesRef.current.delete(e.pointerId)
      if (pinchRef.current) {
        pinchRef.current = null
        saveCamera()
        requestPublish()
        const rest = touchesRef.current.values().next().value
        if (rest) {
          dragRef.current = {
            mode: 'pan',
            sx: rest.x,
            sy: rest.y,
            cx: camRef.current.x,
            cy: camRef.current.y,
            moved: true,
          }
          return
        }
      }
      if (touchesRef.current.size > 0) return
    }
    const d = dragRef.current
    dragRef.current = NO_DRAG
    if (d.mode === 'pan' && d.moved) {
      saveCamera()
      requestPublish()
    }
    if (d.mode === 'pan' && !d.moved) {
      if (d.edge) {
        if (modelRef.current.edgesById.has(d.edge)) onSelect(d.edge === stateRef.current.selected ? null : d.edge)
      } else if (!d.inert && !edgeAt(e.clientX, e.clientY)) onSelect(null)
    }
    if (d.mode === 'node' && d.id && !d.moved) {
      onSelect(d.id === stateRef.current.selected ? null : d.id)
    }
    if (d.mode === 'node' && d.id && d.moved) {
      const sim = simRef.current
      const node = sim ? indexOf(sim).get(d.id) : undefined
      if (sim && node && sim.mode !== 'force') {
        sim.holdAt(d.id, node.x, node.y)
        manualPositions.current.set(d.id, { x: node.x, y: node.y })
      }
    }
    paintOnce()
  }

  function onPointerCancel(e: React.PointerEvent<HTMLCanvasElement>) {
    if (e.pointerType === 'touch') {
      touchesRef.current.delete(e.pointerId)
      if (pinchRef.current && touchesRef.current.size < 2) {
        pinchRef.current = null
        saveCamera()
        requestPublish()
      }
    }
    const drag = dragRef.current
    const sim = simRef.current
    if (drag.mode === 'node' && drag.id && drag.moved && sim && sim.mode !== 'force') {
      sim.holdAt(drag.id, drag.cx, drag.cy)
      invalidateIndex()
    }
    dragRef.current = NO_DRAG
    paintOnce()
  }

  function onPointerLeave(e: React.PointerEvent<HTMLCanvasElement>) {
    if (e.pointerType === 'touch') {
      touchesRef.current.delete(e.pointerId)
      if (touchesRef.current.size < 2) pinchRef.current = null
      return
    }
    hoverMoveRef.current?.cancel()
    if (hoverRef.current !== null) {
      hoverRef.current = null
      setHovered(null)
      paintOnce()
    }
  }

  function keyboardOrder(sim: ForceSim): GraphNode[] {
    const cached = keyboardOrderRef.current
    if (cached.sim !== sim) {
      const nodes = sim.nodes
        .filter((n) => n.type !== 'ghost')
        .sort((a, b) => {
          if (a.depth !== b.depth) return a.depth - b.depth
          if (a.y !== b.y) return a.y - b.y
          if (a.x !== b.x) return a.x - b.x
          return a.id < b.id ? -1 : a.id > b.id ? 1 : 0
        })
      keyboardOrderRef.current = { sim, nodes }
    }
    const { timeGate: gate } = stateRef.current
    const nodes = keyboardOrderRef.current.nodes
    return gate ? nodes.filter((node) => isRevealed(gate, node.id)) : nodes
  }

  function announceKeyboardFocus(id: string | null, order?: GraphNode[]) {
    const region = liveRef.current
    if (!region) return
    const sim = simRef.current
    const node = id && sim ? indexOf(sim).get(id) : undefined
    if (!node) {
      region.textContent = ''
      return
    }
    if (order) {
      const { w, h } = sizeRef.current
      const { leftInset, rightInset, bottomInset } = stateRef.current
      const current = camRef.current
      const x = current.x + node.x * current.k
      const y = current.y + node.y * current.k
      if (x < leftInset + 24 || x > w - rightInset - 24 || y < 64 || y > h - bottomInset - 24) {
        current.x = (w + leftInset - rightInset) / 2 - node.x * current.k
        current.y = (h - bottomInset + 48) / 2 - node.y * current.k
        saveCameraSoon()
        requestPublish()
      }
    }
    const at = order ? order.findIndex((n) => n.id === id) + 1 : 0
    const where = order && at > 0 ? `第 ${at}/${order.length} 个` : ''
    region.textContent = `键盘定位${where}：${node.label || '（无标题）'}。Enter ${
      stateRef.current.selected === node.id ? '收起' : '打开'
    }，Escape 清除选择。`
  }

  function onKeyDown(e: React.KeyboardEvent<HTMLCanvasElement>) {
    const sim = simRef.current
    if (!sim) return
    if (e.key === 'Escape') {
      const hadRing = keyboardFocusRef.current !== null
      keyboardFocusRef.current = null
      onSelect(null)
      if (hadRing) announceKeyboardFocus(null)
      paintOnce()
      e.preventDefault()
      return
    }
    if (e.key === 'Enter') {
      const id = keyboardFocusRef.current
      if (!id || !indexOf(sim).has(id) || !isRevealed(stateRef.current.timeGate, id)) return
      e.preventDefault()
      onSelect(id === stateRef.current.selected ? null : id)
      announceKeyboardFocus(id, keyboardOrder(sim))
      return
    }
    if (e.key === 'Home' || e.key === 'End') {
      e.preventDefault()
      const order = keyboardOrder(sim)
      if (order.length === 0) return
      keyboardFocusRef.current = (e.key === 'Home' ? order[0] : order[order.length - 1]).id
      announceKeyboardFocus(keyboardFocusRef.current, order)
      paintOnce()
      return
    }
    const forward = e.key === 'ArrowRight' || e.key === 'ArrowDown'
    const backward = e.key === 'ArrowLeft' || e.key === 'ArrowUp'
    if (!forward && !backward) return
    e.preventDefault()
    const order = keyboardOrder(sim)
    if (order.length === 0) return
    const current = keyboardFocusRef.current
    const at = current ? order.findIndex((n) => n.id === current) : -1
    let next = at < 0 ? 0 : at + (forward ? 1 : -1)
    if (next < 0) next = 0
    if (next >= order.length) next = order.length - 1
    keyboardFocusRef.current = order[next].id
    announceKeyboardFocus(keyboardFocusRef.current, order)
    paintOnce()
  }

  function onBlur() {
    if (keyboardFocusRef.current === null) return
    keyboardFocusRef.current = null
    announceKeyboardFocus(null)
    paintOnce()
  }

  const selectedNode = selected ? model.byId.get(selected) : null
  const selectedEdge = !selectedNode && selected ? model.edgesById?.get(selected) ?? null : null
  const selectedEdgeName = selectedEdge
    ? edgeKindLabel(selectedEdge.kind, selectedEdge) || selectedEdge.intent?.title || '连线'
    : ''
  const selectionText = selectedNode
    ? `当前选中：${selectedNode.label}。`
    : selectedEdge
      ? `当前选中关系：${selectedEdgeName}。`
      : '当前未选中节点。'
  const drawableEdges = model.edges.filter(e => !e.layoutOnly).length
  const ariaLabel = `${model.nodes.length} 个节点，${drawableEdges} 条边。${selectionText}`
  const helpID = useId()

  return (
    <div ref={wrapRef} className="relative h-full w-full">
      <p id={helpID} className="sr-only">
        图谱画布。方向键在节点间移动（Home / End 到首尾），Enter 打开或收起键盘定位的节点，Escape
        清除选择；滚轮缩放，拖拽平移，拖拽节点保留位置。等价的纯文本入口是工具栏的「节点列表」。
      </p>
      <div ref={liveRef} className="sr-only" aria-live="polite" aria-atomic="true" />
      <canvas
        ref={canvasRef}
        data-testid="graph-canvas"
        tabIndex={0}
        role="application"
        aria-roledescription="交互式图谱"
        aria-label={ariaLabel}
        aria-describedby={helpID}
        aria-keyshortcuts="ArrowUp ArrowDown ArrowLeft ArrowRight Home End Enter Escape"
        className="absolute inset-0 h-full w-full touch-none outline-none focus-visible:outline focus-visible:outline-2 focus-visible:outline-ring/70 focus-visible:outline-offset-2"
        onWheel={onWheel}
        onPointerDown={onPointerDown}
        onPointerMove={onPointerMove}
        onPointerUp={onPointerUp}
        onPointerCancel={onPointerCancel}
        onPointerLeave={onPointerLeave}
        onKeyDown={onKeyDown}
        onBlur={onBlur}
      />
    </div>
  )
})
