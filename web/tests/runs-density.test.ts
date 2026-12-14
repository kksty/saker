import test from 'node:test'
import assert from 'node:assert/strict'
import { readFile } from 'node:fs/promises'
import { fileURLToPath } from 'node:url'

import React from 'react'
import { renderToStaticMarkup } from 'react-dom/server'
import { createTestServer } from './helpers/vite.ts'
import { runExecutor } from '../src/lib/run-history.ts'
import type { Run } from '../src/lib/types.ts'

const runs = await readFile(fileURLToPath(new URL('../src/views/Runs.tsx', import.meta.url)), 'utf8')

test('意图标题、执行者和运行次数各自可读，支持运行按角色显示', async () => {
  // 七列挤在单行时，标题只剩两三个字，执行者仅在悬停时可见。
  // 标题与身份需要独立的换行空间。支持运行不能显示合成意图的执行者。
  const server = await createTestServer({ root: fileURLToPath(new URL('..', import.meta.url)) })
  try {
    const { RunRow } = await server.ssrLoadModule('/src/views/Runs.tsx')
    const run: Run = {
      id: 'r_one', intent_id: 'in_alpha', status: 'done', started_at: '2026-01-01T00:00:00Z',
      node: 'local', events: 1, declared_facts: 0, warnings: ['记录缺失'], tokens: 123,
    }
    const title = '核对账户访问边界及授权范围内的报告记录'
    const render = (record: Run) => renderToStaticMarkup(React.createElement(RunRow, {
      run: record, executor: { ...runExecutor(record, undefined, new Map()), ...(record.purpose ? {} : { label: title }) },
      count: 2, active: true, historical: true, alsoRunning: false, onSelect() {},
    }))
    const row = render(run)
    assert.match(row, /aria-pressed="true"/)
    assert.ok(row.includes('>' + title + '<'))
    assert.match(row, />pt_in_alpha</)
    assert.match(row, /共 2 次运行/)
    assert.match(row, /历史记录/)
    assert.match(row, /1 条告警/)
    assert.match(row, /123 Token/)
    assert.doesNotMatch(row, /truncate|line-clamp/)
    const support = render({ ...run, purpose: 'verifier', warnings_dismissed: true })
    assert.match(support, /复核/)
    assert.doesNotMatch(support, /pt_in_alpha|条告警/)
  } finally {
    await server.close()
  }
})

test('Token 记账标题写明项目范围，不再暗示是这次 run 的', () => {
  assert.match(runs, /本项目 Token 记账（与所选 run 无关）/)
  assert.match(runs, /本项目累计，与所选 run 无关/)
  // 旧标题（把项目累计写成单 run 语境）不能再出现在源码里。
  assert.doesNotMatch(runs, /Token 分账 · 本项目累计/, '旧的单 run 语境标题必须消失')
  // 读取能力不能随标题一起删：卡片还在，且仍只在展开后聚合读取。
  assert.match(runs, /<TokenBreakdownCard breakdown=\{usage\.data\} error=\{usage\.error\} loading=\{usage\.loading\} \/>/)
  assert.match(runs, /open \? api\.usageBreakdown\(\) : Promise\.resolve\(undefined\)/)
  assert.match(runs, /<RunTokenSection key=\{`tokens-\$\{current\.id\}`\} runID=\{current\.id\} \/>/)
})

test('选中、搜索、失败过滤与虚拟化契约原样保留', () => {
  assert.match(runs, /aria-pressed=\{active\}/)
  assert.match(runs, /setFilter\(e\.target\.value\)/)
  assert.match(runs, /<ToggleGroup value=\{activeFilter\} ariaLabel="运行状态筛选"/)
  assert.match(runs, /if \(activeFilter !== next\) setStatus\(next\b/)
  // 前六行不虚拟化，之后的行走 content-visibility 并配对 contain-intrinsic-size。
  assert.match(runs, /index >= 6 \? '\[contain-intrinsic-size:auto_6rem\] \[content-visibility:auto\]' : ''/)
  assert.match(runs, /<ul role="list"/)
  assert.match(runs, /aria-label="执行者与运行记录"/)
})

test('没有「必看」/配额/自动排序一类判断', () => {
  assert.doesNotMatch(runs, /必看/)
  assert.doesNotMatch(runs, /配额/)
  assert.doesNotMatch(runs, /自动排序/)
})
