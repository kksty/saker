import { after, afterEach, before, test } from 'node:test'
import assert from 'node:assert/strict'
import { fileURLToPath } from 'node:url'
import React from 'react'
import { act, create, type ReactTestRenderer } from 'react-test-renderer'
import react from '@vitejs/plugin-react-swc'
import { createTestServer } from './helpers/vite.ts'

const uiStub = {
  name: 'stub-cyber-ui-dialogs',
  enforce: 'pre' as const,
  resolveId(id: string) { return id === '@cyber/ui' ? '\0stub-cyber-ui-dialogs' : null },
  load(id: string) {
    if (id !== '\0stub-cyber-ui-dialogs') return null
    return [
      "import React from 'react'",
      "const without = (props, keys) => { const out = { ...props }; for (const k of keys) delete out[k]; return out }",
      "export const Button = ({ children, variant, size, active, ...props }) => React.createElement('button', props, children)",
      "const DIALOG_ONLY = ['onCloseAutoFocus', 'onEscapeKeyDown', 'onPointerDownOutside', 'onInteractOutside', 'asChild', 'forceMount']",
      "export const Dialog = ({ open, children }) => open ? React.createElement('div', { role: 'dialog' }, children) : null",
      "export const DialogContent = ({ children, ...props }) => React.createElement('div', without(props, DIALOG_ONLY), children)",
      "export const DialogHeader = ({ children }) => React.createElement('div', null, children)",
      "export const DialogTitle = ({ children }) => React.createElement('h2', null, children)",
      "export const DialogDescription = ({ children }) => React.createElement('p', null, children)",
      "export const DialogFooter = ({ children }) => React.createElement('div', null, children)",
      "export const Field = ({ label, hint, error, children }) => React.createElement('div', null, React.createElement('span', null, label), children, error ? React.createElement('span', null, error) : hint ? React.createElement('span', null, hint) : null)",
      "export const Input = React.forwardRef((props, ref) => React.createElement('input', { ...props, ref }))",
      "export const Textarea = React.forwardRef((props, ref) => React.createElement('textarea', { ...props, ref }))",
      "export const Callout = ({ children }) => React.createElement('div', null, children)",
      "export const Spinner = () => React.createElement('span', null, '…')",
      "export const Switch = (props) => React.createElement('button', { ...props, role: 'switch' })",
    ].join('\n')
  },
}

let server: Awaited<ReturnType<typeof createTestServer>>
let NewProjectDialog: any, SealGoalDialog: any, api: any
let renderer: ReactTestRenderer | undefined
const originalWindow = Object.getOwnPropertyDescriptor(globalThis, 'window')
const originalDocument = Object.getOwnPropertyDescriptor(globalThis, 'document')
let assigned: string[] = []
let focused: string[] = []

before(async () => {
  server = await createTestServer({
    configFile: false,
    root: fileURLToPath(new URL('..', import.meta.url)),
    plugins: [react(), uiStub],
    esbuild: false,
    resolve: {
      alias: [{ find: '@', replacement: fileURLToPath(new URL('../src', import.meta.url)) }],
      dedupe: ['react', 'react-dom', 'react/jsx-runtime', 'react/jsx-dev-runtime'],
    },
  })
  NewProjectDialog = (await server.ssrLoadModule('/src/components/NewProjectDialog.tsx')).NewProjectDialog
  SealGoalDialog = (await server.ssrLoadModule('/src/components/SealGoalDialog.tsx')).SealGoalDialog
  api = (await server.ssrLoadModule('/src/lib/api.ts')).api
  const storage = new Map<string, string>()
  Object.defineProperty(globalThis, 'window', {
    configurable: true,
    value: {
      location: { pathname: '/p/p1/', search: '', hash: '', assign: (url: string) => { assigned.push(url) } },
      sessionStorage: { getItem: (key: string) => storage.get(key) ?? null, setItem: (key: string, value: string) => storage.set(key, value) },
      addEventListener() {},
      removeEventListener() {},
      setInterval,
      clearInterval,
    },
  })
  Object.defineProperty(globalThis, 'document', {
    configurable: true,
    value: {
      getElementById: (id: string) => id === 'seal-goal-close' ? { focus: () => focused.push(id) } : null,
      addEventListener() {},
      removeEventListener() {},
    },
  })
})

afterEach(async () => {
  await act(async () => { renderer?.unmount(); renderer = undefined })
  assigned = []
  focused = []
})

after(async () => {
  if (originalWindow) Object.defineProperty(globalThis, 'window', originalWindow)
  else Reflect.deleteProperty(globalThis, 'window')
  if (originalDocument) Object.defineProperty(globalThis, 'document', originalDocument)
  else Reflect.deleteProperty(globalThis, 'document')
  await server?.close()
})

function text(): string {
  return JSON.stringify(renderer!.toJSON())
}
function button(label: string) {
  return renderer!.root.findAllByType('button').find((node) => String(node.children.join('')) === label)!
}
async function click(label: string) {
  await act(async () => { button(label).props.onClick() })
}

test('the new-project form validates on submit, marks the field and links its error', async () => {
  const changes: boolean[] = []
  api.createProject = async () => ({ id: 'p_new' })
  await act(async () => {
    renderer = create(React.createElement(NewProjectDialog, { open: true, onOpenChange: (open: boolean) => changes.push(open) }))
  })
  const name = renderer!.root.findByProps({ 'aria-label': '项目名称' })
  assert.equal(name.props.required, true)
  await click('创建并开始')
  assert.ok(text().includes('项目名称不能为空'))
  assert.equal(renderer!.root.findByProps({ 'aria-label': '项目名称' }).props['aria-invalid'], true)
  assert.equal(renderer!.root.findByProps({ 'aria-label': '项目名称' }).props['aria-describedby'], 'new-project-name-error')

  await act(async () => { renderer!.root.findByProps({ 'aria-label': '项目名称' }).props.onChange({ target: { value: ' NX 门户 ' } }) })
  await click('创建并开始')
  const textareas = renderer!.root.findAllByType('textarea')
  assert.equal(textareas[0].props['aria-invalid'], true, 'the start field is the next required field')
  assert.ok(!text().includes('项目名称不能为空'), 'the fixed field stops showing its error')
})

test('a complete new-project form submits trimmed values and closes on success', async () => {
  const changes: boolean[] = []
  const created: unknown[][] = []
  api.createProject = async (...args: unknown[]) => { created.push(args); return { id: 'p_new' } }
  await act(async () => {
    renderer = create(React.createElement(NewProjectDialog, { open: true, onOpenChange: (open: boolean) => changes.push(open) }))
  })
  await act(async () => { renderer!.root.findByProps({ 'aria-label': '项目名称' }).props.onChange({ target: { value: ' NX 门户 ' } }) })
  const textareas = renderer!.root.findAllByType('textarea')
  await act(async () => { textareas[0].props.onChange({ target: { value: ' 门户登录口，拿到越权证据 ' } }) })
  await click('创建并开始')
  assert.equal(created.length, 1)
  assert.deepEqual(created[0].slice(0, 2), ['NX 门户', '门户登录口，拿到越权证据'])
  assert.deepEqual(created[0][3], { start: true, kind: 'pentest' }, '创建并开始 asks the server for the first round')
  assert.deepEqual(changes, [false])
  assert.ok(assigned[0].startsWith('/p/p_new/'))
  assert.ok(!assigned[0].includes('autorun'), 'the round is the server create action, not a page flag')
})

test('a project scenario fills the task document and leaves constraints to the operator', async () => {
  const scenarios = (await server.ssrLoadModule('/src/lib/project-scenarios.ts')).TASK_TEMPLATES as Array<{
    id: string; task: string
  }>
  const scenario = scenarios.find((item) => item.id === 'attack-defense')!
  const defaults = (await server.ssrLoadModule('/src/lib/project-defaults.ts')).DEFAULT_PROJECT_CONSTRAINTS as string
  const changes: boolean[] = []
  const created: unknown[][] = []
  api.createProject = async (...args: unknown[]) => { created.push(args); return { id: 'p_new' } }
  await act(async () => {
    renderer = create(React.createElement(NewProjectDialog, { open: true, onOpenChange: (open: boolean) => changes.push(open) }))
  })

  await act(async () => { renderer!.root.findByProps({ 'data-task-template': 'attack-defense' }).props.onClick() })
  const afterScenario = renderer!.root.findAllByType('textarea').map((area) => area.props.value)
  assert.equal(afterScenario[0], scenario.task)
  assert.equal(afterScenario.length, 2, 'task plus the constraint document')
  assert.equal(created.length, 0, 'a scenario only fills the form')

  await act(async () => { renderer!.root.findByProps({ 'aria-label': '项目名称' }).props.onChange({ target: { value: ' 测评示例 ' } }) })
  await click('只创建')
  assert.equal(created.length, 1)
  assert.deepEqual(created[0], ['测评示例', scenario.task, defaults, { start: false, kind: 'pentest' }])
  assert.deepEqual(changes, [false])
})

test('the new-project form opens with no scenario chosen and empty fields', async () => {
  const scenarios = (await server.ssrLoadModule('/src/lib/project-scenarios.ts')).TASK_TEMPLATES as Array<{ id: string }>
  await act(async () => {
    renderer = create(React.createElement(NewProjectDialog, { open: true, onOpenChange() {} }))
  })
  const chips = renderer!.root.findAll((node) => typeof node.type === 'string' && node.props['data-task-template'] !== undefined)
  assert.equal(chips.length, scenarios.length, 'all built-in scenarios are offered')
  assert.deepEqual(chips.map((chip) => chip.props['aria-pressed']), scenarios.map(() => false), 'none is selected by default')
  const areas = renderer!.root.findAllByType('textarea')
  assert.equal(areas[0].props.value, '', 'task starts empty')
  assert.equal(areas.length, 2)
  assert.ok(String(areas[1].props.value).includes('不要删除或修改真实数据'), '内置约束 defaults to on')
})

test('scenario buttons have group labels with no click forwarding', async () => {
  await act(async () => {
    renderer = create(React.createElement(NewProjectDialog, { open: true, onOpenChange() {} }))
  })
  for (const button of renderer!.root.findAll((node) =>
    node.type === 'button' && node.props['data-task-template'])) {
    let ancestor = button.parent
    let fieldset = null
    while (ancestor) {
      assert.notEqual(ancestor.type, 'label', 'clicking group copy must not activate a button')
      if (ancestor.type === 'fieldset') fieldset = ancestor
      ancestor = ancestor.parent
    }
    assert.ok(fieldset?.findByType('legend'), 'the group still has an accessible name')
  }
})

test('reopening the project form clears validation from the previous visit', async () => {
  const props = { onOpenChange() {} }
  await act(async () => {
    renderer = create(React.createElement(NewProjectDialog, { ...props, open: true }))
  })
  await click('只创建')
  assert.ok(text().includes('项目名称不能为空'))
  await act(async () => renderer!.update(React.createElement(NewProjectDialog, { ...props, open: false })))
  await act(async () => renderer!.update(React.createElement(NewProjectDialog, { ...props, open: true })))
  assert.ok(!text().includes('项目名称不能为空'), 'the alert belongs to the previous submit attempt')
})

test('pressing the active scenario chip again clears both fields', async () => {
  await act(async () => {
    renderer = create(React.createElement(NewProjectDialog, { open: true, onOpenChange() {} }))
  })
  const attackDefense = () => renderer!.root.findByProps({ 'data-task-template': 'attack-defense' })
  await act(async () => { attackDefense().props.onClick() })
  const filled = renderer!.root.findAllByType('textarea').map((area) => area.props.value)
  assert.ok(filled[0], 'the first press fills the task document')
  assert.equal(attackDefense().props['aria-pressed'], true)

  await act(async () => { attackDefense().props.onClick() })
  const cleared = renderer!.root.findAllByType('textarea').map((area) => area.props.value)
  assert.equal(cleared[0], '', 'task is empty again')
  assert.equal(attackDefense().props['aria-pressed'], false, 'the scenario is unselected')
  assert.equal(cleared.length, 2, 'the constraint document is untouched by a scenario toggle')
})

test('a costly closeout starts the focus on the safe action, not on the model call', async () => {
  await act(async () => {
    renderer = create(React.createElement(SealGoalDialog, {
      goal: { id: 'g1', statement: '拿到域管' }, open: true, onOpenChange() {},
    }))
  })
  const content = renderer!.root.findAll((node) => typeof node.type === 'string' && Boolean(node.props?.onOpenAutoFocus))
    .find((node) => node.props.onOpenAutoFocus)!
  let prevented = false
  await act(async () => { content.props.onOpenAutoFocus({ preventDefault: () => { prevented = true } }) })
  assert.equal(prevented, true)
  assert.deepEqual(focused, ['seal-goal-close'])
})

test('project options are sent with creation, before the first round', async () => {
  const created: unknown[][] = []
  api.createProject = async (...args: unknown[]) => { created.push(args); return { id: 'p_new' } }
  await act(async () => {
    renderer = create(React.createElement(NewProjectDialog, { open: true, onOpenChange() {} }))
  })
  await act(async () => { renderer!.root.findByProps({ 'aria-label': '项目名称' }).props.onChange({ target: { value: '选项示例' } }) })
  const textareas = renderer!.root.findAllByType('textarea')
  await act(async () => { textareas[0].props.onChange({ target: { value: '任务文本' } }) })
  await act(async () => { renderer!.root.findByProps({ 'aria-label': '新项目的执行者并发' }).props.onChange({ target: { value: '8' } }) })
  await act(async () => { renderer!.root.findByProps({ 'aria-label': '新项目的指挥官单轮时限' }).props.onChange({ target: { value: ' 15m ' } }) })
  await click('只创建')
  assert.equal(created.length, 1)
  assert.deepEqual(created[0][3], { start: false, kind: 'pentest', max_runs: 8, round_timeout: '15m' })
})

test('an empty option field inherits the instance instead of sending a value', async () => {
  const created: unknown[][] = []
  api.createProject = async (...args: unknown[]) => { created.push(args); return { id: 'p_new' } }
  await act(async () => {
    renderer = create(React.createElement(NewProjectDialog, { open: true, onOpenChange() {} }))
  })
  await act(async () => { renderer!.root.findByProps({ 'aria-label': '项目名称' }).props.onChange({ target: { value: '默认示例' } }) })
  const textareas = renderer!.root.findAllByType('textarea')
  await act(async () => { textareas[0].props.onChange({ target: { value: '任务' } }) })
  await click('只创建')
  assert.deepEqual(created[0][3], { start: false, kind: 'pentest' })
})

test('an invalid concurrency blocks creation and marks the field', async () => {
  let calls = 0
  api.createProject = async () => { calls++; return { id: 'p_new' } }
  await act(async () => {
    renderer = create(React.createElement(NewProjectDialog, { open: true, onOpenChange() {} }))
  })
  await act(async () => { renderer!.root.findByProps({ 'aria-label': '项目名称' }).props.onChange({ target: { value: '非法并发' } }) })
  const textareas = renderer!.root.findAllByType('textarea')
  await act(async () => { textareas[0].props.onChange({ target: { value: '任务' } }) })
  await act(async () => { renderer!.root.findByProps({ 'aria-label': '新项目的执行者并发' }).props.onChange({ target: { value: '8.5' } }) })
  await click('创建并开始')
  assert.equal(calls, 0, 'an invalid concurrency never reaches the server')
  assert.equal(renderer!.root.findByProps({ 'aria-label': '新项目的执行者并发' }).props['aria-invalid'], true)
  assert.ok(text().includes('执行者并发必须是非负整数'))
})

test('the dialog shows the fixed project type and the selected task template hint', async () => {
  const templates = (await server.ssrLoadModule('/src/lib/project-scenarios.ts')).TASK_TEMPLATES as Array<{
    id: string; hint: string
  }>
  await act(async () => {
    renderer = create(React.createElement(NewProjectDialog, { open: true, onOpenChange() {} }))
  })
  const kind = renderer!.root.findByProps({ 'data-project-kind': 'pentest' })
  assert.equal(String(kind.children.join('')), '渗透测试')
  assert.ok(text().includes('当前只支持渗透测试项目类型，创建后只读'))
  const ctf = templates.find((template) => template.id === 'ctf')!
  const ctfButton = () => renderer!.root.findByProps({ 'data-task-template': 'ctf' })
  assert.equal(ctfButton().props.title, ctf.hint)
  await act(async () => { ctfButton().props.onClick() })
  assert.ok(text().includes(ctf.hint), 'the selected template hint is visible in the dialog')
  assert.equal(ctfButton().props['aria-pressed'], true)
})
