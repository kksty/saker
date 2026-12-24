import test from 'node:test'
import assert from 'node:assert/strict'
import { readFile } from 'node:fs/promises'
import { fileURLToPath } from 'node:url'

const view = await readFile(fileURLToPath(new URL('../src/views/ProjectState.tsx', import.meta.url)), 'utf8')

test('状态页有覆盖与盲区块，数据来自只读 coverage 接口', () => {
  assert.match(view, /aria-label="覆盖与盲区"/, '缺少覆盖与盲区块')
  assert.match(view, /data-testid="state-coverage"/)
  assert.match(view, /fetchCoverage\(\{ layer: 'blind', limit: COVERAGE_BLIND_PREVIEW \}\)/)
  assert.match(view, /coverageSummaryText\(data\)/, '摘要必须来自服务端计数')
  assert.match(view, /coverageBlindPreview\(data\)/, '盲区列表必须走有界 helper')
  assert.match(view, /coverageReadError\(state\.error\)/, '读取失败必须显示读取失败')
  assert.match(view, /COVERAGE_EMPTY_TEXT/)
})

test('覆盖区块只是展示，不新增一级入口也不替模型补测', () => {
  const rendered = view.replace(/\/\*[\s\S]*?\*\//g, '').replace(/\/\/.*$/gm, '')
  assert.ok(!/一键补测|补测按钮/.test(rendered), '不能提供一键补测')
  assert.ok(!/覆盖率/.test(rendered), '不能把账本派生数字写成覆盖率')
  assert.ok(!/已发现 \$\{spots\.length\}/.test(rendered), '已发现不能取盲区页长度')
  assert.ok(!/view=coverage|navigate\([^)]*coverage/.test(rendered), '不能新增一级入口')
})
