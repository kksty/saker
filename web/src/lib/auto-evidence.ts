import type { AutoEvidenceCounts, AutoEvidenceOutcome } from './types.ts'

export type AutoEvidenceState = 'unrecorded' | 'disabled' | 'enabled'

export function autoEvidenceState(outcome?: AutoEvidenceOutcome | null): AutoEvidenceState {
  if (!outcome) return 'unrecorded'
  return outcome.effective_limit > 0 ? 'enabled' : 'disabled'
}

export type AutoEvidenceBadgeTone = 'success' | 'warning' | 'danger' | 'info' | 'muted' | 'outline'

interface AutoEvidenceDisposition {
  key: Exclude<keyof AutoEvidenceCounts, 'total'>
  disposition: string
  label: string
  tone: AutoEvidenceBadgeTone
}

export const AUTO_EVIDENCE_DISPOSITIONS: readonly AutoEvidenceDisposition[] = [
  { key: 'auto_registered', disposition: 'auto_registered', label: '自动登记', tone: 'success' },
  { key: 'declared', disposition: 'declared', label: '显式声明', tone: 'info' },
  { key: 'omitted_limit', disposition: 'omitted_limit', label: '超出上限未登记', tone: 'warning' },
  { key: 'duplicate_digest', disposition: 'duplicate_digest', label: '重复内容', tone: 'muted' },
  { key: 'not_new', disposition: 'not_new', label: '非本轮新增', tone: 'muted' },
  { key: 'empty', disposition: 'empty', label: '空文件', tone: 'muted' },
  { key: 'non_regular', disposition: 'non_regular', label: '非常规文件', tone: 'muted' },
  { key: 'excluded_dir', disposition: 'excluded_dir', label: '排除目录', tone: 'muted' },
  { key: 'excluded_file', disposition: 'excluded_file', label: '排除文件', tone: 'muted' },
  { key: 'error', disposition: 'error', label: '出错', tone: 'danger' },
]

const DISPOSITION_LABEL = new Map(AUTO_EVIDENCE_DISPOSITIONS.map((item) => [item.disposition, item.label]))
const DISPOSITION_TONE = new Map(AUTO_EVIDENCE_DISPOSITIONS.map((item) => [item.disposition, item.tone]))

export function autoEvidenceDispositionLabel(disposition?: string): string {
  const value = disposition?.trim() ?? ''
  if (!value) return '未记录处置'
  return DISPOSITION_LABEL.get(value) ?? value
}

export function autoEvidenceDispositionTone(disposition?: string): AutoEvidenceBadgeTone {
  return DISPOSITION_TONE.get(disposition?.trim() ?? '') ?? 'outline'
}

export interface AutoEvidenceCountRow {
  key: Exclude<keyof AutoEvidenceCounts, 'total'>
  label: string
  count: number
}

export function autoEvidenceCountRows(counts?: AutoEvidenceCounts, includeZero = false): AutoEvidenceCountRow[] {
  const rows: AutoEvidenceCountRow[] = []
  for (const item of AUTO_EVIDENCE_DISPOSITIONS) {
    const count = counts?.[item.key] ?? 0
    if (count <= 0 && !includeZero) continue
    rows.push({ key: item.key, label: item.label, count })
  }
  return rows
}

export function autoEvidenceCountsSummary(counts?: AutoEvidenceCounts): string {
  const total = counts?.total ?? autoEvidenceCountRows(counts, true).reduce((sum, row) => sum + row.count, 0)
  const parts = autoEvidenceCountRows(counts).map((row) => `${row.label} ${row.count}`)
  return parts.length ? `共 ${total} 条：${parts.join(' · ')}` : `共 ${total} 条`
}

export function autoEvidenceSourceLabel(source?: string): string {
  switch (source?.trim()) {
    case 'project':
      return '项目覆盖'
    case 'instance':
      return '实例默认'
    case 'unset':
      return '未设置'
    case '':
    case undefined:
      return '来源未记录'
    default:
      return source!.trim()
  }
}

export function autoEvidenceLimitLabel(limit?: number | null, source?: string): string {
  if (limit == null) return '有效上限未记录'
  const from = autoEvidenceSourceLabel(source)
  return limit <= 0 ? `有效上限 0（${from}）· 不自动登记` : `有效上限 ${limit} 份/run（${from}）`
}

export function autoEvidenceMissingMessage(body: unknown, outcome?: AutoEvidenceOutcome | null): string {
  if (body && typeof body === 'object' && typeof (body as { error?: unknown }).error === 'string') {
    const message = (body as { error: string }).error.trim()
    if (message) return message
  }
  if (outcome && outcome.effective_limit <= 0) {
    return '本轮未启用自动登记（有效上限为 0），没有自动证据清单。'
  }
  if (outcome?.manifest_error?.trim()) {
    return `自动证据清单写入失败：${outcome.manifest_error.trim()}`
  }
  return '没有自动证据清单：本轮未启用自动登记、清单写入失败，或它是升级前的运行。'
}
