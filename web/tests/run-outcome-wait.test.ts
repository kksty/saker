import { test } from 'node:test'
import assert from 'node:assert/strict'
import { readFile } from 'node:fs/promises'
import { fileURLToPath } from 'node:url'
import { intentWaitText, intentWaitWakeLabel } from '../src/lib/format.ts'

const runsSrc = await readFile(fileURLToPath(new URL('../src/views/Runs.tsx', import.meta.url)), 'utf8')

test('a transport self-heal run names the attempt from the recorded count', () => {
  assert.match(runsSrc, /auto_resume_attempt/)
  assert.match(
    runsSrc,
    /网络中断，自动重跑第 \{current\.auto_resume_attempt\} 次（上限 3）/,
    'the sentence is the contract wording, built from the field, not from error text',
  )
})

test('an intentional host close is not offered as something to rerun', () => {
  assert.match(runsSrc, /current\.failure_class === 'intentional'/)
  assert.match(runsSrc, /宿主主动关闭，未续跑/)
  assert.doesNotMatch(runsSrc, /failure_class.*includes\(/)
})

test('a yielded run does not print its yield as a cancel reason', () => {
  assert.match(runsSrc, /yieldOnly/)
  assert.match(runsSrc, /!yieldOnly/)
})

test('operator and external-action waits do not read as child waits', () => {
  assert.equal(intentWaitText({ operator: { request: '登录一次' } }), '等待人工：登录一次')
  assert.equal(
    intentWaitText({ operator: { request: '登录一次', resolution: 'unavailable' } }),
    '等待人工：登录一次（无法完成）',
  )
  assert.equal(intentWaitText({ actions: ['a', 'b'], mode: 'any' }), '等待 2 个外部动作（任一结果）')
  assert.equal(intentWaitText(undefined), '')
})

test('a timeout awaiting redispatch is distinguished from a ready result', () => {
  assert.equal(intentWaitWakeLabel({ wake_pending: true, wake_reason: 'timeout' }), '等待超时 · 待唤醒')
  assert.equal(intentWaitWakeLabel({ wake_pending: true, wake_reason: 'actions' }), '结果已就绪 · 待唤醒')
  assert.equal(intentWaitWakeLabel({ wake_reason: 'timeout' }), '')
})
