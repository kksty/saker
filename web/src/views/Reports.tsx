import { errorText } from '@/lib/error-text'
import { useEffect, useRef, useState } from 'react'
import { ArrowUpRight, ChevronDown, Download, FileText, Plus, XCircle } from 'lucide-react'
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
import { evidenceProblems, factHref, indexReportSources, precheckVerdict, reportEvidenceFileName, reportSourceReviewGap, reportSourceTitle, unreportedView, withReportParam } from '@/lib/report-trace'
import type { EvidenceProblemView, ReportSource } from '@/lib/report-trace'
import { useSessionState } from '@/lib/session-state'
import type { ReportFinding, ReportFindingCitation, ReportMeta, ReportPrecheck, ReviewRecord } from '@/lib/types'

function reportRunHref(runID?: string) {
  return runID ? `?view=runs&run=${encodeURIComponent(runID)}` : '?view=runs'
}

export function Reports({
  onOpenFact,
}: {
  /** Open one fact's claim/review/evidence panel (the trace's second hop). */
  onOpenFact?: (factID: string) => void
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
        // A produced report is not the same as a deliverable one: only `ready`
        // has a body to view or download. Say which state it landed in instead
        // of calling every non-ready outcome a generation failure.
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
  // The reason a precheck read failed. Kept apart from the generic poll error:
  // this one stops generation until the operator chooses retry or proceed.
  const [precheckIssue, setPrecheckIssue] = useState('')
  // Generation-time evidence problems: the same verification the report itself
  // runs, shown before a run is queued so a missing original or altered digest
  // names its evidence id and facts first.
  const [evidenceIssue, setEvidenceIssue] = useState<EvidenceProblemView[]>([])
  const queueLock = useRef(false)

  /** Queue the actual report run (the "生成报告" path, and "仍然生成"). */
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
        // The generation path asks for the full check; the 4 s poll above stays
        // on the light count so a large evidence set is not re-hashed forever.
        precheck = await api.reportPrecheckEvidence()
      } catch (e) {
        readError = errorText(e)
      }
      // Three states, not two: 预检不可用 must be shown and decided by the
      // operator. Generating on a failed read would hide the very check that
      // says which conclusions cannot land (and which facts no report cites).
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
      // Evidence problems are blocking facts about the deliverable, not advice:
      // the final generation would refuse for the same reason, so stop here and
      // name the evidence and the conclusions it supports.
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
  // The open preview is a record (`?report=`), not local state: Back from a
  // finding's fact has to land on the same report, and a copied URL has to open
  // it. An id the current read does not know is reported, never swapped for the
  // first row.
  const openedID = new URLSearchParams(location.search).get('report') ?? ''
  const opened = openedID ? rows.find((row) => row.id === openedID) : undefined
  const openedMissing =
    Boolean(openedID) && !opened && !list.loading && !list.error
  // The polled precheck is the page's read of the same answer the generate path
  // asks for: one verdict type, so the panel and the button cannot disagree.
  const verdict = precheckVerdict(progress.data, progress.error)
  const unreported = unreportedView(progress.data)

  /** Open/close one preview without leaving the view (`report` record param). */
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
        <Button size="sm" onClick={generate} disabled={busy || !!generating || !!pendingReport}>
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

      {/* A failed precheck read is a decision point, not a silent fallback: the
          operator either retries the check or says "generate anyway". */}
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
              {!unreported.present ? (
                <p className="text-xs text-ink-3" data-testid="unreported-absent">当前接口未提供待收录清单。</p>
              ) : unreported.total === 0 ? (
                <p className="text-xs text-ink-3" data-testid="unreported-empty">
                  {verdict.precheck.reportable ? '当前断言均已收录。' : '账本暂无可收录的事实。'}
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

      {/* The open sheet follows the list's current status, not the snapshot it
          was opened with: `stale` is recomputed on every read, so a preview left
          open while the ledger moves has to turn into the refusal. */}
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
            title="打开报告预览"
            data-report-id={report.id}
            aria-expanded={open}
            className="saker-break rounded text-left text-[13px] font-semibold leading-5 text-ink hover:text-primary focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring/50"
          >
            <time dateTime={report.created_at} className="saker-nums">报告 · {fmtTime(report.created_at)}</time>
          </button>
          <div className="mt-0.5 flex flex-wrap items-center gap-x-3 gap-y-0.5 text-xs text-ink-3">
            <span className="saker-break font-mono text-[11px]">{report.id}</span>
            {report.status !== 'draft' && <span className="saker-nums">{fmtInt(report.findings)} 个条目</span>}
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
        <ReportFileAction report={report} />
      </div>
    </li>
  )
}

function ReportFileAction({ report, featured = false }: { report: ReportMeta; featured?: boolean }) {
  if (report.status === 'draft') return null
  const ready = report.status === 'ready'
  const file = ready ? 'index.md' : 'checks.json'
  const label = ready ? '下载 Markdown' : '查看校验'
  const Icon = ready ? Download : FileText
  return (
    <Button asChild size={featured ? 'sm' : 'xs'} variant={featured ? 'outline' : 'ghost'}>
      <a href={api.reportFileURL(report.id, file)} target="_blank" rel="noreferrer" title={file}>
        <Icon aria-hidden="true" className="size-3.5" /> {label}
      </a>
    </Button>
  )
}

/**
 * One fact id, and the only way the report reaches the ledger: the link carries
 * a real address (`?view=graph&fact=`), and the in-app handler makes it instant.
 * A middle click or a copied URL still works when no handler is wired.
 */
function FactRef({ id, title, onOpenFact }: { id: string; title?: string; onOpenFact?: (id: string) => void }) {
  return (
    <a
      href={factHref(id)}
      onClick={(event) => {
        if (!onOpenFact || event.button !== 0 || event.metaKey || event.ctrlKey || event.shiftKey || event.altKey) return
        event.preventDefault()
        onOpenFact(id)
      }}
      title={`打开事实 ${id} 的断言版本、复核与原始证据`}
      className={`inline-flex min-w-0 max-w-full items-baseline gap-1 rounded underline-offset-2 transition-colors hover:text-primary hover:underline focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring/50 ${title ? 'text-caption font-medium text-ink' : 'font-mono text-[11px] text-ink-3'}`}
    >
      <span className="saker-break min-w-0">{title || id}</span>
      <ArrowUpRight aria-hidden="true" className="size-3 shrink-0 self-center" />
    </a>
  )
}

/**
 * A report body either arrives as markdown or as the server's reason for
 * withholding it. 409 is the delivery gate (still generating, checks failed,
 * ledger moved since generation) — reading it as a transport failure would hide
 * the gate, so the two outcomes stay distinct here.
 */
type ReportBody = { text: string; refused?: undefined } | { text?: undefined; refused: string }

function ReportSheet({
  report,
  onOpenChange,
  onOpenFact,
}: {
  report: ReportMeta | null
  onOpenChange: (v: boolean) => void
  onOpenFact?: (id: string) => void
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
        {/* Discard cached content as soon as the report or its status changes. */}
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

function ReportSheetBody({ report, onOpenFact }: { report: ReportMeta; onOpenFact?: (id: string) => void }) {
  const doc = useLoad<ReportBody>(async () => {
    try {
      return { text: await api.reportFileText(report.id, 'index.md') }
    } catch (e) {
      if (e instanceof ApiError && e.status === 409) return { refused: e.message }
      throw e
    }
  }, [report.id, report.status])
  const failedChecks = (report.checks ?? []).filter((c) => !c.ok)
  // Only a ready report has findings.json readable.
  const findings = useLoad<ReportFinding[]>(
    () => report.status === 'ready' ? api.reportFindings(report.id) : Promise.resolve([]),
    [report.id, report.status],
  )
  const hasFindings = (findings.data?.length ?? 0) > 0
  const readSources = report.status === 'ready' && hasFindings
  const sources = useLoad(
    () => readSources ? api.reportSnapshot(report.id).then(indexReportSources) : Promise.resolve(undefined),
    [report.id, readSources],
  )

  return (
    <ScrollArea className="min-h-0 flex-1 bg-background/50">
      <div className="px-4 py-4 sm:px-6 sm:py-5">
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
              <div className="font-medium">正文不对外提供</div>
              <p className="mt-1 leading-relaxed">{doc.data.refused}</p>
            </Callout>
            {failedChecks.length > 0 && (
              <div>
                <div className="saker-eyebrow mb-1.5">未通过的校验</div>
                <ul className="space-y-1">
                  {failedChecks.map((c, i) => (
                    <li key={i} className="flex items-start gap-1.5 text-[12px] leading-5">
                      <XCircle className="mt-0.5 h-3 w-3 shrink-0 text-destructive" />
                      <span className="font-mono text-ink">{c.rule}</span>
                      {c.detail && <span className="text-ink-3">{c.detail}</span>}
                    </li>
                  ))}
                </ul>
              </div>
            )}
          </div>
        )}
        {doc.data?.text && (
          <div className="space-y-4">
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
            {report.status === 'ready' && hasFindings && (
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
          </div>
        )}
      </div>
    </ScrollArea>
  )
}

function ReportFindingItem({
  finding,
  reportID,
  sources,
  onOpenFact,
}: {
  finding: ReportFinding
  reportID: string
  sources?: ReadonlyMap<string, ReportSource>
  onOpenFact?: (id: string) => void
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
}: {
  citation: ReportFindingCitation
  reportID: string
  sourceTitle?: string
  sourceReviewGap?: string
  onOpenFact?: (id: string) => void
}) {
  const evidence = citation.evidence ?? []
  const review = citation.review
  return (
    <li className="min-w-0 px-3 py-3">
      <div className="space-y-1">
        {citation.fact && <FactRef id={citation.fact} title={sourceTitle} onOpenFact={onOpenFact} />}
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
                    href={api.reportFileURL(reportID, path)}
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
                  // A pass with no notes/proof states no basis. The record is
                  // still the verdict; the gap is shown as a gap, never filled in.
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

/** The verdict stays a word (`pass` / `needs_evidence` / `reject`): the badge
 *  adds the operator-facing translation but never replaces the recorded value. */
function reviewVerdictWord(review: ReviewRecord): string {
  return `${review.verdict}（${statusLabel(review.verdict)}）`
}
