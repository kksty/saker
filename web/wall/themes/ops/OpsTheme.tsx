// OPS theme: the whole picture — the stage with the top rail over it, and one
// row of four panels under it. Layout ported from the OPS theme of agent-display
// (https://github.com/cyberdaddyleo/agent-display, commit b2f6cec).
// MIT License (the v4.0 release; the same code at ff44824), Copyright (c) 2026 cyberdaddy.
//
// Upstream's simulated dashboard is gone: every number and line below is read
// from the project's board and roster. What is left of upstream's own content is
// the particle solver, which is decoration and says so.
import { useMemo, useState } from 'react'
import type { GoalItem } from '../../../src/lib/types.ts'
import type { WallThemeProps } from '../../themes.tsx'
import {
  bandItems,
  executorRows,
  hubCaption,
  projectNote,
  workerTag,
  type ProjectNote,
} from '../../data/adapt.ts'
import { useFullscreen } from '../../lib/hooks.ts'
import { OpsAgentsPanel, OpsFeedPanel } from './Panels.tsx'
import { OpsSolverPanelView } from './SolverPanel.tsx'
import { OpsStageView } from './Stage.tsx'
import { OpsTopRail } from './TopRail.tsx'
import { OpsTyperPanel } from './TyperPanel.tsx'
import type { SolverReadout } from './solver.ts'
import './ops.css'

const NO_GOALS: readonly GoalItem[] = []
const UNREAD_NOTE: ProjectNote = { main: '—', sub: '' }
const QUIET: SolverReadout = { step: 0, cfl: 0 }

export function OpsTheme({ data, onPickTheme }: WallThemeProps) {
  const { board, workers } = data

  const goals = board?.goals.open ?? NO_GOALS
  const caption = useMemo(() => hubCaption(board), [board])
  const band = useMemo(() => bandItems(board), [board])
  const executors = useMemo(() => executorRows(board, workers), [board, workers])
  const note = useMemo(() => (board ? projectNote(board) : UNREAD_NOTE), [board])

  const [readout, setReadout] = useState<SolverReadout>(QUIET)
  const fullscreen = useFullscreen()

  const runID = data.runEvents?.runID
  const typerMeta = useMemo(() => {
    if (!runID) return ''
    const worker = data.workers?.find((w) => w.run_id === runID)
    return [worker ? workerTag(worker) : '', runID].filter(Boolean).join(' · ')
  }, [runID, data.workers])

  return (
    <div className="ops-root">
      <div className="ops-app">
        <main className="ops-stage">
          <OpsTopRail board={board} workers={workers} projectName={data.projectName} />
          <div className="ops-ctls">
            <button className="ops-btn" type="button" onClick={onPickTheme}>
              换主题
            </button>
            <button
              className="ops-btn"
              type="button"
              onClick={fullscreen.toggle}
              aria-pressed={fullscreen.active}
            >
              {fullscreen.refused ? '不支持' : fullscreen.active ? '退出全屏' : '全屏'}
            </button>
          </div>
          <OpsStageView goals={goals} caption={caption} band={band} />
          <div className="ops-hud" aria-label="粒子求解稳定性">
            <span>STABILITY CHECK · 稳定性</span>
            <span>
              CFL = |u|·Δt/Δx = <b>{readout.cfl.toFixed(2)}</b>{' '}
              <span className={readout.cfl > 1 ? 'ops-warn' : undefined}>{readout.cfl > 1 ? 'OVER · 步长减半' : 'OK'}</span>
            </span>
          </div>
          <div className="ops-note">
            <span className="ops-nh">GOALS / PROJECT STATE</span>
            <b>{note.main}</b>
            <span className="ops-ns">{note.sub}</span>
          </div>
          <div className="ops-wm">SAKER · OPS 调度飞轮</div>
        </main>

        <section className="ops-panels">
          <OpsFeedPanel rows={data.feed} facts={board?.facts.total} intents={board?.intents.total} />
          <OpsSolverPanelView readout={readout} onReadout={setReadout} />
          <OpsTyperPanel events={data.runEvents} meta={typerMeta} />
          <OpsAgentsPanel list={executors} />
        </section>
      </div>
    </div>
  )
}
