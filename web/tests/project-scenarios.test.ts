import { test } from 'node:test'
import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { fileURLToPath } from 'node:url'
import { PROJECT_SCENARIOS } from '../src/lib/project-scenarios.ts'

const read = (path: string) => readFileSync(fileURLToPath(new URL(`../src/${path}`, import.meta.url)), 'utf8')

test('built-in scenarios cover routine testing, exercises, intranet work and code audit', () => {
  assert.ok(PROJECT_SCENARIOS.length >= 6, `expected a usable scenario library, got ${PROJECT_SCENARIOS.length}`)
  const labels = PROJECT_SCENARIOS.map((scenario) => scenario.label)
  for (const label of ['日常渗透', '攻防演练', '内网渗透', '代码审计', '漏洞复测', '暴露面测绘']) {
    assert.ok(labels.includes(label), `missing built-in scenario ${label}`)
  }
  const ids = new Set<string>()
  for (const scenario of PROJECT_SCENARIOS) {
    assert.ok(scenario.id.length > 0)
    assert.equal(ids.has(scenario.id), false, `duplicate scenario id ${scenario.id}`)
    ids.add(scenario.id)
    assert.ok(scenario.label.trim().length > 0, `${scenario.id}: label`)
    assert.ok(scenario.hint.trim().length > 0, `${scenario.id}: hint`)
    assert.ok(scenario.task.trim().length >= 80, `${scenario.id}: task template must be usable after filling`)
    assert.match(scenario.task, /【[^】]+】/, `${scenario.id}: task template carries fill-in sections`)
    assert.match(scenario.task, /请填写/, `${scenario.id}: task template asks for the operator's scope and conditions`)
    assert.deepEqual(Object.keys(scenario).sort(), ['hint', 'id', 'label', 'task'],
      `${scenario.id}: a scenario fills only the unified task document and its label/hint`)
  }
})

test('the scenario library no longer carries the old start/end goal fields', () => {
  const source = read('lib/project-scenarios.ts')
  assert.doesNotMatch(source, /presetID|GOAL_PRESETS|scenarioPreset|statement|start:/,
    'project scenarios are not old goal-preset compositions')
  for (const scenario of PROJECT_SCENARIOS) {
    assert.doesNotMatch(scenario.task, /起点|终点/, `${scenario.id} must use the unified task document`)
  }
})

test('the new-project dialog writes the scenario task directly', () => {
  const dialog = read('components/NewProjectDialog.tsx')
  assert.doesNotMatch(dialog, /goal-presets|presetTask|scenarioPreset|statement|\.start\b/,
    'the dialog must not glue a legacy start/end pair')
  assert.match(dialog, /setTask\(scenario\.task\)/)
  assert.match(dialog, /task === scenario\.task/)
})

test('scenarios stay generic for a broad pentest platform and carry no constraint text', () => {
  const banned = [
    /\b\d{1,3}\.\d{1,3}\.\d{1,3}\.\d{1,3}\b/,
    /https?:\/\//i,
    /\b[\w-]+\.(com|cn|net|org|io|gov)\b/i,
    /\b(nmap|masscan|sqlmap|metasploit|nuclei|gogo|fscan|burp|cobalt)\b/i,
    /admin:\S+/,
  ]
  for (const scenario of PROJECT_SCENARIOS) {
    const text = [scenario.label, scenario.hint, scenario.task].join('\n')
    for (const pattern of banned) {
      assert.equal(pattern.test(text), false, `${scenario.id} must stay generic (matched ${pattern})`)
    }
    assert.doesNotMatch(text, /内置约束|约束文档|硬线/, `${scenario.id} must not carry constraint text`)
    assert.doesNotMatch(text, /\u7ea2\u961f|作战|无动作|不做动作|优先最短可利用链/, `${scenario.id} must stay neutral`)
  }
})

test('the code-audit scenario asks for source locations, reachability and verification', () => {
  const audit = PROJECT_SCENARIOS.find((scenario) => scenario.id === 'code-audit')
  assert.ok(audit, 'the code-audit scenario is built in')
  for (const want of ['文件与行号', '触发路径或数据流', '前置条件', '最小复现/验证步骤', '修复建议', '静态推断与已验证结论分开标注']) {
    assert.ok(audit.task.includes(want), `code-audit scenario lost ${want}`)
  }
  assert.match(audit.hint, /宿主机 PATH/)
  assert.match(audit.task, /rg、ast-grep、osv-scanner/)
  assert.doesNotMatch(audit.hint, /audit 节点/)
})

test('the daily scenario states the broad-coverage requirement directly', () => {
  const daily = PROJECT_SCENARIOS.find((scenario) => scenario.id === 'daily-pentest')
  assert.ok(daily, 'the daily pentest scenario is built in')
  for (const want of ['本次要求广覆盖', '尽可能多挖漏洞', '扩展入口、参数与测试面', '不设固定漏洞数量或配额']) {
    assert.ok(daily.task.includes(want), `daily scenario lost ${want}`)
  }
  assert.match(daily.hint, /广覆盖漏洞挖掘/, 'the scenario label describes the built-in engagement')
})

test('built-in task books state requirements directly instead of referring back to the task document', () => {
  for (const scenario of PROJECT_SCENARIOS) {
    assert.doesNotMatch(
      scenario.task,
      /若任务要求|若任务只要求|如果任务|按任务文档的目标|本任务不默认/,
      `${scenario.id} must read as the task itself, not as conditional guidance`,
    )
  }
})

test('the graph page edits goals only through the task document', () => {
  const panel = read('components/graph/GraphPanel.tsx')
  assert.doesNotMatch(panel, /GoalEditorDialog|setEditingGoal|>管理</, 'goal text is edited only in the task document')
  assert.match(panel, /任务文档和内置约束可在「项目文档」里改/)
})
