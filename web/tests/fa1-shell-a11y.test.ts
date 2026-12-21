// Shell/navigation semantics: the skip link must point at the one <main>
// landmark, the rail must be a labelled landmark, and the tab strip must keep
// its roving tab stop and arrow-key contract.
import { after, afterEach, before, test } from 'node:test'
import assert from 'node:assert/strict'
import { fileURLToPath } from 'node:url'
import React from 'react'
import { act, create, type ReactTestRenderer } from 'react-test-renderer'
import { createTestServer } from './helpers/vite.ts'

let server: Awaited<ReturnType<typeof createTestServer>>
let renderer: ReactTestRenderer | undefined
let Page: any, ConsoleRail: any, SideNav: any, TabBar: any
const originalWindow = Object.getOwnPropertyDescriptor(globalThis, 'window')

before(async () => {
  server = await createTestServer({ root: fileURLToPath(new URL('..', import.meta.url)) })
  Page = (await server.ssrLoadModule('/src/components/Page.tsx')).Page
  ConsoleRail = (await server.ssrLoadModule('/src/components/ConsoleRail.tsx')).ConsoleRail
  SideNav = (await server.ssrLoadModule('/src/components/SideNav.tsx')).SideNav
  TabBar = (await server.ssrLoadModule('/src/components/TabBar.tsx')).TabBar
  Object.defineProperty(globalThis, 'window', {
    configurable: true,
    value: {
      location: { pathname: '/g/', search: '', hash: '' },
      addEventListener() {},
      removeEventListener() {},
      setInterval,
      clearInterval,
    },
  })
})

afterEach(async () => {
  await act(async () => { renderer?.unmount(); renderer = undefined })
})

after(async () => {
  if (originalWindow) Object.defineProperty(globalThis, 'window', originalWindow)
  else Reflect.deleteProperty(globalThis, 'window')
  await server?.close()
})

test('the page body is the main landmark and the heading names it', async () => {
  await act(async () => {
    renderer = create(React.createElement(Page, { title: '态势', subtitle: '舰队与运行态' }, '正文'))
  })
  const main = renderer!.root.findByType('main')
  assert.equal(main.props.id, 'saker-main')
  assert.equal(main.props.tabIndex, -1)
  const heading = renderer!.root.findByType('h1')
  assert.ok(heading.props.id, 'the h1 must carry an id for aria-labelledby')
  assert.equal(main.props['aria-labelledby'], heading.props.id)
  assert.equal(heading.children.join(''), '态势')
})

test('the rail is a labelled landmark with a skip link as its first tab stop', async () => {
  await act(async () => {
    renderer = create(React.createElement(ConsoleRail, {
      title: '全局控制台',
      active: 'fleet',
      footer: React.createElement('div', null, 'footer'),
    }, React.createElement('nav', { 'aria-label': '全局导航' }, 'links')))
  })
  const link = renderer!.root.findByType('a')
  assert.equal(link.props.href, '#saker-main')
  assert.ok(String(link.children.join('')).includes('跳到主要内容'))
  const aside = renderer!.root.findByType('aside')
  assert.equal(aside.props['aria-label'], '全局控制台导航')
  assert.equal(renderer!.root.findAllByType('header').length, 1, 'the compact bar is a header landmark')
  assert.equal(renderer!.root.findAllByType('nav').length, 1)
  // Collapsing the desktop rail must leave a keyboard-accessible way to restore it.
  const toggle = () => aside.findByProps({ 'aria-label': aside.props['data-compact'] ? '展开侧栏' : '收起侧栏' })
  await act(async () => { toggle().props.onClick() })
  assert.equal(aside.props['data-compact'], true)
  assert.equal(toggle().props['aria-expanded'], false)
  await act(async () => { toggle().props.onClick() })
  assert.equal(aside.props['data-compact'], false)
})

test('rail items announce the current page and stay native buttons', async () => {
  const Icon = () => React.createElement('svg')
  await act(async () => {
    renderer = create(React.createElement('div', null,
      React.createElement(SideNav, { active: true, icon: Icon, label: '态势', onClick() {} }),
      React.createElement(SideNav, { active: false, icon: Icon, label: '项目', onClick() {} }),
    ))
  })
  const buttons = renderer!.root.findAllByType('button')
  assert.equal(buttons[0].props['aria-current'], 'page')
  assert.equal(buttons[1].props['aria-current'], undefined)
  assert.equal(buttons[0].props.type, 'button')
})

test('reaching for a rail row warms its chunk without activating it', async () => {
  const Icon = () => React.createElement('svg')
  const intents: string[] = []
  const clicks: string[] = []
  await act(async () => {
    renderer = create(React.createElement(SideNav, {
      active: false,
      icon: Icon,
      label: '证据',
      onClick: () => clicks.push('evidence'),
      onIntent: () => intents.push('evidence'),
    }))
  })
  const button = renderer!.root.findByType('button')
  // A pointer press lands before the click (so a touch device, which never
  // fires mouseenter, still starts the download early), and keyboard focus
  // covers activation from the keyboard.
  for (const handler of ['onMouseEnter', 'onFocus', 'onPointerDown']) {
    assert.equal(typeof button.props[handler], 'function', `${handler} must reach for the chunk`)
    await act(async () => { button.props[handler]() })
  }
  assert.equal(intents.length, 3, 'hover, focus and a press all warm the chunk')
  assert.deepEqual(clicks, [], 'warming never activates the row')
  await act(async () => { button.props.onClick() })
  assert.deepEqual(clicks, ['evidence'])
})

test('the phase label distinguishes missing and unknown states from idle', async () => {
  // The two page headers used to treat every unrecognised inactive phase as idle.
  const { ProjectPhase } = await server.ssrLoadModule('/src/components/ProjectPhase.tsx')
  const render = (phase?: string, unavailable = false) => React.createElement(ProjectPhase, {
    decider: phase ? { enabled: true, activity: { phase } } : undefined, unavailable,
  })
  await act(async () => { renderer = create(render()) })
  const label = () => renderer!.root.findByProps({ role: 'status' }).findAllByType('span').at(-1)!.children.join('')
  assert.equal(label(), '连线中')
  await act(async () => { renderer!.update(render('idle')) })
  assert.equal(label(), '空闲')
  await act(async () => { renderer!.update(render('unrecognised')) })
  assert.equal(label(), 'unrecognised')
  await act(async () => { renderer!.update(render('model', true)) })
  assert.equal(label(), '状态待更新')
})

test('a page group links its selected tab to the current content after navigation', async () => {
  // The old wrappers only rendered a tablist. The content had no accessible name
  // and a screen reader could not associate it with the selected tab.
  const { TabPanel } = await server.ssrLoadModule('/src/components/TabBar.tsx')
  const tabs = [{ id: 'one', label: '一' }, { id: 'two', label: '二' }]
  const page = (tab: string) => React.createElement(React.Fragment, null,
    React.createElement(TabBar, { panelId: 'panel', tabs, tab, ariaLabel: '页面', onTab() {}, vertical: true }),
    React.createElement(TabPanel, { panelId: 'panel', tab }, tab))
  await act(async () => { renderer = create(page('one')) })
  for (const tab of tabs) {
    await act(async () => { renderer!.update(page(tab.id)) })
    const selected = renderer!.root.findByProps({ role: 'tab', 'aria-selected': true })
    const panel = renderer!.root.findByProps({ role: 'tabpanel' })
    assert.ok(panel.props.id && selected.props.id)
    assert.equal(selected.props['aria-controls'], panel.props.id)
    assert.equal(panel.props['aria-labelledby'], selected.props.id)
    assert.deepEqual(panel.children, [tab.id])
  }
})

test('the tab strip keeps one tab stop and moves it with the arrow keys', async () => {  const selected: string[] = []
  const tabs = [{ id: 'one', label: '一' }, { id: 'two', label: '二' }, { id: 'three', label: '三' }] as const
  await act(async () => {
    renderer = create(React.createElement(TabBar, { tabs, tab: 'one', onTab: (id: string) => selected.push(id) }))
  })
  const list = renderer!.root.findByProps({ role: 'tablist' })
  assert.equal(list.props['aria-orientation'], 'horizontal')
  const tabNodes = () => renderer!.root.findAllByProps({ role: 'tab' })
  assert.deepEqual(tabNodes().map((node: any) => node.props.tabIndex), [0, -1, -1])
  assert.deepEqual(tabNodes().map((node: any) => node.props['aria-selected']), [true, false, false])

  await act(async () => { list.props.onKeyDown({ key: 'ArrowRight', preventDefault() {} }) })
  assert.deepEqual(selected, ['two'], 'the neighbour is activated, not just focused')
  await act(async () => { list.props.onKeyDown({ key: 'End', preventDefault() {} }) })
  assert.deepEqual(selected, ['two', 'three'])
  await act(async () => { list.props.onKeyDown({ key: 'Home', preventDefault() {} }) })
  assert.deepEqual(selected, ['two', 'three', 'one'])
})

test('the compact rail preference survives navigating between consoles', async () => {
  // Crossing the workspace boundary remounts the shell and previously reset
  // the rail, reducing the map width just after the operator had freed it.
  const values = new Map<string, string>()
  const previous = Object.getOwnPropertyDescriptor(globalThis, 'localStorage')
  Object.defineProperty(globalThis, 'localStorage', { configurable: true, value: {
    getItem: (key: string) => values.get(key), setItem: (key: string, value: string) => values.set(key, value),
  } })
  try {
    const mount = (title: string) => act(async () => {
      renderer = create(React.createElement(ConsoleRail, { title, active: 'graph', footer: null }, 'links'))
    })
    await mount('项目工作区')
    await act(async () => { renderer!.root.findByProps({ 'aria-label': '收起侧栏' }).props.onClick() })
    await act(async () => { renderer!.unmount() })
    await mount('全局控制台')
    assert.equal(renderer!.root.findByType('aside').props['data-compact'], true)
  } finally {
    if (previous) Object.defineProperty(globalThis, 'localStorage', previous)
    else Reflect.deleteProperty(globalThis, 'localStorage')
  }
})

test('quick switch searches project ids and page names without losing their order', async () => {
  // A duplicate name must be distinguishable by ID, including when the query
  // mixes CJK labels, surrounding spaces and ASCII of a different case.
  const { matchDestinations } = await server.ssrLoadModule('/src/components/QuickSwitch.tsx')
  const items = [
    { label: '概览', group: '项目现场' },
    { label: '样例', group: '项目', hint: 'demo-1' },
    { label: '样例', group: '项目', hint: 'demo-2' },
  ]
  assert.deepEqual(matchDestinations(items, '  样例  DEMO-2 '), [items[2]])
  assert.deepEqual(matchDestinations(items, '项目'), items)
  assert.deepEqual(matchDestinations(items, '不存在'), [])
})

test('a deep-linked tab is brought into view without stealing focus', async () => {
  // Selecting by URL bypasses the keyboard handler, leaving a narrow strip
  // scrolled to the wrong end unless we also reveal the selected tab on mount.
  const seen: unknown[] = []
  await act(async () => {
    renderer = create(React.createElement(TabBar, {
      tabs: [{ id: 'a', label: '第一页' }, { id: 'b', label: '第二页' }],
      tab: 'b', onTab() {}, ariaLabel: '分栏',
    }), { createNodeMock(element) {
      if (element.props.role === 'tablist') return {
        querySelector(selector: string) {
          assert.equal(selector, '[aria-selected="true"]')
          return { scrollIntoView: (options: unknown) => seen.push(options) }
        },
      }
      return null
    } })
  })
  assert.deepEqual(seen, [{ block: 'nearest', inline: 'nearest' }])
})

test('the current navigation row is revealed when a small drawer opens', async () => {
  // A short drawer used to open at the top even when a later group was active.
  // Reveal the selected row without moving keyboard focus or scrolling inactive rows.
  const revealed: string[] = []
  await act(async () => {
    const items = ['one', 'two'].map(label => React.createElement(SideNav, {
      key: label, icon: () => null, active: label === 'two', label, onClick() {},
    }))
    renderer = create(React.createElement('nav', null, items), {
      createNodeMock(element) {
        if (element.type === 'button') return {
          scrollIntoView: () => revealed.push(element.props.title),
        }
        return null
      },
    })
  })
  assert.deepEqual(revealed, ['two'])
})

test('vertical subpages follow up/down and leave horizontal navigation to the compact strip', async () => {
  // Moving the horizontal control into the rail without changing key handling
  // made the visual next/previous direction disagree with the keyboard.
  const selected: string[] = []
  const tabs = [{ id: 'a', label: '第一页' }, { id: 'b', label: '第二页' }]
  await act(async () => {
    renderer = create(React.createElement(TabBar, { vertical: true, tabs, tab: 'a',
      ariaLabel: '组', onTab: (id: string) => selected.push(id) }))
  })
  const list = renderer!.root.findByProps({ role: 'tablist' })
  assert.equal(list.props['aria-orientation'], 'vertical')
  for (const key of ['ArrowDown', 'ArrowUp', 'ArrowRight', 'Home', 'End']) {
    list.props.onKeyDown({ key, preventDefault() {} })
  }
  assert.deepEqual(selected, ['b', 'b', 'a', 'b'])
})

test('segmented buttons expose the selected option and lock during a pending change', async () => {
  // The previous control communicated the active choice only through a fill.
  // Both options must keep their labels and pressed state even while disabled.
  const { ToggleGroup, ToggleGroupItem } = await server.ssrLoadModule('@cyber/ui')
  const changes: string[] = []
  const group = (value: string, disabled: boolean) => React.createElement(ToggleGroup, {
    ariaLabel: '来源', value, disabled, onValueChange: (id: string) => changes.push(id),
  }, ...['all', 'instance'].map(id => React.createElement(ToggleGroupItem, { key: id, value: id }, id)))
  await act(async () => { renderer = create(group('all', false)) })
  const options = () => renderer!.root.findAllByType('button')
  assert.deepEqual(options().map(b => b.props['aria-pressed']), [true, false])
  await act(async () => { options()[1].props.onClick() })
  await act(async () => { renderer!.update(group('instance', true)) })
  assert.deepEqual(options().map(b => b.props['aria-pressed']), [false, true])
  assert.ok(options().every(b => b.props.disabled && b.props.type === 'button'))
  await act(async () => { options()[0].props.onClick() })
  assert.deepEqual(changes, ['instance'])
})

test('tab navigation leaves browser shortcuts and handled keys alone', async () => {
  // Alt+Left/Right used to cancel browser history and switch tabs instead.
  // Only unmodified, unhandled navigation keys belong to the focused strip.
  const selected: string[] = []
  const tabs = [{ id: 'a', label: '甲' }, { id: 'b', label: '乙' }]
  await act(async () => {
    renderer = create(React.createElement(TabBar, {
      tabs, tab: 'a', panelId: 'panel', ariaLabel: '分栏', onTab: (id: string) => selected.push(id),
    }))
  })
  const list = renderer!.root.findByProps({ role: 'tablist' })
  let prevented = 0
  for (const key of ['ArrowLeft', 'ArrowRight', 'Home', 'End']) {
    for (const flag of ['altKey', 'ctrlKey', 'metaKey', 'shiftKey', 'defaultPrevented']) {
      list.props.onKeyDown({ key, [flag]: true, preventDefault() { prevented++ } })
    }
  }
  assert.equal(prevented, 0)
  assert.deepEqual(selected, [])
  list.props.onKeyDown({ key: 'ArrowRight', preventDefault() { prevented++ } })
  assert.equal(prevented, 1)
  assert.deepEqual(selected, ['b'])
})
