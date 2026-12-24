// OPS run-log panel: the typewriter that writes out the newest events of the
// run the wall follows. Upstream's panel types generated Python; the cadence
// (a tick every 34 ms, 1–2 characters a tick, a pause between lines, a hold at
// the end) is its own. Ported from the OPS theme of agent-display
// (https://github.com/cyberdaddyleo/agent-display, commit b2f6cec).
// MIT License (the v4.0 release; the same code at ff44824), Copyright (c) 2026 cyberdaddy.
import { memo, useLayoutEffect, useRef } from 'react'
import type { RunEvents } from '../../data/types.ts'
import {
  EMPTY_TYPER,
  TYPE_INTRO,
  eventLines,
  typerFeed,
  typerStart,
  typerTick,
  type TyperState,
} from '../../data/typer.ts'
import { useRafLoop } from '../../lib/hooks.ts'
import { TyperView } from './typerView.ts'

const TICK = 0.034
const NO_RUN = '暂无运行记录'
const NO_EVENTS = '这一条运行还没有事件'

export const OpsTyperPanel = memo(function OpsTyperPanel({ events, meta }: { events: RunEvents | undefined; meta: string }) {
  const pre = useRef<HTMLPreElement>(null)
  const view = useRef<TyperView | null>(null)
  const state = useRef<TyperState>(EMPTY_TYPER)
  const shown = useRef('')
  const fit = useRef(12)
  const idle = useRef(NO_RUN)
  const clock = useRef(0)
  const settled = useRef(false)

  useLayoutEffect(() => {
    const el = pre.current
    if (!el) return
    const typer = new TyperView(el)
    view.current = typer
    settled.current = matchMedia('(prefers-reduced-motion: reduce)').matches
    const measure = () => {
      fit.current = Math.max(4, Math.floor(el.clientHeight / parseFloat(getComputedStyle(el).lineHeight)))
      typer.render(state.current, fit.current, idle.current)
    }
    measure()
    const ro = new ResizeObserver(measure)
    ro.observe(el)
    return () => {
      ro.disconnect()
      view.current = null
    }
  }, [])

  useLayoutEffect(() => {
    idle.current = events ? NO_EVENTS : NO_RUN
    if (!events) {
      shown.current = ''
      state.current = EMPTY_TYPER
    } else if (events.runID !== shown.current) {
      shown.current = events.runID
      state.current = typerStart(eventLines(events.events, events.total), TYPE_INTRO, settled.current)
    } else {
      state.current = typerFeed(state.current, eventLines(events.events, events.total))
    }
    view.current?.render(state.current, fit.current, idle.current)
  }, [events])

  useRafLoop((dt) => {
    if (state.current.line < 0) return
    clock.current += dt
    let ticks = 0
    while (clock.current >= TICK) {
      clock.current -= TICK
      state.current = typerTick(state.current, Math.random() < 0.3 ? 2 : 1)
      ticks++
    }
    if (ticks) view.current?.render(state.current, fit.current, idle.current)
  })

  return (
    <article className="ops-panel">
      <div className="ops-ph">
        <h2>
          RUN LOG<i>执行记录</i>
        </h2>
        <span>{events?.historical ? '历史运行 · ' : ''}{meta}</span>
      </div>
      <div className="ops-pb">
        <pre className="ops-code" ref={pre} aria-label="执行记录" />
      </div>
    </article>
  )
})
