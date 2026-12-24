import type { ReportEvidenceIssue, ReportFindingCitation, ReportPrecheck } from './types.ts'

export const FACT_VIEW = 'graph'

export function factHref(factID: string): string {
  return `?view=${FACT_VIEW}&fact=${encodeURIComponent(factID)}`
}

export interface ReportSource {
  id: string
  claim_version: number
  title: string
  review_gap?: string
}

export function indexReportSources(snapshot: unknown): Map<string, ReportSource> {
  const facts = (snapshot as { facts?: unknown } | null)?.facts
  if (!Array.isArray(facts) && facts !== null) throw new Error('报告快照缺少事实清单')
  return new Map((facts ?? [])
    .filter((row): row is ReportSource => Boolean(
      row && typeof row.id === 'string' && Number.isSafeInteger(row.claim_version) &&
      row.claim_version > 0 && typeof row.title === 'string',
    ))
    .map(row => [row.id, row]))
}

export function reportSourceTitle(sources: ReadonlyMap<string, ReportSource> | undefined, citation: ReportFindingCitation): string | undefined {
  const source = sources?.get(citation.fact)
  return source && source.claim_version === citation.fact_claim_version ? source.title.trim() || undefined : undefined
}

export function reportSourceReviewGap(sources: ReadonlyMap<string, ReportSource> | undefined, citation: ReportFindingCitation): string | undefined {
  const source = sources?.get(citation.fact)
  if (!source || source.claim_version !== citation.fact_claim_version) return undefined
  const gap = source.review_gap?.trim()
  return gap || undefined
}

export function reportEvidenceFileName(path: string): string {
  const basename = path.split('/').filter(Boolean).at(-1) ?? path
  return basename.replace(/^e_[a-z0-9]{7}-(?=.)/, '')
}

export function withReportParam(search: string, reportID: string | null): string {
  const params = new URLSearchParams(search.startsWith('?') ? search.slice(1) : search)
  if (reportID) params.set('report', reportID)
  else params.delete('report')
  const next = params.toString()
  return next ? `?${next}` : ''
}

export interface UnreportedFactRef {
  fact: string
  title: string
  previous: { report: string; claimVersion: number }[]
}

export interface UnreportedView {
  present: boolean
  total: number
  items: UnreportedFactRef[]
  hidden: number
  limit: number
  note: string
  unreadable: string[]
  uncounted: string[]
  unknownVersionReports: string[]
}

export function unreportedView(precheck?: ReportPrecheck | null): UnreportedView {
  const raw = precheck?.unreported
  if (!raw) {
    return {
      present: false, total: 0, items: [], hidden: 0, limit: 0, note: '',
      unreadable: [], uncounted: [], unknownVersionReports: [],
    }
  }
  const items = (raw.items ?? [])
    .filter((item) => Boolean(item?.fact))
    .map((item) => ({
      fact: item.fact,
      title: item.title ?? '',
      previous: (item.previous ?? []).map((p) => ({
        report: p.report,
        claimVersion: p.claim_version ?? 0,
      })),
    }))
  const total = Math.max(raw.total ?? items.length, items.length)
  return {
    present: true,
    total,
    items,
    hidden: Math.max(0, total - items.length),
    limit: raw.limit ?? 0,
    note: raw.note ?? '',
    unreadable: (raw.unreadable ?? []).filter(Boolean),
    uncounted: (raw.uncounted ?? []).filter(Boolean),
    unknownVersionReports: (raw.unknown_version_reports ?? []).filter(Boolean),
  }
}

export type PrecheckVerdict =
  | { kind: 'loading' }
  | { kind: 'unavailable'; reason: string }
  | { kind: 'running' }
  | { kind: 'ok'; precheck: ReportPrecheck }

export function precheckVerdict(
  precheck: ReportPrecheck | undefined,
  error: string | undefined,
): PrecheckVerdict {
  if (error) return { kind: 'unavailable', reason: error }
  if (!precheck) return { kind: 'loading' }
  if (precheck.running) return { kind: 'running' }
  return { kind: 'ok', precheck }
}

export interface EvidenceProblemView {
  id: string
  uri: string
  facts: string[]
  kind: string
  label: string
}

export function evidenceProblems(precheck?: ReportPrecheck | null): EvidenceProblemView[] {
  const raw = precheck?.evidence
  if (!raw?.checked) return []
  return [...(raw.missing ?? []), ...(raw.conflicts ?? [])].map((issue: ReportEvidenceIssue) => ({
    id: issue.evidence ?? issue.uri ?? '未知证据',
    uri: issue.uri ?? '',
    facts: (issue.fact_ids ?? []).filter(Boolean),
    kind: issue.kind,
    label: evidenceIssueLabel(issue.kind),
  }))
}

function evidenceIssueLabel(kind: string): string {
  switch (kind) {
    case 'digest_mismatch':
      return '摘要不匹配（保全副本被改动）'
    case 'unreadable':
      return '原件无法读取'
    case 'no_ledger_row':
      return '账本没有这条证据'
    default:
      return '原件缺失'
  }
}
