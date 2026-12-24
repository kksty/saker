import { ApiError, abortSignalFor, projectID } from './api.ts'
import type { RequestOptions } from './api.ts'
import type { Intent, IntentContextRequest } from './types.ts'

export interface IntentContextSelection {
  version: number
  references: string[]
  pins: string[]
  entities: string[]
}

export function intentContextSelection(intent: Intent): IntentContextSelection {
  return {
    version: intent.context_version ?? 0,
    references: [...(intent.context_fact_ids ?? [])],
    pins: [...(intent.pinned_fact_ids ?? [])],
    entities: [...(intent.interest_entity_refs ?? [])],
  }
}

function sameList(a: string[], b: string[]): boolean {
  return a.length === b.length && a.every((value, i) => value === b[i])
}

export function sameContextSelection(a: IntentContextSelection, b: IntentContextSelection): boolean {
  return (
    sameList(a.references, b.references) &&
    sameList(a.pins, b.pins) &&
    sameList(a.entities, b.entities)
  )
}

export function toggleContextID(ids: string[], id: string): string[] {
  return ids.includes(id) ? ids.filter((value) => value !== id) : [...ids, id]
}

export function parseEntityRefs(text: string): string[] {
  const out: string[] = []
  for (const line of text.split(/[\n,，、]/)) {
    const ref = line.trim()
    if (ref && !out.includes(ref)) out.push(ref)
  }
  return out
}

export function formatEntityRefs(entities: string[]): string {
  return entities.join('\n')
}

export function filterContextFacts<T extends { id: string; title: string }>(
  facts: T[],
  query: string,
  limit = 20,
): T[] {
  const needle = query.trim().toLowerCase()
  if (!needle) return facts.slice(0, limit)
  const matches = facts.filter(
    (fact) =>
      fact.id.toLowerCase().includes(needle) ||
      (fact.title ?? '').toLowerCase().includes(needle),
  )
  return matches.slice(0, limit)
}

export function contextFactLabel(id: string, facts: { id: string; title: string }[]): string {
  return facts.find((fact) => fact.id === id)?.title ?? '事实不在最近列表中（id 仍会提交）'
}

export type ContextErrorKind = 'conflict' | 'forbidden' | 'missing' | 'invalid' | 'unknown'

export function contextErrorKind(error: unknown): ContextErrorKind {
  if (error instanceof ApiError) {
    if (error.status === 409) return 'conflict'
    if (error.status === 403) return 'forbidden'
    if (error.status === 404) return 'missing'
    if (error.status === 400) return 'invalid'
    if (error.code === 'context_denied') return 'forbidden'
  }
  return 'unknown'
}

export function contextErrorMessage(error: unknown): string {
  switch (contextErrorKind(error)) {
    case 'conflict':
      return '已被他人修改，刷新后重试'
    case 'forbidden':
      return '只能更新自己的意图（边界拒绝）'
    case 'missing':
      return '意图不存在或已删除'
    case 'invalid':
      return error instanceof Error ? error.message : '上下文请求无效'
    default:
      return error instanceof Error ? error.message : String(error)
  }
}

export async function putIntentContext(
  intentID: string,
  body: IntentContextRequest,
  options?: RequestOptions,
): Promise<Intent> {
  const project = projectID()
  const base = project ? `/p/${encodeURIComponent(project)}` : ''
  const res = await fetch(`${base}/api/intents/${encodeURIComponent(intentID)}/context`, {
    method: 'PUT',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(body),
    signal: abortSignalFor(options),
  })
  const text = await res.text()
  let payload: unknown = null
  if (text) {
    try {
      payload = JSON.parse(text)
    } catch {
      payload = text
    }
  }
  if (!res.ok) {
    if (res.status === 401) {
      const next = new URLSearchParams({
        next: window.location.pathname + window.location.search + window.location.hash,
      })
      window.location.assign(`/login?${next}`)
      throw new ApiError(401, '需要登录')
    }
    const message =
      payload && typeof payload === 'object' && 'error' in payload
        ? String((payload as { error: unknown }).error)
        : `HTTP ${res.status}`
    const code =
      payload && typeof payload === 'object' && typeof (payload as { code?: unknown }).code === 'string'
        ? (payload as { code: string }).code
        : undefined
    throw new ApiError(res.status, message, code)
  }
  return payload as Intent
}
