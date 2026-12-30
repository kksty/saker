import type {
  ReportChangeSide,
  ReportEvidenceIssue,
  ReportFindingCitation,
  ReportHistory,
  ReportMeta,
  ReportPrecheck,
  ReportReviewUpdate,
  ReviewRecord,
} from './types.ts'

export const FACT_VIEW = 'graph'

function validClaimVersion(claimVersion?: number): claimVersion is number {
  return Boolean(claimVersion && Number.isSafeInteger(claimVersion) && claimVersion > 0)
}

export function factHref(factID: string, claimVersion?: number): string {
  const base = `?view=${FACT_VIEW}&fact=${encodeURIComponent(factID)}`
  return validClaimVersion(claimVersion)
    ? `${base}&claim=${claimVersion}`
    : base
}

export function factRouteParams(factID: string, claimVersion?: number): { fact: string; claim?: string } {
  return validClaimVersion(claimVersion)
    ? { fact: factID, claim: String(claimVersion) }
    : { fact: factID }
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

export interface PrecheckGapView {
  fact: string
  title: string
  kind: string
  state: string
  code: string
  reason: string
}

export interface PrecheckBlockView {
  reason: string
  code: string
  gaps: PrecheckGapView[]
}

export function precheckBlockView(precheck?: ReportPrecheck | null): PrecheckBlockView | null {
  if (!precheck || precheck.can_generate !== false) return null
  return {
    reason: precheck.blocked_reason?.trim() || '当前材料不足以生成报告。',
    code: precheck.block_code?.trim() || '',
    gaps: (precheck.gaps ?? [])
      .filter((gap) => Boolean(gap && (gap.fact || gap.title || gap.reason || gap.code)))
      .map((gap) => ({
        fact: gap.fact ?? '',
        title: gap.title ?? '',
        kind: gap.kind ?? '',
        state: gap.state ?? '',
        code: gap.code ?? '',
        reason: gap.reason ?? '',
      })),
  }
}

export interface PrecheckMaterialView {
  present: boolean
  findings: number
  basis: number
  clues: number
  withdrawn: number
  finding_candidates: number
  basis_eligible: number
  total: number
  zeroFindings: boolean
  noMaterial: boolean
}

export function precheckMaterialView(precheck?: ReportPrecheck | null): PrecheckMaterialView {
  const raw = precheck?.material
  if (!raw) {
    return {
      present: false, findings: 0, basis: 0, clues: 0, withdrawn: 0,
      finding_candidates: 0, basis_eligible: 0, total: 0, zeroFindings: false, noMaterial: false,
    }
  }
  const count = (value: unknown) => (typeof value === 'number' && Number.isFinite(value) && value > 0 ? Math.floor(value) : 0)
  const findings = count(raw.findings)
  const basis = count(raw.basis)
  return {
    present: true,
    findings,
    basis,
    clues: count(raw.clues),
    withdrawn: count(raw.withdrawn),
    finding_candidates: count(raw.finding_candidates),
    basis_eligible: count(raw.basis_eligible),
    total: count(raw.total),
    zeroFindings: findings === 0 && basis > 0,
    noMaterial: findings === 0 && basis === 0,
  }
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

export type ReportRowAction = 'none' | 'download' | 'history' | 'review' | 'checks'

export function reportIsLegacy(report: Pick<ReportMeta, 'history_available' | 'delivery_available'> | null | undefined): boolean {
  return report?.history_available === undefined && report?.delivery_available === undefined
}

export function reportActionKind(
  report: Pick<ReportMeta, 'status' | 'history_available' | 'delivery_available'> | null | undefined,
): ReportRowAction {
  if (!report || report.status === 'draft') return 'none'
  if (reportIsLegacy(report)) return report.status === 'ready' ? 'download' : 'checks'
  if (report.delivery_available === true) return 'download'
  return report.history_available === true ? 'history' : 'review'
}

export function reportZeroFindings(report: Pick<ReportMeta, 'status' | 'findings'> | null | undefined): boolean {
  return Boolean(report && report.status !== 'draft' && report.findings === 0)
}

export type ReportIntegrityKind =
  | 'ok'
  | 'modified'
  | 'missing'
  | 'unverifiable'
  | 'failed_checks'
  | 'draft'
  | 'unknown'

export type ReportTone = 'success' | 'warning' | 'destructive' | 'muted'

export interface ReportIntegrityEvidenceView {
  path: string
  state: string
  label: string
  detail: string
  fact_ids: string[]
}

export interface ReportIntegrityView {
  present: boolean
  kind: ReportIntegrityKind
  ok: boolean
  label: string
  tone: ReportTone
  detail: string
  issues: string[]
  failedRules: string[]
  evidence: ReportIntegrityEvidenceView[]
  missing: string[]
  deliveryNote: string
  snapshotNote: string
  checksNote: string
}

export function reportIntegrityKind(status: string | null | undefined): ReportIntegrityKind {
  const raw = (status ?? '').trim().toLowerCase()
  if (!raw) return 'unknown'
  if (['ok', 'valid', 'verified', 'intact', 'passed', 'pass', 'consistent', 'available'].includes(raw)) return 'ok'
  if (['modified', 'changed', 'corrupt', 'damaged', 'mismatch', 'digest_mismatch', 'tampered', 'altered'].includes(raw)) return 'modified'
  if (['missing', 'file_missing', 'not_found', 'absent', 'gone'].includes(raw)) return 'missing'
  if (['failed_checks', 'incomplete', 'failed', 'invalid', 'checks_failed'].includes(raw)) return 'failed_checks'
  if (raw === 'draft') return 'draft'
  if (['unverifiable', 'unreadable', 'unknown', 'unchecked', 'not_checked', 'error', 'unavailable', 'no_digest'].includes(raw)) return 'unverifiable'
  return 'unknown'
}

const INTEGRITY_COPY: Record<ReportIntegrityKind, { label: string; tone: ReportTone; detail: string }> = {
  ok: { label: '校验通过', tone: 'success', detail: '交付文件、快照、校验结果与原件副本摘要一致。' },
  modified: { label: '完整性异常：内容变化', tone: 'destructive', detail: '交付副本被改动，和生成时记录的摘要不一致；不能当作完整报告。' },
  missing: { label: '完整性异常：文件缺失', tone: 'destructive', detail: '交付副本或必要文件缺失；不能当作完整报告。' },
  unverifiable: { label: '无法核对完整性', tone: 'warning', detail: '缺少可核对的摘要或文件，无法确认交付副本是否完整。' },
  failed_checks: { label: '完整性异常：交付校验未通过', tone: 'destructive', detail: '交付前的校验没有通过；不能当作完整报告。' },
  draft: { label: '尚未完成生成', tone: 'muted', detail: '报告还在生成中，尚未冻结可核对的交付文件。' },
  unknown: { label: '完整性未知', tone: 'muted', detail: '当前接口没有提供文件完整性校验结果。' },
}

export function reportIntegrityKindLabel(kind: ReportIntegrityKind): string {
  return INTEGRITY_COPY[kind].label
}

function issueText(issue: unknown): string {
  if (typeof issue === 'string') return issue.trim()
  if (!issue || typeof issue !== 'object') return ''
  const row = issue as { code?: unknown; rule?: unknown; detail?: unknown; path?: unknown; title?: unknown }
  const parts: string[] = []
  const head = [row.rule, row.code, row.path].filter((v): v is string => typeof v === 'string' && v.trim() !== '')
  if (head.length > 0) parts.push(head.join(' · '))
  if (typeof row.title === 'string' && row.title.trim()) parts.push(row.title.trim())
  if (typeof row.detail === 'string' && row.detail.trim()) parts.push(row.detail.trim())
  else if (typeof issue === 'object' && parts.length === 0) {
    try {
      const text = JSON.stringify(issue)
      if (text && text !== '{}') parts.push(text)
    } catch {
      return ''
    }
  }
  return parts.join('：')
}

function evidenceStateLabel(state: string): string {
  switch (state) {
    case 'ok':
      return '摘要校验通过'
    case 'modified':
      return '内容变化'
    case 'missing':
      return '文件缺失'
    case 'unverified':
      return '未核对'
    default:
      return state || '状态未知'
  }
}

export function reportIntegrityView(
  history?: ReportHistory | null,
  report?: Pick<ReportMeta, 'status' | 'integrity' | 'reason' | 'detail' | 'checks'> | null,
): ReportIntegrityView {
  const raw = history?.integrity
  const rawStatus = raw?.status ?? report?.integrity
  let kind: ReportIntegrityKind = reportIntegrityKind(rawStatus)
  if (kind === 'unknown' && raw && typeof raw.ok === 'boolean') kind = raw.ok ? 'ok' : 'modified'
  if (kind === 'unknown' && !rawStatus && report?.status === 'draft') kind = 'draft'
  const copy = INTEGRITY_COPY[kind]
  const evidence: ReportIntegrityEvidenceView[] = (Array.isArray(raw?.evidence) ? raw.evidence : [])
    .filter((row) => row && typeof row.path === 'string' && row.path.trim() !== '')
    .map((row) => ({
      path: row.path,
      state: row.state ?? '',
      label: evidenceStateLabel(row.state ?? ''),
      detail: row.detail ?? '',
      fact_ids: (row.fact_ids ?? []).filter(Boolean),
    }))
  const failedRules = (raw?.checks?.failed_rules ?? []).filter(Boolean)
  const missing = (raw?.missing ?? []).filter(Boolean)
  const issues = [
    ...(raw?.issues ?? []).map(issueText),
    ...missing.map((path) => `缺失文件：${path}`),
    ...failedRules.map((rule) => `未通过的校验规则：${rule}`),
    ...evidence.filter((row) => row.state !== 'ok').map((row) => `原件 ${row.path}：${row.label}${row.detail ? `（${row.detail}）` : ''}`),
  ].filter(Boolean)
  const deliveryNote = raw?.delivery
    ? raw.delivery.ok === false
      ? raw.delivery.detail || '交付文件摘要与记录不一致。'
      : raw.delivery.expected && raw.delivery.actual && raw.delivery.expected !== raw.delivery.actual
        ? '交付文件摘要与记录不一致。'
        : raw.delivery.detail || ''
    : ''
  const snapshot = raw?.snapshot
  const snapshotNote = snapshot
    ? snapshot.present === false
      ? '报告快照缺失。'
      : snapshot.readable === false
        ? `报告快照不可读${snapshot.error ? `：${snapshot.error}` : '。'}`
        : typeof snapshot.facts === 'number'
          ? `快照事实 ${snapshot.facts} 条${typeof snapshot.basis_facts === 'number' ? `，其中评估依据 ${snapshot.basis_facts} 条` : ''}。`
          : ''
    : ''
  const checks = raw?.checks
  const checksNote = checks
    ? checks.present === false
      ? '交付校验结果缺失。'
      : checks.error
        ? `交付校验结果读取失败：${checks.error}`
        : checks.ok === false
          ? `交付校验未通过${failedRules.length > 0 ? `：${failedRules.join('、')}` : '。'}`
          : typeof checks.total === 'number'
            ? `交付校验 ${checks.total} 项${checks.ok === true ? '全部通过' : ''}。`
            : ''
    : ''
  const detail = (raw?.detail || report?.detail || report?.reason || '').trim() || copy.detail
  return {
    present: Boolean(raw || report?.integrity),
    kind,
    ok: kind === 'ok',
    label: copy.label,
    tone: copy.tone,
    detail,
    issues: [...new Set(issues)],
    failedRules,
    evidence,
    missing,
    deliveryNote,
    snapshotNote,
    checksNote,
  }
}

export interface ReportCurrentView {
  deliverable: boolean
  available: boolean
  state: string
  stateLabel: string
  headline: string
  detail: string
  reasons: string[]
  affected: string[]
  latest: boolean
  consistent: boolean
}

export function reportStateLabel(state: string): string {
  switch (state) {
    case 'ready':
      return '可交付'
    case 'stale':
      return '已过时'
    case 'incomplete':
      return '校验未通过'
    case 'draft':
      return '生成中'
    default:
      return state || '状态未知'
  }
}

export function reportReasonLabel(code: string): string {
  switch (code) {
    case 'draft':
      return '报告还在生成中'
    case 'incomplete':
      return '报告校验未通过'
    case 'delivery_integrity':
      return '交付文件或证据副本完整性异常'
    case 'scope_changed':
      return '范围或目标文档已变化'
    case 'goals_changed':
      return '目标 / 验收记录已变化'
    case 'cited_fact_changed':
      return '所引断言已更正、撤回或证据变化'
    case 'original_changed':
      return '所引原件校验异常'
    case 'premises_changed':
      return '所引事实的显式前提已变化'
    case 'new_findings':
      return '有后来新增、尚未收录的相关发现'
    case 'source_digest_changed':
      return '缺少快照，且账本摘要已变化'
    default:
      return ''
  }
}

function reasonDisplay(code: string | undefined, detail: string | undefined): { headline: string; detail: string } {
  const label = reportReasonLabel((code ?? '').trim())
  const text = (detail ?? '').trim()
  if (label) return { headline: label, detail: text }
  if (text) return { headline: text, detail: '' }
  const raw = (code ?? '').trim()
  return { headline: raw, detail: '' }
}

export function reportCurrentView(
  history?: ReportHistory | null,
  report?: Pick<ReportMeta, 'status' | 'delivery_available' | 'latest' | 'consistent' | 'reason' | 'detail'> | null,
): ReportCurrentView {
  const current = history?.current
  const deliverable = current?.deliverable ?? current?.available ?? report?.delivery_available ?? (report?.status === 'ready')
  const state = current?.state || current?.status || report?.status || ''
  const reasons = (current?.reasons ?? []).filter(Boolean)
  const shown = reasonDisplay(current?.reason || report?.reason, current?.detail || report?.detail)
  const consistent = current?.consistent ?? report?.consistent ?? deliverable
  const latest = current?.latest ?? report?.latest ?? deliverable
  const fallback: Record<string, string> = {
    ready: deliverable ? '当前交付可用。' : '当前交付不可用。',
    stale: '报告写完后账本已变化，当前交付不再适用；原报告保留为历史记录。',
    incomplete: '报告校验未通过，当前交付不可用；原报告保留为历史记录。',
    draft: '报告还在生成中，尚未产出可交付的正文。',
  }
  return {
    deliverable,
    available: current?.available ?? deliverable,
    state,
    stateLabel: reportStateLabel(state),
    headline: shown.headline || fallback[state] || (deliverable
      ? (!consistent ? '当前交付可下载，但未与当前账本完全核对一致（存在未知项或缺少快照）。' : !latest ? '当前交付可下载，但不是最新交付。' : '当前交付可用。')
      : '当前交付不可用。'),
    detail: shown.detail,
    reasons,
    affected: (current?.affected ?? []).filter(Boolean),
    latest,
    consistent,
  }
}

export interface ReportAvailabilityView {
  legacy: boolean
  historyReadable: boolean
  historyListed: boolean
  deliveryAvailable: boolean
  latest: boolean
  consistent: boolean
  integrity: ReportIntegrityView
  current: ReportCurrentView
  historyReason: string
}

export function reportAvailability(
  report: Pick<ReportMeta, 'status' | 'history_available' | 'delivery_available' | 'latest' | 'consistent' | 'integrity' | 'reason' | 'detail' | 'checks'> | null | undefined,
  history?: ReportHistory | null,
): ReportAvailabilityView {
  const legacy = reportIsLegacy(report) && !history
  const current = reportCurrentView(history, report)
  const rawHistory = history?.history
  const historyListed = report?.history_available === true || rawHistory?.available === true
  const historyReadable = legacy
    ? false
    : rawHistory?.readable ?? rawHistory?.available ?? report?.history_available === true
  const deliveryAvailable = legacy
    ? report?.status === 'ready'
    : (history?.current?.deliverable ?? report?.delivery_available ?? current.deliverable)
  const historyShown = reasonDisplay(rawHistory?.reason, rawHistory?.detail)
  const historyReason = historyShown.headline
    ? `${historyShown.headline}${historyShown.detail ? `：${historyShown.detail}` : ''}`
    : ''
  return {
    legacy,
    historyReadable,
    historyListed,
    deliveryAvailable,
    latest: current.latest,
    consistent: current.consistent,
    integrity: reportIntegrityView(history, report),
    current,
    historyReason,
  }
}

export interface ReportChangeRow {
  key: string
  title: string
  subtitle: string
  badge: string
  tone: 'primary' | 'warning' | 'destructive' | 'muted'
  detail: string
  old_text: string
  new_text: string
  extra: string[]
  facts: { fact: string; version?: number; label: string }[]
  affects_current: boolean
}

function clipText(text: string, max = 160): string {
  const trimmed = text.trim()
  const runes = Array.from(trimmed)
  return runes.length <= max ? trimmed : `${runes.slice(0, max).join('')}…`
}

function sideStateLabel(state?: string): string {
  switch ((state ?? '').toLowerCase()) {
    case 'active':
    case 'current':
    case 'ok':
      return ''
    case 'withdrawn':
      return '已撤回'
    case 'corrected':
      return '已更正'
    case 'missing':
      return '记录缺失'
    case 'unverifiable':
      return '无法核对'
    default:
      return state ?? ''
  }
}

function changeSideText(side: ReportChangeSide | null | undefined): string {
  if (!side) return ''
  const parts: string[] = []
  if (typeof side.claim_version === 'number' && side.claim_version > 0) parts.push(`断言 v${side.claim_version}`)
  if (side.state) {
    const label = sideStateLabel(side.state)
    if (label) parts.push(label)
  }
  if (side.title?.trim()) parts.push(clipText(side.title, 80))
  if (side.summary?.trim()) parts.push(clipText(side.summary, 140))
  if (side.reason?.trim()) parts.push(`原因：${clipText(side.reason, 100)}`)
  return parts.join(' · ')
}

export function reportChangeLabel(change: string): string {
  switch (change) {
    case 'corrected':
      return '已更正'
    case 'withdrawn':
      return '已撤回'
    case 'missing':
      return '当前记录缺失'
    case 'evidence_changed':
      return '原件摘要变化'
    case 'original_changed':
      return '原件被改动'
    case 'original_missing':
      return '原件缺失'
    case 'original_unverifiable':
      return '原件无法核对'
    default:
      return change || '已变化'
  }
}

export function reportReviewChangeLabel(change: string): string {
  switch (change) {
    case 'added':
      return '新增核验附注'
    case 'updated':
      return '核验附注更新'
    case 'cleared':
      return '核验附注已清除'
    default:
      return change || '核验附注变化'
  }
}

export function reportUnknownLabel(code: string): string {
  switch (code) {
    case 'snapshot_missing':
      return '报告快照缺失'
    case 'snapshot_unreadable':
      return '报告快照不可读'
    case 'version_unknown':
      return '断言版本未知'
    case 'evidence_unverifiable':
      return '原件无法核对'
    case 'premises_unrecorded':
      return '推导前提未记录'
    case 'scope_unverifiable':
      return '范围无法核对'
    case 'source_digest_changed':
      return '旧报告缺快照，且账本摘要已变化'
    default:
      return code || '无法核对'
  }
}

const VERDICT_WORD: Record<string, string> = { pass: '通过', reject: '驳回', needs_evidence: '需补充证据' }

function reviewLine(review: ReviewRecord | null | undefined): string {
  if (!review) return ''
  const parts: string[] = [`${review.verdict}${VERDICT_WORD[review.verdict] ? `（${VERDICT_WORD[review.verdict]}）` : ''}`]
  if (review.claim_version && review.claim_version > 0) parts.push(`针对断言 v${review.claim_version}`)
  if (review.by) parts.push(`由 ${review.by}`)
  if (review.at) parts.push(review.at)
  if (review.notes?.trim()) parts.push(`说明：${clipText(review.notes, 140)}`)
  if (review.diagnostic?.trim()) parts.push(`平台诊断：${clipText(review.diagnostic, 100)}`)
  return parts.join(' · ')
}

function goalSideText(side: unknown): string {
  if (side == null) return ''
  if (typeof side === 'string') return clipText(side, 140)
  if (typeof side !== 'object') return String(side)
  const goal = side as Record<string, unknown>
  const parts: string[] = []
  if (typeof goal.statement === 'string' && goal.statement.trim()) parts.push(clipText(goal.statement, 90))
  if (typeof goal.met === 'boolean') parts.push(goal.met ? '已达成' : '未达成')
  if (typeof goal.closed === 'boolean' && goal.closed) parts.push('已关闭')
  if (typeof goal.note === 'string' && goal.note.trim()) parts.push(clipText(goal.note, 100))
  if (parts.length === 0) {
    try {
      return clipText(JSON.stringify(goal), 140)
    } catch {
      return ''
    }
  }
  return parts.join(' · ')
}

export function reportReviewUpdateRow(item: ReportReviewUpdate, index: number): ReportChangeRow {
  const oldText = reviewLine(item.old)
  const newText = reviewLine(item.new)
  return {
    key: `review:${item.fact}:${item.claim_version}:${item.change}:${index}`,
    title: item.title?.trim() || item.fact || '（没有标题）',
    subtitle: [item.fact, item.claim_version ? `断言 v${item.claim_version}` : ''].filter(Boolean).join(' · '),
    badge: reportReviewChangeLabel(item.change),
    tone: 'muted',
    detail: item.detail ?? '',
    old_text: oldText,
    new_text: newText,
    extra: [],
    facts: item.fact ? [{ fact: item.fact, version: item.claim_version || undefined, label: '所引事实' }] : [],
    affects_current: Boolean(item.affects_current),
  }
}

export interface ReportBasisView {
  available: boolean
  cited: ReportChangeRow[]
  reviews: ReportChangeRow[]
  premises: ReportChangeRow[]
  scope: ReportChangeRow[]
  goals: ReportChangeRow[]
  unknown: ReportChangeRow[]
  total: number
  blocking: number
}

function integrityToneForChange(change: string): 'warning' | 'destructive' {
  return ['withdrawn', 'missing', 'original_changed', 'original_missing'].includes(change) ? 'destructive' : 'warning'
}

export function reportBasisView(history?: ReportHistory | null): ReportBasisView {
  const changes = history?.changes
  if (!changes || typeof changes !== 'object') {
    return { available: false, cited: [], reviews: [], premises: [], scope: [], goals: [], unknown: [], total: 0, blocking: 0 }
  }
  const cited: ReportChangeRow[] = (Array.isArray(changes.cited_facts) ? changes.cited_facts : []).map((item, index) => {
    const oldVersion = item.old?.claim_version
    const newVersion = item.new?.claim_version
    return {
      key: `cited:${item.fact}:${item.change}:${index}`,
      title: item.title?.trim() || item.fact || '（没有标题）',
      subtitle: [item.fact, item.kind].filter(Boolean).join(' · '),
      badge: reportChangeLabel(item.change),
      tone: integrityToneForChange(item.change),
      detail: item.detail ?? '',
      old_text: changeSideText(item.old),
      new_text: changeSideText(item.new),
      extra: [],
      facts: item.fact ? [{ fact: item.fact, version: oldVersion || newVersion, label: '所引事实' }] : [],
      affects_current: Boolean(item.affects_current),
    }
  })
  const reviews: ReportChangeRow[] = (Array.isArray(changes.review_updates) ? changes.review_updates : [])
    .map((item, index) => reportReviewUpdateRow(item, index))
  const premises: ReportChangeRow[] = (Array.isArray(changes.premises) ? changes.premises : []).map((item, index) => {
    const relation = item.relation === 'indirect' ? '间接关联' : '直接前提'
    const extra: string[] = []
    if (Array.isArray(item.path) && item.path.length > 0) extra.push(`关联路径：${item.path.join(' → ')}`)
    if (Array.isArray(item.via) && item.via.length > 0) extra.push(`经过：${item.via.join('、')}`)
    const facts: ReportChangeRow['facts'] = []
    if (item.fact) facts.push({ fact: item.fact, version: item.old?.claim_version || undefined, label: '受影响的断言' })
    if (item.premise_fact) {
      facts.push({ fact: item.premise_fact, version: item.premise_claim_version || undefined, label: '推导前提' })
    }
    const premiseLabel = `${item.premise_fact || '（未知前提）'}${item.premise_claim_version ? `@v${item.premise_claim_version}` : ''}`
    return {
      key: `premise:${item.fact}:${item.premise_fact}:${relation}:${item.change}:${index}`,
      title: `${item.title?.trim() || item.fact || '（没有标题）'} 的推导前提`,
      subtitle: [premiseLabel, item.premise_title?.trim() || ''].filter(Boolean).join(' · '),
      badge: `${relation} · ${reportChangeLabel(item.change)}`,
      tone: integrityToneForChange(item.change),
      detail: item.detail ?? '',
      old_text: changeSideText(item.old),
      new_text: changeSideText(item.new),
      extra,
      facts,
      affects_current: Boolean(item.affects_current),
    }
  })
  const scope: ReportChangeRow[] = []
  if (changes.scope && (changes.scope.changed || changes.scope.affects_current)) {
    const extra: string[] = []
    if (changes.scope.old_task_revision || changes.scope.new_task_revision) {
      extra.push(`任务文档修订：${changes.scope.old_task_revision || '未知'} → ${changes.scope.new_task_revision || '未知'}`)
    }
    if (changes.scope.old_constraints_revision || changes.scope.new_constraints_revision) {
      extra.push(`内置约束修订：${changes.scope.old_constraints_revision || '未知'} → ${changes.scope.new_constraints_revision || '未知'}`)
    }
    scope.push({
      key: 'scope',
      title: '范围 / 目标文档变化',
      subtitle: '报告依据的范围说明',
      badge: '范围已变化',
      tone: 'warning',
      detail: changes.scope.detail || '报告生成后任务文档或内置约束发生变化，旧报告的范围依据不再对应当前版本。',
      old_text: changeSideText({ summary: changes.scope.old_text }),
      new_text: changeSideText({ summary: changes.scope.new_text }),
      extra,
      facts: [],
      affects_current: Boolean(changes.scope.affects_current),
    })
  }
  const goals: ReportChangeRow[] = (Array.isArray(changes.goals) ? changes.goals : []).map((item, index) => {
    const label = item.change === 'added' ? '新增目标' : item.change === 'removed' ? '目标移除' : '目标更新'
    return {
      key: `goal:${item.goal}:${item.change}:${index}`,
      title: item.goal || '目标变化',
      subtitle: '目标验收依据',
      badge: label,
      tone: 'warning',
      detail: item.detail ?? '',
      old_text: goalSideText(item.old),
      new_text: goalSideText(item.new),
      extra: [],
      facts: [],
      affects_current: Boolean(item.affects_current),
    }
  })
  const unknown: ReportChangeRow[] = (Array.isArray(changes.unknown) ? changes.unknown : []).map((item, index) => ({
    key: `unknown:${item.code}:${item.fact ?? ''}:${index}`,
    title: item.title?.trim() || item.fact || '无法核对的项目',
    subtitle: item.fact ?? '',
    badge: reportUnknownLabel(item.code),
    tone: 'warning',
    detail: item.detail ?? '',
    old_text: '',
    new_text: '',
    extra: [],
    facts: item.fact ? [{ fact: item.fact, label: '相关事实' }] : [],
    affects_current: ['snapshot_missing', 'snapshot_unreadable', 'version_unknown', 'evidence_unverifiable', 'scope_unverifiable', 'source_digest_changed'].includes(item.code),
  }))
  const all = [...cited, ...reviews, ...premises, ...scope, ...goals, ...unknown]
  return {
    available: true,
    cited,
    reviews,
    premises,
    scope,
    goals,
    unknown,
    total: all.length,
    blocking: all.filter((row) => row.affects_current).length,
  }
}

export interface ReportProgressView {
  available: boolean
  findings: ReportChangeRow[]
  materials: ReportChangeRow[]
  intents: ReportChangeRow[]
  total: number
  blocking: number
}

export function reportProgressView(history?: ReportHistory | null): ReportProgressView {
  const changes = history?.changes
  if (!changes || typeof changes !== 'object') {
    return { available: false, findings: [], materials: [], intents: [], total: 0, blocking: 0 }
  }
  const findings: ReportChangeRow[] = (Array.isArray(changes.new_findings) ? changes.new_findings : []).map((item, index) => ({
    key: `new-finding:${item.fact}:${index}`,
    title: item.title?.trim() || item.fact || '（没有标题）',
    subtitle: [item.kind, item.claim_version ? `断言 v${item.claim_version}` : ''].filter(Boolean).join(' · '),
    badge: '尚未收录',
    tone: item.affects_current === false ? 'muted' : 'warning',
    detail: item.detail ?? '',
    old_text: '',
    new_text: '',
    extra: [],
    facts: item.fact ? [{ fact: item.fact, version: item.claim_version || undefined, label: '新增发现' }] : [],
    affects_current: item.affects_current !== false,
  }))
  const materials: ReportChangeRow[] = (Array.isArray(changes.new_materials) ? changes.new_materials : []).map((item, index) => {
    const role = item.role === 'basis' ? '评估依据' : item.role === 'clue' ? '线索' : item.role || '材料'
    return {
      key: `new-material:${item.fact}:${role}:${index}`,
      title: item.title?.trim() || item.fact || '（没有标题）',
      subtitle: [item.kind, item.claim_version ? `断言 v${item.claim_version}` : ''].filter(Boolean).join(' · '),
      badge: `${role} · 尚未收录`,
      tone: 'muted',
      detail: item.detail ?? '',
      old_text: '',
      new_text: '',
      extra: [],
      facts: item.fact ? [{ fact: item.fact, version: item.claim_version || undefined, label: '新增材料' }] : [],
      affects_current: Boolean(item.affects_current),
    }
  })
  const intents: ReportChangeRow[] = (Array.isArray(changes.new_intents) ? changes.new_intents : []).map((item, index) => ({
    key: `new-intent:${item.intent}:${index}`,
    title: item.title?.trim() || item.intent || '（没有标题）',
    subtitle: [item.intent, item.status, item.created_at].filter(Boolean).join(' · '),
    badge: '新意图 · 非新发现',
    tone: 'muted',
    detail: item.detail ?? '',
    old_text: '',
    new_text: '',
    extra: [],
    facts: [],
    affects_current: Boolean(item.affects_current),
  }))
  return {
    available: true,
    findings,
    materials,
    intents,
    total: findings.length + materials.length,
    blocking: [...findings, ...materials].filter((row) => row.affects_current).length,
  }
}
