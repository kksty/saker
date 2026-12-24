import { after, afterEach, before, test } from 'node:test'
import assert from 'node:assert/strict'
import { fileURLToPath } from 'node:url'
import React from 'react'
import { act, create, type ReactTestRenderer } from 'react-test-renderer'
import react from '@vitejs/plugin-react-swc'
import { createTestServer } from './helpers/vite.ts'

const uiStub = {
  name: 'stub-cyber-ui',
  enforce: 'pre' as const,
  resolveId(id: string) { return id === '@cyber/ui' ? '\0stub-cyber-ui' : null },
  load(id: string) {
    if (id !== '\0stub-cyber-ui') return null
    return [
      "import React from 'react'",
      "const without = (props, keys) => { const out = { ...props }; for (const k of keys) delete out[k]; return out }",
      "export const Button = ({ children, variant, size, ...props }) => React.createElement('button', props, children)",
      "export const Dialog = ({ open, children }) => open ? React.createElement('div', { role: 'dialog' }, children) : null",
      "export const DialogContent = ({ children }) => React.createElement('div', null, children)",
      "export const DialogFooter = ({ children }) => React.createElement('div', null, children)",
      "export const DialogHeader = ({ children }) => React.createElement('div', null, children)",
      "export const DialogTitle = ({ children }) => React.createElement('h2', null, children)",
      "export const DialogDescription = ({ children }) => React.createElement('p', null, children)",
      "export const Field = ({ label, hint, error, children }) => React.createElement('div', null, React.createElement('span', null, label), hint ? React.createElement('span', null, hint) : null, error ? React.createElement('span', null, error) : null, children)",
      "export const Input = (props) => React.createElement('input', without(props, ['aria-label']))",
      "export const Textarea = (props) => React.createElement('textarea', props)",
      "export const Callout = ({ children }) => React.createElement('div', null, children)",
      "export const Spinner = (props) => React.createElement('span', props)",
    ].join('\n')
  },
}

let server: Awaited<ReturnType<typeof createTestServer>>
let CreateGoalDialog: React.ComponentType<any>
let api: any
let renderer: ReactTestRenderer | undefined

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
  CreateGoalDialog = (await server.ssrLoadModule('/src/components/CreateGoalDialog.tsx')).CreateGoalDialog
  api = (await server.ssrLoadModule('/src/lib/api.ts')).api
})
afterEach(async () => { await act(async () => { renderer?.unmount(); renderer = undefined }) })
after(async () => { await server?.close() })

function button(label: string) {
  return renderer!.root.findAllByType('button').find((node) => node.children.join('') === label)!
}

function foldButton(label: string) {
  return renderer!.root.findAllByType('button').find((node) => node.children.join('').includes(label))!
}

test('不声明清单时 createGoal 不携带清单参数，选择逐项清单后清单进请求', async () => {
  const creates: unknown[][] = []
  api.createGoal = async (...args: unknown[]) => { creates.push(args); return {} }
  await act(async () => {
    renderer = create(React.createElement(CreateGoalDialog, { open: true, onOpenChange: () => {}, onCreated: () => {} }))
  })
  const areas = renderer!.root.findAllByType('textarea')
  await act(async () => { areas[0].props.onChange({ target: { value: '从 VPN 入口开始' } }) })
  await act(async () => { areas[1].props.onChange({ target: { value: '拿到域管' } }) })
  await act(async () => { button('创建').props.onClick() })
  assert.deepEqual(creates, [['拿到域管', '从 VPN 入口开始', undefined]], '不声明时第三参数是 undefined，键不进请求体')

  const refilled = renderer!.root.findAllByType('textarea')
  await act(async () => { refilled[0].props.onChange({ target: { value: '从 VPN 入口开始' } }) })
  await act(async () => { refilled[1].props.onChange({ target: { value: '拿到域管' } }) })
  await act(async () => { foldButton('验收清单（可选）').props.onClick() })
  await act(async () => { renderer!.root.findByProps({ 'aria-label': '清单模式' }).props.onChange({ target: { value: 'all' } }) })
  await act(async () => {
    renderer!.root.findByProps({ placeholder: 'goal-document@v3' }).props.onChange({ target: { value: 'goal-document@v1' } })
  })
  await act(async () => { button('添加成员').props.onClick() })
  await act(async () => {
    renderer!.root.findByProps({ placeholder: 'host|endpoint|/path' }).props.onChange({ target: { value: '10.0.0.5|endpoint|/a' } })
  })
  await act(async () => { button('创建').props.onClick() })
  assert.equal(creates.length, 2)
  const patch = creates[1][2] as Record<string, unknown>
  assert.equal(patch.mode, 'all')
  assert.equal(patch.source, 'goal-document@v1')
  assert.deepEqual(patch.members, [{ key: '10.0.0.5|endpoint|/a' }])
})
