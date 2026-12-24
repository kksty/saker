import { test } from 'node:test'
import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { fileURLToPath } from 'node:url'
import { ApiError, api } from '../src/lib/api.ts'
import {
  EMPTY_GOAL_COVERAGE_DRAFT,
  goalCoverageDraft,
  goalCoverageFromDraft,
  goalCoveragePrefixHint,
  goalCoverageSaveError,
  parseGoalCoverageItems,
} from '../src/lib/goal-coverage.ts'
import type { GoalCoverage } from '../src/lib/types.ts'

test('按换行或逗号切分，trim、去空、去重且保留第一次出现的顺序', () => {
  assert.deepEqual(
    parseGoalCoverageItems(' 10.0.0.5, host:10.0.0.5\n10.0.0.5 ,, \n /admin '),
    ['10.0.0.5', 'host:10.0.0.5', '/admin'],
  )
  assert.deepEqual(parseGoalCoverageItems('web'), ['web'])
  assert.deepEqual(parseGoalCoverageItems(''), [])
  assert.deepEqual(parseGoalCoverageItems(' , \n '), [])
})

test('空草稿发送四个空数组，用来清除已声明的范围', () => {
  const scope = goalCoverageFromDraft(EMPTY_GOAL_COVERAGE_DRAFT)
  assert.deepEqual(scope, { hosts: [], path_prefixes: [], conditions: [], waivers: [] })
  assert.deepEqual(
    Object.keys(scope).sort(),
    ['conditions', 'hosts', 'path_prefixes', 'waivers'],
    '每个字段都要在请求体里：省略字段不是「清除」',
  )
  assert.deepEqual(goalCoverageFromDraft({ ...EMPTY_GOAL_COVERAGE_DRAFT, hosts: '  ' }).hosts, [])
})

test('已声明的范围能装回文本域，再保存不会丢条目', () => {
  const stored: GoalCoverage = {
    hosts: ['10.0.0.5', 'host:10.0.0.6'],
    path_prefixes: ['/web', '/api/'],
    conditions: ['anonymous'],
    waivers: ['10.0.0.5\u0000endpoint\u0000/admin\u0000'],
  }
  const draft = goalCoverageDraft(stored)
  assert.equal(draft.hosts, '10.0.0.5\nhost:10.0.0.6')
  assert.equal(draft.path_prefixes, '/web\n/api/')
  assert.deepEqual(goalCoverageFromDraft(draft), stored)
  assert.deepEqual(goalCoverageDraft(undefined), EMPTY_GOAL_COVERAGE_DRAFT, '未声明就是四个空文本域')
})

test('路径前缀的提示点名不合法的值，但不替操作员改写', () => {
  assert.equal(goalCoveragePrefixHint(['/web', '/api/']), undefined)
  assert.equal(goalCoveragePrefixHint([]), undefined)
  const hint = goalCoveragePrefixHint(['/web', 'web'])
  assert.ok(hint, '缺少前导 / 时要有提示')
  assert.match(hint, /「web」/)
  assert.match(hint, /必须以 \/ 开头/)
  assert.deepEqual(parseGoalCoverageItems('web'), ['web'], '提示不是自动加前缀')
})

test('服务端拒绝原因显示给操作员；没有原因才用兜底文案', () => {
  assert.equal(goalCoverageSaveError(new ApiError(400, '覆盖范围的 path_prefixes 必须以 / 开头（得到 "web"）')), '覆盖范围的 path_prefixes 必须以 / 开头（得到 "web"）')
  assert.match(goalCoverageSaveError(new Error('')), /服务端没有返回原因/)
})

test('保存走 PUT /api/goals/{id}/coverage，且不携带目标修订号', async () => {
  const originalWindow = Object.getOwnPropertyDescriptor(globalThis, 'window')
  const originalFetch = globalThis.fetch
  const calls: { url: string; method?: string; body?: unknown }[] = []
  Object.defineProperty(globalThis, 'window', { configurable: true, value: { location: { pathname: '/p/fixture/' } } })
  globalThis.fetch = (async (url: string, init?: RequestInit) => {
    calls.push({ url: String(url), method: init?.method, body: init?.body ? JSON.parse(String(init.body)) : undefined })
    return new Response('{"id":"g_1","statement":"拿到域管","met":false,"created_at":"2026-12-07T00:00:00Z"}')
  }) as typeof fetch
  try {
    await api.setGoalCoverage('g_1', { hosts: ['10.0.0.5'], path_prefixes: ['/web'], conditions: [], waivers: [] })
    await api.setGoalCoverage('g_1', goalCoverageFromDraft(EMPTY_GOAL_COVERAGE_DRAFT))
    assert.deepEqual(calls, [{
      url: '/p/fixture/api/goals/g_1/coverage',
      method: 'PUT',
      body: { hosts: ['10.0.0.5'], path_prefixes: ['/web'], conditions: [], waivers: [] },
    }, {
      url: '/p/fixture/api/goals/g_1/coverage',
      method: 'PUT',
      body: { hosts: [], path_prefixes: [], conditions: [], waivers: [] },
    }])
    assert.equal('revision' in (calls[0].body as Record<string, unknown>), false, '覆盖范围不是目标正文，不能复用正文的修订号')
  } finally {
    globalThis.fetch = originalFetch
    if (originalWindow) Object.defineProperty(globalThis, 'window', originalWindow)
    else Reflect.deleteProperty(globalThis, 'window')
  }
})

test('对话框把默认收起的覆盖范围块接到 setGoalCoverage', () => {
  const source = readFileSync(
    fileURLToPath(new URL('../src/components/GoalEditorDialog.tsx', import.meta.url)),
    'utf8',
  )
  assert.match(source, /const \[coverageOpen,setCoverageOpen\]=useState\(false\)/, '默认收起')
  assert.match(source, /覆盖范围（可选）/)
  assert.match(source, /api\.setGoalCoverage\(goal\.id,\s*coverageScope\)/)
  assert.match(source, /保存覆盖范围/)
  assert.match(source, /不填=不声明，旧目标行为不变/)
  assert.match(source, /覆盖回执和 ∀ 停手线/)
  const saveCoverage = source.slice(source.indexOf('async function saveCoverage'))
  assert.doesNotMatch(saveCoverage.slice(0, saveCoverage.indexOf('const revisionMissing')), /revision|updateGoal/)
})
