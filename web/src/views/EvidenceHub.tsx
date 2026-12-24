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
