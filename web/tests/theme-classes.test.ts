import assert from 'node:assert/strict'
import { test } from 'node:test'
import { cn } from '../packages/theme/src/utils.ts'

test('custom type sizes preserve foreground colors and still override other sizes', () => {
  assert.equal(cn('text-ui text-primary-foreground', 'text-caption'), 'text-primary-foreground text-caption')
  assert.equal(cn('text-ui text-ink', 'text-ink-2'), 'text-ui text-ink-2')
  assert.equal(cn('text-stat text-[20px]'), 'text-[20px]')
})
