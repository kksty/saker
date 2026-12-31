import { useEffect, useMemo, useRef, useState } from 'react'
import { Maximize, Minus, Plus } from 'lucide-react'
import { isRevealed, type TimelineGate } from '@/graph/timeline'
import { runningEdge, type EdgeKind, type GraphEdge, type GraphModel, type GraphNode } from '@/graph/model'
import { DEFAULT_GRAPH_PALETTE, type GraphPalette } from '@/graph/palette'
import { edgeStyle, halfExtentX, nodeColor } from '@/graph/render'
import { radiusOf, type LayoutMode } from '@/graph/sim'
import { useHovered, useZoomPercent, useView, type GraphView } from '@/graph/view-store'
import { GraphResizeHandle, useGraphResize, type OverlaySize } from './GraphResize'

export const MINI_LONG = 168
export const MINI_MIN = 88
export const MINI_MAX_RATIO = 1 / 3
export const MINI_SIZE_KEY = 'saker.graph.minimapSize'
const PADDING = 7
const FRAME_INSET = 3
const CLICK_DELAY_MS = 250
const DRAG_THRESHOLD = 4
const PULSE_FRAME_MS = 33
const DENSE_NODES = 240
const MAX_VISIBLE_EDGES = 36
const FULL_VIEW = 0.97

const TAU = Math.PI * 2

interface WorldBounds {
  minX: number
  minY: number
  maxX: number
  maxY: number
}

export function clampMiniSize(size: OverlaySize, canvas: OverlaySize): OverlaySize {
  const maxW = Math.max(MINI_MIN, Math.floor(canvas.w * MINI_MAX_RATIO))
  const maxH = Math.max(MINI_MIN, Math.floor(canvas.h * MINI_MAX_RATIO))
  const fit = (value: number, max: number) =>
    Math.round(Math.min(max, Math.max(MINI_MIN, Number.isFinite(value) ? value : MINI_LONG)))
  return { w: fit(size.w, maxW), h: fit(size.h, maxH) }
}

interface MinimapTransform {
  scale: number
  offsetX: number
  offsetY: number
  toWorldX: (px: number) => number
  toWorldY: (py: number) => number
}

interface MiniEdge {
  source: GraphNode
  target: GraphNode
  color: string
  alpha: number
}

interface DrawScene {
  model: GraphModel
  layout: LayoutMode
  bounds: WorldBounds
  frame: WorldBounds
  viewport: { x0: number; y0: number; x1: number; y1: number }
  edges: MiniEdge[]
  dust: GraphNode[]
  marks: GraphNode[]
  active: GraphNode[]
  matched: GraphNode[]
  hovered: string | null
  coverage: number
  dense: boolean
  live: boolean
  motion: boolean
}

function worldBounds(model: GraphModel, layout: LayoutMode): WorldBounds | null {
  if (model.nodes.length === 0) return null
  let minX = Infinity
  let minY = Infinity
  let maxX = -Infinity
  let maxY = -Infinity
  for (const n of model.nodes) {
    const halfW = halfExtentX(n, layout === 'layered')
    const round = n.type === 'fact' || n.type === 'ghost' || (n.type === 'step' && layout !== 'layered')
    const halfH = round ? radiusOf(n) : Math.max(n.h, 8)
    minX = Math.min(minX, n.x - halfW)
    minY = Math.min(minY, n.y - halfH)
    maxX = Math.max(maxX, n.x + halfW)
    maxY = Math.max(maxY, n.y + halfH)
  }
  if (!(maxX > minX)) {
    minX -= 10
    maxX += 10
  }
  if (!(maxY > minY)) {
    minY -= 10
    maxY += 10
  }
  return { minX, minY, maxX, maxY }
}



function minimapTransform(bounds: WorldBounds, width: number, height: number, pad: number): MinimapTransform {
  const spanX = bounds.maxX - bounds.minX
  const spanY = bounds.maxY - bounds.minY
  const innerW = Math.max(width - pad * 2, 1)
  const innerH = Math.max(height - pad * 2, 1)
  const scale = Math.min(innerW / spanX, innerH / spanY)
  const offsetX = pad + (innerW - spanX * scale) / 2
  const offsetY = pad + (innerH - spanY * scale) / 2
  return {
    scale,
    offsetX,
    offsetY,
    toWorldX: (px) => bounds.minX + (px - offsetX) / scale,
    toWorldY: (py) => bounds.minY + (py - offsetY) / scale,
  }
}

function clampToBounds(value: number, min: number, max: number): number {
  if (value < min) return min
  if (value > max) return max
  return value
}

function edgeAlpha(kind: EdgeKind): number {
  switch (kind) {
    case 'brief':
    case 'supports':
      return 0.5
    case 'premise':
    case 'reference':
    case 'pin':
      return 0.4
    case 'host':
      return 0.3
    default:
      return 0.24
  }
}

function viewportOf(view: GraphView): DrawScene['viewport'] | null {
  const { camera, width, height } = view
  if (width <= 0 || height <= 0 || !(camera.k > 0)) return null
  return {
    x0: -camera.x / camera.k,
    y0: -camera.y / camera.k,
    x1: (width - camera.x) / camera.k,
    y1: (height - camera.y) / camera.k,
  }
}

export function GraphMinimap({
  hideEdges = false,
  edgeVisible,
  model,
  layout = 'force',
  onCenter,
  onFit,
  onZoom,
  onReset,
  live = false,
  matches = null,
  timeGate,
  defaultSide = MINI_LONG,
  palette = DEFAULT_GRAPH_PALETTE,
}: {
  model: GraphModel
  hideEdges?: boolean
  edgeVisible?: (edge: GraphEdge) => boolean
  layout?: LayoutMode
  onCenter: (worldX: number, worldY: number) => void
  onFit: () => void
  onZoom?: (factor: number) => void
  onReset?: () => void
  live?: boolean
  matches?: ReadonlySet<string> | null
  timeGate?: TimelineGate | null
  defaultSide?: number
  palette?: GraphPalette
}) {
  const view = useView()
  const zoom = useZoomPercent()
  const hovered = useHovered()
  const canvasRef = useRef<HTMLCanvasElement | null>(null)
  const dragging = useRef(false)
  const moved = useRef(false)
  const downAt = useRef({ x: 0, y: 0 })
  const clickTimer = useRef<ReturnType<typeof setTimeout> | null>(null)

  const [motion, setMotion] = useState(true)

  const bounds = useMemo(() => worldBounds(model, layout), [model, layout, view.layoutRevision])
  const clamp = (size: OverlaySize) => clampMiniSize(size, { w: view.width, h: view.height })
  const tall = bounds && bounds.maxY - bounds.minY > bounds.maxX - bounds.minX
  const preferred = {
    w: defaultSide,
    h: layout === 'layered' && !tall ? Math.round(defaultSide * 0.62) : defaultSide,
  }
  const resize = useGraphResize(MINI_SIZE_KEY, 'top-left',
    (saved) => clamp(saved ?? preferred), clamp)
  const size = clamp(resize.size ?? preferred)
  const dense = model.nodes.length > DENSE_NODES
  const viewport = useMemo(() => viewportOf(view), [view])

  const edges = useMemo(() => {
    const visible = model.edges.filter((e) => !e.layoutOnly && (!hideEdges || runningEdge(e)))
    const crowded = dense || visible.length > MAX_VISIBLE_EDGES
    const candidates = !crowded || hideEdges ? visible : layout === 'layered'
      ? visible.filter((e) => e.kind === 'brief' || e.kind === 'goal' || e.kind === 'supports')
      : []
    if (candidates.length > MAX_VISIBLE_EDGES) return []
    const list: MiniEdge[] = []
    for (const e of candidates) {
      if (edgeVisible && !edgeVisible(e)) continue
      const s = model.byId.get(e.source)
      const t = model.byId.get(e.target)
      if (!s || !t) continue
      list.push({
        source: s,
        target: t,
        color: edgeStyle(e, palette).color,
        alpha: runningEdge(e) ? 0.95 : edgeAlpha(e.kind),
      })
    }
    return list
  }, [model, dense, layout, palette, hideEdges, edgeVisible])

  const { dust, marks } = useMemo(() => {
    const dustNodes: GraphNode[] = []
    const markNodes: GraphNode[] = []
    for (const n of model.nodes) {
      if (n.type === 'fact' || n.type === 'ghost' || n.type === 'boundary') dustNodes.push(n)
      else markNodes.push(n)
    }
    return { dust: dustNodes, marks: markNodes }
  }, [model])

  const active = useMemo(
    () => marks.filter((n) => n.type === 'step' && n.status === 'running' && isRevealed(timeGate, n.id)),
    [marks, timeGate],
  )
  const matched = useMemo(
    () => (matches ? model.nodes.filter((n) => matches.has(n.id)) : []),
    [model, matches],
  )

  const coverage = useMemo(() => {
    if (!bounds || !viewport) return 0
    const ix = Math.max(
      0,
      Math.min(viewport.x1, bounds.maxX) - Math.max(viewport.x0, bounds.minX),
    )
    const iy = Math.max(
      0,
      Math.min(viewport.y1, bounds.maxY) - Math.max(viewport.y0, bounds.minY),
    )
    const spanX = bounds.maxX - bounds.minX
    const spanY = bounds.maxY - bounds.minY
    if (!(spanX > 0) || !(spanY > 0)) return 0
    return Math.min(1, (ix * iy) / (spanX * spanY))
  }, [bounds, viewport])
  const coveragePct = coverage > 0 ? Math.max(1, Math.round(coverage * 100)) : 0

  const scene: DrawScene | null =
    bounds && viewport
      ? {
          model, layout, bounds, viewport, edges, dust, marks, active, matched, hovered, coverage, dense, live, motion,
          frame: bounds,
        }
      : null
  const sceneRef = useRef<DrawScene | null>(null)
  sceneRef.current = scene

  const layerKey = useMemo(() => ({}), [bounds, edges, dust, marks, palette, layout, timeGate, timeGate?.cursor, size.w, size.h])
  const base = useRef<{ key: object; dpr: number; canvas: HTMLCanvasElement } | null>(null)
  const draw = (now: number) => {
    const canvas = canvasRef.current
    const current = sceneRef.current
    if (!canvas || !current) return
    const dpr = typeof window !== 'undefined' && window.devicePixelRatio > 0 ? window.devicePixelRatio : 1
    const pixelW = Math.round(size.w * dpr)
    const pixelH = Math.round(size.h * dpr)
    if (canvas.width !== pixelW) canvas.width = pixelW
    if (canvas.height !== pixelH) canvas.height = pixelH
    const ctx = canvas.getContext('2d')
    if (!ctx) return
    ctx.setTransform(dpr, 0, 0, dpr, 0, 0)
    ctx.clearRect(0, 0, size.w, size.h)

    const map = minimapTransform(current.frame, size.w, size.h, PADDING)
    const xOf = (x: number) => map.offsetX + (x - current.frame.minX) * map.scale
    const yOf = (y: number) => map.offsetY + (y - current.frame.minY) * map.scale
    ctx.lineCap = 'round'
    ctx.lineJoin = 'round'

    const drawBase = (ctx: CanvasRenderingContext2D) => {
      ctx.lineWidth = 1.1
      for (const e of current.edges) {
        if (!isRevealed(timeGate, e.source.id) || !isRevealed(timeGate, e.target.id)) continue
        ctx.globalAlpha = e.alpha * 0.9
        ctx.strokeStyle = e.color
        ctx.beginPath()
        ctx.moveTo(xOf(e.source.x), yOf(e.source.y))
        ctx.lineTo(xOf(e.target.x), yOf(e.target.y))
        ctx.stroke()
      }

      if (current.dense) {
        ctx.globalAlpha = 0.42
        ctx.fillStyle = palette.colors.ink3
        for (const n of current.dust) {
          if (!isRevealed(timeGate, n.id)) continue
          ctx.fillRect(xOf(n.x) - 0.7, yOf(n.y) - 0.7, 1.4, 1.4)
        }
      } else {
        for (const n of current.dust) {
          if (!isRevealed(timeGate, n.id)) continue
          ctx.globalAlpha = n.type === 'ghost' ? 0.6 : 0.9
          ctx.fillStyle = nodeColor(n, palette)
          ctx.fillRect(xOf(n.x) - 1.5, yOf(n.y) - 1.5, 3, 3)
        }
      }

      for (const n of current.marks) {
        if (!isRevealed(timeGate, n.id)) continue
        const x = xOf(n.x)
        const y = yOf(n.y)
        const quiet = n.status === 'done' || n.status === 'parked'
        ctx.globalAlpha = quiet && current.dense ? 0.55 : 0.96
        ctx.fillStyle = nodeColor(n, palette)
        if (n.type !== 'step' || current.layout === 'layered') {
          const halfWidth = n.type === 'project' ? 3.4 : n.type === 'goal' ? 4.1 : 3.7
          const halfHeight = n.type === 'step' && quiet ? 1.15 : 1.75
          ctx.fillRect(x - halfWidth, y - halfHeight, halfWidth * 2, halfHeight * 2)
          continue
        }
        const r = quiet ? 2 : 2.8
        ctx.beginPath()
        ctx.moveTo(x, y - r)
        ctx.lineTo(x + r, y)
        ctx.lineTo(x, y + r)
        ctx.lineTo(x - r, y)
        ctx.closePath()
        ctx.fill()
      }
    }
    if (current.dense && canvas.ownerDocument) {
      let cached = base.current
      if (!cached || cached.key !== layerKey || cached.dpr !== dpr) {
        const layer = cached?.canvas ?? canvas.ownerDocument.createElement('canvas')
        layer.width = pixelW
        layer.height = pixelH
        const context = layer.getContext('2d')
        if (context) {
          context.setTransform(dpr, 0, 0, dpr, 0, 0)
          drawBase(context)
          cached = { key: layerKey, dpr, canvas: layer }
        } else {
          cached = null
        }
        base.current = cached
      }
      if (cached) ctx.drawImage(cached.canvas, 0, 0, pixelW / dpr, pixelH / dpr)
      else drawBase(ctx)
    } else {
      drawBase(ctx)
    }
    ctx.globalAlpha = 1

    if (current.viewport && current.coverage < FULL_VIEW) {
      const vx = current.viewport
      const rawX = xOf(vx.x0)
      const rawY = yOf(vx.y0)
      const rawW = (vx.x1 - vx.x0) * map.scale
      const rawH = (vx.y1 - vx.y0) * map.scale
      const rx = Math.max(FRAME_INSET, rawX)
      const ry = Math.max(FRAME_INSET, rawY)
      const right = Math.min(size.w - FRAME_INSET, rawX + rawW)
      const bottom = Math.min(size.h - FRAME_INSET, rawY + rawH)
      const rw = right - rx
      const rh = bottom - ry
      const visible = rw > 0 && rh > 0
      const clipped = rx > rawX || ry > rawY || right < rawX + rawW || bottom < rawY + rawH
      ctx.save()
      ctx.beginPath()
      ctx.rect(0, 0, size.w, size.h)
      if (visible) ctx.rect(rx, ry, rw, rh)
      ctx.fillStyle = palette.minimapDim
      ctx.fill('evenodd')
      ctx.restore()
      if (visible) {
        ctx.globalAlpha = 1
        ctx.fillStyle = palette.band
        ctx.fillRect(rx, ry, rw, rh)
        if (clipped) ctx.setLineDash([3, 3])
        ctx.lineWidth = 2.4
        ctx.strokeStyle = palette.colors.background
        ctx.strokeRect(rx, ry, rw, rh)
        ctx.lineWidth = 1
        ctx.strokeStyle = palette.rings.selection
        ctx.strokeRect(rx, ry, rw, rh)
        ctx.setLineDash([])
      }
    }

    if (current.matched.length > 0) {
      ctx.lineWidth = 1
      ctx.strokeStyle = palette.rings.match
      for (const n of current.matched) {
        if (!isRevealed(timeGate, n.id)) continue
        ctx.beginPath()
        ctx.arc(xOf(n.x), yOf(n.y), 3.2, 0, TAU)
        ctx.stroke()
      }
    }
    if (current.hovered) {
      const n = current.model.byId.get(current.hovered)
      if (n && isRevealed(timeGate, n.id)) {
        ctx.lineWidth = 1.2
        ctx.strokeStyle = palette.rings.selection
        ctx.beginPath()
        ctx.arc(xOf(n.x), yOf(n.y), 4, 0, TAU)
        ctx.stroke()
      }
    }
    if (current.live) {
      for (const n of current.active) {
        if (!isRevealed(timeGate, n.id)) continue
        const pulse = current.motion ? (Math.sin(now / 520) + 1) / 2 : 0.55
        const color = nodeColor(n, palette)
        ctx.globalAlpha = 0.28 + pulse * 0.45
        ctx.lineWidth = 1.2
        ctx.strokeStyle = color
        ctx.beginPath()
        ctx.arc(xOf(n.x), yOf(n.y), 3 + pulse * 2.4, 0, TAU)
        ctx.stroke()
        ctx.globalAlpha = 0.95
        ctx.fillStyle = color
        ctx.beginPath()
        ctx.arc(xOf(n.x), yOf(n.y), 1.6, 0, TAU)
        ctx.fill()
      }
      ctx.globalAlpha = 1
    }
  }
  const drawRef = useRef(draw)
  drawRef.current = draw

  useEffect(() => {
    drawRef.current(typeof performance !== 'undefined' ? performance.now() : 0)
  }, [layerKey, model, view, live, motion, hovered, matches, palette, timeGate])

  useEffect(() => {
    if (typeof window === 'undefined' || typeof window.matchMedia !== 'function') return
    const mq = window.matchMedia('(prefers-reduced-motion: reduce)')
    const sync = () => setMotion(!mq.matches)
    sync()
    mq.addEventListener('change', sync)
    return () => mq.removeEventListener('change', sync)
  }, [])

  useEffect(() => {
    if (!live || !motion || !active.length || typeof requestAnimationFrame !== 'function') return
    let raf = 0
    let last = 0
    const loop = (now: number) => {
      raf = requestAnimationFrame(loop)
      if (now - last < PULSE_FRAME_MS) return
      last = now
      drawRef.current(now)
    }
    raf = requestAnimationFrame(loop)
    return () => cancelAnimationFrame(raf)
  }, [live, motion, active.length])

  const cancelPendingClick = () => {
    if (clickTimer.current === null) return
    clearTimeout(clickTimer.current)
    clickTimer.current = null
  }

  useEffect(() => cancelPendingClick, [])

  if (!bounds || view.width <= 0 || view.height <= 0) return null

  const centerAt = (clientX: number, clientY: number) => {
    const canvas = canvasRef.current
    if (!canvas || !bounds) return
    const map = minimapTransform(bounds, size.w, size.h, PADDING)
    const rect = canvas.getBoundingClientRect()
    const px = ((clientX - rect.left) * size.w) / Math.max(rect.width, 1)
    const py = ((clientY - rect.top) * size.h) / Math.max(rect.height, 1)
    onCenter(
      clampToBounds(map.toWorldX(px), bounds.minX, bounds.maxX),
      clampToBounds(map.toWorldY(py), bounds.minY, bounds.maxY),
    )
  }

  return (
    <div
      className="relative overflow-hidden rounded-xl border border-hairline bg-card/95 shadow-lifted backdrop-blur"
      style={{ inlineSize: size.w + 2 }}
      title={layout === 'layered'
        ? '链图缩略：横条对应链图里的项目、目标和意图。点击定位，拖动移动视图，双击适配画布。'
        : layout === 'orbit' ? '星轨图缩略：从中心向外逐层展开。点击定位，拖动移动视图，双击适配画布。'
        : '力导向图缩略：小点是事实等节点，菱形是意图。点击定位，拖动移动视图，双击适配画布。'}
    >
      <div className="flex min-h-7 items-center justify-between gap-1 border-b border-hairline py-1 pl-6 pr-2">
        <span className="whitespace-nowrap text-caption font-medium text-ink-2">{size.w >= 128 ? '全图缩略' : '缩略图'}</span>
        {size.w >= 128 && (
          <span
            className="saker-nums whitespace-nowrap font-mono text-[11px] text-ink-3"
            title="当前视口覆盖图谱外接范围的面积比例"
          >
            视口 {coveragePct}%
          </span>
        )}
      </div>
      <canvas
        ref={canvasRef}
        data-testid="graph-minimap"
        aria-label="图谱缩略图：显示整张图的节点与当前视口；点击定位，拖动移动视图，双击回到整图居中"
        className="block touch-none cursor-crosshair active:cursor-grabbing"
        style={{ width: size.w, height: size.h }}
        onPointerDown={(event) => {
          if (event.button != null && event.button !== 0) return
          event.preventDefault()
          cancelPendingClick()
          dragging.current = true
          moved.current = false
          downAt.current = { x: event.clientX, y: event.clientY }
          try {
            event.currentTarget.setPointerCapture(event.pointerId)
          } catch {
          }
        }}
        onPointerMove={(event) => {
          if (!dragging.current) return
          if (!moved.current) {
            const dx = event.clientX - downAt.current.x
            const dy = event.clientY - downAt.current.y
            if (Math.hypot(dx, dy) < DRAG_THRESHOLD) return
            moved.current = true
          }
          event.preventDefault()
          centerAt(event.clientX, event.clientY)
        }}
        onPointerUp={(event) => {
          if (!dragging.current) return
          dragging.current = false
          try {
            event.currentTarget.releasePointerCapture(event.pointerId)
          } catch {
          }
          if (moved.current) {
            moved.current = false
            return
          }
          const { clientX, clientY } = event
          clickTimer.current = setTimeout(() => {
            clickTimer.current = null
            centerAt(clientX, clientY)
          }, CLICK_DELAY_MS)
        }}
        onPointerCancel={() => {
          dragging.current = false
          moved.current = false
        }}
        onDoubleClick={(event) => {
          event.preventDefault()
          cancelPendingClick()
          onFit()
        }}
      />
      {onZoom && onReset && (
        <div role="group" aria-label="缩略图视图控制" className="flex flex-wrap items-center justify-evenly border-t border-hairline bg-card py-0.5 text-ink-2 [&>button]:grid [&>button]:h-6 [&>button]:min-w-6 [&>button]:place-items-center [&>button]:rounded-md [&>button:hover]:bg-surface-2 [&>button:hover]:text-primary">
          <button type="button" aria-label="缩小图谱" title="缩小" onClick={() => onZoom(1 / 1.25)}><Minus size={14} /></button>
          <button type="button" aria-label="恢复图谱原始比例" title="恢复 100%" className="saker-nums px-1 text-[11px] font-medium" onClick={onReset}>{zoom}%</button>
          <button type="button" aria-label="放大图谱" title="放大" onClick={() => onZoom(1.25)}><Plus size={14} /></button>
          <button type="button" aria-label="缩略图适配全图" title="适配全图" onClick={onFit}><Maximize size={13} /></button>
        </div>
      )}
      <GraphResizeHandle resize={resize} label="全图缩略" testId="graph-minimap-resize" />
    </div>
  )
}
