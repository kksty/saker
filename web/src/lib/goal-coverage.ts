import type { GoalCoverage } from './types.ts'

export interface GoalCoverageDraft {
  hosts: string
  path_prefixes: string
  conditions: string
  waivers: string
}

export const EMPTY_GOAL_COVERAGE_DRAFT: GoalCoverageDraft = {
  hosts: '',
  path_prefixes: '',
  conditions: '',
  waivers: '',
}

export function parseGoalCoverageItems(text: string): string[] {
  const seen = new Set<string>()
  const out: string[] = []
  for (const part of text.split(/[\n,]/)) {
    const value = part.trim()
    if (!value || seen.has(value)) continue
    seen.add(value)
    out.push(value)
  }
  return out
}

export function goalCoverageFromDraft(draft: GoalCoverageDraft): Required<GoalCoverage> {
  return {
    hosts: parseGoalCoverageItems(draft.hosts),
    path_prefixes: parseGoalCoverageItems(draft.path_prefixes),
    conditions: parseGoalCoverageItems(draft.conditions),
    waivers: parseGoalCoverageItems(draft.waivers),
  }
}

export function goalCoverageDraft(scope?: GoalCoverage): GoalCoverageDraft {
  return {
    hosts: (scope?.hosts ?? []).join('\n'),
    path_prefixes: (scope?.path_prefixes ?? []).join('\n'),
    conditions: (scope?.conditions ?? []).join('\n'),
    waivers: (scope?.waivers ?? []).join('\n'),
  }
}

export function goalCoveragePrefixHint(prefixes: readonly string[]): string | undefined {
  const bad = prefixes.find((prefix) => !prefix.startsWith('/'))
  if (bad === undefined) return undefined
  return `「${bad}」必须以 / 开头（例如 /web 或 /api/）；服务端会拒绝这条前缀。`
}

export function goalCoverageSaveError(error: unknown): string {
  const message = error instanceof Error ? error.message : String(error)
  return message || '保存覆盖范围失败：服务端没有返回原因'
}
