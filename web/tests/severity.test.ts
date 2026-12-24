import { test } from 'node:test'
import assert from 'node:assert/strict'
import {
  SEVERITY_TIERS,
  severityBucket,
  severityDot,
  severityLabel,
  severityVariant,
} from '../src/lib/format.ts'

test('the four tiers keep their operator-facing words', () => {
  assert.deepEqual(
    SEVERITY_TIERS.map((s) => severityLabel(s)),
    ['严重', '高危', '中危', '低危'],
  )
})

test('an unknown or absent level is shown as given, never guessed into a tier', () => {
  assert.equal(severityLabel('deferred'), 'deferred')
  assert.equal(severityLabel(''), '')
  assert.equal(severityLabel(undefined), '')
  assert.equal(severityVariant('deferred'), 'muted')
  assert.equal(severityDot('deferred'), 'bg-ink-3')
})

test('the same word gets the same badge and dot everywhere', () => {
  assert.equal(severityVariant('high'), 'caution')
  assert.equal(severityVariant('HIGH'), 'caution')
  assert.equal(severityDot('high'), 'bg-caution')
  assert.equal(severityVariant('low'), 'info')
  assert.equal(severityDot('low'), 'bg-info')
})

test('an unlabelled fact never falls into the low bucket', () => {
  assert.equal(severityBucket(undefined), '')
  assert.equal(severityBucket(''), '')
  assert.equal(severityBucket('  '), '')
  assert.equal(severityBucket('High'), 'high')
  assert.notEqual(severityBucket(undefined), severityBucket('low'))
})
