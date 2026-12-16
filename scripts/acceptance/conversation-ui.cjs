// Browser acceptance on a loopback fixture server with native EventSource.
// Build the frontend, then run node scripts/acceptance/conversation-ui.cjs.
// SAKER_CHROME overrides the local Chrome executable.
const fs = require('node:fs');
const path = require('node:path');
const { spawn } = require('node:child_process');
const assert = require('node:assert/strict');
const http = require('node:http');

const root = path.resolve(__dirname, '../..');
const out = path.join(root, '.build/ui-qa');
const staticRoot = path.join(root, 'internal/web');
fs.mkdirSync(out, { recursive: true });

const profile = fs.mkdtempSync(path.join(out, 'chrome-'));
const chrome = spawn(
  process.env.SAKER_CHROME || 'C:/Program Files/Google/Chrome/Application/chrome.exe',
  [
    '--headless=new',
    '--disable-gpu',
    '--no-first-run',
    '--no-default-browser-check',
    '--remote-debugging-port=0',
    '--remote-debugging-address=127.0.0.1',
    '--user-data-dir=' + profile,
    'about:blank',
  ],
  { windowsHide: true, stdio: 'ignore' },
);
const pause = (ms) => new Promise((resolve) => setTimeout(resolve, ms));

/** Kill Chrome together with its helper processes (Windows leaks crashpad kids). */
function stopChrome(proc) {
  if (!proc) return;
  try {
    if (process.platform === 'win32') {
      spawn('taskkill', ['/pid', String(proc.pid), '/T', '/F'], { windowsHide: true, stdio: 'ignore' });
    } else {
      proc.kill();
    }
  } catch {
    proc.kill();
  }
}

const project = {
  id: 'fixture',
  name: '验收项目',
  scope: '仅限本地合成目标',
  created: '2026-11-18T00:00:00Z',
  intents: 2,
  facts: 0,
  evidence: 0,
  running: 1,
  max_runs_effective: 4,
};
const participants = [
  { id: 'commander', kind: 'commander', title: '指挥官', status: 'running', run_id: 'r_cmd', contactable: true },
  { id: 'pt_in_run_1', kind: 'intent', intent_id: 'in_run_1', title: '侦察意图', status: 'running', run_id: 'r_run_1', contactable: true },
  { id: 'pt_in_done_1', kind: 'intent', intent_id: 'in_done_1', title: '已收尾意图', status: 'done', contactable: false },
];
const board = {
  generated_at: '2026-11-18T00:00:00Z',
  intents: { total: 2, pending: 0, held: 0, claimed: 0, running: 1, waiting: 0, reviewing: 0, done: 1, failed: 0, parked: 0 },
  facts: { total: 0, with_evidence: 0, verified: 0, by_kind: {}, by_origin: {} },
  evidence: 0,
  runs: { total: 1, running: 1, done: 0, failed: 0, canceled: 0 },
  goals: {
    total: 1,
    met: 0,
    closed: 0,
    open: [{ id: 'g_1', statement: '完成通信下发入口验收', start: '确认下发入口的当前落点', met: false, created_at: '2026-11-18T00:00:00Z' }],
  },
  open_intents: [],
  waiting_intents: [],
  reviewing_intents: [],
  review_failed_intents: [],
  running_intents: [],
  recent_facts: [],
  done_intents: ['in_done_1'],
  decider: { enabled: false, model: 'fake-model', rounds: 0, tokens_total: 0, stalled: 0 },
  project_paused: false,
  usage: {
    total_tokens: 0,
    hour_tokens: 0,
    input_tokens: 0,
    output_tokens: 0,
    cached_input_tokens: 0,
    cache_write_tokens: 0,
    requests: 0,
    missing_usage: 0,
    unknown_usage_runs: 0,
  },
};
const routes = {
  '/api/projects': { projects: [project] },
  '/p/fixture/api/board': board,
  '/p/fixture/api/participants': { participants },
  '/p/fixture/api/runs': { runs: [{
    id: 'r_run_1', intent_id: 'in_run_1', node: 'local', status: 'running',
    started_at: project.created, model: 'fixture-model', session_id: 'fixture-session',
  }, {
    id: 'r_done_1', intent_id: 'in_done_1', node: 'local', status: 'done',
    started_at: '2026-11-18T12:00:00Z', ended_at: '2026-11-18T12:05:00Z',
  }] },
  '/p/fixture/api/graph': {
    intents: [{
      id: 'in_run_1', title: participants[1].title, status: 'running', attempts: 1,
      from_fact_ids: [], created_at: project.created, updated_at: project.created,
    }, {
      id: 'in_done_1', title: participants[2].title, status: 'done', attempts: 1,
      from_fact_ids: [], created_at: project.created, updated_at: project.created,
    }],
    facts: [], goals: [], edges: [], boundary: [], details: [], fact_meta: [],
    intents_total: 2, facts_total: 0, goals_total: 0, total: 2,
    has_more: false, snapshot_version: { epoch: 'fixture', seq: 1 },
  },
};
const CONTENT_TYPES = {
  '.js': 'text/javascript; charset=utf-8',
  '.css': 'text/css; charset=utf-8',
  '.svg': 'image/svg+xml',
  '.json': 'application/json; charset=utf-8',
  '.html': 'text/html; charset=utf-8',
  '.woff2': 'font/woff2',
  '.png': 'image/png',
  '.ico': 'image/x-icon',
};

function mockedResponse(url) {
  if (url.pathname.startsWith('/static/')) {
    const file = path.join(staticRoot, decodeURIComponent(url.pathname));
    if (!fs.existsSync(file) || !fs.statSync(file).isFile()) {
      return { code: 404, type: 'text/plain; charset=utf-8', body: Buffer.from('not found') };
    }
    return {
      code: 200,
      type: CONTENT_TYPES[path.extname(file)] || 'application/octet-stream',
      body: fs.readFileSync(file),
    };
  }
  if (routes[url.pathname]) {
    return { code: 200, type: 'application/json; charset=utf-8', body: Buffer.from(JSON.stringify(routes[url.pathname])) };
  }
  if (url.pathname.includes('/api/')) {
    return { code: 200, type: 'application/json; charset=utf-8', body: Buffer.from('{}') };
  }
  return {
    code: 200,
    type: 'text/html; charset=utf-8',
    body: fs.readFileSync(path.join(staticRoot, 'static/index.html')),
  };
}

const message = (id, from, to, text) => ({
  ioa_message_id: id, event_id: id, from, to, text, status: 'saved',
  created_at: new Date(Date.UTC(2026, 10, 18, 12, 0, Number(id.split('-').at(-1)))).toISOString(),
});
const outgoing = message('message-1', 'operator', 'commander', '这是历史中的操作员消息。');
const history = [
  outgoing,
  { ...message('message-2', 'commander', 'operator', '这是指挥官已经保存的历史回复。'), sender_node: 'fixture-ioa-node-123' },
  message('message-3', 'ledger', 'commander', '通知原文一'),
  message('message-4', 'ledger', 'commander', '通知原文二'),
  message('message-5', 'commander', 'operator', '这是通知之后的对话。'),
];
const streams = new Set();
function writeSnapshot(response) {
  const projection = Object.fromEntries(participants.map(participant => [participant.id, participant]));
  response.write('event: snapshot\ndata: ' + JSON.stringify({ messages: history, participants: projection }) + '\n\n');
}

(async () => {
  const checks = [];
  const check = (name, passed, expected, actual) => {
    checks.push({ name, passed: Boolean(passed), expected, ...(actual === undefined ? {} : { actual }) });
    assert.ok(passed, name + ': ' + JSON.stringify(actual));
  };

  let ws;
  const errors = [];
  const fixtureServer = http.createServer(async (request, response) => {
    const url = new URL(request.url, 'http://localhost');
    if (url.pathname === '/p/fixture/api/ioa/stream') {
      response.writeHead(200, { 'Content-Type': 'text/event-stream', 'Cache-Control': 'no-cache' });
      streams.add(response);
      response.on('close', () => streams.delete(response));
      writeSnapshot(response);
      return;
    }
    try {
      const result = mockedResponse(url);
      response.writeHead(result.code, { 'Content-Type': result.type });
      response.end(result.body);
    } catch (error) {
      errors.push(error.message);
      response.writeHead(500).end();
    }
  });
  try {
    await new Promise((resolve, reject) => fixtureServer.once('error', reject).listen(0, '127.0.0.1', resolve));
    const origin = 'http://127.0.0.1:' + fixtureServer.address().port;
    const messagesURL = origin + '/p/fixture/?view=messages';
    const portFile = path.join(profile, 'DevToolsActivePort');
    for (let n = 0; n < 150 && !fs.existsSync(portFile); n++) await pause(100);
    if (!fs.existsSync(portFile)) throw new Error('Chrome did not open a DevTools port');
    const port = Number(fs.readFileSync(portFile, 'utf8').split('\n')[0]);
    const pages = await (await fetch('http://127.0.0.1:' + port + '/json/list')).json();
    ws = new WebSocket(pages.find((x) => x.type === 'page').webSocketDebuggerUrl);
    await new Promise((resolve, reject) => {
      ws.addEventListener('open', resolve, { once: true });
      ws.addEventListener('error', reject, { once: true });
    });

    let seq = 0;
    const pending = new Map();
    const call = (method, params = {}) =>
      new Promise((resolve, reject) => {
        const id = ++seq;
        const timer = setTimeout(() => {
          pending.delete(id);
          reject(new Error('CDP timeout ' + method));
        }, 8000);
        pending.set(id, {
          resolve: (v) => {
            clearTimeout(timer);
            resolve(v);
          },
          reject: (e) => {
            clearTimeout(timer);
            reject(e);
          },
        });
        ws.send(JSON.stringify({ id, method, params }));
      });
    ws.addEventListener('message', async (evt) => {
      const msg = JSON.parse(evt.data);
      if (msg.id) {
        const p = pending.get(msg.id);
        if (p) {
          pending.delete(msg.id);
          msg.error ? p.reject(new Error(JSON.stringify(msg.error))) : p.resolve(msg.result);
        }
        return;
      }
      if (msg.method === 'Runtime.exceptionThrown') {
        errors.push(msg.params.exceptionDetails.exception?.description || msg.params.exceptionDetails.text);
      }
    });

    await call('Page.enable');
    await call('Runtime.enable');
    await call('Emulation.setDeviceMetricsOverride', { width: 1440, height: 1000, deviceScaleFactor: 1, mobile: false });

    const evalJS = async (expression) => {
      const result = await call('Runtime.evaluate', { expression, returnByValue: true, awaitPromise: true });
      if (result.exceptionDetails) {
        throw new Error('page exception: ' + (result.exceptionDetails.exception?.description || result.exceptionDetails.text));
      }
      return result.result.value;
    };
    const waitJS = async (expression, label) => {
      for (let i = 0; i < 150; i++) {
        if (await evalJS(expression)) return;
        await pause(100);
      }
      throw new Error('Timed out waiting for ' + label + ' / ' + (await evalJS('document.body.innerText')).slice(0, 800));
    };
    const waitText = (text) => waitJS('document.body.innerText.includes(' + JSON.stringify(text) + ')', text);
    const rectOf = (expression) => evalJS('(() => { const el = ' + expression + '; if (!el) return null; el.scrollIntoView({block:"center"}); const r = el.getBoundingClientRect(); return {x:r.left+r.width/2, y:r.top+r.height/2, w:r.width, h:r.height, text:(el.textContent||"").trim()}; })()');
    const clickPoint = async (point) => {
      await call('Input.dispatchMouseEvent', { type: 'mouseMoved', x: point.x, y: point.y });
      await call('Input.dispatchMouseEvent', { type: 'mousePressed', button: 'left', clickCount: 1, x: point.x, y: point.y });
      await call('Input.dispatchMouseEvent', { type: 'mouseReleased', button: 'left', clickCount: 1, x: point.x, y: point.y });
      await pause(120);
    };
    const clickSelector = async (selector) => {
      const point = await rectOf('document.querySelector(' + JSON.stringify(selector) + ')');
      if (!point) throw new Error('Selector not found: ' + selector);
      await clickPoint(point);
    };
    const shot = async (name) => {
      const screenshot = await call('Page.captureScreenshot', { format: 'png', fromSurface: true });
      fs.writeFileSync(path.join(out, name), Buffer.from(screenshot.data, 'base64'));
    };

    // Native EventSource receives full snapshots, including on reconnect.
    await call('Page.navigate', { url: messagesURL });
    const body = (id) => `document.querySelector('[data-message-id="${id}"] [data-message-body]')`;
    await waitJS(`${body('message-2')}?.innerText === ${JSON.stringify(history[1].text)}`, '历史对话');
    check('历史消息完整显示，操作员气泡靠右', await evalJS(
      `${body('message-1')}.getBoundingClientRect().x > ${body('message-2')}.getBoundingClientRect().x`,
    ), '操作员气泡在指挥官气泡右侧');
    // Transport provenance belongs to the existing details, not the chat header.
    const commanderRow = `${body('message-2')}.closest('article')`;
    check('消息头只显示参与者姓名，恢复角色头像并在详情保留节点', await evalJS(String.raw`(() => {
      const row = ${commanderRow};
      const detail = row.querySelector('details');
      const visibleText = row.innerText.replace(/\s+/g, '');
      return visibleText.includes('指挥官→操作员') && !visibleText.includes('声明署名') &&
        !visibleText.includes('fixture-ioa-node') &&
        detail.textContent.includes('fixture-ioa-node-123') &&
        Boolean(row.querySelector('svg.lucide-bot')) &&
        Boolean(${body('message-1')}.closest('article').querySelector('svg.lucide-user-round'));
    })()`));
    const noticeGroup = 'section[aria-label="项目对话"] details:has(> summary svg.lucide-server)';
    const groupExpr = `document.querySelector(${JSON.stringify(noticeGroup)})`;
    check('连续机械通知合为一组，默认折叠', await evalJS(
      `${groupExpr}?.open === false && ${groupExpr}.querySelector('summary').innerText.includes('机械通知 2 条')`,
    ), '一个关闭的通知分组');
    await clickSelector(noticeGroup + ' > summary');
    check('展开通知后保留两条原文', await evalJS(
      `${groupExpr}.open && ${groupExpr}.innerText.includes('通知原文一') && ${groupExpr}.innerText.includes('通知原文二')`,
    ), '两条原文可见');
    await clickSelector(noticeGroup + ' > summary');
    const reply = message('message-6', 'commander', 'operator', '👩🏽‍💻 这是一条逐步显示的回复。\n'.repeat(35));
    history.push(reply);
    streams.forEach(writeSnapshot);
    await waitJS(`Boolean(${body('message-6')}?.querySelector('[aria-hidden=true]'))`, '新回复逐步显示');
    await waitJS(`${body('message-6')}?.textContent === ${JSON.stringify(reply.text)} && !${body('message-6')}?.querySelector('[aria-hidden=true]')`, '回复全文');
    check('新回复增长后对话仍跟随底部', await evalJS(`(() => {
      const viewport = document.querySelector('[aria-label="对话记录"]');
      return viewport.scrollHeight - viewport.scrollTop - viewport.clientHeight < 3;
    })()`), '跟随最新回复');
    await evalJS('document.querySelector(\'[aria-label="对话记录"]\').scrollTop = 0');
    await waitText('回到最新');
    const nextReply = message('message-7', 'commander', 'operator', '阅读历史时的新回复。'.repeat(40));
    history.push(nextReply);
    streams.forEach(writeSnapshot);
    await waitText('1 条新消息');
    await waitJS(`${body('message-7')}?.textContent === ${JSON.stringify(nextReply.text)} && !${body('message-7')}?.querySelector('[aria-hidden=true]')`, '历史阅读时的新回复全文');
    check('阅读历史时保持滚动位置', await evalJS('document.querySelector(\'[aria-label="对话记录"]\').scrollTop === 0'), '保持在历史消息处');
    await shot('conversation.png');

    const caughtUp = message('message-8', 'commander', 'operator', '重连收到的历史。'.repeat(35));
    history.push(caughtUp);
    await clickSelector('button[aria-label="重新连接通信流"]');
    await waitJS(`Boolean(${body('message-8')})`, '重连后的消息');
    check('重连补齐的消息直接显示全文', await evalJS(
      `${body('message-8')}.textContent === ${JSON.stringify(caughtUp.text)} && !${body('message-8')}.querySelector('[aria-hidden=true]')`,
    ), '首次快照直接显示');
    await call('Emulation.setEmulatedMedia', { features: [{ name: 'prefers-reduced-motion', value: 'reduce' }] });
    const reducedMotion = message('message-9', 'commander', 'operator', '减少动态效果时直接阅读。'.repeat(35));
    history.push(reducedMotion);
    streams.forEach(writeSnapshot);
    await waitJS(`Boolean(${body('message-9')})`, '减少动态效果时收到新消息');
    check('减少动态效果时直接显示全文', await evalJS(
      `${body('message-9')}.textContent === ${JSON.stringify(reducedMotion.text)} && !${body('message-9')}.querySelector('[aria-hidden=true]')`,
    ), '实时消息无逐字效果');
    await call('Emulation.setDeviceMetricsOverride', { width: 390, height: 844, deviceScaleFactor: 1, mobile: true });
    await waitJS('window.innerWidth === 390', '窄屏通信布局');
    check('窄屏对话与输入框没有横向溢出', await evalJS(`(() => {
      const conversation = document.querySelector('section[aria-label="项目对话"]');
      return conversation.getBoundingClientRect().right <= window.innerWidth && conversation.scrollWidth <= conversation.clientWidth + 1;
    })()`), '宽度 390px');
    await shot('conversation-mobile.png');

    // The graph used to show the run alone, leaving the participant in IOA
    // impossible to identify from the selected intent.
    await call('Emulation.setDeviceMetricsOverride', { width: 1440, height: 1000, deviceScaleFactor: 1, mobile: false });
    history.push(
      message('message-10', 'pt_in_run_1', 'commander', '该执行者发出的消息'),
      message('message-11', 'commander', 'pt_in_run_1', '发给该执行者的消息'),
    );
    await call('Page.navigate', { url: origin + '/p/fixture/?view=graph#s%3Ain_run_1' });
    const executorCard = `document.querySelector('section[aria-label="执行者"]')`;
    const hasExecutor = `['意图 ID', '参与者 ID', 'pt_in_run_1', 'r_run_1', 'fixture-session'].every(value => ${executorCard}?.innerText.includes(value))
      && !${executorCard}.innerText.includes('pt_in_done_1')`;
    await waitJS(hasExecutor, '选中意图的执行者信息');
    check('同一张卡显示正确的意图、参与者、运行和会话', await evalJS(hasExecutor));
    await shot('graph-executor.png');
    // Selecting a node clicks outside the ledger. The next hover must still work.
    await clickSelector('main h1');
    const ledgerTrigger = 'document.querySelector(\'[data-testid="board-counts"] button\')';
    const ledgerPanel = 'document.querySelector(\'[data-testid="board-counts-panel"]\')';
    const ledgerVisible = `getComputedStyle(${ledgerPanel}).opacity === '1' && getComputedStyle(${ledgerPanel}).pointerEvents === 'auto'`;
    const ledgerHidden = `getComputedStyle(${ledgerPanel}).opacity === '0'`;
    const moveMouseTo = async expression => {
      const { x, y } = await rectOf(expression);
      await call('Input.dispatchMouseEvent', { type: 'mouseMoved', x, y });
    };
    await moveMouseTo(ledgerTrigger);
    await waitJS(ledgerVisible, '点击图谱其他位置后悬停打开账本');
    await moveMouseTo(ledgerPanel);
    check('鼠标移入账本明细时保持展开', await evalJS(ledgerVisible));
    await call('Input.dispatchKeyEvent', { type: 'keyDown', key: 'Escape', code: 'Escape', windowsVirtualKeyCode: 27 });
    await call('Input.dispatchKeyEvent', { type: 'keyUp', key: 'Escape', code: 'Escape', windowsVirtualKeyCode: 27 });
    await waitJS(ledgerHidden, 'Esc 收起账本');
    await moveMouseTo('document.querySelector("main h1")');
    await moveMouseTo(ledgerTrigger);
    await waitJS(ledgerVisible, '再次悬停展开账本');
    await moveMouseTo('document.querySelector("main h1")');
    await waitJS(ledgerHidden, '离开账本收起');
    check('账本在点击其他位置、悬停、Esc 和再次悬停之间正常切换', await evalJS(ledgerHidden));
    await evalJS(`${ledgerTrigger}.focus()`);
    await waitJS(ledgerVisible, '键盘聚焦账本时展开');
    check('键盘聚焦仍可查看账本', await evalJS(ledgerVisible));
    await evalJS(`${ledgerTrigger}.blur()`);
    await evalJS(`[...${executorCard}.querySelectorAll('button')].find(button => button.textContent.includes('查看通信')).click()`);
    await waitJS(`new URLSearchParams(location.search).get('participant') === 'pt_in_run_1'
      && Boolean(${body('message-10')}) && Boolean(${body('message-11')})`, '执行者收发对话');
    check('从图谱打开通信会筛出该执行者的双向消息', await evalJS(`!(${body('message-1')})`));
    const participantLink = '[data-participant-id="pt_in_run_1"] button';
    await waitJS(`Boolean(document.querySelector(${JSON.stringify(participantLink)}))`, '参与者名单加载');
    await clickSelector(participantLink);
    await waitJS(hasExecutor, '从通信回到对应意图');
    check('从通信参与者回到同一个图谱意图', await evalJS(hasExecutor));
    await evalJS(`[...${executorCard}.querySelectorAll('button')].find(button => button.textContent.includes('查看通信')).click()`);
    await waitText('显示全部参与者');
    await evalJS(`[...document.querySelectorAll('button')].find(button => button.textContent.trim() === '显示全部参与者').click()`);
    const allMessages = `!new URLSearchParams(location.search).has('participant') && Boolean(${body('message-1')})`;
    await waitJS(allMessages, '清除执行者筛选');
    check('清除执行者筛选后可查看完整对话', await evalJS(allMessages));

    const longLine = 'UnbrokenText'.repeat(85);
    const longURL = 'https://example.invalid/' + 'long-path-segment'.repeat(24);
    const wrappedReply = message('message-12', 'commander', 'operator', '中文段落：' + '连续中文内容'.repeat(55) + '\n\n  ' + longURL);
    const wrappedOutgoing = message('message-13', 'operator', 'commander', longLine + '\n  保留原有分行和缩进');
    history.push(wrappedReply, wrappedOutgoing);
    streams.forEach(writeSnapshot);
    await waitJS(`${body('message-13')}?.textContent === ${JSON.stringify(wrappedOutgoing.text)}`, '长消息夹具');
    for (const [width, height] of [[320, 568], [390, 844], [768, 1024], [1440, 1000], [2560, 1440]]) {
      await call('Emulation.setDeviceMetricsOverride', { width, height, deviceScaleFactor: 1, mobile: width < 768 });
      await waitJS(`window.innerWidth === ${width}`, `${width}px 布局`);
      const layout = await evalJS(`(() => {
        const viewport = document.querySelector('[aria-label="对话记录"]');
        const composer = document.querySelector('[data-directive-composer]');
        const send = [...composer.querySelectorAll('button')].find(button => button.textContent === '发给指挥官');
        const bubbles = [${body('message-12')}, ${body('message-13')}];
        const main = document.querySelector('main').getBoundingClientRect();
        const chat = viewport.closest('section').getBoundingClientRect();
        const participants = document.querySelector('[aria-label="参与者名单"]').closest('section').getBoundingClientRect();
        const lines = bubbles.map(bubble => {
          const range = document.createRange();
          range.selectNodeContents(bubble);
          return range.getClientRects().length;
        });
        return {
          bubblesFit: bubbles.every(bubble => bubble.scrollWidth <= bubble.clientWidth + 1 &&
            bubble.offsetWidth <= bubble.closest('article').clientWidth * 0.90 + 1),
          longBubbleWidth: bubbles[1].getBoundingClientRect().width,
          shortBubbleWidth: ${body('message-1')}.getBoundingClientRect().width,
          textPreserved: bubbles[0].textContent === ${JSON.stringify(wrappedReply.text)} && bubbles[1].textContent === ${JSON.stringify(wrappedOutgoing.text)},
          lines,
          horizontalOverflow: viewport.scrollWidth - viewport.clientWidth,
          sendBottom: Math.round(send.getBoundingClientRect().bottom),
          composerWidth: composer.getBoundingClientRect().width,
          viewportWidth: viewport.clientWidth,
          leftGutter: participants.left - main.left,
          rightGutter: main.right - chat.right,
          narrowestFilter: Math.min(...[...document.querySelectorAll('select[aria-label^="按"]')].map(select => select.clientWidth)),
          sidebarCollapsed: getComputedStyle(document.querySelector('button[aria-controls]:has(+ div [aria-label="参与者名单"])')).display !== 'none',
        };
      })()`);
      check(`${width}px 长消息在气泡内换行并保留原文`,
        layout.bubblesFit && layout.textPreserved && layout.lines.every(count => count > 3) && layout.horizontalOverflow <= 1, undefined, layout);
      check(`${width}px 对话和发送按钮在首屏内`, layout.sendBottom <= height + 1, undefined, layout);
      check(`${width}px 参与者侧栏按内容区宽度切换`, layout.sidebarCollapsed === (width < 768), undefined, layout);
      check(`${width}px 筛选项可读且输入框随对话宽度拉伸`, layout.narrowestFilter >= 48 && Math.abs(layout.composerWidth - layout.viewportWidth) <= 18, undefined, layout);
      if (width === 2560) {
        check('宽屏工作区填满两侧，长气泡拉伸且短气泡保持紧凑',
          layout.leftGutter >= 0 && layout.leftGutter <= 42 && layout.rightGutter <= 42 &&
          layout.longBubbleWidth >= 1100 && layout.shortBubbleWidth <= 320, undefined, layout);
      }
      if (width === 320 || width === 2560) {
        await evalJS(`(() => {
          const viewport = document.querySelector('[aria-label="对话记录"]');
          viewport.scrollTop = viewport.scrollHeight;
        })()`);
        await shot(`conversation-${width}.png`);
      }
    }

    for (const width of [320, 2560]) {
      await call('Emulation.setDeviceMetricsOverride', { width, height: width === 320 ? 568 : 1440, deviceScaleFactor: 1, mobile: width < 768 });
      for (const [route, title] of [['overview', '概览'], ['state&tab=state', '意图'], ['runs&tab=runs', '运行记录'], ['docs', '项目文档'], ['reports', '报告']]) {
        await evalJS(`history.pushState(null, '', ${JSON.stringify('?view=' + route)}); window.dispatchEvent(new PopStateEvent('popstate'))`);
        await waitJS(`document.querySelector('main h1')?.textContent === ${JSON.stringify(title)}`, title);
        const fits = await evalJS(`(() => {
          const main = document.querySelector('main');
          const header = main.querySelector('header');
          return main.getBoundingClientRect().right <= window.innerWidth + 1 &&
            header.scrollWidth <= header.clientWidth + 1 &&
            Boolean([...document.querySelectorAll('button')].some(button => button.textContent.trim() === '导航' && button.offsetWidth)) === (window.innerWidth < 1024);
        })()`);
        check(`${width}px ${title}页的共享导航和页头`, fits);
        if (width === 2560 && route === 'runs&tab=runs') {
          // A newer completed run must not push the older, still-live executor down.
          const list = 'document.querySelector(\'[aria-label="执行者与运行记录"]\')';
          await waitJS(`${list}?.querySelectorAll('li').length === 2`, '左侧运行分组');
          check('左侧正在运行的执行者排在较新的已完成分组前', await evalJS(
            `${list}.querySelector('li').textContent.includes(${JSON.stringify(participants[1].title)})`,
          ));
        }
      }
    }

    // Exercise the actual Canvas 2D paint path with two mapped intent nodes.
    // The app source has no test-only flag or synthetic message trigger.
    await call('Emulation.setDeviceMetricsOverride', { width: 1440, height: 900, deviceScaleFactor: 1, mobile: false });
    await call('Emulation.setEmulatedMedia', { features: [{ name: 'prefers-reduced-motion', value: 'no-preference' }] });
    await call('Page.addScriptToEvaluateOnNewDocument', { source: `(() => {
      const trace = window.messagePaint = { strokes: 0, arcs: 0 };
      const prototype = CanvasRenderingContext2D.prototype;
      for (const [method, field] of [['stroke', 'strokes'], ['quadraticCurveTo', 'arcs']]) {
        const draw = prototype[method];
        prototype[method] = function(...args) {
          if (this.canvas.dataset.testid === 'graph-canvas' && this.strokeStyle === '#a6ddff') trace[field]++;
          return draw.apply(this, args);
        };
      }
    })()` });
    const pairMessage = (id, text) => message(id, 'pt_in_run_1', 'pt_in_done_1', text);
    history.push(pairMessage('message-60', '归档中的消息。'));
    await call('Page.navigate', { url: origin + '/p/fixture/?view=graph' });
    await waitJS(`Number.parseInt(document.querySelector('[data-testid="graph-canvas"]')?.getAttribute('aria-label')) >= 3`, '消息涟漪的图谱节点');
    await pause(250);
    check('打开图谱时历史消息不产生涟漪', await evalJS('window.messagePaint.strokes === 0'));
    const fresh = pairMessage('message-61', '新增的离线示例消息。');
    history.push(fresh);
    streams.forEach(writeSnapshot);
    await waitJS('window.messagePaint.arcs >= 6', '冰蓝消息弧线');
    await shot('graph-message-pulse.png');
    await pause(850);
    await evalJS('window.messagePaint.strokes = 0; window.messagePaint.arcs = 0');
    fresh.status = 'delivered';
    streams.forEach(writeSnapshot);
    await pause(250);
    check('回执更新不会再次播放消息', await evalJS('window.messagePaint.strokes === 0'));

    await call('Emulation.setEmulatedMedia', { features: [{ name: 'prefers-reduced-motion', value: 'reduce' }] });
    // The media query change reaches React on the next rendering opportunity.
    // Wait for the setting before emitting the message whose paint we inspect.
    await evalJS('new Promise(resolve => requestAnimationFrame(() => requestAnimationFrame(resolve)))');
    history.push(pairMessage('message-62', '减少动态效果时提示消息。'));
    streams.forEach(writeSnapshot);
    await waitJS('window.messagePaint.strokes > 0', '减少动态效果的静态端点');
    check('减少动态效果时只突出端点', await evalJS('window.messagePaint.arcs === 0'));
    check('无浏览器运行时异常', errors.length === 0, [], errors);
    for (const { name } of checks) process.stdout.write('PASS ' + name + '\n');
  } finally {
    if (ws) ws.close();
    fixtureServer.closeAllConnections();
    fixtureServer.close();
    stopChrome(chrome);
  }
})().catch((e) => {
  process.stderr.write(e.stack + '\n');
  process.exitCode = 1;
});
