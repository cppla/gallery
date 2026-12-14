#!/usr/bin/env node
// The private stdin configuration is generated only by test-thumbnail-csp.py.
// Its local proxy observes GETs and injects response policy/faults; it never
// accepts a production URL, changes application files, or modifies real data.
const fs = require('node:fs/promises'), path = require('node:path'), http = require('node:http');
const assert = require('node:assert/strict'), {execFileSync} = require('node:child_process');
const {chromium} = require(process.env.PLAYWRIGHT_MODULE || path.resolve('.cache/ui-test/node_modules/playwright'));
const delay = ms => new Promise(resolve => setTimeout(resolve, ms));
const checks = [], privateValues = [];
function redact(value) {
  let message = String(value);
  for (const secret of privateValues) if (secret) message = message.replaceAll(secret, '[redacted]');
  return message;
}
const record = label => { checks.push(label); console.log('PASS ' + label); };
async function until(fn, label, timeout = 15000) {
  const end = Date.now() + timeout;
  while (!await fn()) { if (Date.now() > end) throw Error('Timed out: ' + label); await delay(25); }
}
function generated(url) {
  return url.pathname === '/api/preview' || (url.pathname === '/api/file' &&
    ['resize', 'pdf_thumb', 'video_thumb', 'convert'].some(key => url.searchParams.has(key)));
}
async function cacheSnapshot(config) {
  if (config.container) {
    assert.match(config.container, /^gallery-lifecycle-[a-f0-9]+$/);
    const output = execFileSync('docker', ['exec', config.container, 'sh', '-c',
      'for f in /data/.cache/gallery/images/*.jpg; do if [ -f "$f" ]; then stat -c "%n|%s|%y|%i" "$f"; fi; done'], {encoding:'utf8'});
    return new Map(output.trim().split('\n').filter(Boolean).map(line => [line.split('|')[0], line]));
  }
  let names;
  try { names = await fs.readdir(config.cache_dir); } catch (error) { if (error.code === 'ENOENT') return new Map(); throw error; }
  const result = new Map();
  for (const name of names.filter(name => name.endsWith('.jpg'))) {
    const stat = await fs.stat(path.join(config.cache_dir, name), {bigint:true});
    result.set(name, [stat.size, stat.mtimeNs, stat.ino].join('|'));
  }
  return result;
}
class PolicyProxy {
  constructor(config) { this.config = config; this.upstream = new URL(config.base); this.sockets = new Set(); this.reset(''); }
  reset(policy, stripValidators = false) {
    this.policy = policy; this.stripValidators = stripValidators; this.requests = [];
    this.cacheChecks = []; this.faults = false; this.denyImage = false;
  }
  async start() {
    this.server = http.createServer((request, response) => {
      this.handle(request, response).catch(error => { this.error = error; response.destroy(); });
    });
    this.server.on('connection', socket => { this.sockets.add(socket); socket.once('close', () => this.sockets.delete(socket)); });
    await new Promise((resolve, reject) => { this.server.once('error', reject); this.server.listen(0, '127.0.0.1', resolve); });
    this.base = 'http://127.0.0.1:' + this.server.address().port;
  }
  async handle(request, response) {
    const url = new URL(request.url, this.base), isGenerated = generated(url);
    const entry = {path:url.pathname + url.search, file:url.searchParams.get('file') || '', dir:url.searchParams.get('dir') || '',
      destination:request.headers['sec-fetch-dest'] || '', method:request.method, bytes:0, started:Date.now(), cancelled:false};
    this.requests.push(entry);
    // end() can be queued when the browser rejects an oversized response.
    // A close before finish is still a cancellation in that case.
    response.once('close', () => { if (!response.writableFinished) entry.cancelled = true; });
    response.once('finish', () => { entry.finished = true; });
    if (isGenerated && (entry.file === 'cancel/held.png' || entry.file === 'cancel-scroll/held.png')) return;
    if (isGenerated && this.faults && entry.file === 'virtual-album/photo-000.png') {
      const attempt = this.requests.filter(r => r.file === entry.file).length;
      entry.status = [502, 504, 503][Math.min(attempt, 3) - 1];
      response.writeHead(entry.status, {'Retry-After':attempt >= 3 ? '3' : '0'}).end();
      return;
    }
    if (isGenerated && this.faults && entry.file === 'faults/retry.png') {
      const attempt = this.requests.filter(r => r.file === entry.file).length;
      if (attempt === 1) {
        entry.status = 503; response.writeHead(503, {'Content-Type':'application/json', 'Retry-After':'1'});
        response.end('{"error":"controlled queue pressure"}'); return;
      }
      if (attempt === 2) {
        entry.status = 409; response.writeHead(409, {'Content-Type':'application/json'});
        response.end('{"error":"Media changed while waiting; reload the preview"}'); return;
      }
    }
    if (isGenerated && ((this.faults && ['faults/denied.png', 'virtual-album/photo-001.png'].includes(entry.file)) ||
        (this.denyImage && entry.file === 'media/image.png'))) {
      entry.status = 403; response.writeHead(403, {'Content-Type':'application/json'});
      response.end('{"error":"controlled permission denial"}'); return;
    }
    if (isGenerated && this.faults && entry.file === 'faults/oversized.png') {
      entry.status = 200; response.writeHead(200, {'Content-Type':'image/jpeg'});
      // Chunked transfer exercises the actual body budget, not only a header.
      const block = Buffer.alloc(1024 * 1024);
      for (let i = 0; i < 17 && !response.destroyed; i++) {
        if (!response.write(block)) await new Promise(resolve => {
          const done = () => { response.off('drain', done); response.off('close', done); resolve(); };
          response.once('drain', done); response.once('close', done);
        });
      }
      response.end(); return;
    }
    const probe = isGenerated && entry.destination === 'image' && this.config.cache_probe !== false;
    const before = probe ? await cacheSnapshot(this.config) : null;
    // Navigation can close the client while the asynchronous cache probe runs.
    // Do not open an upstream request after its close event has already fired.
    if (entry.cancelled || response.destroyed) return;
    let finishProbe;
    if (probe) {
      const checked = new Promise((resolve, reject) => { finishProbe = {resolve, reject}; });
      checked.catch(() => {}); this.cacheChecks.push(checked);
    }
    const requestHeaders = {...request.headers};
    if (isGenerated && this.stripValidators) {
      delete requestHeaders['if-none-match'];
      delete requestHeaders['if-modified-since'];
    }
    const upstream = http.request({hostname:this.upstream.hostname, port:this.upstream.port,
      path:request.url, method:request.method, headers:requestHeaders}, incoming => {
      entry.status = incoming.statusCode;
      const headers = {...incoming.headers};
      if (entry.dir === 'pixels/empty') delete headers.etag;
      if (entry.dir === 'pixels/legacy-empty') delete headers['x-gallery-empty-preview'];
      if (isGenerated && entry.file === 'virtual-album/photo-199.png') headers['cache-control'] = 'no-store';
      if ((headers['content-type'] || '').includes('text/html') && this.policy) headers['content-security-policy'] = this.policy;
      response.writeHead(incoming.statusCode, headers);
      incoming.on('data', chunk => { entry.bytes += chunk.length; });
      incoming.pipe(response);
      incoming.once('error', error => { if (finishProbe) entry.cancelled ? finishProbe.resolve() : finishProbe.reject(error); response.destroy(); });
      incoming.once('end', async () => {
        if (!finishProbe) return;
        try {
          const after = await cacheSnapshot(this.config);
          for (const [name, value] of before) assert.equal(after.get(name), value, 'native image retry does not rewrite an existing cached thumbnail');
          entry.cachedFilesPreserved = before.size; finishProbe.resolve();
        } catch (error) { finishProbe.reject(error); }
      });
    });
    upstream.once('error', error => { if (finishProbe) entry.cancelled ? finishProbe.resolve() : finishProbe.reject(error); response.destroy(); });
    response.once('close', () => { if (entry.cancelled) { if (finishProbe) finishProbe.resolve(); upstream.destroy(); } });
    request.pipe(upstream);
  }
  async close() { for (const socket of this.sockets) socket.destroy(); await new Promise(resolve => this.server.close(resolve)); }
}
async function main(config, report) {
  const upstream = new URL(config.base);
  assert.equal(upstream.protocol, 'http:'); assert.equal(upstream.hostname, '127.0.0.1');
  assert.match(config.sentinel, /^[a-f0-9]{64}$/); privateValues.push(config.password, config.scoped_password, config.sentinel);
  const authorization = 'Basic ' + Buffer.from(config.username + ':' + config.password).toString('base64');
  privateValues.push(authorization);
  const sentinel = await fetch(config.base + '/api/file?file=runtime-fixture-token.txt', {headers:{Authorization:authorization}});
  assert.equal(await sentinel.text(), config.sentinel, 'fixture must match before starting the proxy');
  const replaceImage = async dir => {
    for (const [action, data] of [['delete', {items:[{path:dir + '/image.png'}]}],
      ['copy', {items:[{path:'replacement/image.png'}], dir}]]) {
      const response = await fetch(config.base + '/api/' + action, {method:'POST',
        headers:{Authorization:authorization, 'Content-Type':'application/json'}, body:JSON.stringify(data)});
      assert.equal(response.status, 200); assert.equal(Number((await response.json()).success), 1);
    }
  };
  const proxy = new PolicyProxy(config); await proxy.start();
  const browser = await chromium.launch({...(process.env.PLAYWRIGHT_CHANNEL === 'bundled' ? {} : {channel:'chrome'}), headless:true});
  let currentPage;
  const cases = [], errors = [], deadline = setTimeout(() => { void browser.close(); }, 220000);
  let lastCspViolations = [];
  const login = async (context, directory, username = config.username, password = config.password) => {
    const page = currentPage = await context.newPage(); page.setDefaultTimeout(10000);
    page.on('pageerror', error => errors.push(error.message));
    await page.addInitScript(() => {
      window.__galleryCspTestViolations = [];
      document.addEventListener('securitypolicyviolation', event => {
        window.__galleryCspTestViolations.push({directive:event.effectiveDirective,
          blocked:event.blockedURI, disposition:event.disposition});
      });
    });
    await page.goto(proxy.base + '/?dir=' + encodeURIComponent(directory));
    await page.getByLabel('用户名', {exact:true}).fill(username);
    await page.getByLabel('密码', {exact:true}).fill(password);
    await page.getByRole('button', {name:'登录', exact:true}).click();
    await page.locator('#gallery-app').waitFor();
    // The empty HTML shell also has no aria-busy before deferred app.js runs.
    // All fixture albums have at least one card once their stream completes.
    await page.locator('#files:not([aria-busy]) article').first().waitFor({state:'attached'});
    // Login already returned to this album. A second navigation restarts its thumbnail retries.
    assert.equal(new URL(page.url()).searchParams.get('dir'), directory);
    return page;
  };
  const imagesReady = page => page.waitForFunction(() => {
    const images = [...document.querySelectorAll('#files .file-preview img')];
    return images.length === 4 && images.every(img => img.naturalWidth > 1 && !img.hidden && img.dataset.ready === 'true');
  }, null, {timeout:20000});
  const settledFrames = page => page.evaluate(() => new Promise(resolve =>
    requestAnimationFrame(() => requestAnimationFrame(resolve))));
  try {
    for (const [label, policy] of [
      ['none', ''],
      ['production', "default-src * data: 'unsafe-eval' 'unsafe-inline'"],
      ['self', "img-src 'self'"],
    ]) {
      proxy.reset(policy, label === 'production');
      const context = await browser.newContext({viewport:{width:1360, height:900}});
      try {
        const page = await login(context, 'media'); await imagesReady(page);
        const images = await page.locator('#files .file-preview img').evaluateAll(nodes => nodes.map(img => {
          const url = new URL(img.currentSrc);
          return {protocol:url.protocol, src:url.protocol === 'http:' ? url.href : undefined, width:img.naturalWidth, height:img.naturalHeight};
        }));
        for (const img of images) {
          assert.ok(img.width > 1 && img.height > 1);
          assert.equal(img.protocol, {none:'blob:', production:'data:', self:'http:'}[label]);
          if (label === 'self') { const url = new URL(img.src); assert.equal(url.origin, proxy.base); assert.ok(generated(url), 'fallback retains the generated preview endpoint'); }
        }
        await Promise.all(proxy.cacheChecks);
        assert.ifError(proxy.error);
        const native = proxy.requests.filter(r => r.destination === 'image' && generated(new URL(r.path, proxy.base)) &&
          (r.file.startsWith('media/') || r.dir === 'media/album'));
        if (label === 'self') {
          assert.ok(native.length > 0, 'restricted CSP exercised same-origin image requests');
          if (config.cache_probe !== false) assert.ok(native.some(r => r.cachedFilesPreserved > 0), 'same-origin retry reused generated caches');
          const expected = new Map([['media/image.png', 'resize'], ['media/document.pdf', 'pdf_thumb'], ['media/video.mp4', 'video_thumb']]);
          for (const [file, key] of expected) assert.ok(native.some(r => r.file === file && new URL(r.path, proxy.base).searchParams.has(key)), file + ' retains ' + key);
          assert.ok(native.some(r => r.dir === 'media/album' && new URL(r.path, proxy.base).pathname === '/api/preview'));
        } else assert.equal(native.length, 0, 'decoded thumbnails use the already fetched body');
        await page.screenshot({path:report.replace(/\.json$/, '') + '-' + label + '.png', fullPage:true});
        cases.push({policy:label, images, csp_violations:await page.evaluate(() => window.__galleryCspTestViolations), native_generated_requests:native.length,
          cache_reuse_checks:native.filter(entry => entry.cachedFilesPreserved > 0).length});
        record(label + ': PNG, PDF, video and folder thumbnails decode; generated routes and cached outputs are preserved');
        if (label === 'production') {
          const generatedRequests = start => proxy.requests.slice(start).filter(r => generated(new URL(r.path, proxy.base)));
          const cold = generatedRequests(0);
          assert.equal(cold.length, 4);
          assert.ok(cold.every(r => r.method === 'GET' && r.status === 200 && r.bytes > 0));
          let start = proxy.requests.length;
          await page.reload(); await imagesReady(page);
          const warm = generatedRequests(start);
          assert.deepEqual(warm.map(r => r.path).sort(), cold.map(r => r.path).sort());
          assert.ok(warm.every(r => r.method === 'HEAD' && r.status === 200 && r.bytes === 0));
          record('production CSP and stripped validators: four cold thumbnail bodies (' +
            cold.reduce((sum, r) => sum + r.bytes, 0) + ' bytes), zero image body bytes on refresh');

          await replaceImage('media');
          start = proxy.requests.length;
          await page.reload(); await imagesReady(page);
          const photo = page.getByRole('article', {name:'image.png', exact:true}).locator('img');
          assert.deepEqual(await photo.evaluate(img => [img.naturalWidth, img.naturalHeight]), [180, 320]);
          assert.deepEqual(generatedRequests(start).filter(r => r.bytes > 0).map(r => r.file), ['media/image.png']);
          record('refresh downloads only the replaced photo and displays the new dimensions');

          proxy.denyImage = true; start = proxy.requests.length;
          await page.reload();
          await until(() => generatedRequests(start).some(r => r.file === 'media/image.png' && r.status === 403 && r.finished), 'warm photo permission check');
          await page.waitForFunction(() => document.querySelectorAll('#files img[data-ready=true]').length === 3);
          assert.equal(await photo.evaluate(img => img.naturalWidth), 0);
          assert.deepEqual(generatedRequests(start).filter(r => r.file === 'media/image.png').map(r => r.method), ['HEAD']);
          record('a denied validation never displays or re-downloads the warm photo');
          proxy.denyImage = false;

          await page.close(); await context.clearCookies();
          const scoped = await login(context, 'media', 'scoped', config.scoped_password);
          const scopedPhoto = scoped.getByRole('article', {name:'image.png', exact:true}).locator('img');
          await until(() => scopedPhoto.evaluate(img => img.dataset.ready === 'true'), 'scoped account photo');
          assert.deepEqual(await scopedPhoto.evaluate(img => [img.naturalWidth, img.naturalHeight]), [90, 90]);
          record('switching accounts in the same browser shows the new account’s image at the same URL');
        }
      } catch (error) {
        if (currentPage && !currentPage.isClosed()) {
          lastCspViolations = await currentPage.evaluate(() => window.__galleryCspTestViolations || []).catch(() => []);
          await currentPage.screenshot({path:report.replace(/\.json$/, '') + '-' + label + '-failure.png', fullPage:true}).catch(() => {});
        }
        throw error;
      } finally { await context.close(); }
    }
    proxy.reset("default-src * data: 'unsafe-eval' 'unsafe-inline'", true);
    const scrollContext = await browser.newContext({viewport:{width:1100, height:647}});
    try {
      const page = await login(scrollContext, 'scroll-album');
      await page.locator('#layout-button').click();
      await page.getByRole('menuitem', {name:'横向瀑布流', exact:true}).click();
      const cards = page.locator('#files.layout-rows article');
      assert.equal(await cards.count(), 29);
      await page.waitForFunction(() => {
        const ahead = [...document.querySelectorAll('#files article')].filter(card => {
          const y = card.getBoundingClientRect().top;
          return y > innerHeight + 320 && y < 2 * innerHeight;
        });
        return ahead.length > 0 && ahead.every(card => card.querySelector('img')?.dataset.ready === 'true');
      });
      for (const card of await cards.all()) {
        await card.scrollIntoViewIfNeeded();
        await card.locator('img[data-ready=true]').waitFor({state:'visible'});
      }
      const start = proxy.requests.length;
      for (const bottom of [false, true, false, true]) {
        await page.evaluate(bottom => window.scrollTo({top:bottom ? document.documentElement.scrollHeight : 0, behavior:'instant'}), bottom);
        await settledFrames(page);
        const visible = await cards.evaluateAll(cards => cards.filter(card => {
          const r = card.getBoundingClientRect(); return r.bottom > 0 && r.top < innerHeight;
        }).map(card => {
          const img = card.querySelector('img'); return img?.dataset.ready === 'true' && !img.hidden && img.naturalWidth > 1;
        }));
        assert.ok(visible.length && visible.every(Boolean), 'previously displayed photos stay visible immediately after reversing scroll');
      }
      assert.equal(proxy.requests.slice(start).filter(r => generated(new URL(r.path, proxy.base))).length, 0);
      record('29-photo rows album: repeated scrolls to both ends keep every visible thumbnail decoded with zero repeat requests');
    } finally { await scrollContext.close(); }
    const virtualContext = await browser.newContext({viewport:{width:1100, height:647}});
    try {
      const page = await login(virtualContext, 'virtual-album');
      const first = page.getByRole('article', {name:'photo-000.png', exact:true});
      const last = page.getByRole('article', {name:'photo-200.png', exact:true});
      const uncached = page.getByRole('article', {name:'photo-199.png', exact:true});
      await first.locator('img[data-ready=true]').waitFor();
      const visiblePaths = () => [...document.querySelectorAll('#files.virtual-files article')].filter(card => {
        const rect = card.getBoundingClientRect(); return rect.bottom > 0 && rect.top < innerHeight;
      }).map(card => card.querySelector('img[data-ready=true]') ? card.dataset.path : null);
      const visibleReady = () => until(async () => {
        const paths = await page.evaluate(visiblePaths); return paths.length > 0 && paths.every(Boolean);
      }, 'visible virtual album thumbnails decoded');
      await visibleReady();
      const original = await page.evaluate(visiblePaths);
      await page.evaluate(() => window.scrollTo(0, document.documentElement.scrollHeight));
      await last.locator('img[data-ready=true]').waitFor();
      await uncached.locator('img[data-ready=true]').waitFor();
      assert.equal(await first.count(), 0, 'the virtual list removed the first card from the DOM');
      const start = proxy.requests.length;
      await page.evaluate(() => window.scrollTo(0, 0)); await settledFrames(page);
      assert.deepEqual(await page.evaluate(visiblePaths), original, 'returning to the first screen immediately restores its images');
      assert.ok(!proxy.requests.slice(start).some(r => original.includes(r.file)), 'recently viewed virtual thumbnails make no repeat requests');
      record('201-photo virtual album: detached cards restore recently viewed thumbnails on return without a request');

      const revisit = proxy.requests.length;
      await page.evaluate(() => window.scrollTo(0, document.documentElement.scrollHeight));
      await uncached.locator('img[data-ready=true]').waitFor();
      assert.ok(proxy.requests.slice(revisit).some(r => r.file === 'virtual-album/photo-199.png' && r.method === 'GET' && r.status === 200),
        'no-store thumbnail is fetched again when its virtual card is recreated');
      await page.evaluate(() => window.scrollTo(0, 0)); await first.locator('img[data-ready=true]').waitFor();
      assert.equal(await last.count(), 0, 'the last preview is detached when refreshing from the top');
      await page.locator('#more-button').click();
      const refreshed = proxy.requests.length;
      const listed = page.waitForResponse(r => new URL(r.url()).pathname === '/api/files_stream');
      await page.getByRole('menuitem', {name:'刷新当前目录', exact:true}).click();
      assert.equal((await listed).status(), 200);
      // The headless shell can leave response.finished() pending for NDJSON
      // even after Gallery has consumed the stream and rendered the new cards.
      await page.locator('#files:not([aria-busy]) article[aria-setsize="201"] img[data-ready=true]').first().waitFor();
      await page.evaluate(() => window.scrollTo(0, document.documentElement.scrollHeight));
      await last.locator('img[data-ready=true]').waitFor();
      assert.ok(proxy.requests.slice(refreshed).some(r => r.file === 'virtual-album/photo-200.png' && r.status === 200),
        'refreshing the directory drops detached previews and revalidates before reuse');

      const height = await page.evaluate(() => document.documentElement.scrollHeight);
      for (let y = 0; y < height; y += 600) {
        await page.evaluate(y => window.scrollTo(0, y), y); await settledFrames(page);
        await visibleReady();
      }
      const afterFullAlbum = proxy.requests.length;
      await page.evaluate(() => window.scrollTo(0, 0));
      await first.locator('img[data-ready=true]').waitFor();
      assert.ok(proxy.requests.slice(afterFullAlbum).some(r => r.file === 'virtual-album/photo-000.png' && r.method === 'HEAD'),
        'earliest decoded thumbnails are evicted as the virtual album exceeds the retention limit');
      record('directory refresh and scrolling beyond the retained set both revalidate the earlier thumbnails');
    } finally { await virtualContext.close(); }
    proxy.reset("img-src 'self'"); proxy.faults = true;
    let context = await browser.newContext({viewport:{width:1360, height:900}});
    try {
      const page = await login(context, 'faults');
      const retry = page.getByRole('article', {name:'retry.png', exact:true}).locator('img');
      await until(() => retry.evaluate(img => img.naturalWidth > 1 && !img.hidden), 'thumbnail recovery after 503 then 409');
      await until(() => proxy.requests.some(r => r.file === 'faults/oversized.png' && (r.cancelled || r.finished)), 'oversized response finished or cancelled');
      const retries = proxy.requests.filter(r => r.file === 'faults/retry.png' && r.destination !== 'image');
      assert.deepEqual(retries.map(r => r.status), [503, 409, 200]);
      assert.ok(retries[1].started - retries[0].started >= 900, 'Retry-After backoff honored');
      assert.ok(retries[2].started - retries[1].started >= 900, 'source changes also use bounded backoff');
      const nativeRetry = proxy.requests.filter(r => r.file === 'faults/retry.png' && r.destination === 'image');
      assert.equal(nativeRetry.length, 1); assert.ok(new URL(nativeRetry[0].path, proxy.base).searchParams.has('resize'));
      for (const file of ['denied.png', 'oversized.png']) {
        const requests = proxy.requests.filter(r => r.file === 'faults/' + file);
        assert.equal(requests.length, 1, file + ' does not trigger a same-origin image fallback');
        assert.notEqual(requests[0].destination, 'image');
        assert.equal(await page.getByRole('article', {name:file, exact:true}).locator('img').evaluate(img => img.naturalWidth), 0);
      }
      await Promise.all(proxy.cacheChecks); assert.ifError(proxy.error);
      record('503 queue pressure followed by a 409 file replacement retries with backoff and displays the current thumbnail');
      record('403 denial and chunked responses over 16 MiB never bypass fetch checks through an image fallback');
    } finally { await context.close(); }
    proxy.reset("default-src * data: 'unsafe-eval' 'unsafe-inline'", true);
    context = await browser.newContext({viewport:{width:1360, height:900}});
    try {
      const page = await login(context, 'pixels');
      for (const name of ['pixel.png', 'cover']) {
        const image = page.getByRole('article', {name, exact:true}).locator('img');
        await image.waitFor({state:'visible'});
        assert.equal(await image.evaluate(img => img.complete && img.naturalWidth === 1 && img.naturalHeight === 1 && img.dataset.ready === 'true'),
          true, name + ' displays its real one-pixel thumbnail');
      }
      for (const name of ['empty', 'legacy-empty']) {
        const empty = page.getByRole('article', {name, exact:true}).locator('img');
        await until(() => empty.evaluate(img => img.complete && img.naturalWidth === 1), 'empty-folder placeholder decoded');
        assert.equal(await empty.evaluate(img => img.hidden && !img.dataset.ready), true);
      }
      record('real one-pixel photos and covers are visible; empty folders keep their icon with either the marker or the legacy ETag');
      // Native builds without ImageMagick report an unavailable fallback
      // decoder (503); installations with it reject this invalid PNG (422).
      const invalid = () => proxy.requests.filter(r => r.file === 'pixels/image.png');
      await until(() => invalid().some(r => r.status === 422) ||
        (invalid().length === 3 && invalid().every(r => r.status === 503)), 'invalid image finishes its allowed attempts');
      assert.equal(await page.getByRole('article', {name:'image.png', exact:true}).locator('img').evaluate(img => img.naturalWidth), 0);
      await replaceImage('pixels');
      await page.locator('#more-button').click();
      await page.getByRole('menuitem', {name:'刷新当前目录', exact:true}).click();
      const repaired = page.getByRole('article', {name:'image.png', exact:true}).locator('img[data-ready=true]');
      await repaired.waitFor();
      assert.deepEqual(await repaired.evaluate(img => [img.naturalWidth, img.naturalHeight]), [180, 320]);
      record('refreshing the directory after replacing an undecodable PNG displays the new photo');
    } finally { await context.close(); }
    proxy.reset(''); proxy.faults = true;
    context = await browser.newContext({viewport:{width:1100, height:650}});
    try {
      const page = await login(context, 'virtual-album');
      const photo = page.getByRole('article', {name:'photo-000.png', exact:true});
      const attempts = () => proxy.requests.filter(r => r.file === 'virtual-album/photo-000.png');
      await until(() => attempts().length === 3, 'transient gateway errors exhaust one retry batch');
      assert.deepEqual(attempts().map(r => r.status), [502, 504, 503]);
      await delay(3100);
      assert.equal(attempts().length, 3, 'an unchanged viewport does not start endless retries');
      proxy.faults = false;
      await page.evaluate(() => window.scrollTo(0, document.documentElement.scrollHeight));
      await photo.waitFor({state:'detached'});
      await page.evaluate(() => window.scrollTo(0, 0));
      await photo.locator('img[data-ready=true]').waitFor();
      assert.deepEqual(attempts().map(r => r.status), [502, 504, 503, 200]);
      assert.deepEqual(proxy.requests.filter(r => r.file === 'virtual-album/photo-001.png').map(r => r.status), [403],
        'scrolling back does not rearm permanent failures');
      record('temporary gateway failures stop after three attempts; revisiting a virtual card starts a fresh request');

      const disconnected = new Map();
      page.on('requestfailed', request => {
        const url = new URL(request.url()), file = url.searchParams.get('file');
        if (url.searchParams.has('resize') && file?.startsWith('virtual-album/') &&
            request.failure()?.errorText.includes('INTERNET_DISCONNECTED'))
          disconnected.set(file, (disconnected.get(file) || 0) + 1);
      });
      await context.setOffline(true);
      await page.evaluate(() => window.scrollTo(0, document.documentElement.scrollHeight / 2));
      await until(() => [...disconnected.values()].includes(3), 'cold thumbnail attempts while disconnected');
      const [file] = [...disconnected].find(([, count]) => count === 3);
      await context.setOffline(false);
      const restored = page.getByRole('article', {name:path.basename(file), exact:true}).locator('img[data-ready=true]');
      await restored.waitFor({state:'attached'});
      assert.ok(await restored.evaluate(img => img.naturalWidth > 1));
      record('reconnecting restores a thumbnail whose network retries were exhausted, without scrolling or refreshing');
    } finally { await context.close(); }
    for (const [directory, action] of [['cancel', 'navigation'], ['cancel-scroll', 'scroll']]) {
      proxy.reset("img-src 'self'");
      context = await browser.newContext({viewport:{width:1360, height:900}});
      try {
        const page = await login(context, directory);
        await settledFrames(page);
        const heldRequests = () => proxy.requests.filter(r => r.file === directory + '/held.png');
        await until(() => heldRequests().length > 0, action + ' current held request');
        const [pending] = heldRequests();
        assert.equal(heldRequests().length, 1, 'streaming a second batch keeps the first thumbnail request');
        assert.equal(pending.cancelled, false);
        assert.notEqual(pending.destination, 'image');
        if (action === 'navigation') {
          await page.locator('#breadcrumbs').getByRole('button', {name:'文件空间', exact:true}).click();
          await page.getByRole('article', {name:'empty', exact:true}).waitFor();
        } else await page.mouse.wheel(0, 20000);
        await until(() => pending.cancelled, action + ' abort of the current request');
        await settledFrames(page);
        assert.equal(heldRequests().length, 1, action + ' does not issue another thumbnail request');
        record(action + ': abort releases the pending thumbnail without issuing a fallback image request');
        if (action === 'navigation') {
          const loaded = page.waitForResponse(response => new URL(response.url()).pathname === '/api/trash_list');
          await page.getByRole('button', {name:'回收站', exact:true}).click();
          const response = await loaded;
          assert.equal(response.status(), 200); assert.equal((await response.json()).max_bytes, 0);
          const trash=page.getByRole('region',{name:'回收站',exact:true});
          await trash.getByText(/不限容量/).waitFor();
          await page.screenshot({path:report.replace(/\.json$/, '') + '-trash.png', fullPage:true});
          await page.locator('#breadcrumbs').getByRole('button',{name:'文件空间',exact:true}).click();
          await page.getByRole('article',{name:'empty',exact:true}).waitFor();
          record('default trash API and recycle bin workspace report unlimited byte capacity without an extra Docker parameter');
        }
      } finally { await context.close(); }
    }
    assert.deepEqual(errors, []);
    const result = {status:'passed', check_count:checks.length, checks, cases, runtime:config.runtime,
      cache_file_identity_check:config.cache_probe === false ? 'skipped: remote fixture filesystem is not local to the browser' : 'passed',
      source_sha256:config.source_sha256, artifact_sha256:config.artifact_sha256};
    await fs.writeFile(report, JSON.stringify(result, null, 2) + '\n');
    console.log(JSON.stringify(result));
  } catch (error) {
    if (currentPage && !currentPage.isClosed()) await currentPage.screenshot({path:report.replace(/\.json$/, '') + '-failure.png', fullPage:true}).catch(() => {});
    await fs.writeFile(report, JSON.stringify({status:'failed', checks, error:redact(error), runtime:config.runtime,
      active_policy:proxy.policy, csp_violations:lastCspViolations,
      generated_requests:proxy.requests.filter(r => generated(new URL(r.path, proxy.base))).map(r => ({path:r.path,status:r.status,destination:r.destination})),
      source_sha256:config.source_sha256, artifact_sha256:config.artifact_sha256}, null, 2) + '\n');
    throw error;
  } finally { clearTimeout(deadline); await browser.close(); await proxy.close(); }
}
(async () => {
  let input = ''; for await (const part of process.stdin) input += part;
  const config = JSON.parse(input), report = path.resolve(process.argv[2] || 'test-results/thumbnail-csp.json');
  await fs.mkdir(path.dirname(report), {recursive:true}); await main(config, report);
})().catch(error => {
  console.error(redact(error.stack || error)); process.exitCode = 1;
});
