import type { Event } from './types'

export type ReviewKind = 'tool' | 'model'
export type ReviewState = 'completed' | 'failed' | 'unknown' | 'running' | 'interrupted'
export type ReviewOrder = 'time' | 'tokens'

export interface ReviewEntry {
  key: string
  order: number
  kind: ReviewKind
  label: string
  state: ReviewState
  eventIndex: number
  at: string
  evidence?: string
  elapsedMs?: number
  inputTokens?: number
  outputTokens?: number
  cachedInputTokens?: number
  cacheHitPercent?: number
  requests?: number
  totalTokens: number
}

export interface RunReview {
  entries: ReviewEntry[]
  counts: Record<ReviewState, number>
  totalTokens: number
  reportedCalls: number
}

export const REVIEW_EVIDENCE_LIMIT = 180

export const REVIEW_MODEL_LABEL = '模型调用'

function timestamp(iso?: string): number {
  const value = iso ? Date.parse(iso) : NaN
  return Number.isNaN(value) ? 0 : value
}

export function evidenceText(text?: string): string {
  return (text ?? '').replace(/\s+/g, ' ').trim().slice(0, REVIEW_EVIDENCE_LIMIT)
}

export function cacheHitPercent(inputTokens?: number, cachedInputTokens?: number): number | undefined {
  if (!inputTokens || inputTokens <= 0) return undefined
  if (cachedInputTokens === undefined || cachedInputTokens < 0) return undefined
  return Math.min(100, (cachedInputTokens / inputTokens) * 100)
}

export function fmtReviewElapsed(ms?: number): string {
  if (ms === undefined || ms < 0) return ''
  if (ms < 1000) return `${Math.round(ms)}ms`
  return `${(ms / 1000).toFixed(1)}s`
}

type Call = { index: number; event: Event; paired: boolean }

type RawToolIdentity = {
  tool_call?: { id?: unknown }
  tool_result?: { call_id?: unknown; duration_ms?: unknown }
}

function protocolCallID(event: Event): string | undefined {
  if (event.call_id) return event.call_id
  const raw = event.raw
  if (!raw || typeof raw !== 'object') return undefined
  const payload = raw as RawToolIdentity
  const value = event.kind === 'tool_call' ? payload.tool_call?.id : payload.tool_result?.call_id
  return typeof value === 'string' && value.length > 0 ? value : undefined
}

function protocolDurationMs(event: Event): number | undefined {
  if (event.duration_ms !== undefined && event.duration_ms > 0) return event.duration_ms
  const raw = event.raw
  if (!raw || typeof raw !== 'object') return undefined
  const value = (raw as RawToolIdentity).tool_result?.duration_ms
  const parsed = typeof value === 'number' ? value : typeof value === 'string' ? Number(value) : NaN
  return Number.isFinite(parsed) && parsed > 0 ? parsed : undefined
}

function toolElapsed(call: Call | undefined, result: Event): number | undefined {
  const reported = protocolDurationMs(result)
  if (reported !== undefined) return reported
  if (!call) return undefined
  const start = timestamp(call.event.at)
  const end = timestamp(result.at)
  if (!start || !end || end < start) return undefined
  return end - start
}

function matchCall(
  callsByID: ReadonlyMap<string, Call>,
  callID: string | undefined,
): Call | undefined {
  if (!callID) return undefined
  const call = callsByID.get(callID)
  return call && !call.paired ? call : undefined
}

export function buildRunReview(events: readonly Event[]): RunReview {
  const entries: ReviewEntry[] = []
  const calls: Call[] = []
  const callsByID = new Map<string, Call>()
  let lastTurnEnd = -1
  for (let index = 0; index < events.length; index++) {
    if (events[index].kind === 'turn_ended') lastTurnEnd = index
  }

  for (let index = 0; index < events.length; index++) {
    const event = events[index]
    if (event.kind === 'tool_call') {
      const call: Call = { index, event, paired: false }
      calls.push(call)
      const callID = protocolCallID(event)
      if (callID && !callsByID.has(callID)) callsByID.set(callID, call)
      continue
    }
    if (event.kind === 'tool_result') {
      const call = matchCall(callsByID, protocolCallID(event))
      if (call) call.paired = true
      entries.push({
        key: `tool:${call ? call.index : `result:${index}`}`,
        order: 0,
        kind: 'tool',
        label: event.tool || call?.event.tool || '工具',
        state: event.ok === true ? 'completed' : event.ok === false ? 'failed' : 'unknown',
        eventIndex: index,
        at: event.at || call?.event.at || '',
        evidence: evidenceText(event.text) || undefined,
        elapsedMs: toolElapsed(call, event),
        totalTokens: 0,
      })
      continue
    }
    if (event.kind === 'usage') {
      const input = event.input_tokens
      const output = event.output_tokens
      entries.push({
        key: `usage:${index}`,
        order: 0,
        kind: 'model',
        label: REVIEW_MODEL_LABEL,
        state: 'completed',
        eventIndex: index,
        at: event.at,
        inputTokens: input,
        outputTokens: output,
        cachedInputTokens: event.cached_input_tokens,
        cacheHitPercent: cacheHitPercent(input, event.cached_input_tokens),
        requests: event.usage_requests,
        totalTokens: event.tokens ?? (input ?? 0) + (output ?? 0),
      })
    }
  }

  for (const call of calls) {
    if (call.paired) continue
    entries.push({
      key: `tool:${call.index}`,
      order: 0,
      kind: 'tool',
      label: call.event.tool || '工具',
      state: call.index < lastTurnEnd ? 'interrupted' : 'running',
      eventIndex: call.index,
      at: call.event.at,
      totalTokens: 0,
    })
  }

  entries.sort((a, b) => timestamp(a.at) - timestamp(b.at) || a.eventIndex - b.eventIndex)
  const counts: Record<ReviewState, number> = { completed: 0, failed: 0, unknown: 0, running: 0, interrupted: 0 }
  let totalTokens = 0
  let reportedCalls = 0
  entries.forEach((entry, index) => {
    entry.order = index + 1
    if (entry.kind === 'tool') counts[entry.state] += 1
    else reportedCalls += 1
    totalTokens += entry.totalTokens
  })
  return { entries, counts, totalTokens, reportedCalls }
}

export function orderReviewEntries(entries: readonly ReviewEntry[], order: ReviewOrder): ReviewEntry[] {
  if (order === 'time') return [...entries]
  return entries.toSorted((a, b) => b.totalTokens - a.totalTokens || a.order - b.order)
}
