import { test } from 'node:test'
import assert from 'node:assert/strict'
import React from 'react'
import { create, act, type ReactTestRenderer } from 'react-test-renderer'
import { fileURLToPath } from 'node:url'
import { createTestServer } from './helpers/vite.ts'

test('switching threads isolates drafts and a late receipt clears only its own original text', async () => {
  const server = await createTestServer({ root: fileURLToPath(new URL('..', import.meta.url)) })
  const old = Object.getOwnPropertyDescriptor(globalThis, 'window')
  let renderer: ReactTestRenderer | undefined
  try {
    const { ChatComposer } = await server.ssrLoadModule('/src/components/ChatComposer.tsx')
    const { api } = await server.ssrLoadModule('/src/lib/api.ts')
    const memory = new Map<string, string>()
    const location = { pathname: '/p/test/' }
    Object.defineProperty(globalThis, 'window', { configurable: true, value: {
      location, sessionStorage: { getItem: (key: string) => memory.get(key), setItem: (key: string, value: string) => memory.set(key, value) },
    } })
    let resolve!: () => void
    const calls: string[] = []
    api.directive = (req: { intent_id: string }) => new Promise(done => {
      calls.push(req.intent_id)
      resolve = () => done({ target: 'intent', created: true, intent_id: req.intent_id })
    })
    const show = async (id: string) => act(async () => {
      const element = React.createElement(ChatComposer, {
        recipient: { id, title: '同名意图', status: 'running' }, onSent: () => {}, paused: false, runningExecutors: 1,
      })
      if (!renderer) renderer = create(element)
      else renderer.update(element)
    })
    const field = () => renderer!.root.findByType('textarea').props
    const type = (value: string) => act(async () => field().onChange({ target: { value } }))
    await show('in_1')
    await type('草稿一')
    await act(async () => renderer!.root.findByType('button').props.onClick())
    await show('in_2')
    assert.equal(field().value, '')
    await type('草稿二')
    await act(async () => resolve())
    assert.equal(field().value, '草稿二')
    await show('in_1')
    assert.equal(field().value, '')
    await show('in_2')
    assert.equal(field().value, '草稿二')
    assert.deepEqual(calls, ['in_1'])
    await show('in_1')
    await type('等待回执')
    await act(async () => renderer!.root.findByType('button').props.onClick())
    await show('in_2')
    await show('in_1')
    assert.equal(field().disabled, true)
    await act(async () => renderer!.root.findByType('button').props.onClick())
    assert.deepEqual(calls, ['in_1', 'in_1'])
    await act(async () => resolve())
    assert.equal(field().disabled, false)
    assert.equal(field().value, '')
    assert.equal(renderer!.root.findAllByProps({ 'data-directive-receipt': true }).length, 1)
    location.pathname = '/p/other/'
    await show('in_1')
    await show('in_2')
    assert.equal(field().value, '')
  } finally {
    await act(async () => renderer?.unmount())
    if (old) Object.defineProperty(globalThis, 'window', old)
    else Reflect.deleteProperty(globalThis, 'window')
    await server.close()
  }
})
