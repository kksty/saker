import { Callout } from '@cyber/ui'
import { cancelCauseText, runCancelReason, stopActorLabel } from '@/lib/format'
import type { Run } from '@/lib/types'

export function CancelReasonCallout({
  run,
  stoppedBy,
  stoppedReason,
}: {
  run?: Run
  stoppedBy?: string
  stoppedReason?: string
}) {
  const who = stopActorLabel(stoppedBy)
  const reasonText = stoppedReason?.trim() ?? ''
  const lastRunFailed = !who && Boolean(reasonText)
  const heading = lastRunFailed ? '上一轮运行失败' : who ? `已停止 · ${who}` : '停止原因'
  const body = run
    ? runCancelReason(run)
    : reasonText || (who ? '已停止（原因未记录）' : '原因未记录')
  const title = run ? cancelCauseText(run.cancel_cause) : reasonText
  return (
    <Callout tone="warning" className="leading-relaxed">
      { }
      <div className="min-w-0">
        <div className="text-[11px] font-semibold text-warning">{heading}</div>
        <div className="saker-break mt-1 text-[12px] leading-relaxed text-ink-2" title={title}>
          {body}
        </div>
      </div>
    </Callout>
  )
}
