// Narrow vulnerability-library contract.
//
// At 320x568 the search/project/sort/page-size/export rows plus two rows of
// severity chips and five rows of label chips used to fill the whole first
// screen, so no vulnerability row was visible. The library now folds tags,
// sort, page size and export behind one 「更多筛选」 disclosure on narrow
// screens; search, project and severity stay outside, and an active-filter
// summary + 「清除筛选」 stay outside too so a collapsed label/sort is never
// invisible. Desktop keeps every control inline (the fold is CSS `sm:`; the
// browser geometry check lives in scripts/acceptance/console-gallery.cjs).
//
// Failure that motivated the test: the label chip row alone took five lines at
// 320px, and there was no way to see or clear a selected secondary filter while
// the secondary controls were folded.
import { after, afterEach, before, test } from 'node:test'
import assert from 'node:assert/strict'
import { fileURLToPath } from 'node:url'
import React from 'react'
import { act, create, type ReactTestInstance, type ReactTestRenderer } from 'react-test-renderer'
import { createTestServer } from './helpers/vite.ts'
import { installFormElementShim } from './helpers/dom.ts'

let server: Awaited<ReturnType<typeof createTestServer>>
let renderer: ReactTestRenderer | undefined
let Vulns: any
let Input: any
let api: any
let origVulns: any

const calls: any[] = []
const listeners = new Map<string, Set<(ev?: unknown) => void>>()
const oldWindow = Object.getOwnPropertyDescriptor(globalThis, 'window')
const oldDocument = Object.getOwnPropertyDescriptor(globalThis, 'document')
const oldFormElement = Object.getOwnPropertyDescriptor(globalThis, 'HTMLFormElement')

const loc = {
  pathname: '/g/',
  search: '?view=vulns',
  hash: '',
  origin: 'http://console.test',
  assign() {},
}

function emit(type: string) {
  for (const fn of listeners.get(type) ?? []) fn({ type })
}

function resetLocation(search = '?view=vulns') {
  loc.pathname = '/g/'
  loc.search = search
  loc.hash = ''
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

function samplePage(over: Record<string, unknown> = {}) {
  return {
    vulns: [
      {
        id: 'gv_1',
        project_id: 'p1',
        project: 'Acme',
        source_id: 'f_1',
        title: 'SQL 注入',
        summary: '示例摘要',
        severity: 'high',
        label: 'pending',
        created_at: '2026-12-08T10:00:00Z',
        updated_at: '2026-12-08T10:00:00Z',
      },
      {
        id: 'gv_2',
        project_id: 'p1',
        project: 'Acme',
        source_id: 'f_2',
        title: '越权读订单',
        summary: '示例摘要二',
        severity: 'critical',
        label: 'in_progress',
        created_at: '2026-12-08T11:00:00Z',
        updated_at: '2026-12-08T11:00:00Z',
      },
    ],
    total: 5,
    matched: 2,
    by_label: {
      pending: 1,
      in_progress: 1,
      confirmed: 0,
      resolved: 0,
      fixed: 0,
      false_positive: 0,
      ignored: 0,
      duplicate: 0,
      risk_accepted: 0,
    },
    by_severity: { critical: 1, high: 1, medium: 0, low: 0, none: 0 },
    page: 1,
    page_size: 200,
    ...over,
  }
}

async function mount() {
  await act(async () => {
    renderer = create(React.createElement(Vulns, {}))
    await new Promise((resolve) => setTimeout(resolve, 0))
    await new Promise((resolve) => setTimeout(resolve, 0))
  })
  return renderer!
}

async function flush(ms = 0) {
  await act(async () => {
    await new Promise((resolve) => setTimeout(resolve, ms))
    await new Promise((resolve) => setTimeout(resolve, 0))
  })
}

before(async () => {
  installFormElementShim()
  server = await createTestServer({ root: fileURLToPath(new URL('..', import.meta.url)) })
  Vulns = (await server.ssrLoadModule('/src/views/Vulns.tsx')).Vulns
  Input = (await server.ssrLoadModule('@cyber/ui')).Input
  api = (await server.ssrLoadModule('/src/lib/api.ts')).api
  origVulns = api.vulns

  Object.defineProperty(globalThis, 'window', {
    configurable: true,
    value: {
      location: loc,
      history: {
        replaceState(_state: unknown, _title: string, url: string) {
          const next = new URL(url, 'http://console.test')
          loc.pathname = next.pathname
          loc.search = next.search
          loc.hash = next.hash
        },
        pushState(_state: unknown, _title: string, url: string) {
          const next = new URL(url, 'http://console.test')
          loc.pathname = next.pathname
          loc.search = next.search
          loc.hash = next.hash
        },
      },
      setInterval: () => 1,
      clearInterval() {},
      setTimeout,
      clearTimeout,
      addEventListener(type: string, fn: (ev?: unknown) => void) {
        if (!listeners.has(type)) listeners.set(type, new Set())
        listeners.get(type)!.add(fn)
      },
      removeEventListener(type: string, fn: (ev?: unknown) => void) {
        listeners.get(type)?.delete(fn)
      },
      dispatchEvent(ev: { type: string }) {
        emit(ev.type)
        return true
      },
    },
  })
  Object.defineProperty(globalThis, 'document', {
    configurable: true,
    value: { title: '', visibilityState: 'visible', addEventListener() {}, removeEventListener() {} },
  })
})

afterEach(async () => {
  api.vulns = origVulns
  calls.length = 0
  await act(async () => {
    renderer?.unmount()
    renderer = undefined
  })
  listeners.clear()
  resetLocation('?view=vulns')
})

after(async () => {
  if (oldWindow) Object.defineProperty(globalThis, 'window', oldWindow)
  else Reflect.deleteProperty(globalThis, 'window')
  if (oldDocument) Object.defineProperty(globalThis, 'document', oldDocument)
  else Reflect.deleteProperty(globalThis, 'document')
  if (oldFormElement) Object.defineProperty(globalThis, 'HTMLFormElement', oldFormElement)
  else Reflect.deleteProperty(globalThis, 'HTMLFormElement')
  await server?.close()
})

function mockApi() {
  api.vulns = async (params: any) => {
    calls.push(params)
    return samplePage({ page: params.page ?? 1 })
  }
}

test('narrow folds tags/sort/page size/export behind one disclosure while search, project and severity stay outside', async () => {
  mockApi()
  const root = await mount()

  const more = hostByTestId(root, 'vulns-more-filters')
  const panel = hostByTestId(root, 'vuln-more-filters-panel')
  const labelGroup = hostByTestId(root, 'vuln-label-filters')

  assert.equal(more.props['aria-expanded'], false)
  assert.equal(textOf(more).trim(), '更多筛选')
  assert.equal(more.props['aria-controls'], panel.props.id)
  // Narrow: button visible and panel hidden; desktop: button hidden and the
  // panel becomes `contents` so the original inline rows stay intact.
  assert.match(String(more.props.className), /\bsm:hidden\b/)
  assert.match(String(panel.props.className), /\bsm:contents\b/)
  assert.match(String(panel.props.className), /\bhidden\b/)
  assert.equal(panel.props.role, 'group')
  assert.equal(panel.props['aria-label'], '标签、排序、每页条数与导出')

  // The tag group keeps its existing role + aria-label and its ten chips; it is
  // inside the folded panel (hidden while collapsed, still addressable).
  assert.equal(labelGroup.props.role, 'group')
  assert.equal(labelGroup.props['aria-label'], '按标签过滤')
  assert.equal(labelGroup.findAllByType('button').length, 10)
  assert.match(String(labelGroup.props.className), /\bsm:order-2\b/)
  assert.equal(panel.findAll((node) => node.props['data-testid'] === 'vuln-label-filters').length, 1)

  // Sort, page size and export keep their existing aria-labels and sit in the
  // folded area too.
  const inPanel = (label: string) =>
    panel.findAll(
      (node) => typeof node.type === 'string' && node.props['aria-label'] === label,
    ).length
  assert.equal(inPanel('排序方式'), 1)
  assert.equal(inPanel('每页条数'), 1)
  assert.equal(
    panel.findAll(
      (node) =>
        typeof node.type === 'string' &&
        node.type === 'button' &&
        textOf(node).trim() === '导出',
    ).length,
    1,
  )

  // Primary filters stay directly usable outside the fold.
  const search = root.root.findByType(Input)
  assert.equal(search.props['aria-label'], '搜索漏洞')
  assert.equal(inPanel('搜索漏洞'), 0)
  const outside = (label: string) =>
    root.root.findAll(
      (node) => typeof node.type === 'string' && node.props['aria-label'] === label,
    )
  assert.equal(outside('按项目过滤').length, 1)
  assert.equal(outside('按等级过滤').length, 1)
  assert.equal(inPanel('按项目过滤'), 0)
  assert.equal(inPanel('按等级过滤'), 0)
  // Severity keeps its desktop ordering role after the first row.
  assert.match(String(outside('按等级过滤')[0].props.className), /\bsm:order-1\b/)
  // No filter is active, so there is no summary row yet.
  assert.equal(
    root.root.findAll(
      (node) => typeof node.type === 'string' && node.props['data-testid'] === 'vulns-filter-summary',
    ).length,
    0,
  )
})

test('opening the disclosure reveals tags, sort, page size and export; a chosen label stays summarized outside the fold', async () => {
  mockApi()
  const root = await mount()

  await act(async () => { hostByTestId(root, 'vulns-more-filters').props.onClick() })
  const openMore = hostByTestId(root, 'vulns-more-filters')
  const openPanel = hostByTestId(root, 'vuln-more-filters-panel')
  assert.equal(openMore.props['aria-expanded'], true)
  assert.equal(textOf(openMore).trim(), '收起筛选')
  assert.match(String(openPanel.props.className), /\bflex\b/)
  assert.doesNotMatch(String(openPanel.props.className), /\bhidden\b/)
  assert.match(String(openPanel.props.className), /\bsm:contents\b/)

  // Every secondary control is now rendered visibly (a real box in the browser)
  // and still carries the selector other scripts rely on.
  assert.equal(
    openPanel.findAll(
      (node) => typeof node.type === 'string' && node.props['aria-label'] === '排序方式',
    ).length,
    1,
  )
  assert.equal(
    openPanel.findAll(
      (node) => typeof node.type === 'string' && node.props['aria-label'] === '每页条数',
    ).length,
    1,
  )
  assert.equal(
    openPanel.findAll(
      (node) =>
        typeof node.type === 'string' && node.type === 'button' && textOf(node).trim().startsWith('导出'),
    ).length,
    1,
  )

  const labelGroup = hostByTestId(root, 'vuln-label-filters')
  const confirmed = labelGroup
    .findAllByType('button')
    .find((button) => textOf(button).trim().startsWith('已确认'))
  assert.ok(confirmed, '已确认 chip is rendered')
  await act(async () => {
    confirmed!.props.onClick()
    await new Promise((resolve) => setTimeout(resolve, 0))
    await new Promise((resolve) => setTimeout(resolve, 0))
  })
  assert.equal(new URLSearchParams(loc.search).get('label'), 'confirmed')
  assert.equal(calls.at(-1).label, 'confirmed')

  // The summary appears outside/above the open controls, names the selected
  // label and offers the clear entry; the fold stays open.
  const summary = hostByTestId(root, 'vulns-filter-summary')
  const summaryText = textOf(summary)
  assert.match(summaryText, /当前筛选/)
  assert.match(summaryText, /标签 已确认/)
  assert.match(summaryText, /清除筛选/)
  assert.equal(hostByTestId(root, 'vulns-more-filters').props['aria-expanded'], true)
  assert.equal(
    hostByTestId(root, 'vuln-more-filters-panel').findAll(
      (node) => node.props['data-testid'] === 'vulns-filter-summary',
    ).length,
    0,
  )

  // Clearing from the summary removes the label, the summary, and the filter
  // from the next list request (the fold is still open until toggled).
  const clear = summary.findAllByType('button').find((button) => textOf(button).trim() === '清除筛选')
  assert.ok(clear, 'summary exposes 清除筛选')
  await act(async () => {
    clear!.props.onClick()
    await new Promise((resolve) => setTimeout(resolve, 0))
    await new Promise((resolve) => setTimeout(resolve, 0))
  })
  assert.equal(new URLSearchParams(loc.search).get('label'), null)
  assert.equal(calls.at(-1).label, undefined)
  assert.equal(
    root.root.findAll(
      (node) => typeof node.type === 'string' && node.props['data-testid'] === 'vulns-filter-summary',
    ).length,
    0,
  )

  // Collapsing hides the whole secondary region again.
  await act(async () => { hostByTestId(root, 'vulns-more-filters').props.onClick() })
  assert.equal(hostByTestId(root, 'vulns-more-filters').props['aria-expanded'], false)
  assert.equal(textOf(hostByTestId(root, 'vulns-more-filters')).trim(), '更多筛选')
  assert.match(String(hostByTestId(root, 'vuln-more-filters-panel').props.className), /\bhidden\b/)
})

test('filters already active in the URL are summarized while the fold starts collapsed, and 清除筛选 clears them', async () => {
  resetLocation('?view=vulns&label=confirmed&severity=high&sort=severity')
  mockApi()
  const root = await mount()

  assert.equal(calls[0].label, 'confirmed')
  assert.equal(calls[0].severity, 'high')
  assert.equal(calls[0].sort, 'severity')

  // The fold is collapsed by default, so the selected label/sort would be
  // invisible without the summary.
  assert.equal(hostByTestId(root, 'vulns-more-filters').props['aria-expanded'], false)
  assert.match(
    String(hostByTestId(root, 'vuln-more-filters-panel').props.className),
    /\bhidden\b/,
  )

  const summary = hostByTestId(root, 'vulns-filter-summary')
  const summaryText = textOf(summary)
  assert.match(summaryText, /当前筛选/)
  assert.match(summaryText, /等级 高危/)
  assert.match(summaryText, /标签 已确认/)
  assert.match(summaryText, /排序 按等级/)
  assert.equal(
    hostByTestId(root, 'vuln-more-filters-panel').findAll(
      (node) => node.props['data-testid'] === 'vulns-filter-summary',
    ).length,
    0,
  )

  const clear = summary.findAllByType('button').find((button) => textOf(button).trim() === '清除筛选')
  assert.ok(clear, 'summary exposes 清除筛选')
  await act(async () => {
    clear!.props.onClick()
    await new Promise((resolve) => setTimeout(resolve, 0))
    await new Promise((resolve) => setTimeout(resolve, 0))
  })
  const params = new URLSearchParams(loc.search)
  assert.equal(params.get('view'), 'vulns')
  assert.equal(params.get('label'), null)
  assert.equal(params.get('severity'), null)
  assert.equal(params.get('sort'), null)
  assert.equal(calls.at(-1).label, undefined)
  assert.equal(calls.at(-1).severity, undefined)
  assert.equal(calls.at(-1).sort, undefined)
  assert.equal(
    root.root.findAll(
      (node) => typeof node.type === 'string' && node.props['data-testid'] === 'vulns-filter-summary',
    ).length,
    0,
  )
})

test('a search term is summarized as soon as it is typed, and clearing resets it', async () => {
  mockApi()
  const root = await mount()

  const search = root.root.findByType(Input)
  await act(async () => { search.props.onChange({ target: { value: 'sql' } }) })
  // The summary reads the live input, not the 250ms-debounced query.
  let summaryText = textOf(hostByTestId(root, 'vulns-filter-summary'))
  assert.match(summaryText, /搜索「sql」/)
  // The visible search field stays the primary control; the summary is separate.
  assert.equal(root.root.findByType(Input).props.value, 'sql')

  await flush(400)
  assert.equal(calls.at(-1).q, 'sql')

  const clear = hostByTestId(root, 'vulns-filter-summary')
    .findAllByType('button')
    .find((button) => textOf(button).trim() === '清除筛选')
  assert.ok(clear, 'summary exposes 清除筛选')
  await act(async () => {
    clear!.props.onClick()
    await new Promise((resolve) => setTimeout(resolve, 0))
    await new Promise((resolve) => setTimeout(resolve, 0))
  })
  // q is cleared immediately; the debounced query catches up (and the stale
  // summary disappears) after the debounce window.
  assert.equal(root.root.findByType(Input).props.value, '')
  await flush(350)
  assert.equal(calls.at(-1).q, undefined)
  assert.equal(
    root.root.findAll(
      (node) => typeof node.type === 'string' && node.props['data-testid'] === 'vulns-filter-summary',
    ).length,
    0,
  )
})
