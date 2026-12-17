import { test } from 'node:test'
import assert from 'node:assert/strict'
import { fileURLToPath } from 'node:url'
import React from 'react'
import { act, create, type ReactTestRenderer } from 'react-test-renderer'
import { createTestServer } from './helpers/vite.ts'

// Two independent requests can disagree about the goal, and a refresh can
// remove the card's document while the operator is still editing.
test('history and a pending draft stay bound to their original goal', async t => {
  const server = await createTestServer({ root: fileURLToPath(new URL('..', import.meta.url)) })
  let view!: ReactTestRenderer
  t.after(async () => {
    await act(async () => { view?.unmount() })
    await server.close()
  })
  const { Documents } = await server.ssrLoadModule('/src/views/Documents.tsx')
  const { api } = await server.ssrLoadModule('/src/lib/api.ts')
  const goal = { goal_id: 'a', revision: 1, text: 'original' }
  let available = true
  api.documents = async () => ({ documents: available ? { goal } : {} })
  api.goals = async () => available ? [{ id: 'a' }, { id: 'b' }] : []
  api.documentHistory = async () => ({ goal_id: 'b', revisions: [{ revision: 1, text: 'wrong-goal' }] })
  await act(async () => { view = create(React.createElement(Documents)) })
  const button = (name: string) => {
    const item = view.root.findAllByType('button').find(b => b.children.some(child => typeof child === 'string' && child.trim() === name))
    assert.ok(item, name)
    return item
  }
  const click = (name: string) => act(async () => { button(name).props.onClick() })
  assert.match(JSON.stringify(view.toJSON()), /条未收口目标/)
  await click('历史')
  assert.doesNotMatch(JSON.stringify(view.toJSON()), /wrong-goal/)
  assert.match(JSON.stringify(view.toJSON()), /历史与当前文档不一致/)
  await click('编辑')
  const editor = () => view.root.findByType('textarea')
  await act(async () => { editor().props.onChange({ target: { value: 'unsaved' } }) })
  available = false
  await click('刷新当前版（保留草稿）')
  assert.doesNotMatch(JSON.stringify(view.toJSON()), /条未收口目标/)
  assert.equal(editor().props.value, 'unsaved')
  assert.equal(button('保存').props.disabled, true)
  await click('取消')
  assert.equal(view.root.findAllByType('textarea').length, 0)
})
