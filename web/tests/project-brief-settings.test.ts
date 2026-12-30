import { test } from 'node:test'
import assert from 'node:assert/strict'
import { fileURLToPath } from 'node:url'
import { api } from '../src/lib/api.ts'
import {
  mergeProjectSettings,
  projectSettingsDraft,
  projectSettingsPatch,
} from '../src/lib/settings.ts'
import type { ProjectInfo } from '../src/lib/types.ts'

function project(over: Partial<ProjectInfo> = {}): ProjectInfo {
  return {
    id: 'p_example',
    name: '示例项目',
    scope: '评估 example.com 的外网门户',
    description: '只读优先',
    created: '2026-11-12T00:00:00Z',
    intents: 0,
    facts: 0,
    evidence: 0,
    running: 0,
    max_runs: null,
    max_runs_effective: 0,
    auto_evidence_limit: null,
    auto_evidence_limit_effective: 0,
    auto_evidence_limit_source: 'instance',
    premise_policy: 'verified_only',
    ...over,
  }
}

test('the settings form no longer carries the brief or the constraint document', () => {
  const draft = projectSettingsDraft(project())
  assert.deepEqual(Object.keys(draft).sort(), ['auto_evidence_limit', 'max_runs', 'round_timeout'])
  assert.equal((draft as unknown as Record<string, unknown>).premise_policy, undefined)
})

test('saving project settings never sends the brief or the constraint document', () => {
  const previous = projectSettingsDraft(project())
  assert.deepEqual(projectSettingsPatch(previous, previous), {})

  const changed = { ...previous, max_runs: '4', round_timeout: '15m' }
  assert.deepEqual(projectSettingsPatch(previous, changed), { max_runs: 4, round_timeout: '15m' })

  const autoOnly = { ...previous, auto_evidence_limit: '0' }
  assert.deepEqual(projectSettingsPatch(previous, autoOnly), { auto_evidence_limit: 0 })
  assert.deepEqual(projectSettingsPatch(projectSettingsDraft(project({ auto_evidence_limit: 3 })), previous), { auto_evidence_limit: null })

  const stale = { ...previous, scope: '旧简报', description: '旧约束' } as unknown as typeof previous
  assert.deepEqual(projectSettingsPatch(previous, stale), {})

  const legacy = { ...previous, premise_policy: 'verified_only' } as unknown as typeof previous
  assert.deepEqual(projectSettingsPatch(previous, legacy), {})
})

test('a ledger refresh preserves an edited setting while updating untouched fields', () => {
  const previous = projectSettingsDraft(project())
  const incoming = projectSettingsDraft(project({ max_runs: 8 }))
  const edited = { ...previous, max_runs: '3' }
  const merged = mergeProjectSettings(previous, incoming, edited)
  assert.equal(merged.max_runs, '3', 'an unsaved value is never clobbered by polling')
})

test('creating a project sends one operator-defined task document', async () => {
  const originalFetch = globalThis.fetch
  let sent: { url?: string; method?: string; body?: unknown } = {}
  globalThis.fetch = async (url, init) => {
    sent = {
      url: String(url),
      method: init?.method,
      body: init?.body ? JSON.parse(String(init.body)) : undefined,
    }
    return new Response(
      JSON.stringify(project({ id: 'p-a1b2c3d4', name: '评估 example.com 的外网门户' })),
      { status: 201 },
    )
  }
  try {
    const created = await api.createProject(
      '评估 example.com 的外网门户',
      '评估 example.com 的外网门户；首页与登录口已有一个测试账号，目标是证明未授权访问并留下原始响应。',
      '只读优先',
    )
    assert.equal(sent.url, '/api/projects')
    assert.equal(sent.method, 'POST')
    assert.deepEqual(sent.body, {
      name: '评估 example.com 的外网门户',
      task: '评估 example.com 的外网门户；首页与登录口已有一个测试账号，目标是证明未授权访问并留下原始响应。',
      description: '只读优先',
    })
    assert.ok(!('quantified_target' in (sent.body as Record<string, unknown>)))
    assert.equal(created.id, 'p-a1b2c3d4')
    assert.equal(created.name, '评估 example.com 的外网门户')
  } finally {
    globalThis.fetch = originalFetch
  }
})

test('project settings ask the server only for settings, and the brief is edited elsewhere', async () => {
  const originalFetch = globalThis.fetch
  let sent: { url?: string; method?: string; body?: unknown } = {}
  globalThis.fetch = async (url, init) => {
    sent = {
      url: String(url),
      method: init?.method,
      body: init?.body ? JSON.parse(String(init.body)) : undefined,
    }
    return new Response(JSON.stringify(project({ max_runs: 8 })))
  }
  try {
    await api.updateProject('p_example', { max_runs: 8 })
    assert.equal(sent.url, '/api/projects/p_example')
    assert.equal(sent.method, 'PUT')
    assert.deepEqual(sent.body, { max_runs: 8 })
  } finally {
    globalThis.fetch = originalFetch
  }
})

test('no console page writes the brief or the constraint document through the project endpoint', async () => {
  const { readFileSync, readdirSync, statSync } = await import('node:fs')
  const { join } = await import('node:path')
  const root = fileURLToPath(new URL('../src', import.meta.url))
  const offenders: string[] = []
  const walk = (dir: string) => {
    for (const entry of readdirSync(dir)) {
      const path = join(dir, entry)
      if (statSync(path).isDirectory()) { walk(path); continue }
      if (!/\.(ts|tsx)$/.test(entry)) continue
      const source = readFileSync(path, 'utf8')
      for (const match of source.matchAll(/updateProject\(([\s\S]{0,400}?)\)/g)) {
        if (/scope\s*:/.test(match[1]) || /description\s*:/.test(match[1])) offenders.push(path)
      }
    }
  }
  walk(root)
  assert.deepEqual(offenders, [], 'the brief and 约束 have one write entry: PUT /api/documents/{kind}')
  const projects = readFileSync(join(root, 'views', 'Projects.tsx'), 'utf8')
  assert.match(projects, /\?view=docs/, 'the 起点/约束 dialog must link to the 约束 page')
  assert.doesNotMatch(projects, /saveScope/)
})
