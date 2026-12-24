import test from 'node:test'
import assert from 'node:assert/strict'
import { readFile } from 'node:fs/promises'
import { fileURLToPath } from 'node:url'

async function source(kind: 'views' | 'lib', name: string): Promise<string> {
  return readFile(fileURLToPath(new URL(`../src/${kind}/${name}`, import.meta.url)), 'utf8')
}

test('P1-9 Overview frontier defaults to attention rows with an explicit 全部 N toggle', async () => {
  const overview = await source('views', 'Overview.tsx')
  assert.match(overview, /const \[showAll, setShowAll\] = useState\(false\)/)
  assert.match(overview, /const attention = ordered\.filter\(hasFrontierIssue\)/)
  assert.match(overview, /const visible = showAll \? ordered : attention/)
  assert.match(overview, /\{visible\.map\(\(f, index\) => \{/)
  assert.doesNotMatch(overview, /\{ordered\.map\(\(f, index\) => \{/)
  assert.match(overview, /aria-expanded=\{showAll\}/)
  assert.match(overview, /aria-controls="overview-frontier-list"/)
  assert.match(overview, /全部 \$\{ordered\.length\}/)
  assert.match(overview, /只看需注意 \$\{attention\.length\}/)
  assert.doesNotMatch(overview, /必看/)
  assert.match(overview, /data-testid="overview-waiting-intents"/)
})

test('Fleet exposes one responsive project table that keeps links and pause reasons', async () => {
  const fleet = await source('views', 'Fleet.tsx')
  assert.doesNotMatch(fleet, /function ProjectCard/)
  assert.doesNotMatch(fleet, /<ProjectCard/)
  assert.match(fleet, /<caption id="fleet-projects-caption"/)
  for (const column of ['项目', '状态', '指挥官', '待处理', '最近活动', '累计']) {
    assert.match(fleet, new RegExp(`<th[^>]* scope="col"[^>]*>${column}</th>`), `missing project column ${column}`)
  }
  assert.match(fleet, /href=\{`\/p\/\$\{encodeURIComponent\(project\.id\)\}\/`\}/)
  assert.match(fleet, /dec\.paused_reason/)
  assert.match(fleet, /暂停原因/)
  assert.doesNotMatch(fleet, /min-w-\[48rem\]/)
  assert.match(fleet, /role="columnheader"/)
  assert.match(fleet, /saker-fleet-cell-label/)
  assert.match(fleet, /<Meter/)
})

test('P1-10 Workers moves peer policy into a collapsed 协作策略 details at the bottom', async () => {
  const workers = await source('views', 'Workers.tsx')
  assert.match(workers, /<details className="saker-panel group[^"]*">/)
  assert.match(workers, /<summary[^>]*>[\s\S]*?协作策略[\s\S]*?<\/summary>/)
  assert.doesNotMatch(workers, /<details[^>]*\sopen[\s>]/)
  assert.equal((workers.match(/<PeerPolicyPanel \/>/g) ?? []).length, 1)
  assert.match(workers, /api\.savePeers\(/)
  assert.match(workers, /保存策略/)
})

test('P1-7 Evidence renders rows as a table-style list and fact links once the server supplies fact_ids', async () => {
  const evidence = await source('views', 'Evidence.tsx')
  const types = await source('lib', 'types.ts')
  const api = await source('lib', 'api.ts')
  assert.match(types, /fact_ids\?: string\[\]/)
  assert.match(api, /row\.fact_ids === undefined/)
  assert.match(evidence, /saker-evidence-list[\s\S]*?data-facts=\{showFacts\}/)
  assert.match(evidence, /<span>文件<\/span>[\s\S]*?<span>类型<\/span>[\s\S]*?<span>大小<\/span>[\s\S]*?<span>来源<\/span>/)
  assert.match(evidence, /<ul role="list" aria-label="证据文件"/)
  assert.match(evidence, /const showFacts = page\.evidence\.some\(\(row\) => \(row\.fact_ids\?\.length \?\? 0\) > 0\)/)
  assert.match(evidence, /href=\{`\?view=graph&fact=\$\{encodeURIComponent\(id\)\}`\}/)
  assert.match(evidence, /const factIDs = e\.fact_ids \?\? \[\]/)
  assert.doesNotMatch(evidence, /意图 \{shortID\(e\.intent_id\)\}/)
})
