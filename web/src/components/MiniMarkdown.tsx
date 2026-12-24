import { Fragment } from 'react'

export function MiniMarkdown({ text }: { text: string }) {
  const src = text.split(/\r?\n/)
  const out: React.ReactNode[] = []
  let list: { ordered: boolean; items: string[] } | null = null
  let code: string[] | null = null
  let quote: string[] | null = null

  const flushList = (key: string) => {
    if (!list) return
    const { ordered, items } = list
    const cls =
      'saker-reading-copy my-2 space-y-1 pl-5 text-ink-2 marker:text-ink-3'
    out.push(
      ordered ? (
        <ol key={key} className={`${cls} list-decimal`}>
          {items.map((li, i) => (
            <li key={i} className="saker-break pl-0.5">
              {li}
            </li>
          ))}
        </ol>
      ) : (
        <ul key={key} className={`${cls} list-disc`}>
          {items.map((li, i) => (
            <li key={i} className="saker-break pl-0.5">
              {li}
            </li>
          ))}
        </ul>
      ),
    )
    list = null
  }

  const flushQuote = (key: string) => {
    if (!quote) return
    out.push(
      <blockquote
        key={key}
        className="saker-reading-copy my-3 border-l-2 border-hairline pl-3 text-ink-2"
      >
        {quote.map((line, i) => (
          <p key={i} className="saker-break">
            {line}
          </p>
        ))}
      </blockquote>,
    )
    quote = null
  }

  const flushCode = (key: string) => {
    if (!code) return
    out.push(
      <pre
        key={key}
        className="saker-mono saker-break saker-inset my-3 overflow-x-auto overscroll-contain whitespace-pre-wrap rounded-lg p-3 text-[12px] leading-relaxed text-ink-2 [scrollbar-width:thin]"
      >
        {code.join('\n')}
      </pre>,
    )
    code = null
  }

  const flushAll = (idx: number) => {
    flushList(`l${idx}`)
    flushQuote(`q${idx}`)
  }

  for (let idx = 0; idx < src.length; idx++) {
    const raw = src[idx]
    const line = raw.trimEnd()

    if (line.startsWith('```')) {
      flushAll(idx)
      if (code) flushCode(`c${idx}`)
      else code = []
      continue
    }
    if (code) {
      code.push(raw)
      continue
    }

    const bq = /^>\s?(.*)$/.exec(line)
    if (bq) {
      flushList(`l${idx}`)
      if (!quote) quote = []
      quote.push(bq[1])
      continue
    }
    flushQuote(`q${idx}`)

    const h = /^(#{1,4})\s+(.*)$/.exec(line)
    if (h) {
      flushAll(idx)
      const level = h[1].length as 1 | 2 | 3 | 4
      const cls =
        level === 1
          ? 'mt-5 mb-2 text-h3 font-semibold tracking-tight text-ink'
          : level === 2
            ? 'mt-4 mb-1.5 text-h4 font-semibold text-ink'
            : 'mt-3 mb-1 text-ui font-semibold text-ink-2'
      out.push(
        <div key={`h${idx}`} className={`saker-break ${cls}`} role="heading" aria-level={level + 1}>
          {h[2]}
        </div>,
      )
      continue
    }

    const li = /^\s*[-*]\s+(.*)$/.exec(line)
    if (li) {
      if (!list || list.ordered) {
        flushList(`l${idx}`)
        list = { ordered: false, items: [] }
      }
      list.items.push(li[1])
      continue
    }

    const oli = /^\s*\d+[.)]\s+(.*)$/.exec(line)
    if (oli) {
      if (!list || !list.ordered) {
        flushList(`l${idx}`)
        list = { ordered: true, items: [] }
      }
      list.items.push(oli[1])
      continue
    }

    if (/^\s*(-{3,}|\*{3,}|_{3,})\s*$/.test(line)) {
      flushAll(idx)
      out.push(<hr key={`hr${idx}`} className="my-3 border-hairline" />)
      continue
    }

    if (line.trim() === '') {
      flushAll(idx)
      continue
    }

    flushAll(idx)
    out.push(
      <p key={`p${idx}`} className="saker-break saker-reading-copy my-2 text-ink-2">
        {line}
      </p>,
    )
  }
  flushAll(src.length)
  flushCode('ctail')

  return <Fragment>{out}</Fragment>
}
