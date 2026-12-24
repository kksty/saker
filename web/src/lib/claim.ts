import type { Fact, FactReview } from './types.ts'

export function claimVersionOf(fact: Pick<Fact, 'claim_version'>): number {
  const version = fact.claim_version ?? 0
  return Number.isFinite(version) && version > 0 ? version : 0
}

export function claimVersionLabel(version?: number): string {
  return version && version > 0 ? `v${version}` : '版本未记录'
}

export function reviewVersionOf(review: Pick<FactReview, 'claim_version'>): number {
  const version = review.claim_version ?? 0
  return Number.isFinite(version) && version > 0 ? version : 0
}

export function reviewVersionLabel(review: Pick<FactReview, 'claim_version'>): string {
  const version = reviewVersionOf(review)
  return version > 0 ? `v${version}` : '版本未记录'
}

export function reviewCoversCurrentClaim(
  review: Pick<FactReview, 'claim_version'>,
  fact: Pick<Fact, 'claim_version'>,
): boolean {
  const current = claimVersionOf(fact)
  return current > 0 && reviewVersionOf(review) === current
}

export function isReviewAttempt(review: Pick<FactReview, 'kind'>): boolean {
  return review.kind === 'attempt'
}

export type ClaimState =
  | 'unreviewed'
  | 'attempt_only'
  | 'pass'
  | 'needs_evidence'
  | 'reject'
  | 'stale'
  | 'changed'
  | 'unbound'

export interface ClaimReviewSummary {
  version: number
  currentReviews: FactReview[]
  latestReview?: FactReview
  latestAttempt?: FactReview
  proved?: { version: number; review: FactReview }
  assertionChangedAfterReview: boolean
  passWithoutBasis: boolean
  state: ClaimState
  label: string
  detail: string
}

function createdAt(review: FactReview): string {
  return review.created_at ?? ''
}

export function sortReviewsNewestFirst(reviews: FactReview[]): FactReview[] {
  return reviews.toSorted((a, b) => createdAt(b).localeCompare(createdAt(a)))
}

export function claimReviewSummary(
  fact: Pick<Fact, 'claim_version'>,
  reviews: FactReview[] = [],
): ClaimReviewSummary {
  const version = claimVersionOf(fact)
  const sorted = sortReviewsNewestFirst(reviews)
  const judgments = sorted.filter((r) => !isReviewAttempt(r))
  const attempts = sorted.filter(isReviewAttempt)
  const currentReviews = version > 0 ? judgments.filter((r) => reviewVersionOf(r) === version) : []
  const currentAttempts = version > 0 ? attempts.filter((r) => reviewVersionOf(r) === version) : []
  const latestReview = judgments[0]
  const latestAttempt = currentAttempts[0]
  const newestPass = judgments.find((r) => r.verdict === 'pass')
  const proved = newestPass
    ? { version: reviewVersionOf(newestPass), review: newestPass }
    : undefined
  const assertionChangedAfterReview =
    Boolean(proved) &&
    version > 0 &&
    proved!.version > 0 &&
    proved!.version < version &&
    currentReviews.length === 0
  const current = currentReviews[0]
  const passWithoutBasis =
    current?.verdict === 'pass' && !current.notes?.trim() && !current.diagnostic?.trim()

  let state: ClaimState
  if (assertionChangedAfterReview) {
    state = 'stale'
  } else if (current?.verdict === 'reject') {
    state = 'reject'
  } else if (current?.verdict === 'needs_evidence') {
    state = 'needs_evidence'
  } else if (current?.verdict === 'pass') {
    state = 'pass'
  } else if (latestAttempt) {
    state = 'attempt_only'
  } else if (reviews.length === 0) {
    state = 'unreviewed'
  } else if (judgments.length === 0 || sorted.every((r) => reviewVersionOf(r) === 0)) {
    state = 'unbound'
  } else {
    state = 'changed'
  }

  const label: Record<ClaimState, string> = {
    unreviewed: '无核验记录',
    attempt_only: '核验未交卷（无有效判断）',
    pass: `核验记录：通过 ${claimVersionLabel(version)}`,
    needs_evidence: `核验记录：缺证据 ${claimVersionLabel(version)}`,
    reject: `核验记录：否决 ${claimVersionLabel(version)}`,
    stale: '核验的是旧断言',
    changed: '断言已变更，旧核验不适用',
    unbound: '旧核验未绑定断言版本',
  }

  let detail = ''
  if (state === 'stale' && proved) {
    detail = `通过记录针对的是 ${claimVersionLabel(proved.version)} 的断言；当前断言已是 ${claimVersionLabel(version)} 且没有对应记录，旧记录不能证明新内容。`
  } else if (state === 'changed') {
    detail = `有 ${judgments.length} 条核验记录，但没有针对当前 ${claimVersionLabel(version)} 的结论。`
  } else if (state === 'unbound') {
    detail = '这些核验记录没有记录所证明的断言版本，无法确认它们是否覆盖当前断言。'
  } else if (state === 'unreviewed') {
    detail = '还没有核验记录：这条事实是入账观察，没有独立核验记录。'
  } else if (state === 'attempt_only') {
    detail = `最近一次复核尝试没有交回可用判定，但这不是模型对证据的结论。${
      latestAttempt?.diagnostic ? `平台记录：${latestAttempt.diagnostic}` : '平台没有记录失败原因。'
    }`
  } else if (state === 'pass') {
    detail = passWithoutBasis
      ? `有 ${claimVersionLabel(version)} 的通过记录，但记录没有写理由或证明：依据缺口未补，不能把通过本身当依据。`
      : `有 ${claimVersionLabel(version)} 的通过记录；核验记录只追加，事实行本身不因此改变。`
  } else if (state === 'reject') {
    detail = `有 ${claimVersionLabel(version)} 的否决记录；记录只追加，事实行本身不因此改变。`
  } else if (state === 'needs_evidence') {
    detail = `有 ${claimVersionLabel(version)} 的缺证据记录；记录只追加，事实行本身不因此改变。`
  }

  return {
    version,
    currentReviews,
    latestReview,
    latestAttempt,
    proved,
    assertionChangedAfterReview,
    passWithoutBasis,
    state,
    label: label[state],
    detail,
  }
}
