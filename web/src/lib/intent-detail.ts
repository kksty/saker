import type { Fact, FrontierItem } from './types.ts'

export type IntentFactRole = 'premise' | 'declared'

export interface IntentFactRow {
  id: string
  kind: string
  title: string
  withdrawn: boolean
  version: number
  evidence: number
  role: IntentFactRole
  createdAt: string
}

export interface IntentFactsSummary {
  rows: IntentFactRow[]
  total: number
  listed: number
  withdrawn: number
  active: number
  evidence: number
  premises: number
  missingPremises: string[]
  truncated: boolean
}

export function summarizeIntentFacts(
  facts: Fact[],
  opts: { premiseIDs?: string[]; total?: number } = {},
): IntentFactsSummary {
  const premiseIDs = unique(opts.premiseIDs)
  const premise = new Set(premiseIDs)
  const rows: IntentFactRow[] = facts.map((fact) => ({
    id: fact.id,
    kind: fact.kind || 'fact',
    title: fact.title || fact.summary || fact.id,
    withdrawn: Boolean(fact.withdrawn),
    version: fact.claim_version ?? 0,
    evidence: fact.evidence_ids?.length ?? 0,
    role: premise.has(fact.id) ? 'premise' : 'declared',
    createdAt: fact.created_at,
  }))
  const seen = new Set(rows.map((row) => row.id))
  return {
    rows,
    total: Math.max(opts.total ?? rows.length, rows.length),
    listed: rows.length,
    withdrawn: rows.filter((row) => row.withdrawn).length,
    active: rows.filter((row) => !row.withdrawn).length,
    evidence: rows.reduce((sum, row) => sum + row.evidence, 0),
    premises: rows.filter((row) => row.role === 'premise').length,
    missingPremises: premiseIDs.filter((id) => id && !seen.has(id)),
    truncated: (opts.total ?? rows.length) > rows.length,
  }
}

export interface PremiseBlocker {
  id: string
  reason: string
}

export interface PremiseBlockers {
  blocked: PremiseBlocker[]
  changed: string[]
}

export function premiseBlockers(frontier?: FrontierItem): PremiseBlockers {
  const blocked: PremiseBlocker[] = []
  for (const entry of frontier?.blocked_on ?? []) {
    const parsed = parseBlocker(entry)
    if (parsed && !blocked.some((row) => row.id === parsed.id)) blocked.push(parsed)
  }
  return { blocked, changed: unique(frontier?.premise_changed) }
}

function parseBlocker(entry?: string): PremiseBlocker | undefined {
  if (!entry) return undefined
  const match = /^(.*?)（([^（）]*)）$/.exec(entry)
  if (!match) return { id: entry, reason: '' }
  return { id: match[1].trim(), reason: match[2].trim() }
}

function unique(ids?: string[]): string[] {
  const out: string[] = []
  for (const id of ids ?? []) if (id && !out.includes(id)) out.push(id)
  return out
}

export function parkedPremisesReady(
  parkedIDs: string[] | undefined,
  premises: { id: string; status: string }[] | undefined,
): boolean {
  if (!premises) return false
  for (const id of parkedIDs ?? []) {
    const row = premises.find((p) => p.id === id)
    if (!row || row.status === 'missing' || row.status === 'withdrawn') return false
  }
  return true
}
