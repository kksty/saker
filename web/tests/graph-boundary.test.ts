import { test } from 'node:test'
import assert from 'node:assert/strict'
import { buildGraph } from '../src/graph/model.ts'
import type { Intent } from '../src/lib/types.ts'

test('an unloaded premise stays attached to its intent instead of the project root', () => {
 const intent = {id:'in_child',title:'child',status:'pending',from_fact_ids:['old']} as Intent
 const graph = buildGraph([], [intent], [], undefined, [], '', [{id:'fact:old',state:'not_loaded'}])
 assert.equal(graph.byId.get('f:old')?.type, 'boundary')
 assert.ok(graph.edges.some(e => e.source === 'f:old' && e.target === 's:in_child'))
 assert.ok(!graph.edges.some(e => e.source.startsWith('p:') && e.target === 's:in_child'))
})

test('boundary nodes say why they are not drawn: not_loaded vs missing vs withdrawn', () => {
 const intent = {
   id: 'in_child',
   title: 'child',
   status: 'pending',
   from_fact_ids: ['loaded_elsewhere', 'gone', 'retracted'],
 } as Intent
 const graph = buildGraph(
   [],
   [intent],
   [],
   undefined,
   [],
   '',
   [
     { id: 'fact:loaded_elsewhere', state: 'not_loaded' },
     { id: 'fact:gone', state: 'missing' },
     { id: 'fact:retracted', state: 'withdrawn' },
   ],
 )
 const node = (id: string) => graph.byId.get(`f:${id}`)
 assert.equal(node('loaded_elsewhere')?.boundaryState, 'not_loaded')
 assert.match(node('loaded_elsewhere')?.label ?? '', /未载入/)
 assert.doesNotMatch(node('loaded_elsewhere')?.label ?? '', /引用缺失|已撤回/)
 assert.equal(node('gone')?.boundaryState, 'missing')
 assert.match(node('gone')?.label ?? '', /引用缺失/)
 assert.equal(node('retracted')?.boundaryState, 'withdrawn')
 assert.match(node('retracted')?.label ?? '', /已撤回/)
 const bare = buildGraph([], [{ ...intent, from_fact_ids: ['unknown'] } as Intent], [])
 assert.equal(bare.byId.get('f:unknown')?.boundaryState, undefined)
 assert.match(bare.byId.get('f:unknown')?.label ?? '', /展开/)
})
