import type { ProjectTab } from '@/lib/project-tabs'
import { Nodes } from './Nodes'
import { ReplView, TerminalView } from './Terminal'
import { Toolbox } from './Toolbox'

export function ExecutionEnv({
  tab,
}: {
  tab: ProjectTab<'runtime'>
}) {
  return (
    tab === 'nodes' ? (
      <Nodes />
    ) : tab === 'terminal' ? (
      <TerminalView />
    ) : tab === 'repl' ? (
      <ReplView />
    ) : (
      <Toolbox />
    )
  )
}
