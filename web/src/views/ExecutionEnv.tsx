// 执行环境 group (docs/34 §1.2): 节点 / 终端 / REPL / 工具与能力 share one page.
// A container, not a rewrite: each child keeps its own <Page> header and logic.

import { Server, SquareTerminal, CodeXml, Blocks } from 'lucide-react'
import { TabbedPage, type TabItem } from '@/components/TabBar'
import { Nodes } from './Nodes'
import { ReplView, TerminalView } from './Terminal'
import { Toolbox } from './Toolbox'

export type RuntimeTab = 'nodes' | 'terminal' | 'repl' | 'toolbox'

const RUNTIME_TABS: readonly TabItem<RuntimeTab>[] = [
  { id: 'nodes', label: '节点', icon: Server },
  { id: 'terminal', label: '终端', icon: SquareTerminal },
  { id: 'repl', label: 'REPL', icon: CodeXml },
  { id: 'toolbox', label: '工具与能力', icon: Blocks },
]

export function ExecutionEnv({
  tab,
  onTab,
}: {
  tab: RuntimeTab
  onTab: (tab: RuntimeTab) => void
}) {
  return (
    <TabbedPage tabs={RUNTIME_TABS} tab={tab} onTab={onTab} ariaLabel="执行环境">
      {tab === 'nodes' ? (
        <Nodes />
      ) : tab === 'terminal' ? (
        <TerminalView />
      ) : tab === 'repl' ? (
        <ReplView />
      ) : (
        <Toolbox />
      )}
    </TabbedPage>
  )
}
