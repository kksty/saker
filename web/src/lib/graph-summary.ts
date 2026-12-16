// Preserve the text of each paragraph. CSS collapses soft wraps in prose,
// while lists and preformatted blocks keep meaningful line boundaries.
export function summaryParagraphs(text?: string | null) {
  if (!text?.trim()) return []
  return text.trim().replace(/\r\n?/g, '\n').split(/\n(?:[^\S\n]*\n)+/).map(block => ({
    text: block.trim(),
    structured: /^\s*(?:[-*•]\s+|\d+[.)、]\s*|#{1,6}\s+|~~~|\x60{3})/m.test(block),
  }))
}
