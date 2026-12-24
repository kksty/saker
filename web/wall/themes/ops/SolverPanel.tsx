// OPS particle solver panel: the field, its step counter and the three mode
// buttons. Pure decoration, as upstream's. Ported from the OPS theme of
// agent-display (https://github.com/cyberdaddyleo/agent-display, commit b2f6cec).
// MIT License (the v4.0 release; the same code at ff44824), Copyright (c) 2026 cyberdaddy.
import { memo, useEffect, useRef, useState, type KeyboardEvent, type PointerEvent } from 'react'
import { useRafLoop } from '../../lib/hooks.ts'
import { Solver, type SolverMode, type SolverReadout } from './solver.ts'

interface Props {
  readout: SolverReadout
  onReadout: (readout: SolverReadout) => void
}

function OpsSolverPanel({ readout, onReadout }: Props) {
  const canvasRef = useRef<HTMLCanvasElement>(null)
  const solver = useRef<Solver | null>(null)
  const [mode, setMode] = useState<SolverMode>('advect')
  const [flash, setFlash] = useState(false)
  const since = useRef(0)

  useEffect(() => {
    const el = canvasRef.current
    if (!el) return
    const cs = getComputedStyle(el.closest<HTMLElement>('.ops-root') ?? document.documentElement)
    const v = (name: string) => cs.getPropertyValue(name).trim()
    const s = new Solver(el, { panel: v('--panel'), cell: v('--ink2'), ink: v('--ink') })
    solver.current = s
    const ro = new ResizeObserver(() => s.resize())
    ro.observe(el)
    return () => {
      ro.disconnect()
      solver.current = null
    }
  }, [])

  useEffect(() => {
    if (!flash) return
    const id = window.setTimeout(() => setFlash(false), 350)
    return () => window.clearTimeout(id)
  }, [flash])

  useRafLoop((dt) => {
    const s = solver.current
    if (!s?.ready) return
    s.step(dt)
    since.current += dt
    if (since.current >= 0.3) {
      since.current = 0
      onReadout(s.readout())
    }
  })

  const pick = (next: SolverMode) => {
    setMode(next)
    if (solver.current) solver.current.mode = next
  }
  const drop = (e: PointerEvent<HTMLCanvasElement>) => {
    const r = e.currentTarget.getBoundingClientRect()
    solver.current?.addVortex(e.clientX - r.left, e.clientY - r.top)
  }
  const press = (e: KeyboardEvent<HTMLCanvasElement>) => {
    if (e.key !== 'Enter' && e.key !== ' ') return
    e.preventDefault()
    solver.current?.addRandomVortex()
  }
  const rerun = () => {
    const s = solver.current
    if (!s) return
    s.rerun()
    onReadout(s.readout())
    setFlash(true)
  }

  return (
    <article className="ops-panel">
      <div className="ops-ph">
        <h2>
          ADVECTION / PARTICLE SOLVER<i>粒子求解</i>
        </h2>
        <span>step {readout.step}</span>
      </div>
      <div className="ops-pb">
        <canvas
          ref={canvasRef}
          className="ops-pc"
          tabIndex={0}
          aria-label="粒子流场，点击加入涡流"
          onPointerDown={drop}
          onKeyDown={press}
        />
      </div>
      <div className="ops-seg" role="group" aria-label="求解模式">
        <button type="button" className={mode === 'advect' ? 'ops-on' : undefined} aria-pressed={mode === 'advect'} onClick={() => pick('advect')}>
          ADVECT
        </button>
        <button type="button" className={mode === 'project' ? 'ops-on' : undefined} aria-pressed={mode === 'project'} onClick={() => pick('project')}>
          PROJECT
        </button>
        <button type="button" className={flash ? 'ops-on' : undefined} onClick={rerun}>
          RERUN
        </button>
      </div>
    </article>
  )
}

export const OpsSolverPanelView = memo(OpsSolverPanel)
