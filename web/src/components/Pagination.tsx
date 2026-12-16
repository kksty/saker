import type { ReactNode } from 'react'
import { Button } from '@cyber/ui'

interface PaginationProps {
  label: string
  children: ReactNode
  previous?: () => void
  next?: () => void
}

/** The caller owns either the cursor stack or the offset. Keep the two controls together. */
export function Pagination({ label, children, previous, next }: PaginationProps) {
  return (
    <div role="group" aria-label={label} className="flex min-w-0 flex-wrap items-center justify-between gap-2 border-t border-hairline px-3 py-2.5">
      <span role="status" aria-live="polite" aria-atomic="true" className="saker-nums text-xs text-ink-2">{children}</span>
      <div className="ml-auto flex gap-1.5">
        <Button type="button" size="xs" variant="outline" disabled={!previous} onClick={previous}>上一页</Button>
        <Button type="button" size="xs" variant="outline" disabled={!next} onClick={next}>下一页</Button>
      </div>
    </div>
  )
}
