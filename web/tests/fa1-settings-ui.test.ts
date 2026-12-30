import { after, afterEach, before, test } from 'node:test'
import assert from 'node:assert/strict'
import { readFile } from 'node:fs/promises'
import { fileURLToPath } from 'node:url'
import React from 'react'
import { act, create, type ReactTestRenderer } from 'react-test-renderer'
import { createTestServer } from './helpers/vite.ts'
import { installFormElementShim } from './helpers/dom.ts'

let server: Awaited<ReturnType<typeof createTestServer>>
let renderer: ReactTestRenderer | undefined
let SettingsPage: any, ConfirmProvider: any, api: any, ApiError: any, Callout: any
const storage = new Map<string, string>()
const originalWindow = Object.getOwnPropertyDescriptor(globalThis, 'window')
const originalDocument = Object.getOwnPropertyDescriptor(globalThis, 'document')

before(async () => {
  installFormElementShim()
  server = await createTestServer({ root: fileURLToPath(new URL('..', import.meta.url)) })
  SettingsPage = (await server.ssrLoadModule('/src/views/Settings.tsx')).SettingsPage
  ConfirmProvider = (await server.ssrLoadModule('@cyber/ui')).ConfirmProvider
  ;({ Callout } = await server.ssrLoadModule('@cyber/ui'))
  ;({ api, ApiError } = await server.ssrLoadModule('/src/lib/api.ts'))
  Object.defineProperty(globalThis, 'window', {
    configurable: true,
    value: {
      location: { pathname: '/g/', search: '', hash: '' },
      sessionStorage: { getItem: (key: string) => storage.get(key) ?? null, setItem: (key: string, value: string) => storage.set(key, value) },
      addEventListener() {},
      removeEventListener() {},
      setInterval,
      clearInterval,
      setTimeout,
      clearTimeout,
    },
  })
  Object.defineProperty(globalThis, 'document', { configurable: true, value: { visibilityState: 'visible', addEventListener() {}, removeEventListener() {} } })
})

afterEach(async () => {
  await act(async () => { renderer?.unmount(); renderer = undefined })
  storage.clear()
})

after(async () => {
  if (originalWindow) Object.defineProperty(globalThis, 'window', originalWindow)
  else Reflect.deleteProperty(globalThis, 'window')
  if (originalDocument) Object.defineProperty(globalThis, 'document', originalDocument)
  else Reflect.deleteProperty(globalThis, 'document')
  await server?.close()
})

async function mountSettings(saved: Record<string, unknown> = {}, egress: Record<string, unknown> = { mode: 'direct', configured: false, capture: true }, projects: Record<string, unknown>[] = [], indexExtra: Record<string, unknown> = {}) {
  const settings = { base_url: 'http://gateway.test/v1', model: 'route', provider: 'openai', api_key_set: true, configured: true, ...saved }
  api.settings = async () => settings
  api.projectIndex = async () => ({ projects, ...indexExtra })
  api.runtimeSettings = async () => ({ auxiliary_concurrency: 1, max_auxiliary_concurrency: 8 })
  api.egress = async () => egress
  await act(async () => { renderer = create(React.createElement(ConfirmProvider, null, React.createElement(SettingsPage))) })
  return settings
}

function renderedText(node: any): string {
  if (typeof node === 'string') return node
  return ((node?.children ?? []) as any[]).map(renderedText).join('')
}

function button(label: string) {
  return renderer!.root.findAllByType('button').find((node) => node.children.includes(label))!
}

test('settings shows saved gateway and proxy configuration', async () => {
  await mountSettings({ gateway: { instances: 2, enabled: 1, proxy_configured: true } })
  const page = JSON.stringify(renderer!.toJSON())
  assert.match(page, /工具 API 网关/)
  assert.match(page, /2 个实例，1 个启用/)
  assert.match(page, /Cyberhub 代理/)
  assert.match(page, /已保存配置 · 只读/)
})

test('the gateway panel edits masked YAML and applies it', async () => {
  const document = "gateway:\n  fofa:\n    base_url: https://gw.test/fofa\n    key: '***'\ncyberhub:\n  proxy: office\n"
  const original = await mountSettings({
    gateway: { instances: 1, enabled: 1, proxy_configured: true, editable: true, document },
  })
  const field = () => renderer!.root.findAllByProps({ 'aria-label': '工具 API 网关配置' }).find(node => typeof node.type === 'string')!
  assert.equal(field().props.value, document)
  assert.match(JSON.stringify(renderer!.toJSON()), /已保存配置 · 可编辑/)

  const writes: { document: string }[] = []
  const edited = document.replace('https://gw.test/fofa', 'https://new.test/fofa')
  api.saveGateway = async (body: { document: string }) => {
    writes.push(body)
    return {
      ...original,
      gateway: { ...original.gateway, document: body.document },
      applied: 'saved',
      requires_restart: true,
      restart_reason: '工具 API 网关只在 scan 启动时读取',
    }
  }
  await act(async () => { field().props.onChange({ target: { value: edited } }) })
  await act(async () => { await button('保存并应用网关配置').props.onClick() })
  assert.deepEqual(writes, [{ document: edited }])
  assert.equal(field().props.value, edited, 'the draft is reconciled with the saved document')
  const page = JSON.stringify(renderer!.toJSON())
  assert.match(page, /需要重启后生效/)
  assert.match(page, /工具 API 网关只在 scan 启动时读取/)
})

test('a rejected gateway document shows the server reason', async () => {
  const document = "gateway:\n  fofa:\n    key: '***'\ncyberhub:\n  proxy: ''\n"
  await mountSettings({ gateway: { instances: 1, enabled: 1, proxy_configured: false, editable: true, document } })
  api.saveGateway = async () => { throw new ApiError(400, '工具 API 网关配置无效：gateway.fofa.enabled 必须是 true 或 false') }
  const field = () => renderer!.root.findAllByProps({ 'aria-label': '工具 API 网关配置' }).find(node => typeof node.type === 'string')!
  await act(async () => { field().props.onChange({ target: { value: document.replace("key: '***'", "enabled: 'false'") } }) })
  await act(async () => { await button('保存并应用网关配置').props.onClick() })
  assert.equal(field().props['aria-invalid'], true)
  assert.match(JSON.stringify(renderer!.toJSON()), /enabled 必须是 true 或 false/)
})

test('guardrail settings can save a judge and display the saved outcome', async () => {
  const original = await mountSettings({ guardrail_editable: true, guardrail: { provider: 'none', configured: false } })
  await act(async () => renderer!.root.findAllByType('select').find(node => node.props['aria-label'] === '审批裁判')!.props.onChange({ target: { value: 'llm' } }))
  assert.ok(renderer!.root.findAllByType('input').some(node => node.props.name === 'llm_model'))
  const writes: unknown[] = []
  api.saveGuardrail = async (body: unknown) => {
    writes.push(body)
    return { ...original, guardrail: { provider: 'llm', configured: true }, applied: 'restart' }
  }
  const previous = globalThis.FormData
  let reset = false
  try {
    globalThis.FormData = class {
      entries() { return [['llm_base_url', 'http://fixture.test/v1'], ['llm_model', 'judge'], ['llm_api_key', 'fixture-key']] }
    } as unknown as typeof FormData
    const form = renderer!.root.findAllByType('form').find(node => node.findAllByType('input').some(input => input.props.name === 'llm_model'))!
    await act(async () => form.props.onSubmit({ preventDefault() {}, currentTarget: { reset() { reset = true } } }))
  } finally {
    globalThis.FormData = previous
  }
  assert.deepEqual(writes, [{ provider: 'llm', llm_base_url: 'http://fixture.test/v1', llm_model: 'judge', llm_api_key: 'fixture-key' }])
  assert.ok(reset)
  assert.match(JSON.stringify(renderer!.toJSON()), /正在按新配置重启/)
})

test('a detected model can be selected before explicitly saving it', async () => {
  const original = await mountSettings()
  api.checkModel = async () => ({ available: true, source: 'host', returned_model: 'route' })
  api.models = async () => ({ models: ['route', 'gateway/second'] })
  const writes: unknown[] = []
  api.saveSettings = async (patch: { model: string }) => { writes.push(patch.model); return { ...original, model: patch.model, applied: 'online' } }
  await act(async () => button('检测连接').props.onClick())
  const option = () => renderer!.root.findAllByType('button').find(node =>
    node.findAllByType('span').some(label => label.children.includes('gateway/second')))!
  assert.ok(option())
  await act(async () => option().props.onClick())
  assert.equal(option().props['aria-pressed'], true)
  assert.equal(renderer!.root.findByProps({ 'aria-label': '模型名称' }).props.value, 'gateway/second')
  assert.deepEqual(writes, [], 'selecting fills the draft without changing the stored model')
  await act(async () => button('保存并应用').props.onClick())
  assert.deepEqual(writes, ['gateway/second'])
  assert.ok(JSON.stringify(renderer!.toJSON()).includes('已在线应用'), 'reported only after a confirmed online apply')
})

test('draft catalogue works before picking a model and limits the rendered rows', async () => {
  await mountSettings({ model: '', api_key_set: false, configured: false, provider: undefined })
  const requests: any[] = []
  api.models = async (draft: any) => {
    requests.push(draft)
    return { models: Array.from({length: 5000}, (_, i) => 'fixture-' + i) }
  }
  api.checkModel = async () => { throw new Error('listing must not infer') }
  await act(async () => renderer!.root.findByProps({'aria-label':'API Key'}).props.onChange({target:{value:'unsaved'}}))
  assert.equal(button('获取模型列表').props.disabled, false)
  assert.equal(button('检测连接').props.disabled, true)
  await act(async () => button('获取模型列表').props.onClick())
  assert.deepEqual(requests, [{base_url:'http://gateway.test/v1', provider:'', api_key:'unsaved', model:''}])
  const rows = () => renderer!.root.findAllByType('li').filter(node => renderedText(node).includes('fixture-'))
  assert.equal(rows().length, 20)
  await act(async () => button('下一页').props.onClick())
  assert.equal(renderedText(rows()[0]), 'fixture-20')
  await act(async () => renderer!.root.findByProps({'aria-label':'筛选模型'}).props.onChange({target:{value:'FIXTURE-4999'}}))
  assert.equal(rows().length, 1)
  await act(async () => rows()[0].findByType('button').props.onClick())
  assert.equal(renderer!.root.findByProps({'aria-label':'模型名称'}).props.value, 'fixture-4999')
  assert.equal(requests.length, 1)
})

test('slow inference leaves the catalogue and form usable and stale results cannot win', async () => {
  await mountSettings()
  let finish!: (answer: any) => void
  let signal!: AbortSignal
  api.checkModel = (_: any, options: any) => {
    signal = options.signal
    return new Promise(resolve => { finish = resolve })
  }
  api.models = async () => ({models:['first-option']})
  await act(async () => button('检测连接').props.onClick())
  assert.match(renderedText(renderer!.root), /first-option/)
  const modelField = renderer!.root.findByProps({'aria-label':'模型名称'})
  assert.equal(renderer!.root.findAllByType('fieldset').find(n => n.findAllByProps({'aria-label':'模型名称'}).length)!.props.disabled, false)
  await act(async () => modelField.props.onChange({target:{value:'new-model'}}))
  assert.ok(signal.aborted)
  await act(async () => finish({available:true,returned_model:'stale-model'}))
  assert.doesNotMatch(renderedText(renderer!.root), /stale-model/)
  assert.match(renderedText(renderer!.root), /first-option/)
})

test('inference can succeed before the catalogue and changing endpoints cancels the list', async () => {
  await mountSettings()
  let finish!: (answer: any) => void
  let signal!: AbortSignal
  api.models = (_: any, options: any) => {
    signal = options.signal
    return new Promise(resolve => { finish = resolve })
  }
  api.checkModel = async () => ({available:true,returned_model:'actual-model'})
  await act(async () => button('检测连接').props.onClick())
  assert.match(renderedText(renderer!.root), /actual-model/)
  await act(async () => renderer!.root.findByProps({'aria-label':'接口地址'}).props.onChange({target:{value:'http://changed.test'}}))
  assert.ok(signal.aborted)
  assert.equal(button('获取模型列表').props.disabled, true)
  await act(async () => finish({models:['stale-option']}))
  assert.doesNotMatch(renderedText(renderer!.root), /actual-model|stale-option/)
})

test('a list failure does not erase a successful draft check', async () => {
  await mountSettings()
  api.models = async () => { throw new Error('catalogue unavailable') }
  api.checkModel = async () => ({available:true,returned_model:'alias-1'})
  await act(async () => button('检测连接').props.onClick())
  assert.match(renderedText(renderer!.root), /catalogue unavailable/)
  assert.match(renderedText(renderer!.root), /alias-1/)
})

test('cancelling both probes leaves the same draft ready for another check', async () => {
  await mountSettings()
  const signals: AbortSignal[] = []
  const pending = (_: unknown, options: any) => {
    signals.push(options.signal)
    return new Promise(() => {})
  }
  api.models = pending
  api.checkModel = pending
  await act(async () => button('检测连接').props.onClick())
  await act(async () => button('取消请求').props.onClick())
  assert.equal(signals.length, 2)
  assert.ok(signals.every(signal => signal.aborted))
  api.models = async () => ({models:['retry-model'], source:'host'})
  api.checkModel = async () => ({available:true,returned_model:'retry-answer'})
  await act(async () => button('检测连接').props.onClick())
  assert.match(renderedText(renderer!.root), /retry-answer/)
  assert.match(renderedText(renderer!.root), /运行中的宿主返回 1 个模型/)
})

test('a failed online apply displays the model that was already saved', async () => {
  const original = await mountSettings()
  api.saveSettings = async () => {
    throw new ApiError(500, '设置已保存，但准备宿主运行配置失败。', 'settings_saved_apply_failed', {
      settings: { ...original, model: 'stored-model' },
    })
  }
  const field = () => renderer!.root.findByProps({ 'aria-label': '模型名称' })
  await act(async () => field().props.onChange({ target: { value: 'stored-model' } }))
  await act(async () => button('保存并应用').props.onClick())
  assert.equal(button('保存并应用').props.disabled, true, 'this is already saved')
  const output = JSON.stringify(renderer!.toJSON())
  assert.ok(output.includes('已保存的模型') && output.includes('stored-model'))
  assert.ok(output.includes('准备宿主运行配置失败'))
  assert.ok(!output.includes('已在线应用'))
})

test('an uncertain save reads back the stored model without retrying the write', async () => {
  const original = await mountSettings()
  let saves = 0
  api.saveSettings = async () => { saves += 1; throw new Error('连接中断') }
  api.settings = async () => ({ ...original, model: 'stored-after-disconnect' })
  const field = () => renderer!.root.findByProps({ 'aria-label': '模型名称' })
  await act(async () => field().props.onChange({ target: { value: 'stored-after-disconnect' } }))
  await act(async () => button('保存并应用').props.onClick())
  const stored = renderer!.root.findAllByType('strong').find(node => node.children.includes('stored-after-disconnect'))
  assert.ok(stored, 'readback updates the saved model shown to the operator')
  assert.equal(saves, 1)
  assert.ok(JSON.stringify(renderer!.toJSON()).includes('应用状态未确认'))
})

test('saving model settings preserves drafts in initially empty settings fields', async () => {
  const original = await mountSettings()
  api.saveSettings = async (patch: { model: string }) => ({ ...original, model: patch.model })
  const field = (label: string) => renderer!.root.findAllByProps({ 'aria-label': label }).find((node) => typeof node.type === 'string')!
  const draft = '{"local":{"command":"local-preview"}}'
  await act(async () => {
    field('MCP 服务器 JSON').props.onChange({ target: { value: draft } })
    field('捕获保留上限（MiB）').props.onChange({ target: { value: '4096' } })
    field('模型名称').props.onChange({ target: { value: 'changed-route' } })
  })
  await act(async () => { await button('保存并应用').props.onClick() })
  assert.equal(field('MCP 服务器 JSON').props.value, draft)
  assert.equal(field('捕获保留上限（MiB）').props.value, '4096')
})

test('the settings tablist has one tab stop and arrow keys move it with the panel', async () => {
  await mountSettings()
  const list = renderer!.root.findByProps({ role: 'tablist' })
  const tabs = () => renderer!.root.findAll((node) => node.type === 'button' && node.props.role === 'tab')
  assert.equal(tabs().length, 3)
  for (const tab of tabs()) {
    const panel = renderer!.root.findByProps({ id: tab.props['aria-controls'] })
    assert.equal(panel.props['aria-labelledby'], tab.props.id)
  }
  assert.deepEqual(tabs().map((node: any) => node.props['aria-selected']), [true, false, false])
  assert.deepEqual(tabs().map((node: any) => node.props.tabIndex), [0, -1, -1])
  assert.equal(tabs()[0].props['aria-controls'], 'settings-panel-model')

  await act(async () => { list.props.onKeyDown({ key: 'ArrowRight', preventDefault() {} }) })
  assert.deepEqual(tabs().map((node: any) => node.props['aria-selected']), [false, true, false])
  assert.deepEqual(tabs().map((node: any) => node.props.tabIndex), [-1, 0, -1])
  assert.equal(renderer!.root.findByProps({ id: 'settings-panel-model' }).props.hidden, true)
  assert.equal(renderer!.root.findByProps({ id: 'settings-panel-defaults' }).props.hidden, false)
  await act(async () => { list.props.onKeyDown({ key: 'End', preventDefault() {} }) })
  assert.equal(renderer!.root.findByProps({ id: 'settings-panel-defaults' }).props.hidden, true)
  assert.equal(renderer!.root.findByProps({ id: 'settings-panel-projects' }).props.hidden, false)

  await act(async () => { list.props.onKeyDown({ key: 'Home', preventDefault() {} }) })
  assert.deepEqual(tabs().map((node: any) => node.props['aria-selected']), [true, false, false])
})

test('connection fields carry the right autofill and input hints, and the key can be revealed', async () => {
  await mountSettings()
  const baseURL = renderer!.root.findByProps({ 'aria-label': '接口地址' })
  assert.equal(baseURL.props.autoComplete, 'url')
  assert.equal(baseURL.props.inputMode, 'url')
  assert.equal(baseURL.props.spellCheck, false)
  assert.equal(baseURL.props.enterKeyHint, 'next')
  assert.equal(renderer!.root.findByProps({ 'aria-label': '模型名称' }).props.autoComplete, 'off')
  const key = renderer!.root.findByProps({ 'aria-label': 'API Key' })
  assert.equal(key.props.type, 'password')
  assert.equal(key.props.autoComplete, 'new-password')
  await act(async () => { renderer!.root.findByProps({ 'aria-label': '显示 API Key' }).props.onClick() })
  assert.equal(renderer!.root.findByProps({ 'aria-label': 'API Key' }).props.type, 'text')
  assert.equal(renderer!.root.findByProps({ 'aria-label': '隐藏 API Key' }).props['aria-pressed'], true)
})

test('an invalid model-number draft is caught before the request and marked on the field', async () => {
  const writes: any[] = []
  api.saveSettings = async (body: any) => { writes.push(body); return { ...body, api_key_set: true, configured: true } }
  await mountSettings()
  const field = () => renderer!.root.findByProps({ 'aria-label': '上下文窗口' })
  await act(async () => { field().props.onChange({ target: { value: 'abc', validity: { badInput: false } } }) })
  await act(async () => { await button('保存并应用').props.onClick() })
  assert.equal(writes.length, 0, 'the invalid draft must not reach the API')
  assert.equal(field().props['aria-invalid'], true)
  assert.match(String(field().props['aria-describedby']), /-context_window-error$/)
  assert.ok(JSON.stringify(renderer!.toJSON()).includes('上下文窗口必须是非负整数'))

  await act(async () => { field().props.onChange({ target: { value: '128000', validity: { badInput: false } } }) })
  assert.equal(field().props['aria-invalid'], undefined, 'editing the field clears its error state')
  await act(async () => { await button('保存并应用').props.onClick() })
  assert.equal(writes.length, 1)
  assert.equal(writes[0].context_window, 128000)
})

test('an unparseable number is named on its field and never saved as a cleared value', async () => {
  const writes: any[] = []
  api.saveSettings = async (body: any) => { writes.push(body); return { ...body, api_key_set: true, configured: true } }
  await mountSettings({ max_tokens: 16384 })
  const field = () => renderer!.root.findByProps({ 'aria-label': '输出上限' })
  await act(async () => { field().props.onChange({ target: { value: '', validity: { badInput: true } } }) })
  assert.equal(field().props['aria-invalid'], true)
  assert.ok(JSON.stringify(renderer!.toJSON()).includes('输出上限只能填数字，不要带千分位逗号、空格或单位。'))
  await act(async () => { await button('保存并应用').props.onClick() })
  assert.equal(writes.length, 0, 'a box showing "384,000" must not be saved as an empty limit')

  await act(async () => { field().props.onChange({ target: { value: '384000', validity: { badInput: false } } }) })
  assert.equal(field().props['aria-invalid'], undefined)
  await act(async () => { await button('保存并应用').props.onClick() })
  assert.equal(writes.length, 1)
  assert.equal(writes[0].max_tokens, 384000)
})

test('the connection number hints attribute a blank value to the harness, not the gateway', async () => {
  await mountSettings()
  const page = JSON.stringify(renderer!.toJSON())
  assert.match(page, /留空时由 harness 按模型名称推断窗口/)
  assert.match(page, /留空时用 harness 的默认输出上限/)
  assert.doesNotMatch(page, /交给网关/)
})

test('runtime concurrency rejects an out-of-range value and focuses the field', async () => {
  const writes: any[] = []
  api.saveRuntimeSettings = async (body: any) => { writes.push(body); return { auxiliary_concurrency: body.auxiliary_concurrency, max_auxiliary_concurrency: 8 } }
  await mountSettings()
  const field = () => renderer!.root.findByProps({ 'aria-label': '复核与报告并发' })
  assert.equal(field().props.required, true)
  assert.equal(field().props.inputMode, 'numeric')
  await act(async () => { field().props.onChange({ target: { value: '99' } }) })
  await act(async () => { await button('保存并发').props.onClick() })
  assert.deepEqual(writes, [])
  assert.equal(field().props['aria-invalid'], true)
  assert.ok(JSON.stringify(renderer!.toJSON()).includes('1–8'))

  await act(async () => { field().props.onChange({ target: { value: '3' } }) })
  await act(async () => { await button('保存并发').props.onClick() })
  assert.deepEqual(writes, [{ auxiliary_concurrency: 3 }])
})

test('the egress panel separates the saved selection from the probe', async () => {
  await mountSettings(
    { gateway: { instances: 1, enabled: 1, proxy_configured: true, editable: true, document: "gateway:\n  office:\n    kind: clash\n    url: '***'\ncyberhub:\n  proxy: office\n" } },
    {
      mode: 'subscription', configured: true, egress: 'office', capture: true,
      probe: { ok: false, duration_ms: 183, error: 'dial tcp 127.0.0.1:7890: connectex: refused', at: '2026-11-27T06:00:00Z', target: 'https://example.com/' },
    },
  )
  const page = JSON.stringify(renderer!.toJSON())
  assert.match(page, /出口状态/)
  assert.match(page, /订阅 · office/)
  assert.match(page, /不通/)
  assert.match(page, /dial tcp 127\.0\.0\.1:7890/)
})

test('the egress panel flags a selection the scan would reject', async () => {
  await mountSettings({}, { mode: 'subscription', configured: true, capture: true, invalid: '有 2 个 clash 实例（a、b）但 cyberhub.proxy 未指定' })
  assert.match(JSON.stringify(renderer!.toJSON()), /有 2 个 clash 实例/)
})

test('a check that cannot run is a warning, not a red egress', async () => {
  await mountSettings({}, {
    mode: 'direct', configured: false, capture: true,
    probe_error: '本机宿主没有可用的 scan 二进制',
  })
  assert.match(JSON.stringify(renderer!.toJSON()), /检测无法运行：本机宿主没有可用的 scan 二进制/)
  const summary = renderer!.root.findAllByType(Callout)
    .find((node) => renderedText(node).includes('检测无法运行'))
  assert.equal(summary?.props.tone, 'warning')
})

test('a config the scan refuses cannot be probed from the panel', async () => {
  await mountSettings({}, {
    mode: 'subscription', configured: false, capture: true, refused: true,
    invalid: '有 2 个 clash 实例（a、b）但 cyberhub.proxy 未指定：scan 启动会拒绝',
  })
  const probeButton = renderer!.root.findAllByType('button')
    .find((node) => String(node.children.join('')) === '检测')
  assert.equal(probeButton?.props.disabled, true, '检测 would start a scan that exits before dialing')
})

test('the model protocol is a choice, not free text', async () => {
  await mountSettings({ provider: 'anthropic' })
  const inputs = renderer!.root.findAllByType('input')
  assert.equal(inputs.some(node => node.props['aria-label'] === '模型接口协议'), false, 'protocol must not be a text input')
  const trigger = renderer!.root.findAllByType('button').find(node => node.props['aria-label'] === '模型接口协议')
  assert.ok(trigger, 'protocol select trigger is missing')
})

test('every select label is inside a select group', async () => {
  const source = await readFile(fileURLToPath(new URL('../src/views/Settings.tsx', import.meta.url)), 'utf8')
  let at = 0
  let labels = 0
  while ((at = source.indexOf('<SelectLabel', at)) >= 0) {
    labels += 1
    const open = source.lastIndexOf('<SelectGroup>', at)
    const close = source.lastIndexOf('</SelectGroup>', at)
    assert.ok(open >= 0 && open > close, 'a SelectLabel sits outside its SelectGroup')
    at += 1
  }
  assert.ok(labels > 0, 'no SelectLabel found to check')
})

test('filtering project settings retains an unsaved field on the hidden card', async () => {
  await mountSettings({}, undefined, [
    { id: 'alpha', name: '甲', running: 0, max_runs: 1, max_runs_effective: 1 },
    { id: 'beta', name: '乙', running: 0, max_runs: 1, max_runs_effective: 1 },
  ])
  await act(async () => button('项目设置').props.onClick())
  assert.match(renderedText(renderer!.root), /跟随实例（未读取）/)
  const field = (label: string) => renderer!.root.findAllByType('input').find(n => n.props['aria-label'] === label)!
  await act(async () => field('甲 的执行者并发').props.onChange({ target: { value: '3' } }))
  await act(async () => field('筛选项目设置').props.onChange({ target: { value: 'BETA' } }))
  await act(async () => button('运行默认值').props.onClick())
  await act(async () => button('模型连接').props.onClick())
  await act(async () => button('项目设置').props.onClick())
  assert.equal(field('筛选项目设置').props.value, 'BETA')
  assert.match(renderedText(renderer!.root), /1 \/ 2 项目 · 1 个未保存/)
  await act(async () => field('筛选项目设置').props.onChange({ target: { value: '' } }))
  assert.equal(field('甲 的执行者并发').props.value, '3')
})

test('a failed project settings save keeps the draft and shows the server reason', async () => {
  await mountSettings({}, undefined, [
    { id: 'alpha', name: '甲', running: 0, max_runs: 1, max_runs_effective: 1 },
  ])
  await act(async () => button('项目设置').props.onClick())
  const field = (label: string) => renderer!.root.findAllByType('input').find(n => n.props['aria-label'] === label)!
  await act(async () => field('甲 的执行者并发').props.onChange({ target: { value: '3' } }))
  assert.match(renderedText(renderer!.root), /未保存/)

  api.updateProject = async () => {
    throw new ApiError(500, '项目设置未保存（两个字段都没有写入）：rename project.json.tmp: Access is denied.', 'project_settings_write_failed')
  }
  await act(async () => button('保存项目设置').props.onClick())

  assert.equal(field('甲 的执行者并发').props.value, '3')
  assert.match(renderedText(renderer!.root), /保存失败：项目设置未保存（两个字段都没有写入）：rename project\.json\.tmp: Access is denied\./)
  assert.match(renderedText(renderer!.root), /未保存/)
})

test('only mount the open project page and keep drafts across pages', async () => {
  await mountSettings({}, undefined, Array.from({ length: 25 }, (_, i) => ({
    id: 'p' + i, name: '项目' + i, running: 0, max_runs: 1, max_runs_effective: 1,
  })))
  const panel = () => renderer!.root.findByProps({ id: 'settings-panel-projects' })
  const count = () => panel().findAllByType('fieldset').length
  const input = (label: string) => renderer!.root.findAllByType('input').find(n => n.props['aria-label'] === label)!
  assert.equal(count(), 0)
  await act(async () => button('项目设置').props.onClick())
  assert.equal(count(), 10)
  await act(async () => input('项目0 的执行者并发').props.onChange({ target: { value: '3' } }))
  await act(async () => panel().findByProps({ 'aria-label': '项目设置分页' }).findAllByType('button')[1].props.onClick())
  assert.equal(count(), 11)
  await act(async () => input('筛选项目设置').props.onChange({ target: { value: 'p24' } }))
  assert.equal(count(), 2)
  await act(async () => input('筛选项目设置').props.onChange({ target: { value: '' } }))
  assert.equal(input('项目0 的执行者并发').props.value, '3')
})

test('auto evidence limit edits inherit, zero, positive and invalid drafts before saving', async () => {
  const project: Record<string, unknown> = {
    id: 'alpha', name: '甲', running: 0, max_runs: 1, max_runs_effective: 1,
    auto_evidence_limit: null, auto_evidence_limit_effective: 5, auto_evidence_limit_source: 'instance',
  }
  await mountSettings({}, undefined, [project], { max_evidence: 5 })
  await act(async () => button('项目设置').props.onClick())
  const field = () => renderer!.root.findAllByType('input').find(n => n.props['aria-label'] === '甲 的自动证据上限')!
  assert.equal(field().props.value, '')
  const text = () => renderedText(renderer!.root)
  assert.match(text(), /留空跟随实例（5 份\/run）/)
  assert.match(text(), /按当前输入：每个 run 最多额外登记 5 份（继承实例）/)
  assert.match(text(), /已保存：每个 run 最多额外登记 5 份（继承实例）/)

  const writes: Record<string, unknown>[] = []
  api.updateProject = async (_id: string, body: Record<string, unknown>) => {
    writes.push(body)
    Object.assign(project, {
      auto_evidence_limit: body.auto_evidence_limit,
      auto_evidence_limit_effective: body.auto_evidence_limit ?? 5,
      auto_evidence_limit_source: body.auto_evidence_limit == null ? 'instance' : 'project',
    })
    return { ...project }
  }

  await act(async () => field().props.onChange({ target: { value: '2' } }))
  assert.match(text(), /按当前输入：每个 run 最多额外登记 2 份（项目覆盖）/)
  assert.match(text(), /未保存/)
  await act(async () => button('保存项目设置').props.onClick())
  assert.deepEqual(writes, [{ auto_evidence_limit: 2 }])
  assert.equal(field().props.value, '2')
  assert.match(text(), /已保存：每个 run 最多额外登记 2 份（项目覆盖）/)

  await act(async () => field().props.onChange({ target: { value: '0' } }))
  assert.match(text(), /按当前输入：不自动登记（有效上限 0 · 项目覆盖）/)
  await act(async () => button('保存项目设置').props.onClick())
  assert.deepEqual(writes.at(-1), { auto_evidence_limit: 0 })

  await act(async () => field().props.onChange({ target: { value: '' } }))
  await act(async () => button('保存项目设置').props.onClick())
  assert.deepEqual(writes.at(-1), { auto_evidence_limit: null })
  assert.match(text(), /继承实例/)

  const before = writes.length
  await act(async () => field().props.onChange({ target: { value: '1.5' } }))
  assert.equal(field().props['aria-invalid'], true)
  assert.match(text(), /自动证据上限必须是非负整数/)
  await act(async () => button('保存项目设置').props.onClick())
  assert.equal(writes.length, before, 'an invalid auto evidence limit must not be sent')
})
