import { after, before, test } from 'node:test'
import assert from 'node:assert/strict'
import { fileURLToPath } from 'node:url'
import React from 'react'
import { act, create, type ReactTestRenderer } from 'react-test-renderer'
import { createTestServer } from './helpers/vite.ts'

let server: Awaited<ReturnType<typeof createTestServer>>
let POCs: React.ComponentType
const originalFetch = globalThis.fetch
const originalWindow = Object.getOwnPropertyDescriptor(globalThis, 'window')

before(async () => {
  server = await createTestServer({ root: fileURLToPath(new URL('..', import.meta.url)) })
  POCs = (await server.ssrLoadModule('/src/views/POCs.tsx')).POCs
  Object.defineProperty(globalThis, 'window', {
    configurable: true,
    value: { location: { pathname: '/g/pocs', search: '' }, setTimeout, clearTimeout },
  })
})

after(async () => {
  globalThis.fetch = originalFetch
  if (originalWindow) Object.defineProperty(globalThis, 'window', originalWindow)
  else Reflect.deleteProperty(globalThis, 'window')
  await server?.close()
})

test('official Neutron source appears first and severity filtering requests the whole library', async () => {
  const requests: URL[] = []
  globalThis.fetch = async url => {
    const request = new URL(String(url), 'http://example.test')
    requests.push(request)
    const high = request.searchParams.get('severity') === 'high'
    const paging = request.searchParams.has('offset')
    return Response.json({
      total: 102,
      matched: high ? 1 : 102,
      severities: { low: 101, high: 1 },
      pocs: [{ id: high ? 'high-on-another-page' : paging ? 'low-page-two' : 'low-on-first-page', file: 'example.yaml', size: 123 }],
    })
  }
  let view!: ReactTestRenderer
  await act(async () => { view = create(React.createElement(POCs)) })
  try {
    const links = view.root.findAllByType('a').map(link => link.props.href)
    assert.deepEqual(links, [
      'https://github.com/chainreactors/templates/tree/master/neutron',
      'https://github.com/projectdiscovery/nuclei-templates',
    ])
    const pager = view.root.findByProps({ role: 'group', 'aria-label': '模板分页' })
    const next = pager.findAllByType('button').find(btn => btn.children.includes('下一页'))!
    await act(async () => { next.props.onClick() })
    assert.equal(requests.at(-1)?.searchParams.get('offset'), '100')

    // A tier can exist on a later page, and selecting it resets the offset.
    const high = view.root.findAllByType('button').find(btn => btn.children.includes('高危'))!
    await act(async () => { high.props.onClick() })
    assert.equal(requests.at(-1)?.searchParams.get('severity'), 'high')
    assert.equal(requests.at(-1)?.searchParams.has('offset'), false)
    assert.equal(view.root.findByProps({ 'data-testid': 'poc-row' }).props['data-poc-id'], 'high-on-another-page')
  } finally {
    await act(async () => { view.unmount() })
  }
})

test('selecting multiple YAMLs submits the files and shows partial import feedback', async () => {
  let sent: FormData | undefined
  globalThis.fetch = async (url, options) => {
    if (String(url) === '/api/pocs/import') {
      assert.ok(options?.body instanceof FormData)
      sent = options.body
      return Response.json({ imported: 2, updated: 1, skipped: 1, errors: ['broken.yaml：YAML 解析失败'] })
    }
    return Response.json({ total: 0, matched: 0, severities: {}, pocs: [] })
  }
  let view!: ReactTestRenderer
  await act(async () => { view = create(React.createElement(POCs)) })
  try {
    const files = ['one.yaml', 'two.yml', 'broken.yaml'].map(name => new File(['info: {}'], name))
    const input = view.root.findAllByType('input').find(el => el.props.type === 'file')!
    await act(async () => { input.props.onChange({ currentTarget: { files } }) })
    await act(async () => { await view.root.findByType('form').props.onSubmit({ preventDefault() {} }) })
    assert.deepEqual(sent?.getAll('files').map(file => (file as File).name), files.map(file => file.name))
    const rendered = JSON.stringify(view.toJSON())
    assert.match(rendered, /新增.*1.*更新.*1.*跳过.*1/)
    assert.match(rendered, /broken\.yaml：YAML 解析失败/)
  } finally {
    await act(async () => { view.unmount() })
  }
})
