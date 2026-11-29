// The console shows the observed session state, not a tool-call guess. These
// pin the label mapping and the pulse rule (observed state wins over the legacy
// counter, which new rows no longer update).
import { test } from 'node:test'
import assert from 'node:assert/strict'
import { helperActiveCount, sessionActivityLabel } from '../src/lib/session-activity.ts'

test('observed session states have one console sentence each', () => {
  assert.equal(sessionActivityLabel('active'), '子会话仍活动')
  assert.equal(sessionActivityLabel('ended'), '子会话已结束')
  assert.equal(sessionActivityLabel('unknown'), '子会话观测未知')
  assert.equal(sessionActivityLabel(undefined), '')
  assert.equal(sessionActivityLabel(''), '')
})

test('the pulse prefers the observed state over the legacy counter', () => {
  assert.equal(helperActiveCount({ session_activity: 'active', native_subagent_active: 0 }), 1)
  assert.equal(helperActiveCount({ session_activity: 'ended', native_subagent_active: 9 }), 0)
  assert.equal(helperActiveCount({ session_activity: 'unknown', native_subagent_active: 9 }), 0)
  // Old rows have no observed state: the historical counter still explains them.
  assert.equal(helperActiveCount({ native_subagent_active: 2 }), 2)
  assert.equal(helperActiveCount({}), 0)
})
