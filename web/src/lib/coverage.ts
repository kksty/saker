import { projectID, redirectToLogin } from './api.ts'
import type { CoverageCell, CoverageResponse } from './types.ts'

export const COVERAGE_BLIND_PREVIEW = 10

export const COVERAGE_EMPTY_TEXT = '账本里还没有可派生的作用域 cell'

export function coverageDiscovered(
  response: Pick<CoverageResponse, 'tested' | 'untested'>,
): number {
  return response.tested + response.untested
}

export function coverageSummaryText(
  response: Pick<CoverageResponse, 'tested' | 'untested'>,
): string {
  return `已测 ${response.tested} / 已发现 ${coverageDiscovered(response)}`
}

export function coverageConditionLabel(cell: Pick<CoverageCell, 'condition'>): string {
  return cell.condition?.trim() || '条件未记录'
}

export function coverageBlindPreview(
  response: Pick<CoverageResponse, 'blind_spots'>,
  limit = COVERAGE_BLIND_PREVIEW,
): CoverageCell[] {
  return (response.blind_spots ?? []).slice(0, Math.max(0, limit))
}

export function coverageReadError(error: unknown): string {
  const message = error instanceof Error ? error.message : String(error)
  return `读取失败：${message || '未知错误'}`
}

export interface CoverageQuery {
  intent?: string
  layer?: 'blind' | 'tested' | 'all'
  limit?: number
  cursor?: string
}

export function coveragePath(query: CoverageQuery = {}): string {
  const project = projectID()
  const base = project ? `/p/${encodeURIComponent(project)}` : ''
  const search = new URLSearchParams()
  if (query.intent) search.set('intent', query.intent)
  if (query.layer) search.set('layer', query.layer)
  if (query.limit && query.limit > 0) search.set('limit', String(query.limit))
  if (query.cursor) search.set('cursor', query.cursor)
  const suffix = search.toString()
  return `${base}/api/coverage${suffix ? `?${suffix}` : ''}`
}

export async function fetchCoverage(query: CoverageQuery = {}): Promise<CoverageResponse> {
  const res = await fetch(coveragePath(query))
  const text = await res.text()
  let body: unknown = null
  if (text) {
    try {
      body = JSON.parse(text)
    } catch {
      body = text
    }
  }
  if (res.status === 401) {
    redirectToLogin()
    throw new Error('需要登录')
  }
  if (!res.ok) {
    const message =
      body && typeof body === 'object' && 'error' in body
        ? String((body as { error: unknown }).error)
        : `HTTP ${res.status}`
    throw new Error(message)
  }
  const parsed = body as Partial<CoverageResponse> | null
  if (
    !parsed ||
    typeof parsed !== 'object' ||
    !Array.isArray(parsed.cells) ||
    !Array.isArray(parsed.blind_spots) ||
    !Array.isArray(parsed.hosts) ||
    typeof parsed.tested !== 'number' ||
    typeof parsed.untested !== 'number'
  ) {
    throw new Error('覆盖响应格式异常')
  }
  return parsed as CoverageResponse
}
