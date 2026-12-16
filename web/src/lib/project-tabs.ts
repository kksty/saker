import {
  ArrowLeftRight, Blocks, Boxes, BrainCircuit, CodeXml, Focus, History, ListTree,
  NotebookText, Paperclip, Server, ShieldAlert, SquareTerminal, Users,
} from 'lucide-react'

// Routing, visible subpages and quick switch all use the same order and ids.
export const GROUP_TABS = {
  runs: {
    default: 'runs',
    tabs: [
      { id: 'runs', label: '运行记录', icon: History },
      { id: 'workers', label: '执行者', icon: Users },
      { id: 'actions', label: '外部动作', icon: ArrowLeftRight },
    ],
  },
  state: {
    default: 'state',
    tabs: [
      { id: 'state', label: '意图', icon: ListTree },
      { id: 'focus', label: '焦点', icon: Focus },
    ],
  },
  commander: {
    default: 'decisions',
    tabs: [
      { id: 'decisions', label: '决策', icon: BrainCircuit },
      { id: 'memory', label: '记忆', icon: NotebookText },
    ],
  },
  evidence: {
    default: 'evidence',
    tabs: [
      { id: 'vulns', label: '漏洞', icon: ShieldAlert },
      { id: 'evidence', label: '证据', icon: Paperclip },
      { id: 'traffic', label: 'HTTP 流量', icon: ArrowLeftRight },
      { id: 'assets', label: '资产', icon: Boxes },
    ],
  },
  runtime: {
    default: 'nodes',
    tabs: [
      { id: 'nodes', label: '节点', icon: Server },
      { id: 'terminal', label: '终端', icon: SquareTerminal },
      { id: 'repl', label: 'REPL', icon: CodeXml },
      { id: 'toolbox', label: '工具与能力', icon: Blocks },
    ],
  },
} as const

export type GroupID = keyof typeof GROUP_TABS
export type ProjectTab<G extends GroupID = GroupID> = typeof GROUP_TABS[G]['tabs'][number]['id']
