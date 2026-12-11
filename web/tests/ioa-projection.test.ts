// The 通信 page's IOA projection model (4.4 step 4): the hub projects IOA records
// onto project participants, and the unified timeline renders those rows as the
// conversation's primary content. These tests cover the pure projection view
// model — status and participant labels, reply edge, checkpoints and sort order.
// The union/dedupe rules live in message-timeline.test.ts.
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

// ---- labels ---------------------------------------------------------------

test('the two delivery positions the hub can prove get their own labels', () => {
  assert.equal(projectionStatusLabel('saved'), 'IOA 已保存')
  assert.equal(projectionStatusLabel('delivered'), '收件箱已接收')
  // An unrecognised status is shown as recorded instead of being rounded into
  // one of the two positions.
  assert.equal(projectionStatusLabel('weird'), 'weird')
  assert.equal(projectionStatusLabel(''), '—')
  assert.match(projectionStatusHint('saved'), /IOA/)
  assert.match(projectionStatusHint('delivered'), /收件箱/)
  assert.notEqual(projectionStatusHint('saved'), projectionStatusHint('delivered'))
})

// The dead-letter status the 2026-12-11 bare-intent-id send added: the row is
// marked 未送达 and the raw address replaces the old 未标注 blank. The status
// says the delivery position only — the bounce happens for records the observer
// sees live, so the hint must not promise one (2026-12-11's three dead letters
// are history and never get one).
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
  // A resolved target keeps the participant name even when a stray to_address
  // rides along; only unresolved rows carry the raw address.
  const resolved = projectedMessageViews(
    [message({ ioa_message_id: 'm-ok', from: 'pt_in_aaaa', to: 'pt_in_bbbb', to_address: 'in_bbbb', text: '正常' })],
    people,
  )[0]
  assert.equal(resolved.to.label, '应用层测试')
  // A row with neither participant nor raw address still says 未标注.
  const blank = projectedMessageViews([message({ ioa_message_id: 'm-blank', text: '没有目标' })], people)[0]
  assert.equal(blank.to.label, '未标注')
})

test('a reply is its own marker, not a replacement for the delivery status', () => {
  assert.equal(PROJECTION_REPLIED_LABEL, '已回复')
  const view = projectedMessageViews(
    [message({ ioa_message_id: 'm1', from: 'pt_in_aaaa', to: 'pt_in_bbbb', status: 'delivered', replied: true })],
    people,
  )[0]
  assert.equal(view.statusLabel, '收件箱已接收')
  assert.equal(view.replied, true)
})

// ---- participant labels ---------------------------------------------------

test('participants resolve to the project identity the projection carries', () => {
  const commander = projectedEndpoint('commander', people)
  assert.equal(commander.kind, 'commander')
  assert.equal(commander.label, '指挥官')

  const intent = projectedEndpoint('pt_in_aaaa', people)
  assert.equal(intent.kind, 'intent')
  assert.equal(intent.label, '侦察与资产测绘')
  // The intent id is a tooltip fact, not a second label.
  assert.match(intent.hint, /意图 in_aaaa/)
  assert.match(intent.hint, /pt_in_aaaa/)
})

test('an address outside the projection keeps its raw id instead of a guess', () => {
  const unknown = projectedEndpoint('pt_in_unknown', people)
  assert.equal(unknown.kind, 'unknown')
  assert.equal(unknown.label, 'pt_in_unknown')
  assert.match(unknown.hint, /不在本项目的参与者投影/)
  // The hub's own projection title may fill in for a stale participants map;
  // it is recorded data, not an invented name.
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
  // Resolving a role name or parsing a legacy header does not establish who sent it.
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
  // A console delivery has no source session, so the projection cannot attribute
  // its sender; the record's own `[消息] from=` is addressing metadata, not prose,
  // and names the operator instead of inventing a participant.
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

  // Text that is not one of saker's addressing headers stays verbatim.
  const plain = projectedMessageViews([message({ ioa_message_id: 'm_32', text: '普通汇报，没有协作头。' })], people)[0]
  assert.equal(plain.body, '普通汇报，没有协作头。')
  assert.equal(plain.from.label, '未标注')
  // A checkpoint's recorded content is JSON, not an addressing header, so it is
  // kept as the body.
  const checkpoint = projectedMessageViews(
    [message({ ioa_message_id: 'm_33', content_type: 'checkpoint', text: '{"content_type":"checkpoint","step":2}' })],
    people,
  )[0]
  assert.match(checkpoint.body, /"step":2/)
})

// ---- reply edge -----------------------------------------------------------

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
  // The answered id belongs to the *later* message, so it is tested there.
  const reply = projectedMessageViews(
    [message({ ioa_message_id: 'm2', from: 'pt_in_bbbb', text: '回话', in_reply_to: 'm1', refs_messages: ['m1'] })],
    people,
  )[0]
  assert.equal(reply.replyTo, 'm1')
  assert.equal(reply.refCount, 1)
})

// ---- checkpoints ----------------------------------------------------------

test('a checkpoint is a protocol record, not an ordinary chat turn', () => {
  const checkpoint = message({
    ioa_message_id: 'c1',
    content_type: 'checkpoint',
    text: '{"content_type":"checkpoint","step":2}',
  })
  assert.equal(isProjectionCheckpoint(checkpoint), true)
  // Case and padding do not change the type.
  assert.equal(isProjectionCheckpoint(message({ ioa_message_id: 'c2', content_type: ' Checkpoint ' })), true)
  assert.equal(isProjectionCheckpoint(message({ ioa_message_id: 'c3', content_type: 'text' })), false)

  const view = projectedMessageViews([checkpoint], people)[0]
  assert.equal(view.checkpoint, true)
  assert.equal(view.contentType, 'checkpoint')
  assert.match(view.body, /"step":2/, 'the projection keeps the recorded content')

  // A checkpoint that carries no text names itself instead of rendering an
  // empty row; a normal message without text says so plainly.
  assert.match(projectionBody(message({ ioa_message_id: 'c4', content_type: 'checkpoint' })), /检查点记录/)
  assert.equal(projectionBody(message({ ioa_message_id: 'c5' })), '（无正文）')
  assert.equal(projectionBody(message({ ioa_message_id: 'c6', text: '   ' })), '（无正文）')
})

// ---- order and keys -------------------------------------------------------

test('messages sort by created_at and a missing time keeps its observed place', () => {
  const late = message({ ioa_message_id: 'late', created_at: '2026-12-03T10:00:03Z' })
  const early = message({ ioa_message_id: 'early', created_at: '2026-12-03T10:00:01Z' })
  const undated = message({ ioa_message_id: 'undated' })
  assert.deepEqual(
    sortProjectedMessages([late, early, undated]).map((m) => m.ioa_message_id),
    ['early', 'late', 'undated'],
  )
  // Equal timestamps and unparseable timestamps keep the observed order.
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
