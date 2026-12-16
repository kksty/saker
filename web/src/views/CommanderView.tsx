import type { ProjectTab } from '@/lib/project-tabs'
import type { BoardResponse } from '@/lib/types'
import { Decisions } from './Decisions'
import { Memory } from './Memory'

export function CommanderView({
  tab,
  board,
}: {
  tab: ProjectTab<'commander'>
  board?: BoardResponse
}) {
  return (
    tab === 'decisions' ? <Decisions board={board} /> : <Memory />
  )
}
