import { useEffect, useMemo, useState } from 'react'
import {
  Activity,
  ChevronDown,
  CircleAlert,
  CircleDashed,
  Crosshair,
  FileText,
  Flag,
  Gauge,
  RefreshCw,
  RotateCcw,
  Square,
  Terminal,
  Waypoints,
} from 'lucide-react'
import { Badge, Button, Callout, EmptyState, ListRow, Meter, SkeletonCard, Spinner, StatusIndicator, Textarea } from '@cyber/ui'
import { cn } from '@cyber/theme'
import { Page, pageGutter } from '@/components/Page'
import { WorkspaceSidebar } from '@/components/WorkspaceSidebar'
import { DoneDeclaredBadge } from '@/components/DoneDeclaredBadge'
import { IntentPlanEditor } from '@/components/IntentPlanEditor'
import { RetryIntentDialog } from '@/components/RetryIntentDialog'
import { StopIntentButton } from '@/components/StopIntentButton'
import { StopIntentDialog, type StopTarget } from '@/components/StopIntentDialog'
import { api, formatIntentActionError } from '@/lib/api'
import {
  COVERAGE_BLIND_PREVIEW,
  COVERAGE_EMPTY_TEXT,
  coverageBlindPreview,
  coverageConditionLabel,
  coverageDiscovered,
  coverageReadError,
  coverageSummaryText,
  fetchCoverage,
} from '@/lib/coverage'
import { PHASE_LABEL, isPhaseActive, phaseDetail, phaseOf } from '@/lib/decider'
import {
  cancelCauseText,
  fmtDuration,
  fmtInt,
  fmtTime,
  hasBrokenPremise,
  intentStopDetail,
  intentStopLabel,
  intentWaitText,
  intentWaitWakeLabel,
  isIntentStopped,
  isLastRunFailed,
  kindVariant,
  oneLine,
  runCancelDetail,
  runCancelReason,
  runStatusLabel,
  shortID,
  statusLabel,
  stopActorLabel,
} from '@/lib/format'
import { useConsoleLocation, usePoll } from '@/lib/hooks'
import type { AsyncState } from '@/lib/hooks'
import { parkedPremisesReady, premiseBlockers, summarizeIntentFacts } from '@/lib/intent-detail'
import { doneDeclaredByShort, doneDeclaredDetail } from '@/lib/settle'
import { navigate } from '@/lib/navigation'
import { findGoal } from '@/lib/record-links'
import type {
  BoardResponse,
  CoverageResponse,
  FrontierItem,
  Goal,
  Intent,
  Run,
  RunPulse,
} from '@/lib/types'

/**
 * Each row represents one intent and links to the latest run's record.
 * Support runs are counted separately. Runs with a missing intent are shown
 * as ledger inconsistencies so they remain visible to the operator.
 */
export function ProjectState({
  boardState,
  onNavigate,
  onOpenIntent,
  onOpenRun,
  onOpenFact,
}: {
  /** The shell's board poll. The page rendered its own copy of the same poll,
   *  which sent GET /api/board twice per period; one read now feeds the shell
   *  chrome and this page, and refresh requests go back through its reload. */
  boardState: AsyncState<BoardResponse>
  /** Switch the console view (?view=…). */
  onNavigate?: (view: string) => void
  /** Open one direction in the graph. */
  onOpenIntent?: (id: string) => void
  /** Open one run in the run ledger. */
  onOpenRun?: (id: string) => void
  /** Open one fact on the graph (a goal receipt's cited/changed facts). */
  onOpenFact?: (id: string) => void
}) {
  const board = boardState
  const intents = usePoll(api.intents, 4000)
  const runs = usePoll(api.runs, 4000)
  // The scope cells are a read over the ledger, not a scan: this panel only
  // shows what the facts/evidence already recorded. The operation's own poll
  // keeps it independent of the board payload (and of the intent selection).
  const coverage = usePoll(
    () => fetchCoverage({ layer: 'blind', limit: COVERAGE_BLIND_PREVIEW }),
    8000,
  )
  // Deep link from the run ledger: ?view=state&intent=<id>. The URL is the
  // route, so the selection starts from it instead of always landing on the
  // first row of the roster.
  const location = useConsoleLocation()
  const picked = new URLSearchParams(location.search).get('intent') ?? ''
  // Deep link from the inbox: ?view=state&goal=<id> opens one goal's receipt —
  // the record whose cited facts changed after the seal. Read-only: the receipt
  // is historical and is never rewritten here.
  const focusedGoalID = new URLSearchParams(location.search).get('goal') ?? ''
  const goalList = usePoll(
    () => (focusedGoalID ? api.goals() : Promise.resolve([])),
    focusedGoalID ? 8000 : 0,
    [focusedGoalID],
  )
  const [sidebarOpen, setSidebarOpen] = useState(false)
  // Stop/park and retry dialogs; actionNote surfaces reopen/continue feedback or
  // 409 refusals such as stopped_by_operator.
  const [stopTarget, setStopTarget] = useState<StopTarget | null>(null)
  const [retryTarget, setRetryTarget] = useState<StopTarget | null>(null)
  const [actionError, setActionError] = useState('')

  const allRuns = runs.data ?? []
  const unitList = useMemo(
    () => buildUnits(intents.data ?? [], allRuns, board.data),
    [intents.data, allRuns, board.data],
  )
  const grouped = useMemo(() => groupUnits(unitList), [unitList])
  const support = useMemo(() => supportCounts(allRuns), [allRuns])
  const orphans = useMemo(() => orphanRuns(intents.data ?? [], allRuns), [intents.data, allRuns])
  // Working view order excludes parked intents; parked directions live in their
  // own collapsible list and are only default-selected when no working intent
  // exists (an explicit ?intent=<id> deep-link still selects any intent).
  const workOrdered = useMemo(
    () => WORK_GROUP_ORDER.flatMap((key) => sortGroup(key, grouped[key])),
    [grouped],
  )
  const parkedOrdered = useMemo(() => sortGroup('parked', grouped.parked), [grouped])
  const ordered = useMemo(() => [...workOrdered, ...parkedOrdered], [workOrdered, parkedOrdered])
  const selected = ordered.find((u) => u.intent.id === picked) ?? workOrdered[0] ?? parkedOrdered[0]
  const latestRun = selected?.latest

  /** Selection is deep-linkable: the run page links here with ?intent=<id>. */
  function pickIntent(id: string) {
    const params = new URLSearchParams(window.location.search)
    params.set('view', 'state')
    params.set('intent', id)
    navigate(`${window.location.pathname}?${params.toString()}`)
  }

  const loading = board.loading || intents.loading || runs.loading
  const refreshing = board.refreshing || intents.refreshing || runs.refreshing
  const retry = () => { board.reload(); intents.reload(); runs.reload(); coverage.reload() }

  async function reopenIntent(id: string) {
    setActionError('')
    try {
      await api.reopenIntent(id)
      pickIntent(id)
      retry()
    } catch (e) {
      setActionError(formatIntentActionError(e))
    }
  }

  async function continueIntent(id: string) {
    setActionError('')
    try {
      await api.continueIntent(id)
      pickIntent(id)
      retry()
    } catch (e) {
      setActionError(formatIntentActionError(e))
    }
  }
  const error = board.error ?? intents.error ?? runs.error

  return (
    <Page
      title="状态"
      subtitle="查看意图现状、等待原因、关联事实与最近一次运行。"
      meta={<LiveBadge board={board.data} unavailable={!!error || loading} />}
      scroll={false}
      className="@container"
    >
      <div className={cn('flex h-full min-h-0 flex-col gap-3 overflow-y-auto overscroll-contain py-4 sm:py-5 @3xl:overflow-hidden', pageGutter)}>
        {error && (
          <Callout tone="destructive" className="shrink-0" icon={<CircleAlert className="h-4 w-4" />}>
            <div className="flex flex-wrap items-center gap-2">
              <span className="text-[12px] leading-relaxed">
                更新失败，当前数据可能已过期。
                {board.updatedAt && `上次状态更新：${fmtTime(new Date(board.updatedAt).toISOString())}`}
              </span>
              <Button size="xs" variant="outline" disabled={loading || refreshing} onClick={retry}>
                {refreshing ? (
                  <>
                    <Spinner size="sm" className="mr-1.5" />
                    重试中…
                  </>
                ) : (
                  '重试更新'
                )}
              </Button>
            </div>
            <details className="mt-1.5 text-[11px] text-ink-3">
              <summary className="cursor-pointer">错误详情</summary>
              <div className="saker-break mt-1">{error}</div>
            </details>
          </Callout>
        )}
        {focusedGoalID && (
          <GoalReceiptPanel
            goalID={focusedGoalID}
            goals={goalList.data}
            loading={goalList.loading}
            error={goalList.error}
            onOpenFact={onOpenFact}
            onClose={() => {
              const params = new URLSearchParams(window.location.search)
              params.delete('goal')
              navigate(`${window.location.pathname}${params.toString() ? `?${params}` : ''}`)
            }}
          />
        )}
        <CoveragePanel state={coverage} />
        {loading ? (
          <div className="min-h-0 flex-1 space-y-3" aria-busy="true">
            <SkeletonCard />
            <div className="grid min-h-0 grid-cols-1 gap-3 @3xl:grid-cols-[minmax(264px,29%)_minmax(0,1fr)]">
              <SkeletonCard />
              <SkeletonCard />
            </div>
          </div>
        ) : (
          <>
            {unitList.length === 0 && orphans.length === 0 ? (
              // One empty message, not two: with no directions there is no roster
              // and no case, and the split panes would just repeat themselves.
              <div className="saker-panel min-h-0 flex-1 rounded-xl">
                <EmptyState
                  icon={Gauge}
                  title={error ? '暂时无法读取意图状态' : '项目还没有意图'}
                  description={
                    error
                      ? '请重试读取，恢复连接后会自动更新。'
                      : '首次派发后，这里会显示意图的状态、关联事实与运行摘要。'
                  }
                  action={
                    error ? (
                      <Button size="sm" variant="outline" onClick={retry} disabled={refreshing}>
                        重试读取
                      </Button>
                    ) : (
                      <Button size="sm" onClick={() => navigate(`${window.location.pathname}?view=overview#new`)}>
                        新建意图
                      </Button>
                    )
                  }
                />
              </div>
            ) : (
              <div className="grid gap-3 @3xl:min-h-0 @3xl:flex-1 @3xl:grid-cols-[minmax(264px,29%)_minmax(0,1fr)]">
                <WorkspaceSidebar
                  label="意图列表"
                  summary={`${fmtInt(workOrdered.length)} 个意图${parkedOrdered.length > 0 ? ` · ${fmtInt(parkedOrdered.length)} 已停放` : ''}`}
                  expanded={sidebarOpen}
                  onToggle={() => setSidebarOpen(open => !open)}
                >
                  <Roster
                    grouped={grouped}
                    counts={{
                      total: workOrdered.length,
                      parked: parkedOrdered.length,
                      running: board.data?.intents.running ?? 0,
                    }}
                    support={support}
                    board={board.data}
                    selectedID={selected?.intent.id ?? ''}
                    selectedParked={selected?.intent.status === 'parked'}
                    orphans={orphans}
                    onSelect={pickIntent}
                    onNavigate={onNavigate}
                    onStop={setStopTarget}
                    onRetry={setRetryTarget}
                    onReopen={(id) => void reopenIntent(id)}
                    className="max-h-[min(52dvh,24rem)] flex-1 @3xl:max-h-none"
                  />
                </WorkspaceSidebar>
                <UnitDetail
                  unit={selected}
                  run={latestRun}
                  actionError={actionError}
                  onOpenIntent={onOpenIntent}
                  onOpenRun={onOpenRun}
                  onOpenFact={onOpenFact}
                  onRunsChanged={retry}
                  onStop={setStopTarget}
                  onRetry={setRetryTarget}
                  onReopen={(id) => void reopenIntent(id)}
                  onContinue={(id) => void continueIntent(id)}
                  className="min-w-0"
                />
              </div>
            )}
          </>
        )}
      </div>

      <StopIntentDialog
        target={stopTarget}
        onOpenChange={(open) => { if (!open) setStopTarget(null) }}
        onStopped={(_result, target) => {
          pickIntent(target.id)
          retry()
        }}
      />
      <RetryIntentDialog
        open={!!retryTarget}
        intentId={retryTarget?.id ?? ''}
        onOpenChange={(open) => { if (!open) setRetryTarget(null) }}
        onRetried={() => {
          setRetryTarget(null)
          retry()
        }}
      />
    </Page>
  )
}

/**
 * 覆盖与盲区：账本已有事实/证据派生出的作用域 cell。
 *
 * 纯展示：没有「一键补测」、没有固定清单、没有覆盖率。数字来自服务端的
 * 全量计数；读取失败时显示失败而不是 0。空账本只说还没有可派生的 cell，
 * 因为没有被记录的端点对平台仍然是未知的。
 */
function CoveragePanel({ state }: { state: AsyncState<CoverageResponse> }) {
  const data = state.data
  const failed = !!state.error
  const empty = !!data && coverageDiscovered(data) === 0
  const spots = data ? coverageBlindPreview(data) : []

  return (
    <section
      data-testid="state-coverage"
      aria-label="覆盖与盲区"
      className="saker-panel shrink-0 rounded-xl px-4 py-3"
    >
      <div className="flex flex-wrap items-baseline gap-x-3 gap-y-1">
        <div className="saker-eyebrow flex items-center gap-1.5">
          <Crosshair className="h-3.5 w-3.5 text-ink-3" aria-hidden="true" />
          覆盖与盲区
        </div>
        {failed ? (
          <span data-testid="state-coverage-error" className="text-[12px] leading-relaxed text-destructive">
            {coverageReadError(state.error)}
          </span>
        ) : data ? (
          <span data-testid="state-coverage-summary" className="font-mono text-[12px] saker-nums text-ink-2">
            {coverageSummaryText(data)}
          </span>
        ) : (
          <span className="text-[12px] text-ink-3">读取中…</span>
        )}
        <span className="text-[11px] text-ink-3 @3xl:ml-auto">账本派生 · 不是整站枚举</span>
      </div>
      {!failed && data && (
        empty ? (
          <p className="mt-1.5 text-[11px] leading-relaxed text-ink-3">{COVERAGE_EMPTY_TEXT}</p>
        ) : spots.length === 0 ? (
          <p className="mt-1.5 text-[11px] leading-relaxed text-ink-3">已发现的 cell 都有结果。</p>
        ) : (
          <ul
            data-testid="state-coverage-blind-spots"
            className="mt-2 grid gap-1 @3xl:grid-cols-2"
            aria-label="已发现但未测的作用域 cell"
          >
            {spots.map((spot) => (
              <li
                key={spot.key}
                className="flex min-w-0 items-baseline gap-2 rounded-md bg-surface-2/60 px-2 py-1 text-[11px] leading-5"
              >
                <span className="max-w-[42%] shrink-0 truncate font-mono text-ink-2" title={spot.host || '主机未记录'}>
                  {spot.host || '主机未记录'}
                </span>
                <span
                  className="min-w-0 flex-1 truncate font-mono text-ink"
                  title={`${spot.selector_kind} ${spot.selector}`}
                >
                  {spot.selector}
                </span>
                <span
                  className={cn('max-w-[46%] shrink-0 truncate', spot.condition ? 'text-caution' : 'text-ink-3')}
                  title={coverageConditionLabel(spot)}
                >
                  {coverageConditionLabel(spot)}
                </span>
                {/* The waiver is an exact Key; the goal scope dialog takes a
                    pasted Key, so make the copy action explicit instead of
                    asking the operator to read a separator from a title. */}
                <button
                  type="button"
                  className="shrink-0 rounded px-1 text-[10px] text-ink-3 transition-colors hover:bg-surface-3 hover:text-ink"
                  title={`复制盲区 Key（用于目标覆盖范围的豁免）：${spot.key}`}
                  aria-label={`复制盲区 Key ${spot.key}`}
                  onClick={() => { void navigator.clipboard?.writeText(spot.key) }}
                >
                  复制 Key
                </button>
              </li>
            ))}
          </ul>
        )
      )}
      {!failed && data?.note && (
        <p className="mt-1.5 text-[11px] leading-relaxed text-ink-3">{data.note}</p>
      )}
    </section>
  )
}

/** A quiet live marker: 11px ink-3, one dot, no chrome competing with the page. */
function LiveBadge({ board, unavailable }: { board?: BoardResponse; unavailable: boolean }) {
  if (unavailable) {
    return (
      <span role="status" className="inline-flex items-center gap-1.5 text-[11px] text-warning">
        <span className="h-1.5 w-1.5 shrink-0 rounded-full bg-warning" />
        状态待更新
      </span>
    )
  }
  const phase = phaseOf(board?.decider)
  const live = isPhaseActive(phase)
  const label = live ? PHASE_LABEL[phase] ?? phase : phase === 'paused' ? '已暂停' : phase === 'blocked' ? '未就绪' : '空闲'
  return (
    <span
      role="status"
      className="inline-flex items-center gap-1.5 rounded-full border border-hairline bg-surface-2/60 px-2 py-0.5 text-[11px] text-ink-3"
    >
      <span className="relative flex h-1.5 w-1.5">
        {live && <span className="absolute inline-flex h-full w-full motion-safe:animate-ping rounded-full bg-info opacity-60" />}
        <span
          className={cn(
            'relative inline-flex h-1.5 w-1.5 rounded-full',
            live ? 'bg-info' : phase === 'paused' ? 'bg-warning' : phase === 'blocked' ? 'bg-caution' : 'bg-ink-3/50',
          )}
        />
      </span>
      {live ? '实时 · ' : ''}
      {label}
    </span>
  )
}

// ---------------------------------------------------------------------------
// 执行者名单: one row per intent, grouped by what the battlefield needs first.
// ---------------------------------------------------------------------------

function Roster({
  grouped,
  counts,
  support,
  board,
  selectedID,
  selectedParked,
  orphans,
  onSelect,
  onNavigate,
  onStop,
  onRetry,
  onReopen,
  className,
}: {
  grouped: Record<GroupKey, Unit[]>
  counts: { total: number; parked: number; running: number }
  support: SupportCounts
  board?: BoardResponse
  selectedID: string
  selectedParked?: boolean
  orphans: Run[]
  onSelect: (id: string) => void
  onNavigate?: (view: string) => void
  onStop?: (target: StopTarget) => void
  onRetry?: (target: StopTarget) => void
  onReopen?: (id: string) => void
  className?: string
}) {
  const parkedList = sortGroup('parked', grouped.parked)
  return (
    <section
      data-testid="exec-roster"
      className={cn('saker-panel flex min-h-0 flex-col rounded-xl', className)}
    >
      <header className="flex h-11 shrink-0 items-center gap-2 border-b border-hairline px-4">
        <Terminal className="h-4 w-4 shrink-0 text-ink-3" />
        <span className="saker-section-title">意图列表</span>
        <span className="ml-auto font-mono text-[11px] saker-nums text-ink-3">
          {counts.total} 个意图 · {counts.running} 在跑
          {counts.parked > 0 ? ` · ${counts.parked} 已停放` : ''}
        </span>
      </header>

      <div className="min-h-0 flex-1 overflow-y-auto overscroll-contain">
        {counts.total === 0 && parkedList.length === 0 && orphans.length === 0 && (
          <EmptyState
            compact
            icon={Gauge}
            title="还没有执行者"
            description="项目里还没有意图。指挥官/复核/报告的运行是支持运行，不会出现在这里；等指挥官派发第一条意图后，这里按意图显示尝试链。"
          />
        )}
        {counts.total === 0 && parkedList.length > 0 && (
          <div className="px-3 py-3 text-[12px] text-ink-3">
            当前工作视图没有未停放意图；已停放意图在下方「已停放」列表中查看或重开。
          </div>
        )}
        {WORK_GROUP_ORDER.map((key) => {
          const list = sortGroup(key, grouped[key])
          if (list.length === 0) return null
          return (
            <div key={key}>
              <div className="sticky top-0 z-10 flex items-center gap-2 border-b border-hairline/70 bg-card/95 px-3 py-1.5 backdrop-blur">
                <span className={cn('h-1.5 w-1.5 shrink-0 rounded-full', GROUP_DOT[key])} />
                <span className="saker-eyebrow">{GROUP_LABEL[key]}</span>
                <span className="ml-auto font-mono text-[11px] saker-nums text-ink-3">{list.length}</span>
              </div>
              <div className="divide-y divide-hairline/60">
                {list.map((u) => (
                  <UnitRow
                    key={u.intent.id}
                    unit={u}
                    active={selectedID === u.intent.id}
                    onClick={() => onSelect(u.intent.id)}
                    onStop={onStop}
                    onRetry={onRetry}
                  />
                ))}
              </div>
            </div>
          )
        })}

        {parkedList.length > 0 && (
          <details
            data-testid="parked-intents-list"
            open={selectedParked || counts.total === 0 ? true : undefined}
            className="border-t border-hairline"
          >
            <summary className="flex cursor-pointer list-none items-center gap-2 bg-surface-2/40 px-3 py-2 text-[11px] text-ink-3 hover:bg-surface-2 [&::-webkit-details-marker]:hidden">
              <span className={cn('h-1.5 w-1.5 shrink-0 rounded-full', GROUP_DOT.parked)} />
              <span className="saker-eyebrow">已停放（不进工作视图）</span>
              <span className="ml-auto font-mono text-[11px] saker-nums">{parkedList.length}</span>
            </summary>
            <div className="divide-y divide-hairline/60">
              {parkedList.map((u) => (
                <UnitRow
                  key={u.intent.id}
                  unit={u}
                  active={selectedID === u.intent.id}
                  onClick={() => onSelect(u.intent.id)}
                  onReopen={onReopen}
                />
              ))}
            </div>
          </details>
        )}

        {orphans.length > 0 && (
          <div>
            <div className="flex items-center gap-2 border-b border-hairline/70 bg-destructive/[0.06] px-3 py-1.5">
              <CircleAlert className="h-3.5 w-3.5 shrink-0 text-destructive" />
              <span className="saker-eyebrow text-destructive">无主运行（意图不在账本里）</span>
              <span className="ml-auto font-mono text-[11px] saker-nums text-ink-3">{orphans.length}</span>
            </div>
            {orphans.map((r) => (
              <div key={r.id} className="saker-hover-row border-b border-hairline/60 px-3 py-2">
                <div className="flex items-center gap-2">
                  <span className="h-1.5 w-1.5 shrink-0 rounded-full bg-destructive" />
                  <span className="font-mono text-[11px] saker-nums text-ink-3" title={r.id}>
                    {shortID(r.id)}
                  </span>
                  <span className="ml-auto rounded bg-destructive/10 px-1.5 py-0.5 text-[11px] leading-4 text-destructive">
                    {runStatusLabel(r)}
                  </span>
                </div>
                <div className="saker-break mt-1 truncate font-mono text-[11px] text-ink-3">
                  intent_id={r.intent_id || '（空）'} · {fmtTime(r.started_at)}
                </div>
              </div>
            ))}
          </div>
        )}
      </div>

      <footer className="flex shrink-0 flex-wrap items-center gap-x-2 gap-y-0.5 border-t border-hairline px-4 py-2 text-[11px] text-ink-3">
        {/* The 战况 strip is gone; its only unique numbers survive as this one
            line, so support runs are still countable without a dashboard. */}
        <span>
          支持运行 {fmtInt(support.total)}（指挥 {fmtInt(support.commander)} · 复核 {fmtInt(support.verifier)} · 报告{' '}
          {fmtInt(support.report)}）· 目标 {fmtInt(board?.goals.met ?? 0)}/{fmtInt(board?.goals.total ?? 0)}
          {(board?.redispatch?.total ?? 0) > 0 ? ` · 重派 ${fmtInt(board?.redispatch?.total ?? 0)}` : ''}
        </span>
        <button
          type="button"
          className="ml-auto rounded px-1 font-medium text-primary transition-colors hover:text-primary/80 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring/50"
          onClick={() => onNavigate?.('runs')}
        >
          运行页 →
        </button>
      </footer>
    </section>
  )
}

function UnitRow({
  unit,
  active,
  onClick,
  onStop,
  onRetry,
  onReopen,
}: {
  unit: Unit
  active: boolean
  onClick: () => void
  onStop?: (target: StopTarget) => void
  onRetry?: (target: StopTarget) => void
  onReopen?: (id: string) => void
}) {
  const { intent, attempts, latest, live, pulse, frontier } = unit
  // Attempts that actually ran: intent.attempts is the claim count and can be
  // decremented when a run is canceled, so it must not drive this label.
  const attemptCount = attempts.length
  const latestEndedBad = latest && (latest.status === 'failed' || latest.status === 'canceled')
  // Parkable means the server accepts POST /api/intents/{id}/park: pending /
  // running / waiting (settled directions done/parked are excluded).
  const parkable = intent.status === 'pending' || intent.status === 'running' || intent.status === 'waiting'
  // Pending with stop fields (stopped by an actor or last run failed).
  const stoppedPending = isIntentStopped(intent)
  const quiet = pulse ? pulse.idle_seconds : 0
  const lastPulse = pulse ? pulseLine(pulse) : ''

  return (
    <div
      className={cn(
        'flex items-start gap-1 rounded-lg transition-colors',
        active ? 'bg-primary/[0.05]' : 'hover:bg-surface-2 focus-within:bg-surface-2',
      )}
    >
      <div className="min-w-0 flex-1">
    <ListRow
      data-testid={`intent-tab-${intent.id}`}
      data-intent-id={intent.id}
      data-intent-status={intent.status}
      active={active}
      onClick={onClick}
      title={`${intent.title} · ${intent.id}`}
      leading={<span className={cn('mt-1.5 h-1.5 w-1.5 shrink-0 rounded-full', stateDot(intent))} />}
      className="items-start rounded-none px-3 py-2.5 [&>span]:block"
    >
      <div className="flex items-center gap-2">
        <span className={cn('min-w-0 flex-1 truncate text-[12.5px] leading-5', active ? 'font-medium text-ink' : 'text-ink')}>
          {intent.title}
        </span>
        {attemptCount > 1 && (
          <Badge size="sm" variant="muted" className="shrink-0" title={`已派发 ${attemptCount} 次（首派 + 重派）`}>
            ×{attemptCount}
          </Badge>
        )}
        <span className={cn('shrink-0 rounded px-1.5 py-0.5 text-[11px] leading-4', stateTint(intent))}>
          {intentStateLabel(intent)}
        </span>
      </div>
      {/* The id stays put; the reason/time may wrap onto its own line. With a
          250px list pane, one `truncate` span sharing the row with the id and the
          token count was clipped to 78px — the time and the stop reason were
          unreadable even at 1280. */}
      <div className="mt-1 flex flex-wrap items-center gap-x-2 gap-y-0.5 text-[11px] text-ink-3">
        <span className="shrink-0 font-mono saker-nums">{shortID(intent.id)}</span>
        {intent.status === 'done' && intent.done_declared_by && (
          <span className={intent.done_receipt_stale ? 'shrink-0 text-warning' : 'shrink-0'} title={doneDeclaredDetail(intent)}>
            {doneDeclaredByShort(intent.done_declared_by)}
            {intent.done_receipt_stale ? ' · 依据已变' : ''}
          </span>
        )}
        {live && pulse ? (
          <span className={cn('min-w-0 flex-1 basis-[12rem] truncate font-mono saker-nums', quiet >= 180 && 'text-warning')}>
            静默 {fmtIdle(quiet)} · {fmtInt(pulse.events)} ev{lastPulse ? ` · ${lastPulse}` : ''}
          </span>
        ) : stoppedPending ? (
          <span
            className={cn(
              'min-w-0 flex-1 basis-[12rem] truncate',
              isLastRunFailed(intent) ? 'text-destructive' : 'text-caution',
            )}
            title={intentStopDetail(intent)}
          >
            {intentStopDetail(intent)}
          </span>
        ) : intent.status === 'parked' && intent.park_reason ? (
          <span className="min-w-0 flex-1 basis-[12rem] truncate" title={intent.park_reason}>
            {intent.stopped_by ? `${stopActorLabel(intent.stopped_by)}停放：` : '停放：'}
            {intent.park_reason}
          </span>
        ) : latestEndedBad && latest ? (
          <span className="min-w-0 flex-1 basis-[12rem] truncate font-mono saker-nums" title={lastStopText(latest)}>
            {lastStopText(latest)} · {fmtTime(latest.started_at)}
          </span>
        ) : hasBrokenPremise(frontier) ? (
          <span
            className="min-w-0 flex-1 basis-[12rem] truncate text-caution"
            title={`挂载的事实已撤回、被否定或不存在：${(frontier?.blocked_on ?? []).join('，')}`}
          >
            挂载事实失效（{frontier?.blocked_on?.length ?? 0}）
          </span>
        ) : intent.status === 'waiting' && intent.wait ? (
          <span className="min-w-0 flex-1 basis-[12rem] truncate">
            {intent.wait.actions?.length
              ? `等待 ${intent.wait.actions.length} 个外部动作`
              : intent.wait.operator
                ? `等待人工：${intent.wait.operator.request}`
                : '等待回执'}
          </span>
        ) : latest ? (
          <span className="min-w-0 flex-1 basis-[12rem] truncate font-mono saker-nums">
            最近 {fmtTime(latest.started_at)} · {fmtDuration(latest.started_at, latest.ended_at)}
          </span>
        ) : (
          <span className="min-w-0 flex-1 basis-[12rem] truncate">尚未派发</span>
        )}
        {latest && latest.tokens ? (
          <span className="shrink-0 font-mono saker-nums">{fmtInt(latest.tokens)} tok</span>
        ) : null}
      </div>
    </ListRow>
      </div>
      {parkable && onStop && (
        <StopIntentButton
          title={intent.title}
          onStop={() => onStop({ id: intent.id, title: intent.title })}
          className="mt-2"
        />
      )}
      {stoppedPending && onRetry && (
        <Button
          size="xs"
          variant="outline"
          className="mt-1.5 shrink-0"
          title="重试：恢复这条已停止的意图（可续原会话或开新会话）"
          onClick={() => onRetry({ id: intent.id, title: intent.title })}
        >
          <RefreshCw className="h-3.5 w-3.5" /> 重试
        </Button>
      )}
      {intent.status === 'parked' && onReopen && (
        <Button
          size="xs"
          variant="outline"
          className="mt-1.5 shrink-0"
          title="重开：将已停放意图放回待办队列"
          onClick={() => onReopen(intent.id)}
        >
          <RotateCcw className="h-3.5 w-3.5" /> 重开
        </Button>
      )}
    </div>
  )
}

// ---------------------------------------------------------------------------
// 选中意图: the order, its attempts, and the case of the selected attempt.
// ---------------------------------------------------------------------------

/** A parked direction can outlive the blocker its prose describes. The server
 *  records which mounted facts were missing/withdrawn at park time;
 *  once every one of them stands again in readiness this banner offers the
 *  explicit reopen instead of a stale reason. */
function ParkedPremiseNotice({ intent, onChanged }: { intent: Intent; onChanged?: () => void }) {
  const active = intent.status === 'parked' && (intent.parked_premise_fact_ids?.length ?? 0) > 0
  const readiness = usePoll(
    () => (active ? api.intentReadiness(intent.id) : Promise.resolve(null)),
    15000,
    [intent.id, active],
  )
  const [opening, setOpening] = useState(false)
  const premises = Array.isArray(readiness.data?.premises) ? readiness.data!.premises : undefined
  if (!active || !parkedPremisesReady(intent.parked_premise_fact_ids, premises)) return null
  async function reopen() {
    setOpening(true)
    try {
      await api.reopenIntent(intent.id)
      onChanged?.()
    } finally {
      setOpening(false)
    }
  }
  return (
    <Callout tone="info">
      <div className="flex flex-wrap items-center gap-2">
        <span>停放时失效的挂载事实已被更正；可重开继续，或确认已并入其他意图。</span>
        <Button size="xs" variant="soft" onClick={reopen} disabled={opening}>
          {opening ? '重开中…' : '重开'}
        </Button>
      </div>
    </Callout>
  )
}

/** 停并换向 on the direction itself: stop the live turn, continue the same
 *  session with one sentence. It is an operation on a run, not a message and not
 *  a boundary change, so it belongs next to the direction, not in the 下发 box. */
function SteerCallout({ intent, onChanged }: { intent: Intent; onChanged?: () => void }) {
  const [open, setOpen] = useState(false)
  const [text, setText] = useState('')
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const [note, setNote] = useState('')
  const live = intent.status === 'running'
  if (!live) return null
  async function steer() {
    const note = text.trim()
    if (!note || busy) return
    setBusy(true)
    setError('')
    setNote('')
    try {
      const result = await api.steerIntent(intent.id, note)
      setNote(`已停并换向：新 run ${result.run_id}。`)
      setText('')
      setOpen(false)
      onChanged?.()
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e))
    } finally {
      setBusy(false)
    }
  }
  return (
    <div data-testid="steer-callout" className="rounded-lg border border-hairline px-3 py-2">
      <div className="flex flex-wrap items-center gap-2 text-[12px] leading-relaxed">
        <span className="text-ink-2">这一轮正在跑：可以先停掉它，用同一会话接着改造。</span>
        <Button size="xs" variant="outline" className="ml-auto" onClick={() => setOpen((value) => !value)} disabled={busy}>
          <Square className="h-3.5 w-3.5" /> {open ? '取消' : '停并换向'}
        </Button>
      </div>
      {open && (
        <div className="mt-2 space-y-1.5">
          <Textarea
            rows={2}
            value={text}
            onChange={(e) => setText(e.target.value)}
            placeholder="换向后的下一步：停掉现在的打法，改做哪一件。"
            aria-label="换向说明"
            className="min-h-[52px] text-[12px] leading-relaxed"
          />
          <div className="flex items-center gap-2">
            <Button size="xs" onClick={() => void steer()} disabled={busy || !text.trim()}>
              {busy ? '处理中…' : '确认停并换向'}
            </Button>
            <span className="text-[11px] text-ink-3">会取消当前 run，已写出的证据保留。</span>
          </div>
        </div>
      )}
      {note && <p className="mt-1 text-[11px] text-ink-2">{note}</p>}
      {error && (
        <p role="alert" className="mt-1 text-[11px] text-destructive">
          {error}
        </p>
      )}
    </div>
  )
}

function UnitDetail({
  unit,
  run,
  actionError,
  onOpenIntent,
  onOpenRun,
  onOpenFact,
  onRunsChanged,
  onStop,
  onRetry,
  onReopen,
  onContinue,
  className,
}: {
  unit?: Unit
  run?: Run
  /** Every direction in the list: a wait names child ids, their state lives here. */
  actionError?: string
  onOpenIntent?: (id: string) => void
  onOpenRun?: (id: string) => void
  /** Open one fact on the graph (premises and the direction's own facts). */
  onOpenFact?: (id: string) => void
  /** Leave for the run ledger: logs and native sessions live there. */
  onRunsChanged?: () => void
  onStop?: (target: StopTarget) => void
  onRetry?: (target: StopTarget) => void
  onReopen?: (id: string) => void
  onContinue?: (id: string) => void
  className?: string
}) {
  if (!unit) {
    return (
      <section className={cn('saker-panel flex min-h-0 flex-col rounded-xl', className)}>
        <EmptyState
          icon={Gauge}
          title="没有可查看的意图"
          description="指挥官、复核和报告的运行记录可在运行页查看。"
        />
      </section>
    )
  }

  const { intent, attempts, pulse, frontier } = unit

  return (
    <section
      data-testid="exec-detail"
      data-intent-id={intent.id}
      className={cn('saker-panel flex min-h-0 flex-col rounded-xl', className)}
    >
      <div className="min-h-0 flex-1 overflow-y-auto">
        <header className="saker-detail-header border-b border-hairline px-4 py-4 sm:px-5">
          <div className="flex flex-wrap items-start gap-3">
            <div className="min-w-0 flex-1 basis-full @3xl:basis-0">
              <div className="saker-eyebrow flex flex-wrap items-center gap-2">
                <span>选中的意图</span>
                <span className="font-mono saker-nums text-ink-3">{shortID(intent.id)}</span>
              </div>
              <h2
                data-testid="detail-title"
                className="mt-1.5 min-w-0 break-words text-[17px] font-semibold leading-6 tracking-tight text-ink"
              >
                {intent.title}
              </h2>
              <div className="mt-2 flex flex-wrap items-center gap-1.5">
                <Badge
                  size="sm"
                  variant={intentStatusVariant(intent)}
                  title={`状态：${intent.status}${isIntentStopped(intent) ? `（${intentStopDetail(intent)}）` : ''}`}
                >
                  {intentStateLabel(intent)}
                </Badge>
                <DoneDeclaredBadge intent={intent} />
                {/* "挂载事实失效" is a claim about the mounted facts, not a
                    synonym for "cannot dispatch": board.ready is also false for
                    stopped pending directions, which already have their own
                    badge above. */}
                {hasBrokenPremise(frontier) && (
                  <Badge
                    size="sm"
                    variant="warning"
                    title={`挂载的事实已撤回、被否定或不存在：${(frontier?.blocked_on ?? []).join('，')}`}
                  >
                    挂载事实失效
                  </Badge>
                )}
              </div>
            </div>
            <div className="flex shrink-0 flex-wrap items-center gap-1">
              {intent.status === 'parked' && onReopen && (
                <Button
                  size="xs"
                  variant="soft"
                  onClick={() => onReopen(intent.id)}
                  title="重开：将已停放意图放回待办队列"
                >
                  <RotateCcw className="h-3.5 w-3.5" /> 重开
                </Button>
              )}
              {(intent.status === 'pending' || intent.status === 'parked') && onRetry && (
                <Button
                  size="xs"
                  variant="outline"
                  onClick={() => onRetry({ id: intent.id, title: intent.title })}
                  title="重试：可续原会话或重派新会话"
                >
                  <RefreshCw className="h-3.5 w-3.5" /> 重试
                </Button>
              )}
              {(intent.status === 'done' || intent.status === 'parked' || isIntentStopped(intent)) && onContinue && (
                <Button
                  size="xs"
                  variant="outline"
                  onClick={() => onContinue(intent.id)}
                  title="续跑：沿原会话继续，不重发任务书"
                >
                  <RefreshCw className="h-3.5 w-3.5" /> 续跑
                </Button>
              )}
              {(intent.status === 'pending' || intent.status === 'running' || intent.status === 'waiting') && onStop && (
                <StopIntentButton
                  title={intent.title}
                  onStop={() => onStop({ id: intent.id, title: intent.title })}
                  alwaysShowLabel
                  className="text-destructive hover:bg-destructive/10 hover:text-destructive"
                />
              )}
              {onOpenIntent && (
                <Button size="xs" variant="ghost" onClick={() => onOpenIntent(intent.id)} title="在项目图谱里打开这条意图">
                  <Waypoints className="h-3.5 w-3.5" /> 图谱
                </Button>
              )}
            </div>
          </div>
        </header>

        <div className="space-y-4 p-4 sm:p-5">
          {actionError && <Callout tone="destructive">{actionError}</Callout>}
          {/* Before the first dispatch the plan text is still the source of
              truth; once a run exists the component renders nothing. */}
          <IntentPlanEditor intent={intent} onSaved={onRunsChanged} />
          {/* The composer no longer offers "stop and steer": that is an action on
              a live turn, so it lives here, one screen from the direction it stops. */}
          <SteerCallout intent={intent} onChanged={onRunsChanged} />
          {isIntentStopped(intent) && (
            <div
              data-testid="stopped-intent-callout"
              className="rounded-lg border border-caution/25 bg-caution/[0.07] px-3 py-2 text-[12px] leading-relaxed text-ink-2"
            >
              <div className="font-medium text-ink">
                {intent.stopped_by ? `已停止（${stopActorLabel(intent.stopped_by)}）` : '上一轮运行失败'}
              </div>
              <div className="saker-break mt-0.5">
                {intent.stopped_reason?.trim() || '原因未记录'}
              </div>
            </div>
          )}
          {intent.wait && (
            <Callout tone="info" icon={<CircleDashed className="h-4 w-4" />}>
              <div className="flex flex-wrap items-center gap-x-2 gap-y-1 text-[12px]">
                <span className="saker-reading-copy saker-break" data-testid="intent-wait">{intentWaitText(intent.wait) || '等待条件未记录'}</span>
                {intent.wait.wake_pending && (
                  <Badge size="sm" variant={intent.wait.wake_reason === 'timeout' ? 'warning' : 'info'}>
                    {intentWaitWakeLabel(intent.wait)}
                  </Badge>
                )}
                {(intent.wait.registered_at || intent.wait.deadline) && (
                  <span className="flex flex-wrap gap-x-2 text-[11px] text-ink-3 lg:ml-auto">
                    {intent.wait.registered_at && (
                      <span>开始等待 <time dateTime={intent.wait.registered_at} className="font-mono saker-nums">{fmtTime(intent.wait.registered_at)}</time></span>
                    )}
                    {intent.wait.deadline && (
                      <span>截止 <time dateTime={intent.wait.deadline} className="font-mono saker-nums">{fmtTime(intent.wait.deadline)}</time></span>
                    )}
                  </span>
                )}
              </div>
            </Callout>
          )}

          {intent.status === 'parked' && intent.park_reason && (
            <div className="rounded-lg border border-caution/25 bg-caution/[0.07] px-3 py-2 text-[12px] leading-relaxed text-ink-2">
              停放原因{intent.stopped_by ? `（${stopActorLabel(intent.stopped_by)}）` : ''}：{intent.park_reason}
            </div>
          )}
          <ParkedPremiseNotice intent={intent} onChanged={onRunsChanged} />
          <PremiseBlockers frontier={frontier} onOpenFact={onOpenFact} />

          {run && (
            <DetailSection label="最近一次运行" extra={`共 ${fmtInt(attempts.length)} 次`}>
              <RunStatusLine run={run} pulse={pulse?.run === run.id ? pulse : undefined} onOpenRun={onOpenRun} />
            </DetailSection>
          )}
          <IntentFacts key={intent.id} intent={intent} live={run?.status === 'running'} onOpenFact={onOpenFact} />
          {run ? (
              <details className="rounded-lg border border-hairline" data-testid="detail-more">
                <summary className="flex cursor-pointer list-none items-center gap-2 rounded-lg px-3 py-2 text-[12px] text-ink-2 transition-colors hover:bg-surface-2 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring/50 [&::-webkit-details-marker]:hidden [&[open]>svg]:rotate-180">
                  <ChevronDown className="h-3.5 w-3.5 shrink-0 text-ink-3 transition-transform" />
                  意图说明、验收标准与约束
                </summary>
                <div className="space-y-4 border-t border-hairline px-3 py-3">
                  <div className="flex flex-wrap items-center gap-x-3 gap-y-1 font-mono text-[11px] saker-nums text-ink-3">
                    <span>创建 {fmtTime(intent.created_at)}</span>
                    <span>更新 {fmtTime(intent.updated_at)}</span>
                    {intent.node && <span>节点 {intent.node}</span>}
                    {intent.profile && <span>画像 {intent.profile}</span>}
                    {intent.claimed_by && <span>运行于 {shortID(intent.claimed_by)}</span>}
                    {intent.steer_count ? <span>续话 {intent.steer_count}</span> : null}
                    {intent.say_count ? <span>插话 {intent.say_count}</span> : null}
                  </div>

                  <IntentBrief intent={intent} />
                  <IntentDoc doc={intent.doc} />
                </div>
              </details>
          ) : (
            <>
              <IntentBrief intent={intent} />
              <IntentDoc doc={intent.doc} />
              <EmptyState
                compact
                icon={Activity}
                title="这条意图尚无运行记录"
                description="首次派发后，这里会显示最近一次运行的状态。"
              />
            </>
          )}
        </div>
      </div>
    </section>
  )
}

function IntentBrief({ intent }: { intent: Intent }) {
  return (
    <>
      {intent.description && (
        <DetailSection label="意图说明">
          <div className="saker-inset saker-break max-h-28 overflow-y-auto whitespace-pre-wrap rounded-lg px-3 py-2.5 text-[12px] leading-relaxed text-ink-2">
            {intent.description}
          </div>
        </DetailSection>
      )}

      {intent.notes && intent.notes.length > 0 && (
        <DetailSection label="备注">
          <div className="space-y-1.5">
            {intent.notes.map((n, i) => (
              <div key={i} className="flex items-start gap-2 rounded-lg border border-hairline px-2.5 py-1.5 text-[12px]">
                <Badge size="sm" variant={n.kind === 'retry' ? 'warning' : 'info'}>
                  {n.kind === 'retry' ? '重派备注' : n.kind === 'steer' ? '续话备注' : n.kind}
                </Badge>
                <span className="saker-break min-w-0 flex-1 leading-relaxed text-ink-2">{n.text}</span>
                <span className="shrink-0 font-mono text-[11px] text-ink-3">{fmtTime(n.at)}</span>
              </div>
            ))}
          </div>
        </DetailSection>
      )}
    </>
  )
}

/**
 * 等待原因, named: the header badge can only say 「前提不成立」, and the board's
 * frontier row keeps bare fact ids. A tooltip is not an answer, so the ids are
 * links to the fact on the graph.
 */
function PremiseBlockers({
  frontier,
  onOpenFact,
}: {
  frontier?: FrontierItem
  onOpenFact?: (id: string) => void
}) {
  const { blocked, changed } = premiseBlockers(frontier)
  if (blocked.length === 0 && changed.length === 0) return null
  return (
    <div
      data-testid="premise-blockers"
      className="rounded-lg border border-caution/25 bg-caution/[0.07] px-3 py-2 text-[12px] leading-relaxed text-ink-2"
    >
      {blocked.length > 0 && (
        <>
          <div>
            挂载的事实当前不成立：这 {blocked.length} 条挂载事实不存在、已撤回或已被否定（原因由后端记录）。
          </div>
          <div className="mt-1.5 flex flex-wrap gap-1.5">
            {blocked.map((row) => (
              <FactLink key={row.id} id={row.id} reason={row.reason} onOpenFact={onOpenFact} />
            ))}
          </div>
        </>
      )}
      {changed.length > 0 && (
        <>
          <div className={cn(blocked.length > 0 && 'mt-2')}>
            前提的断言版本已变：旧结论不能代替新内容，派发前请重新核对这 {changed.length} 条。
          </div>
          <div className="mt-1.5 flex flex-wrap gap-1.5">
            {changed.map((id) => (
              <FactLink key={id} id={id} onOpenFact={onOpenFact} />
            ))}
          </div>
        </>
      )}
    </div>
  )
}

/** A fact id as a link when the graph can open it, plain text otherwise. */
function FactLink({
  id,
  reason,
  onOpenFact,
}: {
  id: string
  /** Backend-recorded reason (不存在 / 已撤回); a missing fact has no page. */
  reason?: string
  onOpenFact?: (id: string) => void
}) {
  const text = `font-mono text-[11px] saker-nums`
  const label = reason ? `${id}（${reason}）` : id
  if (!onOpenFact || reason === '不存在') {
    return <span className={cn(text, 'text-ink-3')}>{label}</span>
  }
  return (
    <button
      type="button"
      onClick={() => onOpenFact(id)}
      title={`在项目图谱里打开 ${id}`}
      className={cn(
        text,
        'rounded px-1 text-ink-2 underline-offset-2 transition-colors hover:text-primary hover:underline focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring/50',
      )}
    >
      {label}
    </button>
  )
}

/**
 * The ledger read includes declared facts and premises with their evidence counts.
 * The caller keys this panel by intent so switching cannot keep another intent's snapshot.
 */
function IntentFacts({
  intent,
  live,
  onOpenFact,
}: {
  intent: Intent
  /** A live attempt declares facts; a settled direction almost never changes. */
  live?: boolean
  onOpenFact?: (id: string) => void
}) {
  const detail = usePoll(
    () => api.intent(intent.id),
    live ? 8000 : 30000,
    [intent.id],
  )
  const summary = useMemo(() => {
    const data = detail.data
    if (!data) return undefined
    return summarizeIntentFacts(data.facts ?? [], {
      premiseIDs: intent.from_fact_ids,
      total: data.facts_total,
    })
  }, [detail.data, intent.from_fact_ids])

  return (
    <section data-testid="intent-facts" className="min-w-0 border-t border-hairline pt-3">
      <div className="mb-2 flex flex-wrap items-baseline gap-2">
        <h3 className="text-[12px] font-semibold text-ink">关联事实与证据</h3>
        {summary && (
          <span className="ml-auto flex flex-wrap items-center gap-x-2 font-mono text-[11px] saker-nums text-ink-3">
            <span>共 {fmtInt(summary.total)} 条</span>
            <span>活跃 {fmtInt(summary.active)}</span>
            {summary.withdrawn > 0 && <span>已撤回 {fmtInt(summary.withdrawn)}</span>}
            <span>证据 {fmtInt(summary.evidence)} 份</span>
          </span>
        )}
      </div>

      {detail.error && (
        <Callout tone="warning" className="mb-2">
          <div className="flex flex-wrap items-center gap-2">
            <span className="saker-break">事实清单读取失败：{detail.error}{summary ? '。显示上次读到的结果。' : ''}</span>
            <Button size="xs" variant="outline" onClick={detail.reload} disabled={detail.refreshing}>重试</Button>
          </div>
        </Callout>
      )}
      {!summary ? (
        detail.loading && <CaseSkeleton rows={2} />
      ) : summary.rows.length === 0 ? !detail.error && (
        <div className="rounded-lg border border-dashed border-hairline px-3 py-2.5 text-[12px] text-ink-3">
          账本里还没有这条意图的关联事实。
        </div>
      ) : (
        <div className="max-h-64 overflow-y-auto rounded-lg border border-hairline">
          {summary.rows.map((row) => (
            <button
              key={row.id}
              type="button"
              data-testid={`intent-fact-${row.id}`}
              onClick={() => onOpenFact?.(row.id)}
              disabled={!onOpenFact}
              title={`${row.id} · ${row.withdrawn ? '已撤回' : '活跃'}${row.version ? ` · v${row.version}` : ''}${row.role === 'premise' ? ' · 前提' : ''}`}
              className="flex w-full items-start gap-2 border-b border-hairline/70 px-2.5 py-2 text-left transition-colors last:border-0 enabled:hover:bg-surface-2 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-ring/50 disabled:cursor-default"
            >
              <Badge size="sm" variant={kindVariant(row.kind)}>
                {row.kind}
              </Badge>
              <span className="min-w-0 flex-1">
                <span className="block truncate text-[12px] text-ink">{row.title}</span>
                <span className="mt-0.5 flex flex-wrap items-center gap-x-2 gap-y-0.5 font-mono text-[11px] saker-nums text-ink-3">
                  {row.withdrawn && <span className="text-warning">已撤回</span>}
                  {row.version > 0 && <span>v{row.version}</span>}
                  <span>证据 {row.evidence}</span>
                  {row.role === 'premise' && <span className="text-ink-2">前提</span>}
                  <span>{fmtTime(row.createdAt)}</span>
                </span>
              </span>
            </button>
          ))}
        </div>
      )}

      {summary && summary.missingPremises.length > 0 && (
        <div className="mt-1.5 text-[11px] leading-relaxed text-ink-3">
          前提里有 {summary.missingPremises.length} 条不在这次返回的事实里（
          {summary.missingPremises.join('、')}）：页面不能据此认定它们成立，点开图谱或等下一轮刷新再核对。
        </div>
      )}
      {summary && summary.truncated && (
        <div className="mt-1.5 text-[11px] text-ink-3">
          服务端共有 {fmtInt(summary.total)} 条，这里只列出 {fmtInt(summary.listed)} 条；上面的计数只覆盖列出的部分。
        </div>
      )}
      {summary && summary.rows.length > 0 && (
        <div className="mt-1.5 text-[11px] text-ink-3">
          打开事实可查看断言版本、核验记录和证据原件。
        </div>
      )}
    </section>
  )
}

function IntentDoc({ doc }: { doc?: string }) {
  const [open, setOpen] = useState(false)
  if (!doc || !doc.trim()) return null
  return (
    <div className="rounded-lg border border-hairline">
      <button
        type="button"
        onClick={() => setOpen((v) => !v)}
        className="flex w-full items-center gap-2 rounded-lg px-3 py-2 text-left text-[12px] text-ink-2 transition-colors hover:bg-surface-2 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring/50"
      >
        <FileText className="h-3.5 w-3.5 shrink-0 text-ink-3" />
        约束与交接 · doc
        <span className="ml-auto font-mono text-[11px] text-ink-3">{open ? '收起' : '展开'}</span>
      </button>
      {open && (
        <pre className="saker-break max-h-64 overflow-auto whitespace-pre-wrap border-t border-hairline px-3 py-2.5 font-mono text-[11px] leading-relaxed text-ink-2">
          {doc}
        </pre>
      )}
    </div>
  )
}

// ---------------------------------------------------------------------------
// One attempt: its ledger row and the case directory it was handed. Case files
// are keyed by intent (the API reads the intent's case dir), events by run.
// ---------------------------------------------------------------------------

/**
 * The visible status of one attempt: which attempt, its state, why it stopped,
 * and — while it is live — how long it has been quiet. This is the one block
 * the operator must see without opening anything.
 */
function RunStatusLine({
  run,
  pulse,
  onOpenRun,
}: {
  run: Run
  pulse?: RunPulse
  onOpenRun?: (id: string) => void
}) {
  const live = run.status === 'running'
  const quiet = pulse?.idle_seconds ?? 0
  const ctxTokens = pulse?.context_tokens ?? 0
  const ctxWindow = pulse?.context_window ?? 0
  const pressure = ctxWindow > 0 ? ctxTokens / ctxWindow : 0

  return (
    <div data-testid="attempt-meta" className="saker-inset rounded-lg">
      <div className="flex flex-wrap items-center gap-2 border-b border-hairline px-3 py-2">
        <Badge size="sm" variant={runStatusVariant(run)} title={`run 状态：${run.status}`}>
          {runStatusLabel(run)}
        </Badge>
        {run.stop_reason && <span className="font-mono text-[11px] text-ink-3">stop: {run.stop_reason}</span>}
        <span className="saker-break min-w-0 truncate font-mono text-[11px] text-ink-3">{run.id}</span>
        {onOpenRun && (
          <Button size="xs" variant="outline" className="ml-auto" data-testid="intent-latest-run-link" onClick={() => onOpenRun(run.id)}>
            查看这次运行 →
          </Button>
        )}
      </div>

      <div className="space-y-2.5 px-3 py-2.5">
        {run.status === 'canceled' && (
          // 一行一个宽度：长原因（操作员原话、多句）在窄卡里被双列切成竖条。
          // 类别 already sits in the badge above, so the body is who + why only.
          <div className="rounded-lg border border-warning/25 bg-warning/[0.07] px-2.5 py-2">
            <div className="text-[11px] font-medium text-warning">取消原因</div>
            <div className="saker-break mt-1 text-[12px] leading-relaxed text-ink-2" title={cancelCauseText(run.cancel_cause)}>
              {runCancelDetail(run)}
            </div>
          </div>
        )}

        {live && pulse && (
          <div className="rounded-lg bg-surface-2/60 px-2.5 py-2">
            <div className="flex flex-wrap items-center gap-x-3 gap-y-1 text-[11px]">
              <span
                className={cn(
                  'flex items-center gap-1.5 font-mono saker-nums',
                  quiet >= 180 ? 'text-warning' : 'text-ink-3',
                )}
              >
                <span className={cn('h-1.5 w-1.5 rounded-full', quiet >= 180 ? 'bg-warning' : 'motion-safe:animate-pulse bg-info')} />
                静默 {fmtIdle(quiet)}
              </span>
              <span className="font-mono saker-nums text-ink-3">{fmtInt(pulse.events)} 事件</span>
              {ctxWindow > 0 && (
                <span className="font-mono saker-nums text-ink-3">
                  上下文 {fmtInt(ctxTokens)}/{fmtInt(ctxWindow)}
                </span>
              )}
              {pulseLine(pulse) && (
                <span className="min-w-0 flex-1 truncate text-ink-2" title={pulseLine(pulse)}>
                  {pulseLine(pulse)}
                </span>
              )}
            </div>
            {ctxWindow > 0 && (
              <Meter
                value={ctxTokens}
                max={ctxWindow}
                tone={pressure > 0.9 ? 'destructive' : pressure > 0.75 ? 'warning' : 'info'}
                className="mt-1.5 h-1"
                aria-label="执行者上下文压力"
              />
            )}
          </div>
        )}

        <div className="flex flex-wrap items-center gap-x-3 gap-y-1 font-mono text-[11px] saker-nums text-ink-3">
          <span>开始 {fmtTime(run.started_at)}</span>
          <span>耗时 {fmtDuration(run.started_at, run.ended_at)}</span>
          <span>Token {run.tokens == null ? '—' : fmtInt(run.tokens)}</span>
          {(!live || !pulse) && <span>事件 {run.events == null ? '—' : fmtInt(run.events)}</span>}
        </div>
      </div>
    </div>
  )
}

/** A quiet section inside the detail pane: 12px heading + hairline. */
function DetailSection({
  label,
  extra,
  children,
}: {
  label: string
  extra?: React.ReactNode
  children: React.ReactNode
}) {
  return (
    <section className="min-w-0 border-t border-hairline pt-3 first:border-t-0 first:pt-0">
      <div className="mb-2 flex items-center gap-2">
        <h3 className="text-[12px] font-semibold text-ink">{label}</h3>
        {extra && <span className="ml-auto text-[11px] text-ink-3">{extra}</span>}
      </div>
      {children}
    </section>
  )
}

/** A quiet loading row shaped like the text it replaces. */
function CaseSkeleton({ rows = 3 }: { rows?: number }) {
  return (
    <div className="space-y-2" aria-busy="true">
      {Array.from({ length: rows }).map((_, i) => (
        <div key={i} className="h-3.5 rounded bg-surface-3/70" style={{ width: `${88 - i * 14}%` }} />
      ))}
    </div>
  )
}

// ---------------------------------------------------------------------------
// Aggregation. One intent = one unit; attempts are its `purpose == ""` runs.
// ---------------------------------------------------------------------------

interface Unit {
  intent: Intent
  /** Attempts of this intent, oldest first. */
  attempts: Run[]
  live?: Run
  latest?: Run
  /** Live heartbeat from /api/board (running intents only). */
  pulse?: RunPulse
  /** The open direction's premise state, when the board included it. */
  frontier?: FrontierItem
}

interface SupportCounts {
  commander: number
  verifier: number
  report: number
  other: number
  total: number
}

/** The two axes of the roster: what a direction is doing, then its detail. */
type GroupKey = 'live' | 'stopped' | 'waiting' | 'queued' | 'done' | 'parked'

const WORK_GROUP_ORDER: GroupKey[] = ['live', 'stopped', 'waiting', 'queued', 'done']

const GROUP_LABEL: Record<GroupKey, string> = {
  live: '在跑',
  stopped: '已停止 / 上轮失败',
  waiting: '等待结果',
  queued: '排队',
  done: '完成',
  parked: '已停放',
}

/** Group dots are semantic tints, never saturated blocks. */
const GROUP_DOT: Record<GroupKey, string> = {
  live: 'motion-safe:animate-pulse bg-success',
  stopped: 'bg-caution',
  waiting: 'bg-warning',
  queued: 'bg-info',
  done: 'bg-ink-3/40',
  parked: 'bg-ink-3/60',
}

function buildUnits(intents: Intent[], runs: Run[], board?: BoardResponse): Unit[] {
  const pulseByIntent = new Map<string, RunPulse>()
  for (const item of board?.running_intents ?? []) if (item.pulse) pulseByIntent.set(item.id, item.pulse)
  const frontierByIntent = new Map<string, FrontierItem>()
  for (const item of board?.frontier ?? []) frontierByIntent.set(item.id, item)

  const known = new Set(intents.map((i) => i.id))
  const byIntent = new Map<string, Run[]>()
  for (const r of runs) {
    // purpose != "" is a support run (commander / verifier / report): it belongs
    // to no executor. Only purpose == "" is an attempt on an intent.
    if (r.purpose) continue
    if (!known.has(r.intent_id)) continue // shown as an orphan row instead
    const list = byIntent.get(r.intent_id) ?? []
    list.push(r)
    byIntent.set(r.intent_id, list)
  }

  return intents.map((intent) => {
    // Chronological, not string order: two rows can carry different UTC
    // offsets (old writes, imported ledgers), and "T12:59Z" sorts before
    // "T17:03+08:00" even though it is later.
    const attempts = (byIntent.get(intent.id) ?? [])
      .toSorted((a, b) => timeValue(a.started_at) - timeValue(b.started_at))
    const latest = attempts[attempts.length - 1]
    const live = attempts.find((r) => r.status === 'running')
    return { intent, attempts, latest, live, pulse: pulseByIntent.get(intent.id), frontier: frontierByIntent.get(intent.id) }
  })
}

function groupUnits(units: Unit[]): Record<GroupKey, Unit[]> {
  const out: Record<GroupKey, Unit[]> = {
    live: [],
    stopped: [],
    waiting: [],
    queued: [],
    done: [],
    parked: [],
  }
  for (const u of units) out[groupOf(u.intent)].push(u)
  return out
}

function groupOf(intent: Intent): GroupKey {
  switch (intent.status) {
    case 'running':
      return 'live'
    case 'waiting':
      return 'waiting'
    case 'parked':
      return 'parked'
    case 'done':
      return 'done'
    case 'pending':
      return isIntentStopped(intent) ? 'stopped' : 'queued'
    default:
      return 'queued'
  }
}

/** Live groups lead with what moved last; the queue leads with what waited longest. */
function sortGroup(key: GroupKey, list: Unit[]): Unit[] {
  if (key === 'queued') {
    return list.toSorted((a, b) => timeValue(a.intent.created_at) - timeValue(b.intent.created_at))
  }
  return list.toSorted((a, b) => timeValue(b.intent.updated_at) - timeValue(a.intent.updated_at))
}

/** ISO timestamp → comparable milliseconds; an unparsable value sorts oldest. */
function timeValue(iso?: string): number {
  if (!iso) return 0
  const n = Date.parse(iso)
  return Number.isNaN(n) ? 0 : n
}

function supportCounts(runs: Run[]): SupportCounts {
  const out: SupportCounts = { commander: 0, verifier: 0, report: 0, other: 0, total: 0 }
  for (const r of runs) {
    if (!r.purpose) continue
    out.total++
    switch (r.purpose) {
      case 'commander':
        out.commander++
        break
      case 'verifier':
        out.verifier++
        break
      case 'report':
        out.report++
        break
      default:
        out.other++
    }
  }
  return out
}

/** An intent run whose intent is gone. The page must show it, not drop it. */
function orphanRuns(intents: Intent[], runs: Run[]): Run[] {
  const known = new Set(intents.map((i) => i.id))
  return runs.filter((r) => !r.purpose && !known.has(r.intent_id))
}

// ---------------------------------------------------------------------------
// Labels. A run's stop cause is displayed through runStatusLabel (lib/format),
// which owns the one cancel-cause table shared with the run ledger; the 状态 page
// adds the why ("failed 4m23s" vs "第 2 次完成") around it.
// ---------------------------------------------------------------------------

function lastStopText(run: Run): string {
  if (run.status === 'canceled') return runCancelReason(run)
  if (run.stop_reason) return run.stop_reason
  return statusLabel(run.status)
}

function intentStateLabel(intent: Intent): string {
  if (intent.status === 'parked') return '已停放'
  if (isIntentStopped(intent)) return intentStopLabel(intent)
  if (intent.status === 'waiting') return '等待结果'
  if (intent.status === 'running') return '运行中'
  return statusLabel(intent.status)
}

/** The one-line state chip on a roster row: small area, semantic tint only. */
function stateTint(intent: Intent): string {
  if (isLastRunFailed(intent)) return 'bg-destructive/10 text-destructive'
  if (isIntentStopped(intent)) return 'bg-caution/10 text-caution'
  if (intent.status === 'waiting') return 'bg-warning/10 text-warning'
  if (intent.status === 'pending') return 'bg-warning/10 text-warning'
  if (intent.status === 'running') return 'bg-info/10 text-info'
  if (intent.status === 'done') return 'text-ink-3'
  if (intent.status === 'parked') return 'bg-surface-2 text-ink-3'
  return 'bg-surface-2 text-ink-3'
}

function stateDot(intent: Intent): string {
  if (intent.status === 'running') return 'motion-safe:animate-pulse bg-success'
  if (intent.status === 'pending') {
    if (isLastRunFailed(intent)) return 'bg-destructive'
    return isIntentStopped(intent) ? 'bg-caution' : 'bg-warning'
  }
  switch (intent.status) {
    case 'done':
      return 'bg-ink-3/40'
    case 'parked':
      return 'bg-ink-3/60'
    case 'waiting':
      return 'bg-warning'
    default:
      return 'bg-info'
  }
}

function intentStatusVariant(intent: Intent): 'success' | 'danger' | 'warning' | 'info' | 'muted' {
  if (isLastRunFailed(intent)) return 'danger'
  if (isIntentStopped(intent)) return 'warning'
  switch (intent.status) {
    case 'done':
      return 'success'
    case 'parked':
      return 'muted'
    case 'running':
      return 'info'
    case 'waiting':
      return 'warning'
    default:
      return 'muted'
  }
}

function runStatusVariant(run: Run): 'success' | 'danger' | 'warning' | 'info' | 'muted' {
  switch (run.status) {
    case 'done':
      return 'success'
    case 'failed':
      return 'danger'
    case 'canceled':
      return 'warning'
    case 'running':
      return 'info'
    default:
      return 'muted'
  }
}

function pulseLine(pulse: RunPulse): string {
  const text = oneLine(pulse.last_text ?? '', 40)
  if (text) return text
  if (pulse.last_tool) return pulse.last_tool
  return pulse.last_kind ?? ''
}

function fmtIdle(seconds: number): string {
  if (seconds < 60) return `${seconds}s`
  const m = Math.floor(seconds / 60)
  if (m < 60) return `${m}m`
  return `${Math.floor(m / 60)}h${String(m % 60).padStart(2, '0')}m`
}

/** One-second clock while something is actually moving; frozen otherwise. */
function useTick(active: boolean): number {
  const [now, setNow] = useState(() => Date.now())
  useEffect(() => {
    if (!active) return
    setNow(Date.now())
    const timer = window.setInterval(() => setNow(Date.now()), 1000)
    return () => window.clearInterval(timer)
  }, [active])
  return now
}

/**
 * One goal's receipt, opened from the inbox (`?view=state&goal=`).
 *
 * The seal is historical (docs: a met goal is never un-set), so this panel
 * reports what the ledger says and, when the receipt is stale, which cited
 * facts changed after the stamp. It never re-stamps, and it never claims the
 * goal is unmet: the operator decides what to do, on the record itself.
 */
function GoalReceiptPanel({
  goalID,
  goals,
  loading,
  error,
  onOpenFact,
  onClose,
}: {
  goalID: string
  goals?: Goal[]
  loading: boolean
  error?: string
  onOpenFact?: (factID: string) => void
  onClose: () => void
}) {
  const goal = findGoal(goals, goalID)
  return (
    <section className="saker-panel shrink-0 rounded-xl" aria-label="目标验收回执" data-testid="state-goal-receipt">
      <header className="flex flex-wrap items-center gap-2 border-b border-hairline px-4 py-3">
        <Flag className="h-3.5 w-3.5 text-ink-3" aria-hidden="true" />
        <h2 className="saker-section-title">目标验收回执</h2>
        <span className="font-mono text-[11px] text-ink-3">{goalID}</span>
        <Button size="xs" variant="ghost" className="ml-auto" onClick={onClose}>
          关闭
        </Button>
      </header>
      <div className="space-y-2 px-4 py-3">
        {loading && !goals ? (
          <SkeletonCard />
        ) : error ? (
          <Callout tone="warning">
            读取目标失败：<span className="saker-break">{error}</span>。这不代表回执有效或无效。
          </Callout>
        ) : !goal ? (
          <p className="text-[12px] leading-relaxed text-ink-2" data-testid="state-goal-missing">
            没有找到目标 <span className="font-mono">{goalID}</span>：可能已被删除，或这个项目里没有它。
          </p>
        ) : (
          <>
            <div className="flex flex-wrap items-center gap-2">
              <StatusIndicator
                compact
                status={goal.receipt_stale ? 'warning' : goal.closed ? 'idle' : goal.met ? 'success' : 'warning'}
                label={goal.receipt_stale
                  ? goal.closed ? '已关闭 · 依据已变更' : '曾验收通过 · 依据已变更'
                  : goal.closed ? '已关闭' : goal.met ? '已达成' : '未达成'}
              />
            </div>
            <p className="saker-break text-[13px] leading-relaxed text-ink">{goal.statement}</p>
            {goal.start && (
              <p className="saker-break text-[11.5px] leading-relaxed text-ink-3">起点：{goal.start}</p>
            )}
            {goal.met && (
              <div className="space-y-1 text-[12px] leading-relaxed text-ink-2">
                <div>{goal.note ? `为什么达成：${goal.note}` : '盖章时未记录理由（旧数据）'}</div>
                {goal.completed_at && <div className="text-[11px] text-ink-3">达成于 <span className="font-mono saker-nums">{fmtTime(goal.completed_at)}</span></div>}
              </div>
            )}
            {(goal.receipt_changed ?? []).length > 0 && (
              <div className="flex flex-wrap items-center gap-1.5">
                <span className="text-[11px] text-ink-3">变更事实</span>
                {goal.receipt_changed!.map((fid) => (
                  <button
                    key={fid}
                    type="button"
                    className="rounded border border-warning/30 bg-card/60 px-1.5 py-0.5 font-mono text-[11px] leading-4 text-ink-2 transition-colors hover:border-warning/60 hover:text-warning focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring/50"
                    onClick={() => onOpenFact?.(fid)}
                    disabled={!onOpenFact}
                    title={onOpenFact ? `在图谱中打开事实 ${fid}` : fid}
                  >
                    {fid}
                  </button>
                ))}
              </div>
            )}
            {(goal.from ?? []).length > 0 && (
              <div className="flex flex-wrap items-center gap-1.5">
                <span className="text-[11px] text-ink-3">达成依据</span>
                {goal.from!.map((fid) => (
                  <button
                    key={fid}
                    type="button"
                    className="rounded border border-hairline bg-surface-2 px-1.5 py-0.5 font-mono text-[11px] leading-4 text-ink-2 transition-colors hover:border-primary/40 hover:text-primary focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring/50"
                    onClick={() => onOpenFact?.(fid)}
                    disabled={!onOpenFact}
                    title={onOpenFact ? `在图谱中打开事实 ${fid}` : fid}
                  >
                    {fid}
                  </button>
                ))}
              </div>
            )}
          </>
        )}
      </div>
    </section>
  )
}
