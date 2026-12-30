import { after, before, test } from 'node:test'
import assert from 'node:assert/strict'
import { fileURLToPath } from 'node:url'
import React from 'react'
import { act, create, type ReactTestRenderer } from 'react-test-renderer'
import { createTestServer } from './helpers/vite.ts'
import { installFormElementShim } from './helpers/dom.ts'

let server: Awaited<ReturnType<typeof createTestServer>>
let Access: any, ConfirmProvider: any, api: any
let renderer: ReactTestRenderer | undefined
let entries: any[] = []
let auditRows: any[] = []
let created: any[] = []

const originalWindow = Object.getOwnPropertyDescriptor(globalThis, 'window')
const originalDocument = Object.getOwnPropertyDescriptor(globalThis, 'document')
const originalRAF = Object.getOwnPropertyDescriptor(globalThis, 'requestAnimationFrame')
const originalCAF = Object.getOwnPropertyDescriptor(globalThis, 'cancelAnimationFrame')

before(async () => {
  installFormElementShim()
  server = await createTestServer({ root: fileURLToPath(new URL('..', import.meta.url)) })
  Access = (await server.ssrLoadModule('/src/views/Access.tsx')).Access
  ConfirmProvider = (await server.ssrLoadModule('@cyber/ui')).ConfirmProvider
  api = (await server.ssrLoadModule('/src/lib/api.ts')).api
  Object.defineProperty(globalThis, 'window', {
    configurable: true,
    value: {
      location: { pathname: '/p/fixture/', search: '', hash: '', origin: 'http://localhost' },
      sessionStorage: { getItem: () => null, setItem() {}, removeItem() {} },
      history: { pushState() {}, replaceState() {} },
      addEventListener() {},
      removeEventListener() {},
      dispatchEvent() {},
      setInterval,
      clearInterval,
      setTimeout,
      clearTimeout,
    },
  })
  Object.defineProperty(globalThis, 'document', {
    configurable: true,
    value: { visibilityState: 'visible', addEventListener() {}, removeEventListener() {}, getElementById: () => null },
  })
  Object.defineProperty(globalThis, 'requestAnimationFrame', {
    configurable: true,
    value: (callback: (time: number) => void) => setTimeout(() => callback(Date.now()), 0),
  })
  Object.defineProperty(globalThis, 'cancelAnimationFrame', { configurable: true, value: (id: number) => clearTimeout(id) })
})

after(async () => {
  await act(async () => { renderer?.unmount(); renderer = undefined })
  if (originalWindow) Object.defineProperty(globalThis, 'window', originalWindow)
  else Reflect.deleteProperty(globalThis, 'window')
  if (originalDocument) Object.defineProperty(globalThis, 'document', originalDocument)
  else Reflect.deleteProperty(globalThis, 'document')
  if (originalRAF) Object.defineProperty(globalThis, 'requestAnimationFrame', originalRAF)
  else Reflect.deleteProperty(globalThis, 'requestAnimationFrame')
  if (originalCAF) Object.defineProperty(globalThis, 'cancelAnimationFrame', originalCAF)
  else Reflect.deleteProperty(globalThis, 'cancelAnimationFrame')
  await server?.close()
})

function renderedText(node: any): string {
  if (typeof node === 'string' || typeof node === 'number') return String(node)
  return ((node?.children ?? []) as any[]).map(renderedText).join('')
}

function button(label: string) {
  return renderer!.root.findAllByType('button').find((node) => renderedText(node).includes(label))!
}

function field(label: string) {
  return renderer!.root.findAllByProps({ 'aria-label': label }).find((node) => typeof node.props.onChange === 'function')!
}

async function flush() {
  await act(async () => { await new Promise((resolve) => setTimeout(resolve, 0)) })
}

async function mount() {
  await act(async () => {
    renderer = create(React.createElement(ConfirmProvider, null, React.createElement(Access, {
      inbox: { data: undefined, error: undefined, loading: false, refreshing: false, reload() {}, setData() {}, revalidate() {} },
      onOpenInbox() {},
    })))
  })
  await flush()
}

async function type(label: string, value: string) {
  await act(async () => { field(label).props.onChange({ target: { value } }) })
}

async function submitCredentialForm() {
  const form = renderer!.root.findAllByProps({ 'aria-label': '登记多 Header 凭据' })
    .find((node) => typeof node.props.onSubmit === 'function')
  assert.ok(form, 'header credential form must be mounted')
  await act(async () => { form!.props.onSubmit({ preventDefault() {} }) })
}

test('operator registers a multi-header credential, sees metadata and loads the audit', async () => {
  entries = [
    {
      id: 'ac_old', name: '旧请求材料', kind: 'request', origin: 'https://legacy.example', url: 'https://legacy.example',
      created_at: '2026-12-29T00:00:00Z',
    },
  ]
  auditRows = []
  created = []
  api.access = async () => entries
  api.operatorRequests = async () => []
  api.accessAudit = async () => auditRows
  api.createAccess = async (body: any) => {
    created.push(body)
    const entry = {
      id: 'ac_headers', name: body.name, kind: 'headers', origin: body.origin, url: body.origin,
      header_count: body.material.headers.length, sharing: body.sharing, path_prefixes: body.path_prefixes,
      material_sha256: 'abcdef1234567890abcdef1234567890abcdef1234567890abcdef1234567890',
      created_at: '2026-12-30T12:00:00Z',
    }
    entries = [...entries, entry]
    return entry
  }
  await mount()
  assert.match(renderedText(renderer!.root), /旧请求材料/, 'existing request materials stay reachable')

  await act(async () => { button('多 Header 凭据').props.onClick() })
  await type('多 Header 凭据名称', '订单后台 API')
  await type('多 Header 凭据 origin', 'https://app.example')
  await type('多 Header 凭据路径范围', '/api/')
  await type('第 1 个 Header 名称', 'Authorization')
  await type('第 1 个 Header 值', 'Bearer secret-one')
  await act(async () => { button('添加 Header').props.onClick() })
  await type('第 2 个 Header 名称', 'X-Trace')
  await type('第 2 个 Header 值', 'trace-one')
  await act(async () => { button('添加 Header').props.onClick() })
  await type('第 3 个 Header 名称', 'X-Trace')
  await type('第 3 个 Header 值', 'trace-two')

  await submitCredentialForm()
  await flush()
  assert.equal(created.length, 1)
  assert.deepEqual(created[0], {
    name: '订单后台 API',
    kind: 'headers',
    origin: 'https://app.example',
    path_prefixes: ['/api/'],
    sharing: { mode: 'project' },
    material: {
      schema_version: 1,
      headers: [
        { name: 'Authorization', value: 'Bearer secret-one' },
        { name: 'X-Trace', value: 'trace-one' },
        { name: 'X-Trace', value: 'trace-two' },
      ],
    },
  })

  const page = renderedText(renderer!.root)
  assert.match(page, /已登记「订单后台 API」（3 个 Header）/)
  assert.match(page, /多 Header 凭据/)
  assert.match(page, /3 个 Header/)
  assert.match(page, /本项目执行者/)
  assert.match(page, /路径 \/api\//)
  assert.match(page, /sha256 abcdef123456/)
  assert.match(page, /POST \/api\/access\/ac_headers\/use/)
  assert.match(page, /值不回显/)
  assert.match(page, /旧请求材料/)
  const snapshot = JSON.stringify(renderer!.toJSON())
  assert.doesNotMatch(snapshot, /secret-one|trace-one|trace-two/, 'created header values must not be echoed in the list')
  assert.equal(renderer!.root.findAllByProps({ 'data-testid': 'access-headers-form' }).length, 0, 'the form closes after creation')

  auditRows = [{
    at: '2026-12-30T12:05:00Z', event: 'use_issued', use_id: 'au_1', access_id: 'ac_headers',
    material_sha256: 'abcdef1234567890abcdef1234567890abcdef1234567890abcdef1234567890',
    participant_id: 'pt_in_a', intent_id: 'in_a', run_id: 'r_a', generation: 2,
    target_origin: 'https://app.example', target_path: '/api/orders', sharing: 'project', purpose: '核对订单',
  }, {
    at: '2026-12-30T12:06:00Z', event: 'use_denied', use_id: 'au_2', access_id: 'ac_headers',
    participant_id: 'pt_in_b', intent_id: 'in_b', target_origin: 'https://other.example', target_path: '/api/orders',
    sharing: 'project', reason: 'target_url 不属于凭据声明的 origin',
  }]
  await act(async () => { button('取用审计').props.onClick() })
  await flush()
  const audit = renderedText(renderer!.root)
  assert.match(audit, /凭据取用审计/)
  assert.match(audit, /已发放/)
  assert.match(audit, /订单后台 API/)
  assert.match(audit, /pt_in_a/)
  assert.match(audit, /r_a/)
  assert.match(audit, /https:\/\/app\.example\/api\/orders/)
  assert.match(audit, /核对订单/)
  assert.match(audit, /已拒绝/)
  assert.match(audit, /target_url 不属于凭据声明的 origin/)
  assert.doesNotMatch(JSON.stringify(renderer!.toJSON()), /secret-one|trace-one|trace-two/)
  assert.ok(
    audit.indexOf('已拒绝') < audit.indexOf('已发放'),
    'audit rows are shown newest first',
  )
})

test('invalid path scopes are rejected locally and the form keeps the operator draft', async () => {
  created = []
  await mount()
  await act(async () => { button('多 Header 凭据').props.onClick() })
  await type('多 Header 凭据 origin', 'https://app.example/api')
  await type('第 1 个 Header 名称', 'X-Test')
  await submitCredentialForm()
  const page = renderedText(renderer!.root)
  assert.equal(created.length, 0, 'an invalid origin must not be sent')
  assert.match(page, /还不能登记/)
  assert.match(page, /origin 只接受 scheme:\/\/host\[:port\]/)
  assert.equal(field('多 Header 凭据 origin').props.value, 'https://app.example/api', 'the draft is kept for correction')
})
