import { test } from 'node:test'
import assert from 'node:assert/strict'
import { fileURLToPath } from 'node:url'
import React from 'react'
import { act, create, type ReactTestRenderer } from 'react-test-renderer'
import { createTestServer } from './helpers/vite.ts'

test('message attachments fetch only the clicked fact, support retry and close without another request', async () => {
  const server = await createTestServer({ root: fileURLToPath(new URL('..', import.meta.url)) })
  let renderer: ReactTestRenderer | undefined
  try {
    const { FactAttachments } = await server.ssrLoadModule('/src/components/ProjectedMessage.tsx')
    const { api } = await server.ssrLoadModule('/src/lib/api.ts')
    const calls: string[] = []
    api.fact = async (id: string) => {
      calls.push(id)
      if (calls.length === 2) throw new Error('unavailable')
      return { fact: { id, title: 'title-' + id, kind: 'host', summary: 'summary-' + id } }
    }
    await act(async () => {
      renderer = create(React.createElement(FactAttachments, { ids: ['a', 'b'] }))
    })
    const click = async (index: number) => act(async () => {
      renderer!.root.findAllByType('button')[index].props.onClick()
    })
    const rendered = () => JSON.stringify(renderer!.toJSON())
    assert.deepEqual(calls, [])
    await click(0)
    assert.deepEqual(calls, ['a'])
    assert.match(rendered(), /summary-a/)
    await click(1)
    assert.doesNotMatch(rendered(), /summary-a/)
    assert.match(rendered(), /unavailable/)
    await click(2)
    assert.match(rendered(), /summary-b/)
    await click(1)
    assert.doesNotMatch(rendered(), /summary-b/)
    assert.deepEqual(calls, ['a', 'b', 'b'])
  } finally {
    await act(async () => renderer?.unmount())
    await server.close()
  }
})
