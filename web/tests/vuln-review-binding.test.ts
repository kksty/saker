import { test } from 'node:test'
import assert from 'node:assert/strict'
import {
  vulnReviewBinding,
  vulnReviewBindingBadge,
  vulnReviewBindingNote,
} from '../src/lib/vuln-review.ts'
import type { VulnEntry } from '../src/lib/types.ts'

function entry(over: Partial<VulnEntry> = {}): VulnEntry {
  return {
    id: 'gv_1',
    project_id: 'acme',
    source_id: 'f_1',
    title: '越权读订单',
    label: 'pending',
    created_at: '2026-12-15T09:00:00Z',
    updated_at: '2026-12-15T09:00:00Z',
    claim_version: 2,
    claim_hash: 'hash-v2',
    ...over,
  }
}

test('a review is bound only when claim version and hash match the entry', () => {
  const bound = entry({
    review: {
      verdict: 'pass',
      notes: 'v2 重跑通过',
      created_at: '2026-12-15T10:00:00Z',
      claim_version: 2,
      claim_hash: 'hash-v2',
    },
  })
  assert.equal(vulnReviewBinding(bound), 'bound')
  assert.equal(vulnReviewBindingBadge(bound), '')
  assert.equal(vulnReviewBindingNote(bound), '')

  const stale = entry({
    review: {
      verdict: 'pass',
      notes: 'v1 重跑通过',
      created_at: '2026-12-15T09:30:00Z',
      claim_version: 1,
      claim_hash: 'hash-v1',
    },
  })
  assert.equal(vulnReviewBinding(stale), 'stale')
  assert.match(vulnReviewBindingBadge(stale), /旧断言/)
  assert.match(vulnReviewBindingNote(stale), /v1/)
  assert.match(vulnReviewBindingNote(stale), /v2/)
  assert.doesNotMatch(vulnReviewBindingNote(stale), /通过|未通过/)

  // Same version, different content fingerprint is still an old assertion.
  const hashMismatch = entry({
    review: {
      verdict: 'reject',
      created_at: '2026-12-15T09:30:00Z',
      claim_version: 2,
      claim_hash: 'hash-other',
    },
  })
  assert.equal(vulnReviewBinding(hashMismatch), 'stale')
})

test('old library entries without binding fields are unknown, never current', () => {
  const oldShape = entry({
    claim_version: undefined,
    claim_hash: undefined,
    review: {
      verdict: 'pass',
      notes: '旧判定',
      created_at: '2026-12-15T09:30:00Z',
    },
  })
  assert.equal(vulnReviewBinding(oldShape), 'unknown')
  assert.match(vulnReviewBindingBadge(oldShape), /未知/)
  assert.match(vulnReviewBindingNote(oldShape), /绑定字段/)
  assert.doesNotMatch(vulnReviewBindingNote(oldShape), /当前通过/)

  // Entry binding present but the copied review predates the fields.
  const reviewNoBinding = entry({
    review: { verdict: 'pass', created_at: '2026-12-15T09:30:00Z' },
  })
  assert.equal(vulnReviewBinding(reviewNoBinding), 'unknown')

  // Old entry missing its own claim binding cannot be verified against a review.
  const entryNoBinding = entry({
    claim_version: undefined,
    claim_hash: undefined,
    review: {
      verdict: 'pass',
      created_at: '2026-12-15T09:30:00Z',
      claim_version: 2,
      claim_hash: 'hash-v2',
    },
  })
  assert.equal(vulnReviewBinding(entryNoBinding), 'unknown')
})

test('no copied review is none, not a failed judgment', () => {
  const none = entry({ review: undefined })
  assert.equal(vulnReviewBinding(none), 'none')
  assert.equal(vulnReviewBindingBadge(none), '')
  assert.equal(vulnReviewBindingNote(none), '当前断言没有绑定核验记录。')
})
