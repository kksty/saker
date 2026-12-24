// The OPS stage: the canvas under the top rail — converging threads, three goal
// hubs, and the spinning wheel of ledger records.
//
// Ported from the OPS theme of agent-display
// (https://github.com/cyberdaddyleo/agent-display, commit b2f6cec, function
// mountOps). MIT License (the v4.0 release; the same code at ff44824), Copyright (c) 2026 cyberdaddy.
//
// What changed: the wheel's blocks and the three hub labels carry ledger records
// and goals instead of generated snippets, and the rim's made-up byte labels are
// gone. The drawing — offscreen layers, per-frame visible sectors, the beam, the
// gears, the pulses, the label scramble and the glitch — is upstream's, in the
// upstream dark branch only.
import type { BandItem, HubGoal } from '../../data/adapt.ts'

const TAU = Math.PI * 2
const SPIN = 0.16
const GLYPH = '01#%&*+=/<>▚▞▙▟░▒'
const BA = [0.09, 0.17, 0.27, 0.4]
const LABEL_WIDTH = 200

interface Theme {
  bg: string
  panel: string
  band: string
  ink: string
  ink2: string
  mute: string
  line: string
  hi: string
  hot: string
  text: string
  dim: string
  cell: string
  font: string
}

interface Geometry {
  cx: number
  cy: number
  R1: number
  R2: number
  narrow: boolean
}

interface Curve {
  x1: number
  y1: number
  cx: number
  cy: number
  x2: number
  y2: number
}

interface Hub {
  x: number
  y: number
  curves: Curve[]
}

interface Pulse {
  q: Curve
  u: number
  v: number
}

interface Streak {
  th: number
  off: number
  f: number
  b: number
  hot: boolean
  d: { p: number; len: number; v: number }[]
}

interface Block {
  id: string
  lines: string[]
  h: number
  th: number
  target: number
  col: number
  ind: number
  seed: number
}

export interface StageModel {
  goals: (HubGoal | null)[]
  caption: string
  band: readonly BandItem[]
}

const wrapPI = (a: number) => ((a + Math.PI) % TAU + TAU) % TAU - Math.PI

function mulberry32(a: number): () => number {
  return function () {
    a |= 0
    a = (a + 0x6d2b79f5) | 0
    let t = Math.imul(a ^ (a >>> 15), 1 | a)
    t = (t + Math.imul(t ^ (t >>> 7), 61 | t)) ^ t
    return ((t ^ (t >>> 14)) >>> 0) / 4294967296
  }
}

function hashOf(id: string): number {
  let h = 2166136261
  for (const ch of id) h = Math.imul(h ^ ch.charCodeAt(0), 16777619)
  return h >>> 0
}

function quadPath(c: CanvasRenderingContext2D, q: Curve) {
  c.beginPath()
  c.moveTo(q.x1, q.y1)
  c.quadraticCurveTo(q.cx, q.cy, q.x2, q.y2)
  c.stroke()
}

function bez(q: Curve, u: number): [number, number] {
  const v = 1 - u
  return [v * v * q.x1 + 2 * v * u * q.cx + u * u * q.x2, v * v * q.y1 + 2 * v * u * q.cy + u * u * q.y2]
}

function rgba(hex: string, a: number): string {
  let h = hex.replace('#', '')
  if (h.length === 3) h = h.split('').map((c) => c + c).join('')
  const n = parseInt(h, 16)
  return `rgba(${(n >> 16) & 255},${(n >> 8) & 255},${n & 255},${a})`
}

function clip(c: CanvasRenderingContext2D, text: string, maxW: number): string {
  if (c.measureText(text).width <= maxW) return text
  const chars = Array.from(text)
  let lo = 0
  let hi = chars.length
  while (lo < hi) {
    const mid = (lo + hi + 1) >> 1
    if (c.measureText(chars.slice(0, mid).join('') + '…').width <= maxW) lo = mid
    else hi = mid - 1
  }
  return chars.slice(0, lo).join('') + '…'
}

export class OpsStage {
  private readonly canvas: HTMLCanvasElement
  private readonly ctx: CanvasRenderingContext2D
  private readonly T: Theme
  private readonly reduce: boolean

  private W = 1
  private H = 1
  private DPR = 1
  private G: Geometry | null = null
  private layThreads: HTMLCanvasElement | null = null
  private layRing: HTMLCanvasElement | null = null

  private hubs: Hub[] = []
  private goals: (string | null)[] = [null, null, null]
  private statements: (string | null)[] = [null, null, null]
  private labels: (string | null)[] = [null, null, null]
  private changedAt = [-10, -10, -10]
  private caption = ''
  private band: readonly BandItem[] = []

  private pulses: Pulse[] = []
  private blocks: Block[] = []
  private streaks: Streak[] = []
  private blockFS = 8
  private blockLH = 11

  private cols = new Map<string, number>()
  private angles = new Map<string, number>()

  private hover = -1
  private dirty = true
  private t = 0
  private nextGlitch = 6
  private glitchUntil = 0

  constructor(canvas: HTMLCanvasElement, root: HTMLElement) {
    this.canvas = canvas
    const ctx = canvas.getContext('2d')
    if (!ctx) throw new Error('这台设备的浏览器无法在 canvas 上绘制 2D 图形')
    this.ctx = ctx
    const cs = getComputedStyle(root)
    const v = (name: string) => cs.getPropertyValue(name).trim()
    this.T = {
      bg: v('--bg'),
      panel: v('--panel'),
      band: v('--band'),
      ink: v('--ink'),
      ink2: v('--ink2'),
      mute: v('--mute'),
      line: v('--c-line'),
      hi: v('--c-hi'),
      hot: v('--c-hot'),
      text: v('--c-text'),
      dim: v('--c-dim'),
      cell: v('--ink2'),
      font: v('--font'),
    }
    this.reduce = matchMedia('(prefers-reduced-motion: reduce)').matches
  }

  setModel(model: StageModel) {
    model.goals.forEach((goal, i) => {
      const id = goal?.id ?? null
      const statement = goal?.statement ?? null
      const switched = this.goals[i] !== id
      if (!switched && this.statements[i] === statement) return
      this.goals[i] = id
      this.statements[i] = statement
      if (!switched) return
      this.changedAt[i] = this.t
      const hub = this.hubs[i]
      if (id && hub && this.pulses.length) {
        for (let k = 0; k < 10; k++) {
          this.pulses[(Math.random() * this.pulses.length) | 0] = {
            q: hub.curves[(Math.random() * hub.curves.length) | 0],
            u: Math.random() * 0.3,
            v: 0.5 + Math.random() * 0.45,
          }
        }
      }
    })
    this.caption = model.caption
    this.band = model.band
    this.fitLabels()
    this.buildBlocks()
  }

  goalAt(hub: number): HubGoal | null {
    const id = this.goals[hub]
    return id === null ? null : { id, statement: this.statements[hub] ?? '' }
  }

  get captionText(): string {
    return this.caption
  }

  setHover(hub: number) {
    this.hover = hub
  }

  hubPoint(hub: number): { x: number; y: number } {
    const h = this.hubs[hub]
    return h ? { x: h.x, y: h.y } : { x: 0, y: 0 }
  }

  get size(): { w: number; h: number } {
    return { w: this.W, h: this.H }
  }

  hubAt(x: number, y: number): number {
    let hit = -1
    this.hubs.forEach((hub, i) => {
      if (Math.hypot(x - (hub.x - 6), y - hub.y) < 34) hit = i
    })
    return hit
  }

  markDirty() {
    this.dirty = true
  }

  private spread(): string[][] {
    const narrow = this.G?.narrow ?? false
    const live = new Set(this.band.map((item) => item.id))
    for (const id of this.cols.keys()) {
      if (!live.has(id)) {
        this.cols.delete(id)
        this.angles.delete(id)
      }
    }
    const count = [0, 0]
    for (const col of this.cols.values()) count[col]++
    for (const item of this.band) {
      if (this.cols.has(item.id)) continue
      const col = narrow ? 0 : count[0] <= count[1] ? 0 : 1
      this.cols.set(item.id, col)
      count[col]++
    }
    const per: string[][] = [[], []]
    for (const item of this.band) per[this.cols.get(item.id)!].push(item.id)
    return per
  }

  private fitLabels() {
    const c = this.ctx
    c.font = `700 ${this.G?.narrow ? 6.5 : 9}px ${this.T.font}`
    const maxW = this.G?.narrow ? LABEL_WIDTH * 0.75 : LABEL_WIDTH
    this.labels = this.statements.map((text) => (text ? clip(c, text, maxW) : null))
  }

  private buildBlocks() {
    const G = this.G
    this.blocks = []
    if (!G) return
    this.blockFS = G.narrow ? 5.8 : 8.8
    this.blockLH = this.blockFS * 1.34
    const c = this.ctx
    c.font = `500 ${this.blockFS}px ${this.T.font}`
    const band = G.R2 - G.R1
    const per = this.spread()
    const pitch = TAU / Math.max(1, G.narrow ? per[0].length : Math.max(per[0].length, per[1].length))
    const col = new Map(per.flatMap((ids, i) => ids.map((id) => [id, i] as const)))
    const target = new Map(per.flatMap((ids, i) => ids.map((id, j) => [id, (j + (i ? 0.5 : 0)) * pitch] as const)))
    for (const item of this.band) {
      const at = col.get(item.id)
      if (at === undefined) continue
      const seed = hashOf(item.id)
      const ind = (seed % 1000) / 1000
      const x0 = G.R1 + 14 + (at ? band * 0.5 : 0) + ind * band * 0.04
      const maxW = at || G.narrow ? Math.max(12, G.R2 - (G.narrow ? 34 : 54) - x0) : band * 0.45
      const goal = target.get(item.id)!
      this.blocks.push({
        id: item.id,
        lines: [clip(c, item.category, maxW), clip(c, item.title, maxW)],
        h: 2 * this.blockLH + 4,
        th: this.angles.get(item.id) ?? goal,
        target: goal,
        col: at,
        ind,
        seed: seed % 100000,
      })
    }
  }

  private layer(): [HTMLCanvasElement, CanvasRenderingContext2D] {
    const cv = document.createElement('canvas')
    cv.width = Math.round(this.W * this.DPR)
    cv.height = Math.round(this.H * this.DPR)
    const c = cv.getContext('2d')
    if (!c) throw new Error('这台设备的浏览器无法在 canvas 上绘制 2D 图形')
    c.setTransform(this.DPR, 0, 0, this.DPR, 0, 0)
    return [cv, c]
  }

  private bloom(cv: HTMLCanvasElement, c: CanvasRenderingContext2D, amount: number) {
    if (typeof c.filter !== 'string') return
    const g = document.createElement('canvas')
    g.width = cv.width
    g.height = cv.height
    const gc = g.getContext('2d')
    if (!gc) return
    gc.filter = `blur(${3 * this.DPR}px)`
    gc.drawImage(cv, 0, 0)
    c.save()
    c.setTransform(1, 0, 0, 1, 0, 0)
    c.globalCompositeOperation = 'lighter'
    c.globalAlpha = amount
    c.drawImage(g, 0, 0)
    c.restore()
  }

  private layout() {
    const r = this.canvas.getBoundingClientRect()
    this.DPR = Math.min(window.devicePixelRatio || 1, 2)
    this.W = Math.max(1, r.width)
    this.H = Math.max(1, r.height)
    this.canvas.width = Math.round(this.W * this.DPR)
    this.canvas.height = Math.round(this.H * this.DPR)
    const narrow = this.W < 700
    const R1 = narrow ? Math.max(this.H * 0.8, this.W * 0.85) : Math.max(this.H * 0.72, this.W * 0.24)
    const cx = this.W * (narrow ? 0.36 : 0.4) - R1
    const wasNarrow = this.G?.narrow
    this.G = { cx, cy: this.H * 0.5 + (narrow ? 70 : 22), R1, R2: R1 + this.W * (narrow ? 0.26 : 0.22), narrow }
    if (wasNarrow !== narrow) {
      this.cols.clear()
    }
    this.buildStreaks()
    this.buildThreads()
    this.buildRing()
    this.fitLabels()
    this.buildBlocks()
  }

  private ax(R: number, y: number): number {
    const G = this.G!
    return G.cx + Math.sqrt(Math.max(0, R * R - (y - G.cy) * (y - G.cy)))
  }

  private visAng(R: number, pad: number): number {
    return Math.asin(Math.min(1, (Math.max(this.G!.cy, this.H - this.G!.cy) + pad) / R))
  }

  private buildStreaks() {
    const G = this.G!
    const rr = mulberry32(5)
    const thVis = this.visAng(G.R2, 30)
    const density = (G.narrow ? 420 : 1100) / (2 * thVis)
    const streaks: Streak[] = []
    const mk = (th: number, Lc: number, hot: boolean) => {
      const s: Streak = { th: ((th % TAU) + TAU) % TAU, off: 20 + rr() * 4, f: Lc * (0.7 + rr() * 0.42), b: (rr() * 4) | 0, hot, d: [] }
      const nd = rr() < 0.42 ? 1 + ((rr() * 2) | 0) : 0
      for (let i = 0; i < nd; i++) s.d.push({ p: rr() * 0.92, len: 4 + rr() * 34, v: 0 })
      if (rr() < 0.3) s.d.push({ p: rr(), len: 5 + rr() * 20, v: 0.05 + rr() * 0.22 })
      streaks.push(s)
    }
    let a = 0
    while (a < TAU) {
      const spread = 0.008 + rr() * 0.045
      const n = Math.round(spread * 2 * density * (0.6 + rr() * 0.9))
      const Lc = 0.28 + rr() * 0.72
      const hot = rr() < 0.14
      for (let j = 0; j < n; j++) mk(a + (rr() * 2 - 1) * spread, Lc, hot)
      a += spread * 2 + rr() * 0.05
    }
    const nl = Math.round(density * 0.25 * TAU)
    for (let j = 0; j < nl; j++) mk(rr() * TAU, 0.15 + rr() * 0.85, false)
    this.streaks = streaks
  }

  private buildThreads() {
    const [cv, c] = this.layer()
    const rr = mulberry32(99)
    const { cx, cy, R1, narrow } = this.G!
    const k = narrow ? 0.5 : 1
    const A = 1.3
    const T = this.T
    const inner = (y: number) => this.ax(R1, y)
    const rp = (padR = 8): [number, number] => {
      const y = rr() * this.H
      return [rr() * Math.max(10, inner(y) - padR), y]
    }
    c.save()
    c.beginPath()
    c.arc(cx, cy, R1 - 1, 0, TAU)
    c.clip()
    c.lineCap = 'round'
    c.strokeStyle = T.line
    for (let i = 0; i < Math.round(360 * k); i++) {
      const [x1, y1] = rp()
      const [x2, y2] = rp()
      c.globalAlpha = Math.min(1, (0.05 + rr() * 0.2) * A)
      c.lineWidth = 0.45 + rr() * 0.5
      c.beginPath()
      c.moveTo(x1, y1)
      c.quadraticCurveTo((x1 + x2) / 2 + (rr() - 0.5) * 90, (y1 + y2) / 2 + (rr() - 0.5) * 90, x2, y2)
      c.stroke()
    }
    for (let i = 0; i < Math.round(22 * k); i++) {
      const rad = 200 + rr() * 900
      const a0 = rr() * TAU
      c.globalAlpha = (0.08 + rr() * 0.16) * A
      c.lineWidth = 0.6
      c.beginPath()
      c.arc(rr() * this.W * 0.4 - rad * 0.3, rr() * this.H, rad, a0, a0 + 0.3 + rr() * 0.8)
      c.stroke()
    }
    const hubs: Hub[] = []
    ;(narrow ? [-0.2, 0.07, 0.3] : [-0.33, 0.01, 0.34]).forEach((off) => {
      const y = cy + this.H * off
      const x = inner(y) - 3
      const hub: Hub = { x, y, curves: [] }
      const n = Math.round((narrow ? 40 : 80) + rr() * 30)
      for (let i = 0; i < n; i++) {
        const sy = y + (rr() - 0.5) * this.H * 1.1
        const sx = rr() * Math.max(20, x - 60)
        const q: Curve = {
          x1: sx,
          y1: sy,
          cx: x - (x - sx) * (0.18 + rr() * 0.25),
          cy: y + (sy - y) * (0.02 + rr() * 0.18),
          x2: x,
          y2: y + (rr() - 0.5) * 3,
        }
        hub.curves.push(q)
        c.strokeStyle = rr() < 0.22 ? T.hi : T.line
        c.globalAlpha = Math.min(1, (0.14 + rr() * 0.5) * A)
        c.lineWidth = 0.45 + rr() * 0.7
        quadPath(c, q)
      }
      c.strokeStyle = T.hi
      c.globalAlpha = 1
      c.lineWidth = 3.2
      c.beginPath()
      c.moveTo(x - 16, y)
      c.lineTo(x + 1, y)
      c.stroke()
      hubs.push(hub)
    })
    c.strokeStyle = T.line
    c.fillStyle = T.line
    c.lineWidth = 0.8
    for (let i = 0; i < Math.round(28 * k); i++) {
      const [x, y] = rp(20)
      const s = 3 + rr() * 3
      c.globalAlpha = 0.7 * A
      c.strokeRect(x - s / 2, y - s / 2, s, s)
    }
    for (let i = 0; i < Math.round(14 * k); i++) {
      const [x, y] = rp(20)
      c.globalAlpha = 0.6 * A
      c.beginPath()
      c.arc(x, y, 2.5 + rr() * 6, 0, TAU)
      c.stroke()
    }
    for (let i = 0; i < Math.round(16 * k); i++) {
      const [x, y] = rp(20)
      c.globalAlpha = 0.85
      c.beginPath()
      c.arc(x, y, 1.4 + rr() * 1.6, 0, TAU)
      c.fill()
    }
    c.lineWidth = 1.6
    for (let i = 0; i < Math.round(26 * k); i++) {
      const [x, y] = rp(20)
      const a = rr() * TAU
      const l = 5 + rr() * 9
      c.globalAlpha = 0.8
      c.beginPath()
      c.moveTo(x, y)
      c.lineTo(x + Math.cos(a) * l, y + Math.sin(a) * l)
      c.stroke()
    }
    {
      const [x, y] = rp(130)
      c.lineWidth = 0.9
      c.globalAlpha = 0.75
      for (let i = 0; i < 6; i++) {
        c.beginPath()
        c.arc(x + i * 15, y - i * 4, 3.2, 0, TAU)
        c.stroke()
      }
    }
    c.restore()
    c.globalAlpha = 1
    this.bloom(cv, c, 0.55)
    this.layThreads = cv
    this.hubs = hubs
    this.pulses = Array.from({ length: narrow ? 14 : 34 }, () => this.newPulse(true))
  }

  private newPulse(rand: boolean): Pulse {
    const h = this.hubs[(Math.random() * this.hubs.length) | 0]
    return {
      q: h.curves[(Math.random() * h.curves.length) | 0],
      u: rand ? Math.random() : 0,
      v: 0.16 + Math.random() * 0.34,
    }
  }

  private buildRing() {
    const [cv, c] = this.layer()
    const { cx, cy, R1, R2 } = this.G!
    const half = Math.PI / 2
    const T = this.T
    c.beginPath()
    c.arc(cx, cy, R2, 0, TAU)
    c.arc(cx, cy, R1, 0, TAU, true)
    c.fillStyle = T.band
    c.fill()
    c.strokeStyle = T.line
    c.globalAlpha = 0.18
    c.lineWidth = 5
    c.beginPath()
    c.arc(cx, cy, R2, -half, half)
    c.stroke()
    c.beginPath()
    c.arc(cx, cy, R1, -half, half)
    c.stroke()
    c.globalAlpha = 0.95
    c.lineWidth = 1.1
    c.beginPath()
    c.arc(cx, cy, R1, -half, half)
    c.stroke()
    c.beginPath()
    c.arc(cx, cy, R2, -half, half)
    c.stroke()
    c.globalAlpha = 0.3
    c.lineWidth = 0.7
    c.beginPath()
    c.arc(cx, cy, R2 - 7, -half, half)
    c.stroke()
    c.globalAlpha = 1
    this.layRing = cv
  }

  frame(dt: number) {
    if (this.dirty) {
      this.dirty = false
      this.layout()
    }
    if (!this.G || !this.layThreads || !this.layRing) return
    this.t += dt
    this.draw(this.t, dt)
  }

  private draw(t: number, dt: number) {
    const c = this.ctx
    const sc = this.canvas
    c.setTransform(1, 0, 0, 1, 0, 0)
    c.globalAlpha = 1
    c.globalCompositeOperation = 'source-over'
    c.fillStyle = this.T.bg
    c.fillRect(0, 0, sc.width, sc.height)
    c.drawImage(this.layThreads!, 0, 0)
    c.drawImage(this.layRing!, 0, 0)
    c.setTransform(this.DPR, 0, 0, this.DPR, 0, 0)
    this.drawWheelStreaks(c, t, dt)
    this.drawBeam(c, t)
    this.drawGears(c, t)
    this.drawWheelMarks(c, t)
    this.drawPulses(c, dt)
    this.drawBlocks(c, t, dt)
    this.drawHubMarks(c, t)
    this.drawHubLabels(c, t)
    if (!this.reduce && dt > 0) {
      if (t > this.nextGlitch) {
        this.glitchUntil = t + 0.1
        this.nextGlitch = t + 5 + Math.random() * 5
      }
      if (t < this.glitchUntil) {
        c.setTransform(1, 0, 0, 1, 0, 0)
        for (let k = 0; k < 3; k++) {
          const y = Math.random() * sc.height
          const h = (4 + Math.random() * 24) * this.DPR
          const dx = (Math.random() - 0.5) * 36 * this.DPR
          c.drawImage(sc, 0, y, sc.width, h, dx, y, sc.width, h)
        }
      }
    }
  }

  private drawBlocks(c: CanvasRenderingContext2D, t: number, dt: number) {
    const { cx, cy, R1, R2, narrow } = this.G!
    const rot = t * SPIN
    const band = R2 - R1
    const thVis = this.visAng(R1, 50)
    const T = this.T
    c.font = `500 ${this.blockFS}px ${T.font}`
    c.textBaseline = 'top'
    const glide = dt > 0 ? 1 - Math.exp(-dt * 8) : 0
    for (const b of this.blocks) {
      const off = wrapPI(b.target - b.th)
      if (off !== 0) b.th += off * glide
      const th = wrapPI(b.th + rot)
      if (th > thVis || th < -thVis) continue
      const x0 = R1 + 14 + (b.col ? band * 0.5 : 0) + b.ind * band * 0.04
      const maxW = b.col || narrow ? Math.max(12, R2 - (narrow ? 34 : 54) - x0) : band * 0.45
      const y = -b.h / 2
      c.save()
      c.translate(cx, cy)
      c.rotate(th)
      const hi = (Math.floor(t * 0.6) + b.seed) % 2
      for (let i = 0; i < b.lines.length; i++) {
        const ly = y + 2 + i * this.blockLH
        if (i === hi) {
          const tw = Math.min(maxW, c.measureText(b.lines[i]).width) + 4
          c.globalAlpha = 1
          c.fillStyle = T.text
          c.fillRect(x0 - 2, ly - 1, tw, this.blockLH)
          c.fillStyle = T.band
        } else {
          c.fillStyle = T.text
          c.globalAlpha = i === 0 ? 1 : 0.8
        }
        c.fillText(b.lines[i], x0, ly, maxW)
      }
      c.restore()
    }
    c.globalAlpha = 1
  }

  private drawWheelMarks(c: CanvasRenderingContext2D, t: number) {
    const { cx, cy, R1, R2 } = this.G!
    const rot = t * SPIN
    const p = new Path2D()
    const s1 = 6 / R1
    const t1 = this.visAng(R1, 12)
    for (let k = Math.ceil((-t1 - rot) / s1), e = Math.floor((t1 - rot) / s1); k <= e; k++) {
      const a = k * s1 + rot
      const l = k % 5 === 0 ? 9 : 4
      const ca = Math.cos(a)
      const sa = Math.sin(a)
      p.moveTo(cx + ca * (R1 + 2), cy + sa * (R1 + 2))
      p.lineTo(cx + ca * (R1 + 2 + l), cy + sa * (R1 + 2 + l))
    }
    c.strokeStyle = this.T.line
    c.globalAlpha = 0.7
    c.lineWidth = 0.8
    c.stroke(p)
    const q = new Path2D()
    const s2 = 3.2 / R2
    const t2 = this.visAng(R2, 12)
    for (let k = Math.ceil((-t2 - rot) / s2), e = Math.floor((t2 - rot) / s2); k <= e; k++) {
      const a = k * s2 + rot
      const l = k % 10 === 0 ? 8 : 3
      const ca = Math.cos(a)
      const sa = Math.sin(a)
      q.moveTo(cx + ca * (R2 - 1), cy + sa * (R2 - 1))
      q.lineTo(cx + ca * (R2 - 1 - l), cy + sa * (R2 - 1 - l))
    }
    c.globalAlpha = 0.55
    c.lineWidth = 0.7
    c.stroke(q)
    c.globalAlpha = 1
  }

  private drawWheelStreaks(c: CanvasRenderingContext2D, t: number, dt: number) {
    const { cx, cy, R2 } = this.G!
    const rot = t * SPIN
    const thVis = this.visAng(R2, 30)
    const W = this.W
    const base = [new Path2D(), new Path2D(), new Path2D(), new Path2D()]
    const hotP = new Path2D()
    const dashP = new Path2D()
    const hotD = new Path2D()
    for (const s of this.streaks) {
      const th = wrapPI(s.th + rot)
      if (th > thVis || th < -thVis) continue
      const cp = Math.cos(th)
      const sp = Math.sin(th)
      const r0 = R2 + s.off
      const x0 = cx + cp * r0
      const y0 = cy + sp * r0
      const reach = Math.max(40, (W + 20 - x0) / Math.max(0.2, cp))
      const L = Math.min(reach, s.f * reach)
      const p = s.hot ? hotP : base[s.b]
      p.moveTo(x0, y0)
      p.lineTo(x0 + cp * L, y0 + sp * L)
      const q = s.hot ? hotD : dashP
      for (const d of s.d) {
        if (d.v) d.p = (d.p + d.v * dt) % 1
        const a0 = d.p * L
        const a1 = Math.min(L, a0 + d.len)
        q.moveTo(x0 + cp * a0, y0 + sp * a0)
        q.lineTo(x0 + cp * a1, y0 + sp * a1)
      }
    }
    const T = this.T
    c.lineCap = 'butt'
    c.strokeStyle = T.line
    c.lineWidth = 0.7
    const A = 1.3
    base.forEach((p, i) => {
      c.globalAlpha = Math.min(0.9, BA[i] * A)
      c.stroke(p)
    })
    c.globalCompositeOperation = 'lighter'
    c.strokeStyle = T.hot
    c.globalAlpha = 0.1
    c.lineWidth = 4.5
    c.stroke(hotP)
    c.globalAlpha = 0.6
    c.lineWidth = 0.9
    c.stroke(hotP)
    c.globalAlpha = 0.12
    c.strokeStyle = T.hi
    c.lineWidth = 5
    c.stroke(dashP)
    c.globalAlpha = 0.9
    c.lineWidth = 1.6
    c.stroke(dashP)
    c.strokeStyle = T.hot
    c.globalAlpha = 0.3
    c.lineWidth = 7
    c.stroke(hotD)
    c.strokeStyle = T.hi
    c.globalAlpha = 1
    c.lineWidth = 2
    c.stroke(hotD)
    c.globalCompositeOperation = 'source-over'
    c.globalAlpha = 1
  }

  private drawPulses(c: CanvasRenderingContext2D, dt: number) {
    const p = new Path2D()
    for (let i = 0; i < this.pulses.length; i++) {
      const m = this.pulses[i]
      m.u += m.v * dt
      if (m.u > 1) {
        this.pulses[i] = this.newPulse(false)
        continue
      }
      const u0 = Math.max(0, m.u - 0.07)
      for (let k = 0; k <= 6; k++) {
        const [x, y] = bez(m.q, u0 + ((m.u - u0) * k) / 6)
        if (k) p.lineTo(x, y)
        else p.moveTo(x, y)
      }
    }
    c.lineCap = 'round'
    c.globalCompositeOperation = 'lighter'
    c.strokeStyle = this.T.hi
    c.globalAlpha = 0.12
    c.lineWidth = 4.5
    c.stroke(p)
    c.globalAlpha = 0.9
    c.lineWidth = 1.4
    c.stroke(p)
    c.globalCompositeOperation = 'source-over'
    c.globalAlpha = 1
  }

  private drawHubMarks(c: CanvasRenderingContext2D, t: number) {
    this.hubs.forEach((h, i) => {
      const on = i === this.hover
      const r = on ? 15 : 9 + 2 * Math.sin(t * 2 + i)
      c.strokeStyle = this.T.hi
      c.globalAlpha = on ? 1 : 0.55
      c.lineWidth = on ? 1.2 : 0.8
      c.beginPath()
      c.arc(h.x - 6, h.y, r, 0, TAU)
      c.stroke()
      if (on) {
        c.beginPath()
        c.moveTo(h.x - 30, h.y)
        c.lineTo(h.x - 22, h.y)
        c.moveTo(h.x - 6, h.y - 24)
        c.lineTo(h.x - 6, h.y - 16)
        c.moveTo(h.x - 6, h.y + 16)
        c.lineTo(h.x - 6, h.y + 24)
        c.stroke()
      }
    })
    c.globalAlpha = 1
  }

  private drawBeam(c: CanvasRenderingContext2D, t: number) {
    const { cx, cy, R1 } = this.G!
    const a = wrapPI(t * 0.85)
    const w = 0.24
    const tv = this.visAng(R1, 40)
    if (a < -tv || a - w > tv) return
    const far = this.W * 2
    const col = this.T.hot
    c.save()
    c.beginPath()
    c.moveTo(cx + Math.cos(a - w) * R1, cy + Math.sin(a - w) * R1)
    c.arc(cx, cy, far, a - w, a)
    c.arc(cx, cy, R1, a, a - w, true)
    c.closePath()
    if (typeof c.createConicGradient === 'function') {
      const g = c.createConicGradient(a - w, cx, cy)
      const f = w / TAU
      g.addColorStop(0, rgba(col, 0))
      g.addColorStop(f * 0.97, rgba(col, 0.2))
      g.addColorStop(f, rgba(col, 0))
      g.addColorStop(1, rgba(col, 0))
      c.fillStyle = g
    } else {
      c.fillStyle = rgba(col, 0.08)
    }
    c.globalCompositeOperation = 'lighter'
    c.fill()
    c.beginPath()
    c.moveTo(cx + Math.cos(a) * R1, cy + Math.sin(a) * R1)
    c.lineTo(cx + Math.cos(a) * far, cy + Math.sin(a) * far)
    c.strokeStyle = col
    c.globalAlpha = 0.55
    c.lineWidth = 1
    c.stroke()
    c.restore()
  }

  private drawGears(c: CanvasRenderingContext2D, t: number) {
    const { cx, cy, R1, R2 } = this.G!
    const ro = -t * SPIN * 2.6
    const r0 = R2 + 5
    const r1 = R2 + 12
    const n = Math.round((TAU * R2) / 9)
    const st = TAU / n
    const tv = this.visAng(R2, 30)
    const p = new Path2D()
    for (let k = Math.ceil((-tv - ro) / st), e = Math.floor((tv - ro) / st); k <= e; k++) {
      const m = ((k % 7) + 7) % 7
      if (m === 3 || m === 6) continue
      const a = k * st + ro
      const a2 = a + st * (m === 0 ? 0.85 : 0.45)
      p.moveTo(cx + Math.cos(a) * r0, cy + Math.sin(a) * r0)
      p.arc(cx, cy, r0, a, a2)
      p.arc(cx, cy, r1, a2, a, true)
      p.closePath()
    }
    const ri = R1 - 9
    const si = TAU / Math.round((TAU * R1) / 7)
    const ti = this.visAng(R1, 30)
    const roi = -t * SPIN * 1.6
    const q = new Path2D()
    for (let k = Math.ceil((-ti - roi) / si), e = Math.floor((ti - roi) / si); k <= e; k++) {
      if (((k % 9) + 9) % 9 > 5) continue
      const a = k * si + roi
      q.moveTo(cx + Math.cos(a) * ri, cy + Math.sin(a) * ri)
      q.arc(cx, cy, ri, a, a + si * 0.55)
    }
    const T = this.T
    c.globalCompositeOperation = 'lighter'
    c.fillStyle = T.hot
    c.globalAlpha = 0.85
    c.fill(p)
    c.strokeStyle = T.hot
    c.globalAlpha = 0.18
    c.lineWidth = 6
    c.stroke(p)
    c.globalCompositeOperation = 'source-over'
    c.strokeStyle = T.line
    c.globalAlpha = 0.8
    c.lineWidth = 2
    c.stroke(q)
    c.globalAlpha = 1
  }

  private drawHubLabels(c: CanvasRenderingContext2D, t: number) {
    const narrow = this.G!.narrow
    const fs = narrow ? 6.5 : 9
    const T = this.T
    c.textAlign = 'right'
    c.textBaseline = 'middle'
    this.hubs.forEach((h, i) => {
      const label = this.labels[i]
      if (!label) return
      const e = t - this.changedAt[i]
      let s = label
      if (e >= 0 && e < 0.6) {
        const chars = Array.from(label)
        const n = Math.floor((e / 0.6) * chars.length)
        s =
          chars.slice(0, n).join('') +
          chars
            .slice(n)
            .map((ch) => (ch === ' ' ? ' ' : GLYPH[(Math.random() * GLYPH.length) | 0]))
            .join('')
      }
      const fresh = e >= 0 && e < 1.1
      const jump = e >= 0 && e < 0.4 ? -6 * Math.sin((e / 0.4) * Math.PI) : 0
      const x = h.x - 30
      const y = h.y - 16 + jump
      c.font = `700 ${fs}px ${T.font}`
      const tw = c.measureText(s).width
      c.globalAlpha = 1
      c.fillStyle = fresh ? T.text : T.bg
      c.fillRect(x - tw - 6, y - fs * 0.8, tw + 12, fs * 1.6)
      if (!fresh) {
        c.strokeStyle = T.text
        c.globalAlpha = 0.5
        c.lineWidth = 0.8
        c.strokeRect(x - tw - 6 + 0.5, y - fs * 0.8 + 0.5, tw + 11, fs * 1.6 - 1)
        c.globalAlpha = 1
      }
      c.fillStyle = fresh ? T.band : T.text
      c.fillText(s, x, y)
      if (this.caption) {
        c.font = `500 ${fs - 1.5}px ${T.font}`
        const sw = c.measureText(this.caption).width
        c.fillStyle = T.bg
        c.fillRect(x - sw - 4, y + fs * 0.85, sw + 8, fs * 1.25)
        c.fillStyle = T.dim
        c.fillText(this.caption, x, y + fs * 1.45)
      }
      if (e >= 0 && e < 0.7) {
        const k = e / 0.7
        c.strokeStyle = T.hot
        c.globalAlpha = 1 - k
        c.lineWidth = 1.4
        c.beginPath()
        c.arc(h.x - 6, h.y, 10 + k * 70, 0, TAU)
        c.stroke()
        c.globalAlpha = 1
      }
    })
    c.textAlign = 'left'
  }
}
