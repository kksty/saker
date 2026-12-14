import type { ProjectTab } from '@/lib/project-tabs'
import { Assets } from './Assets'
import { EvidenceView } from './Evidence'
import { Traffic } from './Traffic'
import { Vulns } from './Vulns'

export function EvidenceHub({
  tab,
  lockedProject,
}: {
  tab: ProjectTab<'evidence'>
  /** The open project, passed through to the shared vulnerability library so the
   *  tab reads that project's slice instead of the instance-wide list. */
  lockedProject: string
}) {
  return (
    tab === 'vulns' ? (
      <Vulns lockedProject={lockedProject} />
    ) : tab === 'evidence' ? (
      <EvidenceView />
    ) : tab === 'traffic' ? (
      <Traffic />
    ) : (
      <Assets />
    )
  )
}
