#!/usr/bin/env node
// Browser checks for an isolated Docker/native service prepared by the caller.
// Credentials arrive on stdin; a random fixture sentinel prevents using an
// unrelated existing service. A remote native fixture is reached by SSH tunnel.
const fs = require('node:fs/promises');
const path = require('node:path');
const crypto = require('node:crypto');
const assert = require('node:assert/strict');
const {chromium} = require(process.env.PLAYWRIGHT_MODULE || path.resolve('.cache/ui-test/node_modules/playwright'));
const privateValues = [];
const delay = ms => new Promise(resolve => setTimeout(resolve, ms));
async function until(fn, label) {
  const end = Date.now() + 45000;
  while (!await fn()) { if (Date.now() > end) throw Error('Timed out: ' + label); await delay(50); }
}
(async () => {
  let input = '';
  for await (const chunk of process.stdin) input += chunk;
  let config;
  try { config = JSON.parse(input); } catch { throw Error('Invalid fixture configuration JSON'); }
  privateValues.push(config.password, config.sentinel);
  const url = new URL(config.base);
  assert.equal(url.hostname, '127.0.0.1');
  assert.equal(url.protocol, 'http:');
  assert.match(config.sentinel, /^[a-f0-9]{64}$/);
  const browser = await chromium.launch({...(process.env.PLAYWRIGHT_CHANNEL === 'bundled' ? {} : {channel: 'chrome'}), headless: true});
  const checks = [];
  const deadline = setTimeout(() => { void browser.close(); }, 180000);
  try {
    const page = await browser.newPage();
    page.setDefaultTimeout(15000);
    page.setDefaultNavigationTimeout(20000);
    await page.goto(config.base);
    await page.getByLabel('用户名', {exact:true}).fill(config.username);
    await page.getByLabel('密码', {exact:true}).fill(config.password);
    await page.getByRole('button', {name:'登录', exact:true}).click();
    await page.locator('#gallery-app').waitFor();
    const api = (action, body) => page.evaluate(async ({action,body}) => {
      const response = await fetch('/api/' + action, {method:'POST', headers:{'Content-Type':'application/json', 'X-Gallery-CSRF':globalThis.__GALLERY__.session_token}, body:JSON.stringify(body), signal:AbortSignal.timeout(10000)});
      return {status:response.status, body:await response.json()};
    }, {action,body});
    const sentinel = await page.evaluate(async () => (await fetch('/api/file?file=runtime-fixture-token.txt', {signal:AbortSignal.timeout(10000)})).text());
    assert.equal(sentinel, config.sentinel, 'must be the generated isolated fixture');
    // The server-rendered app shell can precede app.js over a remote tunnel.
    // Wait for an actual rendered file before dispatching input events; a
    // hidden input can accept setInputFiles before its handler is installed.
    await page.getByRole('article', {name:'runtime-fixture-token.txt', exact:true}).waitFor();
    let initializations = 0;
    const ackAttempts = new Map();
    page.on('request', request => {
      const name = new URL(request.url()).pathname;
      if (name === '/api/upload_init') initializations++;
      if (name === '/api/upload_ack') { const id=request.postDataJSON().id; ackAttempts.set(id, (ackAttempts.get(id)||0)+1); }
    });
    const content = Buffer.alloc(9 * 1024 * 1024, 37);
    const expected = crypto.createHash('sha256').update(content).digest('hex');
    for (const mode of ['lost-request', 'lost-response']) {
      const filename = mode + '.bin';
      let id;
      await page.route('**/api/upload_ack', async route => {
        id = route.request().postDataJSON().id;
        if (mode === 'lost-response') {
          const response = await route.fetch();
          assert.equal(response.status(), 200);
        }
        await route.abort('failed');
      });
      await page.locator('#file-input').setInputFiles({name:filename, mimeType:'application/octet-stream', buffer:content});
      const row = page.locator('.upload-row').filter({has:page.locator('.upload-row-name').filter({hasText:filename})});
      await until(async () => (await row.locator('.upload-row-status').textContent()) === '已完成', mode + ' upload completion');
      assert.ok(id);
      const before = await api('upload_status', {id});
      assert.equal(before.status, 200);
      assert.equal(before.body.completed, true);
      assert.equal(before.body.path, filename);
      assert.equal(before.body.acknowledged, mode === 'lost-response');
      const pending = () => page.evaluate(id => localStorage.getItem('gallery.upload-ack.v1.' + globalThis.__GALLERY__.upload_scope + '.' + id) !== null, id);
      assert.equal(await pending(), true, 'failed ack remains durably queued');
      const attemptsBeforeReload = ackAttempts.get(id), initsBeforeReload = initializations;
      await page.unroute('**/api/upload_ack');
      await page.reload();
      await page.locator('#gallery-app').waitFor();
      await until(async () => {
        const state = await api('upload_status', {id});
        return state.status === 200 && state.body.acknowledged === true && (ackAttempts.get(id)||0) > attemptsBeforeReload && !await pending();
      }, mode + ' receipt retry after reload');
      assert.equal(initializations, initsBeforeReload, 'receipt retry must not create a new upload');
      const digest = await page.evaluate(async filename => {
        const response = await fetch('/api/download?file=' + encodeURIComponent(filename), {signal:AbortSignal.timeout(30000)});
        if (!response.ok) throw Error('download failed: ' + response.status);
        const hash = await crypto.subtle.digest('SHA-256', await response.arrayBuffer());
        return Array.from(new Uint8Array(hash), b => b.toString(16).padStart(2, '0')).join('');
      }, filename);
      assert.equal(digest, expected);
      checks.push(mode + ': reload retries acknowledgment without another initialization; saved SHA-256 matches');
    }
    const result = {status:'passed', checks, check_count:checks.length, runtime:config.runtime, source_sha256:config.source_sha256, artifact_sha256:config.artifact_sha256};
    if (process.argv[2]) await fs.writeFile(process.argv[2], JSON.stringify(result, null, 2) + '\n');
    console.log(JSON.stringify(result));
  } finally { clearTimeout(deadline); await browser.close(); }
})().catch(error => {
  let message = String(error.stack || error);
  for (const value of privateValues) if (typeof value === 'string' && value) message = message.replaceAll(value, '[redacted]');
  console.error(message); process.exitCode = 1;
});
