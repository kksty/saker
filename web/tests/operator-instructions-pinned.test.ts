import test from 'node:test'
import assert from 'node:assert/strict'
import { readFile } from 'node:fs/promises'
import { fileURLToPath } from 'node:url'

const source = await readFile(fileURLToPath(new URL('../src/views/Messages.tsx', import.meta.url)), 'utf8')

test('the participants panel owns the scroll instead of the whole column', () => {
  assert.match(source, /className="@3xl:flex @3xl:min-h-0 @3xl:flex-col"/)
  assert.match(source, /bodyClassName="p-1\.5 @3xl:min-h-0 @3xl:flex-1 @3xl:overflow-y-auto"/)
  assert.match(source, /@3xl:max-h-none @3xl:overflow-hidden/)
})

test('操作员指令 stays a shrink-0 footer below the list', () => {
  assert.match(
    source,
    /<div className="flex shrink-0 flex-col gap-3">\s*\n\s*<OperatorInstructionsCard \/>/,
  )
})
