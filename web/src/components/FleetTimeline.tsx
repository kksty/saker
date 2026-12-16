import { memo, useMemo, useState, type MouseEvent } from 'react'
import { Activity } from 'lucide-react'
import { EmptyState } from '@cyber/ui'
import { fmtInt, runStatusLabel } from '@/lib/format'
import { useFleetClock } from '@/lib/fleet-clock'
import type { FleetLane } from '@/lib/dashboard'
import type { FleetRun } from '@/lib/types'

const LANE_HEIGHT = 36
// Bars carry the run's verdict as a tint, never a saturated block: the eye should
// read lane rhythm first and colour second.
const BAR_TONE: Record<string, string> = {
  running: 'bg-info/80 ring-1 ring-info/50',
  done: 'bg-success/70 ring-1 ring-success/30',
  failed: 'bg-destructive/75 ring-1 ring-destructive/40',
  canceled: 'bg-ink-3/35 ring-1 ring-ink-3/25',
}

interface Tip {
  x: number
  y: number
  title: string
  lines: string[]
}

function clock(ms: number): string {
  const d = new Date(ms)
  const p = (n: number) => String(n).padStart(2, '0')
  return `${p(d.getHours())}:${p(d.getMinutes())}`
}

function span(ms: number): string {
  if (ms < 1000) return '0s'
  const s = Math.round(ms / 1000)
  if (s < 60) return `${s}s`
  const m = Math.floor(s / 60)
  if (m < 60) return `${m}m${String(s % 60).padStart(2, '0')}s`
  return `${Math.floor(m / 60)}h${String(m % 60).padStart(2, '0')}m`
}

/**
 * The 态势 page's big picture: one swimlane per project, each run a bar from its
 * start to its end (or to now while it is live). The bar length is the only
 * honest progress a run has — the ledger records no percentage, so none is
 * invented here. A marker on the lane is the commander's last round.
 */
export const FleetTimeline = memo(function FleetTimeline({
  projects,
  windowMinutes,
  onOpen,
}: {
  projects: FleetLane[]
  windowMinutes: number
  onOpen: (project: string, run?: string) => void
}) {
  const now = useFleetClock()
  const [tip, setTip] = useState<Tip | null>(null)

  const start = now - windowMinutes * 60_000
  const total = Math.max(1, now - start)
  const ticks = [0, 0.25, 0.5, 0.75, 1].map((f) => start + total * f)

  const lanes = useMemo(
    () =>
      projects.map((project) => {
        const bars = (project.recent_runs ?? []).map(run => ({
          run,
          s: Date.parse(run.started_at),
          end: run.ended_at ? Date.parse(run.ended_at) : undefined,
        }))
        return { project, bars, roundAt: Date.parse(project.decider?.last_round_at ?? '') }
      }),
    [projects],
  )

  const pct = (ms: number) => Math.max(0, Math.min(100, ((ms - start) / total) * 100))

  const showTip = (event: MouseEvent, run: FleetRun, s: number, e: number) => {
    const lines = [
      `${run.node || '—'} · ${runStatusLabel(run)}${run.purpose ? ` · ${run.purpose}` : ''}`,
      `开始 ${clock(s)} · 持续 ${span(Math.max(0, e - s))}`,
      `${run.tokens == null ? '—' : fmtInt(run.tokens)} tok · ${fmtInt(run.events)} 事件`,
    ]
    if (run.declared_facts) lines.push(`声明事实 ${fmtInt(run.declared_facts)}`)
    if (run.stop_reason) lines.push(`停止：${run.stop_reason}`)
    setTip({
      x: Math.min(event.clientX + 14, window.innerWidth - 270),
      y: Math.min(event.clientY + 14, window.innerHeight - 150),
      title: run.title || '(无标题)',
      lines,
    })
  }

  if (projects.length === 0) {
    return (
      <EmptyState
        compact
        icon={Activity}
        title="还没有运行时间线"
        description="创建项目并派发意图后，每条 run 会在这里画成一根时间条。"
      />
    )
  }

  return (
    <div className="relative min-w-0">
      {/* time axis: same two columns as the lanes, so a label sits exactly on
          its gridline. The end labels hug the chart edges instead of hanging
          half outside it. */}
      <div className="saker-reading-meta @container mb-0.5 flex text-[11px] text-ink-3">
        <div className="w-24 shrink-0 sm:w-28 lg:w-36" aria-hidden />
        <div className="relative h-4 flex-1">
          {ticks.map((t, i) => {
            const first = i === 0
            const last = i === ticks.length - 1
            return (
              <span
                key={i}
                className={`saker-nums absolute top-0 whitespace-nowrap leading-4 ${
                  first ? 'left-0' : last ? 'right-0' : ''
                } ${i % 2 ? 'hidden @sm:block' : ''}`}
                style={first || last ? undefined : { left: `${i * 25}%`, transform: 'translateX(-50%)' }}
              >
                {last ? `现在 ${clock(t)}` : clock(t)}
              </span>
            )
          })}
        </div>
      </div>

      <div className="min-h-[60px]">
        {lanes.map(({ project, bars, roundAt }) => {
          const visible = bars.filter(({ s, end }) =>
            Number.isFinite(s) && Number.isFinite(end ?? now) && (end ?? now) >= start && s <= now,
          )
          const roundPct = roundAt >= start && roundAt <= now ? pct(roundAt) : null
          return (
            <div key={project.id} className="flex items-stretch">
              <button
                type="button"
                onClick={() => onOpen(project.id)}
                className="flex w-24 shrink-0 items-center gap-1.5 rounded-sm pr-2 text-left text-ink-2 transition-colors hover:bg-surface-2 hover:text-ink focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring/50 sm:w-28 lg:w-36"
                title={`${project.name}${project.scope ? ` · ${project.scope}` : ''}`}
              >
                <span className="truncate text-[11px] lg:text-caption lg:font-medium">{project.name}</span>
                {project.intents.running > 0 && (
                  <span className="saker-nums ml-auto shrink-0 font-mono text-[11px] text-info">
                    {project.runningLimited && '≥'}{project.intents.running}
                  </span>
                )}
              </button>

              <div className="relative flex-1 border-t border-hairline/60" style={{ height: LANE_HEIGHT }}>
                {[25, 50, 75].map((left) => (
                  <span
                    key={left}
                    className="pointer-events-none absolute bottom-0 top-0 w-px bg-hairline"
                    style={{ left: `${left}%` }}
                  />
                ))}
                <span className="pointer-events-none absolute bottom-0 right-0 top-0 w-px bg-hairline" />

                {visible.map(({ run, s, end }) => {
                  const e = end ?? now
                  const from = pct(Math.max(s, start))
                  const to = pct(Math.min(e, now))
                  // Keep short bars visible without letting them spill past the
                  // right edge of the window.
                  const width = Math.min(Math.max(to - from, 0.6), Math.max(0, 100 - from))
                  return (
                    <button
                      key={run.id}
                      type="button"
                      onClick={() => onOpen(project.id, run.id)}
                      onMouseEnter={(event) => showTip(event, run, s, e)}
                      onMouseMove={(event) => showTip(event, run, s, e)}
                      onMouseLeave={() => setTip(null)}
                      className={`absolute top-[10px] h-[16px] rounded transition-[filter] hover:brightness-125 focus-visible:z-10 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring/60 ${
                        BAR_TONE[run.status] ?? 'bg-ink-3/40'
                      }`}
                      style={{ left: `${from}%`, width: `${width}%` }}
                      aria-label={`${project.name} · ${run.title || run.id} · ${runStatusLabel(run)}`}
                    />
                  )
                })}

                {roundPct !== null && (
                  <span
                    className="pointer-events-none absolute top-0 h-full w-px bg-warning/60"
                    style={{ left: `${roundPct}%` }}
                  />
                )}
                {visible.length === 0 && (
                  <span className="pointer-events-none absolute inset-y-0 left-2 flex items-center text-[11px] text-ink-3/80">
                    窗口内未见运行记录
                  </span>
                )}
              </div>
            </div>
          )
        })}
      </div>

      {tip && (
        <div
          className="pointer-events-none fixed z-[60] w-[250px] rounded-lg border border-hairline bg-popover/95 p-2.5 text-[11px] shadow-elevated backdrop-blur"
          style={{ left: tip.x, top: tip.y }}
          role="tooltip"
        >
          <div className="truncate font-medium text-ink" title={tip.title}>
            {tip.title}
          </div>
          {tip.lines.map((line, i) => (
            <div key={i} className="mt-0.5 font-mono text-ink-3">
              {line}
            </div>
          ))}
        </div>
      )}
    </div>
  )
})
