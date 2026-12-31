import { test } from 'node:test'
import assert from 'node:assert/strict'
import { contactHint, hostReceiptLabel, inputCheckLabel, inputCheckProgress, messageDeliveryView } from '../src/lib/message-delivery.ts'
import type { IOAProjectedMessage } from '../src/lib/types.ts'

test('a run session address shows the live run; a participant address shows the next run', () => {
  const session = messageDeliveryView(
    {
      ioa_message_id: 'm-session',
      status: 'delivered',
      to: 'pt_in_a',
      target_address: 'sess-live',
      send_run_id: 'r_live',
      next_run_id: 'r_next',
      input_check: { status: 'insufficient', detail: '原始地址匹配发送时的活跃会话' },
    },
  )
  const participant = messageDeliveryView(
    {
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
    },
  )
  assert.equal(session.rawAddress, 'sess-live')
  assert.equal(participant.rawAddress, 'pt_in_a')
  assert.equal(session.recipientID, 'pt_in_a')
  assert.equal(participant.recipientID, 'pt_in_a')
  assert.match(session.sendRunText, /r_live/)
  assert.match(session.nextRunText, /r_next/)
  assert.match(participant.sendRunText, /参与者地址/)
  assert.doesNotMatch(participant.sendRunText, /没有运行|未运行/)
  assert.match(participant.nextRunText, /r_next/)
  assert.notEqual(session.inputStatus, participant.inputStatus)
})

test('a saved participant message can coexist with a running recipient and separate observation and input times', () => {
  const view = messageDeliveryView({
    ioa_message_id: 'm', status: 'saved', to: 'pt_in_a', target_address: 'pt_in_a',
    recipient_run_ids: ['r_active'], recipient_status: 'waiting',
    observed_at: '2026-12-03T10:03:01Z',
    input_check: { status: 'entered_input', run_id: 'r_next', recorded_at: '2026-12-03T11:00:02Z' },
  })
  assert.match(view.sendRunText, /参与者地址/)
  assert.equal(view.recipientRuns, 'r_active')
  assert.equal(view.observedAt, '2026-12-03T10:03:01Z')
  assert.equal(view.inputAt, '2026-12-03T11:00:02Z')
})

test('only unshown saved mail shows the current parked or done warning, and it clears on reopen', () => {
  const pending: IOAProjectedMessage = {
    ioa_message_id: 'm', to: 'pt_in_a', status: 'saved', input_check: { status: 'addressed_not_shown' },
  }
  for (const status of ['parked', 'done']) {
    const settled = messageDeliveryView({ ...pending, recipient_status: status })
    assert.match(settled.inputStatusLabel, status === 'parked' ? /已停放/ : /已完成/)
    assert.match(settled.inputDetail, /重开.*运行.*才可能/)
    assert.doesNotMatch(settled.inputDetail, /下一次运行注入|一定/)
    const prior = messageDeliveryView({ ...pending, recipient_status: status, input_check: { status: 'entered_input' } })
    assert.equal(prior.inputStatusLabel, '已进入运行输入')
    assert.doesNotMatch(prior.inputDetail, /重开/)
  }
  for (const status of ['pending', 'running', 'waiting', undefined]) {
    const view = messageDeliveryView({ ...pending, recipient_status: status })
    assert.equal(view.inputStatusLabel, '已定址，尚未展示')
    assert.doesNotMatch(view.inputDetail, /重开/)
  }
})

test('waiting and unknown contactability never stand in for a settled intent', () => {
  assert.match(contactHint({ contactable: false, status: 'parked' }), /停放/)
  assert.match(contactHint({ contactable: false, status: 'done' }), /完成/)
  for (const status of ['waiting', undefined]) {
    assert.doesNotMatch(contactHint({ contactable: false, status }), /重开|已结束|停放/)
  }
})

test('insufficient records never imply an idle recipient or no subsequent run', () => {
  const view = messageDeliveryView({ ioa_message_id: 'm', status: 'saved', input_check: { status: 'insufficient' } })
  assert.doesNotMatch(view.sendRunText + view.nextRunText + view.inputProgress, /没有运行|没有新的运行|还没有可核对/)
  assert.equal(view.observedAt, '')
  assert.equal(view.inputAt, '')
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
    {
      ioa_message_id: 'm-unknown',
      status: 'undelivered',
      to_address: 'sess-foreign',
      target_address: 'sess-foreign',
      input_check: { status: 'attribution_unknown', detail: '收件地址在本实例任何项目都解析不出参与者' },
    },
  )
  assert.equal(view.rawAddress, 'sess-foreign')
  assert.equal(view.recipientID, 'sess-foreign')
  assert.equal(view.inputStatusLabel, '归属不明')
  assert.match(view.inputDetail, /解析不出参与者/)
})

test('host message events are a per-message receipt, distinct from input and read evidence', () => {
  const received = messageDeliveryView({
    ioa_message_id: 'm-session', status: 'delivered', to: 'pt_in_a', target_address: 'sess-live',
    send_run_id: 'r_live', created_at: '2026-12-03T10:00:00Z',
    host_receipt: { status: 'received', run_id: 'r_live', at: '2026-12-03T10:00:03Z', detail: 'harness 已把这条 IOA 消息加入会话记录，不证明模型已读' },
  })
  const missing = messageDeliveryView({
    ioa_message_id: 'm-session', status: 'delivered', send_run_id: 'r_live',
    host_receipt: { status: 'not_found', run_id: 'r_live' },
  })
  assert.equal(received.hostReceiptStatus, 'received')
  assert.equal(received.hostReceiptRun, 'r_live')
  assert.equal(received.hostReceiptAt, '2026-12-03T10:00:03Z')
  assert.match(received.hostReceiptLabel, /宿主已载入/)
  assert.match(received.hostReceiptDetail, /不证明模型已读/)
  assert.notEqual(received.hostReceiptLabel, missing.hostReceiptLabel)
  assert.match(missing.hostReceiptLabel, /尚未观察/)
  assert.equal(messageDeliveryView({ ioa_message_id: 'm', status: 'saved' }).hostReceiptLabel, '')
  assert.equal(hostReceiptLabel(''), '')
  assert.match(hostReceiptLabel('something-new'), /未识别的宿主消息事件状态/)
})

test('the detail carries no read time or acknowledgement wording', () => {
  const view = messageDeliveryView(
    {
      ioa_message_id: 'm-entered',
      status: 'saved',
      to: 'pt_in_a',
      target_address: 'pt_in_a',
      next_run_id: 'r_next',
      input_check: { status: 'entered_input', run_id: 'r_next', checked_runs: ['r_next'] },
    },
  )
  const text = `${view.inputStatusLabel} ${view.inputProgress} ${view.inputDetail} ${view.sendRunText} ${view.nextRunText}`
  assert.doesNotMatch(text, /已读|已收到|回执/)
  assert.equal('observed_at' in view, false)
  assert.equal('read_at' in view, false)
})
