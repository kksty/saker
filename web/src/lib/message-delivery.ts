// The message-detail delivery columns.
//
// IOA owns the record; the hub projection (`cmd/saker/ioa_projection.go`) adds
// the read-only cross-check: the raw address the sender wrote, the participant
// it resolved to, the run that was live at send, the first run of the recipient
// that started later, and whether that run's submitted input names the message.
// This module is the pure display half: labels and the "how far did the check
// get" sentence. It never derives a read time or an acknowledgement — the
// platform has no read protocol, and an observation is not a read.

import type { IOAProjectedMessage } from './types'

/** The status of the input-record cross-check. */
export type InputCheckStatus =
  | 'entered_input'
  | 'addressed_not_shown'
  | 'input_missing'
  | 'input_record_missing'
  | 'attribution_unknown'
  | 'insufficient'

/** One message's read-only input cross-check, as the projection reports it. */
export interface MessageInputCheck {
  status: string
  detail?: string
  /** The run whose submitted input named the message (or the first checked run). */
  run_id?: string
  /** The later runs whose input records were actually looked at. */
  checked_runs?: string[]
  /** How many later runs were actually opened (checked_runs is capped for the row). */
  scanned?: number
  /** How many later runs' input named the message. */
  carried?: number
}

/** Read-only delivery columns the hub projection adds to a message. */
export interface MessageDeliveryFields {
  /** The raw envelope target address before participant resolution. */
  target_address?: string
  target_task_id?: string
  /** The run whose session was live at send; empty when none was. */
  send_run_id?: string
  /** The first recipient run that started after the send; empty when none. */
  next_run_id?: string
  input_check?: MessageInputCheck
}

/** A projected message together with the delivery columns. */
export type ProjectedMessageRecord = IOAProjectedMessage & MessageDeliveryFields

const INPUT_CHECK_LABELS: Record<string, string> = {
  entered_input: '已进入运行输入',
  addressed_not_shown: '已定址，尚未展示',
  input_missing: '有后续运行，未找到对应记录',
  input_record_missing: '输入记录缺失',
  attribution_unknown: '归属不明',
  insufficient: '记录不足',
}

/** Chinese label for the check status. An unknown code is shown as unknown. */
export function inputCheckLabel(status?: string): string {
  const key = (status ?? '').trim()
  if (!key) return ''
  return INPUT_CHECK_LABELS[key] ?? `未识别的核对状态（${key}）`
}

/**
 * One line naming how far the check got. The run ids are the evidence: the
 * reader can open them on the run page instead of trusting a summary.
 */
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

/** The display values of one message's delivery columns. */
export interface MessageDeliveryView {
  /** The raw address the sender wrote; empty when the record has none. */
  rawAddress: string
  /** The companion task id, when the record carried one. */
  targetTaskID: string
  /** The resolved recipient participant id; empty when unresolved. */
  recipientID: string
  /** e.g. "发送时的运行 r_…" or the unknown statement. */
  sendRunText: string
  /** e.g. "下一次运行 r_…" or the no-later-run statement. */
  nextRunText: string
  /** The check status code ('' when the projection did not compute one). */
  inputStatus: string
  inputStatusLabel: string
  inputDetail: string
  /** The run whose input record named the message / first checked run. */
  inputRun: string
  inputProgress: string
}

/** The delivery columns of one projected message, ready to render. */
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
