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
    assert.match(material, new RegExp(`引用断言 v1（旧版本）[\\s\\S]*notebook:commander@v1`))
    assert.doesNotMatch(material, new RegExp(`引用断言 v3[\\s\\S]*notebook:commander@v1`))
    assert.ok(!material.includes(other), `sample ${variant.sample}: same-named fact ${other} leaked into O material`)
    assert.ok(material.includes(`${owner}@v1`), `sample ${variant.sample}: owner version reference missing`)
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
    assert.ok(!v1.times.effective_at)
    assert.match(material, /断言 v1（旧版本）\n  - 来源：[^\n]*生效日：未提供/)
    assert.ok(v2.times.effective_at && v2.times.observed_at)
    assert.notEqual(v2.times.effective_at, v2.times.observed_at)
    assert.ok(material.includes(`生效日：${v2.times.effective_at}`))
    assert.ok(material.includes(`观察：${v2.times.observed_at}`))
  }
})
