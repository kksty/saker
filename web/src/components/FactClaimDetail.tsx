// Fact detail: assertion identity and review provenance.
//
// A fact row has no verification state: it is present or withdrawn, and each
// independent review is an append-only record that proves one assertion
// version. This component shows both sides side by side and calls out the state
// a single badge would hide — "a pass reviewed an older assertion, the current
// assertion has no record". The records are derived from reviews[] +
// fact.claim_version (lib/claim.ts); no backend field is invented.
//
// Visual role: a supporting detail block, not a page. It uses the quiet half of
// the type ramp (11–12px, ink-2/ink-3) so the fact title above it keeps the
// weight, and every review is one flat hairline row instead of a stack of cards.
import { useMemo } from 'react'
import { Badge, Callout, StatusIndicator } from '@cyber/ui'
import { fmtTime, statusKind, statusLabel } from '@/lib/format'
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
}: {
  fact: Fact
  reviews?: FactReview[]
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
        <span className="saker-eyebrow">断言与核验记录</span>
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
        <div className="text-[12px] leading-relaxed text-ink-2">{summary.detail}</div>
      ) : null}

      {fact.withdrawn && (
        <Callout tone="warning">
          撤回理由：{fact.retraction_reason || '未记录'}
          {fact.retracted_by ? ` · ${fact.retracted_by}` : ''}
          {fact.retracted_at ? ` · ${fmtTime(fact.retracted_at)}` : ''}
        </Callout>
      )}

      <div className="flex flex-wrap items-center gap-2 border-t border-hairline pt-2.5">
        <span className="saker-eyebrow">核验记录（{judgments.length}）</span>
        {summary.proved && (
          <span className="font-mono text-[11px] saker-nums text-ink-3" title="最近一次通过结论所证明的断言版本">
            最近通过 {reviewVersionLabel(summary.proved.review)}
          </span>
        )}
      </div>
      {judgments.length === 0 ? (
        <div className="text-[12px] text-ink-3">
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
                  <span className="ml-auto font-mono text-[11px] saker-nums text-ink-3">
                    {fmtTime(review.created_at)}
                  </span>
                </div>
                {basisMissing ? (
                  <div className="saker-break mt-1 text-[12px] leading-relaxed text-ink-3">
                    这次 pass 没有写理由或证明：依据缺口已标明，不从判定本身补理由。
                  </div>
                ) : (
                  review.notes && (
                    <div className="saker-break mt-1 text-[12px] leading-relaxed text-ink-2">
                      {review.notes}
                    </div>
                  )
                )}
                {review.diagnostic && (
                  <div className="saker-break mt-1 rounded border border-warning/30 bg-warning/[0.06] px-2 py-1 text-[12px] leading-relaxed text-ink-2">
                    <span className="font-medium">平台诊断</span>（不是复核者的说明）：{review.diagnostic}
                  </div>
                )}
                {review.verifier_run && (
                  <div className="truncate font-mono text-[11px] text-ink-3" title={review.verifier_run}>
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
                <span className="ml-auto font-mono text-[11px] saker-nums text-ink-3">
                  {fmtTime(attempt.created_at)}
                </span>
              </div>
              <div className="saker-break mt-1 text-[12px] leading-relaxed text-ink-2">
                {attempt.diagnostic || '平台没有记录失败原因。'}
              </div>
              {attempt.verifier_run && (
                <div className="truncate font-mono text-[11px] text-ink-3" title={attempt.verifier_run}>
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

export function FactClaimProvenance({ fact }: { fact: Fact }) {
  return (
    <div className="grid grid-cols-[auto_minmax(0,1fr)] gap-x-3 gap-y-1 text-[12px]">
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
      <span className="text-[11px] leading-5 text-ink-3" title={title}>
        {label}
      </span>
      <span
        className={`saker-break min-w-0 text-[12px] leading-5 text-ink-2 ${mono ? 'font-mono' : ''}`}
        title={title}
      >
        {value}
      </span>
    </>
  )
}
