import { useEffect, useId, useRef, useState } from 'react'
import { CornerDownLeft, Search, type LucideIcon } from 'lucide-react'
import { Dialog, DialogContent, DialogDescription, DialogTitle } from '@cyber/ui'

export interface Destination {
  id: string
  label: string
  group: string
  icon: LucideIcon
  hint?: string
  current?: boolean
  select: () => void
}

export function matchDestinations(items: Destination[], query: string) {
  const terms = query.toLowerCase().trim().split(/\s+/)
  return items.filter(item => {
    const text = [item.label, item.group, item.hint].join(' ').toLowerCase()
    return terms.every(term => text.includes(term))
  })
}

export function QuickSwitch({ items, close }: { items: Destination[]; close: () => void }) {
  const [query, setQuery] = useState('')
  const [index, setIndex] = useState(0)
  const matches = matchDestinations(items, query)
  const active = Math.min(index, matches.length - 1)
  const list = useId()
  const origin = useRef(typeof document === 'undefined' ? null : document.activeElement)
  const selected = useRef<HTMLDivElement>(null)
  useEffect(() => { selected.current?.scrollIntoView?.({ block: 'nearest' }) }, [active, query])
  function go(item: Destination) {
    close()
    item.select()
  }
  return <Dialog open onOpenChange={open => { if (!open) close() }}>
    <DialogContent onCloseAutoFocus={event => {
      const previous = origin.current
      if (previous instanceof HTMLElement && previous.isConnected) {
        event.preventDefault()
        previous.focus({ preventScroll: true })
      }
    }} closeLabel="关闭快速切换" className="saker-switcher gap-0 overflow-hidden p-0 sm:max-w-lg">
      <DialogTitle className="sr-only">快速切换</DialogTitle>
      <DialogDescription className="sr-only">搜索页面、项目名称或 ID，按上下键选择，回车打开。</DialogDescription>
      <div className="flex items-center gap-3 border-b border-hairline px-5 pr-12">
        <Search className="size-5 shrink-0 text-ink-3" aria-hidden="true" />
        <input role="combobox" aria-expanded="true" aria-controls={list} aria-autocomplete="list"
          aria-activedescendant={active >= 0 ? list + '-' + active : undefined}
          className="h-15 min-w-0 flex-1 bg-transparent text-base outline-none placeholder:text-ink-3"
          autoComplete="off" aria-label="搜索页面和项目" placeholder="搜索页面、项目名称或 ID" value={query}
          onChange={event => { setQuery(event.target.value); setIndex(0) }}
          onKeyDown={event => {
            if (event.nativeEvent.isComposing || !matches.length) return
            if (event.key === 'Enter') {
              event.preventDefault()
              go(matches[active])
            } else if (event.key === 'ArrowDown' || event.key === 'ArrowUp') {
              event.preventDefault()
              setIndex((active + (event.key === 'ArrowDown' ? 1 : -1) + matches.length) % matches.length)
            }
          }} />
      </div>
      <div id={list} role="listbox" aria-label="页面和项目" className="max-h-[min(50dvh,26rem)] overflow-y-auto overscroll-contain p-2">
        {matches.map((item, i) => <div key={item.id} role="option" id={list + '-' + i} aria-selected={active === i}
          ref={i === active ? selected : null} onClick={() => go(item)}
          className="flex min-h-11 cursor-pointer items-center gap-3 rounded-lg px-3 py-2 text-sm text-ink-2 hover:bg-surface-2 aria-selected:bg-surface-3 aria-selected:text-ink">
          <item.icon aria-hidden="true" className={'size-4 shrink-0 ' + (i === active ? 'text-primary' : 'text-ink-3')} />
          <span className="min-w-0 flex-1 truncate" title={item.label}>{item.label}
            {item.hint && <span className="ml-2 font-mono text-xs text-ink-3">{item.hint}</span>}
          </span>
          <span className="shrink-0 text-xs text-ink-3">{item.current ? '当前' : item.group}</span>
          {active === i && <CornerDownLeft aria-hidden="true" className="size-3.5" />}
        </div>)}
      </div>
      {!matches.length && <p role="status" className="px-5 pb-6 text-center text-sm text-ink-2">没有匹配的页面或项目</p>}
      <div className="hidden gap-5 border-t border-hairline px-5 py-3 text-xs text-ink-3 sm:flex">
        <span>↑ ↓ 选择</span><span>Enter 打开</span><span>Esc 关闭</span>
      </div>
    </DialogContent>
  </Dialog>
}
