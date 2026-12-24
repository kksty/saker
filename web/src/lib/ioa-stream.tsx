import { createContext, useContext, useEffect, useState, type ReactNode } from 'react'
import { api, ApiError } from '@/lib/api'
import { deepEqual } from '@/lib/equal'
import type { IOAObservations } from '@/lib/types'

export type IOAStreamStatus = 'connecting' | 'live' | 'reconnecting' | 'unavailable'
type Conversation = Pick<IOAObservations, 'messages' | 'participants'>
type Snapshot = { conversation: Conversation; liveUpdate: boolean }

function useConnection(url: string) {
  const [snapshot, setSnapshot] = useState<Snapshot>()
  const [status, setStatus] = useState<IOAStreamStatus>('connecting')
  const [error, setError] = useState('')
  const [attempt, setAttempt] = useState(0)

  useEffect(() => {
    const source = new EventSource(url)
    let active = true
    let receivedSnapshot = false
    source.onopen = () => { receivedSnapshot = false }
    source.addEventListener('snapshot', (event: MessageEvent<string>) => {
      if (!active) return
      try {
        const conversation: Conversation = JSON.parse(event.data)
        const liveUpdate = receivedSnapshot
        receivedSnapshot = true
        setSnapshot(current => deepEqual(current?.conversation, conversation)
          ? current
          : { conversation, liveUpdate })
        setError('')
        setStatus('live')
      } catch {
        setError('无法解析通信流中的消息。')
        setStatus('unavailable')
      }
    })
    source.addEventListener('projection-error', (event: MessageEvent<string>) => {
      if (!active) return
      try {
        setError(JSON.parse(event.data))
      } catch {
        setError('读取通信记录失败。')
      }
      setStatus('unavailable')
    })
    source.onerror = () => {
      if (!active) return
      if (source.readyState !== EventSource.CLOSED) {
        setError('')
        setStatus('reconnecting')
        return
      }
      setStatus('unavailable')
      setError('通信流已断开。')
      void api.ioaObservations().then((snapshot) => {
        if (active) setSnapshot({ conversation: snapshot, liveUpdate: false })
      }).catch((cause: unknown) => {
        if (active && cause instanceof ApiError) setError(cause.message)
      })
    }
    return () => {
      active = false
      source.close()
    }
  }, [url, attempt])

  function reload() {
    setError('')
    setStatus('connecting')
    setAttempt(value => value + 1)
  }

  const data = snapshot?.conversation
  return { data, liveUpdate: snapshot?.liveUpdate ?? false, status, error, reload, loading: !data && (status === 'connecting' || status === 'reconnecting') }
}

const IOAStreamContext = createContext<ReturnType<typeof useConnection> | null>(null)

export function IOAStreamProvider({ children }: { children: ReactNode }) {
  const stream = useConnection(api.ioaStreamURL())
  return <IOAStreamContext.Provider value={stream}>{children}</IOAStreamContext.Provider>
}

export function useIOAStream() {
  const stream = useContext(IOAStreamContext)
  if (!stream) throw new Error('通信流未挂载')
  return stream
}
