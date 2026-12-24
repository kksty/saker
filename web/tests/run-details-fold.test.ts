import test from 'node:test'
import assert from 'node:assert/strict'
import { readFile } from 'node:fs/promises'
import { fileURLToPath } from 'node:url'

const runs = await readFile(fileURLToPath(new URL('../src/views/Runs.tsx', import.meta.url)), 'utf8')

const OPEN = '<RunDetailsFold runID={current.id}>'
const CLOSE = '</RunDetailsFold>'

test('四个参考块收进唯一的外层入口', () => {
  assert.equal((runs.match(/<RunDetailsFold\b/g) ?? []).length, 1, '这四个块必须共用一个外层入口')
  assert.equal(runs.split(CLOSE).length - 1, 1, '外层容器必须完整闭合')
  assert.ok(runs.indexOf(OPEN) >= 0, '运行诊断入口必须挂载')
})

test('外层入口叫「运行诊断」，不再和右侧面板标题重名', () => {
  const start = runs.indexOf('function RunDetailsFold')
  const end = runs.indexOf('function RunTokenSection')
  assert.ok(start >= 0 && end > start, 'RunDetailsFold 与 RunTokenSection 必须都还在')
  const fold = runs.slice(start, end)
  assert.match(fold, /运行诊断/, '外层入口必须改用「运行诊断」')
  assert.doesNotMatch(fold, /运行详情/, '外层入口不得复用右侧面板的「运行详情」')
  assert.match(fold, /配置与证据 · 工具审批 · 原生会话 · Token 分账/, '副提示保留')
})

test('外层默认收起，且按 run 记忆', () => {
  assert.match(
    runs,
    /useSessionState\(`runs\.details\.\$\{runID\}`, false\)/,
    '外层入口必须默认 false，并通过 runID 按 run 记忆',
  )
})

test('四个子块仍在外层内部且内容可达', () => {
  const start = runs.indexOf(OPEN)
  const end = runs.indexOf(CLOSE)
  assert.ok(start >= 0 && end > start, '外层容器必须完整闭合')
  const inner = runs.slice(start, end)
  assert.match(inner, /memoryKey=\{`runs\.metadata\.\$\{current\.id\}`\}/, '运行配置与证据必须在运行详情里')
  assert.match(inner, /<RunEvidenceView run=\{current\}/, '证据视图不能在收起时被删掉')
  assert.match(inner, /工具调用审批 · 会话 \{current\.session_id\.slice\(0, 10\)\}…/, '工具调用审批必须在运行详情里')
  assert.match(inner, /memoryKey=\{`runs\.native\.\$\{current\.id\}`\}/, '原生会话必须在运行详情里')
  assert.match(inner, /<RunCommandsPanel runID=\{current\.id\} sessionID=\{current\.session_id\} \/>/, '命令目录必须仍可达')
  assert.match(inner, /<RunHistoryPanel runID=\{current\.id\} sessionID=\{current\.session_id\} \/>/, '宿主历史必须仍可达')
  assert.match(inner, /<RunTokenSection key=\{`tokens-\$\{current\.id\}`\} runID=\{current\.id\} \/>/, 'Token 分账必须仍可达')
})

test('审批卡保持不自动拨宿主', () => {
  assert.match(runs, /autoLoad=\{false\}/, 'GuardrailCard 的 autoLoad={false} 不能丢')
  assert.match(runs, /<GuardrailCard[\s\S]{0,200}?autoLoad=\{false\}/)
})
