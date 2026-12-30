import { errorText } from '@/lib/error-text'
import { RunEventStream } from '@/components/RunEventStream'
import { useEffect, useMemo, useRef, useState, type ReactNode } from 'react'
import { Activity, Ban, Bot, ChevronDown, ChevronRight, Clock3, Coins, Copy, FileText, Loader2, Maximize2, Minimize2, RefreshCw, Search, ShieldCheck, TriangleAlert, UserRound } from 'lucide-react'
import { cn } from '@cyber/theme'
import {
  Badge, Button, Callout, EmptyState, Input, ScrollArea, Skeleton, SkeletonList,
  Select, SelectContent, SelectItem, SelectTrigger, SelectValue, StatTile, StatusDot, StatusIndicator,
  ToggleGroup,
  ToggleGroupItem,
} from '@cyber/ui'
import { Page, Panel, pageGutter } from '@/components/Page'
import { WorkspaceSidebar } from '@/components/WorkspaceSidebar'
import { RunEvidenceView } from '@/components/RunEvidenceView'
import { RunCase } from '@/components/RunCase'
import { RunReview } from '@/components/RunReview'
import { GuardrailCard } from '@/components/GuardrailCard'
import { FreshnessPill } from '@/components/FreshnessPill'
import { RunEvaluator } from '@/components/RunEvaluator'
import { RunCommandsPanel, RunHistoryPanel } from '@/components/RunNativeSession'
import { TokenBreakdownCard } from '@/components/TokenBreakdownCard'
import { api, ApiError } from '@/lib/api'
import { deepEqual } from '@/lib/equal'
import {
  cancelCauseText,
  fmtBytes,
  fmtAgo,
  fmtDuration,
  fmtInt,
  fmtTime,
  intentWaitText,
  intentWaitWakeLabel,
  purposeLabel,
  runCancelReason,
  runMatchesFilter,
  runStatusLabel,
  statusKind,
} from '@/lib/format'
import { useConsoleLocation, useLoad, usePoll } from '@/lib/hooks'
import { useSessionState } from '@/lib/session-state'
import { useCopyFeedback } from '@/lib/use-copy-feedback'
import { navigate } from '@/lib/navigation'
import { guardrailCallEventIndex } from '@/lib/guardrail'
import { createRequestGate } from '@/lib/requests'
import {
  autoEvidenceCountsSummary,
  autoEvidenceDispositionLabel,
  autoEvidenceDispositionTone,
  autoEvidenceLimitLabel,
  autoEvidenceMissingMessage,
  autoEvidenceState,
} from '@/lib/auto-evidence'
import { eventFailed } from '@/lib/run-events'
import { groupRunHistory, participantsByIntent, runExecutor, runSelectionQuery, selectRunHistory } from '@/lib/run-history'
import { sessionActivityLabel } from '@/lib/session-activity'
import type { AutoEvidenceDetail, Event, Intent, Run } from '@/lib/types'

const EVENT_INTERVAL_MS = 3000

function runTokenCount(run: Run): number | undefined {
  return run.usage?.known === false ? undefined : run.usage?.total_tokens ?? run.tokens
}

const PROFILE_SOURCE_LABEL: Record<string, string> = {
  explicit: '显式指定',
  default: '实例默认',
  fallback: '凭据故障后切换',
  default_fallback: '默认模型暂停后自动切换',
  project_worker: '项目 worker 档',
  project_worker_fallback: '项目默认暂停后自动切换',
  project_strong: '项目 strong 档',
  commander_strong: '项目指挥官默认',
  commander_strong_fallback: '指挥官默认暂停后自动切换',
}

function PurposeBadge({ purpose }: { purpose: string }) {
  const common = 'shrink-0'
  switch (purpose) {
    case 'commander':
      return (
        <Badge size="sm" variant="primary" className={common} title="指挥官会话：决策与派发，不执行具体意图">
          <Bot className="h-3.5 w-3.5" /> 指挥官
        </Badge>
      )
    case 'verifier':
      return (
        <Badge size="sm" variant="info" className={common} title="按需独立核验并保存记录">
          <ShieldCheck className="h-3.5 w-3.5" /> 复核
        </Badge>
      )
    case 'report':
      return (
        <Badge size="sm" variant="muted" className={common} title="报告 run：从账本生成报告">
          <FileText className="h-3.5 w-3.5" /> 报告
        </Badge>
      )
    default:
      return (
        <Badge size="sm" variant="muted" className={common} title={`purpose=${purpose}`}>
          {purposeLabel(purpose)}
        </Badge>
      )
  }
}

export function RunRow({ run, executor, count, active, historical, alsoRunning, onSelect }: {
  run: Run
  executor: ReturnType<typeof runExecutor>
  count: number
  active: boolean
  historical: boolean
  alsoRunning: boolean
  onSelect: () => void
}) {
  const tokens = runTokenCount(run)
  const warnings = !run.warnings_dismissed && run.warnings?.length
  return (
    <button
      type="button"
      onClick={onSelect}
      aria-pressed={active}
      className={cn(
        'flex w-full min-w-0 flex-col gap-1.5 rounded-lg border px-3 py-2.5 text-left focus-visible:ring-2 focus-visible:ring-ring/50',
        active ? 'border-info/25 bg-info/[0.07] shadow-[inset_3px_0_0_var(--info)]' : 'border-transparent hover:bg-surface-2/70',
      )}
    >
      <span className="flex w-full min-w-0 items-start gap-2">
        <span className="saker-break min-w-0 flex-1 text-sm font-semibold leading-5 text-ink">
          {run.purpose || run.intent_id ? executor.label : run.id}
        </span>
        <span className="flex shrink-0 items-center gap-1.5 text-xs leading-5 text-ink-2">
          <StatusDot status={statusKind(run.status)} className="size-1.5" />
          {runStatusLabel(run)}
        </span>
      </span>
      <span className="flex w-full min-w-0 flex-wrap items-center gap-x-2 gap-y-1 text-xs text-ink-2">
        {run.purpose ? (
          <span className="flex items-center gap-1.5">
            <Bot aria-hidden="true" className="size-3.5 text-ink-3" />支持运行
          </span>
        ) : (
          <span className="flex min-w-0 items-center gap-1.5">
            <UserRound aria-hidden="true" className="size-3.5 shrink-0 text-ink-3" />
            <span className="shrink-0">执行者</span>
            <code className="saker-break min-w-0">{executor.participantID || '未记录'}</code>
          </span>
        )}
        <span className="saker-nums ml-auto shrink-0 text-ink-3">共 {fmtInt(count)} 次运行</span>
      </span>
      <span className="saker-nums flex w-full flex-wrap items-center gap-x-3 gap-y-1 text-xs text-ink-3">
        {historical && <span className="text-info">历史记录</span>}
        {alsoRunning && <span className="text-info">另有运行中</span>}
        <span title={fmtTime(run.started_at)}>开始于 {fmtAgo(run.started_at)}</span>
        <span className="inline-flex items-center gap-1">
          <Clock3 aria-hidden="true" className="size-3" />
          <span className="sr-only">耗时</span>{fmtDuration(run.started_at, run.ended_at)}
        </span>
        {tokens != null && <span>{fmtInt(tokens)} Token</span>}
        {warnings ? (
          <span className="inline-flex items-center gap-1 font-medium text-warning" title={run.warnings?.join('\n')}>
            <TriangleAlert aria-hidden="true" className="size-3.5" />{warnings} 条告警
          </span>
        ) : null}
      </span>
    </button>
  )
}

export function Runs({
  onOpenWorker,
  onOpenIntent,
  onOpenGraphIntent,
}: {
  onOpenWorker?: (id: string) => void
  onOpenIntent?: (id: string) => void
  onOpenGraphIntent?: (intentID: string) => void
}) {
  const runs = usePoll(api.runs, 4000)
  const intents = usePoll(api.intents, 6000)
  const participants = usePoll(api.participants, 8000)
  const facts = usePoll(() => api.facts({ limit: 500 }), 10000)
  const location = useConsoleLocation()
  const requestedRun = location.searchParams.get('run')
  const requestedGroup = location.searchParams.get('run_group')
  const status = location.searchParams.get('run_status')
  const failedOnly = status === 'failed'
  const runningOnly = status === 'running'
  const filtered = failedOnly || runningOnly
  const requestedSession = location.searchParams.get('session')
  const requestedCall = location.searchParams.get('call')
  const [savedSearch, setSavedSearch] = useSessionState('runs.search', '')
  const [statusSearch, setStatusSearch] = useState('')
  const filter = filtered ? statusSearch : savedSearch
  const setFilter = filtered ? setStatusSearch : setSavedSearch
  const [events, setEvents] = useState<Event[]>([])
  const [eventRun, setEventRun] = useState<string | null>(null)
  const [eventError, setEventError] = useState('')
  const [eventUpdatedAt, setEventUpdatedAt] = useState<number>()
  const [eventMissing, setEventMissing] = useState(false)
  const [eventsLoading, setEventsLoading] = useState(false)
  const [eventsRefreshing, setEventsRefreshing] = useState(false)
  const [reviewFocus, setReviewFocus] = useState<number | null>(null)
  const [locateNote, setLocateNote] = useState<{ tone: 'info' | 'warning'; text: string } | null>(null)
  const [error, setError] = useState('')
  const { feedback: copyFeedback, copy: copyText } = useCopyFeedback()
  const [canceling, setCanceling] = useState<string | null>(null)
  const [dismissingWarnings, setDismissingWarnings] = useState('')
  const cancelLock = useRef(false)
  const [notice, setNotice] = useState('')
  const [logRefresh, setLogRefresh] = useState(0)
  const refreshing = runs.loading || runs.refreshing || intents.refreshing || participants.refreshing || facts.refreshing
  function refreshAll() { runs.reload(); intents.reload(); participants.reload(); facts.reload(); setLogRefresh(n => n + 1) }

  async function dismissWarnings(run: Run) {
    setDismissingWarnings(run.id)
    setError('')
    try {
      await api.dismissRunWarnings(run.id)
      refreshAll()
    } catch (e) {
      setError(errorText(e))
    } finally {
      setDismissingWarnings('')
    }
  }


  function selectRun(id: string, replace = false) {
    if (!replace) setSidebarOpen(false)
    const query = runSelectionQuery(window.location.search, { run: id })
    navigate(window.location.pathname + '?' + query, replace)
  }

  function selectGroup(key: string, replace = false) {
    const query = runSelectionQuery(window.location.search, { group: key })
    if (!replace) setSidebarOpen(false)
    navigate(window.location.pathname + '?' + query, replace)
  }

  function setStatus(next: 'failed' | 'running' | 'all') {
    setStatusSearch('')
    const params = new URLSearchParams(window.location.search)
    for (const key of ['run', 'run_group', 'call', 'session']) params.delete(key)
    if (next !== 'all') params.set('run_status', next)
    else params.delete('run_status')
    navigate(`${window.location.pathname}?${params.toString()}`)
  }

  function openFactInGraph(factID: string) {
    navigate(`${window.location.pathname}?view=graph#${encodeURIComponent(`f:${factID}`)}`)
  }

  const groups = useMemo(() => groupRunHistory(runs.data ?? []), [runs.data])
  const groupsByKey = useMemo(() => new Map(groups.map(group => [group.key, group])), [groups])
  const runningGroups = useMemo(
    () => groupRunHistory((runs.data ?? []).filter(run => run.status === 'running')),
    [runs.data],
  )
  const failedGroups = useMemo(
    () => groupRunHistory((runs.data ?? []).filter(run => run.status === 'failed'), run => run.ended_at || run.started_at),
    [runs.data],
  )
  const intentByID = useMemo(() => {
    const m = new Map<string, Intent>()
    for (const i of intents.data ?? []) m.set(i.id, i)
    return m
  }, [intents.data])
  const intentOf = (r: Run): Intent | undefined => (!r.purpose && r.intent_id ? intentByID.get(r.intent_id) : undefined)
  const executorByIntent = useMemo(() => participantsByIntent(participants.data ?? []), [participants.data])
  const executorOf = (r: Run) => runExecutor(r, intentOf(r), executorByIntent)
  const needle = filter.trim().toLowerCase()
  const matchesFilter = (r: Run): boolean => {
    if (runMatchesFilter(r, intentOf(r), filter)) return true
    const executor = executorOf(r)
    return [executor.participantID, executor.sessionID, executor.label, executor.detail]
      .filter(Boolean)
      .join(' ')
      .toLowerCase()
      .includes(needle)
  }
  const filteredGroups = failedOnly ? failedGroups : runningOnly ? runningGroups : groups
  const visible = filteredGroups.flatMap(group => {
    const match = needle ? group.runs.find(matchesFilter) : group.runs[0]
    return match ? [{ group, match }] : []
  })
  const pinnedRun = requestedRun || requestedSession
  const selectionGroups = runningOnly && pinnedRun ? groups : filteredGroups
  const selectFirst = filtered && !pinnedRun && !requestedGroup
  const { group: currentGroup, run: current } = selectFirst
    ? { group: visible[0]?.group, run: visible[0]?.match }
    : selectRunHistory(selectionGroups, requestedRun, requestedGroup, requestedSession)
  const viewingHistory = currentGroup && current?.id !== currentGroup.runs[0].id
  const selected = current?.id ?? null
  const loadedEvents = eventRun === selected ? events : []
  const lastFailureIndex = current?.status === 'failed'
    ? loadedEvents.findLastIndex(event => event.kind === 'error' || (event.kind === 'turn_ended' && eventFailed(event)))
    : -1
  const lastFailure = loadedEvents[lastFailureIndex]
  const currentIntent = current ? intentOf(current) : undefined
  const intentWait = currentIntent?.wait
  const currentWait = intentWait && (!intentWait.registered_by_run || intentWait.registered_by_run === current?.id) ? intentWait : undefined
  const yieldOnly =
    current?.cancel_cause === 'operator_wait' ||
    current?.cancel_cause === 'action_wait'
  const currentExecutor = current ? executorOf(current) : null
  const firstLoad = runs.loading && !runs.data

  const currentGroupKey = currentGroup?.key
  useEffect(() => {
    if (!filtered && !requestedSession && !requestedCall && !requestedRun && !requestedGroup && currentGroupKey) selectGroup(currentGroupKey, true)
  }, [filtered, requestedSession, requestedCall, requestedRun, requestedGroup, currentGroupKey])

  useEffect(() => {
    const changedRun = eventRun !== selected
    let hasSnapshot = !changedRun && eventUpdatedAt !== undefined
    if (changedRun) {
      setEvents([])
      setEventUpdatedAt(undefined)
      setEventError('')
      setEventMissing(false)
      setNotice('')
      setError('')
      setReviewFocus(null)
      setLocateNote(null)
      setEventRun(selected)
    }
    if (!selected) return
    const requests = createRequestGate<Event[]>()
    const tick = () => {
      if (document.visibilityState === 'hidden') return
      void requests.run(() => api.events(selected, 400, true), {
        start: () => {
          setEventsLoading(!hasSnapshot)
          setEventsRefreshing(hasSnapshot)
        },
        value: evs => {
          setEvents(prev => (prev.length === evs.length && deepEqual(prev, evs) ? prev : evs))
          hasSnapshot = true
          setEventUpdatedAt(Date.now())
          setEventError('')
          setEventMissing(false)
        },
        error: e => {
          setEventMissing(e instanceof ApiError && e.status === 404)
          setEventError(errorText(e))
        },
        finish: () => { setEventsLoading(false); setEventsRefreshing(false) },
      })
    }
    tick()
    const timer = window.setInterval(tick, EVENT_INTERVAL_MS)
    document.addEventListener('visibilitychange', tick)
    return () => {
      requests.invalidate()
      window.clearInterval(timer)
      document.removeEventListener('visibilitychange', tick)
    }
  }, [selected, logRefresh])

  useEffect(() => {
    if (!requestedCall || !selected || eventRun !== selected) return
    const consume = () => selectRun(selected, true)
    if (eventMissing) {
      setLocateNote({ tone: 'warning', text: `这次运行没有日志记录，无法定位调用 ${requestedCall}。` })
      consume()
      return
    }
    if (eventsLoading || eventError) return
    const index = guardrailCallEventIndex(events, requestedCall)
    setReviewFocus(index >= 0 ? index : null)
    setLocateNote(
      index >= 0
        ? { tone: 'info', text: `已定位调用 ${requestedCall}（事件 #${index + 1}）` }
        : { tone: 'warning', text: `事件流（最近 ${events.length} 条）里没有调用 ${requestedCall}：记录可能已删除，或早于列表窗口。` },
    )
    consume()
  }, [requestedCall, selected, eventRun, eventsLoading, eventError, eventMissing, events])

  function locateCallInStream(callID: string) {
    const index = guardrailCallEventIndex(events, callID)
    if (index < 0) {
      setLocateNote({ tone: 'warning', text: `当前事件流（${events.length} 条）里没有调用 ${callID}：可能早于列表窗口。` })
      return
    }
    setReviewFocus(index)
    setLocateNote({ tone: 'info', text: `已定位调用 ${callID}（事件 #${index + 1}）` })
  }

  async function cancel(run: Run) {
    if (cancelLock.current) return
    cancelLock.current = true
    setCanceling(run.id)
    setError('')
    setNotice('')
    try {
      await api.cancelRun(run.id)
      setNotice('取消请求已接受，正在同步运行状态。')
      runs.reload()
    } catch (e) {
      setError(errorText(e))
    } finally { cancelLock.current = false; setCanceling(null) }
  }

  const streamLoading = eventsLoading || eventRun !== selected
  const runTokens = current ? runTokenCount(current) : undefined
  const [sidebarOpen, setSidebarOpen] = useState(false)
  const [focusedRun, setFocusedRun] = useState<string | null>(null)
  const focused = !!selected && selected === focusedRun
  const listRef = useRef<HTMLUListElement>(null)
  useEffect(() => {
    const list = listRef.current
    const viewport = list?.parentElement
    const row = list?.querySelector<HTMLElement>('button[aria-pressed="true"]')
    if (!row || !viewport || !viewport.clientHeight) return
    const box = row.getBoundingClientRect()
    const bounds = viewport.getBoundingClientRect()
    if (box.top < bounds.top || box.bottom > bounds.bottom) viewport.scrollTop += box.top - bounds.top
  }, [currentGroupKey, sidebarOpen, focused, needle])
  const selectionHidden = current && ((runningOnly && current.status !== 'running') || !matchesFilter(current))
  function revealCurrent(id: string) {
    setSavedSearch('')
    setStatusSearch('')
    const params = new URLSearchParams(runSelectionQuery(window.location.search, { run: id }))
    params.delete('run_status')
    navigate(window.location.pathname + '?' + params)
  }
  const activeFilter = filtered ? status : 'all'
  const filters = [
    { id: 'all', label: '全部', groups },
    { id: 'running', label: '运行中', groups: runningGroups },
    { id: 'failed', label: '仅失败', groups: failedGroups },
  ] as const

  return (
    <Page title="运行记录" className="@container" scroll={false}>
      <div className={cn('flex h-full min-h-0 flex-col gap-3 overflow-y-auto overscroll-contain py-3 sm:py-4 @3xl:grid @3xl:gap-4 @3xl:overflow-hidden', focused ? 'saker-run-focus @3xl:grid-cols-1' : '@3xl:grid-cols-[clamp(304px,35%,512px)_minmax(0,1fr)]', pageGutter)}>
        <WorkspaceSidebar
          label="运行列表"
          summary={runs.error || intents.error || participants.error || facts.error ? '读取失败' : `${fmtInt(visible.length)} 组运行`}
          expanded={sidebarOpen}
          onToggle={() => setSidebarOpen(open => !open)}
        >
          <Panel
            title="按意图或角色分组"
            className="flex max-h-[min(52dvh,24rem)] min-h-0 flex-1 flex-col @3xl:max-h-none"
            bodyClassName="@container flex min-h-0 flex-1 flex-col p-0"
            extra={
              runs.data && <span className="saker-nums text-xs text-ink-3">{fmtInt(visible.length)} 组</span>
            }
          >
            <div className="flex shrink-0 flex-wrap items-center gap-2 px-3 pb-2 pt-3">
              <div className="relative min-w-0 flex-1 basis-[110px]">
                <Search className="pointer-events-none absolute left-2 top-1/2 h-3.5 w-3.5 -translate-y-1/2 text-ink-3" />
                <Input
                  value={filter}
                  onChange={(e) => setFilter(e.target.value)}
                  placeholder="搜索意图、执行者、会话或模型"
                  className="h-8 pl-7 text-[12px]"
                  aria-label="过滤运行" title="按运行 ID、执行者、会话、意图标题或模型搜索"
                  type="search"
                  inputMode="search"
                  enterKeyHint="search"
                  autoComplete="off"
                  spellCheck={false}
                />
              </div>
              <Button size="icon-sm" variant="outline" className="shrink-0" aria-label="刷新执行者与运行记录" title="刷新执行者与运行记录" disabled={refreshing} onClick={refreshAll}>
                <RefreshCw className={`h-3.5 w-3.5 ${refreshing ? 'motion-safe:animate-spin' : ''}`} />
              </Button>
            </div>
            <ToggleGroup value={activeFilter} ariaLabel="运行状态筛选" className="mx-3 mb-3 grid shrink-0 grid-cols-3"
              onValueChange={next => { if (activeFilter !== next) setStatus(next as typeof filters[number]['id']) }}>
              {filters.map(item => (
                <ToggleGroupItem key={item.id} value={item.id} className="gap-1 px-1">
                  {item.label}
                  {runs.data && <span className="saker-nums text-xs text-ink-2">{fmtInt(item.groups.length)}</span>}
                </ToggleGroupItem>
              ))}
            </ToggleGroup>
            {(runs.error || intents.error || participants.error || facts.error) && (
              <div className="shrink-0 border-b border-hairline p-2.5">
                <Callout tone="destructive">
                  <div className="flex flex-wrap items-center gap-2">
                    <span>
                      {runs.error || intents.error || participants.error || facts.error}
                      {runs.error && runs.updatedAt ? ` · 上次更新 ${fmtTime(new Date(runs.updatedAt).toISOString())}` : ''}
                    </span>
                    <Button size="xs" variant="outline" onClick={refreshAll}>重试</Button>
                  </div>
                </Callout>
              </div>
            )}
            <div
              className="min-h-0 flex-1 overflow-y-auto overscroll-contain border-t border-hairline p-2 [scrollbar-color:var(--ink-3)_transparent] [scrollbar-width:thin]"
              aria-busy={firstLoad}
            >
              {firstLoad && <SkeletonList count={5} />}
              {!firstLoad && !runs.error && groups.length === 0 && (
                <EmptyState
                  compact
                  icon={Activity}
                  title="还没有运行"
                  description="创建意图后，执行记录会出现在这里。点「新建意图」开始。"
                  action={
                    <Button size="sm" onClick={() => navigate(`${window.location.pathname}?view=overview#new`)}>
                      新建意图
                    </Button>
                  }
                />
              )}
              {groups.length > 0 && visible.length === 0 && (
                <EmptyState
                  compact
                  icon={Search}
                  title={needle ? '没有匹配的运行' : failedOnly ? '没有失败运行' : '没有正在进行的运行'}
                  description={needle ? `没有匹配「${filter.trim()}」的运行。` : undefined}
                  action={<Button size="sm" variant="outline" onClick={() => needle ? setFilter('') : setStatus('all')}>{needle ? '清除搜索' : '查看全部运行'}</Button>}
                />
              )}
              <p role="status" aria-live="polite" className="sr-only">
                显示 {visible.length} / {filteredGroups.length} 组运行
              </p>
              <ul role="list" ref={listRef} className="space-y-1" aria-label="执行者与运行记录">
                {visible.map(({ group, match: r }, index) => {
                  const active = currentGroup?.key === group.key && !selectionHidden
                  const record = active && current ? current : r
                  const history = groupsByKey.get(group.key)!
                  return (
                    <li
                      key={group.key}
                      className={index >= 6 ? '[contain-intrinsic-size:auto_6rem] [content-visibility:auto]' : ''}
                    >
                      <RunRow
                        run={record}
                        executor={executorOf(record)}
                        count={history.runs.length}
                        historical={record.id !== history.runs[0].id}
                        alsoRunning={history.running && record.status !== 'running'}
                        active={active}
                        onSelect={() => {
                          if (active && record.id !== r.id) {
                            setSidebarOpen(false)
                            return
                          }
                          if (r !== group.runs[0] || runningOnly) selectRun(r.id)
                          else selectGroup(group.key)
                        }}
                      />
                    </li>
                  )
                })}
              </ul>
            </div>
          </Panel>
        </WorkspaceSidebar>

        <Panel
          className="saker-run-detail flex min-h-0 min-w-0 shrink-0 flex-col"
          bodyClassName="flex min-h-0 flex-1 flex-col p-0 @3xl:overflow-y-auto @3xl:overscroll-contain"
          title={
            <div className="flex min-w-0 flex-wrap items-center gap-2">
              <h2 className="saker-break text-base font-semibold">
                {current && <span className="mr-2 text-xs font-normal text-ink-3">{current.purpose ? '支持运行' : current.intent_id ? '意图' : '运行'}</span>}
                {currentIntent?.title || (current && purposeLabel(current.purpose)) || currentExecutor?.label || '运行详情'}
              </h2>
              {current && <StatusIndicator compact status={statusKind(current.status)} label={runStatusLabel(current)} />}
            </div>
          }
          extra={
            current && (
              <>
                {currentGroup && !runningOnly ? (
                  <>
                    <span className="shrink-0 text-xs text-ink-3">{failedOnly ? '失败记录' : '历史'} {currentGroup.runs.length}</span>
                    <Select
                      value={pinnedRun || viewingHistory ? `run:${current.id}` : 'latest'}
                      onValueChange={value => value === 'latest' ? selectGroup(currentGroup.key) : selectRun(value.slice(4))}
                    >
                      <SelectTrigger className="h-8 w-auto min-w-0 max-w-full gap-2 bg-card text-[12px]" aria-label="选择历史运行">
                        <SelectValue>{pinnedRun || viewingHistory ? fmtTime(current.started_at) + ' · ' + runStatusLabel(current) : undefined}</SelectValue>
                      </SelectTrigger>
                      <SelectContent className="max-w-[calc(100vw-2rem)]">
                        <SelectItem value="latest">{failedOnly ? '最近一次失败' : '跟随最新'}</SelectItem>
                        {currentGroup.runs.map((run, index) => (
                          <SelectItem key={run.id} value={`run:${run.id}`} className="text-[12px] [&>span:last-child]:break-all">
                            {index === 0 ? '最新 · ' : ''}{fmtTime(run.started_at)} · {runStatusLabel(run)} · {run.generation ? `第 ${run.generation} 代 · ` : ''}{run.continued_from ? '续话 · ' : ''}{run.model ? `${run.model} · ` : ''}{run.id}
                          </SelectItem>
                        ))}
                      </SelectContent>
                    </Select>
                  </>
                ) : null}
                {current.status === 'running' && (
                  <Button
                    size="xs"
                    variant="ghost"
                    className="text-destructive hover:bg-destructive/10 hover:text-destructive"
                    disabled={canceling !== null}
                    onClick={() => cancel(current)}
                  >
                    <Ban className="h-3.5 w-3.5" /> {canceling === current.id ? '取消中…' : '取消'}
                  </Button>
                )}
              </>
            )
          }
        >
          {firstLoad && (
            <div className="p-3">
              <SkeletonList count={5} />
            </div>
          )}
          {!current && !firstLoad && !runs.error && (
            <EmptyState
              icon={Activity}
              title={requestedRun || requestedGroup || requestedSession ? '未找到指定运行' : failedOnly ? '没有可显示的失败运行' : runningOnly ? '没有正在进行的运行' : '还没有运行'}
              description={requestedSession ? `没有找到会话 ${requestedSession} 对应的运行。` : "按执行者或角色选择一组运行，再从历史下拉框查看具体记录。"}
              action={
                requestedRun || requestedGroup || requestedSession ? (
                  <Button size="sm" variant="outline" onClick={refreshAll}>刷新运行记录</Button>
                ) : undefined
              }
            />
          )}
          {current && (
            <div key={current.id} className="saker-run-content flex min-h-0 flex-col @3xl:h-full">
              {selectionHidden && (
                <div className="flex shrink-0 flex-wrap items-center gap-2 border-b border-hairline bg-surface-2 px-3 py-1.5 text-xs text-ink-2">
                  当前记录不在筛选结果中
                  <Button size="xs" variant="outline" onClick={() => revealCurrent(current.id)}>清除筛选并定位</Button>
                </div>
              )}
              {notice && <p role="status" className="px-3 py-1 text-xs text-ink-2">{notice}</p>}
              {error && <p role="alert" className="saker-break px-3 py-1 text-xs text-destructive">操作失败：{error}。请检查连接后重试。</p>}
              <div className="saker-detail-header saker-run-summary shrink-0 space-y-2 border-b border-hairline px-3 py-2" hidden={focused}>
                <div className="flex flex-wrap items-center gap-x-2 gap-y-1 text-[12px] text-ink-2 sm:gap-x-4">
                  {viewingHistory && (
                    <Badge size="sm" variant="secondary">历史记录</Badge>
                  )}
                  {currentExecutor?.kind === 'executor' && currentExecutor.participantID && (
                    <span className="saker-break text-xs">执行者 <code>{currentExecutor.participantID}</code></span>
                  )}
                  <span className="saker-nums text-xs">开始 {fmtTime(current.started_at)}</span>
                  {current.session_model ? (
                    <span className="saker-break text-xs">会话上报 {current.session_model}</span>
                  ) : current.configured_model ? (
                    <span className="saker-break text-xs">启动配置 {current.configured_model}</span>
                  ) : current.model && <span className="saker-break text-xs">模型 {current.model}</span>}
                  {current.node && <span className="saker-break min-w-0 text-xs text-ink-3">节点 {current.node}</span>}
                  {current.warnings?.length && !current.warnings_dismissed ? (
                    <span className="text-warning">⚠ {current.warnings.length} 条交接告警</span>
                  ) : null}
                  <div className="flex min-w-0 items-center gap-1">
                    <span className="shrink-0 text-ink-3">运行 ID</span>
                    <code className="saker-break min-w-0 select-text text-ink-2">{current.id}</code>
                    <Button size="icon-sm" variant="ghost" aria-label="复制运行 ID" title="复制运行 ID"
                      onClick={() => void copyText(current.id, 'run:' + current.id)}>
                      <Copy className="size-3.5" />
                    </Button>
                    {copyFeedback?.key === 'run:' + current.id && (
                      <span role="status">{copyFeedback.status === 'ok' ? '已复制' : '复制失败，请手动选择 ID'}</span>
                    )}
                  </div>
                  <div className="ml-auto flex flex-wrap items-center gap-2 empty:hidden">
                    {!current.purpose && currentIntent && onOpenIntent && (
                      <Button size="xs" variant="outline" data-testid="run-intent-link"
                        onClick={() => onOpenIntent(currentIntent.id)}>查看意图</Button>
                    )}
                    {!current.purpose && current.intent_id && onOpenWorker && (
                      <Button size="xs" variant="outline" data-testid="run-open-worker"
                        onClick={() => onOpenWorker(current.intent_id)}>查看执行者</Button>
                    )}
                    {!current.purpose && current.intent_id && onOpenGraphIntent && (
                      <Button size="xs" variant="outline" data-testid="run-open-graph"
                        onClick={() => onOpenGraphIntent(current.intent_id!)}>在图谱中查看</Button>
                    )}
                  </div>
                </div>
                <div className="saker-run-metrics grid grid-cols-2 gap-px overflow-hidden rounded-lg border border-hairline bg-hairline @min-[22rem]:grid-cols-4 [&>div]:bg-card [&>div]:px-2.5 [&>div]:py-2">
                  <StatTile label="耗时" icon={<Clock3 className="size-3.5 text-info" aria-hidden="true" />} value={fmtDuration(current.started_at, current.ended_at)} />
                  <StatTile label="事件" icon={<Activity className="size-3.5 text-info" aria-hidden="true" />} value={current.events == null ? '—' : fmtInt(current.events)} />
                  <StatTile label="Token 用量" icon={<Coins className="size-3.5 text-ai" aria-hidden="true" />} value={runTokens == null ? '—' : fmtInt(runTokens)} />
                  <StatTile label="声明事实" icon={<FileText className="size-3.5 text-success" aria-hidden="true" />} value={current.declared_facts == null ? '—' : fmtInt(current.declared_facts)} />
                </div>
                {current.status === 'failed' && (
                  <Callout tone="destructive">
                    <div className="space-y-1.5" data-testid="run-failure-summary">
                      <h3 className="text-caption font-semibold">失败原因</h3>
                      <p className="saker-reading-copy saker-break text-caption leading-relaxed">{current.exit_reason || current.stop_reason || '运行记录未写明失败原因。'}</p>
                      {lastFailure && (
                        <button
                          type="button"
                          className="saker-break block whitespace-pre-wrap text-left text-caption text-ink underline decoration-hairline underline-offset-4 hover:text-primary"
                          onClick={() => {
                            setLocateNote({ tone: 'info', text: `已定位异常事件 #${lastFailureIndex + 1}` })
                            setReviewFocus(lastFailureIndex)
                          }}
                        >
                          最后一次异常 · {fmtTime(lastFailure.at)} · {lastFailure.text || lastFailure.stop_reason || lastFailure.kind}
                        </button>
                      )}
                    </div>
                  </Callout>
                )}
                {current.status !== 'failed' && (current.status === 'canceled' || current.exit_reason) && !yieldOnly && (
                  <p className="text-[12px] leading-relaxed text-warning">
                    {current.status === 'canceled' ? runCancelReason(current) : current.exit_reason}
                  </p>
                )}
                {(current.auto_resume_attempt ?? 0) > 0 && (
                  <p data-testid="run-auto-resume" className="text-[12px] leading-relaxed text-warning">
                    网络中断，自动重跑第 {current.auto_resume_attempt} 次（上限 3）
                  </p>
                )}
                {current.status === 'failed' && current.failure_class === 'intentional' && (
                  <p data-testid="run-intentional-close" className="text-[12px] leading-relaxed text-ink-2">
                    宿主主动关闭，未续跑
                  </p>
                )}
                {currentWait && (
                  <div data-testid="run-intent-wait" className="flex flex-wrap items-center gap-x-2 gap-y-1 text-[12px] leading-relaxed text-ink-2">
                    <span className="saker-break">{intentWaitText(currentWait) || '等待条件未记录'}</span>
                    {currentWait.wake_pending && (
                      <Badge size="sm" variant={currentWait.wake_reason === 'timeout' ? 'warning' : 'info'}>
                        {intentWaitWakeLabel(currentWait)}
                      </Badge>
                    )}
                  </div>
                )}
                <RunEvaluator events={loadedEvents} />
              </div>

              <div className="sticky top-0 z-10 flex shrink-0 flex-wrap items-center gap-x-3 gap-y-1 border-b border-hairline bg-card px-3 py-2">
                <h2 className="saker-section-title flex items-center gap-2">
                  <Activity aria-hidden="true" className="size-4 text-info" />事件流
                </h2>
                {locateNote ? (
                  <span className={`text-xs ${locateNote.tone === 'warning' ? 'text-warning' : 'text-primary'}`}>{locateNote.text}</span>
                ) : reviewFocus !== null ? (
                  <span className="text-xs text-primary">已在下方定位审查条目 #{reviewFocus + 1}</span>
                ) : null}
                <FreshnessPill
                  className="ml-auto"
                  state={{
                    updatedAt: eventRun === selected ? eventUpdatedAt : undefined,
                    error: eventRun === selected ? eventError : undefined,
                    loading: streamLoading,
                  }}
                  intervalMs={EVENT_INTERVAL_MS}
                />
                <Button size="xs" variant="outline" aria-pressed={focused}
                  onClick={() => setFocusedRun(focused ? null : current.id)}>
                  {focused ? <Minimize2 className="size-3.5" /> : <Maximize2 className="size-3.5" />}
                  {focused ? '退出专注' : '专注查看'}
                </Button>
              </div>
              <ScrollArea className="saker-run-stream min-h-0 max-h-[65dvh] @3xl:max-h-none @3xl:min-h-40 @3xl:flex-1">
                <div className="space-y-1 p-2">
                  {eventRun === selected && eventError && eventMissing && (
                    <Callout tone="info">
                      <div className="flex flex-wrap items-center gap-2">
                        <span>{eventUpdatedAt ? '当前日志不可读取，显示上次读到的记录。' : `这次运行没有日志记录：${eventError}`}</span>
                        <Button size="xs" variant="outline" disabled={eventsLoading || eventsRefreshing} onClick={() => setLogRefresh(n => n + 1)}>重试日志</Button>
                      </div>
                    </Callout>
                  )}
                  {eventRun === selected && eventError && !eventMissing && (
                    <Callout tone="destructive">
                      <div className="flex flex-wrap items-center gap-2">
                        <span>{eventUpdatedAt ? '日志更新失败，显示上次读到的记录。' : '日志读取失败。'}</span>
                        <Button size="xs" variant="outline" disabled={eventsLoading || eventsRefreshing} onClick={() => setLogRefresh(n => n + 1)}>重试日志</Button>
                      </div>
                      <details className="mt-1">
                        <summary className="cursor-pointer text-xs text-ink-3 hover:text-ink">错误详情</summary>
                        <div className="saker-break mt-1 font-mono text-[11px] text-ink-3">{eventError}</div>
                      </details>
                    </Callout>
                  )}
                  {streamLoading && (
                    <div aria-busy="true" className="space-y-1.5 py-1">
                      {Array.from({ length: 4 }).map((_, i) => (
                        <div key={i} className="flex items-center gap-2 px-1">
                          <Skeleton className="h-5 w-16 rounded" />
                          <Skeleton className="h-3.5 flex-1" />
                          <Skeleton className="h-3 w-12" />
                        </div>
                      ))}
                    </div>
                  )}
                  {eventRun === selected && eventUpdatedAt !== undefined && !eventError && events.length === 0 && (
                    <EmptyState
                      compact
                      icon={Activity}
                      title="日志为空"
                      description="这次运行还没有写入事件；新一轮开始后，工具调用与模型用量会出现在这里。"
                    />
                  )}
                  {loadedEvents.length > 0 && (
                    <RunReview
                      events={loadedEvents}
                      totalTokens={current.tokens}
                      focusIndex={reviewFocus}
                      onSelect={index => { setLocateNote(null); setReviewFocus(index) }}
                    />
                  )}
                  {loadedEvents.length > 0 && <RunEventStream key={current.id} runID={current.id} sessionID={current.session_id} events={loadedEvents} focusIndex={reviewFocus}
                    onFilterChange={() => { setReviewFocus(null); setLocateNote(null) }} />}

                </div>
              </ScrollArea>
              <section hidden={focused} aria-label="来源与运行参数" className="saker-detail-footer shrink-0 border-t border-hairline">
                <RunDetailsFold runID={current.id}>
                  <RememberedRunDetails key={current.id} memoryKey={`runs.metadata.${current.id}`} className="shrink-0 border-b border-hairline bg-surface-2/20">
                    <summary className="cursor-pointer select-none px-3 py-2 text-[12px] text-ink-2 transition-colors hover:bg-surface-2/60">
                      运行配置与证据
                      {(current.warnings?.length ?? 0) > 0
                        ? current.warnings_dismissed
                          ? ' · 告警已忽略'
                          : ` · ${current.warnings!.length} 条告警`
                        : ''}
                      {(current.infos?.length ?? 0) > 0 ? ` · ${current.infos!.length} 条提示` : ''}
                    </summary>
                    <div className="max-h-[38vh] space-y-2 overflow-y-auto px-3 py-2 text-[12px]">
                      <div className="flex flex-wrap items-center gap-1.5 font-mono text-[11px]">
                        <span className="saker-break min-w-0 text-[11px]">
                          启动配置 · {current.configured_model || '未知'}　会话上报 · {current.session_model || '未知'}
                          {!current.configured_model && !current.session_model && current.model && `　原记录 · ${current.model}`}
                        </span>
                        <span className="saker-break text-[11px] text-ink-3" title={current.controller_revision}>
                          Saker · {current.controller_revision?.slice(0, 10) || '提交未知'}
                          {current.controller_build_state === 'dirty' && '（构建时有未提交修改）'}
                        </span>
                        {(current.resolved_profile || current.profile) && (
                          <Badge size="sm" variant="secondary" title="历史运行记录：本次 run 所在的模型配置">
                            profile {current.resolved_profile || current.profile}
                          </Badge>
                        )}
                        {current.profile && current.profile !== current.resolved_profile && (
                          <Badge size="sm" variant="outline" title="派发时请求的 profile">
                            请求 {current.profile}
                          </Badge>
                        )}
                        {current.profile_source && (
                          <span className="text-ink-3">
                            {PROFILE_SOURCE_LABEL[current.profile_source] ?? current.profile_source}
                          </span>
                        )}
                        {current.model && <span className="text-ink-3">模型 {current.model}</span>}
                        {current.provider && <span className="text-ink-3">协议 {current.provider}</span>}
                        {current.context_window ? (
                          <span className="text-ink-3">上下文窗口 {fmtInt(current.context_window)}</span>
                        ) : current.context_tokens ? (
                          <span className="text-ink-3">上下文窗口 未知（已观测 {fmtInt(current.context_tokens)}）</span>
                        ) : null}
                        {current.purpose && <PurposeBadge purpose={current.purpose} />}
                        {current.generation && <span className="text-ink-3">第 {current.generation} 代</span>}
                        {current.continued_from && <span className="saker-break">续自 {current.continued_from}</span>}
                        {current.handoff_from && (
                          <span className="saker-break">交接自 {current.handoff_from}{current.handoff_version == null ? '' : ` · v${current.handoff_version}`}</span>
                        )}
                        {current.eval_pass != null && (
                          <span className="saker-break">评估{current.eval_pass ? '通过' : '未通过'}{current.eval_reason && ` · ${current.eval_reason}`}</span>
                        )}
                      </div>
                      <div className="flex flex-wrap items-center gap-x-3 gap-y-0.5 font-mono text-[11px] text-ink-3">
                        {current.queued_at && (
                          <>
                            <span>
                              复核排队{' '}
                              {current.queue_ms == null
                                ? fmtDuration(current.queued_at, current.execution_started_at ?? current.ended_at)
                                : `${(current.queue_ms / 1000).toFixed(1)}s`}
                            </span>
                            <span>
                              执行{' '}
                              {current.execution_ms == null
                                ? current.execution_started_at
                                  ? fmtDuration(current.execution_started_at, current.ended_at)
                                  : '尚未开始'
                                : `${(current.execution_ms / 1000).toFixed(1)}s`}
                            </span>
                          </>
                        )}
                        <span>工具失败 {current.tool_failures ?? '未记录'}</span>
                        {!!current.native_subagent_calls && (
                          <span>
                            原生 subagent {current.native_subagent_calls} 次
                            {sessionActivityLabel(current.session_activity)
                              ? ` · ${sessionActivityLabel(current.session_activity)}`
                              : ''}
                          </span>
                        )}
                        {current.note_read && (
                          <span>
                            笔记输入 v{current.note_read.version} · 写入{' '}
                            {current.note_writes?.map((ref) => `v${ref.version}`).join('、') || '无回执'}
                          </span>
                        )}
                      </div>
                      <div className="flex items-center gap-1.5">
                        <span className="shrink-0 text-ink-3">来源意图</span>
                        {currentIntent ? (
                          <span className="saker-break min-w-0 text-[12px] text-ink-2">
                            {currentIntent.title} <span className="font-mono text-ink-3">{currentIntent.id}</span>
                          </span>
                        ) : !current.purpose && current.intent_id ? (
                          <span className="min-w-0 truncate font-mono text-[11px] text-warning" title="意图记录不在账本里">
                            {current.intent_id}（意图不在账本）
                          </span>
                        ) : (
                          <span className="text-ink-3">支持运行，不挂意图</span>
                        )}
                      </div>
                      <div className="flex items-center gap-1.5">
                        <span className="shrink-0 text-ink-3">执行者</span>
                        {currentExecutor?.participantID ? (
                          <span
                            className="min-w-0 truncate text-[12px] text-ink-2"
                            title={[currentExecutor.participantID, currentExecutor.sessionID].filter(Boolean).join(' · ')}
                          >
                            <span className="font-mono">{currentExecutor.participantID}</span>
                            {currentExecutor.sessionID && (
                              <span className="ml-1 font-mono text-[11px] text-ink-3">
                                {' · 会话 '}{currentExecutor.sessionID.slice(0, 10)}…
                              </span>
                            )}
                          </span>
                        ) : (
                          <span className="text-[12px] text-ink-3">
                            {currentExecutor?.kind === 'executor' ? '执行者不在参与者列表' : '支持运行，没有执行者参与者'}
                          </span>
                        )}
                      </div>
                      <div className="flex flex-wrap items-center gap-x-3 gap-y-0.5 font-mono text-[11px] text-ink-3">
                        <span>
                          usage{' '}
                          {current.usage?.known
                            ? `in ${fmtInt(current.usage.input_tokens ?? 0)} / out ${fmtInt(current.usage.output_tokens ?? 0)} · 其中缓存输入 ${fmtInt(current.usage.cached_input_tokens ?? 0)} · ${fmtInt(current.usage.requests ?? 0)} req`
                            : current.usage
                              ? '未知（供应商未报告）'
                              : '未记录'}
                        </span>
                        {current.tool_failures !== undefined && <span>工具失败 {fmtInt(current.tool_failures)}</span>}
                        {current.exit_reason && current.status !== 'canceled' && (
                          <span className="saker-break whitespace-pre-wrap">
                            exit {current.exit_reason}
                          </span>
                        )}
                      </div>
                      {current.status === 'canceled' && (
                        <div className="min-w-0">
                          <div className="w-fit rounded border border-warning/25 bg-warning/12 px-1 font-medium text-warning">取消原因</div>
                          <div
                            className="saker-break mt-1 text-xs leading-relaxed text-ink-2"
                            title={cancelCauseText(current.cancel_cause)}
                          >
                            {runCancelReason(current)}
                          </div>
                        </div>
                      )}
                      {current.brief_path && (
                        <div className="flex items-center gap-1.5">
                          <span className="shrink-0 text-ink-3">任务书归档</span>
                          <span className="saker-break min-w-0 flex-1 truncate font-mono text-[11px] text-ink-2" title={current.brief_path}>
                            {current.brief_path}
                          </span>
                          <Button
                            size="icon-xs"
                            variant="ghost"
                            title={copyFeedback?.key === current.brief_path && copyFeedback.status === 'failed'
                              ? '复制失败：请手动选择路径'
                              : '复制任务书路径（只读，不发起文件下载）'}
                            onClick={() => void copyText(current.brief_path!, current.brief_path!)}
                          >
                            <Copy className="h-3.5 w-3.5" />
                          </Button>
                          <span className="shrink-0 text-xs text-ink-3">
                            {copyFeedback?.key === current.brief_path
                              ? copyFeedback.status === 'ok' ? '已复制' : '复制失败'
                              : '只读路径'}
                          </span>
                          {copyFeedback?.key === current.brief_path && copyFeedback.status === 'failed' && (
                            <span role="status" className="saker-break basis-full text-xs text-destructive">
                              剪贴板不可用；上面的路径可以直接选中手工复制。
                            </span>
                          )}
                          {current.brief_archive?.sha256 && (
                            <span className="shrink-0 font-mono text-[11px] text-ink-3" title={current.brief_archive.sha256}>
                              sha {current.brief_archive.sha256.slice(0, 12)}
                            </span>
                          )}
                        </div>
                      )}
                      {current.brief_archive?.status === 'pending' && (
                        <div className="saker-break rounded-md border border-warning/25 bg-warning/12 px-2.5 py-1.5 text-xs leading-relaxed text-warning" data-testid="brief-archive-pending">
                          任务书文件可能已经写成，但账本路径没有写回：本次下发无法按引用追溯。不要用后来的任务书措辞补写这份归档。
                        </div>
                      )}
                      {current.brief_archive?.status === 'write_failed' && (
                        <div className="saker-break rounded-md border border-destructive/25 bg-destructive/12 px-2.5 py-1.5 text-xs leading-relaxed text-destructive" data-testid="brief-archive-failed">
                          任务书归档写入失败：{current.brief_archive.error || '未知原因'}；本次下发无法追溯。
                        </div>
                      )}
                      <RunEvidenceView run={current} facts={facts.data ?? []} onSelectFact={openFactInGraph} />
                      {current.ingest && (
                        <div
                          className={cn(
                            'space-y-1 rounded-md border px-2.5 py-2',
                            current.ingest.committed
                              ? 'border-hairline bg-surface-2/30'
                              : 'border-warning/25 bg-warning/[0.07]',
                          )}
                        >
                          <div className="flex flex-wrap items-center gap-x-2 gap-y-1 text-[12px] font-medium">
                            {current.ingest.committed ? (
                              <ShieldCheck className="h-3.5 w-3.5 text-ink-3" />
                            ) : (
                              <TriangleAlert className="h-3.5 w-3.5 text-warning" />
                            )}
                            <span className={current.ingest.committed ? 'text-ink-2' : 'text-warning'}>
                              交接入账：{current.ingest.committed ? '已全部落账' : '运行已结束，交付未入账'}
                            </span>
                            <span className="text-xs font-normal text-ink-3">
                              声明 {fmtInt(current.ingest.declared)} 条 · 事实{' '}
                              {fmtInt(current.ingest.persisted_facts)}/{fmtInt(current.ingest.facts)} ·
                              证据 {fmtInt(current.ingest.persisted_evidence)} · 打法{' '}
                              {fmtInt(current.ingest.persisted_playbooks)}/{fmtInt(current.ingest.playbooks)} ·
                              游标 {fmtInt(current.ingest.cursor_before)}
                              {current.ingest.committed
                                ? ` → ${fmtInt(current.ingest.cursor_after)}`
                                : `（停在 ${fmtInt(current.ingest.cursor_before)}）`}
                            </span>
                          </div>
                          {!current.ingest.committed && (
                            <>
                              {(current.ingest.pending ?? []).slice(0, 8).map((p, i) => (
                                <div key={`${p.declaration_id ?? p.location ?? i}`} className="saker-break text-xs leading-relaxed text-ink-2">
                                  <span className="font-mono text-ink-1">{p.declaration_id || p.title || '未命名声明'}</span>
                                  {p.location ? <span className="ml-1 font-mono text-ink-3">{p.location}</span> : null}
                                  {(p.reasons ?? []).length > 0 ? <span>：{(p.reasons ?? []).join('；')}</span> : null}
                                </div>
                              ))}
                              {(current.ingest.pending ?? []).length > 8 && (
                                <div className="text-xs text-ink-3">
                                  …还有 {(current.ingest.pending ?? []).length - 8} 条，见 run.ingest.pending
                                </div>
                              )}
                              {(current.ingest.reasons ?? []).length > 0 && (
                                <div className="saker-break text-xs leading-relaxed text-ink-3">
                                  {(current.ingest.reasons ?? []).join('；')}
                                </div>
                              )}
                              <div className="text-xs text-ink-3">
                                修复只按同一批声明幂等补写账本，不重跑执行者、不重做外部动作：先停止 saker 并暂停项目，再执行
                                <span className="ml-1 font-mono">saker-repair --project &lt;项目&gt; --intent {current.intent_id} --ingest --commit</span>
                              </div>
                            </>
                          )}
                        </div>
                      )}
                      <AutoEvidenceSection key={current.id} run={current} />
                      {current.wait_delivery && (
                        <div className="rounded-md border border-hairline bg-surface-2/30 px-2.5 py-1.5 text-xs text-ink-3">
                          等待结果交付：
                          {current.wait_delivery.status === 'received'
                            ? '执行者已收到'
                            : current.wait_delivery.status === 'archived'
                              ? '输入已归档，等待执行者确认'
                              : '结果已就绪，等待派发归档'}
                          {current.wait_delivery.brief_path ? (
                            <span className="ml-1 font-mono">{current.wait_delivery.brief_path}</span>
                          ) : null}
                        </div>
                      )}
                      {(current.warnings?.length ?? 0) > 0 &&
                        (current.warnings_dismissed ? (
                          <div className="rounded-md border border-hairline bg-surface-2/40 px-2.5 py-2 text-xs text-ink-3">
                            交接告警已忽略（{current.warnings!.length} 条，原始记录仍保留在账本）
                          </div>
                        ) : (
                          <div className="space-y-1 rounded-md border border-warning/25 bg-warning/[0.07] px-2.5 py-2">
                            <div className="flex flex-wrap items-center gap-1.5 text-[12px] font-medium text-warning">
                              <TriangleAlert className="h-3.5 w-3.5" /> 告警（{current.warnings!.length}）
                              {current.status === 'done' && current.intent_id && (
                                <Button
                                  size="xs"
                                  variant="ghost"
                                  className="ml-auto"
                                  disabled={dismissingWarnings === current.id}
                                  onClick={() => dismissWarnings(current)}
                                >
                                  {dismissingWarnings === current.id ? '忽略中…' : '忽略这些告警'}
                                </Button>
                              )}
                            </div>
                            {current.warnings!.map((w, i) => (
                              <div key={i} className="saker-break text-xs leading-relaxed text-ink-2">
                                {/subagent/i.test(w) && (
                                  <Badge size="sm" variant="warning" className="mr-1">
                                    原生 subagent
                                  </Badge>
                                )}
                                {w}
                              </div>
                            ))}
                          </div>
                        ))}
                      {(current.infos?.length ?? 0) > 0 && (
                        <RememberedRunDetails memoryKey={`runs.infos.${current.id}`} className="rounded-md border border-hairline px-2.5 py-1.5">
                          <summary className="cursor-pointer text-xs text-ink-3">
                            交接提示（{current.infos!.length} 条，非问题）
                          </summary>
                          <div className="mt-1 space-y-1">
                            {current.infos!.map((info, i) => (
                              <div key={i} className="saker-break text-xs leading-relaxed text-ink-3">
                                {info}
                              </div>
                            ))}
                          </div>
                        </RememberedRunDetails>
                      )}
                      {!current.purpose && current.intent_id && <RunCase key={current.id} run={current} />}
                    </div>
                  </RememberedRunDetails>

                  {current.session_id && (
                    <RememberedRunDetails
                      key={`guardrail-${current.id}`}
                      memoryKey={`runs.guardrail.${current.id}`}
                      className="shrink-0 border-b border-hairline bg-surface-2/20"
                    >
                      <summary className="cursor-pointer select-none px-3 py-2 text-[12px] text-ink-2 transition-colors hover:bg-surface-2/60">
                        工具调用审批 · 会话 {current.session_id.slice(0, 10)}…
                      </summary>
                      <div className="px-3 py-2">
                        <GuardrailCard
                          session={current.session_id}
                          autoLoad={false}
                          onChanged={refreshAll}
                          onLocateCall={({ callID }) => locateCallInStream(callID)}
                        />
                      </div>
                    </RememberedRunDetails>
                  )}

                  {current.session_id && (
                    <RememberedRunDetails
                      key={`native-${current.id}`}
                      memoryKey={`runs.native.${current.id}`}
                      className="shrink-0 border-b border-hairline bg-surface-2/20"
                    >
                      <summary className="cursor-pointer select-none px-3 py-2 text-[12px] text-ink-2 transition-colors hover:bg-surface-2/60">
                        原生会话（命令目录 / 宿主历史）
                      </summary>
                      <div className="max-h-[38vh] space-y-4 overflow-y-auto overscroll-contain px-3 py-2">
                        <RunCommandsPanel runID={current.id} sessionID={current.session_id} />
                        <RunHistoryPanel runID={current.id} sessionID={current.session_id} />
                      </div>
                    </RememberedRunDetails>
                  )}

                  <RunTokenSection key={`tokens-${current.id}`} runID={current.id} />
                </RunDetailsFold>
              </section>
            </div>
          )}
        </Panel>
      </div>
    </Page>
  )
}

function RememberedRunDetails({memoryKey,className,children}:{memoryKey:string;className:string;children:ReactNode}) {
  const [open,setOpen]=useSessionState(memoryKey,false)
  return <details open={open} onToggle={e=>setOpen(e.currentTarget.open)} className={className}>{children}</details>
}

function RunDetailsFold({ runID, children }: { runID: string; children: ReactNode }) {
  const [open, setOpen] = useSessionState(`runs.details.${runID}`, false)
  return (
    <details
      open={open}
      onToggle={(e) => setOpen(e.currentTarget.open)}
      className="shrink-0 bg-surface-2/10"
    >
      <summary className="cursor-pointer select-none px-3 py-2 text-[12px] text-ink-2 transition-colors hover:bg-surface-2/60">
        运行诊断
        <span className="ml-2 text-xs font-normal text-ink-3">配置与证据 · 工具审批 · 原生会话 · Token 分账</span>
      </summary>
      <div className="border-t border-hairline">{children}</div>
    </details>
  )
}

function RunTokenSection({ runID }: { runID: string }) {
  const [open, setOpen] = useSessionState(`runs.tokens.${runID}`, false)
  const usage = useLoad(() => (open ? api.usageBreakdown() : Promise.resolve(undefined)), [open])
  return (
    <details
      open={open}
      onToggle={(e) => setOpen(e.currentTarget.open)}
      className="shrink-0 border-b border-hairline bg-surface-2/20"
    >
      <summary className="cursor-pointer select-none px-3 py-2 text-[12px] text-ink-2 transition-colors hover:bg-surface-2/60">
        本项目 Token 记账（与所选 run 无关）
        <span className="ml-2 text-xs font-normal text-ink-3">本项目累计 · 指挥官 / 执行者 / 裁判</span>
      </summary>
      <div className="px-3 py-2">
        <p className="mb-2 text-xs leading-relaxed text-ink-3">
          本项目累计，与所选 run 无关；这次 run 的用量见上方「Token 用量」。
        </p>
        <TokenBreakdownCard breakdown={usage.data} error={usage.error} loading={usage.loading} />
      </div>
    </details>
  )
}

export function AutoEvidenceSection({ run }: { run: Run }) {
  const summary = run.ingest?.auto_evidence
  const state = autoEvidenceState(summary)
  const [open, setOpen] = useState(false)
  const [detail, setDetail] = useState<AutoEvidenceDetail>()
  const [loading, setLoading] = useState(false)
  const [detailError, setDetailError] = useState('')
  const requestSeq = useRef(0)
  const canLoad = !!run.ingest && state !== 'disabled'

  async function loadDetail() {
    const seq = requestSeq.current + 1
    requestSeq.current = seq
    setLoading(true)
    setDetailError('')
    try {
      const next = await api.autoEvidence(run.id)
      if (seq !== requestSeq.current) return
      setDetail(next)
      setOpen(true)
    } catch (e) {
      if (seq !== requestSeq.current) return
      setDetail(undefined)
      setOpen(false)
      setDetailError(
        e instanceof ApiError && e.status === 404
          ? autoEvidenceMissingMessage(e.body, summary)
          : `读取自动证据清单失败：${errorText(e)}`,
      )
    } finally {
      if (seq === requestSeq.current) setLoading(false)
    }
  }

  function toggleDetail() {
    if (loading) return
    if (open) {
      setOpen(false)
      return
    }
    if (detail) {
      setOpen(true)
      return
    }
    void loadDetail()
  }

  return (
    <div data-testid="run-auto-evidence" className="space-y-1.5 rounded-md border border-hairline bg-surface-2/30 px-2.5 py-2">
      <div className="flex flex-wrap items-center gap-x-2 gap-y-1 text-[12px] font-medium">
        <FileText className="h-3.5 w-3.5 text-ink-3" aria-hidden="true" />
        <span className="text-ink-2">自动证据</span>
        {summary && (
          <span className="text-xs font-normal text-ink-3">
            {autoEvidenceLimitLabel(summary.effective_limit, summary.limit_source)}
          </span>
        )}
        {canLoad && (
          <Button
            size="xs"
            variant="ghost"
            className="ml-auto"
            aria-expanded={open && detail !== undefined}
            aria-controls={`auto-evidence-detail-${run.id}`}
            disabled={loading}
            onClick={toggleDetail}
          >
            {loading
              ? <Loader2 className="h-3.5 w-3.5 motion-safe:animate-spin" />
              : open ? <ChevronDown className="h-3.5 w-3.5" /> : <ChevronRight className="h-3.5 w-3.5" />}
            {loading ? '读取清单中…' : open ? '收起自动证据清单' : '读取自动证据清单'}
          </Button>
        )}
      </div>
      {!run.ingest && (
        <p className="text-xs leading-relaxed text-ink-3">
          尚未交接入账：没有自动证据摘要，也不读取清单。运行结束并完成入账后再核对。
        </p>
      )}
      {run.ingest && !summary && (
        <p className="text-xs leading-relaxed text-ink-3">
          交接入账没有记录自动证据摘要：可能是升级前的运行或本轮结算未写入摘要；这不等于未启用自动登记。
        </p>
      )}
      {summary && state === 'disabled' && (
        <p className="text-xs leading-relaxed text-ink-3">
          未启用自动登记（有效上限 0）：未显式声明的文件不登记，也不写自动证据清单。
        </p>
      )}
      {summary && state === 'enabled' && (
        <div className="space-y-1 text-xs leading-relaxed text-ink-2">
          <p className="saker-break">
            {summary.manifest ? (
              <>
                清单 <code className="font-mono text-[11px] text-ink-2">{summary.manifest}</code>
                {summary.manifest_at ? <> · 判定 {fmtTime(summary.manifest_at)}</> : null}
              </>
            ) : summary.manifest_error ? (
              <span className="font-medium text-warning">自动证据清单未写入。</span>
            ) : (
              '摘要没有记录清单路径。'
            )}
          </p>
          {summary.manifest_error && (
            <p className="saker-break font-medium text-warning" data-testid="run-auto-evidence-error">
              清单写入失败：{summary.manifest_error}
            </p>
          )}
          <p className="saker-break text-ink-3">{autoEvidenceCountsSummary(summary.counts)}</p>
        </div>
      )}
      {detailError && (
        <div role="alert">
          <Callout tone={detailError.startsWith('读取自动证据清单失败') ? 'destructive' : 'info'}>
            <span className="saker-break text-xs leading-relaxed">{detailError}</span>
          </Callout>
        </div>
      )}
      {open && detail && (
        <div id={`auto-evidence-detail-${run.id}`} className="space-y-1.5 border-t border-hairline pt-2" data-testid="run-auto-evidence-detail">
          <p className="saker-break text-[11px] leading-relaxed text-ink-3">
            清单 <code className="font-mono">{detail.manifest || summary?.manifest || '未记录路径'}</code>；只记录路径、处置与证据 ID，不含文件正文。
          </p>
          <div className="flex flex-wrap items-center gap-x-2 gap-y-1 text-xs text-ink-2">
            <span className="font-medium">清单头行</span>
            <Badge size="sm" variant={detail.header.effective_limit > 0 ? 'secondary' : 'warning'}>
              {autoEvidenceLimitLabel(detail.header.effective_limit, detail.header.limit_source)}
            </Badge>
            {detail.header.at && <span className="saker-nums">判定 {fmtTime(detail.header.at)}</span>}
            {detail.header.since && <span className="saker-nums">只计 {fmtTime(detail.header.since)} 后修改的文件</span>}
            <span className="saker-nums">文件处置 {fmtInt(detail.total)} 条</span>
            {detail.header.run && <span className="saker-break font-mono text-[11px] text-ink-3">运行 {detail.header.run}</span>}
            {detail.header.intent && <span className="saker-break font-mono text-[11px] text-ink-3">意图 {detail.header.intent}</span>}
          </div>
          <p className="saker-break text-xs text-ink-3">{autoEvidenceCountsSummary(detail.counts)}</p>
          {detail.entries.length === 0 ? (
            <p className="text-xs leading-relaxed text-ink-3">清单没有逐文件条目。</p>
          ) : (
            <ul
              role="list"
              aria-label="自动证据逐文件处置"
              className="max-h-[24rem] space-y-1 overflow-y-auto overscroll-contain pr-1 [scrollbar-color:var(--ink-3)_transparent] [scrollbar-width:thin]"
            >
              {detail.entries.map((entry, index) => (
                <li
                  key={`${entry.path}-${index}`}
                  className="flex min-w-0 flex-wrap items-start gap-x-2 gap-y-0.5 rounded border border-hairline/70 bg-card/40 px-2 py-1 text-[11px] leading-relaxed"
                >
                  <Badge size="sm" variant={autoEvidenceDispositionTone(entry.disposition)} className="shrink-0">
                    {autoEvidenceDispositionLabel(entry.disposition)}
                  </Badge>
                  <code className="saker-break min-w-0 flex-1 font-mono text-[11px] text-ink-2">{entry.path || '（空路径）'}</code>
                  {entry.evidence_id && (
                    <span className="shrink-0 text-ink-3">
                      证据 <code className="saker-break font-mono text-[11px] text-ink-2">{entry.evidence_id}</code>
                    </span>
                  )}
                  {typeof entry.size === 'number' && <span className="saker-nums shrink-0 text-ink-3">{fmtBytes(entry.size)}</span>}
                  {entry.error && <span className="saker-break basis-full text-warning">原因：{entry.error}</span>}
                </li>
              ))}
            </ul>
          )}
          <p className="text-[11px] leading-relaxed text-ink-3">
            超出上限的文件只记入清单（omitted_limit），不会登记为证据；显式声明与重复内容不占额度。
          </p>
        </div>
      )}
    </div>
  )
}
