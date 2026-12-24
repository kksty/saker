import { Badge } from '@cyber/ui'

import { doneDeclaredByLabel, doneDeclaredDetail, doneReceiptStaleLabel } from '@/lib/settle'
import type { Intent } from '@/lib/types'

type DeclaredDone = Pick<
  Intent,
  | 'status'
  | 'done_declared_by'
  | 'done_note'
  | 'done_fact_ids'
  | 'done_run_ids'
  | 'done_at'
  | 'done_fact_claims'
  | 'done_receipt_stale'
  | 'done_receipt_changed'
>

export function DoneDeclaredBadge({ intent, className }: { intent?: DeclaredDone | null; className?: string }) {
  if (!intent?.done_declared_by || (intent.status && intent.status !== 'done')) return null
  const label = doneDeclaredByLabel(intent.done_declared_by)
  const stale = doneReceiptStaleLabel(intent)
  const detail = doneDeclaredDetail(intent)
  return (
    <Badge
      size="sm"
      variant={intent.done_receipt_stale ? 'warning' : 'outline'}
      className={className}
      title={detail || label}
    >
      {label}
      {stale ? ` · ${stale}` : ''}
    </Badge>
  )
}
