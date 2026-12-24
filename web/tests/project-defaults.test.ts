import { test } from 'node:test'
import assert from 'node:assert/strict'
import {
  DEFAULT_PROJECT_CONSTRAINTS,
  projectDescriptionDraft,
} from '../src/lib/project-defaults.ts'

test('built-in text is one hard data rule plus an asset list', () => {
  assert.equal(DEFAULT_PROJECT_CONSTRAINTS.trim(), DEFAULT_PROJECT_CONSTRAINTS)
  assert.match(DEFAULT_PROJECT_CONSTRAINTS, /不要删除或修改真实数据/)
  assert.match(DEFAULT_PROJECT_CONSTRAINTS, /不改配置、不删文件、不锁账号/)
  assert.match(DEFAULT_PROJECT_CONSTRAINTS, /授权资产/)
  assert.match(DEFAULT_PROJECT_CONSTRAINTS, /填写要测的资产/)
  assert.equal(DEFAULT_PROJECT_CONSTRAINTS.split('\n').length, 4)
})

test('built-in text carries no penetration boundary of its own', () => {
  for (const banned of [
    /默认只读/,
    /受控的写入/,
    /只测试项目简报/,
    /不扫描无关网段/,
    /停在/,
    /拿 ?[Ss]hell/i,
    /不建会话/,
    /不落/,
    /归属不明|可能影响他人|由操作员确认后再继续/,
    /^4\./m,
  ]) {
    assert.doesNotMatch(DEFAULT_PROJECT_CONSTRAINTS, banned)
  }
  assert.doesNotMatch(DEFAULT_PROJECT_CONSTRAINTS, /原始证据|已验证结论|inferred|人工请求/)
})

test('a cancelled constraint document sends no description, never stale text', () => {
  assert.equal(projectDescriptionDraft(false, DEFAULT_PROJECT_CONSTRAINTS), '')
  assert.equal(projectDescriptionDraft(true, `  ${DEFAULT_PROJECT_CONSTRAINTS}  `), DEFAULT_PROJECT_CONSTRAINTS)
  assert.equal(projectDescriptionDraft(true, '   '), '')
  assert.equal(projectDescriptionDraft(true, ''), '')
})
