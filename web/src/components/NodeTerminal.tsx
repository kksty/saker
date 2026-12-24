import { useEffect, useState } from 'react'
import { Terminal as XTerm } from '@xterm/xterm'
import { FitAddon } from '@xterm/addon-fit'
import '@xterm/xterm/css/xterm.css'
import { X } from 'lucide-react'
import { Button } from '@cyber/ui'
import { projectID } from '@/lib/api'

export function NodeTerminal({
  node,
  mode = 'shell',
  onClose,
}: {
  node: string
  mode?: 'shell' | 'repl'
  onClose?: () => void
}) {
  const [host, setHost] = useState<HTMLDivElement | null>(null)
  const [hint, setHint] = useState('连接中…')

  useEffect(() => {
    if (!node || !host) return
    setHint('连接中…')
    const root = typeof document !== 'undefined' ? getComputedStyle(document.documentElement) : null
    const token = (name: string, fallback: string) => root?.getPropertyValue(name).trim() || fallback
    const reduceMotion = window.matchMedia?.('(prefers-reduced-motion: reduce)').matches ?? false
    const term = new XTerm({
      convertEol: true,
      cursorBlink: !reduceMotion,
      fontSize: 12,
      fontFamily: 'ui-monospace, SFMono-Regular, Menlo, Consolas, monospace',
      theme: {
        background: token('--background', '#0a0c10'),
        foreground: token('--foreground', '#e7eaf0'),
        cursor: token('--ink-1', '#e7eaf0'),
        selectionBackground: 'rgba(242,85,77,0.30)',
      },
    })
    const fit = new FitAddon()
    term.loadAddon(fit)
    term.open(host)
    fit.fit()

    const proto = window.location.protocol === 'https:' ? 'wss' : 'ws'
    const project = projectID()
    const prefix = project ? `/p/${encodeURIComponent(project)}` : ''
    const url = `${proto}://${window.location.host}${prefix}/api/nodes/${encodeURIComponent(node)}/terminal?cols=${term.cols}&rows=${term.rows}&mode=${mode}`
    const socket = new WebSocket(url)
    socket.binaryType = 'arraybuffer'

    socket.onopen = () => {
      term.focus()
      fit.fit()
    }
    socket.onmessage = (event) => {
      if (typeof event.data === 'string') {
        try {
          const msg = JSON.parse(event.data) as { type?: string; message?: string }
          if (msg.type === 'status') {
            setHint(msg.message || '连接中…')
            return
          }
          if (msg.type === 'exit') {
            setHint('已断开')
            term.write(`\r\n\x1b[2m[${msg.message || '会话结束'}]\x1b[0m\r\n`)
          }
        } catch {
        }
        return
      }
      setHint('')
      term.write(new Uint8Array(event.data as ArrayBuffer))
    }
    socket.onclose = () => {
      setHint('已断开')
      term.write('\r\n\x1b[2m[连接已关闭]\x1b[0m\r\n')
    }

    const dataSub = term.onData((data) => {
      if (socket.readyState === WebSocket.OPEN) socket.send(new TextEncoder().encode(data))
    })
    const resizeSub = term.onResize(({ cols, rows }) => {
      if (socket.readyState === WebSocket.OPEN) socket.send(JSON.stringify({ type: 'resize', cols, rows }))
    })
    const fitOnce = () => {
      try {
        fit.fit()
      } catch {
      }
    }
    let frame = 0
    const scheduleFit = () => {
      if (frame) return
      frame = requestAnimationFrame(() => {
        frame = 0
        fitOnce()
      })
    }
    const observer = typeof ResizeObserver !== 'undefined' ? new ResizeObserver(scheduleFit) : null
    observer?.observe(host)

    return () => {
      if (frame) cancelAnimationFrame(frame)
      observer?.disconnect()
      dataSub.dispose()
      resizeSub.dispose()
      socket.close()
      term.dispose()
    }
  }, [node, host, mode])

  return (
    <div
      role="region"
      aria-label={`${node} ${mode === 'repl' ? 'scan REPL' : '节点 shell'} 终端`}
      className="flex h-full min-h-0 flex-col overflow-hidden rounded-xl border border-hairline bg-background"
    >
      <div className="flex h-10 shrink-0 items-center gap-2 border-b border-hairline bg-surface-1 px-4">
        <span className="truncate font-mono text-[12px] text-ink">{node}</span>
        <span className="text-[11px] text-ink-3">{mode === 'repl' ? 'scan REPL' : '节点 shell'}</span>
        {hint && <span className="saker-break truncate text-[11px] text-ink-3">· {hint}</span>}
        {onClose && (
          <Button size="icon-sm" variant="ghost" className="ml-auto shrink-0" onClick={onClose} title="关闭终端" aria-label="关闭终端">
            <X className="h-4 w-4" />
          </Button>
        )}
      </div>
      <div ref={setHost} className="min-h-0 flex-1 p-1.5" />
    </div>
  )
}
