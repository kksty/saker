import { test } from 'node:test'
import assert from 'node:assert/strict'
import { chatIncludesExecutors, chatSummary } from '../src/lib/chat.ts'
import type { ChatResult } from '../src/lib/types.ts'

test('only the "all" target includes executors', () => {
  assert.equal(chatIncludesExecutors('commander'), false)
  assert.equal(chatIncludesExecutors('all'), true)
})

test('a commander-only turn reports the row and makes no executor claim', () => {
  const summary = chatSummary({
    to: 'commander',
    commander: { message_id: 'm_1', status: 'queued' },
    delivered: [],
    skipped: [],
  })
  assert.match(summary.commander, /指挥官 · 已排队（m_1）/)
  assert.equal(summary.executors, '')
  assert.equal(summary.skipped, '')
})

test('accepted, queued and unknown receipts never imply delivery or a future read', () => {
  const result: ChatResult = {
    to: 'all',
    commander: { message_id: 'm_1', status: 'accepted' },
    delivered: [
      { intent_id: 'in_a', participant_id: 'pt_in_a', title: '侦察意图', status: 'accepted' },
      { intent_id: 'in_b', participant_id: 'pt_in_b', title: '应用层意图', status: 'queued' },
      { intent_id: 'in_d', participant_id: 'pt_in_d', title: '其他意图', status: 'unknown' },
    ],
    skipped: [{ intent_id: 'in_c', participant_id: 'pt_in_c', title: '组件意图', status: 'parked' }],
  }
  const summary = chatSummary(result)
  assert.match(summary.commander, /IOA 已接受/)
  assert.match(summary.executors, /IOA 已接受 1 条，已排队 1 条，投递结果未知 1 条/)
  assert.doesNotMatch(summary.commander + summary.executors, /已送达|已送入|下一轮可见/)
  assert.match(summary.skipped, /跳过 1 个已结束\/停放意图：组件意图（停放）/)
})

test('an all turn with no eligible executors says so', () => {
  const summary = chatSummary({
    to: 'all',
    commander: { message_id: 'm_2', status: 'queued' },
    delivered: [],
    skipped: [],
  })
  assert.equal(summary.executors, '执行者：当前没有可接收的执行者')
})

test('the skipped list is clipped to three names', () => {
  const result: ChatResult = {
    to: 'all',
    commander: { message_id: 'm_3', status: 'queued' },
    delivered: [],
    skipped: ['a', 'b', 'c', 'd'].map((id) => ({
      intent_id: `in_${id}`,
      participant_id: `pt_in_${id}`,
      title: `意图${id}`,
      status: 'done',
    })),
  }
  const summary = chatSummary(result)
  assert.match(summary.skipped, /…$/)
  assert.equal((summary.skipped.match(/意图[a-d]/g) ?? []).length, 3)
})
