import type { ReactNode } from 'react'
import { AlertCircle, CheckCircle } from 'lucide-react'
import { cn } from '@cyber/theme'

export interface ResultLineProps {
  ok: boolean
  title?: string
  className?: string
  children: ReactNode
}

export function ResultLine({ ok, title, className, children }: ResultLineProps) {
  const Icon = ok ? CheckCircle : AlertCircle
  return (
    <span
      className={cn(
        'flex min-w-0 items-center gap-1.5 text-xs',
        ok ? 'text-primary' : 'text-destructive',
        className,
      )}
    >
      <Icon className="h-3.5 w-3.5 shrink-0" />
      <span className={cn('min-w-0', title && 'truncate')} title={title}>
        {children}
      </span>
    </span>
  )
}
