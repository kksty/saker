import { test } from 'node:test'
import assert from 'node:assert/strict'
import {
  ReadingError, deferredJudgmentHint, deliveryBodyStateLabel, displayTriggerLabel, judgmentMode,
  materialStateLabel, nonJudgmentMaterials, parseBasedOn, readingBase, readingCategoryLabel, readingErrorText,
  readingMaterials, readingStatus, readingViewLabel, readingViews, revealReadingSession, sharedOriginalSummary,
  startReadingSession, validateJudgmentDraft,
  type ReadingMaterial, type ReadingSessionResponse,
} from '../src/lib/reading.ts'

function material(over: Partial<ReadingMaterial> = {}): ReadingMaterial {
  return {
    id: 'doc:task', category: 'task', title: '项目原文', source: 'documents/task', version: 'rev 1',
    order: 10, state: 'visible', shown_state: 'shown',
    ...over,
  }
}

function response(over: Partial<ReadingSessionResponse> = {}): ReadingSessionResponse {
  return {
    schema_version: 1,
    session: {
      schema_version: 1, id: 'rd_reading0001', reader: 'operator', created_at: '2026-12-30T10:00:00Z',
      updated_at: '2026-12-30T10:00:00Z', history_missing: false,
    },
    view: '',
    materials: [],
    deferred_judgment_count: 0,
    judgment_groups: [],
    shared_originals: [],
    saved_judgments: [],
    first_judgment_state: 'unknown',
    selections: [],
    displays: [],
    deliveries: [],
    prior_displays: 'unknown',
    blind_read: { claimed: false, state: 'not_claimed', note: '不能声称完成盲读' },
    unknowns: [],
    ...over,
  }
}

test('reading category and view labels match the two reading operations', () => {
  assert.deepEqual(readingViews.map(view => view.id), ['originals', 'judgments'])
  assert.equal(readingViews[0].label, '先看原件')
  assert.equal(readingViews[1].label, '查看已有判断')
  assert.equal(readingCategoryLabel('task'), '项目原文')
  assert.equal(readingCategoryLabel('constraints'), '内置约束')
  assert.equal(readingCategoryLabel('authorization'), '授权边界')
  assert.equal(readingCategoryLabel('intent'), '本轮意图与验收')
  assert.equal(readingCategoryLabel('original'), '选定原件与来源')
  assert.equal(readingCategoryLabel('judgment'), '已有判断')
  assert.equal(readingCategoryLabel('correction'), '账本更正')
  assert.equal(readingCategoryLabel('unknown-category'), 'unknown-category')
  assert.equal(readingViewLabel('originals'), '先看原件')
  assert.equal(readingViewLabel('judgments'), '查看已有判断')
  assert.equal(readingViewLabel(''), '尚未选择阅读操作')
})

test('originals-first view defers judgments and hints how to expand them without hiding corrections', () => {
  const originals = response({
    view: 'originals',
    deferred_judgment_count: 2,
    materials: [
      material(),
      material({ id: 'original:e1', category: 'original', order: 100, state: 'visible' }),
      material({ id: 'correction:fact:f1@v2', category: 'correction', order: 520, state: 'visible' }),
    ],
  })
  const hint = deferredJudgmentHint(originals)
  assert.match(hint ?? '', /2 条暂缓展示/)
  assert.match(hint ?? '', /查看已有判断/)
  assert.deepEqual(nonJudgmentMaterials(originals).map(m => m.category), ['task', 'original', 'correction'])
  assert.equal(deferredJudgmentHint(response({ view: 'originals', deferred_judgment_count: 0, materials: [material()] })), undefined)
  assert.equal(deferredJudgmentHint(response({ view: 'judgments', deferred_judgment_count: 2 })), undefined)
  assert.equal(deferredJudgmentHint(response({ view: '', deferred_judgment_count: 2 })), undefined)
})

test('judgment form mode is first until a saved judgment exists, and draft validation keeps revision reasons mandatory', () => {
  assert.equal(judgmentMode(response()), 'first')
  assert.equal(judgmentMode(response({ first_judgment_state: 'saved' })), 'first')
  assert.equal(judgmentMode(response({ first_judgment_state: 'saved', saved_judgments: [{ id: 'rj_1', author: 'operator', kind: 'first', text: '初判', citations: [], saved_at: '2026-12-30T10:01:00Z' }] })), 'revise')

  assert.equal(validateJudgmentDraft({ text: '  ', reason: '' }, 'first'), '判断正文不能为空')
  assert.equal(validateJudgmentDraft({ text: '初判', reason: '' }, 'first'), undefined)
  assert.equal(validateJudgmentDraft({ text: '改判', reason: ' ' }, 'revise'), '改判必须填写改判理由')
  assert.equal(validateJudgmentDraft({ text: '原判断', reason: '补充说明' }, 'revise', '原判断'), '改判正文与当前判断相同；如只是补充理由，请在新的判断正文中说明')
  assert.equal(validateJudgmentDraft({ text: '新判断', reason: '原件写明排除项' }, 'revise', '原判断'), undefined)
})

test('based_on parsing accepts separators and removes duplicates; display labels stay explicit about unknowns', () => {
  assert.deepEqual(parseBasedOn(' original:e1, judgment:f1@v1，original:e1\n原始材料 '), ['original:e1', 'judgment:f1@v1', '原始材料'])
  assert.deepEqual(parseBasedOn('   '), [])
  assert.equal(displayTriggerLabel('reveal'), '切换阅读操作时展示')
  assert.equal(displayTriggerLabel('refresh'), '刷新时展示（更正/新判断）')
  assert.equal(displayTriggerLabel('expand'), '主动展开时展示')
  assert.equal(materialStateLabel('withdrawn'), '已撤回')
  assert.equal(materialStateLabel('superseded'), '已被更正（历史）')
  assert.equal(materialStateLabel('unavailable'), '不可读（未内联）')
  assert.equal(deliveryBodyStateLabel('unknown'), '未知（不能证明正文已展示给模型）')
})

test('shared original summary lists citations once and never turns citation count into credibility', () => {
  const text = sharedOriginalSummary({
    material_id: 'original:e_shared', source: 'evidence:e_shared', version: 'sha256:x',
    cited_by: ['pt_in_a', 'pt_in_b', 'pt_in_c'], cited_facts: ['f_a', 'f_b', 'f_c'],
    citation_count: 3, citation_note: '共同原件只列一次；引用次数只表示有多少条记录引用它，不代表可信度、票数或正确性，不能按引用次数换算可信度。',
  })
  assert.match(text, /共同原件只列一次/)
  assert.match(text, /pt_in_a、pt_in_b、pt_in_c/)
  assert.match(text, /3 条引用/)
  assert.match(text, /不代表可信度或票数/)
  assert.doesNotMatch(text, /可信度很高|更可信|可信度为/)
})

test('reading error text maps domain error codes to actionable messages', () => {
  assert.equal(readingErrorText(new ReadingError(404, 'x', 'reading_session_not_found')), '阅读记录不存在或已清理；可新建一次阅读记录。')
  assert.equal(readingErrorText(new ReadingError(404, 'x', 'reading_trial_disabled')), '独立阅读试验未启用（SAKER_READING_TRIAL=0）')
  assert.equal(readingErrorText(new ReadingError(409, '已有首次判断', 'reading_judgment_exists')), '已有首次判断')
  assert.equal(readingErrorText(new ReadingError(400, '改判必须填写改判理由', 'reading_reason_required')), '改判必须填写改判理由。')
  assert.equal(readingErrorText(new Error('boom')), 'boom')
})

test('reading API uses the project path prefix and keeps method, JSON body and error codes', async () => {
  const g = globalThis as unknown as { window?: unknown; fetch?: typeof fetch }
  const oldWindow = g.window
  const oldFetch = g.fetch
  const calls: { url: string; method: string; body?: string }[] = []
  g.window = { location: { pathname: '/p/proj_a/workbench' } }
  g.fetch = (async (input: string | URL | Request, init?: RequestInit) => {
    const url = String(input)
    calls.push({ url, method: init?.method ?? 'GET', body: init?.body === undefined ? undefined : String(init.body) })
    if (url.endsWith('/api/reading/status')) {
      return new Response(JSON.stringify({ enabled: true, trial: true, operator_only: true, agent_surface: false, auto_enter: false, note: 'ok' }), { status: 200 })
    }
    if (url.endsWith('/sessions/rd_reading0001/reveal')) {
      return new Response(JSON.stringify(response({ view: 'judgments' })), { status: 200 })
    }
    if (url.endsWith('/sessions/rd_reading0001')) {
      return new Response(JSON.stringify({ error: '已有首次判断', code: 'reading_judgment_exists' }), { status: 409 })
    }
    if (url.includes('/materials?')) {
      return new Response(JSON.stringify({ requested_facts: ['f_a'], facts: ['f_a'], materials: [], judgment_groups: [], shared_originals: [], note: 'read only' }), { status: 200 })
    }
    if (url.endsWith('/api/reading/sessions') && String(init?.body ?? '').includes('in_fail')) {
      return new Response(JSON.stringify({ error: '已有首次判断', code: 'reading_judgment_exists' }), { status: 409 })
    }
    return new Response(JSON.stringify(response()), { status: 201 })
  }) as typeof fetch
  try {
    const status = await readingStatus()
    assert.equal(status.enabled, true)
    assert.equal(readingBase(), '/p/proj_a')

    await startReadingSession({ intent_id: 'in_a', view: 'originals' })
    await revealReadingSession('rd_reading0001', { view: 'judgments' })
    await readingMaterials(['f_a', 'f_b'])
    await assert.rejects(() => startReadingSession({ intent_id: 'in_fail' }), (error: unknown) => error instanceof ReadingError && error.status === 409 && error.code === 'reading_judgment_exists')

    assert.deepEqual(calls.map(call => `${call.method} ${call.url}`), [
      'GET /p/proj_a/api/reading/status',
      'POST /p/proj_a/api/reading/sessions',
      'POST /p/proj_a/api/reading/sessions/rd_reading0001/reveal',
      'GET /p/proj_a/api/reading/materials?fact=f_a&fact=f_b',
      'POST /p/proj_a/api/reading/sessions',
    ])
    assert.deepEqual(JSON.parse(calls[1].body ?? '{}'), { intent_id: 'in_a', view: 'originals' })
    assert.deepEqual(JSON.parse(calls[2].body ?? '{}'), { view: 'judgments' })
    assert.equal(calls[3].body, undefined)
  } finally {
    g.window = oldWindow
    g.fetch = oldFetch
  }
})

test('readingBase is empty outside a project path and decodes project ids safely', () => {
  const g = globalThis as unknown as { window?: unknown }
  const oldWindow = g.window
  try {
    delete g.window
    assert.equal(readingBase(), '')
    g.window = { location: { pathname: '/fleet' } }
    assert.equal(readingBase(), '')
    g.window = { location: { pathname: '/p/proj%20a/workbench' } }
    assert.equal(readingBase(), '/p/proj%20a')
  } finally {
    g.window = oldWindow
  }
})
