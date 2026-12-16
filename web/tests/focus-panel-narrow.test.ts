// Narrow-focus contract for FocusPanel.
//
// At 320x568 the long explanation used to fill the first screen and push the
// fact list out of view. The explanation now folds behind a one-line summary and
// a 「查看说明」 toggle on narrow screens; desktop keeps the full text (the
// responsive part is pure CSS via `sm:`, so a render without a window or
// matchMedia has no wrong viewport default). This suite pins the DOM/state
// contract; the first-row geometry at 320x568 and 390x844 is asserted by
// scripts/acceptance/focus-context-ui.cjs.
//
// Failure that motivated the test: with the description expanded, the first
// [data-testid="focus-fact"] started below the 568px viewport, and the toggle
// could not collapse it.
import { after, afterEach, before, test } from 'node:test'
import assert from 'node:assert/strict'
import { fileURLToPath } from 'node:url'
import React from 'react'
import { act, create, type ReactTestInstance, type ReactTestRenderer } from 'react-test-renderer'
import { createTestServer } from './helpers/vite.ts'

let server: Awaited<ReturnType<typeof createTestServer>>
let renderer: ReactTestRenderer | undefined
let FocusPanel: any
let api: any
let origIntents: any
let origFocus: any
const oldWindow = Object.getOwnPropertyDescriptor(globalThis, 'window')

const AT = '2026-11-12T10:00:00+08:00'
const calls: any[] = []

function focusRow(id: string, temperature: 'hot' | 'warm' | 'cold', title: string, reasons: string[]) {
  return {
    id,
    kind: 'vuln',
    title,
    summary: '离线示例：' + title,
    status: 'unverified',
    temperature,
    reasons,
    claim_version: 2,
    record_version: 3,
    source_run_id: 'run_1',
    observed_at: AT,
    query: '/api/facts/' + id,
  }
}

function focusPage(layer: string, cursor: string) {
  const hot = [
    focusRow('f_hot_1', 'hot', '热行：必要前提事实', ['required']),
    focusRow('f_hot_2', 'hot', '热行：固定事实', ['pinned']),
  ]
  const warm = [focusRow('f_warm_1', 'warm', '温行：来源链事实', ['provenance', 'same_recorded_entity'])]
  const cold = [
    focusRow('f_cold_1', 'cold', '冷行：旁站资产笔记', []),
    focusRow('f_cold_2', 'cold', '冷行：历史端口', []),
  ]
  const base = {
    intent_id: 'in_1',
    layer,
    hot: hot.length,
    warm: warm.length,
    cold: cold.length,
    index_query: '/api/focus?intent=in_1',
    cold_query: '/api/focus?intent=in_1&layer=cold',
    fact_query: '/api/facts?intent=in_1',
    premises: '.saker/context.json',
    experience_query: '/api/experience?intent=in_1',
    snapshot_version: { epoch: 'fixture-snapshot', seq: 7 },
  }
  if (layer === 'cold') return { ...base, facts: cold, total: cold.length, has_more: false }
  if (layer === 'hot') return { ...base, facts: hot, total: hot.length, has_more: false }
  if (layer === 'warm') return { ...base, facts: warm, total: warm.length, has_more: false }
  // Default bounded index: page 1 is the two hot rows; the cursor appends warm.
  if (cursor) return { ...base, facts: warm, total: 3, has_more: false }
  return { ...base, facts: hot, total: 3, has_more: true, next_cursor: 'cursor-focus-2' }
}

function textOf(node: ReactTestInstance): string {
  return node.children.map((child) => (typeof child === 'string' ? child : textOf(child))).join('')
}

function hostByTestId(root: ReactTestRenderer, id: string): ReactTestInstance {
  const nodes = root.root.findAll(
    (node) => typeof node.type === 'string' && node.props['data-testid'] === id,
  )
  assert.equal(nodes.length, 1, `expected exactly one host node with data-testid="${id}"`)
  return nodes[0]
}

function hostButtons(root: ReactTestRenderer): ReactTestInstance[] {
  return root.root.findAllByType('button')
}

async function mount(onOpenFact: (id: string) => void) {
  await act(async () => {
    renderer = create(React.createElement(FocusPanel, { onOpenFact }))
    await new Promise((resolve) => setTimeout(resolve, 0))
    await new Promise((resolve) => setTimeout(resolve, 0))
  })
  return renderer!
}

async function pickIntent(root: ReactTestRenderer, id = 'in_1') {
  const select = root.root.findByType('select')
  await act(async () => {
    select.props.onChange({ target: { value: id } })
    await new Promise((resolve) => setTimeout(resolve, 0))
    await new Promise((resolve) => setTimeout(resolve, 0))
    await new Promise((resolve) => setTimeout(resolve, 0))
  })
}

before(async () => {
  server = await createTestServer({ root: fileURLToPath(new URL('..', import.meta.url)) })
  FocusPanel = (await server.ssrLoadModule('/src/components/FocusPanel.tsx')).FocusPanel
  api = (await server.ssrLoadModule('/src/lib/api.ts')).api
  origIntents = api.intents
  origFocus = api.focus

  // Only location.pathname is read by projectID(). Deliberately no
  // matchMedia/innerWidth: the responsive fold is CSS (`sm:`), not JS.
  Object.defineProperty(globalThis, 'window', {
    configurable: true,
    value: {
      location: { pathname: '/p/fixture/', search: '?view=state&tab=focus', hash: '' },
      addEventListener() {},
      removeEventListener() {},
    },
  })
})

afterEach(async () => {
  api.intents = origIntents
  api.focus = origFocus
  calls.length = 0
  await act(async () => {
    renderer?.unmount()
    renderer = undefined
  })
})

after(async () => {
  if (oldWindow) Object.defineProperty(globalThis, 'window', oldWindow)
  else Reflect.deleteProperty(globalThis, 'window')
  await server?.close()
})

function mockApi() {
  api.intents = async () => [
    { id: 'in_1', title: '验证登录口越权读取' },
    { id: 'in_2', title: '另一条意图' },
  ]
  api.focus = async (request: any) => {
    calls.push(request)
    return focusPage(request.layer ?? 'focus', request.cursor ?? '')
  }
}

test('the explanation starts folded behind a summary + toggle and expands on demand; desktop classes keep it open', async () => {
  mockApi()
  const root = await mount(() => {})

  // No matchMedia on the stub: nothing here depends on a JS viewport guess.
  assert.equal((globalThis as any).window.matchMedia, undefined)
  // The intent options arrived from the poll and the picker is usable.
  assert.equal(root.root.findByType('select').props['aria-label'], '焦点意图')
  assert.equal(root.root.findAllByType('option').length, 3)

  const toggle = hostByTestId(root, 'focus-intro-toggle')
  const summary = hostByTestId(root, 'focus-intro-summary')
  const summaryRow = hostByTestId(root, 'focus-intro-summary-row')
  const body = hostByTestId(root, 'focus-intro-body')
  assert.equal(toggle.props['aria-expanded'], false)
  assert.equal(textOf(toggle).trim(), '查看说明')
  assert.equal(toggle.props['aria-controls'], body.props.id)
  // Summary is the one-glance line; the full text stays in the DOM (hidden) so
  // aria-controls resolves, and wraps instead of overflowing when opened.
  assert.match(textOf(summary), /只读、不是新结论/)
  assert.match(textOf(body), /完整前提目录/)
  assert.match(textOf(body), /\.saker\/context\.json/)
  // Narrow hides the summary/toggle row only on `sm:` upward, and the body is
  // open from `sm:` upward regardless of the narrow toggle state.
  assert.match(String(summaryRow.props.className), /\bsm:hidden\b/)
  assert.equal(
    summaryRow.findAll((node) => typeof node.type === 'string' && node.props['data-testid'] === 'focus-intro-toggle').length,
    1,
  )
  assert.equal(
    summaryRow.findAll((node) => typeof node.type === 'string' && node.props['data-testid'] === 'focus-intro-summary').length,
    1,
  )
  assert.match(String(body.props.className), /\bhidden\b/)
  assert.match(String(body.props.className), /\bsm:block\b/)

  await act(async () => { toggle.props.onClick() })
  const openToggle = hostByTestId(root, 'focus-intro-toggle')
  const openBody = hostByTestId(root, 'focus-intro-body')
  assert.equal(openToggle.props['aria-expanded'], true)
  assert.equal(textOf(openToggle).trim(), '收起说明')
  assert.match(String(openBody.props.className), /\bblock\b/)
  assert.match(String(openBody.props.className), /\bsm:block\b/)
  assert.doesNotMatch(String(openBody.props.className), /\bhidden\b/)

  await act(async () => { openToggle.props.onClick() })
  const closedToggle = hostByTestId(root, 'focus-intro-toggle')
  const closedBody = hostByTestId(root, 'focus-intro-body')
  assert.equal(closedToggle.props['aria-expanded'], false)
  assert.equal(textOf(closedToggle).trim(), '查看说明')
  assert.match(String(closedBody.props.className), /\bhidden\b/)
})

test('selecting an intent keeps the controls and counts and renders the first focus facts', async () => {
  mockApi()
  const opened: string[] = []
  const root = await mount((id) => opened.push(id))
  await pickIntent(root)

  assert.equal(calls.length, 1)
  assert.equal(calls[0].intent, 'in_1')
  assert.equal(calls[0].layer, 'focus')
  assert.equal(calls[0].limit, 50)

  const rows = root.root.findAll(
    (node) => typeof node.type === 'string' && node.props['data-testid'] === 'focus-fact',
  )
  assert.equal(rows.length, 2)
  assert.match(textOf(rows[0]), /f_hot_1/)
  assert.match(textOf(rows[0]), /必要前提/)
  assert.match(textOf(rows[1]), /f_hot_2/)

  const counts = textOf(hostByTestId(root, 'focus-counts'))
  assert.match(counts, /热 2/)
  assert.match(counts, /温 1/)
  assert.match(counts, /冷 2/)
  assert.match(counts, /快照 snapshot #7/)
  assert.match(counts, /本页 焦点/)
  // The current-layer explanation is still present next to the switch.
  assert.equal(
    root.root.findAll(
      (node) =>
        typeof node.type === 'string' &&
        node.type === 'span' &&
        textOf(node) === '热 + 温：本次派发的有界索引',
    ).length,
    1,
  )
  // Intent select, layer switch and refresh stay in the toolbar.
  assert.ok(root.root.findByType('select'))
  assert.equal(hostByTestId(root, 'focus-layer-switch').props.role, 'group')
  assert.equal(hostButtons(root).filter((button) => textOf(button).trim() === '刷新').length, 1)
  // Choosing an intent must not silently unfold the explanation.
  assert.equal(hostByTestId(root, 'focus-intro-toggle').props['aria-expanded'], false)

  // "在图谱中打开" still hands the row's fact to the host action.
  const openGraph = hostButtons(root).filter((button) => textOf(button).trim() === '在图谱中打开')
  assert.equal(openGraph.length, 2)
  await act(async () => { openGraph[0].props.onClick() })
  assert.deepEqual(opened, ['f_hot_1'])

  // "继续加载" appends the next page of the same frozen snapshot.
  const more = hostButtons(root).find((button) => textOf(button).trim() === '继续加载')
  assert.ok(more, 'has_more page exposes 继续加载')
  await act(async () => {
    more!.props.onClick()
    await new Promise((resolve) => setTimeout(resolve, 0))
    await new Promise((resolve) => setTimeout(resolve, 0))
  })
  assert.equal(calls.length, 2)
  assert.equal(calls[1].cursor, 'cursor-focus-2')
  assert.equal(calls[1].layer, 'focus')
  assert.equal(
    root.root.findAll(
      (node) => typeof node.type === 'string' && node.props['data-testid'] === 'focus-fact',
    ).length,
    3,
  )
  assert.match(textOf(root.root), /已载入 3 \/ 3/)
  assert.match(textOf(hostByTestId(root, 'focus-counts')), /本页 焦点/)
})

test('the layer switch still changes the query, the counts/hint and the rendered rows', async () => {
  mockApi()
  const root = await mount(() => {})
  await pickIntent(root)

  const group = hostByTestId(root, 'focus-layer-switch')
  const cold = group.findAllByType('button').find((button) => textOf(button).trim() === '冷')
  assert.ok(cold, 'cold layer option is available')
  await act(async () => {
    cold!.props.onClick()
    await new Promise((resolve) => setTimeout(resolve, 0))
    await new Promise((resolve) => setTimeout(resolve, 0))
    await new Promise((resolve) => setTimeout(resolve, 0))
  })

  assert.equal(calls.at(-1).layer, 'cold')
  const counts = textOf(hostByTestId(root, 'focus-counts'))
  assert.match(counts, /本页 冷/)
  assert.match(counts, /热 2/)
  const rows = root.root.findAll(
    (node) => typeof node.type === 'string' && node.props['data-testid'] === 'focus-fact',
  )
  assert.equal(rows.length, 2)
  assert.ok(rows.every((row) => row.props['data-temperature'] === 'cold'))
  assert.match(textOf(rows[0]), /f_cold_1/)
  // The current-layer explanation follows the switch.
  assert.equal(
    root.root.findAll(
      (node) =>
        typeof node.type === 'string' &&
        node.type === 'span' &&
        textOf(node) === '未被本意图引用的其余事实，始终可检索',
    ).length,
    1,
  )
})
