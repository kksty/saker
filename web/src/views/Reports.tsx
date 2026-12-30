import { errorText } from '@/lib/error-text'
import { useEffect, useRef, useState, type ReactNode } from 'react'
import { ArrowUpRight, ChevronDown, Download, FileText, History, Plus, ShieldAlert, ShieldCheck, XCircle } from 'lucide-react'
import {
  Badge,
  Button,
  Callout,
  EmptyState,
  ScrollArea,
  Sheet,
  SheetContent,
  SheetHeader,
  SheetTitle,
  SkeletonList,
  StatTile,
  StatusIndicator,
} from '@cyber/ui'
import { MiniMarkdown } from '@/components/MiniMarkdown'
import { Page, Panel } from '@/components/Page'
import { ApiError, api } from '@/lib/api'
import { fmtInt, fmtTime, statusKind, statusLabel } from '@/lib/format'
import { useLoad, usePoll, useConsoleLocation } from '@/lib/hooks'
import { navigate } from '@/lib/navigation'
import {
  evidenceProblems,
  factHref,
  indexReportSources,
  precheckBlockView,
  precheckMaterialView,
  precheckVerdict,
  reportActionKind,
  reportAvailability,
  reportBasisView,
  reportEvidenceFileName,
  reportIntegrityKind,
  reportIntegrityKindLabel,
  reportIsLegacy,
  reportProgressView,
  reportZeroFindings,
  reportSourceReviewGap,
  reportSourceTitle,
  unreportedView,
  withReportParam,
} from '@/lib/report-trace'
import type { EvidenceProblemView, PrecheckBlockView, ReportAvailabilityView, ReportBasisView, ReportChangeRow, ReportIntegrityView, ReportProgressView, ReportSource } from '@/lib/report-trace'
import { useSessionState } from '@/lib/session-state'
import type { ReportCheck, ReportFinding, ReportFindingCitation, ReportHistory, ReportMeta, ReportPrecheck, ReviewRecord } from '@/lib/types'

function reportRunHref(runID?: string) {
  return runID ? `?view=runs&run=${encodeURIComponent(runID)}` : '?view=runs'
}

export function Reports({
  onOpenFact,
}: {
  onOpenFact?: (factID: string, claimVersion?: number) => void
} = {}) {
  const list = usePoll(api.reports, 4000)
  const progress = usePoll(api.reportPrecheck, 4000)
  const runs = usePoll(api.runs, 4000)
  const [pendingReport, setPendingReport] = useSessionState('report.pending.v2', '')
  const [failure, setFailure] = useState('')
  const [failedRunID, setFailedRunID] = useState('')
  const reportRuns = (runs.data ?? []).filter(r => r.purpose === 'report')
  const trackedRun = pendingReport ? reportRuns.find(r => r.id === pendingReport) : undefined
  const completed = pendingReport ? (list.data ?? []).find(r => r.run_id === pendingReport && r.status !== 'draft') : undefined
  const activeRun = reportRuns.find(r => r.status === 'running')
  const generating = progress.data ? progress.data.running : !!activeRun
  useEffect(() => {
    if (!pendingReport) return
    if (completed || trackedRun?.status === 'failed' || trackedRun?.status === 'canceled') {
      setPendingReport('')
      list.reload()
      if (trackedRun?.status === 'failed' || trackedRun?.status === 'canceled') {
        setFailedRunID(trackedRun.id)
        setFailure(trackedRun.exit_reason || (trackedRun.status === 'canceled' ? '报告生成已取消。' : '报告生成失败。'))
      } else if (completed) {
        setNote(
          completed.status === 'ready'
            ? '报告已生成，可在下方查看和下载。'
            : `报告已产出（${statusLabel(completed.status)}），正文不对外提供；下方报告行可看状态与校验结果。`,
        )
      }
    }
  }, [pendingReport, completed, trackedRun])
  const [busy, setBusy] = useState(false)
  const [note, setNote] = useState('')
  const location = useConsoleLocation()
  const [precheckIssue, setPrecheckIssue] = useState('')
  const [evidenceIssue, setEvidenceIssue] = useState<EvidenceProblemView[]>([])
  const queueLock = useRef(false)

  async function queueReport() {
    if (queueLock.current) return
    queueLock.current = true
    setBusy(true)
    setNote('')
    setFailure('')
    setFailedRunID('')
    try {
      const { run_id } = await api.createReport()
      setPendingReport(run_id)
      list.reload()
      progress.reload()
      runs.reload()
    } catch (e) {
      setFailure(`提交失败：${errorText(e)}。请检查连接后重试。`)
    } finally {
      queueLock.current = false
      setBusy(false)
    }
  }

  async function generate() {
    if (busy || generating || pendingReport) return
    setBusy(true)
    setNote('')
    setPrecheckIssue('')
    setEvidenceIssue([])
    try {
      let precheck: ReportPrecheck | undefined
      let readError = ''
      try {
        precheck = await api.reportPrecheckEvidence()
      } catch (e) {
        readError = errorText(e)
      }
      const verdict = precheckVerdict(precheck, readError)
      if (verdict.kind === 'unavailable') {
        setPrecheckIssue(verdict.reason)
        return
      }
      if (verdict.kind === 'loading') {
        setPrecheckIssue('预检没有返回结果')
        return
      }
      if (verdict.kind === 'running') {
        setNote('报告正在生成，将自动更新列表。')
        progress.reload()
        return
      }
      if (verdict.precheck.can_generate === false) {
        setPrecheckIssue('')
        progress.setData(verdict.precheck)
        return
      }
      const problems = evidenceProblems(verdict.precheck)
      if (problems.length > 0) {
        setEvidenceIssue(problems)
        return
      }
      await queueReport()
    } finally {
      queueLock.current = false
      setBusy(false)
    }
  }

  const rows = list.data ?? []
  const openedID = new URLSearchParams(location.search).get('report') ?? ''
  const opened = openedID ? rows.find((row) => row.id === openedID) : undefined
  const openedMissing =
    Boolean(openedID) && !opened && !list.loading && !list.error
  const verdict = precheckVerdict(progress.data, progress.error)
  const unreported = unreportedView(progress.data)
  const blockedPrecheck = precheckBlockView(verdict.kind === 'ok' ? verdict.precheck : undefined)
  const material = precheckMaterialView(verdict.kind === 'ok' ? verdict.precheck : undefined)

  function showReport(id: string | null, replace = false) {
    const next = withReportParam(window.location.search, id)
    navigate(`${window.location.pathname}${next}`, replace)
  }

  return (
    <Page
      title="报告"
      subtitle="汇总项目发现、预览证据与下载报告"
      className="@container"
      actions={
        <Button
          size="sm"
          onClick={generate}
          disabled={busy || !!generating || !!pendingReport || progress.data?.can_generate === false}
          title={progress.data?.can_generate === false ? (progress.data.blocked_reason || '当前材料不足以生成报告') : undefined}
        >
          <Plus className="h-3.5 w-3.5" /> {busy ? '提交中…' : generating ? '生成中…' : pendingReport ? '已排队' : '生成报告'}
        </Button>
      }
    >
      {(generating || pendingReport) && (
        <Callout className="mb-3">
          <span role="status">{generating ? '报告生成中，完成后会自动出现在下方。' : '已排队，正在等待报告运行。'}</span>
          <a className="ml-2 underline underline-offset-2" href={reportRunHref(pendingReport || activeRun?.id)}>查看运行进度</a>
        </Callout>
      )}
      {pendingReport && !generating && progress.data && !progress.error && !runs.error && !list.error && (
        <p className="mb-3 text-[12px] leading-relaxed text-ink-2">
          若等待没有进展，可先查看运行记录。
          <Button size="xs" variant="ghost" onClick={() => { setPendingReport(''); setNote('已结束等待；如需重新生成，请先核对运行记录。') }}>
            已核对，结束等待
          </Button>
        </p>
      )}
      {failure && (
        <Callout tone="destructive" className="mb-3">
          {failure}
          {failedRunID && <a className="ml-2 underline underline-offset-2" href={reportRunHref(failedRunID)}>查看运行记录</a>}
        </Callout>
      )}
      {(list.error || progress.error || runs.error) && (
        <Callout tone="warning" className="mb-3">
          状态更新失败，当前显示上次读取的数据。
          <Button size="xs" variant="outline" disabled={list.refreshing || progress.refreshing || runs.refreshing} onClick={() => { list.reload(); progress.reload(); runs.reload() }}>
            重试更新
          </Button>
        </Callout>
      )}
      {note && <Callout tone="info" className="mb-3">{note}</Callout>}

      {evidenceIssue.length > 0 && (
        <Callout tone="destructive" className="mb-3" data-testid="evidence-precheck">
          <div className="font-medium">证据不完整，报告不能生成</div>
          <p className="mt-1 text-[12px] leading-relaxed">
            生成前的完整校验找到 {evidenceIssue.length} 处证据问题。最终生成会因同样原因拒绝；补回原件，或撤回对应事实后再生成。
          </p>
          <ul className="mt-2 space-y-1.5 text-[12px] leading-5">
            {evidenceIssue.map((issue) => (
              <li key={`${issue.kind}:${issue.id}`} className="saker-break">
                <span className="font-mono text-ink">{issue.id}</span>
                <span className="text-ink-2"> · {issue.label}</span>
                {issue.uri && issue.uri !== issue.id && <span className="text-ink-3"> · {issue.uri}</span>}
                {issue.facts.length > 0 && (
                  <span className="text-ink-2">
                    {' '}· 关联事实：
                    {issue.facts.map((id, index) => (
                      <span key={id}>
                        {index > 0 ? '、' : ''}
                        <FactRef id={id} onOpenFact={onOpenFact} />
                      </span>
                    ))}
                  </span>
                )}
              </li>
            ))}
          </ul>
        </Callout>
      )}

      {blockedPrecheck && (
        <PrecheckBlockedCallout view={blockedPrecheck} onOpenFact={onOpenFact} />
      )}

      {precheckIssue && (
        <Callout tone="warning" className="mb-3" data-testid="precheck-unavailable">
          <div className="font-medium">预检不可用</div>
          <p className="mt-1 text-[12px] leading-relaxed">
            没读到这次的预检（{precheckIssue}）。因此不知道哪些结论会进报告、证据是否完整。
            生成前可以重试；也可以明知缺这份检查继续。
          </p>
          <div className="mt-2 flex flex-wrap gap-2">
            <Button size="xs" variant="outline" disabled={busy} onClick={() => void generate()}>
              重试预检
            </Button>
            <Button
              size="xs"
              variant="outline"
              disabled={busy}
              title="不读预检直接排队一次报告运行；证据完整性仍由生成流程自己校验"
              onClick={() => { setPrecheckIssue(''); void queueReport() }}
            >
              仍要生成
            </Button>
          </div>
        </Callout>
      )}

      <div className="grid min-w-0 items-start gap-4 @min-[67rem]:grid-cols-[minmax(0,1fr)_minmax(16rem,21rem)]">
        <Panel
          title={<h2>报告列表</h2>}
          className="@container"
          extra={
            list.data && <span role="status" aria-live="polite" className="saker-nums font-mono text-xs text-ink-3">{fmtInt(rows.length)} 份</span>
          }
          bodyClassName="p-0"
        >
          {list.loading && (
            <div className="px-4 py-5 sm:px-5">
              <SkeletonList count={4} />
            </div>
          )}

          {!list.loading && !list.error && !generating && !pendingReport && rows.length === 0 && (
            <div className="py-8">
              <EmptyState
                icon={FileText}
                title="还没有报告"
                description="生成一份报告来汇总当前账本里的发现。"
              />
            </div>
          )}

          {rows.length > 0 && (
            <>
              <div aria-hidden="true" className={`${reportRowGrid} hidden border-b border-hairline bg-surface-2/50 py-2 text-xs font-medium text-ink-3 @min-[39rem]:grid`}>
                <span>报告</span>
                <span>状态</span>
                <span>完成时间</span>
                <span className="text-right">文件</span>
              </div>
              <ul role="list" className="divide-y divide-hairline" aria-label="报告列表">
                {rows.map(r => (
                  <ReportRow key={r.id} report={r} open={openedID === r.id} onOpen={() => showReport(r.id)} />
                ))}
              </ul>
            </>
          )}
        </Panel>

        <Panel title={<h2>生成预检</h2>}>
          {verdict.kind === 'loading' && (
            <p className="text-xs text-ink-3" role="status">正在读取预检…</p>
          )}
          {verdict.kind === 'unavailable' && (
            <div className="space-y-2" data-testid="precheck-panel-unavailable">
              <Callout tone="warning">
                <div className="font-medium">预检不可用</div>
                <p className="mt-1 saker-break text-xs leading-relaxed">{verdict.reason}</p>
              </Callout>
              <Button size="xs" variant="outline" disabled={progress.refreshing} onClick={progress.reload}>
                重试预检
              </Button>
            </div>
          )}
          {verdict.kind === 'running' && (
            <p className="text-xs text-ink-2" role="status">生成完成后更新预检。</p>
          )}
          {verdict.kind === 'ok' && (
            <div className="space-y-3">
              {material.present ? (
                <>
                  <div className="flex flex-wrap gap-x-5 gap-y-3 rounded-lg border border-hairline bg-surface-2/60 p-3">
                    <StatTile label="可收录发现" value={fmtInt(material.findings)} className="flex-1" />
                    <StatTile label="评估依据" value={fmtInt(material.basis)} className="flex-1" />
                    <StatTile label="线索" value={fmtInt(material.clues)} className="flex-1" />
                    <StatTile label="材料合计" value={fmtInt(material.total)} className="flex-1" />
                  </div>
                  {material.zeroFindings && (
                    <Callout tone="success" data-testid="precheck-zero-findings">
                      <div className="font-medium">零发现评估：可以生成报告</div>
                      <p className="mt-1 text-[12px] leading-relaxed">
                        当前有 {fmtInt(material.basis)} 条可核对的评估依据、可收录发现为 0 条。生成后 findings.json 为 []，
                        正文仍会说明范围、已观察结果、证据与局限；0 条是有效的评估结果，不是错误，也不代表不存在问题。
                      </p>
                    </Callout>
                  )}
                  {material.noMaterial && (
                    <Callout tone="warning" data-testid="precheck-no-material">
                      <div className="font-medium">暂无充分材料生成评估报告</div>
                      <p className="mt-1 text-[12px] leading-relaxed">
                        可收录发现与评估依据均为 0 条。只有计划、线索或缺少可核对原件时，不会生成“已完成评估”的零发现报告。
                      </p>
                    </Callout>
                  )}
                  {(material.withdrawn > 0 || material.finding_candidates > material.findings || material.basis_eligible > material.basis) && (
                    <p className="text-xs text-ink-3">
                      已撤回 {fmtInt(material.withdrawn)} 条 · 发现候选 {fmtInt(material.finding_candidates)} 条 · 可作评估依据的候选 {fmtInt(material.basis_eligible)} 条
                    </p>
                  )}
                </>
              ) : (
                <>
                  <div className="flex flex-wrap gap-x-5 gap-y-3 rounded-lg border border-hairline bg-surface-2/60 p-3">
                    <StatTile label="可收录事实" value={verdict.precheck.reportable == null ? '—' : fmtInt(verdict.precheck.reportable)} className="flex-1" />
                    {verdict.precheck.cited != null && (
                      <StatTile label="已收录事实" value={fmtInt(verdict.precheck.cited)} tone="success" className="flex-1" />
                    )}
                    {unreported.present && (
                      <StatTile label="待收录事实" value={fmtInt(unreported.total)} tone={unreported.total > 0 ? 'warning' : 'default'} className="flex-1" />
                    )}
                  </div>
                  {verdict.precheck.reportable > 0 && verdict.precheck.cited != null && verdict.precheck.cited <= verdict.precheck.reportable && (
                    <progress aria-label="报告收录进度" className="saker-coverage block h-1.5 w-full overflow-hidden rounded-full"
                      max={verdict.precheck.reportable} value={verdict.precheck.cited} />
                  )}
                  {!!verdict.precheck.withdrawn && (
                    <p className="text-xs text-ink-3">已撤回 {fmtInt(verdict.precheck.withdrawn)} 条事实</p>
                  )}
                </>
              )}
              {!unreported.present ? (
                <p className="text-xs text-ink-3" data-testid="unreported-absent">当前接口未提供待收录清单。</p>
              ) : unreported.total === 0 ? (
                <p className="text-xs text-ink-3" data-testid="unreported-empty">
                  {material.present
                    ? (material.findings > 0 ? '当前发现候选均已收录。' : '没有可收录的发现；评估依据与范围说明仍由报告正文承载。')
                    : (verdict.precheck.reportable ? '当前断言均已收录。' : '账本暂无可收录的事实。')}
                </p>
              ) : (
                <details className="group rounded-lg border border-hairline" data-testid="unreported-list">
                  <summary className="flex cursor-pointer list-none items-center justify-between gap-2 rounded-lg px-3 py-2.5 text-xs font-medium text-ink-2 hover:bg-surface-2 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-ring/50 [&::-webkit-details-marker]:hidden">
                    查看待收录清单
                    <ChevronDown aria-hidden="true" className="size-4 shrink-0 text-ink-3 transition-transform group-open:rotate-180" />
                  </summary>
                  <div className="space-y-2 border-t border-hairline p-3">
                    <ul className="divide-y divide-hairline" aria-label="待收录事实">
                      {unreported.items.map(item => (
                        <li key={item.fact} className="space-y-0.5 py-2 text-xs leading-5 first:pt-0">
                          <p className="saker-break text-ink-2">{item.title || '（没有标题）'}</p>
                          <FactRef id={item.fact} onOpenFact={onOpenFact} />
                          {item.previous.length > 0 && (
                            <p className="saker-break text-xs text-ink-3">
                              历史引用 {item.previous.map(p => p.claimVersion ? `${p.report}（v${p.claimVersion}）` : `${p.report}（版本未知）`).join('、')}
                            </p>
                          )}
                        </li>
                      ))}
                    </ul>
                    {unreported.hidden > 0 && <p className="text-xs text-ink-3">另有 {fmtInt(unreported.hidden)} 条未显示。</p>}
                    <p className="text-xs text-ink-3">按当前断言版本统计收录情况。</p>
                  </div>
                </details>
              )}

              {(unreported.unreadable.length > 0 || unreported.uncounted.length > 0 || unreported.unknownVersionReports.length > 0) && (
                <details className="group text-xs">
                  <summary className="flex cursor-pointer list-none items-center gap-2 rounded text-warning focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring/50 [&::-webkit-details-marker]:hidden">
                    历史报告提示
                    <ChevronDown aria-hidden="true" className="size-3.5 transition-transform group-open:rotate-180" />
                  </summary>
                  <dl className="mt-2 space-y-2 border-l border-hairline pl-3">
                    {unreported.unreadable.length > 0 && (
                      <div data-testid="precheck-unreadable">
                        <dt className="text-ink-2">无法读取引用</dt>
                        <dd className="saker-break font-mono text-[11px] text-ink-3">{unreported.unreadable.join('、')}</dd>
                      </div>
                    )}
                    {unreported.uncounted.length > 0 && (
                      <div data-testid="precheck-uncounted">
                        <dt className="text-ink-2">校验未通过</dt>
                        <dd className="saker-break font-mono text-[11px] text-ink-3">{unreported.uncounted.join('、')}</dd>
                      </div>
                    )}
                    {unreported.unknownVersionReports.length > 0 && (
                      <div data-testid="precheck-unknown-version">
                        <dt className="text-ink-2">断言版本未知</dt>
                        <dd className="saker-break font-mono text-[11px] text-ink-3">{unreported.unknownVersionReports.join('、')}</dd>
                      </div>
                    )}
                  </dl>
                </details>
              )}
            </div>
          )}
        </Panel>
      </div>

      {openedMissing && (
        <Callout tone="warning" className="mb-3" data-testid="report-not-found">
          <div className="font-medium">没有找到这份报告</div>
          <p className="mt-1 text-[12px] leading-relaxed">
            链接里的 {openedID} 不在当前报告列表：可能已被删除，或属于另一个项目。不会自动打开别人的报告。
          </p>
          <Button size="xs" variant="outline" className="mt-2" onClick={() => showReport(null, true)}>
            回到报告列表
          </Button>
        </Callout>
      )}

      <ReportSheet
        report={opened ?? null}
        onOpenChange={(o) => !o && showReport(null, true)}
        onOpenFact={onOpenFact}
      />
    </Page>
  )
}

const reportRowGrid = 'grid-cols-[minmax(0,1fr)_auto] items-center gap-x-3 px-4 @min-[39rem]:grid-cols-[minmax(0,1fr)_7rem_9rem_7rem] @min-[39rem]:px-5'

function ReportRow({ report, open, onOpen }: { report: ReportMeta; open: boolean; onOpen: () => void }) {
  const legacy = reportIsLegacy(report)
  const availability = legacy ? null : reportAvailability(report)
  const integrityKind = report.integrity ? reportIntegrityKind(report.integrity) : 'unknown'
  const integrityKindNow = availability?.integrity.kind ?? integrityKind
  const integrityAbnormal =
    !legacy && report.status !== 'draft' && availability !== null &&
    ['modified', 'missing', 'failed_checks'].includes(integrityKindNow)
  const integrityUnverifiable =
    !legacy && report.status !== 'draft' && availability !== null && ['unverifiable', 'unknown'].includes(integrityKindNow)
  return (
    <li className={`grid ${reportRowGrid} gap-y-2 py-3 transition-colors ${open ? 'bg-primary/8 shadow-[inset_2px_0_0_var(--primary)]' : 'hover:bg-surface-2/60'}`}>
      <div className="flex min-w-0 items-start gap-3">
        <div className="hidden size-9 shrink-0 place-items-center rounded-lg bg-surface-2 text-ink-3 @min-[39rem]:grid">
          <FileText aria-hidden="true" className="size-4" />
        </div>
        <div className="min-w-0">
          <button
            type="button"
            onClick={onOpen}
            title={legacy ? '打开报告预览' : '打开报告：历史查阅与当前交付核对'}
            data-report-id={report.id}
            aria-expanded={open}
            className="saker-break rounded text-left text-[13px] font-semibold leading-5 text-ink hover:text-primary focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring/50"
          >
            <time dateTime={report.created_at} className="saker-nums">报告 · {fmtTime(report.created_at)}</time>
          </button>
          <div className="mt-0.5 flex flex-wrap items-center gap-x-3 gap-y-0.5 text-xs text-ink-3">
            <span className="saker-break font-mono text-[11px]">{report.id}</span>
            {report.status !== 'draft' && (
              <span className="saker-nums">
                {fmtInt(report.findings)} 个条目{reportZeroFindings(report) ? ' · 本次没有可收录发现' : ''}
              </span>
            )}
            {!legacy && report.status !== 'draft' && !availability?.deliveryAvailable && (
              <Badge
                size="sm"
                variant="muted"
                title={availability?.current.headline || availability?.historyReason || '当前交付不可用；仍可按历史记录查阅'}
              >
                当前不可交付
              </Badge>
            )}
            {!legacy && report.status !== 'draft' && availability?.deliveryAvailable && report.latest === false && (
              <Badge size="sm" variant="warning" title="可以下载，但不是最新的一致交付；请先核对差异">
                非最新
              </Badge>
            )}
            {integrityAbnormal && (
              <Badge
                size="sm"
                variant="danger"
                title={`${availability?.integrity.label || reportIntegrityKindLabel(integrityKindNow)}：${availability?.integrity.detail || report.detail || report.reason || ''}`}
              >
                完整性异常
              </Badge>
            )}
            {integrityUnverifiable && (
              <Badge size="sm" variant="warning" title={`${availability?.integrity.label || '完整性未知'}：${availability?.integrity.detail || ''}`}>
                完整性无法核对
              </Badge>
            )}
            {report.run_id && (
              <a className="inline-flex items-center gap-0.5 underline-offset-2 hover:text-primary hover:underline" href={reportRunHref(report.run_id)}>
                生成运行 <ArrowUpRight aria-hidden="true" className="size-3" />
              </a>
            )}
          </div>
        </div>
      </div>
      <div className="justify-self-end @min-[39rem]:justify-self-start">
        <StatusIndicator compact status={statusKind(report.status)} label={statusLabel(report.status)} />
      </div>
      <span className="saker-nums text-xs text-ink-3">
        {report.finished_at ? (
          <time dateTime={report.finished_at} title={report.finished_at}>
            <span className="mr-1 @min-[39rem]:hidden">完成于</span>{fmtTime(report.finished_at)}
          </time>
        ) : '—'}
      </span>
      <div className="justify-self-end">
        <ReportFileAction report={report} onOpen={onOpen} />
      </div>
    </li>
  )
}

function ReportFileAction({
  report,
  featured = false,
  onOpen,
}: {
  report: ReportMeta
  featured?: boolean
  onOpen?: () => void
}) {
  const action = reportActionKind(report)
  if (action === 'none') return null
  if (action === 'download') {
    return (
      <Button asChild size={featured ? 'sm' : 'xs'} variant={featured ? 'outline' : 'ghost'}>
        <a href={api.reportFileURL(report.id, 'index.md')} target="_blank" rel="noreferrer" title="index.md（当前交付）">
          <Download aria-hidden="true" className="size-3.5" /> 下载 Markdown
        </a>
      </Button>
    )
  }
  if (action === 'history' || action === 'review') {
    if (!onOpen) return null
    return (
      <Button
        size={featured ? 'sm' : 'xs'}
        variant={featured ? 'outline' : 'ghost'}
        onClick={onOpen}
        title={action === 'history' ? '打开历史查阅与当前交付核对' : '查看当前交付不可用的原因与完整性诊断'}
      >
        {action === 'history' ? <History aria-hidden="true" className="size-3.5" /> : <ShieldAlert aria-hidden="true" className="size-3.5" />}
        {action === 'history' ? '查阅历史' : '查看核对'}
      </Button>
    )
  }
  return (
    <Button asChild size={featured ? 'sm' : 'xs'} variant={featured ? 'outline' : 'ghost'}>
      <a href={api.reportFileURL(report.id, 'checks.json')} target="_blank" rel="noreferrer" title="checks.json">
        <FileText aria-hidden="true" className="size-3.5" /> 查看校验
      </a>
    </Button>
  )
}

function FactRef({ id, title, version, onOpenFact }: { id: string; title?: string; version?: number; onOpenFact?: (id: string, claimVersion?: number) => void }) {
  return (
    <a
      href={factHref(id, version)}
      onClick={(event) => {
        if (!onOpenFact || event.button !== 0 || event.metaKey || event.ctrlKey || event.shiftKey || event.altKey) return
        event.preventDefault()
        onOpenFact(id, version)
      }}
      title={`打开事实 ${id} 的断言版本、复核与原始证据`}
      className={`inline-flex min-w-0 max-w-full items-baseline gap-1 rounded underline-offset-2 transition-colors hover:text-primary hover:underline focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring/50 ${title ? 'text-caption font-medium text-ink' : 'font-mono text-[11px] text-ink-3'}`}
    >
      <span className="saker-break min-w-0">{title || `${id}${version && version > 0 ? `@v${version}` : ''}`}</span>
      <ArrowUpRight aria-hidden="true" className="size-3 shrink-0 self-center" />
    </a>
  )
}

type ReportBody = { text: string; refused?: undefined } | { text?: undefined; refused: string }

function PrecheckBlockedCallout({
  view,
  onOpenFact,
}: {
  view: PrecheckBlockView
  onOpenFact?: (id: string, claimVersion?: number) => void
}) {
  return (
    <Callout tone="warning" className="mb-3" data-testid="precheck-blocked">
      <div className="font-medium">当前材料不足以生成报告</div>
      <p className="saker-break mt-1 text-[12px] leading-relaxed">
        {view.reason}
        {view.code && <span className="ml-1 font-mono text-[11px] text-ink-3">（{view.code}）</span>}
      </p>
      {view.gaps.length > 0 && (
        <ul className="mt-2 space-y-1 text-[12px] leading-5">
          {view.gaps.map((gap, index) => (
            <li key={`${gap.fact}:${gap.code}:${index}`} className="saker-break">
              <span className="font-medium text-ink">{gap.title || gap.fact || '材料缺口'}</span>
              {gap.fact && (
                <span className="ml-1">
                  <FactRef id={gap.fact} onOpenFact={onOpenFact} />
                </span>
              )}
              <span className="text-ink-2"> · {[gap.kind, gap.state, gap.code].filter(Boolean).join(' · ') || '材料状态'}</span>
              {gap.reason && <span className="text-ink-3"> · {gap.reason}</span>}
            </li>
          ))}
        </ul>
      )}
      <p className="mt-2 text-[12px] leading-relaxed text-ink-3">
        补足可核对的评估材料后重新预检；不会把仅有计划、线索或缺失原件当成零发现报告。
      </p>
    </Callout>
  )
}

function ReportSheet({
  report,
  onOpenChange,
  onOpenFact,
}: {
  report: ReportMeta | null
  onOpenChange: (v: boolean) => void
  onOpenFact?: (id: string, claimVersion?: number) => void
}) {
  return (
    <Sheet open={!!report} onOpenChange={onOpenChange}>
      <SheetContent side="right" closeLabel="关闭报告预览" aria-describedby={undefined} className="flex w-full flex-col gap-0 p-0 sm:max-w-[46rem]">
        <SheetHeader className="saker-detail-header shrink-0 space-y-3 border-b border-hairline px-4 py-4 text-left sm:px-6 sm:py-5">
          <div className="min-w-0 pr-9">
            <SheetTitle className="saker-reading-title saker-break text-lg leading-6">
              报告预览{report && <> · <time className="saker-nums" dateTime={report.created_at}>{fmtTime(report.created_at)}</time></>}
            </SheetTitle>
          </div>
          {report && (
            <div className="flex flex-wrap items-end justify-between gap-x-4 gap-y-3">
              <div className="space-y-2">
                <div className="flex flex-wrap items-center gap-2.5">
                  <StatusIndicator compact status={statusKind(report.status)} label={statusLabel(report.status)} />
                  {report.status !== 'draft' && <span className="saker-nums text-xs text-ink-2">{fmtInt(report.findings)} 个条目</span>}
                </div>
              </div>
              <div className="flex flex-wrap gap-2">
                {report.run_id && (
                  <Button asChild size="sm" variant="ghost">
                    <a href={reportRunHref(report.run_id)}>生成运行 <ArrowUpRight aria-hidden="true" className="size-3.5" /></a>
                  </Button>
                )}
                <ReportFileAction report={report} featured />
              </div>
            </div>
          )}
        </SheetHeader>
        {report && (
          <ReportSheetBody
            key={`${report.id}:${report.status}`}
            report={report}
            onOpenFact={onOpenFact}
          />
        )}
        {report && (
          <dl aria-label="报告来源" className="saker-detail-footer saker-reading-meta flex shrink-0 flex-wrap gap-x-4 gap-y-1 border-t border-hairline px-4 py-2.5 text-xs text-ink-3 sm:px-6">
            <div className="flex min-w-0 gap-1.5"><dt className="shrink-0">报告 ID</dt><dd className="saker-break font-mono">{report.id}</dd></div>
            {report.finished_at && (
              <div className="flex gap-1.5"><dt>完成于</dt><dd><time className="saker-nums" dateTime={report.finished_at}>{fmtTime(report.finished_at)}</time></dd></div>
            )}
          </dl>
        )}
      </SheetContent>
    </Sheet>
  )
}

function ReportSheetBody({ report, onOpenFact }: { report: ReportMeta; onOpenFact?: (id: string, claimVersion?: number) => void }) {
  if (reportIsLegacy(report)) return <ReportLegacyBody report={report} onOpenFact={onOpenFact} />
  return <ReportContractBody report={report} onOpenFact={onOpenFact} />
}

function ReportLegacyBody({ report, onOpenFact }: { report: ReportMeta; onOpenFact?: (id: string, claimVersion?: number) => void }) {
  return (
    <ScrollArea className="min-h-0 flex-1 bg-background/50">
      <div className="px-4 py-4 sm:px-6 sm:py-5">
        <ReportBodyContent report={report} mode="current" onOpenFact={onOpenFact} />
      </div>
    </ScrollArea>
  )
}

type ReportTab = 'history' | 'current'

function ReportContractBody({ report, onOpenFact }: { report: ReportMeta; onOpenFact?: (id: string, claimVersion?: number) => void }) {
  const history = useLoad<ReportHistory>(() => api.reportHistory(report.id), [report.id, report.status])
  const [tab, setTab] = useState<ReportTab | null>(null)
  const data = history.data
  const meta = data?.meta ?? report
  const availability = reportAvailability(meta, data ?? null)
  const canHistory = availability.historyReadable
  const canCurrent = availability.deliveryAvailable
  const active: ReportTab = tab ?? (canHistory ? 'history' : canCurrent ? 'current' : 'history')
  const failed = Boolean(history.error) && !data

  return (
    <ScrollArea className="min-h-0 flex-1 bg-background/50">
      <div className="space-y-4 px-4 py-4 sm:px-6 sm:py-5">
        {history.loading && !data ? (
          <div className="space-y-3">
            <p role="status" className="text-xs text-ink-3">正在核对历史交付、文件完整性、引用依据与项目进展…</p>
            <SkeletonList count={6} />
          </div>
        ) : (
          <>
            {history.error && (
              <Callout tone="warning" data-testid="report-history-unavailable">
                <div className="font-medium">历史核对信息读取失败</div>
                <p className="mt-1 saker-break leading-relaxed">
                  没读到这份报告的完整性、引用依据变化与项目进展（{history.error}）。
                  {data ? '下方显示上次读取的结果。' : canCurrent ? '下方仍可查看当前交付。' : '暂时无法读取历史正文，也不会从当前账本补写历史。'}
                </p>
                <Button size="xs" variant="outline" className="mt-2" onClick={history.reload} disabled={history.loading || history.refreshing}>
                  重试核对
                </Button>
              </Callout>
            )}
            <ReportOverview history={data} report={meta} onOpenFact={onOpenFact} />
            {data ? (
              <>
                <div
                  role="tablist"
                  aria-label="报告查阅与当前交付"
                  className="flex flex-wrap items-stretch gap-1.5 rounded-xl border border-hairline bg-surface-1 p-1.5"
                >
                  <ReportTabButton
                    kind="history"
                    active={active === 'history'}
                    available={canHistory}
                    onSelect={() => setTab('history')}
                  />
                  <ReportTabButton
                    kind="current"
                    active={active === 'current'}
                    available={canCurrent}
                    onSelect={() => setTab('current')}
                  />
                </div>
                {active === 'history' ? (
                  canHistory ? (
                    <div className="space-y-3" role="tabpanel" aria-label="历史查阅" data-testid="report-history-panel">
                      <HistoryPreamble history={data} meta={meta} integrityOk={availability.integrity.ok} />
                      <ReportBodyContent report={meta} mode="history" onOpenFact={onOpenFact} />
                    </div>
                  ) : (
                    <div className="space-y-3" role="tabpanel" aria-label="历史查阅" data-testid="report-history-panel">
                      <Callout tone="warning" data-testid="report-history-unreadable">
                        <div className="font-medium">历史正文不可读</div>
                        <p className="mt-1 saker-break leading-relaxed">
                          {availability.historyReason || '历史文件缺失、损坏或尚未冻结，无法打开当时交付的正文与快照。'}
                          完整性诊断见上方「文件完整性」。
                        </p>
                        {availability.integrity.kind !== 'ok' && (
                          <p className="mt-1 leading-relaxed">
                            这份副本不能当作完整报告，也不会从当前工作目录静默替换。
                          </p>
                        )}
                      </Callout>
                    </div>
                  )
                ) : canCurrent ? (
                  <div className="space-y-3" role="tabpanel" aria-label="当前交付" data-testid="report-current-panel">
                    <CurrentPreamble availability={availability} meta={meta} />
                    <ReportBodyContent report={meta} mode="current" onOpenFact={onOpenFact} />
                  </div>
                ) : (
                  <div role="tabpanel" aria-label="当前交付" data-testid="report-current-panel">
                    <CurrentUnavailable availability={availability} onOpenFact={onOpenFact} />
                  </div>
                )}
              </>
            ) : failed ? (
              canCurrent ? (
                <div className="space-y-3" data-testid="report-current-fallback">
                  <CurrentPreamble availability={availability} meta={meta} />
                  <ReportBodyContent report={meta} mode="current" onOpenFact={onOpenFact} />
                </div>
              ) : (
                <p className="text-xs text-ink-3">历史核对接口不可用，当前交付也不可用；可稍后重试核对。</p>
              )
            ) : null}
          </>
        )}
      </div>
    </ScrollArea>
  )
}

function badgeVariantForTone(
  tone: 'success' | 'warning' | 'destructive' | 'muted' | 'primary',
): 'success' | 'warning' | 'danger' | 'muted' | 'primary' {
  switch (tone) {
    case 'success':
      return 'success'
    case 'warning':
      return 'warning'
    case 'destructive':
      return 'danger'
    case 'primary':
      return 'primary'
    default:
      return 'muted'
  }
}

function ReportOverview({
  history,
  report,
  onOpenFact,
}: {
  history?: ReportHistory
  report: ReportMeta
  onOpenFact?: (id: string, claimVersion?: number) => void
}) {
  const availability = reportAvailability(report, history ?? null)
  const basis = reportBasisView(history)
  const progress = reportProgressView(history)
  return (
    <section aria-label="交付核对" data-testid="report-history-overview" className="space-y-3">
      <div className="flex flex-wrap items-baseline gap-x-2 gap-y-1">
        <h3 className="saker-section-title">交付核对</h3>
        <span className="text-[11px] leading-relaxed text-ink-3">
          分别回答：文件是否完整、引用依据是否变化、项目后来有什么进展。
        </span>
      </div>
      <IntegrityBlock view={availability.integrity} />
      <BasisChangesBlock view={basis} onOpenFact={onOpenFact} />
      <ProjectProgressBlock view={progress} onOpenFact={onOpenFact} />
    </section>
  )
}

function OverviewCard({
  icon,
  title,
  badge,
  badgeTone,
  testID,
  children,
}: {
  icon: ReactNode
  title: string
  badge: string
  badgeTone: 'success' | 'warning' | 'danger' | 'muted' | 'primary'
  testID: string
  children: ReactNode
}) {
  return (
    <section className="rounded-xl border border-hairline bg-surface-1" aria-label={title} data-testid={testID}>
      <div className="flex flex-wrap items-center gap-2 border-b border-hairline px-3.5 py-2.5">
        {icon}
        <h4 className="text-ui font-semibold text-ink">{title}</h4>
        <Badge size="sm" variant={badgeTone} className="ml-auto">{badge}</Badge>
      </div>
      <div className="space-y-2 px-3.5 py-2.5 text-[12px] leading-relaxed">{children}</div>
    </section>
  )
}

function IntegrityBlock({ view }: { view: ReportIntegrityView }) {
  const icon = view.ok ? (
    <ShieldCheck aria-hidden="true" className="size-4 text-success" />
  ) : (
    <ShieldAlert aria-hidden="true" className="size-4 text-warning" />
  )
  return (
    <OverviewCard icon={icon} title="文件完整性" badge={view.label} badgeTone={badgeVariantForTone(view.tone)} testID="report-integrity">
      <p className="saker-break text-ink-2">{view.detail}</p>
      {view.deliveryNote && <p className="saker-break text-ink-3">交付文件：{view.deliveryNote}</p>}
      {view.snapshotNote && <p className="saker-break text-ink-3">报告快照：{view.snapshotNote}</p>}
      {view.checksNote && <p className="saker-break text-ink-3">交付校验：{view.checksNote}</p>}
      {!view.ok && view.present && view.kind !== 'draft' && (
        <p className="saker-break text-warning">这份副本不能作为完整报告交付或下载；历史查阅与当前交付分开处理。</p>
      )}
      {view.issues.length > 0 && (
        <details className="group text-[11px]">
          <summary className="flex cursor-pointer list-none items-center gap-1 text-ink-2 [&::-webkit-details-marker]:hidden">
            完整性问题（{view.issues.length}）
            <ChevronDown aria-hidden="true" className="size-3 transition-transform group-open:rotate-180" />
          </summary>
          <ul className="mt-1.5 list-disc space-y-0.5 pl-4 leading-relaxed text-ink-3">
            {view.issues.map((issue, index) => (
              <li key={index} className="saker-break">{issue}</li>
            ))}
          </ul>
        </details>
      )}
      {view.evidence.length > 0 && (
        <details className="group text-[11px]">
          <summary className="flex cursor-pointer list-none items-center gap-1 text-ink-2 [&::-webkit-details-marker]:hidden">
            原件副本核对（{view.evidence.length}）
            <ChevronDown aria-hidden="true" className="size-3 transition-transform group-open:rotate-180" />
          </summary>
          <ul className="mt-1.5 space-y-0.5 leading-relaxed">
            {view.evidence.map((row) => (
              <li key={row.path} className="saker-break">
                <span className="font-mono text-ink-2">{row.path}</span>
                <span className={row.state === 'ok' ? ' text-ink-3' : ' text-warning'}> · {row.label}</span>
                {row.fact_ids.length > 0 && <span className="text-ink-3"> · 关联事实：{row.fact_ids.join('、')}</span>}
              </li>
            ))}
          </ul>
        </details>
      )}
    </OverviewCard>
  )
}

function BasisChangesBlock({ view, onOpenFact }: { view: ReportBasisView; onOpenFact?: (id: string, claimVersion?: number) => void }) {
  const badge = !view.available
    ? '未提供'
    : view.total === 0
      ? '未发现变化'
      : `${view.total} 项差异`
  const tone = !view.available ? 'muted' : view.blocking > 0 ? 'warning' : view.total > 0 ? 'primary' : 'success'
  return (
    <OverviewCard
      icon={<FileText aria-hidden="true" className="size-4 text-primary" />}
      title="引用依据变化"
      badge={badge}
      badgeTone={tone}
      testID="report-basis-changes"
    >
      {!view.available ? (
        <p className="text-ink-3">当前核对结果没有提供引用依据差异；不能据此认为依据没有变化。</p>
      ) : view.total === 0 ? (
        <p className="text-ink-2">与报告生成时相比，未发现所引事实、核验附注、显式前提、范围或目标的差异。</p>
      ) : (
        <>
          {view.blocking > 0 && (
            <p className="text-warning">其中 {view.blocking} 项影响当前交付或一致性：重新判断当前版本是否仍适用后再交付。</p>
          )}
          <ChangeGroup title="所引事实（更正 / 撤回 / 原件变化）" rows={view.cited} onOpenFact={onOpenFact} />
          <ChangeGroup title="核验附注变化" rows={view.reviews} onOpenFact={onOpenFact} />
          <ChangeGroup title="显式推导前提" rows={view.premises} onOpenFact={onOpenFact} />
          <ChangeGroup title="范围与目标验收" rows={[...view.scope, ...view.goals]} onOpenFact={onOpenFact} />
          <ChangeGroup title="旧版与未知项" rows={view.unknown} onOpenFact={onOpenFact} />
        </>
      )}
    </OverviewCard>
  )
}

function ProjectProgressBlock({ view, onOpenFact }: { view: ReportProgressView; onOpenFact?: (id: string, claimVersion?: number) => void }) {
  const badge = !view.available
    ? '未提供'
    : view.blocking > 0
      ? `${view.total} 项未收录 · 影响当前交付`
      : view.total === 0
        ? '没有新增未收录内容'
        : `${view.total} 项未收录`
  const tone = !view.available ? 'muted' : view.blocking > 0 ? 'warning' : view.total > 0 ? 'primary' : 'success'
  return (
    <OverviewCard
      icon={<History aria-hidden="true" className="size-4 text-info" />}
      title="项目新进展"
      badge={badge}
      badgeTone={tone}
      testID="report-progress"
    >
      {!view.available ? (
        <p className="text-ink-3">当前核对结果没有提供项目新进展差异；不能据此认为没有新增内容。</p>
      ) : (
        <>
          {view.total === 0 ? (
            <p className="text-ink-2">报告生成后没有发现后来新增、尚未收录的发现或材料。新增无关意图不会让本版交付失效。</p>
          ) : (
            <>
              <p className="text-ink-2">以下内容后来出现在当前账本，但还没有纳入本版报告；是否重新生成由你判断。</p>
              <ChangeGroup title="后来新增、尚未收录的发现" rows={view.findings} onOpenFact={onOpenFact} />
              <ChangeGroup title="后来新增、尚未收录的材料" rows={view.materials} onOpenFact={onOpenFact} />
            </>
          )}
          {view.intents.length > 0 && (
            <details className="group text-[11px]">
              <summary className="flex cursor-pointer list-none items-center gap-1 text-ink-2 [&::-webkit-details-marker]:hidden">
                新增意图（{view.intents.length}，非新发现，不单独影响当前交付）
                <ChevronDown aria-hidden="true" className="size-3 transition-transform group-open:rotate-180" />
              </summary>
              <ul className="mt-1.5 space-y-1.5">
                {view.intents.map((row) => (
                  <ChangeRowItem key={row.key} row={row} onOpenFact={onOpenFact} />
                ))}
              </ul>
            </details>
          )}
        </>
      )}
    </OverviewCard>
  )
}

function ChangeGroup({
  title,
  rows,
  onOpenFact,
}: {
  title: string
  rows: ReportChangeRow[]
  onOpenFact?: (id: string, claimVersion?: number) => void
}) {
  if (rows.length === 0) return null
  return (
    <div className="space-y-1" data-change-group={title}>
      <div className="text-[11px] font-medium text-ink-2">{title}（{rows.length}）</div>
      <ul className="space-y-1.5">
        {rows.map((row) => (
          <ChangeRowItem key={row.key} row={row} onOpenFact={onOpenFact} />
        ))}
      </ul>
    </div>
  )
}

function ChangeRowItem({ row, onOpenFact }: { row: ReportChangeRow; onOpenFact?: (id: string, claimVersion?: number) => void }) {
  return (
    <li className="space-y-1 rounded-lg border border-hairline bg-surface-2/35 px-2.5 py-2" data-change-key={row.key}>
      <div className="flex flex-wrap items-start gap-x-2 gap-y-1">
        <span className="saker-break min-w-0 flex-1 text-[12.5px] font-medium leading-snug text-ink">{row.title}</span>
        <Badge size="sm" variant={badgeVariantForTone(row.tone)}>{row.badge}</Badge>
        {row.affects_current && <Badge size="sm" variant="warning">影响当前交付</Badge>}
      </div>
      {row.subtitle && <div className="saker-break font-mono text-[11px] text-ink-3">{row.subtitle}</div>}
      {row.facts.length > 0 && (
        <div className="flex flex-wrap items-center gap-x-3 gap-y-1">
          {row.facts.map((fact) => (
            <span key={`${fact.label}:${fact.fact}`} className="inline-flex flex-wrap items-center gap-1 text-[11px] text-ink-3">
              <span>{fact.label}：</span>
              <FactRef id={fact.fact} version={fact.version} onOpenFact={onOpenFact} />
            </span>
          ))}
        </div>
      )}
      {row.old_text && (
        <div className="saker-break text-[11px] leading-relaxed text-ink-2">
          <span className="text-ink-3">当时：</span>{row.old_text}
        </div>
      )}
      {row.new_text && (
        <div className="saker-break text-[11px] leading-relaxed text-ink-2">
          <span className="text-ink-3">现在：</span>{row.new_text}
        </div>
      )}
      {row.extra.length > 0 && <div className="saker-break font-mono text-[11px] leading-relaxed text-ink-3">{row.extra.join(' · ')}</div>}
      {row.detail && <div className="saker-break text-[11px] leading-relaxed text-ink-2">{row.detail}</div>}
    </li>
  )
}

function ReportTabButton({
  kind,
  active,
  available,
  onSelect,
}: {
  kind: ReportTab
  active: boolean
  available: boolean
  onSelect: () => void
}) {
  const history = kind === 'history'
  const Icon = history ? History : ShieldCheck
  const availabilityLabel = history ? (available ? '可查阅' : '不可读') : (available ? '可下载' : '不可交付')
  const hint = history
    ? '当时交付了什么 · 冻结内容不随账本改写'
    : '现在还适用吗 · 交付副本与当前账本核对'
  return (
    <button
      type="button"
      role="tab"
      aria-selected={active}
      data-testid={`report-tab-${kind}`}
      onClick={onSelect}
      className={`flex min-w-[13rem] flex-1 flex-col items-start gap-0.5 rounded-lg border px-3 py-2 text-left transition-colors focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring/50 ${active ? 'border-primary/40 bg-primary/8' : 'border-transparent hover:bg-surface-2'}`}
    >
      <span className="flex flex-wrap items-center gap-1.5">
        <Icon aria-hidden="true" className="size-3.5 text-ink-2" />
        <span className="text-[13px] font-semibold text-ink">{history ? '历史查阅' : '当前交付'}</span>
        <Badge size="sm" variant={available ? (history ? 'info' : 'success') : 'muted'}>{availabilityLabel}</Badge>
      </span>
      <span className="text-[11px] leading-relaxed text-ink-3">{hint}</span>
    </button>
  )
}

function HistoryPreamble({
  history,
  meta,
  integrityOk,
}: {
  history: ReportHistory
  meta: ReportMeta
  integrityOk: boolean
}) {
  const generated = history.generated_at || meta.finished_at || meta.created_at
  return (
    <div className="space-y-2 rounded-xl border border-hairline bg-surface-1 px-3 py-2.5" data-testid="report-history-preamble">
      <div className="flex flex-wrap items-center gap-x-2 gap-y-1">
        <History aria-hidden="true" className="size-4 text-info" />
        <span className="text-ui font-semibold text-ink">历史查阅</span>
        <span className="saker-nums text-[11px] text-ink-3">当时交付了什么 · 冻结于 {fmtTime(generated)}</span>
      </div>
      <p className="text-[12px] leading-relaxed text-ink-2">
        以下是生成当时冻结的正文与快照，不随当前账本改写。当前是否适用，见上方「引用依据变化」与「项目新进展」。
      </p>
      {integrityOk ? (
        <div className="flex flex-wrap gap-2">
          <Button asChild size="xs" variant="outline">
            <a href={api.reportHistoryFileURL(meta.id, 'index.md')} target="_blank" rel="noreferrer">
              打开历史正文 <ArrowUpRight aria-hidden="true" className="size-3" />
            </a>
          </Button>
          <Button asChild size="xs" variant="ghost">
            <a href={api.reportHistoryFileURL(meta.id, 'snapshot.json')} target="_blank" rel="noreferrer">
              打开历史快照 <ArrowUpRight aria-hidden="true" className="size-3" />
            </a>
          </Button>
        </div>
      ) : (
        <p className="text-[11px] leading-relaxed text-warning">
          文件完整性未通过或无法核对：不提供历史正文/快照的原样打开，也不会用当前账本补写历史。
        </p>
      )}
    </div>
  )
}

function CurrentPreamble({ availability, meta }: { availability: ReportAvailabilityView; meta: ReportMeta }) {
  const current = availability.current
  const caveats: string[] = []
  if (!current.consistent) caveats.push('未与当前账本完全核对一致')
  else if (!current.latest) caveats.push('不是最新交付')
  return (
    <div className="space-y-2 rounded-xl border border-hairline bg-surface-1 px-3 py-2.5" data-testid="report-current-preamble">
      <div className="flex flex-wrap items-center gap-x-2 gap-y-1">
        <ShieldCheck aria-hidden="true" className="size-4 text-success" />
        <span className="text-ui font-semibold text-ink">当前交付</span>
        <span className="text-[11px] text-ink-3">
          现在还适用吗 · 可下载{current.latest ? ' · 最新' : ''}{current.consistent ? ' · 与当前账本核对一致' : ''}
        </span>
      </div>
      {caveats.length > 0 && (
        <Callout tone="warning" data-testid="report-current-caveat">
          <div className="font-medium">当前交付可下载，但{caveats.join('、')}</div>
          <p className="mt-1 saker-break">{current.headline}</p>
          {current.detail && <p className="mt-1 saker-break">{current.detail}</p>}
          {current.reasons.length > 0 && (
            <p className="mt-1 saker-break font-mono text-[11px] text-ink-3">原因代码：{current.reasons.join('、')}</p>
          )}
          <p className="mt-1">下载前请先核对上方「引用依据变化」「项目新进展」与未知项，不要把它当作已核对一致的当前结论。</p>
        </Callout>
      )}
      <div className="flex flex-wrap gap-2">
        <Button asChild size="xs" variant="outline">
          <a href={api.reportFileURL(meta.id, 'index.md')} target="_blank" rel="noreferrer">
            打开当前正文 <ArrowUpRight aria-hidden="true" className="size-3" />
          </a>
        </Button>
        <Button asChild size="xs" variant="ghost">
          <a href={api.reportFileURL(meta.id, 'checks.json')} target="_blank" rel="noreferrer">查看交付校验</a>
        </Button>
      </div>
    </div>
  )
}

function CurrentUnavailable({
  availability,
  onOpenFact,
}: {
  availability: ReportAvailabilityView
  onOpenFact?: (id: string, claimVersion?: number) => void
}) {
  const current = availability.current
  return (
    <div className="space-y-3" data-testid="report-current-unavailable">
      <Callout tone="warning">
        <div className="font-medium">当前交付不可用</div>
        <p className="mt-1 saker-break leading-relaxed">{current.headline}</p>
        {current.detail && <p className="mt-1 saker-break leading-relaxed text-ink-3">{current.detail}</p>}
        {current.reasons.length > 0 && (
          <p className="mt-1 saker-break font-mono text-[11px] text-ink-3">原因代码：{current.reasons.join('、')}</p>
        )}
        <p className="mt-1 leading-relaxed">
          当前交付只通过完整报告提供下载；过时、校验未通过、副本缺失或被改动时不会提供下载，也不会从工作目录静默替换。
          历史记录仍按冻结材料保留，能否查阅见「历史查阅」页签。
        </p>
      </Callout>
      {current.affected.length > 0 && (
        <div className="text-xs">
          <div className="mb-1 text-ink-3">受影响的事实：</div>
          <div className="flex flex-wrap gap-1.5">
            {current.affected.map((id) => (
              <FactRef key={id} id={id} onOpenFact={onOpenFact} />
            ))}
          </div>
        </div>
      )}
    </div>
  )
}

function FailedChecks({ checks }: { checks: ReportCheck[] }) {
  return (
    <div>
      <div className="saker-eyebrow mb-1.5">未通过的校验</div>
      <ul className="space-y-1">
        {checks.map((c, i) => (
          <li key={i} className="flex items-start gap-1.5 text-[12px] leading-5">
            <XCircle className="mt-0.5 h-3 w-3 shrink-0 text-destructive" />
            <span className="font-mono text-ink">{c.rule}</span>
            {c.detail && <span className="text-ink-3">{c.detail}</span>}
          </li>
        ))}
      </ul>
    </div>
  )
}

function ReportBodyContent({
  report,
  mode,
  onOpenFact,
}: {
  report: ReportMeta
  mode: 'current' | 'history'
  onOpenFact?: (id: string, claimVersion?: number) => void
}) {
  const historyMode = mode === 'history'
  const readBody = historyMode || report.status === 'ready'
  const doc = useLoad<ReportBody>(async () => {
    try {
      return {
        text: historyMode
          ? await api.reportHistoryFileText(report.id, 'index.md')
          : await api.reportFileText(report.id, 'index.md'),
      }
    } catch (e) {
      if (e instanceof ApiError && e.status === 409) return { refused: e.message }
      throw e
    }
  }, [report.id, report.status, historyMode])
  const failedChecks = (report.checks ?? []).filter((c) => !c.ok)
  const findings = useLoad<ReportFinding[]>(
    () => readBody
      ? (historyMode ? api.reportHistoryFindings(report.id) : api.reportFindings(report.id))
      : Promise.resolve([]),
    [report.id, report.status, historyMode, readBody],
  )
  const hasFindings = (findings.data?.length ?? 0) > 0
  const findingsLoaded = findings.data !== undefined && !findings.loading && !findings.error
  const readSources = readBody && hasFindings
  const sources = useLoad(
    () => readSources
      ? (historyMode ? api.reportHistorySnapshot(report.id) : api.reportSnapshot(report.id)).then(indexReportSources)
      : Promise.resolve(undefined),
    [report.id, readSources, historyMode],
  )
  const fileURL = historyMode ? api.reportHistoryFileURL : api.reportFileURL

  return (
    <div className="space-y-4">
      {doc.loading && <SkeletonList count={6} />}
      {doc.error && (
        <Callout tone="destructive">
          {doc.error}
          <Button size="xs" variant="outline" className="ml-2" onClick={doc.reload}>
            重试
          </Button>
        </Callout>
      )}
      {doc.data?.refused && (
        <div className="space-y-3">
          <Callout tone="warning">
            <div className="font-medium">{historyMode ? '历史正文不可读' : '正文不对外提供'}</div>
            <p className="mt-1 leading-relaxed">{doc.data.refused}</p>
          </Callout>
          {failedChecks.length > 0 && <FailedChecks checks={failedChecks} />}
        </div>
      )}
      {doc.data?.text && (
        <>
          {hasFindings || (findings.loading && report.findings > 0) ? (
            <details className="group rounded-xl border border-hairline bg-surface-1">
              <summary className="flex cursor-pointer list-none items-center gap-2 rounded-xl px-4 py-3 text-sm font-medium text-ink hover:bg-surface-2 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-ring/50 [&::-webkit-details-marker]:hidden">
                <FileText aria-hidden="true" className="size-4 text-ink-3" />
                Markdown 正文
                <ChevronDown aria-hidden="true" className="ml-auto size-4 text-ink-3 transition-transform group-open:rotate-180" />
              </summary>
              <div className="border-t border-hairline px-4 py-3"><MiniMarkdown text={doc.data.text} /></div>
            </details>
          ) : <MiniMarkdown text={doc.data.text} />}
          {findings.loading && report.findings > 0 && <SkeletonList count={3} />}
          {findingsLoaded && !hasFindings && readBody && (
            <Callout tone="info" data-testid="report-zero-findings">
              <div className="font-medium">本次没有可收录的发现</div>
              <p className="mt-1 text-[12px] leading-relaxed">
                发现清单为 0 条是有效交付，不是读取失败，也不代表不存在问题。范围、已观察结果、可复查材料、局限与未覆盖项见{historyMode ? '历史' : ''} Markdown 正文。
              </p>
              {report.counts && (
                <p className="mt-1 text-[12px] leading-relaxed text-ink-2">
                  本次评估材料：评估依据 {fmtInt(report.counts.basis)} 条、线索 {fmtInt(report.counts.clues)} 条、可收录发现 0 条{report.counts.withdrawn ? `，另有已撤回 ${fmtInt(report.counts.withdrawn)} 条` : ''}。
                </p>
              )}
            </Callout>
          )}
          {readBody && hasFindings && (
            <section className="space-y-3" aria-label="报告条目">
              <h3 className="saker-section-title">报告条目</h3>
              <p className="text-[12px] leading-relaxed text-ink-3">
                交付检查只核对结构：来源覆盖、断言版本、核验记录副本、证据副本摘要与条目字段非空。
                正文是否完整、文义是否正确、是否已脱敏不在机械检查范围内；结构通过不等于内容正确。
              </p>
              {sources.error && (
                <Callout tone="warning">
                  <span className="saker-break">报告快照读取失败：{sources.error}。来源仍可按事实 ID 查看。</span>
                  <Button size="xs" variant="outline" className="ml-2" onClick={sources.reload} disabled={sources.loading || sources.refreshing}>重试快照</Button>
                </Callout>
              )}
              <ul className="space-y-3">
                {(findings.data ?? []).map((finding, index) => (
                  <ReportFindingItem
                    key={finding.fact || index}
                    finding={finding}
                    reportID={report.id}
                    sources={sources.data}
                    onOpenFact={onOpenFact}
                    fileURL={fileURL}
                  />
                ))}
              </ul>
            </section>
          )}
          {findings.error && (
            <Callout tone="warning">
              条目读取失败（{findings.error}）
              <Button size="xs" variant="outline" className="ml-2" onClick={findings.reload}>重试</Button>
            </Callout>
          )}
        </>
      )}
    </div>
  )
}

function ReportFindingItem({
  finding,
  reportID,
  sources,
  onOpenFact,
  fileURL = api.reportFileURL,
}: {
  finding: ReportFinding
  reportID: string
  sources?: ReadonlyMap<string, ReportSource>
  onOpenFact?: (id: string, claimVersion?: number) => void
  fileURL?: (reportID: string, path: string) => string
}) {
  const citations = [finding, ...(finding.merged ?? [])]
  return (
    <li className="rounded-xl border border-hairline bg-surface-1 p-4 sm:p-5" data-testid="report-finding">
      <div className="flex flex-wrap items-start justify-between gap-x-3 gap-y-1.5">
        <h4 className="saker-break min-w-0 text-base font-semibold leading-snug text-ink">
          {finding.title || finding.fact || '（没有标题）'}
        </h4>
        {citations.length > 1 && <Badge size="sm" variant="secondary">{citations.length} 条来源事实</Badge>}
      </div>
      <dl className="saker-reading-copy mt-3 space-y-3 text-[13px] leading-relaxed">
        <div>
          <dt className="sr-only">描述</dt>
          <dd className="saker-break whitespace-pre-wrap text-ink">{finding.description || '（未写描述）'}</dd>
        </div>
        <div>
          <dt className="mb-1 text-xs font-medium text-ink-3">验证记录</dt>
          <dd className="saker-break whitespace-pre-wrap text-ink-2">{finding.reproduction || '（没有验证记录）'}</dd>
        </div>
      </dl>
      <ul className="mt-4 divide-y divide-hairline rounded-lg border border-hairline bg-surface-2/45" aria-label="来源事实">
        {citations.map((citation, index) => (
          <ReportCitationItem
            key={citation.fact || index}
            citation={citation}
            reportID={reportID}
            sourceTitle={reportSourceTitle(sources, citation)}
            sourceReviewGap={reportSourceReviewGap(sources, citation)}
            onOpenFact={onOpenFact}
            fileURL={fileURL}
          />
        ))}
      </ul>
    </li>
  )
}

function ReportCitationItem({
  citation,
  reportID,
  sourceTitle,
  sourceReviewGap,
  onOpenFact,
  fileURL = api.reportFileURL,
}: {
  citation: ReportFindingCitation
  reportID: string
  sourceTitle?: string
  sourceReviewGap?: string
  onOpenFact?: (id: string, claimVersion?: number) => void
  fileURL?: (reportID: string, path: string) => string
}) {
  const evidence = citation.evidence ?? []
  const review = citation.review
  return (
    <li className="min-w-0 px-3 py-3">
      <div className="space-y-1">
        {citation.fact && <FactRef id={citation.fact} title={sourceTitle} version={citation.fact_claim_version} onOpenFact={onOpenFact} />}
        <div className="flex flex-wrap items-center gap-x-2 gap-y-1 text-xs text-ink-3">
          {sourceTitle && <span className="saker-break font-mono">{citation.fact}</span>}
          <Badge variant="outline" size="sm">{citation.fact_claim_version ? `断言 v${citation.fact_claim_version}` : '断言版本未知'}</Badge>
        </div>
      </div>
      <dl className="mt-2 space-y-2 text-xs leading-5">
        <div className="grid grid-cols-[3.75rem_minmax(0,1fr)] items-baseline gap-x-2">
          <dt className="text-ink-3">证据文件</dt>
          <dd className="min-w-0">
            {evidence.length === 0 ? (
              <span className="text-ink-3">（没有引用证据文件）</span>
            ) : (
              <span className="flex flex-wrap gap-1.5">
                {evidence.map((path) => (
                  <a
                    key={path}
                    className="inline-flex min-w-0 max-w-full items-center gap-1.5 rounded border border-hairline bg-surface-1 px-2 py-0.5 text-caption text-ink hover:text-primary focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring/50"
                    href={fileURL(reportID, path)}
                    target="_blank"
                    rel="noreferrer"
                    title={path}
                  >
                    <FileText aria-hidden="true" className="size-3 shrink-0" />
                    <span className="saker-break min-w-0">{reportEvidenceFileName(path)}</span>
                  </a>
                ))}
              </span>
            )}
          </dd>
        </div>
        <div className="grid grid-cols-[3.75rem_minmax(0,1fr)] items-baseline gap-x-2">
          <dt className="text-ink-3">核验记录</dt>
          <dd className="flex min-w-0 flex-wrap items-baseline gap-x-2 gap-y-1">
            {review ? (
              <>
                <StatusIndicator compact status={statusKind(review.verdict)} label={reviewVerdictWord(review)} />
                <span className="saker-nums font-mono text-[11px] text-ink-3">{fmtTime(review.at)}</span>
                <span className="text-xs text-ink-3">
                  {review.claim_version ? `断言 v${review.claim_version}` : '断言版本未记录'}
                </span>
                {review.verifier_run && (
                  <span className="saker-break font-mono text-[11px] text-ink-3">运行 {review.verifier_run}</span>
                )}
                {review.by && <span className="text-xs text-ink-3">由 {review.by}</span>}
                {review.notes ? (
                  <span className="saker-break basis-full text-xs leading-relaxed text-ink-3">{review.notes}</span>
                ) : review.verdict === 'pass' && !review.diagnostic ? (
                  <span className="saker-break basis-full text-xs leading-relaxed text-warning">
                    依据缺口：这次 pass 没有写理由或证明。
                  </span>
                ) : null}
                {review.diagnostic && (
                  <span className="saker-break basis-full rounded border border-warning/30 bg-warning/[0.06] px-1.5 py-0.5 text-xs leading-relaxed text-ink-2">
                    平台诊断（不是复核者的说明）：{review.diagnostic}
                  </span>
                )}
              </>
            ) : (
              <span className="text-ink-3">尚无核验记录</span>
            )}
            {!review && sourceReviewGap && (
              <span className="saker-break basis-full text-xs leading-relaxed text-ink-3">
                快照标明：{sourceReviewGap}
              </span>
            )}
          </dd>
        </div>
      </dl>
    </li>
  )
}

function reviewVerdictWord(review: ReviewRecord): string {
  return `${review.verdict}（${statusLabel(review.verdict)}）`
}
