import { test } from 'node:test'
import assert from 'node:assert/strict'
import { fileURLToPath } from 'node:url'
import React from 'react'
import { act, create, type ReactTestRenderer } from 'react-test-renderer'
import { createTestServer } from './helpers/vite.ts'

test('history and a pending draft stay tied to the task document revision', async t => {
  const server = await createTestServer({ root: fileURLToPath(new URL('..', import.meta.url)) })
  let view!: ReactTestRenderer
  t.after(async () => {
    await act(async () => { view?.unmount() })
    await server.close()
  })
  const { Documents } = await server.ssrLoadModule('/src/views/Documents.tsx')
  const { api } = await server.ssrLoadModule('/src/lib/api.ts')
  const task = { revision: 1, text: 'original' }
  const constraints = { revision: 0, text: 'keep within scope' }
  let available = true
  api.documents = async () => ({ documents: available ? { task, constraints } : {} })
  api.documentHistory = async () => ({ revisions: [{ revision: 3, text: 'newer-history' }] })
  await act(async () => { view = create(React.createElement(Documents)) })
  const button = (name: string) => {
    const item = view.root.findAllByType('button').find(b => b.children.some(child => typeof child === 'string' && child.trim() === name))
    assert.ok(item, name)
    return item
  }
  const click = (name: string) => act(async () => { button(name).props.onClick() })
  await click('历史')
  assert.doesNotMatch(JSON.stringify(view.toJSON()), /newer-history/)
  assert.match(JSON.stringify(view.toJSON()), /历史与当前文档不一致/)
  await click('编辑')
  const editor = () => view.root.findByType('textarea')
  await act(async () => { editor().props.onChange({ target: { value: 'unsaved' } }) })
  available = false
  await click('刷新当前版（保留草稿）')
  assert.equal(editor().props.value, 'unsaved')
  assert.equal(button('保存').props.disabled, true)
  await click('取消')
  assert.equal(view.root.findAllByType('textarea').length, 0)
})
