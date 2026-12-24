import { MessageSquare, X } from 'lucide-react'
import { Button } from '@cyber/ui'
import { ChatComposer } from './ChatComposer'
import { DockResizeHandle, type DockSize } from './graph/DockResize'

export function GraphChatDock({dock,onClose,paused,runningExecutors,onSent}:{
  dock:DockSize
  onClose:()=>void
  paused:boolean
  runningExecutors:number
  onSent:()=>void
}) {
  return <div data-graph-chat className="saker-graph-dock saker-graph-dock-right saker-graph-under-toolbar absolute z-20 overflow-hidden rounded-xl border border-hairline bg-card shadow-elevated" style={{width:dock.width}}>
    <DockResizeHandle dock={dock}/>
    <div className="flex items-center gap-2 px-4 pb-2 pt-4"><MessageSquare className="h-4 w-4"/><span className="saker-section-title">下发</span><Button className="ml-auto" size="icon-sm" variant="ghost" onClick={onClose} aria-label="关闭下发"><X className="h-4 w-4"/></Button></div>
    { }
    {onSent && <div className="border-t border-hairline"><ChatComposer compact autoFocus paused={paused} runningExecutors={runningExecutors} onSent={onSent}/></div>}
  </div>
}
