import { cn } from '@cyber/theme'
import { isPhaseActive, phaseOf, PHASE_LABEL } from '@/lib/decider'
import type { DeciderStatus } from '@/lib/types'

/** A page may still hold the previous response after a refresh failed. */
export function ProjectPhase({ decider, unavailable }: { decider?: DeciderStatus; unavailable?: boolean }) {
  const phase = phaseOf(decider)
  const live = !unavailable && isPhaseActive(phase)
  const label = unavailable ? '状态待更新' : Object.hasOwn(PHASE_LABEL, phase) ? PHASE_LABEL[phase] : phase
  return (
    <span role="status" className="inline-flex min-w-0 max-w-full items-center gap-1.5 rounded-full border border-hairline bg-surface-1/70 px-2 py-0.5 text-xs leading-5 text-ink-2">
      <span
        aria-hidden="true"
        className={cn(
          'h-1.5 w-1.5 shrink-0 rounded-full',
          live ? 'motion-safe:animate-pulse bg-info'
            : unavailable || phase === 'paused' ? 'bg-warning'
            : phase === 'blocked' ? 'bg-caution' : 'bg-ink-3/50',
        )}
      />
      <span className="truncate" title={label}>{label}</span>
    </span>
  )
}
