import { after, before, test } from 'node:test'
import assert from 'node:assert/strict'
import { readFile } from 'node:fs/promises'
import { fileURLToPath } from 'node:url'
import React from 'react'
import { renderToStaticMarkup } from 'react-dom/server'
import { createTestServer } from './helpers/vite.ts'
import type { Run } from '../src/lib/types.ts'

let server: Awaited<ReturnType<typeof createTestServer>>
let CancelReasonCallout: React.ComponentType<{ run?: Run; stoppedBy?: string; stoppedReason?: string }>

before(async () => {
  server = await createTestServer({ root: fileURLToPath(new URL('..', import.meta.url)) })
  CancelReasonCallout = (await server.ssrLoadModule('/src/components/graph/CancelReasonCallout.tsx'))
    .CancelReasonCallout
})

after(async () => {
  await server?.close()
})

function run(over: Partial<Run> = {}): Run {
  return {
    id: 'r_d05stop',
    intent_id: 'in_d05',
    node: 'local',
    status: 'canceled',
    cancel_cause: 'park',
    exit_reason:
      '停放：d-05 flag 已 submit 且平台 is_completed=true（400 分），loot f_rkvxog5 已入库，回收槽位起新题。',
    started_at: '2026-11-24T22:00:56+08:00',
    ended_at: '2026-11-24T22:02:15+08:00',
    ...over,
  } as Run
}

test('the graph panel renders a stopped direction reason with its stopper', () => {
  const html = renderToStaticMarkup(
    React.createElement(CancelReasonCallout, { run: run(), stoppedBy: 'operator' }),
  )
  assert.match(html, /已停止 · 操作员/)
  assert.match(html, /停放 · d-05 flag 已 submit/, 'the sentence starts with the same status label as the run page')
  const visible = html.replace(/title="[^"]*"/g, '')
  assert.doesNotMatch(visible, /停放：/, 'the category is not said twice in one line')
  assert.match(html, /f_rkvxog5/, 'the evidence id stays readable')
  assert.doesNotMatch(html, /saker-break[^"]*flex-1/, 'the reason owns the full width')
})

test('a last-run failure (empty stoppedBy, non-empty stoppedReason) renders 上一轮运行失败', () => {
  const html = renderToStaticMarkup(
    React.createElement(CancelReasonCallout, { stoppedBy: '', stoppedReason: '拨号失败：连接超时' }),
  )
  assert.match(html, /上一轮运行失败/)
  assert.match(html, /拨号失败：连接超时/)
})

test('a stop without a canceled run falls back to stoppedReason and actor', () => {
  const html = renderToStaticMarkup(
    React.createElement(CancelReasonCallout, { stoppedBy: 'watchdog', stoppedReason: '模型连续空回复' }),
  )
  assert.match(html, /已停止 · 看门狗/)
  assert.match(html, /模型连续空回复/)
  assert.doesNotMatch(html, /原因未记录/)
})

test('a missing reason is said, not invented', () => {
  const html = renderToStaticMarkup(React.createElement(CancelReasonCallout, { run: run({ exit_reason: '' }) }))
  assert.match(html, /原因未记录/)
})

test('the node panel wires stopped_by / stopped_reason and merges stop into park', async () => {
  const panel = await readFile(
    fileURLToPath(new URL('../src/components/graph/GraphNodePanel.tsx', import.meta.url)),
    'utf8',
  )
  assert.match(panel, /node\.stopped && \(\s*<CancelReasonCallout/)
  assert.match(panel, /run=\{latestRun\?\.status === 'canceled' \? latestRun : undefined\}/)
  assert.match(panel, /stoppedBy=\{intent\.stopped_by\}/)
  assert.match(panel, /stoppedReason=\{intent\.stopped_reason\}/)
  assert.doesNotMatch(panel, /cancelIntent|cancelRun/)
})
