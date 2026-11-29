import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { fileURLToPath } from 'node:url'
import test from 'node:test'
import {
  swarmCountLine,
  swarmEvidenceTone,
  swarmReasonLabel,
  swarmReviewTone,
  swarmRoleLabel,
  swarmSourceKindLabel,
  swarmStatusLabel,
} from '../src/lib/swarm.ts'

function source(path: string): string {
  return readFileSync(fileURLToPath(new URL(`../src/${path}`, import.meta.url)), 'utf8')
}

test('swarm labels keep a closed-review assertion unverified', () => {
  assert.equal(swarmReviewTone('已核验'), 'success')
  assert.equal(swarmReviewTone('未核验（复核关闭）'), 'warning')
  assert.equal(swarmReviewTone('线索（note 不复核）'), 'warning')
  assert.equal(swarmReviewTone('已撤回'), 'muted')
})

test('swarm labels distinguish missing digest from a missing evidence row', () => {
  assert.equal(swarmEvidenceTone('preserved'), 'success')
  assert.equal(swarmEvidenceTone('missing_digest'), 'warning')
  assert.equal(swarmEvidenceTone('missing_row'), 'muted')
})

test('swarm vocabulary names the four source roles and the ledger statuses', () => {
  assert.equal(swarmStatusLabel('claimed'), '已认领')
  assert.equal(swarmStatusLabel('review_failed'), '复核未通过')
  assert.equal(swarmSourceKindLabel('fact'), '事实/线索')
  assert.equal(swarmRoleLabel('premise'), '必要前提')
  assert.equal(swarmReasonLabel('subscribed_intent'), '显式订阅')
  assert.equal(
    swarmCountLine({ sources: 2, premises: 1, output_facts: 3, evidence: 4 }),
    '来源 2 · 前提 1 · 产出 3 · 证据 4',
  )
})

test('the rail entry is B-only and reads the project flag', () => {
  const shell = source('views/GraphView.tsx')
  assert.match(shell, /\{ id: 'swarm', label: '蜂群账本'/, 'the nav entry names the B ledger')
  assert.match(shell, /id === 'swarm' && !project\?\.swarm/, 'the entry is hidden while the project flag is off')
  assert.match(shell, /view === 'swarm'/)
})

test('the ledger page reads the swarm API and never invents a review verdict', () => {
  const view = source('views/SwarmLedger.tsx')
  assert.match(view, /api\.swarmLedger\(/)
  assert.match(view, /api\.swarmIntent\(/)
  assert.match(view, /机械通知只带 ID 与记录版本/)
  assert.match(view, /记录版本 v\{detail\.record_version\}/)
  assert.match(view, /swarmReviewTone\(output\.review_label\)/)
  const api = source('lib/api.ts')
  assert.match(api, /swarmLedger: /)
  assert.match(api, /swarmIntent: /)
})

test('the project settings card owns the default-off swarm switch', () => {
  const card = source('components/ProjectSettingsCard.tsx')
  assert.match(card, /痕迹协作（B，实验）/)
  assert.match(card, /api\.updateProject\(project\.id, \{ swarm: on \}\)/)
  assert.match(card, /默认关闭/)
})
