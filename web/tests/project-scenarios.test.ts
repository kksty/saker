import { test } from 'node:test'
import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { fileURLToPath } from 'node:url'
import {
  DEFAULT_PROJECT_KIND,
  PROJECT_KINDS,
  TASK_TEMPLATES,
  projectKindLabel,
  taskTemplatesFor,
} from '../src/lib/project-scenarios.ts'

const read = (path: string) => readFileSync(fileURLToPath(new URL(`../src/${path}`, import.meta.url)), 'utf8')

test('built-in task templates cover the pentest project type', () => {
  assert.equal(TASK_TEMPLATES.length, 6, 'the pentest project type carries six task templates')
  assert.deepEqual(
    TASK_TEMPLATES.map((template) => template.id),
    ['daily-pentest', 'attack-defense', 'intranet-pentest', 'retest', 'surface-mapping', 'ctf'],
  )
  const labels = TASK_TEMPLATES.map((template) => template.label)
  for (const label of ['日常渗透', '攻防演练', '内网渗透', '漏洞复测', '暴露面测绘', 'CTF 夺旗']) {
    assert.ok(labels.includes(label), `missing built-in task template ${label}`)
  }
  assert.equal(labels.includes('代码审计'), false, 'the code-audit template is retired')
  const ids = new Set<string>()
  for (const template of TASK_TEMPLATES) {
    assert.ok(template.id.length > 0)
    assert.equal(ids.has(template.id), false, `duplicate task template id ${template.id}`)
    ids.add(template.id)
    assert.ok(template.label.trim().length > 0, `${template.id}: label`)
    assert.ok(template.hint.trim().length > 0, `${template.id}: hint`)
    assert.ok(template.task.trim().length >= 80, `${template.id}: task template must be usable after filling`)
    assert.match(template.task, /【[^】]+】/, `${template.id}: task template carries fill-in sections`)
    assert.match(template.task, /请填写/, `${template.id}: task template asks for the operator's scope and conditions`)
    assert.deepEqual(template.kinds, ['pentest'], `${template.id}: only the pentest project type is supported`)
    assert.deepEqual(Object.keys(template).sort(), ['hint', 'id', 'kinds', 'label', 'task'],
      `${template.id}: a task template fills only the unified task document and its label/hint`)
  }
})

test('task templates are filtered by project type and the only supported type is pentest', () => {
  assert.deepEqual(PROJECT_KINDS, [{ id: 'pentest', label: '渗透测试' }])
  assert.equal(DEFAULT_PROJECT_KIND, 'pentest')
  assert.equal(projectKindLabel('pentest'), '渗透测试')
  assert.equal(taskTemplatesFor(DEFAULT_PROJECT_KIND).length, TASK_TEMPLATES.length)
  assert.deepEqual(taskTemplatesFor('pentest').map((template) => template.id), TASK_TEMPLATES.map((template) => template.id))
  assert.deepEqual(taskTemplatesFor('audit' as never), [], 'unknown project types get no templates')
})

test('the task template library no longer carries the old start/end goal fields', () => {
  const source = read('lib/project-scenarios.ts')
  assert.doesNotMatch(source, /presetID|GOAL_PRESETS|scenarioPreset|statement|start:/,
    'task templates are not old goal-preset compositions')
  for (const template of TASK_TEMPLATES) {
    assert.doesNotMatch(template.task, /起点|终点/, `${template.id} must use the unified task document`)
  }
})

test('the new-project dialog writes the task template task directly', () => {
  const dialog = read('components/NewProjectDialog.tsx')
  assert.doesNotMatch(dialog, /goal-presets|presetTask|scenarioPreset|statement|\.start\b/,
    'the dialog must not glue a legacy start/end pair')
  assert.match(dialog, /setTask\(template\.task\)/)
  assert.match(dialog, /task === template\.task/)
  assert.match(dialog, /taskTemplatesFor\(projectKind\)/)
  assert.match(dialog, /data-task-template=\{template\.id\}/)
  assert.match(dialog, /data-project-kind=\{projectKind\}/)
})

test('the new-project dialog shows the fixed project type and the selected template hint', () => {
  const dialog = read('components/NewProjectDialog.tsx')
  assert.match(dialog, /当前只支持渗透测试项目类型，创建后只读/)
  assert.match(dialog, /activeTemplate\.hint/)
  assert.match(dialog, /任务模板（可选，默认任务描述）/)
  assert.doesNotMatch(dialog, /场景（可选）/)
})

test('task templates stay generic for a broad pentest platform and carry no constraint text', () => {
  const banned = [
    /\b\d{1,3}\.\d{1,3}\.\d{1,3}\.\d{1,3}\b/,
    /https?:\/\//i,
    /\b[\w-]+\.(com|cn|net|org|io|gov)\b/i,
    /\b(nmap|masscan|sqlmap|metasploit|nuclei|gogo|fscan|burp|cobalt)\b/i,
    /admin:\S+/,
  ]
  for (const template of TASK_TEMPLATES) {
    const text = [template.label, template.hint, template.task].join('\n')
    for (const pattern of banned) {
      assert.equal(pattern.test(text), false, `${template.id} must stay generic (matched ${pattern})`)
    }
    assert.doesNotMatch(text, /内置约束|约束文档|硬线/, `${template.id} must not carry constraint text`)
    assert.doesNotMatch(text, /\u7ea2\u961f|作战|无动作|不做动作|优先最短可利用链/, `${template.id} must stay neutral`)
  }
})

test('the retired code-audit template and its tooling hints are gone', () => {
  assert.equal(TASK_TEMPLATES.some((template) => template.id === 'code-audit'), false)
  const source = read('lib/project-scenarios.ts')
  assert.doesNotMatch(source, /code-audit|代码审计|rg、ast-grep|osv-scanner|宿主机 PATH|cyber-audit/)
})

test('the attack-defense template does not depend on flags', () => {
  const attackDefense = TASK_TEMPLATES.find((template) => template.id === 'attack-defense')
  assert.ok(attackDefense, 'the attack-defense template is built in')
  const text = [attackDefense.label, attackDefense.hint, attackDefense.task].join('\n')
  assert.doesNotMatch(text, /flag/i, 'attack-defense must not rely on flags')
  for (const want of ['演练规则', '计分', '得分点', '可复核', '证明原文', '前置条件', '立即停止']) {
    assert.ok(attackDefense.task.includes(want), `attack-defense template lost ${want}`)
  }
})

test('the CTF template states the simple core goal of capturing all flags', () => {
  const ctf = TASK_TEMPLATES.find((template) => template.id === 'ctf')
  assert.ok(ctf, 'the CTF template is built in')
  assert.equal(ctf.label, 'CTF 夺旗')
  assert.match(ctf.task, /拿到所有 flag/)
  assert.match(ctf.task, /按赛题规则完成全部题目/)
  assert.match(ctf.task, /赛题规则/)
  assert.match(ctf.task, /可复核/)
})

test('the daily scenario states the broad-coverage requirement directly', () => {
  const daily = TASK_TEMPLATES.find((template) => template.id === 'daily-pentest')
  assert.ok(daily, 'the daily pentest template is built in')
  for (const want of ['本次要求广覆盖', '尽可能多挖漏洞', '扩展入口、参数与测试面', '不设固定漏洞数量或配额']) {
    assert.ok(daily.task.includes(want), `daily template lost ${want}`)
  }
  assert.match(daily.hint, /广覆盖漏洞挖掘/, 'the template label describes the built-in engagement')
})

test('built-in task books state requirements directly instead of referring back to the task document', () => {
  for (const template of TASK_TEMPLATES) {
    assert.doesNotMatch(
      template.task,
      /若任务要求|若任务只要求|如果任务|按任务文档的目标|本任务不默认/,
      `${template.id} must read as the task itself, not as conditional guidance`,
    )
  }
})

test('the graph page edits goals only through the task document', () => {
  const panel = read('components/graph/GraphPanel.tsx')
  assert.doesNotMatch(panel, /GoalEditorDialog|setEditingGoal|>管理</, 'goal text is edited only in the task document')
  assert.match(panel, /任务文档和内置约束可在「项目文档」里改/)
})
