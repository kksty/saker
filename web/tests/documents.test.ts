import { test } from 'node:test'
import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { fileURLToPath } from 'node:url'
import { ApiError } from '../src/lib/api.ts'
import {
  DOCUMENT_KINDS,
  DOCUMENT_META,
  documentSaveBody,
  documentSaveError,
  draftChange,
  historyMatches,
  documentRevisionNote,
  recordedTime,
  revisionLine,
} from '../src/lib/documents.ts'

test('a refresh invalidates a draft when the revision moves', () => {
  const base = { revision: 2 }
  assert.equal(draftChange(base, { ...base }), '')
  assert.match(draftChange(base, { ...base, revision: 3 }), /第 2 版.*第 3 版/)
  assert.match(draftChange(base, undefined), /草稿仍保留/)
})

test('the editor keeps the submitted text stable until the save settles', () => {
  const page = readFileSync(new URL('../src/views/Documents.tsx', import.meta.url), 'utf8')
  assert.match(page, /<Textarea\s+readOnly=\{busy\}/)
})

test('task and constraints are the whole document surface', () => {
  assert.deepEqual([...DOCUMENT_KINDS], ['task', 'constraints'])
  for (const kind of DOCUMENT_KINDS) {
    const meta = DOCUMENT_META[kind]
    assert.ok(meta.title.trim().length > 0, `${kind}: title`)
    assert.ok(meta.hint.trim().length > 0, `${kind}: hint`)
  }
  assert.equal(DOCUMENT_META.task.title, '任务文档')
  assert.equal(DOCUMENT_META.constraints.title, '内置约束')
  assert.match(DOCUMENT_META.task.hint, /指挥官与执行者每轮读同一版原文/)
})

test('a stale save is a conflict the operator can act on, not a generic failure', () => {
  assert.match(documentSaveError(new ApiError(409, 'conflict', 'document_conflict')), /刷新看当前版/)
  assert.match(documentSaveError(new ApiError(403, 'forbidden', 'forbidden')), /只有操作员/)
  assert.match(documentSaveError(new ApiError(400, '正文为空', 'document_invalid')), /正文为空/)
  assert.equal(documentSaveError(new Error('网络错误')), '网络错误')
  assert.doesNotMatch(documentSaveError(new ApiError(409, 'conflict', 'document_conflict')), /已保存|保存成功/)
})

test('the revision line names the version being read, with the time it was saved', () => {
  const line = revisionLine({ revision: 7, updated_at: '2026-11-21T21:00:00+08:00', updated_by: 'operator' })
  assert.match(line, /第 7 版/)
  assert.match(line, /operator/)
  assert.match(line, /11-21/)
  assert.match(revisionLine({ revision: 1 }), /时间未记录/)
  assert.match(revisionLine({ revision: 2, updated_at: '0001-01-01T00:00:00Z' }), /时间未记录/)
  assert.equal(recordedTime('0001-01-01T00:00:00Z'), undefined)
  assert.equal(recordedTime('2026-11-21T21:00:00+08:00'), '2026-11-21T21:00:00+08:00')
  assert.match(documentRevisionNote('task', { revision: 0 }), /还没在这里改过/)
  assert.match(
    documentRevisionNote('constraints', { revision: 5, updated_at: '2026-11-21T21:00:00+08:00', updated_by: 'operator' }),
    /第 5 版 · 11-21 .* · operator/,
  )
})

test('the page keeps the two-document shape and does not reintroduce a goal editor', () => {
  const source = readFileSync(fileURLToPath(new URL('../src/views/Documents.tsx', import.meta.url)), 'utf8')
  assert.match(source, /api\.documents/)
  assert.match(source, /api\.documentHistory/)
  assert.match(source, /api\.saveDocument\(kind, documentSaveBody\(editBase, draft\)\)/)
  for (const banned of ['api.goals', 'goal_id', 'otherOpenGoals', '终点', '起点']) {
    assert.equal(source.includes(banned), false, `Documents must not mention ${banned}`)
  }
})

test('the page and nav keep the 项目文档 entry without a third goal document', () => {
  const page = readFileSync(fileURLToPath(new URL('../src/views/Documents.tsx', import.meta.url)), 'utf8')
  assert.match(page, /title="项目文档"/)
  assert.match(page, /一份总任务文档与一份内置约束/)
  const nav = readFileSync(fileURLToPath(new URL('../src/views/GraphView.tsx', import.meta.url)), 'utf8')
  assert.match(nav, /\{ id: 'docs', label: '项目文档'/)
})

test('a save carries only the revision it read', () => {
  assert.deepEqual(documentSaveBody({ revision: 7 }, 'new text'), { text: 'new text', revision: 7 })
  assert.deepEqual(documentSaveBody({ revision: 2 }, ''), { text: '', revision: 2 })
  assert.ok(historyMatches({ revision: 2 }, { revisions: [{ revision: 2 }] }))
  assert.ok(!historyMatches({ revision: 3 }, { revisions: [{ revision: 2 }] }))
  assert.ok(historyMatches({ revision: 0 }, { revisions: [] }))
})
