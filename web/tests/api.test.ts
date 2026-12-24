import { test } from 'node:test'
import assert from 'node:assert/strict'
import { File } from 'node:buffer'
import { ApiError, api, formatIntentActionError } from '../src/lib/api.ts'

test('native IOA project and instance views use distinct read-only endpoints', async () => {
  const originalWindow = Object.getOwnPropertyDescriptor(globalThis, 'window')
  const originalFetch = globalThis.fetch
  const calls: { url: string; method: string }[] = []
  Object.defineProperty(globalThis, 'window', { configurable: true, value: { location: { pathname: '/p/fixture/' } } })
  globalThis.fetch = async (url, init) => {
    calls.push({ url: String(url), method: init?.method ?? 'GET' })
    return new Response('{"records":[],"sessions":{}}')
  }
  try {
    await api.ioaObservations()
    await api.instanceIOAObservations()
    assert.deepEqual(calls, [
      { url: '/p/fixture/api/ioa/events', method: 'GET' },
      { url: '/api/ioa/events', method: 'GET' },
    ])
  } finally {
    globalThis.fetch = originalFetch
    if (originalWindow) Object.defineProperty(globalThis, 'window', originalWindow)
    else Reflect.deleteProperty(globalThis, 'window')
  }
})

test('expired login preserves the selected view, record and graph selection', async () => {
  const originalWindow = Object.getOwnPropertyDescriptor(globalThis, 'window')
  const originalFetch = globalThis.fetch
  let redirect = ''
  Object.defineProperty(globalThis, 'window', { configurable: true, value: { location: {
    pathname: '/p/example/', search: '?view=runs&run=r_example', hash: '#selection',
    assign: (url: string) => { redirect = url },
  } } })
  globalThis.fetch = async () => new Response('{}', { status: 401 })
  try {
    await assert.rejects(api.health(), /需要登录/)
    assert.equal(new URL(redirect, 'http://localhost').searchParams.get('next'), '/p/example/?view=runs&run=r_example#selection')
  } finally {
    globalThis.fetch = originalFetch
    if (originalWindow) Object.defineProperty(globalThis, 'window', originalWindow)
    else Reflect.deleteProperty(globalThis, 'window')
  }
})

test('unavailable human action is sent as a distinct receipt, not completed login', async () => {
  const originalWindow = Object.getOwnPropertyDescriptor(globalThis, 'window')
  const originalFetch = globalThis.fetch
  let sent: { url?: string; body?: unknown } = {}
  Object.defineProperty(globalThis, 'window', { configurable: true, value: { location: { pathname: '/p/fixture/' } } })
  globalThis.fetch = async (url, init) => {
    sent = {url: String(url), body: JSON.parse(String(init?.body))}
    return new Response('{"accepted":true}')
  }
  try {
    await api.completeOperator('in_example', 'op_example', '没有账号，本次仅测未登录面', 'unavailable')
    assert.equal(sent.url, '/p/fixture/api/intents/in_example/operator/complete')
    assert.deepEqual(sent.body, {request_id:'op_example', response:'没有账号，本次仅测未登录面', resolution:'unavailable'})
  } finally {
    globalThis.fetch = originalFetch
    if (originalWindow) Object.defineProperty(globalThis, 'window', originalWindow)
    else Reflect.deleteProperty(globalThis, 'window')
  }
})

test('parkIntent refuses an empty reason before any request, sends a trimmed reason, and cancelIntent is removed', async () => {
  const originalWindow = Object.getOwnPropertyDescriptor(globalThis, 'window')
  const originalFetch = globalThis.fetch
  const calls: { url: string; body: unknown }[] = []
  Object.defineProperty(globalThis, 'window', { configurable: true, value: { location: { pathname: '/p/fixture/' } } })
  globalThis.fetch = async (url, init) => {
    calls.push({ url: String(url), body: init?.body ? JSON.parse(String(init.body)) : null })
    return new Response('{"id":"in_example","status":"parked","park_reason":"意图越界","stopped_by":"operator"}')
  }
  try {
    assert.equal('cancelIntent' in api, false, 'cancelIntent route was removed')
    await assert.rejects(api.parkIntent('in_example', '   '), /没有理由的停放等于丢工作/)
    assert.equal(calls.length, 0, 'an empty reason must not reach the wire')
    const result = await api.parkIntent('in_example', '  意图越界  ')
    assert.equal(calls.length, 1)
    assert.equal(calls[0].url, '/p/fixture/api/intents/in_example/park')
    assert.deepEqual(calls[0].body, { reason: '意图越界' })
    assert.equal(result.status, 'parked')
    assert.equal(result.stopped_by, 'operator')
  } finally {
    globalThis.fetch = originalFetch
    if (originalWindow) Object.defineProperty(globalThis, 'window', originalWindow)
    else Reflect.deleteProperty(globalThis, 'window')
  }
})

test('a 409 park or stopped_by_operator keeps the server reason, status and code', async () => {
  const originalWindow = Object.getOwnPropertyDescriptor(globalThis, 'window')
  const originalFetch = globalThis.fetch
  Object.defineProperty(globalThis, 'window', { configurable: true, value: { location: { pathname: '/p/fixture/' } } })
  globalThis.fetch = async () =>
    new Response('{"error":"意图由操作员停止：请让操作员处理","code":"stopped_by_operator"}', { status: 409 })
  try {
    await assert.rejects(api.reopenIntent('in_example'), (error: unknown) => {
      assert.ok(error instanceof ApiError)
      assert.equal(error.status, 409)
      assert.equal(error.code, 'stopped_by_operator')
      assert.match(formatIntentActionError(error), /stopped_by_operator/)
      assert.match(formatIntentActionError(error), /操作员/)
      return true
    })
  } finally {
    globalThis.fetch = originalFetch
    if (originalWindow) Object.defineProperty(globalThis, 'window', originalWindow)
    else Reflect.deleteProperty(globalThis, 'window')
  }
})

test('project export is a JSON POST and import uploads the archive as the body', async () => {
  const originalWindow = Object.getOwnPropertyDescriptor(globalThis, 'window')
  const originalFetch = globalThis.fetch
  const calls: { url: string; method: string; type: string; body: unknown }[] = []
  Object.defineProperty(globalThis, 'window', { configurable: true, value: { location: { pathname: '/g/' } } })
  globalThis.fetch = async (url, init) => {
    const headers = (init?.headers ?? {}) as Record<string, string>
    calls.push({ url: String(url), method: init?.method ?? 'GET', type: headers['Content-Type'] ?? '', body: init?.body })
    return new Response('{"name":"p-1.sakerproj","url":"/api/exports/p-1.sakerproj","size":1,"manifest":{},"project":{}}')
  }
  try {
    await api.exportProject('p-1')
    const archive = new File(['PK'], 'p-1.sakerproj', { type: 'application/zip' })
    await api.importProject(archive)
    assert.deepEqual(calls.map(c => ({ url: c.url, method: c.method, type: c.type })), [
      { url: '/api/projects/p-1/export', method: 'POST', type: 'application/json' },
      { url: '/api/projects/import', method: 'POST', type: 'application/zip' },
    ])
    assert.ok(calls[1].body instanceof File)
    assert.equal(typeof calls[1].body, 'object')
  } finally {
    globalThis.fetch = originalFetch
    if (originalWindow) Object.defineProperty(globalThis, 'window', originalWindow)
    else Reflect.deleteProperty(globalThis, 'window')
  }
})

test('editing an instruction is a versioned PUT carrying the body this page read', async () => {
  const originalWindow = Object.getOwnPropertyDescriptor(globalThis, 'window')
  const originalFetch = globalThis.fetch
  const calls: { url: string; method: string; type: string; body: unknown }[] = []
  Object.defineProperty(globalThis, 'window', { configurable: true, value: { location: { pathname: '/p/fixture/' } } })
  globalThis.fetch = async (url, init) => {
    const headers = (init?.headers ?? {}) as Record<string, string>
    calls.push({
      url: String(url),
      method: init?.method ?? 'GET',
      type: headers['Content-Type'] ?? '',
      body: init?.body,
    })
    return new Response('{"id":"instr_7","text":"只读","version":5,"state":"active","created_by":"operator","created_at":"2026-11-21T00:00:00Z","updated_at":"2026-11-22T00:00:00Z"}')
  }
  try {
    const updated = await api.updateInstruction('instr_7', { version: 4, text: '只读', state: 'active' })
    assert.deepEqual(calls, [{
      url: '/p/fixture/api/instructions/instr_7',
      method: 'PUT',
      type: 'application/json',
      body: JSON.stringify({ version: 4, text: '只读', state: 'active' }),
    }])
    assert.equal(updated.version, 5)
  } finally {
    globalThis.fetch = originalFetch
    if (originalWindow) Object.defineProperty(globalThis, 'window', originalWindow)
    else Reflect.deleteProperty(globalThis, 'window')
  }
})
test('editing an intent is a PATCH of the plan text carrying the edit_version read', async () => {
  const originalWindow = Object.getOwnPropertyDescriptor(globalThis, 'window')
  const originalFetch = globalThis.fetch
  const calls: { url: string; method: string; body: unknown }[] = []
  Object.defineProperty(globalThis, 'window', { configurable: true, value: { location: { pathname: '/p/fixture/' } } })
  globalThis.fetch = async (url, init) => {
    calls.push({ url: String(url), method: init?.method ?? 'GET', body: init?.body ? JSON.parse(String(init.body)) : null })
    return new Response('{"id":"in_1","title":"新标题","description":"旧说明","eval":"新验收","edit_version":1,"status":"pending"}')
  }
  try {
    const updated = await api.editIntent('in_1', { version: 0, title: '新标题', eval: '新验收' })
    assert.deepEqual(calls, [{
      url: '/p/fixture/api/intents/in_1',
      method: 'PATCH',
      body: { version: 0, title: '新标题', eval: '新验收' },
    }])
    assert.equal(updated.edit_version, 1)
  } finally {
    globalThis.fetch = originalFetch
    if (originalWindow) Object.defineProperty(globalThis, 'window', originalWindow)
    else Reflect.deleteProperty(globalThis, 'window')
  }
})

test('a refused intent edit keeps its stable code so the editor can explain the lock', async () => {
  const originalWindow = Object.getOwnPropertyDescriptor(globalThis, 'window')
  const originalFetch = globalThis.fetch
  Object.defineProperty(globalThis, 'window', { configurable: true, value: { location: { pathname: '/p/fixture/' } } })
  globalThis.fetch = async () =>
    new Response('{"error":"意图已有运行记录，计划正文不能再改","code":"intent_not_editable"}', { status: 409 })
  try {
    await assert.rejects(api.editIntent('in_1', { version: 2, eval: 'x' }), (error: unknown) => {
      assert.ok(error instanceof ApiError)
      assert.equal(error.status, 409)
      assert.equal(error.code, 'intent_not_editable')
      return true
    })
  } finally {
    globalThis.fetch = originalFetch
    if (originalWindow) Object.defineProperty(globalThis, 'window', originalWindow)
    else Reflect.deleteProperty(globalThis, 'window')
  }
})

test('project-scoped health and bundle download stay under the project base', async () => {
  const originalWindow = Object.getOwnPropertyDescriptor(globalThis, 'window')
  const originalFetch = globalThis.fetch
  const calls: string[] = []
  Object.defineProperty(globalThis, 'window', { configurable: true, value: { location: { pathname: '/p/fixture/' } } })
  globalThis.fetch = async (url) => {
    calls.push(String(url))
    return new Response('{"ok":true,"executor":"fixture"}')
  }
  try {
    await api.health()
    assert.deepEqual(calls, ['/p/fixture/api/health'])
    assert.equal(api.bundleURL('b-1.zip'), '/p/fixture/api/bundles/b-1.zip')
  } finally {
    globalThis.fetch = originalFetch
    if (originalWindow) Object.defineProperty(globalThis, 'window', originalWindow)
    else Reflect.deleteProperty(globalThis, 'window')
  }
})

function withGoalFetch() {
  const originalWindow = Object.getOwnPropertyDescriptor(globalThis, 'window')
  const originalFetch = globalThis.fetch
  let sent: { url?: string; method?: string; body?: unknown } = {}
  Object.defineProperty(globalThis, 'window', { configurable: true, value: { location: { pathname: '/p/fixture/' } } })
  globalThis.fetch = async (url, init) => {
    sent = { url: String(url), method: init?.method, body: JSON.parse(String(init?.body)) }
    return new Response('{"id":"g_1","statement":"s","met":false,"created_at":"2026-12-08T00:00:00Z"}')
  }
  return {
    sent: () => sent,
    restore: () => {
      globalThis.fetch = originalFetch
      if (originalWindow) Object.defineProperty(globalThis, 'window', originalWindow)
      else Reflect.deleteProperty(globalThis, 'window')
    },
  }
}

test('updateGoal 的 coverage_manifest 三态按约定进请求体', async () => {
  const f = withGoalFetch()
  try {
    const manifest = { mode: 'all' as const, source: 'goal-document@v1', members: [{ key: 'h|endpoint|/a' }] }
    await api.updateGoal('g_1', '终点', '起点', 7)
    assert.equal('coverage_manifest' in (f.sent().body as object), false, '省略时键不能出现')
    assert.deepEqual(f.sent().body, { statement: '终点', start: '起点', revision: 7 })

    await api.updateGoal('g_1', '终点', '起点', 8, null)
    assert.equal(f.sent().url, '/p/fixture/api/goals/g_1/update')
    assert.deepEqual(f.sent().body, { statement: '终点', start: '起点', revision: 8, coverage_manifest: null })

    await api.updateGoal('g_1', '终点', '起点', 9, manifest)
    assert.deepEqual(f.sent().body, { statement: '终点', start: '起点', revision: 9, coverage_manifest: manifest })
  } finally {
    f.restore()
  }
})

test('createGoal 只在带清单时出现 coverage_manifest 键', async () => {
  const f = withGoalFetch()
  try {
    const manifest = { mode: 'any' as const, source: 'operator:goal#coverage' }
    await api.createGoal('终点', '起点')
    assert.equal('coverage_manifest' in (f.sent().body as object), false)
    assert.deepEqual(f.sent().body, { statement: '终点', start: '起点' })

    await api.createGoal('终点', '起点', manifest)
    assert.equal(f.sent().url, '/p/fixture/api/goals')
    assert.deepEqual(f.sent().body, { statement: '终点', start: '起点', coverage_manifest: manifest })
  } finally {
    f.restore()
  }
})

test('setGoalCoverage 的请求体只带 scope 四个键，永不带清单字段', async () => {
  const f = withGoalFetch()
  try {
    await api.setGoalCoverage('g_1', { hosts: ['host:10.0.0.5'], path_prefixes: [], conditions: [], waivers: [] })
    assert.equal(f.sent().url, '/p/fixture/api/goals/g_1/coverage')
    assert.deepEqual(f.sent().body, { hosts: ['host:10.0.0.5'], path_prefixes: [], conditions: [], waivers: [] })
    assert.equal('coverage_manifest' in (f.sent().body as object), false)
  } finally {
    f.restore()
  }
})

test('vulns builds query string for label/severity/sort/page/page_size and omits unset pagination', async () => {
  const originalFetch = globalThis.fetch
  const calls: { url: string; method: string; body?: unknown }[] = []
  globalThis.fetch = async (url, init) => {
    calls.push({
      url: String(url),
      method: init?.method ?? 'GET',
      body: init?.body ? JSON.parse(String(init.body)) : undefined,
    })
    return new Response('{"vulns":[],"total":0,"matched":0,"by_label":{},"by_severity":{},"page":1,"page_size":50}')
  }
  try {
    await api.vulns({ project: 'p1', q: 'sql', label: 'confirmed', severity: 'high', sort: 'severity', page: 2, pageSize: 100 })
    const u1 = new URL(calls[0].url, 'http://localhost')
    assert.equal(u1.pathname, '/api/vulns')
    assert.equal(u1.searchParams.get('project'), 'p1')
    assert.equal(u1.searchParams.get('q'), 'sql')
    assert.equal(u1.searchParams.get('label'), 'confirmed')
    assert.equal(u1.searchParams.get('severity'), 'high')
    assert.equal(u1.searchParams.get('sort'), 'severity')
    assert.equal(u1.searchParams.get('page'), '2')
    assert.equal(u1.searchParams.get('page_size'), '100')

    await api.vulns({ label: 'pending' })
    const u2 = new URL(calls[1].url, 'http://localhost')
    assert.equal(u2.searchParams.get('label'), 'pending')
    assert.equal(u2.searchParams.has('page'), false)
    assert.equal(u2.searchParams.has('page_size'), false)

    await api.labelVulns(['gv_1', 'gv_2'], 'fixed')
    assert.equal(calls[2].url, '/api/vulns/label')
    assert.equal(calls[2].method, 'POST')
    assert.deepEqual(calls[2].body, { ids: ['gv_1', 'gv_2'], label: 'fixed' })

    const exportURL = new URL(
      api.vulnExportURL({ project: 'p1', label: 'confirmed', severity: 'none', sort: 'severity' }, 'csv'),
      'http://localhost',
    )
    assert.equal(exportURL.pathname, '/api/vulns/export')
    assert.equal(exportURL.searchParams.get('format'), 'csv')
    assert.equal(exportURL.searchParams.get('project'), 'p1')
    assert.equal(exportURL.searchParams.get('label'), 'confirmed')
    assert.equal(exportURL.searchParams.get('severity'), 'none')
    assert.equal(exportURL.searchParams.get('sort'), 'severity')
    assert.equal(exportURL.searchParams.has('page'), false)
    assert.equal(exportURL.searchParams.has('page_size'), false)
  } finally {
    globalThis.fetch = originalFetch
  }
})
