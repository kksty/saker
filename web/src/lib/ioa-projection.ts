import type { IOAProjectedMessage, IOAProjectedParticipant } from './types'
import { parseRecordText, senderProvenance } from './ioa.ts'

export type ProjectedParticipantKind = 'commander' | 'intent' | 'unknown'

export type ProjectionStatus = 'saved' | 'delivered' | 'undelivered'

export function projectionStatusLabel(status: string): string {
  switch (status) {
    case 'saved':
      return 'IOA 已保存'
    case 'delivered':
      return '已匹配活跃会话'
    case 'undelivered':
      return '未送达'
    default:
      return status || '—'
  }
}

export function projectionStatusHint(status: string): string {
  switch (status) {
    case 'saved':
      return 'IOA 已保存这条消息。收件人当时的运行和输入记录见投递核对。'
    case 'delivered':
      return '原始地址匹配发送时的活跃会话。仅凭地址和时间无法确认收件箱接收或模型阅读。'
    case 'undelivered':
      return '收件地址在本实例任何项目里都解析不出参与者，没有进入任何收件箱'
    default:
      return 'IOA 记录的投递状态'
  }
}

export const PROJECTION_REPLIED_LABEL = '已回复'
export const PROJECTION_REPLIED_HINT = '原收件人后来向原发件人发回了引用这条消息的记录。转发和其他人的引用不计入。'

export function isProjectionCheckpoint(message: Pick<IOAProjectedMessage, 'content_type'>): boolean {
  return (message.content_type ?? '').trim().toLowerCase() === 'checkpoint'
}

export function projectionContentType(message: Pick<IOAProjectedMessage, 'content_type'>): string {
  return (message.content_type ?? '').trim().toLowerCase()
}

export function projectionBody(
  message: Pick<IOAProjectedMessage, 'text' | 'content_type'>,
  text: string = message.text ?? '',
): string {
  if (text.trim() !== '') return text
  return isProjectionCheckpoint(message) ? '检查点记录（IOA 没有正文）' : '（无正文）'
}

export function projectionReplyTo(message: Pick<IOAProjectedMessage, 'in_reply_to' | 'refs_messages'>): string {
  const direct = (message.in_reply_to ?? '').trim()
  if (direct) return direct
  for (const id of message.refs_messages ?? []) {
    const trimmed = id.trim()
    if (trimmed) return trimmed
  }
  return ''
}

export function projectionRefCount(message: Pick<IOAProjectedMessage, 'refs_messages'>): number {
  return (message.refs_messages ?? []).filter((id) => id.trim() !== '').length
}

export interface ProjectedEndpoint {
  id: string
  label: string
  kind: ProjectedParticipantKind
  hint: string
}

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
  key: string
  message: IOAProjectedMessage
  from: ProjectedEndpoint
  sender: ReturnType<typeof senderProvenance>
  to: ProjectedEndpoint
  body: string
  attachedText?: string
  checkpoint: boolean
  contentType: string
  status: string
  statusLabel: string
  statusHint: string
  replied: boolean
  replyTo: string
  refCount: number
}

export function projectedMessageKey(message: IOAProjectedMessage, order: number): string {
  return message.ioa_message_id?.trim() || message.event_id?.trim() || `projection-row-${order}`
}

const legacyFactSeparator = '\n\n引用事实（消息附带；按 ID 读取，不改变任务书，不是新的事实声明）：\n'

function messageParts(message: IOAProjectedMessage, body: string) {
  if (message.kind !== 'say' || !message.fact_refs?.length) return { body }
  const at = body.lastIndexOf(legacyFactSeparator)
  if (at < 0) return { body }
  const attachedText = body.slice(at + legacyFactSeparator.length)
  const first = message.fact_refs[0]
  if (!attachedText.startsWith(`### ${first} · `) && !attachedText.startsWith(`- ${first}：`) &&
      attachedText.trim() !== '（其余引用按 fact id 查询）') return { body }
  return { body: body.slice(0, at), attachedText }
}

export function projectedMessageView(
  message: IOAProjectedMessage,
  participants: Record<string, IOAProjectedParticipant>,
  order: number,
): ProjectedMessageView {
  const contentType = projectionContentType(message)
  const { header, body: text } = parseRecordText(message.text ?? '')
  const fromID = (message.from ?? '').trim() || header?.from || ''
  const from = projectedEndpoint(fromID, participants, message.from_title)
  const toID = (message.to ?? '').trim() || (message.to_address ?? '').trim()
  return {
    key: projectedMessageKey(message, order),
    message,
    from,
    sender: senderProvenance(message.sender_node, from.id ? from.label : undefined),
    to: projectedEndpoint(toID, participants, message.to_title),
    ...messageParts(message, projectionBody(message, header ? text : (message.text ?? ''))),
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

export function sortProjectedMessages(messages: readonly IOAProjectedMessage[]): IOAProjectedMessage[] {
  return messages
    .map((message, index) => ({ message, index, at: createdAtMs(message.created_at) }))
    .sort((a, b) => {
      if (a.at !== undefined && b.at !== undefined && a.at !== b.at) return a.at - b.at
      return a.index - b.index
    })
    .map((row) => row.message)
}

export function projectedMessageViews(
  messages: readonly IOAProjectedMessage[],
  participants: Record<string, IOAProjectedParticipant> = {},
): ProjectedMessageView[] {
  return sortProjectedMessages(messages).map((message, order) => projectedMessageView(message, participants, order))
}

