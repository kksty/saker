import test from 'node:test'
import assert from 'node:assert/strict'
import { readFile } from 'node:fs/promises'
import { fileURLToPath } from 'node:url'
import {
  MESSAGE_OBSERVATION_NOTE,
  PHASE1_SCOPE_NOTE,
  USAGE_COUNT_NOTE,
  countReading,
  delayView,
  formatLatency,
  formatTokens,
  ledgerRows,
  phase1View,
  tokenReading,
  usageNotes,
  usageRows,
} from '../src/lib/project-stats.ts'
import type { LedgerHealth, MetricsSummary, UsageBreakdown } from '../src/lib/types.ts'

const ledger: LedgerHealth = {
  records: 12,
  long_titles: 1,
  long_summaries: 2,
  evidence: 30,
  unreferenced_evidence: 4,
  duplicate_evidence: 1,
}

const summary: MetricsSummary = {
  messages_sent: 3,
  send_to_prompt_built: { samples: 2, p50_ms: 120, p90_ms: 1500, p99_ms: 2000, max_ms: 2500 },
  send_to_session_message_observed: { samples: 0, p50_ms: 0, p90_ms: 0, p99_ms: 0, max_ms: 0 },
  file: '/tmp/project/metrics/phase1.jsonl',
  requests: 4,
  by_class: { session_first: 2, warm: 2 },
  by_purpose: { commander: 1, executor: 3 },
  cache_read_sum: 1_234_567,
  window_samples: 3,
  context_percent_p50: 40,
  context_percent_p90: 80,
  context_p50: 1200,
  context_p90: 4500,
  first_cache_p50: 100,
  first_cache_p90: 200,
  wakes: 5,
  wake_reasons: { heartbeat: 2, operator: 3 },
  heartbeats: 2,
  cancels: { round_timeout: 1, operator_pause: 2 },
}

test('large token counts stay readable while exact values remain available', () => {
  assert.equal(formatTokens(0), '0')
  assert.equal(formatTokens(1234), '1,234')
  assert.equal(formatTokens(12345), '1.23万')
  assert.equal(formatTokens(1_234_567), '123.46万')
  assert.equal(formatTokens(100_000_000), '1亿')
  assert.deepEqual(tokenReading(1_234_567), { text: '123.46万', exact: '1,234,567', known: true, value: 1_234_567 })
  assert.deepEqual(tokenReading(undefined), { text: '—', exact: '—', known: false })
  assert.deepEqual(countReading(0), { text: '0', exact: '0', known: true, value: 0 })
  assert.deepEqual(countReading(undefined), { text: '—', exact: '—', known: false })
})

test('latency samples of zero are unknown, not 0 ms', () => {
  const noSamples = delayView(summary.send_to_session_message_observed)
  assert.equal(noSamples.samples, 0)
  assert.equal(noSamples.known, false)
  for (const reading of [noSamples.p50, noSamples.p90, noSamples.p99, noSamples.max]) {
    assert.equal(reading.text, '—')
    assert.equal(reading.known, false)
  }
  assert.match(noSamples.note, /不是 0 ms/)

  const sampled = delayView(summary.send_to_prompt_built)
  assert.equal(sampled.known, true)
  assert.equal(sampled.p50.text, '120 ms')
  assert.equal(sampled.p90.text, '1.5 s')
  assert.equal(sampled.p90.exact, '1,500 ms')
  assert.equal(sampled.p99.text, '2 s')
  assert.equal(sampled.max.text, '2.5 s')
  assert.equal(formatLatency(1500), '1.5 s')
  assert.match(sampled.note, /样本 2 个/)
})

test('phase1 view exposes every summary field and keeps unsampled derivations unknown', () => {
  const view = phase1View(summary)
  assert.ok(view)
  assert.equal(view.file, summary.file)
  assert.equal(view.requests.text, '4')
  assert.equal(view.messagesSent.text, '3')
  assert.equal(view.wakes.text, '5')
  assert.equal(view.heartbeats.text, '2')
  assert.equal(view.cacheReadSum.text, '123.46万')
  assert.equal(view.windowSamples, 3)
  assert.deepEqual(view.byClass.map((entry) => entry.key), ['session_first', 'warm'])
  assert.deepEqual(view.byPurpose.map((entry) => entry.key), ['executor', 'commander'])
  assert.deepEqual(view.wakeReasons.map((entry) => entry.key), ['operator', 'heartbeat'])
  assert.deepEqual(view.cancels.map((entry) => entry.key), ['operator_pause', 'round_timeout'])
  assert.equal(view.contextPercent.p50.text, '40%')
  assert.equal(view.contextPercent.p90.text, '80%')
  assert.equal(view.contextTokens.p50.text, '1,200')
  assert.equal(view.contextTokens.p90.text, '4,500')
  assert.equal(view.firstCache.p50.text, '100')
  assert.equal(view.firstCache.p90.text, '200')
  assert.equal(view.promptBuilt.samples, 2)
  assert.equal(view.sessionObserved.samples, 0)
  assert.equal(view.sessionObserved.p50.text, '—')

  const noWindow = phase1View({ ...summary, window_samples: 0, context_percent_p50: 0, context_percent_p90: 0 })
  assert.ok(noWindow)
  assert.equal(noWindow.contextPercent.known, false)
  assert.equal(noWindow.contextPercent.p50.text, '—')
  assert.equal(noWindow.contextPercent.p90.text, '—')

  const noRequests = phase1View({
    ...summary,
    requests: 0,
    context_p50: 0,
    context_p90: 0,
    first_cache_p50: 0,
    first_cache_p90: 0,
  })
  assert.ok(noRequests)
  assert.equal(noRequests.contextTokens.known, false)
  assert.equal(noRequests.contextTokens.p50.text, '—')
  assert.equal(noRequests.firstCache.known, false)
  assert.equal(noRequests.firstCache.p50.text, '—')
  assert.equal(phase1View(undefined), undefined)
})

test('ledger health renders all six current-ledger counts without implying history rewrite', () => {
  const rows = ledgerRows(ledger)
  assert.deepEqual(rows.map((row) => row.key), [
    'records', 'long_titles', 'long_summaries', 'evidence', 'unreferenced_evidence', 'duplicate_evidence',
  ])
  assert.deepEqual(rows.map((row) => row.reading.text), ['12', '1', '2', '30', '4', '1'])
  assert.match(rows.find((row) => row.key === 'long_titles')!.hint, /40/)
  assert.match(rows.find((row) => row.key === 'long_titles')!.hint, /地址原值/)
  assert.match(rows.find((row) => row.key === 'long_summaries')!.hint, /400/)
  assert.match(rows.find((row) => row.key === 'long_summaries')!.hint, /不改写/)
})

const breakdown: UsageBreakdown = {
  commander: { runs: 2, calls: 3, input: 1000, output: 500, total: 1500, unknown_usage_runs: 1, missing_usage: 2, missing_totals: 1 },
  executor: { runs: 0, calls: 0, input: 0, output: 0, total: 0 },
  support: { runs: 1 },
  executor_total: { runs: 1, total: 700, input: 400, output: 300 },
  combined: { runs: 3, total: 2200 },
  judge: {
    jev: { calls: 2, input: 100, output: 50 },
    llm: { calls: 1, total: 80 },
    total: { calls: 3, total: 230 },
  },
  all: { runs: 3, total: 2430 },
  sources: {
    RunUsage: 'ledger run rows',
    JudgeUsage: 'runs/*.jsonl kind=judge_usage',
    LedgerRuns: 3,
    Journals: 2,
    JudgeRows: 3,
    UnreadableJournals: 1,
  },
  unavailable: ['1 个 run 没有上报 usage：token 未知'],
}

test('usage rows cover every bucket and every existing field; missing data stays unknown', () => {
  const rows = usageRows(breakdown)
  assert.deepEqual(rows.map((row) => row.key), [
    'commander', 'executor', 'support', 'executor_total', 'combined',
    'judge.jev', 'judge.llm', 'judge.total', 'all',
  ])
  const commander = rows.find((row) => row.key === 'commander')!
  assert.deepEqual(Object.keys(commander.fields), [
    'runs', 'calls', 'input', 'output', 'total', 'unknownRuns', 'missingUsage', 'missingTotals',
  ])
  assert.equal(commander.fields.runs.text, '2')
  assert.equal(commander.fields.calls.text, '3')
  assert.equal(commander.fields.input.text, '1,000')
  assert.equal(commander.fields.output.text, '500')
  assert.equal(commander.fields.total.text, '1,500')
  assert.equal(commander.fields.unknownRuns.text, '1')
  assert.equal(commander.fields.missingUsage.text, '2')
  assert.equal(commander.fields.missingTotals.text, '1')

  const support = rows.find((row) => row.key === 'support')!
  assert.equal(support.fields.runs.text, '1')
  assert.equal(support.fields.total.text, '—')
  assert.equal(support.fields.unknownRuns.text, '—', 'an absent unknown/missing counter is not shown as 0')

  const zeroKnown = rows.find((row) => row.key === 'executor')!
  assert.equal(zeroKnown.fields.total.text, '0', 'a reported known zero stays zero')
  assert.equal(zeroKnown.fields.input.text, '0')
  assert.equal(zeroKnown.fields.unknownRuns.text, '—')

  const empty = usageRows({})
  assert.equal(empty.length, 9)
  assert.ok(empty.every((row) => Object.values(row.fields).every((reading) => reading.text === '—')))
  assert.equal(usageRows(undefined).length, 9)
})

test('usage notes surface unavailable warnings, all sources, and never treat missing as zero', () => {
  const notes = usageNotes(breakdown)
  assert.equal(notes.anyData, true)
  assert.deepEqual(notes.unavailable, ['1 个 run 没有上报 usage：token 未知'])
  assert.ok(notes.sources.some((row) => row.key === 'RunUsage' && row.value === 'ledger run rows'))
  assert.ok(notes.sources.some((row) => row.key === 'LedgerRuns' && row.value === '3'))
  assert.ok(notes.sources.some((row) => row.key === 'UnreadableJournals' && row.value === '1'))
  assert.match(notes.countNote, /不推定为 0/)

  const empty = usageNotes(undefined)
  assert.equal(empty.anyData, false)
  assert.match(empty.note, /不估算、不补零/)
  const emptyObject = usageNotes({})
  assert.equal(emptyObject.anyData, false)
  assert.match(emptyObject.note, /不是 0/)
})

test('scope and message wording keep observation separate from model reading', async () => {
  assert.match(PHASE1_SCOPE_NOTE, /当前账本/)
  assert.match(PHASE1_SCOPE_NOTE, /累计/)
  assert.match(PHASE1_SCOPE_NOTE, /无样本/)
  assert.match(MESSAGE_OBSERVATION_NOTE, /发送/)
  assert.match(MESSAGE_OBSERVATION_NOTE, /拼入提示/)
  assert.match(MESSAGE_OBSERVATION_NOTE, /观察到会话消息事件/)
  assert.match(MESSAGE_OBSERVATION_NOTE, /不能证明模型已读/)
  assert.doesNotMatch(MESSAGE_OBSERVATION_NOTE, /已读率|确认已读/)
  assert.match(USAGE_COUNT_NOTE, /不推定为 0/)

  const source = await readFile(fileURLToPath(new URL('../src/views/ProjectStats.tsx', import.meta.url)), 'utf8')
  assert.match(source, /阶段指标未启用/)
  assert.match(source, /不显示阶段指标的 0 或估算值/)
  assert.match(source, /MESSAGE_OBSERVATION_NOTE/)
  assert.match(source, /PHASE1_SCOPE_NOTE/)
  assert.match(source, /usage\.data/, 'usage section does not fabricate data when the read fails')
  assert.doesNotMatch(source, /已读率|确认已读/)
})
