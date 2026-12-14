// Offline acceptance for project navigation, aliases, tab and scroll memory.
// Synthetic responses and the embedded bundle only.
// Run with node scripts/acceptance/nav-ui.cjs; SAKER_CHROME overrides Chrome.
const fs = require('node:fs');
const path = require('node:path');
const { spawn } = require('node:child_process');
const assert = require('node:assert/strict');

const root = path.resolve(__dirname, '../..');
const out = path.join(root, '.build/ui-qa');
const staticRoot = path.join(root, 'internal/web');
fs.mkdirSync(out, { recursive: true });

const pageURL = 'http://saker.test/p/fixture/?view=messages';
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

function pngSize(buffer) {
  if (buffer.length < 24 || buffer.toString('ascii', 1, 4) !== 'PNG') return null;
  return { width: buffer.readUInt32BE(16), height: buffer.readUInt32BE(20) };
}

// ---- mocked HTTP -----------------------------------------------------------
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

const INLINE_ROUTES = {
  '/api/projects': { projects: [{ id: 'fixture', name: '离线导航示例' }] },
  '/p/fixture/api/board': { case: 'fixture', project_paused: true, decider: { enabled: false, paused: true }, facts: { total: 0 }, evidence: 0, intents: { total: 0, running: 0 }, runs: { total: 0 }, goals: { total: 0, open: [] }, frontier: [], playbooks: {}, running_intents: [] },
  '/p/fixture/api/participants': { participants: [] },
  '/p/fixture/api/messages': { messages: [] },
  '/p/fixture/api/workers': { workers: [] },
  '/p/fixture/api/runs': { runs: [] },
  '/p/fixture/api/ioa/events': { records: [], sessions: {}, participants: {} },
  '/p/fixture/api/peers': { mode: 'open', peer_policy: { allow: [] } },
  '/p/fixture/api/premise-policy': { premise_policy: 'verified_only', effective: 'verified_only' },
  '/p/fixture/api/focus': {
    intent_id: '',
    layer: 'focus',
    facts: [],
    hot: 0,
    warm: 0,
    cold: 0,
    index_query: '',
    cold_query: '',
    fact_query: '',
    premises: '',
    experience_query: '',
    total: 0,
    has_more: false,
    snapshot_version: { epoch: 'fixture', seq: 7 },
  },
  '/p/fixture/api/intents': { intents: [], total: 0, has_more: false, snapshot_version: { epoch: 'fixture', seq: 7 } },
  // Enough evidence rows to make the evidence page taller than the viewport so
  // the scroll-memory check has something to scroll.
  '/p/fixture/api/evidence': {
    total: 80, total_bytes: 85080,
    evidence: Array.from({ length: 80 }, (_, i) => ({
      id: 'ev_' + String(i).padStart(3, '0'),
      uri: 'evidence/fixture/file-' + String(i).padStart(3, '0') + '.txt',
      name: 'file-' + String(i).padStart(3, '0') + '.txt',
      mime: 'text/plain',
      size: 1024 + i,
      intent_id: 'intent_in_1', run_id: 'r_fixture',
      created_at: '2026-11-12T10:' + String(i % 60).padStart(2, '0') + ':00+08:00',
    })),
  },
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
  if (INLINE_ROUTES[url.pathname]) {
    return {
      code: 200,
      type: 'application/json; charset=utf-8',
      body: Buffer.from(JSON.stringify(INLINE_ROUTES[url.pathname])),
    };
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

(async () => {
  const checks = [];
  const check = (name, passed, expected, actual) =>
    checks.push({ name, passed: Boolean(passed), expected, actual });

  let ws;
  try {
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
    const errors = [];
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
      if (msg.method === 'Fetch.requestPaused') {
        const { requestId, request } = msg.params;
        let response;
        try {
          response = mockedResponse(new URL(request.url));
        } catch (e) {
          errors.push('mock failed for ' + request.url + ': ' + e.message);
          response = { code: 500, type: 'text/plain', body: Buffer.from('mock failed') };
        }
        try {
          await call('Fetch.fulfillRequest', {
            requestId,
            responseCode: response.code,
            responseHeaders: [{ name: 'Content-Type', value: response.type }],
            body: response.body.toString('base64'),
          });
        } catch (e) {
          errors.push(e.message);
        }
      }
    });

    await call('Page.enable');
    await call('Runtime.enable');
    await call('Fetch.enable', { patterns: [{ urlPattern: '*' }] });
    await call('Emulation.setDeviceMetricsOverride', { width: 1440, height: 1000, deviceScaleFactor: 1, mobile: false });

    const evalJS = async (expression) =>
      (await call('Runtime.evaluate', { expression, returnByValue: true, awaitPromise: true })).result.value;
    const waitJS = async (expression, label) => {
      for (let i = 0; i < 150; i++) {
        if (await evalJS(expression)) return;
        await pause(100);
      }
      throw new Error('Timed out waiting for ' + label + ' / errors=' + JSON.stringify(errors.slice(-4)) + ' / body=' + (await evalJS('document.body.innerText')).slice(0, 300));
    };
    const shot = async (name) => {
      const data = await call('Page.captureScreenshot', { format: 'png', captureBeyondViewport: false });
      const buffer = Buffer.from(data.data, 'base64');
      fs.writeFileSync(path.join(out, name), buffer);
      return { path: '.build/ui-qa/' + name, bytes: buffer.length, size: pngSize(buffer) };
    };

    // ---- the rail ---------------------------------------------------------
    await call('Page.navigate', { url: pageURL });
    await waitJS('Boolean(document.querySelector(\'nav[aria-label="项目导航"]\'))', '项目导航 nav');
    await waitJS('document.querySelectorAll(\'nav[aria-label="项目导航"] button\').length >= 12', '侧栏按钮');
    await pause(500);

    const rail = await evalJS(`(() => {
      const nav = document.querySelector('nav[aria-label="项目导航"]');
      const groups = [...nav.children].map((group) => {
        const labelNode = group.querySelector(':scope > div:first-child');
        const items = [...group.querySelectorAll('.saker-nav-item')].map((b) => {
          const span = b.querySelector('span');
          return {
            // Accessible name = the label span (a badge would be a separate span).
            name: (span ? span.innerText : b.innerText).trim(),
            text: b.innerText.trim(),
            current: b.getAttribute('aria-current') === 'page',
          };
        });
        return { label: labelNode ? labelNode.innerText.trim() : '', items };
      });
      return {
        groups,
        bodyText: document.body.innerText,
        active: (nav.querySelector('button[aria-current="page"] span') || {}).innerText || '',
      };
    })()`);

    const groupLabels = rail.groups.map((g) => g.label);
    const section = (label) => {
      const g = rail.groups.find((x) => x.label === label);
      return g ? g.items.map((i) => i.name) : [];
    };
    const allItems = rail.groups.flatMap((g) => g.items.map((i) => i.name));

    const expectedGroups = {
      '项目现场': ['概览', '图谱', '项目文档', '通信'],
      '意图与执行': ['意图', '执行者', '运行记录', '外部动作', '焦点'],
      '发现与证据': ['证据', '战场知识', '报告'],
      '指挥与环境': ['决策', '访问与交接', '执行环境'],
    };
    check('侧栏分组顺序', JSON.stringify(groupLabels) === JSON.stringify(Object.keys(expectedGroups)), Object.keys(expectedGroups), groupLabels);
    for (const [label, names] of Object.entries(expectedGroups)) {
      check(label, JSON.stringify(section(label)) === JSON.stringify(names), names, section(label));
    }
    const merged = ['协作', '资产', 'HTTP 流量', '执行', '工具与能力', '终端', 'REPL', '记忆'];
    check(
      '子页不重复占用一级入口',
      merged.every((name) => !allItems.includes(name)),
      '不含 ' + merged.join('/'),
      allItems.filter((name) => merged.includes(name)),
    );
    check('当前页「通信」在侧栏高亮', rail.active === '通信', '通信', rail.active);

    const navShot = await shot('nav-order.png');
    check('截图 1440x1000 且非空白', Boolean(navShot.size && navShot.size.width === 1440 && navShot.size.height === 1000 && navShot.bytes > 20000), '1440x1000 / > 20KB', [navShot.size, navShot.bytes]);

    // ---- old deep links resolve to the merged group + tab -------------------
    const checkAlias = async (path, expected) => {
      try {
        await call('Page.navigate', { url: 'http://saker.test/p/fixture/' + path });
        await waitJS('Boolean(document.querySelector(\'nav [aria-current="page"]\'))', 'active page ' + path);
        await waitJS(
          'new URL(location.href).searchParams.get("view") === ' + JSON.stringify(expected.view),
          'canonical view ' + path,
        );
        await pause(250);
        const state = await evalJS(`(() => {
          const u = new URL(location.href);
          const nav = document.querySelector('nav[aria-label="项目导航"]');
          const active = (nav.querySelector('button[aria-current="page"] span') || {}).innerText || '';
          const tab = document.querySelector('[data-testid="view-tabs"] [aria-selected="true"]');
          return { view: u.searchParams.get('view'), tab: u.searchParams.get('tab'), active, tabId: tab ? tab.getAttribute('data-testid') : null };
        })()`);
        check(
          `旧深链 ${path} → ${expected.view} 的 ${expected.tab} 标签`,
          state.view === expected.view &&
            state.tab === expected.tab &&
            state.active === expected.active &&
            state.tabId === (expected.nested ? 'tab-' + expected.tab : null),
          { view: expected.view, tab: expected.tab, active: expected.active, tabId: expected.nested ? 'tab-' + expected.tab : null },
          state,
        );
      } catch (e) {
        check(
          `旧深链 ${path} → ${expected.view} 的 ${expected.tab} 标签`,
          false,
          { view: expected.view, tab: expected.tab, active: expected.active },
          { error: e.message, runtimeErrors: errors.slice(-5), body: await evalJS('document.body.innerText.slice(0, 200)') },
        );
      }
    };
    await checkAlias('?view=workers', { view: 'runs', tab: 'workers', active: '执行者' });
    await checkAlias('?view=traffic', { view: 'evidence', tab: 'traffic', active: '证据', nested: true });
    await checkAlias('?view=focus', { view: 'state', tab: 'focus', active: '焦点' });

    // ---- 跳转跳回：标签记忆 + Page 滚动位置 ---------------------------------
    const base = 'http://saker.test/p/fixture/';
    const clickRail = async (label) => {
      await evalJS(`(() => { const nav = document.querySelector('nav[aria-label="项目导航"]'); const b = [...nav.querySelectorAll('button')].find((x) => x.textContent.trim() === ${JSON.stringify(label)}); if (!b) throw Error('missing rail ' + ${JSON.stringify(label)}); b.click(); })()`);
    };
    // Siblings sharing a URL group must not restore each other's remembered tab.
    for (const [label, tab] of [['执行者', 'workers'], ['运行记录', 'runs'], ['意图', 'state'], ['执行者', 'workers']]) {
      await clickRail(label);
      await waitJS(`document.querySelector('main h1')?.textContent === ${JSON.stringify(label)}`, label);
      const selected = await evalJS('new URL(location.href).searchParams.get("tab")');
      check(label + ' 直接打开对应页面', selected === tab, tab, selected);
    }
    await clickRail('通信');
    await waitJS(`document.querySelector('main h1')?.textContent === '通信'`, 'messages');
    await checkAlias('?view=runs', { view: 'runs', tab: 'runs', active: '运行记录' });
    await call('Page.navigate', { url: base + '?view=traffic' });
    await waitJS(`!!document.querySelector('aside [data-testid="tab-traffic"][aria-selected="true"]')`, 'traffic');
    await clickRail('执行者');
    await waitJS(`document.querySelector('main h1')?.textContent === '执行者'`, 'workers');
    await clickRail('证据');
    await waitJS(`!!document.querySelector('aside [data-testid="tab-traffic"][aria-selected="true"]')`, 'remembered evidence child');
    await evalJS(`document.querySelector('[aria-label="收起侧栏"]').click()`);
    await waitJS(`!!document.querySelector('[role="tablist"][aria-orientation="horizontal"]')`, 'compact tabs');
    await evalJS(`document.querySelector('[aria-label="展开侧栏"]').click()`);
    await waitJS(`!!document.querySelector('aside [role="tablist"][aria-orientation="vertical"]')`, 'expanded tabs');
    check('切换侧栏宽度保留唯一的子页导航', await evalJS(`document.querySelectorAll('[role="tablist"]').length === 1`), 1, await evalJS(`document.querySelectorAll('[role="tablist"]').length`));

    await call('Page.navigate', { url: base + '?view=evidence&tab=evidence' });
    await waitJS('Boolean(document.querySelector(\'[data-testid="page-scroll"]\'))', 'evidence scroll body');
    await waitJS(`document.querySelectorAll('[aria-label="证据文件"] li').length === 80`, 'evidence rows');
    const scrollInfo = await evalJS(`(() => {
      const el = document.querySelector('[data-testid="page-scroll"]');
      const before = { clientHeight: el.clientHeight, scrollHeight: el.scrollHeight };
      el.scrollTop = 420;
      el.dispatchEvent(new Event('scroll'));
      return { ...before, set: el.scrollTop };
    })()`);
    await pause(250);
    await call('Page.navigate', { url: base + '?view=messages' });
    await waitJS('Boolean(document.querySelector(\'nav[aria-label="项目导航"]\'))', 'messages nav');
    await pause(200);
    await call('Page.navigate', { url: base + '?view=evidence&tab=evidence' });
    await waitJS('Boolean(document.querySelector(\'[data-testid="page-scroll"]\'))', 'evidence scroll body again');
    await pause(400);
    const restored = await evalJS('document.querySelector(\'[data-testid="page-scroll"]\').scrollTop');
    check(
      '跳转离开再回到「证据」恢复滚动位置',
      scrollInfo.scrollHeight > scrollInfo.clientHeight + 40 && restored > 200,
      '返回后 scrollTop > 200（页面可滚动）',
      { ...scrollInfo, restored },
    );
    check('无浏览器运行时异常', errors.length === 0, [], errors);

    const dump = [];
    dump.push('项目侧栏顺序离线 mock 快照（headless Chrome 1440x1000）');
    dump.push('URL: ' + pageURL);
    dump.push('');
    rail.groups.forEach((g) => {
      dump.push(g.label + '（' + g.items.length + '）: ' + g.items.map((i) => i.name).join(' / '));
    });
    fs.writeFileSync(path.join(out, 'nav-order-dom.txt'), dump.join('\n') + '\n', 'utf8');

    const result = {
      pageURL,
      checks,
      passed: checks.every((c) => c.passed),
      screenshots: [navShot],
      groups: rail.groups.map((g) => ({ label: g.label, items: g.items.map((i) => i.name) })),
      active: rail.active,
      domDump: '.build/ui-qa/nav-order-dom.txt',
      runtimeErrors: errors,
    };
    const lines = [
      '页面: ' + pageURL,
      ...checks.map((c) => (c.passed ? 'PASS ' : 'FAIL ') + c.name),
      '',
      ...rail.groups.map((g) => g.label + ': ' + g.items.map((i) => i.name).join(' / ')),
      '',
      '截图:',
      ...result.screenshots.map((s) => '  ' + s.path + ' ' + (s.size ? s.size.width + 'x' + s.size.height : '?') + ' ' + s.bytes + 'B'),
      'DOM: .build/ui-qa/nav-order-dom.txt',
    ];
    process.stdout.write(lines.join('\n') + '\n\n');
    process.stdout.write(JSON.stringify(result, null, 2) + '\n');
    assert.ok(result.passed, '侧栏顺序验收未通过: ' + JSON.stringify(checks.filter((c) => !c.passed)));
  } finally {
    if (ws) ws.close();
    stopChrome(chrome);
  }
})().catch((e) => {
  process.stderr.write(e.stack + '\n');
  process.exitCode = 1;
});
