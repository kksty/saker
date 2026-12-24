import type { CoverageManifest } from './types.ts'

export type ManifestModeChoice = 'none' | 'any' | 'all'

export interface ManifestMemberDraft {
  key: string
  label: string
  condition: string
}

export interface ManifestExclusionDraft {
  key: string
  reason: string
}

export interface ManifestDraft {
  mode: ManifestModeChoice
  source: string
  members: ManifestMemberDraft[]
  excluded: ManifestExclusionDraft[]
}

export const EMPTY_MANIFEST_DRAFT: ManifestDraft = {
  mode: 'none',
  source: '',
  members: [],
  excluded: [],
}

export function manifestDraftFrom(manifest?: CoverageManifest | null): ManifestDraft {
  if (!manifest) return { ...EMPTY_MANIFEST_DRAFT, members: [], excluded: [] }
  return {
    mode: manifest.mode,
    source: manifest.source ?? '',
    members: (manifest.members ?? []).map((m) => ({
      key: m.key ?? '',
      label: m.label ?? '',
      condition: m.condition ?? '',
    })),
    excluded: (manifest.excluded ?? []).map((e) => ({ key: e.key ?? '', reason: e.reason ?? '' })),
  }
}

export function manifestFromDraft(draft: ManifestDraft): CoverageManifest | null {
  if (draft.mode === 'none') return null
  if (draft.mode === 'any') return { mode: 'any', source: draft.source.trim() }
  return {
    mode: 'all',
    source: draft.source.trim(),
    members: draft.members
      .map((m) => ({
        key: m.key.trim(),
        ...(m.label.trim() !== '' ? { label: m.label.trim() } : {}),
        ...(m.condition.trim() !== '' ? { condition: m.condition.trim() } : {}),
      }))
      .filter((m) => m.key !== ''),
    excluded: draft.excluded
      .map((e) => ({ key: e.key.trim(), reason: e.reason.trim() }))
      .filter((e) => e.key !== '' || e.reason !== ''),
  }
}

function sameManifest(a: ManifestDraft, b: ManifestDraft): boolean {
  const normalize = (draft: ManifestDraft) => {
    const m = manifestFromDraft(draft)
    if (!m) return null
    return JSON.stringify({
      mode: m.mode,
      source: m.source,
      members: [...(m.members ?? [])].sort((x, y) => (x.key < y.key ? -1 : x.key > y.key ? 1 : 0)),
      excluded: [...(m.excluded ?? [])].sort((x, y) => (x.key < y.key ? -1 : x.key > y.key ? 1 : 0)),
    })
  }
  const left = normalize(a)
  const right = normalize(b)
  return left !== null && right !== null && left === right
}

export function manifestPatch(baseline: ManifestDraft, draft: ManifestDraft): CoverageManifest | null | undefined {
  if (baseline.mode === 'none' && draft.mode === 'none') return undefined
  if (sameManifest(baseline, draft)) return undefined
  return manifestFromDraft(draft)
}

export function manifestKeyHint(key: string): string | undefined {
  const trimmed = key.trim()
  if (trimmed === '') {
    return '必填：host|endpoint|/path、host|prefix|/path 或 host|host|host-id 形式的 Key'
  }
  const parts = trimmed.split('|')
  if (parts.length !== 3 || parts.some((p) => p.trim() === '')) {
    return 'Key 必须是 host|selector_kind|selector 三段非空，例如 10.0.0.5|endpoint|/api/x'
  }
  const kind = parts[1].trim().toLowerCase()
  if (kind !== 'endpoint' && kind !== 'prefix' && kind !== 'host') {
    return 'Key 第 2 段只能是 endpoint、prefix 或 host'
  }
  if (kind !== 'host' && !parts[2].trim().startsWith('/')) {
    return 'Key 第 3 段在 endpoint/prefix 下必须以 / 开头，例如 /api/x'
  }
  return undefined
}
