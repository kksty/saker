import { test } from 'node:test'
import assert from 'node:assert/strict'
import {
  claimReviewSummary,
  claimVersionLabel,
  claimVersionOf,
  reviewCoversCurrentClaim,
  reviewVersionLabel,
  reviewVersionOf,
  sortReviewsNewestFirst,
} from '../src/lib/claim.ts'
import type { Fact, FactReview } from '../src/lib/types.ts'

function fact(over: Partial<Fact> = {}): Fact {
  return {
    id: 'f_example',
    intent_id: 'in_example',
    kind: 'vuln',
    title: '示例断言',
    summary: '',
    declared_confidence: 'observed',
    claim_version: 2,
    claim_hash: 'hash-v2',
    created_at: '2026-11-11T00:00:00Z',
    ...over,
  }
}

function review(over: Partial<FactReview> = {}): FactReview {
  return {
    id: 'rv_example',
    fact_id: 'f_example',
    verdict: 'pass',
    notes: '重跑一致，返回 200',
    claim_version: 2,
    claim_hash: 'hash-v2',
    created_at: '2026-11-11T01:00:00Z',
    ...over,
  }
}

/** A review run that ended without a usable verdict: an attempt, not a judgment. */
function attempt(over: Partial<FactReview> = {}): FactReview {
  return {
    id: 'rv_attempt',
    fact_id: 'f_example',
    verdict: 'needs_evidence', // placeholder required by the ledger enum
    kind: 'attempt',
    diagnostic: '复核运行没有给出可用判定：没写 review.json',
    claim_version: 2,
    claim_hash: 'hash-v2',
    created_at: '2026-11-11T02:00:00Z',
    ...over,
  }
}

test('a pass record on the current assertion is a record, never a fact state', () => {
  const summary = claimReviewSummary(fact(), [review()])
  assert.equal(summary.state, 'pass')
  assert.equal(summary.version, 2)
  assert.equal(summary.currentReviews.length, 1)
  assert.equal(summary.assertionChangedAfterReview, false)
  assert.match(summary.label, /核验记录/)
  assert.match(summary.label, /通过/)
  assert.match(summary.detail, /v2/)
  // The record is append-only: the summary must say so instead of claiming the
  // fact row itself became verified.
  assert.match(summary.detail, /只追加/)
  assert.doesNotMatch(summary.detail, /已核验/)
})

test('a proof of an older assertion is stale, not a proof of the current claim', () => {
  const summary = claimReviewSummary(fact({ claim_version: 2 }), [
    review({ id: 'rv_old', claim_version: 1, claim_hash: 'hash-v1', created_at: '2026-11-10T01:00:00Z' }),
  ])
  assert.equal(summary.state, 'stale')
  assert.equal(summary.assertionChangedAfterReview, true)
  assert.equal(summary.proved?.version, 1)
  assert.equal(summary.label, '核验的是旧断言')
  assert.match(summary.detail, /v1/)
  assert.match(summary.detail, /v2/)
  // The current version must be visible next to the review's version, not
  // collapsed into a single "verified" badge.
  assert.equal(reviewVersionLabel(summary.latestReview!), 'v1')
  assert.equal(reviewCoversCurrentClaim(summary.latestReview!, fact({ claim_version: 2 })), false)
})

test('a pass receipt bound to an older assertion still reads as stale', () => {
  const summary = claimReviewSummary(fact({ claim_version: 2 }), [
    review({ id: 'rv_v1', claim_version: 1, claim_hash: 'hash-v1', created_at: '2026-11-10T01:00:00Z' }),
  ])
  assert.equal(summary.state, 'stale')
  assert.equal(summary.label, '核验的是旧断言')
  assert.equal(summary.proved?.version, 1)
  assert.match(summary.detail, /v1/)
  assert.match(summary.detail, /v2/)
})

test('a re-review of the new assertion supersedes the older proof', () => {  const summary = claimReviewSummary(fact({ claim_version: 3 }), [
    review({ id: 'rv_new', claim_version: 3, claim_hash: 'hash-v3', created_at: '2026-11-12T01:00:00Z' }),
    review({ id: 'rv_old', claim_version: 1, claim_hash: 'hash-v1', created_at: '2026-11-10T01:00:00Z' }),
  ])
  assert.equal(summary.state, 'pass')
  assert.equal(summary.assertionChangedAfterReview, false)
  assert.equal(summary.currentReviews.length, 1)
  assert.equal(summary.proved?.version, 3)
})

test('review order is not trusted: the newest proof wins even if the list is oldest-first', () => {
  const sorted = sortReviewsNewestFirst([
    review({ id: 'rv_old', created_at: '2026-11-10T00:00:00Z', claim_version: 1, verdict: 'reject' }),
    review({ id: 'rv_new', created_at: '2026-11-12T00:00:00Z', claim_version: 2, verdict: 'pass' }),
  ])
  assert.deepEqual(sorted.map((r) => r.id), ['rv_new', 'rv_old'])
  const summary = claimReviewSummary(fact(), sorted)
  assert.equal(summary.proved?.version, 2)
  assert.equal(summary.state, 'pass')
})

test('a reject record on the current assertion is reported as a record, not as a fact verdict', () => {
  const summary = claimReviewSummary(fact({ claim_version: 2 }), [
    review({ id: 'rv_reject', verdict: 'reject' }),
  ])
  assert.equal(summary.state, 'reject')
  assert.equal(summary.assertionChangedAfterReview, false)
  assert.match(summary.label, /否决/)
  assert.match(summary.detail, /只追加/)
})

test('legacy reviews without a claim version are unbound, never implied to prove the current assertion', () => {
  const release: FactReview = {
    id: 'rv_legacy',
    fact_id: 'f_example',
    verdict: 'pass',
    created_at: '2026-11-10T00:00:00Z',
  }
  assert.equal(reviewVersionOf(release), 0)
  assert.equal(reviewVersionLabel(release), '版本未记录')
  const summary = claimReviewSummary(fact({ claim_version: 2 }), [release])
  assert.equal(summary.state, 'unbound')
  assert.equal(summary.assertionChangedAfterReview, false)
  assert.equal(summary.proved?.version, 0)
})

test('a fact with no reviews is unreviewed rather than silently verified', () => {
  const summary = claimReviewSummary(fact(), [])
  assert.equal(summary.state, 'unreviewed')
  assert.equal(summary.latestReview, undefined)
  assert.equal(summary.detail.length > 0, true)
})

test('claim version display never invents v1 for an unrecorded version', () => {
  assert.equal(claimVersionOf({ claim_version: 0 }), 0)
  assert.equal(claimVersionOf({ claim_version: 3 }), 3)
  assert.equal(claimVersionLabel(0), '版本未记录')
  assert.equal(claimVersionLabel(undefined), '版本未记录')
  assert.equal(claimVersionLabel(4), 'v4')
})

test('a needs_evidence verdict on the current assertion stays a record', () => {
  const summary = claimReviewSummary(fact({ claim_version: 2 }), [
    review({ id: 'rv_ne', verdict: 'needs_evidence' }),
  ])
  assert.equal(summary.state, 'needs_evidence')
  assert.match(summary.label, /缺证据/)
})

test('reviews of older assertions without a proof read as changed, waiting for review', () => {
  const summary = claimReviewSummary(fact({ claim_version: 3 }), [
    review({ id: 'rv_ne', verdict: 'needs_evidence', claim_version: 1, created_at: '2026-11-10T00:00:00Z' }),
  ])
  assert.equal(summary.state, 'changed')
  assert.equal(summary.assertionChangedAfterReview, false)
  assert.match(summary.detail, /v3/)
})

test('an attempt record is not a judgment: it explains a gap and never masks the earlier judgment', () => {
  const summary = claimReviewSummary(fact(), [
    attempt(),
    review({ id: 'rv_pass', notes: '实测 200，可见全部订单', created_at: '2026-11-11T01:00:00Z' }),
  ])
  // The earlier reasoned pass is still the latest valid judgment...
  assert.equal(summary.state, 'pass')
  assert.equal(summary.latestReview?.id, 'rv_pass')
  assert.equal(summary.currentReviews.length, 1)
  // ...while the attempt is separately available with its platform diagnostic.
  assert.equal(summary.latestAttempt?.id, 'rv_attempt')
  assert.match(summary.latestAttempt?.diagnostic ?? '', /没写 review\.json/)
})

test('only attempts on the current assertion read as attempt, not as unreviewed or needs_evidence', () => {
  const summary = claimReviewSummary(fact(), [attempt()])
  assert.equal(summary.state, 'attempt_only')
  assert.equal(summary.currentReviews.length, 0)
  assert.match(summary.label, /未交卷/)
  assert.match(summary.detail, /不是模型对证据的结论/)
  assert.match(summary.detail, /没写 review\.json/)
})

// An attempt on an older assertion is not a gap in the current assertion's
// review history. Falling back to it used to hide a real old reject behind
//「核验未交卷（无有效判断）」instead of saying the assertion changed.
test('an older attempt does not mask an older judgment or claim the current assertion was attempted', () => {
  const summary = claimReviewSummary(fact({ claim_version: 2 }), [
    review({ id: 'rv_reject', verdict: 'reject', claim_version: 1, notes: '复现失败', created_at: '2026-11-10T00:00:00Z' }),
    attempt({ claim_version: 1, created_at: '2026-11-10T02:00:00Z' }),
  ])
  assert.equal(summary.state, 'changed')
  assert.equal(summary.latestAttempt, undefined)
  assert.match(summary.detail, /没有针对当前/)
})

test('a pass without notes or proof shows the basis gap instead of inventing a reason', () => {
  const summary = claimReviewSummary(fact(), [review({ notes: undefined })])
  assert.equal(summary.state, 'pass')
  assert.equal(summary.passWithoutBasis, true)
  assert.match(summary.detail, /没有写理由或证明/)
  assert.match(summary.detail, /依据缺口/)
})

test('a platform diagnostic on a judgment stays separate from the reviewer notes', () => {
  const summary = claimReviewSummary(fact(), [
    review({
      id: 'rv_integrity',
      verdict: 'needs_evidence',
      notes: undefined,
      diagnostic: '宣称的证据无法通过完整性校验，本轮不做复核',
    }),
  ])
  assert.equal(summary.state, 'needs_evidence')
  assert.equal(summary.latestReview?.diagnostic, '宣称的证据无法通过完整性校验，本轮不做复核')
  assert.equal(summary.latestReview?.notes, undefined)
})
