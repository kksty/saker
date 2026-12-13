// Display-rule tests for the console. node:test + type stripping, no DOM:
// these functions decide what the run page shows/filters and whether a
// direction may call itself "挂载事实失效", which is exactly where a wrong
// label was shipped before (failed/held directions were mislabelled).
import { test } from 'node:test'
import assert from 'node:assert/strict'
import {
  cancelCauseText,
  fmtAgo,
  fmtPercent,
  hasBrokenPremise,
  integrityLabel,
  intentStopDetail,
  intentStopLabel,
  isIntentStopped,
  isLastRunFailed,
  purposeLabel,
  runCancelDetail,
  runCancelReason,
  statusLabel,
  runStatusLabel,
  runMatchesFilter,
  secondsSince,
  stopActorLabel,
  VULN_LABELS,
  vulnLabelHints,
  vulnLabelText,
  vulnLabelVariant,
} from '../src/lib/format.ts'
import type { FrontierItem, Intent, Run } from '../src/lib/types.ts'

test('operator handoff has the same label in run detail, fleet rows and timeline', () => {
  assert.equal(runStatusLabel({status: 'canceled', cancel_cause: 'operator_wait'}), '等待人工')
  assert.equal(runStatusLabel({status: 'canceled', cancel_cause: 'action_wait'}), '等待外部结果')
  // The project-deletion stop must not fall back to the raw enum.
  assert.equal(runStatusLabel({status: 'canceled', cancel_cause: 'project_stop'}), '项目删除取消')
  assert.match(cancelCauseText('action_wait'), /保留会话并释放执行槽/)
  assert.equal(runStatusLabel({status: 'canceled', cancel_cause: 'operator'}), '人工取消')
})

function run(over: Partial<Run> = {}): Run {
  return {
    id: 'r_c23841ed',
    intent_id: 'in_f465cf06',
    node: 'local',
    status: 'canceled',
    started_at: '2026-11-05T09:11:20+08:00',
    events: 290,
    declared_facts: 0,
    ...over,
  } as Run
}

function intent(over: Partial<Intent> = {}): Intent {
  return {
    id: 'in_f465cf06',
    title: '8005 同源镜像疑似绕过 8040 WAF：/api 代理与文件下载重试',
    description: '',
    status: 'pending',
    stopped_reason: '上一轮运行失败',
    attempts: 0,
    created_at: '2026-11-05T09:11:12+08:00',
    updated_at: '2026-11-05T09:28:56+08:00',
    ...over,
  } as Intent
}

test('purposeLabel names support runs in the operator language', () => {
  assert.equal(purposeLabel('commander'), '指挥官')
  assert.equal(purposeLabel('verifier'), '复核')
  assert.equal(purposeLabel('report'), '报告')
  assert.equal(purposeLabel(''), '')
  assert.equal(purposeLabel(undefined), '')
  assert.equal(purposeLabel('custom'), 'custom')
})

test('hasBrokenPremise only fires for missing/rejected from_facts', () => {
  const ready = (over: Partial<FrontierItem> = {}): FrontierItem => ({
    id: 'in_f465cf06',
    title: 'x',
    ready: true,
    ...over,
  })

  assert.equal(hasBrokenPremise(undefined), false)
  assert.equal(hasBrokenPremise(ready()), false)
  // failed/held directions are not dispatchable either, but that is a status,
  // not a broken premise: the detail already shows 失败/叫停.
  assert.equal(hasBrokenPremise(ready({ ready: false })), false)
  assert.equal(hasBrokenPremise(ready({ ready: false, blocked_on: [] })), false)
  assert.equal(hasBrokenPremise(ready({ ready: false, blocked_on: ['f_1（已否定）'] })), true)
})

test('integrityLabel reads the byte check of registered originals', () => {
  assert.equal(integrityLabel('none'), '无')
  assert.equal(integrityLabel('not_checked'), '未校验')
  assert.equal(integrityLabel('intact'), '完好')
  assert.equal(integrityLabel('missing'), '缺失')
  assert.equal(integrityLabel('invalid'), '不符')
  // A value the console does not know stays "未知": it must not read as a pass.
  assert.equal(integrityLabel('something_new'), '未知')
  assert.equal(integrityLabel(undefined), '未知')
})

test('runCancelReason surfaces who and why for a canceled run', () => {
  assert.equal(runCancelReason(undefined), '')
  assert.equal(runCancelReason(run({ status: 'done', exit_reason: '正常结束' })), '')
  assert.equal(
    runCancelReason(
      run({ status: 'canceled', cancel_cause: 'worker_kill', exit_reason: 'worker kill：operator' }),
    ),
    '被终止 · worker kill：operator',
  )
  assert.equal(
    runCancelReason(run({ status: 'canceled', cancel_cause: 'pause', exit_reason: '项目停止：复核被取消' })),
    '项目暂停 · 项目停止：复核被取消',
  )
  // Old rows carry the cause but no free-text reason: say so instead of hiding it.
  assert.equal(
    runCancelReason(run({ status: 'canceled', cancel_cause: 'restart', exit_reason: '' })),
    '重启取消（原因未记录）',
  )
})

test('the category is not said twice, and the reason after it stays verbatim', () => {
  const operatorInstruction =
    '停放：操作员指令：白盒优先（本来就是想复现）。先停黑盒摸索，等白盒 in_epsagwl 给出各级 file:line 判定与 PoC 材料后再续跑'
  assert.equal(
    runCancelDetail(run({ status: 'canceled', cancel_cause: 'park', exit_reason: operatorInstruction })),
    '操作员指令：白盒优先（本来就是想复现）。先停黑盒摸索，等白盒 in_epsagwl 给出各级 file:line 判定与 PoC 材料后再续跑',
  )
  assert.equal(
    runCancelReason(run({ status: 'canceled', cancel_cause: 'park', exit_reason: operatorInstruction })),
    '停放 · 操作员指令：白盒优先（本来就是想复现）。先停黑盒摸索，等白盒 in_epsagwl 给出各级 file:line 判定与 PoC 材料后再续跑',
  )
  assert.equal(
    runCancelDetail(run({ status: 'canceled', cancel_cause: 'park', exit_reason: '停放：已被其他意图覆盖' })),
    '已被其他意图覆盖',
  )
  assert.equal(runCancelDetail(run({ status: 'done' })), '')
})

test('cancelCauseText explains the mechanism behind the short label', () => {
  assert.match(cancelCauseText('worker_kill'), /终止/)
  assert.match(cancelCauseText('park'), /停放/)
  assert.match(cancelCauseText('restart'), /重启/)
  assert.match(cancelCauseText('pause'), /暂停/)
  assert.match(cancelCauseText('model_stall'), /模型停滞/)
  assert.match(cancelCauseText('round_timeout'), /墙钟上限/)
  // A cancellation may leave stop fields on the intent. Its cause cannot promise a successor.
  assert.doesNotMatch(cancelCauseText('watchdog'), /自动重派/)
  // Retired stop_loss falls through to generic unknown cause text.
  assert.equal(cancelCauseText('stop_loss'), '取消原因：stop_loss')
  assert.equal(cancelCauseText(''), '')
  assert.equal(cancelCauseText(undefined), '')
})

test('stopped pending directions distinguish stop actors from last-run failure, and exclude parked', () => {
  assert.equal(stopActorLabel('operator'), '操作员')
  assert.equal(stopActorLabel('commander'), '指挥官')
  assert.equal(stopActorLabel('watchdog'), '看门狗')
  assert.equal(stopActorLabel(''), '')

  const byOperator = intent({ status: 'pending', stopped_by: 'operator', stopped_reason: '超出范围' })
  assert.equal(isIntentStopped(byOperator), true)
  assert.equal(isLastRunFailed(byOperator), false)
  assert.equal(intentStopLabel(byOperator), '已停止（操作员）')
  assert.equal(intentStopDetail(byOperator), '操作员停止：超出范围')

  const lastFailed = intent({ status: 'pending', stopped_by: '', stopped_reason: '拨号失败' })
  assert.equal(isIntentStopped(lastFailed), true)
  assert.equal(isLastRunFailed(lastFailed), true)
  assert.equal(intentStopLabel(lastFailed), '上一轮运行失败')
  assert.equal(intentStopDetail(lastFailed), '上一轮运行失败：拨号失败')

  const parked = intent({ status: 'parked', stopped_by: 'operator', stopped_reason: '不再推进', park_reason: '不再推进' })
  assert.equal(isIntentStopped(parked), false)
  assert.equal(isLastRunFailed(parked), false)
  assert.equal(intentStopLabel(parked), '')

  const queued = intent({ status: 'pending', stopped_by: '', stopped_reason: '' })
  assert.equal(isIntentStopped(queued), false)
})

test('runMatchesFilter finds a run from either side of the id boundary', () => {
  const r = run({ model: 'qwen3.8-27b', resolved_profile: '3' })
  const i = intent()

  assert.equal(runMatchesFilter(r, i, ''), true)
  assert.equal(runMatchesFilter(r, i, 'R_C23841ED'), true, 'run id, case-insensitive')
  assert.equal(runMatchesFilter(r, i, 'in_f465cf06'), true, 'intent id')
  assert.equal(runMatchesFilter(r, i, '同源镜像'), true, 'intent title')
  assert.equal(runMatchesFilter(r, i, 'qwen3.8'), true, 'model')
  assert.equal(runMatchesFilter(r, i, 'r_b95a0a62'), false)
})

test('runMatchesFilter searches support runs by purpose, not by a fake intent', () => {
  const commanderRun = run({ id: 'r_78e3ae5e', intent_id: '', purpose: 'commander' })

  assert.equal(runMatchesFilter(commanderRun, undefined, '指挥官'), true)
  assert.equal(runMatchesFilter(commanderRun, undefined, 'commander'), true)
  assert.equal(runMatchesFilter(commanderRun, undefined, 'r_78e3ae5e'), true)
  assert.equal(runMatchesFilter(commanderRun, undefined, '同源镜像'), false)
})

test('fmtAgo: minutes, hours, then a date past a day — the absolute time stays in title', () => {
  const now = new Date('2026-11-24T12:00:00+08:00').getTime()
  assert.equal(fmtAgo('2026-11-24T11:59:30+08:00', now), '刚刚')
  assert.equal(fmtAgo('2026-11-24T11:57:00+08:00', now), '3 分钟前')
  assert.equal(fmtAgo('2026-11-24T09:00:00+08:00', now), '3 小时前')
  assert.equal(fmtAgo('2026-11-22T09:00:00+08:00', now), '11-22')
  assert.equal(fmtAgo(undefined, now), '—')
  assert.equal(fmtAgo('not-a-time', now), 'not-a-time')
})

// A missing observation is not zero, and a malformed time is unknown, not NaN.
test('unknown percentages and zero are distinct', () => {
  assert.equal(fmtPercent(undefined), '未上报')
  assert.equal(fmtPercent(null), '未上报')
  assert.equal(fmtPercent(Number.NaN), '未上报')
  assert.equal(fmtPercent(0), '0%')
  assert.equal(fmtPercent(37), '37%')
})

test('an unparseable timestamp falls back to unknown', () => {
  assert.equal(secondsSince('not-a-date', 1000), null)
  assert.equal(secondsSince(undefined, 1000), null)
  assert.equal(secondsSince('2026-01-01T00:00:00Z', Date.parse('2026-01-01T00:00:05Z')), 5)
})

test('vuln labels preserve display order, Chinese texts, variants, hints, and pass unknown keys through', () => {
  assert.deepEqual([...VULN_LABELS], [
    'pending',
    'in_progress',
    'confirmed',
    'resolved',
    'fixed',
    'false_positive',
    'ignored',
    'duplicate',
    'risk_accepted',
  ])
  const expectedText: Record<string, string> = {
    pending: '未处理',
    in_progress: '处理中',
    confirmed: '已确认',
    resolved: '已处理',
    fixed: '已修复',
    false_positive: '误报',
    ignored: '忽略',
    duplicate: '重复',
    risk_accepted: '风险接受',
  }
  for (const lbl of VULN_LABELS) {
    assert.equal(vulnLabelText(lbl), expectedText[lbl])
    assert.ok(vulnLabelVariant(lbl).length > 0)
    assert.ok(vulnLabelHints[lbl].length > 0)
  }
  assert.equal(vulnLabelText('future_label'), 'future_label')
  assert.equal(vulnLabelVariant('future_label'), 'outline')
})

test('unknown status labels preserve keys inherited from Object.prototype', () => {
  // A prototype lookup returned a function or object instead of display text.
  for (const key of ['constructor', '__proto__', 'toString']) {
    assert.equal(statusLabel(key), key)
  }
})
