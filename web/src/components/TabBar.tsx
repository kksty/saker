import { useEffect, useRef, type ReactNode, type KeyboardEvent as ReactKeyboardEvent } from 'react'
import type { LucideIcon } from 'lucide-react'
import { cn } from '@cyber/theme'

export interface TabItem<T extends string = string> {
  id: T
  label: string
  icon?: LucideIcon
  count?: number | string
}

interface TabProps<T extends string> {
  tabs: readonly TabItem<T>[]
  tab: T
  onTab: (tab: T) => void
  ariaLabel: string
}

export function TabPanel({ panelId, tab, children }: { panelId: string; tab: string; children: ReactNode }) {
  return (
    <div id={panelId} role="tabpanel" aria-labelledby={panelId + '-' + tab}
      className="isolate min-h-0 min-w-0 flex-1 overflow-hidden">
      {children}
    </div>
  )
}

export function TabBar<T extends string>({
  tabs,
  tab,
  onTab,
  ariaLabel,
  panelId,
  vertical = false,
  local = false,
  disabled = false,
  tabId,
}: TabProps<T> & {
  panelId: string | ((tab: T) => string)
  tabId?: string
  vertical?: boolean
  local?: boolean
  disabled?: boolean
}) {
  const listRef = useRef<HTMLDivElement | null>(null)

  useEffect(() => {
    // A deep link or history traversal can select a tab outside the phone viewport.
    // Mounting a local tab strip should not scroll the surrounding form.
    if (local && listRef.current && listRef.current.scrollWidth <= listRef.current.clientWidth) return
    listRef.current?.querySelector<HTMLElement>('[aria-selected="true"]')?.scrollIntoView?.({ block: 'nearest', inline: 'nearest' })
  }, [tab, vertical, local])

  function select(next: number, focus: boolean) {
    if (disabled || tabs.length === 0) return
    const index = ((next % tabs.length) + tabs.length) % tabs.length
    if (focus) {
      const buttons = listRef.current?.querySelectorAll<HTMLButtonElement>('[role="tab"]')
      buttons?.[index]?.focus()
    }
    if (!local || tabs[index].id !== tab) onTab(tabs[index].id)
  }

  function onKeyDown(event: ReactKeyboardEvent<HTMLDivElement>) {
    if (event.defaultPrevented || event.altKey || event.ctrlKey || event.metaKey || event.shiftKey) return
    const current = tabs.findIndex((item) => item.id === tab)
    switch (event.key) {
      case vertical ? 'ArrowDown' : 'ArrowRight':
        event.preventDefault()
        select(current + 1, true)
        break
      case vertical ? 'ArrowUp' : 'ArrowLeft':
        event.preventDefault()
        select(current - 1, true)
        break
      case 'Home':
        event.preventDefault()
        select(0, true)
        break
      case 'End':
        event.preventDefault()
        select(tabs.length - 1, true)
        break
      default:
        break
    }
  }

  return (
    <div
      ref={listRef}
      role="tablist"
      aria-label={ariaLabel}
      aria-orientation={vertical ? 'vertical' : 'horizontal'}
      data-testid={local ? undefined : "view-tabs"}
      onKeyDown={onKeyDown}
      className={vertical
        ? 'saker-subnav flex flex-col'
        : local
        ? 'saker-tabs saker-local-tabs flex min-w-0 max-w-full items-center overflow-x-auto'
        : 'saker-tabs flex shrink-0 items-center gap-1 overflow-x-auto border-b border-hairline bg-card px-3.5 sm:px-6 lg:px-8'}
    >
      {tabs.map((item) => {
        const active = item.id === tab
        const panel = typeof panelId === 'function' ? panelId(item.id) : panelId
        return (
          <button
            key={item.id}
            type="button"
            role="tab"
            id={panel && `${tabId ?? panel}-${item.id}`}
            aria-controls={panel}
            disabled={disabled}
            aria-selected={active}
            tabIndex={active ? 0 : -1}
            data-testid={`tab-${item.id}`}
            onClick={() => { if (!active) onTab(item.id) }}
            className={cn(
              'relative inline-flex min-h-11 shrink-0 items-center gap-1.5 px-3 text-ui transition-colors focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-ring/50',
              active ? 'font-semibold text-ink' : 'text-ink-3 hover:bg-surface-2 hover:text-ink',
              active && !vertical && 'after:absolute after:inset-x-2 after:bottom-0 after:rounded-t after:bg-primary',
            )}
          >
            {item.icon && <item.icon aria-hidden="true" className={cn('size-4', active ? 'text-primary' : 'text-ink-3')} />}
            {item.label}
            {item.count != null && <span className="saker-tab-count saker-nums">{item.count}</span>}
          </button>
        )
      })}
    </div>
  )
}
