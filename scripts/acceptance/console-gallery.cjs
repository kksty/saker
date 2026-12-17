// Reproducible console screenshots from synthetic responses and the real bundle.
// Nothing is committed: shots land in .build/ui-qa/.
// No console, harness, saved project, model API or credential is accessed.
const fs = require('node:fs');
const path = require('node:path');
const { spawn } = require('node:child_process');
const assert = require('node:assert/strict');
const root = path.resolve(__dirname, '../..');
const assetTypes = { '.js': 'text/javascript', '.css': 'text/css', '.svg': 'image/svg+xml' };
const web = process.argv.includes('--web')
  ? path.resolve(root, process.argv[process.argv.indexOf('--web') + 1])
  : path.join(root, 'internal/web/static');
const defaultOut = path.join(root, '.build/ui-qa');
fs.mkdirSync(defaultOut, { recursive: true });

// Optional capture parameters (defaults keep the original gallery run intact):
//   --pages overview,state,runs   which pages to shoot
//   --viewport 1440x900|390x844   one viewport for every selected page
//   --theme dark|light            class-based theme (.dark) after render
//   --out .build/ui-qa            output directory
const argv = process.argv.slice(2);
const argValue = (name) => {
  const i = argv.indexOf('--' + name);
  return i >= 0 ? argv[i + 1] : undefined;
};
const out = argValue('out') ? path.resolve(root, argValue('out')) : defaultOut;
fs.mkdirSync(out, { recursive: true });
const viewportArg = argValue('viewport');
const themeArg = argValue('theme');
const pagesArg = argValue('pages');
const assertStartup = argv.includes('--assert-startup');
const measureStartup = assertStartup || argv.includes('--startup-metrics');
// Synthetic delay makes a request waterfall distinguishable from parallel loading.
const startupDelayMs = 220;
const startupRoutes = {
  fleet: { chunk: '/static/assets/Fleet-', api: '/api/fleet', ready: '[aria-label="态势指标"]' },
  graph: { chunk: '/static/assets/GraphView-', api: '/p/fixture/api/board', ready: '[data-testid="graph-canvas"]' },
};
// --search types into the graph filter box before the shot, so a capture can
// show how search matches and the selected focus coexist.
// --hub swaps the graph fixture for a synthetic hub snapshot: the project brief
// is the premise of every root direction, so its chain closure is the whole map.
// That is the case that must open on the main path instead of lighting 200 of
// 301 nodes. Offline sample data only.
const measureUI = argv.includes('--measure-ui');
const hubArg = measureUI || argv.includes('--hub');
// --expand opens every <details> before the shot (tool failure reasons, legend).
const expandArg = argv.includes('--expand');
const searchArg = argValue('search');
// --chain path clicks 只看主路径 before the shot (the single-chain view); the
// button lives in the strip on a wide map and in the node panel on a narrow one.
const chainArg = argValue('chain');
// --timeline 40 scrubs the time axis to 40% before the shot, so a still capture
// can show what "not revealed yet" looks like.
const timelineArg = argValue('timeline');
const exportGraphArg = argv.includes('--export-graph');
// --allow-overflow keeps the capture going when a page is expected to overflow
// (it is how a before/after pair is taken of the broken vs fixed layout).
const allowOverflow = argv.includes('--allow-overflow');
// --quarantine makes the projects index answer a boot that set aside an
// unreadable vuln index, so the standing notice can be captured. Synthetic
// paths only: no real data root, no real file. Healthy boots answer `null`.
const quarantineArg = argv.includes('--quarantine');
// --pending swaps the empty operator inbox for one with rows and one unreadable
// category, so a capture can show the badge's lower bound ("4+"), the card rows
// and the click-through to a record. Synthetic only.
const pendingArg = argv.includes('--pending');
// --real-counts swaps the board counters for a pre-run snapshot with the same
// digits a live console shows (runs, failures, pending directions, held, parked,
// goals). Synthetic only: no project id, no real ledger, no real counts.
const realCountsArg = argv.includes('--real-counts');
// --two-goals makes the goals route return two open goals, so the 约束 page can
// be captured showing that only the current goal is edited there and the other
// one is announced rather than silently edited. Synthetic only.
const twoGoalsArg = argv.includes('--two-goals');
// --pause <kind> renders a paused project whose persisted cause is that code,
// with the same sentence the control plane puts in status.reason. --append-goal
// <kind> additionally answers the synthetic POST /api/project/append-goal with
// that cause still in effect, so the dialog's 「项目仍在暂停：…」 line can be
// captured. Offline fixtures only: no live instance, no real project data.
const pauseArg = argValue('pause');
const appendGoalArg = argValue('append-goal');
const PAUSE_COPY = {
  restart_pause: '控制面重启：对账后自动恢复；若仍暂停，确认现场后点「继续项目」',
  unrecorded: '暂停原因未记录：确认现场后点「继续项目」',
  manual_pause: '操作员暂停',
};
if (pauseArg && !PAUSE_COPY[pauseArg]) throw Error('bad --pause: ' + pauseArg);
if (appendGoalArg && !PAUSE_COPY[appendGoalArg]) throw Error('bad --append-goal: ' + appendGoalArg);
// --append-resumed answers the append the way the server does once a restart
// pause is in the resumable set: it clears the pause, so the dialog shows
// 已恢复派发 instead of 项目仍在暂停. Only a restart pause models that.
const appendResumedArg = argv.includes('--append-resumed');
if (appendResumedArg) {
  if (!appendGoalArg) throw Error('--append-resumed needs --append-goal');
  if (appendGoalArg !== 'restart_pause') throw Error('--append-resumed only models a restart pause');
}
// The dialog names the machine code, not the long status sentence.
const PAUSE_LABEL = {
  restart_pause: '平台重启后自动恢复未完成',
  unrecorded: '暂停原因未记录',
  manual_pause: '人工暂停',
};
// --probe <selector> prints one element's innerText after render (debugging aid).
const probeArg = argValue('probe');
// --click <selector> clicks one element after the page is ready (opening a
// report preview or a disclosure) so the shot shows the expanded state.
const clickArg = argValue('click');
// --partial-fact answers /api/facts/<id> without the evidence list: the shape
// change (a 404 wrapped as 200 + {}, or an older server) that used to crash the
// node panel. The panel must say "没读全" instead.
const partialFactArg = argv.includes('--partial-fact');
// --views opens the graph's 视图 popover before the shot (layout names + help).
const viewsArg = argv.includes('--views');
// --eval <expression> prints the JSON value of one page expression (debugging aid).
const probeJS = argValue('eval');
const [viewportWidth, viewportHeight] = (viewportArg || '1440x1000').split('x').map(Number);
if (!Number.isFinite(viewportWidth) || !Number.isFinite(viewportHeight)) throw Error('bad --viewport: ' + viewportArg);
if (themeArg && themeArg !== 'dark' && themeArg !== 'light') throw Error('bad --theme: ' + themeArg);

// Page table used by both the original gallery and the parameterized runs.
const PAGES = {
  fleet: { route: '/g/?view=fleet', expected: '运行时间线', name: 'fleet.png', height: 900 },
  settings: { route: '/g/?view=settings', expected: '模型与扩展', name: 'models.png', height: 1000 },
  focus: { route: '/p/fixture/?view=state&tab=focus', expected: '焦点投影', name: 'focus.png', height: 900 },
  assets: { route: '/p/fixture/?view=evidence&tab=assets', expected: '扫描结果', name: 'assets.png', height: 900 },
  workers: { route: '/p/fixture/?view=runs&tab=workers', expected: '核对账户访问边界', name: 'workers.png', height: 1000 },
  projects: { route: '/g/?view=projects', expected: '应用安全评估示例', name: 'projects.png', height: 640 },
  knowledge: { route: '/g/?view=kb', expected: '归档引用检查', name: 'knowledge.png', height: 900 },
  pocs: { route: '/g/?view=pocs', expected: '模板目录', name: 'pocs.png', height: 900 },
  overview: { route: '/p/fixture/?view=overview', expected: '项目状态', name: 'overview.png', height: 900 },
  state: { route: '/p/fixture/?view=state', expected: '核对账户访问边界', name: 'state.png', height: 900 },
  runs: { route: '/p/fixture/?view=runs', expected: '事件流', name: 'runs.png', height: 900 },
  nodes: { route: '/p/fixture/?view=runtime&tab=nodes', expected: '没有执行节点', name: 'nodes.png', height: 900 },
  decisions: { route: '/p/fixture/?view=commander&tab=decisions', expected: '指挥官状态', name: 'decisions.png', height: 900 },
  playbooks: { route: '/p/fixture/?view=playbooks', expected: '战场知识', name: 'playbooks.png', height: 900 },
  'run-failures': { route: '/p/fixture/?view=overview', expected: '失败运行', name: 'run-failures.png', height: 900 },
  messages: { route: '/p/fixture/?view=messages', expected: '事实质量修正已完成', name: 'messages.png', height: 900 },
  graph: { route: '/p/fixture/?view=graph#f:f_a', expected: '事实', name: 'graph-node.png', height: 900 },
  'graph-relations': { route: '/p/fixture/?view=graph#s:in_gateway', expected: '核对网关路由与鉴权', name: 'graph-relations.png', height: 900 },
  'graph-map': { route: '/p/fixture/?view=graph', expected: '快照已载', name: 'graph-map.png', height: 900 },
  // The brief itself: with --hub its closure is the whole synthetic map, which is
  // the default-main-path case.
  'graph-brief': { route: '/p/fixture/?view=graph#p:fixture', expected: 'portal.example.test（离线示例）', name: 'graph-brief.png', height: 900 },
  // Tool statistics: twelve synthetic rows, so the capped list and the sort
  // controls are both exercised.
  toolbox: { route: '/p/fixture/?view=runtime&tab=toolbox', expected: '工具与能力', name: 'toolbox.png', height: 1000 },
  // Record-level inbox links: an authorization request on 访问 (`?id=`) and a
  // stale goal receipt on 状态 (`?goal=`). Both need --pending for the inbox data.
  'access-auth': { route: '/p/fixture/?view=access&id=req_fixture_1', expected: '授权请求', name: 'access-auth.png', height: 900 },
  // The access page itself: recent closed requests whose two states disagree.
  'access-recent': { route: '/p/fixture/?view=access', expected: '最近处理过的请求', name: 'access-recent.png', height: 900 },
  'state-goal': { route: '/p/fixture/?view=state&goal=g_access', expected: '目标验收回执', name: 'state-goal.png', height: 900 },
  // One direction whose premise is unavailable: 等待原因 must name the premise
  // ids, not hide them in a tooltip.
  'state-blocked': { route: '/p/fixture/?view=state&intent=in_review', expected: '复核访问控制结论', name: 'state-blocked.png', height: 1000 },
  docs: { route: '/p/fixture/?view=docs', expected: '起点', name: 'docs.png', height: 1000 },
  'evidence-error': { route: '/p/fixture/?view=evidence', expected: '证据列表响应格式异常', name: 'evidence-error.png', height: 900 },
  evidence: { route: '/p/fixture/?view=evidence', expected: 'audit-summary.txt', name: 'evidence.png', height: 900 },
  'evidence-preview': { route: '/p/fixture/?view=evidence', expected: 'audit-summary.txt', name: 'evidence-preview.png', height: 900 },
  // The two review-failure shapes: a verdict that said no names its fact, an
  // interrupted review says retry. Neither may borrow the other's wording.
  'state-review-rejected': { route: '/p/fixture/?view=state&intent=in_review_rejected', expected: '复核判定不通过', name: 'state-review-rejected.png', height: 1000 },
  'state-review-unfinished': { route: '/p/fixture/?view=state&intent=in_review_unfinished', expected: '复核没跑完（可重试）', name: 'state-review-unfinished.png', height: 1000 },
  // The report trace: 预检 lists the facts no report cites, 结论行 carries its fact
  // id, and a fact has a record address of its own (`?view=graph&fact=`).
  reports: { route: '/p/fixture/?view=reports', expected: '报告列表', name: 'reports.png', height: 1000 },
  // One open report as a record: the trace's way back lands on this URL.
  'report-open': { route: '/p/fixture/?view=reports&report=rep_fixture_1', expected: '报告列表', name: 'report-open.png', height: 1000 },
  fact: { route: '/p/fixture/?view=graph&fact=f_a', expected: '断言与核验记录', name: 'fact-trace.png', height: 900 },
  // Same fact, answered without its evidence list (--partial-fact): the panel
  // must say 没读全 instead of crashing on an undefined list.
  'fact-partial': { route: '/p/fixture/?view=graph&fact=f_a', expected: '没读全', name: 'fact-partial.png', height: 900 },
  vulns: { route: '/g/?view=vulns', expected: '漏洞库', name: 'vulns.png', height: 900 },
  'graph-showcase': { route: '/p/fixture/?view=graph', expected: '快照已载', name: 'graph-showcase.png', height: 900 },
};
const selectedPages = pagesArg ? pagesArg.split(',').map((s) => s.trim()).filter(Boolean) : ['settings', 'workers', 'projects'];
const failureScenario = selectedPages.includes('run-failures');
for (const id of selectedPages) if (!PAGES[id]) throw Error('unknown --pages entry: ' + id);
const profileDir = fs.mkdtempSync(path.join(defaultOut, 'gallery-chrome-'));
const chrome = spawn(process.env.SAKER_CHROME || 'C:/Program Files/Google/Chrome/Application/chrome.exe', [
  '--headless=new', '--disable-gpu', '--no-first-run', '--no-default-browser-check',
  '--remote-debugging-port=0', '--remote-debugging-address=127.0.0.1',
  '--user-data-dir=' + profileDir, 'about:blank',
], { windowsHide: true, stdio: 'ignore' });
const pause = ms => new Promise(resolve => setTimeout(resolve, ms));
const at = '2026-11-16T09:30:00+08:00';
const project = { id: 'fixture', name: '应用安全评估示例', created: at, paused: true,
  scope: 'portal.example.test（离线示例）',
  description: '在隔离示例环境中核对访问控制与证据完整性。',
  intents: 3, facts: 6, evidence: 4, running: 1, max_runs_effective: 3, round_timeout: '10m',
  // No override: this project follows the instance default (on).
  reviews_disabled: null, reviews_disabled_effective: true };
// Historical per-run model metadata (profile/resolved_profile) is not part of
// current runs; synthetic rows carry only what the console still shows today.
const workers = [
  { intent_id: 'in_access', participant_id: 'pt_in_access', title: '核对账户访问边界',
    status: 'running', running: true, can_kill: true, run_id: 'r_access',
    model: 'example-model', node: 'local', created_at: at,
    last_event_kind: 'tool_result', last_event_text: '已记录响应样本，正在核对授权范围与验收条件。', last_event_at: at },
  { intent_id: 'in_evidence', participant_id: 'pt_in_evidence', title: '整理本轮原始证据',
    status: 'waiting', running: false, can_kill: true, run_id: 'r_evidence',
    parent_intent_id: 'in_access', model: 'example-model', node: 'local', created_at: at,
    last_event_kind: 'handoff', last_event_text: '等待关联意图交付原始材料。', last_event_at: at },
  { intent_id: 'in_entry', participant_id: 'pt_in_entry', title: '确认示例环境入口',
    status: 'done', running: false, can_kill: false, run_id: 'r_entry',
    model: 'example-model', node: 'local', created_at: at,
    last_event_kind: 'turn_ended', last_event_text: '入口状态和来源材料已登记。', last_event_at: at },
];
// --long-name swaps the synthetic project name for a long one. The header caps
// the eyebrow at 16rem and truncates it; the 1024/768 wrap has to be checked on
// the worst case, not on the short fixture name. Offline sample text only.
if (argv.includes('--long-name')) {
  project.name = '示例项目·华东区域二期攻防演练与证据核验（离线演示数据）';
}

// Read-only fixtures for the three project pages added to the gallery. They are
// only requested by ?view=overview|state|runs and never by the original three
// screenshots, so the existing assertions keep the same inputs.
const fixtureIntents = [
  { id: 'in_access', title: '核对账户访问边界', status: 'running', attempts: 1, created_at: at, updated_at: at,
    description: '在隔离示例环境中核对账户权限边界。', node: 'local', doc: '示例任务书', notes: [] },
  { id: 'in_entry', title: '确认示例环境入口', status: 'done', attempts: 1, created_at: at, updated_at: at,
    description: '登记入口与来源材料。', node: 'local', notes: [] },
  { id: 'in_evidence', title: '整理本轮原始证据', status: 'waiting', attempts: 1, created_at: at, updated_at: at,
    description: '等待关联意图交付原始材料。', node: 'local', notes: [{ kind: 'retry', text: '补齐证据目录', at }] },
  { id: 'in_review', title: '复核访问控制结论', status: 'pending', attempts: 0, created_at: at, updated_at: at,
    description: '复核结论是否成立。', node: 'local', notes: [], from_fact_ids: ['f_premise'] },
  // Two review failures that must not read the same: one was decided ("no"), the
  // other never got a row because the verifier run died. Offline sample data.
  { id: 'in_review_rejected', title: '复核否定示例结论', status: 'review_failed', attempts: 1,
    created_at: at, updated_at: at, description: '复核判定结论证据不足。', node: 'local',
    notes: [{ kind: 'review', text: '示例复核：证据不足，结论需改写', at }], review_failed_facts: ['f_acc_2'] },
  { id: 'in_review_unfinished', title: '复核中断示例意图', status: 'review_failed', attempts: 1,
    created_at: at, updated_at: at, description: '复核 run 失败，没有写出任何 review 行。', node: 'local',
    notes: [{ kind: 'review', text: '复核未完成：示例拨号失败', at }], review_failed_facts: ['f_acc_3'] },
];
// The running example started 12 minutes before capture, so "quiet for 12m"
// is visible instead of a three-day-old fixture timestamp.
const recent = new Date(Date.now() - 12 * 60 * 1000).toISOString();
const fixtureRuns = [
  { id: 'r_access', intent_id: 'in_access', node: 'local', status: 'running', events: 12, declared_facts: 2,
    tokens: 1840, started_at: recent, session_id: 'session_access', model: 'example-model', provider: 'openai',
    purpose: '', warnings: [] },
  { id: 'r_entry', intent_id: 'in_entry', node: 'local', status: 'done', events: 9, declared_facts: 1,
    tokens: 920, started_at: at, ended_at: at, session_id: 'session_entry', model: 'example-model', purpose: '' },
  { id: 'r_evidence', intent_id: 'in_evidence', node: 'local', status: 'canceled', events: 4, declared_facts: 0,
    tokens: 310, started_at: at, ended_at: at, session_id: 'session_evidence', purpose: '',
    cancel_cause: 'operator' },
  { id: 'r_verify', intent_id: 'in_review', node: 'local', status: 'done', events: 3, declared_facts: 0,
    tokens: 260, started_at: at, ended_at: at, session_id: 'session_verify', purpose: 'verifier',
    warnings: ['示例告警：交接缺少验收条目'] },
];
const fixtureFailedRuns = [
  { ...fixtureRuns[0], id: 'r_failed_new', status: 'failed', started_at: '2026-11-17T01:00:00Z', ended_at: '2026-11-17T01:03:00Z', exit_reason: '示例运行未收到最终回执' },
  { ...fixtureRuns[1], id: 'r_failed_old', status: 'failed', started_at: '2026-11-17T08:00:00+08:00', ended_at: '2026-11-17T08:02:00+08:00', exit_reason: '较早的失败原因' },
];
const fleetFailure = {
  ...fixtureRuns[0], id: 'r_fleet_failure', title: '离线示例：报告生成中断', purpose: 'report', status: 'failed',
  started_at: new Date(Date.now() - 22 * 60_000).toISOString(), ended_at: new Date(Date.now() - 19 * 60_000).toISOString(),
};
const fixtureEvidenceText = '离线示例：证据正文可读。\n';
const fixtureEvidence = {
  id: 'e_abcdefg', name: 'audit-summary.txt', mime: 'text/plain', size: Buffer.byteLength(fixtureEvidenceText), intent_id: 'in_access', run_id: 'r_access',
  uri: 'evidence/preserved-123.txt', source_uri: 'captures/audit-summary.txt', fact_ids: ['f_a'], created_at: at,
};

// Facts a direction declared, as GET /api/intents/{id} returns them. Three
// statuses on purpose (verified / unverified / withdrawn) so the detail's
// counters and row labels are visible in one screenshot. Offline sample data.
const fixtureIntentFacts = {
  in_access: [
    { id: 'f_acc_1', intent_id: 'in_access', kind: 'vuln', title: '示例：账户越权读取他人订单',
      summary: '只读示例，不含真实数据。', confidence: 'observed', status: 'verified',
      severity: 'high', proof: 'dynamic', claim_version: 3, created_at: at,
      evidence_ids: ['e_acc_1', 'e_acc_2'], refs: [], tags: [] },
    { id: 'f_acc_2', intent_id: 'in_access', kind: 'host', title: '示例：边界主机响应带审计头',
      summary: '只读示例。', confidence: 'inferred', status: 'unverified', proof: 'dynamic',
      claim_version: 1, created_at: at, evidence_ids: ['e_acc_3'], refs: [], tags: [] },
    { id: 'f_acc_3', intent_id: 'in_access', kind: 'cred', title: '示例：只读账户凭据（已撤回）',
      summary: '凭据已由写入方撤回。', confidence: 'observed', status: 'withdrawn',
      claim_version: 1, created_at: at, evidence_ids: [], refs: [], tags: [] },
  ],
  // A pending direction that cites a premise declared by another direction: the
  // detail says the premise is missing from this response instead of assuming it
  // passed. That is the shape the ledger really has for a blocked direction.
  in_review: [],
  in_review_rejected: [],
  in_review_unfinished: [],
};

// Reports and their precheck. The precheck deliberately carries all three lists:
// facts no delivered report cites, one report whose rows cannot be read, and one
// that failed its own checks — the console must name the last two, not fold them
// into a zero. Offline sample data.
const fixtureReports = [
  { id: 'rep_fixture_1', status: 'ready', created_at: at, finished_at: at,
    source_digest: 'sha256:fixture', findings: 2, run_id: 'r_report',
    checks: [
      { rule: 'fact_exists', ok: true, detail: '三条结论都能在账本里找到' },
      { rule: 'evidence_present', ok: true, detail: '每条结论都有证据行' },
    ] },
  { id: 'rep_fixture_2', status: 'stale', created_at: at, finished_at: at,
    source_digest: 'sha256:older', findings: 2,
    checks: [{ rule: 'ledger_snapshot', ok: false, detail: '账本在生成后发生变化' }] },
];
const fixtureReportFindings = [
  {
    fact: 'f_a', fact_claim_version: 2, title: '管理端导出权限校验缺失',
    description: '普通成员能够读取管理端导出记录，影响该工作区导出数据的访问控制。',
    reproduction: '两次离线核验均记录了普通成员账户可读取导出记录。',
    evidence: ['evidence/e_abcdefg-export-log.txt'],
    review: { verdict: 'pass', claim_version: 2, at, by: 'operator', notes: '已核对测试账户的角色与记录。' },
    merged: [{ fact: 'f_d', fact_claim_version: 1, evidence: ['evidence/e_fixture_2-role-audit.txt'] }],
  },
  {
    fact: 'f_b', fact_claim_version: 1, title: '调试信息暴露',
    description: '示例服务的响应中包含内部组件与版本信息。',
    reproduction: '在离线响应样本中发现组件信息。',
    evidence: ['evidence/e_fixture_3-response.txt'],
  },
];
const fixturePrecheck = {
  reportable: 6, cited: 3, withdrawn: 1, running: false,
  unreported: {
    total: 3, limit: 20,
    items: [
      { fact: 'f_c', title: '示例：登录验证码可绕过' },
      { fact: 'f_e', title: '示例：对象存储列举权限外露' },
      { fact: 'f_g', title: '示例：预发环境调试端口可从办公网访问' },
    ],
    note: '按当前断言版本统计。',
    unreadable: ['rep_old_1'],
    uncounted: ['rep_old_2'],
  },
};

// A pending inbox for the --pending shot: two handoffs, one authorization ask,
// one run warning, and tool approval unreadable. `countable` is false because
// one category is unknown, so the badge must show a lower bound instead of an
// exact number. Offline sample data only; the ids are synthetic.
const fixtureInboxPending = {
  // Sample B shape from the ledger: the control plane still says pending while
  // the body the commander wrote opens with a delivered-report marker.
  authorization: [{ id: 'req_fixture_1', status: 'pending', asset: 'portal.example.test（离线示例）',
    impact: '只影响示例环境的报告页',
    action: '【报告已交付（20:50）】报告已挂到项目报告页，等待复核',
    created_at: '2026-11-15T08:00:00Z', updated_at: at }],
  handoff: [
    { intent_id: 'in_evidence', title: '整理本轮原始证据', status: 'waiting', at: '2026-11-15T08:00:00Z',
      request: { id: 'ow_fixture_1', request: '需要你确认证据目录的保留期' } },
    { intent_id: 'in_entry', title: '确认示例环境入口', status: 'waiting', at: '2026-11-15T07:00:00Z',
      request: { id: 'ow_fixture_2', request: '入口清单里有两个地址无法连通，是否跳过' } },
  ],
  acceptance: [{ goal_id: 'g_access', statement: '核对边界外主机的访问是否受限', receipt_changed: ['f_2'], at }],
  warnings: [{ run: 'r_verify', intent_id: 'in_review', warnings: ['示例告警：交接缺少验收条目'], at }],
  guardrail: { state: 'unavailable', reason: '没有可用会话' },
  // Closed requests, read-only and outside the todo counts. Both carry the two
  // states that disagree, so the access page has to show both sides.
  recent: [
    { id: 'req_fixture_old_1', status: 'dismissed', resolution: 'work_resumed',
      resolved_at: at, created_at: at,
      action: '把测试范围扩到 10.0.0.0/24（示例）', asset: '10.0.0.0/24（示例）' },
    { id: 'req_fixture_old_2', status: 'dismissed', resolution: 'work_resumed',
      resolved_at: at, created_at: at,
      action: '对示例网关做并发扫描', asset: 'gateway.example.test（示例）' },
  ],
  total: 5,
  summary: {
    countable: false,
    total: 5,
    categories: [
      { kind: 'authorization', state: 'ok', count: 1, items: [{ kind: 'authorization', id: 'req_fixture_1' }] },
      { kind: 'handoff', state: 'ok', count: 2, items: [
        { kind: 'handoff', id: 'in_evidence', title: '整理本轮原始证据' },
        { kind: 'handoff', id: 'in_entry', title: '确认示例环境入口' },
      ] },
      { kind: 'acceptance', state: 'ok', count: 1, items: [{ kind: 'acceptance', id: 'g_access' }] },
      { kind: 'warning', state: 'ok', count: 1, items: [{ kind: 'warning', id: 'r_verify' }] },
      { kind: 'guardrail', state: 'unavailable', reason: '没有可用会话', count: 0, items: [] },
    ],
  },
};

// The live pre-run inbox right now: two run warnings, no authorization ask, no
// handoff, tool approval unreadable. Same shape the console reads at 14:12.
const fixtureInboxReal = {
  authorization: [],
  handoff: [],
  acceptance: [],
  warnings: [
    { run: 'r_warn_1', intent_id: 'in_fixture_1', warnings: ['示例告警：交接缺少验收条目'] },
    { run: 'r_warn_2', intent_id: 'in_fixture_2', warnings: ['示例告警：交接未带验收标准'] },
  ],
  guardrail: { state: 'unavailable', reason: '没有可用会话' },
  recent: [],
  total: 2,
  summary: {
    countable: false,
    total: 2,
    categories: [
      { kind: 'authorization', state: 'none', count: 0, items: [] },
      { kind: 'handoff', state: 'none', count: 0, items: [] },
      { kind: 'acceptance', state: 'none', count: 0, items: [] },
      { kind: 'warning', state: 'ok', count: 2, items: [
        { kind: 'warning', id: 'r_warn_1' },
        { kind: 'warning', id: 'r_warn_2' },
      ] },
      { kind: 'guardrail', state: 'unavailable', reason: '没有可用会话', count: 0, items: [] },
    ],
  },
};
// An intentionally long synthetic participant title exercises truncation in
// the conversation without relying on the retired messages endpoint.
const longTitle = 'portal.example.test 离线示例 · 核对项目文档、事实条目与证据引用的归档记录';
const fixtureConversation = {
  records: [],
  participants: {
    pt_long: { id: 'pt_long', kind: 'intent', title: longTitle, intent_id: 'in_access' },
    commander: { id: 'commander', kind: 'commander', title: '指挥官' },
  },
  messages: [{
    ioa_message_id: 'm_long_1', from: 'pt_long', to: 'commander',
    text: '事实质量修正已完成，已核对归档记录中的证据引用。',
    status: 'saved', created_at: at,
  }],
};

const fixtureFactOf = (id, title, severity, createdAt = at) => ({
  id, intent_id: '', kind: 'vuln', title,
  summary: '示例：离线合成数据，不含真实项目。',
  confidence: 'observed', status: 'verified', severity,
  proof: 'dynamic', claim_version: 1, created_at: createdAt, evidence_ids: [], refs: [], tags: [],
});
const fixtureFact = fixtureFactOf('f_a', '示例：网关 OPTIONS 绕过鉴权', 'medium');
const graphFactBody = '离线示例：此处显示保存的事实正文。\n\n第二段用于核对换行。';
const graphIntentDescription = '离线示例：此处显示保存的意图说明。';
// The graph page carries a time axis: synthetic rows are spread over one working
// hour so the scrubber has somewhere to travel and the reveal is visible in a
// still capture. Every row is offline sample data.
const timedFact = (id, title, severity, minute) =>
  fixtureFactOf(id, title, severity, `2026-11-16T${String(9 + Math.floor(minute / 60)).padStart(2, '0')}:${String(minute % 60).padStart(2, '0')}:00+08:00`);
const fixtureFacts = [
  timedFact('f_a', '示例：网关 OPTIONS 绕过鉴权', 'medium', 2),
  timedFact('f_b', '示例：网关白名单直通下游 actuator', 'high', 9),
  timedFact('f_c', '示例：登录验证码可绕过', 'low', 16),
  timedFact('f_d', '示例：管理端导出接口缺少角色校验', 'high', 24),
  timedFact('f_e', '示例：对象存储列举权限外露', 'medium', 31),
  timedFact('f_f', '示例：任务调度接口未做会话绑定', 'medium', 38),
  timedFact('f_g', '示例：预发环境调试端口可从办公网访问', 'low', 46),
  timedFact('f_h', '示例：审计日志仅保留七天', 'low', 53),
];
const fixtureGraph = {
  version: 1, generated_at: at,
  snapshot_version: { epoch: 'e_fixture', seq: 1 }, total: 14, has_more: false, next_cursor: '',
  facts: fixtureFacts, goals: [], intents: [
    { id: 'in_gateway', title: '核对网关路由与鉴权', status: 'done', attempts: 1,
      description: graphIntentDescription,
      created_at: '2026-11-16T09:05:00+08:00', updated_at: '2026-11-16T09:20:00+08:00', node: 'local', notes: [] },
    { id: 'in_export', title: '验证管理端导出权限', status: 'done', attempts: 1,
      created_at: '2026-11-16T09:22:00+08:00', updated_at: '2026-11-16T09:40:00+08:00', node: 'local', notes: [] },
  ],
  edges: [
    { id: 'e_b_a', source: 'f:f_b', target: 'f:f_a', kind: 'reference' },
    { id: 'e_p1', source: 'f:f_a', target: 's:in_gateway', kind: 'premise' },
    { id: 'e_p2', source: 'f:f_b', target: 's:in_gateway', kind: 'premise' },
    { id: 'e_i1', source: 's:in_gateway', target: 'f:f_c', kind: 'intent' },
    { id: 'e_i2', source: 's:in_gateway', target: 'f:f_d', kind: 'intent' },
    { id: 'e_p3', source: 'f:f_d', target: 's:in_export', kind: 'premise' },
    { id: 'e_i3', source: 's:in_export', target: 'f:f_e', kind: 'intent' },
    { id: 'e_i4', source: 's:in_export', target: 'f:f_f', kind: 'intent' },
  ],
  boundary: [],
  fact_meta: fixtureFacts.map(f => ({ id: f.id, needs_review: false, reviewed_claim_version: 1, evidence_count: 0, ref_count: 0 })),
  facts_total: fixtureFacts.length, intents_total: 2, goals_total: 0, edges_total: 8, boundary_total: 0,
};

const hubIntents = Array.from({ length: measureUI ? 600 : 60 }, (_, i) => ({
  id: `in_h${i}`, title: `示例意图 ${i + 1}`, status: 'done', attempts: 1,
  created_at: `2026-11-16T09:${String(i % 60).padStart(2, '0')}:00+08:00`,
  updated_at: `2026-11-16T09:${String(i % 60).padStart(2, '0')}:30+08:00`, node: 'local', notes: [],
}));
const hubFacts = hubIntents.flatMap((it, i) => [0, 1, 2, 3].map((j) => fixtureFactOf(
  `f_h${i}_${j}`, `示例产出 ${i + 1}-${j + 1}`, 'low',
  `2026-11-16T09:${String(i % 60).padStart(2, '0')}:${String(10 + j * 5).padStart(2, '0')}+08:00`,
)));
hubFacts.forEach((f, i) => { f.intent_id = hubIntents[Math.floor(i / 4)].id; });
const fixtureHubGraph = {
  ...fixtureGraph,
  facts: hubFacts,
  intents: hubIntents,
  edges: [{ id: 'e_hub', source: 'f:f_h0_0', target: 'f:f_h1_0', kind: 'reference' }],
  fact_meta: hubFacts.map((f) => ({ id: f.id, needs_review: false, reviewed_claim_version: 1, evidence_count: 0, ref_count: 0 })),
  total: hubFacts.length + hubIntents.length + 1,
  facts_total: hubFacts.length, intents_total: hubIntents.length, goals_total: 0, edges_total: 1, boundary_total: 0,
};

// Rich multi-hop synthetic graph for documentation showcase (offline sample data only).
const showcaseFact = (id, kind, title, severity, minute, intentId, evidenceCount = 1) => ({
  id, intent_id: intentId || '', kind, title,
  summary: '示例：离线合成数据，不含真实项目。',
  confidence: 'observed', status: kind === 'note' ? 'unverified' : 'verified',
  ...(severity ? { severity } : {}),
  proof: 'dynamic', claim_version: 1,
  created_at: `2026-11-16T${String(9 + Math.floor(minute / 60)).padStart(2, '0')}:${String(minute % 60).padStart(2, '0')}:00+08:00`,
  evidence_ids: Array.from({ length: evidenceCount }, (_, i) => `ev_${id}_${i}`),
  refs: [], tags: kind === 'note' ? ['attempt', 'result:blocked'] : [],
});
const showcaseIntents = [
  { id: 'in_recon_web', title: '测绘主站与网关路由', status: 'done', attempts: 1,
    created_at: '2026-11-16T09:02:00+08:00', updated_at: '2026-11-16T09:10:00+08:00', node: 'local', notes: [] },
  { id: 'in_recon_api', title: '梳理开放 API 与鉴权', status: 'done', attempts: 1,
    created_at: '2026-11-16T09:03:00+08:00', updated_at: '2026-11-16T09:12:00+08:00', node: 'local', notes: [] },
  { id: 'in_recon_oss', title: '核查对象存储与回调', status: 'done', attempts: 1,
    created_at: '2026-11-16T09:05:00+08:00', updated_at: '2026-11-16T09:14:00+08:00', node: 'local', notes: [] },
  { id: 'in_gateway', title: '验证网关路径规范化绕过', status: 'done', attempts: 1,
    created_at: '2026-11-16T09:13:00+08:00', updated_at: '2026-11-16T09:24:00+08:00', node: 'local', notes: [] },
  { id: 'in_idor', title: '验证管理端租户导出越权', status: 'done', attempts: 1,
    created_at: '2026-11-16T09:14:00+08:00', updated_at: '2026-11-16T09:26:00+08:00', node: 'local', notes: [] },
  { id: 'in_reset', title: '验证密码重置令牌绑定', status: 'running', attempts: 1,
    created_at: '2026-11-16T09:16:00+08:00', updated_at: '2026-11-16T09:30:00+08:00', node: 'local', notes: [] },
  { id: 'in_oss', title: '测试预签名链接路径穿越', status: 'done', attempts: 1,
    created_at: '2026-11-16T09:17:00+08:00', updated_at: '2026-11-16T09:27:00+08:00', node: 'local', notes: [] },
  { id: 'in_lateral', title: '探测内部诊断端点可达服务', status: 'running', attempts: 1,
    created_at: '2026-11-16T09:27:00+08:00', updated_at: '2026-11-16T09:35:00+08:00', node: 'local', notes: [] },
  { id: 'in_chain', title: '验证越权导出至管理员接管链', status: 'done', attempts: 1,
    created_at: '2026-11-16T09:28:00+08:00', updated_at: '2026-11-16T09:42:00+08:00', node: 'local', notes: [] },
  { id: 'in_parked', title: '复测对象存储写操作边界', status: 'parked', attempts: 1,
    created_at: '2026-11-16T09:29:00+08:00', updated_at: '2026-11-16T09:38:00+08:00', node: 'local', notes: [] },
];
const showcaseFacts = [
  showcaseFact('f_r1', 'asset', '主站入口与反代规则清单', '', 6, 'in_recon_web', 1),
  showcaseFact('f_r2', 'endpoint', '管理端导出端点 /admin/export', '', 8, 'in_recon_web', 1),
  showcaseFact('f_r3', 'endpoint', '内部诊断路由 /internal/metrics', '', 9, 'in_recon_web', 1),
  showcaseFact('f_r4', 'observation', '会话采用无状态签名令牌', '', 10, 'in_recon_api', 1),
  showcaseFact('f_r5', 'endpoint', '租户隔离参数 tenant_id 可控', '', 11, 'in_recon_api', 1),
  showcaseFact('f_r6', 'endpoint', '密码重置回调接收 uid 参数', '', 12, 'in_recon_api', 1),
  showcaseFact('f_r7', 'endpoint', '对象存储预签名下载回调', '', 13, 'in_recon_oss', 1),
  showcaseFact('f_r8', 'vuln', '错误页调试头回显构建版本', 'low', 14, 'in_recon_oss', 1),
  showcaseFact('f_v2', 'vuln', '网关双斜杠规范化绕过前置鉴权', 'high', 22, 'in_gateway', 2),
  showcaseFact('f_n1', 'observation', '诊断端点暴露上游服务端口清单', '', 24, 'in_gateway', 1),
  showcaseFact('f_v1', 'vuln', '管理端导出接口越权读取任意租户', 'critical', 25, 'in_idor', 2),
  showcaseFact('f_c1', 'credential', '导出明细含示例管理员会话标识', '', 26, 'in_idor', 1),
  showcaseFact('f_v3', 'vuln', '密码重置令牌未绑定当前账户', 'high', 28, 'in_reset', 1),
  showcaseFact('f_n2', 'note', '重置接口频控阈值核对中', '', 29, 'in_reset', 1),
  showcaseFact('f_v4', 'vuln', '预签名下载链接支持目录穿越读配置', 'medium', 26, 'in_oss', 1),
  showcaseFact('f_dead', 'note', '死路：对象存储写操作被桶策略拒绝', '', 27, 'in_oss', 1),
  showcaseFact('f_l1', 'observation', '内网调度服务管理端口响应就绪', '', 33, 'in_lateral', 1),
  showcaseFact('f_v5', 'vuln', '组合越权与会话标识接管管理员面板', 'critical', 40, 'in_chain', 3),
  showcaseFact('f_ev', 'observation', '管理员接管最小复现证据链完整', '', 41, 'in_chain', 2),
];
const showcaseEdges = [
  { id: 'se_1', source: 's:in_recon_web', target: 'f:f_r1', kind: 'intent' },
  { id: 'se_2', source: 's:in_recon_web', target: 'f:f_r2', kind: 'intent' },
  { id: 'se_3', source: 's:in_recon_web', target: 'f:f_r3', kind: 'intent' },
  { id: 'se_4', source: 's:in_recon_api', target: 'f:f_r4', kind: 'intent' },
  { id: 'se_5', source: 's:in_recon_api', target: 'f:f_r5', kind: 'intent' },
  { id: 'se_6', source: 's:in_recon_api', target: 'f:f_r6', kind: 'intent' },
  { id: 'se_7', source: 's:in_recon_oss', target: 'f:f_r7', kind: 'intent' },
  { id: 'se_8', source: 's:in_recon_oss', target: 'f:f_r8', kind: 'intent' },
  { id: 'se_p1', source: 'f:f_r1', target: 's:in_gateway', kind: 'premise' },
  { id: 'se_p2', source: 'f:f_r3', target: 's:in_gateway', kind: 'premise' },
  { id: 'se_p3', source: 'f:f_r2', target: 's:in_idor', kind: 'premise' },
  { id: 'se_p4', source: 'f:f_r5', target: 's:in_idor', kind: 'premise' },
  { id: 'se_p5', source: 'f:f_r4', target: 's:in_reset', kind: 'premise' },
  { id: 'se_p6', source: 'f:f_r6', target: 's:in_reset', kind: 'premise' },
  { id: 'se_p7', source: 'f:f_r7', target: 's:in_oss', kind: 'premise' },
  { id: 'se_9', source: 's:in_gateway', target: 'f:f_v2', kind: 'intent' },
  { id: 'se_10', source: 's:in_gateway', target: 'f:f_n1', kind: 'intent' },
  { id: 'se_11', source: 's:in_idor', target: 'f:f_v1', kind: 'intent' },
  { id: 'se_12', source: 's:in_idor', target: 'f:f_c1', kind: 'intent' },
  { id: 'se_13', source: 's:in_reset', target: 'f:f_v3', kind: 'intent' },
  { id: 'se_14', source: 's:in_reset', target: 'f:f_n2', kind: 'intent' },
  { id: 'se_15', source: 's:in_oss', target: 'f:f_v4', kind: 'intent' },
  { id: 'se_16', source: 's:in_oss', target: 'f:f_dead', kind: 'intent' },
  { id: 'se_p8', source: 'f:f_v2', target: 's:in_lateral', kind: 'premise' },
  { id: 'se_p9', source: 'f:f_n1', target: 's:in_lateral', kind: 'premise' },
  { id: 'se_p10', source: 'f:f_v1', target: 's:in_chain', kind: 'premise' },
  { id: 'se_p11', source: 'f:f_c1', target: 's:in_chain', kind: 'premise' },
  { id: 'se_p12', source: 'f:f_dead', target: 's:in_parked', kind: 'premise' },
  { id: 'se_17', source: 's:in_lateral', target: 'f:f_l1', kind: 'intent' },
  { id: 'se_18', source: 's:in_chain', target: 'f:f_v5', kind: 'intent' },
  { id: 'se_19', source: 's:in_chain', target: 'f:f_ev', kind: 'intent' },
  { id: 'se_ref1', source: 'f:f_v4', target: 'f:f_r1', kind: 'reference' },
  { id: 'se_ref2', source: 'f:f_v5', target: 'f:f_v2', kind: 'reference' },
];
const fixtureShowcaseGraph = {
  version: 1, generated_at: at,
  snapshot_version: { epoch: 'e_fixture', seq: 1 },
  total: showcaseFacts.length + showcaseIntents.length + 1,
  has_more: false, next_cursor: '',
  facts: showcaseFacts,
  goals: [
    { id: 'g_access', statement: '验证管理端越权与鉴权边界并留存原件', met: true, created_at: at, completed_at: at, from: ['f_v1', 'f_v5'] },
  ],
  intents: showcaseIntents,
  edges: showcaseEdges,
  boundary: [],
  fact_meta: showcaseFacts.map((f) => ({
    id: f.id, needs_review: false, reviewed_claim_version: 1,
    evidence_count: f.evidence_ids.length, ref_count: 0,
  })),
  facts_total: showcaseFacts.length, intents_total: showcaseIntents.length,
  goals_total: 1, edges_total: showcaseEdges.length, boundary_total: 0,
};

// Tool page fixtures: twelve rows so the visible cap is exercised, with rates
// and durations spanning "good", "flaky", "slow" and "no result yet". All offline.
const fixtureToolRanks = [
  { tool: 'bash', calls: 412, runs: 38, completed: 400, failures: 12, duration_ms: 96_000, last_at: '2026-11-16T09:58:00+08:00',
    error_kinds: [{ label: 'exit code 1', count: 7 }, { label: 'no such file or directory', count: 3 }, { label: 'timeout', count: 2 }] },
  { tool: 'local:curl', local: true, calls: 166, runs: 24, completed: 160, failures: 9, duration_ms: 240_000, last_at: '2026-11-16T09:55:00+08:00',
    error_kinds: [{ label: 'unsupported flag --tlsv1.2', count: 5 }, { label: 'exit code 23', count: 4 }] },
  { tool: 'read_file', calls: 121, runs: 30, completed: 121, failures: 0, duration_ms: 8_000, last_at: '2026-11-16T09:57:00+08:00' },
  { tool: 'gogo', calls: 74, runs: 12, completed: 70, failures: 26, duration_ms: 1_120_000, last_at: '2026-11-16T09:40:00+08:00' },
  { tool: 'local:nuclei', local: true, calls: 58, runs: 9, completed: 58, failures: 2, duration_ms: 2_400_000, last_at: '2026-11-16T09:31:00+08:00' },
  { tool: 'write_file', calls: 44, runs: 18, completed: 44, failures: 0, duration_ms: 3_000, last_at: '2026-11-16T09:52:00+08:00' },
  { tool: 'rg', calls: 39, runs: 15, completed: 39, failures: 1, duration_ms: 6_500, last_at: '2026-11-16T09:47:00+08:00' },
  { tool: 'python', calls: 21, runs: 7, completed: 20, failures: 4, duration_ms: 88_000, last_at: '2026-11-16T09:22:00+08:00' },
  { tool: 'tokenize', calls: 8, runs: 3, completed: 0, failures: 0, duration_ms: 0, last_at: '2026-11-16T09:12:00+08:00' },
  { tool: 'local:spray', local: true, calls: 6, runs: 2, completed: 6, failures: 3, duration_ms: 30_000, last_at: '2026-11-16T09:05:00+08:00' },
  { tool: 'katana', calls: 3, runs: 1, completed: 3, failures: 0, duration_ms: 210_000, last_at: '2026-11-16T08:58:00+08:00' },
  { tool: 'local:neutron', local: true, calls: 1, runs: 1, completed: 1, failures: 1, duration_ms: 2_000, last_at: '2026-11-16T08:51:00+08:00' },
];
const fixtureArsenal = [
  { name: 'nuclei', version: 'v3.3.5', size: 41_000_000, source: 'download', managed_by: 'arsenal', dirs: ['C:/example/arsenal/bin/nuclei.exe'] },
  { name: 'gogo', version: 'v2.11.0', size: 18_400_000, source: 'bundle', managed_by: 'arsenal', dirs: ['C:/example/arsenal/bin/gogo.exe'] },
  { name: 'katana', version: 'v1.1.0', size: 22_000_000, source: 'download', managed_by: 'arsenal', dirs: ['C:/example/arsenal/bin/katana.exe'] },
];
const fixtureToolRoots = [
  { path: 'C:/example/arsenal', bin: 'C:/example/arsenal/bin', source: 'instance', exists: true, resolved: true, path_injected: true, note: '实例目录；当前宿主已从 PATH 解析到这里的工具。' },
  { path: 'C:/Users/example/.arsenal', bin: 'C:/Users/example/.arsenal/bin', source: 'user', exists: false, note: '用户目录；尚未创建，装到这里的工具不会出现在上面的清单里。' },
];
const fixtureRuntimeTools = {
  state: 'connected', agent_id: 'host-fixture', provider: 'example-provider', model: 'example-model',
  checked_at: at,
  commands: [
    { name: '!bash', description: '在宿主上执行命令（内嵌 POSIX 解释器）', usage: '!bash -lc "cmd"' },
    { name: '!read_file', description: '按行读取文本文件', usage: '!read_file path' },
    { name: '!write_file', description: '写入文件，自动创建父目录', usage: '!write_file path content' },
    { name: '/skill:http-probe', description: '按技能探测 HTTP 面', usage: '/skill:http-probe URL' },
    { name: '/compact', description: '压缩会话上下文' },
    { name: '!curl', description: '纯 Go 复刻的 curl', usage: '!curl -sS -o out.json URL' },
  ],
};

function api(url) {
  const route = url.pathname.split('/api/')[1];
  if (route === 'evidence/e_abcdefg') return { __raw: fixtureEvidenceText };
  if (route === 'runs/r_failed_new/events') {
    return { events: [
      { at: fixtureFailedRuns[0].started_at, kind: 'turn_started', text: '示例运行开始。' },
      { at: fixtureFailedRuns[0].ended_at, kind: 'error', text: '示例日志异常：回执等待已结束。' },
    ] };
  }
  if (route === 'runs/r_access/context') {
    return { run_id: 'r_access', intent_id: 'in_access', prompt: '离线归档简报', files: [{ name: 'fixture.txt', size: 12 }] };
  }
  if (route && /^runs\/[^/]+\/events$/.test(route)) {
    return { events: [
      { at: recent, kind: 'tool_result', text: '读取示例账户的授权响应，记录边界字段。' },
      { at: recent, kind: 'tool_call', text: '调用只读接口核对权限。' },
      { at: recent, kind: 'turn_ended', text: '本轮结束。', stop_reason: 'end_turn' },
      { at: recent, kind: 'tool_result', text: '证据样本已登记到示例目录。' },
      { at: recent, kind: 'error', text: '一次只读请求超时，已重试。' },
      { at: recent, kind: 'tool_call', text: '继续核对下一个边界。' },
    ] };
  }
  // One fact detail (assertion version + the review bound to it + its evidence).
  // Every fact the fixture graph knows gets the same shape: the panel derives
  // "已复核 / 旧断言" from these fields, and a deep link used to hit the default
  // `{}` here — the panel then read `evidence` off an object that had none.
  if (route && /^facts\/[^/]+$/.test(route)) {
    const id = decodeURIComponent(route.slice('facts/'.length));
    const base = fixtureGraph.facts.find((f) => f.id === id) ?? fixtureFact;
    // Missing-evidence shape: the panel must name what it could not read.
    if (partialFactArg) return { fact: { ...base, claim_version: 1 }, version: 1 };
    return {
      fact: { ...base, doc: id === 'f_a' ? graphFactBody : base.doc, claim_version: 1, evidence_ids: ['e_fixture_1'] },
      version: 1,
      evidence: [{
        id: 'e_fixture_1', run_id: 'r_access', intent_id: 'in_gateway',
        name: 'response-sample.txt', mime: 'text/plain', size: 168,
        uri: 'evidence/response-sample.txt', created_at: at,
      }],
      reviews: [{
        id: 'rv_fixture_1', fact_id: id, verdict: 'pass', claim_version: 1,
        claim_hash: 'sha256:fixture-claim', verifier_run: 'r_verify_fixture',
        notes: '示例复核：重跑并核对了响应样本', created_at: at,
      }],
    };
  }
  // The three project documents: current text + one revision of history. The
  // 约束 view is read-only here (the gallery may only GET), so a save is only
  // exercised by unit tests.
  if (route === 'documents') {
    return { documents: {
      scope: { revision: 7, updated_at: at, updated_by: 'operator',
        text: '授权资产（离线合成）：\n- portal.example.test\n- 10.0.0.0/24\n\n已知条件：只有只读账号，测试窗口在工作时间外。' },
      // The goal document has no saved-at field in the API: its revision is the
      // goal row's version, and the fixture mirrors that instead of inventing one.
      goal: { revision: 3, goal_id: 'g_evidence',
        text: '拿到至少一个可复现的控制点，并留下可复核的证据；拿不到就写清卡在哪一步。' },
      constraints: { revision: 5, updated_at: at, updated_by: 'operator',
        text: '约束（唯一硬线）：不要删除或修改真实数据——不改配置、不删文件、不锁账号、不改动业务数据。\n\n测试过程中产生的东西（上传的文件、新建的账号、写入的记录、临时对象等），能清理就在同一回合清理；清不掉的不用停，把「留了什么、在哪里、怎么清」写进事实或报告即可。' },
    } }
  }
  if (route && /^documents\/[^/]+\/history$/.test(route)) {
    const kind = route.split('/')[1]
    return { revisions: [
      { revision: 7, updated_at: at, updated_by: 'operator', text: 'current', diff: '@@ -3,3 +3,3 @@\n 已知条件：只有只读账号\n-测试窗口：不限\n+测试窗口：在工作时间外' },
      { revision: 6, updated_at: at, updated_by: 'operator', text: 'older', diff: '@@ -1,2 +1,2 @@\n-授权资产：待填\n+授权资产：portal.example.test' },
    ].map((row) => ({ ...row, revision: kind === 'goal' ? row.revision - 4 : row.revision })) }
  }  // Review rows for one fact. The 状态 page derives 「判定不通过」 vs 「没跑完」 from
  // whether a row exists, so the fixture carries both shapes: f_acc_2 was judged
  // (needs_evidence) and f_acc_3 has no row at all (an interrupted verifier run).
  if (route === 'reviews') {
    const fact = url.searchParams.get('fact') || ''
    if (fact === 'f_acc_2') {
      return { reviews: [{
        id: 'rv_fixture_no', fact_id: fact, verdict: 'needs_evidence', claim_version: 1,
        claim_hash: 'sha256:fixture-claim', verifier_run: 'r_verify_fixture',
        notes: '示例复核：重跑后仍无法复现，证据不足', created_at: at,
      }] };
    }
    return { reviews: [] };
  }
  // The report trace: the precheck answer, the report list, and the two files a
  // report delivers (findings.json is JSON, index.md is plain text).
  if (route === 'reports/precheck') return fixturePrecheck;
  if (route === 'reports') return { reports: fixtureReports };
  if (route && /^reports\/[^/]+\/file$/.test(route)) {
    const path = url.searchParams.get('path') || '';
    if (path === 'findings.json') return fixtureReportFindings;
    if (path === 'snapshot.json') return { facts: [
      { id: 'f_a', claim_version: 2, title: '报告快照中的导出记录观察' },
      { id: 'f_d', claim_version: 1, title: '报告快照中的账户角色观察' },
      { id: 'f_b', claim_version: 2, title: '不能替代旧断言的标题' },
    ] };
    if (path === 'index.md') return { __raw: '# 应用安全评估示例（离线合成）\n\n本报告用于控制台截图，不含真实项目、凭据或运行材料。\n' };
    return { __raw: '' };
  }
  // One direction's own facts (GET /api/intents/{id}); the detail page reads
  // status and evidence from this ledger query, not from the case snapshot.
  if (route && /^intents\/[^/]+$/.test(route)) {
    const id = decodeURIComponent(route.slice('intents/'.length))
    const intent = fixtureIntents.find((row) => row.id === id)
    assert.ok(intent, 'unknown intent fixture: ' + id)
    const facts = fixtureIntentFacts[id] ?? []
    return { intent, facts, facts_total: facts.length, facts_has_more: false }
  }
  switch (route) {
    case 'fleet': {
      const run = { ...fixtureRuns[0], title: fixtureIntents[0].title };
      const active = {
        id: project.id, name: project.name, scope: project.scope,
        decider: { enabled: true, rounds: 3, activity: { phase: 'model', since: recent, detail: '正在核对项目状态' } },
        intents: { total: 4, pending: 1, claimed: 0, running: 1, done: 1, failed: 0, parked: 0 },
        facts: { total: 6, with_evidence: 4, verified: 4 }, evidence: 4,
        goals: { total: 2, met: 1 }, runs: { total: 2, running: 1, done: 0, failed: 1, canceled: 0 },
        running: [{ ...fixtureIntents[0], created_at: recent, run_id: run.id }],
        open: [{ ...fixtureIntents[3], created_at: recent }], recent_runs: [run, fleetFailure], tokens: run.tokens,
      };
      const archive = { ...active, id: 'fixture-archive', name: '交接归档示例', decider: { enabled: true, paused: true, rounds: 2 },
        intents: { ...active.intents, pending: 0, running: 0 }, goals: { total: 1, met: 1 },
        running: [], open: [], recent_runs: [], tokens: 920 };
      return { generated_at: recent, projects: [active, archive],
        nodes: [{ id: 'local', running: 1, health: { online: true, checked_at: recent, latency_ms: 3 } }] };
    }
    case 'assets': return { hosts: [] };
    case 'intents': return { intents: fixtureIntents, total: fixtureIntents.length, has_more: false };
    case 'runs': return {
      runs: [
        ...fixtureRuns,
        ...(failureScenario ? fixtureFailedRuns : []),
        ...(selectedPages.includes('fleet') ? [fleetFailure] : []),
      ],
    };
    case 'coverage': return { cells: [], blind_spots: [], hosts: [], tested: 0, untested: 0 };
    case 'evidence': return { evidence: [], total: 0, total_bytes: 0 };
    case 'goals': return { goals: twoGoalsArg ? [
      { id: 'g_current', statement: '拿到至少一个可复现的控制点，并留下可复核的证据', met: false, created_at: at,
        start: '已有授权清单与只读账号', revision: 3 },
      { id: 'g_later', statement: '对已确认的候选漏洞给出最小复现', met: false, created_at: at,
        start: '从当前控制点继续', revision: 1 },
    ] : [
      // A met goal whose cited facts changed after the seal: the case the
      // inbox's 失效的验收回执 row links to (`?view=state&goal=g_access`).
      { id: 'g_access', statement: '核对边界外主机的访问是否受限', met: true, created_at: at,
        start: '已有授权清单与测试窗口', note: '示例：以只读方式确认了边界，未执行写操作',
        from: ['f_1', 'f_2'], completed_at: at,
        receipt_stale: true, receipt_changed: ['f_2'] },
      { id: 'g_evidence', statement: '每一条结论都有可复核证据', met: true, created_at: at },
    ] };
    case 'access': return { access: [] };
    case 'operator-requests': return { requests: pendingArg ? fixtureInboxPending.handoff : [] };
    case 'usage/breakdown': return {
      commander: { total: 3200, runs: 4 }, executor: { total: 5100, runs: 9 },
      executor_total: { total: 5100 }, judge: { jev: { total: 400 }, llm: { total: 120 } },
      combined: { total: 8300 }, all: { total: 8820 },
    };
    case 'operator-inbox': if (realCountsArg) return fixtureInboxReal;
    // The access page's `recent` shot is about closed requests whose two states
    // disagree; that list only exists in the pending fixture. Make the page
    // self-contained instead of silently rendering an empty history.
    if (selectedPages.includes('access-recent')) return fixtureInboxPending;
    return pendingArg ? fixtureInboxPending : {
      authorization: [], handoff: [], acceptance: [], warnings: [], total: 0,
      summary: {
        countable: true, total: 0,
        categories: ['authorization', 'handoff', 'acceptance', 'warning', 'guardrail']
          .map(kind => ({ kind, state: 'none', count: 0, items: [] })),
      },
    };
    case 'projects': return { projects: measureUI
      ? Array.from({ length: 300 }, (_, i) => ({ ...project, id: i ? 'sample-' + i : 'fixture', name: '离线示例 ' + i }))
      : [project, { ...project, id: 'fixture-archive', name: '交接归档示例',
      running: 0, intents: 8, facts: 16, evidence: 24,
      // One project pins reviews closed; the first one follows the instance default.
      reviews_disabled: true, reviews_disabled_effective: false }], max_runs: 3, round_timeout_seconds: 900,
      // `null` is the healthy answer (field present, nothing quarantined); a
      // missing field would be an older build and renders nothing.
      vuln_library_quarantine: quarantineArg ? {
        path: '/srv/example/data/vulns/vulns.json.corrupt-20261124-151805',
        reason: 'parse /srv/example/data/vulns/vulns.json: unexpected end of JSON input',
        quarantined_at: at,
      } : null };
    case 'settings': return { configured: true, model: 'example-model', api_key_set: true,
      provider:'openai', base_url:'https://gateway.example.test/v1', context_window:128000, path: '~/.cyber/cyber.yaml',
      // Instance default for reviews; per-project overrides are separate.
      reviews_disabled: false };
    case 'kb': return { entries: [{
      id: 'archive-citations', title: '归档引用检查', origin: 'instance',
      description: '检查报告中的引用是否对应已保存的记录。',
      detail: '按归档编号查阅文档，核对版本与更新时间。',
      // Enough tags to wrap into several rows on a phone: the narrow filter
      // folds them behind a summary instead of filling the first screen.
      tags: ['归档', '引用检查', '报告', '证据', '检索', '来源', '版本', '离线示例', '归档引用', '版本核对'],
      source: '离线示例', source_refs: [],
    }] };
    case 'kb/candidates': return { candidates: [] };
    case 'pocs': return { pocs: [], total: 0, matched: 0, severities: {} };
    case 'playbooks': return { playbooks: [], total: 0 };
    case 'decisions': return { decisions: [] };
    case 'workers': return { workers, count: workers.length };
    case 'peers': return { mode: 'open', peer_policy: { mode: 'open', allow: [] } };
    case 'participants': return { participants: [
      ...workers.map(w => ({ id: w.participant_id, title: w.title, intent_id: w.intent_id })),
      { id: 'pt_long', title: longTitle, intent_id: 'in_access' },
    ] };
    case 'vulns': {
      const entries = [
        {
          id: 'gv_01', project_id: 'fixture', project: '应用安全评估示例', source_id: 'f_v1',
          intent_id: 'in_access', intent: '验证管理端导出权限',
          title: '管理端订单导出接口越权读取任意租户明细',
          summary: '普通只读会话修改 tenant_id 参数后直接返回相邻租户 CSV，响应含完整订单记录。',
          severity: 'critical', proof: 'dynamic', declared_confidence: 'observed',
          label: 'confirmed', labeled_at: at,
          evidence: ['export-idor-resp.http', 'export-diff.txt'],
          created_at: '2026-11-16T09:28:00+08:00', updated_at: at,
        },
        {
          id: 'gv_02', project_id: 'fixture', project: '应用安全评估示例', source_id: 'f_v2',
          intent_id: 'in_gateway', intent: '核对网关路由与鉴权',
          title: '网关内部诊断端点 /internal/metrics 绕过前置鉴权',
          summary: '携带双重斜杠路径规范化后直达上游管理端口，暴露内部服务清单与指标。',
          severity: 'high', proof: 'dynamic', declared_confidence: 'observed',
          label: 'in_progress', labeled_at: at,
          evidence: ['gateway-bypass.http'],
          created_at: '2026-11-16T09:20:00+08:00', updated_at: at,
        },
        {
          id: 'gv_03', project_id: 'fixture', project: '应用安全评估示例', source_id: 'f_v3',
          intent_id: 'in_access', intent: '核对账户访问边界',
          title: '密码重置令牌未与当前账户绑定且缺少频控',
          summary: '提交有效签名令牌并替换 uid 字段可覆盖示例测试账号密码，原件已记录完整往返。',
          severity: 'high', proof: 'dynamic', declared_confidence: 'observed',
          label: 'pending',
          evidence: ['reset-token-replay.http'],
          created_at: '2026-11-16T09:12:00+08:00', updated_at: at,
        },
        {
          id: 'gv_04', project_id: 'fixture-archive', project: '交接归档示例', source_id: 'f_v4',
          intent_id: 'in_entry', intent: '确认示例环境入口',
          title: '对象存储预签名下载链接支持目录穿越读取同桶配置',
          summary: '回调参数未过滤相对路径片段，已复现读取示例桶内非公开索引文件。',
          severity: 'medium', proof: 'dynamic', declared_confidence: 'observed',
          label: 'fixed', labeled_at: at,
          evidence: ['presign-traversal.http'],
          created_at: '2026-11-16T08:45:00+08:00', updated_at: at,
        },
        {
          id: 'gv_05', project_id: 'fixture-archive', project: '交接归档示例', source_id: 'f_v5',
          intent_id: 'in_entry', intent: '确认示例环境入口',
          title: '错误页调试头回显上游网关构建版本号',
          summary: '非 200 响应携带 X-Debug-Build 标头，便于辅助指纹识别。',
          severity: 'low', proof: 'dynamic', declared_confidence: 'observed',
          label: 'risk_accepted', labeled_at: at,
          evidence: ['debug-header.http'],
          created_at: '2026-11-16T08:15:00+08:00', updated_at: at,
        },
      ];
      const by_label = { pending: 1, in_progress: 1, confirmed: 1, resolved: 0, fixed: 1, false_positive: 0, ignored: 0, duplicate: 0, risk_accepted: 1 };
      const by_severity = { critical: 1, high: 2, medium: 1, low: 1, none: 0 };
      return { vulns: entries, total: entries.length, matched: entries.length, by_label, by_severity, page: 1, page_size: 200 };
    }
    case 'graph': return selectedPages.includes('graph-showcase') ? fixtureShowcaseGraph : (hubArg ? fixtureHubGraph : fixtureGraph);
    case 'tools': return {
      leaderboard: fixtureToolRanks, runs_scanned: 42, arsenal: fixtureArsenal,
      arsenal_dirs: ['C:/example/arsenal', 'C:/Users/example/.arsenal'],
      tool_roots: fixtureToolRoots,
      tool_roots_note: '根目录由实例自身的数据目录规则解析；目录存在不代表已进入当前宿主环境。',
    };
    case 'tools/runtime': return fixtureRuntimeTools;
    case 'changes': return { changes: [], has_more: false, next_cursor: '', high_watermark: { epoch: 'e_fixture', seq: 0 }, pending: 0 };
    case 'instructions': return { instructions: [], has_more: false, next_cursor: '' };
    case 'ioa/stream': return { __raw: 'event: snapshot\ndata: ' + JSON.stringify(fixtureConversation) + '\n\n' };
    case 'ioa/events': return url.pathname.startsWith('/p/') ? fixtureConversation : { records: [], sessions: {} };
    case 'nodes': return { nodes: [], default: 'local' };
    case 'runtime-settings': return { auxiliary_concurrency: 1 };
    case 'board': {
      const board = { generated_at: at, case: 'fixture', project_paused: true,
      intents: { total: 4, running: 1, waiting: 1, done: 1, pending: 1, held: 0, failed: 0, parked: 0 },
      facts: { total: 6, verified: 4, by_kind: {}, by_origin: {}, with_evidence: 5, reviewable_unverified: 1, notes: 1 }, evidence: 4,
      runs: { total: 4, running: 1, done: 3, failed: 0, canceled: 1 }, goals: { total: 2, met: 1, open: [] },
      decider: { enabled: true, paused: true, paused_reason: '操作员暂停', rounds: 3, tokens_total: 3200,
        model: 'example-model', context_percent: 42, handoff_missing: 1 },
      playbooks: { confirmed: 2, candidates: 1, retired: 0, archived: 0 }, redispatch: { total: 1 },
      // The operator action contract (internal/api/project_actions.go). Manual
      // pause: 继续 is available, so the banner must not claim 已收口.
      project_actions: {
        state: { paused: true, kind: 'manual_pause', reason: '操作员暂停' },
        facts: { has_ledger: true, goals_total: 2, goals_met: 1, goals_open: 1, goals_active: 2,
          pending_directions: 1, unread_messages: 0 },
        actions: [
          { id: 'pause', enabled: false, reason_code: 'already_paused', reason: '项目已暂停' },
          { id: 'resume', enabled: true, reason_code: 'paused_manual', reason: '人工暂停：继续会重新派发待办意图' },
          { id: 'append_goal', enabled: true, reason_code: 'ok', reason: '追加一个新目标并继续（不改动已达成目标的完成收据）' },
        ],
        notes: [],
      },
      open_intents: [], running_intents: [],
      waiting_intents: [{ id: 'in_evidence', title: '整理本轮原始证据', status: 'waiting' }],
      recent_facts: [
        { id: 'f_1', title: '示例入口可访问', kind: 'observation', status: 'verified', evidence: 2, origin: 'executor' },
        { id: 'f_2', title: '示例账户缺少边界校验', kind: 'observation', status: 'unverified', evidence: 1, origin: 'executor' },
        { id: 'f_3', title: '示例响应带审计头', kind: 'observation', status: 'unverified', evidence: 0, origin: 'executor' },
      ],
      frontier: [
        // The board appends the reason to a blocked premise id (`blocked_on` in
        // internal/board/board.go), and the detail has to split id from reason.
        { id: 'in_review', title: '复核访问控制结论', ready: false, blocked_on: ['f_premise（已撤回）'],
          premise_changed: ['f_acc_1'], last_declared: 0 },
        { id: 's_1', title: '复核边界外主机访问', ready: true, last_declared: 1 },
        { id: 's_2', title: '补齐证据目录', ready: false, blocked_on: ['f_2'], last_declared: 0 },
      ],
      handoff_warnings: [] };
      if (failureScenario) board.runs = { ...board.runs, total: fixtureRuns.length + fixtureFailedRuns.length, failed: fixtureFailedRuns.length };
      if (realCountsArg) {
        board.runs = { ...board.runs, total: 341, failed: 9, running: 0 };
        board.intents = { ...board.intents, total: 57, pending: 7, held: 1, parked: 6, running: 0, waiting: 0 };
        board.goals = { ...board.goals, total: 2, met: 1 };
        board.decider = { ...board.decider, paused_reason: '控制面重启后自动恢复未完成：确认现场后继续' };
        board.project_actions = { ...board.project_actions,
          state: { ...board.project_actions.state, reason: '控制面重启后自动恢复未完成：确认现场后继续' },
          facts: { ...board.project_actions.facts, goals_total: 2, goals_met: 1, pending_directions: 7 } };
      }
      if (pauseArg) {
        // The structured cause the new codes carry. The reason sentence is the
        // one the control plane returns, so the console renders the same text a
        // live instance would: a restart-forced pause, or a pause whose cause
        // the manifest does not record. Nothing is inferred from prose.
        const reason = PAUSE_COPY[pauseArg];
        board.decider = { ...board.decider, paused: true, paused_reason: reason };
        board.project_actions = { ...board.project_actions,
          state: { paused: true, kind: pauseArg, reason },
          actions: board.project_actions.actions.map(action => action.id === 'resume'
            // nothing_to_continue is what makes 追加目标并继续 reachable: the
            // engagement is parked with nothing left to resume on its own.
            ? { ...action, enabled: true, reason_code: appendGoalArg ? 'nothing_to_continue' : action.reason_code }
            : action) };
      }
      return board
    }
    default: return { runs: [], nodes: [], projects: [], configured: true, model_configured: true };
  }
}

(async () => {
  let ws;
  const errors = [];
  try {
    const portFile = path.join(profileDir, 'DevToolsActivePort');
    let port = 0;
    for (let i = 0; i < 100 && !port; i++) {
      try {
        port = Number(fs.readFileSync(portFile, 'utf8').split('\n')[0]);
      } catch (error) {
        if (error.code !== 'ENOENT' && error.code !== 'EBUSY') throw error;
      }
      if (!port) await pause(100);
    }
    assert.ok(port > 0, 'Chrome did not publish its DevTools port');
    const pages = await (await fetch('http://127.0.0.1:' + port + '/json/list')).json();
    ws = new WebSocket(pages.find(p => p.type === 'page').webSocketDebuggerUrl);
    await new Promise((resolve, reject) => { ws.addEventListener('open', resolve, { once: true }); ws.addEventListener('error', reject, { once: true }); });
    let seq = 0;
    const pending = new Map();
    const call = (method, params = {}) => new Promise((resolve, reject) => {
      const id = ++seq;
      const timer = setTimeout(() => { pending.delete(id); reject(Error('CDP timeout: ' + method)); }, 10000);
      pending.set(id, { resolve(value) { clearTimeout(timer); resolve(value); }, reject(error) { clearTimeout(timer); reject(error); } });
      ws.send(JSON.stringify({ id, method, params }));
    });
    const exportRequests = [];
    let incompleteEvidence = false;
    let contextReads = 0;
    let holdIntentFacts = false;
    let intercepted = 0;
    let showEvidence = false;
    let startupRoute;
    const failedReads = new Set();
    ws.addEventListener('message', async event => {
      const msg = JSON.parse(event.data);
      if (msg.id) { const p = pending.get(msg.id); if (p) { pending.delete(msg.id); msg.error ? p.reject(Error(JSON.stringify(msg.error))) : p.resolve(msg.result); } return; }
      if (msg.method === 'Runtime.exceptionThrown') errors.push(msg.params.exceptionDetails.exception?.description || msg.params.exceptionDetails.text);
      if (msg.method !== 'Fetch.requestPaused') return;
      const { requestId, request } = msg.params;
      const url = new URL(request.url);
      intercepted++;
      try {
        if (startupRoute && (url.pathname.startsWith(startupRoute.chunk) || url.pathname === startupRoute.api)) {
          await pause(startupDelayMs);
        }
        let body, type = 'application/json', responseCode = 200;
        if (url.pathname.startsWith('/static/')) {
          const file = path.resolve(web, url.pathname.slice('/static/'.length));
          assert.ok(file.startsWith(web + path.sep));
          body = fs.readFileSync(file);
          type = assetTypes[path.extname(file)] ?? 'application/octet-stream';
        } else if (url.pathname.includes('/api/')) {
          if (exportGraphArg && url.pathname.endsWith('/api/graph/export')) {
            exportRequests.push({ method: request.method, search: url.search });
            const fail = exportRequests.length === 1;
            const payload = fail ? { error: '示例快照暂不可读' } : {
              schema_version: 1, project_id: 'fixture', snapshot_version: fixtureGraph.snapshot_version,
              facts: fixtureGraph.facts, intents: fixtureGraph.intents, edges: fixtureGraph.edges,
            };
            await call('Fetch.fulfillRequest', { requestId, responseCode: fail ? 503 : 200,
              responseHeaders: [
                { name: 'Content-Type', value: 'application/json' },
                ...(!fail ? [{ name: 'Content-Disposition', value: 'attachment; filename=saker-fixture-graph-v1.json' }] : []),
              ],
              body: Buffer.from(JSON.stringify(payload)).toString('base64') });
            return;
          }
          // One write is answered synthetically, and only when --append-goal is
          // set: the dialog's outcome line is rendered from the server's answer,
          // so there is no other honest way to capture it. Every other route
          // still refuses non-GET.
          if (appendGoalArg && url.pathname.endsWith('/api/project/append-goal')) {
            assert.equal(request.method, 'POST', 'append-goal capture needs a POST');
            body = Buffer.from(JSON.stringify({
              goal: { id: 'g_fixture_append', statement: '离线示例：在示例环境复现一次只读越权并留下原始响应',
                start: '上一目标已完成：示例门户与一个测试账号已确认', met: false, revision: 1,
                created_at: at, updated_at: at },
              created: true, resumed: appendResumedArg, resumed_from: appendResumedArg ? appendGoalArg : '',
              decider_woken: appendResumedArg, decider_paused: !appendResumedArg,
              paused_before: true, pause_kind_before: appendGoalArg,
              paused_after: !appendResumedArg, pause_kind_after: appendResumedArg ? 'running' : appendGoalArg,
              pause_reason: PAUSE_COPY[appendGoalArg], retryable: false,
              note: appendResumedArg
                // Quoted from internal/api/goal_continue.go (restart resume note) so
                // the capture shows the sentence the server really returns.
                ? '项目此前因控制面重启而暂停、自动恢复未完成，已按本次显式操作追加目标并恢复派发；旧目标的完成收据保持不变。'
                : '项目仍处于暂停：本次没有改动暂停状态，旧目标的完成收据保持不变。',
            }));
            await call('Fetch.fulfillRequest', { requestId, responseCode: 200,
              responseHeaders: [{ name: 'Content-Type', value: 'application/json' }], body: body.toString('base64') });
            return;
          }
          assert.equal(request.method, 'GET', 'gallery may only read fixture APIs');
          if (url.pathname.endsWith('/api/runs/r_access/context')) contextReads++;
          if (holdIntentFacts && url.pathname.endsWith('/api/intents/in_evidence')) await pause(600);
          // A 200 without the evidence array used to crash the whole console.
          const partial = incompleteEvidence && url.pathname.endsWith('/api/evidence');
          if (partial) incompleteEvidence = false;
          let payload = partial ? { total: 0, total_bytes: 0 } : api(url);
          if (showEvidence && url.pathname.endsWith('/api/evidence')) {
            payload = { evidence: [fixtureEvidence], total: 1, total_bytes: fixtureEvidence.size };
          }
          if (failedReads.has(url.pathname)) {
            responseCode = 503;
            payload = { error: '离线示例读取中断' };
          }
          if (payload && typeof payload.__raw === 'string') {
            body = Buffer.from(payload.__raw);
            type = url.pathname.endsWith('/ioa/stream') ? 'text/event-stream' : 'text/plain; charset=utf-8';
          } else {
            body = Buffer.from(JSON.stringify(payload));
          }
        } else { body = fs.readFileSync(path.join(web, 'index.html')); type = 'text/html'; }
        await call('Fetch.fulfillRequest', { requestId, responseCode,
          responseHeaders: [{ name: 'Content-Type', value: type }], body: body.toString('base64') });
      } catch (error) {
        errors.push(error.message);
        await call('Fetch.failRequest', { requestId, errorReason: 'Failed' });
      } finally {
        intercepted--;
      }
    });
    await call('Page.enable'); await call('Runtime.enable');
    await call('Fetch.enable', { patterns: [{ urlPattern: '*' }] });
    await call('Emulation.setDeviceMetricsOverride', { width: 1440, height: 1000, deviceScaleFactor: 1, mobile: false });
    const evaluate = async expression => {
      const r = await call('Runtime.evaluate', { expression, returnByValue: true, awaitPromise: true });
      if (r.exceptionDetails) throw Error(r.exceptionDetails.exception?.description || r.exceptionDetails.text);
      return r.result.value;
    };
    async function checkDisclosure(label, container, breakpoint) {
      const get = `(() => {
        const button = [...document.querySelectorAll('button[aria-controls][aria-expanded]')]
          .find(node => node.textContent.trim().startsWith(${JSON.stringify(label)}));
        const body = button && document.getElementById(button.getAttribute('aria-controls'));
        const area = document.querySelector(${JSON.stringify(container)});
        return {button, body, area};
      })()`;
      const current = () => evaluate(`(() => {
        const {button, body, area} = ${get};
        return {
          shown: Boolean(button?.getClientRects().length),
          expanded: button?.getAttribute('aria-expanded'),
          content: Boolean(body?.getClientRects().length),
          narrow: area?.clientWidth < ${breakpoint},
        };
      })()`);
      const initial = await current();
      assert.deepEqual(initial, {shown: initial.narrow, expanded: 'false', content: !initial.narrow, narrow: initial.narrow}, label);
      if (!initial.narrow) return;
      await evaluate(`${get}.button.click()`);
      assert.deepEqual(await current(), {shown: true, expanded: 'true', content: true, narrow: true}, label + ' opens');
      await evaluate(`${get}.button.click()`);
      assert.deepEqual(await current(), initial, label + ' closes');
    }
    async function waitFor(expression, message, attempts = 100) {
      for (let i = 0; i < attempts; i++) {
        if (await evaluate(expression)) return;
        await pause(50);
      }
      assert.fail(message);
    }
    if (argv.includes('--orbit')) await call('Page.addScriptToEvaluateOnNewDocument', {
      source: "localStorage.setItem('saker.graph.layout', 'orbit')",
    });
    if (measureUI) await call('Page.addScriptToEvaluateOnNewDocument', {
      source: "localStorage.setItem('saker.graph.view', 'fact')",
    });
    const captured = [];
    const startup = {};
    for (const id of selectedPages) {
      const page = PAGES[id];
      startupRoute = measureStartup ? startupRoutes[id] : undefined;
      incompleteEvidence = id === 'evidence-error';
      showEvidence = id === 'evidence' || id === 'evidence-preview';
      let fullCanvas = '';
      const width = viewportArg ? viewportWidth : 1440;
      const height = viewportArg ? viewportHeight : page.height;
      await call('Emulation.setDeviceMetricsOverride', { width, height, deviceScaleFactor: 1, mobile: false });
      if (startupRoute) {
        await call('Network.enable');
        await call('Network.setCacheDisabled', { cacheDisabled: true });
      }
      await call('Page.navigate', { url: 'http://saker.test' + page.route });
      if (startupRoute) {
        const selector = JSON.stringify(startupRoute.ready);
        // Wait for both requests as well as a real UI node. A loaded shell
        // alone used to hide the fact that data started one download later.
        const resources = `(() => {
          const entries = performance.getEntriesByType('resource');
          const chunk = entries.find(entry => new URL(entry.name).pathname.startsWith(${JSON.stringify(startupRoute.chunk)}));
          const data = entries.find(entry => new URL(entry.name).pathname === ${JSON.stringify(startupRoute.api)});
          if (!chunk || !data || !document.querySelector(${selector})) return null;
          return {
            chunkEndMs: Math.round(chunk.responseEnd),
            dataStartMs: Math.round(data.startTime),
            dataEndMs: Math.round(data.responseEnd),
            viewReadyByMs: Math.round(performance.now()),
            overlaps: data.startTime < chunk.responseEnd,
          };
        })()`;
        await waitFor(resources, page.route + ' startup resources did not complete');
        startup[id] = await evaluate(resources);
        if (assertStartup) assert.ok(startup[id].overlaps, page.route + ' must start reading data before its chunk completes');
      }
      let ready = false;
      for (let i = 0; i < 100 && !ready; i++) {
        ready = await evaluate('document.body.innerText.includes(' + JSON.stringify(page.expected) + ')');
        if (!ready) await pause(75);
      }
      assert.ok(ready, page.route + ' did not render');
      await pause(250);
      if (id === 'evidence' || id === 'evidence-preview') {
        // The old desktop-width list placed provenance and download beyond the
        // phone viewport, and the run id from the API had no link.
        assert.ok(await evaluate(`(() => {
          const list = document.querySelector('.saker-evidence-list');
          const row = list.querySelector('li');
          const run = row.querySelector('a[href="?view=runs&run=r_access"]');
          const fact = row.querySelector('a[href="?view=graph&fact=f_a"]');
          const download = row.querySelector('a[download]');
          const bounds = list.getBoundingClientRect();
          return list.scrollWidth <= list.clientWidth && [run, fact, download].every(node => {
            const box = node?.getBoundingClientRect();
            return box && box.width > 0 && box.left >= bounds.left && box.right <= bounds.right;
          });
        })()`), 'evidence provenance and download fit inside the list');
        if (id === 'evidence') {
          await evaluate(`(() => {
            const summary = [...document.querySelectorAll('summary')].find(node => node.textContent.includes('按来源与引用筛选'));
            summary.click();
            const form = summary.parentElement.querySelector('form');
            form.elements.run.value = 'r_access';
            form.requestSubmit();
          })()`);
          await waitFor(`!!performance.getEntriesByType('resource').find(entry => {
            const url = new URL(entry.name);
            return url.pathname.endsWith('/api/evidence') && url.searchParams.get('run') === 'r_access';
          })`, 'the run filter is passed to the evidence endpoint');
          await evaluate(`[...document.querySelectorAll('form button[type="reset"]')].find(button => button.textContent === '清空').click()`);
          await waitFor(`!document.querySelector('form button[type="reset"]')`, 'clear resets the active evidence filters');
          await evaluate(`[...document.querySelectorAll('summary')].find(node => node.textContent.includes('按来源与引用筛选')).click()`);
          await waitFor(`!!document.querySelector('.saker-evidence-list li')`, 'the unfiltered list returns');
        }
      }
      if (id === 'evidence-preview') {
        await evaluate(`document.querySelector('button[title="预览 audit-summary.txt"]').click()`);
        await waitFor(`document.querySelector('[role="dialog"] pre')?.textContent.includes('离线示例：证据正文可读')`, 'evidence can still be read in the shared preview');
        assert.ok(await evaluate(`(() => {
          const dialog = document.querySelector('[role="dialog"]');
          const body = dialog.querySelector('pre');
          const source = dialog.querySelector('[aria-label="证据来源"]');
          return !!dialog.querySelector('a[download="audit-summary.txt"]')
            && !!(body.compareDocumentPosition(source) & Node.DOCUMENT_POSITION_FOLLOWING)
            && source.textContent.includes('evidence/preserved-123.txt');
        })()`), 'the file remains downloadable and metadata follows the preview body');
      }
      if (id === 'graph-relations' && width >= 1024 && !hubArg) {
        await waitFor(`document.querySelector('[data-testid="graph-node-relations"]')?.innerText.includes('下游结果')
          && document.querySelector('[data-testid="graph-node-relations"]').innerText.includes('上游前提')`, 'the selected intent shows both sides of its relation');
        await waitFor(`document.body.innerText.includes(${JSON.stringify(graphIntentDescription)})`, 'the intent description remains visible alongside its relations');
      }
      if (id === 'fleet') {
        await waitFor(`document.querySelector('[aria-label="时间窗内的失败运行"]')?.innerText.includes('离线示例：报告生成中断')`, 'recent failures appear alongside the timeline');
        assert.ok(await evaluate(`document.querySelector('[data-testid="fleet-timeline-panel"]').getBoundingClientRect().top
          < document.querySelector('#fleet-project-activity').getBoundingClientRect().top`), 'the timeline precedes the project cards');
        if (width < 640 && (!measureStartup || assertStartup)) {
          // The old table clipped status, recent activity and totals beyond
          // the viewport. Check actual layout, including the last field.
          assert.ok(await evaluate(`(() => {
            const row = document.querySelector('[aria-labelledby="fleet-projects-caption"] tbody tr');
            const region = row.closest('[role="region"]');
            return getComputedStyle(row).display === 'grid'
              && region.scrollWidth === region.clientWidth
              && row.lastElementChild.getBoundingClientRect().right <= region.getBoundingClientRect().right;
          })()`), 'narrow project activity retains every field without horizontal scrolling');
        }
      }
      if (id === 'projects') {
        // Typography utilities must keep the real button foreground through
        // class merging. Token checks alone cannot catch an inherited color.
        assert.ok(await evaluate(`(() => {
          const button = [...document.querySelectorAll('main header button')].find(node => node.textContent.includes('新建项目'));
          if (!button) return false;
          const sample = document.createElement('span');
          sample.style.color = 'var(--primary-foreground)';
          button.append(sample);
          const matches = getComputedStyle(button).color === getComputedStyle(sample).color;
          sample.remove();
          return matches;
        })()`), 'the create-project button uses the theme foreground');
        await waitFor(`(() => {
          const card = document.querySelector('[aria-label="项目列表"] li');
          return card?.innerText.includes('指挥官轮次时限 10m') && card.innerText.includes('证据完整性');
        })()`, 'project cards present the description and the configured round timeout');
      }
      if (id === 'docs') {
        await waitFor(`!!document.querySelector('nav[aria-label="文档目录"]')`, 'document navigation is available after the documents load');
        await evaluate(`[...document.querySelectorAll('nav[aria-label="文档目录"] button')].find(button => button.textContent === '内置约束').click()`);
        assert.equal(await evaluate('document.activeElement?.id'), 'document-constraints', 'the directory moves focus to the selected document');
        await evaluate(`document.querySelector('[data-testid="page-scroll"]').scrollTop = 0`);
      }
      if (id === 'run-failures') {
        const boardPill = '[data-testid="overview-status"] [data-testid="freshness-pill"]';
        const inboxPill = '[data-testid="overview-pending"] [data-testid="freshness-pill"]';
        const eventPill = 'main [data-testid="freshness-pill"]';
        const pill = selector => `document.querySelector(${JSON.stringify(selector)})`;
        const live = selector => `${pill(selector)}?.dataset.tone === 'live'`;
        const lost = selector => `${pill(selector)}?.dataset.tone === 'lost' && ${pill(selector)}.innerText.includes('上次成功')`;
        const click = label => evaluate(`[...document.querySelectorAll('main button')].find(el => el.textContent.trim() === ${JSON.stringify(label)}).click()`);
        await waitFor(`${live(boardPill)} && ${live(inboxPill)}`, 'the overview reads both sources');
        failedReads.add('/p/fixture/api/board');
        failedReads.add('/p/fixture/api/operator-inbox');
        await waitFor(`${lost(boardPill)} && ${lost(inboxPill)}`, 'each failed poll shows its own last successful time', 180);
        assert.ok(await evaluate(`document.querySelector('[data-testid="overview-failed-runs"]').textContent.includes('2')
          && document.querySelector('[data-testid="overview-pending"]').innerText.includes('显示上次读到的结果')`),
          'the overview retains its cached counts and inbox');
        failedReads.clear();
        await click('重试指标');
        await click('重试待办');
        await waitFor(`${live(boardPill)} && ${live(inboxPill)}`, 'the overview retries both sources successfully');

        // The newest failure shares a group with a newer live run. A saved
        // search on the normal run list must also leave this shortcut usable.
        await evaluate(`(() => {
          const key = 'saker.viewMemory.v1';
          const memory = JSON.parse(sessionStorage.getItem(key) || '{}');
          memory['draft:/p/fixture/'] = { ...memory['draft:/p/fixture/'], 'runs.search': '旧筛选无匹配结果' };
          sessionStorage.setItem(key, JSON.stringify(memory));
          document.querySelector('[data-testid="overview-failed-runs"]').click();
        })()`);
        await waitFor(`new URLSearchParams(location.search).get('run_status') === 'failed'
          && document.querySelector('[data-testid="run-failure-summary"]')?.innerText.includes('示例运行未收到最终回执')
          && document.querySelector('main button[aria-pressed="true"]')?.textContent.includes('仅失败')`,
          'the shortcut selects the latest failed attempt instead of its newer live retry');
        await waitFor(`document.querySelector('[data-testid="run-failure-summary"]')?.innerText.includes('示例日志异常') && ${live(eventPill)}`, 'the related event loads with the journal timestamp');
        await evaluate(`document.querySelector('[data-testid="run-failure-summary"] button').click()`);
        await waitFor(`!!document.querySelector('[data-event-index="1"]') && document.body.innerText.includes('已定位异常事件 #2')`, 'opening an exception reveals the journal row');

        failedReads.add('/p/fixture/api/runs/r_failed_new/events');
        await waitFor(lost(eventPill), 'the journal shows when it last loaded successfully');
        assert.ok(await evaluate(`document.body.innerText.includes('日志更新失败，显示上次读到的记录') && !!document.querySelector('[data-event-index="1"]')`),
          'the selected journal stays visible after a failed update');
        failedReads.clear();
        await click('重试日志');
        await waitFor(live(eventPill), 'journal recovery updates the badge');
      }
      if (id === 'report-open') {
        await waitFor(`document.querySelector('a[href="?view=graph&fact=f_a"]')?.innerText.includes('报告快照中的导出记录观察')`,
          'the citation displays the title of the matching assertion');
        assert.ok(await evaluate(`!document.body.innerText.includes('不能替代旧断言的标题')
          && [...document.querySelectorAll('a')].some(a => a.innerText.trim() === 'export-log.txt' && a.href.includes('e_abcdefg-export-log.txt'))`),
          'the report keeps a version-mismatched title out and shows the original filename');
      }
      if (id === 'evidence') {
        assert.ok(await evaluate(`(() => {
          const row = document.querySelector('[aria-label="证据文件"] li');
          return row.querySelector('button').querySelector('span span').textContent === 'audit-summary.txt'
            && row.textContent.includes('captures/audit-summary.txt')
            && row.querySelector('a[download="audit-summary.txt"]')?.href.includes('/api/evidence/e_abcdefg?download=1');
        })()`), 'the filename is the preview label and source location does not replace the ledger download address');
      }
      // Optional interaction before the shot (open a report preview / a details
      // block). Asserted, so a renamed control fails the run instead of quietly
      // capturing the collapsed page.
      if (clickArg) {
        const clicked = await evaluate(`(() => {
          const el = document.querySelector(${JSON.stringify(clickArg)});
          if (!el) return false;
          el.click();
          return true;
        })()`);
        assert.ok(clicked, 'click target not found: ' + clickArg);
        await pause(300);
      }
      // Optional interaction: append a goal and capture the server's answer.
      // Asserted at every step, so a renamed control fails the run instead of
      // capturing a dialog that never opened or never submitted.
      if (appendGoalArg && id === 'graph-map') {
        const more = await evaluate(`(() => {
          const b = document.querySelector('button[aria-label="更多项目操作"]');
          if (!b) return false;
          b.click();
          return true;
        })()`);
        assert.ok(more, '更多项目操作 not found');
        await pause(300);
        const opened = await evaluate(`(() => {
          const b = [...document.querySelectorAll('button')]
            .find(x => (x.textContent || '').includes('追加目标并继续') && !x.closest('[data-testid="append-goal-dialog"]'));
          if (!b) return false;
          b.click();
          return true;
        })()`);
        assert.ok(opened, 'append-goal entry not found (project must be parked with nothing to continue)');
        await pause(400);
        const filled = await evaluate(`(() => {
          const dialog = document.querySelector('[data-testid="append-goal-dialog"]');
          const areas = dialog ? dialog.querySelectorAll('textarea') : [];
          if (!areas.length) return false;
          const el = areas[areas.length - 1];
          const set = Object.getOwnPropertyDescriptor(HTMLTextAreaElement.prototype, 'value').set;
          set.call(el, '离线示例：复读一次只读越权并留下原始响应与时间');
          el.dispatchEvent(new Event('input', { bubbles: true }));
          return true;
        })()`);
        assert.ok(filled, 'append-goal statement field not found');
        await pause(200);
        const submitted = await evaluate(`(() => {
          const dialog = document.querySelector('[data-testid="append-goal-dialog"]');
          const b = dialog && [...dialog.querySelectorAll('button')].find(x => (x.textContent || '').trim() === '追加目标并继续');
          if (!b) return false;
          b.click();
          return true;
        })()`);
        assert.ok(submitted, 'append-goal submit not found');
        let outcome = false;
        for (let i = 0; i < 60 && !outcome; i++) {
          outcome = await evaluate(`Boolean(document.querySelector('[data-testid="append-goal-success"]'))`);
          if (!outcome) await pause(100);
        }
        assert.ok(outcome, 'append-goal outcome did not render');
        await pause(250);
        const lineNeedle = appendResumedArg ? '已恢复派发' : '项目仍在暂停';
        const line = await evaluate(`(() => {
          const row = document.querySelector('[data-testid="append-goal-success"]');
          const span = row && [...row.querySelectorAll('span')].find(s => (s.textContent || '').includes(${JSON.stringify(lineNeedle)}));
          const r = span && span.getBoundingClientRect();
          return { text: span ? span.textContent.trim() : null, w: r ? Math.round(r.width) : null,
            h: r ? Math.round(r.height) : null, scrollW: span ? span.scrollWidth : null,
            clientW: span ? span.clientWidth : null };
        })()`);
        console.log('APPEND ' + JSON.stringify(line));
        assert.ok(line.text && line.text.includes(PAUSE_LABEL[appendGoalArg]),
          'outcome line does not name the pause kind: ' + line.text);
      }
      // Debugging aid: print one element's text after render (no screenshot).
      if (probeArg) {
        const text = await evaluate(`document.querySelector(${JSON.stringify(probeArg)})?.innerText ?? ''`);
        console.log('PROBE ' + JSON.stringify(text));
      }
      if (probeJS) console.log('EVAL ' + JSON.stringify(await evaluate(probeJS)));
      if (viewsArg) {
        await evaluate(`document.querySelector('[aria-label="视图"]')?.click()`);
        await pause(200);
      }
      if (id === 'messages') {
        await checkDisclosure('参与者', 'main > .\\@container', 768);
        assert.ok(await evaluate(`document.querySelector('[aria-label="对话记录"]').clientHeight >= 144`), 'conversation has a readable log');
      }
      if (id === 'runs') {
        await checkDisclosure('运行列表', 'main > .\\@container', 768);
        assert.ok(await evaluate(`(() => {
          const viewport = document.querySelector('.saker-run-stream [data-radix-scroll-area-viewport]');
          return viewport && viewport.clientWidth > 0 && viewport.scrollWidth <= viewport.clientWidth;
        })()`), 'run events fit their scroll pane');
        // Event prose used to follow an inline strip of raw metadata at the same weight.
        assert.ok(await evaluate(`(() => {
          const row = document.querySelector('[aria-label="运行事件组"] article button');
          const summary = row.querySelector('.line-clamp-2');
          const rawKind = row.querySelector('.font-mono');
          return summary.getBoundingClientRect().top < rawKind.getBoundingClientRect().top
            && parseFloat(getComputedStyle(summary).fontSize) > parseFloat(getComputedStyle(rawKind).fontSize);
        })()`), 'event summary precedes and outweighs the raw event kind');
      }
      if (id === 'state') await checkDisclosure('意图列表', 'main > .\\@container', 768);
      if (id === 'overview') {
        // Three metrics in two columns left a blank tile and pushed down the inbox.
        assert.equal(await evaluate(`getComputedStyle(document.querySelector('[aria-label="关键指标"] .saker-metric-grid')).gridTemplateColumns.split(' ').length`), 3);
      }
      if (id === 'graph-map') {
        assert.ok(await evaluate(`(() => {
          const search = document.querySelector('.saker-graph-filter').getBoundingClientRect();
          const tools = document.querySelector('.saker-graph-toolbar').getBoundingClientRect();
          return search.right <= tools.left || search.top >= tools.bottom;
        })()`), 'graph search and view controls do not overlap');
        if (width < 704) {
          // Collapsing the two bottom overlays gives the small map back its height.
          assert.deepEqual(await evaluate(`(() => {
            const menu = document.querySelector('button[aria-label="更多图谱操作"]');
            const toggle = document.querySelector('.saker-graph-minimap button');
            const commander = document.querySelector('[title="展开指挥官状态"]');
            return [menu.getClientRects().length, toggle.getAttribute('aria-expanded'), commander?.getAttribute('aria-expanded'), !!document.querySelector('[data-testid="graph-minimap"]')];
          })()`), [1, 'false', 'false', false]);
          await evaluate(`document.querySelector('.saker-graph-minimap button').click()`);
          assert.ok(await evaluate(`Boolean(document.querySelector('[data-testid="graph-minimap"]'))`), 'minimap can still be opened');
          await evaluate(`document.querySelector('.saker-graph-minimap button[aria-expanded]').click()`);
          assert.ok(await evaluate(`!document.querySelector('[data-testid="graph-minimap"]')`), 'minimap can be closed again');
          await evaluate(`document.querySelector('[aria-label="更多图谱操作"]').dispatchEvent(new KeyboardEvent('keydown', {key: 'Enter', bubbles: true}))`);
          assert.deepEqual(await evaluate(`Array.from(document.querySelectorAll('[role="menuitem"]'), item => item.textContent.trim())`), ['导出全图', '刷新']);
          await evaluate(`document.querySelector('[role="menuitem"]').dispatchEvent(new KeyboardEvent('keydown', {key: 'Escape', bubbles: true}))`);
        }
      }
      if (searchArg && id === 'graph') {
        // React controls the input: set through the native setter, then dispatch
        // the same input event a keystroke would, or the state never updates.
        const typed = await evaluate(`(() => {
          const el = document.querySelector('input[aria-label="搜索节点"]');
          if (!el) return false;
          const set = Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, 'value').set;
          set.call(el, ${JSON.stringify(searchArg)});
          el.dispatchEvent(new Event('input', { bubbles: true }));
          return true;
        })()`);
        assert.ok(typed, 'graph search box not found');
        await pause(600);
      }
      if (chainArg === 'path' && id === 'graph') {
        // Shared premises used to keep sibling branches in the focused map.
        fullCanvas = await evaluate(`document.querySelector('[data-testid="graph-canvas"]').getAttribute('aria-label')`);
        const clicked = await evaluate(`(() => {
          const btn = [...document.querySelectorAll('button')].find((b) => (b.textContent || '').includes('只看主路径'));
          if (!btn) return false;
          btn.click();
          return true;
        })()`);
        assert.ok(clicked, 'chain path button not found');
        await pause(700);
        const path = await evaluate(`(() => {
          const counts = document.querySelector('[data-testid="graph-canvas"]').getAttribute('aria-label');
          return { counts, panel: Boolean(document.querySelector('.saker-graph-panel')), back: [...document.querySelectorAll('button')].some(b => b.textContent.includes('看全图')) };
        })()`);
        const [, nodes, edges] = path.counts.match(/^(\d+) 个节点，(\d+) 条边/) || [];
        assert.ok(Number(nodes) > 1 && Number(edges) === Number(nodes) - 1, 'the canvas contains one consecutive path');
        assert.ok(Number(nodes) < Number(fullCanvas.match(/^(\d+)/)?.[1]), 'sibling nodes are excluded from the focused map');
        assert.ok(path.back, 'the focused map offers a way back');
        if (width < 704) assert.equal(path.panel, false, 'on narrow screens the details yield to the map');
      }
      // graph-map / graph-brief are graph pages too: the axis switch and slider
      // live on any graph view, not only on the fact-detail capture.
      if (timelineArg && id.startsWith('graph')) {
        // The axis is closed by default and has no footer while closed; open it
        // from the map toolbar switch, the same click the operator makes.
        await evaluate(`(() => {
          if (document.querySelector('input[aria-label="按入账顺序揭示节点"]')) return true;
          // 时间轴开关在「视图」面板的「显示」段：先开面板，再点那一行。
          const view = document.querySelector('button[aria-label="视图"]');
          if (!view) return false;
          view.click();
          return true;
        })()`);
        await pause(250);
        await evaluate(`(() => {
          const open = [...document.querySelectorAll('button')]
            .find((b) => (b.textContent || '').includes('时间轴'));
          if (!open) return false;
          open.click();
          return true;
        })()`);
        await pause(300);
        // Scrub the axis: native setter + input event, the same route a drag takes.
        const scrubbed = await evaluate(`(() => {
          const el = document.querySelector('input[aria-label="按入账顺序揭示节点"]');
          if (!el) return false;
          const last = Number(el.max);
          const next = Math.round((last * ${Number(timelineArg)}) / 100);
          const set = Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, 'value').set;
          set.call(el, String(next));
          el.dispatchEvent(new Event('input', { bubbles: true }));
          return true;
        })()`);
        assert.ok(scrubbed, 'timeline slider not found');
        await pause(500);
        assert.ok(await evaluate(`(() => {
          const range = document.querySelector('input[aria-label="按入账顺序揭示节点"]');
          const next = Math.round(Number(range.max) * ${Number(timelineArg)} / 100);
          if (!range.getAttribute('aria-valuetext').startsWith('第 ' + (next + 1) + ' 条')) return false;
          const speed = document.querySelector('button[aria-label="当前播放速度 1 倍，切换速度"]');
          speed?.click();
          return Boolean(speed);
        })()`), 'the timeline commits the scrubbed position and exposes playback speed');
        assert.ok(await evaluate(`Boolean(document.querySelector('button[aria-label="当前播放速度 2 倍，切换速度"]'))`));
      }
      if (expandArg) {
        await evaluate(`(() => {
          for (const el of document.querySelectorAll('details')) el.open = true;
          return true;
        })()`);
        await pause(200);
      }
      // The console themes by class (.dark), not by media query: apply it to the
      // document element after the page renders.
      if (themeArg) {
        await evaluate(`document.documentElement.classList.${themeArg === 'dark' ? 'add' : 'remove'}('dark')`);
        await pause(200);
      }
      if (id === 'graph-map') {
        // Sample outside the lanes, where the canvas should have the same base
        // as the rest of the page, including after a light theme switch.
        assert.ok(await evaluate(`(() => {
          const canvas = document.querySelector('[data-testid="graph-canvas"]');
          const ctx = canvas.getContext('2d');
          const actual = ctx.getImageData(0, 0, canvas.width, 4).data;
          const sample = document.createElement('canvas').getContext('2d');
          sample.fillStyle = getComputedStyle(document.documentElement).getPropertyValue('--background').trim();
          sample.fillRect(0, 0, 1, 1);
          // Pan and zoom can put the old (1,2) sample on a dot or a tinted
          // lane. Check the untinted part of the strip against the exact token.
          const base = sample.getImageData(0, 0, 1, 1).data;
          let matches = 0;
          for (let i = 0; i < actual.length; i += 4) {
            if (base.every((value, channel) => actual[i + channel] === value)) matches++;
          }
          return matches >= canvas.width / 2;
        })()`), 'graph canvas base follows the current theme');
      }
      if (id === 'workers') assert.ok(await evaluate('!document.body.innerText.includes("造人") && !document.body.innerText.includes("造一个人")'));
      if (!clickArg && id === 'vulns' && width <= 390) {
        // 320/390: the filter stack used to fill the whole first screen. Keep
        // search/project/severity visible, fold tags+sort+page size+export
        // behind one disclosure, and keep the current-filter summary outside
        // it. The first row must be visible without scrolling.
        await waitFor(`!!document.querySelector('ul[aria-label="漏洞条目"] > li')`, 'vuln rows are loaded');
        const more = `document.querySelector('[data-testid="vulns-more-filters"]')`;
        const panel = `document.querySelector('[data-testid="vuln-more-filters-panel"]')`;
        const labelGroup = `document.querySelector('[data-testid="vuln-label-filters"]')`;
        const firstRow = `document.querySelector('ul[aria-label="漏洞条目"] > li')`;
        const firstRowOnScreen = `(() => { const box = ${firstRow}?.getBoundingClientRect(); return Boolean(box) && box.top >= 0 && box.top < innerHeight - 24; })()`;
        assert.ok(await evaluate(`Boolean(${more}?.getClientRects().length)
          && ${more}.getAttribute('aria-expanded') === 'false'
          && !${panel}?.getClientRects().length
          && !${labelGroup}?.getClientRects().length`), 'narrow vulns fold tags and secondary controls by default');
        assert.ok(await evaluate(firstRowOnScreen), 'the first vuln row is on the first screen at ' + width + 'x' + height);
        await evaluate(`${more}.click()`);
        await waitFor(`${more}.getAttribute('aria-expanded') === 'true'
          && ${panel}?.getClientRects().length > 0
          && ${labelGroup}?.getClientRects().length > 0
          && Boolean(document.querySelector('[aria-label="排序方式"]')?.getClientRects().length)
          && Boolean(document.querySelector('[aria-label="每页条数"]')?.getClientRects().length)`, 'more filters expand');
        await evaluate(`(() => { const chip = [...${labelGroup}.querySelectorAll('button')].find((b) => b.textContent.trim().startsWith('已确认')); if (!chip) throw Error('missing 已确认 chip'); chip.click(); })()`);
        await waitFor(`new URLSearchParams(location.search).get('label') === 'confirmed'
          && document.querySelector('[data-testid="vulns-filter-summary"]')?.innerText.includes('标签 已确认')`,
          'the filter summary names the active label');
        assert.ok(await evaluate(`(() => { const box = document.querySelector('[data-testid="vulns-filter-summary"]').getBoundingClientRect(); return box.top >= 0 && box.top < innerHeight - 16; })()`),
          'the active-filter summary is visible while the secondary filters are open');
        await evaluate(`document.querySelector('[data-testid="vulns-filter-summary"] button').click()`);
        await waitFor(`!new URLSearchParams(location.search).get('label') && !document.querySelector('[data-testid="vulns-filter-summary"]')`, 'clear filters');
        await evaluate(`${more}.click()`);
        await waitFor(`${more}.getAttribute('aria-expanded') === 'false' && !${panel}?.getClientRects().length`, 'secondary filters fold back');
        assert.ok(await evaluate(firstRowOnScreen), 'the first vuln row is back on the first screen after closing filters');
      }
      const overflow = await evaluate(`(() => {
        const w = innerWidth;
        // An element that sticks out horizontally is only a defect when no
        // ancestor can scroll it back into view. A wide table inside an
        // overflow:auto row is reachable; the same table inside an
        // overflow:hidden row is clipped and its columns are lost.
        const reachableX = (el) => {
          let p = el.parentElement;
          while (p) {
            const cs = getComputedStyle(p);
            const canX = cs.overflowX === 'auto' || cs.overflowX === 'scroll';
            if (canX && p.scrollWidth > p.clientWidth + 1) return true;
            p = p.parentElement;
          }
          return false;
        };
        const bad = [...document.querySelectorAll('body *')].filter(el => {
          const r = el.getBoundingClientRect();
          return r.width > 0 && (r.right > w + 1 || r.left < -1) && !reachableX(el);
        }).map(el => {
          const r = el.getBoundingClientRect();
          return { tag: el.tagName, cls: String(el.className).slice(0, 70), left: Math.round(r.left), right: Math.round(r.right) };
        });
        return { scrollWidth: document.documentElement.scrollWidth, innerWidth: w, bad };
      })()`);
      if (overflow.bad.length) console.log('BAD ' + id + ' ' + JSON.stringify(overflow.bad));
      if (!allowOverflow) {
        assert.ok(overflow.scrollWidth <= overflow.innerWidth, 'horizontal overflow on ' + id + ': ' + JSON.stringify(overflow.bad.slice(0, 5)));
        // scrollWidth only catches elements that push the page wider. An element
        // cut off by an `overflow:hidden` ancestor leaves the page exactly as
        // wide as the viewport, so the labels inside it are simply unreadable —
        // that was the 640px token panel. Check the rects themselves; a page
        // that is known to be broken can still be captured with --allow-overflow.
        assert.deepEqual(
          overflow.bad.slice(0, 5),
          [],
          'element outside the viewport on ' + id + ' at ' + width + 'px: ' + JSON.stringify(overflow.bad.slice(0, 5)),
        );
      }
      // Narrow graph headers anchor to the metadata row to avoid clipping.
      // Other token panels are left-anchored below `lg` (1024) and right-
      // anchored above it. Both anchors must end up inside the viewport, so the
      // assertion is the same condition on every width — checking only <=700
      // left the whole 701–1023 left-anchored range untested, and the switch
      // point itself (1024) is the case most likely to be missed.
      //
      // Anchor is read from geometry, not from `getComputedStyle().left`: for an
      // absolutely positioned box Chrome reports the used value (`-170.4px`),
      // never `auto`, so a style check cannot tell the two anchors apart.
      const tokenPanel = await evaluate(`(() => {
        const host = document.querySelector('[data-testid="project-tokens"]');
        if (!host) return null;
        const panel = [...host.querySelectorAll('span')].find(el => getComputedStyle(el).position === 'absolute');
        if (!panel) return null;
        const h = host.getBoundingClientRect();
        const r = panel.getBoundingClientRect();
        return {
          left: Math.round(r.left), right: Math.round(r.right), width: Math.round(r.width),
          capsuleLeft: Math.round(h.left), capsuleRight: Math.round(h.right),
          metaRight: matchMedia('(width < 48rem)').matches
            ? host.closest('.saker-graph-meta')?.getBoundingClientRect().right : undefined,
          lg: matchMedia('(min-width: 1024px)').matches,
        };
      })()`);
      if (tokenPanel) {
        assert.ok(
          tokenPanel.left >= 0 && tokenPanel.right <= width + 1,
          'token panel clipped on ' + id + ' at ' + width + 'px: ' + JSON.stringify(tokenPanel),
        );
        // Anchor follows `lg`, not the pixel count: at 1024 a scrollbar can leave
        // the media query on the narrow side (innerWidth includes the scrollbar),
        // so the measured anchor is compared with the media query, not with width.
        const anchoredRight = Math.abs(tokenPanel.right - tokenPanel.capsuleRight) <= 1;
        const anchoredLeft = Math.abs(tokenPanel.left - tokenPanel.capsuleLeft) <= 1;
        assert.equal(
          tokenPanel.metaRight != null ? Math.abs(tokenPanel.right - tokenPanel.metaRight) <= 1 :
            tokenPanel.lg ? anchoredRight : anchoredLeft,
          true,
          'token panel anchored to the wrong side at ' + width + 'px (lg=' + tokenPanel.lg + '): ' + JSON.stringify(tokenPanel),
        );
      }
      assert.deepEqual(errors, []);
      const suffix = (viewportArg || themeArg || pagesArg) ? '-' + width + 'x' + height + (themeArg ? '-' + themeArg : '') : '';
      const name = page.name.replace(/\.png$/, suffix + '.png');
      const shot = await call('Page.captureScreenshot', { format: 'png', captureBeyondViewport: false });
      const png = Buffer.from(shot.data, 'base64');
      // The narrow evidence sheet is mostly blank around a one-line fixture.
      // Its filename, decoded content and source are asserted before capture.
      assert.ok(png.length > (id === 'evidence-preview' ? 8000 : 15000), `unexpectedly small screenshot of ${id}`);
      fs.writeFileSync(path.join(out, name), png);
      captured.push({ page: id, file: path.relative(root, path.join(out, name)), width, height, theme: themeArg || 'default', bytes: png.length });
      // Opt-in synthetic workload. Keep the fixture, browser and interaction
      // sequence identical when comparing two --web builds.
      if (measureUI && id === 'graph-map') {
        await evaluate("document.querySelector('[aria-label=适配画布]').click()");
        await pause(500);
        console.log('graph', await evaluate(`(async () => {
          const canvas = document.querySelector('[data-testid="graph-canvas"]');
          const rect = canvas.getBoundingClientRect();
          const frame = () => new Promise(resolve => requestAnimationFrame(resolve));
          const times = [];
          for (let i = 0; i < 60; i++) {
            const start = await frame();
            canvas.dispatchEvent(new WheelEvent('wheel', { bubbles:true, cancelable:true,
              clientX:rect.left+rect.width/2, clientY:rect.top+rect.height/2, deltaY:i%2 ? 24 : -24 }));
            times.push((await frame()) - start);
          }
          times.sort((a,b) => a-b);
          return { size:canvas.getAttribute('aria-label'), gapP95:times[56], ...JSON.parse(canvas.dataset.frameMs) };
        })()`));
      }
      if (measureUI && id === 'settings') {
        console.log('settings', await evaluate(`(async () => {
          const panel = document.getElementById('settings-panel-projects');
          const count = () => panel.querySelectorAll('fieldset').length;
          const hiddenCards = count();
          const frame = () => new Promise(resolve => requestAnimationFrame(resolve));
          const start = performance.now();
          document.getElementById('settings-tab-projects').click();
          await frame(); await frame();
          const openMs = performance.now() - start, visibleCards = count();
          const input = document.querySelector('[aria-label="筛选项目设置"]');
          const before = performance.now();
          for (const query of ['1', '12', '123', '']) {
            Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, 'value').set.call(input, query);
            input.dispatchEvent(new Event('input', { bubbles: true }));
            await frame(); await frame();
          }
          return {hiddenCards, visibleCards, openMs, filterMs:performance.now() - before};
        })()`));
      }
      if (id === 'graph-map' && argv.includes('--check-camera')) {
        // Reproduce opening an extreme overview left by a previous fit.
        const origin = await evaluate('performance.timeOrigin');
        await evaluate("localStorage.setItem('saker.graph.camera:fixture', JSON.stringify({x: 15, y: 15, k: 0.04}))");
        await call('Page.reload', { ignoreCache: true });
        await waitFor(`performance.timeOrigin !== ${origin} && document.body.innerText.includes('快照已载') &&
          !!document.querySelector('[data-testid="graph-canvas"]')`, 'graph reload finished');
        await pause(300);
        const zoom = await evaluate("parseFloat(document.querySelector('.saker-graph-zoom').textContent)");
        assert.ok(zoom >= 82 && zoom <= 100, 'readable scale after refresh, got ' + zoom);
        if (width >= 1024) {
          await evaluate("document.querySelector('[aria-label=放大图谱]').click()");
          await waitFor(`parseFloat(document.querySelector('.saker-graph-zoom').textContent) > ${zoom}`, 'minimap zoom in');
          await evaluate("document.querySelector('[aria-label=恢复图谱原始比例]').click()");
          await waitFor("document.querySelector('.saker-graph-zoom').textContent === '100%'", 'minimap reset');
        }
        await evaluate("localStorage.removeItem('saker.graph.camera:fixture')");
      }
      if (!clickArg && (id === 'knowledge' || id === 'settings')) {
        // The old knowledge tabs controlled no panel. Settings previously hid
        // instance defaults deep in the model form. Check real layout and ids.
        const list = `document.querySelector('main [role="tablist"]')`;
        const checkTab = async index => {
          await evaluate(`${list}.querySelectorAll('[role="tab"]')[${index}].click()`);
          await waitFor(`(() => {
            const tabs = [...${list}.querySelectorAll('[role="tab"]')];
            const current = tabs[${index}];
            const panel = document.getElementById(current.getAttribute('aria-controls'));
            return tabs.every((t, i) => t.tabIndex === (i === ${index} ? 0 : -1)
              && t.getAttribute('aria-selected') === String(i === ${index})
              && t.clientHeight >= 40 && t.scrollWidth <= t.clientWidth)
              && panel?.getClientRects().length && panel.getAttribute('aria-labelledby') === current.id;
          })()`, 'visible panel belongs to selected tab');
        };
        if (id === 'settings') {
          await checkTab(1);
          await waitFor(`document.querySelector('[aria-label="复核与报告并发"]')?.offsetHeight`, 'runtime defaults');
          await checkTab(2);
          await waitFor(`document.querySelector('[aria-label="筛选项目设置"]')?.offsetHeight`, 'project settings');
          await checkTab(0);
        } else {
          await evaluate(`[...document.querySelectorAll("main button")].find(b => b.textContent.trim() === '新建候选').click()`);
          const title = `document.querySelector('input[aria-label="标题"]')`;
          await waitFor(`!!${title}`, 'candidate draft');
          await evaluate(`(() => {
            const input = ${title};
            Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, 'value').set.call(input, '未保存的标题');
            input.dispatchEvent(new Event('input', { bubbles: true }));
          })()`);
          await checkTab(1);
          assert.equal(await evaluate(`document.querySelector('[aria-label="按来源筛选"]')`), null);
          await checkTab(0);
          await evaluate(`document.querySelectorAll('[aria-label="按来源筛选"] button')[1].click()`);
          await waitFor(`${title}?.value === '未保存的标题'
            && document.querySelectorAll('[aria-label="按来源筛选"] button')[1].getAttribute('aria-pressed') === 'true'`, 'filter preserves draft');
        }
      }
      if (!clickArg && id === 'knowledge') {
        // A draft used to vanish on the next row click. A changed draft asks
        // first: 继续编辑 keeps the form and its text, 放弃修改 exits the form
        // and opens the clicked entry. The dialog must work on every viewport.
        const title = `document.querySelector('input[aria-label="标题"]')`;
        const row = `[...document.querySelectorAll('[role="tabpanel"] aside button')].find(b => b.innerText.includes('归档引用检查'))`;
        const dialog = `document.querySelector('[role="dialog"]')`;
        const dialogButton = label => `[...(${dialog}?.querySelectorAll('button') ?? [])].find(b => b.textContent.trim() === ${JSON.stringify(label)})`;
        // The draft-preservation check above left the source filter on 内置,
        // which hides the only instance entry. Reset it without touching the draft.
        await evaluate(`document.querySelectorAll('[aria-label="按来源筛选"] button')[0].click()`);
        await waitFor(`document.querySelectorAll('[role="tabpanel"] aside button').length === 1
          && ${title}?.value === '未保存的标题'`, 'the published row is listed again with the draft intact');
        assert.equal(await evaluate(`Boolean(${dialog})`), false, 'changing the source filter keeps the draft without asking');
        await evaluate(`${row}.click()`);
        await waitFor(`${dialog}?.innerText.includes('放弃未保存的修改？')`, 'a changed draft asks before switching rows');
        assert.ok(await evaluate(`(() => {
          const text = ${dialog}.innerText;
          return text.includes('当前编辑内容尚未保存')
            && Boolean(${dialogButton('继续编辑')}) && Boolean(${dialogButton('放弃修改')});
        })()`), 'the unsaved-draft dialog names the unsaved edit and offers 继续编辑 / 放弃修改');
        await evaluate(`${dialogButton('继续编辑')}.click()`);
        await waitFor(`!${dialog}?.getClientRects().length && ${title}?.value === '未保存的标题'`,
          '继续编辑 keeps the draft form open');
        await evaluate(`${row}.click()`);
        await waitFor(`${dialog}?.innerText.includes('放弃未保存的修改？')`, 'the row asks again after the draft was kept');
        await evaluate(`${dialogButton('放弃修改')}.click()`);
        await waitFor(`!${title} && !${dialog}?.getClientRects().length
          && ${row}?.getAttribute('aria-pressed') === 'true'
          && document.querySelector('[role="tabpanel"] section')?.innerText.includes('按归档编号查阅文档，核对版本与更新时间。')`,
          '放弃修改 closes the form and opens the clicked entry');
      }
      if (!clickArg && id === 'knowledge') {
        // Many tag chips used to fill the filter area above the list on a
        // phone. Narrow layouts fold them behind a summary disclosure while the
        // desktop keeps the chip row; the first row must stay on the first screen.
        const tagToggle = `[...document.querySelectorAll('main button[aria-controls]')].find(b => b.textContent.trim().startsWith('标签：'))`;
        const tagGroup = `document.querySelector('[role="group"][aria-label="知识标签"]')`;
        const chips = `[...(${tagGroup}?.querySelectorAll('button[aria-pressed]') ?? [])]`;
        const firstRow = `document.querySelector('[role="tabpanel"] aside button')`;
        const firstRowInScreen = `(() => {
          const box = ${firstRow}?.getBoundingClientRect();
          return Boolean(box) && box.top >= 0 && box.bottom <= innerHeight;
        })()`;
        const narrow = await evaluate(`Boolean(${tagToggle}?.getClientRects().length)`);
        if (narrow) {
          assert.equal(await evaluate(`${tagToggle}.getAttribute('aria-expanded')`), 'false', 'the narrow tag filter starts collapsed');
          assert.ok(await evaluate(`${tagToggle}.textContent.includes('标签：全部') && !${tagGroup}?.getClientRects().length`),
            'the collapsed tag filter summarises the current tag and hides the chips');
          assert.ok(await evaluate(firstRowInScreen), 'the first knowledge row stays in the first screen at ' + width + 'x' + height);
          await evaluate(`${tagToggle}.click()`);
          await waitFor(`${tagToggle}.getAttribute('aria-expanded') === 'true'
            && ${tagGroup}?.getClientRects().length > 0
            && ${chips}.length === 10`, 'narrow tag chips expand');
          assert.ok(await evaluate(`(() => {
            const group = ${tagGroup};
            const bounds = group.getBoundingClientRect();
            return document.documentElement.scrollWidth <= innerWidth
              && group.scrollWidth <= group.clientWidth
              && ${chips}.every(chip => {
                const box = chip.getBoundingClientRect();
                return box.left >= 0 && box.right <= innerWidth + 1 && box.top >= bounds.top - 1;
              });
          })()`), 'expanded tag chips wrap inside the viewport');
          await evaluate(`${chips}.find(chip => chip.textContent.trim() === '归档').click()`);
          await waitFor(`${tagToggle}.textContent.includes('标签：归档')
            && ${chips}.some(chip => chip.textContent.trim() === '归档' && chip.getAttribute('aria-pressed') === 'true')`, 'the tag summary follows the selected tag');
          assert.ok(await evaluate(firstRowInScreen), 'the first row stays in the first screen while a tag filters the list');
          await evaluate(`${tagToggle}.click()`);
          await waitFor(`${tagToggle}.getAttribute('aria-expanded') === 'false'
            && ${tagToggle}.textContent.includes('标签：归档')
            && !${tagGroup}?.getClientRects().length`, 'the collapsed summary keeps the selected tag');
          assert.ok(await evaluate(firstRowInScreen), 'the first row stays in the first screen after the chips fold again');
          await evaluate(`[...document.querySelectorAll('main button')].find(b => b.textContent.trim() === '清空筛选').click()`);
          await waitFor(`${tagToggle}.textContent.includes('标签：全部')`, 'clearing filters restores the tag summary');
        } else {
          assert.ok(await evaluate(`!${tagToggle}?.getClientRects().length
            && ${tagGroup}?.getClientRects().length > 0
            && ${chips}.length === 10
            && ${chips}.some(chip => chip.textContent.trim() === '归档')`), 'desktop keeps the tag chip row visible');
        }
      }
      const segmentLabel = { workers: '执行者状态', playbooks: '战场知识状态', focus: '焦点分层', assets: '导入类型', toolbox: '能力类别' }[id];
      if (!clickArg && segmentLabel) {
        // Check actual buttons in each layout, including wrapping on a phone.
        const options = `document.querySelectorAll('[role="group"][aria-label="${segmentLabel}"] button')`;
        await evaluate(`${options}[1].click()`);
        await waitFor(`[...${options}].every((button, i) =>
          button.getAttribute('aria-pressed') === String(i === 1)
          && button.clientHeight >= 30 && button.scrollWidth <= button.clientWidth)`, segmentLabel);
      }
      if (id === 'run-failures' && width >= 1024) {
        // Search for a historic attempt behind a newer retry. A group-only click
        // used to lose the match and show the latest, still-running attempt.
        await evaluate(`document.querySelector('[aria-label="运行状态筛选"] button').click()`);
        await evaluate(`(() => {
          const input = document.querySelector('[aria-label="过滤运行"]');
          Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, 'value').set.call(input, 'r_failed_new');
          input.dispatchEvent(new Event('input', { bubbles: true }));
        })()`);
        await waitFor(`document.querySelector('[aria-label="执行者与运行记录"] button')?.textContent.includes('历史记录')`, 'history hit');
        await evaluate(`document.querySelector('[aria-label="执行者与运行记录"] button').click()`);
        await waitFor(`new URLSearchParams(location.search).get('run') === 'r_failed_new'
          && document.querySelector('[data-testid="run-failure-summary"]')?.innerText.includes('示例日志异常')`, 'history hit opens the matching journal');
        await evaluate(`(() => {
          const input = document.querySelector('[aria-label="过滤运行"]');
          Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, 'value').set.call(input, '');
          input.dispatchEvent(new Event('input', { bubbles: true }));
        })()`);
      }
      if (id === 'runs' && !clickArg) {
        // A single-line row previously cut off the intent and hid its owner in
        // a tooltip. Check the actual list width, including the phone disclosure.
        const toggle = `[...document.querySelectorAll('main button[aria-expanded]')].find(b => b.textContent.startsWith('运行列表'))`;
        const narrow = await evaluate(`Boolean(${toggle}.offsetWidth)`);
        if (narrow) await evaluate(`${toggle}.click()`);
        await waitFor(`(() => {
          const list = document.querySelector('[aria-label="执行者与运行记录"]');
          const row = list.querySelector('button');
          return row.clientHeight >= 72 && row.innerText.includes('核对账户访问边界')
            && row.innerText.includes('pt_in_access') && row.scrollWidth <= row.clientWidth
            && list.scrollWidth <= list.clientWidth;
        })()`, 'the intent and executor are readable together');
        if (narrow) await evaluate(`${toggle}.click()`);
        const query = 'document.querySelector(\'[aria-label="搜索已载入事件"]\')';
        await evaluate(`(() => {
          const input = ${query};
          Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, 'value').set.call(input, '超时');
          input.dispatchEvent(new Event('input', { bubbles: true }));
        })()`);
        await waitFor(`document.querySelectorAll('[aria-label="运行事件组"] article').length === 1`, 'event search narrows results');
        const focus = `[...document.querySelectorAll('main button')].find(b => b.textContent.includes('专注'))`;
        await evaluate(`${focus}.click()`);
        await waitFor(`${focus}.textContent.includes('退出') && !document.querySelector('.saker-run-summary').offsetHeight
          && ${query}.value === '超时' && document.querySelector('.saker-run-stream').clientHeight > 140`, 'focus preserves search');
        await evaluate(`${focus}.click()`);
        await waitFor(`document.querySelector('.saker-run-summary').offsetHeight && ${query}.value === '超时'`, 'restore details');
        // The three destinations must resolve the same record, including on mobile.
        const follow = async (id, target) => {
          await evaluate(`document.querySelector('[data-testid="${id}"]').click()`);
          await waitFor(target, id);
        };
        const worker = `document.querySelector('[data-worker-id="in_access"][data-selected="true"]')?.innerText.includes('pt_in_access')`;
        await follow('run-open-worker', worker);
        await follow('worker-open-intent', `document.querySelector('[data-testid="detail-title"]')?.textContent.includes('核对账户访问边界')`);
        await follow('intent-open-worker', worker);
        await follow('worker-open-run', `new URLSearchParams(location.search).get('run') === 'r_access'
          && document.querySelector('.saker-run-summary')?.innerText.includes('r_access')`);
        await waitFor(`!!document.querySelector('[aria-label="运行事件组"] article')`, 'the selected journal loads');
        assert.deepEqual(errors, []);
      }
      if (id === 'workers') {
        // A short phone viewport used to shrink the roster underneath the policy panel.
        assert.ok(await evaluate(`(() => {
          const roster = document.querySelector('[aria-label="执行者名单"]').closest('section');
          const policy = document.querySelector('main details');
          return roster.getBoundingClientRect().bottom <= policy.getBoundingClientRect().top;
        })()`), 'the policy panel follows the roster without covering its rows');
      }
      if (id === 'fleet' && width >= 1024 && !clickArg) {
        await evaluate(`[...document.querySelectorAll('button')].find(button => button.textContent.trim() === '只看在跑').click()`);
        await waitFor(`!document.querySelector('[aria-label="时间窗内的失败运行"]')
          && !document.querySelector('[data-testid="fleet-timeline-panel"] button[aria-label*="报告生成中断"]')`, 'the live filter also applies to the timeline');
        await evaluate(`[...document.querySelectorAll('button')].find(button => button.textContent.trim() === '只看在跑').click()`);
        await evaluate(`document.querySelector('[aria-label="时间窗内的失败运行"] button').click()`);
        await waitFor(`location.pathname === '/p/fixture/' && new URLSearchParams(location.search).get('run') === 'r_fleet_failure'`, 'the failure rail opens the exact runtime record');
      }
      if (id === 'graph-relations' && width >= 1024 && !hubArg && !clickArg) {
        await evaluate(`[...document.querySelectorAll('[data-testid="graph-node-relations"] button')].find(button => button.textContent.includes('OPTIONS')).click()`);
        await waitFor(`decodeURIComponent(location.hash) === '#f:f_a'
          && document.querySelector('[data-testid="graph-node-relations"]')?.innerText.includes('后续意图')`,
          'the relation opens the exact upstream fact and exposes its consuming intent');
        // A relation click opens the full saved body as well as the fact summary.
        // The added relation list must sit below the body in the inspector.
        await waitFor(`(() => {
          const body = [...document.querySelectorAll('pre')].find(pre => pre.textContent === ${JSON.stringify(graphFactBody)});
          const relations = document.querySelector('[data-testid="graph-node-relations"]');
          return body?.getBoundingClientRect().height > 0
            && !!relations && !!(body.compareDocumentPosition(relations) & Node.DOCUMENT_POSITION_FOLLOWING);
        })()`, 'the clicked fact shows the full saved body before its relations');
      }
      if (id === 'graph' && width >= 1024 && !hubArg && !clickArg && !exportGraphArg && !chainArg && !partialFactArg && !searchArg && !timelineArg) {
        await waitFor(`Boolean(document.querySelector('#graph-node-evidence'))`, 'the selected fact contains its evidence');
        await evaluate(`[...document.querySelectorAll('button')].find(button => button.textContent.includes('查看原件')).click()`);
        assert.ok(await evaluate(`document.activeElement.id === 'graph-node-evidence'
          && document.activeElement.textContent.includes('response-sample.txt')`), 'the fact header focuses its available original evidence');
      }
      if (id === 'overview' && !clickArg && !twoGoalsArg && !realCountsArg && !appendGoalArg) {
        // The metric used to be static and scroll left the reasons below the fold.
        assert.ok(await evaluate(`(() => {
          document.querySelector('a[href="#overview-first-blocker"]').click();
          return document.activeElement.id === 'overview-first-blocker' && document.activeElement.innerText.includes('复核访问控制结论');
        })()`), 'the issue metric focuses the first affected intent');
        assert.ok(await evaluate(`document.querySelector('[data-testid="overview-goal-receipt-stale"]').innerText.includes('曾验收通过 · 依据已变更')`),
          'the goal shows its historical outcome and changed premise together');
        assert.ok(await evaluate(`(() => {
          document.querySelector('button[aria-label="查看变更事实 f_2"]').click();
          return new URLSearchParams(location.search).get('fact') === 'f_2';
        })()`), 'the changed fact link uses its record address');
        await call('Page.navigate', { url: 'http://saker.test' + page.route });
        await waitFor(`Boolean(document.querySelector('[data-testid="overview-pending"]'))`, 'overview reloads after fact navigation');
      }
      if ((id === 'projects' || (id === 'overview' && !pendingArg)) && !themeArg && !clickArg) {
        // The project footer used to expose every action at once. Verify the
        // compact menu with real pointer input, including inside the mobile drawer.
        const projectRail = id === 'overview';
        const mobile = width < 1024;
        const rail = mobile ? '[role="dialog"]' : `aside[aria-label="${projectRail ? '项目工作区' : '全局控制台'}导航"]`;
        const footerButton = selector => `document.querySelector(${JSON.stringify(rail + ' ' + selector)})`;
        const menuTrigger = footerButton('button[aria-label="控制台选项"]');
        const menuItem = label => `[...document.querySelectorAll('[role="menuitem"]')].find(el => el.textContent.trim() === ${JSON.stringify(label)})`;
        const settings = projectRail ? menuItem('全局设置') : footerButton('nav[aria-label="控制台设置"] button');
        const light = projectRail ? menuItem('切换到浅色') : footerButton('button[aria-label="切换到浅色"]');
        const dark = projectRail ? menuItem('切换到深色') : footerButton('button[aria-label="切换到深色"]');
        const footerControl = projectRail ? menuTrigger : settings;
        const pointerClick = async control => {
          const hitTest = `(() => {
            const element = ${control};
            const box = element?.getBoundingClientRect();
            if (!box) return null;
            const x = box.left + box.width / 2, y = box.top + box.height / 2;
            const hit = document.elementFromPoint(x, y);
            return { x, y, clickable: element.contains(hit), hit: hit?.tagName };
          })()`;
          let point;
          for (let i = 0; i < 20 && !point?.clickable; i++) {
            point = await evaluate(hitTest);
            if (!point?.clickable) await pause(25);
          }
          assert.ok(point?.clickable, 'console option is visible and clickable: ' + JSON.stringify(point));
          const { x, y } = point;
          await call('Input.dispatchMouseEvent', { type: 'mousePressed', x, y, button: 'left', clickCount: 1 });
          await call('Input.dispatchMouseEvent', { type: 'mouseReleased', x, y, button: 'left', clickCount: 1 });
        };
        const openRail = async () => {
          if (mobile) await evaluate('document.querySelector(\'button[aria-label="打开导航"]\').click()');
          for (let i = 0; i < 60; i++) {
            if (await evaluate(`Boolean(${footerControl}?.getClientRects().length)`)) return;
            await pause(50);
          }
          assert.fail('global settings footer did not render');
        };
        await openRail();
        assert.ok(await evaluate(`(() => {
          const footer = ${footerControl}.getBoundingClientRect();
          const links = document.querySelector(${JSON.stringify(rail + ` nav[aria-label="${projectRail ? '项目' : '全局'}导航"]`)});
          return footer.top >= links.getBoundingClientRect().bottom && footer.bottom <= innerHeight;
        })()`), 'settings stays below the scrolling links and within the rail');
        if (projectRail) {
          assert.ok(await evaluate(`(() => {
            const home = ${footerButton('a[href="/g/"]')}?.getBoundingClientRect();
            const trigger = ${menuTrigger}.getBoundingClientRect();
            return home?.width > 0 && home.top === trigger.top && home.right <= trigger.left
              && !(${settings}) && !(${light}) && !(${menuItem("大屏")});
          })()`), 'project footer hides settings and theme until the menu opens');
          await pointerClick(menuTrigger);
          assert.ok(await evaluate(`(${menuItem('大屏')})?.getAttribute('href') === '/p/fixture/wall'`), 'wall opens from the options menu');
          assert.ok(await evaluate(`(${settings})?.getBoundingClientRect().bottom <= ${menuTrigger}.getBoundingClientRect().top`), 'project menu opens above the footer');
        }
        assert.ok(await evaluate(`document.documentElement.classList.contains('dark') && Boolean(${light})`), 'the default theme is dark');
        if (projectRail) await pointerClick(light);
        else await evaluate(`${light}.click()`);
        assert.ok(await evaluate(`!document.documentElement.classList.contains('dark') && (${projectRail ? `${menuTrigger}.getAttribute('aria-expanded') === 'false'` : `Boolean(${dark})`})`), 'theme switches in place');
        const beforeReload = await evaluate('performance.timeOrigin');
        await call('Page.reload', { ignoreCache: true });
        for (let i = 0; i < 60; i++) {
          if (await evaluate(`performance.timeOrigin !== ${beforeReload} && Boolean(document.querySelector('button[aria-label="打开导航"]'))`)) break;
          await pause(50);
        }
        await openRail();
        if (projectRail) {
          await evaluate(`(() => {
            const trigger = ${menuTrigger};
            trigger.focus();
            trigger.dispatchEvent(new KeyboardEvent('keydown', { key: 'Enter', bubbles: true }));
          })()`);
        }
        assert.ok(await evaluate(`Boolean(${dark}) && getComputedStyle(document.documentElement).colorScheme === 'light'`), 'light theme survives reload');
        if (!projectRail) {
          await evaluate(`${dark}.click()`);
          assert.ok(await evaluate(`document.documentElement.classList.contains('dark') && Boolean(${light})`), 'dark theme can be restored');
        }
        if (projectRail) await pointerClick(settings);
        else await evaluate(`${settings}.click()`);
        let settingsReady = false;
        for (let i = 0; i < 60 && !settingsReady; i++) {
          settingsReady = await evaluate(`document.body.innerText.includes(${JSON.stringify(PAGES.settings.expected)})`);
          if (!settingsReady) await pause(50);
        }
        assert.ok(settingsReady, 'settings content renders after navigation from the footer');
        assert.ok(await evaluate(`location.pathname === '/g/' && new URLSearchParams(location.search).get('view') === 'settings'`), 'footer opens global settings');
        if (mobile) {
          assert.ok(await evaluate(`!document.querySelector('[role="dialog"][data-state="open"]')`), 'settings closes the mobile drawer');
        }
        assert.ok(await evaluate(`!document.querySelector('aside[aria-label="全局控制台导航"]') &&
          Boolean(document.querySelector('nav[aria-label="设置导航"] a[href="${projectRail ? '/p/fixture/' : '/g/'}"]'))`),
          'settings has a dedicated page and a return link to the originating workspace');
        if (projectRail) {
          assert.ok(await evaluate(`!document.documentElement.classList.contains('dark')`), 'theme survives the move from project to global settings');
          await evaluate(`localStorage.removeItem('aspect-theme')`);
        }
        assert.deepEqual(errors, []);
      }
      if (id === 'access-auth' && !clickArg) {
        // This request is older than the visible preview. The return link has
        // to expand the hidden rows and focus the exact authorization request.
        assert.ok(await evaluate(`(() => {
          const button = [...document.querySelectorAll('button')].find(el => el.textContent.includes('去概览收件箱处理'));
          if (!button) return false;
          button.click();
          return new URLSearchParams(location.search).get('request') === 'req_fixture_1';
        })()`), 'the overview link carries the request ID');
        await waitFor(`document.activeElement?.dataset.testid === 'focused-inbox-request'
          && document.activeElement.innerText.includes('报告已交付')
          && document.activeElement.innerText.includes('标记已处理')
          && !!document.querySelector('[data-testid="operator-inbox"] button[aria-expanded="true"]')`,
          'the matching hidden request is expanded and focused');
        await call('Page.navigate', { url: 'http://saker.test/p/fixture/?view=overview&request=req_fixture_old_1' });
        await waitFor(`document.activeElement?.dataset.testid === 'overview-pending'
          && document.activeElement.innerText.includes('授权请求已驳回 req_fixture_old_1')
          && !document.querySelector('[data-testid="focused-inbox-request"]')`,
          'a closed request is identified without selecting another pending request');
      }
      if (id === 'state' && !clickArg) {
        const readsBefore = contextReads;
        // A slow response on selection used to leave the previous intent's
        // facts under the new title. Delay just the second intent's ledger read.
        await waitFor(`!!document.querySelector('[data-testid="intent-fact-f_acc_1"]')`, 'first intent facts are present');
        holdIntentFacts = true;
        await evaluate(`document.querySelector('[data-testid="intent-tab-in_evidence"]').click()`);
        await waitFor(`document.querySelector('[data-testid="exec-detail"]').dataset.intentId === 'in_evidence'`, 'selection switched intent');
        assert.ok(await evaluate(`!document.querySelector('[data-testid="intent-fact-f_acc_1"]')`), 'prior facts are retired while the next intent loads');
        holdIntentFacts = false;
        await evaluate(`document.querySelector('[data-testid="intent-tab-in_access"]').click()`);
        await waitFor(`document.querySelector('[data-testid="exec-detail"]').dataset.intentId === 'in_access'`, 'first intent is selected again');
        assert.ok(await evaluate(`(() => {
          const link = document.querySelector('[data-testid="intent-latest-run-link"]');
          if (!link || document.querySelector('[data-testid="exec-detail"]').innerText.includes('事件流')) return false;
          link.click();
          return new URLSearchParams(location.search).get('run') === 'r_access';
        })()`), 'the intent links to its latest run without a second event viewer');
        await waitFor(`Boolean([...document.querySelectorAll('summary')].find(el => el.textContent.includes('运行配置与证据')))`, 'run record opens');
        assert.equal(contextReads, readsBefore, 'opening the run does not load the shared directory');
        // The configuration and directory summaries are nested inside the
        // collapsed diagnostics panel. Open the same controls the operator sees.
        for (const label of ['运行诊断', '运行配置与证据', '派发输入与意图目录']) {
          await evaluate(`(() => {
            const summary = [...document.querySelectorAll('summary')].find(el => el.textContent.trim().startsWith(${JSON.stringify(label)}));
            if (!summary.parentElement.open) summary.click();
          })()`);
        }
        await waitFor(`document.body.innerText.includes('离线归档简报') && document.body.innerText.includes('fixture.txt')`, 'run configuration can still open the directory');
      }
      if (id === 'evidence-error' && !clickArg) {
        assert.ok(await evaluate(`(() => {
          const alert = document.querySelector('main [role="alert"]');
          const retry = alert?.querySelector('button');
          if (!retry || document.body.innerText.includes('没有符合条件的证据')) return false;
          retry.click();
          return true;
        })()`), 'malformed evidence shows a retry on the current page');
        await waitFor(`document.body.innerText.includes('没有符合条件的证据')
          && !document.body.innerText.includes('证据列表响应格式异常')`, 'valid empty evidence is shown after retry');
      }
      if (exportGraphArg && id === 'graph') {
        // The original download link gave no feedback on HTTP errors and did
        // not distinguish a full export from the filtered canvas in the UI.
        const downloadPath = fs.mkdtempSync(path.join(out, 'download-'));
        await call('Browser.setDownloadBehavior', { behavior: 'allow', downloadPath });
        async function clickExport() {
          if (width < 768) {
            await evaluate(`document.querySelector('button[aria-label="更多图谱操作"]')
              .dispatchEvent(new KeyboardEvent('keydown', {key: 'Enter', bubbles: true}))`);
            await pause(100);
          }
          assert.ok(await evaluate(`(() => {
            const item = ${width} < 768
              ? Array.from(document.querySelectorAll('[role="menuitem"]')).find(el => el.textContent.includes('导出全图'))
              : document.querySelector('button[aria-label="导出全图"]');
            if (!item) return false;
            item.click();
            return true;
          })()`), 'export remains accessible from the graph header');
        }
        await clickExport();
        await pause(200);
        assert.ok(await evaluate(`document.querySelector('[role="alert"].saker-graph-export-notice')
          ?.textContent.includes('示例快照暂不可读')`), 'export reports the server error inside the graph');
        await clickExport();
        const downloaded = path.join(downloadPath, 'saker-fixture-graph-v1.json');
        for (let i = 0; i < 60 && !fs.existsSync(downloaded); i++) await pause(75);
        assert.ok(fs.existsSync(downloaded), 'retry downloads the named JSON file');
        assert.deepEqual(JSON.parse(fs.readFileSync(downloaded, 'utf8')).edges, fixtureGraph.edges);
        assert.deepEqual(exportRequests, [{ method: 'GET', search: '' }, { method: 'GET', search: '' }],
          'filters, time cutoff and path selection do not change the export request');
        assert.ok(await evaluate(`document.querySelector('[role="status"].saker-graph-export-notice')
          ?.textContent.includes('saker-fixture-graph-v1.json')`), 'export confirms the downloaded filename');
      }
      if (id === 'overview' && pendingArg && !realCountsArg && !clickArg) {
        // Three newer rows used to fill the preview and hide both handoffs.
        // Open the second request to catch navigation to the list or the wrong item.
        await waitFor(`Boolean(document.querySelector('[data-testid="operator-inbox"] button[aria-expanded="false"]'))`, 'the pending preview loaded');
        assert.ok(await evaluate(`(() => {
          const inbox = document.querySelector('[data-testid="overview-pending"]');
          const toggle = inbox.querySelector('button[aria-expanded="false"]');
          if (!toggle?.textContent.includes('展开其余 2 条待办')) return false;
          toggle.click();
          return true;
        })()`), 'the remaining inbox rows can be expanded');
        assert.ok(await evaluate(`(() => {
          const inbox = document.querySelector('[data-testid="overview-pending"]');
          const toggle = inbox.querySelector('button[aria-expanded="true"]');
          if (!inbox.textContent.includes('运行 r_verify 有交接告警') || !toggle) return false;
          toggle.click();
          return true;
        })()`), 'expanded inbox shows the remaining warning and can collapse again');
        const clicked = await evaluate(`(() => {
          const button = document.querySelector('button[aria-label="处理请求：确认示例环境入口"]');
          const inbox = document.querySelector('[data-testid="overview-pending"]');
          const metrics = document.querySelector('[aria-label="关键指标"]');
          if (!button || !(inbox.compareDocumentPosition(metrics) & Node.DOCUMENT_POSITION_FOLLOWING)) return false;
          button.click();
          return true;
        })()`);
        assert.ok(clicked, 'the handoff action is visible above metrics even with newer inbox rows');
        let focused = false;
        for (let i = 0; i < 100 && !focused; i++) {
          focused = await evaluate(`new URLSearchParams(location.search).get('handoff') === 'ow_fixture_2'
            && document.activeElement.id === 'focused-handoff'
            && document.activeElement.innerText.includes('入口清单里有两个地址无法连通')`);
          if (!focused) await pause(75);
        }
        assert.ok(focused, 'handling a handoff focuses the matching request and receipt form');
        assert.deepEqual(errors, []);
      }
      if (fullCanvas) {
        await evaluate(`Array.from(document.querySelectorAll('button')).find(b => b.textContent.trim() === '看全图').click()`);
        await pause(100);
        assert.equal(await evaluate(`document.querySelector('[data-testid="graph-canvas"]').getAttribute('aria-label')`),
          fullCanvas, 'leaving the path restores the full canvas and its selection');
      }
    }
    // A delayed intent read may outlive the last assertion after switching
    // back to a run. Let its intercepted response finish before closing CDP.
    for (let i = 0; i < 100 && intercepted; i++) await pause(25);
    assert.equal(intercepted, 0, 'all fixture responses finished');
    assert.deepEqual(errors, []);
    console.log(JSON.stringify({
      passed: true, screenshots: captured, synthetic: true, runtimeErrors: errors,
      ...(measureStartup ? { startupDelayMs, startup } : {}),
    }));
  } finally {
    if (ws) ws.close();
    if (process.platform === 'win32') spawn('taskkill', ['/pid', String(chrome.pid), '/T', '/F'], { windowsHide: true, stdio: 'ignore' });
    else chrome.kill();
  }
})().catch(error => { console.error(error); process.exitCode = 1; });
