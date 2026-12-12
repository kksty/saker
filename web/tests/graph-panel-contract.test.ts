// The graph node panel's state vocabulary: readiness is only asked while a
// direction has mounted facts; the header and child rows speak the operator's
// words instead of graph enums; the latest run line and the collapsible
// warnings keep the panel from burying its own answer. These are source
// contracts because the panel is a React tree loaded lazily with API hooks; the
// pure rules behind the readiness rows are unit-tested in intent-detail.test.ts.
import { test } from 'node:test'
import assert from 'node:assert/strict'
import { readFile } from 'node:fs/promises'
import { fileURLToPath } from 'node:url'

const panel = await readFile(
  fileURLToPath(new URL('../src/components/graph/GraphNodePanel.tsx', import.meta.url)),
  'utf8',
)
// The claim record renders only inside the node panel, so it belongs to the
// panel's scale as much as the panel's own lines do.
const claimRecord = await readFile(
  fileURLToPath(new URL('../src/components/FactClaimDetail.tsx', import.meta.url)),
  'utf8',
)

test('readiness is only polled for a direction with mounted facts', () => {
  assert.match(panel, /showReadiness = \(intent\?\.from_fact_ids\?\.length \?\? 0\) > 0/)
  assert.match(panel, /showReadiness \? 10000 : 0/)
})

test('the header uses operator words', () => {
  assert.match(panel, /nodeTypeLabel\(node\.type, fact\?\.kind\)/)
})

test('the latest run line and the collapsible warnings are wired', () => {
  assert.match(panel, /<IntentExecutor\s+intentID=\{intent\.id\}\s+run=\{latestRun\}/)
  assert.match(panel, /<RunSummaryLine run=\{run\} onOpenRun=\{onOpenRun\} \/>/)
  assert.match(panel, /<details className="group rounded-lg border border-warning\/25/)
  assert.match(panel, /group-open:hidden/)
})

// A stale handoff version is not a generic failure: refresh the intent and the
// handoff record, keep the operator's note, and submit again only after review.
test('a handoff version conflict refreshes the record and keeps the input', () => {
  assert.match(panel, /code === 'handoff_conflict'/)
  assert.match(panel, /const fresh = await api\.intent\(intent\.id\)/)
  assert.match(panel, /setHandoffVersion\(latest\)/)
  assert.match(panel, /说明已保留/)
  assert.match(panel, /setHandoffOpen\(true\)/)
})

// The inspector is one narrow column with a 12px body, and the claim record
// renders only inside it. The `saker-reading-*` classes are the page scale (an
// 18px title from 64rem up, 14px copy) and their rules come after the
// utilities, so they outrank whatever size a line declares: the detail block
// read at 14px while it asked for 11px. Both take the panel's own sizes.
test('the panel and the claim record keep the panel scale, no page reading class', () => {
  assert.doesNotMatch(panel, /saker-reading-/)
  assert.doesNotMatch(claimRecord, /saker-reading-/)
  assert.match(
    panel,
    /'saker-mono saker-break overflow-auto whitespace-pre-wrap rounded-lg border border-hairline bg-surface-2 p-2 text-\[11px\] leading-relaxed'/,
  )
  assert.match(panel, /<h3 className="min-w-0 text-\[12px\] font-semibold text-ink">\{title\}<\/h3>/)
})

// A direction's two declarations render only when the registrant wrote one:
// there is no placeholder line claiming "nothing changes".
test('the intent panel shows the two declarations only when declared', () => {
  assert.match(panel, /data-intent-declarations/)
  assert.match(panel, /intent && \(intent\.side_effects \|\| intent\.invariants\)/)
  assert.match(panel, /会改：/)
  assert.match(panel, /依赖不变：/)
  assert.doesNotMatch(panel, /未声明/)
})

// The fact panel prints the derived overlap window with the same wording as the
// task book, and only when the server listed something.
test('the fact panel shows the derived concurrency window', () => {
  assert.match(claimRecord, /data-fact-concurrent-intents/)
  assert.match(claimRecord, /concurrentIntentsLine\(concurrent\)/)
  assert.match(claimRecord, /concurrent\.total > 0/)
})
