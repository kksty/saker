import type { Fact, FrontierItem } from './types.ts'

/**
 * One direction's own detail is read from three places that must not be merged
 * into a fourth vocabulary:
 *
 *  - the intent row (status / wait / park / stopped_by / stopped_reason) — 现状 and 等待原因;
 *  - its runs (`purpose == ""`) — 历次运行;
 *  - the facts it declared (`GET /api/intents/{id}`) — 关联证据.
 *
 * The helpers here only count and classify what the server returned. They never
 * decide that a fact is proven: a fact has only two states, active or withdrawn,
 * and the independent review records are read separately. A premise the page did
 * not receive is reported as missing, not as standing.
 */

/** Which gate a fact sits on for this direction. */
export type IntentFactRole = 'premise' | 'declared'

export interface IntentFactRow {
  id: string
  kind: string
  title: string
  /** True when the author/operator withdrew the record. */
  withdrawn: boolean
  version: number
  evidence: number
  role: IntentFactRole
  createdAt: string
}

export interface IntentFactsSummary {
  rows: IntentFactRow[]
  /** `facts_total` from the response; equals `listed` when the server did not say. */
  total: number
  listed: number
  /** Rows the author/operator withdrew. */
  withdrawn: number
  /** Rows still in the ledger (not withdrawn). */
  active: number
  /** Sum of evidence ids across the listed rows (not a project-wide count). */
  evidence: number
  premises: number
  /** Hard premises (from_fact_ids) this page did not receive a row for. */
  missingPremises: string[]
  /** The server holds more rows than this page returned. */
  truncated: boolean
}

/**
 * Classify the facts a direction declared. `premiseIDs` are the direction's hard
 * premises (from_fact_ids): a premise stays a premise even when the direction
 * also declared it, because that is the gate the dispatch reads.
 */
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
  /** Why the fact is not standing — the board appends it as 不存在/已撤回. */
  reason: string
}

export interface PremiseBlockers {
  /** Premises whose fact is missing or withdrawn: an annotation, not a
   *  dispatch blocker. */
  blocked: PremiseBlocker[]
  /** Premises whose assertion version moved after this direction was written. */
  changed: string[]
}

/**
 * The board's frontier row carries blocked premises as `"<id>（<reason>）"` (see
 * board.go: it appends 不存在 / 已撤回), so the detail must split the two:
 * the id is what a link can open, the reason is what the operator reads. A fact
 * that does not exist cannot be opened and stays plain text.
 */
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

/**
 * True when every fact the park recorded has a readiness row that is standing:
 * present in the response and neither missing nor withdrawn. This is the
 * readiness answer behind the console's reopen hint — the facts were corrected,
 * not that a review passed. It is not a global attention reason.
 */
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
