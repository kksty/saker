import test from 'node:test'
import { GROUP_TABS } from '../src/lib/project-tabs.ts'
import assert from 'node:assert/strict'
import { readFile } from 'node:fs/promises'
import { fileURLToPath } from 'node:url'

async function source(kind: 'views' | 'components', name: string): Promise<string> {
  return readFile(fileURLToPath(new URL(`../src/${kind}/${name}`, import.meta.url)), 'utf8')
}

test('the rail, quick switch and router share the same ordered subpages and defaults', () => {
  // A separate list for the router used to allow a visible child to be unreachable.
  for (const { tabs, default: initial } of Object.values(GROUP_TABS)) {
    assert.ok(tabs.some(tab => tab.id === initial))
    assert.equal(new Set(tabs.map(tab => tab.id)).size, tabs.length)
  }
  assert.deepEqual(GROUP_TABS.runs.tabs.map(tab => tab.label), ['运行记录', '执行者', '外部动作'])
  assert.deepEqual(GROUP_TABS.evidence.tabs.map(tab => tab.id), ['vulns', 'evidence', 'traffic', 'assets'])
  assert.equal(GROUP_TABS.evidence.default, 'evidence')
})

test('project evidence group starts with vulns and keeps evidence as its default tab', async () => {
  const hub = await source('views', 'EvidenceHub.tsx')
  const graph = await source('views', 'GraphView.tsx')

  assert.match(
    hub,
    /tab === 'vulns' \? \(\s*<Vulns lockedProject=\{lockedProject\} \/>/,
    'the vulns tab renders the same component locked to the open project',
  )

  assert.match(graph, /<EvidenceHub tab=\{tab as TabID<'evidence'>\} lockedProject=\{current\} \/>/)
  assert.doesNotMatch(graph, /id: 'vulns'/, 'vulns belongs inside the evidence group')
})

test('project deep links: ?view=vulns opens the vulns tab and leaves ?view=evidence on evidence', async () => {
  const graph = await source('views', 'GraphView.tsx')
  // Old project bookmark/alias keeps working, but lands inside the merged page.
  assert.match(graph, /vulns: \{ view: 'evidence', tab: 'vulns' \}/)
  // A bare evidence deep link keeps its default tab (evidence), not vulns.
  assert.match(graph, /evidence: \{ view: 'evidence' \}/)
  // One vulnerability record is still addressed by `?vuln=`; the tab follows it.
  assert.match(graph, /if \(view === 'evidence' && params\.get\('vuln'\)\) return 'vulns'/)
  assert.match(graph, /const raw = params\.get\('view'\) \?\? \(params\.get\('vuln'\) \? 'vulns' : ''\)/)
  // The record owner follows the merged view so the parameter survives navigation.
  assert.match(graph, /vuln: 'evidence'/)
})

test('global vuln library leaves the rail but /g/?view=vulns stays reachable', async () => {
  const shell = await source('views', 'GlobalShell.tsx')

  const rail = shell.slice(shell.indexOf('const GLOBAL_NAV'), shell.indexOf('const GLOBAL_HIDDEN_VIEWS'))
  assert.doesNotMatch(rail, /id: 'vulns'/, '漏洞库 must not be a first-level rail item anymore')
  // The URL stays a real route: it keeps a label (document title) and a loader.
  assert.match(shell, /const GLOBAL_HIDDEN_VIEWS = \[\s*\{ id: 'vulns', label: '漏洞库'/)
  assert.match(shell, /const GLOBAL_VIEWS = \[\.\.\.GLOBAL_NAV, \.\.\.GLOBAL_HIDDEN_VIEWS, SETTINGS\] as const/)
  assert.match(
    shell,
    /vulns: \(\) => import\('@\/views\/Vulns'\)\.then\(\(m\) => \(\{ default: m\.Vulns \}\)\)/,
    'the /g/ loader must stay',
  )
  assert.match(shell, /view === 'vulns' \? \(\s*<Vulns projects=\{list\} \/>/, 'the route must still render the cross-project library')

  // The explicit entrance for a project operator is the project vulns tab's
  // 「全局漏洞库」 link; if this link or the route goes away, the library would
  // only be reachable by typing the URL.
  const vulns = await source('views', 'Vulns.tsx')
  assert.match(vulns, /href=\{`\/g\/\?view=vulns&project=\$\{encodeURIComponent\(lockedProject\)\}`\}/)
  assert.match(vulns, /全局漏洞库/)
})
