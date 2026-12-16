// Offline operator-view consistency check for eval/p1-display.
//
// The fixed O material is rendered by render_operator.mjs from the fixed
// /api/facts/{id}/revisions payload using Saker's real web/src/lib/fact-
// revisions.ts helpers. These tests fail if the fixture drifts from that
// operator projection, or if a same-titled fact would be merged into this
// document's version groups. No model, network or key is involved.
import { test } from 'node:test'
import assert from 'node:assert/strict'
import { readFile } from 'node:fs/promises'
import { fileURLToPath } from 'node:url'
import { dirname, resolve } from 'node:path'
import { renderOperatorMaterial } from './render_operator.mjs'

const HERE = dirname(fileURLToPath(import.meta.url))
const fixture = JSON.parse(await readFile(resolve(HERE, 'fixtures/p1-display-fixture.json'), 'utf8'))
const source = JSON.parse(await readFile(resolve(HERE, 'fixtures/p1-projection-source.json'), 'utf8'))

test('fixed O material equals the real operator-view rendering of the fixed revisions payload', () => {
  assert.equal(fixture.variants.length, source.variants.length)
  for (const variant of fixture.variants) {
    const src = source.variants.find((v) => v.sample === variant.sample)
    assert.ok(src, `missing projection source for sample ${variant.sample}`)
    assert.equal(
      variant.runs.O.material,
      renderOperatorMaterial(src.operator.revisions_api),
      `sample ${variant.sample}: O material drifted from the operator view`,
    )
  }
})

test('notes are grouped by recorded claim_version, not by current version', () => {
  for (const variant of fixture.variants) {
    const src = source.variants.find((v) => v.sample === variant.sample)
    const material = variant.runs.O.material
    const owner = src.operator.owner_id
    const other = src.operator.other_id
    // Notebook was recorded against v1 and must stay under the v1 group.
    assert.match(material, new RegExp(`引用断言 v1（旧版本）[\\s\\S]*notebook:commander@v1`))
    assert.doesNotMatch(material, new RegExp(`引用断言 v3[\\s\\S]*notebook:commander@v1`))
    // The same-titled other fact was named by the notebook, but the revision
    // read is scoped to this fact id; its id/version must not leak into the
    // grouped material.
    assert.ok(!material.includes(other), `sample ${variant.sample}: same-named fact ${other} leaked into O material`)
    assert.ok(material.includes(`${owner}@v1`), `sample ${variant.sample}: owner version reference missing`)
    // Unversioned intent note stays in its explicit group; the intent itself
    // is an "other direct reference", not a note group row.
    assert.match(material, /引用断言版本未记录[\s\S]*in_review#note\[0\]/)
    assert.match(material, /### 其他直接引用[\s\S]*意图 in_review/)
  }
})

test('effective dates stay separated from observation/entry clocks in the rendered view', () => {
  for (const variant of fixture.variants) {
    const src = source.variants.find((v) => v.sample === variant.sample)
    const material = variant.runs.O.material
    const v1 = src.operator.revisions_api.versions[0]
    const v2 = src.operator.revisions_api.versions[1]
    // v1 has no declared effective date and carries other clocks: the view
    // must say 未提供 instead of borrowing one.
    assert.ok(!v1.times.effective_at)
    assert.match(material, /断言 v1（旧版本）\n  - 来源：[^\n]*生效日：未提供/)
    // v2 carries both the declared effective date and an observation time.
    assert.ok(v2.times.effective_at && v2.times.observed_at)
    assert.notEqual(v2.times.effective_at, v2.times.observed_at)
    assert.ok(material.includes(`生效日：${v2.times.effective_at}`))
    assert.ok(material.includes(`观察：${v2.times.observed_at}`))
  }
})
