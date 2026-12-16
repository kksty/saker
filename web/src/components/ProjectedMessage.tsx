import { memo } from 'react'
import { ChevronRight, Server } from 'lucide-react'
import { Badge } from '@cyber/ui'
import { cn } from '@cyber/theme'
import { SenderAvatar } from '@/components/SenderAvatar'
import { useRevealedBody } from '@/lib/conversation-reveal'
import { deepEqual } from '@/lib/equal'
import { fmtTime } from '@/lib/format'
import { messageKindLabel, type ParticipantRole } from '@/lib/ioa'
import { PROJECTION_REPLIED_LABEL, type ProjectedMessageView } from '@/lib/ioa-projection'
import { messageDeliveryView } from '@/lib/message-delivery'

/** The status the hub can prove for one IOA projection row. */
function statusVariant(status: string): 'info' | 'muted' | 'warning' {
  if (status === 'delivered') return 'info'
  if (status === 'saved') return 'muted'
  return 'warning'
}

/** The input-record cross-check is evidence, not a receipt: never green. */
function inputCheckVariant(status: string): 'info' | 'muted' | 'warning' {
  if (status === 'entered_input') return 'info'
  if (status === 'addressed_not_shown') return 'muted'
  return 'warning'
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

/**
 * One IOA-projected message in the conversation.
 *
 * IOA is the message store: the projection owns the body, the sender and
 * recipient, the delivery position (`saved` / `delivered`), the reply edge and
 * the checkpoint marker. There is no ledger row behind this view, so there is no
 * second status or receipt to reconcile.
 */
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
  // Read-only delivery columns: raw address, resolved recipient, the run live at
  // send, the first later run and the input-record cross-check. The hub computes
  // them from records and run journals; this component only lays them out.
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
            <Badge size="sm" variant="success" title="后来有消息通过 IOA refs.messages 指向这条">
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
              回复 <span className="font-mono">{view.replyTo}</span>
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
              <dt className="text-ink-3/80">发送时的运行</dt>
              <dd className="min-w-0 break-all">{delivery.sendRunText}</dd>
              <dt className="text-ink-3/80">下一次运行</dt>
              <dd className="min-w-0 break-all">{delivery.nextRunText}</dd>
              <dt className="text-ink-3/80">输入记录</dt>
              <dd className="min-w-0 break-all">
                {delivery.inputStatusLabel || '未做输入记录核对'}
                {delivery.inputRun ? `（运行 ${delivery.inputRun}）` : ''}
              </dd>
            </dl>
            <p className="mt-1 text-ink-3">{delivery.inputProgress}</p>
            {delivery.inputDetail && <p className="mt-0.5 text-ink-3">{delivery.inputDetail}</p>}
            <p className="mt-0.5 text-[10.5px] text-ink-3/80">
              输入记录核对只读运行日志；已进入运行输入不等于模型已读，也不构成已读回执。
            </p>
          </details>
          {facts.length > 0 && (
            <span className="flex flex-wrap items-center gap-1" title={facts.join('\n')}>
              引用事实
              {facts.map((fact) => (
                <Badge key={fact} size="sm" variant="outline" className="font-mono">{fact}</Badge>
              ))}
            </span>
          )}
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
