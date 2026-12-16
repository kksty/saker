import { useEffect, useLayoutEffect, useState, type ReactNode } from 'react'
import { QuickSwitch, type Destination } from './QuickSwitch'
import { Search, Menu, PanelLeftClose, PanelLeftOpen } from 'lucide-react'
import { useTheme } from '@cyber/theme'
import { Button, Sheet, SheetContent, SheetDescription, SheetTitle, SheetTrigger, ThemeToggle } from '@cyber/ui'
import { Brand } from './Brand'

export function RailNavigation({ label, grouped, children }: { label: string; grouped?: boolean; children: ReactNode }) {
  return (
    <nav aria-label={label} className={`min-h-0 flex-1 overflow-y-auto overscroll-contain px-3 pb-4 ${grouped ? 'space-y-5' : 'space-y-1'}`}>
      {children}
    </nav>
  )
}

export function ConsoleRailPreferences({ children }: { children: ReactNode }) {
  const { isDark, toggle } = useTheme()
  return (
    <div className="saker-preferences flex items-center gap-2">
      <nav aria-label="控制台设置" className="min-w-0 flex-1">
        {children}
      </nav>
      <ThemeToggle
        isDark={isDark}
        onToggle={toggle}
        toLightLabel="切换到浅色"
        toDarkLabel="切换到深色"
        className="size-10 rounded-lg border border-hairline bg-surface-2 hover:bg-surface-3"
      />
    </div>
  )
}

/** The shell's first tab stop: jump past the rail and its repeated navigation
 *  into the page's <main> landmark (Page renders it with `tabIndex={-1}`). */
function SkipLink() {
  return (
    <a href="#saker-main" className="saker-skip-link">
      跳到主要内容
    </a>
  )
}

/** Both workspaces share the same rail; on small screens it becomes a modal
 * drawer so the operator can still use the page at its full width.
 *
 * The drawer is a Radix dialog, which already supplies the platform modal
 * semantics (focus containment, inert background, Esc/dismiss, focus return to
 * the trigger). What this shell adds is the landmark structure — skip link,
 * header for the compact bar, labelled aside for the rail — and scroll
 * containment so a gesture inside the open drawer cannot chain to the page. */
export function ConsoleRail({ title, active, context, projectName, destinations, onExpandedChange, children, footer }: {
  title: string
  active: string
  context?: ReactNode
  projectName?: string
  destinations?: () => Destination[]
  onExpandedChange?: (expanded: boolean) => void
  children: ReactNode
  footer: ReactNode
}) {
  const [open, setOpen] = useState(false)
  const [searching, setSearching] = useState(false)
  const searchable = Boolean(destinations)
  useEffect(() => {
    if (!searchable) return
    function shortcut(event: KeyboardEvent) {
      if (event.defaultPrevented || event.isComposing || !(event.metaKey || event.ctrlKey)
        || event.altKey || event.shiftKey || event.key.toLowerCase() !== 'k') return
      if (document.querySelector('[role="dialog"], [role="alertdialog"], [role="listbox"][data-state="open"]')
        || (event.target instanceof Element && event.target.closest('textarea, input, [contenteditable], .xterm'))) return
      event.preventDefault()
      setSearching(true)
    }
    window.addEventListener('keydown', shortcut)
    return () => window.removeEventListener('keydown', shortcut)
  }, [searchable])
  const [compact, setCompact] = useState(() => {
    try { return localStorage.getItem('saker.rail.compact') === '1' } catch { return false }
  })
  useEffect(() => { setOpen(false) }, [active])
  useLayoutEffect(() => {
    // Guarded: tests and restricted embeds can render the shell without
    // matchMedia, and the drawer must not fail just because the breakpoint is
    // unavailable.
    if (typeof window.matchMedia !== 'function') return
    const wide = window.matchMedia('(min-width: 1024px)')
    const resize = () => {
      if (wide.matches) setOpen(false)
      onExpandedChange?.(wide.matches && !compact)
    }
    resize()
    wide.addEventListener('change', resize)
    return () => wide.removeEventListener('change', resize)
  }, [compact, onExpandedChange])
  const contents = <>
    <div className="saker-rail-brand flex shrink-0 items-center gap-1.5 px-2.5 pb-4 pt-5 xl:gap-2.5 xl:px-4">
      <img aria-hidden="true" alt="" src="/static/saker-favicon.svg" width={36} height={36} />
      <Brand />
      <button
        type="button"
        aria-label={compact ? '展开侧栏' : '收起侧栏'}
        aria-expanded={!compact}
        onClick={() => {
          setCompact(!compact)
          try { localStorage.setItem('saker.rail.compact', compact ? '0' : '1') } catch { /* session only */ }
        }}
        className="ml-auto hidden size-8 items-center justify-center rounded-lg text-ink-3 hover:bg-surface-3 hover:text-ink focus-visible:ring-2 focus-visible:ring-ring lg:inline-flex"
      >
        {compact ? <PanelLeftOpen size={17} /> : <PanelLeftClose size={17} />}
      </button>
    </div>
    <div className="saker-rail-context">
      <div className="saker-eyebrow mx-3 mb-2 px-2.5 pt-3">{title}</div>
      {context && <div className="mx-3 mb-3 shrink-0">{context}</div>}
    </div>
    {searchable && <button type="button" className="saker-search-launch" onClick={() => setSearching(true)}
      title="搜索页面和项目 (Ctrl / ⌘ K)" aria-label="搜索页面和项目" aria-keyshortcuts="Control+k Meta+k">
      <Search size={15} aria-hidden="true" />
      <span className="saker-wide-label">快速切换</span>
      <kbd className="saker-wide-label ml-auto">{typeof navigator !== 'undefined' && /Mac/.test(navigator.platform) ? '⌘ K' : 'Ctrl K'}</kbd>
    </button>}
    {children}
    <div className="saker-rail-footer m-3 mt-auto shrink-0 border-t border-hairline pt-3">{footer}</div>
  </>
  return <>
    <SkipLink />
    {searching && destinations && <QuickSwitch items={destinations()} close={() => setSearching(false)} />}
    <header className="saker-rail flex h-[52px] shrink-0 items-center justify-between border-b border-hairline px-3.5 lg:hidden">
      <div className="flex min-w-0 items-center gap-2 pr-2">
        <img alt="" src="/static/saker-favicon.svg" width={30} height={30} />
        {projectName ? <span className="truncate text-sm font-semibold text-ink" title={projectName}>{projectName}</span> : <Brand width={104} />}
      </div>
      {searchable && <Button size="icon-sm" variant="ghost" aria-label="搜索页面和项目" className="ml-auto mr-2" onClick={() => setSearching(true)}><Search className="size-4" /></Button>}
      <Sheet open={open} onOpenChange={setOpen}>
        <SheetTrigger asChild><Button size="sm" variant="outline" className="gap-1.5" aria-label="打开导航"><Menu className="h-4 w-4" />导航</Button></SheetTrigger>
        <SheetContent side="left" closeLabel="关闭导航" className="saker-rail saker-drawer flex w-[280px] max-w-[85vw] flex-col gap-0 overscroll-contain p-0" style={{ paddingBottom: 'env(safe-area-inset-bottom, 0px)' }} onClick={event => {
          if (event.target instanceof Element && event.target.closest('nav button')) setOpen(false)
        }}>
          <SheetTitle className="sr-only">{title}导航</SheetTitle>
          <SheetDescription className="sr-only">选择页面；按 Escape 或关闭按钮返回工作区。</SheetDescription>
          {contents}
        </SheetContent>
      </Sheet>
    </header>
    <aside data-compact={compact} aria-label={`${title}导航`} className="saker-rail hidden w-[224px] shrink-0 flex-col border-r border-hairline lg:flex xl:w-[244px]" style={{ paddingBottom: 'env(safe-area-inset-bottom, 0px)' }}>{contents}</aside>
  </>
}
