import test from 'node:test'
import assert from 'node:assert/strict'
import { readFile } from 'node:fs/promises'
import { fileURLToPath } from 'node:url'

async function source(kind: 'views' | 'components', name: string): Promise<string> {
  return readFile(fileURLToPath(new URL(`../src/${kind}/${name}`, import.meta.url)), 'utf8')
}

test('共享页头不再携带暂停说明槽位', async () => {
  const page = await source('components', 'Page.tsx')
  assert.ok(!page.includes('pauseNote'), 'ProjectChrome 不再有 pauseNote 槽位')
  assert.ok(!page.includes('pause-reason'), '页头不再有 data-testid="pause-reason"')
  assert.ok(!page.includes('暂停原因'), '页头不出现暂停原因整句')
})

test('GraphView 不再拼装暂停说明句', async () => {
  const graph = await source('views', 'GraphView.tsx')
  assert.ok(!graph.includes('pauseNote'), '不再拼装 pauseNote，Provider 也不再供给')
  assert.ok(!graph.includes('暂停原因：'), '不再拼「暂停原因：…」整句')
})

test('暂停状态仍经徽标悬停与继续按钮悬停可见', async () => {
  const graph = await source('views', 'GraphView.tsx')
  const badges = graph.match(/<Badge[^>]*title=\{pauseReason\}[\s\S]*?<\/Badge>/g) ?? []
  assert.ok(badges.length >= 3, '三个状态徽标都带 title={pauseReason}')
  assert.match(graph, /resumeAction\?\.reason \?\?/, '按钮悬停仍给出恢复原因')
  assert.match(graph, /resumeLabel = commanderStoodBy \? '继续当前目标' : '继续项目'/, '继续按钮及其双形态保留')
})

test('完成空闲由目标与意图状态推导，不再由暂停种类推导', async () => {
  const graph = await source('views', 'GraphView.tsx')
  assert.doesNotMatch(graph, /completion_standby/, '完成态不再读取旧暂停种类')
  assert.doesNotMatch(graph, /pauseReason\.includes\('目标已完成'\)/, '完成态不再从暂停原因推导')
  assert.match(graph, /projectWorkState\(board\)/, '完成态读取目标与意图推导结果')
  assert.match(graph, /const finished = work\.idle && !paused/, '完成空闲不等于项目暂停')
  assert.match(graph, /已完成 · 空闲/, '完成空闲保留可见标识')
})
