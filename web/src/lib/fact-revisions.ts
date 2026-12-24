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
  claimVersionText: string
  recordVersionText: string
  intentID?: string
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

export function revisionClaimVersionsText(map: Record<string, number> | undefined): string {
  const entries = Object.entries(map ?? {}).sort(compareEntryOrder)
  if (entries.length === 0) return '引用断言版本未记录'
  return entries.map(([id, version]) => `${id}@v${version}`).join('、')
}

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
