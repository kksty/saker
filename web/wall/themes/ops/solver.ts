// The OPS particle solver panel's field: pure decoration, drawn as upstream
// draws it. Ported from the OPS theme of agent-display
// (https://github.com/cyberdaddyleo/agent-display, commit b2f6cec, section 6 of
// mountOps). MIT License (the v4.0 release; the same code at ff44824), Copyright (c) 2026 cyberdaddy.
//
// The only change: the step counter starts at 0. Upstream opens at 561 so the
// panel looks established; here it is the number of steps this page really ran.

const TAU = Math.PI * 2

export type SolverMode = 'advect' | 'project'

export interface SolverColors {
  panel: string
  cell: string
  ink: string
}

interface Particle {
  x: number
  y: number
  hl: boolean
  age: number
  life: number
}

interface Vortex {
  x: number
  y: number
  life: number
}

export interface SolverReadout {
  step: number
  cfl: number
}

export class Solver {
  private readonly canvas: HTMLCanvasElement
  private readonly ctx: CanvasRenderingContext2D
  private readonly colors: SolverColors

  mode: SolverMode = 'advect'
  private W = 1
  private H = 1
  private stepN = 0
  private maxU = 0
  private parts: Particle[] = []
  private vort: Vortex[] = []
  private t = 0
  private nextVortex = 9

  constructor(canvas: HTMLCanvasElement, colors: SolverColors) {
    this.canvas = canvas
    const ctx = canvas.getContext('2d')
    if (!ctx) throw new Error('这台设备的浏览器无法在 canvas 上绘制 2D 图形')
    this.ctx = ctx
    this.colors = colors
  }

  resize() {
    const r = this.canvas.getBoundingClientRect()
    const d = Math.min(window.devicePixelRatio || 1, 2)
    this.W = Math.max(1, r.width)
    this.H = Math.max(1, r.height)
    this.canvas.width = Math.round(this.W * d)
    this.canvas.height = Math.round(this.H * d)
    this.ctx.setTransform(d, 0, 0, d, 0, 0)
    this.seed()
    for (let k = 0; k < 4; k++) this.step(1 / 60)
  }

  get ready(): boolean {
    return this.W > 20
  }

  private seed() {
    this.parts = []
    const n = Math.round(Math.min(520, (this.W * this.H) / 70))
    for (let i = 0; i < n; i++) {
      this.parts.push({
        x: Math.random() * this.W,
        y: Math.random() * this.H,
        hl: Math.random() < 0.1,
        age: Math.random() * 200,
        life: 60 + Math.random() * 180,
      })
    }
  }

  rerun() {
    this.seed()
    this.stepN = 0
    this.vort = []
  }

  addVortex(x: number, y: number) {
    this.vort.push({ x, y, life: 1 })
    if (this.vort.length > 4) this.vort.shift()
  }

  addRandomVortex() {
    this.addVortex(this.W * (0.2 + Math.random() * 0.6), this.H * (0.2 + Math.random() * 0.6))
  }

  readout(): SolverReadout {
    return { step: this.stepN, cfl: this.maxU / 1.6 }
  }

  step(dt: number) {
    const c = this.ctx
    const T = this.colors
    const s = 60 * dt
    const tt = this.t
    c.globalAlpha = 1
    c.fillStyle = T.panel
    c.fillRect(0, 0, this.W, this.H)
    const pa = new Path2D()
    const pb = new Path2D()
    let mu = 0
    for (const p of this.parts) {
      const a =
        Math.sin(p.x * 0.03 + tt * 0.35) * 1.7 + Math.cos(p.y * 0.045 - tt * 0.27) * 1.7 + Math.sin((p.x - p.y) * 0.015 + tt * 0.12)
      let vx = Math.cos(a) * 0.5
      let vy = Math.sin(a) * 0.5
      for (const v of this.vort) {
        const dx = p.x - v.x
        const dy = p.y - v.y
        const d2 = dx * dx + dy * dy + 25
        const d = Math.sqrt(d2)
        const f = v.life * 2.4 * Math.exp(-d2 / 1400)
        vx += (-dy / d) * f
        vy += (dx / d) * f
      }
      if (this.mode === 'project') {
        vx = Math.abs(vx) + 0.2
        vy = (Math.round(p.y / 9) * 9 - p.y) * 0.12
      }
      const u = Math.hypot(vx, vy)
      if (u > mu) mu = u
      p.x += vx * s
      p.y += vy * s
      p.age += s
      if (p.age > p.life) {
        p.x = Math.random() * this.W
        p.y = Math.random() * this.H
        p.age = 0
      }
      if (p.x < -6) p.x += this.W + 12
      else if (p.x > this.W + 6) p.x -= this.W + 12
      if (p.y < -6) p.y += this.H + 12
      else if (p.y > this.H + 6) p.y -= this.H + 12
      const l = 2.5 + Math.min(6, u * 5)
      const ux = vx / (u || 1)
      const uy = vy / (u || 1)
      const path = p.hl ? pb : pa
      path.moveTo(p.x - (ux * l) / 2, p.y - (uy * l) / 2)
      path.lineTo(p.x + (ux * l) / 2, p.y + (uy * l) / 2)
    }
    if (dt > 0 || !this.maxU) this.maxU = mu
    c.lineCap = 'butt'
    c.strokeStyle = T.cell
    c.globalAlpha = 0.85
    c.lineWidth = 1.3
    c.stroke(pa)
    c.strokeStyle = T.ink
    c.globalAlpha = 1
    c.lineWidth = 2
    c.stroke(pb)
    for (const v of this.vort) {
      v.life -= dt / 6
      if (v.life <= 0) continue
      c.strokeStyle = T.ink
      c.globalAlpha = 0.6 * v.life
      c.lineWidth = 0.8
      c.beginPath()
      c.arc(v.x, v.y, 6 + (1 - v.life) * 20, 0, TAU)
      c.stroke()
    }
    for (let i = this.vort.length - 1; i >= 0; i--) if (this.vort[i].life <= 0) this.vort.splice(i, 1)
    c.globalAlpha = 1
    if (dt > 0) {
      this.stepN++
      this.t += dt
      if (this.t >= this.nextVortex) {
        this.nextVortex += 9
        this.addRandomVortex()
      }
    }
  }
}
