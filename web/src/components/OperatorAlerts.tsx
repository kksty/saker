import { useEffect, useRef, useState, useSyncExternalStore } from 'react'
import { Button } from '@cyber/ui'
import { useIOAStream } from '@/lib/ioa-stream'
import { locationPath, navigate, subscribeLocation } from '@/lib/navigation'
import { readViewMemory, writeViewMemory } from '@/lib/view-memory'

/** One operator-facing IOA message as the alert needs it. */
interface AlertMessage {
  id: string
  text: string
}

function subscribeVisibility(changed: () => void) {
  document.addEventListener('visibilitychange', changed)
  return () => document.removeEventListener('visibilitychange', changed)
}

function tabVisible() {
  return !document.hidden
}

/**
 * Operator unread alert over the IOA projection.
 *
 * IOA is the message store, so there is no ledger cursor or read receipt to
 * write. The "seen" marker is console-local: the ids the operator has already
 * been shown on the conversation page. Opening that page clears the current
 * set; nothing is sent to the server, and observing a message never claims it
 * was read.
 */
export function OperatorAlerts({projectID}:{projectID:string}) {
  const scope=`operator-inbox:${projectID}`
  const [unread,setUnread]=useState<AlertMessage[]>([])
  const [alerts, setAlerts] = useState<AlertMessage[]>([])
  // The initial snapshot sets a baseline, never a read receipt. Keep IDs
  // across reconnects so replaying or reordering a snapshot is silent.
  const observed = useRef<Set<string> | null>(null)
  const [permission,setPermission]=useState(()=>typeof Notification==='undefined'?'unavailable':Notification.permission)
  const { data } = useIOAStream()
  const location = useSyncExternalStore(subscribeLocation, locationPath)
  const visible = useSyncExternalStore(subscribeVisibility, tabVisible)
  const seen=useRef<Set<string>>(new Set(readViewMemory<string[]>(scope,'seen')??[]))
  const latestIDs=useRef<string[]>([])
  const markRead=()=>{
    for(const id of latestIDs.current) seen.current.add(id)
    writeViewMemory(scope,'seen',[...seen.current])
    setUnread([]);setAlerts([])
  }
  useEffect(()=>{
    if (!data) return
    const incoming: AlertMessage[] = []
    const ids: string[] = []
    for (const message of data.messages ?? []) {
      if (message.to !== 'operator') continue
      const id = (message.ioa_message_id || message.event_id || '').trim()
      if (!id) continue
      ids.push(id)
      if (seen.current.has(id)) continue
      incoming.push({ id, text: (message.text ?? '').slice(0, 200) })
    }
    latestIDs.current = ids
    const previous = observed.current
    const added = previous ? incoming.filter(message => !previous.has(message.id)) : []
    const known = previous ?? new Set<string>()
    for (const id of ids) known.add(id)
    observed.current = known
    if (visible && new URLSearchParams(window.location.search).get('view') === 'messages') {
      markRead()
      return
    }
    setUnread(incoming)
    const remaining = new Set(incoming.map(message => message.id))
    setAlerts(current => [...current.filter(message => remaining.has(message.id)), ...added])
    const latest = added.at(-1)
    if (!latest) return
    if (!visible && typeof Notification !== 'undefined' && Notification.permission === 'granted') {
      const n = new Notification('Saker：收到发给操作员的消息', { body: latest.text.slice(0, 140), tag: `saker:${projectID}` })
      n.onclick = () => { window.focus(); navigate(`${window.location.pathname}?view=messages`); n.close() }
    }
  }, [data, location, projectID, visible])
  useEffect(()=>{
    const decorate=()=>{const base=document.title.replace(/^\(\d+\) /,'');const next=unread.length?`(${unread.length}) ${base}`:base;if(document.title!==next)document.title=next}
    decorate();const observer=new MutationObserver(decorate);observer.observe(document.querySelector('title')??document.head,{childList:true,subtree:true,characterData:true})
    return()=>{observer.disconnect();document.title=document.title.replace(/^\(\d+\) /,'')}
  },[unread.length])
  if(!alerts.length)return null
  return <aside role="status" aria-live="polite" aria-atomic="true" style={{ bottom: 'max(1rem, env(safe-area-inset-bottom, 0px))', right: 'max(1rem, env(safe-area-inset-right, 0px))' }} className="fixed z-50 max-w-sm rounded-xl border border-primary/30 bg-card p-4 shadow-elevated">
    <p className="text-sm font-medium">收到 {alerts.length} 条发给操作员的消息</p><p className="my-2 line-clamp-3 whitespace-pre-wrap text-xs text-ink-3">{alerts[alerts.length-1]?.text}</p>
    <div className="flex flex-wrap gap-2"><Button size="xs" onClick={()=>{navigate(`${window.location.pathname}?view=messages`);markRead()}}>打开通信页</Button><Button size="xs" variant="ghost" aria-label="收起提醒，稍后仍可在通信页查看" onClick={()=>setAlerts([])}>收起提醒</Button>
      {permission==='default'&&<Button size="xs" variant="ghost" onClick={()=>void Notification.requestPermission().then(setPermission)}>开启桌面提醒</Button>}
    </div>
  </aside>
}
