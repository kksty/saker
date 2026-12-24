import { createContext, useContext, useId, type ReactNode } from 'react'
import { ChevronRight } from 'lucide-react'
import { cn } from '@cyber/theme'
import { Callout } from '@cyber/ui'
import { useScrollMemory } from '@/lib/view-memory'

export interface ProjectChrome {
  stats?: ReactNode
  controls?: ReactNode
  error?: string
  projectName?: string
}

export const ProjectChromeContext = createContext<ProjectChrome | null>(null)

export const pageGutter = 'px-3.5 sm:px-6 lg:px-8 min-[2200px]:px-10'

export function DetailSection({ label, extra, children }: { label: string; extra?: ReactNode; children: ReactNode }) {
  return (
    <section className="mt-3 min-w-0 border-t border-hairline pt-3 first:mt-0 first:border-t-0 first:pt-0">
      <div className="mb-2 flex min-w-0 flex-wrap items-center gap-x-2 gap-y-1">
        <h3 className="saker-break text-caption font-semibold text-ink">{label}</h3>
        {extra && <div className="saker-break ml-auto min-w-0 max-w-full text-xs text-ink-3">{extra}</div>}
      </div>
      {children}
    </section>
  )
}

interface PageProps {
  title: string
  status?: ReactNode
  subtitle?: ReactNode
  meta?: ReactNode
  actions?: ReactNode
  children: ReactNode
  scroll?: boolean
  className?: string
  headerClassName?: string
}

export function Page({ title, status, subtitle, meta, actions, children, scroll = true, className, headerClassName }: PageProps) {
  const chrome = useContext(ProjectChromeContext)
  const scrollRef = useScrollMemory<HTMLDivElement>()
  const headingID = useId()
  const hasTopRow = Boolean(chrome?.controls || actions)
  const hasMetaRow = Boolean(chrome?.stats || meta)
  return (
    <main
      id="saker-main"
      tabIndex={-1}
      aria-labelledby={headingID}
      className="flex h-full min-h-0 min-w-0 flex-col focus:outline-none"
    >
      { }
      <header className={cn('saker-page-header flex shrink-0 flex-wrap items-center gap-x-6 gap-y-2 border-b border-hairline py-3.5', pageGutter, headerClassName)}>
        { }
        <div className="min-w-[9rem] flex-1">
          <div className="saker-page-heading flex min-w-0 flex-wrap items-center gap-x-2.5 gap-y-1">
            <span className="saker-page-context saker-eyebrow min-w-0 max-w-[16rem] truncate text-ink-3">
              {chrome ? (chrome.projectName || '项目工作区') : '全局控制台'}
            </span>
            { }
            <span className="inline-flex shrink-0 items-center gap-x-2.5">
              <ChevronRight aria-hidden="true" className="saker-page-separator size-3.5" />
              <h1 id={headingID} className="saker-page-title min-w-0 break-words font-semibold tracking-tight text-ink">{title}</h1>
            </span>
            {status}
          </div>
          {subtitle && (
            <div className="saker-subtitle mt-1 max-w-[760px]">{subtitle}</div>
          )}
        </div>
        {(hasTopRow || hasMetaRow) && (
          <div className="saker-page-tools flex min-w-0 flex-wrap items-center gap-x-3 gap-y-2 xl:ml-auto">
            {hasMetaRow && (
              <div className="saker-page-meta flex min-w-0 flex-wrap items-center gap-x-2 gap-y-1 text-[11px] leading-4">
                {chrome?.stats}
                {meta}
              </div>
            )}
            {hasTopRow && (
              <div className="saker-page-actions flex min-w-0 flex-wrap items-center gap-2.5">
                {chrome?.controls}
                {actions}
              </div>
            )}
          </div>
        )}

      </header>
      {chrome?.error && (
        <div className={cn('shrink-0 pt-4', pageGutter)} role="alert">
          <Callout tone="destructive">{chrome.error}</Callout>
        </div>
      )}
      <div
        ref={scroll ? scrollRef : null}
        data-testid={scroll ? 'page-scroll' : undefined}
        className={cn(
          'min-h-0 min-w-0 flex-1',
          scroll ? cn('overflow-y-auto py-4 sm:py-5 min-[2200px]:py-6', pageGutter) : 'overflow-hidden',
          className,
        )}
      >
        {children}
      </div>
    </main>
  )
}

export function Panel({
  title,
  extra,
  children,
  className,
  bodyClassName,
  ...rest
}: {
  title?: ReactNode
  extra?: ReactNode
  children: ReactNode
  className?: string
  bodyClassName?: string
} & Omit<React.HTMLAttributes<HTMLElement>, 'title' | 'children'>) {
  return (
    <section {...rest} className={cn('saker-panel min-w-0 rounded-xl', className)}>
      {(title || extra) && (
        <header className="saker-panel-header flex flex-wrap items-center gap-2 border-b border-hairline px-4 py-3">
          {typeof title === 'string'
            ? <h2 className="saker-section-title min-w-0">{title}</h2>
            : <div className="saker-section-title min-w-0">{title}</div>}
          {extra && <div className="ml-auto flex min-w-0 max-w-full flex-wrap items-center gap-2">{extra}</div>}
        </header>
      )}
      <div className={cn('p-4', bodyClassName)}>{children}</div>
    </section>
  )
}
