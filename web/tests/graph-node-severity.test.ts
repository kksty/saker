import test from 'node:test'
import assert from 'node:assert/strict'
import { readFile } from 'node:fs/promises'
import { fileURLToPath } from 'node:url'

const panel = await readFile(
  fileURLToPath(new URL('../src/components/graph/GraphNodePanel.tsx', import.meta.url)),
  'utf8',
)
const cache = await readFile(fileURLToPath(new URL('../src/lib/graph-model-cache.ts', import.meta.url)), 'utf8')
const inspector = await readFile(
  fileURLToPath(new URL('../src/components/GraphInspector.tsx', import.meta.url)),
  'utf8',
)

test('the graph node panel renders the fact grade', () => {
  assert.match(panel, /<Prop[\s\S]{0,200}label="等级"/)
  assert.match(panel, /severityVariant\(fact\.severity\)/)
  assert.match(panel, /severityLabel\(fact\.severity\)/)
  assert.match(panel, /未标注/)
})

test('the graph node panel renders the severity basis beside the grade when one is recorded', () => {
  assert.match(panel, /\{fact\.severity_basis && \([\s\S]{0,200}label="等级依据"[\s\S]{0,200}fact\.severity_basis/)
})

test('the graph inspector renders the severity basis beside the grade when one is recorded', () => {
  assert.match(inspector, /\{fact\.severity_basis && <Meta label="等级依据" value=\{fact\.severity_basis\}/)
})

test('the model cache treats the grade as a rebuild trigger', () => {
  assert.match(cache, /f\.severity \?\? ''/)
  assert.match(cache, /f\.severity_basis \?\? ''/)
})
