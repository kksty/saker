import { test } from 'node:test'
import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { fileURLToPath } from 'node:url'
import { graphEmptyKind, type GraphEmptyInput } from '../src/lib/graph-empty.ts'

function state(over: Partial<GraphEmptyInput> = {}): GraphEmptyInput {
  return { hasSnapshot: true, loading: false, facts: 0, intents: 0, goals: [], visible: false, ...over }
}

test('a project with only note facts is filtered empty, not a blank project', () => {
  assert.equal(graphEmptyKind(state({ facts: 1, visible: false })), 'filtered-empty')
})

test('a project with only done intents is filtered empty when history is hidden', () => {
  assert.equal(graphEmptyKind(state({ intents: 1, visible: false })), 'filtered-empty')
})

test('only a snapshot with no facts, intents or goals is a blank project', () => {
  assert.equal(graphEmptyKind(state()), 'project-empty')
  assert.equal(graphEmptyKind(state({ goals: [{ met: false }] })), 'no-drawable')
  assert.equal(graphEmptyKind(state({ goals: [{ met: true }] })), 'filtered-empty')
})

test('a rooted view, an error, a pending reload, or visible nodes never show a blank-project overlay', () => {
  assert.equal(graphEmptyKind(state({ root: 'fact:f1' })), null)
  assert.equal(graphEmptyKind(state({ error: 'boom' })), null)
  assert.equal(graphEmptyKind(state({ loading: true })), null)
  assert.equal(graphEmptyKind(state({ facts: 2, visible: true })), null)
  assert.equal(graphEmptyKind(state({ hasSnapshot: false })), null)
})

test('GraphPanel carries the filter-empty action and uses unfiltered snapshot counts', () => {
  const source = readFileSync(fileURLToPath(new URL('../src/components/graph/GraphPanel.tsx', import.meta.url)), 'utf8')
  assert.match(source, /graphEmptyKind\(\{/)
  assert.match(source, /function clearGraphFilters\(\)/)
  assert.match(source, /当前筛选下没有可显示的节点/)
  assert.match(source, /清除筛选/)
  assert.doesNotMatch(source, /!model\.nodes\.some\(\(n\) => n\.type !== 'project'\)/)
})
