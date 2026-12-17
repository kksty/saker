// View-level tests for the vulnerability library's label, filter, batch, and
// pagination flows, using react-test-renderer + createTestServer (no jsdom).
import { after, afterEach, before, test } from 'node:test'
import assert from 'node:assert/strict'
import { readFile } from 'node:fs/promises'
import { fileURLToPath } from 'node:url'
import React from 'react'
import { act, create, type ReactTestInstance, type ReactTestRenderer } from 'react-test-renderer'
import { createTestServer } from './helpers/vite.ts'

let server: Awaited<ReturnType<typeof createTestServer>>
let renderer: ReactTestRenderer | undefined
let Vulns: any, LabelMenu: any, Checkbox: any, Chip: any, Button: any, Input: any, Select: any, api: any
let origVulns: any, origLabelVulns: any

const listeners = new Map<string, Set<(ev?: unknown) => void>>()
const oldWindow = Object.getOwnPropertyDescriptor(globalThis, 'window')
const oldDocument = Object.getOwnPropertyDescriptor(globalThis, 'document')
const oldCustomEvent = Object.getOwnPropertyDescriptor(globalThis, 'CustomEvent')
const oldFormElement = Object.getOwnPropertyDescriptor(globalThis, 'HTMLFormElement')

function emit(type: string) {
  for (const fn of listeners.get(type) ?? []) fn({ type })
}

function resetLocation(search = '?view=vulns') {
  ;(globalThis as any).window.location.pathname = '/g/'
  ;(globalThis as any).window.location.search = search
}

function textOf(node: ReactTestInstance): string {
  return node.children
    .map((c) => (typeof c === 'string' ? c : textOf(c)))
    .join('')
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
    by_severity: {
      critical: 1,
      high: 1,
      medium: 0,
      low: 0,
      none: 0,
    },
    page: 1,
    page_size: 200,
    ...over,
  }
}

before(async () => {
  server = await createTestServer({ root: fileURLToPath(new URL('..', import.meta.url)) })
  const mod = await server.ssrLoadModule('/src/views/Vulns.tsx')
  Vulns = mod.Vulns
  LabelMenu = mod.LabelMenu
  const ui = await server.ssrLoadModule('@cyber/ui')
  Checkbox = ui.Checkbox
  Chip = ui.Chip
  Button = ui.Button
  Input = ui.Input
  Select = ui.Select
  api = (await server.ssrLoadModule('/src/lib/api.ts')).api
  origVulns = api.vulns
  origLabelVulns = api.labelVulns

  const loc = { pathname: '/g/', search: '?view=vulns', hash: '', origin: 'http://console.test', assign() {} }
  Object.defineProperty(globalThis, 'window', {
    configurable: true,
    value: {
      location: loc,
      history: {
        replaceState(_state: unknown, _title: string, url: string) {
          const u = new URL(url, 'http://console.test')
          loc.pathname = u.pathname
          loc.search = u.search
          loc.hash = u.hash
        },
        pushState(_state: unknown, _title: string, url: string) {
          const u = new URL(url, 'http://console.test')
          loc.pathname = u.pathname
          loc.search = u.search
          loc.hash = u.hash
        },
      },
      setInterval: () => 1,
      clearInterval() {},
      setTimeout,
      clearTimeout,
      matchMedia: () => ({ matches: false, addEventListener() {}, removeEventListener() {} }),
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
  if (typeof globalThis.CustomEvent === 'undefined') {
    Object.defineProperty(globalThis, 'CustomEvent', {
      configurable: true,
      value: class {
        type: string
        constructor(type: string) { this.type = type }
      },
    })
  }
  Object.defineProperty(globalThis, 'HTMLFormElement', { configurable: true, value: class {} })
})

afterEach(async () => {
  api.vulns = origVulns
  api.labelVulns = origLabelVulns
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
  if (oldCustomEvent) Object.defineProperty(globalThis, 'CustomEvent', oldCustomEvent)
  else Reflect.deleteProperty(globalThis, 'CustomEvent')
  if (oldFormElement) Object.defineProperty(globalThis, 'HTMLFormElement', oldFormElement)
  else Reflect.deleteProperty(globalThis, 'HTMLFormElement')
  await server.close()
})

test('initial load requests pageSize=200, renders Chinese labels and facet chip counts', async () => {
  const calls: any[] = []
  api.vulns = async (params: any) => {
    calls.push(params)
    return samplePage({
      by_label: {
        pending: 7,
        in_progress: 1,
        confirmed: 0,
        resolved: 0,
        fixed: 0,
        false_positive: 0,
        ignored: 0,
        duplicate: 0,
        risk_accepted: 0,
      },
      by_severity: {
        critical: 1,
        high: 9,
        medium: 0,
        low: 0,
        none: 0,
      },
    })
  }

  await act(async () => {
    renderer = create(React.createElement(Vulns, {}))
  })
  assert.equal(calls.length, 1)
  assert.equal(calls[0].pageSize, 200)

  const allText = textOf(renderer!.root)
  assert.match(allText, /未处理/)
  assert.match(allText, /处理中/)
  assert.match(allText, /第 1 \/ 1 页 · 本页 2 条 · 共 2 条/)

  const labelGroup = renderer!.root.findByProps({ role: 'group', 'aria-label': '按标签过滤' })
  const pendingChip = labelGroup.findAllByType(Chip).find((c) => textOf(c).includes('未处理'))
  assert.ok(pendingChip && textOf(pendingChip).includes('7'), '未处理 chip should show by_label.pending = 7')

  const sevGroup = renderer!.root.findByProps({ role: 'group', 'aria-label': '按等级过滤' })
  const highChip = sevGroup.findAllByType(Chip).find((c) => textOf(c).includes('高危'))
  assert.ok(highChip && textOf(highChip).includes('9'), '高危 chip should show by_severity.high = 9')
})

test('inline LabelMenu onPick calls api.labelVulns once and reloads the list', async () => {
  let listCalls = 0
  const labelCalls: { ids: string[]; label: string }[] = []
  api.vulns = async () => {
    listCalls += 1
    return samplePage()
  }
  api.labelVulns = async (ids: string[], label: string) => {
    labelCalls.push({ ids, label })
    return { changed: 1, labeled: [{ id: ids[0], source_id: 'f_1', project_id: 'p1', label }] }
  }

  await act(async () => {
    renderer = create(React.createElement(Vulns, {}))
  })
  const menus = renderer!.root.findAllByType(LabelMenu)
  assert.ok(menus.length >= 2)

  await act(async () => {
    menus[0].props.onPick('confirmed')
  })
  assert.deepEqual(labelCalls, [{ ids: ['gv_1'], label: 'confirmed' }])
  assert.equal(listCalls, 2)
})

test('picking a label inside the row menu stops the click before the row opens', async () => {
  // The menu is a portal, but React events still bubble through the component
  // tree: an unguarded item click reached the row's onClick and opened the
  // detail sheet as well as relabelling. The menu content must swallow it.
  const source = await readFile(fileURLToPath(new URL('../src/views/Vulns.tsx', import.meta.url)), 'utf8')
  const labelMenu = source.slice(source.indexOf('export function LabelMenu'), source.indexOf('export function Vulns'))
  assert.match(
    labelMenu,
    /<DropdownMenuContent[\s\S]*?onClick=\{\(e\) => e\.stopPropagation\(\)\}/,
    'menu content clicks must not reach the row',
  )
})

test('the selected filter chip uses a neutral wash, not the red accent', async () => {
  const chip = await readFile(fileURLToPath(new URL('../packages/ui/src/chip.tsx', import.meta.url)), 'utf8')
  assert.match(chip, /border-ink\/25 bg-surface-3 font-semibold text-ink shadow-sm/)
  assert.ok(!chip.includes('border-primary/45'), 'the old red-outline selection is gone')
  assert.ok(!chip.includes('inset_0_-2px_0_var(--primary)'), 'and so is the red underline')
})

test('the vulnerability 详情 / 复现 body uses the compact reading size', async () => {
  const source = await readFile(fileURLToPath(new URL('../src/views/Vulns.tsx', import.meta.url)), 'utf8')
  const css = await readFile(fileURLToPath(new URL('../src/app.css', import.meta.url)), 'utf8')
  assert.match(source, /className="saker-vuln-doc saker-inset rounded-lg p-3"/)
  assert.match(css, /\.saker-vuln-doc \.saker-reading-copy \{\s*font-size: 12px;/)
})

test('selecting two rows and picking a batch label sends both ids once and clears selection', async () => {
  const labelCalls: { ids: string[]; label: string }[] = []
  api.vulns = async () => samplePage()
  api.labelVulns = async (ids: string[], label: string) => {
    labelCalls.push({ ids, label })
    return { changed: ids.length, labeled: [] }
  }

  await act(async () => {
    renderer = create(React.createElement(Vulns, {}))
  })
  const boxes = renderer!.root.findAllByType(Checkbox)
  assert.equal(boxes.length, 2)

  await act(async () => {
    boxes[0].props.onCheckedChange(true)
    boxes[1].props.onCheckedChange(true)
  })
  const batchRegion = renderer!.root.findByProps({ role: 'region', 'aria-label': '批量操作' })
  const batchMenu = batchRegion.findByType(LabelMenu)

  await act(async () => {
    batchMenu.props.onPick('fixed')
  })
  assert.equal(labelCalls.length, 1)
  assert.deepEqual(labelCalls[0].ids.slice().sort(), ['gv_1', 'gv_2'])
  assert.equal(labelCalls[0].label, 'fixed')
  assert.equal(renderer!.root.findAllByProps({ role: 'region', 'aria-label': '批量操作' }).length, 0)
})

test('labelVulns failure shows error callout without reloading or clearing selection', async () => {
  let listCalls = 0
  api.vulns = async () => {
    listCalls += 1
    return samplePage()
  }
  api.labelVulns = async () => {
    throw new Error('服务器写盘失败')
  }

  await act(async () => {
    renderer = create(React.createElement(Vulns, {}))
  })
  const boxes = renderer!.root.findAllByType(Checkbox)
  await act(async () => {
    boxes[0].props.onCheckedChange(true)
  })
  const batchRegion = renderer!.root.findByProps({ role: 'region', 'aria-label': '批量操作' })
  const batchMenu = batchRegion.findByType(LabelMenu)

  await act(async () => {
    batchMenu.props.onPick('confirmed')
  })
  assert.equal(listCalls, 1)
  assert.match(textOf(renderer!.root), /改标签失败：服务器写盘失败/)
  // Selection must remain intact after failure.
  assert.equal(renderer!.root.findAllByProps({ role: 'region', 'aria-label': '批量操作' }).length, 1)
})

test('changing page writes page and clears vuln; changing label writes label and clears page', async () => {
  resetLocation('?view=vulns&vuln=gv_1')
  api.vulns = async () => samplePage({ matched: 450, total: 450 })

  await act(async () => {
    renderer = create(React.createElement(Vulns, {}))
  })

  // Click "下一页"
  const nextBtn = renderer!.root.findAllByType(Button).find((b) => textOf(b) === '下一页')
  assert.ok(nextBtn)
  await act(async () => {
    nextBtn.props.onClick()
  })
  let p = new URLSearchParams((globalThis as any).window.location.search)
  assert.equal(p.get('page'), '2')
  assert.equal(p.has('vuln'), false)

  // Click label chip "已确认"
  const labelGroup = renderer!.root.findByProps({ role: 'group', 'aria-label': '按标签过滤' })
  const confirmedChip = labelGroup.findAllByType(Chip).find((c) => textOf(c).includes('已确认'))
  assert.ok(confirmedChip)
  await act(async () => {
    confirmedChip.props.onClick()
  })
  p = new URLSearchParams((globalThis as any).window.location.search)
  assert.equal(p.get('label'), 'confirmed')
  assert.equal(p.has('page'), false)
})

test('navigating back from a narrow filter to page 5 stays on page 5', async () => {
  resetLocation('?view=vulns&label=confirmed')
  const calls: any[] = []
  api.vulns = async (params: any) => {
    calls.push(params)
    if (params.label === 'confirmed') {
      return samplePage({ matched: 2, total: 1000, page: 1 })
    }
    return samplePage({ matched: 1000, total: 1000, page: params.page ?? 1 })
  }

  await act(async () => {
    renderer = create(React.createElement(Vulns, {}))
  })
  assert.equal(calls.length, 1)
  assert.equal(calls[0].label, 'confirmed')

  // Simulate browser back to ?view=vulns&page=5.
  await act(async () => {
    ;(globalThis as any).window.location.search = '?view=vulns&page=5'
    ;(globalThis as any).window.dispatchEvent(new CustomEvent('saker:navigate'))
  })
  const p = new URLSearchParams((globalThis as any).window.location.search)
  assert.equal(p.get('page'), '5')
  assert.equal(calls[calls.length - 1].page, 5)
})

test('searching on page 3 narrows results and bounces back to page 1', async () => {
  resetLocation('?view=vulns&page=3')
  const calls: any[] = []
  api.vulns = async (params: any) => {
    calls.push(params)
    if (params.q) {
      if ((params.page ?? 1) > 1) {
        return samplePage({ vulns: [], matched: 2, total: 500, page: params.page })
      }
      return samplePage({ matched: 2, total: 500, page: 1 })
    }
    return samplePage({ matched: 500, total: 500, page: params.page ?? 1 })
  }

  await act(async () => {
    renderer = create(React.createElement(Vulns, {}))
  })

  const searchInput = renderer!.root.findByType(Input)
  await act(async () => {
    searchInput.props.onChange({ target: { value: 'sql' } })
  })
  await act(async () => {
    await new Promise((resolve) => setTimeout(resolve, 400))
  })

  const p = new URLSearchParams((globalThis as any).window.location.search)
  assert.equal(p.has('page'), false)
  const last = calls[calls.length - 1]
  assert.equal(last.page, 1)
  assert.equal(last.q, 'sql')
})

test('invalid sort in URL is forwarded verbatim and shows error with clear-filters button', async () => {
  resetLocation('?view=vulns&sort=bogus')
  const calls: any[] = []
  api.vulns = async (params: any) => {
    calls.push(params)
    if (params.sort && params.sort !== 'time' && params.sort !== 'severity') {
      throw new Error('查询参数 sort 无效')
    }
    return samplePage()
  }

  await act(async () => {
    renderer = create(React.createElement(Vulns, {}))
  })

  assert.equal(calls.length, 1)
  assert.equal(calls[0].sort, 'bogus')
  const allText = textOf(renderer!.root)
  assert.match(allText, /查询参数 sort 无效/)
  assert.match(allText, /清除筛选/)
})

test('zero-hit search on page 3 resets to page 1 instead of showing 第 3 / 1 页', async () => {
  resetLocation('?view=vulns&page=3')
  api.vulns = async (params: any) => {
    if (params.q) {
      return samplePage({ vulns: [], matched: 0, total: 500, page: params.page ?? 1 })
    }
    return samplePage({ matched: 500, total: 500, page: params.page ?? 1 })
  }

  await act(async () => {
    renderer = create(React.createElement(Vulns, {}))
  })

  const searchInput = renderer!.root.findByType(Input)
  await act(async () => {
    searchInput.props.onChange({ target: { value: 'no-such-vuln' } })
  })
  await act(async () => {
    await new Promise((resolve) => setTimeout(resolve, 400))
  })

  const p = new URLSearchParams((globalThis as any).window.location.search)
  assert.equal(p.has('page'), false)
  assert.doesNotMatch(textOf(renderer!.root), /第 3 \/ 1 页/)
})

test('sort Select writes sort to URL, clears page and vuln, and removes sort when reset to time', async () => {
  resetLocation('?view=vulns&page=2&vuln=gv_1')
  const calls: any[] = []
  api.vulns = async (params: any) => {
    calls.push(params)
    return samplePage({ matched: 500, total: 500, page: params.page ?? 1 })
  }

  await act(async () => {
    renderer = create(React.createElement(Vulns, {}))
  })

  const sortSelect = renderer!.root.findAllByType(Select).find((s) => s.props.value === 'time')
  assert.ok(sortSelect, 'sort Select with value="time" should exist')

  await act(async () => {
    sortSelect.props.onValueChange('severity')
  })
  let p = new URLSearchParams((globalThis as any).window.location.search)
  assert.equal(p.get('sort'), 'severity')
  assert.equal(p.has('page'), false)
  assert.equal(p.has('vuln'), false)
  assert.equal(calls[calls.length - 1].sort, 'severity')

  const updatedSortSelect = renderer!.root.findAllByType(Select).find((s) => s.props.value === 'severity')
  assert.ok(updatedSortSelect)
  await act(async () => {
    updatedSortSelect.props.onValueChange('time')
  })
  p = new URLSearchParams((globalThis as any).window.location.search)
  assert.equal(p.has('sort'), false)
})

test('page size Select resets page and requests the chosen pageSize', async () => {
  resetLocation('?view=vulns&page=3')
  const calls: any[] = []
  api.vulns = async (params: any) => {
    calls.push(params)
    return samplePage({ matched: 500, total: 500, page: params.page ?? 1 })
  }

  await act(async () => {
    renderer = create(React.createElement(Vulns, {}))
  })

  const sizeSelect = renderer!.root.findAllByType(Select).find((s) => s.props.value === '200')
  assert.ok(sizeSelect, 'page size Select with value="200" should exist')

  await act(async () => {
    sizeSelect.props.onValueChange('50')
  })
  const p = new URLSearchParams((globalThis as any).window.location.search)
  assert.equal(p.has('page'), false)
  assert.equal(calls[calls.length - 1].pageSize, 50)
})

test('vulnerability summaries wrap at words and only break oversized tokens', async () => {
  // `overflow-wrap: anywhere` (saker-break) turned every English word into a
  // break opportunity, so URLs and JSON keys were chopped mid-word even when
  // moving the token to the next line would have fit.
  const source = await readFile(fileURLToPath(new URL('../src/views/Vulns.tsx', import.meta.url)), 'utf8')
  assert.match(source, /className="whitespace-pre-wrap break-words text-\[13px\] leading-relaxed text-ink-2"/)
  assert.match(source, /className="mt-1 line-clamp-2 break-words text-\[12px\] leading-relaxed text-ink-2"/)
  assert.ok(!source.includes('saker-break whitespace-pre-wrap'), 'the summary no longer uses everywhere-breaking')
})
