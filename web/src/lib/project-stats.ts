import { fmtInt } from './format.ts'
import type { DelaySummary, LedgerHealth, MetricsSummary, UsageBreakdown, UsageBucket } from './types.ts'

export interface Reading {
  text: string
  exact: string
  known: boolean
  value?: number
}

export interface NamedReading {
  key: string
  reading: Reading
}

export interface LedgerRow {
  key: keyof LedgerHealth
  label: string
  hint: string
  reading: Reading
}

export interface DelayView {
  samples: number
  known: boolean
  p50: Reading
  p90: Reading
  p99: Reading
  max: Reading
  note: string
}

export interface Phase1View {
  file: string
  requests: Reading
  messagesSent: Reading
  wakes: Reading
  heartbeats: Reading
  cacheReadSum: Reading
  windowSamples: number
  byClass: NamedReading[]
  byPurpose: NamedReading[]
  wakeReasons: NamedReading[]
  cancels: NamedReading[]
  contextPercent: { p50: Reading; p90: Reading; samples: number; known: boolean }
  contextTokens: { p50: Reading; p90: Reading; known: boolean }
  firstCache: { p50: Reading; p90: Reading; known: boolean }
  promptBuilt: DelayView
  sessionObserved: DelayView
}

export interface UsageFieldView {
  runs: Reading
  calls: Reading
  input: Reading
  output: Reading
  total: Reading
  unknownRuns: Reading
  missingUsage: Reading
  missingTotals: Reading
}

export interface UsageRow {
  key: string
  label: string
  fields: UsageFieldView
}

export interface UsageSourceRow {
  key: string
  label: string
  value: string
}

export interface UsageNotes {
  unavailable: string[]
  sources: UsageSourceRow[]
  anyData: boolean
  note: string
  countNote: string
}

export const PHASE1_SCOPE_NOTE =
  '账本健康统计的是当前账本（含已撤回记录）；阶段指标 summary 读取 metrics 文件累计，不是时间窗。无样本显示 —，不按 0 计。'

export const MESSAGE_OBSERVATION_NOTE =
  '发送 = 平台拿到消息写入记录；拼入提示 = 构造出收件箱段落；观察到会话消息事件 = 平台从会话事件看到该消息。观察到会话消息事件不能证明模型已读；没有观测记录也不代表消息丢失。'

export const USAGE_COUNT_NOTE =
  '未知/缺失计数由后端仅在实际存在时给出；显示 — 表示未给出，不推定为 0。token 数大时用万/亿简写，悬停可见精确值。'

function finite(value: number | null | undefined): value is number {
  return typeof value === 'number' && Number.isFinite(value)
}

function unknownReading(): Reading {
  return { text: '—', exact: '—', known: false }
}

function trimNumber(value: number, digits: number): string {
  return value.toFixed(digits).replace(/\.0+$/, '').replace(/(\.\d*?)0+$/, '$1')
}

export function formatTokens(value: number): string {
  const abs = Math.abs(value)
  if (abs >= 1e8) return `${trimNumber(value / 1e8, 2)}亿`
  if (abs >= 1e4) return `${trimNumber(value / 1e4, 2)}万`
  return fmtInt(Math.round(value))
}

export function formatLatency(ms: number): string {
  if (ms < 1000) return `${fmtInt(ms)} ms`
  return `${trimNumber(ms / 1000, 2)} s`
}

export function countReading(value?: number | null): Reading {
  if (!finite(value)) return unknownReading()
  return { text: fmtInt(value), exact: fmtInt(value), known: true, value }
}

export function tokenReading(value?: number | null): Reading {
  if (!finite(value)) return unknownReading()
  return { text: formatTokens(value), exact: fmtInt(value), known: true, value }
}

export function percentReading(value?: number | null): Reading {
  if (!finite(value)) return unknownReading()
  return { text: `${fmtInt(value)}%`, exact: `${fmtInt(value)}%`, known: true, value }
}

export function latencyReading(value?: number | null): Reading {
  if (!finite(value)) return unknownReading()
  return { text: formatLatency(value), exact: `${fmtInt(value)} ms`, known: true, value }
}

export function delayView(delay?: DelaySummary | null): DelayView {
  const samples = finite(delay?.samples) ? delay.samples : 0
  const known = samples > 0
  const pick = (value?: number) => (known ? latencyReading(value) : unknownReading())
  return {
    samples,
    known,
    p50: pick(delay?.p50_ms),
    p90: pick(delay?.p90_ms),
    p99: pick(delay?.p99_ms),
    max: pick(delay?.max_ms),
    note: known
      ? `样本 ${fmtInt(samples)} 个；两个阶段独立计样，只有同时有发送时间与观测时间的消息才进入样本。`
      : '无样本：目前没有同时可用的发送与观测时间。显示 —，不是 0 ms。',
  }
}

export function ledgerRows(ledger?: LedgerHealth | null): LedgerRow[] {
  return [
    { key: 'records', label: '账本记录', hint: '当前账本记录，含已撤回', reading: countReading(ledger?.records) },
    { key: 'long_titles', label: '超长标题', hint: '标题超过 40 字的记录数（host/service 只计地址原值后的描述）；只计数，不改写原文', reading: countReading(ledger?.long_titles) },
    { key: 'long_summaries', label: '超长摘要', hint: '摘要超过 400 字的记录数；只计数，不改写原文', reading: countReading(ledger?.long_summaries) },
    { key: 'evidence', label: '证据', hint: '已登记证据记录数', reading: countReading(ledger?.evidence) },
    { key: 'unreferenced_evidence', label: '未被引用证据', hint: '未被当前事实或线索引用的证据记录数', reading: countReading(ledger?.unreferenced_evidence) },
    { key: 'duplicate_evidence', label: '摘要重复登记', hint: '已知摘要值重复的额外登记数', reading: countReading(ledger?.duplicate_evidence) },
  ]
}

function namedReadings(values?: Record<string, number>): NamedReading[] {
  return Object.entries(values ?? {})
    .filter((entry): entry is [string, number] => finite(entry[1]))
    .sort((a, b) => b[1] - a[1] || a[0].localeCompare(b[0]))
    .map(([key, value]) => ({ key, reading: countReading(value) }))
}

function percentPair(p50?: number, p90?: number, samples = 0): Phase1View['contextPercent'] {
  const known = samples > 0
  return {
    p50: known ? percentReading(p50) : unknownReading(),
    p90: known ? percentReading(p90) : unknownReading(),
    samples,
    known,
  }
}

export function phase1View(summary?: MetricsSummary | null): Phase1View | undefined {
  if (!summary) return undefined
  const requests = finite(summary.requests) ? summary.requests : 0
  const hasRequests = requests > 0
  const windowSamples = finite(summary.window_samples) ? summary.window_samples : 0
  return {
    file: summary.file ?? '',
    requests: countReading(summary.requests),
    messagesSent: countReading(summary.messages_sent),
    wakes: countReading(summary.wakes),
    heartbeats: countReading(summary.heartbeats),
    cacheReadSum: tokenReading(summary.cache_read_sum),
    windowSamples,
    byClass: namedReadings(summary.by_class),
    byPurpose: namedReadings(summary.by_purpose),
    wakeReasons: namedReadings(summary.wake_reasons),
    cancels: namedReadings(summary.cancels),
    contextPercent: percentPair(summary.context_percent_p50, summary.context_percent_p90, windowSamples),
    contextTokens: {
      p50: hasRequests ? tokenReading(summary.context_p50) : unknownReading(),
      p90: hasRequests ? tokenReading(summary.context_p90) : unknownReading(),
      known: hasRequests,
    },
    firstCache: {
      p50: hasRequests ? tokenReading(summary.first_cache_p50) : unknownReading(),
      p90: hasRequests ? tokenReading(summary.first_cache_p90) : unknownReading(),
      known: hasRequests,
    },
    promptBuilt: delayView(summary.send_to_prompt_built),
    sessionObserved: delayView(summary.send_to_session_message_observed),
  }
}

function usageFields(bucket?: UsageBucket): UsageFieldView {
  return {
    runs: countReading(bucket?.runs),
    calls: countReading(bucket?.calls),
    input: tokenReading(bucket?.input),
    output: tokenReading(bucket?.output),
    total: tokenReading(bucket?.total),
    unknownRuns: countReading(bucket?.unknown_usage_runs),
    missingUsage: countReading(bucket?.missing_usage),
    missingTotals: countReading(bucket?.missing_totals),
  }
}

export function usageRows(breakdown?: UsageBreakdown | null): UsageRow[] {
  const rows: Array<{ key: string; label: string; bucket?: UsageBucket }> = [
    { key: 'commander', label: '指挥官', bucket: breakdown?.commander },
    { key: 'executor', label: '执行者（仅意图执行）', bucket: breakdown?.executor },
    { key: 'support', label: '支持运行（复核/报告等）', bucket: breakdown?.support },
    { key: 'executor_total', label: '执行者合计（含支持）', bucket: breakdown?.executor_total },
    { key: 'combined', label: '合计（指挥官 + 执行者）', bucket: breakdown?.combined },
    { key: 'judge.jev', label: '裁判 JEV', bucket: breakdown?.judge?.jev },
    { key: 'judge.llm', label: '裁判 LLM', bucket: breakdown?.judge?.llm },
    { key: 'judge.total', label: '裁判合计', bucket: breakdown?.judge?.total },
    { key: 'all', label: '全部（含裁判）', bucket: breakdown?.all },
  ]
  return rows.map((row) => ({ key: row.key, label: row.label, fields: usageFields(row.bucket) }))
}

const SOURCE_LABELS: Record<string, string> = {
  RunUsage: 'run 用量来源',
  JudgeUsage: '裁判用量来源',
  LedgerRuns: '账本运行数',
  Journals: '扫描 journal 数',
  JudgeRows: 'judge_usage 行数',
  UnreadableJournals: '不可读 journal 数',
}

function sourceValue(value: unknown): string {
  if (typeof value === 'number') return fmtInt(value)
  if (typeof value === 'boolean') return value ? '是' : '否'
  if (typeof value === 'string') return value
  return ''
}

export function usageNotes(breakdown?: UsageBreakdown | null): UsageNotes {
  const unavailable = Array.isArray(breakdown?.unavailable)
    ? breakdown.unavailable.filter((item): item is string => typeof item === 'string' && item.trim() !== '')
    : []
  const sources: UsageSourceRow[] = Object.entries(breakdown?.sources ?? {})
    .map(([key, value]) => ({ key, label: SOURCE_LABELS[key] ?? key, value: sourceValue(value) }))
    .filter((row) => row.value !== '')
  const anyData = usageRows(breakdown).some((row) => Object.values(row.fields).some((field) => field.known))
  let note = ''
  if (!breakdown) {
    note = '尚未读到用量分账；不估算、不补零，所有数值显示 —。'
  } else if (!anyData) {
    note = '后端返回了空分账：可能尚未发生模型调用，或 journal/ledger 都没有可用用量；— 表示未上报，不是 0。'
  } else if (unavailable.length > 0) {
    note = '分账中的 warning 列出未上报或缺失的部分；未上报项显示为 —，不补零。'
  }
  return { unavailable, sources, anyData, note, countNote: USAGE_COUNT_NOTE }
}
