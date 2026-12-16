import { TriangleAlert } from 'lucide-react'
import { Badge, Callout } from '@cyber/ui'
import { cn } from '@cyber/theme'
import {
  manifestMissing,
  transferCounts,
  transferManifestMeta,
  transferMissingSummary,
  transferStages,
  transferTitle,
  type ProjectTransferReceipt,
} from '@/lib/project-transfer'

/**
 * One export/import receipt for the whole-project transfer (docs/07 §3).
 *
 * It renders only what the console can actually know: the manifest the server
 * returned, the package's recorded gaps, and the three separate steps — server
 * generated/accepted, browser download requested, restore verified. A 200/201
 * is not a saved file and not a verified restore, so the card claims neither;
 * the gap list stays visible (expandable when non-empty) instead of being
 * folded into a green success mark.
 *
 * Kept presentational and hook-free: the Projects page renders the export
 * receipt from memory, and the project shell renders the import receipt it read
 * from sessionStorage.
 */
export function ProjectTransferNotice({ receipt, onDismiss }: {
  receipt: ProjectTransferReceipt
  onDismiss?: () => void
}) {
  const missing = manifestMissing(receipt.manifest)
  const stages = transferStages(receipt)
  const meta = transferManifestMeta(receipt)
  const counts = transferCounts(receipt.manifest)
  return (
    <div data-testid={`project-transfer-${receipt.kind}`}>
      <Callout
        tone={missing.length > 0 ? 'warning' : 'info'}
        icon={missing.length > 0 ? <TriangleAlert aria-hidden="true" className="h-4 w-4" /> : undefined}
        onDismiss={onDismiss}
      >
        <div className="min-w-0 space-y-3">
          <div className="flex min-w-0 flex-wrap items-center gap-x-2 gap-y-1">
            <p className="text-[13px] font-medium leading-relaxed text-ink">{transferTitle(receipt)}</p>
            <Badge size="sm" variant={receipt.kind === 'export' ? 'info' : 'muted'}>
              {receipt.kind === 'export' ? '导出' : '导入'}
            </Badge>
            <Badge size="sm" variant={missing.length > 0 ? 'warning' : 'muted'}>
              已知缺失 {missing.length}
            </Badge>
          </div>

          {/* What each side actually did. Server generation/acceptance is
              observed; the download request is observed; restore verification
              is not performed here and is labelled as such. */}
          <ul role="list" aria-label="传输步骤" className="space-y-1">
            {stages.map((stage) => (
              <li key={stage.key} className="flex min-w-0 flex-wrap items-baseline gap-x-2 gap-y-0.5 text-[12px] leading-relaxed">
                <span className={cn('shrink-0 font-medium', stage.state === 'done' ? 'text-ink' : 'text-ink-3')}>
                  {stage.label}
                </span>
                <span className="saker-break min-w-0 text-ink-2">{stage.detail}</span>
              </li>
            ))}
          </ul>

          <div className="min-w-0 space-y-2 rounded-lg border border-hairline bg-surface-2/40 px-2.5 py-2">
            <dl className="grid min-w-0 grid-cols-1 gap-x-4 gap-y-1.5 sm:grid-cols-2">
              {meta.map((row) => (
                <div key={row.label} className="min-w-0">
                  <dt className="text-[11px] leading-4 text-ink-3">{row.label}</dt>
                  <dd
                    className={cn('saker-break mt-0.5 break-all text-[12px] leading-relaxed text-ink-2', row.mono && 'font-mono text-[11px]')}
                    title={row.title ?? row.value}
                  >
                    {row.value}
                  </dd>
                </div>
              ))}
            </dl>
            <dl aria-label="包内计数" className="flex min-w-0 flex-wrap gap-x-4 gap-y-1 border-t border-hairline pt-2">
              {counts.map((row) => (
                <div key={row.label} className="min-w-0">
                  <dt className="text-[11px] leading-4 text-ink-3">{row.label}</dt>
                  <dd className="saker-nums mt-0.5 font-mono text-[12px] leading-relaxed text-ink-2">{row.value}</dd>
                </div>
              ))}
            </dl>
          </div>

          <p data-testid="transfer-missing-summary" className="saker-break text-[12px] leading-relaxed text-ink-2">
            {transferMissingSummary(receipt.manifest)}
          </p>
          {missing.length > 0 && (
            <details
              data-testid="transfer-missing-list"
              className="group rounded-lg border border-hairline bg-surface-2/40 px-2.5 py-2 open:space-y-2"
            >
              <summary className="flex cursor-pointer list-none items-center gap-2 text-[12px] font-medium text-ink-2 [&::-webkit-details-marker]:hidden">
                <span aria-hidden="true" className="inline-block text-ink-3 transition-transform group-open:rotate-90">›</span>
                查看缺失原件清单（{missing.length}）
              </summary>
              <ul role="list" aria-label="缺失原件" className="space-y-1">
                {missing.map((uri, index) => (
                  <li key={`${index}:${uri}`} className="saker-break break-all font-mono text-[11px] leading-relaxed text-ink-2">
                    {uri}
                  </li>
                ))}
              </ul>
            </details>
          )}
        </div>
      </Callout>
    </div>
  )
}
