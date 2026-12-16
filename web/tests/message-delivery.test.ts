// The message-detail delivery columns (lib/message-delivery.ts).
//
// The detail must let a reader tell apart: the raw address the sender wrote and
// the participant it resolved to; the run live at send and the first run after;
// and how far the input-record check got. It must never turn an observation into
// a read time or an acknowledgement: the platform has no read protocol.
import { test } from 'node:test'
import assert from 'node:assert/strict'
import { inputCheckLabel, inputCheckProgress, messageDeliveryView } from '../src/lib/message-delivery.ts'
import type { IOAProjectedMessage } from '../src/lib/types.ts'

type Message = IOAProjectedMessage & {
  target_address?: string
  target_task_id?: string
  send_run_id?: string
  next_run_id?: string
  input_check?: {
    status: string
    detail?: string
    run_id?: string
    checked_runs?: string[]
    carried?: number
  }
}

function message(over: Message): IOAProjectedMessage {
  return over as IOAProjectedMessage
}

test('a run session address shows the live run; a participant address shows the next run', () => {
  const session = messageDeliveryView(
    message({
      ioa_message_id: 'm-session',
      status: 'delivered',
      to: 'pt_in_a',
      target_address: 'sess-live',
      send_run_id: 'r_live',
      next_run_id: 'r_next',
      input_check: { status: 'insufficient', detail: '发送时目标会话在运行，harness 已交给该会话收件箱' },
    }),
  )
  const participant = messageDeliveryView(
    message({
      ioa_message_id: 'm-participant',
      status: 'saved',
      to: 'pt_in_a',
      target_address: 'pt_in_a',
      next_run_id: 'r_next',
      input_check: {
        status: 'entered_input',
        run_id: 'r_next',
        checked_runs: ['r_next'],
        carried: 1,
      },
    }),
  )
  assert.equal(session.rawAddress, 'sess-live')
  assert.equal(participant.rawAddress, 'pt_in_a')
  assert.equal(session.recipientID, 'pt_in_a')
  assert.equal(participant.recipientID, 'pt_in_a')
  assert.match(session.sendRunText, /r_live/)
  assert.match(session.nextRunText, /r_next/)
  assert.match(participant.sendRunText, /发送时没有运行中的会话/)
  assert.match(participant.nextRunText, /r_next/)
  assert.notEqual(session.inputStatus, participant.inputStatus)
})

test('every input-check status has a distinguishing label', () => {
  const labels = [
    inputCheckLabel('entered_input'),
    inputCheckLabel('addressed_not_shown'),
    inputCheckLabel('input_missing'),
    inputCheckLabel('input_record_missing'),
    inputCheckLabel('attribution_unknown'),
    inputCheckLabel('insufficient'),
  ]
  assert.equal(new Set(labels).size, labels.length)
  assert.equal(inputCheckLabel('entered_input'), '已进入运行输入')
  assert.equal(inputCheckLabel('addressed_not_shown'), '已定址，尚未展示')
  assert.equal(inputCheckLabel('input_missing'), '有后续运行，未找到对应记录')
  assert.equal(inputCheckLabel('input_record_missing'), '输入记录缺失')
  assert.equal(inputCheckLabel('attribution_unknown'), '归属不明')
  assert.equal(inputCheckLabel('insufficient'), '记录不足')
  assert.equal(inputCheckLabel(''), '')
  assert.match(inputCheckLabel('something-new'), /未识别的核对状态/)
})

test('the progress line states how far the check got', () => {
  assert.match(inputCheckProgress(undefined), /未做输入记录核对/)
  assert.match(inputCheckProgress({ status: 'addressed_not_shown' }), /还没有可核对的后续运行/)
  assert.equal(
    inputCheckProgress({
      status: 'entered_input',
      run_id: 'r_next',
      checked_runs: ['r_next', 'r_later'],
      carried: 1,
    }),
    '已查 2 个后续运行：r_next、r_later；其中 1 个运行的输入引用了它',
  )
  assert.match(
    inputCheckProgress({ status: 'input_record_missing', checked_runs: ['r_a'] }),
    /已查 1 个后续运行：r_a/,
  )
})

test('an unresolved address keeps the raw address and is labelled unknown', () => {
  const view = messageDeliveryView(
    message({
      ioa_message_id: 'm-unknown',
      status: 'undelivered',
      to_address: 'sess-foreign',
      target_address: 'sess-foreign',
      input_check: { status: 'attribution_unknown', detail: '收件地址在本实例任何项目都解析不出参与者' },
    }),
  )
  assert.equal(view.rawAddress, 'sess-foreign')
  assert.equal(view.recipientID, 'sess-foreign')
  assert.equal(view.inputStatusLabel, '归属不明')
  assert.match(view.inputDetail, /解析不出参与者/)
})

test('the detail carries no read time or acknowledgement wording', () => {
  const view = messageDeliveryView(
    message({
      ioa_message_id: 'm-entered',
      status: 'saved',
      to: 'pt_in_a',
      target_address: 'pt_in_a',
      next_run_id: 'r_next',
      input_check: { status: 'entered_input', run_id: 'r_next', checked_runs: ['r_next'] },
    }),
  )
  const text = `${view.inputStatusLabel} ${view.inputProgress} ${view.inputDetail} ${view.sendRunText} ${view.nextRunText}`
  assert.doesNotMatch(text, /已读|已收到|回执/)
  // The view has no field derived from an observation timestamp: only runs and
  // the record's own identity feed the check.
  assert.equal('observed_at' in view, false)
  assert.equal('read_at' in view, false)
})
