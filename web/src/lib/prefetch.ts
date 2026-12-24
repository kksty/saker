export interface PrefetchRegistry {
  register(id: string, load: () => Promise<unknown>): void
  prefetch(id: string): void
  isStarted(id: string): boolean
}

interface PrefetchEntry {
  load: () => Promise<unknown>
  started: boolean
  inFlight: Promise<void> | null
  loaded: boolean
}

export function createPrefetchRegistry(): PrefetchRegistry {
  const entries = new Map<string, PrefetchEntry>()

  return {
    register(id, load) {
      const existing = entries.get(id)
      if (!existing) {
        entries.set(id, { load, started: false, inFlight: null, loaded: false })
        return
      }
      existing.load = load
    },

    prefetch(id) {
      const entry = entries.get(id)
      if (!entry || entry.inFlight || entry.loaded) return
      entry.started = true
      let request: Promise<unknown>
      try {
        request = entry.load()
      } catch {
        return
      }
      entry.inFlight = Promise.resolve(request).then(
        () => {
          entry.inFlight = null
          entry.loaded = true
        },
        () => {
          entry.inFlight = null
        },
      )
    },

    isStarted(id) {
      return entries.get(id)?.started ?? false
    },
  }
}
