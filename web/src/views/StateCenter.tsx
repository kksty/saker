import type { ProjectTab } from '@/lib/project-tabs'
import { FocusPanel } from '@/components/FocusPanel'
import { Page, Panel } from '@/components/Page'
import type { AsyncState } from '@/lib/hooks'
import type { BoardResponse } from '@/lib/types'
import { ProjectState } from './ProjectState'

export function StateCenter({
  tab,
  onNavigate,
  onOpenIntent,
  onOpenRun,
  onOpenWorker,
  onOpenFact,
  boardState,
}: {
  tab: ProjectTab<'state'>
  onNavigate?: (view: string) => void
  onOpenIntent: (intentID: string) => void
  onOpenWorker: (id: string) => void
  onOpenRun: (runID: string) => void
  onOpenFact: (factID: string) => void
  /** The shell's board poll, forwarded so the page does not poll it again. */
  boardState: AsyncState<BoardResponse>
}) {
  return (
    tab === 'state' ? (
      <ProjectState
        boardState={boardState}
        onNavigate={onNavigate}
        onOpenIntent={onOpenIntent}
        onOpenWorker={onOpenWorker}
        onOpenRun={onOpenRun}
        onOpenFact={onOpenFact}
      />
    ) : (
      <Page
        title="焦点"
        subtitle="热/温/冷三层焦点索引；截断或未列出不等于事实不存在，只读、不是新结论"
        scroll={false}
      >
        <div className="h-full min-h-0 p-4 sm:p-5 xl:p-6">
          <Panel
            title="焦点投影"
            className="flex h-full min-h-0 flex-col"
            bodyClassName="flex min-h-0 flex-1 flex-col p-0"
          >
            <FocusPanel onOpenFact={onOpenFact} />
          </Panel>
        </div>
      </Page>
    )
  )
}
