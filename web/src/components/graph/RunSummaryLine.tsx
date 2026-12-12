import { Button } from '@cyber/ui'
import { fmtDuration, fmtTime, runStatusLabel } from '@/lib/format'
import type { Run } from '@/lib/types'

/**
 * One line that ties the map to the run ledger: which attempt is the latest one,
 * how it ended, how long it took and when it started. The panel already carries
 * the intent's frozen evidence; without this line an operator had to open the
 * run page to learn whether the direction is running, failed or was stopped.
 */
export function RunSummaryLine({ run, onOpenRun }: { run: Run; onOpenRun?: (runID: string) => void }) {
  return (
    // One attempt, one line: label, run id, state, duration, start. Each
    // quantity is its own item in a fixed slot, so a narrow panel wraps between
    // quantities and never cuts one in half. The id is the only elastic part;
    // it truncates and carries the full value on hover. The action stays right.
    <div className="flex flex-wrap items-center gap-x-2 gap-y-1 text-[11px] text-ink-3">
      <span className="shrink-0">最近运行</span>
      <span className="min-w-0 max-w-[9rem] truncate font-mono saker-nums" title={run.id}>
        {run.id}
      </span>
      <span className="shrink-0 whitespace-nowrap text-ink-2">{runStatusLabel(run)}</span>
      <span className="shrink-0 whitespace-nowrap font-mono saker-nums" title="时长">
        {fmtDuration(run.started_at, run.ended_at)}
      </span>
      <span
        className="shrink-0 whitespace-nowrap font-mono saker-nums"
        title={`开始于 ${fmtTime(run.started_at)}`}
      >
        {fmtTime(run.started_at)}
      </span>
      {onOpenRun && (
        <Button size="xs" variant="ghost" className="ml-auto shrink-0" onClick={() => onOpenRun(run.id)}>
          运行详情 →
        </Button>
      )}
    </div>
  )
}
