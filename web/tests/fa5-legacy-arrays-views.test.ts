// FA5 (task-17), view half: the inline `[...x].sort(...)` / `[...x].reverse()`
// expressions on the data-dense pages became `toSorted()` / `toReversed()`.
//
// Rendering the real view is the only way to observe those inline expressions,
// so each test renders the page with a mocked API payload and asserts:
//   - the rendered row order is exactly what the old copy-then-sort produced;
//   - the API payload array the component received is still in its original
//     order afterwards (the component only ever owns a sorted copy).
import { after, afterEach, before, test } from 'node:test'
import assert from 'node:assert/strict'
import { fileURLToPath } from 'node:url'
import React from 'react'
import { act, create, type ReactTestRenderer } from 'react-test-renderer'
import { createTestServer } from './helpers/vite.ts'

let server: Awaited<ReturnType<typeof createTestServer>>
let renderer: ReactTestRenderer | undefined
let EvidenceView: any, ExternalActions: any, Workers: any, Overview: any, ProjectState: any, ConfirmProvider: any, api: any
const timers = new Map<number, () => void>()
const storage = new Map<string, string>()
let timerID = 0
const oldWindow = Object.getOwnPropertyDescriptor(globalThis, 'window')
const oldDocument = Object.getOwnPropertyDescriptor(globalThis, 'document')
const oldFormElement = Object.getOwnPropertyDescriptor(globalThis, 'HTMLFormElement')

before(async () => {
  server = await createTestServer({ root: fileURLToPath(new URL('..', import.meta.url)) })
  EvidenceView = (await server.ssrLoadModule('/src/views/Evidence.tsx')).EvidenceView
  ExternalActions = (await server.ssrLoadModule('/src/views/ExternalActions.tsx')).ExternalActions
  Workers = (await server.ssrLoadModule('/src/views/Workers.tsx')).Workers
  Overview = (await server.ssrLoadModule('/src/views/Overview.tsx')).Overview
  ProjectState = (await server.ssrLoadModule('/src/views/ProjectState.tsx')).ProjectState
  ConfirmProvider = (await server.ssrLoadModule('@cyber/ui')).ConfirmProvider
  api = (await server.ssrLoadModule('/src/lib/api.ts')).api
  Object.defineProperty(globalThis, 'window', {
    configurable: true,
    value: {
      location: { pathname: '/p/alpha/', search: '', hash: '', origin: 'http://console.test', assign() {} },
      history: { replaceState() {}, pushState() {} },
      sessionStorage: {
        getItem: (key: string) => storage.get(key) ?? null,
        setItem: (key: string, value: string) => void storage.set(key, value),
      },
      setInterval: (fn: () => void) => { timers.set(++timerID, fn); return timerID },
      clearInterval: (id: number) => void timers.delete(id),
      setTimeout, clearTimeout,
      matchMedia: () => ({ matches: false, addEventListener() {}, removeEventListener() {} }),
      addEventListener() {}, removeEventListener() {}, dispatchEvent() {},
    },
  })
  Object.defineProperty(globalThis, 'document', {
    configurable: true,
    value: {
      title: '',
      visibilityState: 'visible',
      addEventListener() {}, removeEventListener() {},
    },
  })
  Object.defineProperty(globalThis, 'HTMLFormElement', { configurable: true, value: class {} })
})

afterEach(async () => {
  await act(async () => {
    renderer?.unmount()
    renderer = undefined
  })
  timers.clear()
  storage.clear()
})

after(async () => {
  if (oldWindow) Object.defineProperty(globalThis, 'window', oldWindow)
  else Reflect.deleteProperty(globalThis, 'window')
  if (oldDocument) Object.defineProperty(globalThis, 'document', oldDocument)
  else Reflect.deleteProperty(globalThis, 'document')
  if (oldFormElement) Object.defineProperty(globalThis, 'HTMLFormElement', oldFormElement)
  else Reflect.deleteProperty(globalThis, 'HTMLFormElement')
  await server.close()
})

/** Let every mounted resource resolve and run one polling tick. */
async function settle() {
  for (let i = 0; i < 3; i++) {
    await act(async () => { await Promise.resolve() })
  }
  await act(async () => { for (const tick of timers.values()) tick() })
  for (let i = 0; i < 3; i++) {
    await act(async () => { await Promise.resolve() })
  }
}

async function mount(element: React.ReactElement) {
  await act(async () => { renderer = create(element) })
  await settle()
}

/** Concatenated text of the rendered tree (props are skipped on purpose). */
function textContent(node: any): string {
  if (node == null) return ''
  if (typeof node === 'string') return node
  if (Array.isArray(node)) return node.map(textContent).join('')
  if (typeof node === 'object') return textContent(node.children)
  return ''
}

function pageText(): string {
  return textContent(renderer!.toJSON())
}

/** Index-of order for unique marker strings across the rendered tree. */
function assertRenderedOrder(markers: string[]) {
  const text = pageText()
  const positions = markers.map((marker) => {
    const at = text.indexOf(marker)
    assert.notEqual(at, -1, `expected "${marker}" to be rendered`)
    return at
  })
  assert.deepEqual(
    [...positions].sort((a, b) => a - b),
    positions,
    `rendered order must be ${markers.join(' < ')}`,
  )
}

function ids(rows: readonly { id: string }[]): string[] {
  return rows.map((row) => row.id)
}

// ---------------------------------------------------------------- Evidence ----

// The view previously fetched the whole collection and sliced locally. Each
// navigation now requests one page and renders only the rows from that page.
test('Evidence requests page cursors and keeps downloads tied to the row ID', async () => {
  const evidence = [
    { id: 'e_new', run_id: 'r_1', intent_id: 'in_1', name: 'EVID_NEW', size: 2, uri: 'p/new.txt', created_at: '2026-11-10T03:00:00Z' },
    { id: 'e_mid', run_id: 'r_2', intent_id: 'in_1', name: 'EVID_MID', size: 3, uri: 'p/mid.txt', created_at: '2026-11-10T02:00:00Z' },
  ]
  const cursors: string[] = []
  api.evidencePage = async ({ cursor, limit }: { cursor: string; limit: number }) => {
    // Keep the first page short enough for the grouped phone layout.
    assert.equal(limit, 50)
    cursors.push(cursor)
    return {
      evidence: cursor ? [evidence[1]] : [evidence[0]], total: 2, total_bytes: 5,
      next_cursor: cursor ? undefined : 'e_new',
    }
  }
  api.evidenceDownloadURL = (id: string) => `/download/${id}`
  await mount(React.createElement(EvidenceView))
  const list = renderer!.root.findAllByType('ul').find((node: any) => node.props['aria-label'] === '证据文件')
  assert.ok(list, 'evidence list must render')
  assert.equal(list.findAllByType('li').length, 1)
  const next = renderer!.root.findAllByType('button').find(node => node.props.children === '下一页')
  assert.ok(next)
  await act(async () => next.props.onClick())
  assert.deepEqual(cursors, ['', 'e_new'])
  assert.equal(renderer!.root.findByProps({ download: 'EVID_MID' }).props.href, '/download/e_mid')
  assert.ok(renderer!.root.findByProps({ href: '?view=runs&run=r_2' }))
  const previous = renderer!.root.findAllByType('button').find(node => node.props.children === '上一页')
  assert.ok(previous)
  await act(async () => previous.props.onClick())
  assert.deepEqual(cursors, ['', 'e_new', ''])
  assert.equal(renderer!.root.findAllByProps({ download: 'EVID_MID' }).length, 0)
  assert.equal(renderer!.root.findByProps({ download: 'EVID_NEW' }).props.href, '/download/e_new')
})

// ---------------------------------------------------------- ExternalActions ----

test('ExternalActions renders the payload reversed and the payload stays untouched', async () => {
  const action = (id: string, name: string): any => ({
    id, name, intent_id: 'in_1', run_id: 'r_1', state: 'completed', version: 1,
    created_at: '2026-11-10T01:00:00Z', updated_at: '2026-11-10T01:00:00Z',
  })
  const actions = [action('a1', 'ACT_FIRST'), action('a2', 'ACT_SECOND'), action('a3', 'ACT_THIRD')]
  const before = ids(actions)
  api.externalActions = async () => ({ actions })
  await mount(React.createElement(ExternalActions))
  const list = renderer!.root.findAllByType('ul').find((node: any) => node.props['aria-label'] === '外部动作')
  assert.ok(list, 'external action list must render')
  assert.equal(list.findAllByType('li').length, 3)
  assertRenderedOrder(['ACT_THIRD', 'ACT_SECOND', 'ACT_FIRST'])
  assert.deepEqual(ids(actions), before, 'the API payload must not be reversed in place')
})

// ----------------------------------------------------------------- Workers ----

test('Workers ranks running first, stopped next, excludes parked from working view, and never reorders payload', async () => {
  const worker = (id: string, status: string, created: string, extra: Record<string, unknown> = {}): any => ({
    intent_id: id,
    participant_id: `pt_${id}`,
    title: `W_${id.toUpperCase()}`,
    status,
    running: status === 'running',
    can_kill: status !== 'done' && status !== 'parked',
    run_id: `r_${id}`,
    created_at: created,
    ...extra,
  })
  const workers = [
    worker('w_done', 'done', '2026-11-10T04:00:00Z'),
    worker('w_run_old', 'running', '2026-11-10T01:00:00Z'),
    worker('w_run_new', 'running', '2026-11-10T02:00:00Z'),
    worker('w_stopped', 'pending', '2026-11-10T03:00:00Z', { stopped_by: 'operator', stopped_reason: '越界停测' }),
    worker('w_parked', 'parked', '2026-11-10T05:00:00Z', { park_reason: '已由新意图覆盖', stopped_by: 'commander' }),
  ]
  const before = workers.map((row) => row.intent_id)
  api.workers = async () => ({ workers, count: workers.length })
  api.peers = async () => ({ mode: 'open', peer_policy: { mode: 'open', allow: [] } })
  api.participants = async () => []
  await mount(React.createElement(ConfirmProvider, null, React.createElement(Workers, {})))
  const list = renderer!.root.findAllByType('ul').find((node: any) => node.props['aria-label'] === '执行者名单')
  assert.ok(list, 'worker roster must render')
  // Default working view excludes parked workers.
  assert.equal(list.findAllByType('li').length, 4)
  assertRenderedOrder(['W_W_RUN_NEW', 'W_W_RUN_OLD', 'W_W_STOPPED', 'W_W_DONE'])
  assert.doesNotMatch(pageText(), /W_W_PARKED/, 'parked worker must stay out of default working view')
  assert.match(pageText(), /已停止（操作员）/, 'stopped pending worker shows who stopped it')
  assert.match(pageText(), /越界停测/, 'stopped pending worker shows the stop reason')
  // Switching to the explicit 已停放 filter surfaces the parked row and offers 重开.
  const parkedChip = renderer!.root.findAllByType('button').find((node: any) => textContent(node.props.children).includes('已停放'))
  assert.ok(parkedChip, 'parked filter chip must be present')
  await act(async () => { parkedChip.props.onClick() })
  assert.match(pageText(), /W_W_PARKED/)
  assert.match(pageText(), /已由新意图覆盖/)
  assert.match(pageText(), /重开/)
  assert.deepEqual(workers.map((row) => row.intent_id), before, 'the API payload must not be sorted in place')
})

// ------------------------------------------------------------- ProjectState ----

function boardFixture(over: Record<string, unknown> = {}): any {
  return {
    generated_at: '2026-11-10T12:00:00Z',
    project_paused: false,
    digest: '',
    decider: { enabled: false, paused: false, phase: 'idle', tokens_total: 0 },
    intents: { total: 0, pending: 0, stopped: 0, running: 0, done: 0, waiting: 0, parked: 0 },
    facts: { total: 0, with_evidence: 0, withdrawn: 0, notes: 0 },
    runs: { total: 0, running: 0, done: 0, failed: 0, canceled: 0 },
    goals: { total: 0, met: 0 },
    evidence: 0,
    playbooks: { confirmed: 0, candidates: 0, retired: 0, archived: 0 },
    frontier: [], waiting_intents: [], recent_findings: [], running_intents: [], ports: [], coverage: [],
    handoff_warnings: [],
    ...over,
  }
}

const intentRow = (id: string, status: string, created: string, updated: string, over: Record<string, unknown> = {}): any => ({
  id,
  title: `INTENT_${id.toUpperCase()}`,
  description: '',
  status,
  attempts: 1,
  created_at: created,
  updated_at: updated,
  ...over,
})

const runRow = (id: string, intent_id: string, started: string, over: Record<string, unknown> = {}): any => ({
  id,
  intent_id,
  node: 'local',
  status: 'done',
  events: 0,
  declared_facts: 0,
  started_at: started,
  ...over,
})

// The shell owns the board and inbox polls now: a page that polled the same
// endpoint itself sent two requests per period, so these stand in for the
// shell-owned state the pages receive as props.
const shellBoard = (data: any = boardFixture()) => ({
  data, loading: false, refreshing: false, error: undefined, updatedAt: Date.now(),
  reload() {}, setData() {},
})
const shellInbox = (data: any = { total: 0 }) => ({
  data, loading: false, refreshing: false, error: undefined, updatedAt: Date.now(),
  reload() {}, setData() {},
})

test('ProjectState orders the roster and links to the latest run without fetching its logs', async () => {
  const intents = [
    intentRow('live_new', 'running', '2026-11-10T01:00:00Z', '2026-11-10T03:00:00Z'),
    intentRow('queued_late', 'pending', '2026-11-10T02:00:00Z', '2026-11-10T02:00:00Z'),
    intentRow('live_old', 'running', '2026-11-10T01:00:00Z', '2026-11-10T02:00:00Z'),
    intentRow('queued_early', 'pending', '2026-11-10T01:00:00Z', '2026-11-10T01:00:00Z'),
  ]
  // live_new has two attempts, listed newest-first: the chronological sort must
  // pick r_late as "latest" (tokens 999), not the array order (r_early, 111).
  const runs = [
    runRow('r_late', 'live_new', '2026-11-10T05:00:00Z', { tokens: 999 }),
    runRow('r_early', 'live_new', '2026-11-10T04:00:00Z', { tokens: 111 }),
    runRow('r_only_old', 'live_old', '2026-11-10T04:30:00Z', { tokens: 5 }),
  ]
  const intentBefore = ids(intents)
  const runBefore = ids(runs)
  api.intents = async () => intents
  api.runs = async () => runs
  api.intentReadiness = async () => null
  let logReads = 0
  api.runContext = api.events = async () => { logReads++; return [] }
  // One direction's detail reads its own facts from /api/intents/{id}; this is the
  // same shape the server returns (facts_total included).
  api.intent = async (id: string) => ({
    intent: intents.find((row) => row.id === id),
    facts: [
      {
        id: 'f_live', intent_id: id, kind: 'host', title: 'FACT_LIVE', summary: '',
        declared_confidence: 'observed', withdrawn: false, claim_version: 2,
        evidence_ids: ['e_1'], created_at: '2026-11-10T05:00:00Z',
      },
    ],
    facts_total: 1,
  })
  const openedRuns: string[] = []
  await mount(React.createElement(ConfirmProvider, null, React.createElement(ProjectState, {
    boardState: shellBoard(), onOpenRun: (id: string) => openedRuns.push(id),
  })))
  const roster = renderer!.root.findByProps({ 'data-testid': 'exec-roster' })
  const rows = roster
    .findAll((node: any) => typeof node.type === 'string' && typeof node.props?.['data-testid'] === 'string' && node.props['data-testid'].startsWith('intent-tab-'))
    .map((node: any) => node.props['data-testid'] as string)
  // Roster groups: live (updated_at desc), then queued (created_at asc).
  assert.deepEqual(rows, ['intent-tab-live_new', 'intent-tab-live_old', 'intent-tab-queued_early', 'intent-tab-queued_late'])
  // The selected/latest attempt is chronological, not API-array order.
  const latestText = pageText()
  assert.match(latestText, /999 tok/, 'the later-started attempt must be treated as latest')
  assert.doesNotMatch(latestText, /111 tok/)
  // Older attempts and raw logs live on the run page. The state page retains
  // the total and the precise link even when retries arrive out of order.
  assert.match(latestText, /最近一次运行共 2 次/)
  assert.match(latestText, /关联事实与证据/)
  assert.match(latestText, /FACT_LIVE/)
  // An active fact carries no verification badge at all; the only fact state
  // the roster can show is withdrawal.
  assert.doesNotMatch(latestText, /已复核|未复核|已核验|未核验/)
  const link = renderer!.root.findAllByProps({ 'data-testid': 'intent-latest-run-link' }).find((node) => node.type === 'button')!
  await act(async () => { link.props.onClick() })
  assert.deepEqual(openedRuns, ['r_late'])
  assert.equal(logReads, 0, 'the intent view does not poll run details in the background')
  assert.deepEqual(ids(intents), intentBefore, 'the intent payload must not be reordered in place')
  assert.deepEqual(ids(runs), runBefore, 'the run payload must not be reordered in place')
})

test('a settled direction says who declared it, in the roster and in the detail', async () => {
  const settled = intentRow('settled_one', 'done', '2026-11-10T01:00:00Z', '2026-11-10T06:00:00Z', {
    done_declared_by: 'commander',
    done_note: '执行者已拿到 shell，run 收口失败但证据齐全',
    done_fact_ids: ['f_shell'],
    done_run_ids: ['r_9f2'],
    done_at: '2026-11-10T06:00:00Z',
  })
  const runs = [runRow('r_9f2', 'settled_one', '2026-11-10T05:00:00Z', { status: 'failed' })]
  api.intents = async () => [settled]
  api.runs = async () => runs
  api.intentReadiness = async () => null
  api.runContext = async () => null
  api.events = async () => []
  api.intent = async () => ({ intent: settled, facts: [], facts_total: 0 })
  await mount(React.createElement(ConfirmProvider, null, React.createElement(ProjectState, { boardState: shellBoard() })))
  assert.match(pageText(), /指挥官判定/, 'the roster line must not read as a run-produced 完成')
  const row = renderer!.root.findByProps({ 'data-testid': 'intent-tab-settled_one' })
  await act(async () => { row.props.onClick?.({}) })
  await settle()
  const text = pageText()
  assert.match(text, /指挥官判定完成/)
  const badge = renderer!.root.findAll((node: any) =>
    typeof node.type === 'string' && String(node.props?.title ?? '').includes('说明：执行者已拿到 shell')).at(-1)
  assert.ok(badge, 'hover text names the settler note and its evidence')
  assert.match(String(badge.props.title), /证据事实：f_shell/)
  assert.match(String(badge.props.title), /证据运行：r_9f2/)
  // A run-produced completion must not grow the extra chip: exactly one badge in
  // the detail panel carries the settled provenance.
  const detail = renderer!.root.findByProps({ 'data-testid': 'exec-detail' })
  assert.equal(
    detail.findAll((node: any) => typeof node.type === 'string' && String(node.props?.title ?? '').startsWith('说明：执行者')).length,
    1,
  )
})

test('a canceled run says its category once and gives the operator words the full width', async () => {
  const stopped = intentRow('stopped_one', 'pending', '2026-11-10T01:00:00Z', '2026-11-10T05:00:00Z', {
    stopped_by: 'commander',
    stopped_reason: '先停黑盒摸索，等白盒给出判定',
  })
  const runs = [runRow('r_stop', 'stopped_one', '2026-11-10T04:00:00Z', {
    status: 'canceled',
    cancel_cause: 'park',
    ended_at: '2026-11-10T04:30:00Z',
    exit_reason:
      '停放：操作员指令：白盒优先（本来就是想复现）。先停黑盒摸索，等白盒给出各级 file:line 判定',
  })]
  api.intents = async () => [stopped]
  api.runs = async () => runs
  api.intentReadiness = async () => null
  api.runContext = async () => null
  api.events = async () => []
  api.intent = async () => ({ intent: stopped, facts: [], facts_total: 0 })
  await mount(React.createElement(ConfirmProvider, null, React.createElement(ProjectState, { boardState: shellBoard() })))
  const row = renderer!.root.findByProps({ 'data-testid': 'intent-tab-stopped_one' })
  await act(async () => { row.props.onClick?.({}) })
  await settle()
  const text = pageText()
  assert.match(text, /取消原因/, 'the row keeps its own label')
  assert.match(text, /操作员指令：白盒优先（本来就是想复现）/, "the operator's words are shown verbatim")
  assert.doesNotMatch(text, /停放：操作员指令/, 'the category is not repeated inside the reason')
  assert.match(text, /已停止（指挥官）/)
  const body = renderer!.root.findAll((node: any) =>
    typeof node.type === 'string' &&
    String(node.props?.className ?? '').includes('saker-break') &&
    String(node.props?.title ?? '').includes('停放')).at(-1)
  assert.ok(body, 'the cancel reason body is rendered')
  assert.doesNotMatch(String(body.props.className), /flex-1/, 'the reason must not share its row with the label')
})

test('ProjectState distinguishes stopped pending, last-run failure, parked list, and non-blocking premise notice', async () => {
  const lastFailed = intentRow('failed_prev', 'pending', '2026-11-10T01:00:00Z', '2026-11-10T05:00:00Z', {
    stopped_by: '',
    stopped_reason: '拨号失败：上游超时',
  })
  const parked = intentRow('parked_one', 'parked', '2026-11-10T02:00:00Z', '2026-11-10T06:00:00Z', {
    stopped_by: 'operator',
    park_reason: '范围调整，先搁置',
  })
  api.intents = async () => [lastFailed, parked]
  api.runs = async () => []
  api.intentReadiness = async () => null
  api.runContext = async () => null
  api.events = async () => []
  api.intent = async (id: string) => ({
    intent: id === 'parked_one' ? parked : lastFailed,
    facts: [],
    facts_total: 0,
  })
  const board = boardFixture({
    intents: { total: 2, pending: 1, stopped: 1, running: 0, done: 0, waiting: 0, parked: 1 },
    frontier: [{ id: 'failed_prev', title: lastFailed.title, status: 'pending', ready: false, blocked_on: ['f_gone（已撤回）'] }],
  })
  await mount(React.createElement(ConfirmProvider, null, React.createElement(ProjectState, { boardState: shellBoard(board) })))
  const text = pageText()
  assert.match(text, /1 个意图 · 0 在跑 · 1 已停放/, 'parked is excluded from active intent total and counted separately')
  assert.match(text, /上一轮运行失败/, 'empty stopped_by with stopped_reason renders as last-run failure')
  assert.match(text, /拨号失败：上游超时/)
  assert.match(text, /挂载的事实当前不成立/, 'premise callout states fact without claiming dispatch is refused')
  assert.doesNotMatch(text, /派发会被拒绝/)
  const parkedDisclosure = renderer!.root.findByProps({ 'data-testid': 'parked-intents-list' })
  assert.ok(parkedDisclosure, 'parked intents live in their own collapsible list')
  const parkedText = textContent(parkedDisclosure.children)
  assert.match(parkedText, /范围调整，先搁置/)
  assert.match(parkedText, /重开/)
  // Clicking 重开 when the server refuses with 409 stopped_by_operator surfaces
  // the code and explanation instead of swallowing it.
  const { ApiError } = await server.ssrLoadModule('/src/lib/api.ts')
  api.reopenIntent = async () => {
    throw new ApiError(409, '意图由操作员停止：请让操作员处理', 'stopped_by_operator')
  }
  const reopenBtn = parkedDisclosure.findAllByType('button').find((node: any) => textContent(node.children).includes('重开'))
  assert.ok(reopenBtn, 'reopen button must render inside parked list')
  await act(async () => { reopenBtn.props.onClick(); await Promise.resolve() })
  assert.match(pageText(), /stopped_by_operator/)
  assert.match(pageText(), /操作员停止拦截/)
})

// ----------------------------------------------------------------- Overview ----
test('Overview distinguishes stopped actors, last-run failure, and prerequisite annotations, and trusts operator_frontier', async () => {
  api.goals = async () => []
  api.runs = async () => []
  api.nodes = async () => ({ nodes: [], project_default: '' })
  api.usageBreakdown = async () => null
  // The server keeps parked directions out of every frontier this panel reads,
  // so the fixture does not invent one; the assertions below pin the working
  // rows and the fact that the operator-only frontier wins over the plain one.
  const rows = [
    { id: 'wait', title: 'Awaiting verdict', status: 'pending', ready: true,
      premise_issues: [{ fact_id: 'f_review', reason: '事实已撤回' }] },
    { id: 'stopped_op', title: 'Stopped direction', status: 'pending', ready: false, stopped_by: 'operator', no_premise: true },
    { id: 'last_failed', title: 'Failed direction', status: 'pending', ready: false, last_stop: 'error' },
  ]
  await mount(React.createElement(ConfirmProvider, null, React.createElement(Overview, {
    current: 'alpha',
    projects: [],
    inbox: shellInbox(),
    board: boardFixture({
      intents: { ...boardFixture().intents, total: rows.length, pending: 2, stopped: 2, parked: 0 },
      frontier: [{ id: 'legacy', title: 'Legacy fallback', ready: true }],
      operator_frontier: rows,
    }),
    onRefresh() {},
    onOpenNode() {},
  })))
  const text = pageText()
  assert.match(text, /可起跑Awaiting verdict.*f_review.*事实已撤回/)
  assert.match(text, /已停止（操作员）Stopped direction无前提/)
  assert.match(text, /上一轮运行失败Failed direction上轮 error/)
  assert.doesNotMatch(text, /Legacy fallback/)
  // A withdrawn premise warrants attention even while the intent can start.
  assert.match(text, /异常意图3/)
  assert.equal(renderer!.root.findAllByProps({ id: 'overview-first-blocker' }).length, 1)
})

test('Overview renders open goals and recent runs in the migrated order without touching the payloads', async () => {
  const goals = [
    { id: 'g_met', statement: 'GOAL_MET', met: true, created_at: '2026-11-10T01:00:00Z' },
    { id: 'g_open', statement: 'GOAL_OPEN', met: false, created_at: '2026-11-10T02:00:00Z' },
  ]
  const books = [
    { id: 'b_retired', title: 'BOOK_RETIRED', when: 'w', origin: 'executor', status: 'retired', created_at: '2026-11-10T01:00:00Z', updated_at: '2026-11-10T01:00:00Z' },
    { id: 'b_candidate', title: 'BOOK_CANDIDATE', when: 'w', origin: 'commander', status: 'candidate', created_at: '2026-11-10T01:00:00Z', updated_at: '2026-11-10T01:00:00Z' },
    { id: 'b_confirmed', title: 'BOOK_CONFIRMED', when: 'w', origin: 'executor', status: 'confirmed', created_at: '2026-11-10T01:00:00Z', updated_at: '2026-11-10T01:00:00Z' },
  ]
  const runs = [
    runRow('run-mid', 'in_1', '2026-11-10T02:00:00Z', { tokens: 20 }),
    runRow('run-old', 'in_1', '2026-11-10T01:00:00Z', { tokens: 10 }),
    runRow('run-new', 'in_1', '2026-11-10T03:00:00Z', { tokens: 30 }),
  ]
  const goalBefore = ids(goals)
  const bookBefore = ids(books)
  const runBefore = ids(runs)
  api.goals = async () => goals
  api.runs = async () => runs
  api.nodes = async () => ({ nodes: [], project_default: '' })
  api.playbooksPage = async () => ({ playbooks: books, count: books.length })
  api.decisions = async () => []
  api.state = async () => ({ state: '' })
  api.intents = async () => []
  await mount(React.createElement(ConfirmProvider, null, React.createElement(Overview, {
    current: 'alpha',
    projects: [],
    inbox: shellInbox(),
    board: boardFixture(),
    onRefresh() {},
  })))
  // Open goals first (met=false), then met ones — the old sort key is unchanged.
  assertRenderedOrder(['GOAL_OPEN', 'GOAL_MET'])
  // The playbook summary is not part of the overview anymore: it is reference
  // material and lives on 战场知识. Keeping it here would re-add a block that
  // never changes the operator's next action.
  assert.ok(!pageText().includes('BOOK_CONFIRMED'), 'knowledge panel must stay off the overview')
  // Recent runs: newest started_at first, capped at 5 (the table shows id.slice(-6)).
  assertRenderedOrder(['un-new', 'un-mid', 'un-old'])
  assert.deepEqual(ids(goals), goalBefore, 'the goal payload must not be sorted in place')
  assert.deepEqual(ids(books), bookBefore, 'the playbook payload must not be sorted in place')
  assert.deepEqual(ids(runs), runBefore, 'the run payload must not be sorted in place')
})
test('失败运行 is a chip in the status row, not a 26px metric tile', async () => {
  api.goals = async () => []
  api.runs = async () => []
  api.nodes = async () => ({ nodes: [], project_default: '' })
  api.playbooksPage = async () => ({ playbooks: [], count: 0 })
  api.decisions = async () => []
  api.state = async () => ({ state: '' })
  api.intents = async () => []
  let openedFailures = 0
  await mount(React.createElement(ConfirmProvider, null, React.createElement(Overview, {
    current: 'alpha',
    projects: [],
    inbox: shellInbox(),
    board: boardFixture({
      runs: { total: 341, running: 0, done: 332, failed: 9, canceled: 0 },
      intents: { total: 57, pending: 7, stopped: 1, running: 0, done: 43, waiting: 0, parked: 6 },
      facts: { total: 303, with_evidence: 260, withdrawn: 12, notes: 4 },
      goals: { total: 2, met: 1 },
    }),
    onRefresh() {},
    onOpenFailedRuns() { openedFailures++ },
  })))
  const status = renderer!.root.findByProps({ 'data-testid': 'overview-status' })
  const chip = status.findByProps({ 'data-testid': 'overview-failed-runs' })
  await act(async () => { chip.props.onClick() })
  assert.equal(openedFailures, 1, 'the count opens the failure-specific route')
  assert.match(pageText(), /失败运行\s*9/)
  // The big tile is gone: the block it used to occupy pushed 阻塞原因 off the
  // first screen, so the number now sits on the status line as a label.
  const metrics = renderer!.root.findByProps({ 'aria-label': '关键指标' })
  const metricsText = metrics.findAll((node: any) => typeof node.children?.[0] === 'string')
    .map((node: any) => node.children.join('')).join('')
  assert.doesNotMatch(metricsText, /失败运行/, '关键指标 must not carry the failed tile anymore')
})
