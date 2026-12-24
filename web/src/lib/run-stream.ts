export function scrollRunStreamToLatest(
  stream: HTMLElement | null,
  behavior: ScrollBehavior = 'smooth',
): void {
  const viewport = runStreamViewport(stream)
  viewport?.scrollTo({ top: viewport.scrollHeight, behavior })
}

export function runStreamViewport(stream:HTMLElement|null):HTMLElement|null {
	return stream?.closest<HTMLElement>('[data-radix-scroll-area-viewport]')??null
}
