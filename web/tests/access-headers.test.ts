import { test } from 'node:test'
import assert from 'node:assert/strict'
import { readFile } from 'node:fs/promises'
import { fileURLToPath } from 'node:url'
import {
  accessAuditEventLabel,
  accessAuditTarget,
  accessHeaderSummary,
  accessKindLabel,
  accessMaterialVersionLabel,
  accessPathScopeLabel,
  accessSharingLabel,
  accessSharingModeLabel,
  addHeaderRow,
  buildHeadersCredential,
  emptyHeadersCredentialDraft,
  removeHeaderRow,
  type HeadersCredentialDraft,
} from '../src/lib/access.ts'
import { api } from '../src/lib/api.ts'
import type { AccessAuditRecord } from '../src/lib/types.ts'

function draft(over: Partial<HeadersCredentialDraft> = {}): HeadersCredentialDraft {
  return {
    name: '订单后台 API',
    origin: 'https://app.example.test',
    pathPrefixes: '/api/',
    sharing: 'project',
    intents: '',
    headers: [{ name: 'Authorization', value: 'Bearer secret' }],
    ...over,
  }
}

test('headers payload keeps ordered duplicate names, exact values and explicit sharing', () => {
  const built = buildHeadersCredential(draft({
    name: '  订单后台 API  ',
    origin: ' HTTPS://App.Example.Test:443/ ',
    pathPrefixes: '/api/, /admin/\n/api/',
    sharing: 'intents',
    intents: 'in_alpha, in_beta\nin_alpha',
    headers: [
      { name: ' Authorization ', value: 'Bearer  secret  value ' },
      { name: '', value: '' },
      { name: 'X-Trace', value: 'one' },
      { name: 'X-Trace', value: 'two' },
      { name: 'Cookie', value: 'a=1; b=2' },
    ],
  }))
  assert.equal(built.ok, true)
  if (!built.ok) return
  assert.deepEqual(built.payload, {
    name: '订单后台 API',
    kind: 'headers',
    origin: 'https://app.example.test',
    path_prefixes: ['/api/', '/admin/'],
    sharing: { mode: 'intents', intents: ['in_alpha', 'in_beta'] },
    material: {
      schema_version: 1,
      headers: [
        { name: 'Authorization', value: 'Bearer  secret  value ' },
        { name: 'X-Trace', value: 'one' },
        { name: 'X-Trace', value: 'two' },
        { name: 'Cookie', value: 'a=1; b=2' },
      ],
    },
  })
})

test('headers payload omits a blank name and keeps project sharing scoped to the project', () => {
  const built = buildHeadersCredential(draft({ name: '   ', sharing: 'project', intents: 'ignored' }))
  assert.equal(built.ok, true)
  if (!built.ok) return
  assert.equal('name' in built.payload, false)
  assert.deepEqual(built.payload.sharing, { mode: 'project' })
  assert.equal('intents' in built.payload.sharing!, false)
  assert.deepEqual(built.payload.path_prefixes, ['/api/'])
  assert.deepEqual(built.payload.material, {
    schema_version: 1,
    headers: [{ name: 'Authorization', value: 'Bearer secret' }],
  })
})

test('headers validation mirrors the server origin, path, intent and header boundaries', () => {
  const fields = (over: Partial<HeadersCredentialDraft>) => {
    const built = buildHeadersCredential(draft(over))
    assert.equal(built.ok, false)
    return built.ok ? [] : built.problems
  }
  assert.ok(fields({ origin: 'https://app.example/api' }).some((p) => p.field === 'origin' && /path_prefixes/.test(p.message)))
  assert.ok(fields({ origin: 'https://user:pass@app.example' }).some((p) => p.field === 'origin' && /用户名或密码/.test(p.message)))
  assert.ok(fields({ origin: 'ftp://app.example' }).some((p) => p.field === 'origin' && /http:\/\/ 或 https:\/\//.test(p.message)))
  assert.ok(fields({ origin: 'https://app.example?x=1' }).some((p) => p.field === 'origin'))
  assert.ok(fields({ origin: '' }).some((p) => p.field === 'origin' && /请填写/.test(p.message)))

  assert.ok(fields({ pathPrefixes: 'api/' }).some((p) => p.field === 'path_prefixes' && /以 \/ 开头/.test(p.message)))
  assert.ok(fields({ pathPrefixes: '/api?x=1' }).some((p) => p.field === 'path_prefixes' && /查询/.test(p.message)))
  assert.ok(fields({ pathPrefixes: Array.from({ length: 33 }, (_, i) => `/p${i}`).join('\n') }).some((p) => p.field === 'path_prefixes' && /最多 32/.test(p.message)))

  assert.ok(fields({ sharing: 'intents', intents: '  ' }).some((p) => p.field === 'intents' && /至少填写一个意图/.test(p.message)))
  assert.ok(fields({ sharing: 'intents', intents: 'in_ok in_bad' }).some((p) => p.field === 'intents' && /空白/.test(p.message)))

  assert.ok(fields({ headers: [] }).some((p) => p.field === 'headers' && /至少填写一个 Header/.test(p.message)))
  assert.ok(fields({ headers: [{ name: '', value: '' }] }).some((p) => p.field === 'headers' && /至少填写一个 Header/.test(p.message)))
  assert.ok(fields({ headers: [{ name: 'Host', value: 'x' }] }).some((p) => p.field === 'headers' && /受控字段/.test(p.message)))
  assert.ok(fields({ headers: [{ name: 'Bad Name', value: 'x' }] }).some((p) => p.field === 'headers' && /名称无效/.test(p.message)))
  assert.ok(fields({ headers: [{ name: 'X-Test', value: 'a\nb' }] }).some((p) => p.field === 'headers' && /换行/.test(p.message)))
  assert.ok(fields({ headers: [{ name: 'X-Test', value: 'ok' }, { name: '', value: 'orphan' }] }).some((p) => p.field === 'headers' && /缺少名称/.test(p.message)))
  assert.ok(fields({ headers: Array.from({ length: 65 }, (_, i) => ({ name: `X-${i}`, value: 'v' })) }).some((p) => p.field === 'headers' && /最多 64/.test(p.message)))
  assert.ok(fields({ name: 'x'.repeat(101) }).some((p) => p.field === 'name' && /100/.test(p.message)))
})

test('header row add and remove keep duplicate names and relative order', () => {
  let rows = [
    { name: 'X-Trace', value: 'one' },
    { name: 'X-Trace', value: 'two' },
    { name: 'Cookie', value: 'a=1' },
  ]
  assert.deepEqual(emptyHeadersCredentialDraft().headers, [{ name: '', value: '' }])
  rows = addHeaderRow(rows)
  assert.deepEqual(rows.at(-1), { name: '', value: '' })
  rows = removeHeaderRow(rows, 1)
  assert.deepEqual(rows.map((row) => `${row.name}=${row.value}`), ['X-Trace=one', 'Cookie=a=1', '='])
  rows = removeHeaderRow(rows, 2)
  const built = buildHeadersCredential(draft({ headers: rows }))
  assert.equal(built.ok, true)
  if (built.ok) assert.deepEqual(built.payload.material.headers.map((row) => row.name), ['X-Trace', 'Cookie'])
})

test('headers list labels show kind, sharing mode, path scope and material version without values', () => {
  assert.equal(accessKindLabel('headers'), '多 Header 凭据')
  assert.equal(accessKindLabel('browser'), '浏览器现场')
  assert.equal(accessKindLabel('something-new'), 'something-new')
  assert.equal(accessSharingModeLabel('project'), '本项目执行者')
  assert.equal(accessSharingModeLabel('intents'), '指定意图')
  assert.equal(accessSharingModeLabel('operator'), '仅操作员')
  assert.equal(accessSharingModeLabel(''), '未声明')
  assert.equal(accessSharingLabel({}), '未声明')
  assert.equal(accessSharingLabel({ sharing: { mode: 'project' } }), '本项目执行者')
  assert.equal(accessSharingLabel({ sharing: { mode: 'operator' } }), '仅操作员')
  assert.match(accessSharingLabel({ sharing: { mode: 'intents', intents: ['in_a', 'in_b'] } }), /in_a、in_b/)
  assert.equal(accessPathScopeLabel([]), '全部路径')
  assert.equal(accessPathScopeLabel(['/api', '/admin']), '/api、/admin')
  const summary = accessHeaderSummary({ header_count: 3, sharing: { mode: 'operator' }, path_prefixes: ['/x'] })
  assert.match(summary, /3 个 Header/)
  assert.match(summary, /仅操作员/)
  assert.match(summary, /\/x/)
  assert.equal(accessMaterialVersionLabel('abcdef1234567890'), 'sha256 abcdef123456')
  assert.equal(accessMaterialVersionLabel(''), '摘要未记录')
  assert.equal(accessAuditEventLabel('use_issued'), '已发放')
  assert.equal(accessAuditEventLabel('use_denied'), '已拒绝')
  assert.equal(accessAuditEventLabel('access_deleted'), '已删除')
  assert.equal(accessAuditEventLabel('unknown_event'), 'unknown_event')
  assert.equal(accessAuditEventLabel(''), '未记录事件')
  assert.equal(accessAuditTarget({ target_origin: 'https://app.example', target_path: '/api/orders' }), 'https://app.example/api/orders')
  assert.equal(accessAuditTarget({}), '目标未记录')
})

test('headers creation and operator audit use the project-scoped access endpoints', async () => {
  const originalWindow = Object.getOwnPropertyDescriptor(globalThis, 'window')
  const originalFetch = globalThis.fetch
  const calls: { url: string; method: string; body?: unknown }[] = []
  Object.defineProperty(globalThis, 'window', { configurable: true, value: { location: { pathname: '/p/fixture/' } } })
  globalThis.fetch = async (url, init) => {
    calls.push({
      url: String(url),
      method: init?.method ?? 'GET',
      body: init?.body ? JSON.parse(String(init.body)) : undefined,
    })
    if (String(url).includes('audit=1')) {
      return new Response(JSON.stringify({
        access: [],
        audit: [{
          at: '2026-12-30T12:00:00Z', event: 'use_issued', use_id: 'au_1', access_id: 'ac_x',
          material_sha256: 'abcdef1234567890', participant_id: 'pt_in_a', intent_id: 'in_a',
          run_id: 'r_a', generation: 2, target_origin: 'https://app.example', target_path: '/api/orders',
          sharing: 'project', purpose: '核对订单',
        }],
      }))
    }
    return new Response(JSON.stringify({ id: 'ac_x', name: '订单后台 API', kind: 'headers' }), { status: 201 })
  }
  try {
    const built = buildHeadersCredential(draft())
    assert.equal(built.ok, true)
    if (!built.ok) return
    await api.createAccess(built.payload)
    assert.equal(calls[0].url, '/p/fixture/api/access')
    assert.equal(calls[0].method, 'POST')
    assert.deepEqual(calls[0].body, built.payload)

    const audit = await api.accessAudit()
    assert.equal(calls[1].url, '/p/fixture/api/access?audit=1')
    assert.equal(calls[1].method, 'GET')
    assert.equal(audit.length, 1)
    assert.equal(audit[0].event, 'use_issued')
    assert.equal(audit[0].target_path, '/api/orders')
  } finally {
    globalThis.fetch = originalFetch
    if (originalWindow) Object.defineProperty(globalThis, 'window', originalWindow)
    else Reflect.deleteProperty(globalThis, 'window')
  }
})

test('Access page wires credential creation, list metadata, use hint and audit without echoing values', async () => {
  const source = await readFile(fileURLToPath(new URL('../src/views/Access.tsx', import.meta.url)), 'utf8')
  assert.match(source, /buildHeadersCredential\(draft\)/)
  assert.match(source, /api\.createAccess\(payload\)/)
  assert.match(source, /api\.accessAudit\(\)/)
  assert.match(source, /kind === 'headers'/)
  assert.match(source, /accessHeaderSummary\(entry\)/)
  assert.match(source, /accessMaterialVersionLabel\(entry\.material_sha256\)/)
  assert.match(source, /accessAuditEventLabel\(record\.event\)/)
  assert.match(source, /accessAuditTarget\(record\)/)
  assert.match(source, /POST \/api\/access\/\{entry\.id\}\/use/)
  assert.match(source, /每次发放与拒绝都会写入取用审计/)
  assert.match(source, /aria-label=\{`第 \$\{index \+ 1\} 个 Header 名称`\}/)
  assert.match(source, /aria-label=\{`第 \$\{index \+ 1\} 个 Header 值`\}/)
  assert.match(source, /添加 Header/)
  assert.match(source, /删除第 \$\{index \+ 1\} 个 Header/)
  assert.doesNotMatch(source, /entry\.headers/, 'the list must not try to echo stored header values')
  assert.doesNotMatch(source, /material\.headers\.map/, 'the list must not render material header values')
})
