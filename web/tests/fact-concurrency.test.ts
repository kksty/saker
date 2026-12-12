// The derived overlap window is shown in the words the task book uses; only a
// non-empty list produces a line, and a capped list names its real count.
import { test } from 'node:test'
import assert from 'node:assert/strict'
import { concurrentIntentsLine } from '../src/lib/fact-concurrency.ts'
import type { ConcurrentIntents } from '../src/lib/types.ts'

const note = '按 run 的起止时间派生：声明这条事实的 run 从起跑到这条事实落账之间，这些意图也有 run 在跑。只是时间重叠，不说明它们互相影响。'

function view(over: Partial<ConcurrentIntents> = {}): ConcurrentIntents {
  return {
    window_from: '2026-12-01T10:00:00Z',
    window_to: '2026-12-01T10:30:00Z',
    intents: [{ intent_id: 'in_b', title: '乙' }],
    total: 1,
    note,
    ...over,
  }
}

test('nothing to list means no line', () => {
  assert.equal(concurrentIntentsLine(null), '')
  assert.equal(concurrentIntentsLine(undefined), '')
  assert.equal(concurrentIntentsLine(view({ intents: [], total: 0 })), '')
})

test('the line names the intents and keeps the time-overlap caveat', () => {
  assert.equal(
    concurrentIntentsLine(view()),
    '落账时同时在跑的其他意图：in_b《乙》；只是时间重叠，不说明它们互相影响。',
  )
  assert.equal(
    concurrentIntentsLine(view({
      intents: [
        { intent_id: 'in_b', title: '乙' },
        { intent_id: 'in_c', title: '丙' },
      ],
      total: 2,
    })),
    '落账时同时在跑的其他意图：in_b《乙》、in_c《丙》；只是时间重叠，不说明它们互相影响。',
  )
})

test('a capped list names the real count, not the listed one', () => {
  const intents = Array.from({ length: 6 }, (_, i) => ({ intent_id: `in_${i}`, title: `意图${i}` }))
  const line = concurrentIntentsLine(view({ intents, total: 8 }))
  assert.match(line, /（共 8 条，只列前 6 条）/)
  assert.match(line, /只是时间重叠，不说明它们互相影响。/)
})
