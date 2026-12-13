import { test } from 'node:test'
import assert from 'node:assert/strict'
import { ApiError, api } from '../src/lib/api.ts'
import { indexReportSources, reportSourceReviewGap } from '../src/lib/report-trace.ts'
import type { ReportFindingCitation } from '../src/lib/types.ts'

/**
 * The report page reads the narrowed rows from the same deliverable file the
 * operator can download (`findings.json`), not from a second server-side
 * summary. After 4.1b a row is the conclusion's description, reproduction,
 * evidence files and the review record of that assertion — no report-side
 * verdict, grade, location or fixed-section fields. These pin that path, and
 * that a body withheld by the delivery gate surfaces the server's reason
 * instead of an empty list.
 */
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

test('report findings carry the narrowed row shape, including the review record', async () => {
  const row = {
    fact: 'f1',
    fact_claim_version: 3,
    title: '配置暴露',
    description: '管理端口的 actuator 环境端点暴露在公网。',
    reproduction: 'curl -s http://10.0.0.5:9000/actuator/env',
    evidence: ['evidence/e_1-actuator-env.txt'],
    review: {
      verdict: 'pass',
      notes: '在测试实例上复现成功',
      claim_version: 3,
      at: '2026-11-20T02:00:00Z',
      by: 'operator',
      verifier_run: 'vr_1',
    },
  }
  await withFetch(
    (url) => {
      assert.equal(url, '/p/fixture/api/reports/rp_1/file?path=findings.json')
      return new Response(JSON.stringify([row]), { status: 200 })
    },
    async () => {
      const rows = await api.reportFindings('rp_1')
      assert.deepEqual(rows, [row])
      assert.equal(rows[0].review?.verdict, 'pass')
      // The narrowed contract has no report-side verdict/severity/location.
      assert.equal('verdict' in rows[0], false)
      assert.equal('severity' in rows[0], false)
      assert.equal('location' in rows[0], false)
    },
  )
})

test('a withheld report body is an error, not an empty list', async () => {
  await withFetch(
    () => new Response(JSON.stringify({ error: '报告校验未通过（incomplete）' }), { status: 409 }),
    async () => {
      await assert.rejects(
        () => api.reportFindings('rp_1'),
        (e: unknown) => {
          assert.ok(e instanceof ApiError)
          assert.equal(e.status, 409)
          assert.match(e.message, /incomplete/)
          return true
        },
      )
    },
  )
})

test('report citation titles read the versioned report snapshot through the delivery gate', async () => {
  const snapshot = { facts: [{ id: 'f1', claim_version: 2, title: '报告快照中的标题' }] }
  await withFetch(
    (url) => {
      assert.equal(url, '/p/fixture/api/reports/rp_1/file?path=snapshot.json')
      return new Response(JSON.stringify(snapshot))
    },
    async () => assert.deepEqual(await api.reportSnapshot('rp_1'), snapshot),
  )
  await withFetch(
    () => new Response(JSON.stringify({ error: '报告已过期' }), { status: 409 }),
    async () => await assert.rejects(() => api.reportSnapshot('rp_1'), /报告已过期/),
  )
})

test('a missing review is explained by the frozen snapshot gap, never by the live ledger', () => {
  const sources = indexReportSources({
    facts: [
      { id: 'f_gap', claim_version: 2, title: '未交卷', review_gap: '最近一次复核尝试未交卷：没写 review.json' },
      { id: 'f_none', claim_version: 1, title: '没核验过', review_gap: '当前断言没有核验记录（未记录）' },
    ],
  })
  const citation: ReportFindingCitation = { fact: 'f_gap', fact_claim_version: 2, evidence: [] }
  assert.equal(
    reportSourceReviewGap(sources, citation),
    '最近一次复核尝试未交卷：没写 review.json',
  )
  // The gap is bound to the assertion version: a row citing an older version
  // must not borrow an explanation about a different claim.
  assert.equal(reportSourceReviewGap(sources, { ...citation, fact_claim_version: 1 }), undefined)
  // An older snapshot without the field is unknown, not an empty explanation.
  const older = indexReportSources({ facts: [{ id: 'f_old', claim_version: 1, title: '旧快照' }] })
  assert.equal(reportSourceReviewGap(older, { fact: 'f_old', fact_claim_version: 1, evidence: [] }), undefined)
})
