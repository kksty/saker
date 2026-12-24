import { test } from 'node:test'
import assert from 'node:assert/strict'
import { readFile } from 'node:fs/promises'
import { fileURLToPath } from 'node:url'

const panel = await readFile(
  fileURLToPath(new URL('../src/components/graph/GraphNodePanel.tsx', import.meta.url)),
  'utf8',
)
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

test('a handoff version conflict refreshes the record and keeps the input', () => {
  assert.match(panel, /code === 'handoff_conflict'/)
  assert.match(panel, /const fresh = await api\.intent\(intent\.id\)/)
  assert.match(panel, /setHandoffVersion\(latest\)/)
  assert.match(panel, /说明已保留/)
  assert.match(panel, /setHandoffOpen\(true\)/)
})

test('the panel and the claim record keep the panel scale, no page reading class', () => {
  assert.doesNotMatch(panel, /saker-reading-/)
  assert.doesNotMatch(claimRecord, /saker-reading-/)
  assert.match(
    panel,
    /'saker-mono saker-break overflow-auto whitespace-pre-wrap rounded-lg border border-hairline bg-surface-2 p-2 text-\[11px\] leading-relaxed'/,
  )
  assert.match(panel, /<h3 className="min-w-0 text-\[12px\] font-semibold text-ink">\{title\}<\/h3>/)
})

test('the node panel summary wraps at words, not inside every word', () => {
  assert.match(panel, /'break-words', paragraph.structured .*'whitespace-normal'/)
  assert.doesNotMatch(panel.slice(panel.indexOf('aria-label="摘要"'), panel.indexOf('intentTextOmitted && intentText.error')), /overflow-wrap:anywhere/)
  assert.ok(!panel.includes('saker-break whitespace-pre-wrap text-[13px]'))
})

test('summary separates paragraphs and keeps lists distinct from soft-wrapped prose', async () => {
  const { summaryParagraphs } = await import('../src/lib/graph-summary.ts')
  assert.deepEqual(summaryParagraphs('  第一行\r\n  接续  \n \n\n- 甲\n- 乙  '), [
    { text: '第一行\n  接续', structured: false },
    { text: '- 甲\n- 乙', structured: true },
  ])
  assert.deepEqual(summaryParagraphs(' \n  '), [])
})
