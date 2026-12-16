// The wall's read of the API (web/wall/data): pure functions, imported here
// directly. The contract pinned below is the wall's own: an empty project is
// zeros and empty lists, nothing is filled in to look busy, and what the wall
// never saw happen (a record that merely left a bounded list) is not an event.
import { test } from 'node:test'
import assert from 'node:assert/strict'
import type { BoardItem, BoardResponse, Event, GoalItem, WorkerView } from '../src/lib/types.ts'
import {
  EXECUTOR_ROWS,
  FEED_CAP,
  HUB_COUNT,
  bandItems,
  blockedDirections,
  completedWorkers,
  diffFeed,
  executorRows,
  factCategory,
  goalSlots,
  hubCaption,
  hubGoals,
  projectNote,
  pushFeed,
  recentFacts,
  reconcileGoalSlots,
  rotateGoalSlots,
  seedFeed,
  unmetGoals,
  wallMetrics,
  workerTag,
  type Executor,
} from '../wall/data/adapt.ts'
import {
  EMPTY_TYPER,
  RUN_STICK_MS,
  TYPE_HOLD,
  TYPE_INTRO,
  TYPE_LINE_PAUSE,
  activeRunID,
  eventLines,
  typerFeed,
  typerRows,
  typerStart,
  typerTick,
  typedSegs,
  type EventLine,
} from '../wall/data/typer.ts'
import { wallProjectID } from '../wall/data/client.ts'

// The board splits findings and notes; the console and the wall draw them as one
// list. Concatenating the two lists (findings first) put a note recorded after
// the last finding behind hours-old findings, because each list is ranked
// separately.
test('a note newer than a finding is listed first', () => {
  const olderFinding = item('f_old', '几小时前的发现', { kind: 'vuln', created_at: at(0) })
  const newerNote = item('f_new', '刚记下的笔记', { kind: 'note', created_at: at(20) })
  const merged = recentFacts(board({ recent_findings: [olderFinding], recent_notes: [newerNote] }))
  assert.deepEqual(merged.map((f) => f.id), ['f_new', 'f_old'])
})

// The merge is a time order, not a kind order: a finding written after a note
// still comes first.
test('the merged list is ordered by created_at, not by kind', () => {
  const note = item('f_note', '早先的笔记', { kind: 'note', created_at: at(5) })
  const finding = item('f_finding', '后来的发现', { kind: 'vuln', created_at: at(25) })
  const merged = recentFacts(board({ recent_findings: [finding], recent_notes: [note] }))
  assert.deepEqual(merged.map((f) => f.id), ['f_finding', 'f_note'])
})

const at = (minute: number, second = 0) =>
  `2026-12-10T09:${String(minute).padStart(2, '0')}:${String(second).padStart(2, '0')}+08:00`

function board(over: Partial<BoardResponse> = {}): BoardResponse {
  return {
    generated_at: at(30),
    project_paused: false,
    intents: { total: 0, running: 0, waiting: 0, done: 0, pending: 0, stopped: 0, parked: 0 },
    facts: { total: 0, by_kind: {}, by_origin: {}, with_evidence: 0 },
    evidence: 0,
    runs: { total: 0, running: 0, done: 0, failed: 0, canceled: 0 },
    goals: { total: 0, met: 0, open: [] },
    decider: { enabled: true, rounds: 0, tokens_total: 0, stalled: 0 },
    redispatch: { total: 0 },
    open_intents: [],
    running_intents: [],
    waiting_intents: [],
    recent_findings: [],
    done_intents: [],
    frontier: [],
    ...over,
  } as BoardResponse
}

function item(id: string, title: string, extra: Partial<BoardItem> = {}): BoardItem {
  return { id, title, created_at: at(0), ...extra }
}

function worker(intent: string, over: Partial<WorkerView> = {}): WorkerView {
  return {
    intent_id: intent,
    participant_id: `pt_${intent}`,
    title: `方向 ${intent}`,
    status: 'pending',
    running: false,
    created_at: at(0),
    can_kill: true,
    ...over,
  }
}

const goal = (id: string): GoalItem => ({ id, statement: `目标 ${id}` })
const fiveGoals = (): GoalItem[] => ['g1', 'g2', 'g3', 'g4', 'g5'].map(goal)

// ---- top rail -----------------------------------------------------------------

const ZERO = { intents: 0, workersRunning: 0, workersTotal: 0, goals: 0, facts: 0, met: 0, pending: 0 }

test('nothing read yet and an empty project both read as zero', () => {
  assert.deepEqual(wallMetrics(undefined, undefined), ZERO)
  assert.deepEqual(wallMetrics(board(), []), ZERO)
})

test('the six cells are the board counters and the roster', () => {
  const b = board({
    intents: { total: 12, running: 2, waiting: 3, done: 5, pending: 4, stopped: 0, parked: 0 },
    facts: { total: 30, by_kind: {}, by_origin: {}, with_evidence: 20 },
    goals: { total: 6, met: 2, open: [goal('g3')] },
  })
  const workers = [
    worker('in_AAAAAAA', { running: true, status: 'running' }),
    worker('in_BBBBBBB'),
    worker('in_CCCCCCC', { running: true, status: 'running' }),
  ]
  assert.deepEqual(wallMetrics(b, workers), {
    intents: 12,
    workersRunning: 2,
    workersTotal: 3,
    goals: 6,
    facts: 30,
    met: 2,
    // 待处理 counts both the queued and the yielded directions.
    pending: 7,
  })
  // The waiting count is optional on the wire; without it only the queued ones count.
  const { waiting: _gone, ...intents } = b.intents
  assert.equal(wallMetrics({ ...b, intents }, workers).pending, 4)
})

// ---- goals: the three hubs ------------------------------------------------------

test('three hubs: the open goals fill them, the rest wait for the rotation', () => {
  assert.equal(HUB_COUNT, 3)
  assert.deepEqual(goalSlots([]), { hubs: [null, null, null], last: null, turn: 0 })
  const two = [goal('g1'), goal('g2')]
  assert.deepEqual(goalSlots(two), { hubs: ['g1', 'g2', null], last: 'g2', turn: 0 })
  assert.deepEqual(goalSlots(fiveGoals()), { hubs: ['g1', 'g2', 'g3'], last: 'g3', turn: 0 })
})

test('a goal that is no longer open leaves its hub and the next one takes the slot', () => {
  const slots = goalSlots(fiveGoals())
  // g2 is met: the open list lost it. The next one is the goal after the last
  // placed, wherever it sits in the list now.
  const stillOpen = [goal('g1'), goal('g3'), goal('g4'), goal('g5')]
  const next = reconcileGoalSlots(slots, stillOpen)
  assert.deepEqual(next.hubs, ['g1', 'g4', 'g3'])
  assert.equal(new Set(next.hubs).size, 3, 'a goal is never on two hubs')
  // A goal added ahead of the anchor moves the list down; the anchor still names
  // its goal, so the empty hub gets the one after it, not the first in the list.
  const two = [goal('g1'), goal('g2')]
  assert.deepEqual(reconcileGoalSlots(goalSlots(two), [goal('g0'), goal('g1'), goal('g2')]).hubs, ['g1', 'g2', 'g0'])
  // Fewer open goals than hubs: the empty hub stays empty, nothing is invented for it.
  assert.deepEqual(reconcileGoalSlots(slots, [goal('g5')]).hubs, ['g5', null, null])
  assert.deepEqual(reconcileGoalSlots(slots, []).hubs, [null, null, null])
})

test('each rotation trades the goal of the hub in turn for an unshown one', () => {
  const goals = fiveGoals()
  const first = rotateGoalSlots(goalSlots(goals), goals)
  assert.deepEqual(first, { hubs: ['g4', 'g2', 'g3'], last: 'g4', turn: 1 })
  const second = rotateGoalSlots(first, goals)
  assert.deepEqual(second, { hubs: ['g4', 'g5', 'g3'], last: 'g5', turn: 2 })
  assert.deepEqual(rotateGoalSlots(second, goals), { hubs: ['g4', 'g5', 'g1'], last: 'g1', turn: 3 })
  // Six rounds on five goals have shown every goal, one hub at a time.
  let state = goalSlots(goals)
  const seen = new Set<string>(state.hubs.filter((id): id is string => id !== null))
  for (let round = 0; round < 6; round++) {
    state = rotateGoalSlots(state, goals)
    assert.equal(state.hubs.filter((id) => id !== null).length, 3)
    for (const id of state.hubs) if (id !== null) seen.add(id)
  }
  assert.deepEqual([...seen].sort(), ['g1', 'g2', 'g3', 'g4', 'g5'])
  // Three or fewer open goals are all on screen: there is nothing to trade.
  const two = [goal('g1'), goal('g2')]
  const settled = goalSlots(two)
  assert.equal(rotateGoalSlots(settled, two), settled)
})

test('a hub shows its goal\'s statement; an empty hub shows nothing', () => {
  assert.deepEqual(hubGoals(goalSlots([goal('g1')]), fiveGoals()), [{ id: 'g1', statement: '目标 g1' }, null, null])
})

test('the line under the hubs counts the unmet goals and the directions whose premise needs a check', () => {
  assert.equal(hubCaption(undefined), '未达成 0 · 前提需核对 0')
  const b = board({
    goals: { total: 5, met: 2, open: [goal('g1'), goal('g2'), goal('g3')] },
    frontier: [
      { id: 'in_AAAAAAA', ready: false, blocked_on: ['f_gone'] },
      { id: 'in_BBBBBBB', ready: true },
      { id: 'in_CCCCCCC', ready: false, blocked_on: [] },
    ],
  } as Partial<BoardResponse>)
  assert.equal(blockedDirections(b), 1, 'a direction that is merely not ready is not blocked')
  assert.equal(hubCaption(b), '未达成 3 · 前提需核对 1')
})

// The board's open list is bounded (internal/board: 20 rows by default) and the
// rest of a project's unmet goals exist only in the counters. The line read the
// length of the list, so past 20 unmet goals it under-reported them.
test('the unmet count comes from the counters, not from the bounded open list', () => {
  const listed = Array.from({ length: 20 }, (_, i) => goal(`g${i}`))
  const b = board({ goals: { total: 28, met: 1, closed: 2, open: listed } })
  assert.equal(unmetGoals(b), 25)
  assert.equal(hubCaption(b), '未达成 25 · 前提需核对 0')
  // A closed goal is neither met nor open: it leaves the count together with the met ones.
  assert.equal(unmetGoals(board({ goals: { total: 4, met: 1, closed: 3, open: [] } })), 0)
})

// ---- wheel band ----------------------------------------------------------------

test('the band is the working set, most alive first, then the recent facts', () => {
  assert.deepEqual(bandItems(undefined), [])
  const b = board({
    running_intents: [item('in_RUNNNNN', '跑着的方向')],
    waiting_intents: [item('in_WAITTTT', '等结果的方向')],
    open_intents: [item('in_OPENNNN', '排队的方向')],
    recent_findings: [
      item('f_vuln', 'SQL 注入', { kind: 'vuln' }),
      item('f_host', '10.0.0.5', { kind: 'host' }),
      item('f_new_kind', '账本以后才加的类别', { kind: 'a_new_kind' }),
      item('f_note', '标题行\n正文第二行', { kind: 'note' }),
      item('f_host', '10.0.0.5', { kind: 'host' }),
    ],
  })
  assert.deepEqual(bandItems(b), [
    { id: 'in_RUNNNNN', category: '意图 · 运行中', title: '跑着的方向' },
    { id: 'in_WAITTTT', category: '意图 · 等待结果', title: '等结果的方向' },
    { id: 'in_OPENNNN', category: '意图 · 待办', title: '排队的方向' },
    { id: 'f_vuln', category: '事实 · vuln', title: 'SQL 注入' },
    { id: 'f_host', category: '事实 · host', title: '10.0.0.5' },
    { id: 'f_new_kind', category: '事实 · a_new_kind', title: '账本以后才加的类别' },
    { id: 'f_note', category: '事实 · note', title: '标题行' },
  ])
  // The ledger's own kind name: the console's graph legend, filters and node panel
  // print no other, and a second vocabulary on the wall would be a second name.
  assert.equal(factCategory('cred'), '事实 · cred')
})

// A direction that someone stopped, or whose last run failed, is listed apart from
// the open ones, and its board row carries no stop field. The band read only the
// open list, so the directions most in need of a look were missing from the ring.
test('the band lists the stopped directions after the queued ones, before the facts', () => {
  const b = board({
    open_intents: [item('in_OPENNNN', '排队的方向')],
    stopped_intents: [item('in_STOPPPPP', '被叫停的方向')],
    recent_findings: [item('f_host', '10.0.0.5', { kind: 'host' })],
  })
  const band = bandItems(b)
  assert.deepEqual(band.map((row) => row.id), ['in_OPENNNN', 'in_STOPPPPP', 'f_host'])
  assert.equal(band[1].category, '意图 · 已停止')
})

// ---- executors -----------------------------------------------------------------

test('the roster: the commander, then the workers running first', () => {
  const b = board({
    decider: {
      enabled: true,
      rounds: 4,
      tokens_total: 900,
      stalled: 0,
      context_tokens: 50000,
      context_window: 200000,
      activity: { phase: 'model', detail: '拆解目标' },
    },
    running_intents: [
      item('in_UUUUUUU', '在跑的方向', {
        pulse: {
          run: 'run_1',
          started_at: at(1),
          idle_seconds: 0,
          events: 12,
          context_tokens: 60000,
          context_window: 120000,
          last_tool: 'bash',
        },
      }),
    ],
  })
  const workers = [
    worker('in_PPPPPPP'),
    worker('in_UUUUUUU', { status: 'running', running: true, run_id: 'run_1' }),
    worker('in_SSSSSSS', { stopped_by: 'operator', stopped_reason: '范围外', created_at: at(30) }),
    worker('in_DDDDDDD', { status: 'done' }),
  ]
  const list = executorRows(b, workers)
  assert.deepEqual([list.total, list.running], [4, 1])
  const rows = list.rows as Executor[]
  assert.deepEqual(
    rows.map((row) => [row.code, row.name]),
    [
      ['00', '指挥官'],
      ['01', 'UUUUUUU'],
      ['02', 'SSSSSSS'],
      ['03', 'PPPPPPP'],
      ['04', 'DDDDDDD'],
    ],
  )
  const [commander, running, stopped, queued, done] = rows
  assert.deepEqual([commander.ratio, commander.stage, commander.detail, commander.idle], [0.25, '思考中', '拆解目标', false])
  assert.deepEqual([running.ratio, running.status, running.idle, running.title], [
    0.5,
    'bash · 方向 in_UUUUUUU',
    false,
    '方向 in_UUUUUUU\n意图 in_UUUUUUU\n运行 run_1',
  ])
  assert.deepEqual([stopped.ratio, stopped.status, stopped.idle], [0, '已停止（操作员） · 方向 in_SSSSSSS', true])
  assert.deepEqual([queued.ratio, queued.stage, queued.idle], [0, '待办', true])
  assert.equal(done.stage, '完成')
  assert.equal(workerTag({ intent_id: 'in_ABCDEFG' }), 'ABCDEFG', 'the roster names a worker by the tail of its intent id')
  assert.equal(workerTag({ intent_id: 'short' }), 'short')
})

test('the commander row follows the commander: idle is dimmed, a paused one says why', () => {
  const decider = (over: object) => ({ enabled: true, rounds: 1, tokens_total: 0, stalled: 0, ...over })
  const row = (over: object) => executorRows(board({ decider: decider(over) as BoardResponse['decider'] }), []).rows[0] as Executor
  const idle = row({})
  assert.deepEqual([idle.stage, idle.detail, idle.idle, idle.ratio], ['空闲', '等待下一次唤醒', true, 0])
  const off = row({ enabled: false })
  assert.deepEqual([off.stage, off.detail], ['未就绪', '指挥官未启用（检查模型配置或 --no-decider）'])
  assert.deepEqual(row({ paused: true, paused_reason: '操作员暂停' }).stage, '已暂停')
})

test('the bar is the run\'s context occupancy, and nothing without a pulse', () => {
  const pulse = (extra: object) => ({ run: 'r', started_at: at(0), idle_seconds: 0, events: 1, ...extra })
  const b = board({
    running_intents: [
      item('in_FULLLLL', '顶格', { pulse: pulse({ context_tokens: 900, context_window: 600 }) }),
      item('in_TINYTTT', '很少', { pulse: pulse({ context_tokens: 1000, context_window: 200000 }) }),
      item('in_NOWINWW', '没有窗口', { pulse: pulse({ context_tokens: 1000 }) }),
      item('in_OPULSEN', '没有脉冲'),
    ],
  })
  const live = { status: 'running', running: true, run_id: 'r' }
  const rows = executorRows(b, [
    worker('in_OPULSEN', { ...live, run_status: 'running' }),
    worker('in_NOWINWW', live),
    worker('in_TINYTTT', live),
    worker('in_FULLLLL', live),
  ]).rows as Executor[]
  assert.deepEqual(
    rows.slice(1).map((row) => [row.name, row.ratio]),
    [
      ['OPULSEN', 0],
      ['NOWINWW', 0],
      ['TINYTTT', 0.005],
      ['FULLLLL', 1],
    ],
  )
})

test('the small line says what the run is doing, in the order the sources are trusted', () => {
  const pulse = (extra: object) => ({ run: 'r', started_at: at(0), idle_seconds: 0, events: 1, ...extra })
  const live = (intent: string, extra: object = {}) => worker(intent, { status: 'running', running: true, run_id: 'r', ...extra })
  const stages = (b: BoardResponse, workers: WorkerView[]) =>
    (executorRows(b, workers).rows as Executor[]).slice(1).map((row) => row.stage)
  // The pulse's last tool outranks its last event kind, which outranks the worker's.
  assert.deepEqual(
    stages(
      board({
        running_intents: [
          item('in_TOOLLLLL', 'x', { pulse: pulse({ last_tool: 'bash', last_kind: 'tool_call' }) }),
          item('in_KINDDKKK', 'x', { pulse: pulse({ last_kind: 'message' }) }),
        ],
      }),
      [live('in_KINDDKKK', { last_event_kind: 'tool_call' }), live('in_TOOLLLLL'), live('in_LASSTLLL', { last_event_kind: 'tool_result' })],
    ),
    ['message', 'bash', 'tool_result'],
  )
  // Without any of them: the run's own state while it is still up, else the direction's.
  assert.deepEqual(
    stages(board(), [live('in_FAILEXF', { run_status: 'failed' }), live('in_BLANKKKK'), worker('in_QUEUEDQQ')]),
    ['失败', '运行中', '待办'],
  )
})

test('beyond the panel\'s rows the rest of the roster folds into one line', () => {
  const many = (n: number) => Array.from({ length: n }, (_, i) => worker(`in_W${String(i).padStart(6, '0')}`))
  assert.equal(EXECUTOR_ROWS, 12)
  const fills = executorRows(board(), many(EXECUTOR_ROWS - 1))
  assert.equal(fills.rows.length, EXECUTOR_ROWS)
  assert.ok(fills.rows.every((row) => !('more' in row)))
  // The fold row takes the panel's last cell, so it speaks for everyone past the
  // rows on screen — the count used to leave out the worker that cell displaced.
  for (const count of [EXECUTOR_ROWS, 14, 40]) {
    const list = executorRows(board(), many(count))
    assert.equal(list.rows.length, EXECUTOR_ROWS)
    const shown = list.rows.length - 2
    assert.deepEqual([list.total, list.rows.at(-1)], [count, { more: `另有 ${count - shown} 个执行者` }])
  }
  // Without a board only the commander row is missing: the roster was read, so it is shown.
  // (It used to vanish whole, leaving the panel blank beside a healthy count in its header.)
  const noBoard = executorRows(undefined, many(3))
  assert.deepEqual(
    [noBoard.total, noBoard.running, (noBoard.rows as Executor[]).map((row) => [row.code, row.name, row.stage])],
    [3, 0, [['01', 'W000000', '待办'], ['02', 'W000001', '待办'], ['03', 'W000002', '待办']]],
  )
  const folded = executorRows(undefined, many(14)).rows.at(-1)!
  assert.equal(folded.more, '另有 3 个执行者', 'the roster has the whole panel: eleven rows, then the other three')
})

// ---- ledger feed ---------------------------------------------------------------

test('the first board is listed as it stands, in the order it was recorded', () => {
  assert.deepEqual(
    seedFeed(
      board({
        running_intents: [item('in_LATEEEE', '后派的方向', { created_at: at(5) })],
        recent_findings: [item('f_early', '更早的事实', { created_at: at(0) }), item('f_late', '最晚的事实', { created_at: at(10) })],
      }),
    ),
    [
      { verb: '落账', text: '更早的事实' },
      { verb: '派发', text: '后派的方向' },
      { verb: '落账', text: '最晚的事实' },
    ],
  )
})

test('between two boards only additions are events', () => {
  const prev = board({
    running_intents: [item('in_1', '一直在跑')],
    recent_findings: [item('f_1', '旧事实')],
    done_intents: ['做完的旧方向'],
    goals: { total: 3, met: 0, open: [goal('g1'), goal('g2'), goal('g3')] },
  })
  const next = board({
    running_intents: [item('in_2', '新派的方向')],
    generated_at: at(31),
    recent_findings: [item('f_2', '新事实', { created_at: at(30, 15), intent_id: 'in_2', kind: 'service' })],
    stopped_intents: [item('in_1', '一直在跑')],
    done_intents: ['做完的新意图', '做完的旧方向'],
    goals: { total: 3, met: 1, open: [goal('g2'), goal('g3')] },
  })
  assert.deepEqual(diffFeed(prev, next), [
    { verb: '派发', text: '新派的方向', intentID: 'in_2' },
    { verb: '落账', text: '新事实', intentID: 'in_2', factKind: 'service' },
    { verb: '停止', text: '一直在跑', intentID: 'in_1' },
    { verb: '目标达成', text: '已达成 1 / 3' },
  ])
  // Two boards that differ in nothing the feed reads: no events.
  assert.deepEqual(diffFeed(prev, board({ ...prev, generated_at: at(31) })), [])
  // The first board is not a difference.
  assert.deepEqual(diffFeed(undefined, next), [])
})

test('a bounded fact window can admit older rows without reporting a new ledger entry', () => {
  const prev = board({ generated_at: at(30), recent_findings: [item('f_visible', '已显示')] })
  const next = board({
    generated_at: at(31),
    recent_findings: [
      item('f_backfill', '先前排在窗口之外', { created_at: at(29) }),
      item('f_new', '刚入账', { created_at: at(30, 10), kind: 'note' }),
    ],
  })
  // A withdrawal freed a slot while another fact was recorded in the same poll.
  assert.deepEqual(diffFeed(prev, next), [{ verb: '落账', text: '刚入账', intentID: undefined, factKind: 'note' }])
  assert.deepEqual(diffFeed(prev, { ...next, recent_findings: [next.recent_findings[0]] }), [])
})

test('a second intent with the same title still emits its own completion', () => {
  const one = worker('in_1', { title: '重复标题', status: 'done' })
  const two = worker('in_2', { title: one.title, status: 'running' })
  const after = [one, { ...two, status: 'done' }]
  assert.deepEqual(completedWorkers([one, two], after), [{ verb: '完成', text: two.title, intentID: 'in_2' }])
  assert.deepEqual(completedWorkers(undefined, after), [])
})

test('a met goal that was never in the open list is reported by the count', () => {
  const prev = board({ goals: { total: 9, met: 0, open: [goal('g1')] } })
  const next = board({ goals: { total: 9, met: 1, open: [goal('g1')] } })
  assert.deepEqual(diffFeed(prev, next), [{ verb: '目标达成', text: '已达成 1 / 9' }])
})

test('the feed numbers what this page has shown and keeps its newest 30 rows', () => {
  let rows = pushFeed([], [{ verb: '派发', text: 'a' }])
  assert.deepEqual(rows, [{ verb: '派发', text: 'a', n: 1 }])
  rows = pushFeed(rows, [{ verb: '落账', text: 'b' }, { verb: '完成', text: 'c' }])
  assert.deepEqual(rows.map((row) => row.n), [1, 2, 3])
  rows = pushFeed(rows, Array.from({ length: 40 }, (_, i) => ({ verb: '落账' as const, text: `事实 ${i}` })))
  assert.equal(FEED_CAP, 30)
  assert.deepEqual([rows.length, rows[0].n, rows.at(-1)!.n, rows.at(-1)!.text], [30, 14, 43, '事实 39'])
  assert.deepEqual(pushFeed(rows, []), rows)
})

// ---- project state -------------------------------------------------------------

test('the status box reads the same goal counters as the rail, and says why when paused', () => {
  const goals = { total: 4, met: 1, open: [goal('g2'), goal('g3'), goal('g4')] }
  const working = board({
    goals,
    decider: { enabled: true, rounds: 2, tokens_total: 10, stalled: 0, activity: { phase: 'tool', detail: '下发意图' } },
  })
  assert.deepEqual(projectNote(working), { main: '1 / 4 目标已达成', sub: '调用工具 · 下发意图' })
  const paused = board({ goals, decider: { enabled: true, rounds: 2, tokens_total: 10, stalled: 0, paused: true, paused_reason: '操作员暂停' } })
  assert.deepEqual(projectNote(paused), { main: '1 / 4 目标已达成', sub: '操作员暂停' })
  assert.deepEqual(projectNote(board({ goals, project_paused: true })), { main: '1 / 4 目标已达成', sub: '已暂停' })
})

// ---- run log -------------------------------------------------------------------

const ev = (kind: string, extra: Partial<Event> = {}): Event => ({ kind, at: at(30, 5), ...extra }) as Event
const events = (n: number): Event[] =>
  Array.from({ length: n }, (_, i) => ev('tool_call', { tool: 'bash', text: `第 ${i + 1} 步` }))
const line = (no: number, text: string): EventLine => ({ no, segs: [{ text, tone: '' }], length: text.length })

test('an event is one numbered line: clock, kind, tool or role, text', () => {
  const [call] = eventLines([ev('tool_call', { tool: 'bash', text: 'curl -s http://10.0.0.5/' })], 1)
  // The clock is the viewer's local time, read off the event the way the page reads it.
  const d = new Date(at(30, 5))
  const clock = [d.getHours(), d.getMinutes(), d.getSeconds()].map((n) => String(n).padStart(2, '0')).join(':')
  assert.equal(call.no, 1)
  assert.deepEqual(call.segs, [
    { text: `${clock} `, tone: 'cm' },
    { text: 'tool_call ', tone: 'kw' },
    { text: 'bash ', tone: 'str' },
    { text: 'curl -s http://10.0.0.5/', tone: '' },
  ])
  assert.equal(call.length, clock.length + ' tool_call bash curl -s http://10.0.0.5/'.length)
  const [message] = eventLines([ev('message', { role: 'assistant', text: '先看端口' })], 1)
  assert.deepEqual(message.segs.slice(1), [
    { text: 'message ', tone: 'kw' },
    { text: 'assistant ', tone: 'str' },
    { text: '先看端口', tone: '' },
  ])
  // An event without text ends on its last part, with no trailing space.
  assert.deepEqual(eventLines([ev('turn_end')], 1)[0].segs.slice(1), [{ text: 'turn_end', tone: 'kw' }])
  // A line is one screen wide: the first line of a multi-line text, nothing longer than the cap.
  assert.equal(eventLines([ev('note', { text: `标题\n${'字'.repeat(200)}` })], 1)[0].segs.at(-1)!.text, '标题')
  assert.equal(eventLines([ev('note', { text: 'x'.repeat(200) })], 1)[0].segs.at(-1)!.text, `${'x'.repeat(160)}…`)
})

test('line numbers are positions in the run\'s journal, not in the window', () => {
  assert.deepEqual(eventLines(events(5), 100).map((l) => l.no), [96, 97, 98, 99, 100])
  assert.deepEqual(eventLines([], 100), [])
})

test('the panel opens on the newest lines and types them out tick by tick', () => {
  assert.equal(typerStart([]), EMPTY_TYPER)
  const lines = eventLines(events(10), 10)
  const state = typerStart(lines)
  assert.equal(TYPE_INTRO, 6)
  assert.deepEqual([state.line, state.col], [4, 0])
  // Under reduced motion the last lines are already written when the panel opens.
  assert.equal(typerStart(lines, TYPE_INTRO, true).col, lines[4].length)
})

test('a finished line pauses, the last line holds, then new lines continue', () => {
  let state = typerStart([line(1, 'ab'), line(2, 'cd')], 2)
  assert.equal(TYPE_LINE_PAUSE, 5)
  state = typerTick(state, 2)
  assert.deepEqual([state.line, state.col, state.pause], [1, 0, TYPE_LINE_PAUSE])
  // The pause ticks move nothing.
  state = typerTick(state, 1)
  assert.deepEqual([state.line, state.col, state.pause], [1, 0, TYPE_LINE_PAUSE - 1])
  for (let i = 0; i < TYPE_LINE_PAUSE - 1; i++) state = typerTick(state, 1)
  assert.deepEqual([state.line, state.col, state.pause], [1, 0, 0])
  // More code points than the line has left never run past its end.
  assert.equal(TYPE_HOLD, 60)
  state = typerTick(state, 9)
  assert.deepEqual([state.line, state.col, state.hold], [1, 2, TYPE_HOLD])
  assert.equal(typerTick(state, 1).hold, TYPE_HOLD - 1)
  // The hold ends with nothing new: it starts again.
  assert.equal(typerTick({ ...state, hold: 1 }, 1).hold, TYPE_HOLD)
  // The hold ends with a line that arrived meanwhile: the caret moves on.
  const resumed = typerTick({ ...state, hold: 1, lines: [...state.lines, line(3, 'ef')] }, 1)
  assert.deepEqual([resumed.line, resumed.col, resumed.hold], [2, 0, 0])
  // Nothing to type: ticks leave the state alone.
  assert.equal(typerTick(EMPTY_TYPER, 1), EMPTY_TYPER)
})

test('a later poll appends only the lines the panel has not seen', () => {
  const first = typerStart(eventLines(events(3), 3), 1)
  assert.equal(typerFeed(first, eventLines(events(3), 3)), first)
  const later = typerFeed(first, eventLines(events(5), 5))
  assert.deepEqual(later.lines.map((l) => l.no), [1, 2, 3, 4, 5])
  assert.equal(later.line, first.line)
})

test('the rows on screen end on the caret, at most as many as fit', () => {
  const lines = Array.from({ length: 20 }, (_, i) => line(i + 1, 'xxxx'))
  const state = { lines, line: 7, col: 3, pause: 0, hold: 0 }
  const rows = typerRows(state, 5)
  assert.deepEqual(rows.map((row) => row.line.no), [4, 5, 6, 7, 8])
  assert.deepEqual(rows.at(-1), { line: lines[7], typed: 3, current: true })
  assert.ok(rows.slice(0, -1).every((row) => !row.current && row.typed === 4))
  assert.equal(typerRows({ ...state, line: 2 }, 5).length, 3)
})

test('the caret cuts inside a segment and counts code points, not UTF-16 units', () => {
  const segs: EventLine['segs'] = [
    { text: 'ab ', tone: 'cm' },
    { text: '汉字😀', tone: '' },
  ]
  const whole = { no: 1, segs, length: 6 }
  assert.deepEqual(typedSegs(whole, 0), [])
  assert.deepEqual(typedSegs(whole, 3), [{ text: 'ab ', tone: 'cm' }])
  assert.deepEqual(typedSegs(whole, 4), [
    { text: 'ab ', tone: 'cm' },
    { text: '汉', tone: '' },
  ])
  assert.deepEqual(typedSegs(whole, 5), [
    { text: 'ab ', tone: 'cm' },
    { text: '汉字', tone: '' },
  ])
  // 6 is the whole line: the emoji is one code point, never a lone surrogate.
  assert.deepEqual(typedSegs(whole, 6), segs)
})

test('the panel follows the running worker whose last event is the newest', () => {
  assert.equal(activeRunID(undefined, undefined, 0), undefined)
  const now = Date.parse(at(1))
  const live = { status: 'running', running: true }
  const quiet = worker('in_QQQQQQQ', { ...live, run_id: 'run_quiet', last_event_at: at(0, 50) })
  const loud = worker('in_LLLLLLL', { ...live, run_id: 'run_loud', last_event_at: at(0, 55) })
  const finished = worker('in_FFFFFFF', { status: 'done', run_id: 'run_over', last_event_at: at(0, 59) })
  assert.equal(activeRunID([quiet, loud, finished], undefined, now), 'run_loud', 'a finished run is not followed')
  // The run on screen stays while it is live and recent.
  assert.equal(activeRunID([quiet, loud], 'run_quiet', now), 'run_quiet')
  assert.equal(RUN_STICK_MS, 15_000)
  assert.equal(activeRunID([quiet, loud], 'run_quiet', now + RUN_STICK_MS), 'run_loud')
  assert.equal(activeRunID([quiet, loud, finished], 'run_over', now), 'run_loud')
  assert.equal(activeRunID([worker('in_NNNNNNN', live)], undefined, now), undefined)
})

// ---- address -------------------------------------------------------------------

test('the project comes from the page\'s address: ?p= first, then /p/<id>/', () => {
  assert.equal(wallProjectID({ pathname: '/p/qa01/wall', search: '' }), 'qa01')
  assert.equal(wallProjectID({ pathname: '/p/qa01/', search: '' }), 'qa01')
  assert.equal(wallProjectID({ pathname: '/p/qa01', search: '' }), 'qa01')
  // The dev server serves the page at /wall/ without a project in the path.
  assert.equal(wallProjectID({ pathname: '/wall/', search: '?p=qa02' }), 'qa02')
  assert.equal(wallProjectID({ pathname: '/p/qa01/wall', search: '?p=other' }), 'other')
  assert.equal(wallProjectID({ pathname: '/wall/', search: '?p=' }), '')
  assert.equal(wallProjectID({ pathname: '/g/', search: '' }), '')
  assert.equal(wallProjectID({ pathname: '/p/%E9%A1%B9%E7%9B%AEA/wall', search: '' }), '项目A')
  assert.equal(wallProjectID({ pathname: '/p/%E0%A4%A/wall', search: '' }), '%E0%A4%A', 'a damaged escape is kept as read')
})
