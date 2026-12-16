import * as React from 'react'
import { cn } from '@cyber/theme'

export interface ChipProps extends React.ButtonHTMLAttributes<HTMLButtonElement> {
  active?: boolean
}

/** Independent, wrapping filters for tags and other variable-length lists. */
export const Chip = React.forwardRef<HTMLButtonElement, ChipProps>(
  ({ active = false, className, type = 'button', ...props }, ref) => (
    <button
      ref={ref}
      type={type}
      aria-pressed={active}
      className={cn(
        'inline-flex min-h-8 min-w-0 max-w-full items-center justify-center gap-1.5 rounded-lg border px-2.5 py-1 text-[13px] font-medium leading-5 [overflow-wrap:anywhere] transition-colors disabled:cursor-not-allowed disabled:opacity-50',
        'focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring/50 focus-visible:ring-offset-1 focus-visible:ring-offset-background',
        active
          ? 'border-primary/45 bg-primary/10 text-ink shadow-[inset_0_-2px_0_var(--primary)]'
          : 'border-border bg-transparent text-ink-2 hover:border-ink-3/40 hover:bg-surface-2 hover:text-ink',
        className,
      )}
      {...props}
    />
  )
)
Chip.displayName = 'Chip'
