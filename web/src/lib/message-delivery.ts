import type { IOAProjectedMessage, MessageInputCheck, Participant } from './types'

export function deliveryLabel(status?: string): string {
  switch (status) {
    case 'accepted': return 'IOA 已接受'
    case 'queued': return '已排队'
    case 'sending': return '投递中'
    case 'confirmed': return '已确认'
    case 'unknown':
    case undefined:
    case '': return '投递结果未知'
    default: return status
  }
}

export type InputCheckStatus =
  | 'entered_input'
  | 'addressed_not_shown'
  | 'input_missing'
  | 'input_record_missing'
  | 'attribution_unknown'
  | 'insufficient'

function settledLabel(status?: string): string {
  if (status === 'parked') return '已停放'
  if (status === 'done') return '已完成'
  return ''
}

export function contactHint(person: Pick<Participant, 'contactable' | 'status'>): string {
  if (person.contactable) return '可联系'
  const settled = settledLabel(person.status)
  return settled ? `意图${settled}，消息不会自动重开意图` : '当前不可联系'
}

const INPUT_CHECK_LABELS: Record<string, string> = {
  entered_input: '已进入运行输入',
  addressed_not_shown: '已定址，尚未展示',
  input_missing: '有后续运行，未找到对应记录',
  input_record_missing: '输入记录缺失',
  attribution_unknown: '归属不明',
  insufficient: '记录不足',
}

export function inputCheckLabel(status?: string): string {
  const key = (status ?? '').trim()
  if (!key) return ''
  return INPUT_CHECK_LABELS[key] ?? `未识别的核对状态（${key}）`
}

const HOST_RECEIPT_LABELS: Record<string, string> = {
  received: '宿主已载入（消息事件）',
  not_found: '尚未观察到宿主消息事件',
  not_checked: '宿主消息事件未核对',
}

export function hostReceiptLabel(status?: string): string {
  const key = (status ?? '').trim()
  if (!key) return ''
  return HOST_RECEIPT_LABELS[key] ?? `未识别的宿主消息事件状态（${key}）`
}

export function inputCheckProgress(check?: MessageInputCheck): string {
  if (!check) return '未做输入记录核对'
  const checked = (check.checked_runs ?? []).filter((id) => id.trim() !== '')
  if (checked.length === 0) {
    if (check.run_id) return `只查到运行 ${check.run_id}`
    return check.status === 'addressed_not_shown' ? '还没有可核对的后续运行' : ''
  }
  const carried = check.carried ?? 0
  const tail = carried > 0 ? `；其中 ${carried} 个运行的输入引用了它` : ''
  const scanned = typeof check.scanned === 'number' && check.scanned > checked.length ? check.scanned : checked.length
  return `已查 ${scanned} 个后续运行：${checked.join('、')}${tail}`
}

export interface MessageDeliveryView {
  rawAddress: string
  targetTaskID: string
  recipientID: string
  recipientRuns: string
  observedAt: string
  inputAt: string
  sendRunText: string
  nextRunText: string
  inputStatus: string
  inputStatusLabel: string
  inputDetail: string
  inputRun: string
  inputProgress: string
  hostReceiptStatus: string
  hostReceiptLabel: string
  hostReceiptAt: string
  hostReceiptRun: string
  hostReceiptDetail: string
}

export function messageDeliveryView(message: IOAProjectedMessage): MessageDeliveryView {
  const check = message.input_check
  const receipt = message.host_receipt
  const sendRun = message.send_run_id?.trim()
  const nextRun = message.next_run_id?.trim()
  const rawAddress = message.target_address?.trim() ?? ''
  const settled = message.status === 'saved' && check?.status === 'addressed_not_shown'
    ? settledLabel(message.recipient_status) : ''
  const detail = check?.detail?.trim() ?? ''
  return {
    rawAddress,
    targetTaskID: message.target_task_id?.trim() ?? '',
    recipientID: (message.to ?? '').trim() || (message.to_address ?? '').trim(),
    recipientRuns: message.recipient_run_ids?.join('、') || sendRun || '未查到匹配的运行记录',
    observedAt: message.observed_at?.trim() ?? '',
    inputAt: check?.recorded_at?.trim() ?? '',
    sendRunText: sendRun
      ? `命中会话所在运行 ${sendRun}`
      : rawAddress && rawAddress === message.to ? '参与者地址，未指定会话' : '未查到匹配的会话记录',
    nextRunText: nextRun
      ? `下一次运行 ${nextRun}`
      : '未查到后续运行记录',
    inputStatus: (check?.status ?? '').trim(),
    inputStatusLabel: settled ? `当前${settled}，尚未展示` : inputCheckLabel(check?.status),
    inputDetail: settled
      ? `收件意图当前${settled}。消息不会自动重开意图，重开并开始新的运行后才可能展示。${detail}`
      : detail,
    inputRun: check?.status === 'entered_input' ? check.run_id?.trim() ?? '' : '',
    inputProgress: inputCheckProgress(check),
    hostReceiptStatus: (receipt?.status ?? '').trim(),
    hostReceiptLabel: hostReceiptLabel(receipt?.status),
    hostReceiptAt: receipt?.at?.trim() ?? '',
    hostReceiptRun: receipt?.run_id?.trim() ?? '',
    hostReceiptDetail: receipt?.detail?.trim() ?? '',
  }
}
