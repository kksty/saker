import test from 'node:test'
import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { fileURLToPath } from 'node:url'

const access = readFileSync(fileURLToPath(new URL('../src/views/Access.tsx', import.meta.url)), 'utf8')
const dock = readFileSync(fileURLToPath(new URL('../src/components/GraphChatDock.tsx', import.meta.url)), 'utf8')
const panel = readFileSync(fileURLToPath(new URL('../src/components/graph/GraphPanel.tsx', import.meta.url)), 'utf8')

test('Access 的 pending 详情就地处置，复用概览的 resolve 契约', () => {
  const pending = /focusedRequest\.status === 'pending' \? \(([\s\S]*?)\) : \(/.exec(access)
  assert.ok(pending, '授权详情必须区分 pending 与已关闭状态')
  assert.match(pending[1], /resolveFocusedRequest\(focusedRequest\)/, 'pending 详情必须有就地处置入口')
  assert.match(access, /api\.resolveOperatorRequest\(request\.id, '操作员已处理'\)/,
    '处置必须调用既有 resolveOperatorRequest，并使用概览卡同一条 resolution')
  assert.match(pending[1], /去概览收件箱处理/)
})

test('Access 的处置有 busy 态、失败提示，并在成功后刷新本页', () => {
  const handler = /async function resolveFocusedRequest\(request: AuthorizationRequest\) \{([\s\S]*?)\n  \}/.exec(access)
  assert.ok(handler, 'resolveFocusedRequest 必须存在')
  assert.match(handler[1], /setResolveBusy\(request\.id\)/, '写操作必须先进入 busy 态')
  assert.match(handler[1], /error: true/, '失败必须留下可显示的提示，不能静默')
  assert.match(handler[1], /refresh\(\)/, '成功后必须刷新当前页的请求/现场数据')
  assert.match(access, /resolveReceipt\?\.id === focusedRequest\.id/)
  assert.match(access, /已标记处理：请求已从待办关闭/)
  assert.match(access, /不会通知指挥官，也不会自动执行或批准任何动作/)
})

test('图谱 dock 挂载 ChatComposer，死掉的「打开通信页」入口不再存在', () => {
  assert.match(dock, /import \{ ChatComposer \}/, 'dock 必须复用现有 composer')
  assert.match(dock, /<ChatComposer\b/, 'dock 必须在内部渲染 ChatComposer')
  assert.doesNotMatch(dock, /打开通信页/, '旧死入口必须删除，而不是留在下一个版本')
  assert.doesNotMatch(dock, /onOpenConversation/, '旧跳转 prop 必须删除')
})

test('GraphPanel 把 board 的 paused/running 与主刷新交给 dock，没有 messages 跳转分支', () => {
  const docked = /<GraphChatDock[\s\S]*?\/>/.exec(panel)
  assert.ok(docked, 'GraphPanel 必须渲染 dock')
  assert.match(docked[0], /paused=\{paused\}/, 'composer 的暂停提示来自 board')
  assert.match(docked[0], /runningExecutors=\{running\}/, 'composer 的在跑提示来自 board')
  assert.match(docked[0], /onSent=\{refresh\}/, '发送成功后刷新 board/snapshot')
  assert.doesNotMatch(docked[0], /onOpenConversation/)
  assert.doesNotMatch(panel, /onNavigate\('messages'\)/, 'dock 不再借 GraphPanel 跳通信页')
})
