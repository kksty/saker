import { useMemo } from 'react'
import { Badge, Callout, StatusIndicator } from '@cyber/ui'
import { factPremisesView, premiseVersionDiffs } from '@/lib/fact-premises'
import { fmtTime, statusKind, statusLabel } from '@/lib/format'
import { navigate } from '@/lib/navigation'
import {
  claimReviewSummary,
  claimVersionLabel,
  isReviewAttempt,
  reviewCoversCurrentClaim,
  reviewVersionLabel,
  sortReviewsNewestFirst,
} from '@/lib/claim'
import type { Fact, FactReview } from '@/lib/types'

export function FactClaimDetail({
  fact,
  reviews = [],
  currentFacts,
}: {
  fact: Fact
  reviews?: FactReview[]
  currentFacts?: readonly Fact[]
}) {
  const summary = useMemo(() => claimReviewSummary(fact, reviews), [fact, reviews])
  const sortedReviews = useMemo(() => sortReviewsNewestFirst(reviews), [reviews])
  const judgments = useMemo(() => sortedReviews.filter((r) => !isReviewAttempt(r)), [sortedReviews])
  const attempts = useMemo(() => sortedReviews.filter(isReviewAttempt), [sortedReviews])
  const needsAttention =
    summary.state === 'stale' ||
    summary.state === 'changed' ||
    summary.state === 'unbound' ||
    summary.state === 'attempt_only'

  return (
    <div className="space-y-2.5" data-fact-claim-detail>
      <div className="flex flex-wrap items-center gap-1.5">
        <span className="text-ui font-semibold text-ink">断言与核验记录</span>
        <Badge
          size="sm"
          variant="secondary"
          title="claim_version：断言内容每次变化 +1；只改标签/来源等展示信息不变版本"
        >
          断言 {claimVersionLabel(summary.version)}
        </Badge>
        <Badge
          size="sm"
          variant={
            summary.state === 'pass'
              ? 'success'
              : summary.state === 'reject'
                ? 'danger'
                : summary.state === 'needs_evidence'
                  ? 'warning'
                  : needsAttention
                    ? 'warning'
                    : 'muted'
          }
        >
          {summary.label}
        </Badge>
      </div>

      {needsAttention ? (
        <Callout tone="warning">{summary.detail}</Callout>
      ) : summary.detail ? (
        <div className="text-caption leading-relaxed text-ink-2">{summary.detail}</div>
      ) : null}

      {fact.withdrawn && (
        <Callout tone="warning">
          撤回理由：{fact.retraction_reason || '未记录'}
          {fact.retracted_by ? ` · ${fact.retracted_by}` : ''}
          {fact.retracted_at ? ` · ${fmtTime(fact.retracted_at)}` : ''}
        </Callout>
      )}

      <FactPremises fact={fact} currentFacts={currentFacts} />

      <div className="flex flex-wrap items-center gap-2 border-t border-hairline pt-2.5">
        <span className="saker-eyebrow">核验记录（{judgments.length}）</span>
        {summary.proved && (
          <span className="font-mono text-[12px] saker-nums text-ink-3" title="最近一次通过结论所证明的断言版本">
            最近通过 {reviewVersionLabel(summary.proved.review)}
          </span>
        )}
      </div>
      {judgments.length === 0 ? (
        <div className="text-caption text-ink-3">
          {attempts.length > 0 ? '还没有有效核验记录：下面只有未交卷的复核尝试。' : '没有核验记录'}
        </div>
      ) : (
        <div className="space-y-1.5">
          {judgments.map((review) => {
            const covers = reviewCoversCurrentClaim(review, fact)
            const basisMissing = review.verdict === 'pass' && !review.notes?.trim() && !review.diagnostic?.trim()
            return (
              <div
                key={review.id}
                className="rounded-md border border-hairline bg-surface-2/40 px-2.5 py-1.5"
              >
                <div className="flex flex-wrap items-center gap-1.5">
                  <StatusIndicator
                    compact
                    status={statusKind(review.verdict)}
                    label={statusLabel(review.verdict)}
                    className="shrink-0"
                  />
                  <Badge
                    size="sm"
                    variant={covers ? 'primary' : 'muted'}
                    title={covers ? '这条复核证明的就是当前断言' : '这条复核证明的是更早的断言版本'}
                  >
                    证明 {reviewVersionLabel(review)}
                  </Badge>
                  {!covers && (
                    <Badge size="sm" variant="warning">
                      旧断言
                    </Badge>
                  )}
                  {basisMissing && (
                    <Badge size="sm" variant="warning" title="pass 没有 notes/proof：判定存在，依据缺口未补">
                      依据缺口
                    </Badge>
                  )}
                  <span className="ml-auto font-mono text-[12px] saker-nums text-ink-3">
                    {fmtTime(review.created_at)}
                  </span>
                </div>
                {basisMissing ? (
                  <div className="saker-break mt-1 text-caption leading-relaxed text-ink-3">
                    这次 pass 没有写理由或证明：依据缺口已标明，不从判定本身补理由。
                  </div>
                ) : (
                  review.notes && (
                    <div className="saker-break mt-1 text-caption leading-relaxed text-ink-2">
                      {review.notes}
                    </div>
                  )
                )}
                {review.diagnostic && (
                  <div className="saker-break mt-1 rounded border border-warning/30 bg-warning/[0.06] px-2 py-1 text-caption leading-relaxed text-ink-2">
                    <span className="font-medium">平台诊断</span>（不是复核者的说明）：{review.diagnostic}
                  </div>
                )}
                {review.verifier_run && (
                  <div className="truncate font-mono text-[12px] text-ink-3" title={review.verifier_run}>
                    复核 run {review.verifier_run}
                  </div>
                )}
              </div>
            )
          })}
        </div>
      )}
      {attempts.length > 0 && (
        <div className="space-y-1.5" data-testid="review-attempts">
          <div className="flex flex-wrap items-center gap-2">
            <span className="saker-eyebrow">复核尝试（{attempts.length}，未交卷，不算判定）</span>
          </div>
          {attempts.map((attempt) => (
            <div
              key={attempt.id}
              className="rounded-md border border-hairline bg-surface-2/30 px-2.5 py-1.5"
            >
              <div className="flex flex-wrap items-center gap-1.5">
                <Badge size="sm" variant="warning" title="这次复核运行没有交回可用的判定，记录的是尝试，不是模型意见">
                  未交卷
                </Badge>
                <span className="ml-auto font-mono text-[12px] saker-nums text-ink-3">
                  {fmtTime(attempt.created_at)}
                </span>
              </div>
              <div className="saker-break mt-1 text-caption leading-relaxed text-ink-2">
                {attempt.diagnostic || '平台没有记录失败原因。'}
              </div>
              {attempt.verifier_run && (
                <div className="truncate font-mono text-[12px] text-ink-3" title={attempt.verifier_run}>
                  复核 run {attempt.verifier_run}
                </div>
              )}
            </div>
          ))}
        </div>
      )}
    </div>
  )
}

export function FactPremises({
  fact,
  currentFacts,
}: {
  fact: Fact
  currentFacts?: readonly Fact[]
}) {
  const view = useMemo(() => factPremisesView(fact), [fact])
  const diffs = useMemo(() => premiseVersionDiffs(view.items, currentFacts), [view.items, currentFacts])
  const diffByID = useMemo(() => new Map(diffs.map((diff) => [diff.fact_id, diff])), [diffs])
  const badgeVariant = view.state === 'recorded' ? 'primary' : view.state === 'explicit_empty' ? 'secondary' : 'muted'
  return (
    <div className="space-y-1.5 border-t border-hairline pt-2.5" data-fact-premises data-premise-state={view.state}>
      <div className="flex flex-wrap items-center gap-1.5">
        <span className="text-ui font-semibold text-ink">推导依据</span>
        <Badge
          size="sm"
          variant={badgeVariant}
          title="由作者在断言里显式声明的前提事实与当时版本；省略历史字段表示未知，不改绑最新版"
        >
          {view.label}
        </Badge>
      </div>
      {view.state === 'unknown' && (
        <div className="text-caption leading-relaxed text-ink-3">
          这条断言没有记录显式前提：无法据此判断它依赖哪些旧断言，也不能当作“没有前提”。
        </div>
      )}
      {view.state === 'explicit_empty' && (
        <div className="text-caption leading-relaxed text-ink-2">
          作者明确声明本条不把其他断言作为推导前提；这不代表它没有引用或证据。
        </div>
      )}
      {view.state === 'recorded' && (
        <ul className="flex flex-wrap gap-1.5" aria-label="显式推导前提">
          {view.items.map((item) => {
            const diff = diffByID.get(item.fact_id)
            return (
              <li key={`${item.fact_id}:${item.claim_version}`} className="min-w-0">
                <a
                  href={item.href}
                  onClick={(event) => {
                    if (event.button !== 0 || event.metaKey || event.ctrlKey || event.shiftKey || event.altKey) return
                    event.preventDefault()
                    navigate(item.href)
                  }}
                  title={`打开 ${item.version_label}：引用当时版本，不改绑最新版`}
                  className="inline-flex min-w-0 max-w-full items-center gap-1.5 rounded border border-hairline bg-surface-2/50 px-2 py-0.5 font-mono text-caption text-ink underline-offset-2 hover:text-primary hover:underline focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring/50"
                >
                  <span className="saker-break min-w-0">{item.version_label}</span>
                  {diff?.changed && (
                    <span className="shrink-0 font-sans text-[11px] font-medium text-warning">
                      {diff.withdrawn ? '当前已撤回' : `当前 v${diff.current ?? '?'}`}
                    </span>
                  )}
                </a>
              </li>
            )
          })}
        </ul>
      )}
      {view.state === 'recorded' && (
        <div className="text-caption leading-relaxed text-ink-3">
          显示的是引用时的断言版本；点开仍按当时版本查看，当前版本差异另行提示。
        </div>
      )}
      {view.invalid > 0 && (
        <div className="text-caption leading-relaxed text-warning">
          有 {view.invalid} 条前提缺少 fact_id 或具体版本，未展示。
        </div>
      )}
    </div>
  )
}

export function FactClaimProvenance({ fact }: { fact: Fact }) {
  return (
    <div className="grid grid-cols-[auto_minmax(0,1fr)] gap-x-3 gap-y-1 text-caption">
      <ClaimMeta
        label="声明"
        value={fact.declaration_id || '未记录'}
        mono
        title={fact.declaration_id || '这条事实没有声明身份（旧写入或派生事实）'}
      />
      <ClaimMeta
        label="观察于"
        value={fact.observed_at ? fmtTime(fact.observed_at) : '未记录'}
        title="observed_at：观察发生的时刻，不是入账时刻"
      />
      <ClaimMeta
        label="执行现场"
        value={fact.execution_context_ref || '未记录'}
        mono
        title={fact.execution_context_ref || '没有记录执行现场引用'}
      />
      <ClaimMeta
        label="断言指纹"
        value={fact.claim_hash ? `${fact.claim_hash.slice(0, 12)}…` : '未记录'}
        mono
        title={fact.claim_hash || '没有记录断言指纹'}
      />
    </div>
  )
}

function ClaimMeta({
  label,
  value,
  mono = false,
  title,
}: {
  label: string
  value: string
  mono?: boolean
  title?: string
}) {
  return (
    <>
      <span className="text-[12px] leading-5 text-ink-3" title={title}>
        {label}
      </span>
      <span
        className={`saker-break min-w-0 text-caption leading-5 text-ink-2 ${mono ? 'font-mono' : ''}`}
        title={title}
      >
        {value}
      </span>
    </>
  )
}
