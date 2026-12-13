import { test } from 'node:test'
import assert from 'node:assert/strict'
import {
  compareBasisLabel,
  compareBasisTone,
  compareDirectGroups,
  compareEvidenceNeedsAttention,
  compareEvidenceNotChecked,
  compareEvidenceStatusLabel,
  compareEvidenceTone,
  compareFactDeepLink,
  compareHasSharedReference,
  compareIntentDeepLink,
  compareMentionFieldsText,
  compareMentionNamesBoth,
  compareMentionTargetsLabel,
  compareMentionVersionText,
  comparePathLabel,
  comparePathNodes,
  compareRecordTypeLabel,
  compareSideIsOldVersion,
  compareSideTitle,
  compareSideUnknownLines,
} from '../src/lib/fact-compare.ts'
import type { FactCompareDirect, FactCompareSide } from '../src/lib/types.ts'
import { readFile } from 'node:fs/promises'
import { fileURLToPath } from 'node:url'

// The comparison UI must keep the server's three answers apart. These tests pin
// the labelling and the deep links; they deliberately do not compute any
// relation of their own.

function side(over: Partial<FactCompareSide> = {}): FactCompareSide {
  return {
    fact_id: 'f_left',
    current_claim_version: 3,
    requested_claim_version: 0,
    claim_version: 2,
    claim_version_known: true,
    withdrawn: false,
    times: { unknown: ['缺少声明调用引用，声明调用时刻未知'] },
    evidence: [],
    reviews: [],
    review_attempts: [],
    history: { query: '/api/facts/f_left/history', versions: [1, 2, 3], entries: 3 },
    links: [
      { kind: 'fact', id: 'f_left', claim_version: 2, label: '事实断言' },
      { kind: 'intent', id: 'in_origin', label: '产出意图' },
    ],
    unknown: ['本快照的历史中没有断言 v9 的记录，不能显示该版本内容'],
    ...over,
  }
}

test('a shared record is the only direct comparison basis', () => {
  const direct: FactCompareDirect = {
    shared: [{ record_type: 'intent', record_id: 'in_shared', fields: ['from_fact_ids'], targets: ['left', 'right'] }],
    left_only: [{ record_type: 'intent', record_id: 'in_left', fields: ['context_fact_ids'], targets: ['left'] }],
    right_only: [],
    shared_count: 1,
    left_only_count: 1,
    right_only_count: 0,
    truncated: false,
    note: 'n',
  }
  assert.equal(compareHasSharedReference(direct), true)
  assert.equal(compareMentionNamesBoth(direct.shared[0]), true)
  assert.equal(compareMentionNamesBoth(direct.left_only[0]), false)
  assert.equal(compareMentionTargetsLabel(direct.shared[0]), '双方')
  assert.equal(compareMentionTargetsLabel(direct.left_only[0]), '左侧')
  const groups = compareDirectGroups(direct)
  assert.deepEqual(groups.map((g) => g.key), ['shared', 'left', 'right'])
  assert.equal(groups[0].label, '同时引用双方（直接对照依据）')
  assert.match(groups[1].note, /单侧引用/)
  // An empty direct read must be visibly a gap, not "no records at all".
  assert.equal(compareHasSharedReference({ shared_count: 0, shared: [] }), false)
})

test('a record that cites a fact without a version says so, never v1', () => {
  assert.equal(compareMentionVersionText({ claim_versions: { f_left: 2 } }, 'f_left'), '引用断言 v2')
  assert.equal(compareMentionVersionText({ claim_versions: {} }, 'f_left'), '引用断言版本未记录')
  assert.equal(compareMentionVersionText({}, 'f_left'), '引用断言版本未记录')
  assert.equal(compareMentionFieldsText({ fields: ['from_fact_ids', 'context_fact_ids'] }), 'from_fact_ids、context_fact_ids')
  assert.equal(compareMentionFieldsText({ fields: [] }), '字段未记录')
})

test('basis labels keep direct, same-fact, indirect and gap apart', () => {
  const cases = [
    ['direct_shared_reference', '有直接对照依据', 'primary'],
    ['same_fact_versions', '同一事实的断言对照', 'primary'],
    ['indirect_only', '只有间接关联', 'warning'],
    ['no_shared_reference', '没有共同引用', 'muted'],
  ] as const
  for (const [basis, label, tone] of cases) {
    assert.equal(compareBasisLabel(basis), label)
    assert.equal(compareBasisTone(basis), tone)
  }
  // No label may read as a conclusion about which assertion is true.
  for (const [, label] of cases) {
    assert.doesNotMatch(label, /矛盾/)
  }
})

test('fact deep links carry the assertion version and the comparison back', () => {
  const left = side()
  const right = side({ fact_id: 'f_right', current_claim_version: 2, claim_version: 1 })
  const url = compareFactDeepLink('/p/p1/', left, right)
  const parsed = new URL(url, 'http://console.local')
  assert.equal(parsed.pathname, '/p/p1/')
  assert.equal(parsed.searchParams.get('view'), 'graph')
  assert.equal(parsed.searchParams.get('fact'), 'f_left')
  assert.equal(parsed.searchParams.get('claim'), '2')
  assert.equal(parsed.searchParams.get('compare'), 'f_right')
  assert.equal(parsed.searchParams.get('compare_claim'), '1')
  // A version the server could not resolve keeps the requested number, so the
  // link still points at the version the reader asked for (the panel marks it
  // unknown instead of inventing content).
  assert.equal(compareFactDeepLink('/p/p1/', side({ claim_version: 9 })).includes('claim=9'), true)
})

test('intent deep links address the intent graph with s:<id>', () => {
  const url = compareIntentDeepLink('/p/p1/', 'in_origin')
  assert.equal(url, '/p/p1/?view=graph#s%3Ain_origin')
  const hash = decodeURIComponent(url.slice(url.indexOf('#') + 1))
  assert.equal(hash, 's:in_origin')
})

test('side label names the version and marks an older assertion', () => {
  assert.equal(compareSideTitle(side()), 'f_left · 断言 v2')
  assert.equal(compareSideTitle(side({ claim_version_known: false, claim_version: 9 })), 'f_left · 断言 v9（内容未知）')
  assert.equal(compareSideIsOldVersion(side()), true) // v2 < current v3
  assert.equal(compareSideIsOldVersion(side({ claim_version: 3 })), false)
  assert.equal(compareSideIsOldVersion(side({ claim_version_known: false })), false)
})

test('unknown times stay unknown in the rendered lines', () => {
  const lines = compareSideUnknownLines(side())
  assert.ok(lines.some((line) => line.includes('声明调用')))
  assert.ok(lines.some((line) => line.includes('v9')))
})

test('evidence labels describe this read, not a verdict on the assertion', () => {
  assert.equal(compareEvidenceStatusLabel('verified'), '摘要校验通过')
  assert.equal(compareEvidenceStatusLabel('not_checked'), '本次未校验')
  assert.equal(compareEvidenceStatusLabel('no_row'), '账本无原件行')
  assert.equal(compareEvidenceTone('verified'), 'success')
  assert.equal(compareEvidenceTone('mismatch'), 'warning')
  assert.equal(compareEvidenceTone('not_checked'), 'muted')
  assert.equal(compareEvidenceNotChecked({ digest_status: 'not_checked' }), true)
  assert.equal(compareEvidenceNeedsAttention({ digest_status: 'verified', found: true }), false)
  assert.equal(compareEvidenceNeedsAttention({ digest_status: 'verified', found: true, attribution: 'unattributed' }), true)
  assert.equal(compareEvidenceNeedsAttention({ digest_status: 'no_digest', found: true }), true)
})

test('indirect path nodes label their graph reading without inventing edges', () => {
  const nodes = comparePathNodes({ nodes: ['fact:f_a', 'intent:in_b', 'fact:f_c'] })
  assert.deepEqual(nodes, [
    { kind: 'fact', id: 'f_a' },
    { kind: 'intent', id: 'in_b' },
    { kind: 'fact', id: 'f_c' },
  ])
  assert.equal(comparePathLabel({ nodes: ['fact:f_a', 'intent:in_b', 'fact:f_c'] }), 'fact:f_a → intent:in_b → fact:f_c')
  assert.equal(compareRecordTypeLabel('intent_note'), '意图笔记')
  assert.equal(compareRecordTypeLabel('unknown_type'), 'unknown_type')
})

// Wiring guard: the compare section must hang off the fact detail panel (where
// both the fact map's `?fact=` read and a click on a fact node land), and the
// shell must carry the claim/compare record params so a deep link returns to the
// same assertion version. Without these the backend read would have no console
// entry and the two links would not round-trip.
test('the fact panel owns the compare section and the shell carries its address', async () => {
  const panel = await readFile(
    fileURLToPath(new URL('../src/components/graph/GraphNodePanel.tsx', import.meta.url)),
    'utf8',
  )
  const shell = await readFile(fileURLToPath(new URL('../src/views/GraphView.tsx', import.meta.url)), 'utf8')
  const mapper = await readFile(fileURLToPath(new URL('../src/components/graph/GraphPanel.tsx', import.meta.url)), 'utf8')
  assert.match(panel, /<FactCompare[\s\S]{0,160}claimVersion=\{claimVersion\}/)
  assert.match(mapper, /claimVersion=\{claimVersion\}/)
  assert.match(shell, /claimVersion=\{claimVersion\}/)
  for (const key of ['claim', 'compare', 'compare_claim']) {
    assert.match(shell, new RegExp(`'${key}'`))
  }
  // A node pick must clear the record address, otherwise `?claim=` would name a
  // version of a different fact after the operator clicks another node.
  assert.match(shell, /for \(const key of \['fact', 'claim', 'compare', 'compare_claim'\]\) params\.delete\(key\)/)
})
