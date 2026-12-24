export const FACT_DOC_EXPAND_CHARS = 600

function text(value: unknown): string {
  return typeof value === 'string' ? value : ''
}

export function factDocText(primary?: string | null, fallback?: string | null): string {
  const first = text(primary)
  if (first.trim() !== '') return first
  const second = text(fallback)
  return second.trim() !== '' ? second : ''
}

export function factDocLong(doc: string): boolean {
  return doc.length > FACT_DOC_EXPAND_CHARS
}
