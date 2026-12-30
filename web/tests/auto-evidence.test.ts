import { test } from 'node:test'
import assert from 'node:assert/strict'
import { readFile } from 'node:fs/promises'
import { fileURLToPath } from 'node:url'
import {
  autoEvidenceCountRows,
  autoEvidenceCountsSummary,
  autoEvidenceDispositionLabel,
  autoEvidenceDispositionTone,
  autoEvidenceLimitLabel,
  autoEvidenceMissingMessage,
  autoEvidenceSourceLabel,
  autoEvidenceState,
} from '../src/lib/auto-evidence.ts'
import { api } from '../src/lib/api.ts'
import type { AutoEvidenceDetail, AutoEvidenceOutcome } from '../src/lib/types.ts'

const counts = { total: 6, declared: 1, auto_registered: 2, omitted_limit: 2, duplicate_digest: 1 }

test('auto evidence state separates unrecorded, disabled and enabled limits', () => {
  assert.equal(autoEvidenceState(undefined), 'unrecorded')
  assert.equal(autoEvidenceState(null), 'unrecorded')
  assert.equal(autoEvidenceState({ effective_limit: 0, limit_source: 'instance' }), 'disabled')
  assert.equal(autoEvidenceState({ effective_limit: 2, limit_source: 'project' }), 'enabled')

  assert.match(autoEvidenceLimitLabel(2, 'project'), /有效上限 2 份\/run/)
  assert.match(autoEvidenceLimitLabel(2, 'project'), /项目覆盖/)
  assert.match(autoEvidenceLimitLabel(5, 'instance'), /实例默认/)
  assert.match(autoEvidenceLimitLabel(0, 'instance'), /不自动登记/)
  assert.match(autoEvidenceLimitLabel(0, 'project'), /有效上限 0/)
  assert.match(autoEvidenceLimitLabel(undefined, 'project'), /未记录/)
  assert.equal(autoEvidenceSourceLabel('project'), '项目覆盖')
  assert.equal(autoEvidenceSourceLabel('instance'), '实例默认')
  assert.equal(autoEvidenceSourceLabel('unset'), '未设置')
  assert.equal(autoEvidenceSourceLabel(undefined), '来源未记录')
})

test('auto evidence counts list only non-zero dispositions in a fixed readable order', () => {
  assert.deepEqual(autoEvidenceCountRows(counts).map((row) => row.key), [
    'auto_registered', 'declared', 'omitted_limit', 'duplicate_digest',
  ])
  assert.deepEqual(autoEvidenceCountRows(counts).map((row) => row.count), [2, 1, 2, 1])
  assert.equal(autoEvidenceCountRows(counts, true).length, 10)
  assert.equal(autoEvidenceCountRows(undefined).length, 0)

  const text = autoEvidenceCountsSummary(counts)
  assert.match(text, /共 6 条/)
  assert.match(text, /自动登记 2/)
  assert.match(text, /显式声明 1/)
  assert.match(text, /超出上限未登记 2/)
  assert.match(text, /重复内容 1/)
  assert.doesNotMatch(text, /空文件|出错|排除目录/)
  assert.equal(autoEvidenceCountsSummary({ total: 0 }), '共 0 条')
  assert.equal(autoEvidenceCountsSummary(undefined), '共 0 条')
})

test('auto evidence dispositions map to operator labels and badge tones', () => {
  assert.equal(autoEvidenceDispositionLabel('auto_registered'), '自动登记')
  assert.equal(autoEvidenceDispositionLabel('declared'), '显式声明')
  assert.equal(autoEvidenceDispositionLabel('omitted_limit'), '超出上限未登记')
  assert.equal(autoEvidenceDispositionLabel('duplicate_digest'), '重复内容')
  assert.equal(autoEvidenceDispositionLabel('not_new'), '非本轮新增')
  assert.equal(autoEvidenceDispositionLabel('empty'), '空文件')
  assert.equal(autoEvidenceDispositionLabel('non_regular'), '非常规文件')
  assert.equal(autoEvidenceDispositionLabel('excluded_dir'), '排除目录')
  assert.equal(autoEvidenceDispositionLabel('excluded_file'), '排除文件')
  assert.equal(autoEvidenceDispositionLabel('error'), '出错')
  assert.equal(autoEvidenceDispositionLabel('unknown'), 'unknown')
  assert.equal(autoEvidenceDispositionLabel(''), '未记录处置')

  assert.equal(autoEvidenceDispositionTone('auto_registered'), 'success')
  assert.equal(autoEvidenceDispositionTone('declared'), 'info')
  assert.equal(autoEvidenceDispositionTone('omitted_limit'), 'warning')
  assert.equal(autoEvidenceDispositionTone('error'), 'danger')
  assert.equal(autoEvidenceDispositionTone('empty'), 'muted')
  assert.equal(autoEvidenceDispositionTone('unknown'), 'outline')
})

test('missing manifest messages stay honest about disabled, failed and legacy runs', () => {
  assert.equal(
    autoEvidenceMissingMessage({ error: '没有自动证据清单：本轮未启用自动登记（有效上限为 0）、清单写入失败，或它是升级前的运行' }),
    '没有自动证据清单：本轮未启用自动登记（有效上限为 0）、清单写入失败，或它是升级前的运行',
  )
  const disabled: AutoEvidenceOutcome = { effective_limit: 0, limit_source: 'instance' }
  assert.match(autoEvidenceMissingMessage(null, disabled), /有效上限为 0/)
  assert.equal(
    autoEvidenceMissingMessage({ error: '  ' }, { effective_limit: 2, limit_source: 'project', manifest_error: '磁盘已满' }),
    '自动证据清单写入失败：磁盘已满',
  )
  assert.match(autoEvidenceMissingMessage(undefined, null), /没有自动证据清单/)
  assert.match(autoEvidenceMissingMessage({ error: '读取自动证据清单失败：损坏' }), /读取自动证据清单失败/)
})

test('auto evidence detail is fetched on demand from the project-scoped run endpoint', async () => {
  const originalWindow = Object.getOwnPropertyDescriptor(globalThis, 'window')
  const originalFetch = globalThis.fetch
  let call: { url: string; method: string } | undefined
  Object.defineProperty(globalThis, 'window', { configurable: true, value: { location: { pathname: '/p/fixture/' } } })
  const detail: AutoEvidenceDetail = {
    run_id: 'r_one',
    intent_id: 'in_one',
    manifest: 'runs/r_one.auto-evidence.jsonl',
    header: {
      kind: 'header', run: 'r_one', intent: 'in_one', effective_limit: 2, limit_source: 'project',
      at: '2026-12-30T12:00:00Z', total: 2,
      counts: { total: 2, auto_registered: 1, omitted_limit: 1 },
    },
    counts: { total: 2, auto_registered: 1, omitted_limit: 1 },
    total: 2,
    entries: [
      { kind: 'entry', path: 'a.txt', disposition: 'auto_registered', evidence_id: 'ev_1', size: 12 },
      { kind: 'entry', path: 'b.txt', disposition: 'omitted_limit' },
    ],
  }
  globalThis.fetch = async (url, init) => {
    call = { url: String(url), method: init?.method ?? 'GET' }
    return new Response(JSON.stringify(detail))
  }
  try {
    const result = await api.autoEvidence('r_one')
    assert.deepEqual(call, { url: '/p/fixture/api/runs/r_one/auto-evidence', method: 'GET' })
    assert.equal(result.header.effective_limit, 2)
    assert.deepEqual(result.entries.map((entry) => entry.disposition), ['auto_registered', 'omitted_limit'])
    assert.equal(result.entries[0].evidence_id, 'ev_1')
  } finally {
    globalThis.fetch = originalFetch
    if (originalWindow) Object.defineProperty(globalThis, 'window', originalWindow)
    else Reflect.deleteProperty(globalThis, 'window')
  }
})

test('Runs renders the ingest auto-evidence summary and loads the manifest detail only on request', async () => {
  const source = await readFile(fileURLToPath(new URL('../src/views/Runs.tsx', import.meta.url)), 'utf8')
  assert.match(source, /<AutoEvidenceSection key=\{current\.id\} run=\{current\} \/>/)
  assert.ok(source.indexOf('<AutoEvidenceSection key={current.id} run={current} />') > source.indexOf('交接入账：'))
  assert.match(source, /run\.ingest\?\.auto_evidence/)
  assert.match(source, /autoEvidenceLimitLabel\(summary\.effective_limit, summary\.limit_source\)/)
  assert.match(source, /summary\.manifest_error/)
  assert.match(source, /summary\.manifest_at/)
  assert.match(source, /autoEvidenceCountsSummary\(summary\.counts\)/)
  assert.match(source, /未启用自动登记（有效上限 0）/)
  assert.match(source, /没有记录自动证据摘要/)
  assert.match(source, /尚未交接入账/)
  assert.match(source, /api\.autoEvidence\(run\.id\)/)
  assert.match(source, /autoEvidenceMissingMessage\(e\.body, summary\)/)
  assert.match(source, /function toggleDetail\(\)/)
  assert.match(source, /onClick=\{toggleDetail\}/)
  assert.match(source, /aria-expanded=\{open && detail !== undefined\}/)
  assert.match(source, /detail\.header\.effective_limit, detail\.header\.limit_source/)
  assert.match(source, /detail\.header\.since/)
  assert.match(source, /detail\.header\.at/)
  assert.match(source, /autoEvidenceCountsSummary\(detail\.counts\)/)
  assert.match(source, /role="list"[\s\S]{0,160}aria-label="自动证据逐文件处置"/)
  assert.match(source, /entry\.disposition/)
  assert.match(source, /entry\.path/)
  assert.match(source, /entry\.evidence_id/)
  assert.match(source, /不含文件正文/)
  assert.doesNotMatch(source, /api\.evidenceURL|api\.evidenceDownloadURL|api\.runMediaURL/, 'manifest detail must not load evidence bodies')
  assert.doesNotMatch(source, /fetch\([^)]*auto-evidence/, 'manifest detail must go through the api client')
})
