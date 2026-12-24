import { test } from 'node:test'
import assert from 'node:assert/strict'
import { freshKeysSince, keySnapshot, NO_FRESH_KEYS } from '../src/lib/message-fresh.ts'

const keyOf = (row: { id: string }) => row.id
const rows = [{ id: 'm1' }, { id: 'm2' }]

test('the first snapshot only seeds the baseline', () => {
  assert.equal(freshKeysSince(null, rows, keyOf), NO_FRESH_KEYS)
  assert.equal(freshKeysSince(undefined as unknown as ReadonlySet<string> | null, rows, keyOf), NO_FRESH_KEYS)
  assert.equal(freshKeysSince(keySnapshot(rows, keyOf), rows, keyOf), NO_FRESH_KEYS)
})

test('a refresh with the same ids is not a new message', () => {
  const baseline = keySnapshot(rows, keyOf)!
  const refreshed = [{ id: 'm1' }, { id: 'm2' }]
  assert.equal(freshKeysSince(baseline, refreshed, keyOf), NO_FRESH_KEYS)
})

test('only the genuinely new id is fresh, once', () => {
  const baseline = keySnapshot(rows, keyOf)!
  const withNew = [...rows, { id: 'm3' }]
  const fresh = freshKeysSince(baseline, withNew, keyOf)
  assert.deepEqual([...fresh], ['m3'])
  const next = keySnapshot(withNew, keyOf)!
  assert.equal(freshKeysSince(next, withNew, keyOf), NO_FRESH_KEYS)
})

test('a missing list keeps the previous baseline instead of resetting it', () => {
  assert.equal(keySnapshot(undefined, keyOf), null)
  const baseline = keySnapshot(rows, keyOf)!
  assert.equal(keySnapshot(undefined, keyOf) ?? baseline, baseline)
  const later = [{ id: 'm2' }]
  const next = keySnapshot(later, keyOf)!
  assert.equal(freshKeysSince(next, rows, keyOf).has('m1'), true)
})
