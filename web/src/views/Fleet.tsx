import { memo, useCallback, useMemo, useState } from 'react'
import { pendingCount } from '@/lib/project-status'
import {
  Activity,
  ArrowUpRight,
  Bot,
  CircleDashed,
  Flag,
  FolderKanban,
  FolderPlus,
  RefreshCw,
  SearchX,
  Server,
  SlidersHorizontal,
  TriangleAlert,
} from 'lucide-react'
import {
  Button,
  Callout,
  Chip,
  EmptyState,
  Meter,
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
  Skeleton,
  SkeletonList,
  StatTile,
  StatusIndicator,
  type StatusKind,
} from '@cyber/ui'
import {
  remainingGoals, sumCounts, cumulativeTokens, runDistribution, minuteUsage, fleetLane, runningSummary, type FleetLane,
} from '@/lib/dashboard'
import { Page, Panel } from '@/components/Page'
import { FleetTimeline } from '@/components/FleetTimeline'
import { isPhaseActive, PHASE_LABEL, phaseDetail, phaseOf, phaseProgress } from '@/lib/decider'
import { fmtDuration, fmtInt, fmtTime, runStatusLabel } from '@/lib/format'
import { useFleetClock } from '@/lib/fleet-clock'
import { navigate } from '@/lib/navigation'
import type { AsyncState } from '@/lib/hooks'
import type { FleetProject, FleetResponse, FleetRun, FleetTask } from '@/lib/types'

function openProject(id: string, opts: { view?: string; run?: string; intent?: string } = {}) {
  const params = new URLSearchParams()
  if (opts.view) params.set('view', opts.view)
  if (opts.run) params.set('run', opts.run)
  const qs = params.toString()
  const hash = opts.intent ? `#${encodeURIComponent(opts.intent)}` : ''
  window.location.assign(`/p/${encodeURIComponent(id)}/${qs ? `?${qs}` : ''}${hash}`)
}

/** Commander phase → the one status vocabulary every list shares. */
function phaseStatus(phase: string): StatusKind {
  if (isPhaseActive(phase)) return 'running'
  if (phase === 'paused') return 'warning'
  if (phase === 'blocked') return 'error'
  if (phase === 'loading') return 'pending'
  return 'idle'
}

/** Direction / run status → the same status vocabulary. */
function openTimelineRun(project: string, run?: string) {
  openProject(project, run ? { view: 'runs', run } : {})
}

function runStatus(status: string): StatusKind {
  switch (status) {
    case 'running':
      return 'running'
    case 'pending':
    case 'waiting':
      return 'pending'
    case 'done':
      return 'success'
    case 'failed':
      return 'error'
    case 'canceled':
    case 'parked':
      return 'warning'
    default:
      return 'idle'
  }
}

const STATUS_TEXT: Record<string, string> = {
  running: '在跑',
  pending: '待办',
  waiting: '等待',
  done: '完成',
  failed: '失败',
  canceled: '取消',
  parked: '停放',
}

/**
 * One project row in the density-first table: the name is the entity, the
 * status and commander columns say what it is doing now, and the last columns
 * carry the numbers an operator compares across projects. The previous
 * per-project card repeated the same labels once per card and pushed the
 * comparison off-screen. The two things that must survive the switch are the
 * link into the project and the pause reason, so both live in the first two
 * cells instead of in a hover-only tooltip.
 */
function ProjectRound({ project }: { project: FleetProject }) {
  const dec = project.decider
  const phase = phaseOf(dec)
  const active = isPhaseActive(phase)
  const now = useFleetClock(active)
  const since = dec.activity?.since ? new Date(dec.activity.since).getTime() : 0
  const elapsed = since > 0 ? Math.max(0, Math.round((now - since) / 1000)) : 0
  const bar = active ? phaseProgress(elapsed) : 0
  return (
    <>
      <div className="flex items-baseline gap-1.5 text-xs leading-4 text-ink-3">
        <span className="saker-nums font-mono text-ink-2">
          {dec.rounds ? `第 ${fmtInt(dec.rounds)} 轮` : '待命'}
        </span>
        {active && elapsed > 0 && <span className="saker-nums font-mono">{elapsed}s</span>}
      </div>
      <Meter
        value={bar}
        max={100}
        tone={phase === 'paused' || phase === 'blocked' ? 'warning' : 'info'}
        className="mt-1.5 h-1 w-20 max-w-full"
        aria-label="指挥官本轮进度"
      />
      {dec.activity?.wake && (
        <div className="mt-1 truncate font-mono text-[11px] leading-4 text-ink-3" title={`下次唤醒 ${dec.activity.wake}`}>
          唤醒 {dec.activity.wake}
        </div>
      )}
    </>
  )
}

function runningText(count: number | undefined, limited?: boolean) {
  if (count == null || (limited && count === 0)) return '—'
  return (limited ? '≥' : '') + fmtInt(count)
}

function ProjectRow({ project }: { project: FleetLane }) {
  const dec = project.decider
  const phase = phaseOf(dec)
  const detail = phaseDetail(dec)
  const statusNote = phase === 'paused' && dec.paused_reason ? `暂停原因：${dec.paused_reason}` : detail
  const recent = project.recent_runs?.[0]
  const tokens = cumulativeTokens(project)
  const pending = pendingCount(project.intents.pending, project.intents.stopped)
  const goalsOpen = remainingGoals(project.goals)

  return (
    <tr role="row" className="align-top transition-colors hover:bg-surface-2/60 focus-within:bg-surface-2/60">
      <th role="rowheader" scope="row" className="px-3 py-2.5 text-left font-normal">
        <a
          href={`/p/${encodeURIComponent(project.id)}/`}
          className="group inline-flex max-w-full items-center gap-1 rounded-sm text-[13px] font-medium leading-5 text-ink hover:text-primary focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring/50"
          title={`进入项目 ${project.name}`}
        >
          <span className="truncate">{project.name}</span>
          <ArrowUpRight aria-hidden="true" className="size-3.5 shrink-0 text-ink-3 group-hover:text-primary" />
        </a>
        <div className="saker-break mt-0.5 line-clamp-1 text-xs leading-4 text-ink-3" title={project.scope || project.id}>
          {project.scope || project.id}
        </div>
      </th>
      <td role="cell" className="px-3 py-2.5">
        <span aria-hidden="true" className="saker-fleet-cell-label">状态</span>
        <StatusIndicator
          status={phaseStatus(phase)}
          label={PHASE_LABEL[phase] ?? phase}
          compact
          className="shrink-0"
        />
        <div className="mt-1 line-clamp-2 text-xs leading-4 text-ink-3" title={statusNote}>
          {statusNote}
        </div>
      </td>
      <td role="cell" className="px-3 py-2.5">
        <span aria-hidden="true" className="saker-fleet-cell-label">指挥官</span>
        <ProjectRound project={project} />
      </td>
      <td role="cell" className="px-3 py-2.5 text-xs leading-5 text-ink-3">
        <span aria-hidden="true" className="saker-fleet-cell-label">待处理</span>
        <div>
          <span className="saker-nums font-mono text-[13px] text-ink">{pending === undefined ? '—' : fmtInt(pending)}</span> 待派
        </div>
        <div>
          在跑 <span className="saker-nums font-mono">{runningText(project.intents.running, project.runningLimited)}</span>
        </div>
        {goalsOpen !== 0 && (
          <div>
            未达目标 <span className="saker-nums font-mono">{goalsOpen === undefined ? '—' : fmtInt(goalsOpen)}</span>
          </div>
        )}
      </td>
      <td role="cell" className="px-3 py-2.5 text-xs leading-4 text-ink-3">
        <span aria-hidden="true" className="saker-fleet-cell-label">最近活动</span>
        {recent ? (
          <>
            <div className="flex min-w-0 items-center gap-1.5">
              <StatusIndicator status={runStatus(recent.status)} label={runStatusLabel(recent)} compact className="shrink-0" />
              <span className="truncate text-[12px] text-ink-2" title={recent.title}>
                {recent.title || '—'}
              </span>
            </div>
            <time className="saker-nums mt-0.5 block font-mono text-[11px] text-ink-3" dateTime={recent.started_at}>
              {fmtTime(recent.started_at)}
            </time>
          </>
        ) : (
          <span>还没有运行</span>
        )}
      </td>
      <td role="cell" className="saker-nums px-3 py-2.5 text-right font-mono text-[11px] leading-5 text-ink-2">
        <span aria-hidden="true" className="saker-fleet-cell-label font-sans">累计</span>
        <span className="break-all" title="项目累计已记录用量">{tokens === undefined ? '—' : fmtInt(tokens) + ' tok'}</span>
        {Boolean(project.usage?.unknown_usage_runs || project.usage?.missing_usage) && <span className="block font-sans text-xs text-warning">部分未上报</span>}
      </td>
    </tr>
  )
}

function RunDistribution({ projects }: { projects: FleetProject[] }) {
  const distribution = runDistribution(projects)
  if (!distribution?.total) return null
  const { total, parts } = distribution
  return <Panel title="运行分布" extra={<span className="text-xs text-ink-3">所选项目 · 全部时间与节点</span>} bodyClassName="p-4">
    <div className="flex flex-wrap items-center gap-4">
      <div className="relative grid size-24 shrink-0 place-items-center">
        <svg viewBox="0 0 100 100" aria-hidden="true" className="absolute inset-0 -rotate-90">
          {parts.map(({ color, value, label }, i) => {
            const before = parts.slice(0, i).reduce((n, p) => n + p.value, 0)
            const length = value / total * 100
            return <circle key={label} cx="50" cy="50" r="44" pathLength="100"
              fill="none" stroke={color} strokeWidth="9" strokeDasharray={`${length} ${100 - length}`} strokeDashoffset={-before / total * 100} />
          })}
        </svg>
        <span className="saker-nums text-center font-mono font-semibold" style={{ fontSize: fmtInt(total).length > 5 ? 12 : 18 }}>
          {fmtInt(total)}<span className="block font-sans text-xs font-normal text-ink-3">总计</span>
        </span>
      </div>
      <dl className="grid min-w-20 flex-1 gap-1.5 text-xs">
        {parts.map(part => <div key={part.label} className="flex items-center justify-between gap-1">
          <dt className="flex items-center gap-2 text-ink-2"><span className="size-2 rounded-full" style={{ background: part.color }} />{part.label}</dt>
          <dd className="saker-nums font-mono text-ink">{fmtInt(part.value)}</dd>
        </div>)}
      </dl>
    </div>
  </Panel>
}

const ProjectTable = memo(function ProjectTable({ projects }: { projects: FleetLane[] }) {
  return (
    <div className="saker-panel saker-fleet-projects @container overflow-hidden rounded-xl">
      <div
        role="region"
        aria-labelledby="fleet-projects-caption"
        tabIndex={0}
        className="overflow-x-auto overscroll-x-contain [scrollbar-color:var(--ink-3)_transparent] [scrollbar-width:thin] focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring/50"
      >
        <table role="table" aria-labelledby="fleet-projects-caption" className="w-full min-w-0 table-fixed border-separate border-spacing-0 text-[12px]">
          <caption id="fleet-projects-caption" className="sr-only">
            项目：名称、状态、指挥官轮次与进度、待处理、最近活动、累计 token
          </caption>
          <thead role="rowgroup" className="bg-surface-2 text-left text-xs font-medium text-ink-3">
            <tr role="row">
              <th role="columnheader" scope="col" className="w-[27%] border-b border-hairline px-3 py-2 font-medium">项目</th>
              <th role="columnheader" scope="col" className="w-[17%] border-b border-hairline px-3 py-2 font-medium">状态</th>
              <th role="columnheader" scope="col" className="w-[16%] border-b border-hairline px-3 py-2 font-medium">指挥官</th>
              <th role="columnheader" scope="col" className="w-[11%] border-b border-hairline px-3 py-2 font-medium">待处理</th>
              <th role="columnheader" scope="col" className="w-[20%] border-b border-hairline px-3 py-2 font-medium">最近活动</th>
              <th role="columnheader" scope="col" className="w-[9%] border-b border-hairline px-3 py-2 text-right font-medium">累计</th>
            </tr>
          </thead>
          <tbody role="rowgroup">
            {projects.map((project) => (
              <ProjectRow key={project.id} project={project} />
            ))}
          </tbody>
        </table>
      </div>
    </div>
  )
})

type Row =
  | { key: string; kind: 'running'; project: FleetProject; task: FleetTask }
  | { key: string; kind: 'open'; project: FleetProject; task: FleetTask }
  | { key: string; kind: 'done'; project: FleetProject; run: FleetRun }

function rowStart(row: Row): number {
  if (row.kind === 'running') {
    return new Date(row.task.pulse?.started_at ?? row.task.created_at).getTime()
  }
  if (row.kind === 'open') return new Date(row.task.created_at).getTime()
  return new Date(row.run.started_at).getTime()
}

function openRow(row: Row) {
  if (row.kind === 'open') {
    // The graph selects by graph key: a bare id is not in model.byId, so the
    // page would open with nothing selected. `s:` is the step/intent key.
    openProject(row.project.id, { view: 'graph', intent: `s:${row.task.id}` })
    return
  }
  if (row.kind === 'running') {
    openProject(row.project.id, row.task.run_id ? { view: 'runs', run: row.task.run_id } : { view: 'runs' })
    return
  }
  openProject(row.project.id, { view: 'runs', run: row.run.id })
}

/** The row list: live directions first, then queued, then what just finished. */
const TasksTable = memo(function TasksTable({
  projects,
  nodeFilter,
  onlyRunning,
  hasFilter,
  onClearFilter,
}: {
  projects: FleetProject[]
  nodeFilter: string
  onlyRunning: boolean
  hasFilter: boolean
  onClearFilter: () => void
}) {
  const rows = useMemo(() => {
    const running: Row[] = []
    const open: Row[] = []
    const done: Row[] = []
    const nodeMatches = (node?: string) => !nodeFilter || node === nodeFilter

    for (const project of projects) {
      for (const task of project.running) {
        if (!nodeMatches(task.node)) continue
        running.push({ key: `r:${project.id}:${task.id}`, kind: 'running', project, task })
      }
      if (!onlyRunning) {
        for (const task of project.open) {
          // A queued direction has no node yet (the fleet projection only
          // assigns one once it runs), so a node filter must not hide it: the
          // 待派 count above still includes it.
          open.push({ key: `o:${project.id}:${task.id}`, kind: 'open', project, task })
        }
        let finished = 0
        for (const run of project.recent_runs) {
          if (run.status === 'running' || !nodeMatches(run.node)) continue
          done.push({ key: `d:${project.id}:${run.id}`, kind: 'done', project, run })
          if (++finished >= 4) break
        }
      }
    }
    running.sort((a, b) => rowStart(a) - rowStart(b))
    open.sort((a, b) => rowStart(a) - rowStart(b))
    done.sort((a, b) => rowStart(b) - rowStart(a))
    return [...running, ...open, ...done].slice(0, 80)
  }, [projects, nodeFilter, onlyRunning])

  if (rows.length === 0) {
    return hasFilter ? (
      <EmptyState
        compact
        icon={Activity}
        title="没有匹配的运行"
        description="当前筛选下没有在跑、排队或刚结束的意图；清空筛选可查看全部。"
        action={<Button size="sm" variant="outline" onClick={onClearFilter}>清空筛选</Button>}
      />
    ) : (
      <EmptyState
        compact
        icon={Activity}
        title="还没有运行"
        description="派发意图、执行者跑起来之后，在跑 / 排队 / 刚结束的运行会按时间出现在这里。"
      />
    )
  }

  return (
    // Guide `responsive-table`: the scroll container is the region that carries
    // the accessible name, is focusable so a keyboard can scroll it, and is the
    // container-query context for the column set (container, not viewport, so
    // the table adapts when the console is docked narrow).
    <div
      role="region"
      aria-labelledby="fleet-tasks-caption"
      tabIndex={0}
      className="saker-inset max-h-[min(560px,70vh)] overflow-auto overscroll-contain rounded-b-xl [scrollbar-color:var(--ink-3)_transparent] [scrollbar-width:thin] @container focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring/50 focus-visible:ring-inset"
    >
      <table className="w-full min-w-0 table-fixed border-separate border-spacing-0 text-[12px]">
        <caption id="fleet-tasks-caption" className="sr-only">
          每条运行：项目、运行、状态、时长、上下文占用、事件数、token
        </caption>
        {/* Sticky needs an opaque fill of its own; `border-collapse: separate`
            keeps cell borders painted while the header moves over the rows. */}
        <thead className="sticky top-0 z-10 bg-surface-2 text-left text-xs font-medium text-ink-3">
          <tr>
            <th scope="col" className="hidden w-[130px] border-b border-hairline px-2.5 py-2 font-medium @sm:table-cell">
              项目
            </th>
            <th scope="col" className="border-b border-hairline px-2.5 py-2 font-medium">
              运行
            </th>
            <th scope="col" className="w-[84px] border-b border-hairline px-2.5 py-2 font-medium">
              状态
            </th>
            <th scope="col" className="hidden w-[96px] border-b border-hairline px-2.5 py-2 text-right font-medium @sm:table-cell">
              时长
            </th>
            <th scope="col" className="hidden w-[150px] border-b border-hairline px-2.5 py-2 font-medium @md:table-cell">
              上下文 / 静默
            </th>
            <th scope="col" className="hidden w-[72px] border-b border-hairline px-2.5 py-2 text-right font-medium @lg:table-cell">
              事件
            </th>
            <th scope="col" className="hidden w-[84px] border-b border-hairline px-2.5 py-2 text-right font-medium @sm:table-cell">
              tokens
            </th>
            <th scope="col" className="w-10 border-b border-hairline px-2 py-2">
              <span className="sr-only">打开</span>
            </th>
          </tr>
        </thead>
      <tbody>
        {rows.map((row) => {
          const node = row.kind === 'done' ? row.run.node : row.task.node
          const title = row.kind === 'done' ? row.run.title : row.task.title
          const status = row.kind === 'done' ? row.run.status : row.task.status
          const pulse = row.kind === 'running' ? row.task.pulse : undefined
          const idle = pulse?.idle_seconds ?? 0
          const ctxTokens = pulse?.context_tokens ?? 0
          const ctxWindow = pulse?.context_window ?? 0
          const ctxPct = ctxWindow > 0 ? Math.round((ctxTokens / ctxWindow) * 100) : 0
          const events = row.kind === 'done' ? row.run.events : row.kind === 'running' ? (pulse?.events ?? 0) : 0
          const tokens = row.kind === 'done' ? (row.run.tokens ?? 0) : 0
          const purpose = row.kind === 'done' ? row.run.purpose : undefined
          const stop = row.kind === 'done' ? row.run.stop_reason : undefined
          return (
            <tr
              key={row.key}
              tabIndex={0}
              className="cursor-pointer transition-colors [&>*]:border-b [&>*]:border-hairline hover:bg-surface-2/60 focus-visible:bg-surface-3 focus-visible:outline-none"
              onClick={() => openRow(row)}
              onKeyDown={(event) => {
                if (event.key === 'Enter' || event.key === ' ') {
                  event.preventDefault()
                  openRow(row)
                }
              }}
              title={stop ? `停止原因：${stop}` : undefined}
            >
              <td className="hidden truncate px-2.5 py-3 text-caption text-ink-3 @sm:table-cell" title={row.project.name}>
                {row.project.name}
              </td>
              <th scope="row" className="min-w-0 px-2.5 py-3 text-left font-normal">
                <div className="flex min-w-0 items-center gap-1.5">
                  <span className="saker-break line-clamp-2 min-w-0 flex-1 text-caption text-ink @sm:line-clamp-1" title={title}>
                    {title || '—'}
                  </span>
                  {node && (
                    <span className="hidden shrink-0 rounded bg-surface-2 px-1.5 py-0.5 font-mono text-[11px] text-ink-3 @sm:inline">
                      {node}
                    </span>
                  )}
                  {purpose && <span className="hidden shrink-0 text-xs text-ai @sm:inline">{purpose}</span>}
                  {row.kind !== 'done' && row.task.attempts > 1 && (
                    <span className="hidden shrink-0 font-mono text-[11px] text-ink-3 @sm:inline">
                      第 {row.task.attempts} 次
                    </span>
                  )}
                </div>
                <span className="mt-0.5 block truncate text-xs text-ink-3 @sm:hidden" title={row.project.name}>
                  {row.project.name}
                </span>
              </th>
              <td className="px-2.5 py-3">
                <StatusIndicator
                  status={runStatus(status)}
                  label={row.kind === 'done' ? runStatusLabel(row.run) : (STATUS_TEXT[status] ?? status)}
                  compact
                />
              </td>
              <td className="hidden whitespace-nowrap px-2.5 py-3 text-right font-mono text-[11px] text-ink-3 @sm:table-cell">
                <span className="saker-nums">
                  {row.kind === 'done'
                    ? row.run.ended_at ? fmtDuration(row.run.started_at, row.run.ended_at) : '—'
                    : <LiveDuration from={row.kind === 'open' ? row.task.created_at : (row.task.pulse?.started_at ?? row.task.created_at)} />}
                </span>
                {row.kind === 'open' && <span className="ml-1 text-xs text-warning">排队</span>}
              </td>
              <td className="hidden px-2.5 py-3 @md:table-cell">
                {row.kind === 'running' ? (
                  ctxWindow > 0 && ctxTokens > 0 ? (
                    <div
                      className="flex items-center gap-2"
                      title={`上下文 ${fmtInt(ctxTokens)} / ${fmtInt(ctxWindow)} tok${pulse?.state ? ` · ${pulse.state}` : ''}`}
                    >
                      <Meter
                        value={Math.min(ctxTokens, ctxWindow)}
                        max={ctxWindow}
                        tone={ctxPct >= 80 ? 'warning' : 'info'}
                        className="h-1 w-20"
                        aria-label="上下文占用"
                      />
                      <span className="saker-nums whitespace-nowrap font-mono text-[11px] text-ink-3">
                        {ctxPct}%
                      </span>
                    </div>
                  ) : (
                    <div
                      className="flex items-center gap-2"
                      title={pulse?.state ? `harness：${pulse.state}` : '还没有 usage 事件'}
                    >
                      <Meter
                        value={Math.min(idle, 1800)}
                        max={1800}
                        tone={idle > 600 ? 'warning' : 'info'}
                        className="h-1 w-20"
                        aria-label="运行静默进度"
                      />
                      <span className="saker-nums whitespace-nowrap font-mono text-[11px] text-ink-3">
                        静默 {idle}s
                      </span>
                    </div>
                  )
                ) : row.kind === 'done' ? (
                  <span className="saker-nums text-xs text-ink-3">
                    {row.run.declared_facts ? `${fmtInt(row.run.declared_facts)} 事实` : '—'}
                  </span>
                ) : (
                  <span className="text-xs text-ink-3">等待派发</span>
                )}
              </td>
              <td className="saker-nums hidden whitespace-nowrap px-2.5 py-3 text-right font-mono text-[11px] text-ink-3 @lg:table-cell">
                {events || '—'}
              </td>
              <td className="saker-nums hidden whitespace-nowrap px-2.5 py-3 text-right font-mono text-[11px] text-ink-3 @sm:table-cell">
                {tokens ? fmtInt(tokens) : '—'}
              </td>
              <td className="px-2 py-3 text-right">
                <Button
                  size="icon-xs"
                  variant="ghost"
                  aria-label="打开这条运行"
                  title="打开这条运行"
                  onClick={(event) => {
                    event.stopPropagation()
                    openRow(row)
                  }}
                >
                  <ArrowUpRight className="h-3.5 w-3.5" />
                </Button>
              </td>
            </tr>
          )
        })}
      </tbody>
      </table>
    </div>
  )
})

function LiveDuration({ from }: { from: string }) {
  return fmtDuration(from, undefined, useFleetClock())
}

const FailedRuns = memo(function FailedRuns({ projects, windowMinutes }: { projects: FleetProject[]; windowMinutes: number }) {
  const entries = useMemo(() => projects.flatMap(project => project.recent_runs.flatMap(run => {
    if (run.status !== 'failed') return []
    const at = Date.parse(run.ended_at || run.started_at)
    return Number.isFinite(at) ? [{ project, run, at }] : []
  })).sort((a, b) => b.at - a.at), [projects])
  const now = useFleetClock(entries.length > 0)
  const start = now - windowMinutes * 60_000
  const failedRuns = entries.filter(({ at }) => at >= start && at <= now)
  return (
    <Panel
      aria-label="时间窗内的失败运行"
      title="近期失败"
      extra={failedRuns.length > 0 && <span className="saker-nums text-caption text-destructive">{fmtInt(failedRuns.length)}</span>}
      bodyClassName="p-0"
    >
      {failedRuns.length === 0 ? (
        <p className="saker-reading-meta px-4 py-4 text-ink-3">当前时间窗内未见失败记录。</p>
      ) : (
        <ul className="max-h-72 divide-y divide-hairline overflow-y-auto overscroll-contain">
          {failedRuns.map(({ project, run, at }) => (
            <li key={`${project.id}/${run.id}`}>
              <button
                type="button"
                className="flex w-full items-start gap-2.5 px-4 py-3 text-left hover:bg-surface-2 focus-visible:outline-2 focus-visible:-outline-offset-2 focus-visible:outline-ring"
                onClick={() => openProject(project.id, { view: 'runs', run: run.id })}
              >
                <TriangleAlert aria-hidden="true" className="mt-0.5 size-3.5 shrink-0 text-destructive" />
                <span className="min-w-0 flex-1">
                  <span className="saker-break block text-caption font-medium text-ink">{run.title || run.id}</span>
                  <span className="saker-reading-meta mt-0.5 flex flex-wrap items-baseline gap-x-2 text-ink-3">
                    {project.name}
                    <time className="saker-nums" dateTime={new Date(at).toISOString()}>{fmtTime(new Date(at).toISOString())}</time>
                  </span>
                </span>
                <ArrowUpRight aria-hidden="true" className="mt-0.5 size-3.5 shrink-0 text-ink-3" />
              </button>
            </li>
          ))}
        </ul>
      )}
    </Panel>
  )
})

const WINDOWS = [
  { minutes: 30, label: '30m' },
  { minutes: 60, label: '1h' },
  { minutes: 180, label: '3h' },
]

export function Fleet({ fleet }: { fleet: AsyncState<FleetResponse> }) {
  const [windowMinutes, setWindowMinutes] = useState(60)
  const [projectFilter, setProjectFilter] = useState('')
  const [nodeFilter, setNodeFilter] = useState('')
  const [onlyRunning, setOnlyRunning] = useState(false)

  const data = fleet.data
  // The wire format is Go's: an empty slice marshals as null, not []. Normalise
  // once here so every consumer can treat the lists as arrays.
  const projects = useMemo(
    () =>
      (data?.projects ?? []).map((p) => ({
        ...p,
        running: p.running ?? [],
        open: p.open ?? [],
        recent_runs: p.recent_runs ?? [],
        token_series: p.token_series ?? [],
      })),
    [data],
  )
  const nodes = data?.nodes ?? []

  const filteredProjects = useMemo(
    () => projects.filter((project) => !projectFilter || project.id === projectFilter),
    [projects, projectFilter],
  )

  // The timeline is node-aware: filtering by node drops the other nodes' bars
  // and adjusts the lane's running count instead of hiding the project.
  const timelineProjects = useMemo(
    () => filteredProjects.map(project => fleetLane(project, nodeFilter)),
    [filteredProjects, nodeFilter],
  )

  const { count: running, limited } = runningSummary(timelineProjects)
  const partialNodes = projects.some(p => p.running.length !== p.intents.running || p.running.some(row => !row.node))
  const activeDeciders = filteredProjects.filter((p) => isPhaseActive(phaseOf(p.decider))).length
  const pending = filteredProjects.reduce<number | undefined>((sum, project) => {
    const count = pendingCount(project.intents.pending, project.intents.stopped)
    return sum === undefined || count === undefined ? undefined : sum + count
  }, 0)
  const goalsOpen = sumCounts(filteredProjects.map(p => remainingGoals(p.goals)))
  const usage = useMemo(() => data && !onlyRunning
    ? minuteUsage(filteredProjects, data.generated_at, windowMinutes, nodeFilter) : undefined,
    [data, filteredProjects, windowMinutes, nodeFilter, onlyRunning])
  const filtered = Boolean(projectFilter || nodeFilter || onlyRunning)
  const visibleTimeline = useMemo(() => onlyRunning ? timelineProjects.map(project => ({
    ...project, recent_runs: project.recent_runs.filter(run => run.status === 'running'),
  })) : timelineProjects, [onlyRunning, timelineProjects])
  const clearFilters = useCallback(() => {
    setProjectFilter('')
    setNodeFilter('')
    setOnlyRunning(false)
  }, [])

  return (
    <Page
      title="态势"
      headerClassName="saker-dashboard-header"
      subtitle="项目活动、节点状态与运行时间线"
      meta={
        data ? (
          <span className="saker-snapshot" data-error={Boolean(fleet.error)} title="每 3 秒刷新">
            <span className="sr-only">每 3 秒刷新 · </span>快照 <span className="saker-nums font-mono">{fmtTime(data.generated_at)}</span>
          </span>
        ) : undefined
      }
      actions={
        <div className="flex items-center gap-1.5 whitespace-nowrap">
          <div
            className="flex items-center gap-0.5 rounded-md border border-hairline bg-surface-2 p-0.5"
            role="group"
            aria-label="时间窗口"
          >
            {WINDOWS.map((w) => (
              <button
                key={w.minutes}
                type="button"
                onClick={() => setWindowMinutes(w.minutes)}
                aria-pressed={windowMinutes === w.minutes}
                className={`saker-nums h-6 rounded px-2 font-mono text-[11px] transition-colors focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring/50 ${
                  windowMinutes === w.minutes
                    ? 'bg-surface-3 text-ink shadow-soft'
                    : 'text-ink-2 hover:bg-surface-3/60 hover:text-ink'
                }`}
              >
                {w.label}
              </button>
            ))}
          </div>
          <Button size="icon-sm" variant="ghost" onClick={fleet.reload} aria-label="重新拉取态势" title="重新拉取态势">
            <RefreshCw className={`h-3.5 w-3.5 ${fleet.refreshing ? 'motion-safe:animate-spin' : ''}`} />
          </Button>
        </div>
      }
    >
      <div className="saker-fleet-dashboard mx-auto max-w-[1600px] space-y-4">
        {fleet.error && (
          <div role="alert">
            <Callout tone="destructive" icon={<TriangleAlert className="h-4 w-4" />}>
              <div className="flex flex-wrap items-center gap-x-3 gap-y-2">
                <span className="min-w-0 saker-break">态势读不出来：{fleet.error}</span>
                <Button size="xs" variant="outline" onClick={fleet.reload} disabled={fleet.loading}>
                  重试
                </Button>
              </div>
            </Callout>
          </div>
        )}

        {fleet.loading && !data && (
          <div className="space-y-4" aria-busy="true" aria-label="态势加载中">
            <div className="saker-metric-grid saker-metric-cards saker-fleet-metrics">
              {Array.from({ length: 5 }).map((_, i) => (
                <div key={i} className="space-y-2">
                  <Skeleton className="h-3 w-14 max-w-full" />
                  <Skeleton className="h-6 w-16 max-w-full sm:h-8" />
                  <Skeleton className="hidden h-3 w-24 max-w-full sm:block" />
                </div>
              ))}
            </div>
            <div className="grid grid-cols-[repeat(auto-fit,minmax(min(100%,18rem),1fr))] gap-4">
              {Array.from({ length: 3 }).map((_, i) => (
                <div key={i} className="saker-panel space-y-3 rounded-xl p-4">
                  <Skeleton className="h-4 w-2/3" />
                  <Skeleton className="h-3 w-1/3" />
                  <Skeleton className="h-1 w-full" />
                  <Skeleton className="h-3 w-4/5" />
                </div>
              ))}
            </div>
            <div className="saker-panel rounded-xl p-4">
              <SkeletonList count={5} />
            </div>
          </div>
        )}

        {data && (
          <>
            <section aria-label="态势指标" className="saker-metric-grid saker-metric-cards saker-fleet-metrics">
              <StatTile
                size="lg"
                label="项目"
                icon={<FolderKanban aria-hidden="true" className="size-3.5" />}
                value={projectFilter ? `${fmtInt(filteredProjects.length)}/${fmtInt(projects.length)}` : fmtInt(projects.length)}
                hint={projectFilter ? '筛选 / 全部' : '全部项目'}
              />
              <StatTile
                size="lg"
                label="在跑意图"
                className="saker-metric-spotlight"
                icon={<Activity aria-hidden="true" className={running ? 'size-3.5 text-info' : 'size-3.5'} />}
                value={runningText(running, limited)}
                tone={running ? 'primary' : 'muted'}
                hint={limited ? (running ? '明细不全，显示下限' : '明细不足，数量未知') : nodeFilter ? <span title={nodeFilter}>节点 {nodeFilter}</span> : '全部节点'}
              />
              <StatTile
                size="lg"
                label="指挥官"
                icon={<Bot aria-hidden="true" className={activeDeciders > 0 ? 'size-3.5 text-info' : 'size-3.5'} />}
                value={`${fmtInt(activeDeciders)}/${fmtInt(filteredProjects.length)}`}
                tone={activeDeciders > 0 ? 'default' : 'muted'}
                hint="思考或决策中"
              />
              <StatTile
                size="lg"
                label="待派"
                icon={<CircleDashed aria-hidden="true" className="size-3.5" />}
                value={pending === undefined ? '—' : fmtInt(pending)}
                tone={pending ? 'warning' : 'muted'}
                hint={pending === undefined ? '部分项目数量未上报' : '等待执行槽'}
              />
              <StatTile
                size="lg"
                label="未达目标"
                icon={<Flag aria-hidden="true" className="size-3.5" />}
                value={goalsOpen === undefined ? '—' : fmtInt(goalsOpen)}
                hint="不含已关闭目标"
                tone={goalsOpen ? 'caution' : 'muted'}
              />
            </section>

            <div className="saker-fleet-filters flex flex-wrap items-center gap-2 rounded-xl border border-border px-3 py-2.5" role="group" aria-label="筛选态势">
              <SlidersHorizontal className="h-3.5 w-3.5 shrink-0 text-ink-3" aria-hidden="true" />
              <Select
                value={projectFilter || 'all'}
                onValueChange={(value) => setProjectFilter(value === 'all' ? '' : value)}
              >
                <SelectTrigger className="h-8 w-36 max-w-full text-[12px] sm:w-40" aria-label="按项目筛选">
                  <SelectValue placeholder="全部项目" />
                </SelectTrigger>
                <SelectContent>
                  <SelectItem value="all">全部项目</SelectItem>
                  {projects.map((project) => (
                    <SelectItem key={project.id} value={project.id}>
                      {project.name}
                    </SelectItem>
                  ))}
                </SelectContent>
              </Select>

              <div className="saker-node-picker flex min-w-0 flex-wrap items-center gap-2" role="group" aria-label="按节点筛选">
                <span className="flex items-center gap-1 text-xs text-ink-3">
                  <Server className="h-3.5 w-3.5" aria-hidden="true" />
                  节点
                </span>
                <Chip active={!nodeFilter} onClick={() => setNodeFilter('')} className="h-7 text-xs">
                  全部
                </Chip>
                {nodes.map((node) => {
                  const health = node.health
                  const known = Boolean(health?.checked_at)
                  const dot = !known ? 'bg-ink-3/40' : health.online ? 'bg-success' : 'bg-destructive'
                  const label = health?.error || (!known ? '尚未检查'
                    : `${health?.online ? '在线' : '离线'}${health?.latency_ms == null ? '' : ' · ' + health.latency_ms + 'ms'}${
                        health?.agents ? ` · ${health.agents} agent` : ''
                      }${node.endpoint ? ` · ${node.endpoint}` : ''}`)
                  return (
                    <Chip
                      key={node.id}
                      active={nodeFilter === node.id}
                      onClick={() => setNodeFilter(nodeFilter === node.id ? '' : node.id)}
                      title={`${node.id} · ${label}`}
                      className="h-7 max-w-full gap-1.5 text-xs"
                    >
                      <span className={`h-1.5 w-1.5 shrink-0 rounded-full ${dot}`} />
                      <span className="truncate font-mono text-ink-2">{node.id}</span>
                      {node.transport && <span className="shrink-0 text-ink-3">{node.transport}</span>}
                      {node.running > 0 && <span className="saker-nums shrink-0 font-mono text-info">{partialNodes && '≥'}{node.running}</span>}
                    </Chip>
                  )
                })}
                {nodes.length === 0 && <span className="text-xs text-ink-3">没有节点</span>}
              </div>

              <span className="mx-1 hidden h-4 w-px bg-hairline sm:block" />
              <Button
                size="sm"
                aria-pressed={onlyRunning}
                variant={onlyRunning ? 'soft' : 'outline'}
                onClick={() => setOnlyRunning((value) => !value)}
                active={onlyRunning}
                title="只显示在跑的运行"
              >
                只看在跑
              </Button>
              {filtered && (
                <Button size="xs" variant="ghost" onClick={clearFilters} className="text-ink-2">
                  清空筛选
                </Button>
              )}
            </div>

            {projects.length === 0 ? (
              <div className="saker-panel rounded-xl">
                <EmptyState
                  icon={FolderPlus}
                  title="还没有项目"
                  description="创建第一个项目并派发意图后，这里会显示指挥官活动、运行时间线与 token 消耗。"
                  action={
                    <Button size="sm" onClick={() => navigate('/g/?view=projects')}>
                      先建一个项目
                    </Button>
                  }
                />
              </div>
            ) : filteredProjects.length === 0 ? (
              <div className="saker-panel rounded-xl">
                <EmptyState
                  icon={SearchX}
                  title="没有匹配的项目"
                  description="当前项目/节点筛选下没有项目；清空筛选可查看全部态势。"
                  action={
                    <Button size="sm" variant="outline" onClick={clearFilters}>
                      清空筛选
                    </Button>
                  }
                />
              </div>
            ) : (
              <>
                <div className={`grid min-w-0 items-start gap-4 ${onlyRunning ? '' : 'saker-fleet-timeline-layout'}`}>
                  <Panel data-testid="fleet-timeline-panel"
                    title={
                      <span className="inline-flex items-center gap-1.5">
                        <Activity className="h-3.5 w-3.5 text-ink-3" aria-hidden="true" /> 运行时间线
                      </span>
                    }
                    extra={
                      <div className="flex flex-wrap items-center justify-end gap-x-3 gap-y-1 text-xs text-ink-3">
                        <span className="flex items-center gap-1">
                          <span className="h-2 w-2 rounded-sm bg-info/80" /> 在跑
                        </span>
                        <span className="flex items-center gap-1">
                          <span className="h-2 w-2 rounded-sm bg-success/70" /> 完成
                        </span>
                        <span className="flex items-center gap-1">
                          <span className="h-2 w-2 rounded-sm bg-destructive/75" /> 失败
                        </span>
                        <span className="flex items-center gap-1">
                          <span className="h-2 w-2 rounded-sm bg-ink-3/35" /> 取消
                        </span>
                        <span className="hidden items-center gap-1 sm:flex">
                          <span className="h-3 w-px bg-warning/60" /> 上一轮决策
                        </span>
                        <span className="hidden xl:inline">点击泳道打开运行页</span>
                      </div>
                    }
                    bodyClassName="p-2.5 sm:p-3"
                  >
                    <FleetTimeline
                      projects={visibleTimeline}
                      windowMinutes={windowMinutes}
                      onOpen={openTimelineRun}
                    />
                    {usage && <div className="mt-1 flex items-end border-t border-hairline pt-2.5 text-xs text-ink-3">
                      <div className="w-24 shrink-0 pr-2 sm:w-28 lg:w-36">
                        <span>已记录 Token</span>
                        <div className="saker-nums break-all font-mono text-sm font-semibold text-ink">{fmtInt(usage.total)}</div>
                      </div>
                      <div className="flex h-10 min-w-0 flex-1 items-end" role="img"
                        aria-label={`近 ${windowMinutes} 分钟已记录 ${fmtInt(usage.total)} Token，单分钟峰值 ${fmtInt(usage.peak)}`}>
                        {usage.values.map((value, i) => <span key={i} className="flex h-full min-w-0 flex-1 items-end border-r border-card hover:bg-surface-3"
                          title={value ? `${fmtTime(new Date(usage.start + i * 60_000).toISOString())} · ${fmtInt(value)} Token` : undefined}>
                          {value > 0 && <span className="w-full rounded-t-sm bg-info/65" style={{ height: Math.max(3, value / usage.peak * 100) + '%' }} />}
                        </span>)}
                      </div>
                    </div>}
                  </Panel>
                  {!onlyRunning && (
                    <div className="grid min-w-0 gap-4">
                      <RunDistribution projects={filteredProjects} />
                      <FailedRuns projects={timelineProjects} windowMinutes={windowMinutes} />
                    </div>
                  )}
                </div>

                <section className="space-y-3" aria-labelledby="fleet-project-activity">
                  <div className="flex items-center justify-between">
                    <h2 id="fleet-project-activity" className="saker-section-title">项目活动</h2>
                    <Button variant="ghost" size="sm" onClick={() => navigate('/g/?view=projects')}>管理项目 <ArrowUpRight aria-hidden="true" className="size-3.5" /></Button>
                  </div>
                  <ProjectTable projects={timelineProjects} />
                </section>

                <Panel
                  title="运行明细"
                  extra={<span className="text-xs text-ink-3">仅显示快照中的部分记录</span>}
                  bodyClassName="p-0"
                >
                  <TasksTable
                    projects={filteredProjects}
                    nodeFilter={nodeFilter}
                    onlyRunning={onlyRunning}
                    hasFilter={filtered}
                    onClearFilter={clearFilters}
                  />
                </Panel>
              </>
            )}
          </>
        )}
      </div>
    </Page>
  )
}
