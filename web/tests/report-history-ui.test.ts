import { after, afterEach, before, test } from 'node:test'
import assert from 'node:assert/strict'
import { fileURLToPath } from 'node:url'
import React from 'react'
import { act, create, type ReactTestRenderer } from 'react-test-renderer'
import { createTestServer } from './helpers/vite.ts'
import type { ReportHistory, ReportHistoryChanges, ReportMeta, ReportPrecheck } from '../src/lib/types.ts'

let server: Awaited<ReturnType<typeof createTestServer>>
let renderer: ReactTestRenderer | undefined
let Reports: any
let api: any
const storage = new Map<string, string>()
const timers = new Map<number, () => void>()
let timerID = 0
const oldWindow = Object.getOwnPropertyDescriptor(globalThis, 'window')
const oldDocument = Object.getOwnPropertyDescriptor(globalThis, 'document')
const listeners = new Map<string, Set<() => void>>()

function applyURL(url: string) {
  const next = new URL(url, 'http://console.test')
  window.location.pathname = next.pathname
  window.location.search = next.search
  window.location.hash = next.hash
}

before(async () => {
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
  Reports = (await server.ssrLoadModule('/src/views/Reports.tsx')).Reports
  api = (await server.ssrLoadModule('/src/lib/api.ts')).api
  api.reportSnapshot = async () => ({ facts: [] })
  api.reports = async () => []
  api.runs = async () => []
  api.reportPrecheck = async () => ({ running: false, reportable: 0, can_generate: true })
  api.reportPrecheckEvidence = () => api.reportPrecheck()
  api.reportFileText = async () => 'CURRENT BODY'
  api.reportFindings = async () => []
  api.reportHistory = async () => { throw new Error('unexpected history read') }
  api.reportHistoryFileText = async () => { throw new Error('unexpected history file read') }
  api.reportHistoryFindings = async () => []
  api.reportHistorySnapshot = async () => ({ facts: [] })

  Object.defineProperty(globalThis, 'window', { configurable: true, value: {
    location: { pathname: '/p/alpha/', search: '', hash: '', origin: 'http://console.test' },
    history: {
      pushState(_state: unknown, _title: string, url: string) { applyURL(url) },
      replaceState(_state: unknown, _title: string, url: string) { applyURL(url) },
    },
    sessionStorage: { getItem: (key: string) => storage.get(key) ?? null, setItem: (key: string, value: string) => storage.set(key, value) },
    setInterval: (fn: () => void) => { timers.set(++timerID, fn); return timerID },
    clearInterval: (id: number) => timers.delete(id),
    setTimeout, clearTimeout,
    addEventListener(type: string, fn: () => void) {
      const set = listeners.get(type) ?? new Set<() => void>()
      set.add(fn)
      listeners.set(type, set)
    },
    removeEventListener(type: string, fn: () => void) { listeners.get(type)?.delete(fn) },
    dispatchEvent(event: { type: string }) { for (const fn of listeners.get(event.type) ?? []) fn(); return true },
  } })
  Object.defineProperty(globalThis, 'document', { configurable: true, value: {
    visibilityState: 'visible', addEventListener() {}, removeEventListener() {},
  } })
})

afterEach(async () => {
  await act(async () => { renderer?.unmount(); renderer = undefined })
  storage.clear()
  timers.clear()
  window.location.pathname = '/p/alpha/'
  window.location.search = ''
  window.location.hash = ''
})

after(async () => {
  if (oldWindow) Object.defineProperty(globalThis, 'window', oldWindow)
  else Reflect.deleteProperty(globalThis, 'window')
  if (oldDocument) Object.defineProperty(globalThis, 'document', oldDocument)
  else Reflect.deleteProperty(globalThis, 'document')
  await server.close()
})

function meta(over: Partial<ReportMeta> = {}): ReportMeta {
  return {
    id: 'rp_1',
    status: 'ready',
    created_at: '2026-12-01T00:00:00Z',
    finished_at: '2026-12-01T00:01:00Z',
    source_digest: 'digest',
    findings: 0,
    ...over,
  }
}

function emptyChanges(over: Partial<ReportHistoryChanges> = {}): ReportHistoryChanges {
  return {
    scope: { changed: false, affects_current: false },
    goals: [],
    cited_facts: [],
    review_updates: [],
    premises: [],
    new_findings: [],
    new_materials: [],
    new_intents: [],
    unknown: [],
    ...over,
  }
}

function history(over: Partial<ReportHistory> = {}): ReportHistory {
  const m = over.meta ?? meta()
  return {
    report_id: m.id,
    status: m.status,
    generated_at: '2026-12-01T00:01:00Z',
    meta: m,
    integrity: {
      ok: true,
      status: 'ok',
      detail: '',
      issues: [],
      delivery: { ok: true },
      snapshot: { present: true, readable: true, facts: 3, basis_facts: 2 },
      checks: { present: true, ok: true, total: 3, failed_rules: [] },
      evidence: [{ path: 'evidence/e_1.txt', state: 'ok', fact_ids: ['f_a'] }],
      missing: [],
    },
    history: { available: true, readable: true, files: ['index.md', 'snapshot.json', 'findings.json'] },
    current: {
      available: true,
      deliverable: true,
      latest: true,
      consistent: true,
      state: 'ready',
      status: 'ready',
      reasons: [],
      affected: [],
    },
    changes: emptyChanges(),
    summary: {
      integrity_ok: true,
      current_deliverable: true,
      current_latest: true,
      basis_changed: false,
      new_findings: 0,
      new_materials: 0,
      unknown: 0,
      history_readable: true,
    },
    ...over,
  }
}

function textOf(node: any): string {
  if (node == null) return ''
  if (typeof node === 'string' || typeof node === 'number') return String(node)
  if (Array.isArray(node)) return node.map(textOf).join('')
  return textOf(node.children)
}

function rendered(): string {
  return textOf(renderer!.toJSON())
}

async function flush(): Promise<void> {
  await act(async () => {
    await new Promise((resolve) => setImmediate(resolve))
    await new Promise((resolve) => setImmediate(resolve))
  })
}

async function renderReports(): Promise<void> {
  await act(async () => { renderer = create(React.createElement(Reports)) })
  await flush()
}

async function openReport(id: string): Promise<void> {
  const row = renderer!.root.findAllByType('button').find((node: any) => node.props['data-report-id'] === id)
  assert.ok(row, `report row ${id} must exist`)
  await act(async () => { row.props.onClick() })
  await flush()
}

test('a stale report opens historical reading, shows integrity, basis changes, later progress and refuses current delivery without reading /file', async () => {
  const currentReads: string[] = []
  const historyFileReads: string[] = []
  api.reports = async () => [meta({
    id: 'rp_stale', status: 'stale', findings: 0, history_available: true, delivery_available: false,
    latest: false, consistent: false, integrity: 'ok', reason: 'cited_fact_changed', detail: '所引断言已更正',
  })]
  api.reportHistory = async (id: string) => {
    assert.equal(id, 'rp_stale')
    return history({
      meta: meta({ id: 'rp_stale', status: 'stale', findings: 0 }),
      current: {
        available: false,
        deliverable: false,
        latest: false,
        consistent: false,
        state: 'stale',
        status: 'stale',
        reasons: ['cited_fact_changed'],
        reason: 'cited_fact_changed',
        detail: '报告引用的断言已更正、撤回或证据变化；旧报告保留，当前交付需重新核对',
        affected: ['f_a'],
      },
      changes: emptyChanges({
        cited_facts: [{
          fact: 'f_a', title: '管理端口暴露', kind: 'vuln', change: 'corrected',
          old: { claim_version: 1, title: '管理端口暴露', summary: '旧摘要', state: 'current' },
          new: { claim_version: 2, title: '管理端口暴露', summary: '新摘要', state: 'current' },
          affects_current: true, detail: '断言从 v1 更正为 v2',
        }],
        review_updates: [{
          fact: 'f_a', title: '管理端口暴露', claim_version: 2, change: 'added', old: null,
          new: { verdict: 'pass', notes: '复测成功', claim_version: 2, at: '2026-12-02T00:00:00Z', by: 'operator' },
          affects_current: false, detail: '新增核验附注',
        }],
        premises: [{
          fact: 'f_d', title: 'D 结论', relation: 'direct', premise_fact: 'f_a', premise_title: '管理端口暴露',
          premise_claim_version: 1, change: 'corrected',
          old: { claim_version: 1, summary: '当时前提' }, new: { claim_version: 2, summary: '当前前提' },
          path: ['f_D@1', 'f_A@1'], via: [], affects_current: true, detail: '直接前提 A 已更正',
        }],
        new_findings: [{
          fact: 'f_new', title: '后来新增的漏洞', kind: 'vuln', claim_version: 2, status: 'not_included',
          affects_current: true, detail: '后来新增、尚未收录',
        }],
        new_materials: [{
          fact: 'f_basis', title: '新增评估依据', kind: 'host', claim_version: 1, role: 'basis', status: 'not_included',
          affects_current: false, detail: '只作评估依据',
        }],
        new_intents: [{
          intent: 'in_unrelated', title: '补充说明', status: 'done', created_at: '2026-12-02T00:00:00Z',
          affects_current: false, detail: '与报告范围无关的新意图',
        }],
        unknown: [{ code: 'premises_unrecorded', detail: '旧断言没有记录显式前提', fact: 'f_old', title: '旧断言' }],
      }),
    })
  }
  api.reportHistoryFileText = async (id: string, path: string) => {
    historyFileReads.push(`${id}:${path}`)
    assert.equal(path, 'index.md')
    return 'HISTORY BODY OF STALE'
  }
  api.reportHistoryFindings = async () => []
  api.reportHistorySnapshot = async () => ({ facts: [] })
  api.reportFileText = async (id: string) => { currentReads.push(id); return 'CURRENT BODY MUST NOT LOAD' }
  api.reportFindings = async () => []

  await renderReports()
  assert.ok(rendered().includes('0 个条目 · 本次没有可收录发现'), 'zero findings is shown as a valid count, not an error')
  assert.ok(rendered().includes('当前不可交付'))

  await openReport('rp_stale')
  await flush()
  assert.deepEqual(currentReads, [], 'the current /file endpoint must not be read for a stale report')
  assert.ok(historyFileReads.includes('rp_stale:index.md'))
  const text = rendered()
  for (const expected of [
    '交付核对',
    '文件完整性',
    '校验通过',
    '引用依据变化',
    '项目新进展',
    '历史查阅',
    '当时交付了什么',
    '当前交付',
    '现在还适用吗',
    'HISTORY BODY OF STALE',
    '本次没有可收录的发现',
    '发现清单为 0 条是有效交付，不是读取失败',
    '已更正',
    '当时：断言 v1 · 管理端口暴露 · 旧摘要',
    '现在：断言 v2 · 管理端口暴露 · 新摘要',
    '新增核验附注',
    '复测成功',
    '直接前提 · 已更正',
    '直接前提 A 已更正',
    '后来新增的漏洞',
    '后来新增、尚未收录的发现（1）',
    '新增评估依据',
    '评估依据 · 尚未收录',
    '旧断言',
    '推导前提未记录',
    '新增意图（1，非新发现，不单独影响当前交付）',
  ]) {
    assert.ok(text.includes(expected), `expected stale report text: ${expected}`)
  }
  assert.ok(text.includes('f_a@v1'), 'basis changes keep the cited premise version')
  assert.ok(text.includes('影响当前交付'))

  const historyLinks = renderer!.root.findAllByType('a').map((node: any) => String(node.props.href))
  assert.ok(historyLinks.some((href) => href.includes('/api/reports/rp_stale/history/file?path=index.md')), 'history body link uses the history endpoint')
  assert.ok(historyLinks.some((href) => href.includes('/api/reports/rp_stale/history/file?path=snapshot.json')), 'history snapshot link uses the history endpoint')
  assert.ok(!historyLinks.some((href) => href.includes('/api/reports/rp_stale/file?path=index.md')), 'no current download link is offered while current delivery is unavailable')

  const currentTab = renderer!.root.findByProps({ 'data-testid': 'report-tab-current' })
  await act(async () => { currentTab.props.onClick() })
  await flush()
  const currentText = rendered()
  assert.ok(currentText.includes('当前交付不可用'))
  assert.ok(currentText.includes('所引断言已更正、撤回或证据变化'))
  assert.ok(currentText.includes('旧报告保留，当前交付需重新核对'))
  assert.ok(currentText.includes('原因代码：cited_fact_changed'))
  assert.ok(currentText.includes('受影响的事实'))
  assert.deepEqual(currentReads, [], 'visiting the unavailable current tab must not read /file either')
})

test('a zero-finding ready report still renders its markdown and allows current delivery from the old /file endpoint', async () => {
  const currentReads: string[] = []
  const historyFileReads: string[] = []
  api.reports = async () => [meta({
    id: 'rp_zero', status: 'ready', findings: 0, history_available: true, delivery_available: true,
    latest: true, consistent: true, integrity: 'ok',
  })]
  api.reportHistory = async () => history({
    meta: meta({
      id: 'rp_zero', status: 'ready', findings: 0,
      counts: { findings: 0, basis: 2, clues: 1, withdrawn: 0, finding_candidates: 0, basis_eligible: 2, total: 3 },
    }),
  })
  api.reportHistoryFileText = async (id: string, path: string) => {
    historyFileReads.push(`${id}:${path}`)
    return 'HISTORY ZERO BODY'
  }
  api.reportHistoryFindings = async () => []
  api.reportHistorySnapshot = async () => ({ facts: [] })
  api.reportFileText = async (id: string) => { currentReads.push(id); return 'CURRENT ZERO BODY' }
  api.reportFindings = async () => []

  await renderReports()
  assert.ok(rendered().includes('0 个条目 · 本次没有可收录发现'))
  assert.ok(rendered().includes('下载 Markdown'))

  await openReport('rp_zero')
  await flush()
  assert.deepEqual(currentReads, [], 'the default historical view reads history files, not /file')
  assert.ok(historyFileReads.includes('rp_zero:index.md'))
  const text = rendered()
  for (const expected of [
    'HISTORY ZERO BODY',
    '本次没有可收录的发现',
    '本次评估材料：评估依据 2 条、线索 1 条、可收录发现 0 条。',
    '未发现变化',
    '没有新增未收录内容',
    '可下载',
  ]) {
    assert.ok(text.includes(expected), `expected zero-finding report text: ${expected}`)
  }
  assert.ok(!text.includes('条目读取失败'))
  const links = renderer!.root.findAllByType('a').map((node: any) => String(node.props.href))
  assert.ok(links.some((href) => href.includes('/api/reports/rp_zero/history/file?path=index.md')))
  assert.ok(links.some((href) => href.includes('/api/reports/rp_zero/file?path=index.md')), 'current delivery download uses the old /file endpoint')

  const currentTab = renderer!.root.findByProps({ 'data-testid': 'report-tab-current' })
  await act(async () => { currentTab.props.onClick() })
  await flush()
  assert.ok(currentReads.includes('rp_zero'))
  const currentText = rendered()
  assert.ok(currentText.includes('CURRENT ZERO BODY'))
  assert.ok(currentText.includes('本次没有可收录的发现'))
  assert.ok(!currentText.includes('条目读取失败'))
  assert.ok(!currentText.includes('当前交付不可用'))
})

test('a damaged delivery shows integrity diagnostics and refuses to present or open a damaged body', async () => {
  const currentReads: string[] = []
  const historyFileReads: string[] = []
  api.reports = async () => [meta({
    id: 'rp_bad', status: 'incomplete', findings: 0, history_available: false, delivery_available: false,
    latest: false, consistent: false, integrity: 'modified', reason: 'delivery_integrity',
    detail: '报告交付文件或证据副本完整性异常，不能作为完整报告提供',
  })]
  api.reportHistory = async () => history({
    meta: meta({ id: 'rp_bad', status: 'incomplete', findings: 0 }),
    status: 'incomplete',
    integrity: {
      ok: false,
      status: 'modified',
      detail: '交付副本被改动，和生成时记录的摘要不一致',
      issues: ['交付文件摘要不一致'],
      delivery: { ok: false, expected: 'aaa', actual: 'bbb', detail: '交付文件摘要与记录不一致。' },
      snapshot: { present: true, readable: true, facts: 2, basis_facts: 1 },
      checks: { present: true, ok: true, total: 3, failed_rules: [] },
      evidence: [
        { path: 'evidence/e_1.txt', state: 'modified', fact_ids: ['f_a'], detail: '副本摘要不符' },
        { path: 'evidence/e_2.txt', state: 'missing', fact_ids: [], detail: '缺失' },
      ],
      missing: ['evidence/e_3.txt'],
    },
    history: { available: false, readable: false, reason: 'delivery_integrity', detail: '交付文件或证据副本被改动/缺失，显示完整性诊断并拒绝提供损坏内容', files: [] },
    current: {
      available: false,
      deliverable: false,
      latest: false,
      consistent: false,
      state: 'incomplete',
      status: 'incomplete',
      reasons: ['delivery_integrity'],
      reason: 'delivery_integrity',
      detail: '报告交付文件或证据副本完整性异常，不能作为完整报告提供',
      affected: [],
    },
  })
  api.reportHistoryFileText = async (id: string, path: string) => { historyFileReads.push(`${id}:${path}`); return 'DAMAGED BODY' }
  api.reportHistoryFindings = async () => []
  api.reportFileText = async (id: string) => { currentReads.push(id); return 'DAMAGED CURRENT BODY' }
  api.reportFindings = async () => []

  await renderReports()
  assert.ok(rendered().includes('完整性异常'))

  await openReport('rp_bad')
  await flush()
  assert.deepEqual(historyFileReads, [], 'damaged history content must not be fetched')
  assert.deepEqual(currentReads, [], 'damaged current content must not be fetched')
  const text = rendered()
  for (const expected of [
    '完整性异常：内容变化',
    '交付副本被改动，和生成时记录的摘要不一致',
    '这份副本不能作为完整报告交付或下载',
    '完整性问题（4）',
    '交付文件：交付文件摘要与记录不一致。',
    '缺失文件：evidence/e_3.txt',
    '原件 evidence/e_1.txt：内容变化（副本摘要不符）',
    '历史正文不可读',
    '交付文件或证据副本被改动/缺失，显示完整性诊断并拒绝提供损坏内容',
    '不能当作完整报告',
  ]) {
    assert.ok(text.includes(expected), `expected damaged-report text: ${expected}`)
  }
  assert.ok(!text.includes('DAMAGED BODY'))
  const links = renderer!.root.findAllByType('a').map((node: any) => String(node.props.href))
  assert.ok(!links.some((href) => href.includes('/api/reports/rp_bad/history/file?path=index.md')), 'no raw history body link for a damaged copy')
  assert.ok(!links.some((href) => href.includes('/api/reports/rp_bad/file?path=index.md')), 'no current delivery link for a damaged copy')

  const currentTab = renderer!.root.findByProps({ 'data-testid': 'report-tab-current' })
  await act(async () => { currentTab.props.onClick() })
  await flush()
  assert.ok(rendered().includes('当前交付不可用'))
  assert.ok(rendered().includes('交付文件或证据副本完整性异常'))
  assert.deepEqual(currentReads, [])
  assert.deepEqual(historyFileReads, [])
})

test('precheck shows zero-finding assessment material and disables generation with blocked reasons and gaps', async () => {
  let precheck: ReportPrecheck = {
    reportable: 0,
    withdrawn: 1,
    cited: 0,
    running: false,
    can_generate: true,
    material: { findings: 0, basis: 2, clues: 3, withdrawn: 1, finding_candidates: 0, basis_eligible: 2, total: 6 },
    gaps: [],
    unreported: { total: 0, limit: 20, items: [] },
  }
  api.reports = async () => []
  api.reportPrecheck = async () => precheck
  api.reportPrecheckEvidence = () => api.reportPrecheck()
  await renderReports()
  let text = rendered()
  for (const expected of ['零发现评估：可以生成报告', '可收录发现', '评估依据', '线索', '材料合计', '当前有 2 条可核对的评估依据、可收录发现为 0 条']) {
    assert.ok(text.includes(expected), `expected zero-finding precheck text: ${expected}`)
  }
  const generate = () => renderer!.root.findAllByType('button').find((node: any) => node.children.includes('生成报告'))
  assert.equal(generate().props.disabled, false)
  assert.ok(!text.includes('当前材料不足以生成报告'))

  precheck = {
    reportable: 0,
    withdrawn: 0,
    cited: 0,
    running: false,
    can_generate: false,
    blocked_reason: '只有计划与线索，缺少可核对的评估材料',
    block_code: 'no_basis',
    material: { findings: 0, basis: 0, clues: 2, withdrawn: 0, finding_candidates: 0, basis_eligible: 0, total: 2 },
    gaps: [
      { fact: 'f_clue', title: '探测计划', kind: 'note', state: 'clue', code: 'clue_only', reason: '线索不能作为评估依据' },
    ],
    unreported: { total: 0, limit: 20, items: [] },
  }
  await act(async () => { for (const tick of timers.values()) tick() })
  await flush()
  text = rendered()
  for (const expected of [
    '当前材料不足以生成报告',
    '只有计划与线索，缺少可核对的评估材料',
    'no_basis',
    '探测计划',
    'clue_only',
    '线索不能作为评估依据',
    '暂无充分材料生成评估报告',
  ]) {
    assert.ok(text.includes(expected), `expected blocked precheck text: ${expected}`)
  }
  assert.equal(generate().props.disabled, true, 'generation is disabled when can_generate is false')
  assert.ok(!text.includes('零发现评估：可以生成报告'))
})

test('report fact links keep the cited claim version in hrefs and on plain left clicks', async () => {
  const opened: Array<[string, number | undefined]> = []
  api.reports = async () => [meta({
    id: 'rp_links', status: 'stale', findings: 1, history_available: true, delivery_available: false,
    latest: false, consistent: false, integrity: 'ok', reason: 'cited_fact_changed',
  })]
  api.runs = async () => []
  api.reportPrecheck = async () => ({
    running: false, reportable: 1, cited: 0, can_generate: true,
    unreported: { total: 1, limit: 20, items: [{ fact: 'f_never', title: '未收录的断言', previous: [] }] },
  })
  api.reportPrecheckEvidence = () => api.reportPrecheck()
  api.reportHistory = async () => history({
    meta: meta({ id: 'rp_links', status: 'stale', findings: 1 }),
    changes: emptyChanges({
      cited_facts: [{
        fact: 'f_cited', title: '被更正的断言', kind: 'vuln', change: 'corrected',
        old: { claim_version: 1, title: '旧标题', summary: '旧摘要', state: 'current' },
        new: { claim_version: 2, title: '新标题', summary: '新摘要', state: 'current' },
        affects_current: true, detail: '断言从 v1 更正为 v2',
      }],
      premises: [{
        fact: 'f_d', title: 'D 结论', relation: 'direct', premise_fact: 'f_premise', premise_title: '前提断言',
        premise_claim_version: 1, change: 'corrected',
        old: { claim_version: 1, summary: '旧前提' }, new: { claim_version: 2, summary: '新前提' },
        path: ['f_d@1', 'f_premise@1'], via: [], affects_current: true, detail: '直接前提已更正',
      }],
    }),
  })
  api.reportHistoryFileText = async () => 'HISTORY BODY'
  api.reportHistoryFindings = async () => [{
    fact: 'f_finding', fact_claim_version: 3, title: '报告条目', description: '描述', reproduction: '复现',
    evidence: [], merged: [{ fact: 'f_merged', fact_claim_version: 4, evidence: [] }],
  }]
  api.reportHistorySnapshot = async () => ({ facts: [] })
  api.reportFileText = async () => 'CURRENT BODY'
  api.reportFindings = async () => [{ fact: 'f_current', title: 'CURRENT FINDING', description: 'd', reproduction: 'r', evidence: [] }]

  await act(async () => {
    renderer = create(React.createElement(Reports, {
      onOpenFact: (id: string, version?: number) => opened.push([id, version]),
    }))
  })
  await flush()
  await openReport('rp_links')
  await flush()
  await flush()

  const links = () => renderer!.root.findAllByType('a')
  const hrefs = links().map((node: any) => String(node.props.href))
  for (const expected of [
    '?view=graph&fact=f_cited&claim=1',
    '?view=graph&fact=f_d&claim=1',
    '?view=graph&fact=f_premise&claim=1',
    '?view=graph&fact=f_finding&claim=3',
    '?view=graph&fact=f_merged&claim=4',
    '?view=graph&fact=f_never',
  ]) {
    assert.ok(hrefs.includes(expected), `expected fact link ${expected} in ${hrefs.join(', ')}`)
  }
  assert.ok(!hrefs.includes('?view=graph&fact=f_cited'), 'a cited old assertion must not link to the unversioned current fact')

  const click = async (href: string) => {
    const link = links().find((node: any) => String(node.props.href) === href)
    assert.ok(link, `link ${href} must be rendered`)
    let prevented = false
    await act(async () => {
      link.props.onClick({
        button: 0, metaKey: false, ctrlKey: false, shiftKey: false, altKey: false,
        preventDefault() { prevented = true },
      })
    })
    assert.equal(prevented, true, `plain left click on ${href} must be handled in-app`)
  }
  await click('?view=graph&fact=f_cited&claim=1')
  await click('?view=graph&fact=f_d&claim=1')
  await click('?view=graph&fact=f_premise&claim=1')
  await click('?view=graph&fact=f_finding&claim=3')
  await click('?view=graph&fact=f_merged&claim=4')
  await click('?view=graph&fact=f_never')

  assert.deepEqual(opened, [
    ['f_cited', 1],
    ['f_d', 1],
    ['f_premise', 1],
    ['f_finding', 3],
    ['f_merged', 4],
    ['f_never', undefined],
  ])
})
