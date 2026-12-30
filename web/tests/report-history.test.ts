import { test } from 'node:test'
import assert from 'node:assert/strict'
import { ApiError, api } from '../src/lib/api.ts'
import {
  factHref,
  factRouteParams,
  precheckBlockView,
  precheckMaterialView,
  reportActionKind,
  reportAvailability,
  reportBasisView,
  reportChangeLabel,
  reportCurrentView,
  reportIntegrityView,
  reportIsLegacy,
  reportProgressView,
  reportReasonLabel,
  reportZeroFindings,
} from '../src/lib/report-trace.ts'
import type { ReportHistory, ReportHistoryChanges, ReportMeta, ReportPrecheck } from '../src/lib/types.ts'

function meta(over: Partial<ReportMeta> = {}): ReportMeta {
  return {
    id: 'rp_1',
    status: 'ready',
    created_at: '2026-12-01T00:00:00Z',
    finished_at: '2026-12-01T00:01:00Z',
    source_digest: 'digest',
    findings: 1,
    ...over,
  }
}

function changes(over: Partial<ReportHistoryChanges> = {}): ReportHistoryChanges {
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
      snapshot: { present: true, readable: true, facts: 2, basis_facts: 2 },
      checks: { present: true, ok: true, total: 2, failed_rules: [] },
      evidence: [],
      missing: [],
    },
    history: { available: true, readable: true, files: ['index.md', 'snapshot.json'] },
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
    changes: changes(),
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

test('legacy reports keep their old delivery and action behavior', () => {
  const ready = meta({ status: 'ready' })
  assert.equal(reportIsLegacy(ready), true)
  assert.equal(reportActionKind(ready), 'download')
  assert.equal(reportActionKind(meta({ status: 'stale' })), 'checks')
  assert.equal(reportActionKind(meta({ status: 'incomplete' })), 'checks')
  assert.equal(reportActionKind(meta({ status: 'draft' })), 'none')
  const view = reportAvailability(ready)
  assert.equal(view.legacy, true)
  assert.equal(view.historyReadable, false)
  assert.equal(view.deliveryAvailable, true)
  assert.equal(reportAvailability(meta({ status: 'stale' })).deliveryAvailable, false)
})

test('new contract separates history reading from current delivery', () => {
  assert.equal(reportIsLegacy(meta({ history_available: true, delivery_available: false })), false)
  assert.equal(reportActionKind(meta({ status: 'ready', delivery_available: true, history_available: true })), 'download')
  assert.equal(reportActionKind(meta({ status: 'stale', delivery_available: false, history_available: true })), 'history')
  assert.equal(reportActionKind(meta({ status: 'incomplete', delivery_available: false, history_available: false })), 'review')
  assert.equal(reportActionKind(meta({ status: 'draft', delivery_available: false, history_available: false })), 'none')
  assert.equal(reportActionKind(meta({ status: 'ready', findings: 0, delivery_available: true, history_available: true })), 'download')
  assert.equal(reportZeroFindings(meta({ status: 'ready', findings: 0 })), true)
  assert.equal(reportZeroFindings(meta({ status: 'draft', findings: 0 })), false)
  assert.equal(reportZeroFindings(meta({ status: 'ready', findings: 1 })), false)
})

test('history and delivery availability come from the history response when present', () => {
  const report = meta({ status: 'stale', history_available: true, delivery_available: false, integrity: 'ok', reason: 'cited_fact_changed', detail: '所引事实已更正' })
  const view = reportAvailability(report, history({
    current: {
      available: false,
      deliverable: false,
      latest: false,
      consistent: false,
      state: 'stale',
      status: 'stale',
      reasons: ['cited_fact_changed'],
      reason: 'cited_fact_changed',
      detail: '报告引用的断言已更正；旧报告保留，当前交付需重新核对',
      affected: ['f_a'],
    },
  }))
  assert.equal(view.historyReadable, true)
  assert.equal(view.deliveryAvailable, false)
  assert.equal(view.current.headline, '所引断言已更正、撤回或证据变化')
  assert.equal(view.current.detail, '报告引用的断言已更正；旧报告保留，当前交付需重新核对')
  assert.deepEqual(view.current.reasons, ['cited_fact_changed'])
  assert.deepEqual(view.current.affected, ['f_a'])
  assert.equal(view.current.stateLabel, '已过时')

  const caveat = reportAvailability(meta({ status: 'ready', history_available: true, delivery_available: true }), history({
    current: {
      available: true,
      deliverable: true,
      latest: false,
      consistent: false,
      state: 'ready',
      status: 'ready',
      reasons: [],
      affected: [],
    },
  }))
  assert.equal(caveat.deliveryAvailable, true)
  assert.equal(caveat.latest, false)
  assert.equal(caveat.consistent, false)

  const unreadable = reportAvailability(meta({ status: 'stale', history_available: false, delivery_available: false }), history({
    history: { available: false, readable: false, reason: 'delivery_integrity', detail: '交付副本被改动', files: [] },
  }))
  assert.equal(unreadable.historyReadable, false)
  assert.equal(unreadable.historyReason, '交付文件或证据副本完整性异常：交付副本被改动')
})

test('a history response stays authoritative even when its embedded meta has no list flags', () => {
  const embedded = meta({ id: 'rp_x', status: 'stale', history_available: undefined, delivery_available: undefined })
  const data = history({
    meta: embedded,
    history: { available: true, readable: true, files: ['index.md'] },
    current: {
      available: false,
      deliverable: true,
      latest: false,
      consistent: false,
      state: 'ready',
      status: 'ready',
      reasons: [],
      affected: [],
    },
  })
  const view = reportAvailability(embedded, data)
  assert.equal(view.legacy, false)
  assert.equal(view.historyReadable, true)
  assert.equal(view.deliveryAvailable, true, 'the current delivery still uses history.current.deliverable')
  assert.equal(view.latest, false)
  assert.equal(view.consistent, false)
  assert.equal(reportAvailability(embedded).legacy, true, 'no history response and no flags keeps the legacy path')
})

test('integrity maps ok, damaged, missing, unverifiable, failed checks and draft apart', () => {
  const labels: Record<string, string> = {
    ok: '校验通过',
    modified: '完整性异常：内容变化',
    missing: '完整性异常：文件缺失',
    unverifiable: '无法核对完整性',
    failed_checks: '完整性异常：交付校验未通过',
    draft: '尚未完成生成',
  }
  for (const [status, label] of Object.entries(labels)) {
    const view = reportIntegrityView({ ...history(), integrity: { ...history().integrity, ok: status === 'ok', status } })
    assert.equal(view.label, label)
    assert.equal(view.ok, status === 'ok')
  }
  const unknown = reportIntegrityView(undefined, meta({ status: 'ready' }))
  assert.equal(unknown.kind, 'unknown')
  assert.equal(unknown.present, false)
  assert.equal(unknown.ok, false)
  assert.equal(reportIntegrityView(history(), meta({ integrity: 'ok' })).kind, 'ok')
  assert.equal(reportIntegrityView(undefined, meta({ integrity: 'unverifiable' })).kind, 'unverifiable')

  const damaged = history({
    integrity: {
      ok: false,
      status: 'modified',
      detail: '交付副本被改动',
      issues: ['交付摘要不一致', { code: 'evidence_drift', detail: '原件副本被改动' }],
      delivery: { ok: false, detail: '交付摘要不匹配' },
      snapshot: { present: true, readable: true, facts: 3, basis_facts: 2 },
      checks: { present: true, ok: false, total: 4, failed_rules: ['evidence_digest'] },
      evidence: [
        { path: 'evidence/e_a', state: 'modified', fact_ids: ['f_a'], detail: '摘要不符' },
        { path: 'evidence/e_b', state: 'ok' },
        { path: 'evidence/e_c', state: 'missing' },
      ],
      missing: ['evidence/e_d'],
    },
    history: { available: false, readable: false, reason: 'delivery_integrity', detail: '交付副本被改动', files: [] },
  })
  const view = reportIntegrityView(damaged)
  assert.equal(view.kind, 'modified')
  assert.equal(view.tone, 'destructive')
  assert.equal(view.detail, '交付副本被改动')
  assert.equal(view.deliveryNote, '交付摘要不匹配')
  assert.equal(view.snapshotNote, '快照事实 3 条，其中评估依据 2 条。')
  assert.equal(view.checksNote, '交付校验未通过：evidence_digest')
  assert.ok(view.issues.includes('交付摘要不一致'))
  assert.ok(view.issues.includes('evidence_drift：原件副本被改动'))
  assert.ok(view.issues.includes('缺失文件：evidence/e_d'))
  assert.ok(view.issues.includes('原件 evidence/e_a：内容变化（摘要不符）'))
  assert.ok(view.issues.includes('原件 evidence/e_c：文件缺失'))
  assert.equal(view.evidence.length, 3)
  assert.equal(view.failedRules[0], 'evidence_digest')
})

test('missing snapshot and failed checks stay visible as separate integrity diagnostics', () => {
  const view = reportIntegrityView(history({
    integrity: {
      ok: false,
      status: 'unverifiable',
      issues: [],
      delivery: { ok: true },
      snapshot: { present: false, readable: false, error: 'snapshot.json missing' },
      checks: { present: true, ok: false, total: 0, failed_rules: [], error: 'checks unreadable' },
      evidence: [],
      missing: [],
    },
  }))
  assert.equal(view.kind, 'unverifiable')
  assert.equal(view.snapshotNote, '报告快照缺失。')
  assert.equal(view.checksNote, '交付校验结果读取失败：checks unreadable')
  assert.equal(view.tone, 'warning')
})

test('basis changes keep old and new versions, corrections, withdrawals, reviews, premises and unknown separate', () => {
  const view = reportBasisView(history({
    changes: changes({
      cited_facts: [
        {
          fact: 'f_a',
          title: '管理端口暴露',
          kind: 'vuln',
          change: 'corrected',
          old: { claim_version: 1, title: '管理端口暴露', summary: '旧摘要', state: 'current' },
          new: { claim_version: 2, title: '管理端口暴露', summary: '新摘要', state: 'current' },
          affects_current: true,
          detail: '断言从 v1 更正为 v2',
        },
        {
          fact: 'f_b',
          title: '旧凭据',
          kind: 'cred',
          change: 'withdrawn',
          old: { claim_version: 1, summary: '凭据内容', state: 'current' },
          new: { claim_version: 1, state: 'withdrawn', reason: '已失效' },
          affects_current: true,
          detail: '作者撤回',
        },
        {
          fact: 'f_legacy',
          title: '旧报告引用',
          kind: 'vuln',
          change: 'missing',
          affects_current: true,
          detail: '当前记录缺失',
        },
      ],
      review_updates: [
        {
          fact: 'f_a',
          title: '管理端口暴露',
          claim_version: 2,
          change: 'added',
          old: null,
          new: { verdict: 'pass', notes: '复测成功', claim_version: 2, at: '2026-12-02T00:00:00Z', by: 'operator' },
          affects_current: false,
          detail: '新增核验附注',
        },
        {
          fact: 'f_a',
          title: '管理端口暴露',
          claim_version: 2,
          change: 'cleared',
          old: { verdict: 'pass', notes: '旧意见', claim_version: 2, at: '2026-12-01T00:00:00Z' },
          new: null,
          affects_current: false,
          detail: '附注被清除',
        },
      ],
      premises: [
        {
          fact: 'f_d',
          title: 'D 结论',
          relation: 'direct',
          premise_fact: 'f_a',
          premise_title: '管理端口暴露',
          premise_claim_version: 1,
          change: 'corrected',
          old: { claim_version: 1, summary: '当时前提', state: 'current' },
          new: { claim_version: 2, summary: '当前前提', state: 'current' },
          path: ['f_D@1', 'f_A@1'],
          via: [],
          affects_current: true,
          detail: '直接前提 A 已更正',
        },
        {
          fact: 'f_f',
          title: 'F 结论',
          relation: 'indirect',
          premise_fact: 'f_a',
          premise_title: '管理端口暴露',
          premise_claim_version: 1,
          change: 'corrected',
          path: ['f_F@1', 'f_D@1', 'f_A@1'],
          via: ['f_D'],
          affects_current: true,
          detail: '经 D 间接关联',
        },
      ],
      scope: {
        changed: true,
        affects_current: true,
        old_text: '旧范围',
        new_text: '新范围',
        old_task_revision: 2,
        new_task_revision: 3,
        detail: '任务文档已变化',
      },
      goals: [{ goal: 'g_1', change: 'added', old: null, new: { statement: '新增目标', met: false }, affects_current: true, detail: '新增目标' }],
      unknown: [
        { code: 'premises_unrecorded', detail: '旧断言没有记录显式前提', fact: 'f_old', title: '旧断言' },
        { code: 'version_unknown', detail: '缺少断言版本' },
      ],
    }),
  }))
  assert.equal(view.available, true)
  assert.equal(view.cited.length, 3)
  assert.equal(view.cited[0].badge, '已更正')
  assert.equal(view.cited[0].tone, 'warning')
  assert.match(view.cited[0].old_text ?? '', /断言 v1/)
  assert.match(view.cited[0].old_text ?? '', /旧摘要/)
  assert.match(view.cited[0].new_text ?? '', /断言 v2/)
  assert.deepEqual(view.cited[0].facts, [{ fact: 'f_a', version: 1, label: '所引事实' }])
  assert.equal(view.cited[1].badge, '已撤回')
  assert.equal(view.cited[1].tone, 'destructive')
  assert.match(view.cited[1].new_text ?? '', /已撤回/)
  assert.match(view.cited[1].new_text ?? '', /原因：已失效/)
  assert.equal(view.cited[2].old_text, '')
  assert.equal(view.cited[2].new_text, '')
  assert.equal(reportChangeLabel('original_changed'), '原件被改动')

  assert.equal(view.reviews.length, 2)
  assert.equal(view.reviews[0].badge, '新增核验附注')
  assert.equal(view.reviews[0].affects_current, false)
  assert.match(view.reviews[0].new_text, /pass（通过）/)
  assert.match(view.reviews[0].new_text, /说明：复测成功/)
  assert.equal(view.reviews[1].badge, '核验附注已清除')
  assert.equal(view.reviews[1].new_text, '')

  assert.equal(view.premises.length, 2)
  assert.equal(view.premises[0].badge, '直接前提 · 已更正')
  assert.match(view.premises[0].subtitle, /f_a@v1/)
  assert.deepEqual(view.premises[0].extra, ['关联路径：f_D@1 → f_A@1'])
  assert.deepEqual(view.premises[0].facts, [
    { fact: 'f_d', version: 1, label: '受影响的断言' },
    { fact: 'f_a', version: 1, label: '推导前提' },
  ])
  assert.equal(view.premises[1].badge, '间接关联 · 已更正')
  assert.deepEqual(view.premises[1].extra, ['关联路径：f_F@1 → f_D@1 → f_A@1', '经过：f_D'])

  assert.equal(view.scope.length, 1)
  assert.equal(view.scope[0].title, '范围 / 目标文档变化')
  assert.equal(view.scope[0].old_text, '旧范围')
  assert.equal(view.scope[0].new_text, '新范围')
  assert.ok(view.scope[0].extra.includes('任务文档修订：2 → 3'))
  assert.equal(view.goals.length, 1)
  assert.equal(view.goals[0].badge, '新增目标')
  assert.match(view.goals[0].new_text, /新增目标/)
  assert.match(view.goals[0].new_text, /未达成/)
  assert.equal(view.unknown.length, 2)
  assert.equal(view.unknown[0].badge, '推导前提未记录')
  assert.equal(view.unknown[0].facts[0].fact, 'f_old')
  assert.equal(view.unknown[1].badge, '断言版本未知')
  assert.equal(view.total, 3 + 2 + 2 + 1 + 1 + 2)
  assert.equal(view.blocking, 3 + 2 + 1 + 1 + 1)
  assert.equal(view.unknown[0].affects_current, false, 'missing premise records prevent a "consistent" claim but do not block delivery')
  assert.equal(view.unknown[1].affects_current, true)
})

test('empty change arrays are a real "no changes" answer, not a missing response', () => {
  const view = reportBasisView(history())
  assert.equal(view.available, true)
  assert.equal(view.total, 0)
  assert.equal(view.blocking, 0)
  const absent = reportBasisView(undefined)
  assert.equal(absent.available, false)
  assert.equal(absent.total, 0)
  const noScope = reportBasisView(history({ changes: { ...changes(), scope: undefined as never } }))
  assert.equal(noScope.available, true)
  assert.equal(noScope.scope.length, 0)
})

test('new progress lists unrecorded findings and materials but never treats an unrelated new intent as a new finding', () => {
  const unrelated = reportProgressView(history({
    changes: changes({
      new_intents: [
        { intent: 'in_unrelated', title: '补充说明', status: 'done', created_at: '2026-12-02T00:00:00Z', affects_current: false, detail: '与报告范围无关的新意图' },
      ],
    }),
  }))
  assert.equal(unrelated.available, true)
  assert.equal(unrelated.total, 0)
  assert.equal(unrelated.blocking, 0)
  assert.equal(unrelated.findings.length, 0)
  assert.equal(unrelated.materials.length, 0)
  assert.equal(unrelated.intents.length, 1)
  assert.equal(unrelated.intents[0].badge, '新意图 · 非新发现')
  assert.equal(unrelated.intents[0].affects_current, false)
  assert.equal(reportBasisView(history()).blocking, 0)

  const progress = reportProgressView(history({
    changes: changes({
      new_findings: [
        { fact: 'f_new', title: '后来发现的漏洞', kind: 'vuln', claim_version: 2, status: 'not_included', affects_current: true, detail: '未纳入本版' },
      ],
      new_materials: [
        { fact: 'f_basis', title: '新增评估依据', kind: 'host', claim_version: 1, role: 'basis', status: 'not_included', affects_current: false, detail: '仅作评估依据' },
        { fact: 'f_clue', title: '新增线索', kind: 'note', claim_version: 1, role: 'clue', status: 'not_included', affects_current: false, detail: '只是线索' },
      ],
    }),
  }))
  assert.equal(progress.total, 3)
  assert.equal(progress.blocking, 1)
  assert.equal(progress.findings[0].badge, '尚未收录')
  assert.equal(progress.findings[0].tone, 'warning')
  assert.equal(progress.findings[0].affects_current, true)
  assert.equal(progress.findings[0].facts[0].version, 2)
  assert.equal(progress.materials[0].badge, '评估依据 · 尚未收录')
  assert.equal(progress.materials[0].tone, 'muted')
  assert.equal(progress.materials[1].badge, '线索 · 尚未收录')
  assert.equal(reportProgressView(undefined).available, false)
  assert.equal(reportProgressView(undefined).total, 0)
})

test('precheck material views distinguish a zero-finding assessment from missing material and legacy responses', () => {
  const zero: ReportPrecheck = {
    reportable: 0,
    running: false,
    can_generate: true,
    material: { findings: 0, basis: 2, clues: 3, withdrawn: 1, finding_candidates: 0, basis_eligible: 2, total: 6 },
    gaps: [],
  }
  const zeroView = precheckMaterialView(zero)
  assert.equal(zeroView.present, true)
  assert.equal(zeroView.findings, 0)
  assert.equal(zeroView.basis, 2)
  assert.equal(zeroView.clues, 3)
  assert.equal(zeroView.withdrawn, 1)
  assert.equal(zeroView.zeroFindings, true)
  assert.equal(zeroView.noMaterial, false)
  assert.equal(precheckBlockView(zero), null)

  const blocked: ReportPrecheck = {
    reportable: 0,
    running: false,
    can_generate: false,
    blocked_reason: '只有计划与线索，缺少可核对的评估材料',
    block_code: 'no_basis',
    material: { findings: 0, basis: 0, clues: 2, withdrawn: 0, finding_candidates: 0, basis_eligible: 0, total: 2 },
    gaps: [{ fact: 'f_clue', title: '探测计划', kind: 'note', state: 'clue', code: 'clue_only', reason: '线索不能作为评估依据' }],
  }
  assert.equal(precheckMaterialView(blocked).noMaterial, true)
  assert.equal(precheckMaterialView(blocked).zeroFindings, false)
  const blockedView = precheckBlockView(blocked)
  assert.equal(blockedView?.reason, '只有计划与线索，缺少可核对的评估材料')
  assert.equal(blockedView?.code, 'no_basis')
  assert.equal(blockedView?.gaps[0].fact, 'f_clue')
  assert.equal(blockedView?.gaps[0].reason, '线索不能作为评估依据')

  const legacy: ReportPrecheck = { reportable: 3, running: false }
  assert.equal(precheckMaterialView(legacy).present, false)
  assert.equal(precheckBlockView(legacy), null)
  assert.equal(precheckBlockView(undefined), null)
})

test('current reasons translate codes to human headings without dropping detail', () => {
  assert.equal(reportReasonLabel('premises_changed'), '所引事实的显式前提已变化')
  assert.equal(reportReasonLabel('something_else'), '')
  const unknownView = reportBasisView(history({ changes: changes({ unknown: [{ code: 'source_digest_changed', detail: '缺少快照，且账本摘要已变化' }] }) }))
  assert.equal(unknownView.unknown[0].badge, '旧报告缺快照，且账本摘要已变化')
  assert.equal(unknownView.blocking, 1, 'a missing snapshot with a changed digest affects current consistency')
  const view = reportCurrentView(history({
    current: {
      available: true,
      deliverable: true,
      latest: false,
      consistent: false,
      state: 'ready',
      status: 'ready',
      reasons: [],
      reason: '',
      detail: '',
      affected: [],
    },
  }))
  assert.equal(view.headline, '当前交付可用。')
  assert.equal(view.latest, false)
  assert.equal(view.consistent, false)
})

async function withFetch(respond: (url: string) => Response, fn: () => Promise<void>): Promise<void> {
  const originalWindow = Object.getOwnPropertyDescriptor(globalThis, 'window')
  const originalFetch = globalThis.fetch
  Object.defineProperty(globalThis, 'window', { configurable: true, value: { location: { pathname: '/p/fixture/' } } })
  globalThis.fetch = async (url) => respond(String(url))
  try {
    await fn()
  } finally {
    globalThis.fetch = originalFetch
    if (originalWindow) Object.defineProperty(globalThis, 'window', originalWindow)
    else Reflect.deleteProperty(globalThis, 'window')
  }
}

test('history endpoints keep history files separate from current delivery files', async () => {
  const urls: string[] = []
  await withFetch(
    (url) => {
      urls.push(url)
      if (url.endsWith('/api/reports/rp_1/history')) return new Response(JSON.stringify(history()), { status: 200 })
      if (url.includes('/history/file?path=findings.json')) return new Response(JSON.stringify([]), { status: 200 })
      if (url.includes('/history/file?path=snapshot.json')) return new Response(JSON.stringify({ facts: [] }), { status: 200 })
      if (url.includes('/history/file?path=index.md')) return new Response('HISTORY BODY', { status: 200 })
      return new Response(JSON.stringify({ error: 'unexpected' }), { status: 500 })
    },
    async () => {
      const read = await api.reportHistory('rp_1')
      assert.equal(read.report_id, 'rp_1')
      assert.deepEqual(await api.reportHistoryFindings('rp_1'), [])
      assert.deepEqual(await api.reportHistorySnapshot('rp_1'), { facts: [] })
      assert.equal(await api.reportHistoryFileText('rp_1', 'index.md'), 'HISTORY BODY')
    },
  )
  assert.deepEqual(urls, [
    '/p/fixture/api/reports/rp_1/history',
    '/p/fixture/api/reports/rp_1/history/file?path=findings.json',
    '/p/fixture/api/reports/rp_1/history/file?path=snapshot.json',
    '/p/fixture/api/reports/rp_1/history/file?path=index.md',
  ])
  await withFetch(
    () => new Response(JSON.stringify({ error: '历史正文不可读：交付副本被改动' }), { status: 409 }),
    async () => {
      await assert.rejects(
        () => api.reportHistoryFileText('rp_1', 'index.md'),
        (e: unknown) => {
          assert.ok(e instanceof ApiError)
          assert.equal(e.status, 409)
          assert.match(e.message, /交付副本被改动/)
          return true
        },
      )
    },
  )
  await withFetch(
    () => new Response('', { status: 200 }),
    async () => {
      assert.equal(api.reportHistoryFileURL('rp_1', 'evidence/e_a.txt'), '/p/fixture/api/reports/rp_1/history/file?path=evidence%2Fe_a.txt')
      assert.equal(api.reportFileURL('rp_1', 'index.md'), '/p/fixture/api/reports/rp_1/file?path=index.md')
    },
  )
  assert.equal(factHref('f_a', 2), '?view=graph&fact=f_a&claim=2')
  assert.equal(factHref('f_a', 0), '?view=graph&fact=f_a')
  assert.deepEqual(factRouteParams('f_a', 2), { fact: 'f_a', claim: '2' })
  assert.deepEqual(factRouteParams('f_a'), { fact: 'f_a' })
  assert.deepEqual(factRouteParams('f_a', 0), { fact: 'f_a' })
  assert.deepEqual(factRouteParams('f_a', Number.NaN), { fact: 'f_a' })
})
