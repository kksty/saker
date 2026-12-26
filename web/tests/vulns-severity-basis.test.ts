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
let api: any
let origVulns: any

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

function resetLocation(search = '?view=vulns') {
  loc.pathname = '/g/'
  loc.search = search
  loc.hash = ''
}

function emit(type: string) {
  for (const fn of listeners.get(type) ?? []) fn({ type })
}

function textOf(node: any): string {
  if (typeof node === 'string' || typeof node === 'number') return String(node)
  if (!node || typeof node !== 'object') return ''
  return (node.children ?? []).map(textOf).join('')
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
        severity_basis: 'CVSS 9.8；错误回显可复现',
        label: 'pending',
        created_at: '2026-12-08T10:00:00Z',
        updated_at: '2026-12-08T10:00:00Z',
      },
      {
        id: 'gv_2',
        project_id: 'p1',
        project: 'Acme',
        source_id: 'f_2',
        title: '待定级观察',
        severity_basis: '尚未复现，只按静态线索暂不定级',
        label: 'pending',
        created_at: '2026-12-08T11:00:00Z',
        updated_at: '2026-12-08T11:00:00Z',
      },
    ],
    total: 2,
    matched: 2,
    by_label: {
      pending: 2,
      in_progress: 0,
      confirmed: 0,
      resolved: 0,
      fixed: 0,
      false_positive: 0,
      ignored: 0,
      duplicate: 0,
      risk_accepted: 0,
    },
    by_severity: { critical: 0, high: 1, medium: 0, low: 0, none: 1 },
    page: 1,
    page_size: 200,
    ...over,
  }
}

before(async () => {
  installFormElementShim()
  server = await createTestServer({
    root: fileURLToPath(new URL('..', import.meta.url)),
    plugins: [{
      name: 'saker-test:inline-sheet',
      enforce: 'pre',
      transform(_, id) {
        if (!id.endsWith('/packages/ui/src/sheet.tsx')) return
        return `
          import { createElement } from 'react'
          export const Sheet = ({open, children}) => open ? children : null
          export const SheetTrigger = 'button'
          export const SheetClose = 'button'
          export const SheetContent = ({children}) => createElement('div', null, children)
          export const SheetHeader = 'header'
          export const SheetFooter = 'footer'
          export const SheetTitle = 'h2'
          export const SheetDescription = 'p'
        `
      },
    }],
  })
  Vulns = (await server.ssrLoadModule('/src/views/Vulns.tsx')).Vulns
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

async function mount() {
  await act(async () => {
    renderer = create(React.createElement(Vulns, {}))
    await new Promise((resolve) => setTimeout(resolve, 0))
    await new Promise((resolve) => setTimeout(resolve, 0))
  })
  for (let i = 0; i < 3; i++) await act(async () => { await new Promise((resolve) => setImmediate(resolve)) })
}

function metaText(label: string): string {
  const rows = renderer!.root.findAll((node: ReactTestInstance) => node.type === 'dt' && textOf(node).trim() === label)
  assert.equal(rows.length, 1, `expected one vulnerability meta item labelled ${label}`)
  assert.ok(rows[0].parent, 'meta item has a parent')
  return textOf(rows[0].parent)
}

test('the vulnerability drawer shows severity_basis beside the grade', async () => {
  api.vulns = async () => samplePage()
  resetLocation('?view=vulns&vuln=gv_1')
  await mount()
  assert.match(metaText('等级'), /高危/)
  assert.match(metaText('等级依据'), /CVSS 9\.8；错误回显可复现/)
})

test('an ungraded vulnerability still shows 未标注 and can carry a severity_basis', async () => {
  api.vulns = async () => samplePage()
  resetLocation('?view=vulns&vuln=gv_2')
  await mount()
  const grade = metaText('等级')
  assert.match(grade, /未标注/)
  assert.equal(grade.includes('高危'), false)
  assert.match(metaText('等级依据'), /尚未复现，只按静态线索暂不定级/)
})
