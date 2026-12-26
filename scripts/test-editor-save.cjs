#!/usr/bin/env node
// Real-browser regression. Default: isolated native service. --stdin: private
// fixture JSON prepared by test-resume-ack-runtime.py, including its sentinel.
const fs = require('node:fs/promises'), path = require('node:path'), os = require('node:os');
const net = require('node:net'), crypto = require('node:crypto'), assert = require('node:assert/strict');
const {spawn, spawnSync} = require('node:child_process');
const {chromium} = require(process.env.PLAYWRIGHT_MODULE || path.resolve('.cache/ui-test/node_modules/playwright'));
const privateValues = [], delay = ms => new Promise(resolve => setTimeout(resolve, ms));
const deferred = () => { let resolve; const promise = new Promise(done => { resolve = done; }); return {promise, resolve}; };
async function until(fn, label) {
  const end = Date.now() + 20000;
  while (!await fn()) { if (Date.now() > end) throw Error('Timed out: ' + label); await delay(25); }
}
async function localFixture(binary) {
  const folder = await fs.mkdtemp(path.join(os.tmpdir(), 'gallery-editor-test-'));
  let service;
  const close = async () => {
    if (service && service.pid && service.exitCode === null && service.signalCode === null) {
      const stopped = new Promise(resolve => service.once('exit', resolve));
      service.kill('SIGTERM');
      const timer = setTimeout(() => service.kill('SIGKILL'), 10000);
      await stopped; clearTimeout(timer);
    }
    await fs.rm(folder, {recursive:true, force:true});
  };
  try {
    const root = path.join(folder, 'data'), state = path.join(folder, 'state');
    await fs.mkdir(root); await fs.mkdir(state);
    const password = crypto.randomBytes(24).toString('hex'), sentinel = crypto.randomBytes(32).toString('hex');
    privateValues.push(password, sentinel);
    await fs.writeFile(path.join(root, 'runtime-fixture-token.txt'), sentinel);
    const port = await new Promise(resolve => {
      const server = net.createServer(); server.listen(0, '127.0.0.1', () => {
        const value = server.address().port; server.close(() => resolve(value));
      });
    });
    const env = {...process.env};
    for (const key of Object.keys(env)) if (key.startsWith('GALLERY_')) delete env[key];
    Object.assign(env, {GALLERY_ROOT:root, GALLERY_STATE_DIR:state, GALLERY_LISTEN:'127.0.0.1:' + port,
      GALLERY_USERNAME:'admin', GALLERY_PASSWORD:password, GALLERY_ALLOW_ALL:'true', GALLERY_ALLOW_SETTINGS:'false'});
    const log = await fs.open(path.join(folder, 'service.log'), 'w', 0o600);
    service = spawn(path.resolve(binary), [], {env, stdio:['ignore', log.fd, log.fd]});
    const launched = new Promise((resolve, reject) => { service.once('spawn', resolve); service.once('error', reject); });
    await log.close(); await launched;
    const base = 'http://127.0.0.1:' + port;
    await until(async () => {
      try { return (await fetch(base + '/healthz', {signal:AbortSignal.timeout(1000)})).ok; } catch { return false; }
    }, 'service startup');
    const fingerprint = spawnSync('python3', ['-c', "import runpy; print(runpy.run_path('scripts/test-deployment.py')['source_fingerprint']())"], {encoding:'utf8'});
    assert.equal(fingerprint.status, 0, 'source fingerprint command');
    return {close, config:{base, username:'admin', password, sentinel,
      runtime:os.platform() + '/' + os.arch(), source_sha256:fingerprint.stdout.trim(),
      artifact_sha256:crypto.createHash('sha256').update(await fs.readFile(binary)).digest('hex')}};
  } catch (error) { await close(); throw error; }
}

async function checkEditor(config) {
  privateValues.push(config.password, config.sentinel);
  const url = new URL(config.base);
  assert.equal(url.hostname, '127.0.0.1'); assert.equal(url.protocol, 'http:');
  assert.match(config.sentinel, /^[a-f0-9]{64}$/);
  const browser = await chromium.launch({...(process.env.PLAYWRIGHT_CHANNEL === 'bundled' ? {} : {channel:'chrome'}), headless:true});
  const deadline = setTimeout(() => { void browser.close(); }, 180000);
  const checks = [];
  try {
    const page = await browser.newPage({viewport:{width:1440, height:1000}});
    page.setDefaultTimeout(10000); page.setDefaultNavigationTimeout(20000);
    const errors = []; page.on('pageerror', error => errors.push(error.message));
    await page.goto(config.base);
    await page.getByLabel('用户名', {exact:true}).fill(config.username);
    await page.getByLabel('密码', {exact:true}).fill(config.password);
    await page.getByRole('button', {name:'登录', exact:true}).click();
    await page.locator('#gallery-app').waitFor();
    const api = (action, body) => page.evaluate(async ({action, body}) => {
      const response = await fetch('/api/' + action, {method:'POST', headers:{'Content-Type':'application/json',
        'X-Gallery-CSRF':globalThis.__GALLERY__.session_token}, body:JSON.stringify(body), signal:AbortSignal.timeout(10000)});
      if (!response.ok) throw Error('fixture API ' + action + ': ' + response.status);
      return response.json();
    }, {action, body});
    const read = name => page.evaluate(async name => {
      const response = await fetch('/api/file?file=' + encodeURIComponent(name), {signal:AbortSignal.timeout(10000)});
      if (!response.ok) throw Error('fixture read: ' + response.status);
      return response.text();
    }, name);
    assert.equal(await read('runtime-fixture-token.txt'), config.sentinel, 'must be the generated isolated fixture before mutation');
    const folder = 'editor-save-' + crypto.randomBytes(8).toString('hex');
    await api('new_folder', {items:[{path:'', is_dir:true}], name:folder});
    for (const name of ['a.txt', 'b.txt']) {
      await api('new_file', {items:[{path:folder, is_dir:true}], name});
      await api('text_edit', {items:[{path:folder + '/' + name, is_dir:false}], text:'original ' + name});
    }
    await page.goto(config.base + '/?dir=' + encodeURIComponent(folder));
    await page.locator('#gallery-app').waitFor();
    const editor = page.locator('.text-editor'), status = page.locator('#viewer-status');
    const open = async name => { await page.getByRole('article', {name, exact:true}).click(); await editor.waitFor(); };
    const save = () => page.getByRole('button', {name:'保存文本', exact:true}).click();
    const saved = () => until(async () => (await status.innerText()).startsWith('已保存'), 'current text saved');
    const closeClean = async () => { await page.locator('#viewer-close').click(); await until(async () => !await page.locator('#viewer').evaluate(node => node.open), 'clean editor closed'); };
    const dirtyWarning = async () => {
      await page.locator('#viewer-close').click();
      await page.getByRole('heading', {name:'放弃未保存的修改', exact:true}).waitFor();
      await page.locator('#dialog-cancel').click();
      assert.equal(await page.locator('#viewer').evaluate(node => node.open), true);
    };
    const settleResponse = async responsePromise => {
      const response = await responsePromise;
      assert.equal(await response.finished(), null, 'save response completed');
      // Run after network completion and the browser's pending promise jobs.
      await page.evaluate(() => new Promise(resolve => setTimeout(resolve, 0)));
    };
    // Backend writes are real; only delivery of its successful response waits.
    const holdResponse = async () => {
      const observed = deferred(), release = deferred(), delivered = deferred();
      await page.route('**/api/text_edit', async route => {
        const response = await route.fetch(); assert.equal(response.status(), 200);
        observed.resolve(); await release.promise; await route.fulfill({response}); delivered.resolve();
      });
      return {observed:observed.promise, release:async () => {
        const response = page.waitForResponse(response => new URL(response.url()).pathname === '/api/text_edit');
        release.resolve(); await delivered.promise;
        await settleResponse(response);
        await page.unroute('**/api/text_edit');
      }};
    };

    const editorFocused = () => editor.evaluate(node => document.activeElement === node);
    await open('a.txt');
    assert.equal(await editorFocused(), false, 'preview does not focus the editor');
    for (const key of ['Tab', 'Shift+Tab']) {
      await editor.focus();
      await editor.evaluate(node => node.setSelectionRange(1, 5));
      await page.keyboard.press(key);
      assert.equal(await editor.inputValue(), 'original a.txt', key + ' preserves selected text');
      assert.equal(await editorFocused(), false, key + ' moves focus out of the editor');
    }
    await closeClean();
    checks.push('Tab and Shift+Tab leave selected text intact without marking the preview dirty');

    const editText = async () => {
      await page.getByRole('article', {name:'a.txt', exact:true}).locator('.file-menu-button').click();
      await page.getByRole('menuitem', {name:'编辑文本', exact:true}).click();
      await editor.waitFor();
    };
    const nextFile = page.locator('#viewer-next');
    await page.route('**/api/load_text_file', async route => {
      await nextFile.focus();
      await route.continue();
    }, {times:1});
    await editText();
    assert.ok(await nextFile.evaluate(node => document.activeElement === node));
    await closeClean();
    checks.push('a loading editor respects focus moved to viewer controls');

    await editText();
    assert.ok(await editorFocused(), 'explicit editing is ready for keyboard input');
    await editor.evaluate(node => node.setSelectionRange(3, 3));
    await page.keyboard.press('Tab');
    assert.ok(await editorFocused());
    assert.equal(await editor.inputValue(), 'ori  ginal a.txt');
    assert.deepEqual(await editor.evaluate(node => [node.selectionStart, node.selectionEnd]), [5, 5]);
    assert.match(await status.innerText(), /未保存/);
    await save(); await saved(); await closeClean();
    assert.equal(await read(folder + '/a.txt'), 'ori  ginal a.txt');
    checks.push('explicit editing focuses the text and Tab at a caret inserts two savable spaces');

    await open('a.txt'); await editor.fill('ordinary save'); await save(); await saved(); await closeClean();
    assert.equal(await read(folder + '/a.txt'), 'ordinary save');
    checks.push('ordinary save persists exact text and permits closing');

    await open('a.txt'); let held = await holdResponse();
    await editor.fill('submitted snapshot'); await save(); await held.observed;
    await editor.fill('newer unsaved edit'); await held.release();
    assert.match(await status.innerText(), /未保存/); assert.equal(await read(folder + '/a.txt'), 'submitted snapshot');
    await dirtyWarning(); assert.equal(await editor.inputValue(), 'newer unsaved edit');
    await save(); await saved(); await closeClean();
    assert.equal(await read(folder + '/a.txt'), 'newer unsaved edit');
    checks.push('editing during save stays dirty, warns on close and remains savable');

    await open('a.txt'); held = await holdResponse();
    await editor.fill('old file response'); await save(); await held.observed;
    await page.locator('#viewer-next').click();
    await page.getByRole('heading', {name:'放弃未保存的修改', exact:true}).waitFor();
    await page.locator('#dialog-submit').click();
    await until(async () => await page.locator('#viewer-title').innerText() === 'b.txt', 'next file opened');
    await editor.fill('new file unsaved'); await held.release();
    assert.match(await status.innerText(), /未保存/); await dirtyWarning();
    assert.equal(await read(folder + '/b.txt'), 'original b.txt');
    await save(); await saved(); await closeClean();
    assert.equal(await read(folder + '/b.txt'), 'new file unsaved');
    checks.push('previous file response cannot clear the next file dirty state');

    await open('a.txt');
    const first = deferred(), releaseFirst = deferred(), requests = [];
    await page.route('**/api/text_edit', async route => {
      const body = route.request().postDataJSON(); requests.push(body.text);
      if (requests.length === 1) { first.resolve(); await releaseFirst.promise; }
      const response = await route.fetch(); assert.equal(response.status(), 200); await route.fulfill({response});
    });
    await editor.fill('ordered first'); await save(); await first.promise;
    await editor.fill('ordered second'); await save();
    await page.waitForTimeout(150); assert.deepEqual(requests, ['ordered first'], 'second save waits for first request');
    releaseFirst.resolve(); await saved();
    assert.deepEqual(requests, ['ordered first', 'ordered second']);
    assert.equal(await read(folder + '/a.txt'), 'ordered second');
    await page.unroute('**/api/text_edit'); await closeClean();
    checks.push('same-file concurrent saves are serialized and preserve newest submitted text');

    await open('a.txt');
    const firstDone = deferred(), allowFirst = deferred(); let count = 0;
    await page.route('**/api/text_edit', async route => {
      const number = ++count, response = await route.fetch(); assert.equal(response.status(), 200);
      if (number === 1) { firstDone.resolve(); await allowFirst.promise; }
      await route.fulfill({response});
    });
    await editor.fill('returned editor text'); await save(); await firstDone.promise;
    await editor.fill('queued different text'); await save();
    await editor.fill('returned editor text');
    const secondResponse = page.waitForResponse(response => new URL(response.url()).pathname === '/api/text_edit' && response.request().postDataJSON().text === 'queued different text');
    allowFirst.resolve(); await settleResponse(secondResponse);
    assert.equal(await read(folder + '/a.txt'), 'queued different text');
    assert.match(await status.innerText(), /未保存/); await dirtyWarning();
    await page.unroute('**/api/text_edit'); await save(); await saved(); await closeClean();
    checks.push('returning to an earlier snapshot stays dirty when queued save writes different text');

    await open('a.txt'); const beforeFailure = await read(folder + '/a.txt');
    await page.route('**/api/text_edit', route => route.fulfill({status:500, contentType:'application/json', body:'{"success":false,"error":"Controlled editor save failure"}'}));
    await editor.fill('retry after failure'); await save();
    await until(async () => (await page.locator('.toast.error').allTextContents()).some(text => text.includes('Controlled editor save failure')), 'save failure displayed');
    assert.equal(await read(folder + '/a.txt'), beforeFailure); await dirtyWarning();
    await page.unroute('**/api/text_edit'); await save(); await saved(); await closeClean();
    assert.equal(await read(folder + '/a.txt'), 'retry after failure');
    checks.push('failed save retains unsaved text and warning; later retry is not blocked');

    await open('a.txt');
    await editor.fill('local draft');
    const competing = {items:[{path:folder + '/a.txt', is_dir:false}], text:'saved on another device'};
    await api('text_edit', competing);
    const conflict = page.waitForResponse(r => new URL(r.url()).pathname === '/api/text_edit');
    await save();
    const rejected = await conflict;
    assert.equal(await read(folder + '/a.txt'), competing.text, 'an old editor must not overwrite changes from another device');
    assert.equal(rejected.status(), 409);
    assert.equal((await rejected.json()).code, 'text_changed');
    assert.equal(await editor.inputValue(), 'local draft');
    await page.evaluate(() => Object.defineProperty(navigator, 'clipboard', {
      configurable:true, value:{writeText:async value => { globalThis.copiedDraft = value; }},
    }));
    await page.getByRole('button', {name:'复制草稿', exact:true}).click();
    assert.equal(await page.evaluate(() => globalThis.copiedDraft), 'local draft');
    await dirtyWarning();
    await page.locator('#viewer-close').click();
    await page.locator('#dialog-submit').click();
    await page.locator('#viewer').waitFor({state:'hidden'});
    await open('a.txt');
    assert.equal(await editor.inputValue(), competing.text);
    await editor.fill('reviewed edit'); await save(); await saved(); await closeClean();
    assert.equal(await read(folder + '/a.txt'), 'reviewed edit');
    checks.push('a stale editor retains the draft and offers to copy it while preserving a newer file until the user reopens it');

    await open('a.txt');
    await editor.fill('committed without a response');
    await page.route('**/api/text_edit', async route => {
      const committed = await route.fetch();
      assert.equal(committed.status(), 200);
      await route.abort('failed');
    }, {times:1});
    const lost = page.waitForEvent('requestfailed', r => new URL(r.url()).pathname === '/api/text_edit');
    await save(); await lost;
    await dirtyWarning();
    await save(); await saved(); await closeClean();
    assert.equal(await read(folder + '/a.txt'), 'committed without a response');
    checks.push('retrying an identical edit after a lost response confirms the saved bytes without a false conflict');

    // Upload exact byte fixtures so this exercises the same backend on native,
    // Docker and remote Linux runs, without relying on the host filesystem.
    const encodingFolder = folder + '/encoding';
    await api('new_folder', {items:[{path:folder, is_dir:true}], name:'encoding'});
    const rawRead = name => page.evaluate(async name => {
      const response = await fetch('/api/file?file=' + encodeURIComponent(name), {signal:AbortSignal.timeout(10000)});
      if (!response.ok) throw Error('fixture byte read: ' + response.status);
      return Array.from(new Uint8Array(await response.arrayBuffer()));
    }, name).then(value => Buffer.from(value));
    const uploadBytes = async (name, content) => page.evaluate(async ({name, bytes, dir}) => {
      const body = new FormData();
      body.append('file', new Blob([new Uint8Array(bytes)], {type:'application/octet-stream'}), name);
      body.append('dir', dir);
      const response = await fetch('/api/upload', {method:'POST', headers:{
        'X-Gallery-CSRF':globalThis.__GALLERY__.session_token}, body, signal:AbortSignal.timeout(10000)});
      const result = await response.json();
      if (!response.ok || result.success === false) throw Error('fixture byte upload: ' + response.status);
    }, {name, bytes:Array.from(content), dir:encodingFolder});
    const valid = [
      {name:'utf8.txt', text:'中文资料\n🙂\n', newline:'\n'},
      {name:'bom.txt', text:'\ufeff中文资料\r\n第二行\r\n', newline:'\r\n'},
      {name:'crlf.txt', text:'line1\r\nline2\r\n', newline:'\r\n'},
      {name:'cr.txt', text:'line1\rline2\r', newline:'\r'},
      {name:'empty.txt', text:'', newline:'\n'},
      {name:'mixed.txt', text:'a\r\nb\nc\r', newline:'\n', mixed:true},
      {name:'replacement.txt', text:'literal replacement character: \ufffd\n', newline:'\n'},
    ];
    const invalid = [
      {name:'gbk.txt', bytes:Buffer.from('d6d0cec4d7cac1cf0a', 'hex')},
      {name:'utf16.txt', bytes:Buffer.from('fffe61000a00', 'hex')},
      {name:'truncated.txt', bytes:Buffer.from('61e4b8', 'hex')},
    ];
    for (const entry of valid) await uploadBytes(entry.name, Buffer.from(entry.text));
    for (const entry of invalid) await uploadBytes(entry.name, entry.bytes);
    await page.goto(config.base + '/?dir=' + encodeURIComponent(encodingFolder));
    await page.locator('#gallery-app').waitFor();
    for (const entry of valid) {
      await open(entry.name);
      const bom = entry.text.startsWith('\ufeff') ? '\ufeff' : '';
      const display = entry.text.slice(bom.length).replace(/\r\n|\r/g, '\n');
      assert.equal(await editor.inputValue(), display);
      if (entry.mixed) assert.match(await status.innerText(), /混合换行/);
      await save(); await saved();
      assert.deepEqual(await rawRead(encodingFolder + '/' + entry.name), Buffer.from(entry.text), entry.name + ' no-op byte roundtrip');
      const changed = display + 'added 中文\n';
      await editor.fill(changed);
      if (entry.mixed) assert.match(await status.innerText(), /保存将统一混合换行为 LF/);
      await save(); await saved(); await closeClean();
      assert.deepEqual(await rawRead(encodingFolder + '/' + entry.name),
        Buffer.from(bom + changed.replace(/\n/g, entry.newline)), entry.name + ' edited byte roundtrip');
      checks.push(entry.name + ': no-op preserves all source bytes; edits retain BOM/newline policy');
    }
    for (const entry of invalid) {
      await page.getByRole('article', {name:entry.name, exact:true}).click();
      await page.getByText('文件不是有效的 UTF-8 编码，已禁止在线编辑。请下载原文件后转换编码。', {exact:true}).waitFor();
      assert.equal(await editor.count(), 0, 'invalid encoding must not open an editable textarea');
      assert.equal(await page.getByRole('button', {name:'保存文本', exact:true}).count(), 0);
      assert.deepEqual(await rawRead(encodingFolder + '/' + entry.name), entry.bytes, 'invalid source stays available byte-for-byte');
      await closeClean();
      checks.push(entry.name + ': unsupported encoding is explained, edit is blocked and original bytes remain downloadable');
    }
    await page.locator('#language-select').selectOption('en');
    await page.locator('html[lang="en"] #gallery-app').waitFor();
    await open('utf8.txt');
    await editor.fill('English save · 中文');
    await status.filter({hasText:/^Unsaved changes/}).waitFor();
    await page.getByRole('button', {name:'Save text', exact:true}).click();
    await status.filter({hasText:/^Saved · \d{1,2}:\d{2}/}).waitFor();
    await closeClean();
    assert.equal(await read(encodingFolder + '/utf8.txt'), 'English save · 中文');
    checks.push('the English editor shows unsaved changes and a timestamped save confirmation');
    assert.deepEqual(errors, []);
    return {status:'passed', checks, check_count:checks.length, runtime:config.runtime,
      source_sha256:config.source_sha256, artifact_sha256:config.artifact_sha256};
  } finally { clearTimeout(deadline); await browser.close(); }
}

(async () => {
  const args = process.argv.slice(2), fromStdin = args.includes('--stdin'), reportAt = args.indexOf('--report');
  const report = reportAt < 0 ? 'test-results/editor-save.json' : args[reportAt + 1];
  assert.ok(report, '--report requires a path');
  let fixture, config;
  try {
    if (fromStdin) {
      let input = ''; for await (const part of process.stdin) input += part;
      try { config = JSON.parse(input); } catch { throw Error('Invalid fixture JSON'); }
    } else {
      const binary = args[0] && !args[0].startsWith('--') ? args[0] : 'bin/gallery';
      fixture = await localFixture(binary); config = fixture.config;
    }
    const result = await checkEditor(config);
    await fs.mkdir(path.dirname(path.resolve(report)), {recursive:true});
    await fs.writeFile(report, JSON.stringify(result, null, 2) + '\n');
    console.log(JSON.stringify(result));
  } finally { if (fixture) await fixture.close(); }
})().catch(error => {
  let message = String(error.stack || error);
  for (const value of privateValues) if (typeof value === 'string' && value) message = message.replaceAll(value, '[redacted]');
  console.error(message); process.exitCode = 1;
});
