const segmenter = new Intl.Segmenter(undefined, { granularity: 'grapheme' })

export interface GraphemeCluster {
  text: string
  start: number
  end: number
}

export function graphemeClusters(text: string): GraphemeCluster[] {
  const out: GraphemeCluster[] = []
  for (const { segment, index } of segmenter.segment(text)) {
    out.push({ text: segment, start: index, end: index + segment.length })
  }
  return out
}

export function graphemeList(text: string): string[] {
  const out: string[] = []
  for (const { segment } of segmenter.segment(text)) out.push(segment)
  return out
}

export function graphemeLength(text: string): number {
  let count = 0
  for (const _ of segmenter.segment(text)) count++
  return count
}

export function fitGraphemes(
  text: string,
  width: (text: string) => number,
  maxWidth: number,
): string {
  if (width(text) <= maxWidth) return text
  const parts = graphemeList(text)
  let lo = 0
  let hi = parts.length
  while (lo < hi) {
    const mid = Math.ceil((lo + hi) / 2)
    if (width(parts.slice(0, mid).join('') + '…') <= maxWidth) lo = mid
    else hi = mid - 1
  }
  return parts.slice(0, lo).join('') + '…'
}

export function clipGraphemes(text: string, max: number): string {
  if (max <= 0) return ''
  const parts = graphemeList(text)
  if (parts.length <= max) return text
  if (max === 1) return '…'
  return parts.slice(0, max - 1).join('') + '…'
}
