// Project export/import receipts (docs/07 §3): what the console can honestly
// say from the two responses.
//
// The export handler returning `manifest.missing` does NOT mean the browser
// saved the file, and the import handler returning 201 does NOT mean the restore
// was verified. These pure helpers keep the manifest and the three stages
// separate, and keep the known-missing list exactly as the server reported it
// (including "no known gaps", which is not "verified complete").
import { test } from 'node:test'
import assert from 'node:assert/strict'
import {
  buildExportReceipt,
  buildImportReceipt,
  clearTransferReceipt,
  loadTransferReceipt,
  manifestMissing,
  receiptStorageKey,
  saveTransferReceipt,
  transferCounts,
  transferManifestMeta,
  transferMissingSummary,
  transferStages,
  transferTitle,
  transferVersionLabel,
  type ProjectTransferReceipt,
} from '../src/lib/project-transfer.ts'
import { fmtTime } from '../src/lib/format.ts'
import type { ProjectExportManifest, ProjectExportResult, ProjectImportResult } from '../src/lib/types.ts'

function manifest(over: Partial<ProjectExportManifest> = {}): ProjectExportManifest {
  return {
    format: 'saker-project',
    version: 1,
    exported_at: '2026-12-16T08:00:00Z',
    source_version: 'abc1234',
    project: { id: 'p_demo', name: '演示项目', created: '2026-12-01T00:00:00Z', schema_version: 1 },
    counts: { intents: 2, facts: 3, evidence: 4, runs: 1, files: 9, bytes: 2048 },
    files: [
      { path: 'project.json', size: 100, sha256: 'a'.repeat(64) },
      { path: 'ledger.sqlite', size: 1948, sha256: 'b'.repeat(64) },
    ],
    missing: ['in_1/gone.txt'],
    ...over,
  }
}

function exportResult(m: ProjectExportManifest): ProjectExportResult {
  return { name: 'p_demo-20261216-080000.sakerproj', url: '/api/exports/p_demo-20261216-080000.sakerproj', size: 4096, manifest: m }
}

function importResult(m: ProjectExportManifest): ProjectImportResult {
  return {
    project: {
      id: m.project.id,
      name: m.project.name,
      created: '2026-12-01T00:00:00Z',
      intents: m.counts.intents,
      facts: m.counts.facts,
      evidence: m.counts.evidence,
      running: 0,
      max_runs_effective: 3,
    },
    manifest: m,
  }
}

function memoryStorage(): { getItem(key: string): string | null; setItem(key: string, value: string): void; removeItem(key: string): void; dump(): Record<string, string> } {
  const data = new Map<string, string>()
  return {
    getItem: (key) => data.get(key) ?? null,
    setItem: (key, value) => { data.set(key, value) },
    removeItem: (key) => { data.delete(key) },
    dump: () => Object.fromEntries(data),
  }
}

const now = new Date('2026-12-16T08:01:02.000Z')

test('the export receipt records the package name and manifest without claiming the file was saved', () => {
  const m = manifest()
  const receipt = buildExportReceipt({ id: 'p_demo', name: '演示项目' }, exportResult(m), true, now)
  assert.equal(receipt.kind, 'export')
  assert.equal(receipt.name, 'p_demo-20261216-080000.sakerproj')
  assert.equal(receipt.projectId, 'p_demo')
  assert.equal(receipt.projectName, '演示项目')
  assert.equal(receipt.downloadRequested, true)
  // The receipt clock is separate from the package's exported_at.
  assert.equal(receipt.recordedAt, '2026-12-16T08:01:02.000Z')
  assert.deepEqual(receipt.manifest.missing, ['in_1/gone.txt'])
  assert.equal(receipt.manifest.exported_at, '2026-12-16T08:00:00Z')

  const stages = transferStages(receipt)
  assert.deepEqual(stages.map((s) => s.key), ['generated', 'download', 'restore'])
  assert.match(stages[0].label, /服务端：项目包已生成/)
  assert.match(stages[1].label, /浏览器：已发起下载请求/)
  assert.match(stages[1].detail, /是否保存到本机由浏览器决定/)
  assert.match(stages[2].label, /恢复：未核验/)
  assert.equal(stages[2].state, 'unknown')
  // No step claims the restore was verified or the file saved.
  const text = stages.map((s) => `${s.label} ${s.detail}`).join('\n')
  assert.doesNotMatch(text, /已恢复|已校验|恢复成功|已保存/)
})

test('an export without a download request says so instead of implying one', () => {
  const receipt = buildExportReceipt({ id: 'p_demo', name: '演示项目' }, exportResult(manifest()), false, now)
  const stages = transferStages(receipt)
  assert.match(stages[1].label, /浏览器：未发起下载请求/)
  assert.match(stages[1].detail, /没有向浏览器发起下载/)
  assert.equal(stages[1].state, 'done')
})

test('the import receipt carries the same manifest and still says restore is unverified', () => {
  const m = manifest()
  const receipt = buildImportReceipt(importResult(m), now)
  assert.equal(receipt.kind, 'import')
  assert.equal(receipt.projectId, 'p_demo')
  assert.equal(receipt.projectName, '演示项目')
  assert.equal(receipt.name, undefined, 'an uploaded archive has no server-side file name')
  assert.deepEqual(receipt.manifest.missing, ['in_1/gone.txt'])

  assert.equal(transferTitle(receipt), '项目包已导入，恢复结果未核验')
  const stages = transferStages(receipt)
  assert.deepEqual(stages.map((s) => s.key), ['imported', 'restore'])
  assert.match(stages[0].label, /服务端：项目包已接收并解出/)
  assert.match(stages[0].detail, /暂停状态打开/)
  assert.match(stages[1].label, /恢复：未核验/)
  assert.equal(stages[1].state, 'unknown')
  const text = stages.map((s) => `${s.label} ${s.detail}`).join('\n')
  assert.doesNotMatch(text, /已恢复|已校验|恢复成功|已保存/)
})

test('the missing list is the server list, verbatim; absent or empty becomes a known-zero answer', () => {
  assert.deepEqual(manifestMissing(manifest()), ['in_1/gone.txt'])
  assert.deepEqual(manifestMissing(manifest({ missing: [] })), [])
  assert.deepEqual(manifestMissing(manifest({ missing: undefined })), [])
  // Duplicates and order come from the server; the console does not dedupe or sort.
  assert.deepEqual(manifestMissing(manifest({ missing: ['b.txt', 'a.txt', 'b.txt'] })), ['b.txt', 'a.txt', 'b.txt'])

  const withGap = transferMissingSummary(manifest())
  assert.match(withGap, /清单记录了 1 个已知缺失原件/)
  assert.match(withGap, /导出时已不在，导入无法补回/)
  const noGap = transferMissingSummary(manifest({ missing: [] }))
  assert.match(noGap, /清单没有已知缺失项/)
  assert.match(noGap, /不等于已核验恢复/)
  const absent = transferMissingSummary(manifest({ missing: undefined }))
  assert.match(absent, /清单没有已知缺失项/)
})

test('counts, version and meta rows come from the manifest, never from the receipt clock', () => {
  const receipt = buildExportReceipt({ id: 'p_demo', name: '演示项目' }, exportResult(manifest()), true, now)
  assert.deepEqual(transferCounts(receipt.manifest), [
    { label: '意图', value: '2' },
    { label: '事实', value: '3' },
    { label: '证据', value: '4' },
    { label: '运行', value: '1' },
    { label: '文件', value: '9' },
    { label: '大小', value: '2.0K' },
  ])
  assert.equal(transferVersionLabel(1), '格式版本 1')
  const meta = transferManifestMeta(receipt)
  assert.deepEqual(meta.map((row) => row.label), ['包名', '导出时间', '格式版本', '包内项目', '来源构建'])
  assert.equal(meta[0].value, 'p_demo-20261216-080000.sakerproj')
  assert.equal(meta[1].value, fmtTime('2026-12-16T08:00:00Z'), 'exported_at is formatted on the package clock')
  assert.equal(meta[1].title, '2026-12-16T08:00:00Z', 'the raw exported_at stays available for exact checking')
  assert.equal(meta[3].value, '演示项目（p_demo）')

  // An import receipt has no package file name, so it shows no 包名 row.
  const imported = transferManifestMeta(buildImportReceipt(importResult(manifest()), now))
  assert.deepEqual(imported.map((row) => row.label), ['导出时间', '格式版本', '包内项目', '来源构建'])
})

test('an import receipt survives the redirect via sessionStorage, keyed by project', () => {
  const storage = memoryStorage()
  const receipt = buildImportReceipt(importResult(manifest()), now)
  assert.equal(saveTransferReceipt(storage, receipt), true)
  assert.equal(receiptStorageKey('p_demo'), 'saker:project-transfer:p_demo')
  assert.deepEqual(Object.keys(storage.dump()), ['saker:project-transfer:p_demo'])

  const loaded = loadTransferReceipt(storage, 'p_demo')
  assert.ok(loaded, 'the receipt is readable under the imported project id')
  assert.equal(loaded.kind, 'import')
  assert.equal(loaded.projectId, 'p_demo')
  assert.equal(loaded.projectName, '演示项目')
  assert.equal(loaded.recordedAt, receipt.recordedAt)
  assert.equal(loaded.downloadRequested, false)
  assert.deepEqual(loaded.manifest.missing, ['in_1/gone.txt'])
  assert.deepEqual(loaded.manifest, receipt.manifest)

  // Another project cannot read it.
  assert.equal(loadTransferReceipt(storage, 'p_other'), null)

  clearTransferReceipt(storage, 'p_demo')
  assert.equal(loadTransferReceipt(storage, 'p_demo'), null, 'dismissing clears the stored receipt')
})

test('a malformed or foreign stored receipt is ignored instead of rendered as a manifest', () => {
  const storage = memoryStorage()
  const key = receiptStorageKey('p_demo')
  const cases: string[] = [
    'not json',
    'null',
    '[]',
    JSON.stringify({ ...buildImportReceipt(importResult(manifest()), now), kind: 'delete' }),
    JSON.stringify({ ...buildImportReceipt(importResult(manifest()), now), projectId: 'p_other' }),
    JSON.stringify({ ...buildImportReceipt(importResult(manifest()), now), manifest: { missing: 'in_1/gone.txt' } }),
    JSON.stringify({ ...buildImportReceipt(importResult(manifest()), now), manifest: { ...manifest(), counts: undefined } }),
    JSON.stringify({ ...buildImportReceipt(importResult(manifest()), now), manifest: { ...manifest(), missing: ['ok', 7] } }),
    JSON.stringify({ ...buildImportReceipt(importResult(manifest()), now), recordedAt: 42 }),
  ]
  for (const raw of cases) {
    storage.setItem(key, raw)
    assert.equal(loadTransferReceipt(storage, 'p_demo'), null, `stored payload should be ignored: ${raw.slice(0, 80)}`)
  }
})

test('restricted storage never throws out of the receipt helpers', () => {
  const denied = {
    getItem() { throw new Error('SecurityError') },
    setItem() { throw new Error('QuotaExceededError') },
    removeItem() { throw new Error('SecurityError') },
  }
  const receipt = buildImportReceipt(importResult(manifest()), now)
  // A swallowed quota error used to redirect away from the only copy of the missing list.
  assert.equal(saveTransferReceipt(denied, receipt), false)
  assert.equal(loadTransferReceipt(denied, 'p_demo'), null)
  assert.doesNotThrow(() => clearTransferReceipt(denied, 'p_demo'))
  // The receipt value itself is unaffected by storage failures.
  assert.equal(receipt.kind, 'import')
  assert.deepEqual(receipt.manifest.missing, ['in_1/gone.txt'])
})
