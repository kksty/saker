import test from 'node:test'
import assert from 'node:assert/strict'
import { readFile } from 'node:fs/promises'
import { fileURLToPath } from 'node:url'

const overview = await readFile(fileURLToPath(new URL('../src/views/Overview.tsx', import.meta.url)), 'utf8')

test('主机提及不被写成未覆盖', () => {
  assert.ok(!overview.includes('未覆盖主机'), '分组标题不能把「没有意图提及」称为未覆盖')
  assert.ok(!overview.includes('台主机没有意图覆盖'), '摘要不能把「没有意图提及」称为未覆盖')
  assert.match(overview, /台主机无在办意图提及/, '摘要必须说「无在办意图提及」')
  assert.match(overview, /label="无在办意图提及的主机"/, '分组标题必须说「无在办意图提及」')
  assert.match(overview, /提及不等于覆盖/, '空状态要说明提及不等于覆盖')
})

test('这类主机仍按记录的在办意图计算，不猜覆盖率', () => {
  assert.match(overview, /const unmentioned = \(board\.coverage \?\? \[\]\)\.filter\(\(c\) => !c\.open && !c\.running\)/)
  assert.ok(!/\bcoverageRate\b|\b覆盖率\b/.test(overview), '不要让概览显示一个由意图名字推导的覆盖率')
})
