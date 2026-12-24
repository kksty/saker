import { test } from 'node:test'
import assert from 'node:assert/strict'
import {
  INTENT_STATUS_DOT,
  INTENT_STATUS_TINT,
  INTENT_STOPPED_LABEL,
  intentStatusDot,
  intentStatusTint,
  intentStopped,
} from '../src/graph/status.ts'

const STATUSES = [
  'pending',
  'waiting',
  'running',
  'done',
  'parked',
] as const

test('every intent status has a themed chip and dot, and retired statuses are gone', () => {
  for (const status of STATUSES) {
    assert.ok(INTENT_STATUS_TINT[status], `${status} chip`)
    assert.ok(INTENT_STATUS_DOT[status], `${status} dot`)
  }
  assert.equal(INTENT_STATUS_TINT.claimed, undefined)
  assert.equal(INTENT_STATUS_TINT.failed, undefined)
  assert.equal(intentStatusTint('pending'), INTENT_STATUS_TINT.pending)
  assert.equal(intentStatusDot('running'), INTENT_STATUS_DOT.running)
  assert.equal(intentStatusTint('verified'), undefined, 'fact verdicts are not intent statuses')
})

test('the pre-run family shares amber', () => {
  assert.equal(INTENT_STATUS_DOT.pending, INTENT_STATUS_DOT.waiting)
  assert.notEqual(INTENT_STATUS_DOT.parked, INTENT_STATUS_DOT.pending)
})

test('a pending direction with stop fields gets the stopped chip; parked keeps parked', () => {
  assert.equal(intentStopped({ status: 'pending', stopped_by: 'operator', stopped_reason: '越界' }), true)
  assert.equal(intentStopped({ status: 'pending', stopped_by: '', stopped_reason: '拨号失败' }), true)
  assert.equal(intentStopped({ status: 'pending' }), false)
  assert.equal(intentStopped({ status: 'parked', stopped_by: 'operator', stopped_reason: '停放' }), false)
  assert.equal(intentStopped(undefined), false)

  const pending = intentStatusTint('pending')
  const stopped = intentStatusTint('pending', true)
  assert.ok(stopped)
  assert.notEqual(stopped, pending, 'stopped pending must not reuse plain pending tint')
  assert.equal(intentStatusTint('parked', true), INTENT_STATUS_TINT.parked, 'parked stays parked')
  assert.notEqual(intentStatusDot('pending', true), intentStatusDot('pending'))
  assert.equal(INTENT_STOPPED_LABEL, '已停止')
})
