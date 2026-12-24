// OPS top rail: the title, the clock and six counters.
// Markup and cadence ported from the OPS theme of agent-display
// (https://github.com/cyberdaddyleo/agent-display, commit b2f6cec).
// MIT License (the v4.0 release; the same code at ff44824), Copyright (c) 2026 cyberdaddy.
import { useMemo, useState, type ReactNode } from 'react'
import type { BoardResponse, WorkerView } from '../../../src/lib/types.ts'
import { useClock, useInterval } from '../../lib/hooks.ts'
import { wallMetrics, type WallMetrics } from '../../data/adapt.ts'

const CYCLE_MS = 4500
const UNKNOWN = '—'

interface Cell {
  k: string
  zh: string
  value: ReactNode
}

function railCells(board: BoardResponse | undefined, workers: readonly WorkerView[] | undefined): Cell[] {
  const m: WallMetrics = wallMetrics(board, workers)
  const known = (n: number) => (board ? n : UNKNOWN)
  return [
    { k: 'INTENTS', zh: '意图', value: known(m.intents) },
    {
      k: 'EXECUTORS',
      zh: '执行者',
      value: workers ? (
        <>
          {m.workersRunning} <small>/ {m.workersTotal}</small>
        </>
      ) : (
        UNKNOWN
      ),
    },
    { k: 'GOALS', zh: '目标', value: known(m.goals) },
    { k: 'FACTS', zh: '事实', value: known(m.facts) },
    { k: 'MET', zh: '已达成', value: known(m.met) },
    { k: 'PENDING', zh: '待处理', value: known(m.pending) },
  ]
}

export function OpsTopRail({ board, workers, projectName }: { board: BoardResponse | undefined; workers: readonly WorkerView[] | undefined; projectName: string }) {
  const clock = useClock()
  const cells = useMemo(() => railCells(board, workers), [board, workers])
  const [hi, setHi] = useState(1)
  useInterval(() => setHi((h) => (h + 1) % cells.length), CYCLE_MS)
  return (
    <header className="ops-top">
      <div className="ops-cell ops-title">
        <h1>
          SAKER / <span className="ops-zh">作战大屏</span>
        </h1>
        <p>
          {projectName} · <b>{clock}</b>
        </p>
      </div>
      {cells.map((cell, i) => (
        <div key={cell.k} className={i === hi ? 'ops-cell ops-stat ops-on' : 'ops-cell ops-stat'}>
          <span className="ops-k">
            {cell.k}
            <i>{cell.zh}</i>
          </span>
          <span className="ops-v">{cell.value}</span>
        </div>
      ))}
    </header>
  )
}
