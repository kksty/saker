import { test } from 'node:test'
import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { fileURLToPath } from 'node:url'
import { GOAL_PRESETS } from '../src/lib/goal-presets.ts'
import { PROJECT_SCENARIOS, scenarioPreset } from '../src/lib/project-scenarios.ts'

test('the library offers several distinct, complete goal shapes', () => {
  assert.ok(GOAL_PRESETS.length >= 6, `expected a usable library, got ${GOAL_PRESETS.length}`)
  const ids = new Set<string>()
  for (const preset of GOAL_PRESETS) {
    assert.ok(preset.id.length > 0)
    assert.equal(ids.has(preset.id), false, `duplicate preset id ${preset.id}`)
    ids.add(preset.id)
    assert.ok(preset.label.trim().length > 0, `${preset.id}: label`)
    assert.ok(preset.statement.trim().length >= 12, `${preset.id}: 终点 must be a judgeable sentence`)
    assert.ok(preset.statement.trim().length <= 120, `${preset.id}: 终点 stays one sentence`)
    assert.ok(preset.start.trim().length > 0, `${preset.id}: 起点 template`)
    assert.ok(preset.evidence.trim().length > 0, `${preset.id}: expected evidence shape`)
    assert.deepEqual(Object.keys(preset).sort(), ['evidence', 'id', 'label', 'start', 'statement'],
      `${preset.id}: a preset fills 起点/终点/证据 and nothing else`)
  }
})

test('the broad-coverage preset stops one step before a shell', () => {
  const preset = GOAL_PRESETS.find((p) => p.id === 'broad-coverage-hold')
  assert.ok(preset, 'the wide-coverage engagement shape is built in')
  assert.match(preset.statement, /关联资产/)
  assert.match(preset.statement, /不建立交互式 Shell/)
  assert.match(preset.start, /广覆盖/)
  assert.match(preset.statement, /深浅由执行者判断/)
  assert.doesNotMatch([preset.statement, preset.start].join('\n'), /每台.*(一条|两条)|各留一条|最多.*次/)
  assert.match(preset.start, /一层关联资产/)
  assert.match(preset.start, /只登记候选/)
  const foothold = GOAL_PRESETS.find((p) => p.id === 'foothold')
  assert.ok(foothold)
  assert.match(foothold.label, /会话/)
})

test('every project scenario fills from a real preset and carries no constraint text', () => {
  const ids = new Set(PROJECT_SCENARIOS.map((scenario) => scenario.id))
  assert.equal(ids.size, PROJECT_SCENARIOS.length, 'scenario ids are unique')
  assert.deepEqual(PROJECT_SCENARIOS.map((scenario) => scenario.label), ['红队', '日常渗透'])
  for (const scenario of PROJECT_SCENARIOS) {
    const preset = scenarioPreset(scenario)
    assert.ok(preset, `${scenario.id} points at a preset the library does not have`)
    const written = [preset.label, preset.statement, preset.start, preset.evidence].join('\n')
    assert.doesNotMatch(written, /内置约束|约束文档|硬线/, `${scenario.id} must not carry constraint text`)
    assert.ok(scenario.hint.trim().length > 0, `${scenario.id}: hint`)
  }
  for (const scenario of PROJECT_SCENARIOS) {
    assert.deepEqual(
      Object.keys(scenario).sort(),
      ['hint', 'id', 'label', 'presetID'],
      `${scenario.id} must not carry a constraint switch`,
    )
  }
})

test('presets carry no target, host, URL, credential or tool name', () => {
  const banned = [
    /\b\d{1,3}\.\d{1,3}\.\d{1,3}\.\d{1,3}\b/,
    /https?:\/\//i,
    /\b[\w-]+\.(com|cn|net|org|io|gov)\b/i,
    /\b(nmap|masscan|sqlmap|metasploit|nuclei|gogo|fscan|burp|cobalt)\b/i,
    /admin:\S+/,
  ]
  for (const preset of GOAL_PRESETS) {
    const text = [preset.label, preset.statement, preset.start, preset.evidence].join('\n')
    for (const pattern of banned) {
      assert.equal(pattern.test(text), false, `${preset.id} must stay generic (matched ${pattern})`)
    }
  }
})

test('the graph page edits goals only through the task document', () => {
  const read = (path: string) => readFileSync(fileURLToPath(new URL(`../src/${path}`, import.meta.url)), 'utf8')
  const panel = read('components/graph/GraphPanel.tsx')
  assert.doesNotMatch(panel, /GoalEditorDialog|setEditingGoal|>管理</, 'goal text is edited only in the task document')
  assert.match(panel, /任务文档和内置约束可在「项目文档」里改/)
})
