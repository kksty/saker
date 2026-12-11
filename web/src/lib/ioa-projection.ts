// The project-scoped IOA message view.
//
// IOA owns the transport record: the message id, the raw content, the reply
// edge (`refs.messages`) and whether the target session was live when the record
// was created. The hub projects those records onto the project's participants
// (`cmd/saker/ioa_projection.go`); this module is the pure part of the console
// view: status and participant labels, the reply edge, checkpoints, and the
// sort/filter/page window. It never invents a participant — an address outside
// the projection keeps its raw id.

import type { IOAProjectedMessage, IOAProjectedParticipant } from './types'
import { parseRecordText, senderProvenance } from './ioa.ts'

/** One side of a projected message, already resolved to something readable. */
export type ProjectedParticipantKind = 'commander' | 'intent' | 'unknown'

/** The delivery position the hub can prove for one projected message. */
export type ProjectionStatus = 'saved' | 'delivered' | 'undelivered'

export function projectionStatusLabel(status: string): string {
  switch (status) {
    case 'saved':
      return 'IOA 已保存'
    case 'delivered':
      return '收件箱已接收'
    case 'undelivered':
      return '未送达'
    default:
      return status || '—'
  }
}

/** One line of operator explanation for the status chip. */
export function projectionStatusHint(status: string): string {
  switch (status) {
    case 'saved':
      return '记录已在 IOA；创建时目标会话不在运行，下一次运行才开始读'
    case 'delivered':
      return '创建时目标会话在活跃运行中，harness 已把它交给该会话的收件箱'
    case 'undelivered':
      return '收件地址在本实例任何项目里都解析不出参与者，没有进入任何收件箱'
    default:
      return 'IOA 记录的投递状态'
  }
}

/** A reply never changes the original record: `replied` is its own marker. */
export const PROJECTION_REPLIED_LABEL = '已回复'

/** True for a protocol step recorded in IOA, not a chat turn. */
export function isProjectionCheckpoint(message: Pick<IOAProjectedMessage, 'content_type'>): boolean {
  return (message.content_type ?? '').trim().toLowerCase() === 'checkpoint'
}

/** `content_type` normalised for comparison; empty for an ordinary message. */
export function projectionContentType(message: Pick<IOAProjectedMessage, 'content_type'>): string {
  return (message.content_type ?? '').trim().toLowerCase()
}

/**
 * The body the console shows. IOA text stays verbatim; a record without text
 * states so instead of rendering an empty row, and a checkpoint without text is
 * named as a checkpoint rather than "no content". `text` lets a caller pass the
 * body already split off its addressing header (see {@link projectedMessageView}).
 */
export function projectionBody(
  message: Pick<IOAProjectedMessage, 'text' | 'content_type'>,
  text: string = message.text ?? '',
): string {
  if (text.trim() !== '') return text
  return isProjectionCheckpoint(message) ? '检查点记录（IOA 没有正文）' : '（无正文）'
}

/** The message this record answers, when IOA carries the edge. */
export function projectionReplyTo(message: Pick<IOAProjectedMessage, 'in_reply_to' | 'refs_messages'>): string {
  const direct = (message.in_reply_to ?? '').trim()
  if (direct) return direct
  for (const id of message.refs_messages ?? []) {
    const trimmed = id.trim()
    if (trimmed) return trimmed
  }
  return ''
}

/** How many messages the record cites; 0 when it has no reply edge. */
export function projectionRefCount(message: Pick<IOAProjectedMessage, 'refs_messages'>): number {
  return (message.refs_messages ?? []).filter((id) => id.trim() !== '').length
}

export interface ProjectedEndpoint {
  /** The projection's participant id, or the raw IOA address when unresolved. */
  id: string
  /** Human-facing name; a raw id is never replaced by a guess. */
  label: string
  kind: ProjectedParticipantKind
  /** Tooltip: what this address is and how it was resolved. */
  hint: string
}

/**
 * Resolve one side of a projected message. The participant map is the only
 * source of a project identity; an id outside it keeps its raw value. The
 * fallback title is the hub's own projection title, used only when the map did
 * not carry the participant (a stale `participants` snapshot).
 */
export function projectedEndpoint(
  id: string | undefined,
  participants: Record<string, IOAProjectedParticipant> = {},
  fallbackTitle = '',
): ProjectedEndpoint {
  const value = (id ?? '').trim()
  if (!value) {
    return { id: '', label: '未标注', kind: 'unknown', hint: 'IOA 记录没有这一端的项目参与者' }
  }
  const person = participants[value]
  if (person) {
    if (person.kind === 'commander') {
      return { id: value, label: '指挥官', kind: 'commander', hint: `指挥官（${value}）` }
    }
    const intentID = (person.intent_id ?? '').trim()
    const title = (person.title ?? '').trim() || value
    return {
      id: value,
      label: title,
      kind: 'intent',
      hint: intentID ? `意图 ${intentID}（参与者 ${value}）` : `意图参与者 ${value}（投影没有意图 id）`,
    }
  }
  // Protocol address constants: the id states the role itself, nothing is guessed.
  if (value === 'commander') {
    return { id: value, label: '指挥官', kind: 'commander', hint: '参与者 commander' }
  }
  if (value === 'operator') {
    return { id: value, label: '操作员', kind: 'unknown', hint: '操作员（控制台人工输入）' }
  }
  const title = fallbackTitle.trim()
  return {
    id: value,
    label: title || value,
    kind: 'unknown',
    hint: title
      ? `参与者 ${value}（IOA 投影标题：${title}；不在当前参与者列表）`
      : `地址 ${value} 不在本项目的参与者投影里，按 IOA 原始 id 显示`,
  }
}

export interface ProjectedMessageView {
  /** Stable render key: the IOA message id, else the application event id. */
  key: string
  message: IOAProjectedMessage
  from: ProjectedEndpoint
  sender: ReturnType<typeof senderProvenance>
  to: ProjectedEndpoint
  /** Body to render; a stated placeholder when IOA carries no text. */
  body: string
  checkpoint: boolean
  /** Normalised `content_type`; empty for an ordinary conversation message. */
  contentType: string
  status: string
  statusLabel: string
  statusHint: string
  replied: boolean
  /** The id this message answers; empty when it has no reply edge. */
  replyTo: string
  refCount: number
}

/** Stable fallback key for a message the projection did not give an id. */
export function projectedMessageKey(message: IOAProjectedMessage, order: number): string {
  return message.ioa_message_id?.trim() || message.event_id?.trim() || `projection-row-${order}`
}

export function projectedMessageView(
  message: IOAProjectedMessage,
  participants: Record<string, IOAProjectedParticipant>,
  order: number,
): ProjectedMessageView {
  const contentType = projectionContentType(message)
  // A message the control plane injected carries its addressing prelude
  // (`[消息] from=…` / `[collab] …`) in the IOA text. It is addressing metadata,
  // not prose, so the body starts after the header — and the header's `from=`
  // names the sender when the projection had no participant for the source
  // session (console deliveries have no source session at all).
  const { header, body: text } = parseRecordText(message.text ?? '')
  const fromID = (message.from ?? '').trim() || header?.from || ''
  const from = projectedEndpoint(fromID, participants, message.from_title)
  // An unresolved target shows the raw IOA address instead of an unlabelled
  // blank. The projection sets `to_address` exactly for such rows (a resolved
  // target never carries one), so the raw address is never shown over a
  // participant name.
  const toID = (message.to ?? '').trim() || (message.to_address ?? '').trim()
  return {
    key: projectedMessageKey(message, order),
    message,
    from,
    sender: senderProvenance(message.sender_node, from.id ? from.label : undefined),
    to: projectedEndpoint(toID, participants, message.to_title),
    body: projectionBody(message, header ? text : (message.text ?? '')),
    checkpoint: contentType === 'checkpoint',
    contentType,
    status: message.status,
    statusLabel: projectionStatusLabel(message.status),
    statusHint: projectionStatusHint(message.status),
    replied: Boolean(message.replied),
    replyTo: projectionReplyTo(message) || header?.inReplyTo || '',
    refCount: projectionRefCount(message),
  }
}

function createdAtMs(value?: string): number | undefined {
  const raw = (value ?? '').trim()
  if (!raw) return undefined
  const ms = Date.parse(raw)
  return Number.isFinite(ms) ? ms : undefined
}

/**
 * Oldest first, like the chat. A row without a parseable `created_at` keeps its
 * place in the observed array; the sort is stable, so equal timestamps also
 * keep the order IOA reported.
 */
export function sortProjectedMessages(messages: readonly IOAProjectedMessage[]): IOAProjectedMessage[] {
  return messages
    .map((message, index) => ({ message, index, at: createdAtMs(message.created_at) }))
    .sort((a, b) => {
      if (a.at !== undefined && b.at !== undefined && a.at !== b.at) return a.at - b.at
      return a.index - b.index
    })
    .map((row) => row.message)
}

/** Build the display rows, oldest first. The sort runs before the map so the
 *  fallback key stays stable across polls. */
export function projectedMessageViews(
  messages: readonly IOAProjectedMessage[],
  participants: Record<string, IOAProjectedParticipant> = {},
): ProjectedMessageView[] {
  return sortProjectedMessages(messages).map((message, order) => projectedMessageView(message, participants, order))
}

