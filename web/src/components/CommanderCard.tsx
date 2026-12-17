import { useEffect, useId, useState } from 'react'
import { ArrowUpRight, Bot, ChevronDown } from 'lucide-react'
import { Meter } from '@cyber/ui'
import { isPhaseActive, PHASE_LABEL, phaseDetail, phaseOf } from '@/lib/decider'
import { fmtDuration, fmtInt, fmtUptime } from '@/lib/format'
import { useSessionState } from '@/lib/session-state'
import type { BoardResponse } from '@/lib/types'

/**
 * The commander's live card: what the decider is doing right now, how long it
 * has been in that phase, and which directions are running. It reads the same
 * board the graph polls — no extra request — and the phase comes from the
 * decider itself (internal/decider.Activity), so it is a report, not a guess
 * reconstructed from the decision log.
 *
 * Visually it is one quiet card in the map's bottom-left stack: a card header
 * (icon + name + phase), elapsed time and up to three
 * running directions. Everything is 11–12px; no 10px captions.
 *
 * It stays still. The idle halo, the ripple ring on a new wake and the header
 * pulse on a finished round were all decoration: the phase line and
 * the elapsed counter already report the same events, and the rings repainted
 * the backdrop-blurred card every frame while the operator was reading it.
 */
/** One-second clock, only while something is actually moving. */
function useTick(active: boolean): number {
  const [now, setNow] = useState(() => Date.now())
  useEffect(() => {
    if (!active) return
    setNow(Date.now())
    const timer = window.setInterval(() => setNow(Date.now()), 1000)
    return () => window.clearInterval(timer)
  }, [active])
  return now
}

export function CommanderCard({ board, compact = false, onOpen }: { board?: BoardResponse; compact?: boolean; onOpen: () => void }) {
  const [open, setOpen] = useSessionState(compact ? 'graph.commanderOpenCompact' : 'graph.commanderOpen', false)
  const bodyID = useId()
  const dec = board?.decider
  const activity = dec?.activity
  const running = board?.running_intents ?? []

  const phase = phaseOf(dec)
  const active = isPhaseActive(phase)
  const now = useTick(active && open)

  const detail = phaseDetail(dec)

  const dot = active
    ? 'bg-info'
    : phase === 'paused'
      ? 'bg-warning'
      : phase === 'blocked'
        ? 'bg-caution'
        : 'bg-ink-3'

  return (
    <div className="w-full shrink-0 overflow-hidden rounded-xl border border-hairline bg-card shadow-lifted">
      <button
        type="button"
        aria-expanded={open}
        aria-controls={open ? bodyID : undefined}
        onClick={() => setOpen((v) => !v)}
        className="flex min-h-8 w-full items-center gap-1.5 px-2.5 py-1 text-left transition-colors hover:bg-surface-2 focus-visible:outline-2 focus-visible:-outline-offset-2 focus-visible:outline-ring"
        title={open ? '收起指挥官状态' : '展开指挥官状态'}
      >
        <Bot className="size-3.5 shrink-0 text-ai" aria-hidden="true" />
        <span className="saker-section-title">指挥官</span>
        <span className="saker-nums ml-auto flex min-w-0 items-center gap-1.5 rounded-full border border-hairline bg-surface-2/60 px-2 py-0.5 text-[11px] text-ink-2">
          <span className={`size-1.5 shrink-0 rounded-full ${dot}`} aria-hidden="true" />
          <span className="truncate">{board ? PHASE_LABEL[phase] ?? phase : '等待状态'}</span>
        </span>
        <ChevronDown className={`size-4 shrink-0 text-ink-3 ${open ? '' : '-rotate-90'}`} aria-hidden="true" />
      </button>

      {open && (
        <div id={bodyID} className="saker-scroll saker-commander-body space-y-2 overflow-y-auto border-t border-hairline px-3 py-2">
          <div className="flex items-center justify-between gap-2">
            <span className="text-[12px] font-medium text-ink">{dec?.rounds ? `第 ${fmtInt(dec.rounds)} 轮` : '决策轮'}</span>
            {active && activity?.since && (
              <span className="saker-nums font-mono text-[11px] text-info">本阶段 {fmtDuration(activity.since, undefined, now)}</span>
            )}
            {!active && dec?.uptime_seconds ? (
              <span className="saker-nums ml-auto font-mono text-[11px] text-ink-3">
                已跑 {fmtUptime(dec.uptime_seconds)}
              </span>
            ) : null}
          </div>

          <div className="flex items-center gap-1.5 text-[11px] text-ink-3">
            {activity?.wake && (
              <span className="saker-nums shrink-0 rounded bg-surface-2 px-1.5 py-0.5 font-mono text-[11px] text-ink-2">
                {activity.wake}
              </span>
            )}
            <span className="min-w-0 flex-1 truncate" title={detail}>
              {detail}
            </span>
          </div>

          {running.length > 0 && (
            <div className="space-y-1.5 border-t border-hairline pt-2">
              <div className="flex items-center justify-between text-[11px] text-ink-3">
                <span>
                  在跑 <span className="saker-nums font-mono font-semibold text-ink-2">{running.length}</span>
                </span>
                {dec?.model && <span className="truncate normal-case tracking-normal">{dec.model}</span>}
              </div>
              {running.slice(0, 3).map((item) => {
                const idle = item.pulse?.idle_seconds ?? 0
                const events = item.pulse?.events ?? 0
                return (
                  <div key={item.id} className="space-y-0.5">
                    <div className="flex items-center gap-1.5 text-[11px]">
                      <span
                        className={`h-1 w-1 shrink-0 rounded-full ${idle > 180 ? 'bg-warning' : 'bg-success'}`}
                      />
                      <span className="truncate text-ink-2" title={item.title}>
                        {item.title}
                      </span>
                      <span className="saker-nums ml-auto shrink-0 font-mono text-[11px] text-ink-3">
                        静默 {idle}s · {events} 事件
                      </span>
                    </div>
                    <Meter
                      value={Math.min(idle, 300)}
                      max={300}
                      tone={idle > 180 ? 'warning' : 'success'}
                      className="h-0.5"
                      aria-label={`${item.title} 的静默进度`}
                    />
                  </div>
                )
              })}
            </div>
          )}

          {/* Single-hour run tokens are retired (docs/34 §3): the project total
              lives on the graph page header; this card keeps the decider's own
              measured spend and the way to its log. */}
          <div className="flex items-center gap-1.5 border-t border-hairline pt-2 text-[11px] text-ink-3">
            <span className="saker-nums font-mono">决策 {fmtInt(dec?.tokens_total)} tok</span>
            <button
              type="button"
              className="ml-auto inline-flex items-center gap-1 rounded text-primary transition-colors hover:underline focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring/50"
              onClick={onOpen}
            >
              查看决策 <ArrowUpRight className="size-3" aria-hidden="true" />
            </button>
          </div>
        </div>
      )}
    </div>
  )
}
