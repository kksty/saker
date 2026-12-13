// 指挥 group (docs/34 §1.2): 决策 / 记忆 share one page. A container, not a
// rewrite: each child keeps its own <Page> header and logic, so the group only
// supplies the quiet tab strip and a stable scroll frame.

import { BrainCircuit, NotebookText } from 'lucide-react'
import { TabbedPage, type TabItem } from '@/components/TabBar'
import type { BoardResponse } from '@/lib/types'
import { Decisions } from './Decisions'
import { Memory } from './Memory'

export type CommanderTab = 'decisions' | 'memory'

const COMMANDER_TABS: readonly TabItem<CommanderTab>[] = [
  { id: 'decisions', label: '决策', icon: BrainCircuit },
  { id: 'memory', label: '记忆', icon: NotebookText },
]

export function CommanderView({
  tab,
  onTab,
  board,
}: {
  tab: CommanderTab
  onTab: (t: CommanderTab) => void
  board?: BoardResponse
}) {
  return (
    <TabbedPage tabs={COMMANDER_TABS} tab={tab} onTab={onTab} ariaLabel="指挥">
      {tab === 'decisions' ? <Decisions board={board} /> : <Memory />}
    </TabbedPage>
  )
}
