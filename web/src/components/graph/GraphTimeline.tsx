import type { CSSProperties, Ref } from 'react'
import { ChevronDown, Clock, Pause, Play, SkipForward } from 'lucide-react'
import { Button } from '@cyber/ui'

export interface GraphTimelineProps {
  open: boolean
  onClose: () => void
  total: number
  cursor: number | null
  revealed: number
  pending: number
  untimed: number
  atLabel: string
  firstLabel?: string
  lastLabel?: string
  stripRef?: Ref<HTMLDivElement>
  onCursor: (cursor: number | null) => void
  playing: boolean
  speed: number
  onCycleSpeed: () => void
  onTogglePlay: () => void
  disabledReason?: string
}

const BODY_ID = 'saker-graph-timeline-body'
export const TIMELINE_BODY_ID = BODY_ID

export function GraphTimeline({
  open,
  onClose,
  total,
  cursor,
  revealed,
  pending,
  untimed,
  atLabel,
  firstLabel,
  lastLabel,
  stripRef,
  onCursor,
  playing,
  speed,
  onCycleSpeed,
  onTogglePlay,
  disabledReason,
}: GraphTimelineProps) {
  const last = Math.max(0, total - 1)
  const value = cursor ?? last
  const usable = total > 1

  if (!open) return null

  return (
    <div
      ref={stripRef}
      id={BODY_ID}
      className="saker-graph-timeline absolute z-10 rounded-xl border border-hairline bg-card/95 shadow-elevated backdrop-blur"
      role="group"
      aria-label="时间轴：按入账顺序揭示节点"
      tabIndex={usable ? 0 : undefined}
      onKeyDown={(event) => {
        if (event.target !== event.currentTarget || event.key !== ' ') return
        if (!usable) return
        event.preventDefault()
        onTogglePlay()
      }}
    >
      <div className="saker-graph-timeline-heading flex min-w-0 items-center gap-2.5">
        <Clock className="saker-graph-timeline-icon size-4 shrink-0 text-info" aria-hidden="true" />
        <span className="shrink-0 text-ui font-semibold text-ink">时间轴</span>
        {usable && (
          <span className="saker-nums whitespace-nowrap rounded-md bg-surface-2 px-2 py-1 font-mono text-caption text-ink">
            {atLabel}
          </span>
        )}
      </div>
      {usable && (
        <p className="saker-graph-timeline-counts saker-nums min-w-0 truncate text-caption text-ink-3" aria-live={playing ? 'off' : 'polite'}>
          已揭示 <strong className="font-semibold text-ink-2">{revealed}/{total}</strong>
          {pending > 0 && ` · 未到 ${pending}`}
          {untimed > 0 && ` · ${untimed} 无时间`}
        </p>
      )}
      <div className="saker-graph-timeline-actions flex items-center gap-1">
        {usable && (
          <>
            <Button
              size="icon-sm"
              variant="soft"
              aria-label={playing ? '暂停' : '播放'}
              title={playing ? '暂停' : '按入账顺序播放'}
              onClick={onTogglePlay}
            >
              {playing ? <Pause className="size-4" /> : <Play className="size-4" />}
            </Button>
            <Button
              size="sm"
              variant="ghost"
              className="saker-nums px-2"
              aria-label={`当前播放速度 ${speed} 倍，切换速度`}
              title="切换播放速度：1×、2×、4×"
              onClick={onCycleSpeed}
            >
              {speed}×
            </Button>
            <Button
              size="sm"
              variant="ghost"
              className="gap-1.5"
              disabled={cursor === null && !playing}
              aria-label="回到最新"
              title="回到最新：显示全部已入账节点"
              onClick={() => onCursor(null)}
            >
              <SkipForward className="size-4 shrink-0" />
              <span className="saker-graph-timeline-latest-label">最新</span>
            </Button>
          </>
        )}
        <Button
          size="icon-sm"
          variant="ghost"
          aria-label="收起时间轴"
          aria-expanded={true}
          aria-controls={BODY_ID}
          title="收起时间轴"
          onClick={onClose}
        >
          <ChevronDown className="size-4" />
        </Button>
      </div>
      {usable ? (
          <div className="saker-graph-timeline-track grid min-w-0 grid-cols-[auto_minmax(0,1fr)_auto] items-center gap-2.5">
            <span className="saker-graph-timeline-endpoint saker-nums whitespace-nowrap font-mono text-[11px] text-ink-3">{firstLabel}</span>
            <input
              type="range"
              min={0}
              max={last}
              step={1}
              value={value}
              onChange={(event) => {
                const next = Number(event.target.value)
                onCursor(next >= last ? null : next)
              }}
              aria-label="按入账顺序揭示节点"
              aria-valuetext={`第 ${value + 1} 条，共 ${total} 条，${atLabel}`}
              className="saker-graph-timeline-range block h-6 w-full min-w-0 cursor-pointer"
              style={{ '--timeline-progress': `${(value / last) * 100}%` } as CSSProperties}
            />
            <span className="saker-graph-timeline-endpoint saker-nums whitespace-nowrap font-mono text-[11px] text-ink-3">{lastLabel}</span>
          </div>
        ) : (
          <p className="saker-graph-timeline-track text-caption text-ink-3">
            {disabledReason ?? '没有可排序的入账时间，所有节点按当前顺序显示。'}
            {untimed > 0 && `（${untimed} 个节点没有入账时间，始终显示）`}
          </p>
        )}
    </div>
  )
}
