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

test('an attached fact flags the current version of its cited premises', async () => {
  const server = await createTestServer({ root: fileURLToPath(new URL('..', import.meta.url)) })
  let renderer: ReactTestRenderer | undefined
  try {
    const { FactAttachments } = await server.ssrLoadModule('/src/components/ProjectedMessage.tsx')
    const { api } = await server.ssrLoadModule('/src/lib/api.ts')
    const calls: string[] = []
    api.fact = async (id: string) => {
      calls.push(id)
      if (id === 'f_a') {
        return {
          fact: {
            id: 'f_a', title: '结论', kind: 'vuln', summary: '摘要', claim_version: 2,
            premises_recorded: true, premises: [{ fact_id: 'f_p', claim_version: 1 }],
          },
          evidence: [], reviews: [],
        }
      }
      if (id === 'f_p') {
        return {
          fact: { id: 'f_p', title: '前提', kind: 'host', summary: '前提摘要', claim_version: 3, withdrawn: false },
          evidence: [], reviews: [],
        }
      }
      throw new Error('unexpected fact read: ' + id)
    }
    await act(async () => {
      renderer = create(React.createElement(FactAttachments, { ids: ['f_a'] }))
    })
    await act(async () => { renderer!.root.findAllByType('button')[0].props.onClick() })
    await act(async () => {
      await new Promise((resolve) => setImmediate(resolve))
      await new Promise((resolve) => setImmediate(resolve))
    })
    const rendered = JSON.stringify(renderer!.toJSON())
    assert.ok(rendered.includes('f_p@v1'), 'the cited premise version stays visible')
    assert.ok(rendered.includes('当前 v3'), 'the current premise version is loaded from the fact read and flagged')
    assert.deepEqual(calls, ['f_a', 'f_p'], 'only the clicked fact and its recorded premises are read')
  } finally {
    await act(async () => renderer?.unmount())
    await server.close()
  }
})
