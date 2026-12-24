import assert from 'node:assert/strict'
import { test } from 'node:test'
import { MESSAGE_PULSE_MS, newMessagePairs, queueMessagePulses } from '../src/graph/message-pulses.ts'
import type { IOAObservations, IOAProjectedMessage } from '../src/lib/types.ts'

const participants = {
  p1: { id: 'p1', kind: 'intent', intent_id: 'i1', title: '意图一' },
  p2: { id: 'p2', kind: 'intent', intent_id: 'i2', title: '意图二' },
  commander: { id: 'commander', kind: 'commander', title: '指挥官' },
} satisfies NonNullable<IOAObservations['participants']>

const message = (id: string, from = 'p1', to = 'p2'): IOAProjectedMessage => ({
  ioa_message_id: id, from, to, status: 'saved',
})
const snapshot = (...messages: IOAProjectedMessage[]) => ({ participants, messages })

test('only new live messages mapping to two distinct intentions produce a pulse', () => {
  const before = snapshot(message('old'))
  const after = snapshot(
    { ...message('old'), status: 'delivered' },
    message('new'),
    message('new'),
    message('unknown', 'p1', 'unmapped'),
    message('operator', 'commander', 'p2'),
    message('self', 'p1', 'p1'),
    message('reverse', 'p2', 'p1'),
  )
  assert.deepEqual(newMessagePairs(undefined, after, true), [])
  assert.deepEqual(newMessagePairs(before, after, false), [])
  assert.deepEqual(newMessagePairs(after, after, true), [])
  assert.deepEqual(newMessagePairs(before, after, true), [
    { from: 's:i1', to: 's:i2' },
    { from: 's:i2', to: 's:i1' },
  ])
})

test('message bursts on the same pair share a pulse and expire on schedule', () => {
  const pair = { from: 's:i1', to: 's:i2' }
  const first = queueMessagePulses([], [pair, pair], 100)
  assert.deepEqual(first, [{ ...pair, startedAt: 100 }])
  assert.deepEqual(queueMessagePulses(first, [pair], 450), first)
  assert.deepEqual(queueMessagePulses(first, [], 100 + MESSAGE_PULSE_MS), [])
  const burst = Array.from({ length: 12 }, (_, i) => ({ from: 's:i1', to: `s:other-${i}` }))
  assert.deepEqual(queueMessagePulses([], burst, 200).map(pulse => pulse.to), burst.slice(-6).map(pair => pair.to))
})
