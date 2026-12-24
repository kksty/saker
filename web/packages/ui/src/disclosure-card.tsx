import { useState, type ReactNode } from 'react'
import { ChevronDown, ChevronRight } from 'lucide-react'
import { cn } from '@cyber/theme'

export interface DisclosureCardProps {
  header: ReactNode
  defaultExpanded?: boolean
  expanded?: boolean
  onToggle?: (expanded: boolean) => void
  animated?: boolean
  collapsedPreview?: ReactNode
  className?: string
  headerClassName?: string
  bodyClassName?: string
  children: ReactNode
}

export function DisclosureCard({
  header,
  defaultExpanded = false,
  expanded: controlledExpanded,
  onToggle,
  animated = false,
  collapsedPreview,
  className,
  headerClassName,
  bodyClassName,
  children,
}: DisclosureCardProps) {
  const [internalExpanded, setInternalExpanded] = useState(defaultExpanded)
  const isExpanded = controlledExpanded ?? internalExpanded

  const toggle = () => {
    const next = !isExpanded
    if (controlledExpanded === undefined) setInternalExpanded(next)
    onToggle?.(next)
  }

  const Chevron = isExpanded ? ChevronDown : ChevronRight

  return (
    <div className={cn('overflow-hidden rounded-lg border', className)}>
      <button
        type="button"
        aria-expanded={isExpanded}
        onClick={toggle}
        className={cn(
          'flex w-full min-w-0 cursor-pointer items-center gap-2 px-3 py-2 text-left text-xs transition-colors hover:bg-accent/50',
          headerClassName,
        )}
      >
        <span className="flex min-w-0 flex-1 items-center gap-2">{header}</span>
        <Chevron className="h-3 w-3 shrink-0 text-muted-foreground" />
      </button>

      {animated ? (
        <div
          className={cn(
            'grid transition-[grid-template-rows] duration-200 ease-in-out',
            isExpanded ? 'grid-rows-[1fr]' : 'grid-rows-[0fr]',
          )}
        >
          <div className={cn('overflow-hidden', bodyClassName)}>{children}</div>
        </div>
      ) : isExpanded ? (
        <div className={bodyClassName}>{children}</div>
      ) : (
        (collapsedPreview ?? null)
      )}
    </div>
  )
}
