// Assertion-version helpers for fact detail.
//
// A fact is not one timeless statement: store.UpdateFact fingerprints the claim
// (title/doc/evidence/…) and starts a new claim_version whenever it changes;
// store.ReviewFact binds a verdict to the version the verifier actually proved.
// The console therefore has to answer three different questions, and never blur
// them into one "verified" badge://   - what is the current assertion version (claim_version)?
//   - which version did each review prove (review.claim_version)?
//   - did the assertion change after the proof (a pass for vN while current is vM)?
//
// Everything here is a pure function over the rows the API already returns: we
// derive the "old proof no longer covers the current assertion" state from
// reviews[] + fact.claim_version rather than inventing a backend flag.
import type { Fact, FactReview } from './types.ts'

/** 0 means "the server did not record a version" (displayed honestly, not as v1). */
export function claimVersionOf(fact: Pick<Fact, 'claim_version'>): number {
  const version = fact.claim_version ?? 0
  return Number.isFinite(version) && version > 0 ? version : 0
}

/** Version label for a fact's *current* assertion. */
export function claimVersionLabel(version?: number): string {
  return version && version > 0 ? `v${version}` : '版本未记录'
}

/** 0 means a review row predates claim-bound verifications (legacy row). */
export function reviewVersionOf(review: Pick<FactReview, 'claim_version'>): number {
  const version = review.claim_version ?? 0
  return Number.isFinite(version) && version > 0 ? version : 0
}

/** Version label for one review's binding. */
export function reviewVersionLabel(review: Pick<FactReview, 'claim_version'>): string {
  const version = reviewVersionOf(review)
  return version > 0 ? `v${version}` : '版本未记录'
}

/** Does this review prove the assertion version the fact currently has? */
export function reviewCoversCurrentClaim(
  review: Pick<FactReview, 'claim_version'>,
  fact: Pick<Fact, 'claim_version'>,
): boolean {
  const current = claimVersionOf(fact)
  return current > 0 && reviewVersionOf(review) === current
}

/**
 * A review record is either a judgment (the model/operator concluded something)
 * or an attempt (the review run ended without a usable verdict). An attempt's
 * `verdict` is a placeholder, so every question about "what did the review
 * conclude" filters attempts out. Historical rows have no `kind` and are
 * judgments.
 */
export function isReviewAttempt(review: Pick<FactReview, 'kind'>): boolean {
  return review.kind === 'attempt'
}

/**
 * The state a reader should take away from the review records alone.
 *
 * Reviews are append-only records: they never change the fact row. `stale` is
 * the important one: at least one record proved an *older* assertion and the
 * current assertion has no verdict, so the old record must not read as proof of
 * the current claim.
 */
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
  /** Current assertion version (0 = not recorded). */
  version: number
  /** Judgment records bound to the current version, newest first. */
  currentReviews: FactReview[]
  /** Newest judgment overall, which may belong to an older assertion. */
  latestReview?: FactReview
  /** Newest attempt (no judgment delivered) bound to the current assertion. */
  latestAttempt?: FactReview
  /** Newest "pass" judgment: the version that was actually proven, when any. */
  proved?: { version: number; review: FactReview }
  /** A proof exists, but only for an older assertion version. */
  assertionChangedAfterReview: boolean
  /** The newest judgment for the current assertion is a pass with no notes/proof. */
  passWithoutBasis: boolean
  state: ClaimState
  /** Short badge-sized summary of the review records. */
  label: string
  /** One sentence explaining the records; '' when there is nothing to explain. */
  detail: string
}

function createdAt(review: FactReview): string {
  return review.created_at ?? ''
}

/** Newest first; the API already sorts this way, but the state must not depend on it.
 *  `toSorted()` is the non-mutating sort: the caller's review array must not be
 *  reordered, and it still returns a fresh array (ES2023; web/tsconfig lib is
 *  ES2023 as well). */
export function sortReviewsNewestFirst(reviews: FactReview[]): FactReview[] {
  return reviews.toSorted((a, b) => createdAt(b).localeCompare(createdAt(a)))
}

export function claimReviewSummary(
  fact: Pick<Fact, 'claim_version'>,
  reviews: FactReview[] = [],
): ClaimReviewSummary {
  const version = claimVersionOf(fact)
  const sorted = sortReviewsNewestFirst(reviews)
  // Attempts are records of a review run, not conclusions: they never set the
  // state, but they are what explains a missing judgment.
  const judgments = sorted.filter((r) => !isReviewAttempt(r))
  const attempts = sorted.filter(isReviewAttempt)
  const currentReviews = version > 0 ? judgments.filter((r) => reviewVersionOf(r) === version) : []
  const currentAttempts = version > 0 ? attempts.filter((r) => reviewVersionOf(r) === version) : []
  const latestReview = judgments[0]
  // Only an attempt on the current assertion explains a missing judgment. An
  // older version's attempt must not turn a real old verdict into "核验未交卷":
  // it is history covered by the "changed" state below.
  const latestAttempt = currentAttempts[0]
  const newestPass = judgments.find((r) => r.verdict === 'pass')
  const proved = newestPass
    ? { version: reviewVersionOf(newestPass), review: newestPass }
    : undefined
  // A proof for an older assertion only counts as "changed after review" when
  // the current assertion has no verdict of its own; a re-review of the new
  // version supersedes the old note. A legacy review with no recorded version
  // cannot be claimed to have proven an older version — it stays "unbound".
  const assertionChangedAfterReview =
    Boolean(proved) &&
    version > 0 &&
    proved!.version > 0 &&
    proved!.version < version &&
    currentReviews.length === 0
  const current = currentReviews[0]
  // A pass with neither notes nor proof is the verdict the model did give, but
  // it states no basis. Show the gap; never invent one.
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
    // There is review history, but none of it is a judgment for the current
    // assertion: "attempt 未交卷" is a different answer from "从未复核".
    state = 'attempt_only'
  } else if (reviews.length === 0) {
    state = 'unreviewed'
  } else if (judgments.length === 0 || sorted.every((r) => reviewVersionOf(r) === 0)) {
    // Legacy review rows carry no claim version at all: say so instead of
    // pretending they proved the current assertion.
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
