import test from 'node:test'
import assert from 'node:assert/strict'
import {
  EMPTY_MANIFEST_DRAFT,
  manifestDraftFrom,
  manifestFromDraft,
  manifestPatch,
  manifestKeyHint,
} from '../src/lib/goal-manifest.ts'
import type { CoverageManifest } from '../src/lib/types.ts'

const manifest: CoverageManifest = {
  revision: 3,
  mode: 'all',
  source: 'goal-document@v1',
  members: [
    { key: '10.0.0.5|endpoint|/b' },
    { key: '10.0.0.5|endpoint|/a', label: '接口 A', condition: 'auth=anonymous' },
  ],
  excluded: [{ key: '10.0.0.5|endpoint|/b', reason: '测试窗口外' }],
}

test('草稿往返：存进来的清单原样装回草稿，清空键保留', () => {
  const draft = manifestDraftFrom(manifest)
  assert.equal(draft.mode, 'all')
  assert.equal(draft.source, 'goal-document@v1')
  assert.deepEqual(draft.members, [
    { key: '10.0.0.5|endpoint|/b', label: '', condition: '' },
    { key: '10.0.0.5|endpoint|/a', label: '接口 A', condition: 'auth=anonymous' },
  ])
  assert.deepEqual(draft.excluded, [{ key: '10.0.0.5|endpoint|/b', reason: '测试窗口外' }])

  assert.equal(manifestDraftFrom(null).mode, 'none')
  assert.equal(manifestDraftFrom(undefined).mode, 'none')
  assert.deepEqual(manifestDraftFrom(undefined), EMPTY_MANIFEST_DRAFT)
})

test('草稿转清单：none→null、trim、丢空白行、服务端 revision 不由客户端携带', () => {
  assert.equal(manifestFromDraft(EMPTY_MANIFEST_DRAFT), null)

  const draft = manifestDraftFrom(manifest)
  const built = manifestFromDraft(draft)!
  assert.deepEqual(built, {
    mode: 'all',
    source: 'goal-document@v1',
    members: [
      { key: '10.0.0.5|endpoint|/b' },
      { key: '10.0.0.5|endpoint|/a', label: '接口 A', condition: 'auth=anonymous' },
    ],
    excluded: [{ key: '10.0.0.5|endpoint|/b', reason: '测试窗口外' }],
  })
  assert.equal('revision' in built, false, 'revision 由服务端维护，客户端不发送')

  const messy = manifestFromDraft({
    mode: 'all',
    source: '  goal-document@v1  ',
    members: [
      { key: '  h|endpoint|/x  ', label: '  名字  ', condition: '' },
      { key: '   ', label: '', condition: '' },
    ],
    excluded: [{ key: 'h|endpoint|/x', reason: '  理由  ' }],
  })!
  assert.deepEqual(messy.members, [{ key: 'h|endpoint|/x', label: '名字' }])
  assert.deepEqual(messy.excluded, [{ key: 'h|endpoint|/x', reason: '理由' }])
})

test('三态 patch：未改动（含成员顺序不同）→ undefined；清除→null；改动→对象；none→none→undefined', () => {
  const baseline = manifestDraftFrom(manifest)
  const shuffled = {
    ...baseline,
    members: [baseline.members[1], baseline.members[0]],
  }
  assert.equal(manifestPatch(baseline, shuffled), undefined)
  assert.equal(manifestPatch(baseline, baseline), undefined)

  const cleared = manifestPatch(baseline, EMPTY_MANIFEST_DRAFT)
  assert.equal(cleared, null, '基线有清单、草稿置 none：显式清除')

  const changed = manifestPatch(baseline, {
    ...baseline,
    members: [...baseline.members, { key: '10.0.0.5|endpoint|/c', label: '', condition: '' }],
  })
  assert.notEqual(changed, null)
  assert.notEqual(changed, undefined)
  assert.equal((changed as CoverageManifest).mode, 'all')
  assert.equal((changed as CoverageManifest).members?.length, 3)

  assert.equal(manifestPatch(EMPTY_MANIFEST_DRAFT, EMPTY_MANIFEST_DRAFT), undefined)
  const created = manifestPatch(EMPTY_MANIFEST_DRAFT, manifestDraftFrom(manifest))
  assert.notEqual(created, null)
  assert.notEqual(created, undefined)
})

test('manifestKeyHint：合法 key 不提示；段数/kind/前导斜杠 各自给一句中文提示', () => {
  assert.equal(manifestKeyHint('10.0.0.5|endpoint|/a'), undefined)
  assert.equal(manifestKeyHint('10.0.0.5|prefix|/web'), undefined)
  assert.equal(manifestKeyHint('10.0.0.5|host|10.0.0.5'), undefined)
  assert.ok(manifestKeyHint('10.0.0.5|endpoint'), '段数不对要提示')
  assert.ok(manifestKeyHint('h|path|/a'), 'kind 不对要提示')
  assert.ok(manifestKeyHint('h|endpoint|a'), 'endpoint 缺前导 / 要提示')
  assert.ok(manifestKeyHint('h|prefix|web'), 'prefix 缺前导 / 要提示')
  assert.ok(manifestKeyHint('|endpoint|/a'), '空段要提示')
  assert.ok(manifestKeyHint('h|endpoint|a')!.includes('/'), '提示里给出正确的拼写方向')
})
