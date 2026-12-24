import { Bot, Terminal, UserRound } from 'lucide-react'
import { cn } from '@cyber/theme'
import type { ParticipantRole } from '@/lib/ioa'

export function SenderAvatar({
  role,
  className,
}: {
  role: ParticipantRole
  className?: string
}) {
  const Icon = role === 'operator' ? UserRound : role === 'commander' ? Bot : Terminal
  return (
    <span
      aria-hidden="true"
      className={cn(
        'flex h-6 w-6 shrink-0 items-center justify-center rounded-full border',
        role === 'operator'
          ? 'border-primary/30 bg-primary/12 text-primary'
          : role === 'commander'
            ? 'border-ai/25 bg-ai/12 text-ai'
            : 'border-hairline bg-surface-2 text-ink-2',
        className,
      )}
    >
      <Icon className="h-3.5 w-3.5" />
    </span>
  )
}
