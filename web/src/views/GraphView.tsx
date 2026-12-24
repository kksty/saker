import { errorText } from '@/lib/error-text'
import { Suspense, lazy, useEffect, useId, useMemo, useRef, useState } from 'react'
import {
  BookMarked,
  BrainCircuit,
  ArrowUpRight,
  PanelsTopLeft,
  MonitorPlay,
  FileText,
  FolderKanban,
  History,
  LayoutDashboard,
  ListTree,
  MessagesSquare,
  Moon,
  Paperclip,
  Pause,
  Play,
  Plus,
  ScrollText,
  Server,
  Settings,
  ShieldCheck,
  Sun,
  Target,
  Waypoints,
} from 'lucide-react'
import { useTheme } from '@cyber/theme'
import {
  Badge,
  Button,
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuTrigger,
  Popover,
  PopoverContent,
  PopoverTrigger,
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
  useConfirm,
} from '@cyber/ui'
import { BoardCounters } from '@/components/BoardCounters'
import { RailNavigation, ConsoleRail } from '@/components/ConsoleRail'
import { FreshnessPill } from '@/components/FreshnessPill'
import { AppendGoalDialog } from '@/components/AppendGoalDialog'
import { CreateIntentDialog } from '@/components/CreateIntentDialog'
import { SealGoalDialog, type SealGoalRef } from '@/components/SealGoalDialog'
import { ProjectTransferNotice } from '@/components/ProjectTransferNotice'
import { ProjectChromeContext, pageGutter } from '@/components/Page'
import { PageSkeleton } from '@/components/PageSkeleton'
import { SideNav } from '@/components/SideNav'
import type { Destination } from '@/components/QuickSwitch'
import { TabBar, TabPanel } from '@/components/TabBar'
import { GROUP_TABS, type GroupID, type ProjectTab as TabID } from '@/lib/project-tabs'
import { api, gotoProject } from '@/lib/api'
import { clearTransferReceipt, loadTransferReceipt, type ProjectTransferReceipt } from '@/lib/project-transfer'
import { projectCloseoutGoal, projectPauseState } from '@/lib/project-controls'
import { inboxBadge } from '@/lib/inbox-summary'
import { useGraphSnapshot } from '@/lib/graph-data'
import { useConsoleLocation, usePoll } from '@/lib/hooks'
import type { AsyncState } from '@/lib/hooks'
import { decodeLocationPart, locationPath, navigate } from '@/lib/navigation'
import { pageTitle } from '@/lib/page-title'
import { createPrefetchRegistry } from '@/lib/prefetch'
import type { BoardResponse, ProjectInfo } from '@/lib/types'
import { readViewMemory, writeViewMemory } from '@/lib/view-memory'

const PANEL_LOADERS = {
  overview: () => import('@/views/Overview').then((m) => ({ default: m.Overview })),
  graph: () => import('@/components/graph/GraphPanel').then((m) => ({ default: m.GraphPanel })),
  state: () => import('@/views/StateCenter').then((m) => ({ default: m.StateCenter })),
  docs: () => import('@/views/Documents').then((m) => ({ default: m.Documents })),
  messages: () => import('@/views/MessagesView').then((m) => ({ default: m.MessagesView })),
  runs: () => import('@/views/RunCenter').then((m) => ({ default: m.RunCenter })),
  access: () => import('@/views/Access').then((m) => ({ default: m.Access })),
  evidence: () => import('@/views/EvidenceHub').then((m) => ({ default: m.EvidenceHub })),
  playbooks: () => import('@/views/Playbooks').then((m) => ({ default: m.Playbooks })),
  reports: () => import('@/views/Reports').then((m) => ({ default: m.Reports })),
  commander: () => import('@/views/CommanderView').then((m) => ({ default: m.CommanderView })),
  runtime: () => import('@/views/ExecutionEnv').then((m) => ({ default: m.ExecutionEnv })),
}

type PanelID = keyof typeof PANEL_LOADERS

const prefetchRegistry = createPrefetchRegistry()
for (const id of Object.keys(PANEL_LOADERS) as PanelID[]) {
  prefetchRegistry.register(id, PANEL_LOADERS[id])
}

const Overview = lazy(PANEL_LOADERS.overview)
const GraphPanel = lazy(PANEL_LOADERS.graph)
const StateCenter = lazy(PANEL_LOADERS.state)
const Documents = lazy(PANEL_LOADERS.docs)
const MessagesView = lazy(PANEL_LOADERS.messages)
const RunCenter = lazy(PANEL_LOADERS.runs)
const Access = lazy(PANEL_LOADERS.access)
const EvidenceHub = lazy(PANEL_LOADERS.evidence)
const Playbooks = lazy(PANEL_LOADERS.playbooks)
const Reports = lazy(PANEL_LOADERS.reports)
const CommanderView = lazy(PANEL_LOADERS.commander)
const ExecutionEnv = lazy(PANEL_LOADERS.runtime)

const NAV = [
  { id: 'overview', label: '概览', icon: LayoutDashboard },
  { id: 'graph', label: '图谱', icon: Waypoints },
  { id: 'state', label: '意图', icon: ListTree },
  { id: 'docs', label: '项目文档', icon: ScrollText },
  { id: 'messages', label: '通信', icon: MessagesSquare },
  { id: 'runs', label: '运行记录', icon: History },
  { id: 'access', label: '访问与交接', icon: ShieldCheck },
  { id: 'evidence', label: '漏洞与证据', icon: Paperclip },
  { id: 'playbooks', label: '战场知识', icon: BookMarked },
  { id: 'reports', label: '报告', icon: FileText },
  { id: 'commander', label: '决策', icon: BrainCircuit },
  { id: 'runtime', label: '执行环境', icon: Server },
] as const

type ViewID = PanelID
type NavID = (typeof NAV)[number]['id']

const NAV_GROUPS: { label: string; items: readonly NavID[] }[] = [
  { label: '现场', items: ['overview', 'graph', 'messages', 'docs'] },
  { label: '推进', items: ['state', 'runs'] },
  { label: '成果', items: ['evidence', 'playbooks', 'reports'] },
  { label: '指挥', items: ['commander', 'access', 'runtime'] },
]

function nestedGroup(id: string): id is GroupID {
  return Object.hasOwn(GROUP_TABS, id)
}

const VIEW_ALIASES: Record<string, { view: ViewID; tab?: TabID }> = {
  overview: { view: 'overview' },
  graph: { view: 'graph' },
  state: { view: 'state' },
  docs: { view: 'docs' },
  focus: { view: 'state', tab: 'focus' },
  messages: { view: 'messages' },
  inbox: { view: 'messages' },
  runs: { view: 'runs' },
  workers: { view: 'runs', tab: 'workers' },
  actions: { view: 'runs', tab: 'actions' },
  access: { view: 'access' },
  evidence: { view: 'evidence' },
  traffic: { view: 'evidence', tab: 'traffic' },
  assets: { view: 'evidence', tab: 'assets' },
  vulns: { view: 'evidence', tab: 'vulns' },
  playbooks: { view: 'playbooks' },
  reports: { view: 'reports' },
  commander: { view: 'commander' },
  decisions: { view: 'commander', tab: 'decisions' },
  memory: { view: 'commander', tab: 'memory' },
  runtime: { view: 'runtime' },
  nodes: { view: 'runtime', tab: 'nodes' },
  terminal: { view: 'runtime', tab: 'terminal' },
  repl: { view: 'runtime', tab: 'repl' },
  toolbox: { view: 'runtime', tab: 'toolbox' },
}

const RECORD_KEYS = ['run', 'run_group', 'run_status', 'worker', 'intent', 'vuln', 'call', 'session', 'id', 'handoff', 'goal', 'fact', 'claim', 'compare', 'compare_claim', 'report', 'participant', 'request'] as const
type RecordKey = (typeof RECORD_KEYS)[number]

const RECORD_OWNERS: Record<RecordKey, ViewID> = {
  run: 'runs',
  run_group: 'runs',
  run_status: 'runs',
  worker: 'runs',
  intent: 'state',
  vuln: 'evidence',
  call: 'runs',
  session: 'runs',
  id: 'access',
  handoff: 'access',
  goal: 'state',
  fact: 'graph',
  claim: 'graph',
  compare: 'graph',
  compare_claim: 'graph',
  report: 'reports',
  participant: 'messages',
  request: 'overview',
}

const DIALOG_HASH = '#new'

interface ViewMemory {
  tab?: TabID
  search?: string
  hash?: string
}

interface ViewTarget {
  view: ViewID
  tab?: TabID
}

function isGroup(view: ViewID): view is GroupID {
  return Object.hasOwn(GROUP_TABS, view)
}

function validTab(view: ViewID, tab: string | null | undefined): TabID | undefined {
  if (!tab || !isGroup(view)) return undefined
  return GROUP_TABS[view].tabs.find(item => item.id === tab)?.id
}

function resolveView(raw: string | null | undefined): ViewTarget | null {
  if (!raw) return null
  return VIEW_ALIASES[raw] ?? null
}

function ownsRecord(view: ViewID, key: RecordKey): boolean {
  return RECORD_OWNERS[key] === view
}

function restorableHash(hash: string | undefined): string {
  if (!hash || hash === '#' || hash === DIALOG_HASH) return ''
  return hash
}

function buildViewURL(view: ViewID, tab: TabID | '', params: URLSearchParams, hash: string): string {
  const next = new URLSearchParams()
  next.set('view', view)
  if (tab) next.set('tab', tab)
  params.forEach((value, key) => {
    if (key === 'view' || key === 'tab') return
    next.append(key, value)
  })
  const search = next.toString()
  return `${window.location.pathname}${search ? `?${search}` : ''}${hash}`
}

interface ViewRoute {
  view: ViewID
  tab: TabID | ''
  params: URLSearchParams
  search: string
  hash: string
  canonical: string
}

function recordTab(view: ViewID, params: URLSearchParams): TabID | undefined {
  if (view === 'runs') {
    if (params.get('worker')) return 'workers'
    if (
      params.get('run') ||
      params.get('run_group') ||
      params.get('run_status') ||
      params.get('call') ||
      params.get('session')
    ) return 'runs'
  }
  if (view === 'state' && (params.get('intent') || params.get('goal'))) return 'state'
  if (view === 'evidence' && params.get('vuln')) return 'vulns'
  return undefined
}

function resolveRoute(location: URL, scope: string): ViewRoute {
  const params = new URLSearchParams(location.search)
  const raw = params.get('view') ?? (params.get('vuln') ? 'vulns' : '')
  const base = resolveView(raw) ?? { view: 'overview' as ViewID }
  const resolved = base.view
  const tab: TabID | '' = isGroup(resolved)
    ? (validTab(resolved, base.tab) ??
      validTab(resolved, params.get('tab')) ??
      recordTab(resolved, params) ??
      validTab(resolved, readViewMemory<ViewMemory>(scope, resolved)?.tab) ??
      GROUP_TABS[resolved].default)
    : ''
  const hash = location.hash
  return {
    view: resolved,
    tab,
    params,
    search: location.search,
    hash,
    canonical: buildViewURL(resolved, tab, params, hash),
  }
}

interface Props {
  current: string
  projects: ProjectInfo[]
  board?: BoardResponse
  boardState: AsyncState<BoardResponse>
  loadError?: string
  onRefresh: () => void
}

function ProjectConsoleLinks({ project }: { project: string }) {
  const { isDark, toggle } = useTheme()
  const ThemeIcon = isDark ? Sun : Moon

  return (
    <div className="saker-console-links">
      <a href="/g/" className="saker-switch-console" aria-label="全局控制台" title="全局控制台">
        <span className="saker-console-icon"><PanelsTopLeft aria-hidden="true" size={17} /></span>
        <span className="saker-wide-label flex-1">全局控制台</span>
        <ArrowUpRight aria-hidden="true" className="saker-wide-label size-4 text-ink-3" />
      </a>
      <DropdownMenu>
        <DropdownMenuTrigger asChild>
          <button type="button" className="saker-console-action" aria-label="控制台选项" title="控制台选项">
            <Settings aria-hidden="true" size={16} />
          </button>
        </DropdownMenuTrigger>
        <DropdownMenuContent side="top" align="end" sideOffset={8} className="z-[60] min-w-48 rounded-xl p-1.5">
          <DropdownMenuItem asChild>
            <a href={`/g/?view=settings&project=${encodeURIComponent(project)}`}>
              <Settings aria-hidden="true" className="size-4" />
              全局设置
            </a>
          </DropdownMenuItem>
          <DropdownMenuItem asChild>
            <a href={`/p/${encodeURIComponent(project)}/wall`} target="_blank" rel="noreferrer" aria-label="大屏（新标签页打开）" title="作战大屏（新标签页打开）">
              <MonitorPlay aria-hidden="true" className="size-4" /> 大屏
              <ArrowUpRight aria-hidden="true" className="ml-auto size-3.5 text-ink-3" />
            </a>
          </DropdownMenuItem>
          <DropdownMenuItem onSelect={toggle}>
            <ThemeIcon aria-hidden="true" className="size-4" />
            {isDark ? '切换到浅色' : '切换到深色'}
          </DropdownMenuItem>
        </DropdownMenuContent>
      </DropdownMenu>
    </div>
  )
}

export function GraphView({ current, projects, board, boardState, onRefresh, loadError }: Props) {
  const confirm = useConfirm()
  const location = useConsoleLocation()
  const scope = `project:${current}`
  const route = useMemo(() => resolveRoute(location, scope), [location, scope])
  const view = route.view
  const tab = route.tab
  const panelId = useId()
  const activeNav = view
  const pageLabel = NAV.find(item => item.id === activeNav)!.label
  const subpages = nestedGroup(view) ? GROUP_TABS[view].tabs : undefined
  const tabLabel = subpages?.find(item => item.id === tab)?.label

  const graphActive = view === 'graph'
  const inbox = usePoll(api.operatorInbox, 6000)
  const badge = inboxBadge(inbox.data?.summary)
  const projectName = projects.find((p) => p.id === current)?.name
  const project = projects.find((p) => p.id === current)
  useEffect(() => {
    if (!project?.id) return
    try { localStorage.setItem('saker.lastProject', project.id) } catch {   }
  }, [project?.id])

  useEffect(() => {
    if (route.canonical !== locationPath()) navigate(route.canonical, true)
  }, [route.canonical])

  const previousRoute = useRef<ViewRoute | null>(null)
  useEffect(() => {
    const previous = previousRoute.current
    if (previous && previous.view !== route.view) {
      writeViewMemory<ViewMemory>(scope, previous.view, {
        tab: previous.tab || undefined,
        search: previous.search,
        hash: previous.hash,
      })
    }
    previousRoute.current = route
  }, [route, scope])

  useEffect(() => {
    document.title = pageTitle([projectName, tabLabel ?? pageLabel])
  }, [projectName, tabLabel, pageLabel])

  const hash = route.hash ? decodeLocationPart(route.hash.replace(/^#/, '')) : ''
  const factParam = route.params.get('fact') ?? ''
  const fromURL = hash && hash !== 'new' ? hash : factParam ? `f:${factParam}` : ''
  const claimParam = Number(route.params.get('claim') ?? '')
  const claimVersion = Number.isInteger(claimParam) && claimParam > 0 ? claimParam : undefined
  const compareWith = (route.params.get('compare') ?? '').trim() || undefined
  const compareWithClaimRaw = Number(route.params.get('compare_claim') ?? '')
  const compareWithClaim =
    Number.isInteger(compareWithClaimRaw) && compareWithClaimRaw > 0 ? compareWithClaimRaw : undefined
  const [creating, setCreating] = useState(hash === 'new')
  const [selected, setSelected] = useState<string | null>(fromURL || null)
  useEffect(() => {
    setSelected(hash && hash !== 'new' ? hash : factParam ? `f:${factParam}` : null)
    setCreating(hash === 'new')
  }, [hash, factParam])
  const [deciding, setDeciding] = useState(false)
  const [pausing, setPausing] = useState(false)
  const [appendGoalOpen, setAppendGoalOpen] = useState(false)
  const [sealGoal, setSealGoal] = useState<SealGoalRef | null>(null)
  const [goalRefreshSeq, setGoalRefreshSeq] = useState(0)
  const [actionError, setActionError] = useState('')
  const [runsError, setRunsError] = useState<string>()
  const [transferReceipt, setTransferReceipt] = useState<ProjectTransferReceipt | null>(null)
  useEffect(() => {
    let receipt: ProjectTransferReceipt | null = null
    try { receipt = loadTransferReceipt(window.sessionStorage, current) } catch { receipt = null }
    setTransferReceipt(receipt)
  }, [current])
  function dismissTransferReceipt() {
    try { clearTransferReceipt(window.sessionStorage, current) } catch {   }
    setTransferReceipt(null)
  }

  const graph = useGraphSnapshot(graphActive, current)

  useEffect(() => {
    const ids = Object.keys(PANEL_LOADERS) as PanelID[]
    let index = 0
    let cancelled = false
    let timer: ReturnType<typeof setTimeout> | undefined
    const warm = () => {
      timer = undefined
      if (cancelled || index >= ids.length) return
      if (document.visibilityState === 'hidden') {
        timer = setTimeout(warm, 1500)
        return
      }
      prefetchRegistry.prefetch(ids[index])
      index += 1
      timer = setTimeout(warm, 150)
    }
    timer = setTimeout(warm, 800)
    return () => {
      cancelled = true
      if (timer !== undefined) clearTimeout(timer)
    }
  }, [])

  function select(id: string | null) {
    setSelected(id)
    const params = new URLSearchParams(window.location.search)
    const hadRecord = params.has('fact') || params.has('claim') || params.has('compare') || params.has('compare_claim')
    for (const key of ['fact', 'claim', 'compare', 'compare_claim']) params.delete(key)
    const search = hadRecord ? (params.toString() ? `?${params.toString()}` : '') : window.location.search
    const next = id
      ? `${window.location.pathname}${search}#${encodeURIComponent(id)}`
      : `${window.location.pathname}${search}`
    navigate(next, true)
  }

  interface OpenViewOptions {
    tab?: TabID
    params?: Partial<Record<RecordKey, string>>
    hash?: string
    replace?: boolean
  }

  function openView(target: ViewID, options: OpenViewOptions = {}) {
    const group = isGroup(target)
    const memory = readViewMemory<ViewMemory>(scope, target)
    const returning = route.view !== target

    const explicitTab = group
      ? (validTab(target, options.tab) ??
        (route.view === target ? validTab(target, route.tab) : undefined))
      : undefined
    const tab: TabID | '' = group
      ? (explicitTab ??
        (returning ? validTab(target, memory?.tab) : undefined) ??
        GROUP_TABS[target].default)
      : ''

    const params = new URLSearchParams(window.location.search)
    for (const key of RECORD_KEYS) params.delete(key)

    const remembered = returning ? new URLSearchParams(memory?.search ?? '') : null
    for (const key of RECORD_KEYS) {
      if (!ownsRecord(target, key)) continue
      if (key === 'worker' || key === 'call' || key === 'session' || key === 'fact' || key === 'claim' || key === 'compare' || key === 'compare_claim' || key === 'handoff' || key === 'request' || key === 'run_status') continue
      if (key === 'participant' && returning) continue
      const value = (route.view === target ? route.params.get(key) : null) ?? remembered?.get(key)
      if (value) params.set(key, value)
    }
    if (options.params) {
      for (const [key, value] of Object.entries(options.params) as [RecordKey, string | undefined][]) {
        if (!value) params.delete(key)
        else params.set(key, value)
      }
    }

    let hash = ''
    if (options.hash !== undefined) {
      const raw = options.hash.replace(/^#/, '')
      hash = raw ? `#${encodeURIComponent(raw)}` : ''
    } else if (target === 'graph') {
      hash = returning ? restorableHash(memory?.hash) : route.hash
    }

    navigate(buildViewURL(target, tab, params, hash), options.replace ?? false)
  }

  function selectView(next: string) {
    const target = resolveView(next)
    if (target) openView(target.view, { tab: target.tab })
  }

  function openWorker(intentID: string) {
    openView('runs', { tab: 'workers', params: { worker: intentID } })
  }

  function selectRail(id: NavID) {
    if (activeNav !== id) selectView(id)
  }

  const tabBar = subpages && tab && (
    <TabBar<TabID> tabs={subpages} tab={tab} onTab={next => {
      if (next !== tab) openView(view, { tab: next })
    }} ariaLabel={pageLabel} panelId={panelId} />
  )

  function openIntent(intentID: string) {
    openView('state', { tab: 'state', params: { intent: intentID, goal: undefined } })
  }

  function openRun(runID: string) {
    openView('runs', { tab: 'runs', params: { run: runID, run_group: undefined } })
  }

  function openParticipantConversation(participantID: string) {
    openView('messages', { params: { participant: participantID } })
  }

  function openAuthorization(requestID: string) {
    openView('access', { params: { id: requestID, handoff: undefined } })
  }

  function openGoal(goalID: string) {
    openView('state', { tab: 'state', params: { goal: goalID } })
  }

  function openFact(factID: string) {
    openView('graph', { params: { fact: factID }, hash: '' })
  }

  function openGraphNode(nodeID: string) {
    openView('graph', { hash: nodeID })
  }

  function refresh() {
    if (graphActive) {
      graph.reload()
    }
    inbox.reload()
    onRefresh()
  }

  async function decideRound() {
    setDeciding(true)
    setActionError('')
    try {
      await api.decide('operator')
      onRefresh()
    } catch (e) {
      setActionError(errorText(e))
    } finally {
      setDeciding(false)
    }
  }

  async function toggleProject(resumeGoalID?: string) {
    if (!board) return
    const projectStopped = Boolean(board.project_paused || board.decider.paused)
    if (!projectStopped) {
      const ok = await confirm({
        title: '暂停项目',
        description:
          running > 0
            ? `指挥官会停止决策，当前 ${running} 个正在跑的 run 会被取消（已写出的证据保留）。继续后指挥官会重新派发待办意图。`
            : '指挥官会停止决策，直到你点「继续项目」。',
        confirmLabel: '暂停项目',
      })
      if (!ok) return
    }
    setPausing(true)
    try {
      if (projectStopped) await api.resumeProject(resumeGoalID)
      else await api.pauseProject()
      refresh()
    } catch (e) {
      setActionError(errorText(e))
    } finally {
      setPausing(false)
    }
  }

  function switchProject(id: string) {
    if (id !== current && projects.some(p => p.id === id)) gotoProject(id)
  }

  const running = board?.intents.running ?? 0

  const panel =
    view === 'overview' ? (
      <Overview
        current={current}
        projects={projects}
        board={board}
        boardRead={boardState}
        inbox={inbox}
        focusedRequestID={route.params.get('request')}
        onRefresh={refresh}
        onNavigate={selectView}
        onOpenNode={openGraphNode}
        onOpenFact={openFact}
        onOpenIntent={openIntent}
        onOpenHandoff={(id) => openView('access', { params: { handoff: id, id: undefined } })}
        onOpenRun={openRun}
        onOpenFailedRuns={() => openView('runs', { tab: 'runs', params: { run_status: 'failed', run: undefined, run_group: undefined } })}
        onOpenAuthorization={openAuthorization}
        onOpenGoal={openGoal}
        onLocateGuardrail={(target) =>
          openView('runs', { tab: 'runs', params: { run: undefined, session: target.sessionID, call: target.callID } })
        }
        refreshGoalsSeq={goalRefreshSeq}
      />
    ) : view === 'state' ? (
      <StateCenter
        tab={tab as TabID<'state'>}
        onOpenWorker={openWorker}
        onNavigate={selectView}
        boardState={boardState}
        onOpenIntent={(id) => openGraphNode(`s:${id}`)}
        onOpenRun={openRun}
        onOpenFact={openFact}
      />
    ) : view === 'evidence' ? (
      <EvidenceHub tab={tab as TabID<'evidence'>} lockedProject={current} />
    ) : view === 'runs' ? (
      <RunCenter
        tab={tab as TabID<'runs'>}
        onOpenWorker={openWorker}
        workerIntent={route.params.get('worker')}
        onClearWorker={() => openView('runs', { tab: 'workers' })}
        onOpenIntent={openIntent}
        onOpenGraphIntent={(id) => openGraphNode(`s:${id}`)}
        onOpenRun={openRun}
      />
    ) : view === 'messages' ? (
      <MessagesView
        key={current}
        boardState={boardState}
        participantID={route.params.get('participant')}
        onClearParticipant={() => openView('messages', { params: { participant: undefined } })}
        onOpenIntent={id => openGraphNode(`s:${id}`)}
      />
    ) : view === 'docs' ? (
      <Documents />
    ) : view === 'access' ? (
      <Access inbox={inbox} onOpenInbox={(request) => openView('overview', { params: { request } })} />
    ) : view === 'commander' ? (
      <CommanderView tab={tab as TabID<'commander'>} board={board} />
    ) : view === 'playbooks' ? (
      <Playbooks />
    ) : view === 'reports' ? (
      <Reports onOpenFact={openFact} />
    ) : view === 'runtime' ? (
      <ExecutionEnv tab={tab as TabID<'runtime'>} />
    ) : null

  const contract = board?.project_actions
  const resumeAction = contract?.actions.find((action) => action.id === 'resume')
  const pauseAction = contract?.actions.find((action) => action.id === 'pause')
  const paused = contract ? contract.state.paused : Boolean(board?.project_paused || board?.decider.paused)
  const pauseReason = paused ? (contract?.state.reason ?? board?.decider.paused_reason ?? '') : ''
  const pauseKind = contract?.state.kind ?? board?.project_pause_kind ?? ''
  const finished = pauseKind === 'completion_standby' || pauseReason.includes('目标已完成')
  const currentGoal = board?.goals.open?.[0]
  const closeoutGoal = projectCloseoutGoal(board)
  const legacy = projectPauseState(board, finished)
  const commanderStoodBy =
    paused && Boolean(currentGoal) && (pauseKind ? pauseKind === 'commander_standby' : legacy.commanderStoodBy)
  const projectClosed = paused
    ? resumeAction
      ? resumeAction.reason_code === 'nothing_to_continue'
      : legacy.projectClosed
    : false
  const completionParked = paused
    ? resumeAction
      ? resumeAction.reason_code === 'nothing_to_continue' || pauseKind === 'completion_standby'
      : legacy.completionParked
    : false
  const resumeBlocked = paused && resumeAction ? !resumeAction.enabled : false
  const resumeLabel = commanderStoodBy ? '继续当前目标' : '继续项目'

  const stats = view === 'overview' || view === 'graph' ? null : (
    <BoardCounters board={board} running={running} />
  )

  const controls = (
    <>
      {commanderStoodBy && (
        <Badge size="sm" variant="warning" title={pauseReason} className="shrink-0">
          指挥官请求停止 · 目标仍未达成
        </Badge>
      )}
      {projectClosed && (
        <Badge size="sm" variant="success" title={pauseReason} className="shrink-0">
          已收口
        </Badge>
      )}
      {finished && (
        <Badge size="sm" variant="success" title={pauseReason} className="shrink-0">
          已完成
        </Badge>
      )}
      {board && (
        <Button
          size="sm"
          variant={completionParked ? 'ghost' : 'outline'}
          className="gap-1.5 px-3"
          aria-label={paused ? resumeLabel : '暂停项目'}
          onClick={() => toggleProject(commanderStoodBy ? currentGoal?.id : undefined)}
          disabled={pausing || resumeBlocked || (!paused && pauseAction?.enabled === false)}
          title={
            commanderStoodBy
              ? `恢复项目并唤醒指挥官，继续当前目标「${currentGoal?.statement ?? ''}」，不新增目标`
              : paused
                ? (resumeAction?.reason ?? (pauseReason ? `${pauseReason}；点「继续项目」恢复决策` : '继续项目：指挥官恢复决策，并重新派发待办意图'))
                : (pauseAction?.reason ?? '暂停项目：停止指挥官，并取消所有正在跑的 run')
          }
        >
          {paused ? <Play className="h-4 w-4" /> : <Pause className="h-4 w-4" />}
          <span className="whitespace-nowrap">
            {paused ? resumeLabel : '暂停项目'}
          </span>
        </Button>
      )}
      { }
      {(closeoutGoal ||
        (paused && (projectClosed || finished) && (board?.goals.total ?? 0) > 0) ||
        (!paused && board?.decider.enabled)) && (
        <Popover>
          <PopoverTrigger asChild>
            <Button size="sm" variant="ghost" className="gap-1.5 px-3" aria-label="更多项目操作" title="更多项目操作">
              <span className="whitespace-nowrap">更多</span>
            </Button>
          </PopoverTrigger>
          <PopoverContent align="end" className="w-60 p-1.5">
            {closeoutGoal && (
              <Button
                size="sm"
                variant="ghost"
                className="w-full justify-start"
                onClick={() => setSealGoal(closeoutGoal)}
                title="让指挥官核对已有事实与证据并整理收口；项目保持暂停"
              >
                <Target className="h-4 w-4" /> 收口项目并完成目标
              </Button>
            )}
            {paused && (projectClosed || finished) && (board?.goals.total ?? 0) > 0 && (
              <Button
                size="sm"
                variant="ghost"
                className="w-full justify-start"
                onClick={() => setAppendGoalOpen(true)}
                title="追加一个新的独立目标，并按这次显式操作恢复派发；旧目标的完成收据保持不变。普通消息不会自动恢复暂停的项目。"
              >
                <Target className="h-4 w-4" /> 追加目标并继续
              </Button>
            )}
            {!paused && board?.decider.enabled && (
              <Button
                size="sm"
                variant="ghost"
                className="w-full justify-start"
                onClick={decideRound}
                disabled={deciding}
                title="让指挥官立刻跑一轮"
              >
                <Play className="h-4 w-4" /> 跑一轮
              </Button>
            )}
          </PopoverContent>
        </Popover>
      )}
      { }
      {view === 'graph' && (
        <Button
          size="sm"
          className="gap-1.5 px-3"
          aria-label="新建意图"
          title="新建意图"
          onClick={() => setCreating(true)}
        >
          <Plus className="h-4 w-4" />
          <span className="whitespace-nowrap">新建意图</span>
        </Button>
      )}
    </>
  )

  return (
    <div className="flex h-full w-full flex-col overflow-hidden lg:flex-row">
      { }
      <ConsoleRail
        title="项目工作区"
        projectName={projectName || current}
        active={activeNav}
        destinations={() => [
          ...NAV_GROUPS.flatMap(group => group.items.flatMap<Destination>(id => {
            const item = NAV.find(entry => entry.id === id)!
            if (!nestedGroup(id)) {
              return [{ ...item, group: group.label, current: activeNav === id, select: () => selectRail(id) }]
            }
            return GROUP_TABS[id].tabs.map(child => ({
              ...child, id: id + '/' + child.id, group: item.label, current: view === id && tab === child.id,
              select: () => { if (view !== id || tab !== child.id) openView(id, { tab: child.id }) },
            }))
          })),
          { id: 'global', label: '全局控制台', group: '态势', icon: LayoutDashboard, select: () => navigate('/g/') },
          { id: 'projects', label: '项目列表', group: '全局', icon: FolderKanban, select: () => navigate('/g/?view=projects') },
          { id: 'settings', label: '设置', group: '全局', icon: Settings, select: () => window.location.assign(`/g/?view=settings&project=${encodeURIComponent(current)}`) },
          ...projects.map(p => ({ id: 'project:' + p.id, label: p.name, group: '切换项目', hint: p.id, icon: FolderKanban,
            current: current === p.id, select: () => switchProject(p.id) })),
        ]}
        context={
          <Select value={current} onValueChange={switchProject}>
            <SelectTrigger
              className="h-9 w-full border-hairline bg-surface-2/60 text-[12px] text-ink-2"
              aria-label="切换项目"
              title={projects.find((p) => p.id === current)?.scope || '范围未指定'}
            >
              <SelectValue placeholder="项目" />
            </SelectTrigger>
            <SelectContent>
              {projects.map((p) => (
                <SelectItem key={p.id} value={p.id} className="text-[12px]">
                  {p.name}
                </SelectItem>
              ))}
            </SelectContent>
          </Select>
        }
        footer={
          <div className="space-y-1.5">
            <FreshnessPill state={boardState} intervalMs={5000} label="项目数据" />
            <ProjectConsoleLinks project={current} />
          </div>
        }
      >
        <RailNavigation label="项目导航" grouped>
          {NAV_GROUPS.map((group) => (
            <div key={group.label}>
              <div className="saker-eyebrow mb-1 px-3">{group.label}</div>
              <div className="space-y-0.5">
                {group.items.map((id) => {
                  const item = NAV.find((entry) => entry.id === id)!
                  return (
                    <div key={item.id}>
                      <SideNav
                        active={activeNav === item.id}
                        icon={item.icon}
                        label={item.label}
                        subpages={nestedGroup(id)
                          ? GROUP_TABS[id].tabs
                              .filter(child => child.label !== item.label)
                              .map(child => child.label)
                              .join(' / ')
                          : undefined}
                        badge={item.id === 'overview' ? badge?.text : undefined}
                        badgeTitle={item.id === 'overview' ? badge?.title : undefined}
                        onClick={() => selectRail(item.id)}
                        onIntent={() => prefetchRegistry.prefetch(VIEW_ALIASES[item.id].view)}
                      />
                    </div>
                  )
                })}
              </div>
            </div>
          ))}
        </RailNavigation>
      </ConsoleRail>

      { }
      <div className="flex min-h-0 min-w-0 flex-1 flex-col">
        {transferReceipt && (
          <div className={`shrink-0 pt-4 ${pageGutter}`}>
            <ProjectTransferNotice receipt={transferReceipt} onDismiss={dismissTransferReceipt} />
          </div>
        )}
        <ProjectChromeContext.Provider
          value={{
            stats,
            controls,
            projectName,
            error: actionError || loadError || (view !== 'overview' ? boardState.error : undefined) || (graphActive ? graph.error || runsError : undefined),
          }}
        >
          {view === 'graph' ? (
            <Suspense fallback={<PageSkeleton />}>
              <GraphPanel
                current={current}
                project={project}
                board={board}
                graph={graph}
                selected={selected}
                onSelect={select}
                onNavigate={selectView}
                onOpenRun={openRun}
                onOpenParticipantConversation={openParticipantConversation}
                onCreateIntent={() => setCreating(true)}
                onRefresh={refresh}
                onError={setRunsError}
                claimVersion={claimVersion}
                compareWith={compareWith}
                compareWithClaim={compareWithClaim}
              />
            </Suspense>
          ) : (
            <div className="flex min-h-0 min-w-0 flex-1 flex-col overflow-hidden">
              {tabBar}
              {subpages && tab ? (
                <TabPanel panelId={panelId} tab={tab}>
                  <Suspense fallback={<PageSkeleton />}>{panel}</Suspense>
                </TabPanel>
              ) : (
                <Suspense fallback={<PageSkeleton />}>{panel}</Suspense>
              )}
            </div>
          )}
        </ProjectChromeContext.Provider>
      </div>

      <CreateIntentDialog open={creating} onOpenChange={setCreating} onCreated={(id) => { refresh(); openIntent(id) }} />
      <AppendGoalDialog
        projectID={current}
        open={appendGoalOpen}
        onOpenChange={setAppendGoalOpen}
        paused={paused}
        pauseReason={pauseReason}
        onPartial={() => { setGoalRefreshSeq((n) => n + 1); refresh() }}
        onCompleted={() => {
          setGoalRefreshSeq((n) => n + 1)
          refresh()
        }}
      />
      <SealGoalDialog
        goal={sealGoal}
        open={!!sealGoal}
        paused={paused}
        onOpenChange={(open) => { if (!open) setSealGoal(null) }}
        onSealed={() => {
          setSealGoal(null)
          setGoalRefreshSeq((n) => n + 1)
          refresh()
        }}
      />
    </div>
  )
}
