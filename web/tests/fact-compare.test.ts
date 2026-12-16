import { test } from 'node:test'
import assert from 'node:assert/strict'
import {
  compareBasisLabel,
  compareBasisTone,
  compareDirectGroups,
  compareEffectiveDate,
  compareEffectiveDateText,
  compareEvidenceNeedsAttention,
  compareEvidenceNotChecked,
  compareEvidenceStatusLabel,
  compareEvidenceTone,
  compareFactDeepLink,
  compareHasSharedReference,
  compareIntentDeepLink,
  compareMentionAuthorLine,
  compareMentionAuthorText,
  compareMentionFieldsText,
  compareMentionIsNoteLike,
  compareMentionKey,
  compareMentionNamesBoth,
  compareMentionNoteVersionText,
  compareMentionTargetsLabel,
  compareMentionTextLabel,
  compareMentionVersionText,
  compareMentionWrittenAtText,
  comparePathLabel,
  comparePathNodes,
  compareRecordTypeLabel,
  compareSideIsOldVersion,
  compareSideTitle,
  compareSideUnknownLines,
} from '../src/lib/fact-compare.ts'
import type { Fact, FactCompareDirect, FactCompareResult, FactCompareSide } from '../src/lib/types.ts'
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

function fact(over: Partial<Fact> = {}): Fact {
  return {
    id: 'f_left',
    intent_id: 'in_origin',
    kind: 'host',
    title: '文档07',
    summary: '负责人：甲；适用范围：第一版。',
    created_at: '2026-03-01T09:00:00+08:00',
    claim_version: 1,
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

// 生效日 is its own recorded field. A version that exists without one says
// "未提供"; a version whose content was not found says "未知"; neither borrows
// the observation or entry clock to fill the gap.
test('effective date stays separate: 未提供 when the version exists without one, 未知 when content is unknown', () => {
  const observed = '2026-03-23T10:00:00+08:00'
  const entered = '2026-03-24T10:00:00+08:00'
  const missing = side({
    assertion: fact(),
    times: {
      observed_at: observed,
      first_created_at: '2026-03-01T09:00:00+08:00',
      entered_at: entered,
      declared_at: '2026-03-23T09:55:00+08:00',
      unknown: [],
    },
  })
  assert.deepEqual(compareEffectiveDate(missing), { kind: 'not_provided' })
  assert.equal(compareEffectiveDateText(missing), '未提供')
  assert.notEqual(compareEffectiveDateText(missing), observed)
  assert.notEqual(compareEffectiveDateText(missing), entered)

  const unknown = side({
    assertion: undefined,
    claim_version_known: false,
    claim_version: 9,
    times: { observed_at: observed, entered_at: entered, unknown: ['本快照的历史中没有断言 v9 的记录'] },
  })
  assert.deepEqual(compareEffectiveDate(unknown), { kind: 'unknown' })
  assert.equal(compareEffectiveDateText(unknown), '未知')
  assert.notEqual(compareEffectiveDateText(unknown), observed)

  const provided = side({
    assertion: fact({ effective_at: '2026-03-14T09:00:00+08:00' }),
    times: { effective_at: '2026-03-14T09:00:00+08:00', observed_at: observed, entered_at: entered },
  })
  assert.deepEqual(compareEffectiveDate(provided), { kind: 'provided', at: '2026-03-14T09:00:00+08:00' })
  assert.equal(compareEffectiveDateText(provided), '2026-03-14T09:00:00+08:00')
  assert.equal(compareEffectiveDateText(provided, (iso) => `fmt(${iso})`), 'fmt(2026-03-14T09:00:00+08:00)')

  // A withheld assertion has no readable content either: the effective date is
  // unknown rather than "未提供", even if a time field came along.
  const withheld = side({
    assertion: fact({ withheld: { reason: 'assertion_changed', note: '本次读取未展示正文' } }),
    times: { effective_at: '2026-03-14T09:00:00+08:00', observed_at: observed },
  })
  assert.deepEqual(compareEffectiveDate(withheld), { kind: 'unknown' })
  assert.equal(compareEffectiveDateText(withheld), '未知')
})

test('notebook mentions are labelled and expose author, written time, note version and text', () => {
  assert.equal(compareRecordTypeLabel('notebook'), '指挥官笔记')
  const notebook = {
    record_type: 'notebook' as const,
    record_id: 'notebook:commander@v3',
    label: '指挥官笔记 v3',
    by: '',
    text: '旧笔记正文',
    version: 3,
  }
  assert.equal(compareMentionIsNoteLike(notebook), true)
  assert.equal(compareMentionIsNoteLike({ record_type: 'intent_note' }), true)
  assert.equal(compareMentionIsNoteLike({ record_type: 'interjection' }), true)
  // A handoff keeps its note body, but it is listed with the other references.
  assert.equal(compareMentionIsNoteLike({ record_type: 'handoff' }), false)
  assert.equal(compareMentionIsNoteLike({ record_type: 'intent' }), false)
  // Author absent means an explicit 作者未记录, never another record's name.
  assert.equal(compareMentionAuthorText(notebook), '作者未记录')
  assert.equal(compareMentionAuthorText({ by: 'commander' }), 'commander')
  assert.equal(compareMentionAuthorText({ by: '  ' }), '作者未记录')
  assert.equal(compareMentionAuthorLine(notebook), '作者未记录')
  assert.equal(compareMentionAuthorLine({ by: 'commander' }), '作者：commander')
  // Written time comes from the note's own `at`, never from another clock.
  assert.equal(compareMentionWrittenAtText({ at: '2026-03-26T08:00:00+08:00' }), '2026-03-26T08:00:00+08:00')
  assert.equal(compareMentionWrittenAtText({ at: '2026-03-26T08:00:00+08:00' }, (iso) => `fmt(${iso})`), 'fmt(2026-03-26T08:00:00+08:00)')
  assert.equal(compareMentionWrittenAtText({}), '时间未记录')
  // The note's own revision is separate from the assertion version it cites.
  assert.equal(compareMentionNoteVersionText(notebook), '笔记版本 v3')
  assert.equal(compareMentionNoteVersionText({}), '')
  assert.equal(compareMentionNoteVersionText({ version: 0 }), '')
  assert.equal(compareMentionTextLabel('notebook'), '笔记正文')
  assert.equal(compareMentionTextLabel('intent_note'), '笔记正文')
  assert.equal(compareMentionTextLabel('interjection'), '消息正文')
  assert.equal(compareMentionTextLabel('handoff'), '交接说明')
  assert.equal(compareMentionTextLabel('intent'), '正文')
})

test('mention identity is record type + record id, never a title or label', () => {
  assert.equal(
    compareMentionKey({ record_type: 'notebook', record_id: 'notebook:commander@v1' }),
    compareMentionKey({ record_type: 'notebook', record_id: 'notebook:commander@v1' }),
  )
  assert.notEqual(
    compareMentionKey({ record_type: 'notebook', record_id: 'notebook:commander@v1' }),
    compareMentionKey({ record_type: 'notebook', record_id: 'notebook:commander@v2' }),
  )
  assert.notEqual(
    compareMentionKey({ record_type: 'notebook', record_id: 'same_id' }),
    compareMentionKey({ record_type: 'intent_note', record_id: 'same_id' }),
  )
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

// The compare card is where the operator reads the two versions. 生效日 must be
// its own line (未提供 when that version has none), and a notebook note must
// show its author, written time, own revision and text next to the version it
// cites — without deciding which version is right.
test('the compare view shows 生效日 separately and renders notebook notes with author, time, version and text', async () => {
  const React = (await import('react')).default
  const { act, create } = await import('react-test-renderer')
  const { createTestServer } = await import('./helpers/vite.ts')
  const server = await createTestServer({ root: fileURLToPath(new URL('..', import.meta.url)) })
  const originalWindow = Object.getOwnPropertyDescriptor(globalThis, 'window')
  const originalDocument = Object.getOwnPropertyDescriptor(globalThis, 'document')
  let renderer: any
  try {
    const { FactCompare } = await server.ssrLoadModule('/src/components/FactCompare.tsx')
    const { api } = await server.ssrLoadModule('/src/lib/api.ts')
    const { fmtTime } = await server.ssrLoadModule('/src/lib/format.ts')
    const left = side({
      fact_id: 'f_left',
      assertion: fact({ id: 'f_left', claim_version: 1, title: '文档07', summary: '负责人：甲；适用范围：第一版。' }),
      current_claim_version: 2,
      claim_version: 1,
      times: {
        observed_at: '2026-03-23T10:00:00+08:00',
        first_created_at: '2026-03-01T09:00:00+08:00',
        entered_at: '2026-03-23T10:05:00+08:00',
        declared_at: '2026-03-23T09:55:00+08:00',
      },
    })
    const right = side({
      fact_id: 'f_right',
      assertion: fact({
        id: 'f_right',
        claim_version: 2,
        title: '文档07',
        summary: '负责人：乙；适用范围：第一版。',
        effective_at: '2026-03-14T09:00:00+08:00',
      }),
      current_claim_version: 2,
      claim_version: 2,
      times: {
        effective_at: '2026-03-14T09:00:00+08:00',
        observed_at: '2026-03-20T10:00:00+08:00',
      },
    })
    const result: FactCompareResult = {
      left,
      right,
      basis: 'direct_shared_reference',
      basis_note: '存在同时命名双方的记录。',
      direct_references: {
        shared: [
          {
            record_type: 'notebook',
            record_id: 'notebook:commander@v3',
            label: '指挥官笔记 v3',
            by: 'commander',
            text: '旧笔记：文档07 负责人甲',
            version: 3,
            at: '2026-03-26T08:00:00+08:00',
            claim_versions: { f_left: 1, f_right: 2 },
            record_versions: { f_left: 4 },
            fields: ['fact_claim_versions/fact_versions'],
            targets: ['left', 'right'],
          },
          {
            record_type: 'intent_note',
            record_id: 'in_origin#note[0]',
            label: '意图笔记（核对）',
            text: '意图笔记正文',
            at: '2026-03-24T08:00:00+08:00',
            claim_versions: { f_left: 1 },
            fields: ['notes[0].ref_fact_ids'],
            targets: ['left', 'right'],
            intent_id: 'in_origin',
          },
        ],
        left_only: [],
        right_only: [],
        shared_count: 2,
        left_only_count: 0,
        right_only_count: 0,
        truncated: false,
        note: '同时命名双方的记录按记录类型与字段列出。',
      },
      gaps: [],
      read_at: '2026-03-26T08:00:00+08:00',
      snapshot_version: { epoch: 'e', seq: 7 },
    }
    let reads = 0
    api.factCompare = async () => {
      reads += 1
      return result
    }
    Object.defineProperty(globalThis, 'window', {
      configurable: true,
      value: { location: { pathname: '/p/fixture/', search: '', hash: '' }, setInterval, clearInterval },
    })
    Object.defineProperty(globalThis, 'document', {
      configurable: true,
      value: { visibilityState: 'visible', addEventListener() {}, removeEventListener() {}, getElementById() { return null } },
    })
    const flush = async () => {
      await act(async () => {
        await new Promise((resolve) => setImmediate(resolve))
        await new Promise((resolve) => setImmediate(resolve))
      })
    }
    await act(async () => {
      renderer = create(React.createElement(FactCompare, { fact: fact({ id: 'f_left' }) }))
    })
    await flush()
    assert.equal(reads, 0, 'the compare read stays on demand')
    const withInput = renderer.root.findAllByType('input').find((input: any) => String(input.props.placeholder).includes('f_…'))
    assert.ok(withInput, 'the compare form has the fact id input')
    await act(async () => { withInput.props.onChange({ target: { value: 'f_right' } }) })
    const submit = () => renderer.root.findAllByType('button').find((node: any) => String(node.children.join('')) === '对照')
    assert.ok(submit(), 'the compare submit button renders')
    await act(async () => { submit().props.onClick() })
    await flush()
    assert.equal(reads, 1)
    // Compare text content, not JSON: JSX interpolations (`左（{id}）：…`) are
    // separate text children in the serialized tree.
    const textOf = (node: any): string => {
      if (node == null) return ''
      if (typeof node === 'string') return node
      if (Array.isArray(node)) return node.map(textOf).join('')
      return textOf(node.children)
    }
    const rendered = textOf(renderer.toJSON())
    for (const text of [
      '生效日',
      '未提供',
      '指挥官笔记',
      '旧笔记：文档07 负责人甲',
      '作者：commander',
      '写于：',
      '笔记版本 v3',
      '意图笔记正文',
      '作者未记录',
      '左（f_left）：引用断言 v1',
      '右（f_right）：引用断言 v2',
      '记录版本（不是断言版本）',
      'f_left',
      'f_right',
    ]) {
      assert.ok(rendered.includes(text), `expected compare output to include: ${text}`)
    }
    // The effective date lines, in side order: the left version has no
    // effective_at so it says 未提供 even though observed/entered clocks exist;
    // the right version shows its own recorded effective date, not its
    // observation time.
    const effectiveRows = renderer.root
      .findAll((node: any) => node.type === 'span' && textOf(node.children) === '生效日')
      .map((label: any) => {
        const siblings = label.parent.children
        const index = siblings.indexOf(label)
        return siblings[index + 1] ? textOf(siblings[index + 1].children) : ''
      })
    assert.deepEqual(effectiveRows, ['未提供', fmtTime('2026-03-14T09:00:00+08:00')])
    assert.notEqual(effectiveRows[0], fmtTime('2026-03-23T10:00:00+08:00'))
  } finally {
    if (renderer) await act(async () => { renderer.unmount() })
    if (originalWindow) Object.defineProperty(globalThis, 'window', originalWindow)
    else Reflect.deleteProperty(globalThis, 'window')
    if (originalDocument) Object.defineProperty(globalThis, 'document', originalDocument)
    else Reflect.deleteProperty(globalThis, 'document')
    await server.close()
  }
})
