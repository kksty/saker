import { useCallback, useEffect, useRef, useState } from 'react'

export interface CopyFeedback {
  key: string
  status: 'ok' | 'failed'
}

export function useCopyFeedback(okTimeoutMs = 1500) {
  const [feedback, setFeedback] = useState<CopyFeedback | null>(null)
  const timer = useRef<ReturnType<typeof setTimeout> | null>(null)

  const clearTimer = useCallback(() => {
    if (timer.current !== null) {
      clearTimeout(timer.current)
      timer.current = null
    }
  }, [])

  useEffect(() => clearTimer, [clearTimer])

  const copy = useCallback(async (text: string, key: string): Promise<boolean> => {
    clearTimer()
    try {
      await navigator.clipboard.writeText(text)
    } catch {
      setFeedback({ key, status: 'failed' })
      return false
    }
    setFeedback({ key, status: 'ok' })
    timer.current = setTimeout(() => {
      setFeedback((current) => (current?.key === key && current.status === 'ok' ? null : current))
      timer.current = null
    }, okTimeoutMs)
    return true
  }, [clearTimer, okTimeoutMs])

  return { feedback, copy, clear: clearTimer }
}
