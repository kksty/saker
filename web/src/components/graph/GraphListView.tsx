import { useEffect, useMemo, useRef, useState } from 'react'
import type { KeyboardEvent as ReactKeyboardEvent } from 'react'
import { Button, EmptyState } from '@cyber/ui'
import type { GraphModel, GraphNode } from '@/graph/model'
import { isRevealed, type TimelineGate } from '@/graph/timeline'
import { graphNodeOrder } from '@/lib/graph-filter'
import { INTENT_STOPPED_LABEL } from '@/graph/status'
import { statusLabel } from '@/lib/format'
import { doneDeclaredByShort } from '@/lib/settle'
import { focusGraphCanvas } from './focus'

function typeText(node: GraphNode): string {
  switch (node.type) {
    case 'project':
      return '项目'
    case 'fact':
      return node.kind || '未分类'
    case 'step':
      return '意图'
    case 'goal':
      return '目标'
    case 'boundary':
      return '边界引用'
    default:
      return node.type
  }
}

function stateText(node: GraphNode): string {
  if (node.subagent) return node.subagent.statusLabel
  if (node.type === 'project') return '—'
  if (node.type === 'fact') return node.withdrawn ? '已撤回' : '—'
  if (node.type === 'goal') return node.status === 'met' ? '已达成' : '未达成'
  if (node.stopped) return INTENT_STOPPED_LABEL
  const intent = node.meta?.intent
  const declared = intent?.done_declared_by
  if (declared && node.status === 'done') {
    return `${statusLabel(node.status)} · ${doneDeclaredByShort(declared)}${intent?.done_receipt_stale ? ' · 依据已变' : ''}`
  }
  return statusLabel(node.status)
}

function originText(node: GraphNode): string {
  switch (node.origin) {
    case 'commander':
      return '指挥官'
    case 'operator':
      return '操作员'
    case 'executor':
      return '执行者'
    default:
      return '—'
  }
}

function rowID(index: number): string {
  return `graph-list-row-${index}`
}



export function GraphListView({
  model,
  timeGate,
  selected,
  matches,
  activeMatch,
  onSelect,
  onClose,
}: {
  model: GraphModel
  timeGate?: TimelineGate | null
  selected: string | null
  matches?: Set<string> | null
  activeMatch?: string | null
  onSelect: (id: string | null) => void
  onClose: () => void
}) {
  const rows = useMemo(
    () => graphNodeOrder(model.nodes.filter((node) => node.type !== 'ghost')),
    [model],
  )
  const ordered = useMemo(() => timeGate ? rows.filter((node) => isRevealed(timeGate, node.id)) : rows, [rows, timeGate])
  const containerRef = useRef<HTMLDivElement | null>(null)
  const selectedIndex = selected ? ordered.findIndex((node) => node.id === selected) : -1
  const [active, setActive] = useState(() => (selectedIndex >= 0 ? selectedIndex : 0))

  useEffect(() => {
    if (selectedIndex >= 0) setActive(selectedIndex)
  }, [selectedIndex])

  useEffect(() => {
    setActive((current) => (ordered.length === 0 ? 0 : Math.min(current, ordered.length - 1)))
  }, [ordered.length])

  useEffect(() => {
    if (!activeMatch) return
    const index = ordered.findIndex((node) => node.id === activeMatch)
    if (index >= 0) setActive(index)
  }, [activeMatch, ordered])

  useEffect(() => {
    containerRef.current?.focus()
  }, [])

  useEffect(() => {
    if (typeof document === 'undefined' || ordered.length === 0) return
    document.getElementById(rowID(active))?.scrollIntoView({ block: 'nearest' })
  }, [active, ordered.length])

  const move = (delta: number) => {
    if (ordered.length === 0) return
    setActive((current) => Math.max(0, Math.min(ordered.length - 1, current + delta)))
  }

  const onKeyDown = (event: ReactKeyboardEvent<HTMLDivElement>) => {
    switch (event.key) {
      case 'ArrowDown':
        event.preventDefault()
        move(1)
        break
      case 'ArrowUp':
        event.preventDefault()
        move(-1)
        break
      case 'PageDown':
        event.preventDefault()
        move(10)
        break
      case 'PageUp':
        event.preventDefault()
        move(-10)
        break
      case 'Home':
        event.preventDefault()
        setActive(0)
        break
      case 'End':
        event.preventDefault()
        setActive(Math.max(ordered.length - 1, 0))
        break
      case 'Enter': {
        event.preventDefault()
        const node = ordered[active]
        if (node) onSelect(node.id)
        break
      }
      case 'Escape':
        event.preventDefault()
        onClose()
        focusGraphCanvas()
        break
      default:
        break
    }
  }

  return (
    <div
      className="pointer-events-auto absolute inset-0 z-10 flex flex-col bg-background/95 backdrop-blur"
      data-testid="graph-list-view"
    >
      <div className="flex items-center gap-2 border-b border-hairline bg-card/95 px-3 py-2.5">
        <span className="saker-section-title shrink-0">节点列表</span>
        <span className="min-w-0 truncate text-[12px] text-ink-3">
          <span className="saker-nums font-mono font-semibold text-ink-2">{ordered.length}</span> 个节点 · 画布的键盘等价入口
        </span>
        <span className="saker-graph-list-hint ml-auto shrink-0 text-[11px] text-ink-3">
          ↑↓ 选择 · Enter 打开 · Esc 返回画布
        </span>
        <Button
          size="xs"
          variant="ghost"
          className="shrink-0"
          onClick={() => {
            onClose()
            focusGraphCanvas()
          }}
          title="返回画布（Esc）"
        >
          关闭
        </Button>
      </div>
      { }
      <div
        aria-hidden="true"
        className="flex shrink-0 items-center gap-2 border-b border-hairline bg-card/80 px-2.5 py-1 text-[10px] uppercase tracking-wide text-ink-3/80"
      >
        <span className="w-[112px] shrink-0">类型</span>
        <span className="min-w-0 flex-1">节点</span>
        <span className="w-[76px] shrink-0 text-right">状态</span>
        <span className="w-[104px] shrink-0 truncate">发起者</span>
        <span className="saker-graph-list-id w-[136px] shrink-0">ID</span>
      </div>
      <div
        ref={containerRef}
        role="listbox"
        aria-label="图谱节点列表"
        aria-activedescendant={ordered.length > 0 ? rowID(active) : undefined}
        tabIndex={0}
        onKeyDown={onKeyDown}
        className="saker-scroll min-h-0 flex-1 overflow-y-auto px-2 py-1.5 outline-none focus-visible:ring-1 focus-visible:ring-ring"
      >
        {ordered.length === 0 ? (
          <EmptyState
            compact
            className="py-10"
            title="这个快照里还没有可列出的节点。"
            description="图里出现意图或事实后，会在这里按与画布键盘导航相同的顺序列出。"
          />
        ) : (
          ordered.map((node, index) => {
            const isActive = index === active
            const isSelected = node.id === selected
            const isMatch = Boolean(matches?.has(node.id))
            const isActiveMatch = node.id === activeMatch
            return (
              <div
                key={node.id}
                id={rowID(index)}
                role="option"
                aria-selected={isSelected}
                aria-current={isActive ? 'true' : undefined}
                onClick={() => {
                  setActive(index)
                  onSelect(node.id)
                }}
                onMouseEnter={() => setActive(index)}
                className={`flex h-9 cursor-pointer items-center gap-2 rounded-md px-2.5 text-[12px] transition-colors [contain-intrinsic-size:2.25rem] [content-visibility:auto] ${
                  isSelected
                    ? 'bg-primary/[0.09] text-ink shadow-[inset_2px_0_0_var(--primary)]'
                    : isActiveMatch
                      ? 'bg-info/[0.10] text-ink shadow-[inset_2px_0_0_var(--info)]'
                      : isActive
                        ? 'bg-surface-2 text-ink'
                        : 'text-ink-2 hover:bg-surface-2/70 hover:text-ink'
                }`}
              >
                <span className="w-[112px] shrink-0 truncate font-mono text-[11px] text-ink-3">
                  {typeText(node)}
                </span>
                <span className="min-w-0 flex-1 truncate">
                  {node.label || '（无标题）'}
                  {isMatch && (
                    <span className="ml-1.5 rounded bg-info/12 px-1.5 py-0.5 text-[11px] text-info">命中</span>
                  )}
                </span>
                <span className="w-[76px] shrink-0 truncate text-right text-[11px] text-ink-3">
                  {stateText(node)}
                </span>
                <span
                  className="w-[104px] shrink-0 truncate text-[11px] text-ink-3"
                  title={originText(node)}
                >
                  {originText(node)}
                </span>
                <span
                  className="saker-graph-list-id w-[136px] shrink-0 truncate font-mono text-[11px] text-ink-3/80"
                  title={node.id}
                >
                  {node.id}
                </span>
              </div>
            )
          })
        )}
      </div>
    </div>
  )
}
