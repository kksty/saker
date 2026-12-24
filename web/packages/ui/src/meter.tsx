import { cn } from '@cyber/theme'

export type MeterTone = 'primary' | 'success' | 'warning' | 'caution' | 'destructive' | 'info'

const meterTone: Record<MeterTone, string> = {
  primary: 'bg-primary-solid',
  success: 'bg-success',
  warning: 'bg-warning',
  caution: 'bg-caution',
  destructive: 'bg-destructive',
  info: 'bg-info',
}

export interface MeterProps {
  value: number
  max?: number
  tone?: MeterTone
  className?: string
  'aria-label'?: string
}

export function Meter({ value, max = 100, tone = 'primary', className, ...aria }: MeterProps) {
  const pct = max <= 0 ? 0 : Math.max(0, Math.min(100, (value / max) * 100))
  return (
    <div
      role="progressbar"
      aria-valuenow={value}
      aria-valuemin={0}
      aria-valuemax={max}
      {...aria}
      className={cn('h-1.5 w-full overflow-hidden rounded-full bg-surface-3', className)}
    >
      <div
        className={cn('h-full rounded-full transition-all', meterTone[tone])}
        style={{ width: `${pct}%` }}
      />
    </div>
  )
}
