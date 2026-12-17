import { createContext, useContext, useId, type ReactNode } from 'react'
import { ChevronRight } from 'lucide-react'
import { cn } from '@cyber/theme'
import { Callout } from '@cyber/ui'
import { useScrollMemory } from '@/lib/view-memory'

/**
 * Project-level chrome injected into every page header while a project is open:
 * the live board counters and the controls that act on the whole engagement
 * (pause/resume, new direction, run a round). The project shell no longer draws
 * a second title bar of its own — one banner per page.
 *
 * Header hierarchy (top → bottom, strongest → weakest):
 *   1. the page title           20px / 600 / ink-1
 *   2. the actions              one primary CTA, the rest outline / ghost
 *   3. the subtitle             12.5px / ink-2, capped to a readable measure
 *   4. the eyebrow + meta chips 11px / ink-3, mono for counters
 * The eye lands on the title, then the primary action, and only then reads the
 * supporting counters — the inverse of a header where everything is a chip.
 * A paused project adds one warning line under the subtitle (why it is paused,
 * and what 继续项目 will do): it explains the controls, it does not replace them.
 */
export interface ProjectChrome {
  stats?: ReactNode
  controls?: ReactNode
  error?: string
  projectName?: string
}

export const ProjectChromeContext = createContext<ProjectChrome | null>(null)

export const pageGutter = 'px-3.5 sm:px-6 lg:px-8 min-[2200px]:px-10'

/** Secondary sections share a wrapping header even inside narrow split panes. */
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
  /** The project's live stance, in the one slot that never moves: immediately
   *  after the page name. It answers "is this thing alive" on every page, so it
   *  must not sit among the reference counters that change once a session. */
  status?: ReactNode
  subtitle?: ReactNode
  /** Reference only: snapshot time, layout mode, token totals. One quiet line
   *  beside the actions — never a second row under the title. */
  meta?: ReactNode
  actions?: ReactNode
  children: ReactNode
  /** Views that manage their own scrolling (split panes) pass false. */
  scroll?: boolean
  className?: string
  /** The graph uses a shorter header to leave more height for the canvas. */
  headerClassName?: string
}

/** The frame every view sits in: one header row, then a body that owns the scroll. */
export function Page({ title, status, subtitle, meta, actions, children, scroll = true, className, headerClassName }: PageProps) {
  const chrome = useContext(ProjectChromeContext)
  // The reading position survives leaving and re-entering a view (docs/34 §2).
  // A page that owns its own panes (`scroll={false}`) opts out by not attaching
  // the ref — the hook is still mounted, so hooks never become conditional.
  const scrollRef = useScrollMemory<HTMLDivElement>()
  const headingID = useId()
  const hasTopRow = Boolean(chrome?.controls || actions)
  const hasMetaRow = Boolean(chrome?.stats || meta)
  return (
    // The page body is the app's one <main> landmark, and the shell's skip link
    // targets it by id. `tabIndex={-1}` lets the skip link move focus here
    // without adding a tab stop of its own.
    <main
      id="saker-main"
      tabIndex={-1}
      aria-labelledby={headingID}
      className="flex h-full min-h-0 min-w-0 flex-col focus:outline-none"
    >
      {/* One row, ordered by how often the eye needs it: where this is (11px
          project name, 20px page name), the live stance (the one chip that
          never moves), then reference (snapshot / layout / tokens) and finally
          the actions. A subtitle still gets its own line, because it is prose,
          not a counter. */}
      <header className={cn('saker-page-header flex shrink-0 flex-wrap items-center gap-x-6 gap-y-2 border-b border-hairline py-3.5', pageGutter, headerClassName)}>
        {/* A floor on the name column: without it the right-hand counters and
            actions (533px wide) keep their place and squeeze this column to 35px
            at 640, which printed the project name as 「应用…」. With the floor the
            header wraps instead: 640 → two rows, 768 and up → still one row. */}
        <div className="min-w-[9rem] flex-1">
          <div className="saker-page-heading flex min-w-0 flex-wrap items-center gap-x-2.5 gap-y-1">
            <span className="saker-page-context saker-eyebrow min-w-0 max-w-[16rem] truncate text-ink-3">
              {chrome ? (chrome.projectName || '项目工作区') : '全局控制台'}
            </span>
            {/* The separator belongs to the page name, not to the row: bound
                together they wrap as one unit, so a narrow header never spends
                a whole line on a slash that carries no information. */}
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
        // Stable handle for the acceptance scripts that check scroll memory
        // (docs/34 §2): only the page body that actually owns the scroll.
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

/**
 * A titled block inside a page. Cards stay flat: one hairline border and a
 * card tint carry the structure — no nesting of "card inside card inside card",
 * and no drop shadow stacked under a tinted header.
 *
 * Extra `<section>` attributes (`data-testid`, `aria-*`, `id`) pass through, so
 * a page that needs a stable test hook for its card can use the real card
 * component instead of hand-rolling a `saker-panel` section.
 */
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
