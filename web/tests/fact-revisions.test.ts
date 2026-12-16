// 文档修订对照: the fact detail's revision read. The operator must be able to
// see every assertion version oldest→newest, keep the effective date distinct
// from observation/entry clocks, and read each note next to the assertion
// version it recorded — with unrecorded or missing versions kept as explicit
// groups and same-named records never merged.
import { test } from 'node:test'
import assert from 'node:assert/strict'
import { readFile } from 'node:fs/promises'
import { fileURLToPath } from 'node:url'
import {
  revisionClaimVersionsText,
  revisionDirectMentions,
  revisionNoteGroups,
  revisionOtherReferences,
  revisionRecordVersionsText,
  revisionVersionRows,
} from '../src/lib/fact-revisions.ts'
import { compareEffectiveDateText } from '../src/lib/fact-compare.ts'
import type {
  Fact,
  FactCompareDirect,
  FactCompareMention,
  FactCompareSide,
  FactRevisionsResult,
} from '../src/lib/types.ts'

function fact(over: Partial<Fact> = {}): Fact {
  return {
    id: 'f_doc',
    intent_id: 'in_origin',
    kind: 'host',
    title: '文档07',
    summary: '负责人：甲；适用范围：第一版。',
    created_at: '2026-03-01T09:00:00+08:00',
    claim_version: 1,
    ...over,
  }
}

function side(version: number, over: Partial<FactCompareSide> = {}): FactCompareSide {
  const base: FactCompareSide = {
    fact_id: 'f_doc',
    current_claim_version: 2,
    requested_claim_version: version,
    claim_version: version,
    claim_version_known: true,
    assertion: fact({
      claim_version: version,
      title: `文档07 第${version}版`,
      summary: `第${version}版摘要`,
      source_ref: version === 1 ? 'sample/doc-a/revisions/1' : undefined,
      effective_at: version === 2 ? '2026-03-14T09:00:00+08:00' : undefined,
    }),
    withdrawn: false,
    times: {
      observed_at: version === 1 ? '2026-03-23T10:00:00+08:00' : '2026-03-20T10:00:00+08:00',
      first_created_at: '2026-03-01T09:00:00+08:00',
      entered_at: version === 1 ? '2026-03-23T10:05:00+08:00' : '2026-03-20T10:05:00+08:00',
      declared_at: version === 1 ? '2026-03-23T09:55:00+08:00' : '2026-03-20T09:55:00+08:00',
      ...(version === 2 ? { effective_at: '2026-03-14T09:00:00+08:00' } : {}),
    },
    evidence: [],
    reviews: [],
    review_attempts: [],
    history: { query: '/api/facts/f_doc/history', versions: [1, 2], entries: 2 },
    links: [],
  }
  return { ...base, ...over }
}

function direct(over: Partial<FactCompareDirect> = {}): FactCompareDirect {
  return {
    shared: [],
    left_only: [],
    right_only: [],
    shared_count: 0,
    left_only_count: 0,
    right_only_count: 0,
    truncated: false,
    note: '',
    ...over,
  }
}

function directWith(shared: FactCompareMention[], over: Partial<FactCompareDirect> = {}): FactCompareDirect {
  return direct({ shared, shared_count: shared.length, ...over })
}

function revisions(over: Partial<FactRevisionsResult> = {}): FactRevisionsResult {
  return {
    fact_id: 'f_doc',
    current_claim_version: 2,
    versions: [side(1), side(2)],
    direct_references: direct(),
    read_at: '2026-03-26T08:00:00+08:00',
    snapshot_version: { epoch: 'e', seq: 7 },
    ...over,
  }
}

function mention(
  over: Partial<FactCompareMention> & Pick<FactCompareMention, 'record_type' | 'record_id'>,
): FactCompareMention {
  return { fields: [], targets: ['left', 'right'], ...over }
}

test('versions stay in read order and the current version is marked by version identity', () => {
  const rows = revisionVersionRows(revisions(), (iso) => `t:${iso}`)
  assert.deepEqual(rows.map((r) => r.claimVersion), [1, 2])
  assert.deepEqual(rows.map((r) => r.isCurrent), [false, true])
  assert.deepEqual(rows.map((r) => r.claimVersionKnown), [true, true])
  assert.equal(rows[0].key, 'f_doc\u0000v1')
  assert.equal(rows[1].key, 'f_doc\u0000v2')
  // The helper never sorts: it keeps the order the read returned.
  const outOfOrder = revisionVersionRows(revisions({ versions: [side(2), side(1)] }))
  assert.deepEqual(outOfOrder.map((r) => r.claimVersion), [2, 1])
  // Titles never decide order or the current marker.
  const retitled = revisionVersionRows(
    revisions({
      versions: [
        side(1, { assertion: fact({ title: '标题 Z' }) }),
        side(2, { assertion: fact({ title: '标题 A' }) }),
      ],
    }),
  )
  assert.deepEqual(retitled.map((r) => r.titleText), ['标题 Z', '标题 A'])
  assert.deepEqual(retitled.map((r) => r.isCurrent), [false, true])
  // A version slot that is the current number still carries the current marker
  // and its content-unknown state; its unknown lines are kept.
  const unknownCurrent = revisionVersionRows(
    revisions({
      current_claim_version: 3,
      versions: [
        side(3, {
          claim_version_known: false,
          assertion: undefined,
          unknown: ['本快照的历史中没有断言 v3 的记录，不能显示该版本内容'],
        }),
      ],
    }),
  )
  assert.equal(unknownCurrent[0].isCurrent, true)
  assert.equal(unknownCurrent[0].claimVersionKnown, false)
  assert.deepEqual(unknownCurrent[0].unknownLines, ['本快照的历史中没有断言 v3 的记录，不能显示该版本内容'])
})

test('effective date is 未提供 without one and 未知 for an unknown version; never borrowed from observation', () => {
  const rows = revisionVersionRows(revisions())
  const v1 = rows[0]
  // v1 exists and has observed/entered/declared clocks, but no effective_at.
  assert.equal(v1.effectiveKind, 'not_provided')
  assert.equal(v1.effectiveText, '未提供')
  assert.notEqual(v1.effectiveText, v1.observedText)
  assert.notEqual(v1.effectiveText, v1.enteredText)
  assert.notEqual(v1.effectiveText, v1.declaredText)
  assert.equal(v1.observedText, '2026-03-23T10:00:00+08:00')
  assert.equal(v1.firstCreatedText, '2026-03-01T09:00:00+08:00')
  assert.equal(v1.enteredText, '2026-03-23T10:05:00+08:00')
  assert.equal(v1.declaredText, '2026-03-23T09:55:00+08:00')
  assert.equal(v1.sourceRefText, 'sample/doc-a/revisions/1')
  assert.equal(v1.titleText, '文档07 第1版')
  assert.equal(v1.summaryText, '第1版摘要')
  const v2 = rows[1]
  assert.equal(v2.effectiveKind, 'provided')
  assert.equal(v2.effectiveText, '2026-03-14T09:00:00+08:00')
  assert.equal(v2.sourceRefText, '来源未记录')
  assert.equal(v2.titleText, '文档07 第2版')
  assert.equal(v2.summaryText, '第2版摘要')
  // A stored source_ref is shown as recorded, and summary truncation is flagged
  // without being treated as claim content.
  assert.equal(
    revisionVersionRows(
      revisions({
        versions: [
          side(1, {
            assertion: fact({ source_ref: 'sample/doc-a/revisions/9', summary: '截断前缀…', summary_truncated: true }),
          }),
        ],
      }),
    )[0].summaryTruncated,
    true,
  )
  assert.equal(
    revisionVersionRows(revisions({ versions: [side(1, { assertion: fact({ summary: '' }) })] }))[0].summaryText,
    '（摘要为空）',
  )
  // Unknown version: 未知 even though the read also carries clocks.
  const unknown = revisionVersionRows(
    revisions({
      versions: [
        side(9, {
          claim_version_known: false,
          assertion: undefined,
          times: {
            observed_at: '2026-03-23T10:00:00+08:00',
            entered_at: '2026-03-23T10:05:00+08:00',
            unknown: ['本快照的历史中没有断言 v9 的记录'],
          },
        }),
      ],
    }),
  )[0]
  assert.equal(unknown.effectiveKind, 'unknown')
  assert.equal(unknown.effectiveText, '未知')
  assert.equal(unknown.sourceRefText, '未知')
  assert.notEqual(unknown.effectiveText, unknown.observedText)
  // The same rule drives the compare side card.
  assert.equal(
    compareEffectiveDateText({ assertion: undefined, times: { observed_at: '2026-03-23T10:00:00+08:00' } }),
    '未知',
  )
  assert.equal(
    compareEffectiveDateText({ assertion: fact(), times: { observed_at: '2026-03-23T10:00:00+08:00' } }),
    '未提供',
  )
  // A withheld read carries no readable assertion content: the version's
  // effective date and origin are unknown, and its title/summary are not shown.
  const withheld = revisionVersionRows(
    revisions({
      versions: [
        side(1, {
          assertion: fact({ withheld: { reason: 'withdrawn', note: '本次读取未展示正文：该记录已撤回' } }),
          times: { effective_at: '2026-03-14T09:00:00+08:00' },
        }),
      ],
    }),
  )[0]
  assert.equal(withheld.effectiveText, '未知')
  assert.equal(withheld.sourceRefText, '未知')
  assert.equal(withheld.titleText, '')
  assert.equal(withheld.summaryText, '')
  assert.equal(withheld.withheldText, '本次读取未展示正文：该记录已撤回')
})

test('notes are grouped by the assertion version recorded for this fact', () => {
  const shared = [
    mention({
      record_type: 'notebook',
      record_id: 'notebook:commander@v3',
      label: '指挥官笔记 v3',
      by: 'commander',
      text: '旧笔记：文档07 负责人甲',
      version: 3,
      at: '2026-03-26T08:00:00+08:00',
      claim_versions: { f_doc: 1 },
      record_versions: { f_doc: 4 },
      fields: ['fact_claim_versions/fact_versions'],
    }),
    mention({
      record_type: 'intent_note',
      record_id: 'in_origin#note[0]',
      label: '意图笔记（核对）',
      text: '这条笔记读了第二版',
      at: '2026-03-24T08:00:00+08:00',
      claim_versions: { f_doc: 2 },
      fields: ['notes[0].ref_fact_ids'],
    }),
    mention({
      record_type: 'intent_note',
      record_id: 'in_origin#note[1]',
      text: '没有记录版本的笔记',
      claim_versions: {},
      fields: ['notes[1].ref_fact_ids'],
    }),
    mention({
      record_type: 'notebook',
      record_id: 'notebook:commander@v9',
      text: '记录了不存在的版本',
      version: 9,
      claim_versions: { f_doc: 9 },
      fields: ['fact_claim_versions'],
    }),
  ]
  const groups = revisionNoteGroups(revisions({ direct_references: directWith(shared) }))
  assert.deepEqual(groups.map((g) => g.key), ['version:1', 'version:2', 'unrecorded', 'missing:9'])
  assert.deepEqual(groups.map((g) => g.kind), ['version', 'version', 'unrecorded', 'missing'])
  assert.equal(groups[0].label, '引用断言 v1（旧版本）')
  assert.equal(groups[1].label, '引用断言 v2（当前）')
  assert.deepEqual(groups[0].rows.map((r) => r.recordID), ['notebook:commander@v3'])
  assert.deepEqual(groups[1].rows.map((r) => r.recordID), ['in_origin#note[0]'])
  assert.equal(groups[0].rows[0].referencedVersion, 1)
  // Absent version: exact explicit group, not folded into any version group.
  assert.equal(groups[2].label, '引用断言版本未记录')
  assert.equal(groups[2].referencedVersion, undefined)
  assert.deepEqual(groups[2].rows.map((r) => r.recordID), ['in_origin#note[1]'])
  // Named version not in the read: explicit "不存在" group, kept, not dropped.
  assert.equal(groups[3].label, '引用断言版本不存在：v9')
  assert.equal(groups[3].referencedVersion, 9)
  assert.deepEqual(groups[3].rows.map((r) => r.recordID), ['notebook:commander@v9'])
  // Total rows equal total notes: nothing was dropped.
  assert.equal(groups.reduce((n, g) => n + g.rows.length, 0), 4)

  // A note that only names ANOTHER fact id is not merged into this fact's v2
  // group: same version number, different fact ID.
  const otherFact = mention({
    record_type: 'intent_note',
    record_id: 'in_other#note[0]',
    label: '文档07',
    text: '同名标题',
    claim_versions: { f_other: 2 },
    fields: ['notes[0].ref_fact_ids'],
  })
  const sameVersion = mention({
    record_type: 'intent_note',
    record_id: 'in_origin#note[2]',
    label: '文档07',
    text: '同名标题',
    claim_versions: { f_doc: 2 },
    fields: ['notes[0].ref_fact_ids'],
  })
  const otherGroups = revisionNoteGroups(revisions({ direct_references: directWith([otherFact, sameVersion]) }))
  assert.deepEqual(otherGroups.map((g) => g.key), ['version:2', 'unrecorded'])
  assert.deepEqual(otherGroups[0].rows.map((r) => r.recordID), ['in_origin#note[2]'])
  assert.deepEqual(otherGroups[1].rows.map((r) => r.recordID), ['in_other#note[0]'])
})

test('note rows show writer, written time, note version and text with gaps named', () => {
  const notebook = mention({
    record_type: 'notebook',
    record_id: 'notebook:commander@v3',
    label: '指挥官笔记 v3',
    by: 'commander',
    text: '旧笔记正文\n- 文档07：负责人甲',
    version: 3,
    at: '2026-03-26T08:00:00+08:00',
    claim_versions: { f_doc: 1 },
    record_versions: { f_doc: 4 },
    intent_id: 'in_origin',
    fields: ['fact_claim_versions/fact_versions'],
  })
  const bare = mention({
    record_type: 'intent_note',
    record_id: 'in_origin#note[0]',
    text: '意图笔记正文',
    at: '2026-03-24T08:00:00+08:00',
    claim_versions: { f_doc: 2 },
    fields: ['notes[0].ref_fact_ids'],
  })
  const missing = mention({
    record_type: 'notebook',
    record_id: 'notebook:commander@v1',
    text: '',
    version: 1,
    claim_versions: { f_doc: 1 },
    fields: ['fact_claim_versions'],
  })
  const format = (iso: string) => `T(${iso})`
  const groups = revisionNoteGroups(revisions({ direct_references: directWith([notebook, bare, missing]) }), format)
  const row = groups[0].rows[0]
  assert.equal(row.typeLabel, '指挥官笔记')
  assert.equal(row.authorText, 'commander')
  assert.equal(row.writtenText, 'T(2026-03-26T08:00:00+08:00)')
  assert.equal(row.noteVersionText, '笔记版本 v3')
  assert.equal(row.text, '旧笔记正文\n- 文档07：负责人甲')
  assert.equal(row.textLabel, '笔记正文')
  assert.equal(row.claimVersionText, 'f_doc@v1')
  assert.equal(row.recordVersionText, 'f_doc@4')
  assert.equal(row.intentID, 'in_origin')
  const note = groups[1].rows[0]
  assert.equal(note.typeLabel, '意图笔记')
  assert.equal(note.authorText, '作者未记录')
  assert.equal(note.text, '意图笔记正文')
  assert.equal(note.writtenText, 'T(2026-03-24T08:00:00+08:00)')
  assert.equal(note.noteVersionText, '')
  const gap = groups[0].rows[1]
  assert.equal(gap.recordID, 'notebook:commander@v1')
  assert.equal(gap.authorText, '作者未记录')
  assert.equal(gap.writtenText, '时间未记录')
  assert.equal(gap.text, '')
  assert.equal(gap.noteVersionText, '笔记版本 v1')
  // Absent claim/record version maps are named, not guessed.
  const noMap = mention({
    record_type: 'intent_note',
    record_id: 'in_origin#note[9]',
    text: 'x',
    fields: ['notes[9].ref_fact_ids'],
  })
  const bareGroups = revisionNoteGroups(revisions({ direct_references: directWith([noMap]) }))
  assert.equal(bareGroups[0].rows[0].claimVersionText, '引用断言版本未记录')
  assert.equal(bareGroups[0].rows[0].recordVersionText, '未记录')
  assert.equal(revisionClaimVersionsText({ f_doc: 2, f_other: 1 }), 'f_doc@v2、f_other@v1')
  assert.equal(revisionClaimVersionsText(undefined), '引用断言版本未记录')
  assert.equal(revisionRecordVersionsText({ f_doc: 4 }), 'f_doc@4')
  assert.equal(revisionRecordVersionsText(undefined), '未记录')
})

test('same label or same title records stay separate; keys use record type and record id', () => {
  const first = mention({
    record_type: 'notebook',
    record_id: 'notebook:commander@v1',
    label: '文档07',
    text: '同名正文',
    claim_versions: { f_doc: 1 },
    fields: ['fact_claim_versions'],
  })
  const second = mention({
    record_type: 'notebook',
    record_id: 'notebook:commander@v2',
    label: '文档07',
    text: '同名正文',
    claim_versions: { f_doc: 1 },
    fields: ['fact_claim_versions'],
  })
  const sameIDDifferentType = mention({
    record_type: 'intent_note',
    record_id: 'notebook:commander@v1',
    label: '文档07',
    text: '同名正文',
    claim_versions: { f_doc: 1 },
    fields: ['notes[0].ref_fact_ids'],
  })
  const groups = revisionNoteGroups(revisions({ direct_references: directWith([first, second, sameIDDifferentType]) }))
  assert.equal(groups.length, 1)
  assert.deepEqual(groups[0].rows.map((r) => r.key), [
    'notebook\u0000notebook:commander@v1',
    'notebook\u0000notebook:commander@v2',
    'intent_note\u0000notebook:commander@v1',
  ])
  // Direct mentions are deduped only by record identity: the same record in two
  // lists appears once, while a same-labelled record with another id stays.
  const shared = [mention({ record_type: 'intent', record_id: 'in_a', label: '同名意图', fields: ['from_fact_ids'], claim_versions: { f_doc: 1 } })]
  const left = [
    shared[0],
    mention({ record_type: 'intent', record_id: 'in_b', label: '同名意图', fields: ['from_fact_ids'], claim_versions: { f_doc: 2 } }),
  ]
  const mentions = revisionDirectMentions(direct({ shared, left_only: left }))
  assert.deepEqual(mentions.map((m) => m.record_id), ['in_a', 'in_b'])
})

test('non-note references are all listed separately, with handoff text and claim/record versions kept', () => {
  const shared = [
    mention({
      record_type: 'notebook',
      record_id: 'notebook:commander@v1',
      by: 'commander',
      text: '笔记正文',
      version: 1,
      claim_versions: { f_doc: 1 },
      fields: ['fact_claim_versions'],
    }),
    mention({
      record_type: 'intent',
      record_id: 'in_origin',
      label: '产出意图',
      at: '2026-03-01T09:00:00+08:00',
      claim_versions: { f_doc: 1 },
      fields: ['from_fact_ids'],
      intent_id: 'in_origin',
    }),
    mention({
      record_type: 'handoff',
      record_id: 'in_origin#handoff',
      label: '执行者交接（v2）',
      at: '2026-03-02T09:00:00+08:00',
      text: '接班核对',
      claim_versions: { f_doc: 2 },
      record_versions: { f_doc: 5 },
      fields: ['facts'],
      intent_id: 'in_origin',
    }),
    mention({ record_type: 'goal', record_id: 'g_1', label: '目标完成回执', claim_versions: { f_doc: 2 }, fields: ['from'] }),
    mention({
      record_type: 'run',
      record_id: 'r_1',
      label: '运行冻结输入（记录版本）',
      record_versions: { f_doc: 6 },
      fields: ['premise_versions'],
      intent_id: 'in_origin',
    }),
    mention({ record_type: 'playbook', record_id: 'pb_1', label: '打法', claim_versions: { f_doc: 1 }, fields: ['from_fact_ids'] }),
    mention({
      record_type: 'playbook_confirmation',
      record_id: 'pb_1#confirmation[0]',
      label: '打法确认回执',
      claim_versions: { f_doc: 1 },
      fields: ['from_fact_ids'],
    }),
    mention({
      record_type: 'review',
      record_id: 'rv_1',
      label: '核验记录（pass）',
      claim_versions: { f_doc: 2 },
      fields: ['fact_id/claim_version'],
    }),
  ]
  const data = revisions({ direct_references: directWith(shared) })
  const others = revisionOtherReferences(data, (iso) => `T(${iso})`)
  assert.deepEqual(others.map((r) => r.mention.record_type), [
    'intent',
    'handoff',
    'goal',
    'run',
    'playbook',
    'playbook_confirmation',
    'review',
  ])
  assert.equal(others.some((r) => r.mention.record_type === 'notebook'), false)
  const handoff = others.find((r) => r.mention.record_type === 'handoff')!
  assert.equal(handoff.typeLabel, '执行者交接')
  assert.equal(handoff.text, '接班核对')
  assert.equal(handoff.textLabel, '交接说明')
  assert.equal(handoff.claimVersionText, 'f_doc@v2')
  assert.equal(handoff.recordVersionText, 'f_doc@5')
  assert.equal(handoff.atText, 'T(2026-03-02T09:00:00+08:00)')
  assert.equal(handoff.intentID, 'in_origin')
  const run = others.find((r) => r.mention.record_type === 'run')!
  assert.equal(run.recordVersionText, 'f_doc@6')
  assert.equal(run.claimVersionText, '引用断言版本未记录')
  assert.equal(run.typeLabel, '运行冻结输入')
  const review = others.find((r) => r.mention.record_type === 'review')!
  assert.equal(review.claimVersionText, 'f_doc@v2')
  assert.equal(review.fieldsText, 'fact_id/claim_version')
  // Notes and other references together cover every record the read returned,
  // and notes contain only the note-like records.
  const groups = revisionNoteGroups(data)
  assert.deepEqual(groups.map((g) => g.key), ['version:1'])
  assert.deepEqual(groups[0].rows.map((r) => r.recordID), ['notebook:commander@v1'])
  assert.equal(groups.reduce((n, g) => n + g.rows.length, 0) + others.length, shared.length)
})

test('the fact panel mounts the revision view and the client reads /revisions', async () => {
  const panel = await readFile(
    fileURLToPath(new URL('../src/components/graph/GraphNodePanel.tsx', import.meta.url)),
    'utf8',
  )
  const component = await readFile(fileURLToPath(new URL('../src/components/FactRevisions.tsx', import.meta.url)), 'utf8')
  const helper = await readFile(fileURLToPath(new URL('../src/lib/fact-revisions.ts', import.meta.url)), 'utf8')
  const apiSource = await readFile(fileURLToPath(new URL('../src/lib/api.ts', import.meta.url)), 'utf8')
  const panelCompare = panel.match(/<FactCompare[\s\S]{0,200}\/>/)?.[0] ?? ''
  const panelRevisions = panel.match(/<FactRevisions[\s\S]{0,120}\/>/)?.[0] ?? ''
  assert.ok(panelRevisions, 'FactRevisions is mounted in the fact panel')
  assert.ok(panelCompare, 'FactCompare is still mounted in the fact panel')
  assert.ok(panel.indexOf('<FactCompare') < panel.indexOf('<FactRevisions'), 'the revision view sits near FactCompare')
  assert.match(panelRevisions, /fact=\{detailFact\}/)
  assert.match(panelRevisions, /key=\{detailFact\.id\}/)
  assert.match(apiSource, /factRevisions:\s*\(id: string\) =>[\s\S]{0,220}\/api\/facts\/\$\{encodeURIComponent\(id\)\}\/revisions/)
  assert.match(component, /api\.factRevisions\(fact\.id\)/)
  // The read sits behind the toggle, not a mount effect; labels are explicit.
  assert.match(component, /aria-expanded=\{open\}/)
  assert.match(component, /修订对照/)
  assert.match(component, /生效日/)
  // Explicit gap group labels live in the pure helper the view renders.
  assert.match(helper, /引用断言版本未记录/)
  assert.match(helper, /引用断言版本不存在/)
})

// The toggle is the only thing that reads /revisions: mounting the fact panel
// (and sections that only stub some API methods) must not fire it, and opening
// once must show the versions, the note groups and the other references.
test('修订对照 loads only on open and renders versions, note groups and other references', async () => {
  const React = (await import('react')).default
  const { act, create } = await import('react-test-renderer')
  const { createTestServer } = await import('./helpers/vite.ts')
  const server = await createTestServer({ root: fileURLToPath(new URL('..', import.meta.url)) })
  const originalWindow = Object.getOwnPropertyDescriptor(globalThis, 'window')
  const originalDocument = Object.getOwnPropertyDescriptor(globalThis, 'document')
  let renderer: any
  try {
    const { FactRevisions } = await server.ssrLoadModule('/src/components/FactRevisions.tsx')
    const { api } = await server.ssrLoadModule('/src/lib/api.ts')
    const { fmtTime } = await server.ssrLoadModule('/src/lib/format.ts')
    const fixture = revisions({
      direct_references: directWith([
        mention({
          record_type: 'notebook',
          record_id: 'notebook:commander@v3',
          label: '指挥官笔记 v3',
          by: 'commander',
          text: '旧笔记：文档07 负责人甲',
          version: 3,
          at: '2026-03-26T08:00:00+08:00',
          claim_versions: { f_doc: 1 },
          record_versions: { f_doc: 4 },
          fields: ['fact_claim_versions/fact_versions'],
        }),
        mention({
          record_type: 'intent_note',
          record_id: 'in_origin#note[0]',
          label: '意图笔记（核对）',
          text: '没有记录版本的笔记',
          claim_versions: {},
          fields: ['notes[0].ref_fact_ids'],
        }),
        mention({
          record_type: 'notebook',
          record_id: 'notebook:commander@v9',
          text: '记录了不存在的版本',
          version: 9,
          claim_versions: { f_doc: 9 },
          fields: ['fact_claim_versions'],
        }),
        mention({
          record_type: 'intent_note',
          record_id: 'in_origin#note[2]',
          text: '这条笔记读了第二版',
          claim_versions: { f_doc: 2 },
          fields: ['notes[2].ref_fact_ids'],
        }),
        mention({
          record_type: 'handoff',
          record_id: 'in_origin#handoff',
          label: '执行者交接（v2）',
          at: '2026-03-02T09:00:00+08:00',
          text: '接班核对',
          claim_versions: { f_doc: 2 },
          record_versions: { f_doc: 5 },
          fields: ['facts'],
          intent_id: 'in_origin',
        }),
      ], { truncated: true }),
    })
    let reads = 0
    api.factRevisions = async (id: string) => {
      reads += 1
      assert.equal(id, 'f_doc')
      return fixture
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
      renderer = create(React.createElement(FactRevisions, { fact: fact() }))
    })
    await flush()
    assert.equal(reads, 0, 'mounting the section must not call the revisions API')
    // Compare text content, not JSON: JSX interpolations (`当前断言 v{n}`) are
    // separate text children in the serialized tree.
    const textOf = (node: any): string => {
      if (node == null) return ''
      if (typeof node === 'string') return node
      if (Array.isArray(node)) return node.map(textOf).join('')
      return textOf(node.children)
    }
    const closedText = textOf(renderer.toJSON())
    assert.ok(closedText.includes('文档修订对照'))
    assert.equal(closedText.includes('旧笔记：文档07 负责人甲'), false)
    const toggle = () =>
      renderer.root.findAllByType('button').find((node: any) => {
        const text = String(node.children.join(''))
        return text === '修订对照' || text === '收起修订对照'
      })
    const t0 = toggle()
    assert.ok(t0, 'the 修订对照 toggle renders')
    assert.equal(t0.props['aria-expanded'], false)
    await act(async () => { t0.props.onClick() })
    await flush()
    assert.equal(reads, 1)
    assert.equal(toggle().props['aria-expanded'], true)
    const rendered = textOf(renderer.toJSON())
    for (const text of [
      '当前断言 v2',
      '断言 v1',
      '断言 v2',
      '当前',
      '旧版本',
      '笔记与引用版本',
      '来源',
      'sample/doc-a/revisions/1',
      '来源未记录',
      '生效日',
      '未提供',
      '观察',
      '首次创建',
      '该版入账',
      '该版声明',
      '引用断言 v1（旧版本）',
      '引用断言 v2（当前）',
      '引用断言版本未记录',
      '引用断言版本不存在：v9',
      '指挥官笔记',
      'commander',
      '作者未记录',
      '旧笔记：文档07 负责人甲',
      '没有记录版本的笔记',
      '记录了不存在的版本',
      '这条笔记读了第二版',
      '笔记版本 v3',
      'f_doc@v1',
      'f_doc@4',
      '记录版本（不是断言版本）',
      '其他直接引用',
      '直接引用被截断',
      '执行者交接',
      '接班核对',
      fmtTime('2026-03-14T09:00:00+08:00'),
    ]) {
      assert.ok(rendered.includes(text), `expected revision output to include: ${text}`)
    }
    // Closing hides the material; reopening uses the cached read rather than
    // fetching again.
    await act(async () => { toggle().props.onClick() })
    assert.equal(textOf(renderer.toJSON()).includes('旧笔记：文档07 负责人甲'), false)
    assert.equal(reads, 1, 'reopening uses the cached read; it does not fetch again')
  } finally {
    if (renderer) await act(async () => { renderer.unmount() })
    if (originalWindow) Object.defineProperty(globalThis, 'window', originalWindow)
    else Reflect.deleteProperty(globalThis, 'window')
    if (originalDocument) Object.defineProperty(globalThis, 'document', originalDocument)
    else Reflect.deleteProperty(globalThis, 'document')
    await server.close()
  }
})
