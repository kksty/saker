// A property row shared by the node panel and the fact claim record it renders:
// 11px label in a fixed 4rem column, 12.5px value. Both blocks sit in the same
// panel column, so they read as one key/value block instead of two grids with
// slightly different label widths.
import type { ReactNode } from 'react'
import { cn } from '@cyber/theme'

export function Prop({
  label,
  value,
  mono = true,
  title,
  truncate = false,
}: {
  label: string
  value: ReactNode
  mono?: boolean
  title?: string
  /** Identity values (ids, node/model names) stay on one line: ellipsis with
   *  the full value in the row title, instead of an id breaking mid-token and
   *  making two blocks' rows ragged. */
  truncate?: boolean
}) {
  const fullTitle = title ?? (truncate && typeof value === 'string' ? value : undefined)
  return (
    <div className="grid grid-cols-[4rem_minmax(0,1fr)] items-baseline gap-2 py-0.5" title={fullTitle}>
      <span className="text-[11px] leading-4 text-ink-3">{label}</span>
      <span
        className={cn(
          'min-w-0 text-[12.5px] leading-5 text-ink-2',
          truncate ? 'truncate' : 'saker-break',
          mono ? 'saker-nums font-mono' : '',
        )}
      >
        {value}
      </span>
    </div>
  )
}
