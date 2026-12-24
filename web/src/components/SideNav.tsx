import { useEffect, useRef } from 'react'
import type { LucideIcon } from 'lucide-react'
import { cn } from '@cyber/theme'

export function SideNav({
  active,
  icon: Icon,
  label,
  onClick,
  onIntent,
  badge,
  badgeTitle,
  subpages,
}: {
  active: boolean
  icon: LucideIcon
  label: string
  onClick: () => void
  onIntent?: () => void
  badge?: number | string
  badgeTitle?: string
  subpages?: string
}) {
  const button = useRef<HTMLButtonElement>(null)
  useEffect(() => {
    if (active) button.current?.scrollIntoView?.({ block: 'nearest', inline: 'nearest' })
  }, [active])
  return (
    <button
      ref={button}
      type="button"
      title={subpages ? label + ' · ' + subpages : badgeTitle ? `${label} · ${badgeTitle}` : label}
      aria-current={active ? 'page' : undefined}
      onClick={onClick}
      onMouseEnter={onIntent}
      onFocus={onIntent}
      onPointerDown={onIntent}
      className={cn(
        'saker-nav-item group relative flex min-h-10 w-full items-center gap-2.5 rounded-lg px-3 py-1.5 text-left text-ui transition-colors min-[2200px]:min-h-11',
        'focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring/50',
        active ? 'font-semibold text-ink' : 'font-normal text-ink-2 hover:bg-surface-2 hover:text-ink',
      )}
    >
      <Icon aria-hidden="true" className={cn('h-4 w-4 shrink-0', active ? 'text-primary' : 'text-ink-3 group-hover:text-ink-2')} />
      <span className="min-w-0 flex-1 truncate">{label}</span>
      { }
      {typeof badge === 'string' ? (
        <span
          className="shrink-0 rounded-full border border-hairline px-1.5 py-0.5 text-[10px] leading-none text-ink-3"
          title={badgeTitle}
        >
          {badge}
        </span>
      ) : badge !== undefined && badge > 0 ? (
        <span
          title={badgeTitle}
          className="saker-nums rounded-full bg-warning/15 px-1.5 py-0.5 font-mono text-[11px] leading-none text-warning"
        >
          {badge}
        </span>
      ) : null}
    </button>
  )
}
