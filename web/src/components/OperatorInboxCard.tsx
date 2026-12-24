import { useEffect, useRef, useState, type ReactNode } from 'react'
import { Activity, ArrowRight, CircleAlert, Hand, KeyRound, ShieldCheck } from 'lucide-react'

import { Button } from '@cyber/ui'
import { cn } from '@cyber/theme'
import { api } from '@/lib/api'
import { fmtAgo, fmtTime } from '@/lib/format'
import { GuardrailCard } from '@/components/GuardrailCard'
import type { OperatorInbox } from '@/lib/types'

type InboxSection = 'authorization' | 'handoff' | 'verification'

type PendingRow =
  | { section: 'authorization'; kind: 'authorization'; at: string; order: number; data: OperatorInbox['authorization'][number] }
  | { section: 'handoff'; kind: 'handoff'; at: string; order: number; data: OperatorInbox['handoff'][number] }
  | { section: 'verification'; kind: 'acceptance'; at: string; order: number; data: OperatorInbox['acceptance'][number] }
  | { section: 'verification'; kind: 'warning'; at: string; order: number; data: OperatorInbox['warnings'][number] }

const SECTION_RANK: Record<InboxSection, number> = { authorization: 0, handoff: 1, verification: 2 }
const KIND_RANK: Record<PendingRow['kind'], number> = { authorization: 0, handoff: 1, acceptance: 2, warning: 3 }

export function OperatorInboxCard({
  inbox,
  focusedRequestID,
  readStatus,
  onNavigate,
  onChanged,
  onLocateGuardrail,
  onOpenIntent,
  onOpenHandoff,
  onOpenRun,
  onOpenAuthorization,
  onOpenGoal,
}: {
  inbox: OperatorInbox
  focusedRequestID?: string | null
  readStatus?: ReactNode
  onNavigate: (view: string) => void
  onChanged: () => void
  onLocateGuardrail?: (target: { callID: string; sessionID: string }) => void
  onOpenIntent?: (intentID: string) => void
  onOpenHandoff?: (requestID: string) => void
  onOpenRun?: (runID: string) => void
  onOpenAuthorization?: (requestID: string) => void
  onOpenGoal?: (goalID: string) => void
}) {
  const [busy, setBusy] = useState('')
  const [notice, setNotice] = useState('')
  const [showAll, setShowAll] = useState(false)
  const requestRef = useRef<HTMLDivElement>(null)

  async function requestDetails(id: string) {
    setBusy(`details:${id}`)
    setNotice('')
    try {
      await api.requestOperatorDetails(id)
      setNotice('已请求指挥官补齐明细；它会在下一轮写入，不会自动执行动作。')
      onChanged()
    } catch (e) {
      setNotice(e instanceof Error ? e.message : String(e))
    } finally {
      setBusy('')
    }
  }

  async function resolve(id: string) {
    setBusy(`resolve:${id}`)
    setNotice('')
    try {
      await api.resolveOperatorRequest(id, '操作员已处理')
      setNotice('已标记处理，只更新收件箱记录；不会自动给指挥官发消息。要让指挥官知道结果，请自己发消息说明。')
      onChanged()
    } catch (e) {
      setNotice(e instanceof Error ? e.message : String(e))
    } finally {
      setBusy('')
    }
  }

  const total = inbox.summary?.total ?? inbox.total
  const actionable = total > 0
  const rows: PendingRow[] = [
    ...inbox.authorization.map((data, order): PendingRow => ({
      section: 'authorization', kind: 'authorization', at: data.created_at, order, data,
    })),
    ...inbox.handoff.map((data, order): PendingRow => ({
      section: 'handoff', kind: 'handoff', at: data.at ?? '', order, data,
    })),
    ...inbox.acceptance.map((data, order): PendingRow => ({
      section: 'verification', kind: 'acceptance', at: data.at ?? '', order, data,
    })),
    ...inbox.warnings.map((data, order): PendingRow => ({
      section: 'verification', kind: 'warning', at: data.at ?? '', order, data,
    })),
  ]
  const stamp = (at: string) => (at ? Date.parse(at) : Number.NaN)
  rows.sort((a, b) => {
    const at = stamp(a.at)
    const bt = stamp(b.at)
    const timed = Number.isFinite(at)
    const btimed = Number.isFinite(bt)
    if (timed !== btimed) return timed ? -1 : 1
    if (timed && btimed && at !== bt) return bt - at
    if (SECTION_RANK[a.section] !== SECTION_RANK[b.section]) {
      return SECTION_RANK[a.section] - SECTION_RANK[b.section]
    }
    if (KIND_RANK[a.kind] !== KIND_RANK[b.kind]) return KIND_RANK[a.kind] - KIND_RANK[b.kind]
    return a.order - b.order
  })
  const handoffs = rows.filter((row) => row.kind === 'handoff')
  const otherRows = rows.filter((row) => row.kind !== 'handoff')
  const handoffPreview = handoffs.slice(0, 2)
  const otherPreview = otherRows.slice(0, 3 - handoffPreview.length)
  const visibleHandoffs = showAll ? handoffs : handoffPreview
  const visible = showAll ? otherRows : otherPreview
  const overflow = rows.length - handoffPreview.length - otherPreview.length
  const focusPending = inbox.authorization.some((request) => request.id === focusedRequestID)
  const focusInPreview = otherPreview.some((row) => row.kind === 'authorization' && row.data.id === focusedRequestID)
  useEffect(() => {
    if (focusPending && !focusInPreview) setShowAll(true)
  }, [focusedRequestID, focusPending, focusInPreview])
  const visibleFocus = focusPending && (focusInPreview || showAll)
  useEffect(() => {
    if (visibleFocus) requestRef.current?.focus()
  }, [focusedRequestID, visibleFocus])
  if (!actionable && !inbox.guardrail) return null

  const timeChip = (at: string) => {
    if (!at) return null
    const time = fmtTime(at)
    const age = fmtAgo(at)
    return (
      <time dateTime={at} className="shrink-0 font-mono saker-nums text-[11px] text-ink-3">
        {time}
        {!time.startsWith(age) && <span className="ml-1">· {age}</span>}
      </time>
    )
  }

  function renderRow(row: (typeof otherRows)[number]) {
    if (row.kind === 'authorization') {
      const req = row.data
      const focused = req.id === focusedRequestID
      return (
        <div
          key={req.id}
          ref={focused ? requestRef : undefined}
          tabIndex={focused ? -1 : undefined}
          role={focused ? 'group' : undefined}
          aria-label={focused ? `授权请求：${req.action || req.id}` : undefined}
          data-testid={focused ? 'focused-inbox-request' : undefined}
          className={cn('rounded-lg border border-warning/20 bg-card/70 px-3 py-2', focused && 'border-warning/70 ring-1 ring-warning/35')}
        >
          <div className="flex flex-wrap items-center gap-1.5">
            <button
              type="button"
              className="saker-break text-left text-[12.5px] font-medium text-ink transition-colors hover:text-primary focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring/50"
              onClick={() => onOpenAuthorization?.(req.id)}
              disabled={!onOpenAuthorization}
              title={onOpenAuthorization ? `在授权页打开请求 ${req.id}` : undefined}
            >
              {req.action || '目标未达成，没有在办意图'}
            </button>
            {req.generic && (
              <span className="rounded border border-hairline px-1.5 py-0.5 text-[10px] text-ink-3">通用请求</span>
            )}
            {timeChip(row.at)}
          </div>
          {(req.asset || req.impact) && (
            <div className="saker-break mt-0.5 text-[11.5px] leading-relaxed text-ink-2">
              {req.asset && <span>资产：{req.asset}</span>}
              {req.asset && req.impact && <span className="px-1 text-ink-3">·</span>}
              {req.impact && <span>影响：{req.impact}</span>}
            </div>
          )}
          {req.authorization && (
            <div className="saker-break mt-0.5 text-[11.5px] leading-relaxed text-ink-2">
              需要授权：{req.authorization}
            </div>
          )}
          <div className="mt-1.5 flex flex-wrap gap-1.5">
            { }
            {req.generic && (
              <Button
                size="xs"
                variant="outline"
                disabled={busy !== '' || req.detail_requested}
                onClick={() => void requestDetails(req.id)}
              >
                {req.detail_requested ? '已请求明细' : busy === `details:${req.id}` ? '请求中…' : '让指挥官列明细'}
              </Button>
            )}
            <Button
              size="xs"
              variant="ghost"
              disabled={busy !== ''}
              title="只关闭这条收件箱记录，不会通知指挥官"
              onClick={() => void resolve(req.id)}
            >
              {busy === `resolve:${req.id}` ? '处理中…' : '标记已处理'}
            </Button>
          </div>
        </div>
      )
    }
    if (row.kind === 'acceptance') {
      const item = row.data
      return (
        <button
          key={item.goal_id}
          type="button"
          className="block w-full rounded-lg border border-hairline bg-card/60 px-3 py-1.5 text-left transition-colors hover:border-warning/30"
          onClick={() => (onOpenGoal ? onOpenGoal(item.goal_id) : onNavigate('graph'))}
          title={item.statement}
        >
          <span className="flex items-center gap-1.5">
            <span className="line-clamp-1 block min-w-0 text-[12px] font-medium text-ink">目标完成依据已变化</span>
            {timeChip(row.at)}
          </span>
          <span className="line-clamp-2 block text-[11.5px] leading-relaxed text-ink-2">{item.statement}</span>
        </button>
      )
    }
    const item = row.data
    return (
      <button
        key={item.run}
        type="button"
        className="block w-full rounded-lg border border-hairline bg-card/60 px-3 py-1.5 text-left transition-colors hover:border-warning/30"
        onClick={() => (onOpenRun ? onOpenRun(item.run) : onNavigate('runs'))}
        title={item.warnings[0]}
      >
        <span className="flex items-center gap-1.5">
          <span className="line-clamp-1 block min-w-0 text-[12px] font-medium text-ink">
            运行 {item.run} 有交接告警
          </span>
          {timeChip(row.at)}
        </span>
        <span className="line-clamp-2 block text-[11.5px] leading-relaxed text-ink-2">
          {item.warnings[0]}
        </span>
      </button>
    )
  }

  return (
    <section
      className={
        actionable
          ? 'rounded-xl border border-warning/25 bg-warning/[0.06] px-4 py-3'
          : 'rounded-xl border border-hairline bg-surface-2/30 px-4 py-3'
      }
      aria-label="待操作员处理"
      data-testid="operator-inbox"
    >
      <header className="flex flex-wrap items-center gap-2">
        <span
          className={
            actionable
              ? 'flex size-7 shrink-0 items-center justify-center rounded-md bg-warning/10 text-warning'
              : 'flex size-7 shrink-0 items-center justify-center rounded-md bg-surface-2 text-ink-3'
          }
          aria-hidden="true"
        >
          {actionable ? <CircleAlert className="h-4 w-4" /> : <ShieldCheck className="h-4 w-4" />}
        </span>
        <div className="flex min-w-0 flex-wrap items-baseline gap-x-2">
          <h2 className="text-[13px] font-semibold text-ink">{actionable ? '待你处理' : '操作员收件箱'}</h2>
          {actionable && (
            <span
              className="font-mono saker-nums text-[11px] text-ink-3"
              title={inbox.summary && !inbox.summary.countable ? '有类别没读到：这是已知的下限，不是精确总数' : undefined}
            >
              {inbox.summary && !inbox.summary.countable ? `${total}+` : total}
            </span>
          )}
          {!actionable && <span className="text-[11px] text-ink-3">当前没有需要你决定的请求</span>}
        </div>
        {readStatus}
      </header>

      <div className={cn(
        'mt-3 grid gap-3',
        handoffs.length > 0 && (otherRows.length > 0 || inbox.guardrail) &&
          '@4xl:grid-cols-[minmax(0,3fr)_minmax(0,2fr)]',
      )}>
        {visibleHandoffs.length > 0 && (
          <div className="@container/handoffs min-w-0">
            <h3 className="mb-2 flex items-center gap-1.5 text-[12px] font-semibold text-ink">
              <Hand className="size-3.5 text-warning" aria-hidden="true" />
              人工操作请求 <span className="font-mono saker-nums text-ink-3">{handoffs.length}</span>
            </h3>
            <ul className="grid gap-2 @lg/handoffs:grid-cols-[repeat(auto-fit,minmax(15rem,1fr))]">
              {visibleHandoffs.map(({ data: item, at }) => (
                <li key={item.request.id} className="flex min-w-0 flex-col gap-2 rounded-lg border border-warning/25 border-l-2 border-l-warning bg-card px-3 py-2.5">
                  <div className="flex flex-wrap items-baseline justify-between gap-x-3 gap-y-0.5">
                    <p className="saker-break min-w-0 text-[11px] text-ink-3">{item.title}</p>
                    {timeChip(at)}
                  </div>
                  <p className="saker-break line-clamp-3 whitespace-pre-line text-[13px] font-medium leading-relaxed text-ink">
                    {item.request.request}
                  </p>
                  <div className="mt-auto flex flex-wrap items-center gap-1.5 pt-0.5">
                    <Button
                      type="button"
                      size="sm"
                      variant="soft"
                      onClick={() => (onOpenHandoff ? onOpenHandoff(item.request.id) : onNavigate('access'))}
                      aria-label={`处理请求：${item.title}`}
                    >
                      处理请求 <ArrowRight className="size-3.5" aria-hidden="true" />
                    </Button>
                    {onOpenIntent && (
                      <Button type="button" size="sm" variant="ghost" onClick={() => onOpenIntent(item.intent_id)}>
                        查看意图
                      </Button>
                    )}
                  </div>
                </li>
              ))}
            </ul>
          </div>
        )}

        {(inbox.guardrail || visible.length > 0) && (
          <div className="min-w-0 space-y-2">
            {inbox.guardrail && (
              <div className="rounded-lg border border-hairline bg-card/60 px-3 py-2">
                <GuardrailCard summary={inbox.guardrail} onChanged={onChanged} onLocateCall={onLocateGuardrail} />
              </div>
            )}
            {visible.map((row, index) => {
              const heading = index === 0 || visible[index - 1].section !== row.section
              const id = row.kind === 'authorization' ? row.data.id : row.kind === 'acceptance' ? row.data.goal_id : row.data.run
              return (
                <div key={`${row.kind}:${id}`} className="space-y-1.5">
                  {heading && (
                    <div className="flex items-center gap-1.5 text-[12px] font-medium text-ink">
                      {row.section === 'authorization' ? (
                        <>
                          <KeyRound className="h-3.5 w-3.5 text-warning" /> 需要你授权
                        </>
                      ) : (
                        <>
                          <Activity className="h-3.5 w-3.5 text-warning" /> 需要你验收 / 证据告警
                        </>
                      )}
                    </div>
                  )}
                  {renderRow(row)}
                </div>
              )
            })}
          </div>
        )}
      </div>

      {overflow > 0 && (
        <div className="mt-2.5">
          <Button size="xs" variant="outline" aria-expanded={showAll} onClick={() => setShowAll((open) => !open)}>
            {showAll ? '收起' : `展开其余 ${overflow} 条待办`}
          </Button>
        </div>
      )}

      {notice && (
        <div className="mt-2 text-[11px] leading-relaxed text-ink-3" role="status">
          {notice}
        </div>
      )}
    </section>
  )
}
