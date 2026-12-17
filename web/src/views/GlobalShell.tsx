import { Suspense, lazy, useEffect, type ComponentType } from 'react'
import {
  ArrowLeft,
  ArrowUpRight,
  BookOpen,
  FolderKanban,
  Radar,
  Settings as SettingsIcon,
  ShieldAlert,
  SquareTerminal,
  TriangleAlert,
  Waypoints,
} from 'lucide-react'
import { Button, Callout } from '@cyber/ui'
import { RailNavigation, ConsoleRail, ConsoleRailPreferences } from '@/components/ConsoleRail'
import { PageSkeleton } from '@/components/PageSkeleton'
import { SideNav } from '@/components/SideNav'
import { api, gotoProject } from '@/lib/api'
import { useConsoleLocation, useLoad, usePoll } from '@/lib/hooks'
import { navigate } from '@/lib/navigation'
import { pageTitle } from '@/lib/page-title'
import { createPrefetchRegistry } from '@/lib/prefetch'

// The instance view: the fleet 态势 page, projects, the shared vulnerability
// library, the template library and the model settings. None of it belongs to
// one engagement, so it lives outside /p/<id>/ and never shows a project
// selector.
//
// 漏洞库不再是 rail 上的一级入口：项目侧已把它并进「成果」的漏洞 tab，
// 跨项目库从那个 tab 的「全局漏洞库」链接进入。路由与 loader 保留，所以
// /g/?view=vulns 仍是一个可分享、可直达的实例库地址。
const GLOBAL_NAV = [
  { id: 'fleet', label: '态势', icon: Radar },
  { id: 'projects', label: '项目', icon: FolderKanban },
  { id: 'kb', label: '世界知识', icon: BookOpen },
  { id: 'pocs', label: 'POC 库', icon: SquareTerminal },
] as const

// 隐藏的一级页面：不在 rail 里出现，但 `?view=` 仍解析它，并有自己的标题与 loader。
const GLOBAL_HIDDEN_VIEWS = [
  { id: 'vulns', label: '漏洞库', icon: ShieldAlert },
] as const

const SETTINGS = { id: 'settings', label: '设置', icon: SettingsIcon } as const
const GLOBAL_VIEWS = [...GLOBAL_NAV, ...GLOBAL_HIDDEN_VIEWS, SETTINGS] as const
type GlobalView = (typeof GLOBAL_VIEWS)[number]['id']

// One loader per page, used twice: `lazy` renders it and the hover prefetch
// starts it early. Keeping a single definition means the chunk the rail warms
// is always the chunk the view imports.
const PAGE_LOADERS = {
  fleet: () => import('@/views/Fleet').then((m) => ({ default: m.Fleet })),
  projects: () => import('@/views/Projects').then((m) => ({ default: m.Projects })),
  kb: () => import('@/views/Knowledge').then((m) => ({ default: m.Knowledge })),
  vulns: () => import('@/views/Vulns').then((m) => ({ default: m.Vulns })),
  pocs: () => import('@/views/POCs').then((m) => ({ default: m.POCs })),
  settings: () => import('@/views/Settings').then((m) => ({ default: m.SettingsPage })),
} satisfies Record<GlobalView, () => Promise<{ default: ComponentType<any> }>>

// Module scope on purpose: the registry must survive re-renders so a second
// hover on the same row does not start a second download.
const prefetchRegistry = createPrefetchRegistry()
for (const id of Object.keys(PAGE_LOADERS) as GlobalView[]) {
  prefetchRegistry.register(id, PAGE_LOADERS[id])
}

const Fleet = lazy(PAGE_LOADERS.fleet)
const Knowledge = lazy(PAGE_LOADERS.kb)
const POCs = lazy(PAGE_LOADERS.pocs)
const Projects = lazy(PAGE_LOADERS.projects)
const SettingsPage = lazy(PAGE_LOADERS.settings)
const Vulns = lazy(PAGE_LOADERS.vulns)

function FleetRoute() {
  // Commit the request owner even while the view's chunk is still downloading.
  const fleet = usePoll(api.fleet, 3000)
  return <Suspense fallback={<PageSkeleton />}><Fleet fleet={fleet} /></Suspense>
}

export function GlobalShell() {
  const location = useConsoleLocation()
  const initialParams = new URLSearchParams(location.search)
  if (initialParams.get('view') === 'settings') {
    return <SettingsRoute project={initialParams.get('project')} />
  }
  return <ConsoleHome initialParams={initialParams} />
}

function SettingsRoute({ project }: { project: string | null }) {
  useEffect(() => { document.title = pageTitle(['全局设置']) }, [])
  return (
    <div className="flex h-full min-h-0 flex-col bg-surface-1">
      <nav aria-label="设置导航" className="flex shrink-0 items-center gap-4 border-b border-hairline bg-card px-4 py-2 sm:px-8">
        <a className="inline-flex items-center gap-1.5 text-caption text-ink-2 hover:text-primary"
          href={project ? `/p/${encodeURIComponent(project)}/` : '/g/'}>
          <ArrowLeft className="size-4" />{project ? '返回项目' : '返回全局控制台'}
        </a>
        {project && <a className="ml-auto text-caption text-ink-3 hover:text-primary" href="/g/">全局控制台</a>}
      </nav>
      <div className="mx-auto min-h-0 w-full max-w-[88rem] flex-1">
        <Suspense fallback={<PageSkeleton />}><SettingsPage /></Suspense>
      </div>
    </div>
  )
}

function ConsoleHome({ initialParams }: { initialParams: URLSearchParams }) {
  const requested = [...GLOBAL_NAV, ...GLOBAL_HIDDEN_VIEWS].find(item => item.id === initialParams.get('view'))
  // 深链接 /g/?vuln=<id> 也要落到漏洞库：没有 view 时按详情参数推断，
  // 否则分享出去的漏洞详情链接会停在态势页。
  const view = requested?.id ?? (initialParams.get('vuln') ? 'vulns' : 'fleet')
  const label = GLOBAL_VIEWS.find((item) => item.id === view)?.label
  // The index carries both the projects that loaded and the data-root
  // directories that did not: one request, and the page can say which project is
  // missing instead of quietly showing a shorter list.
  const projects = useLoad(api.projectIndex, [])
  const list = projects.data?.projects ?? []
  const skipped = projects.data?.skipped_projects ?? []
  // A quarantined vuln index hides no project, but every vuln search in this
  // instance returns nothing until it is fixed; `null` is the healthy answer, a
  // missing field is an older build and renders nothing rather than guessing.
  const quarantine = projects.data?.vuln_library_quarantine ?? null
  let lastId: string | null = null
  try { lastId = localStorage.getItem('saker.lastProject') } catch { /* private browsing */ }
  const first = list.find(project => project.id === lastId) ?? list[0]

  // The tab names the instance page. No "全局" prefix: this shell *is* the
  // instance, and the project pages are the ones that need disambiguating.
  useEffect(() => {
    document.title = pageTitle([label])
  }, [label])

  function select(next: GlobalView) {
    navigate(`/g/?view=${next}`)
  }

  return (
    <div className="flex h-full w-full flex-col overflow-hidden lg:flex-row">
      {/* An in-place route change does not re-announce the document title, so the
          current page gets one polite announcement after the view swaps. */}
      <span className="sr-only" role="status" aria-live="polite">
        已打开{label}页面
      </span>
      <ConsoleRail title="全局控制台" active={view} destinations={() => [
        ...[...GLOBAL_NAV, SETTINGS].map(item => ({ ...item, group: '全局控制台', current: view === item.id,
          select: () => select(item.id) })),
        ...list.map(p => ({ id: 'project:' + p.id, label: p.name, group: '进入项目', hint: p.id, icon: FolderKanban,
          select: () => gotoProject(p.id) })),
      ]} footer={
        <div className="space-y-2">
          {first && (
            <Button variant="outline" className="saker-switch-console h-auto w-full text-left" aria-label={`进入项目 · ${first.name}`} title={`进入项目 · ${first.name}`} onClick={() => gotoProject(first.id)}>
              <span className="saker-console-icon"><Waypoints aria-hidden="true" size={17} /></span>
              <span className="saker-wide-label grid min-w-0 flex-1">
                <span className="text-xs text-ink-3">进入项目</span>
                <span className="truncate text-caption">{first.name}</span>
              </span>
              <ArrowUpRight aria-hidden="true" className="saker-wide-label size-3.5 shrink-0 text-ink-3" />
            </Button>
          )}
          <ConsoleRailPreferences>
            <SideNav
              active={false}
              icon={SETTINGS.icon}
              label={SETTINGS.label}
              onClick={() => select(SETTINGS.id)}
              onIntent={() => prefetchRegistry.prefetch(SETTINGS.id)}
            />
          </ConsoleRailPreferences>
        </div>
      }>
        <RailNavigation label="全局导航">
          {GLOBAL_NAV.map((item) => (
            <SideNav
              key={item.id}
              active={view === item.id}
              icon={item.icon}
              label={item.label}
              onClick={() => select(item.id)}
              // Hovering the row starts the chunk download, so the click swaps
              // content in instead of showing PageSkeleton.
              onIntent={() => prefetchRegistry.prefetch(item.id)}
            />
          ))}
        </RailNavigation>
      </ConsoleRail>

      <div className="flex min-h-0 min-w-0 flex-1 flex-col">
        {/* Shell-level failure only: the content of each page owns its own
            loading/empty states, but a broken project index also breaks the
            rail footer and the project pickers inside pages, so it is surfaced
            once here with a retry instead of being repeated per view. */}
        {projects.error && (
          <div className="shrink-0 px-5 pt-4 sm:px-6 lg:px-8" role="alert">
            <Callout tone="destructive" icon={<TriangleAlert className="h-4 w-4" />}>
              <div className="flex flex-wrap items-center gap-x-3 gap-y-2">
                <span className="min-w-0 saker-break">项目列表读取失败：{projects.error}</span>
                <Button
                  size="xs"
                  variant="outline"
                  onClick={projects.reload}
                  disabled={projects.loading || projects.refreshing}
                >
                  {projects.refreshing ? '重试中…' : '重试'}
                </Button>
              </div>
            </Callout>
          </div>
        )}
        {/* No second title bar here: every global view renders its own banner
            (title + subtitle + actions) through <Page>, so the instance shell
            only supplies navigation. The Suspense fallback mirrors the page
            header so the banner never jumps when the lazy chunk lands. */}
        <div className="min-h-0 flex-1 overflow-hidden">
          {view === 'fleet' ? <FleetRoute /> : <Suspense fallback={<PageSkeleton />}>
            {view === 'projects' ? (
              <Projects projects={list} skipped={skipped} quarantine={quarantine} current="" onChanged={projects.reload} unavailable={Boolean(projects.error && !projects.data)} loading={projects.loading} refreshing={projects.refreshing} onDeleted={(id: string) => {
                // Commit the confirmed deletion before revalidating. The reload
                // also retires reads started before the mutation succeeded.
                const index = projects.data
                if (index) projects.setData({ ...index, projects: index.projects.filter(project => project.id !== id) })
                projects.reload()
              }} />
            ) : view === 'kb' ? (
              <Knowledge />
            ) : view === 'vulns' ? (
              <Vulns projects={list} />
            ) : (
              <POCs />
            )}
          </Suspense>}
        </div>
      </div>
    </div>
  )
}
