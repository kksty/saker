import { useEffect, useId, useRef, useState } from 'react'
import { ChevronDown } from 'lucide-react'
import type { BoardResponse } from '@/lib/types'
import { fmtInt } from '@/lib/format'

export function MetaRule({ className = '' }: { className?: string }) {
  return <span className={`mx-2.5 h-3.5 w-px shrink-0 bg-hairline ${className}`} aria-hidden />
}

const TRIGGER =
  'group inline-flex h-6 shrink-0 items-center gap-1 whitespace-nowrap rounded-sm font-mono text-[11px] text-ink-3 outline-none transition-colors hover:text-ink focus-visible:ring-2 focus-visible:ring-ring/50 focus-visible:ring-offset-2 focus-visible:ring-offset-background'

function Row({
  label,
  value,
  tone,
  dot,
}: {
  label: string
  value: string
  tone?: string
  dot?: boolean
}) {
  return (
    <>
      <span className="flex items-center gap-1.5 text-ink-3">
        {dot && <span className="h-1.5 w-1.5 shrink-0 rounded-full bg-primary" aria-hidden />}
        {label}
      </span>
      <span className={`text-right font-mono tabular-nums ${tone ?? 'text-ink-2'}`}>{value}</span>
    </>
  )
}

export function BoardSummary({
  board,
  running,
  loadedNodes,
  totalNodes,
}: {
  board?: BoardResponse
  running: number
  loadedNodes?: number
  totalNodes: number
}) {
  const panelID = useId()
  const wrapRef = useRef<HTMLSpanElement>(null)
  const [open, setOpen] = useState(false)
  const [hovering, setHovering] = useState(false)
  const [suppressed, setSuppressed] = useState(false)
  const touchAt = useRef(0)
  const snapshot = loadedNodes === undefined ? '节点数未读全' : `${loadedNodes}/${totalNodes} 节点`

  useEffect(() => {
    const onKeyDown = (event: KeyboardEvent) => {
      if (event.key !== 'Escape') return
      setOpen(false)
      setSuppressed(true)
    }
    const onPointerDown = (event: PointerEvent) => {
      const wrap = wrapRef.current
      if (wrap && event.target instanceof Node && wrap.contains(event.target)) return
      setOpen(false)
      setSuppressed(true)
    }
    document.addEventListener('keydown', onKeyDown, true)
    document.addEventListener('pointerdown', onPointerDown, true)
    return () => {
      document.removeEventListener('keydown', onKeyDown, true)
      document.removeEventListener('pointerdown', onPointerDown, true)
    }
  }, [])

  const expanded = !suppressed && (open || hovering)
  const panelClass = suppressed
    ? 'pointer-events-none opacity-0'
    : expanded
      ? 'pointer-events-auto opacity-100'
      : 'pointer-events-none opacity-0 group-focus-within:pointer-events-auto group-focus-within:opacity-100'

  return (
    <span
      ref={wrapRef}
      className="group relative inline-flex items-center"
      onFocus={() => setSuppressed(false)}
      onPointerEnter={(event) => {
        if (event.pointerType !== 'mouse') return
        setHovering(true)
        setSuppressed(false)
      }}
      onPointerLeave={(event) => {
        if (event.pointerType === 'mouse') setHovering(false)
      }}
      data-testid="board-counts"
      data-suppressed={suppressed ? 'true' : undefined}
    >
      <button
        type="button"
        className={TRIGGER}
        aria-controls={panelID}
        aria-describedby={panelID}
        onPointerDown={(event) => {
          if (event.pointerType !== 'touch') return
          touchAt.current = Date.now()
          setSuppressed(false)
          setOpen(true)
        }}
        onClick={() => {
          if (Date.now() - touchAt.current < 700) return
          setSuppressed(open)
          setOpen(!open)
        }}
        title={`账本计数：意图 ${fmtInt(board?.intents.total)} · 事实 ${fmtInt(board?.facts.total)}；点开看证据、在跑与快照节点`}
      >
        <span>账本</span>
        <ChevronDown
          aria-hidden
          className={`h-3.5 w-3.5 text-ink-3 transition-transform motion-reduce:transition-none ${expanded ? 'rotate-180' : suppressed ? '' : 'group-focus-within:rotate-180'}`}
        />
      </button>
      <div
        id={panelID}
        role="group"
        aria-label="账本计数"
        data-testid="board-counts-panel"
        className={`absolute left-0 top-full z-30 w-60 rounded-lg border border-hairline bg-popover p-2.5 text-[11px] shadow-elevated transition-opacity motion-reduce:transition-none lg:left-auto lg:right-0 ${panelClass}`}
      >
        <div className="grid grid-cols-[auto_1fr] gap-x-4 gap-y-1.5">
          <Row label="意图" value={fmtInt(board?.intents.total)} />
          <Row label="事实" value={fmtInt(board?.facts.total)} />
          <Row label="证据" value={fmtInt(board?.evidence)} />
          <Row label="在跑" value={String(running)} dot={running > 0} tone={running > 0 ? 'text-primary' : undefined} />
          <Row label="快照已载" value={snapshot} />
        </div>
      </div>
      <span className="sr-only">快照已载 {snapshot}</span>
    </span>
  )
}

export function BoardCounters({ board, running }: { board?: BoardResponse; running: number }) {
  return (
    <div className="flex items-center text-[11px] leading-4 text-ink-3">
      <span className="inline-flex items-baseline gap-1.5">
        意图
        <b className="font-mono text-[11px] font-semibold tabular-nums text-ink-2">{fmtInt(board?.intents.total)}</b>
      </span>
      <MetaRule />
      <span className="inline-flex items-baseline gap-1.5">
        事实
        <b className="font-mono text-[11px] font-semibold tabular-nums text-ink-2">{fmtInt(board?.facts.total)}</b>
      </span>
      <MetaRule />
      <span className="inline-flex items-baseline gap-1.5">
        证据
        <b className="font-mono text-[11px] font-semibold tabular-nums text-ink-2">{fmtInt(board?.evidence)}</b>
      </span>
      <MetaRule />
      <span className="inline-flex items-baseline gap-1.5">
        在跑
        <b
          className={`font-mono text-[11px] font-semibold tabular-nums ${running > 0 ? 'text-primary' : 'text-ink-2'}`}
        >
          {running}
        </b>
      </span>
    </div>
  )
}
