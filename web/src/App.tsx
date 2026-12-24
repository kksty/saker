import { OperatorAlerts } from '@/components/OperatorAlerts'
import { lazy, Suspense, useEffect } from 'react'
import { Skeleton, SkeletonList } from '@cyber/ui'
import { api, gotoProject, projectID } from '@/lib/api'
import { equalIgnoring } from '@/lib/equal'
import { useLoad, usePoll } from '@/lib/hooks'
import { IOAStreamProvider } from '@/lib/ioa-stream'
import { pageTitle } from '@/lib/page-title'
import { GlobalShell } from '@/views/GlobalShell'
import type { BoardResponse } from '@/lib/types'

const GraphView = lazy(() => import('@/views/GraphView').then((m) => ({ default: m.GraphView })))

const BOOT_TITLE = document.title

function Boot() {
  return (
    <div className="flex h-full w-full flex-col overflow-hidden lg:flex-row" aria-busy="true" aria-label="正在加载控制台">
      <span className="sr-only" role="status">正在加载控制台…</span>
      <div className="flex h-[52px] shrink-0 items-center border-b border-hairline bg-surface-1 px-4 lg:hidden"><Skeleton className="h-6 w-24" /></div>
      <aside className="saker-rail hidden w-[216px] shrink-0 flex-col border-r border-hairline lg:flex xl:w-[228px]">
        <div className="flex h-[73px] shrink-0 items-center border-b border-hairline px-5">
          <Skeleton className="h-6 w-28" />
        </div>
        <div className="min-h-0 flex-1 overflow-hidden p-3">
          <SkeletonList count={6} />
        </div>
      </aside>
      <div className="flex min-w-0 flex-1 flex-col">
        <div className="saker-page-header flex shrink-0 items-start gap-3 border-b border-hairline px-5 py-4 sm:px-6 lg:px-8">
          <div className="space-y-2">
            <Skeleton className="h-2.5 w-24" />
            <Skeleton className="h-5 w-32" />
            <Skeleton className="h-3 w-48 sm:w-72" />
          </div>
          <Skeleton className="ml-auto h-8 w-24 shrink-0" />
        </div>
        <div className="min-h-0 flex-1 overflow-hidden px-5 py-5 sm:px-6 lg:px-8">
          <div className="space-y-4">
            <Skeleton className="h-24 rounded-xl" />
            <SkeletonList count={5} />
          </div>
        </div>
      </div>
    </div>
  )
}

export default function App() {
  const pid = projectID()
  return pid ? <ProjectApp pid={pid} /> : <GlobalShell />
}

function sameBoardContent(a: BoardResponse, b: BoardResponse): boolean {
  return equalIgnoring(a, b, 'generated_at')
}

function ProjectApp({ pid }: { pid: string }) {
  const projects = useLoad(api.projects, [])
  const board = usePoll(api.board, 5000, [], sameBoardContent)

  useEffect(() => {
    if (!projects.data) return
    if (projects.data.some((p) => p.id === pid)) return
    const first = projects.data[0]
    if (first) gotoProject(first.id)
    else window.location.assign('/g/')
  }, [pid, projects.data])

  useEffect(() => {
    if (!projects.data || document.title !== BOOT_TITLE) return
    const current = projects.data.find((p) => p.id === pid)
    if (current) document.title = pageTitle([current.name])
  }, [pid, projects.data])

  return (
    <IOAStreamProvider key={pid}>
      <OperatorAlerts key={pid} projectID={pid} />
      { }
      <Suspense fallback={<Boot />}>
        <GraphView
          current={pid}
          projects={projects.data ?? []}
          board={board.data}
          boardState={board}
          loadError={projects.error}
          onRefresh={() => {
            projects.reload()
            board.reload()
          }}
        />
      </Suspense>
    </IOAStreamProvider>
  )
}
