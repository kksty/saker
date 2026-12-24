import type { ReactNode } from 'react'
import { cn } from '@cyber/theme'

export interface FieldProps {
  label: ReactNode
  hint?: ReactNode
  error?: ReactNode
  className?: string
  children: ReactNode
}

export function Field({ label, hint, error, className, children }: FieldProps) {
  return (
    <label className={cn('block space-y-1.5', className)}>
      <span className="block text-[12px] font-medium leading-4 text-ink-2">{label}</span>
      {children}
      {error ? (
        <span className="block text-[11px] leading-4 text-destructive">{error}</span>
      ) : hint ? (
        <span className="block text-[11px] leading-4 text-ink-3">{hint}</span>
      ) : null}
    </label>
  )
}
