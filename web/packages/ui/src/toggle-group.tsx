import * as React from 'react'
import { cn } from '@cyber/theme'

interface ToggleGroupProps {
  value: string
  onValueChange: (value: string) => void
  children: React.ReactNode
  className?: string
  disabled?: boolean
  ariaLabel?: string
  'data-testid'?: string
}

function ToggleGroup({ value, onValueChange, children, className, disabled, ariaLabel, ...props }: ToggleGroupProps) {
  return (
    <div
      {...props}
      role="group"
      aria-label={ariaLabel}
      className={cn('inline-flex min-w-0 max-w-full flex-wrap items-stretch gap-1 rounded-xl border border-hairline bg-surface-2/70 p-1', className)}
    >
      {React.Children.map(children, (child) => {
        if (React.isValidElement<ToggleGroupItemProps>(child)) {
          return React.cloneElement(child, {
            active: child.props.value === value,
            onClick: () => !disabled && onValueChange(child.props.value),
            disabled,
          })
        }
        return child
      })}
    </div>
  )
}

interface ToggleGroupItemProps {
  value: string
  children: React.ReactNode
  className?: string
  title?: string
  active?: boolean
  onClick?: () => void
  disabled?: boolean
}

function ToggleGroupItem({ title, children, className, active, onClick, disabled }: ToggleGroupItemProps) {
  return (
    <button
      type="button"
      title={title}
      aria-pressed={active}
      onClick={onClick}
      disabled={disabled}
      className={cn(
        'inline-flex min-h-8 min-w-0 grow items-center justify-center gap-1.5 rounded-lg border px-2.5 py-1 text-[13px] leading-5 [overflow-wrap:anywhere] transition-colors',
        'focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring [&>svg]:shrink-0',
        active
          ? 'border-primary/30 bg-card font-semibold text-ink shadow-sm [&>svg]:text-primary'
          : 'border-transparent text-ink-2 hover:bg-surface-3 hover:text-ink',
        disabled && 'cursor-not-allowed opacity-40',
        className
      )}
    >
      {children}
    </button>
  )
}

export { ToggleGroup, ToggleGroupItem }
