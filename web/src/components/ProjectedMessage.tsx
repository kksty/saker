import { memo, useEffect, useMemo, useState } from 'react'
import { ChevronRight, Paperclip, Server } from 'lucide-react'
import { Badge } from '@cyber/ui'
import { cn } from '@cyber/theme'
import { api } from '@/lib/api'
import { useLoad } from '@/lib/hooks'
import { FactClaimProvenance, FactPremises } from '@/components/FactClaimDetail'
import { SenderAvatar } from '@/components/SenderAvatar'
import { useRevealedBody } from '@/lib/conversation-reveal'
import { deepEqual } from '@/lib/equal'
import { fmtDuration, fmtTime, statusLabel } from '@/lib/format'
import { messageKindLabel, type ParticipantRole } from '@/lib/ioa'
import { PROJECTION_REPLIED_HINT, PROJECTION_REPLIED_LABEL, type ProjectedMessageView } from '@/lib/ioa-projection'
import { messageDeliveryView } from '@/lib/message-delivery'
import type { Fact } from '@/lib/types'

function usePremiseFacts(fact?: Fact): Fact[] | undefined {
  const ids = useMemo(() => {
    const list = fact?.premises
    if (!Array.isArray(list) || list.length === 0) return []
    const seen = new Set<string>()
    const out: string[] = []
    for (const row of list) {
      const id = row?.fact_id?.trim()
      if (!id || seen.has(id)) continue
      seen.add(id)
      out.push(id)
    }
    return out
  }, [fact?.premises])
  const [facts, setFacts] = useState<Fact[]>()
  useEffect(() => {
    let alive = true
    if (ids.length === 0) {
      setFacts(undefined)
      return
    }
    setFacts(undefined)
    Promise.all(ids.map(id => api.fact(id).then(data => data.fact).catch(() => undefined)))
      .then(rows => { if (alive) setFacts(rows.filter((row): row is Fact => Boolean(row))) })
    return () => { alive = false }
  }, [ids])
  return facts
}

function statusVariant(status: string): 'info' | 'muted' | 'warning' {
  if (status === 'delivered') return 'info'
  if (status === 'saved') return 'muted'
  return 'warning'
}

function inputCheckVariant(status: string): 'info' | 'muted' | 'warning' {
  if (status === 'entered_input') return 'info'
  if (status === 'addressed_not_shown') return 'muted'
  return 'warning'
}

function evidenceTime(created: string, at: string): string {
  const delta = Date.parse(at) - Date.parse(created)
  if (!Number.isFinite(delta)) return fmtTime(at)
  if (delta < 0) return `${fmtTime(at)}（早于消息创建，需核对时钟）`
  const elapsed = delta < 1000 ? `${delta}ms` : fmtDuration(created, at)
  return `${fmtTime(at)}（距创建 ${elapsed}）`
}

function NodeAvatar() {
  return (
    <span
      aria-hidden="true"
      className="mt-0.5 flex h-6 w-6 shrink-0 items-center justify-center rounded-full border border-hairline bg-surface-2 text-ink-3"
    >
      <Server className="h-3.5 w-3.5" />
    </span>
  )
}

export const ProjectedMessage = memo(function ProjectedMessage({
  view,
  revealAt,
}: {
  view: ProjectedMessageView
  revealAt?: number
}) {
  const mechanical = view.from.id === 'ledger'
  const role: ParticipantRole | undefined = view.from.id === 'operator' ? 'operator'
    : view.from.kind === 'commander' ? 'commander'
    : view.from.kind === 'intent' || view.from.id.startsWith('pt_') ? 'executor'
    : undefined
  const outgoing = role === 'operator'
  const sender = mechanical ? '机械通知' : view.from.label
  const recipient = view.to.label
  const created = (view.message.created_at ?? '').trim()
  const kind = (view.message.kind ?? '').trim()
  const kindLabel = kind === 'fact_notice' ? '共享发现' : kind ? messageKindLabel(kind) : ''
  const facts = view.message.fact_refs ?? []
  const delivery = messageDeliveryView(view.message)
  return (
    <article
      data-projected-message="true"
      data-message-id={view.message.event_id}
      data-ioa-message-id={view.message.ioa_message_id || undefined}
      className={cn('flex items-start gap-2 py-2 sm:gap-3', outgoing && 'flex-row-reverse')}
    >
      {role ? <SenderAvatar role={role} className="mt-0.5" /> : <NodeAvatar />}
      <div className={cn('flex min-w-0 max-w-[90%] flex-col sm:max-w-[85%]', outgoing ? 'items-end' : 'items-start')}>
        <div className={cn('mb-1 flex w-full flex-wrap items-center gap-x-1.5 gap-y-0.5 text-[10.5px] leading-4 text-ink-3', outgoing && 'justify-end')}>
          <span className="min-w-0 max-w-[14rem] truncate font-medium text-ink-2 xl:max-w-[28rem]" title={view.from.hint}>{sender}</span>
          <span aria-hidden="true" className="shrink-0 text-ink-3/60">→</span>
          <span className="min-w-0 max-w-[10rem] truncate text-ink-2 xl:max-w-[24rem]" title={view.to.hint}>{recipient}</span>
          {kindLabel && (
            <span className="shrink-0 rounded border border-hairline px-1 text-[10px] leading-4" title={`消息语义：kind=${kind}`}>
              {kindLabel}
            </span>
          )}
          {view.checkpoint && (
            <Badge size="sm" variant="outline" title="IOA content_type=checkpoint：记录协议步骤，不是对话">
              检查点
            </Badge>
          )}
          {view.replied && (
            <Badge size="sm" variant="success" title={PROJECTION_REPLIED_HINT}>
              {PROJECTION_REPLIED_LABEL}
            </Badge>
          )}
          {delivery.inputStatusLabel && (
            <Badge
              size="sm"
              variant={inputCheckVariant(delivery.inputStatus)}
              title={delivery.inputDetail || delivery.inputProgress}
            >
              {delivery.inputStatusLabel}
            </Badge>
          )}
          {delivery.hostReceiptLabel && (
            <Badge
              size="sm"
              variant={delivery.hostReceiptStatus === 'received' ? 'success' : 'muted'}
              title={delivery.hostReceiptDetail}
            >
              {delivery.hostReceiptLabel}
            </Badge>
          )}
          <span className="ml-auto flex shrink-0 items-center gap-1.5">
            <time dateTime={created || undefined} className="font-mono saker-nums" title={created || undefined}>{created ? fmtTime(created).slice(6) : '—'}</time>
            <Badge size="sm" variant={statusVariant(view.status)} title={view.statusHint}>
              {view.statusLabel}
            </Badge>
          </span>
        </div>
        {view.replyTo && (
          <div className="saker-break mb-1 flex flex-wrap items-center gap-x-2 gap-y-0.5 text-[11px] leading-4 text-ink-3">
            <span title="这条消息引用（回复）的 IOA 消息 id">
              引用 <span className="font-mono">{view.replyTo}</span>
            </span>
            {view.refCount > 1 && <span>引用 {view.refCount} 条</span>}
          </div>
        )}
        <MessageBody
          body={view.body}
          revealAt={revealAt}
          className={cn(
            'saker-break min-w-0 max-w-full whitespace-pre-wrap break-words px-3 py-2 text-[12.5px] leading-relaxed',
            view.checkpoint
              ? 'rounded-lg border border-dashed border-hairline bg-surface-2/40 font-mono text-[11.5px] text-ink-2'
              : outgoing
                ? 'rounded-2xl rounded-tr-md border border-primary/25 bg-primary/[0.13] text-ink'
                : 'rounded-2xl rounded-tl-md border border-hairline bg-card text-ink',
          )}
        />
        {facts.length > 0 && <FactAttachments ids={facts} attachedText={view.attachedText} />}
        <div className={cn('mt-1 flex flex-wrap items-start gap-x-2 gap-y-0.5 text-[11px] leading-4 text-ink-3', outgoing && 'justify-end')}>
          <details className="group min-w-0">
            <summary className="flex w-fit cursor-pointer list-none items-center gap-1 rounded py-0.5 hover:text-ink focus-visible:outline-2 focus-visible:outline-ring">
              <ChevronRight className="size-3 group-open:rotate-90" aria-hidden="true" />
              记录详情
            </summary>
            <div className="saker-break flex flex-wrap gap-x-2 py-1 font-mono">
              <span title="IOA 传输层消息 id">IOA {view.key}</span>
              {view.sender.node && <span>发送节点 {view.sender.node}</span>}
              {view.message.event_id && <span title="回复与去重引用此事件 ID">事件 {view.message.event_id}</span>}
            </div>
          </details>
          <details data-message-delivery className="group min-w-0">
            <summary className="flex w-fit cursor-pointer list-none items-center gap-1 rounded py-0.5 hover:text-ink focus-visible:outline-2 focus-visible:outline-ring">
              <ChevronRight className="size-3 group-open:rotate-90" aria-hidden="true" />
              投递核对
            </summary>
            <dl className="saker-break mt-1 grid max-w-xl grid-cols-[5.5rem_minmax(0,1fr)] gap-x-2 gap-y-0.5 font-mono">
              <dt className="text-ink-3/80">原始地址</dt>
              <dd className="min-w-0 break-all">
                {delivery.rawAddress
                  ? `${delivery.rawAddress}${delivery.targetTaskID ? `（task_id ${delivery.targetTaskID}）` : ''}`
                  : '未知（记录没有地址字段）'}
              </dd>
              <dt className="text-ink-3/80">实际收件人</dt>
              <dd className="min-w-0 break-all" title={view.to.hint}>
                {view.to.label}
                {(view.message.to ?? '').trim()
                  ? `（${view.to.id}）`
                  : delivery.rawAddress
                    ? '（原始地址未解析到参与者）'
                    : '（记录没有收件地址字段）'}
              </dd>
              {view.message.recipient_status && <>
                <dt className="text-ink-3/80">当前意图状态</dt>
                <dd>{statusLabel(view.message.recipient_status)}</dd>
              </>}
              <dt className="text-ink-3/80">消息创建</dt>
              <dd title={created}>{fmtTime(created)}</dd>
              <dt className="text-ink-3/80">本机观察</dt>
              <dd title={delivery.observedAt}>{evidenceTime(created, delivery.observedAt)}</dd>
              <dt className="text-ink-3/80">发送时的运行</dt>
              <dd className="min-w-0 break-all">{delivery.recipientRuns}</dd>
              <dt className="text-ink-3/80">地址匹配</dt>
              <dd className="min-w-0 break-all">{delivery.sendRunText}</dd>
              <dt className="text-ink-3/80">下一次运行</dt>
              <dd className="min-w-0 break-all">{delivery.nextRunText}</dd>
              <dt className="text-ink-3/80">输入记录</dt>
              <dd className="min-w-0 break-all">
                {delivery.inputStatusLabel || '未做输入记录核对'}
                {delivery.inputRun ? `（运行 ${delivery.inputRun}）` : ''}
              </dd>
              {delivery.inputAt && <>
                <dt className="text-ink-3/80">输入记录时间</dt>
                <dd title={delivery.inputAt}>{evidenceTime(created, delivery.inputAt)}</dd>
              </>}
              {delivery.hostReceiptLabel && <>
                <dt className="text-ink-3/80">宿主消息事件</dt>
                <dd className="min-w-0 break-all">
                  {delivery.hostReceiptLabel}
                  {delivery.hostReceiptRun ? `（运行 ${delivery.hostReceiptRun}）` : ''}
                </dd>
              </>}
              {delivery.hostReceiptAt && <>
                <dt className="text-ink-3/80">宿主事件时间</dt>
                <dd title={delivery.hostReceiptAt}>{evidenceTime(created, delivery.hostReceiptAt)}</dd>
              </>}
              {outgoing && view.to.kind === 'commander' && <>
                <dt className="text-ink-3/80">答复核对</dt>
                <dd>{view.replied ? '已找到指挥官回复操作员的引用' : '未找到指挥官直接回复这条消息的引用'}</dd>
              </>}
            </dl>
            {delivery.inputProgress && <p className="mt-1 text-ink-3">{delivery.inputProgress}</p>}
            {delivery.inputDetail && <p className="mt-0.5 text-ink-3">{delivery.inputDetail}</p>}
            {delivery.hostReceiptDetail && <p className="mt-0.5 text-ink-3">{delivery.hostReceiptDetail}</p>}
            <p className="mt-0.5 text-[10.5px] text-ink-3/80">
              本机观察时间来自 IOA 观察器。输入记录时间来自运行日志。宿主消息事件只表示 harness 把该消息加入会话记录，三者均无法证明模型已读、理解或采用。
            </p>
          </details>
        </div>
      </div>
    </article>
  )
}, (previous, next) => previous.revealAt === next.revealAt && deepEqual(previous.view, next.view))

function MessageBody({ body, revealAt, className }: { body: string; revealAt?: number; className: string }) {
  const text = useRevealedBody(body, revealAt)
  return (
    <div data-message-body className={className}>
      {text === body ? body : (
        <>
          <span aria-hidden="true">
            {text}<span className="ml-0.5 inline-block h-[1em] w-0.5 translate-y-0.5 bg-primary" />
          </span>
          <span className="sr-only select-none">{body}</span>
        </>
      )}
    </div>
  )
}

export function FactAttachments({ ids, attachedText }: { ids: string[]; attachedText?: string }) {
  const [open, setOpen] = useState<string | null>(null)
  return (
    <div className="mt-1.5 min-w-0 max-w-full space-y-1 text-xs">
      <div className="flex flex-wrap items-center gap-1 text-ink-2">
        <Paperclip className="size-3.5" aria-hidden="true" />
        引用事实
        {[...new Set(ids)].map(id => (
          <button key={id} type="button" aria-expanded={open === id}
            className="saker-break rounded-md border border-hairline bg-card px-2 py-1 font-mono hover:bg-surface-2 aria-expanded:border-primary aria-expanded:text-primary"
            onClick={() => setOpen(open === id ? null : id)}>
            {id}
          </button>
        ))}
      </div>
      {open && ids.includes(open) && <AttachedFact key={open} id={open} />}
      {attachedText && (
        <details className="saker-break text-ink-2">
          <summary className="cursor-pointer py-1">发送时附带的原文</summary>
          <div className="saker-scroll max-h-80 overflow-auto whitespace-pre-wrap">{attachedText}</div>
        </details>
      )}
    </div>
  )
}

function AttachedFact({ id }: { id: string }) {
  const { data, error, reload } = useLoad(() => api.fact(id), [id])
  const premiseFacts = usePremiseFacts(data?.fact)
  if (error) return <div role="alert" className="saker-break text-warning">读取失败　{error} <button type="button" className="underline" onClick={reload}>重试</button></div>
  if (!data) return <div role="status">正在读取事实…</div>
  const { fact } = data
  return (
    <section className="saker-break saker-scroll max-h-[50dvh] max-w-xl space-y-2 overflow-auto rounded-lg border border-hairline bg-card p-3 leading-relaxed">
      <div className="text-ink-3">账本当前版本 · {fact.kind} {fact.claim_version != null && `· 断言 v${fact.claim_version}`}</div>
      <strong className="block text-ink">{fact.title}</strong>
      {fact.withdrawn && <div className="text-warning">已撤回　{fact.retraction_reason}</div>}
      {fact.entity_ref && <div className="font-mono">{fact.entity_ref}</div>}
      {fact.withheld && <div className="text-warning">正文未展示　{fact.withheld.reason} {fact.withheld.note}</div>}
      {fact.summary_truncated && <div className="text-warning">本次读取只返回了部分摘要</div>}
      {fact.summary && <div className="whitespace-pre-wrap">{fact.summary}</div>}
      {fact.doc && fact.doc !== fact.summary && <div className="whitespace-pre-wrap">{fact.doc}</div>}
      <FactPremises fact={fact} currentFacts={premiseFacts} />
      <FactClaimProvenance fact={fact} />
    </section>
  )
}
