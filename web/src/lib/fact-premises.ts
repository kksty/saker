import { factHref } from './report-trace.ts'
import type { Fact, FactCompareSide, FactPremise } from './types.ts'

export type FactPremiseState = 'unknown' | 'explicit_empty' | 'recorded'

export interface FactPremiseItem {
  fact_id: string
  claim_version: number
  version_label: string
  href: string
}

export interface FactPremisesView {
  state: FactPremiseState
  label: string
  items: FactPremiseItem[]
  invalid: number
}

function validPremise(row: unknown): row is FactPremise {
  if (!row || typeof row !== 'object') return false
  const p = row as { fact_id?: unknown; claim_version?: unknown }
  return (
    typeof p.fact_id === 'string' &&
    p.fact_id.trim() !== '' &&
    typeof p.claim_version === 'number' &&
    Number.isSafeInteger(p.claim_version) &&
    p.claim_version > 0
  )
}

export function premiseVersionLabel(item: Pick<FactPremise, 'fact_id' | 'claim_version'>): string {
  return `${item.fact_id}@v${item.claim_version}`
}

export function factPremisesView(fact: Pick<Fact, 'premises' | 'premises_recorded'> | null | undefined): FactPremisesView {
  const raw = fact?.premises
  const rows = Array.isArray(raw) ? raw : []
  const recorded = fact?.premises_recorded === true
  const seen = new Set<string>()
  const items: FactPremiseItem[] = []
  let invalid = 0
  for (const row of rows) {
    if (!validPremise(row)) {
      invalid += 1
      continue
    }
    const fact_id = row.fact_id.trim()
    const key = `${fact_id}\u0000${row.claim_version}`
    if (seen.has(key)) continue
    seen.add(key)
    items.push({
      fact_id,
      claim_version: row.claim_version,
      version_label: premiseVersionLabel({ fact_id, claim_version: row.claim_version }),
      href: factHref(fact_id, row.claim_version),
    })
  }
  if (raw !== undefined && !Array.isArray(raw)) {
    return { state: 'unknown', label: '未记录推导依据', items: [], invalid: 0 }
  }
  if (items.length > 0) {
    return { state: 'recorded', label: `已记录 ${items.length} 条显式前提`, items, invalid }
  }
  if (recorded) {
    return { state: 'explicit_empty', label: '明确未记前提', items: [], invalid }
  }
  if (invalid > 0) {
    return { state: 'unknown', label: '未记录推导依据', items: [], invalid }
  }
  return { state: 'unknown', label: '未记录推导依据', items: [], invalid: 0 }
}

export interface PremiseVersionDiff {
  fact_id: string
  cited: number
  current?: number
  withdrawn?: boolean
  changed: boolean
}

export function premiseVersionDiffs(
  items: readonly Pick<FactPremise, 'fact_id' | 'claim_version'>[],
  currentFacts: readonly Pick<Fact, 'id' | 'claim_version' | 'withdrawn'>[] | undefined,
): PremiseVersionDiff[] {
  if (!currentFacts || currentFacts.length === 0) return []
  const current = new Map(currentFacts.map((f) => [f.id, f]))
  const out: PremiseVersionDiff[] = []
  for (const item of items) {
    const fact = current.get(item.fact_id)
    if (!fact) continue
    const currentVersion = typeof fact.claim_version === 'number' && fact.claim_version > 0 ? fact.claim_version : undefined
    out.push({
      fact_id: item.fact_id,
      cited: item.claim_version,
      current: currentVersion,
      withdrawn: Boolean(fact.withdrawn),
      changed: Boolean(fact.withdrawn) || (currentVersion !== undefined && currentVersion !== item.claim_version),
    })
  }
  return out
}

export interface ComparePremiseRow {
  fact_id: string
  claim_version: number
  current_claim_version?: number
  state: string
  state_label: string
  version_label: string
  href: string
  note: string
}

export interface CompareSidePremisesView {
  state: 'unknown' | 'explicit_empty' | 'recorded'
  label: string
  note: string
  items: ComparePremiseRow[]
}

export function comparePremiseStateLabel(state: string, currentVersion?: number): string {
  switch (state) {
    case 'current':
      return '当前'
    case 'changed':
      return `当前 v${currentVersion && currentVersion > 0 ? currentVersion : '?'}`
    case 'withdrawn':
      return '当前已撤回'
    case 'missing_fact':
      return '当前记录缺失'
    case 'missing_version':
      return '该版本缺失'
    default:
      return state || '状态未知'
  }
}

export function compareSidePremisesView(
  side: Pick<FactCompareSide, 'premises' | 'premises_recorded' | 'premises_note'> | null | undefined,
): CompareSidePremisesView {
  const raw = side?.premises
  const rows = Array.isArray(raw) ? raw : []
  const items: ComparePremiseRow[] = []
  const seen = new Set<string>()
  for (const row of rows) {
    if (!validPremise(row)) continue
    const fact_id = row.fact_id.trim()
    const key = `${fact_id}\u0000${row.claim_version}`
    if (seen.has(key)) continue
    seen.add(key)
    const current = row.current_claim_version && row.current_claim_version > 0 ? row.current_claim_version : undefined
    items.push({
      fact_id,
      claim_version: row.claim_version,
      current_claim_version: current,
      state: row.state ?? '',
      state_label: comparePremiseStateLabel(row.state ?? '', current),
      version_label: premiseVersionLabel({ fact_id, claim_version: row.claim_version }),
      href: factHref(fact_id, row.claim_version),
      note: row.note?.trim() ?? '',
    })
  }
  const note = side?.premises_note?.trim() ?? ''
  if (items.length > 0) {
    return { state: 'recorded', label: `已记录 ${items.length} 条显式前提`, note, items }
  }
  if (side?.premises_recorded === true) {
    return { state: 'explicit_empty', label: '明确未记前提', note, items: [] }
  }
  return { state: 'unknown', label: '未记录推导依据', note, items: [] }
}
