// The export/import receipt card and its wiring into the Projects page and the
// project shell (docs/07 §3).
//
// The card must show what the server's manifest says — package name, generated
// time, format version, counts, known-missing count and an expandable list of
// missing originals — and must not turn a 200/201 into "file saved" or "restore
// verified". After an import the receipt lives in sessionStorage, so the shell
// can show it again once the operator has landed on the imported project.
import { after, before, test } from 'node:test'
import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { join } from 'node:path'
import { fileURLToPath } from 'node:url'
import React from 'react'
import { renderToStaticMarkup } from 'react-dom/server'
import { createTestServer } from './helpers/vite.ts'
import { buildExportReceipt, buildImportReceipt } from '../src/lib/project-transfer.ts'
import { fmtTime } from '../src/lib/format.ts'
import type { ProjectExportManifest } from '../src/lib/types.ts'

const MISSING = ['in_1/gone.txt', 'cases/in_2/lost.bin']

function manifest(over: Partial<ProjectExportManifest> = {}): ProjectExportManifest {
  return {
    format: 'saker-project',
    version: 1,
    exported_at: '2026-12-16T08:00:00Z',
    source_version: 'abc1234',
    project: { id: 'p_demo', name: '演示项目', created: '2026-12-01T00:00:00Z', schema_version: 1 },
    counts: { intents: 2, facts: 3, evidence: 4, runs: 1, files: 9, bytes: 2048 },
    files: [{ path: 'project.json', size: 100, sha256: 'a'.repeat(64) }],
    missing: MISSING,
    ...over,
  }
}

const now = new Date('2026-12-16T08:01:02.000Z')
const exportReceipt = (m = manifest()) => buildExportReceipt(
  { id: 'p_demo', name: '演示项目' },
  { name: 'p_demo-20261216-080000.sakerproj', url: '/api/exports/p_demo-20261216-080000.sakerproj', size: 4096, manifest: m },
  true,
  now,
)
const importReceipt = (m = manifest()) => buildImportReceipt({
  project: {
    id: m.project.id,
    name: m.project.name,
    created: m.project.created,
    intents: m.counts.intents,
    facts: m.counts.facts,
    evidence: m.counts.evidence,
    running: 0,
    max_runs_effective: 3,
  },
  manifest: m,
}, now)

let server: Awaited<ReturnType<typeof createTestServer>>
let Notice: React.ComponentType<{ receipt: ReturnType<typeof exportReceipt>; onDismiss?: () => void }>

before(async () => {
  server = await createTestServer({ root: fileURLToPath(new URL('..', import.meta.url)) })
  const module = await server.ssrLoadModule('/src/components/ProjectTransferNotice.tsx')
  Notice = module.ProjectTransferNotice
})

after(async () => {
  await server?.close()
})

// No rendered sentence may claim the restore was verified or the file saved: the
// responses do not carry that evidence.
function assertNoOverclaim(html: string) {
  assert.doesNotMatch(html, /已恢复/)
  assert.doesNotMatch(html, /已校验/)
  assert.doesNotMatch(html, /恢复成功/)
  assert.doesNotMatch(html, /已保存/)
}

test('an export with known gaps shows package info, counts and an expandable missing list', () => {
  const html = renderToStaticMarkup(React.createElement(Notice, { receipt: exportReceipt() }))
  // Package identity: name, generated time, format version.
  assert.match(html, /项目包已生成（服务端）/)
  assert.match(html, /p_demo-20261216-080000\.sakerproj/)
  assert.match(html, /导出时间/)
  assert.ok(html.includes(fmtTime('2026-12-16T08:00:00Z')), 'the package exported_at is shown')
  assert.match(html, /格式版本 1/)
  assert.match(html, /演示项目（p_demo）/)
  // Counts: intents, facts, evidence, runs, files, bytes.
  assert.match(html, /<dt[^>]*>意图<\/dt><dd[^>]*>2<\/dd>/)
  assert.match(html, /<dt[^>]*>事实<\/dt><dd[^>]*>3<\/dd>/)
  assert.match(html, /<dt[^>]*>证据<\/dt><dd[^>]*>4<\/dd>/)
  assert.match(html, /<dt[^>]*>运行<\/dt><dd[^>]*>1<\/dd>/)
  assert.match(html, /<dt[^>]*>文件<\/dt><dd[^>]*>9<\/dd>/)
  assert.match(html, /2\.0K/)
  // Known-missing count and the expandable list of paths.
  assert.match(html, /已知缺失 2/)
  assert.match(html, /清单记录了 2 个已知缺失原件/)
  assert.match(html, /<details/)
  assert.match(html, /<summary[^>]*>[\s\S]*?查看缺失原件清单（2）[\s\S]*?<\/summary>/)
  assert.match(html, /in_1\/gone\.txt/)
  assert.match(html, /cases\/in_2\/lost\.bin/)
  // The three steps are named separately.
  assert.match(html, /服务端：项目包已生成/)
  assert.match(html, /浏览器：已发起下载请求/)
  assert.match(html, /是否保存到本机由浏览器决定/)
  assert.match(html, /恢复：未核验/)
  assert.match(html, /在空临时目录导入并抽查原件/)
  assertNoOverclaim(html)
})

test('an export with no known gaps still says restore is unverified and renders no gap list', () => {
  const html = renderToStaticMarkup(React.createElement(Notice, { receipt: exportReceipt(manifest({ missing: [] })) }))
  assert.match(html, /已知缺失 0/)
  assert.match(html, /清单没有已知缺失项/)
  assert.match(html, /不等于已核验恢复/)
  assert.match(html, /恢复：未核验/)
  // No missing list is rendered for a clean manifest; no green "complete" claim.
  assert.doesNotMatch(html, /查看缺失原件清单/)
  assert.equal(html.includes('data-testid="transfer-missing-list"'), false)
  assertNoOverclaim(html)
})

test('an import receipt shows the same manifest and gaps after the redirect, without claiming a download', () => {
  const html = renderToStaticMarkup(React.createElement(Notice, { receipt: importReceipt() }))
  assert.match(html, /项目包已导入，恢复结果未核验/)
  assert.match(html, /服务端：项目包已接收并解出/)
  assert.match(html, /项目「演示项目」已创建并以暂停状态打开/)
  assert.match(html, /恢复：未核验/)
  assert.match(html, /导出时间/)
  assert.match(html, /格式版本 1/)
  assert.match(html, /已知缺失 2/)
  assert.match(html, /清单记录了 2 个已知缺失原件/)
  assert.match(html, /查看缺失原件清单（2）/)
  assert.match(html, /in_1\/gone\.txt/)
  assert.match(html, /cases\/in_2\/lost\.bin/)
  // An upload never asked the browser to download anything.
  assert.doesNotMatch(html, /已发起下载请求/)
  assert.doesNotMatch(html, /浏览器：/)
  assertNoOverclaim(html)
})

test('an import with no known gaps is still a brief receipt that says restore is unverified', () => {
  const html = renderToStaticMarkup(React.createElement(Notice, { receipt: importReceipt(manifest({ missing: [] })) }))
  assert.match(html, /项目包已导入，恢复结果未核验/)
  assert.match(html, /已知缺失 0/)
  assert.match(html, /清单没有已知缺失项/)
  assert.match(html, /恢复：未核验/)
  assert.match(html, /重开项目并抽查原件/)
  assert.doesNotMatch(html, /查看缺失原件清单/)
  assertNoOverclaim(html)
})

test('the receipt is dismissible but never auto-hides', () => {
  const withDismiss = renderToStaticMarkup(React.createElement(Notice, { receipt: importReceipt(), onDismiss: () => {} }))
  assert.match(withDismiss, /aria-label="Dismiss"/, 'an explicit dismiss control is offered')
  const noDismiss = renderToStaticMarkup(React.createElement(Notice, { receipt: importReceipt() }))
  assert.doesNotMatch(noDismiss, /aria-label="Dismiss"/, 'the export receipt on the list page is dismissed by its own button state')
})

// ---- wiring: the receipts come from the real handler responses ----

const srcRoot = fileURLToPath(new URL('../src', import.meta.url))

function bodyAfter(source: string, signature: string): string {
  const start = source.indexOf(signature)
  assert.ok(start >= 0, `missing source signature: ${signature}`)
  const rest = source.slice(start + signature.length)
  const ends = ['\n  async function ', '\n  function ', '\n  return (']
    .map((marker) => rest.indexOf(marker))
    .filter((index) => index >= 0)
  return rest.slice(0, ends.length ? Math.min(...ends) : rest.length)
}

test('Projects saves the export receipt before asking the browser to download, and keeps the download', () => {
  const source = readFileSync(join(srcRoot, 'views', 'Projects.tsx'), 'utf8')
  const body = bodyAfter(source, 'async function exportProject(p: ProjectInfo)')
  const request = body.indexOf('api.exportProject(p.id)')
  const receipt = body.indexOf('setExportReceipt(buildExportReceipt(p, res, true))')
  const download = body.indexOf('window.location.assign(api.projectExportURL(res.name))')
  assert.ok(request >= 0, 'export calls the export endpoint')
  assert.ok(receipt > request, 'the receipt is recorded from the export response')
  assert.ok(download > receipt, 'the receipt is recorded before the browser is asked to download')
  assert.match(body, /window\.location\.assign\(api\.projectExportURL\(res\.name\)\)/, 'the browser download is still triggered')
  assert.match(source, /<ProjectTransferNotice receipt=\{exportReceipt\}/, 'the export result is rendered on the Projects page')
  assert.match(body, /catch \(e\) \{\s*setTransferError\(errorText\(e\)\)/, 'a failed export surfaces the error')
})

test('Projects stores the import receipt before navigating, and a rejected import stays on the page', () => {
  const source = readFileSync(join(srcRoot, 'views', 'Projects.tsx'), 'utf8')
  const body = bodyAfter(source, 'async function importFile(file: File | undefined)')
  const request = body.indexOf('api.importProject(file)')
  const receipt = body.indexOf('const receipt = buildImportReceipt(res)')
  const save = body.indexOf('saveTransferReceipt(window.sessionStorage, receipt)')
  const goto = body.indexOf('gotoProject(res.project.id)')
  assert.ok(request >= 0, 'import calls the import endpoint')
  assert.ok(receipt > request, 'the receipt is built from the import response')
  assert.ok(save > receipt, 'the receipt is persisted under the imported project id')
  assert.ok(goto > save, 'the redirect happens only after the receipt is stored')
  // The catch path surfaces the server's reason and does not navigate.
  const catchAt = body.indexOf('catch (e)')
  assert.ok(catchAt > goto, 'the catch block follows the success path')
  const caught = body.slice(catchAt)
  assert.match(caught, /setTransferError\(errorText\(e\)\)/)
  assert.doesNotMatch(caught, /gotoProject|window\.location/, 'a tampered/unsupported archive must not navigate')
  assert.equal(body.split('gotoProject(').length - 1, 1, 'only the success path navigates after import')
})

test('the project shell renders the stored import receipt above the page content', () => {
  const source = readFileSync(join(srcRoot, 'views', 'GraphView.tsx'), 'utf8')
  assert.match(source, /loadTransferReceipt\(window\.sessionStorage, current\)/, 'the shell reads the receipt for the open project')
  assert.match(source, /clearTransferReceipt\(window\.sessionStorage, current\)/, 'dismissing clears the stored receipt')
  assert.match(source, /transferReceipt && \(/, 'nothing is rendered when no receipt is stored')
  const noticeAt = source.indexOf('<ProjectTransferNotice receipt={transferReceipt} onDismiss={dismissTransferReceipt}')
  const providerAt = source.indexOf('<ProjectChromeContext.Provider')
  assert.ok(noticeAt >= 0, 'the shell renders ProjectTransferNotice')
  assert.ok(providerAt > noticeAt, 'the receipt sits above the page content, so any landing view shows it')
})
