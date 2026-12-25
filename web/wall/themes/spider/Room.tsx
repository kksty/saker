// Room layout and workstation motifs adapted from agent-display SPIDER.
// https://github.com/cyberdaddyleo/agent-display, commit b2f6cec, MIT License.
// Copyright (c) 2026 cyberdaddy.
import { useLayoutEffect, useRef } from 'react'
import { FACT_KINDS, scenePulses, type SceneWorker } from '../../data/scene.ts'
import type { FeedRow } from '../../data/adapt.ts'
import { useClock, useRafLoop } from '../../lib/hooks.ts'

const W = 1340, H = 562
const DESKS = Array.from({ length: 12 }, (_, i) => ({ x: 276 + i % 6 * 144, y: 276 + Math.floor(i / 6) * 136 }))
const CORE = { x: 1196, y: 226 }
const LEDGER = { x: 90, y: 313 }
const TERMINALS = FACT_KINDS.map((_, i) => ({ x: 416 + i * 74, y: 204 }))
type Point = { x: number; y: number }
type Packet = { from: Point; to: Point; age: number; color: string }
type RoomModel = {
  workers: readonly (SceneWorker | null)[]
  feed: readonly FeedRow[]
  met: number
  goals: number
  active: number
  facts: number
  commander: boolean
  commanderActive: boolean
}
type Ink = { muted: string; accent: string; stop: string; done: string; text: string; colors: string[] }

function line(c: CanvasRenderingContext2D, points: readonly Point[], color: string, width = 1) {
  c.strokeStyle = color
  c.lineWidth = width
  c.beginPath()
  points.forEach(({ x, y }, i) => i ? c.lineTo(x, y) : c.moveTo(x, y))
  c.stroke()
}

function tile(c: CanvasRenderingContext2D, x: number, y: number, w: number, h: number, color: string, border?: string) {
  c.fillStyle = color
  c.beginPath()
  c.roundRect(x, y, w, h, 4)
  c.fill()
  if (border) {
    c.strokeStyle = border
    c.lineWidth = 1
    c.stroke()
  }
}

function label(c: CanvasRenderingContext2D, text: string, x: number, y: number, color: string, font = 11, max = 400) {
  c.font = `600 ${font}px system-ui`
  c.fillStyle = color
  c.fillText(text, x, y, max)
}

function desk(c: CanvasRenderingContext2D, { x, y }: Point) {
  tile(c, x - 38, y - 52, 76, 43, '#1b1f2b', '#3a4459')
  tile(c, x - 58, y - 6, 116, 18, '#293242')
  tile(c, x - 56, y + 11, 5, 26, '#181c26')
  tile(c, x + 52, y + 11, 5, 26, '#181c26')
  tile(c, x - 16, y + 22, 32, 26, '#14161e', '#303647')
}

function buildRoom(ink: Ink) {
  const layer = document.createElement('canvas')
  layer.width = W
  layer.height = H
  const c = layer.getContext('2d')!
  const floor = c.createLinearGradient(0, 100, 0, H)
  floor.addColorStop(0, '#151824')
  floor.addColorStop(1, '#090b11')
  c.fillStyle = floor
  c.fillRect(0, 0, W, H)
  c.fillStyle = '#101420'
  c.fillRect(150, 0, W - 150, 168)
  c.beginPath()
  c.moveTo(0, 0); c.lineTo(150, 0); c.lineTo(150, 168); c.lineTo(0, 252); c.closePath()
  c.fillStyle = '#191d28'
  c.fill()
  for (let i = -8; i <= 16; i++) line(c, [{ x: 638 + i * 30, y: 168 }, { x: 638 + i * 150, y: H }], '#232838')
  for (const y of [214, 270, 340, 420, 510]) line(c, [{ x: 0, y }, { x: W, y }], '#232838')
  for (let x = 190; x < W; x += 76) line(c, [{ x, y: 0 }, { x, y: 168 }], '#1c2332')
  line(c, [{ x: 0, y: 252 }, { x: 150, y: 168 }, { x: W, y: 168 }], '#323c51', 2)
  tile(c, 391, 25, 490, 156, '#101c24', '#42506a')
  tile(c, 32, 80, 123, 110, '#101c24', '#42506a')
  tile(c, 28, 290, 123, 52, '#181d2a', '#303647')
  label(c, '账本', 46, 309, ink.text, 14)
  tile(c, 1084, 223, 224, 42, '#293242', '#38445a')
  label(c, '指挥官', 1174, 253, ink.text, 14)
  tile(c, 545, 499, 193, 36, '#1d2230', '#303647')
  for (let i = 0; i < 3; i++) tile(c, 553 + i * 59, 516, 53, 22, '#252b39')
  tile(c, 1240, 297, 78, 252, '#121722', '#303647')
  tile(c, 1098, 68, 94, 30, '#0a1c1b', '#29514a')
  tile(c, 1100, 493, 103, 55, '#141927', '#303647')
  for (let i = 0; i < 14; i++) tile(c, 1246, 305 + i * 17, 65, 12, '#242b38')
  for (const { x, y } of DESKS) desk(c, { x, y })
  for (const x of [193, 1068]) {
    tile(c, x - 10, 195, 20, 14, '#313d48')
    c.fillStyle = '#2d695c'
    for (const angle of [-.7, 0, .7]) {
      c.beginPath()
      c.ellipse(x + angle * 12, 187, 5, 13, angle, 0, 2 * Math.PI)
      c.fill()
    }
  }
  return layer
}

function operator(c: CanvasRenderingContext2D, point: Point, color: string, typing: boolean, at: number) {
  const { x, y } = point
  tile(c, x - 12, y + 6, 24, 16, color)
  c.fillStyle = color
  c.beginPath()
  if (Math.round(x / 144) % 2) c.ellipse(x, y, 11, 8, 0, 0, 2 * Math.PI)
  else c.arc(x, y, 9, 0, 2 * Math.PI)
  c.fill()
  c.fillStyle = '#192238'
  c.fillRect(x - 5, y - 2, 3, 4)
  c.fillRect(x + 2, y - 2, 3, 4)
  const step = typing ? Math.sin(at * 16 + x) * 2 : 0
  line(c, [{ x: x - 9, y: y + 10 }, { x: x - 16, y: y + 3 + step }], color, 4)
  line(c, [{ x: x + 9, y: y + 10 }, { x: x + 16, y: y + 3 - step }], color, 4)
}

export function SpiderRoom(model: RoomModel) {
  const time = useClock()
  const canvas = useRef<HTMLCanvasElement>(null)
  const scene = useRef<{ context: CanvasRenderingContext2D; room: HTMLCanvasElement; ink: Ink }>()
  const packets = useRef<Packet[]>([])
  const clock = useRef(0)
  const seen = useRef(model.feed.at(-1)?.n ?? 0)
  const reduce = useRef(false)

  useLayoutEffect(() => {
    const element = canvas.current
    const context = element?.getContext('2d')
    if (!element || !context) return
    const css = getComputedStyle(element)
    const color = (name: string) => css.getPropertyValue(name).trim()
    const ink = {
      muted: color('--scene-muted'), accent: color('--scene-accent'), stop: color('--scene-stop'),
      done: color('--scene-done'), text: color('--scene-ink'),
      colors: color('--scene-palette').split(/\s+/),
    }
    reduce.current = matchMedia('(prefers-reduced-motion: reduce)').matches
    scene.current = { context, room: buildRoom(ink), ink }
  }, [])

  useRafLoop((dt) => {
    if (!scene.current) return
    const { context: c, room, ink } = scene.current
    if (!reduce.current) clock.current += dt
    const at = clock.current
    for (const event of scenePulses(model.feed, seen.current)) {
      if (reduce.current) break
      const worker = model.workers.findIndex((slot) => slot?.worker.intent_id === event.intentID)
      const point = DESKS[worker]
      const kind = FACT_KINDS.findIndex((name) => name === event.factKind)
      if (event.verb === '落账') {
        if (kind >= 0) packets.current.push({ from: point ?? LEDGER, to: TERMINALS[kind], age: 0, color: ink.colors[kind] })
      } else if (point) {
        const dispatch = event.verb === '派发'
        packets.current.push({
          from: dispatch ? CORE : point, to: dispatch ? point : CORE, age: 0,
          color: event.verb === '停止' ? ink.stop : event.verb === '完成' ? ink.done : ink.accent,
        })
      }
    }
    seen.current = model.feed.at(-1)?.n ?? seen.current
    c.drawImage(room, 0, 0)
    label(c, '目标进度', 420, 53, ink.muted, 13)
    label(c, `${model.met} / ${model.goals}`, 420, 99, ink.accent, 34)
    tile(c, 420, 118, 425, 6, '#253743')
    if (model.goals) tile(c, 420, 118, 425 * model.met / model.goals, 6, ink.accent)
    label(c, `在跑 ${model.active}  /  事实 ${model.facts}`, 420, 150, ink.text, 17)
    label(c, time, 1110, 90, ink.done, 17)
    c.strokeStyle = ink.muted
    c.lineWidth = 1
    for (const radius of [8, 16, 24]) {
      c.beginPath(); c.arc(1151, 520, radius, 0, 2 * Math.PI); c.stroke()
    }
    const sweep = at * .8
    line(c, [{ x: 1151, y: 520 }, { x: 1151 + 24 * Math.cos(sweep), y: 520 + 24 * Math.sin(sweep) }], ink.accent)
    label(c, '上下文占用', 43, 102, ink.muted)
    model.workers.forEach((slot, i) => {
      const { x, y } = DESKS[i]
      const color = ink.colors[i % ink.colors.length]
      tile(c, x - 34, y - 48, 68, 34, '#0a1019')
      label(c, String(i + 1).padStart(2, '0'), x - 29, y - 32, slot ? color : ink.muted, 10)
      if (!slot) return
      const ratio = slot.ratio ?? 0
      if (ratio > 0) {
        tile(c, x - 29, y - 24, ratio * 58, 3, color)
        tile(c, 43 + i * 8, 178 - 63 * ratio, 5, 63 * ratio, color)
      }
      const running = slot.state === 'running'
      const stopped = slot.state === 'stopped'
      c.globalAlpha = slot.state === 'done' ? .4 : 1
      if (running) {
        c.shadowBlur = 8 + 4 * Math.sin(at * 4 + i)
        c.shadowColor = color
      }
      operator(c, { x, y: y + 15 }, stopped ? ink.stop : color, running && !reduce.current, at)
      c.shadowBlur = 0
      c.globalAlpha = 1
      if (stopped) label(c, '已停止', x - 16, y + 54, ink.stop)
    })
    if (model.commander) operator(c, { x: CORE.x, y: CORE.y - 32 }, ink.accent, model.commanderActive && !reduce.current, at)
    TERMINALS.forEach(({ x, y }, i) => {
      tile(c, x - 26, y - 10, 61, 19, '#101923', ink.colors[i])
      label(c, FACT_KINDS[i], x - 20, y + 3, ink.colors[i], 10)
    })
    label(c, String(model.facts), 46, 329, ink.accent, 14)
    for (let i = 0; i < 14; i++) {
      c.fillStyle = (i + Math.floor(at * 5)) % 4 === 0 ? ink.accent : '#364458'
      c.fillRect(1253, 310 + i * 17, 4, 3)
    }
    packets.current = packets.current.filter((packet) => {
      packet.age += dt
      const t = Math.min(1, packet.age / .95)
      const x = packet.from.x + (packet.to.x - packet.from.x) * t
      const y = packet.from.y + (packet.to.y - packet.from.y) * t - Math.sin(t * Math.PI) * 55
      c.shadowColor = packet.color
      c.shadowBlur = 14
      if (t < 1) tile(c, x - 5, y - 3, 10, 6, packet.color)
      else {
        c.globalAlpha = Math.max(0, 1 - (packet.age - .95) * 2)
        c.beginPath(); c.arc(x, y, 5 + (packet.age - .95) * 45, 0, 2 * Math.PI)
        c.strokeStyle = packet.color
        c.stroke()
        c.globalAlpha = 1
      }
      c.shadowBlur = 0
      return packet.age < 1.45
    })
  })
  return <canvas className="spider-room" ref={canvas} width={W} height={H} aria-label="协作室，显示指挥官、执行者工位与账本分类" />
}
