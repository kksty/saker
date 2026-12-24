// OPS stage: the canvas and the hover tip over it. The engine (stage.ts) owns
// every moving part; this component hands it the board's goals and records,
// keeps upstream's timed hub rotation, and places the tip.
// Ported from the OPS theme of agent-display
// (https://github.com/cyberdaddyleo/agent-display, commit b2f6cec).
// MIT License (the v4.0 release; the same code at ff44824), Copyright (c) 2026 cyberdaddy.
import { memo, useLayoutEffect, useRef, useState, type PointerEvent } from 'react'
import type { GoalItem } from '../../../src/lib/types.ts'
import {
  HUB_COUNT,
  goalSlots,
  hubGoals,
  reconcileGoalSlots,
  rotateGoalSlots,
  type BandItem,
  type GoalSlots,
  type HubGoal,
} from '../../data/adapt.ts'
import { useInterval, useRafLoop } from '../../lib/hooks.ts'
import { OpsStage } from './stage.ts'

const ROTATE_MS = 2400

interface Props {
  goals: readonly GoalItem[]
  caption: string
  band: readonly BandItem[]
}

function OpsStageCanvas({ goals, caption, band }: Props) {
  const canvasRef = useRef<HTMLCanvasElement>(null)
  const tipRef = useRef<HTMLDivElement>(null)
  const engine = useRef<OpsStage | null>(null)
  const slots = useRef<GoalSlots | null>(null)
  const hovered = useRef(-1)
  const [hover, setHover] = useState(-1)
  const [tipGoal, setTipGoal] = useState<HubGoal | null>(null)

  const push = () => {
    const stage = engine.current
    const s = slots.current
    if (!stage || !s) return
    stage.setModel({ goals: hubGoals(s, goals), caption, band })
    setTipGoal(hovered.current >= 0 ? stage.goalAt(hovered.current) : null)
  }

  useLayoutEffect(() => {
    const canvas = canvasRef.current
    const stage = canvas?.parentElement
    const root = canvas?.closest<HTMLElement>('.ops-root')
    if (!canvas || !stage || !root) return
    const ops = new OpsStage(canvas, root)
    engine.current = ops
    const ro = new ResizeObserver(() => ops.markDirty())
    ro.observe(stage)
    let alive = true
    document.fonts?.ready.then(() => {
      if (alive) ops.markDirty()
    })
    return () => {
      alive = false
      ro.disconnect()
      engine.current = null
    }
  }, [])

  useLayoutEffect(() => {
    slots.current = reconcileGoalSlots(slots.current ?? goalSlots(goals), goals)
    push()
  }, [goals, caption, band])

  useInterval(() => {
    const s = slots.current
    if (!s || goals.length <= HUB_COUNT) return
    slots.current = rotateGoalSlots(s, goals)
    push()
  }, ROTATE_MS)

  useRafLoop((dt) => engine.current?.frame(dt))

  useLayoutEffect(() => {
    const tip = tipRef.current
    const ops = engine.current
    if (!tip || !ops) return
    if (hover < 0 || !tipGoal) {
      tip.hidden = true
      return
    }
    const at = ops.hubPoint(hover)
    const size = ops.size
    tip.hidden = false
    tip.style.left = `${Math.max(8, Math.min(size.w - tip.offsetWidth - 8, at.x + 14))}px`
    tip.style.top = `${Math.max(8, Math.min(size.h - tip.offsetHeight - 8, at.y + 16))}px`
  }, [hover, tipGoal, caption])

  const over = (e: PointerEvent<HTMLCanvasElement>) => {
    const ops = engine.current
    if (!ops) return
    const r = e.currentTarget.getBoundingClientRect()
    const hub = ops.hubAt(e.clientX - r.left, e.clientY - r.top)
    if (hub === hovered.current) return
    hovered.current = hub
    ops.setHover(hub)
    setHover(hub)
    setTipGoal(hub >= 0 ? ops.goalAt(hub) : null)
  }

  const leave = () => {
    hovered.current = -1
    engine.current?.setHover(-1)
    setHover(-1)
    setTipGoal(null)
  }

  return (
    <>
      <canvas
        ref={canvasRef}
        aria-label="调度主视图：左侧连线汇聚到三个目标节点，中间旋转环带滚动账本记录，右侧旋转谱线"
        onPointerMove={over}
        onPointerDown={over}
        onPointerLeave={leave}
      />
      <div className="ops-tip" ref={tipRef} hidden>
        <b>目标</b>
        {tipGoal?.statement}
        <span>{caption}</span>
      </div>
    </>
  )
}

export const OpsStageView = memo(OpsStageCanvas)
