import test from 'node:test'
import assert from 'node:assert/strict'
import { readFile } from 'node:fs/promises'
import { fileURLToPath } from 'node:url'

const read = (rel: string) =>
  readFile(fileURLToPath(new URL(`../src/${rel}`, import.meta.url)), 'utf8')

test('the board is polled once, in the shell', async () => {
  const app = await read('App.tsx')
  assert.match(app, /usePoll\(api\.board,/, 'App.tsx must own the board poll')
  for (const page of ['views/ProjectState.tsx', 'views/Messages.tsx', 'views/Overview.tsx']) {
    const source = await read(page)
    assert.doesNotMatch(source, /api\.board\b/, `${page} must render the shell's board, not poll it`)
  }
})

test('the operator inbox is polled once, in the shell', async () => {
  const shell = await read('views/GraphView.tsx')
  assert.match(shell, /usePoll\(api\.operatorInbox,/, 'GraphView must own the inbox poll')
  for (const page of ['views/Overview.tsx', 'views/Access.tsx']) {
    const source = await read(page)
    assert.doesNotMatch(source, /api\.operatorInbox\b/, `${page} must render the shell's inbox, not poll it`)
  }
})

test('the pages that used to poll receive the shell state as props', async () => {
  const shell = await read('views/GraphView.tsx')
  assert.match(shell, /<Overview[\s\S]{0,400}?inbox=\{inbox\}/)
  assert.match(shell, /<Access inbox=\{inbox\}/)
  assert.match(shell, /<StateCenter[\s\S]{0,400}?boardState=\{boardState\}/)
  assert.match(shell, /<MessagesView[\s\S]{0,400}?boardState=\{boardState\}/)
  const messages = await read('views/MessagesView.tsx')
  assert.match(messages, /<Messages[\s\S]{0,200}?boardState=\{boardState\}/)
  const center = await read('views/StateCenter.tsx')
  assert.match(center, /<ProjectState[\s\S]{0,200}?boardState=\{boardState\}/)
  assert.match(shell, /function refresh\(\)[\s\S]{0,400}?inbox\.reload\(\)/)
})
