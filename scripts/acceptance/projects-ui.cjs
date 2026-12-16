// Offline project-list and deletion regression. All requests use synthetic fixtures;
// no Saker service, real projects, tools or credentials are touched.
const fs = require('node:fs');
const path = require('node:path');
const { spawn } = require('node:child_process');
const assert = require('node:assert/strict');
const root = path.resolve(__dirname, '../..');
const webRoot = path.resolve(process.env.SAKER_PROJECTS_WEB || path.join(root, 'internal/web/static'));
const out = path.join(root, '.build/ui-qa'); fs.mkdirSync(out, { recursive: true });
const profile = fs.mkdtempSync(path.join(out, 'projects-chrome-'));
const chrome = spawn(process.env.SAKER_CHROME || 'C:/Program Files/Google/Chrome/Application/chrome.exe', ['--headless=new', '--disable-gpu', '--no-first-run', '--no-default-browser-check', '--remote-debugging-port=0', '--remote-debugging-address=127.0.0.1', '--user-data-dir=' + profile, 'about:blank'], { windowsHide: true, stdio: 'ignore' });
const pause = ms => new Promise(resolve => setTimeout(resolve, ms));
const projects = ['第一个项目', '第二个项目'].map((name, i) => ({ id: 'p' + i, name, scope: i ? 'portal.example.test' : undefined, running: 0, intents: 0, facts: 0, evidence: 0, created: '2026-11-12', max_runs_effective: 4 }));
let holdReads = false, reads = [], deletes = [], failures = false;
// ---- export/import receipt fixtures (docs/07 §3) ----
// Synthetic manifest only: these tests never build or read a real .sakerproj.
const exportProjectFixture = { id: 'p_export', name: '导出项目', scope: 'export.example.test', running: 0, intents: 2, facts: 3, evidence: 4, runs: 1, created: '2026-11-12', max_runs_effective: 4 };
const exportPackage = 'p_export-20261216-080000.sakerproj';
const exportManifest = {
  format: 'saker-project', version: 1, exported_at: '2026-12-16T08:00:00Z', source_version: 'fixture',
  project: { id: 'p_export', name: '导出项目', created: '2026-11-12T00:00:00Z', schema_version: 1 },
  counts: { intents: 2, facts: 3, evidence: 4, runs: 1, files: 9, bytes: 2048 },
  files: [{ path: 'project.json', size: 100, sha256: '0'.repeat(64) }],
  missing: ['in_1/gone.txt', 'cases/in_2/lost.bin'],
};
const importedProject = { id: 'p_imported', name: '导入项目', scope: 'imported.example.test', running: 0, intents: 1, facts: 2, evidence: 3, created: '2026-11-13', max_runs_effective: 4 };
const importManifest = {
  format: 'saker-project', version: 1, exported_at: '2026-12-16T09:30:00Z', source_version: 'fixture',
  project: { id: 'p_imported', name: '导入项目', created: '2026-11-13T00:00:00Z', schema_version: 1 },
  counts: { intents: 1, facts: 2, evidence: 3, runs: 0, files: 7, bytes: 1024 },
  files: [{ path: 'project.json', size: 100, sha256: '1'.repeat(64) }],
  missing: ['in_9/gone.txt'],
};
const transferBoard = {
  scope: 'imported.example.test', project_paused: true, project_pause_kind: 'manual_pause',
  decider: { enabled: false, paused: true, paused_reason: '隔离验收：导入后暂停' },
  running_intents: [], intents: { total: 0, running: 0 }, facts: { total: 0 },
  goals: { total: 0, open: [], closed: 0 }, runs: { total: 0 }, recent_facts: [], open: [], running: [],
  frontier: [], operator_frontier: [], pulse: [], alerts: [], generated_at: '2026-12-16T09:30:00Z',
};
let exportRequests = [], exportDownloads = [], importRequests = [], importFailure = null;
async function api(url, request) {
  if (url.pathname === '/api/projects') {
    const snapshot = structuredClone(projects);
    if (holdReads) return new Promise(resolve => reads.push({ snapshot, resolve }));
    return { projects: snapshot };
  }
  if (request.method === 'DELETE' && url.pathname.startsWith('/api/projects/')) {
    const id = url.pathname.split('/').at(-1);
    assert.equal(url.searchParams.get('confirm'), id);
    await new Promise(resolve => deletes.push({ id, resolve }));
    if (failures) return { code: 409, value: { error: '还有运行没收尾，稍后重试' } };
    projects.splice(projects.findIndex(p => p.id === id), 1);
    return { deleted: id, vulns_kept: 0, projects: projects.length };
  }
  if (request.method === 'POST' && url.pathname === '/api/projects/p_export/export') {
    exportRequests.push(url.pathname);
    return { value: { name: exportPackage, url: '/api/exports/' + exportPackage, size: 4096, manifest: exportManifest } };
  }
  if (request.method === 'POST' && url.pathname === '/api/projects/import') {
    importRequests.push({ method: request.method });
    if (importFailure) return { code: 400, value: { error: importFailure } };
    if (projects.includes(importedProject)) return { code: 201, value: { project: { ...importedProject, id: 'p_quota' }, manifest: importManifest } };
    projects.push(importedProject);
    return { code: 201, value: { project: importedProject, manifest: importManifest } };
  }
  // The imported project's own page reads these after the full navigation; the
  // rest of the project API defaults to {} below.
  if (url.pathname === '/p/p_imported/api/board') return { value: transferBoard };
  if (url.pathname === '/p/p_imported/api/operator-inbox') {
    return { value: { authorization: [], handoff: [], acceptance: [], warnings: [], total: 0 } };
  }
  return {};
}
(async () => {
  let ws;
  try {
    const portFile = path.join(profile, 'DevToolsActivePort');
    for (let i = 0; i < 100 && !fs.existsSync(portFile); i++) await pause(100);
    const port = Number(fs.readFileSync(portFile, 'utf8').split('\n')[0]);
    const pages = await (await fetch('http://127.0.0.1:' + port + '/json/list')).json();
    ws = new WebSocket(pages.find(p => p.type === 'page').webSocketDebuggerUrl);
    await new Promise((resolve, reject) => { ws.addEventListener('open', resolve, { once: true }); ws.addEventListener('error', reject, { once: true }); });
    let seq = 0; const pending = new Map(), errors = [], checks = [];
    const call = (method, params = {}) => new Promise((resolve, reject) => {
      const id = ++seq, timer = setTimeout(() => { pending.delete(id); reject(new Error('CDP timeout ' + method)); }, 8000);
      pending.set(id, { resolve: value => { clearTimeout(timer); resolve(value); }, reject }); ws.send(JSON.stringify({ id, method, params }));
    });
    ws.addEventListener('message', async event => {
      const msg = JSON.parse(event.data);
      if (msg.id) { const p = pending.get(msg.id); if (p) { pending.delete(msg.id); msg.error ? p.reject(new Error(JSON.stringify(msg.error))) : p.resolve(msg.result); } return; }
      if (msg.method === 'Runtime.exceptionThrown') errors.push(msg.params.exceptionDetails.exception?.description || msg.params.exceptionDetails.text);
      if (msg.method === 'Fetch.requestPaused') {
        const { requestId, request } = msg.params, url = new URL(request.url); let body, type = 'application/json', code = 200;
        try {
          if (url.pathname.startsWith('/api/exports/')) {
            // The export button hands this URL to the browser; answer as an
            // attachment so the page stays put (the receipt is what we assert).
            exportDownloads.push(url.pathname);
            await call('Fetch.fulfillRequest', { requestId, responseCode: 200, responseHeaders: [{ name: 'Content-Type', value: 'application/zip' }, { name: 'Content-Disposition', value: 'attachment; filename="' + exportPackage + '"' }], body: Buffer.from('PK\u0003\u0004fixture').toString('base64') });
            return;
          } else if (url.pathname.startsWith('/static/')) {
            const file = path.join(webRoot, url.pathname.slice('/static/'.length));
            body = fs.readFileSync(file); type = file.endsWith('.js') ? 'text/javascript' : file.endsWith('.css') ? 'text/css' : 'application/octet-stream';
          } else if (url.pathname.includes('/api/')) { const result = await api(url, request); code = result.code || 200; body = Buffer.from(JSON.stringify(result.value || result)); }
          else { body = fs.readFileSync(path.join(webRoot, 'index.html')); type = 'text/html'; }
          await call('Fetch.fulfillRequest', { requestId, responseCode: code, responseHeaders: [{ name: 'Content-Type', value: type }], body: body.toString('base64') });
        } catch (e) { errors.push(e.message); }
      }
    });
    await call('Page.enable'); await call('Runtime.enable'); await call('Fetch.enable', { patterns: [{ urlPattern: '*' }] });
    const evaluate = async expression => {
      const result = await call('Runtime.evaluate', { expression, returnByValue: true, awaitPromise: true });
      if (result.exceptionDetails) throw new Error(result.exceptionDetails.exception?.description || result.exceptionDetails.text);
      return result.result.value;
    };
    const wait = async expression => { for (let n = 0; n < 100; n++) { if (await evaluate(expression)) return; await pause(50); } throw new Error('Timed out: ' + expression + '\n' + await evaluate('document.body.innerText')); };
    const text = value => wait('document.body.innerText.includes(' + JSON.stringify(value) + ')');
    const click = async label => evaluate(`(()=>{const b=[...document.querySelectorAll('button')].find(b=>b.getClientRects().length&&(b.textContent.trim()===${JSON.stringify(label)}||b.getAttribute('aria-label')===${JSON.stringify(label)}));if(!b)throw Error('Missing button '+${JSON.stringify(label)});b.click()})()`);
    const check = (name, passed, actual) => { checks.push({ name, passed, ...(actual === undefined ? {} : { actual }) }); assert.ok(passed, name + ': ' + JSON.stringify(actual)); };
    const shot = async name => { const s = await call('Page.captureScreenshot', { format: 'png', captureBeyondViewport: false }); fs.writeFileSync(path.join(out, name + '.png'), Buffer.from(s.data, 'base64')); };
    const rowExists = id => `!![...document.querySelectorAll('[aria-label="项目列表"] li')].find(r=>r.textContent.includes('${id}'))`;
    await call('Emulation.setDeviceMetricsOverride', { width: 1440, height: 1000, deviceScaleFactor: 1, mobile: false });
    await call('Page.navigate', { url: 'http://saker.test/g/?view=projects' }); await text('第一个项目');
    const searchBox = `document.querySelector('input[aria-label="搜索项目"]')`;
    for (const [field, query] of [['name', '第二个'], ['ID', ' P1 '], ['scope', 'PORTAL.EXAMPLE.TEST']]) {
      await evaluate(`${searchBox}.focus()`);
      await call('Input.insertText', { text: query });
      await wait(`${rowExists('p1')} && !${rowExists('p0')}`);
      check(`search matches project ${field} and announces the result count`, await evaluate(`Array.from(document.querySelectorAll('[role="status"]')).some(node => node.textContent === '找到 1 个项目')`));
      await click('清空项目搜索');
      await wait(`${rowExists('p0')} && ${rowExists('p1')}`);
    }
    await call('Input.insertText', { text: '无匹配' });
    await text('没有匹配的项目');
    check('unmatched search is distinct from an empty project list', await evaluate(`!${rowExists('p0')} && !${rowExists('p1')} && !document.body.innerText.includes('还没有项目')`));
    await click('清空项目搜索');
    check('clearing search restores both projects and keyboard focus', await evaluate(`${rowExists('p0')} && ${rowExists('p1')} && document.activeElement === ${searchBox}`));

    await click('删除项目「第一个项目」'); await text('确认删除');
    check('confirmation starts on cancel and sends no deletion', deletes.length === 0 && await evaluate(`document.activeElement.id==='cancel-project-deletion'`));
    check('shared tool lifetime is explained', await evaluate(`document.querySelector('[role=dialog]').textContent.includes('全局安装的共享工具会保留')`));
    const cancelPosition = await evaluate(`(()=>{const r=document.getElementById('cancel-project-deletion').getBoundingClientRect();return {x:r.x+r.width/2,y:r.y+r.height/2}})()`);
    await call('Input.dispatchMouseEvent', { type: 'mouseMoved', ...cancelPosition });
    await call('Input.dispatchMouseEvent', { type: 'mousePressed', button: 'left', clickCount: 1, ...cancelPosition });
    await pause(130);
    check('buttons animate a press without shifting layout', await evaluate(`(()=>{const s=getComputedStyle(document.getElementById('cancel-project-deletion'));return Number(s.scale)<1&&s.transitionProperty.includes('scale')})()`));
    await call('Input.dispatchMouseEvent', { type: 'mouseReleased', button: 'left', clickCount: 1, ...cancelPosition });
    await wait(`!document.querySelector('[role=dialog]')`); check('cancel preserves project', await evaluate(rowExists('p0')));

    holdReads = true; await click('刷新项目列表');
    await wait(`document.querySelector('button[aria-label="刷新项目列表"]').disabled`);
    check('refresh has immediate busy feedback', await evaluate(`document.querySelector('button[aria-label="刷新项目列表"] svg').classList.contains('motion-safe:animate-spin')`));
    await click('删除项目「第一个项目」'); await text('确认删除');
    await evaluate(`(()=>{const b=[...document.querySelectorAll('[role=dialog] button')].find(b=>b.textContent==='确认删除');b.click();b.click()})()`);
    await text('正在删除项目…');
    await pause(100); check('rapid clicks send one mutation', deletes.length === 1, deletes.length);
    check('pending progress is indeterminate and animated', await evaluate(`(()=>{const p=document.querySelector('[role=progressbar]');return !!p&&!p.hasAttribute('aria-valuenow')&&getComputedStyle(p.firstElementChild).animationName==='saker-progress'})()`));
    await call('Input.dispatchKeyEvent', { type: 'keyDown', key: 'Escape', code: 'Escape', windowsVirtualKeyCode: 27 });
    await call('Input.dispatchKeyEvent', { type: 'keyUp', key: 'Escape', code: 'Escape', windowsVirtualKeyCode: 27 });
    await call('Input.dispatchMouseEvent', { type: 'mousePressed', button: 'left', clickCount: 1, x: 10, y: 10 });
    await call('Input.dispatchMouseEvent', { type: 'mouseReleased', button: 'left', clickCount: 1, x: 10, y: 10 });
    check('pending cannot be dismissed by Escape or backdrop', await evaluate(`!!document.querySelector('[role=progressbar]')&&getComputedStyle(document.querySelector('[role=dialog]>button:last-child')).display==='none'`));
    await shot('projects-delete-progress-desktop');
    deletes[0].resolve(); await text('项目已删除');
    check('confirmed deletion updates table before refresh resolves', !await evaluate(rowExists('p0')) && await evaluate(rowExists('p1')));
    check('sidebar immediately moves to remaining project', await evaluate(`!!document.querySelector('button[aria-label="进入项目 · 第二个项目"]')`));
    check('success waits for the server and replaces the progress bar', !await evaluate(`!!document.querySelector('[role=progressbar]')`));
    reads[0].resolve({ projects: reads[0].snapshot }); await pause(100);
    check('late pre-delete response cannot restore the deleted row', !await evaluate(rowExists('p0')));
    for (let i = 0; i < 100 && reads.length < 2; i++) await pause(50);
    reads[1].resolve({ code: 503, value: { error: '列表暂时不可用' } }); await text('列表暂时不可用');
    check('failed background refresh preserves confirmed deletion', !await evaluate(rowExists('p0')) && await evaluate(rowExists('p1')));
    await shot('projects-delete-success'); await click('完成');

    failures = true; holdReads = false;
    await call('Emulation.setDeviceMetricsOverride', { width: 390, height: 844, deviceScaleFactor: 1, mobile: true });
    await wait(`innerWidth === 390`);
    check('mobile shell uses the full viewport width', await evaluate(`document.querySelector('main').getBoundingClientRect().width === innerWidth`));
    await click('打开导航');
    await wait(`!!document.querySelector('[role="dialog"] nav[aria-label="全局导航"]')`);
    await click('项目');
    await wait(`!document.querySelector('[role="dialog"]') && document.activeElement.getAttribute('aria-label') === '打开导航'`);
    check('mobile navigation restores focus to its trigger', await evaluate(rowExists('p1')));
    await click('删除项目「第二个项目」'); await click('确认删除'); await text('正在删除项目…');
    await call('Emulation.setEmulatedMedia', { features: [{ name: 'prefers-reduced-motion', value: 'reduce' }] });
    check('reduced motion keeps a static visible progress bar', await evaluate(`getComputedStyle(document.querySelector('[role=progressbar]>div')).animationName==='none'`));
    check('mobile progress dialog fits the viewport', await evaluate(`(()=>{const r=document.querySelector('[role=dialog]').getBoundingClientRect();return r.left>=0&&r.right<=innerWidth&&document.documentElement.scrollWidth<=innerWidth})()`));
    await shot('projects-delete-progress-mobile'); deletes[1].resolve(); await text('删除失败：');
    check('failed deletion preserves row and offers retry', await evaluate(rowExists('p1')) && await evaluate(`document.querySelector('[role=dialog] [role=alert]').textContent.includes('还有运行没收尾')`));
    await shot('projects-delete-error-mobile'); failures = false;
    await click('重试删除'); await text('正在删除项目…'); deletes[2].resolve(); await text('项目已删除');
    check('retry succeeds without a page reload', !await evaluate(rowExists('p1')) && deletes.length === 3);
    await click('完成'); await text('还没有项目');
    check('last project deletion updates empty state and sidebar', await evaluate(`document.querySelectorAll('[aria-label="项目列表"] li').length===0&&document.body.innerText.includes('还没有项目')`));

    // ---- export/import receipts (docs/07 §3): manifest info, missing list,
    // separate "server done / download requested / restore unverified" steps,
    // and an import receipt that survives the full navigation into the project.
    projects.push(exportProjectFixture);
    await call('Page.navigate', { url: 'http://saker.test/g/?view=projects' }); await text('导出项目');
    await click('导出项目「导出项目」');
    await wait(`!!document.querySelector('[data-testid="project-transfer-export"]')`);
    await text('项目包已生成（服务端）');
    const exportNotice = `document.querySelector('[data-testid="project-transfer-export"]')`;
    check('export receipt names the package, generated time, version, counts and known gaps', await evaluate(`(()=>{const t=${exportNotice}.textContent;return t.includes(${JSON.stringify(exportPackage)}) && t.includes('格式版本 1') && t.includes('导出时间') && t.includes('已知缺失 2') && t.includes('意图') && t.includes('证据') && t.includes('2.0K')})()`));
    check('export receipt keeps the missing originals behind a closed, expandable disclosure', await evaluate(`(()=>{const d=${exportNotice}.querySelector('details[data-testid="transfer-missing-list"]');return !!d && !d.open && d.querySelector('summary').textContent.includes('查看缺失原件清单（2）') && d.textContent.includes('in_1/gone.txt') && d.textContent.includes('cases/in_2/lost.bin')})()`));
    await evaluate(`(()=>{${exportNotice}.querySelector('details[data-testid="transfer-missing-list"] summary').click()})()`);
    await wait(`${exportNotice}.querySelector('details[data-testid="transfer-missing-list"]').open`);
    check('the export missing list expands on demand', await evaluate(`${exportNotice}.querySelector('details[data-testid="transfer-missing-list"]').open`));
    check('export separates server generation, browser download request and unverified restore', await evaluate(`(()=>{const t=${exportNotice}.textContent;return t.includes('服务端：项目包已生成') && t.includes('浏览器：已发起下载请求') && t.includes('是否保存到本机由浏览器决定') && t.includes('恢复：未核验') && !/已恢复|已校验|已保存/.test(t)})()`));
    check('the browser download was requested for the generated package', exportDownloads.length === 1 && exportDownloads[0] === '/api/exports/' + exportPackage, { exportDownloads });
    check('the export receipt stays on the page after the download request', await evaluate(`location.pathname === '/g/' && document.body.innerText.includes('项目包已生成（服务端）')`));

    // A refused archive (version mismatch here; the handler-level tamper and
    // version tests live in cmd/saker) surfaces the server's reason and does
    // not navigate or create a project.
    importFailure = '项目包版本 99 不受支持（当前 1）';
    const beforeRejectedImport = projects.length;
    const pickFile = name => evaluate(`(()=>{const input=document.querySelector('input[type=file]');const dt=new DataTransfer();dt.items.add(new File(['PKfixture'],${JSON.stringify(name)},{type:'application/zip'}));input.files=dt.files;input.dispatchEvent(new Event('change',{bubbles:true}))})()`);
    await pickFile('bad.sakerproj');
    await text('项目包版本 99 不受支持（当前 1）');
    check('a rejected import surfaces the server reason and stays on the project list', await evaluate(`location.pathname === '/g/' && new URLSearchParams(location.search).get('view') === 'projects' && [...document.querySelectorAll('[role=alert]')].some(n => n.textContent.includes('项目包版本 99 不受支持（当前 1）'))`));
    check('a rejected import creates no project', projects.length === beforeRejectedImport && await evaluate(`![...document.querySelectorAll('[aria-label="项目列表"] li')].some(r => r.textContent.includes('p_imported'))`));

    // Import success: the browser does a full navigation to /p/p_imported/;
    // only the sessionStorage receipt can carry the manifest there.
    importFailure = null;
    await pickFile('restore.sakerproj');
    await wait(`location.pathname === '/p/p_imported/'`);
    await text('项目包已导入，恢复结果未核验');
    const importNotice = `document.querySelector('[data-testid="project-transfer-import"]')`;
    check('the import receipt is rendered after the full navigation to the imported project', await evaluate(`location.pathname === '/p/p_imported/' && !!${importNotice}`));
    check('the post-navigation receipt keeps package info, counts and the missing list', await evaluate(`(()=>{const t=${importNotice}.textContent;return t.includes('格式版本 1') && t.includes('导出时间') && t.includes('已知缺失 1') && t.includes('in_9/gone.txt') && t.includes('服务端：项目包已接收并解出') && t.includes('恢复：未核验') && !/已恢复|已校验|已保存/.test(t)})()`));
    check('the import receipt does not claim a browser download', await evaluate(`!${importNotice}.textContent.includes('已发起下载请求') && !${importNotice}.textContent.includes('浏览器：')`));
    check('the import receipt is stored under the imported project id', await evaluate(`(()=>{try{const r=JSON.parse(sessionStorage.getItem('saker:project-transfer:p_imported'));return !!r && r.kind==='import' && r.manifest.missing[0]==='in_9/gone.txt'}catch{return false}})()`));
    await evaluate(`(()=>{${importNotice}.querySelector('details[data-testid="transfer-missing-list"] summary').click()})()`);
    await wait(`${importNotice}.querySelector('details[data-testid="transfer-missing-list"]').open`);
    check('the import missing list expands after the navigation', await evaluate(`${importNotice}.querySelector('details[data-testid="transfer-missing-list"]').open && ${importNotice}.textContent.includes('in_9/gone.txt')`));
    // The receipt mounts in the shell before the lazy page owns #saker-main.
    // Wait for both nodes before checking DOM order, without relaxing it.
    await wait(`!!document.querySelector('#saker-main') && !!${importNotice}`);
    check('the import result is visible above the project content', await evaluate(`(()=>{const n=${importNotice};const main=document.querySelector('#saker-main');return !!main && n.compareDocumentPosition(main) & Node.DOCUMENT_POSITION_FOLLOWING ? true : false})()`));
    check('the imported project row exists in the project list data', await evaluate(`fetch('/api/projects').then(r=>r.json()).then(b=>b.projects.some(p=>p.id==='p_imported'))`));

    // Simulate session storage quota exhaustion. A successful import must
    // leave its only receipt readable before the operator leaves the list.
    await call('Page.navigate', { url: 'http://saker.test/g/?view=projects' });
    await wait(rowExists('p_imported'));
    await evaluate(`Storage.prototype.setItem = function(){ throw new DOMException('quota', 'QuotaExceededError') }; true`);
    await pickFile('quota.sakerproj');
    await text('打开导入的项目');
    check('storage denial keeps the successful import and missing list visible', await evaluate(`location.pathname === '/g/' && ${importNotice}?.textContent.includes('in_9/gone.txt')`));

    check('no browser runtime exceptions', errors.length === 0, errors);
    process.stdout.write(JSON.stringify({ checks, passed: checks.every(c => c.passed) }) + '\n');
  } finally { if (ws) ws.close(); chrome.kill(); }
})().catch(e => { process.stderr.write(e.stack + '\n'); process.exitCode = 1; });
