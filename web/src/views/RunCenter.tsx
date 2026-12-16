import type { ProjectTab } from '@/lib/project-tabs'
import { ExternalActions } from './ExternalActions'
import { Runs } from './Runs'
import { Workers } from './Workers'

export function RunCenter({
  tab,
  onOpenIntent,
  onOpenWorker,
  workerIntent,
  onClearWorker,
  onOpenGraphIntent,
  onOpenRun,
}: {
  tab: ProjectTab<'runs'>
  onOpenWorker: (intentID: string) => void
  workerIntent: string | null
  onClearWorker: () => void
  onOpenIntent: (intentID: string) => void
  onOpenGraphIntent: (intentID: string) => void
  onOpenRun?: (runID: string) => void
}) {
  return (
    tab === 'runs' ? (
      <Runs onOpenWorker={onOpenWorker} onOpenIntent={onOpenIntent} onOpenGraphIntent={onOpenGraphIntent} />
    ) : tab === 'workers' ? (
      <Workers workerIntent={workerIntent} onClearWorker={onClearWorker} onOpenIntent={onOpenIntent}
        onOpenGraphIntent={onOpenGraphIntent} onOpenRun={onOpenRun} />
    ) : (
      <ExternalActions />
    )
  )
}
