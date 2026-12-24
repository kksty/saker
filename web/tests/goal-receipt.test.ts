import test from 'node:test'
import assert from 'node:assert/strict'
import { receiptLines, receiptSummary } from '../src/lib/goal-receipt.ts'
import type { CoverageReceipt } from '../src/lib/types.ts'

function receipt(overrides: Partial<CoverageReceipt> = {}): CoverageReceipt {
  return { at: '2026-12-07T10:00:00Z', total_known: false, ...overrides }
}

test('散文验收范围回执写总量未知，不给假比例', () => {
  const s = receiptSummary(receipt({
    full_evidence: [{ fact: 'f_1', title: '匿名 /admin 403' }],
    partial_material: [{ fact: 'f_2', title: '只有 URL', reason: '只有引用' }],
  }))
  assert.match(s, /^总量未知/)
  assert.match(s, /充分 1/)
  assert.match(s, /部分 1/)
  assert.ok(!s.includes('%'))
  assert.ok(!s.includes('覆盖 1/'))
})

test('旧回执（total_known 且无 manifest）仍显示覆盖比例', () => {
  assert.match(
    receiptSummary(receipt({ total_known: true, total: 3, covered: 1, untested: 2, full_evidence: [{ fact: 'f_1' }] })),
    /^覆盖 1\/3/,
  )
})

test('三类材料分行列出并裁剪', () => {
  const lines = receiptLines(receipt({
    full_evidence: [{ fact: 'f_1', title: 'A' }, { fact: 'f_2', title: 'B' }, { fact: 'f_3', title: 'C' }],
    blind_spots: [{ key: 'h|endpoint|/x|auth=anonymous', title: 'h /x auth=anonymous', reason: '未测' }],
    partial_material: [{ fact: 'f_4', title: 'D', reason: '原件未入账' }],
    excluded: [{ id: 'os_1', at: '2026-12-07T10:00:00Z', entity_refs: ['host:10.0.0.9'], summary: '测试窗口外' }],
  }), 2)
  assert.equal(lines.length, 4)
  assert.equal(lines[0].label, '充分证据')
  assert.match(lines[0].text, /A；B/)
  assert.ok(!lines[0].text.includes('C'), '裁剪后不应出现第三条')
  assert.match(lines[1].text, /未测/)
  assert.match(lines[2].text, /原件未入账/)
  assert.match(lines[3].text, /host:10\.0\.0\.9（测试窗口外）/)
})

test('没有材料时不出空行', () => {
  assert.deepEqual(receiptLines(receipt()), [])
})

test('清单 all：显示 清单 1/3 与非零的数量分句，不出现百分号或别的比例', () => {
  const s = receiptSummary(receipt({
    total_known: true, total: 3, covered: 1, untested: 2,
    manifest: { mode: 'all', source: 'goal-document@v1', revision: 1, total: 3, observed: 1, missing: 2 },
    full_evidence: [{ fact: 'f_1' }],
  }))
  assert.match(s, /清单 1\/3/)
  assert.match(s, /缺证据 2/)
  assert.ok(!s.includes('%'))
  assert.ok(!s.includes('缺可归属证据'), '计数为 0 的分句不出现')
  assert.ok(!s.includes('已排除'), '计数为 0 的分句不出现')
  assert.match(s, /充分 1/)
})

test('清单 all 的缺可归属证据与已排除只在大于 0 时出现', () => {
  const s = receiptSummary(receipt({
    total_known: true, total: 3, covered: 0, untested: 3,
    manifest: { mode: 'all', source: 's', revision: 1, total: 3, observed: 0, missing: 1, unattributed: 1, excluded: 1 },
  }))
  assert.match(s, /清单 0\/3/)
  assert.match(s, /缺证据 1/)
  assert.match(s, /缺可归属证据 1/)
  assert.match(s, /已排除 1/)
})

test('清单 any：显示存在性文案，不出现 x/y 分数', () => {
  const s = receiptSummary(receipt({
    total_known: false,
    manifest: { mode: 'any', source: 's', revision: 1, total: 0, observed: 2, satisfied: true },
  }))
  assert.match(s, /存在性目标：已找到 2 项有结果；不定义总量/)
  assert.ok(!/\d+\/\d+/.test(s), '存在性目标不出现分数')
  assert.match(s, /充分 0/)
})

test('清单 any 零结果也照实写 0', () => {
  const s = receiptSummary(receipt({
    total_known: false,
    manifest: { mode: 'any', source: 's', revision: 1, total: 0, observed: 0 },
  }))
  assert.match(s, /已找到 0 项有结果/)
})

test('只有覆盖范围没有清单：已观察 N 项，验收总量未知，没有任何比例', () => {
  const s = receiptSummary(receipt({ total_known: false, observed_cells: 3, covered: 1, untested: 2, total: 3 }))
  assert.match(s, /已观察 3 项，验收总量未知/)
  assert.ok(!s.includes('%'))
  assert.ok(!/覆盖 \d+\//.test(s))
})

test('无清单的回执不出现分母（现有散文场景不变）', () => {
  assert.match(receiptSummary(receipt()), /^总量未知/)
})

test('清单行：逐项成员带各自状态，零记录成员也在，排除项单独成行', () => {
  const withExclusion = receiptLines(receipt({
    full_evidence: [{ fact: 'f_9', title: '材料行' }],
    manifest: {
      mode: 'all', source: 's', revision: 1, total: 4, observed: 1, missing: 2, unattributed: 0, excluded: 1,
      items: [
        { key: 'h|endpoint|/a', status: 'observed', title: '接口 A', fact: 'f_1', reason: '有结果' },
        { key: 'h|endpoint|/b', status: 'missing', reason: '缺证据' },
        { key: 'h|endpoint|/c', status: 'missing', reason: '缺证据' },
      ],
      exclusions: [{ key: 'h|endpoint|/web/d', status: 'excluded', title: '接口 D', reason: '测试窗口外' }],
    },
  }), 10)
  const byLabel = Object.fromEntries(withExclusion.map((l) => [l.label, l.text]))
  assert.equal(byLabel['清单·有结果'], '接口 A')
  assert.equal(byLabel['清单·缺证据'], 'h|endpoint|/b；h|endpoint|/c', '零记录成员按 key 出现，两行合一裁剪前都在')
  assert.equal(byLabel['清单·已排除'], '接口 D（测试窗口外）')
  assert.equal(byLabel['清单·缺可归属证据'], undefined, '计数为 0 的行不出现')
  const labels = withExclusion.map((l) => l.label)
  assert.ok(labels.indexOf('清单·有结果') < labels.indexOf('充分证据'), '清单行先于材料行')
})

test('清单桶不裁剪：默认 limit 下缺证据一行列出全部成员，材料行仍裁剪', () => {
  const members = Array.from({ length: 6 }, (_, i) => ({
    key: `h|endpoint|/m${i + 1}`, status: 'missing' as const, reason: '缺证据',
  }))
  const lines = receiptLines(receipt({
    manifest: { mode: 'all', source: 's', revision: 1, total: 6, observed: 0, missing: 6, items: members },
    full_evidence: Array.from({ length: 6 }, (_, i) => ({ fact: `f_${i + 1}`, title: `材料 ${i + 1}` })),
  }))
  const missing = lines.find((l) => l.label === '清单·缺证据')!
  for (let i = 1; i <= 6; i++) {
    assert.ok(missing.text.includes(`h|endpoint|/m${i}`), `成员 /m${i} 必须出现在清单·缺证据里：${missing.text}`)
  }
  const full = lines.find((l) => l.label === '充分证据')!
  assert.ok(full.text.includes('材料 4'), '材料行在默认 limit 内')
  assert.ok(!full.text.includes('材料 5'), '材料行仍然裁剪：第 5 条不出现')
})
