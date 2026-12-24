// OPS panels drawn by React alone: the ledger feed and the executor roster.
// Markup ported from the OPS theme of agent-display
// (https://github.com/cyberdaddyleo/agent-display, commit b2f6cec).
// MIT License (the v4.0 release; the same code at ff44824), Copyright (c) 2026 cyberdaddy.
import { memo, useEffect, useRef, useState, type RefObject } from 'react'
import type { ExecutorList, ExecutorRow, FeedRow } from '../../data/adapt.ts'

const pad = (n: number, width: number) => String(n).padStart(width, '0')

function useFits(ref: RefObject<HTMLElement | null>, least: number): number {
  const [fit, setFit] = useState(least)
  useEffect(() => {
    const el = ref.current
    if (!el) return
    const measure = () => {
      const lineHeight = parseFloat(getComputedStyle(el).lineHeight)
      setFit(Math.max(least, Math.floor(el.clientHeight / lineHeight)))
    }
    measure()
    const ro = new ResizeObserver(measure)
    ro.observe(el)
    return () => ro.disconnect()
  }, [ref, least])
  return fit
}

export const OpsFeedPanel = memo(function OpsFeedPanel({ rows, facts, intents }: { rows: readonly FeedRow[]; facts: number | undefined; intents: number | undefined }) {
  const ref = useRef<HTMLOListElement>(null)
  const fit = useFits(ref, 4)
  const shown = rows.slice(Math.max(0, rows.length - fit))
  const meta = facts === undefined || intents === undefined ? '' : `${facts} 事实 · ${intents} 意图`
  return (
    <article className="ops-panel">
      <div className="ops-ph">
        <h2>
          LEDGER FEED<i>账本动态</i>
        </h2>
        <span>{meta}</span>
      </div>
      <div className="ops-pb">
        <ol className="ops-feed" ref={ref} aria-label="账本动态">
          {shown.map((row) => (
            <li key={row.n}>
              <span className="ops-n">{pad(row.n, 3)}</span>
              <span className="ops-vb">{row.verb}</span>
              <span className="ops-d" title={row.text}>
                {row.text}
              </span>
            </li>
          ))}
        </ol>
      </div>
    </article>
  )
})

function barWidth(ratio: number): string {
  return `${ratio > 0 ? Math.max(4, ratio * 100) : 0}%`
}

function ExecutorItem({ row }: { row: ExecutorRow }) {
  if ('more' in row) {
    return (
      <li className="ops-more" title="其余执行者没有排进这块面板">
        {row.more}
      </li>
    )
  }
  return (
    <li className={row.idle ? 'ops-idle' : undefined} title={row.title}>
      <span className="ops-n">{row.code}</span>
      <span className="ops-r">{row.name}</span>
      <span className="ops-b">
        <b>
          <i style={{ width: barWidth(row.ratio) }} />
        </b>
        <small>
          <span className="ops-st">{row.stage}</span>
          <span className="ops-dt">{row.detail}</span>
        </small>
      </span>
    </li>
  )
}

export const OpsAgentsPanel = memo(function OpsAgentsPanel({ list }: { list: ExecutorList }) {
  return (
    <article className="ops-panel">
      <div className="ops-ph">
        <h2>
          {list.total} EXECUTORS / DISPATCH<i>调度</i>
        </h2>
        <span>{list.total - list.running} 空闲</span>
      </div>
      <div className="ops-pb">
        <ul className="ops-agents" aria-label="执行者名单">
          {list.rows.map((row, i) => (
            <ExecutorItem key={i} row={row} />
          ))}
        </ul>
      </div>
      <div className="ops-pf">意图 + 最近一次运行 / 共享同一账本</div>
    </article>
  )
})
