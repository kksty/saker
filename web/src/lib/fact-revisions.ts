// Helpers for the 文档修订对照 (fact revision) view of the fact detail panel.
//
// The server read (GET /api/facts/{id}/revisions) returns the assertion versions
// oldest-to-newest in read order plus every record whose own fields name the
// fact (the commander notebook among them). This module only arranges that
// material for reading:
//
//   - versions keep the read order and mark the current version; it never sorts
//     or merges rows by title;
//   - a note is grouped strictly by the assertion version recorded for THIS fact
//     id (`claim_versions[fact_id]`): an absent version goes to its own
//     "未记录" group, a version missing from the read keeps its own explicit
//     "不存在" group instead of being folded into a nearby version;
//   - author, written time, note version and note text are shown as recorded,
//     with gaps named ("作者未记录"/"时间未记录"), never inferred;
//   - records that are not notes stay in the other-references list, keyed by
//     record type + record id.
//
// Nothing here decides whether a note still applies, and nothing fills an
// effective date from observation or ledger-entry clocks.
import type {
  FactCompareDirect,
  FactCompareMention,
  FactCompareSide,
  FactRevisionsResult,
} from './types.ts'
import type { CompareEffectiveDate } from './fact-compare.ts'
import {
  compareEffectiveDate,
  compareEffectiveDateText,
  compareMentionAuthorText,
  compareMentionFieldsText,
  compareMentionIsNoteLike,
  compareMentionKey,
  compareMentionNoteVersionText,
  compareMentionTextLabel,
  compareMentionWrittenAtText,
  compareRecordTypeLabel,
  compareSideUnknownLines,
} from './fact-compare.ts'

export type RevisionTextFormat = (iso: string) => string
const identityFormat: RevisionTextFormat = (iso) => iso

export interface RevisionVersionRow {
  key: string
  factID: string
  claimVersion: number
  claimVersionKnown: boolean
  /** The version named by `current_claim_version` (identity, not a content verdict). */
  isCurrent: boolean
  sourceRefText: string
  effectiveKind: CompareEffectiveDate['kind']
  effectiveText: string
  observedText: string
  firstCreatedText: string
  enteredText: string
  declaredText: string
  unknownLines: string[]
  titleText: string
  summaryText: string
  summaryTruncated: boolean
  /** Set only when the read withheld this version's content; title/summary are empty then. */
  withheldText: string
  side: FactCompareSide
}

export interface RevisionNoteRow {
  key: string
  mention: FactCompareMention
  typeLabel: string
  recordID: string
  authorText: string
  writtenText: string
  noteVersionText: string
  text: string
  textLabel: string
  /** All `claim_versions` entries recorded on the note, or an explicit unknown. */
  claimVersionText: string
  /** All `record_versions` entries recorded on the note, or an explicit unknown. */
  recordVersionText: string
  intentID?: string
  /** The assertion version this note recorded for this fact, when it recorded one. */
  referencedVersion?: number
}

export interface RevisionNoteGroup {
  key: string
  kind: 'version' | 'unrecorded' | 'missing'
  referencedVersion?: number
  label: string
  note: string
  rows: RevisionNoteRow[]
}

export interface RevisionOtherRow {
  key: string
  mention: FactCompareMention
  typeLabel: string
  recordID: string
  label: string
  fieldsText: string
  atText: string
  /** Only when the record itself carried a writer (e.g. a notebook); otherwise empty. */
  authorText: string
  text: string
  textLabel: string
  claimVersionText: string
  recordVersionText: string
  intentID?: string
}

function compareEntryOrder([a]: [string, number], [b]: [string, number]): number {
  return a < b ? -1 : a > b ? 1 : 0
}

/** `claim_versions` as "id@vN" pairs, or an explicit unknown. */
export function revisionClaimVersionsText(map: Record<string, number> | undefined): string {
  const entries = Object.entries(map ?? {}).sort(compareEntryOrder)
  if (entries.length === 0) return '引用断言版本未记录'
  return entries.map(([id, version]) => `${id}@v${version}`).join('、')
}

/** `record_versions` as "id@N" pairs (ledger record revisions, not assertion versions). */
export function revisionRecordVersionsText(map: Record<string, number> | undefined): string {
  const entries = Object.entries(map ?? {}).sort(compareEntryOrder)
  if (entries.length === 0) return '未记录'
  return entries.map(([id, version]) => `${id}@${version}`).join('、')
}

function revisionSourceRefText(side: FactCompareSide): string {
  const assertion = side.assertion
  if (!assertion || assertion.withheld) return '未知'
  const sourceRef = assertion.source_ref?.trim()
  return sourceRef ? sourceRef : '来源未记录'
}

/**
 * Version rows in the read's own order (the server returns oldest-to-newest
 * assertion version). The helper deliberately does not sort: the read order is
 * the material the operator compares. `current` is marked by version identity.
 */
export function revisionVersionRows(
  data: Pick<FactRevisionsResult, 'fact_id' | 'current_claim_version' | 'versions'>,
  format: RevisionTextFormat = identityFormat,
): RevisionVersionRow[] {
  const versions = data.versions ?? []
  return versions.map((side) => {
    const assertion = side.assertion
    const effective = compareEffectiveDate(side)
    const withheldText = assertion?.withheld
      ? assertion.withheld.note?.trim() || assertion.withheld.reason
      : ''
    return {
      key: `${side.fact_id || data.fact_id}\u0000v${side.claim_version}`,
      factID: side.fact_id || data.fact_id,
      claimVersion: side.claim_version,
      claimVersionKnown: side.claim_version_known !== false,
      isCurrent: side.claim_version === data.current_claim_version,
      sourceRefText: revisionSourceRefText(side),
      effectiveKind: effective.kind,
      effectiveText: compareEffectiveDateText(side, format),
      observedText: side.times?.observed_at ? format(side.times.observed_at) : '未知',
      firstCreatedText: side.times?.first_created_at ? format(side.times.first_created_at) : '未知',
      enteredText: side.times?.entered_at ? format(side.times.entered_at) : '未知',
      declaredText: side.times?.declared_at ? format(side.times.declared_at) : '未知',
      unknownLines: compareSideUnknownLines(side),
      titleText: assertion && !assertion.withheld ? assertion.title || '（无标题）' : '',
      summaryText: assertion && !assertion.withheld ? assertion.summary || '（摘要为空）' : '',
      summaryTruncated: Boolean(assertion?.summary_truncated),
      withheldText,
      side,
    }
  })
}

/**
 * Every record the revisions read returned, in read order. Deduplication uses
 * only the record's own identity (record type + record id), never its label,
 * title or text; two same-named records stay separate rows.
 */
export function revisionDirectMentions(
  direct: Pick<FactCompareDirect, 'shared' | 'left_only' | 'right_only'> | undefined,
): FactCompareMention[] {
  const out: FactCompareMention[] = []
  const seen = new Set<string>()
  const rows = [...(direct?.shared ?? []), ...(direct?.left_only ?? []), ...(direct?.right_only ?? [])]
  for (const mention of rows) {
    if (!mention || typeof mention.record_type !== 'string' || typeof mention.record_id !== 'string') continue
    const key = compareMentionKey(mention)
    if (seen.has(key)) continue
    seen.add(key)
    out.push(mention)
  }
  return out
}

function revisionNoteRow(mention: FactCompareMention, format: RevisionTextFormat): RevisionNoteRow {
  return {
    key: compareMentionKey(mention),
    mention,
    typeLabel: compareRecordTypeLabel(mention.record_type),
    recordID: mention.record_id,
    authorText: compareMentionAuthorText(mention),
    writtenText: compareMentionWrittenAtText(mention, format),
    noteVersionText: compareMentionNoteVersionText(mention),
    text: mention.text ?? '',
    textLabel: compareMentionTextLabel(mention.record_type),
    claimVersionText: revisionClaimVersionsText(mention.claim_versions),
    recordVersionText: revisionRecordVersionsText(mention.record_versions),
    intentID: mention.intent_id,
  }
}

/**
 * Notes grouped by the assertion version they recorded for this fact.
 *
 * Group order: version groups in the read's version order (oldest-to-newest),
 * then the explicit "引用断言版本未记录" group, then one explicit "不存在" group
 * per referenced version this read does not contain. No note is dropped and no
 * note is moved to a version it did not record.
 */
export function revisionNoteGroups(
  data: Pick<FactRevisionsResult, 'fact_id' | 'current_claim_version' | 'versions' | 'direct_references'>,
  format: RevisionTextFormat = identityFormat,
): RevisionNoteGroup[] {
  const factID = data.fact_id
  const versions = data.versions ?? []
  const knownVersions = new Map<number, FactCompareSide>()
  for (const side of versions) {
    if (!knownVersions.has(side.claim_version)) knownVersions.set(side.claim_version, side)
  }
  const byVersion = new Map<number, RevisionNoteRow[]>()
  const missingByVersion = new Map<number, RevisionNoteRow[]>()
  const unrecorded: RevisionNoteRow[] = []

  const notes = revisionDirectMentions(data.direct_references).filter((mention) => compareMentionIsNoteLike(mention))
  for (const mention of notes) {
    const row = revisionNoteRow(mention, format)
    const claimed = mention.claim_versions?.[factID]
    if (claimed && claimed > 0) {
      row.referencedVersion = claimed
      const target = knownVersions.has(claimed) ? byVersion : missingByVersion
      const rows = target.get(claimed)
      if (rows) rows.push(row)
      else target.set(claimed, [row])
    } else {
      unrecorded.push(row)
    }
  }

  const groups: RevisionNoteGroup[] = []
  const emitted = new Set<number>()
  for (const side of versions) {
    const version = side.claim_version
    if (emitted.has(version)) continue
    emitted.add(version)
    const rows = byVersion.get(version)
    if (!rows || rows.length === 0) continue
    const current = version === data.current_claim_version
    const markers: string[] = [current ? '当前' : '旧版本']
    if (!side.claim_version_known) markers.push('内容未知')
    groups.push({
      key: `version:${version}`,
      kind: 'version',
      referencedVersion: version,
      label: `引用断言 v${version}（${markers.join('，')}）`,
      note: `以下笔记记录了引用断言 v${version}；只陈列笔记正文与它记录的版本，不判断笔记是否仍适用。`,
      rows,
    })
  }
  if (unrecorded.length > 0) {
    groups.push({
      key: 'unrecorded',
      kind: 'unrecorded',
      label: '引用断言版本未记录',
      note: '以下笔记提到了这条事实，但没有记录引用的是哪一版断言；保持未记录，不归到任何一版。',
      rows: unrecorded,
    })
  }
  const missingVersions = [...missingByVersion.keys()].sort((a, b) => a - b)
  for (const version of missingVersions) {
    groups.push({
      key: `missing:${version}`,
      kind: 'missing',
      referencedVersion: version,
      label: `引用断言版本不存在：v${version}`,
      note: `以下笔记记录了断言 v${version}，但本次读取的版本列表里没有这个版本；单独保留，不归到相近版本。`,
      rows: missingByVersion.get(version) ?? [],
    })
  }
  return groups
}

/**
 * Direct references that are not notes (intent, handoff, goal, run, playbook,
 * playbook confirmation, review, …). They are listed separately rather than
 * folded into a version group, and are keyed by record type + record id. A
 * handoff's note body is kept and shown by the caller.
 */
export function revisionOtherReferences(
  data: Pick<FactRevisionsResult, 'direct_references'>,
  format: RevisionTextFormat = identityFormat,
): RevisionOtherRow[] {
  return revisionDirectMentions(data.direct_references)
    .filter((mention) => !compareMentionIsNoteLike(mention))
    .map((mention) => ({
      key: compareMentionKey(mention),
      mention,
      typeLabel: compareRecordTypeLabel(mention.record_type),
      recordID: mention.record_id,
      label: mention.label ?? '',
      fieldsText: compareMentionFieldsText(mention),
      atText: mention.at ? format(mention.at) : '',
      authorText: mention.by?.trim() ?? '',
      text: mention.text ?? '',
      textLabel: compareMentionTextLabel(mention.record_type),
      claimVersionText: revisionClaimVersionsText(mention.claim_versions),
      recordVersionText: revisionRecordVersionsText(mention.record_versions),
      intentID: mention.intent_id,
    }))
}
