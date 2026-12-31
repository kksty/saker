import { test } from 'node:test'
import assert from 'node:assert/strict'
import {
  PROJECTION_REPLIED_LABEL,
  isProjectionCheckpoint,
  projectedEndpoint,
  projectedMessageKey,
  projectedMessageViews,
  projectionBody,
  projectionRefCount,
  projectionReplyTo,
  projectionStatusHint,
  projectionStatusLabel,
  sortProjectedMessages,
} from '../src/lib/ioa-projection.ts'
import type { IOAProjectedMessage, IOAProjectedParticipant } from '../src/lib/types.ts'

function message(overrides: Partial<IOAProjectedMessage> & { ioa_message_id: string }): IOAProjectedMessage {
  return { status: 'saved', ...overrides }
}

const people: Record<string, IOAProjectedParticipant> = {
  commander: { id: 'commander', kind: 'commander', title: '指挥官' },
  pt_in_aaaa: { id: 'pt_in_aaaa', kind: 'intent', intent_id: 'in_aaaa', title: '侦察与资产测绘', session: 'sess-a' },
  pt_in_bbbb: { id: 'pt_in_bbbb', kind: 'intent', intent_id: 'in_bbbb', title: '应用层测试', session: 'sess-b' },
}

test('the two delivery positions the hub can prove get their own labels', () => {
  assert.equal(projectionStatusLabel('saved'), 'IOA 已保存')
  assert.equal(projectionStatusLabel('delivered'), '已匹配活跃会话')
  assert.equal(projectionStatusLabel('weird'), 'weird')
  assert.equal(projectionStatusLabel(''), '—')
  assert.match(projectionStatusHint('saved'), /IOA/)
  assert.doesNotMatch(projectionStatusHint('saved'), /不在运行|下一次运行|未运行/)
  assert.doesNotMatch(projectionStatusHint('delivered'), /已接收|已交给|已读/)
  assert.match(projectionStatusHint('delivered'), /收件箱/)
  assert.notEqual(projectionStatusHint('saved'), projectionStatusHint('delivered'))
})

test('an undelivered row shows its raw target address instead of 未标注', () => {
  assert.equal(projectionStatusLabel('undelivered'), '未送达')
  assert.match(projectionStatusHint('undelivered'), /收件箱/)
  assert.doesNotMatch(projectionStatusHint('undelivered'), /已.*退回|已退回/)
  const dead = projectedMessageViews(
    [
      message({
        ioa_message_id: 'm-dead',
        from: 'pt_in_aaaa',
        to: '',
        to_address: 'in_bbbb',
        text: '请释放实例槽',
        status: 'undelivered',
      }),
    ],
    people,
  )[0]
  assert.equal(dead.statusLabel, '未送达')
  assert.equal(dead.to.id, 'in_bbbb')
  assert.equal(dead.to.label, 'in_bbbb')
  assert.match(dead.to.hint, /不在本项目的参与者投影/)
  const resolved = projectedMessageViews(
    [message({ ioa_message_id: 'm-ok', from: 'pt_in_aaaa', to: 'pt_in_bbbb', to_address: 'in_bbbb', text: '正常' })],
    people,
  )[0]
  assert.equal(resolved.to.label, '应用层测试')
  const blank = projectedMessageViews([message({ ioa_message_id: 'm-blank', text: '没有目标' })], people)[0]
  assert.equal(blank.to.label, '未标注')
})

test('a reply is its own marker, not a replacement for the delivery status', () => {
  assert.equal(PROJECTION_REPLIED_LABEL, '已回复')
  const view = projectedMessageViews(
    [message({ ioa_message_id: 'm1', from: 'pt_in_aaaa', to: 'pt_in_bbbb', status: 'delivered', replied: true })],
    people,
  )[0]
  assert.equal(view.statusLabel, '已匹配活跃会话')
  assert.equal(view.replied, true)
})

test('participants resolve to the project identity the projection carries', () => {
  const commander = projectedEndpoint('commander', people)
  assert.equal(commander.kind, 'commander')
  assert.equal(commander.label, '指挥官')

  const intent = projectedEndpoint('pt_in_aaaa', people)
  assert.equal(intent.kind, 'intent')
  assert.equal(intent.label, '侦察与资产测绘')
  assert.match(intent.hint, /意图 in_aaaa/)
  assert.match(intent.hint, /pt_in_aaaa/)
})

test('an address outside the projection keeps its raw id instead of a guess', () => {
  const unknown = projectedEndpoint('pt_in_unknown', people)
  assert.equal(unknown.kind, 'unknown')
  assert.equal(unknown.label, 'pt_in_unknown')
  assert.match(unknown.hint, /不在本项目的参与者投影/)
  assert.equal(projectedEndpoint('pt_gone', people, '已结束的意图').label, '已结束的意图')
  assert.equal(projectedEndpoint('', people).label, '未标注')
})

test('the view model maps both ends and never dresses up an unknown id', () => {
  const views = projectedMessageViews(
    [
      message({ ioa_message_id: 'm1', from: 'pt_in_aaaa', to: 'pt_in_bbbb', text: '看这个', status: 'delivered' }),
      message({ ioa_message_id: 'm2', from: 'pt_in_unknown', text: '原文保留' }),
    ],
    people,
  )
  assert.equal(views[0].from.label, '侦察与资产测绘')
  assert.equal(views[0].to.label, '应用层测试')
  assert.equal(views[0].from.kind, 'intent')
  assert.equal(views[1].from.label, 'pt_in_unknown')
  assert.equal(views[1].to.label, '未标注')
})

test('the sender node stays distinct from role claims and legacy headers', () => {
  const views = projectedMessageViews([
    message({ ioa_message_id: 'm1', from: 'commander', sender_node: 'observed' }),
    message({ ioa_message_id: 'm2', text: '[消息] from=operator kind=say\n原文' }),
  ], people)
  assert.deepEqual(views.map((view) => view.sender), [
    { label: 'IOA 节点 observed', node: 'observed', claim: '声明署名：指挥官' },
    { label: '发送节点未记录', node: '', claim: '声明署名：操作员' },
  ])
})

test('the addressing prelude stays out of the projected body', () => {
  const consoleDelivery = message({
    ioa_message_id: 'm_30',
    text: '[消息] from=operator（操作员/控制台令牌，不是指挥官） kind=say message_id=m_30\n控制台提示正文。',
    to: 'pt_in_aaaa',
  })
  const consoleView = projectedMessageViews([consoleDelivery], people)[0]
  assert.equal(consoleView.from.label, '操作员')
  assert.equal(consoleView.body, '控制台提示正文。')
  assert.doesNotMatch(consoleView.body, /\[消息\]/)

  const reply = projectedMessageViews(
    [
      message({
        ioa_message_id: 'm_31',
        from: 'pt_in_aaaa',
        to: 'pt_in_bbbb',
        text: '[collab] from=pt_in_aaaa to=pt_in_bbbb kind=result message_id=m_31 in_reply_to=m_30\n交叉核实完成。',
      }),
    ],
    people,
  )[0]
  assert.equal(reply.body, '交叉核实完成。')
  assert.equal(reply.replyTo, 'm_30')
  assert.equal(reply.from.label, '侦察与资产测绘')

  const plain = projectedMessageViews([message({ ioa_message_id: 'm_32', text: '普通汇报，没有协作头。' })], people)[0]
  assert.equal(plain.body, '普通汇报，没有协作头。')
  assert.equal(plain.from.label, '未标注')
  const checkpoint = projectedMessageViews(
    [message({ ioa_message_id: 'm_33', content_type: 'checkpoint', text: '{"content_type":"checkpoint","step":2}' })],
    people,
  )[0]
  assert.match(checkpoint.body, /"step":2/)
})

test('the reply edge comes from refs.messages, with in_reply_to first', () => {
  assert.equal(projectionReplyTo(message({ ioa_message_id: 'r1', in_reply_to: 'm1', refs_messages: ['m1', 'm2'] })), 'm1')
  assert.equal(projectionReplyTo(message({ ioa_message_id: 'r2', refs_messages: ['m9'] })), 'm9')
  assert.equal(projectionReplyTo(message({ ioa_message_id: 'r3', in_reply_to: '  ' })), '')
  assert.equal(projectionReplyTo(message({ ioa_message_id: 'r4', refs_messages: [' ', 'm2'] })), 'm2')
  assert.equal(projectionRefCount(message({ ioa_message_id: 'r5', refs_messages: ['m1', 'm2'] })), 2)
  assert.equal(projectionRefCount(message({ ioa_message_id: 'r6' })), 0)

  const view = projectedMessageViews(
    [message({ ioa_message_id: 'm1', from: 'pt_in_aaaa', text: '原消息', status: 'delivered', replied: true })],
    people,
  )[0]
  assert.equal(view.replied, true)
  const reply = projectedMessageViews(
    [message({ ioa_message_id: 'm2', from: 'pt_in_bbbb', text: '回话', in_reply_to: 'm1', refs_messages: ['m1'] })],
    people,
  )[0]
  assert.equal(reply.replyTo, 'm1')
  assert.equal(reply.refCount, 1)
})

test('a checkpoint is a protocol record, not an ordinary chat turn', () => {
  const checkpoint = message({
    ioa_message_id: 'c1',
    content_type: 'checkpoint',
    text: '{"content_type":"checkpoint","step":2}',
  })
  assert.equal(isProjectionCheckpoint(checkpoint), true)
  assert.equal(isProjectionCheckpoint(message({ ioa_message_id: 'c2', content_type: ' Checkpoint ' })), true)
  assert.equal(isProjectionCheckpoint(message({ ioa_message_id: 'c3', content_type: 'text' })), false)

  const view = projectedMessageViews([checkpoint], people)[0]
  assert.equal(view.checkpoint, true)
  assert.equal(view.contentType, 'checkpoint')
  assert.match(view.body, /"step":2/, 'the projection keeps the recorded content')

  assert.match(projectionBody(message({ ioa_message_id: 'c4', content_type: 'checkpoint' })), /检查点记录/)
  assert.equal(projectionBody(message({ ioa_message_id: 'c5' })), '（无正文）')
  assert.equal(projectionBody(message({ ioa_message_id: 'c6', text: '   ' })), '（无正文）')
})

test('messages sort by created_at and a missing time keeps its observed place', () => {
  const late = message({ ioa_message_id: 'late', created_at: '2026-12-03T10:00:03Z' })
  const early = message({ ioa_message_id: 'early', created_at: '2026-12-03T10:00:01Z' })
  const undated = message({ ioa_message_id: 'undated' })
  assert.deepEqual(
    sortProjectedMessages([late, early, undated]).map((m) => m.ioa_message_id),
    ['early', 'late', 'undated'],
  )
  const sameA = message({ ioa_message_id: 'a', created_at: '2026-12-03T10:00:01Z' })
  const sameB = message({ ioa_message_id: 'b', created_at: '2026-12-03T10:00:01Z' })
  assert.deepEqual(
    sortProjectedMessages([sameA, sameB]).map((m) => m.ioa_message_id),
    ['a', 'b'],
  )
  assert.deepEqual(
    sortProjectedMessages([{ ...undated, created_at: 'not-a-time' }, undated]).map((m) => m.ioa_message_id),
    ['undated', 'undated'],
  )
})

test('the render key prefers the IOA id and falls back in observed order', () => {
  assert.equal(projectedMessageKey(message({ ioa_message_id: 'ioa_1' }), 3), 'ioa_1')
  assert.equal(projectedMessageKey({ status: 'saved' }, 3), 'projection-row-3')
  assert.equal(projectedMessageKey({ status: 'saved', event_id: 'evt_1' }, 0), 'evt_1')
  const views = projectedMessageViews([message({ ioa_message_id: 'm1', created_at: '2026-12-03T10:00:02Z' })], people)
  assert.equal(views[0].key, 'm1')
})

test('old say attachments fold separately without mutating the original record or ordinary prose', () => {
  const appendix = '### f_a · host · saved title\nold summary'
  const text = 'original\n\n引用事实（消息附带；按 ID 读取，不改变任务书，不是新的事实声明）：\n' + appendix
  const original = message({ ioa_message_id: 'a', text, kind: 'say', fact_refs: ['f_a'] })
  const [view] = projectedMessageViews([original], people)
  assert.equal(view.body, 'original')
  assert.equal(view.attachedText, appendix)
  assert.equal(view.message.text, text)
  for (const override of [{ kind: 'chat' }, { fact_refs: [] }, { fact_refs: ['f_b'] }]) {
    assert.equal(projectedMessageViews([{ ...original, ...override }], people)[0].body, text)
  }
})
