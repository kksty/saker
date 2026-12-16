// 世界知识编辑草稿：点其他列表条目时，没改过的表单直接切换，改过的先确认；
// 切换分栏/来源/标签始终保留草稿，不弹确认；表单里的「取消」是明确放弃，不再问。
// 单元测试把 @cyber/ui 换成原生元素 + 可控的 useConfirm（真实 Radix Dialog 需要
// DOM portal），同时直接测 kbEditBaseline/kbDraftDirty 这两个纯 helper。
import { after, afterEach, before, test } from 'node:test'
import assert from 'node:assert/strict'
import { fileURLToPath } from 'node:url'
import React from 'react'
import { act, create, type ReactTestInstance, type ReactTestRenderer } from 'react-test-renderer'
import react from '@vitejs/plugin-react-swc'
import { createTestServer } from './helpers/vite.ts'

const uiStub = {
  name: 'stub-cyber-ui-knowledge',
  enforce: 'pre' as const,
  resolveId(id: string) { return id === '@cyber/ui' ? '\0stub-cyber-ui-knowledge' : null },
  load(id: string) {
    if (id !== '\0stub-cyber-ui-knowledge') return null
    return [
      "import React from 'react'",
      "const base = (props, keys) => { const out = { ...props }; for (const key of keys) delete out[key]; return out }",
      "export const Button = ({ children, variant, size, active, asChild, ...props }) => React.createElement('button', { type: 'button', ...props }, children)",
      "export const Chip = ({ children, active = false, ...props }) => React.createElement('button', { type: 'button', ...props, 'aria-pressed': active }, children)",
      "export const ListRow = ({ children, active = false, leading, ...props }) => React.createElement('button', { type: 'button', ...props, 'aria-pressed': active }, children)",
      "export const Input = (props) => React.createElement('input', props)",
      "export const Textarea = (props) => React.createElement('textarea', props)",
      "export const Field = ({ label, hint, error, children }) => React.createElement('div', null, React.createElement('span', null, label), children)",
      "export const Badge = ({ children }) => React.createElement('span', null, children)",
      "export const Callout = ({ children }) => React.createElement('div', null, children)",
      "export const EmptyState = ({ title, description }) => React.createElement('div', null, title, description)",
      "export const SkeletonList = () => null",
      "export const Spinner = () => null",
      "const ToggleContext = React.createContext({ value: '', onValueChange: () => {} })",
      "export const ToggleGroup = ({ value, onValueChange, children, ariaLabel }) => React.createElement('div', { role: 'group', 'aria-label': ariaLabel }, React.createElement(ToggleContext.Provider, { value: { value, onValueChange } }, children))",
      "export const ToggleGroupItem = ({ value, children }) => { const group = React.useContext(ToggleContext); return React.createElement('button', { type: 'button', 'aria-pressed': group.value === value, onClick: () => group.onValueChange(value) }, children) }",
      "export function useConfirm() { return globalThis.__knowledgeConfirm }",
    ].join('\n')
  },
}

let server: Awaited<ReturnType<typeof createTestServer>>
let Knowledge: React.ComponentType
let api: any
let kbEditBaseline: (entry: any, reason: string) => any
let kbDraftDirty: (draft: { entry: any; reason: string }, baseline: any) => boolean
let renderer: ReactTestRenderer | undefined
let confirmations: any[] = []
let resolveConfirm: ((value: boolean) => void) | null = null
const globals = ['window', 'document'] as const
const originals = globals.map(key => Object.getOwnPropertyDescriptor(globalThis, key))

before(async () => {
  server = await createTestServer({
    configFile: false,
    root: fileURLToPath(new URL('..', import.meta.url)),
    plugins: [react(), uiStub],
    esbuild: false,
    resolve: {
      alias: [
        { find: '@cyber/theme', replacement: fileURLToPath(new URL('../packages/theme/src', import.meta.url)) },
        { find: '@', replacement: fileURLToPath(new URL('../src', import.meta.url)) },
      ],
      dedupe: ['react', 'react-dom', 'react/jsx-runtime', 'react/jsx-dev-runtime'],
    },
  })
  const knowledge = await server.ssrLoadModule('/src/views/Knowledge.tsx')
  Knowledge = knowledge.Knowledge
  kbEditBaseline = knowledge.kbEditBaseline
  kbDraftDirty = knowledge.kbDraftDirty
  api = (await server.ssrLoadModule('/src/lib/api.ts')).api
  const events = { addEventListener() {}, removeEventListener() {} }
  Object.defineProperty(globalThis, 'window', { configurable: true, value: {
    ...events, setInterval, clearInterval, setTimeout, clearTimeout,
    location: new URL('http://console.test/g/'),
    sessionStorage: { getItem: () => null, setItem() {} },
  } })
  Object.defineProperty(globalThis, 'document', { configurable: true, value: { ...events, visibilityState: 'visible' } })
  ;(globalThis as any).__knowledgeConfirm = (options: any) => {
    confirmations.push(options)
    return new Promise<boolean>(resolve => { resolveConfirm = resolve })
  }
})

afterEach(async () => {
  await act(async () => { renderer?.unmount(); renderer = undefined })
  confirmations = []
  resolveConfirm = null
})

after(async () => {
  delete (globalThis as any).__knowledgeConfirm
  globals.forEach((key, i) => {
    const previous = originals[i]
    if (previous) Object.defineProperty(globalThis, key, previous)
    else Reflect.deleteProperty(globalThis, key)
  })
  await server?.close()
})

function fixtureEntry(): any {
  return {
    id: 'archive-citations', title: '归档引用检查', origin: 'instance',
    description: '检查报告中的引用是否对应已保存的记录。',
    detail: '按归档编号查阅文档，核对版本与更新时间。',
    tags: ['归档', '引用检查'], source: '离线示例', source_refs: [],
  }
}

function asDraft(entry: any, overrides: Record<string, unknown> = {}) {
  return {
    entry: {
      ...entry,
      ...(entry.tags ? { tags: [...entry.tags] } : {}),
      ...(entry.source_refs ? { source_refs: [...entry.source_refs] } : {}),
      ...overrides,
    },
    reason: '',
  }
}

// ---- pure helpers: what counts as an unsaved edit -------------------------

test('an untouched draft is clean, and editing then reverting a field is clean again', () => {
  const entry = fixtureEntry()
  const baseline = kbEditBaseline(entry, '晋升理由')
  assert.equal(kbDraftDirty({ entry: {...entry, tags: [...entry.tags], source_refs: [...entry.source_refs]}, reason: '晋升理由' }, baseline), false)
  const draft = (overrides: Record<string, unknown>, reason = '晋升理由') => ({ entry: {...entry, ...overrides}, reason })
  assert.equal(kbDraftDirty(draft({ title: '新标题' }), baseline), true)
  assert.equal(kbDraftDirty(draft({ title: '归档引用检查' }), baseline), false)
  assert.equal(kbDraftDirty(draft({ id: 'archive-citations-2' }), baseline), true)
  assert.equal(kbDraftDirty(draft({ detail: '改过的正文' }), baseline), true)
  assert.equal(kbDraftDirty(draft({ applicability: '仅限离线示例' }), baseline), true)
  assert.equal(kbDraftDirty(draft({}, '新的晋升理由'), baseline), true)
  assert.equal(kbDraftDirty(draft({}, '晋升理由'), baseline), false)
})

test('tags and source refs compare the way save() trims them, so stray blanks are not edits', () => {
  const entry = { ...fixtureEntry(), source_refs: ['docs/01.md'] }
  const baseline = kbEditBaseline(entry, '')
  // save() trims each tag/ref and drops empty entries before writing.
  assert.equal(kbDraftDirty(asDraft(entry, { tags: [' 归档 ', '', '引用检查'] }), baseline), false)
  assert.equal(kbDraftDirty(asDraft(entry, { source_refs: [' docs/01.md ', ''] }), baseline), false)
  // Real changes still count, including the fields that are not normalized.
  assert.equal(kbDraftDirty(asDraft(entry, { tags: ['归档', '引用检查', '新标签'] }), baseline), true)
  assert.equal(kbDraftDirty(asDraft(entry, { source_refs: ['docs/02.md'] }), baseline), true)
})

test('an absent list and an empty list are the same starting point', () => {
  const entry = fixtureEntry()
  const baseline = kbEditBaseline({ ...entry, tags: undefined, source_refs: undefined }, '')
  assert.equal(kbDraftDirty({ entry: {...entry, tags: [], source_refs: []}, reason: '' }, baseline), false)
  assert.equal(kbDraftDirty({ entry: {...entry, tags: [''], source_refs: []}, reason: '' }, baseline), false)
  assert.equal(kbDraftDirty({ entry: {...entry, tags: ['归档'], source_refs: []}, reason: '' }, baseline), true)
})

test('the baseline snapshots the starting arrays, so later edits cannot hide a change', () => {
  const source = fixtureEntry()
  const baseline = kbEditBaseline(source, '')
  const draft = { entry: {...source, tags: [...source.tags], source_refs: [...source.source_refs]}, reason: '' }
  draft.entry.tags.push('新标签')
  assert.equal(kbDraftDirty(draft, baseline), true)
  // Changing the live entry after the snapshot must not move the starting point.
  source.tags.push('外部改动')
  source.source_refs.push('external.md')
  assert.deepEqual(baseline.entry.tags, ['归档', '引用检查'])
  assert.deepEqual(baseline.entry.source_refs, [])
  assert.equal(kbDraftDirty(asDraft(fixtureEntry()), baseline), false)
})

// ---- component: row switching and the confirm dialog ----------------------

function textOf(node: any): string {
  if (typeof node === 'string') return node
  if (!node || typeof node !== 'object') return ''
  return (node.children ?? []).map(textOf).join('')
}

function buttons(): ReactTestInstance[] {
  return renderer!.root.findAllByType('button')
}

function button(label: string) {
  return buttons().find(node => textOf(node).trim() === label)
}

function buttonContaining(label: string) {
  return buttons().find(node => textOf(node).includes(label))
}

function groupButton(groupLabel: string, label: string, prefix = false) {
  const group = renderer!.root.findAll(node =>
    node.props?.role === 'group' && node.props?.['aria-label'] === groupLabel)[0]
  assert.ok(group, 'filter group ' + groupLabel + ' is rendered')
  return group.findAllByType('button').find(node => prefix
    ? textOf(node).trim().startsWith(label)
    : textOf(node).trim() === label)
}

function titleInput() {
  return renderer!.root.findAllByType('input').find(node => node.props['aria-label'] === '标题')
}

function formCount() {
  return renderer!.root.findAllByType('form').length
}

function detailText() {
  return renderer!.root.findAllByType('section').map(node => textOf(node)).join('\n')
}

function rowButton() {
  return buttonContaining('归档引用检查')
}

async function click(target: ReactTestInstance | undefined, what = 'button') {
  assert.ok(target, what + ' exists')
  await act(async () => { target.props.onClick() })
}

async function type(input: ReactTestInstance | undefined, value: string) {
  assert.ok(input, 'title input exists')
  await act(async () => { input.props.onChange({ target: { value } }) })
}

async function answer(value: boolean) {
  assert.ok(resolveConfirm, 'a confirm is waiting for an answer')
  const resolve = resolveConfirm
  resolveConfirm = null
  await act(async () => {
    resolve(value)
    await new Promise(done => setTimeout(done, 0))
  })
}

async function mount() {
  confirmations = []
  resolveConfirm = null
  api.kb = async () => ({ entries: [fixtureEntry()], revisions: {}, deleted_revisions: {} })
  api.kbCandidates = async () => []
  await act(async () => { renderer = create(React.createElement(Knowledge)) })
  // useLoad resolves its request after the first effect; flush that update.
  await act(async () => { await new Promise(done => setTimeout(done, 10)) })
  assert.ok(rowButton(), 'the fixture entry is listed')
}

test('a changed draft asks before switching rows: 继续编辑 keeps it, 放弃修改 opens the row', async () => {
  await mount()
  await click(button('新建候选'), '新建候选')
  assert.equal(titleInput()?.props.value, '')
  await type(titleInput(), '未保存的标题')

  await click(rowButton(), 'the published row')
  assert.equal(confirmations.length, 1, 'a changed draft opens one confirm')
  assert.deepEqual(confirmations[0], {
    title: '放弃未保存的修改？',
    description: '当前编辑内容尚未保存，切换条目会丢失这些修改。',
    cancelLabel: '继续编辑',
    confirmLabel: '放弃修改',
    destructive: true,
  }, 'the dialog copy and the safe/destructive labels are fixed')

  // A second click while the dialog is still open must not stack another prompt.
  await click(rowButton(), 'the published row')
  assert.equal(confirmations.length, 1, 'repeated clicks while the confirm is open are ignored')
  assert.equal(formCount(), 1, 'the draft stays in the form while the confirm is open')

  await answer(false) // 继续编辑
  assert.equal(formCount(), 1, '继续编辑 keeps the edit form open')
  assert.equal(titleInput()?.props.value, '未保存的标题', '继续编辑 keeps the draft text')
  assert.ok(detailText().includes('保存候选'), 'the panel still shows the draft form')

  await click(rowButton(), 'the published row')
  assert.equal(confirmations.length, 2, 'the next row click asks again')
  await answer(true) // 放弃修改
  assert.equal(formCount(), 0, '放弃修改 closes the edit form')
  assert.equal(titleInput(), undefined, 'the draft title input is gone')
  assert.ok(detailText().includes('按归档编号查阅文档，核对版本与更新时间。'), 'the clicked entry detail is shown')
  assert.equal(rowButton()?.props['aria-pressed'], true, 'the clicked row is selected')
})

test('tabs, sources and tags keep the draft without asking; 取消 and a clean form leave directly', async () => {
  await mount()
  await click(button('新建候选'), '新建候选')
  await type(titleInput(), '第二个草稿')

  await click(buttonContaining('晋升候选'), 'candidates tab')
  assert.equal(confirmations.length, 0, 'switching tabs never asks')
  assert.equal(titleInput()?.props.value, '第二个草稿', 'switching tabs keeps the draft')
  await click(buttonContaining('已发布知识'), 'published tab')
  assert.equal(confirmations.length, 0, 'switching back never asks')
  assert.equal(titleInput()?.props.value, '第二个草稿')

  await click(groupButton('按来源筛选', '内置', true), '内置 source filter')
  assert.equal(confirmations.length, 0, 'changing the source filter never asks')
  assert.equal(titleInput()?.props.value, '第二个草稿', 'changing the source filter keeps the draft')
  await click(groupButton('按来源筛选', '全部', true), '全部 source filter')
  assert.equal(confirmations.length, 0)

  await click(groupButton('知识标签', '归档'), '归档 tag chip')
  assert.equal(confirmations.length, 0, 'choosing a tag never asks')
  assert.equal(titleInput()?.props.value, '第二个草稿', 'choosing a tag keeps the draft')

  // The row still asks while the draft differs; the form's 取消 is an explicit discard.
  await click(rowButton(), 'the published row')
  assert.equal(confirmations.length, 1)
  await answer(false)
  assert.equal(titleInput()?.props.value, '第二个草稿')
  await click(button('取消'), '取消')
  assert.equal(confirmations.length, 1, '取消 discards directly without a second confirm')
  assert.equal(formCount(), 0, '取消 closes the edit form')
  assert.ok(detailText().includes('按归档编号查阅文档'))

  // An untouched new candidate is not a draft: clicking a row switches with no prompt.
  await click(button('新建候选'), '新建候选')
  assert.ok(titleInput(), 'a fresh candidate form opens')
  await click(rowButton(), 'the published row')
  assert.equal(confirmations.length, 1, 'an untouched form switches without asking')
  assert.equal(formCount(), 0, 'the untouched form is replaced by the clicked detail')
  assert.equal(rowButton()?.props['aria-pressed'], true)
})
