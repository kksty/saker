import { test } from 'node:test'
import assert from 'node:assert/strict'
import { buildGraph, indexGraph } from '../src/graph/model.ts'
import { chainView, projectMainPath } from '../src/graph/chain.ts'
import type { Fact, Goal, Intent } from '../src/lib/types.ts'

function fact(id: string, over: Partial<Fact> = {}): Fact {
  return {
    id,
    intent_id: 'in_1',
    kind: 'note',
    title: id,
    summary: '',
    declared_confidence: 'observed',
    claim_version: 1,
    created_at: '2026-11-11T00:00:00Z',
    ...over,
  }
}

function intent(over: Partial<Intent> = {}): Intent {
  return {
    id: 'in_1',
    title: 'task',
    description: '',
    status: 'running',
    attempts: 1,
    created_at: '2026-11-11T00:00:00Z',
    updated_at: '2026-11-11T00:00:00Z',
    ...over,
  }
}

function goal(over: Partial<Goal> = {}): Goal {
  return { id: 'g_1', statement: '达成目标', met: false, created_at: '2026-11-11T00:00:00Z', ...over }
}

function fixture() {
  return buildGraph(
    [
      fact('f_out', { intent_id: 'in_1', kind: 'vuln', title: '注入点' }),
      fact('f_later', { intent_id: 'in_2', kind: 'cred', title: '口令' }),
      fact('f_branch', { intent_id: 'in_3', kind: 'host', title: '旁支主机' }),
      fact('f_deep', { intent_id: 'in_4', kind: 'note', title: '更远一跳' }),
    ],
    [
      intent({ id: 'in_1', title: '扫描入口' }),
      intent({ id: 'in_2', title: '复用注入', from_fact_ids: ['f_out'], created_at: '2026-11-11T02:00:00Z' }),
      intent({ id: 'in_3', title: '另一条路', from_fact_ids: ['f_out'], created_at: '2026-11-11T03:00:00Z' }),
      intent({ id: 'in_4', title: '旁支再往下', from_fact_ids: ['f_branch'], created_at: '2026-11-11T04:00:00Z' }),
    ],
    [goal()],
  )
}

test('主干是一串有序跳：行数 = 主干边数 + 1', () => {
  const model = fixture()
  const chain = chainView(model, 'f:f_later')
  assert.ok(chain, '四跳的节点必须给出链路')
  assert.deepEqual(
    chain.hops.map((hop) => hop.id),
    ['p:project', 's:in_1', 'f:f_out', 's:in_2', 'f:f_later'],
  )
  assert.equal(chain.hops.length, chain.mainEdges.size + 1)
  assert.deepEqual(
    chain.hops.map((hop) => hop.index),
    [1, 2, 3, 4, 5],
  )
  assert.deepEqual(
    chain.hops.map((hop) => hop.id),
    chain.main,
  )
})

test('每一跳都写明关系，而且用真正的边连到上一跳', () => {
  const model = fixture()
  const chain = chainView(model, 'f:f_later')
  assert.ok(chain)
  const byId = new Map(model.edges.map((e) => [e.id, e]))
  assert.equal(chain.hops[0].relation, null, '起点没有上一跳')
  assert.deepEqual(
    chain.hops.slice(1).map((hop) => hop.relation),
    ['premise', 'produce', 'premise', 'produce'],
  )
  for (let i = 1; i < chain.hops.length; i++) {
    const prev = chain.hops[i - 1].id
    const here = chain.hops[i].id
    assert.ok(chain.hops[i].edges.length > 0, `第 ${i + 1} 跳必须有边`)
    for (const edgeID of chain.hops[i].edges) {
      const edge = byId.get(edgeID)
      assert.ok(edge, `边 ${edgeID} 必须是模型里的真边`)
      assert.deepEqual(
        [edge.source, edge.target].sort(),
        [prev, here].sort(),
        `第 ${i + 1} 跳的边必须接住上一跳`,
      )
    }
  }
})

test('同一个事实喂给多个意图：旁支留在图上并数得出来', () => {
  const model = fixture()
  const chain = chainView(model, 'f:f_later')
  assert.ok(chain)
  const hop = chain.hops.find((h) => h.id === 'f:f_out')
  assert.ok(hop)
  assert.deepEqual(hop.otherUses.map((u) => u.id), ['s:in_3'])
  assert.equal(hop.otherUses[0].title, '另一条路')
  assert.ok(chain.near.has('s:in_3'), '旁支意图留在图上')
  assert.ok(chain.near.has('f:f_branch'), '旁支意图的产物也留在图上')
  for (const id of chain.main) assert.equal(chain.near.has(id), false, `主干节点 ${id} 不算旁支`)
  for (const edgeID of chain.mainEdges) {
    assert.equal(chain.nearEdges.has(edgeID), false, '主干边不进旁支层')
  }
})

test('旁支只到一跳：邻域含旁支意图与它的产物，不含二跳之外', () => {
  const model = fixture()
  const chain = chainView(model, 'f:f_later')
  assert.ok(chain)
  assert.equal(chain.near.has('s:in_3'), true, '旁支意图在邻域')
  assert.equal(chain.near.has('f:f_branch'), true, '旁支意图的产物在邻域')
  assert.equal(chain.near.has('s:in_4'), false, '旁支再往下的意图不进旁支')
  assert.equal(chain.near.has('f:f_deep'), false, '二跳产物不进旁支')
  assert.equal(chain.main.includes('s:in_4'), false, '也不进主干')
  for (const id of chain.main) assert.equal(chain.near.has(id), false, `主干节点 ${id} 不算旁支`)
})

test('项目根挂着的其它第一层意图不算旁支，也不进相关连线', () => {
  const model = buildGraph(
    [
      fact('f_out', { intent_id: 'in_1', kind: 'vuln', title: '注入点' }),
      fact('f_later', { intent_id: 'in_2', kind: 'cred', title: '口令' }),
      fact('f_other', { intent_id: 'in_9', kind: 'note', title: '无关事实' }),
    ],
    [
      intent({ id: 'in_1', title: '扫描入口' }),
      intent({ id: 'in_2', title: '复用注入', from_fact_ids: ['f_out'], created_at: '2026-11-11T02:00:00Z' }),
      intent({ id: 'in_9', title: '无关任务', created_at: '2026-11-11T05:00:00Z' }),
    ],
    [],
  )
  const chain = chainView(model, 'f:f_later')
  assert.ok(chain)
  assert.ok(chain.main.includes('p:project'), '主干经过项目根')
  assert.equal(model.byId.get('s:in_9')?.type, 'step')
  assert.equal(chain.near.has('s:in_9'), false, 'project 的其它子意图不是旁支')
  assert.equal(chain.near.has('f:f_other'), false, '无关意图的产物不是旁支')
  const roots = model.edges.filter((e) => e.source === 'p:project' && e.target === 's:in_9')
  assert.ok(roots.length > 0, '根到该意图的连线真实存在')
  for (const e of roots) assert.equal(chain.nearEdges.has(e.id), false, '根连出去的无关线不进相关连线')
  for (const e of model.edges.filter((e) => e.source === 's:in_9')) {
    assert.equal(chain.nearEdges.has(e.id), false, '无关意图的产出线不进相关连线')
  }
})

test('没有上游的节点只有简报这一跳，未知 id 不造链', () => {
  const model = buildGraph([], [intent({ id: 'in_solo' })], [])
  const chain = chainView(model, 's:in_solo')
  assert.ok(chain)
  assert.deepEqual(chain.hops.map((h) => h.id), ['p:project', 's:in_solo'])
  assert.equal(chain.hops[0].relation, null)
  assert.equal(chain.mainEdges.size, 1)
  assert.equal(chainView(model, 'f:missing'), null)
  assert.equal(chainView(model, null), null)
})

test('主路径视图只保留相邻的前提和产出，连在路径两端的额外边也不画', () => {
  const base = fixture()
  const model = indexGraph(base.nodes, [
    ...base.edges,
    { id: 'shortcut', source: 'p:project', target: 's:in_2', kind: 'premise' },
    { id: 'reference', source: 'f:f_out', target: 's:in_2', kind: 'reference' },
  ])
  const chain = chainView(model, 'f:f_later')!
  const path = projectMainPath(model, chain)!
  assert.deepEqual(path.nodes.map((node) => node.id), chain.main)
  assert.deepEqual(path.edges.map((edge) => [edge.source, edge.target]), chain.main.slice(1).map((id, i) => [chain.main[i], id]))
  assert.equal(path.byId.has('f:f_branch'), false)
  assert.equal(path.edgesById.has('shortcut'), false)
  assert.equal(path.edgesById.has('reference'), false)
  assert.notEqual(path.byId.get('f:f_out'), model.byId.get('f:f_out'), 'placing the path must not move the full graph')
  const refreshed = indexGraph(model.nodes.filter((node) => node.id !== 's:in_2'), model.edges)
  assert.equal(projectMainPath(refreshed, chain), null, 'a removed record cannot leave a broken path on screen')
})
