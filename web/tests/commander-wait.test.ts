import test from 'node:test'
import assert from 'node:assert/strict'
import { readFile } from 'node:fs/promises'
import { fileURLToPath } from 'node:url'
import { deadlineLabel, phaseDetail } from '../src/lib/decider.ts'

const read = (rel: string) =>
  readFile(fileURLToPath(new URL(`../src/${rel}`, import.meta.url)), 'utf8')

test('deadlineLabel: remaining or overdue, in minutes then hours; nothing when none is set', () => {
  const now = new Date('2026-11-30T18:00:00+08:00').getTime()
  assert.equal(deadlineLabel(undefined, now), undefined)
  assert.equal(deadlineLabel({ due_at: 'not-a-time', set_at: '' }, now), undefined)

  const ahead = deadlineLabel({ due_at: '2026-11-30T18:45:00+08:00', set_at: '' }, now)
  assert.equal(ahead?.overdue, false)
  assert.match(ahead?.text ?? '', /^自设截止 .+（剩余 45 分钟）$/)

  const far = deadlineLabel({ due_at: '2026-11-30T20:05:00+08:00', set_at: '' }, now)
  assert.match(far?.text ?? '', /（剩余 2 小时 5 分）$/)

  const soon = deadlineLabel({ due_at: '2026-11-30T18:00:20+08:00', set_at: '' }, now)
  assert.match(soon?.text ?? '', /（剩余 不到 1 分钟）$/)

  const overdue = deadlineLabel({ due_at: '2026-11-30T16:50:00+08:00', set_at: '' }, now)
  assert.equal(overdue?.overdue, true)
  assert.match(overdue?.text ?? '', /（已到 1 小时 10 分）$/)
})

test('the commander line shows the deadline only when the decider reports one', async () => {
  const overview = await read('views/Overview.tsx')
  assert.match(overview, /deadlineLabel\(dec\?\.deadline\)/, 'the commander line must read decider.deadline')
  assert.match(overview, /deadline\.overdue \? 'text-warning' : 'text-ink-3'/, 'an overdue deadline is a warning')
  assert.equal(
    phaseDetail({ enabled: true, rounds: 0, tokens_total: 0, stalled: 0, activity: { phase: 'idle', detail: '上一轮没有动作' } }),
    '上一轮没有动作',
  )
})

test('the overview names a project waiting on the operator by the backend note', async () => {
  const overview = await read('views/Overview.tsx')
  assert.match(overview, /note\.code === 'waiting_operator'/, 'the verdict is the project_actions note code')
  assert.match(
    overview,
    /status\.paused \? '暂停中' : waitingOperator \? '等待操作员' : workIdle \? '已完成 · 空闲' : '运行中'/,
    'the badge order is paused, then waiting, then completed idle, then running',
  )
  assert.match(overview, /projectWorkState\(board\)\.idle/, 'completed idle comes from project work state')
})

test('the inbox says how long each row has waited next to its time', async () => {
  const inbox = await read('components/OperatorInboxCard.tsx')
  assert.match(inbox, /const time = fmtTime\(at\)/)
  assert.match(inbox, /const age = fmtAgo\(at\)/)
  assert.match(inbox, /\{time\}[\s\S]{0,160}!time\.startsWith\(age\)[\s\S]{0,80}\{age\}/, 'absolute time first, then the age when it adds information')
})
