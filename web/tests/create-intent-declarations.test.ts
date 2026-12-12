// The create dialog offers the two optional declarations next to the
// description: one line each, capped like the server's 160 characters.
import { test } from 'node:test'
import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { fileURLToPath } from 'node:url'

const source = readFileSync(
  fileURLToPath(new URL('../src/components/CreateIntentDialog.tsx', import.meta.url)),
  'utf8',
)

test('the create dialog offers both declarations with the server cap', () => {
  assert.match(source, /aria-label="会改什么"/)
  assert.match(source, /aria-label="依赖什么不变"/)
  assert.match(source, /maxLength=\{160\}/)
  assert.match(source, /会改什么：这一步会改动的外部状态（可选，一两行）/)
  assert.match(source, /依赖什么不变：这一步成立所依赖的前提（可选，一两行）/)
  assert.match(source, /side_effects: sideEffects\.trim\(\) \|\| undefined/)
  assert.match(source, /invariants: invariants\.trim\(\) \|\| undefined/)
})
