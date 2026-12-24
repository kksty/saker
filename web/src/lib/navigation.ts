const navigationEvent = 'saker:navigate'

export function locationPath(): string {
  return window.location.pathname + window.location.search + window.location.hash
}

export function navigate(url: string, replace = false): void {
  if (url === locationPath()) return
  if (replace) window.history.replaceState(null, '', url)
  else window.history.pushState(null, '', url)
  window.dispatchEvent(new Event(navigationEvent))
}

export function subscribeLocation(changed: () => void): () => void {
  const events = ['popstate', 'hashchange', navigationEvent]
  for (const event of events) window.addEventListener(event, changed)
  return () => { for (const event of events) window.removeEventListener(event, changed) }
}

export function decodeLocationPart(value: string): string {
  try { return decodeURIComponent(value) }
  catch { return value }
}
