import { test } from 'node:test'
import assert from 'node:assert/strict'
import { fileURLToPath } from 'node:url'
import React from 'react'
import { act, create, type ReactTestRenderer } from 'react-test-renderer'
import { createTestServer } from './helpers/vite.ts'
import { projectedMessageView } from '../src/lib/ioa-projection.ts'
import type { IOAProjectedMessage } from '../src/lib/types.ts'

test('delivery details keep parked status distinct from historical inputs and operator replies', async () => {
  const server = await createTestServer({ root: fileURLToPath(new URL('..', import.meta.url)) })
  let renderer: ReactTestRenderer | undefined
  try {
    const { ProjectedMessage } = await server.ssrLoadModule('/src/components/ProjectedMessage.tsx')
    const render = (message: IOAProjectedMessage) => {
      const element = React.createElement(ProjectedMessage, { view: projectedMessageView(message, {}, 0) })
      act(() => {
        if (renderer) renderer.update(element)
        else renderer = create(element)
      })
      return JSON.stringify(renderer!.toJSON())
    }
    const mail: IOAProjectedMessage = {
      ioa_message_id: 'mail', status: 'saved', from: 'commander', to: 'pt_in_a', target_address: 'pt_in_a',
      recipient_status: 'parked', recipient_run_ids: ['r_at_send'], text: '记录说明',
      created_at: '2026-12-03T10:00:00Z', observed_at: '2026-12-03T10:00:02Z',
      input_check: { status: 'addressed_not_shown' },
    }
    const parked = render(mail)
    assert.match(parked, /当前已停放，尚未展示/)
    assert.match(parked, /重开并开始新的运行后才可能展示/)
    assert.match(parked, /r_at_send/)
    assert.match(parked, /2026-12-03T10:00:02Z/)
    assert.match(parked, /距创建 2s/)
    const skew = render({ ...mail, observed_at: '2026-12-03T09:59:59Z' })
    assert.match(skew, /早于消息创建，需核对时钟/)
    assert.doesNotMatch(skew, /距创建 0/)
    assert.doesNotMatch(render({ ...mail, observed_at: undefined }), /距创建/)
    assert.doesNotMatch(parked, /没有运行中的会话|直接回复这条消息/)
    const reopened = render({ ...mail, recipient_status: 'pending' })
    assert.doesNotMatch(reopened, /当前已停放|重开并/)
    assert.match(reopened, /已定址，尚未展示/)
    const prior = render({ ...mail, input_check: {
      status: 'entered_input', run_id: 'r_next', recorded_at: '2026-12-03T10:03:00Z',
    } })
    assert.match(prior, /已进入运行输入/)
    assert.match(prior, /2026-12-03T10:03:00Z/)
    assert.match(prior, /距创建 3m00s/)
    assert.doesNotMatch(prior, /尚未展示|重开并/)
    const question: IOAProjectedMessage = { ioa_message_id: 'q', status: 'saved', from: 'operator', to: 'commander', text: '进展如何？' }
    assert.match(render(question), /未找到指挥官直接回复这条消息的引用/)
    assert.match(render({ ...question, replied: true }), /已找到指挥官回复操作员的引用/)
    const receipt = render({ ...mail, send_run_id: 'r_live', host_receipt: {
      status: 'received', run_id: 'r_live', at: '2026-12-03T10:00:03Z',
      detail: 'harness 已把这条 IOA 消息作为会话 message 事件加入当前会话，不证明模型已读',
    } })
    assert.match(receipt, /宿主已载入（消息事件）/)
    assert.match(receipt, /r_live/)
    assert.match(receipt, /2026-12-03T10:00:03Z/)
    assert.match(receipt, /无法证明模型已读、理解或采用/)
    const notFound = render({ ...mail, send_run_id: 'r_live', host_receipt: { status: 'not_found', run_id: 'r_live' } })
    assert.match(notFound, /尚未观察到宿主消息事件/)
  } finally {
    act(() => renderer?.unmount())
    await server.close()
  }
})
