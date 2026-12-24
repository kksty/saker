import { useSyncExternalStore } from 'react'

let now = Date.now()
let timer: number | undefined
const listeners = new Set<() => void>()

function tick() {
  now = Date.now()
  listeners.forEach(listener => listener())
}

function updateClock() {
  window.clearInterval(timer)
  timer = undefined
  if (listeners.size && document.visibilityState !== 'hidden') {
    tick()
    timer = window.setInterval(tick, 1000)
  }
}

function subscribe(listener: () => void) {
  listeners.add(listener)
  if (listeners.size === 1) {
    document.addEventListener('visibilitychange', updateClock)
    updateClock()
  }
  return () => {
    listeners.delete(listener)
    if (!listeners.size) {
      document.removeEventListener('visibilitychange', updateClock)
      updateClock()
    }
  }
}

const subscribeInactive = () => () => {}
const readClock = () => now

export function useFleetClock(active = true): number {
  return useSyncExternalStore(active ? subscribe : subscribeInactive, readClock)
}
