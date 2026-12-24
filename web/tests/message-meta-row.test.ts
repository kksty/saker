import test from 'node:test'
import assert from 'node:assert/strict'
import { readFile } from 'node:fs/promises'
import { fileURLToPath } from 'node:url'

const source = await readFile(fileURLToPath(new URL('../src/components/ProjectedMessage.tsx', import.meta.url)), 'utf8')

test('identity labels truncate instead of widening the row', () => {
  assert.match(source, /min-w-0 max-w-\[14rem\] truncate font-medium text-ink-2/)
  assert.match(source, /min-w-0 max-w-\[10rem\] truncate text-ink-2/)
})

test('time and delivery badge stay one shrink-0 group', () => {
  assert.match(source, /<span className="ml-auto flex shrink-0 items-center gap-1\.5">\s*\n\s*<time/)
  assert.match(source, /\{view\.statusLabel\}/)
})

test('the bubble can wrap long text and never overflows', () => {
  assert.match(source, /saker-break min-w-0 max-w-full whitespace-pre-wrap break-words/)
})
