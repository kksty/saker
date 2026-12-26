import { test } from 'node:test'
import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { fileURLToPath } from 'node:url'
import { DEFAULT_GRAPH_PALETTE } from '../src/graph/palette.ts'
import { REVIEWABLE_FACT_KINDS } from '../src/graph/model.ts'

const read = (path: string) => readFileSync(fileURLToPath(new URL(`../src/${path}`, import.meta.url)), 'utf8')

test('graph fact kinds include access and drop the retired file/commit kinds', () => {
  const facts = DEFAULT_GRAPH_PALETTE.facts
  assert.ok(facts.access, 'access has its own graph color')
  assert.equal(facts.source !== undefined, true, 'source remains a fact kind')
  assert.equal(facts.file, undefined)
  assert.equal(facts.commit, undefined)
  assert.equal(
    new Set(Object.values(facts)).size,
    Object.keys(facts).length,
    'each graph fact kind keeps a distinct color',
  )
  assert.ok(REVIEWABLE_FACT_KINDS.has('access'))
  assert.equal(REVIEWABLE_FACT_KINDS.has('file'), false)
  assert.equal(REVIEWABLE_FACT_KINDS.has('commit'), false)
  for (const path of ['components/graph/GraphFilters.tsx', 'components/graph/GraphLegend.tsx']) {
    const line = read(path).split('\n').find((row) => row.includes('const FACT_KINDS = ['))
    assert.ok(line, `${path} declares its fact kind filter list`)
    assert.ok(line!.includes("'access'"), `${path} lists access`)
    assert.ok(line!.includes("'source'"), `${path} keeps source`)
    assert.doesNotMatch(line!, /'file'|'commit'/, `${path} drops retired kinds`)
  }
})
