#!/usr/bin/env node
// Bounded, isolated browsing checks. The latency gates below are deterministic
// scheduling fixtures, not throughput benchmarks or resource-pressure tests.
// Pass --webkit to repeat the native photo cancellation check in iPhone emulation.
const fs = require("node:fs/promises");
const os = require("node:os");
const path = require("node:path");
const http = require("node:http");
const net = require("node:net");
const crypto = require("node:crypto");
const { StringDecoder } = require("node:string_decoder");
const assert = require("node:assert/strict");
const { spawn, spawnSync } = require("node:child_process");
const { chromium, webkit, devices } = require(process.env.PLAYWRIGHT_MODULE || path.resolve(".cache/ui-test/node_modules/playwright"));

const args = process.argv.slice(2);
const binary = path.resolve(args[0] && !args[0].startsWith("--") ? args[0] : "bin/gallery");
const baselineAt = args.indexOf("--baseline");
const baseline = baselineAt < 0 ? null : path.resolve(args[baselineAt + 1]);
const reportDir = path.resolve("test-results");
const total = 1505;
const checks = [];
const layouts = [["列表", "list"], ["缩略列表", "image-list"], ["网格", "grid"], ["方块", "blocks"], ["横向瀑布流", "rows"], ["纵向瀑布流", "columns"]];
const delay = (ms) => new Promise((resolve) => setTimeout(resolve, ms));
const record = (label) => { checks.push(label); console.log("PASS " + label); };
async function until(test, label, timeout = 15000) {
  const deadline = Date.now() + timeout;
  while (!(await test())) {
    if (Date.now() > deadline) throw Error("Timed out: " + label);
    await delay(25);
  }
}
async function freePort() {
  const server = net.createServer();
  await new Promise((resolve, reject) => { server.once("error", reject); server.listen(0, "127.0.0.1", resolve); });
  const port = server.address().port;
  await new Promise((resolve) => server.close(resolve));
  return port;
}
const hash = async (file) => crypto.createHash("sha256").update(await fs.readFile(file)).digest("hex");
const card = (page, name) => page.getByRole("article", { name, exact: true });
const metadataCount = (entries) => entries.filter((entry) => entry.image !== undefined || entry.panorama_resized !== undefined).length;
async function ready(page) {
  await page.waitForFunction(() => document.querySelector("#files") && document.querySelector("#files").getAttribute("aria-busy") !== "true");
}
async function top(page) { await page.evaluate(() => window.scrollTo(0, 0)); await delay(100); }
async function bottom(page) { await page.evaluate(() => window.scrollTo(0, document.documentElement.scrollHeight)); await delay(100); }
async function selectLayout(page, label) {
  await top(page);
  await page.locator("#layout-button").click();
  await page.getByRole("menuitem", { name: label, exact: true }).click();
  await delay(75);
}
async function home(page) {
  await top(page);
  // This fixture only opens first-level albums. At the root there is no parent to click.
  const parent = page.locator("#breadcrumbs").getByRole("button", { name: /^(文件空间|上一级)$/ });
  if (await parent.count()) await parent.click();
  await card(page, "big").waitFor();
  await ready(page);
}
async function openFolder(page, name) { await card(page, name).click(); await ready(page); }
async function selectionCount(page) {
  return Number((await page.locator("#selection-count").textContent()).match(/\d+/)?.[0] || 0);
}
async function selectAll(page) {
  await page.locator("#folder-name").click();
  await page.keyboard.press(process.platform === "darwin" ? "Meta+a" : "Control+a");
}

async function visibleGeometry(page, label) {
  const geometry = await page.evaluate(() => {
    const container = document.querySelector("#files").getBoundingClientRect();
    const rect = (box) => ({ left: box.left, right: box.right, top: box.top, bottom: box.bottom, width: box.width, height: box.height });
    return {
      viewport_width: document.documentElement.clientWidth,
      document_width: document.documentElement.scrollWidth,
      container: rect(container),
      cards: [...document.querySelectorAll("#files .file-card")].map((element) => ({ path: element.dataset.path, ...rect(element.getBoundingClientRect()) }))
        .filter((box) => box.bottom > 0 && box.top < innerHeight),
    };
  });
  assert.ok(geometry.cards.length > 0, label + ": at least one visible card");
  assert.ok(geometry.container.width > 0, label + ": positive container width");
  assert.ok(geometry.document_width <= geometry.viewport_width + 1, label + ": document has no horizontal overflow");
  assert.ok(geometry.container.left >= -1 && geometry.container.right <= geometry.viewport_width + 1, label + ": file container fits the viewport");
  for (const box of geometry.cards) {
    assert.ok(box.width > 0 && box.height > 0, label + ": positive card dimensions for " + box.path);
    assert.ok(box.left >= geometry.container.left - 1 && box.right <= geometry.container.right + 1, label + ": card fits its container: " + box.path);
  }
  for (let i = 0; i < geometry.cards.length; i++) {
    for (let j = i + 1; j < geometry.cards.length; j++) {
      const a = geometry.cards[i], b = geometry.cards[j];
      const overlapX = Math.min(a.right, b.right) - Math.max(a.left, b.left);
      const overlapY = Math.min(a.bottom, b.bottom) - Math.max(a.top, b.top);
      assert.ok(overlapX <= 1 || overlapY <= 1, `${label}: cards do not overlap: ${a.path}, ${b.path}`);
    }
  }
  return { visible_cards: geometry.cards.length, container_width: geometry.container.width, document_width: geometry.document_width, viewport_width: geometry.viewport_width, positive_dimensions: true, horizontal_overflow: false, overlapping_cards: false };
}

async function makeData(folder) {
  const data = path.join(folder, "data");
  await fs.mkdir(data);
  for (const dir of ["big", "partial", "slow", "thumbs", "cancel-thumbs", "pictures", "__proto__"]) await fs.mkdir(path.join(data, dir));
  for (const name of ["constructor", "中文文件.txt"]) await fs.writeFile(path.join(data, name), "Legal filename fixture\n");
  for (const name of ["__proto__", "constructor", "中文文件.txt", "排序", "Sort"]) await fs.writeFile(path.join(data, "__proto__", name), "Legal filename fixture\n");
  await fs.mkdir(path.join(data, "__proto__", "全部文件", "empty"), { recursive: true });
  for (const name of ["take1.txt", "take01.txt", "take001.txt"]) {
    const file = path.join(data, "__proto__", name);
    await fs.writeFile(file, "Same size and date\n");
    await fs.utimes(file, 1600000000, 1600000000);
  }
  // Sequential bounded writes also avoid turning fixture creation into a load test.
  for (let i = 0; i < 1500; i++) await fs.writeFile(path.join(data, "big", `file-${String(i).padStart(4, "0")}.txt`), `Fixture ${i}\n`);
  await fs.writeFile(path.join(data, "big", "zz-last.txt"), "Last item\n");
  await fs.utimes(path.join(data, "big", "zz-last.txt"), 946684800, 946684800);
  for (const dir of ["partial", "slow"]) {
    for (let i = 0; i < 300; i++) await fs.writeFile(path.join(data, dir, `${dir}-${String(i).padStart(3, "0")}.txt`), "Small stream fixture\n");
  }
  const image = spawnSync("python3", ["-c", "import runpy,sys; sys.stdout.buffer.write(runpy.run_path('scripts/test-deployment.py')['png']())"], { maxBuffer: 1 << 20 });
  assert.equal(image.status, 0, image.stderr?.toString());
  await fs.writeFile(path.join(data, "__proto__", "preview-全部文件.png"), image.stdout);
  for (const [dir, count] of [["big", 4], ["thumbs", 16], ["cancel-thumbs", 16]]) {
    for (let i = 0; i < count; i++) await fs.writeFile(path.join(data, dir, `image-${String(i).padStart(2, "0")}.png`), image.stdout);
  }
  const pictureTemplates = [];
  for (const [width, height] of [[300, 700], [700, 300]]) {
    const result = spawnSync("python3", ["-c", "import runpy,sys; sys.stdout.buffer.write(runpy.run_path('scripts/test-deployment.py')['png'](int(sys.argv[1]),int(sys.argv[2])))", String(width), String(height)], { maxBuffer: 1 << 20 });
    assert.equal(result.status, 0, result.stderr?.toString());
    pictureTemplates.push(result.stdout);
  }
  for (let i = 0; i < 201; i++) {
    // A run of portraits in the middle makes delayed masonry reflow observable.
    const picture = pictureTemplates[i >= 90 && i < 165 ? 0 : i % 2];
    await fs.writeFile(path.join(data, "pictures", `picture-${String(i).padStart(3, "0")}.png`), picture);
  }
  return data;
}

// Forward real requests to Go. Only explicitly armed gates delay a small normal
// response, permitting a reproducible incremental-display/cancellation check.
class ObserveProxy {
  constructor(upstream) {
    this.upstream = new URL(upstream);
    this.listings = [];
    this.metadata = [];
    this.streamGate = null;
    this.imageGate = null;
    this.connections = new Set();
  }
  async start() {
    this.server = http.createServer((request, response) => this.handle(request, response));
    this.server.on("connection", (socket) => { this.connections.add(socket); socket.once("close", () => this.connections.delete(socket)); });
    await new Promise((resolve, reject) => { this.server.once("error", reject); this.server.listen(0, "127.0.0.1", resolve); });
    this.base = `http://127.0.0.1:${this.server.address().port}`;
  }
  armStream(dir, throughPath) {
    const gate = { dir, firstSent: false, throughPath, cancelled: false, completed: false, release: null };
    this.streamGate = gate;
    return gate;
  }
  armImages(dir, resized) {
    const gate = { dir, resized, held: [], cancelled: 0 };
    this.imageGate = gate;
    return gate;
  }
  handle(request, response) {
    const pieces = [];
    request.on("data", (piece) => pieces.push(piece));
    request.on("end", async () => {
      const body = Buffer.concat(pieces), url = new URL(request.url, this.base);
      let payload = {};
      try { payload = JSON.parse(body); } catch {}
      const action = url.pathname.slice("/api/".length);
      const dir = payload.dir ?? url.searchParams.get("dir") ?? "";
      if (action === "file" && url.searchParams.has("resize") && this.thumbnailFault &&
          await this.thumbnailFault(url.searchParams.get("file"), response)) return;
      if (action === "file_metadata") this.metadata.push({ file: payload.file, at: Date.now() });
      const imageGate = this.imageGate;
      if (action === "file" && imageGate && url.searchParams.has("resize") === imageGate.resized &&
          url.searchParams.get("file")?.startsWith(imageGate.dir + "/")) {
        const entry = { file: url.searchParams.get("file"), cancelled: false, response };
        imageGate.held.push(entry);
        response.once("close", () => { if (!response.writableEnded) { entry.cancelled = true; imageGate.cancelled++; } });
        // Hold the browser connection open to observe cancellation at the server.
        return;
      }
      const stream = action === "files_stream";
      const listing = ["files", "files_stream"].includes(action) ? { action, dir, started: Date.now(), entries: 0, metadata_entries: 0, batches: 0 } : null;
      if (listing) this.listings.push(listing);
      const gate = stream && this.streamGate?.dir === dir ? this.streamGate : null;
      const upstream = http.request({ hostname: this.upstream.hostname, port: this.upstream.port, path: request.url, method: request.method, headers: request.headers }, (incoming) => {
        response.writeHead(incoming.statusCode, incoming.headers);
        if (!stream && action !== "files") { incoming.pipe(response); return; }
        let pending = "", all = [], held = [], paused = false, ended = false;
        const decoder = new StringDecoder("utf8");
        const send = (line) => {
          if (paused) { held.push(line); return; }
          if (!response.destroyed) response.write(line);
          if (gate && !gate.firstSent) {
            let row;
            try { row = JSON.parse(line); } catch {}
            if (row?.type === "files" && row.files.length && (!gate.throughPath || row.files.some(file => file.path === gate.throughPath))) {
              gate.firstSent = true;
              gate.first_sent_at = Date.now();
              paused = true;
            }
          }
        };
        if (gate) gate.release = () => {
          paused = false;
          for (const line of held) if (!response.destroyed) response.write(line);
          held = [];
          if (ended && !response.destroyed) { gate.completed = true; response.end(); }
        };
        incoming.on("data", (piece) => {
          if (!stream) { all.push(piece); return; }
          pending += decoder.write(piece);
          let newline;
          while ((newline = pending.indexOf("\n")) >= 0) {
            const line = pending.slice(0, newline + 1); pending = pending.slice(newline + 1);
            try {
              const row = JSON.parse(line);
              if (row.type === "files") {
                listing.entries += row.files.length; listing.metadata_entries += metadataCount(row.files); listing.batches++;
                listing.first_batch_ms ??= Date.now() - listing.started;
              }
            } catch {}
            send(line);
          }
        });
        incoming.on("end", () => {
          ended = true;
          listing.duration_ms = Date.now() - listing.started;
          if (!stream) {
            const bytes = Buffer.concat(all);
            try { const value = JSON.parse(bytes); const entries = Object.values(value.files || {}); listing.entries = entries.length; listing.metadata_entries = metadataCount(entries); } catch {}
            response.end(bytes);
          } else {
            pending += decoder.end();
            if (pending) send(pending);
            if (!paused && !response.destroyed) { if (gate) gate.completed = true; response.end(); }
          }
        });
        incoming.on("error", () => response.destroy());
      });
      response.once("close", () => { if (!response.writableEnded) { if (gate) gate.cancelled = true; upstream.destroy(); } });
      upstream.on("error", (error) => { if (!response.headersSent && !response.destroyed) { response.writeHead(502); response.end(error.message); } else response.destroy(); });
      upstream.end(body);
    });
  }
  async close() {
    for (const socket of this.connections) socket.destroy();
    await new Promise((resolve) => this.server.close(resolve));
  }
}

async function startService(folder, data, executable) {
  const state = path.join(folder, "state"); await fs.mkdir(state);
  const port = await freePort(), password = crypto.randomBytes(24).toString("hex");
  const config = path.join(folder, "config.json"), logPath = path.join(folder, "service.log");
  await fs.writeFile(config, JSON.stringify({
    root: data, state_dir: state, listen: `127.0.0.1:${port}`, username: "browse-test", password,
    allow_all: true, layout: "grid", lang_default: "zh", folder_preview_image: false,
    users: { "cover-test": { password, root: "__proto__", folder_preview_image: true } },
  }), { mode: 0o600 });
  const log = await fs.open(logPath, "w"), env = { ...process.env };
  for (const key of Object.keys(env)) if (key.startsWith("GALLERY_")) delete env[key];
  const processHandle = spawn(executable, ["-config", config], { env, stdio: ["ignore", log.fd, log.fd] });
  const proxy = new ObserveProxy(`http://127.0.0.1:${port}`);
  const stop = async () => {
    if (proxy.server) await proxy.close();
    if (processHandle.exitCode === null) {
      processHandle.kill("SIGTERM");
      await Promise.race([new Promise((resolve) => processHandle.once("exit", resolve)), delay(5000).then(() => { if (processHandle.exitCode === null) processHandle.kill("SIGKILL"); })]);
    }
    await log.close();
  };
  try {
    await until(async () => { if (processHandle.exitCode !== null) throw Error("Fixture service exited"); try { return (await fetch(`http://127.0.0.1:${port}/healthz`)).ok; } catch { return false; } }, "local fixture startup");
    await proxy.start();
    return { proxy, password, logPath, stop };
  } catch (error) { await stop(); throw error; }
}

async function listingMetrics(page, proxy, strict) {
  const started = Date.now();
  await card(page, "big").click();
  await page.locator("#files .file-card").first().waitFor();
  const firstVisible = Date.now() - started;
  await ready(page);
  const complete = Date.now() - started, measured = [];
  for (const [label, css] of layouts) {
    await selectLayout(page, label);
    assert.match(await page.locator("#files").getAttribute("class"), new RegExp("layout-" + css + "(?: |$)"));
    const firstDOM = await page.locator("#files .file-card").count();
    if (strict) assert.ok(firstDOM > 0 && firstDOM < 400 && firstDOM < total / 3, `${css} first-screen DOM is bounded: ${firstDOM}`);
    let geometry;
    if (strict) {
      geometry = await visibleGeometry(page, "desktop " + css);
      await page.screenshot({ path: path.join(reportDir, `browse-performance-${css}.png`) });
    }
    await bottom(page);
    await card(page, "zz-last.txt").waitFor();
    const lastDOM = await page.locator("#files .file-card").count();
    if (strict) assert.ok(lastDOM > 0 && lastDOM < 400, `${css} last-screen DOM is bounded: ${lastDOM}`);
    measured.push({ layout: css, first_screen_cards: firstDOM, last_screen_cards: lastDOM, last_item_reachable: true, ...(geometry ? { first_screen_geometry: geometry } : {}) });
  }
  const listing = proxy.listings.find((entry) => entry.dir === "big");
  assert.ok(listing, "directory navigation requested its listing from the backend");
  assert.equal(listing.entries, total);
  if (strict) { assert.equal(listing.action, "files_stream"); assert.equal(listing.metadata_entries, 0); record("all six layouts keep card DOM bounded, have non-overlapping visible geometry and reach the last of 1505 entries"); }
  return { fixture_entries: total, first_cards_visible_ms: firstVisible, listing_complete_ms: complete, layouts: measured, listing };
}

async function checkMobileLayouts(page) {
  const original = page.viewportSize(), measurements = [];
  await page.setViewportSize({ width: 390, height: 844 });
  try {
    for (const [label, css] of [["网格", "grid"], ["纵向瀑布流", "columns"]]) {
      await selectLayout(page, label);
      const first = await visibleGeometry(page, "mobile " + css + " first screen");
      await page.screenshot({ path: path.join(reportDir, `browse-performance-mobile-${css}.png`) });
      await bottom(page);
      await card(page, "zz-last.txt").waitFor();
      const last = await visibleGeometry(page, "mobile " + css + " last screen");
      const lastBox = await card(page, "zz-last.txt").boundingBox();
      assert.ok(lastBox && lastBox.y < 844 && lastBox.y + lastBox.height > 0, "mobile " + css + ": last entry is in the viewport");
      assert.ok(await page.locator("#files .file-card").count() < 400, "mobile " + css + ": card DOM stays bounded");
      measurements.push({ layout: css, viewport: { width: 390, height: 844 }, first_screen_geometry: first, last_screen_geometry: last, last_item_reachable: true });
    }
    record("mobile grid and columns reach the final entry with bounded DOM and no horizontal overflow or visible-card overlap");
    await page.setViewportSize({ width: 320, height: 720 });
    for (const label of ["列表", "缩略列表"]) {
      await selectLayout(page, label);
      for (const key of ["date", "type", "size", "name"]) {
        const button = page.locator(`#list-heading button[data-sort="${key}"]`);
        const box = await button.boundingBox();
        assert.ok(box && box.width >= 44 && box.height >= 44 && box.x >= 0 && box.x + box.width <= 320);
        await button.click();
        assert.equal(await page.locator("#sort").inputValue(), key);
        assert.equal(await button.getAttribute("data-direction"), "asc");
        const visibleField = ["date", "type"].includes(key) ? key : "size";
        const row = page.locator("#files .file-card").first();
        for (const field of ["date", "type", "size"])
          assert.equal(await row.locator(".file-" + field).isVisible(), field === visibleField);
      }
    }
    record("both 320px list layouts expose all four sortable headings with 44px touch targets");
    return measurements;
  } finally { await page.setViewportSize(original); await top(page); }
}

async function settleVisiblePictures(page) {
  let previous = "", stableSince = Date.now();
  await until(async () => {
    const state = await page.evaluate(() => {
      const cards = [...document.querySelectorAll("#files .file-card")].map((card) => ({ card, box: card.getBoundingClientRect() }))
        .filter(({ box }) => box.bottom > 0 && box.top < innerHeight);
      return {
        loaded: cards.length > 0 && cards.every(({ card }) => {
          const image = card.querySelector("img");
          return image?.dataset.ready === "true" && image.complete && image.naturalWidth > 0;
        }),
        geometry: cards.map(({ card, box }) => [card.dataset.path, box.x, box.y, box.width, box.height].map((value) => typeof value === "number" ? Math.round(value * 10) / 10 : value)),
      };
    });
    const signature = JSON.stringify(state.geometry);
    if (!state.loaded || signature !== previous) { stableSince = Date.now(); previous = signature; }
    // The implementation batches ratio-driven reflow for 200 ms. Require
    // loaded visible pictures and a longer stable interval, not a fixed sleep.
    return state.loaded && Date.now() - stableSince >= 350;
  }, "visible picture dimensions and ratio-driven layout settle", 20000);
}

async function checkDelayedPicturePosition(page, proxy) {
  let release, waiting = 0;
  const gate = new Promise(resolve => { release = resolve; });
  proxy.thumbnailFault = async (file, response) => {
    if (file?.startsWith("pictures/picture-1")) { waiting++; await gate; }
    return response.destroyed;
  };
  let anchor;
  try {
    await page.evaluate(() => window.scrollTo(0, document.documentElement.scrollHeight * 0.62));
    await until(() => waiting >= 4, "scrolled thumbnails waiting for their dimensions");
    anchor = await page.locator("#files article").evaluateAll(cards => cards.map(card => {
      const r = card.getBoundingClientRect(); return {path:card.dataset.path, top:r.top, bottom:r.bottom};
    }).filter(r => r.top < innerHeight && r.bottom > 0).sort((a, b) => Math.abs(a.top) - Math.abs(b.top))[0]);
    assert.ok(anchor);
  } finally { proxy.thumbnailFault = null; release(); }
  await settleVisiblePictures(page);
  const box = await card(page, path.basename(anchor.path)).boundingBox();
  assert.ok(box && Math.abs(box.y - anchor.top) < 2, "delayed dimensions keep the current photo at its original viewport offset");
  record("the photo being viewed stays in place when delayed portrait thumbnails reflow the masonry");
}

async function checkPictureLayouts(page, proxy) {
  const original = page.viewportSize(), measured = [];
  try {
    for (const [label, css, viewport] of [
      ["横向瀑布流", "rows", { width: 1440, height: 1000 }],
      ["纵向瀑布流", "columns", { width: 1440, height: 1000 }],
      ["网格", "grid", { width: 390, height: 844 }],
      ["纵向瀑布流", "columns", { width: 390, height: 844 }],
    ]) {
      await page.setViewportSize(viewport);
      await home(page);
      // A fresh listing discards any previously learned ratios; each variant
      // exercises thumbnails supplying portrait/landscape dimensions again.
      await page.locator("#more-button").click();
      await page.getByRole("menuitem", { name: "刷新当前目录", exact: true }).click();
      await ready(page);
      await selectLayout(page, label);
      await openFolder(page, "pictures");
      assert.match(await page.locator("#files").getAttribute("class"), /(?:^| )virtual-files(?: |$)/);
      await settleVisiblePictures(page);
      const first = await visibleGeometry(page, `${viewport.width}px picture ${css} first screen`);
      const portrait = card(page, "picture-000.png"), landscape = card(page, "picture-001.png");
      const imageRatios = await Promise.all([portrait, landscape].map((item) => item.locator("img").evaluate((image) => image.naturalWidth / image.naturalHeight)));
      assert.ok(imageRatios[0] < 0.6 && imageRatios[1] > 2, "real portrait and landscape thumbnails are decoded");
      const portraitBox = await portrait.boundingBox(), landscapeBox = await landscape.boundingBox();
      if (css === "rows") assert.ok(portraitBox.width < landscapeBox.width * 0.65, "row widths reflect asynchronously loaded image ratios");
      if (css === "columns") assert.ok(portraitBox.height > landscapeBox.height * 1.5, "column heights reflect asynchronously loaded image ratios");
      const screenshot = `browse-performance-pictures-${viewport.width > 800 ? "desktop" : "mobile"}-${css}.png`;
      await page.screenshot({ path: path.join(reportDir, screenshot) });
      if (css === "columns" && viewport.width > 800) {
        await checkDelayedPicturePosition(page, proxy);
        const visiblePaths = () => page.locator("#files article").evaluateAll(cards => cards.filter(card => {
          const r = card.getBoundingClientRect();
          return r.top < innerHeight && r.bottom > 0;
        }).map(card => card.dataset.path));
        for (const size of [{width:390, height:844}, viewport]) {
          const before = await visiblePaths();
          await page.setViewportSize(size);
          await settleVisiblePictures(page);
          const after = await visiblePaths();
          assert.ok(before.some(path => after.includes(path)), "resizing keeps the photos being viewed on screen");
        }
        record("changing a scrolled album between wide and narrow masonry keeps the current photos in view");
      }
      await bottom(page);
      await card(page, "picture-200.png").waitFor();
      await settleVisiblePictures(page);
      const lastBox = await card(page, "picture-200.png").boundingBox();
      assert.ok(lastBox && lastBox.y < viewport.height && lastBox.y + lastBox.height > 0, "last picture stays visible after image-driven reflow");
      const last = await visibleGeometry(page, `${viewport.width}px picture ${css} last screen`);
      assert.ok(await page.locator("#files .file-card").count() < 201, "picture layout retains less than the full directory in DOM");
      measured.push({ layout: css, viewport, fixture_images: 201, loaded_image_ratios: imageRatios, first_screen_geometry: first, last_screen_geometry: last, last_item_reachable: true, screenshot });
    }
    record("201 portrait/landscape images reflow correctly in desktop rows/columns and mobile grid/columns, without overlap or overflow and with the final picture reachable");
    return measured;
  } finally { await page.setViewportSize(original); await top(page); }
}

async function checkNarrowRows(browser, context, proxy) {
  const page = await browser.newPage({
    storageState: await context.storageState(), viewport: { width: 320, height: 720 }, isMobile: true, hasTouch: true,
  });
  try {
    await page.goto(proxy.base + "/?dir=pictures");
    await page.locator("#files.virtual-files article").first().waitFor();
    await selectLayout(page, "横向瀑布流");
    await settleVisiblePictures(page);
    await visibleGeometry(page, "320px picture rows");
    const portrait = card(page, "picture-000.png");
    // Tap inside the 44px hit areas, where adjacent controls used to overlap
    // after the wide photo following this portrait acquired its real dimensions.
    const box = await portrait.boundingBox();
    await page.touchscreen.tap(box.x + 40, box.y + 20);
    assert.ok(await portrait.getByRole("checkbox").isChecked());
    assert.ok(await page.locator("#context-menu").isHidden());
    const selected = await portrait.boundingBox();
    await page.touchscreen.tap(selected.x + selected.width - 40, selected.y + 20);
    assert.ok(await page.locator("#context-menu").isVisible());
    assert.ok(await portrait.getByRole("checkbox").isChecked());
    record("320px photo rows keep checkbox and menu taps separate after thumbnails resize");

    await page.goto(proxy.base);
    await card(page, "big").waitFor();
    await page.locator("#create-button").tap();
    await page.getByRole("menuitem", { name: "新建文件夹", exact: true }).tap();
    await page.locator("#dialog-content input").fill("侧栏测试");
    await page.locator("#dialog-submit").tap();
    const link = page.locator("#toast-region .toast-link");
    await link.waitFor();
    await page.locator("#sidebar-toggle").tap();
    assert.ok(await link.isHidden(), "a clickable receipt cannot cover the open sidebar");
    await page.keyboard.press("Escape");
    await link.waitFor();
    record("closing the phone sidebar restores the album link without covering navigation");
  } finally { await page.close(); }
}

async function checkSelection(page) {
  await page.locator("#search").fill("file-1499.txt");
  await until(async () => (await page.locator("#files .file-card").count()) === 1, "search finds offscreen entry");
  const row = card(page, "file-1499.txt");
  for (const layout of ["缩略列表", "列表"]) {
    await selectLayout(page, layout);
    const more = row.getByRole("button", { name: "操作 file-1499.txt" });
    assert.ok(await row.evaluate(item => {
      const rect = selector => item.querySelector(selector).getBoundingClientRect();
      return rect(".file-check").right <= rect(".file-preview").left &&
        rect(".file-size").right <= rect(".file-menu-button").left;
    }), layout + " has separate targets for selection, opening and actions");
    await more.press("Enter");
    await page.getByRole("menuitem", { name: "重命名", exact: true }).waitFor();
    await page.keyboard.press("Escape");
    assert.ok(await more.evaluate(button => button === document.activeElement));
  }
  await row.getByRole("checkbox").check();
  await page.locator("#clear-selection").press("Enter");
  assert.ok(await row.getByRole("checkbox").evaluate(input => input === document.activeElement && !input.checked));
  await row.getByRole("checkbox").check();
  await page.locator("#select-all").click();
  assert.ok(await row.getByRole("checkbox").evaluate(input => input === document.activeElement && !input.checked));
  await page.getByRole("button", { name: "清除搜索" }).click();
  record("both desktop lists expose file actions and return keyboard focus after closing menus and clearing picks");
  await page.locator("#sort").selectOption("name");
  const column = key => page.locator(`#list-heading button[data-sort="${key}"]`);
  const firstPath = () => page.locator("#files .file-card").first().getAttribute("data-path");
  await column("name").press("Enter");
  assert.equal(await page.locator("#sort-direction").getAttribute("aria-description"), "降序");
  await until(async () => (await page.locator("#files .file-card").first().getAttribute("data-path")) === "big/zz-last.txt", "descending sort includes previously offscreen last item");
  for (const [key, first] of [["date", "zz-last.txt"], ["type", "image-00.png"], ["size", "file-0000.txt"]]) {
    await column(key).click();
    assert.equal(await page.locator("#sort").inputValue(), key);
    assert.equal(await firstPath(), "big/" + first);
    assert.equal(await column(key).getAttribute("aria-description"), "升序");
    await column(key).click();
    assert.notEqual(await firstPath(), "big/" + first);
    assert.equal(await column(key).getAttribute("aria-description"), "降序");
  }
  await selectLayout(page, "缩略列表");
  assert.equal(await column("size").getAttribute("data-direction"), "desc");
  await page.emulateMedia({ forcedColors: "active" });
  const descendingIndicator = await column("size").screenshot();
  await page.locator("#sort-direction").click();
  assert.equal(await column("size").getAttribute("data-direction"), "asc");
  assert.equal(await page.locator("#sort-direction").getAttribute("aria-description"), "升序");
  assert.notDeepEqual(await column("size").screenshot(), descendingIndicator, "forced colors distinguish ascending from descending");
  await page.emulateMedia({ forcedColors: "none" });
  await page.locator("#sort").selectOption("random");
  assert.equal(await page.locator("#list-heading [data-direction]").count(), 0);
  await column("name").click();
  await selectLayout(page, "列表");
  record("all four column headings sort the entire folder and reflect toolbar changes across list layouts");
  await selectAll(page);
  await until(async () => (await selectionCount(page)) === total, "select all includes virtualized entries");
  await page.locator("#clear-selection").click();
  await card(page, "file-0000.txt").locator('input[type="checkbox"]').check();
  await bottom(page);
  await card(page, "zz-last.txt").click({ modifiers: ["Shift"] });
  await until(async () => (await selectionCount(page)) === total, "Shift range spans unrendered rows");
  assert.equal(await card(page, "zz-last.txt").getAttribute("aria-selected"), "true");
  await top(page); assert.equal(await card(page, "file-0000.txt").getAttribute("aria-selected"), "true");
  await page.locator("#clear-selection").click();
  record("search, descending sort, select-all and Shift selection cover offscreen entries without deleting files");
}

async function checkMetadata(page, proxy) {
  assert.equal(proxy.metadata.length, 0, "browsing has not requested per-image metadata");
  await page.locator("#search").fill("image-00.png");
  await card(page, "image-00.png").click();
  await until(() => proxy.metadata.some((request) => request.file === "big/image-00.png"), "preview requests image metadata on demand");
  await page.getByRole("button", { name: "文件信息", exact: true }).click();
  await until(async () => (await page.locator("#viewer-info").textContent()).includes("800 × 400"), "image details show actual dimensions");
  await page.locator("#viewer-close").click();
  await page.locator("#search").fill("");
  record("image metadata is absent during listing and loaded for preview details");
}

async function checkLegalNames(page, proxy) {
  await home(page);
  for (const name of ["__proto__", "constructor", "中文文件.txt"]) assert.equal(await card(page, name).count(), 1);
  await openFolder(page, "__proto__");
  for (const name of ["__proto__", "constructor", "中文文件.txt"]) assert.equal(await card(page, name).count(), 1);
  await selectLayout(page, "网格");
  assert.equal(await card(page, "全部文件").locator("img").count(), 0, "disabled folder previews also hide explicit covers");
  await selectLayout(page, "列表");
  await home(page);
  await openFolder(page, "__proto__");
  for (const name of ["__proto__", "constructor", "中文文件.txt"]) assert.equal(await card(page, name).count(), 1);
  record("legal __proto__, constructor and Chinese names survive stream indexing and directory revisits");
  await page.locator("#search").fill("take");
  const ascending = ["take001.txt", "take01.txt", "take1.txt"];
  const names = page.locator("#files .file-name");
  for (const key of ["date", "type", "size", "name"]) {
    const heading = page.locator(`#list-heading [data-sort="${key}"]`);
    await heading.press("Enter");
    assert.deepEqual(await names.allTextContents(), ascending);
    await heading.press("Space");
    assert.deepEqual(await names.allTextContents(), [...ascending].reverse());
  }
  record("all four sort columns deterministically reverse distinct filenames with equivalent natural sort keys");
  await page.locator("#language-select").selectOption("en");
  await page.getByRole("combobox", { name: "Sort", exact: true }).waitFor();
  await card(page, "take1.txt").waitFor();
  assert.equal(await page.locator("#search").inputValue(), "take");
  assert.deepEqual(await names.allTextContents(), [...ascending].reverse());
  assert.equal(await page.locator("#footer-count").innerText(), "3 of 9 matched");
  assert.match(await page.locator("#folder-summary").innerText(), /^1 folder · 8 files · .* · 3 of 9 matched$/);
  const filtered = page.locator("#files .file-card");
  await filtered.first().focus();
  for (const [key, index] of [["ArrowDown", 1], ["End", 2], ["ArrowUp", 1], ["Home", 0]]) {
    await page.keyboard.press(key);
    assert.ok(await filtered.nth(index).evaluate(el => el === document.activeElement));
  }
  assert.equal(await page.getByRole("button", { name: "Reverse sort order", exact: true }).getAttribute("aria-description"), "Descending");
  await page.locator("#search").fill("");
  await card(page, "排序").waitFor();
  assert.equal(await card(page, "排序").locator(".file-name").getAttribute("title"), "排序");
  assert.equal(await page.locator('.tree-row[data-path="__proto__/全部文件"] .tree-name').getAttribute("title"), "全部文件");
  assert.equal(await card(page, "Sort").count(), 1);
  assert.equal(await card(page, "排序").locator(".file-type").innerText(), "File");
  assert.equal(await card(page, "take1.txt").locator(".file-type").innerText(), "TXT");
  await openFolder(page, "全部文件");
  assert.equal(await page.locator("#folder-name").innerText(), "全部文件");
  assert.equal(await page.title(), "全部文件 · Gallery");
  await openFolder(page, "empty");
  assert.equal(await page.locator("#empty-state h2").innerText(), "This folder is empty");
  assert.ok(await page.locator("#list-heading").isHidden());
  assert.equal(await page.locator("#folder-summary").innerText(), "0 folders · 0 files · 0 B");
  assert.equal(await page.locator("#footer-count").innerText(), "0 items");
  const viewport = page.viewportSize();
  await page.setViewportSize({ width: 320, height: 720 });
  await page.getByRole("button", { name: "Show ancestor folders" }).click();
  const ancestors = page.locator("#context-menu");
  assert.deepEqual(await ancestors.getByRole("menuitem").allTextContents(), ["Library", "__proto__", "全部文件"]);
  await ancestors.getByRole("menuitem", { name: "Library", exact: true }).click();
  await page.setViewportSize(viewport);
  await card(page, "big").waitFor(); await ready(page);
  assert.equal(await page.locator("#folder-name").innerText(), "All files");
  assert.equal(await page.title(), "All files · Gallery");
  assert.equal(await page.locator('.tree-row[data-path=""] .tree-name').innerText(), "All files");
  assert.equal(await card(page, "big").locator(".file-type").innerText(), "Folder");
  const gate = proxy.armStream("partial");
  await card(page, "partial").click();
  try {
    await page.locator('#files .file-card[data-path^="partial/"]').first().waitFor();
    assert.match(await page.locator("#folder-summary").innerText(), / · Loading · \d+ loaded$/);
    assert.match(await page.locator("#footer-count").innerText(), /^Loading folder · \d+ loaded$/);
  } finally { gate.release(); }
  await ready(page);
  assert.equal(await page.locator("#footer-count").innerText(), "300 items");
  record("English root, compact breadcrumbs, folder statistics and stream progress distinguish interface text from real folder names");
  await page.locator("#breadcrumbs").getByRole("button", { name: "Library", exact: true }).click();
  await card(page, "big").waitFor();
  await page.locator("#list-heading [data-sort=name]").click();
  await page.locator("#language-select").selectOption("zh");
  await page.getByRole("combobox", { name: "排序", exact: true }).waitFor();
  record("switching the interface language preserves the filtered order and localizes file categories while keeping literal filenames and extensions");
}

async function checkFolderCover(browser, service) {
  const page = await browser.newPage();
  try {
    await page.goto(service.proxy.base);
    await page.getByLabel("用户名", { exact: true }).fill("cover-test");
    await page.getByLabel("密码", { exact: true }).fill(service.password);
    await page.getByRole("button", { name: "登录", exact: true }).click();
    const cover = card(page, "全部文件").locator("img[data-ready]");
    await cover.waitFor();
    assert.equal(await cover.evaluate(img => new URL(img.src).searchParams.get("file")), "preview-全部文件.png");
    assert.equal(await card(page, "preview-全部文件.png").count(), 0);
    record("a scoped account sees its explicit folder cover without exposing the cover as another card");
  } finally { await page.close(); }
}

async function checkStream(page, proxy) {
  await home(page);
  const gate = proxy.armStream("partial");
  await card(page, "partial").click();
  await until(() => gate.firstSent, "real first NDJSON batch forwarded");
  await page.locator('#files .file-card[data-path^="partial/"]').first().waitFor();
  assert.equal(await page.locator("#files").getAttribute("aria-busy"), "true");
  assert.equal(gate.completed, false);
  const partialCount = await page.locator("#files .file-card").count();
  assert.ok(partialCount > 0 && partialCount <= 128);
  await selectAll(page);
  assert.equal(await selectionCount(page), 0, "loading does not silently select only the first batch");
  assert.equal(await page.locator("#select-all").isDisabled(), true);
  const firstDisplayAt = Date.now(); gate.release();
  await ready(page);
  assert.equal(gate.completed, true);
  const observed = { first_batch_cards: partialCount, first_display_before_response_end: true, controlled_hold_ms: firstDisplayAt - gate.first_sent_at };
  record("first real stream batch is visible before completion and loading-time select-all is disabled");
  await home(page);
  const cancelled = proxy.armStream("slow");
  await card(page, "slow").click();
  await until(() => cancelled.firstSent, "slow listing first batch");
  await page.locator('#files .file-card[data-path^="slow/"]').first().waitFor();
  // The tree stays available while the old stream remains incomplete.
  await page.locator("#directory-tree .tree-row").filter({ has: page.getByText("全部文件", { exact: true }) }).click();
  await until(() => cancelled.cancelled, "navigation aborts the old HTTP response");
  cancelled.release();
  await card(page, "big").waitFor(); await ready(page); await delay(100);
  assert.equal(await page.locator('#files .file-card[data-path^="slow/"]').count(), 0);
  assert.equal(new URL(page.url()).searchParams.get("dir") || "", "");
  record("navigation aborts a paused listing and old results do not replace the new directory");
  proxy.streamGate = null;
  return observed;
}

async function checkSharedPhotoStream(page, proxy) {
  const name = "picture-045.png", file = "pictures/" + name;
  const gate = proxy.armStream("pictures", file);
  try {
    await page.goto(proxy.base + "/?photo=" + encodeURIComponent(file), { waitUntil: "domcontentloaded" });
    await until(() => gate.firstSent, "stream delivered the shared photo's listing entry");
    await page.waitForFunction(name => {
      const image = document.querySelector("#viewer[open] #viewer-stage > img");
      return image?.alt === name && image.naturalWidth > 0;
    }, name);
    assert.equal(await page.locator("#files").getAttribute("aria-busy"), "true");
    assert.equal(gate.completed, false);
    await page.locator("#viewer-next").click();
    assert.notEqual(await page.locator("#viewer-title").textContent(), name);
    await page.locator("#viewer-close").click();
    await page.locator("#viewer").waitFor({ state: "hidden" });
    await page.waitForURL(url => url.searchParams.get("dir") === "pictures");
  } finally {
    gate.release?.();
    proxy.streamGate = null;
  }
  await ready(page);
  assert.equal(await page.locator("#viewer").isVisible(), false);
  await home(page);
  record("a shared photo opens, flips and closes while its album is still loading, and stays closed when the listing finishes");
}

async function checkThumbnails(page, proxy) {
  await selectLayout(page, "网格");
  const attempts = new Map(), events = [], responses = [], active = new Set();
  let peak = 0;
  // Count actual network attempts. Playwright routing disables the browser
  // HTTP cache and intercepts even fetches explicitly restricted to cache.
  proxy.thumbnailFault = async (file, response) => {
    if (!file?.startsWith("thumbs/")) return false;
    const attempt = (attempts.get(file) || 0) + 1;
    attempts.set(file, attempt); const entry = { file, attempt, at: Date.now() }; events.push(entry);
    active.add(entry); peak = Math.max(peak, active.size);
    response.once("close", () => active.delete(entry));
    response.once("finish", () => responses.push({ file, status: response.statusCode }));
    await delay(100);
    if (response.destroyed) return true;
    entry.response_at = Date.now();
    if (file.endsWith("image-00.png") && attempt === 1) {
      response.writeHead(503, { "Retry-After": "1" }).end("controlled transient unavailable");
    } else if (file.endsWith("image-01.png")) {
      response.writeHead(403).end("controlled forbidden");
    } else if (file.endsWith("image-02.png")) {
      response.writeHead(503, { "Retry-After": "0" }).end("controlled repeated unavailable");
    } else return false;
    return true;
  };
  try {
    await openFolder(page, "thumbs");
    await until(() => attempts.get("thumbs/image-00.png") === 2, "503 thumbnail is retried");
    await until(async () => card(page, "image-00.png").locator("img").evaluate((image) => image.complete && image.naturalWidth > 0), "retried thumbnail displays real backend image");
    await bottom(page);
    await until(() => attempts.size === 16 && attempts.get("thumbs/image-02.png") === 3 && active.size === 0, "all small thumbnail fixtures settle");
    await delay(1300);
    assert.ok(peak >= 2 && peak <= 4, `thumbnail concurrency is bounded at four, observed ${peak}`);
    assert.equal(attempts.get("thumbs/image-00.png"), 2);
    assert.equal(attempts.get("thumbs/image-01.png"), 1, "permanent 403 is not retried");
    assert.equal(attempts.get("thumbs/image-02.png"), 3, "persistent 503 stops after three total attempts");
    assert.ok([...attempts.values()].every((count) => count <= 3));
    const transient = events.filter((entry) => entry.file === "thumbs/image-00.png");
    const retryDelay = transient[1].at - transient[0].response_at;
    assert.ok(retryDelay >= 850, `Retry-After is observed, actual wait ${retryDelay} ms`);
    assert.ok(responses.some((response) => response.file === "thumbs/image-00.png" && response.status === 200));
    record("thumbnail requests have at most four in flight, honor Retry-After, stop at three attempts and do not retry 403");
    await top(page);
    const photo = card(page, "image-00.png"), more = photo.locator(".file-menu-button");
    await photo.hover();
    await more.click();
    await page.getByRole("menuitem", { name: "预览", exact: true }).hover();
    assert.equal(await more.evaluate(button => getComputedStyle(button).opacity), "1");
    await page.keyboard.press("Escape");
    assert.equal(await more.getAttribute("aria-expanded"), "false");
    const layout = page.locator("#layout-button");
    await layout.press("Enter");
    assert.equal(await page.locator('#context-menu [aria-current="true"]:focus').innerText(), "网格");
    await page.keyboard.press("Enter");
    assert.ok(await layout.evaluate(button => button === document.activeElement));
    assert.ok(await page.locator("#files.layout-grid").isVisible());
    await layout.press("Enter");
    await page.keyboard.press("ArrowDown");
    assert.equal(await page.locator("#context-menu button:focus").innerText(), "方块");
    await page.keyboard.press("Escape");
    assert.ok(await layout.evaluate(button => button === document.activeElement));
    record("open grid menus keep their trigger visible and Enter confirms the current layout");
    const image = await photo.locator("img[data-ready]").elementHandle(), requestCount = events.length;
    for (const label of ["纵向瀑布流", "缩略列表", "网格"]) {
      await selectLayout(page, label);
      assert.ok(await image.evaluate(img => img.isConnected && img.complete && img.naturalWidth > 0 && !img.hidden));
    }
    assert.equal(events.length, requestCount, "changing thumbnail layouts reuses decoded images");
    await image.dispose();
    await home(page);
    const gate = proxy.armImages("cancel-thumbs", true);
    await openFolder(page, "cancel-thumbs");
    await until(() => gate.held.length >= 4, "four thumbnail requests are held");
    assert.equal(gate.held.length, 4);
    await selectLayout(page, "横向瀑布流");
    assert.equal(gate.cancelled, 0, "switching thumbnail layouts keeps pending requests alive");
    record("changing thumbnail layouts keeps decoded images and pending requests");
    await home(page);
    await until(() => gate.cancelled === gate.held.length, "navigation cancels in-flight thumbnail fetches");
    await delay(250);
    assert.equal(gate.held.length, 4, "queued thumbnails are not started after navigation");
    proxy.imageGate = null;
    record("navigation aborts the four outstanding thumbnails and drops queued work");
    return { peak_outstanding_requests: peak, transient_attempts: 2, permanent_403_attempts: 1, persistent_503_attempts: 3, retry_after_observed_ms: retryDelay, navigation_cancelled: gate.cancelled };
  } finally { proxy.thumbnailFault = null; }
}

async function checkStreamingCards(page, proxy) {
  const stream = proxy.armStream("pictures");
  const images = proxy.armImages("pictures", true);
  try {
    // Start a fresh listing even when the previous check visited this album.
    await page.goto(proxy.base + "/?dir=pictures", { waitUntil: "domcontentloaded" });
    await until(() => stream.firstSent && images.held.length === 4, "first batch with four thumbnails in flight");
    const initial = await page.evaluateHandle(() =>
      new Map([...document.querySelectorAll("#files article")].map(el => [el.dataset.path, el])));
    stream.release();
    await ready(page);
    await page.locator("#files.virtual-files article").first().waitFor();
    // File system enumeration order varies. Only cards still in the viewport
    // window after sorting the second batch should keep their original nodes.
    assert.ok(await page.evaluate(before => [...document.querySelectorAll("#files article")]
      .every(el => !before.has(el.dataset.path) || before.get(el.dataset.path) === el), initial),
      "crossing 200 items keeps mounted cards and their pending thumbnails");
    await initial.dispose();

    const first = await card(page, "picture-000.png").elementHandle();
    await selectLayout(page, "缩略列表");
    const rowHeight = await first.evaluate(el => el.isConnected && el.clientHeight);
    assert.ok(rowHeight && await first.evaluate(el => el.querySelector(".file-preview").clientHeight <= el.clientHeight),
      "the same virtual card now has a preview that fits inside a thumbnail row");
    await selectLayout(page, "网格");
    assert.ok(await first.evaluate((el, height) => el.isConnected && el.querySelector(".file-preview").clientHeight > height, rowHeight),
      "returning to the virtual grid restores full-size previews");
    await page.locator("#search").fill("picture-00");
    await page.locator("#files:not(.virtual-files) article").first().waitFor();
    assert.ok(await first.evaluate(el => el.isConnected && !el.style.width && !el.style.top),
      "filtering down to ten cards clears absolute geometry without replacing the first photo");
    await page.locator("#search").fill("");
    await page.locator("#files.virtual-files article").first().waitFor();
    assert.ok(await first.evaluate(el => el.isConnected && el.style.width !== ""),
      "clearing the filter reuses the same photo and restores its position");
    record("streaming and filtering across the virtual list threshold keep matching photos mounted");
  } finally {
    if (!stream.completed) stream.release?.();
    proxy.streamGate = proxy.imageGate = null;
    await home(page);
  }
}

async function checkIdleRecovery(browser, context, proxy) {
  const phone = await browser.newContext({ storageState: await context.storageState(), viewport: { width: 390, height: 844 }, isMobile: true, hasTouch: true });
  try {
    const page = await phone.newPage();
    page.setDefaultTimeout(5000);
    await page.clock.install();
    const held = proxy.armImages("cancel-thumbs", true);
    await page.goto(proxy.base + "/?dir=cancel-thumbs");
    await until(() => held.held.length === 4, "four outstanding thumbnails");
    for (const {response} of held.held.slice(0, 2)) {
      response.writeHead(200, { "Content-Type": "image/png" });
      response.write(Buffer.from([137, 80, 78, 71]));
    }
    proxy.imageGate = null;
    await delay(150);
    await page.clock.fastForward(31000);
    await delay(200);
    await page.clock.fastForward(1500);
    const visibleReady = () => page.evaluate(() => {
      const cards = [...document.querySelectorAll("#files article")].filter(card => {
        const r = card.getBoundingClientRect();
        return r.top < innerHeight && r.bottom > 0;
      });
      return cards.length > 0 && cards.every(card => card.querySelector("img[data-ready=true]")?.naturalWidth > 0);
    });
    await until(async () => held.cancelled === 4 && await visibleReady(), "stalled headers and partial thumbnails release the queue", 3500);
    record("a stalled response before or after thumbnail headers releases all four slots and visible photos recover automatically");

    const listing = proxy.armStream("slow");
    await page.goto(proxy.base + "/?dir=slow");
    await page.locator('#files .file-card').first().waitFor();
    await page.locator("#search").fill("slow-");
    await page.clock.fastForward(31000);
    await page.locator("#directory-error").waitFor();
    await until(() => listing.cancelled, "stalled directory is aborted");
    assert.equal(await page.locator("#select-all").isDisabled(), true);
    assert.ok(await page.locator("#files article").count() > 0);
    proxy.streamGate = null;
    await page.evaluate(() => window.dispatchEvent(new Event("online")));
    await page.locator('#files:not([aria-busy]) article[aria-setsize="300"]').first().waitFor();
    assert.equal(await page.locator("#search").inputValue(), "slow-");
    assert.ok(await page.locator("#directory-error").isHidden());
    record("a stalled phone album keeps the first batch and its filter, then reads the full list on reconnect");
  } finally {
    proxy.imageGate = proxy.streamGate = null;
    await phone.close();
  }
}

async function checkPhotoCancellation(browser, context, proxy, data) {
  const device = browser.browserType().name() === "webkit" ? "iPhone 13" : "Pixel 7";
  const phone = await browser.newContext({ ...devices[device], storageState: await context.storageState() });
  try {
    const page = await phone.newPage();
    const png = await fs.readFile(path.join(data, "cancel-thumbs", "image-00.png"));
    const gate = proxy.armImages("cancel-thumbs", false);
    await page.goto(proxy.base + "/?dir=cancel-thumbs");
    await card(page, "image-00.png").tap();
    await until(() => gate.held.length === 1, "first original photo request reaches the proxy");
    const first = gate.held[0];
    first.response.writeHead(200, { "Content-Type": "image/png", "Content-Length": png.length });
    first.response.write(png.subarray(0, 32));
    // Keep an unrelated request from the same page active while the viewer closes.
    await page.evaluate(() => {
      window.otherFile = fetch("/api/file?file=cancel-thumbs/image-15.png").then(r => r.blob());
    });
    await until(() => gate.held.length === 2, "unrelated request reaches the proxy");
    const other = gate.held[1];
    await page.locator("#viewer-next").tap();
    await until(() => gate.held.length === 3, "second original photo request reaches the proxy");
    const second = gate.held[2];
    await until(() => first.cancelled, "flipping away cancels the first unfinished photo request");
    assert.equal(second.cancelled, false);
    await page.locator("#viewer-close").tap();
    await page.locator("#viewer").waitFor({ state: "hidden" });
    await until(() => second.cancelled, "closing the preview cancels the second unfinished photo request");
    assert.equal(other.cancelled, false);
    other.response.end(png);
    assert.equal(await page.evaluate(async () => (await window.otherFile).size), png.length);
    await card(page, "image-02.png").tap();
    await until(() => gate.held.length === 4, "a new photo opens after cancellation");
    gate.held[3].response.writeHead(200, { "Content-Type": "image/png", "Cache-Control": "no-store" });
    gate.held[3].response.end(png);
    await page.waitForFunction(() => document.querySelector("#viewer-stage > img")?.naturalWidth === 800);
    assert.equal(await page.locator("#viewer-stage iframe").count(), 0);
    assert.equal(gate.held.length, 4, "displaying a decoded original does not download it again");
    record(device + " cancels unfinished photos on flip and close, preserves unrelated downloads and displays the next original with one request");
  } finally {
    proxy.imageGate = null;
    await phone.close();
  }
}

async function runVersion(browser, temp, data, executable, label, strict) {
  const folder = path.join(temp, label); await fs.mkdir(folder);
  const service = await startService(folder, data, executable);
  const context = await browser.newContext({ viewport: { width: 1440, height: 1000 } });
  const page = await context.newPage(); page.setDefaultTimeout(15000);
  const errors = []; page.on("pageerror", (error) => errors.push(error.message));
  try {
    await page.goto(service.proxy.base);
    await page.getByLabel("用户名", { exact: true }).fill("browse-test");
    await page.getByLabel("密码", { exact: true }).fill(service.password);
    await page.getByRole("button", { name: "登录", exact: true }).click();
    await card(page, "big").waitFor(); await ready(page);
    const metrics = await listingMetrics(page, service.proxy, strict);
    const html = await context.request.get(service.proxy.base + "/?dir=big");
    assert.equal(html.status(), 200);
    metrics.big_directory_initial_html_bytes = (await html.body()).length;
    metrics.html_measurement_scope = "Authenticated HTML response for /?dir=big only; excludes JavaScript, streaming listings and all other subsequent requests.";
    if (strict) {
      metrics.mobile_layouts = await checkMobileLayouts(page);
      await checkSelection(page);
      await checkMetadata(page, service.proxy);
      await checkLegalNames(page, service.proxy);
      await checkFolderCover(browser, service);
      metrics.stream_observation = await checkStream(page, service.proxy);
      await checkSharedPhotoStream(page, service.proxy);
      metrics.thumbnail_observation = await checkThumbnails(page, service.proxy);
      await checkStreamingCards(page, service.proxy);
      metrics.picture_layouts = await checkPictureLayouts(page, service.proxy);
      await checkNarrowRows(browser, context, service.proxy);
      await checkIdleRecovery(browser, context, service.proxy);
      await checkPhotoCancellation(browser, context, service.proxy, data);
      if (args.includes("--webkit")) {
        const safari = await webkit.launch();
        try { await checkPhotoCancellation(safari, context, service.proxy, data); }
        finally { await safari.close(); }
      }
    }
    assert.deepEqual(errors, [], "no uncaught browser application errors");
    return { artifact_sha256: await hash(executable), ...metrics, metadata_requests: service.proxy.metadata, browser_errors: errors };
  } catch (error) {
    await page.screenshot({ path: path.join(reportDir, "browse-performance-" + label + "-failure.png"), fullPage: true }).catch(() => {});
    await fs.copyFile(service.logPath, path.join(reportDir, "browse-performance-" + label + "-failure.log")).catch(() => {});
    throw error;
  } finally { await context.close(); await service.stop(); }
}

(async () => {
  await fs.mkdir(reportDir, { recursive: true });
  const fingerprint = spawnSync("python3", ["-c", "import runpy; print(runpy.run_path('scripts/test-deployment.py')['source_fingerprint']())"], { encoding: "utf8" });
  assert.equal(fingerprint.status, 0, fingerprint.stderr);
  const report = { status: "running", source_sha256: fingerprint.stdout.trim(), artifact_sha256: await hash(binary), test_script_sha256: await hash(__filename), platform: os.platform() + "/" + os.arch(), timestamp_utc: new Date().toISOString(), checks, measurement_scope: "One isolated local fixture with 1505 entries in its largest directory, 600 additional small stream entries, 32 thumbnail images and 201 small PNGs reusing portrait/landscape templates. Baseline and current use the same data and sequential browser contexts. Times are observed local timings, not guaranteed speedups. Stream and thumbnail gates simulate latency; no resource-pressure test or production access is performed." };
  const temp = await fs.mkdtemp(path.join(os.tmpdir(), "gallery-browse-"));
  let browser;
  try {
    const data = await makeData(temp), options = { headless: true };
    if (process.env.PLAYWRIGHT_CHANNEL !== "bundled") options.channel = process.env.PLAYWRIGHT_CHANNEL || "chrome";
    browser = await chromium.launch(options);
    report.browser = { channel: options.channel || "bundled", version: browser.version() };
    if (baseline) report.baseline = await runVersion(browser, temp, data, baseline, "baseline", false);
    report.current = await runVersion(browser, temp, data, binary, "current", true);
    report.status = "passed";
    report.check_count = checks.length;
    console.log(`PASS browse performance: ${checks.length} checks`);
  } catch (error) { report.status = "failed"; report.error = error.stack || String(error); throw error; }
  finally {
    if (browser) await browser.close();
    await fs.rm(temp, { recursive: true, force: true });
    await fs.writeFile(path.join(reportDir, "browse-performance.json"), JSON.stringify(report, null, 2) + "\n");
  }
})().catch((error) => { console.error(error); process.exitCode = 1; });
