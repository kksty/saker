import type { IOAProjectedMessage } from './types'

export type InputCheckStatus =
  | 'entered_input'
  | 'addressed_not_shown'
  | 'input_missing'
  | 'input_record_missing'
  | 'attribution_unknown'
  | 'insufficient'

export interface MessageInputCheck {
  status: string
  detail?: string
  run_id?: string
  checked_runs?: string[]
  scanned?: number
  carried?: number
}

export interface MessageDeliveryFields {
  target_address?: string
  target_task_id?: string
  send_run_id?: string
  next_run_id?: string
  input_check?: MessageInputCheck
}

export type ProjectedMessageRecord = IOAProjectedMessage & MessageDeliveryFields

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

export function inputCheckProgress(check?: MessageInputCheck): string {
  if (!check) return '未做输入记录核对'
  const checked = (check.checked_runs ?? []).filter((id) => id.trim() !== '')
  if (checked.length === 0) {
    return check.run_id ? `只查到运行 ${check.run_id}` : '还没有可核对的后续运行'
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
  sendRunText: string
  nextRunText: string
  inputStatus: string
  inputStatusLabel: string
  inputDetail: string
  inputRun: string
  inputProgress: string
}

export function messageDeliveryView(message: IOAProjectedMessage): MessageDeliveryView {
  const record = message as ProjectedMessageRecord
  const check = record.input_check
  const sendRun = (record.send_run_id ?? '').trim()
  const nextRun = (record.next_run_id ?? '').trim()
  return {
    rawAddress: (record.target_address ?? '').trim(),
    targetTaskID: (record.target_task_id ?? '').trim(),
    recipientID: (message.to ?? '').trim() || (message.to_address ?? '').trim(),
    sendRunText: sendRun
      ? `发送时的运行 ${sendRun}`
      : '发送时没有运行中的会话：记录留在 IOA',
    nextRunText: nextRun
      ? `下一次运行 ${nextRun}`
      : '此后没有新的运行',
    inputStatus: (check?.status ?? '').trim(),
    inputStatusLabel: inputCheckLabel(check?.status),
    inputDetail: (check?.detail ?? '').trim(),
    inputRun: (check?.run_id ?? '').trim(),
    inputProgress: inputCheckProgress(check),
  }
}
