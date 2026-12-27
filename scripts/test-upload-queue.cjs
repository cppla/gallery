#!/usr/bin/env node
// Isolated browser scheduling checks with small uploads to a real local server.
// Gates simulate request latency; their release rounds are not a network benchmark.
const fs = require("node:fs/promises");
const os = require("node:os");
const path = require("node:path");
const crypto = require("node:crypto");
const net = require("node:net");
const http = require("node:http");
const assert = require("node:assert/strict");
const { spawn, spawnSync } = require("node:child_process");
const { chromium } = require(
  process.env.PLAYWRIGHT_MODULE ||
    path.resolve(".cache/ui-test/node_modules/playwright"),
);

const checks = [];
const controlledRounds = [];
const reportDir = path.resolve("test-results");
const binary = path.resolve(process.argv[2] || "bin/gallery");
const delay = (ms) => new Promise((resolve) => setTimeout(resolve, ms));
const record = (name) => {
  checks.push(name);
  console.log("PASS " + name);
};
async function until(condition, label) {
  const deadline = Date.now() + 10000;
  while (!(await condition())) {
    if (Date.now() > deadline) throw Error("Timed out: " + label);
    await delay(20);
  }
}
const fixture = (name, text = name + " contents") => ({
  name,
  mimeType: "text/plain",
  buffer: Buffer.from(text),
});
const row = (page, name) =>
  page.locator(".upload-row").filter({ has: page.getByText(name, { exact: true }) });
const statuses = (page) => page.locator(".upload-row-status").allTextContents();
const terminal = (page, count) => until(async () => {
  const values = await statuses(page);
  return values.length === count && values.every((value) => ["已完成", "已取消", "失败"].includes(value));
}, "upload rows reach their terminal state");

class UploadGate {
  constructor(page) {
    this.page = page;
    this.requests = [];
    this.peakHeld = 0;
  }
  async install() {
    await this.page.route("**/api/upload", (route) => {
      const request = route.request();
      const body = request.postDataBuffer()?.toString() || "";
      const name = /name="file"; filename="([^"]+)"/.exec(body)?.[1];
      assert.ok(name, "a genuine multipart file is sent by the browser");
      this.requests.push({ route, request, name, state: "held" });
      this.peakHeld = Math.max(this.peakHeld, this.held().length);
    });
  }
  held() { return this.requests.filter((entry) => entry.state === "held"); }
  named(name) {
    const entry = this.held().find((candidate) => candidate.name === name);
    assert.ok(entry, "held request exists for " + name);
    return entry;
  }
  async count(count) {
    await until(() => this.requests.length >= count, "expected upload requests dispatched");
    assert.equal(this.requests.length, count);
  }
  async release(entry) {
    assert.equal(entry.state, "held");
    entry.state = "released";
    await entry.route.continue();
    const response = await entry.request.response();
    assert.ok(response, "continued upload has a server response");
    assert.equal(response.status(), 200, await response.text());
    assert.equal(await response.finished(), null);
    entry.state = "done";
  }
  async fail(entry) {
    entry.state = "failed";
    await entry.route.fulfill({
      status: 503,
      contentType: "application/json",
      body: JSON.stringify({ success: false, error: "Controlled retry fixture" }),
    });
  }
  async cancel(entry) {
    entry.state = "cancelled";
    await entry.route.abort("aborted").catch(() => {});
  }
  async close() {
    await Promise.all(this.held().map((entry) => this.cancel(entry)));
  }
}

async function startService(temp, capacity, options = {}) {
  const folder = path.join(temp, "capacity-" + capacity);
  const data = path.join(folder, "data");
  const state = path.join(folder, "state");
  await fs.mkdir(data, { recursive: true });
  await fs.mkdir(state);
  const port = await new Promise((resolve, reject) => {
    const server = net.createServer();
    server.once("error", reject);
    server.listen(0, "127.0.0.1", () => {
      const chosen = server.address().port;
      server.close(() => resolve(chosen));
    });
  });
  const password = crypto.randomBytes(24).toString("hex");
  const configuration = path.join(folder, "config.json");
  await fs.writeFile(configuration, JSON.stringify({
    root: data, state_dir: state, listen: `127.0.0.1:${port}`,
    username: "queue-test", password, allow_all: true,
    users: {
      "no-file": { password, allow_upload: true, allow_file: false },
      "no-list": { password, allow_upload: true, allow_files: false },
    },
    upload_concurrency: capacity, upload_exists: "overwrite", lang_default: "zh", ...options,
  }), { mode: 0o600 });
  const log = await fs.open(path.join(folder, "service.log"), "w");
  const env = { ...process.env };
  for (const key of Object.keys(env)) if (key.startsWith("GALLERY_")) delete env[key];
  const service = spawn(binary, ["-config", configuration], {
    env, stdio: ["ignore", log.fd, log.fd],
  });
  const base = `http://127.0.0.1:${port}`;
  const stop = async () => {
    if (service.exitCode === null) {
      service.kill("SIGTERM");
      await Promise.race([
        new Promise((resolve) => service.once("exit", resolve)),
        delay(5000).then(() => { if (service.exitCode === null) service.kill("SIGKILL"); }),
      ]);
    }
    await log.close();
  };
  try {
    await until(async () => {
      if (service.exitCode !== null) throw Error("Local test service exited");
      try { return (await fetch(base + "/healthz")).ok; } catch { return false; }
    }, "local test service startup");
    return { base, data, password, stop };
  } catch (error) {
    await stop();
    throw error;
  }
}

async function browserSession(browser, service, action, contextOptions = {}, username = "queue-test") {
  const context = await browser.newContext({ viewport: { width: 1440, height: 1000 }, ...contextOptions });
  const page = await context.newPage();
  page.setDefaultTimeout(10000);
  const pageErrors = [];
  page.on("pageerror", (error) => pageErrors.push(error.message));
  let gate;
  try {
    await page.goto(service.base);
    await page.getByLabel("用户名", { exact: true }).fill(username);
    await page.getByLabel("密码", { exact: true }).fill(service.password);
    await page.getByRole("button", { name: "登录", exact: true }).click();
    await page.locator("#gallery-app").waitFor();
    await page.waitForFunction(() => !!document.querySelector("#file-input")?.onchange);
    if (!service.uploadAttempts) {
      gate = new UploadGate(page);
      await gate.install();
    }
    await action(page, gate);
    assert.deepEqual(pageErrors, [], "no browser application errors");
  } catch (error) {
    await page.screenshot({ path: path.join(reportDir, "upload-queue-failure.png"), fullPage: true }).catch(() => {});
    throw error;
  } finally {
    if (gate) await gate.close();
    await context.close();
  }
}

async function verifyFile(service, name, expected) {
  assert.equal(await fs.readFile(path.join(service.data, name), "utf8"), expected);
}
async function verifyAbsent(service, name) {
  await assert.rejects(fs.stat(path.join(service.data, name)), { code: "ENOENT" });
}

async function checkRounds(browser, service, capacity) {
  const limit = Math.min(3, capacity);
  await browserSession(browser, service, async (page, gate) => {
    assert.equal(await page.evaluate(() => globalThis.__GALLERY__.upload_concurrency), capacity);
    const files = Array.from({ length: 6 }, (_, index) => fixture(`round-${capacity}-${index}.txt`));
    await page.locator("#file-input").setInputFiles(files);
    let released = 0, rounds = 0;
    while (released < files.length) {
      const expected = Math.min(limit, files.length - released);
      await until(() => gate.held().length === expected, "bounded upload wave");
      const values = await statuses(page);
      assert.equal(values.filter((value) => value.endsWith("%")).length, expected);
      const wave = gate.held();
      await Promise.all(wave.map((entry) => gate.release(entry)));
      released += wave.length;
      rounds++;
    }
    await terminal(page, files.length);
    assert.deepEqual(await statuses(page), Array(files.length).fill("已完成"));
    assert.equal(rounds, Math.ceil(files.length / limit));
    assert.equal(gate.peakHeld, limit);
    for (const file of files) await verifyFile(service, file.name, file.buffer.toString());
    controlledRounds.push({ files: files.length, configured_capacity: capacity, browser_limit: limit, peak_held_requests: gate.peakHeld, release_rounds: rounds });
    record(`capacity ${capacity}: six real uploads complete in ${rounds} controlled release rounds with peak ${limit}`);
  });
}

async function checkAppendAndRefill(browser, service) {
  await browserSession(browser, service, async (page, gate) => {
    await page.locator("#file-input").setInputFiles(fixture("append-first.txt"));
    await gate.count(1);
    await page.locator("#file-input").setInputFiles([fixture("append-second.txt"), fixture("append-third.txt"), fixture("append-fourth.txt")]);
    await gate.count(3);
    assert.equal(gate.requests[0].state, "held");
    record("new files immediately fill free slots while an earlier request remains held");
    await gate.release(gate.requests[1]);
    await gate.count(4);
    assert.equal(gate.requests[3].name, "append-fourth.txt");
    assert.equal(gate.requests[0].state, "held");
    record("a completed upload is replaced without waiting for the other active uploads");
    await Promise.all(gate.held().map((entry) => gate.release(entry)));
    await terminal(page, 4);
    for (const name of ["append-first.txt", "append-second.txt", "append-third.txt", "append-fourth.txt"]) await verifyFile(service, name, name + " contents");
    assert.equal(gate.peakHeld, 3);
  });
}

async function checkBatchRendering(browser, service) {
  const files = Array.from({ length: 48 }, (_, i) => fixture(`batch-${i}.txt`));
  await browserSession(browser, service, async (page, gate) => {
    const list = page.locator("#upload-list");
    const changes = await list.evaluateHandle((element) => {
      const count = { added: 0, removed: 0 };
      new MutationObserver((records) => {
        for (const record of records) {
          for (const node of record.addedNodes) if (node.matches?.(".upload-row")) count.added++;
          for (const node of record.removedNodes) if (node.matches?.(".upload-row")) count.removed++;
        }
      }).observe(element, { childList: true });
      return count;
    });
    const input = page.locator("#file-input");
    await input.setInputFiles(files.slice(0, -1));
    await gate.count(3);
    // This entry stays queued while an additional file arrives and the first
    // upload finishes. Neither event should touch its contents or steal focus.
    const waiting = await row(page, files[35].name).evaluateHandle((entry) => {
      const button = entry.querySelector("button");
      button.focus();
      const state = { button, top: entry.getBoundingClientRect().top, edits: 0 };
      new MutationObserver((records) => { state.edits += records.length; })
        .observe(entry, { childList: true, subtree: true, attributes: true, characterData: true });
      return state;
    });
    await input.setInputFiles(files.at(-1));
    await gate.release(gate.named(files[0].name));
    await gate.count(4);
    const untouched = await waiting.evaluate(({ button, top, edits }) => {
      const rect = button.closest(".upload-row").getBoundingClientRect();
      return {
        focused: document.activeElement === button,
        scrollPreserved: document.getElementById("upload-list").scrollTop > 0 && Math.abs(rect.top - top) < rect.height / 2,
        edits,
      };
    });

    let completed = 1;
    while (completed < files.length) {
      const count = Math.min(3, files.length - completed);
      await until(() => gate.held().length === count, "next batch of upload requests");
      await Promise.all(gate.held().map((entry) => gate.release(entry)));
      completed += count;
    }
    await terminal(page, files.length);
    assert.deepEqual(await changes.jsonValue(), { added: files.length, removed: 0 }, "one row created per file");
    assert.deepEqual(untouched, { focused: true, scrollPreserved: true, edits: 0 });
    assert.deepEqual(await list.locator(".upload-row-name").allTextContents(), files.map((file) => file.name));
    assert.deepEqual(await statuses(page), Array(files.length).fill("已完成"));
    const widths = await list.locator(".upload-progress > span").evaluateAll((bars) => bars.map((bar) => bar.style.width));
    assert.deepEqual(widths, Array(files.length).fill("100%"));
    assert.equal(await list.getByRole("button", { name: "取消上传" }).count(), 0);
    assert.equal(await page.locator("#upload-title").textContent(), "上传 48 / 48");
    record("48 uploads create 48 rows, remove none, and preserve focus, scroll and untouched waiting rows");
  });
}

async function checkSameTarget(browser, service) {
  await browserSession(browser, service, async (page, gate) => {
    await page.locator("#file-input").setInputFiles([
      fixture("ordered.txt", "first selection"), fixture("ordered.txt", "second selection"), fixture("independent.txt"),
    ]);
    await gate.count(2);
    assert.deepEqual(gate.requests.map((entry) => entry.name).sort(), ["independent.txt", "ordered.txt"]);
    await gate.release(gate.named("independent.txt"));
    await until(async () => (await row(page, "independent.txt").locator(".upload-row-status").textContent()) === "已完成", "independent upload completes");
    assert.equal(gate.requests.length, 2);
    await gate.release(gate.named("ordered.txt"));
    await verifyFile(service, "ordered.txt", "first selection");
    await gate.count(3);
    assert.equal(gate.requests[2].name, "ordered.txt");
    await gate.release(gate.requests[2]);
    await terminal(page, 3);
    await verifyFile(service, "ordered.txt", "second selection");
    record("same-destination overwrite uploads retain selection order while other paths proceed");
  });
}

async function checkSameTargetAcrossDirectories(browser, service) {
  const selection = path.join(path.dirname(service.data), "folder-selection", "album");
  await fs.mkdir(selection, { recursive: true });
  await fs.writeFile(path.join(selection, "photo.txt"), "folder selection first");
  await fs.mkdir(path.join(service.data, "album"));
  await browserSession(browser, service, async (page, gate) => {
    await page.locator("#folder-input").setInputFiles(selection);
    await gate.count(1);
    assert.equal(gate.requests[0].name, "photo.txt");
    assert.ok(gate.requests[0].request.postData().includes("\r\n\r\nalbum/photo.txt\r\n"));
    await page.getByRole("article", { name: "album", exact: true }).dblclick();
    await until(async () => (await page.locator("#folder-name").textContent()) === "album", "navigate into upload destination");
    await page.locator("#file-input").setInputFiles(fixture("photo.txt", "file selection second"));
    // Let the queue's microtasks and rendering finish before asserting that no
    // second upload is dispatched; the first request remains held throughout.
    await page.evaluate(() => new Promise((resolve) => requestAnimationFrame(() => requestAnimationFrame(resolve))));
    assert.equal((await statuses(page))[1], "等待中");
    assert.equal(gate.requests.length, 1);
    await gate.release(gate.requests[0]);
    await verifyFile(service, "album/photo.txt", "folder selection first");
    await gate.count(2);
    assert.equal(gate.requests[1].name, "photo.txt");
    await gate.release(gate.requests[1]);
    await terminal(page, 2);
    await verifyFile(service, "album/photo.txt", "file selection second");
    record("folder upload and later file selection inside that folder share target ordering");
  });
}

async function checkUploadRefresh(browser, service) {
  const dir = "organizing";
  const folder = path.join(service.data, dir);
  await fs.mkdir(folder);
  const names = Array.from({ length: 60 }, (_, index) => "keep-" + index + ".txt");
  await Promise.all([...names, "unrelated.txt"].map((name) => fs.writeFile(path.join(folder, name), name)));
  await browserSession(browser, service, async (page, gate) => {
    const card = (name) => page.getByRole("article", { name, exact: true });
    const select = (name) => card(name).getByRole("checkbox");
    const search = page.locator("#search");
    await card(dir).click();
    await search.fill("keep");
    await select(names[0]).check();
    await select(names[1]).check();
    await page.locator("#file-input").setInputFiles(fixture("keep-uploaded.txt"));
    await gate.count(1);
    await page.locator("#upload-close").click();
    await page.locator("#more-button").click();
    await page.getByRole("menuitem", { name: "查看上传队列" }).click();
    assert.ok(await page.locator("#upload-close").evaluate(button => button === document.activeElement));
    await page.keyboard.press("Delete");
    assert.ok(await page.locator("#form-dialog").isHidden());
    await page.keyboard.press("Escape");
    assert.ok(await page.locator("#upload-panel").isHidden());
    assert.ok(await page.locator("#more-button").evaluate(button => button === document.activeElement));
    assert.ok(await select(names[0]).isChecked());
    assert.ok(await select(names[1]).isChecked());
    assert.equal(gate.held().length, 1);
    record("queue shortcuts leave album picks alone and Escape returns to More without cancelling uploads");
    await fs.unlink(path.join(folder, names[1]));

    let listing;
    await page.route("**/api/files_stream", (route) => { listing = route; }, { times: 1 });
    await gate.release(gate.requests[0]);
    await until(() => listing, "post-upload directory refresh");
    assert.equal(await search.inputValue(), "keep");
    assert.equal(await select(names[0]).isChecked(), true);
    await search.fill("keep-");
    await page.locator("#sort").selectOption("random");
    await select(names[2]).check();
    const cardOrder = () => page.locator("#files .file-card").evaluateAll((cards) => cards.map((card) => card.dataset.path));
    const order = (await cardOrder()).filter((path) => path !== dir + "/" + names[1]);
    const top = await page.evaluate(() => { window.scrollTo(0, 650); return window.scrollY; });
    assert.equal(top, 650);
    await listing.continue();
    await card("keep-uploaded.txt").waitFor({ state: "attached" });
    assert.equal(await search.inputValue(), "keep-");
    assert.equal(await card("unrelated.txt").count(), 0);
    assert.equal(await select(names[0]).isChecked(), true);
    assert.equal(await select(names[2]).isChecked(), true);
    assert.equal(await page.locator("#selection-count").textContent(), "已选 2 项");
    assert.equal(await card(names[1]).count(), 0);
    assert.equal(await page.evaluate(() => window.scrollY), top);
    assert.deepEqual((await cardOrder()).filter((path) => path !== dir + "/keep-uploaded.txt"), order);
    record("upload refresh keeps live search, surviving checkboxes, random order and scroll, and removes vanished selections");

    await page.locator("#file-input").setInputFiles(fixture("another-upload.txt"));
    await gate.count(2);
    listing = null;
    await page.route("**/api/files_stream", (route) => { listing = route; }, { times: 1 });
    await gate.release(gate.requests[1]);
    await until(() => listing, "second post-upload directory refresh");
    await page.locator("#directory-tree").getByText("album", { exact: true }).click();
    await card("photo.txt").waitFor();
    await search.fill("photo");
    await select("photo.txt").check();
    await listing.continue();
    const oldResponse = await listing.request().response();
    if (oldResponse) await oldResponse.finished();
    await page.waitForFunction(() => !document.querySelector("#files").hasAttribute("aria-busy"));
    assert.equal(new URL(page.url()).searchParams.get("dir"), "album");
    assert.equal(await search.inputValue(), "photo");
    assert.equal(await select("photo.txt").isChecked(), true);
    assert.equal(await card("another-upload.txt").count(), 0);
    record("navigation during an upload refresh keeps the new album and its selection");

    await page.locator("#file-input").setInputFiles(fixture("photo-two.txt"));
    await gate.count(3);
    await page.locator("#directory-tree").getByText(dir, { exact: true }).click();
    await card("another-upload.txt").waitFor();
    await search.fill("another");
    await select("another-upload.txt").check();
    let listingReads = 0;
    page.on("request", (request) => { if (new URL(request.url()).pathname === "/api/files_stream") listingReads++; });
    const treeUpdate = page.waitForRequest((request) => new URL(request.url()).pathname === "/api/dirs");
    await gate.release(gate.requests[2]);
    const treeRequest = await treeUpdate;
    const treeResponse = await treeRequest.response();
    assert.equal(await treeResponse.finished(), null);
    assert.equal(listingReads, 0);
    assert.equal(new URL(page.url()).searchParams.get("dir"), dir);
    assert.equal(await select("another-upload.txt").isChecked(), true);
    record("finishing an upload to another album leaves the current listing in place");
  });
}

async function holdFolderRead(page, source) {
  // Keep the native read pending while the user navigates or chooses more files.
  await page.evaluate(() => {
    document.addEventListener("drop", e => {
      const entry = e.dataTransfer.items[0].webkitGetAsEntry();
      const proto = Object.getPrototypeOf(entry.createReader());
      const read = proto.readEntries;
      proto.readEntries = function (...args) {
        proto.readEntries = read;
        window.finishDirectoryRead = fail => fail ? args[1](new Error("Controlled read failure")) : read.apply(this, args);
      };
    }, { capture: true, once: true });
  });
  const session = await page.context().newCDPSession(page);
  const drag = { x: 650, y: 240, data: { items: [], files: [source], dragOperationsMask: 1 } };
  for (const type of ["dragEnter", "dragOver", "drop"])
    await session.send("Input.dispatchDragEvent", { type, ...drag });
  await session.detach();
  await page.waitForFunction(() => typeof window.finishDirectoryRead === "function");
}

async function checkSlowFolderOverwrite(browser, service) {
  const dir = "capture", sibling = "capture-next", name = "photo.txt";
  const source = path.join(path.dirname(service.data), "slow-drop", dir);
  await fs.mkdir(source, { recursive: true });
  await fs.writeFile(path.join(source, name), "earlier drop");
  for (const folder of [dir, sibling]) await fs.mkdir(path.join(service.data, folder));
  const select = async (page, folder, contents) => {
    await page.locator("#directory-tree").getByText(folder, { exact: true }).click();
    await page.waitForFunction(folder => document.getElementById("folder-name").textContent === folder, folder);
    await page.locator("#file-input").setInputFiles(fixture(name, contents));
  };
  await browserSession(browser, service, async (page, gate) => {
    await holdFolderRead(page, source);
    await select(page, dir, "later selection");
    assert.deepEqual(await statuses(page), ["等待中"]);
    await select(page, sibling, "independent");
    await gate.count(1);
    await gate.release(gate.requests[0]);
    await verifyFile(service, sibling + "/" + name, "independent");
    await verifyAbsent(service, dir + "/" + name);
    await page.evaluate(() => window.finishDirectoryRead());
    await gate.count(2);
    await gate.release(gate.requests[1]);
    await verifyFile(service, dir + "/" + name, "earlier drop");
    await gate.count(3);
    await gate.release(gate.requests[2]);
    await terminal(page, 3);
    await verifyFile(service, dir + "/" + name, "later selection");
    record("a slow drop preserves same-target overwrite order while a sibling album uploads immediately");
  });
  await browserSession(browser, service, async (page, gate) => {
    await holdFolderRead(page, source);
    await select(page, dir, "after read failure");
    assert.deepEqual(await statuses(page), ["等待中"]);
    await page.evaluate(() => window.finishDirectoryRead(true));
    await gate.count(1);
    await gate.release(gate.requests[0]);
    await terminal(page, 1);
    await verifyFile(service, dir + "/" + name, "after read failure");
    record("a failed directory read releases the waiting upload");
  });
  for (const cancel of [false, true]) {
    await browserSession(browser, service, async (page, gate) => {
      await holdFolderRead(page, source);
      const other = cancel ? "pause-cancel.txt" : "pause-finish.txt";
      await page.locator("#file-input").setInputFiles(fixture(other));
      await gate.count(1);
      const pause = page.locator("#upload-pause");
      await pause.click();
      if (cancel) {
        await row(page, other).getByRole("button", { name: "取消上传", exact: true }).click();
        await gate.cancel(gate.requests[0]);
      } else await gate.release(gate.requests[0]);
      await terminal(page, 1);
      assert.ok(await pause.isVisible());
      assert.equal(await pause.innerText(), "继续");
      await page.evaluate(() => window.finishDirectoryRead());
      await row(page, dir + "/" + name).getByText("等待中", { exact: true }).waitFor();
      assert.equal(gate.requests.length, 1);
      await pause.click();
      await gate.count(2);
      await gate.release(gate.requests[1]);
      await terminal(page, 2);
      await verifyFile(service, dir + "/" + name, "earlier drop");
      record("a folder still being read stays paused when the last visible upload " + (cancel ? "is cancelled" : "finishes"));
    });
  }
}

async function checkFolderDropDestination(browser, service) {
  const original = "drop-here", next = "browse-next", folder = "camera", name = "dusk.png";
  const source = path.join(path.dirname(service.data), "drop-fixture", folder);
  await fs.mkdir(source, { recursive: true });
  const photo = Buffer.from("iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8/x8AAwMCAO6mfN8AAAAASUVORK5CYII=", "base64");
  await fs.writeFile(path.join(source, name), photo);
  await Promise.all([original, next].map(dir => fs.mkdir(path.join(service.data, dir))));
  await browserSession(browser, service, async (page, gate) => {
    const open = async dir => {
      await page.locator("#directory-tree").getByText(dir, { exact: true }).click();
      await page.waitForFunction(dir => document.getElementById("folder-name").textContent === dir, dir);
    };
    await open(original);
    await page.locator("#empty-state").waitFor();
    await page.locator("#more-button").click();
    assert.equal(await page.getByRole("menuitem", { name: "选择全部", exact: true }).count(), 0);
    await page.keyboard.press("Escape");
    record("empty albums omit the select-all menu action");
    const textDropPrevented = await page.locator("#search").evaluate(input => {
      const dataTransfer = new DataTransfer();
      dataTransfer.setData("text/plain", "dusk");
      const event = new DragEvent("drop", { dataTransfer, bubbles: true, cancelable: true });
      input.dispatchEvent(event);
      return event.defaultPrevented;
    });
    assert.equal(textDropPrevented, false);
    record("the upload handler leaves plain text drops in the search field to the browser");
    await holdFolderRead(page, source);
    await open(next);
    await page.evaluate(() => window.finishDirectoryRead());
    await gate.count(1);
    await gate.release(gate.requests[0]);
    await terminal(page, 1);
    await verifyAbsent(service, path.join(next, folder));
    assert.deepEqual(await fs.readFile(path.join(service.data, original, folder, name)), photo);
    assert.equal(await page.locator("#folder-name").textContent(), next);
    record("a folder dropped before switching albums uploads into the original album and preserves the new view");
    const receipt = page.locator("#upload-list").getByRole("button", { name: folder + "/" + name, exact: true });
    const saved = path.join(service.data, original, folder, name);
    await fs.rename(saved, saved + ".moved");
    const before = await page.evaluate(() => [location.href, history.length]);
    await receipt.click();
    await page.locator(".toast").filter({ hasText: "上传的文件已移动或删除" }).waitFor();
    assert.deepEqual(await page.evaluate(() => [location.href, history.length]), before);
    assert.ok(await receipt.isVisible());
    await fs.rename(saved + ".moved", saved);
    await page.evaluate(target => {
      const fetch = window.fetch;
      window.fetch = async (input, options) => {
        const url = new URL(input, location.href);
        if (options?.method !== "HEAD" || url.pathname !== "/api/file" || url.searchParams.get("file") !== target)
          return fetch(input, options);
        window.fetch = fetch;
        const response = await fetch(input, options);
        // Hold delivery to the app after the real HEAD response has arrived.
        await new Promise(resolve => { window.releaseUploadCheck = resolve; });
        return response;
      };
    }, [original, folder, name].join("/"));
    await receipt.click();
    await page.waitForFunction(() => typeof window.releaseUploadCheck === "function", null, { timeout: 10000 });
    await open(original);
    await page.goBack();
    await page.waitForFunction(dir => document.querySelector("#folder-name").textContent === dir, next);
    await page.evaluate(() => {
      window.releaseUploadCheck();
      delete window.releaseUploadCheck;
      return new Promise(resolve => setTimeout(resolve, 0));
    });
    assert.equal(await page.locator("#folder-name").textContent(), next);
    assert.ok(await page.locator("#viewer").isHidden());
    await receipt.click();
    await page.waitForFunction(name => {
      const image = document.querySelector("#viewer[open] #viewer-stage img");
      return image?.alt === name && image.naturalWidth > 0;
    }, name);
    assert.equal(new URL(page.url()).searchParams.get("photo"), [original, folder, name].join("/"));
    const previewSession = await page.context().newCDPSession(page);
    const dropped = { x: 650, y: 300, data: { items: [], files: [path.join(source, name)], dragOperationsMask: 1 } };
    await page.evaluate(() => {
      document.addEventListener("drop", () => { window.previewDrop = true; }, { once: true });
    });
    await previewSession.send("Input.dispatchDragEvent", { type: "dragEnter", ...dropped });
    assert.ok(await page.locator("#drop-overlay").isHidden());
    for (const type of ["dragOver", "drop"])
      await previewSession.send("Input.dispatchDragEvent", { type, ...dropped });
    await previewSession.detach();
    await page.waitForFunction(() => window.previewDrop);
    assert.ok(await page.locator("#viewer").isVisible());
    assert.equal(gate.requests.length, 1);
    assert.equal(await page.locator(".upload-row").count(), 1);
    record("a file dropped on an open photo neither opens the upload overlay nor starts a background upload");
    record("a folder upload receipt opens the exact nested photo from a different album");
    record("a missing cross-album upload preserves the current album and queue so its receipt can be retried");
  });
}

async function checkPickerDestination(browser, service) {
  const original = "picker-here", next = "picker-next";
  await Promise.all([original, next].map(dir => fs.mkdir(path.join(service.data, dir))));
  const folder = path.join(path.dirname(service.data), "picker-folder");
  await fs.mkdir(folder);
  await fs.writeFile(path.join(folder, "nested.txt"), "folder contents");
  await browserSession(browser, service, async (page, gate) => {
    const open = async dir => {
      await page.locator("#directory-tree").getByText(dir, { exact: true }).click();
      await page.waitForFunction(dir => document.getElementById("folder-name").textContent === dir, dir);
    };
    await open(original);
    const [files] = await Promise.all([
      page.waitForEvent("filechooser"), page.locator("#upload-button").click(),
    ]);
    await open(next);
    await files.setFiles(fixture("picked.txt"));
    await gate.count(1);
    await gate.release(gate.requests[0]);
    await terminal(page, 1);
    await verifyFile(service, path.join(original, "picked.txt"), "picked.txt contents");
    await verifyAbsent(service, path.join(next, "picked.txt"));
    assert.equal(await page.locator("#folder-name").textContent(), next);

    await page.locator("#more-button").click();
    const [folders] = await Promise.all([
      page.waitForEvent("filechooser"), page.getByRole("menuitem", { name: "上传文件夹" }).click(),
    ]);
    await open(original);
    await folders.setFiles(folder);
    await gate.count(2);
    await gate.release(gate.requests[1]);
    await terminal(page, 2);
    await verifyFile(service, path.join(next, "picker-folder", "nested.txt"), "folder contents");
    await verifyAbsent(service, path.join(original, "picker-folder"));
    assert.equal(await page.locator("#folder-name").textContent(), original);
    record("file and folder pickers retain the album where they opened without changing the new view");
  });
}

async function checkPauseAndCancel(browser, service) {
  await browserSession(browser, service, async (page, gate) => {
    const names = ["pause-a.txt", "pause-b.txt", "pause-c.txt", "pause-d.txt", "pause-e.txt"];
    await page.locator("#file-input").setInputFiles(names.map((name) => fixture(name)));
    await gate.count(3);
    await page.locator("#upload-pause").click();
    await gate.release(gate.named(names[0]));
    await until(async () => (await row(page, names[0]).locator(".upload-row-status").textContent()) === "已完成", "active upload can finish while paused");
    assert.equal(gate.requests.length, 3);
    assert.equal(await row(page, names[4]).locator(".upload-row-status").textContent(), "等待中");
    record("pause allows active uploads to finish and dispatches no waiting file");
    await row(page, names[3]).getByRole("button", { name: "取消上传", exact: true }).click();
    assert.equal(await row(page, names[3]).locator(".upload-row-status").textContent(), "已取消");
    await page.locator("#upload-pause").click();
    await gate.count(4);
    assert.equal(gate.requests[3].name, names[4]);
    assert.equal(gate.named(names[1]).state, "held");
    record("resume fills a free slot before remaining active uploads finish");
    await row(page, names[1]).getByRole("button", { name: "取消上传", exact: true }).click();
    await gate.cancel(gate.named(names[1]));
    await Promise.all(gate.held().map((entry) => gate.release(entry)));
    await terminal(page, names.length);
    for (const name of [names[0], names[2], names[4]]) await verifyFile(service, name, name + " contents");
    for (const name of [names[1], names[3]]) await verifyAbsent(service, name);
    assert.equal(gate.requests.some((entry) => entry.name === names[3]), false);
    record("waiting and active cancellation leave no cancelled fixture on disk");
    await page.getByRole("button", { name: "清除已完成和已取消", exact: true }).click();
    assert.deepEqual(await statuses(page), []);
    assert.ok(await page.locator("#upload-panel").isHidden());
    record("clearing a finished batch removes cancelled rows along with completed receipts");
  });
}

async function checkRetry(browser, service) {
  const picked = "000-retry-pick.txt";
  await fs.writeFile(path.join(service.data, picked), "keep selected");
  await browserSession(browser, service, async (page, gate) => {
    const names = ["retry-long-a.txt", "retry-target.txt", "retry-long-b.txt"];
    const selection = page.getByRole("article", { name: picked, exact: true }).getByRole("checkbox");
    await selection.check();
    await page.locator("#file-input").setInputFiles(names.map((name) => fixture(name)));
    await gate.count(3);
    const target = row(page, names[1]);
    const error = target.getByText("Controlled retry fixture", { exact: true });
    const single = target.getByRole("button", { name: "重试上传", exact: true });
    const batch = page.locator("#upload-retry");
    for (const retry of [single, batch]) {
      if (retry === batch) {
        await page.locator("#more-button").click();
        await page.getByRole("menuitem", { name: "查看上传队列", exact: true }).click();
      }
      await gate.fail(gate.named(names[1]));
      await error.waitFor();
      assert.equal(await target.locator(".upload-row-status").textContent(), "失败");
      await retry.focus();
      await page.keyboard.press("Enter");
      await gate.count(retry === single ? 4 : 5);
      assert.equal(gate.requests.at(-1).name, names[1]);
      assert.equal(await error.isVisible(), false);
      assert.equal(await single.count(), 0);
      assert.ok(await batch.isHidden());
      assert.ok(await page.locator("#upload-close").evaluate(button => button === document.activeElement));
      await page.keyboard.press("Escape");
      assert.ok(await page.locator("#upload-panel").isHidden());
      assert.ok(await selection.isChecked());
      assert.equal(gate.held().length, 3);
      assert.equal(gate.named(names[0]).state, "held");
    }
    await Promise.all(gate.held().map((entry) => gate.release(entry)));
    await terminal(page, names.length);
    assert.deepEqual(await statuses(page), Array(names.length).fill("已完成"));
    for (const name of names) await verifyFile(service, name, name + " contents");
    record("failed upload retries into a free slot while other uploads remain active");
    record("Enter on either retry button keeps focus in the queue and Escape preserves album picks and background uploads");
  });
}

async function checkNextBatchAfterPause(browser, service) {
  await browserSession(browser, service, async (page, gate) => {
    const input = page.locator("#file-input");
    const names = ["paused-first.txt", "paused-cancelled.txt", "paused-failed.txt", "fresh-batch.txt"];
    await input.setInputFiles(names.slice(0, 3).map(name => fixture(name)));
    await gate.count(3);
    await page.locator("#upload-pause").click();
    await row(page, names[1]).getByRole("button", { name: "取消上传" }).click();
    await gate.cancel(gate.named(names[1]));
    await gate.fail(gate.named(names[2]));
    await gate.release(gate.named(names[0]));
    await terminal(page, 3);
    await input.setInputFiles(fixture(names[3]));
    await gate.count(4);
    await gate.release(gate.named(names[3]));
    await terminal(page, 4);
    assert.equal(await page.locator("#upload-title").textContent(), "已上传 2 · 失败 1 · 已取消 1");
    assert.equal(await page.locator("#upload-pause").isVisible(), false);
    await verifyFile(service, names[3], names[3] + " contents");
    await page.locator("#upload-retry").click();
    await gate.count(5);
    await gate.release(gate.named(names[2]));
    await terminal(page, 4);
    assert.equal(await page.locator("#upload-title").textContent(), "已上传 3 · 已取消 1");
    record("an ended paused queue reports each outcome, starts the next selection immediately and can retry a failure");
  });
}

async function checkMobileSingleRetry(browser, service) {
  await browserSession(browser, service, async (page, gate) => {
    const names = ["周末-第一张.jpg", "周末-第二张.jpg", "周末-第三张.jpg", "周末-第四张.jpg"];
    await page.locator("#file-input").setInputFiles(names.map(name => fixture(name)));
    await gate.count(3);
    await page.locator("#upload-pause").tap();
    await Promise.all(names.slice(0, 2).map(name => gate.fail(gate.named(name))));
    const retry = name => row(page, name).getByRole("button", { name: "重试上传", exact: true });
    const selected = row(page, names[1]);
    await retry(names[1]).tap();
    assert.equal(await selected.locator(".upload-row-status").innerText(), "等待中");
    assert.equal(await selected.locator(".upload-error").count(), 0);
    assert.equal(await page.locator("#upload-pause").innerText(), "继续");
    await page.locator("#upload-pause").tap();
    await gate.count(5);
    assert.deepEqual(gate.held().map(entry => entry.name).sort(), names.slice(1).sort());
    await Promise.all(gate.held().map(entry => gate.release(entry)));
    await terminal(page, names.length);
    assert.deepEqual(await statuses(page), ["失败", "已完成", "已完成", "已完成"]);
    await verifyAbsent(service, names[0]);
    await retry(names[0]).tap();
    await gate.count(6);
    await gate.release(gate.named(names[0]));
    await terminal(page, names.length);
    assert.deepEqual(await statuses(page), names.map(() => "已完成"));
    assert.equal(await page.locator("#upload-retry").isVisible(), false);
    for (const name of names) await verifyFile(service, name, name + " contents");
    record("mobile single-file retry respects pause, leaves other failed photos untouched, and also starts an idle queue");
  }, { viewport: { width: 320, height: 740 }, isMobile: true, hasTouch: true });
}

async function checkEnglishQueue(browser, service) {
  await browserSession(browser, service, async (page, gate) => {
    await page.locator("#language-select").selectOption("en");
    await page.locator('html[lang="en"]').waitFor();
    await page.setViewportSize({ width: 320, height: 740 });
    const title = page.locator("#upload-title");
    const input = page.locator("#file-input");
    const names = ["ok-a.txt", "retry-en.txt", "ok-b.txt", "cancel-en.txt"];
    await input.setInputFiles(names.map(name => fixture(name)));
    await gate.count(3);
    assert.equal(await title.innerText(), "Upload 0 / 4");
    await page.locator("#upload-pause").click();
    const queued = row(page, names[3]);
    assert.equal(await queued.locator(".upload-row-status").innerText(), "Waiting");
    await queued.getByRole("button", { name: "Cancel upload" }).click();
    const failed = gate.named(names[1]);
    failed.state = "failed";
    await failed.route.fulfill({ status: 413, contentType: "text/html", body: "Request too large" });
    await row(page, names[1]).getByText("Upload failed (413)", { exact: true }).waitFor();
    assert.equal(await page.locator("#upload-pause").innerText(), "Continue");
    assert.ok(await title.evaluate(node => node.scrollWidth <= node.clientWidth), "progress fits beside Retry and Continue");
    await Promise.all(gate.held().map(entry => gate.release(entry)));
    await page.getByText("2 uploaded · 1 failed · 1 cancelled", { exact: true }).waitFor();
    assert.deepEqual(await statuses(page), ["Completed", "Failed", "Completed", "Cancelled"]);
    await page.locator("#upload-retry").click();
    await gate.count(4);
    await gate.release(gate.named(names[1]));
    await page.getByText("3 uploaded · 1 cancelled", { exact: true }).waitFor();
    assert.doesNotMatch(await page.locator("#upload-panel").innerText(), /[\u4e00-\u9fff]/);
    await page.locator("#upload-clear-completed").click();
    record("English progress and mixed outcomes fit a narrow queue through pause, cancellation and retry");

    const file = { name: "verify-en.bin", mimeType: "application/octet-stream", buffer: Buffer.alloc(8 * 1024 * 1024 + 1, 7) };
    const upload = row(page, file.name);
    let init;
    await page.route("**/api/upload_init", route => { init = route; }, { times: 1 });
    await page.route("**/api/upload_chunk?*", route => route.fulfill({ status: 503 }), { times: 1 });
    await input.setInputFiles(file);
    await until(() => init, "hash completes before the reservation request");
    assert.equal(await upload.locator(".upload-row-status").innerText(), "Verifying 100%");
    await init.continue();
    await upload.getByText("Chunk upload failed (503)", { exact: true }).waitFor();
    assert.match(await page.locator("#resume-hint").innerText(), /^Unfinished uploads \(1\)/);
    await upload.getByRole("button", { name: "Retry upload" }).click();
    await upload.getByText("Completed", { exact: true }).waitFor();
    assert.equal(await title.innerText(), "Upload 1 / 1");
    assert.ok(await page.locator("#resume-hint").isHidden());
    record("English verification, chunk failure, resume hint and completed upload counts stay localized");
  });
}

async function checkClearCompleted(browser, service) {
  await browserSession(browser, service, async (page, gate) => {
    const input = page.locator("#file-input"), title = page.locator("#upload-title");
    const clear = page.getByRole("button", { name: "清除已完成", exact: true });
    const first = "cleanup-first.txt", same = "cleanup-same.txt", failed = "cleanup-retry.txt", active = "cleanup-active.txt";
    await input.setInputFiles(fixture(first));
    await gate.count(1);
    await gate.release(gate.named(first));
    await terminal(page, 1);
    await page.locator("#upload-close").tap();
    await input.setInputFiles([fixture(same, "first"), fixture(same, "second"), fixture(failed), fixture(active)]);
    await gate.count(4);
    await page.locator("#upload-pause").tap();
    await gate.fail(gate.named(failed));
    const retry = row(page, failed).getByRole("button", { name: "重试上传", exact: true });
    await retry.waitFor();
    assert.equal(await title.innerText(), "上传 1 / 5");
    await page.setViewportSize({ width: 568, height: 320 });
    for (const element of [clear, page.locator("#upload-close")]) {
      const box = await element.boundingBox();
      assert.ok(box.height >= 44 && box.y >= 0 && box.y + box.height <= 320);
    }
    await clear.tap();
    assert.equal(await title.innerText(), "上传 0 / 4");
    assert.equal(await row(page, first).count(), 0);
    assert.equal(await page.locator("#upload-pause").innerText(), "继续");
    assert.equal((await statuses(page))[1], "等待中");
    assert.equal(await retry.isVisible(), true);
    assert.equal(gate.held().length, 2);
    await verifyFile(service, first, first + " contents");
    await page.setViewportSize({ width: 320, height: 740 });
    await page.locator("#upload-pause").tap();
    await gate.release(gate.named(same));
    await gate.count(5);
    assert.equal(gate.requests[4].name, same);
    await retry.tap();
    await gate.count(6);
    await Promise.all(gate.held().map(entry => gate.release(entry)));
    await terminal(page, 4);
    await verifyFile(service, same, "second");
    await verifyFile(service, failed, failed + " contents");
    await verifyFile(service, active, active + " contents");
    await clear.tap();
    assert.equal(await page.locator("#upload-panel").isVisible(), false);
    await input.setInputFiles(fixture("cleanup-fresh.txt"));
    await gate.count(7);
    assert.equal(await title.innerText(), "上传 0 / 1");
    await gate.release(gate.held()[0]);
    await terminal(page, 1);
    record("touch clears completed upload records while retaining active, paused and retryable files, same-name order and fresh-batch counts");
  }, { viewport: { width: 320, height: 740 }, isMobile: true, hasTouch: true });
}

async function checkSubalbumUploadSearch(browser, service) {
  const folder = path.join(path.dirname(service.data), "phone-upload");
  const name = "黄山日出.png";
  await fs.mkdir(folder);
  await fs.copyFile(path.resolve("internal/gallery/web/logo.png"), path.join(folder, name));
  await browserSession(browser, service, async (page, gate) => {
    await page.locator("#search").fill("黄山");
    await page.getByRole("checkbox", { name: "包含子相册" }).tap();
    await page.getByRole("button", { name: "只看照片", exact: true }).tap();
    await page.getByText("子相册中没有匹配项", { exact: true }).waitFor();
    await page.locator("#folder-input").setInputFiles(folder);
    await gate.count(1);
    await gate.release(gate.named(name));
    await terminal(page, 1);
    await page.getByRole("button", { name: "关闭上传队列", exact: true }).tap();
    const hit = page.locator("#subalbum-list").getByRole("button", { name, exact: true });
    await hit.waitFor();
    assert.equal(await page.locator("#search").inputValue(), "黄山");
    await hit.tap();
    await page.waitForFunction(() => document.querySelector("#viewer-stage img")?.naturalWidth > 0);
    assert.equal(new URL(page.url()).searchParams.get("photo"), "phone-upload/" + name);
    record("a finished folder upload refreshes nested photo search and its saved photo opens immediately by touch");
  }, { viewport: { width: 390, height: 844 }, isMobile: true, hasTouch: true });
}

async function checkMobileUploadedPhoto(browser, service) {
  await browserSession(browser, service, async (page, gate) => {
    const name = "mobile-preview.png";
    const image = Buffer.from("iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8/x8AAwMCAO6mfN8AAAAASUVORK5CYII=", "base64");
    const search = page.locator("#search");
    await search.fill("other photos");
    const [picker] = await Promise.all([page.waitForEvent("filechooser"), page.locator("#upload-button").tap()]);
    await picker.setFiles([{ name, mimeType: "image/png", buffer: image }, fixture("still-uploading.txt")]);
    await gate.count(2);
    await gate.release(gate.named(name));
    await until(async () => (await statuses(page))[0] === "已完成", "the first upload finishes");
    assert.equal(await page.getByRole("article", { name, exact: true }).count(), 0);
    await row(page, name).getByRole("button", { name, exact: true }).tap();
    await page.waitForFunction(name => {
      const photo = document.querySelector("#viewer[open] #viewer-stage img");
      return photo?.alt === name && photo.naturalWidth > 0;
    }, name);
    assert.equal(gate.held().length, 1);
    await gate.release(gate.held()[0]);
    await page.locator("#viewer-close").tap();
    await page.locator("#viewer").waitFor({ state: "hidden" });
    assert.equal(await search.inputValue(), "other photos");
    assert.deepEqual(await fs.readFile(path.join(service.data, name)), image);
    record("a touch on the completed upload opens its photo through an active filter while other uploads continue");
  }, { viewport: { width: 320, height: 740 }, isMobile: true, hasTouch: true });
}

async function checkRestrictedReceipts(browser, service) {
  for (const user of ["no-file", "no-list"]) {
    await browserSession(browser, service, async page => {
      const name = "upload-" + user + ".txt";
      await page.unroute("**/api/upload");
      await page.locator("#file-input").setInputFiles(fixture(name));
      await terminal(page, 1);
      const receipt = row(page, name);
      assert.equal(await receipt.locator(".upload-row-status").innerText(), "已完成");
      assert.equal(await receipt.getByRole("button", { name, exact: true }).count(), 0);
      await verifyFile(service, name, name + " contents");
    }, {}, user);
  }
  record("accounts without file or album read access can upload and receive a plain filename");
}

// Preserve the browser's actual multipart stream. Intercepting a WebKit
// request with page.route() can omit its file bytes.
async function withTruncatedReceipt(service, run) {
  const uploadAttempts = [];
  const proxy = http.createServer((req, res) => {
    const upstream = http.request(service.base + req.url, { method: req.method, headers: req.headers }, response => {
      response.on("error", () => res.destroy());
      if (req.url === "/api/upload" && response.statusCode === 200) {
        const parts = [];
        response.on("data", part => parts.push(part));
        response.on("end", () => {
          const body = Buffer.concat(parts);
          uploadAttempts.push({ id: req.headers["x-gallery-upload-id"], receipt: body.toString() });
          res.writeHead(200, { "Content-Type": "application/json", "Content-Length": body.length, Connection: "close" });
          res.end(uploadAttempts.length === 1 ? body.subarray(0, body.length >> 1) : body);
        });
      } else {
        res.writeHead(response.statusCode, response.headers);
        response.pipe(res);
      }
    });
    upstream.on("error", () => res.destroy());
    req.pipe(upstream);
  });
  await new Promise((resolve, reject) => proxy.once("error", reject).listen(0, "127.0.0.1", resolve));
  try {
    await run({ ...service, uploadAttempts, base: "http://127.0.0.1:" + proxy.address().port });
  } finally {
    proxy.close();
    proxy.closeAllConnections();
  }
}

async function checkRetriedUpload(browser, service) {
  await browserSession(browser, service, async page => {
    const attempts = service.uploadAttempts;
    const name = "清单.txt", renamed = "第一份清单.txt";
    const input = page.locator("#file-input");
    const receipt = name => page.locator("#upload-list").getByRole("button", { name, exact: true });
    const file = fixture(name, "original");
    await input.setInputFiles(file);
    await terminal(page, 1);
    assert.deepEqual(await statuses(page), ["失败"]);
    await verifyFile(service, name, "original");
    const saved = await fs.stat(path.join(service.data, name));
    await row(page, name).getByRole("button", { name: "重试上传" }).tap();
    await terminal(page, 1);
    assert.deepEqual(await statuses(page), ["已完成"]);
    assert.match(attempts[0].id, /^[0-9a-f]{64}$/);
    assert.deepEqual(attempts[1], attempts[0]);
    assert.ok(JSON.parse(attempts[0].receipt).file_id);
    assert.equal((await fs.stat(path.join(service.data, name))).ino, saved.ino);
    await verifyAbsent(service, "清单-2.txt");
    record("lost multipart success and explicit retry return the original receipt without creating a numbered copy");

    await page.locator("#upload-close").tap();
    await page.getByRole("article", { name, exact: true }).locator(".file-menu-button").tap();
    await page.getByRole("menuitem", { name: "重命名" }).tap();
    await page.locator("#dialog-content input").fill(renamed);
    await page.locator("#dialog-submit").tap();
    await page.getByRole("article", { name: renamed, exact: true }).waitFor();
    await input.setInputFiles(fixture(name, "new file"));
    await terminal(page, 2);
    assert.notEqual(attempts[2].id, attempts[0].id);
    await receipt(renamed).tap();
    assert.equal(await page.locator(".text-editor").inputValue(), "original");
    await page.locator("#viewer-close").tap();
    await page.locator("#viewer").waitFor({ state: "hidden" });
    await page.locator("#more-button").tap();
    await page.getByRole("menuitem", { name: "查看上传队列" }).tap();
    const full = path.join(service.data, name);
    await fs.writeFile(full + ".replacement", "replaced");
    await fs.rename(full + ".replacement", full);
    await receipt(name).tap();
    const changed = page.getByText("上传的文件已变化，请在相册中重新选择。", { exact: true });
    await changed.waitFor();
    assert.ok(await receipt(name).isVisible());
    assert.ok(await page.locator("#viewer").isHidden());
    record("upload rows follow a local rename and never open a namesake placed by another client");
    await input.setInputFiles(fixture(name, "replaced"));
    await terminal(page, 3);
    const copy = "清单-2.txt";
    await verifyFile(service, copy, "replaced");
    record("a deliberate new submission still follows the normal keep-both policy");

    // Replace the file between the successful HEAD check and the album read.
    await changed.waitFor({ state: "hidden" });
    await page.getByRole("article", { name: copy, exact: true }).waitFor();
    await page.route("**/api/files_stream", async route => {
      const pathToCopy = path.join(service.data, copy);
      await fs.writeFile(pathToCopy + ".replacement", "new copy");
      await fs.rename(pathToCopy + ".replacement", pathToCopy);
      await route.continue();
    }, { times: 1 });
    const [head] = await Promise.all([
      page.waitForResponse(r => r.request().method() === "HEAD" && new URL(r.url()).searchParams.get("file") === copy),
      receipt(copy).tap(),
    ]);
    assert.equal(head.status(), 200);
    await changed.waitFor();
    assert.ok(await page.locator("#viewer").isHidden());
    await verifyFile(service, copy, "new copy");
    record("an upload replaced between the identity check and the fresh listing never opens the replacement");
  }, { viewport: { width: 390, height: 844 }, isMobile: true, hasTouch: true });
}

async function checkUploadReceipts(browser, service) {
  const intermediatePage = { status: 200, contentType: "text/html", body: "<title>Sign in</title>" };
  await browserSession(browser, service, async (page, gate) => {
    const first = fixture("delivered.txt");
    const second = fixture("awaiting-receipt.txt");
    await page.locator("#file-input").setInputFiles([first, second]);
    await gate.count(2);
    await gate.release(gate.named(first.name));
    const delayed = gate.named(second.name);
    delayed.state = "released";
    await delayed.route.fulfill(intermediatePage);
    await terminal(page, 2);
    await verifyAbsent(service, second.name);
    assert.deepEqual(await statuses(page), ["已完成", "失败"]);
    await row(page, second.name).getByRole("button", { name: "重试上传" }).click();
    await gate.count(3);
    await gate.release(gate.named(second.name));
    await terminal(page, 2);
    assert.deepEqual(await statuses(page), ["已完成", "已完成"]);
    await verifyFile(service, first.name, first.buffer.toString());
    await verifyFile(service, second.name, second.buffer.toString());
    record("an intermediate HTML response leaves only the unconfirmed small file available to retry");
  });
  await browserSession(browser, service, async (page) => {
    const file = { name: "awaiting-resume-receipt.bin", mimeType: "application/octet-stream", buffer: Buffer.alloc(8 * 1024 * 1024 + 1, 2) };
    const upload = row(page, file.name);
    let chunks = 0, acknowledgments = 0, receipt;
    await page.route("**/api/upload_ack", route => {
      // A rejected session defers retries until reload, independent of test speed.
      if (++acknowledgments === 1) return route.fulfill({ status: 403 });
      receipt = route;
    });
    page.on("request", request => {
      const pathname = new URL(request.url()).pathname;
      if (pathname === "/api/upload_chunk") chunks++;
    });
    await page.route("**/api/upload_complete", route => route.fulfill(intermediatePage), { times: 1 });
    await page.locator("#file-input").setInputFiles(file);
    await terminal(page, 1);
    await verifyAbsent(service, file.name);
    assert.deepEqual(await statuses(page), ["失败"]);
    assert.equal(acknowledgments, 0);
    const submitted = chunks;
    assert.ok(submitted > 0);
    assert.ok(await page.locator("#resume-hint").isVisible());
    await upload.getByRole("button", { name: "重试上传" }).click();
    await upload.getByText("已完成", { exact: true }).waitFor();
    assert.equal(chunks, submitted);
    assert.equal(acknowledgments, 1);
    record("an unconfirmed resumable upload keeps its received chunks and retries completion before acknowledgment");
    await page.evaluate(() => localStorage.setItem("gallery.language", "en"));
    await page.reload();
    await until(() => receipt, "reloaded queue retries the pending receipt");
    await page.locator("#resume-hint").waitFor();
    assert.match(await page.locator("#resume-hint").innerText(), /^Saved files awaiting confirmation \(1\)/);
    assert.ok(await page.locator("#upload-pause").isHidden());
    await page.locator("#search").focus();
    await receipt.continue();
    await page.locator("#upload-panel").waitFor({ state: "hidden" });
    assert.ok(await page.locator("#search").evaluate(input => input === document.activeElement));
    assert.deepEqual(await fs.readFile(path.join(service.data, file.name)), file.buffer);
    record("a receipt-only queue has no pause action and closes after confirmation");
  });
}

async function checkQuotedUploadNames(browser, service) {
  await browserSession(browser, service, async (page, gate) => {
    const names = ['sunset "red" %22.txt', 'sunset %22red%22 %22.txt'];
    await page.locator("#file-input").setInputFiles(names.map(name => fixture(name)));
    await gate.count(2);
    await Promise.all(gate.held().map(entry => gate.release(entry)));
    await terminal(page, 2);
    for (const name of names) {
      await verifyFile(service, name, name + " contents");
      assert.ok(await row(page, name).getByRole("button", { name, exact: true }).isVisible());
    }
    record("multipart uploads preserve double quotes and literal %22 text as distinct names on disk and in receipts");
  });
}

async function checkResumableCancellation(browser, service) {
  const file = { name: "partial.bin", mimeType: "application/octet-stream", buffer: Buffer.alloc(8 * 1024 * 1024 + 1, 1) };
  const mobile = { viewport: { width: 320, height: 740 }, isMobile: true, hasTouch: true };
  await browserSession(browser, service, async (page) => {
    const upload = row(page, file.name);
    const cancel = upload.getByRole("button", { name: "取消上传", exact: true });
    await page.route("**/api/upload_chunk?*", route =>
      new URL(route.request().url()).searchParams.get("offset") === "0"
        ? route.continue() : route.fulfill({ status: 503, json: { error: "Chunk interrupted" } }));
    const init = page.waitForResponse("**/api/upload_init");
    await page.locator("#file-input").setInputFiles(file);
    const { id } = await (await init).json();
    const staging = path.join(service.data, ".gallery-uploads", id);
    await upload.getByText("失败", { exact: true }).waitFor();
    assert.ok((await fs.stat(path.join(staging, "data"))).size > 0);
    await page.route("**/api/upload_cancel", route => route.fulfill({ status: 409, json: { error: "Upload still busy" } }), { times: 2 });
    await cancel.tap();
    await upload.getByText(/取消未完成/).waitFor();
    assert.equal(await upload.getByRole("button", { name: "重试上传" }).isVisible(), false);
    const retried = [];
    page.on("request", request => {
      const action = new URL(request.url()).pathname;
      if (action.startsWith("/api/upload_")) retried.push(action);
    });
    await upload.getByRole("button", { name: "重试取消" }).tap();
    await upload.getByText(/取消未完成/).waitFor();
    await page.locator("#upload-retry").tap();
    await upload.getByText("已取消", { exact: true }).waitFor();
    assert.deepEqual(retried, ["/api/upload_cancel", "/api/upload_cancel"]);
    await assert.rejects(fs.stat(staging), { code: "ENOENT" });
    await verifyAbsent(service, file.name);
    assert.equal(await page.locator("#resume-hint").isVisible(), false);
    record("a phone can discard a partial upload after a chunk fails and retry a busy cancellation until its reservation is gone");
    await page.getByRole("button", { name: "清除已取消", exact: true }).tap();
    assert.ok(await page.locator("#upload-panel").isHidden());
    assert.deepEqual(await statuses(page), []);
    record("a cancelled-only queue can be cleared on a phone");
  }, mobile);
  for (const retry of [false, true]) {
    await browserSession(browser, service, async (page, gate) => {
      const name = retry ? "cancel-retry.bin" : "cancel-paused.bin";
      const other = name + ".txt", selected = { ...file, name };
      const input = page.locator("#file-input"), pause = page.locator("#upload-pause");
      const upload = row(page, name);
      let chunk, cancellation, lookups = 0;
      page.on("request", request => {
        if (new URL(request.url()).pathname === "/api/upload_status") lookups++;
      });
      await page.route("**/api/upload_chunk?*", route => {
        if (chunk || new URL(route.request().url()).searchParams.get("offset") === "0") return route.continue();
        chunk = route;
        if (retry) return route.fulfill({ status: 503 });
      });
      await input.setInputFiles(selected);
      await until(() => chunk, "the first chunk has reached the server");
      if (retry) {
        await upload.getByText("失败", { exact: true }).waitFor();
        await page.route("**/api/upload_cancel", route => route.fulfill({ status: 409 }), { times: 1 });
        await upload.getByRole("button", { name: "取消上传", exact: true }).click();
        await upload.getByText(/取消未完成/).waitFor();
      } else {
        await pause.click();
        await upload.getByText("等待中", { exact: true }).waitFor();
        await chunk.abort("aborted").catch(() => {});
      }
      await page.route("**/api/upload_cancel", route => { cancellation = route; }, { times: 1 });
      await upload.getByRole("button", { name: retry ? "重试取消" : "取消上传", exact: true }).click();
      await until(() => cancellation, "cancellation in flight");
      await input.setInputFiles([selected, fixture(other)]);
      if (!retry) await pause.click();
      await gate.count(1);
      await gate.release(gate.named(other));
      await row(page, other).getByText("已完成", { exact: true }).waitFor();
      assert.deepEqual(await statuses(page), ["正在取消", "等待中", "已完成"]);
      await cancellation.continue();
      await terminal(page, 3);
      assert.deepEqual(await statuses(page), ["已取消", "已完成", "已完成"]);
      assert.equal(lookups, 0, "a reselected file never reuses a reservation being discarded");
      assert.deepEqual(await fs.readFile(path.join(service.data, name)), file.buffer);
      record("reselection waits for " + (retry ? "retried" : "paused upload") + " cancellation while an independent file finishes");
    });
  }
  await browserSession(browser, service, async (page) => {
    const input = page.locator("#file-input");
    const offsets = [];
    await page.route("**/api/upload_chunk?*", route => {
      const offset = Number(new URL(route.request().url()).searchParams.get("offset"));
      offsets.push(offset);
      return offsets.length === 2 ? route.fulfill({ status: 502 }) : route.continue();
    });
    await input.setInputFiles(file);
    await row(page, file.name).getByText("失败", { exact: true }).waitFor();
    await input.setInputFiles(file);
    await page.locator("#upload-list").getByText("已完成", { exact: true }).waitFor();
    assert.deepEqual(await statuses(page), ["已完成"]);
    assert.ok(await page.locator("#upload-retry").isHidden());
    assert.deepEqual(offsets, [0, 8 * 1024 * 1024, 8 * 1024 * 1024]);
    assert.deepEqual(await fs.readFile(path.join(service.data, file.name)), file.buffer);
    record("reselecting a partial file in the same tab resumes at its confirmed offset and retires the old failed row");
  }, mobile);
  for (const reload of [false, true]) {
    await browserSession(browser, service, async (page) => {
      const name = reload ? "already-saved-reselected.bin" : "already-saved.bin";
      const upload = row(page, name);
      await page.route("**/api/upload_complete", async route => {
        const response = await route.fetch();
        assert.equal(response.status(), 200);
        await route.abort("failed"); // The server saved the file before the browser lost its receipt.
      });
      await page.locator("#file-input").setInputFiles({ ...file, name });
      await upload.getByText("失败", { exact: true }).waitFor();
      let lookup;
      if (reload) {
        await page.reload();
        await page.route("**/api/upload_status", route => { lookup = route; }, { times: 1 });
        await page.locator("#file-input").setInputFiles({ ...file, name });
        await until(() => lookup, "reselected file is checking its saved receipt");
      }
      await upload.getByRole("button", { name: "取消上传", exact: true }).tap();
      if (lookup) await lookup.continue();
      await upload.getByText("已完成", { exact: true }).waitFor();
      assert.ok(await upload.getByRole("button", { name, exact: true }).isVisible());
      assert.deepEqual(await fs.readFile(path.join(service.data, name)), file.buffer);
      record(reload ? "cancelling while a reselected file checks its saved state keeps the completion receipt"
        : "cancelling after a lost completion response recovers the saved file and shows its receipt");
    }, mobile);
  }
  await browserSession(browser, service, async (page) => {
    const name = "cancel-during-init.bin";
    const upload = row(page, name);
    let staging, release;
    const hold = new Promise(resolve => { release = resolve; });
    await page.route("**/api/upload_init", async route => {
      const response = await route.fetch();
      const { id } = await response.json();
      staging = path.join(service.data, ".gallery-uploads", id);
      await hold;
      await route.fulfill({ response });
    });
    try {
      await page.locator("#file-input").setInputFiles({ ...file, name });
      await until(() => staging, "server reserves a resumable upload");
      await upload.getByRole("button", { name: "取消上传", exact: true }).tap();
      await upload.getByText("正在取消", { exact: true }).waitFor();
    } finally {
      release();
    }
    await upload.getByText("已取消", { exact: true }).waitFor();
    await assert.rejects(fs.stat(staging), { code: "ENOENT" });
    await verifyAbsent(service, name);
    record("cancelling while a reservation response is in flight releases the new reservation before reporting cancellation");
  }, mobile);
}

async function checkLostReservation(browser, service, reload) {
  await browserSession(browser, service, async (page) => {
    const file = { name: reload ? "reselected-reservation.bin" : "retried-reservation.bin", mimeType: "application/octet-stream", buffer: Buffer.alloc(8 * 1024 * 1024 + 1, 4) };
    const store = path.join(service.data, ".gallery-uploads");
    let reservation;
    await page.route("**/api/upload_init", async route => {
      const response = await route.fetch();
      assert.equal(response.status(), 200);
      reservation = (await response.json()).id;
      await route.abort("failed");
    }, { times: 1 });
    await page.locator("#file-input").setInputFiles(file);
    const upload = row(page, file.name);
    await upload.getByText("失败", { exact: true }).waitFor();
    const existing = await fs.readdir(store);
    assert.ok(existing.includes(reservation));
    await verifyAbsent(service, file.name);
    if (reload) {
      await page.reload();
      await page.locator("#file-input").setInputFiles(file);
    } else {
      await upload.getByRole("button", { name: "重试上传" }).click();
    }
    await terminal(page, 1);
    assert.deepEqual(await statuses(page), ["已完成"]);
    assert.deepEqual(await fs.readdir(store), existing);
    assert.deepEqual(await fs.readFile(path.join(service.data, file.name)), file.buffer);
    record((reload ? "reselecting after reload" : "retrying") + " reuses the lost reservation under a one-file storage budget");
  });
}

async function checkRejectedReservation(browser, service) {
  await browserSession(browser, service, async (page) => {
    const file = { name: "over-staging-budget.bin", mimeType: "application/octet-stream", buffer: Buffer.alloc(8 * 1024 * 1024 + 2) };
    const init = page.waitForResponse("**/api/upload_init");
    await page.locator("#file-input").setInputFiles(file);
    const response = await init;
    assert.equal(response.status(), 503);
    const id = response.request().postDataJSON().id;
    const upload = row(page, file.name);
    await upload.getByText("失败", { exact: true }).waitFor();
    await assert.rejects(fs.stat(path.join(service.data, ".gallery-uploads", id)), { code: "ENOENT" });
    assert.equal(await page.locator("#resume-hint").isVisible(), false);
    assert.equal(await upload.getByRole("button", { name: "取消上传" }).isVisible(), false);
    assert.ok(await upload.getByRole("button", { name: "重试上传" }).isVisible());
    await verifyAbsent(service, file.name);
    record("a rejected reservation leaves no unfinished upload hint after the server confirms it does not exist");
  });
}

async function checkMobileQueueFeedback(browser, service) {
  await browserSession(browser, service, async (page, gate) => {
    const name = "hidden-error.txt";
    await page.locator("#file-input").setInputFiles(fixture(name));
    await gate.count(1);
    await page.locator("#sidebar-toggle").tap();
    await page.locator("#sidebar-overlay").waitFor();
    assert.ok(await page.locator("#upload-panel").isHidden());
    await page.locator("#language-select").tap({ trial: true });
    await page.locator("#session-link").tap({ trial: true });
    await page.locator("#sidebar-overlay").tap({ position: { x: 310, y: 90 } });
    await page.locator("#upload-panel").waitFor();
    assert.equal(gate.named(name).state, "held");
    record("the 320px sidebar remains usable over an upload and restores the queue without cancelling");

    await page.locator("#upload-close").tap();
    await gate.fail(gate.named(name));
    const warning = page.locator("#toast-region .toast").filter({ hasText: "有 1 项上传失败" });
    await warning.getByRole("button", { name: "查看上传队列" }).tap();
    assert.ok(await page.locator("#upload-panel").isVisible());
    assert.ok(await warning.isHidden());
    await row(page, name).getByRole("button", { name: "重试上传" }).tap();
    await gate.count(2);
    await gate.release(gate.requests[1]);
    await terminal(page, 1);
    assert.deepEqual(await statuses(page), ["已完成"]);
    record("a failed upload with the queue closed offers a direct way to reopen the queue and retry");
  }, { viewport: { width: 320, height: 568 }, isMobile: true, hasTouch: true });
}

async function checkMobileControls(browser, service) {
  await browserSession(browser, service, async (page, gate) => {
    const names = Array.from({ length: 5 }, (_, i) => "周末出游和家人朋友们一起拍的照片-" + i + ".jpg");
    await page.locator("#file-input").setInputFiles(names.map(name => fixture(name)));
    await gate.count(3);
    await gate.fail(gate.named(names[0]));
    await gate.count(4);
    await page.locator("#upload-retry").waitFor();
    await page.screenshot({ path: path.join(reportDir, "upload-queue-mobile-controls.png") });
    for (const button of await page.locator("#upload-panel button:visible").all()) {
      const box = await button.boundingBox();
      assert.ok(box.width >= 44 && box.height >= 44, "mobile upload controls have a full finger-sized hit area");
      assert.ok(box.x >= 0 && box.x + box.width <= 320, "mobile upload controls fit beside long filenames");
    }
    await page.locator("#upload-pause").tap({ position: { x: 3, y: 3 } });
    await gate.release(gate.named(names[1]));
    await until(async () => (await row(page, names[1]).locator(".upload-row-status").textContent()) === "已完成", "upload completes while paused");
    assert.equal(await row(page, names[4]).locator(".upload-row-status").textContent(), "等待中");
    await row(page, names[4]).getByRole("button", { name: "取消上传", exact: true }).tap({ position: { x: 3, y: 3 } });
    await row(page, names[2]).getByRole("button", { name: "取消上传", exact: true }).tap({ position: { x: 3, y: 3 } });
    await gate.cancel(gate.named(names[2]));
    assert.equal(await row(page, names[4]).locator(".upload-row-status").textContent(), "已取消");
    assert.equal(await row(page, names[2]).locator(".upload-row-status").textContent(), "已取消");
    assert.equal(gate.named(names[3]).state, "held");
    await page.locator("#upload-close").tap({ position: { x: 3, y: 3 } });
    assert.equal(await page.locator("#upload-panel").isVisible(), false);
    await page.locator("#more-button").tap();
    await page.getByRole("menuitem", { name: "查看上传队列", exact: true }).tap();
    await page.locator("#upload-retry").tap({ position: { x: 3, y: 3 } });
    await gate.count(5);
    await Promise.all(gate.held().map(entry => gate.release(entry)));
    await terminal(page, names.length);
    assert.deepEqual(await statuses(page), ["已完成", "已完成", "已取消", "已完成", "已取消"]);
    for (const index of [0, 1, 3]) await verifyFile(service, names[index], names[index] + " contents");
    for (const index of [2, 4]) await verifyAbsent(service, names[index]);
    record("320px touch upload controls fit long names and edge taps pause, cancel only the chosen rows, reopen and retry");
  }, { viewport: { width: 320, height: 740 }, isMobile: true, hasTouch: true });
}

(async () => {
  await fs.mkdir(reportDir, { recursive: true });
  const temp = await fs.mkdtemp(path.join(os.tmpdir(), "gallery-upload-queue-"));
  let browser, service;
  try {
    const options = { headless: true };
    if (process.env.PLAYWRIGHT_CHANNEL !== "bundled") options.channel = process.env.PLAYWRIGHT_CHANNEL || "chrome";
    browser = await chromium.launch(options);
    service = await startService(temp, 2, { upload_exists: "increment" });
    await withTruncatedReceipt(service, proxy => checkRetriedUpload(browser, proxy));
    await service.stop();
    service = null;
    service = await startService(temp, 4);
    await checkQuotedUploadNames(browser, service);
    await checkUploadReceipts(browser, service);
    await checkResumableCancellation(browser, service);
    await checkRounds(browser, service, 4);
    await checkAppendAndRefill(browser, service);
    await checkBatchRendering(browser, service);
    await checkSameTarget(browser, service);
    await checkSameTargetAcrossDirectories(browser, service);
    await checkSlowFolderOverwrite(browser, service);
    await checkUploadRefresh(browser, service);
    await checkFolderDropDestination(browser, service);
    await checkPickerDestination(browser, service);
    await checkPauseAndCancel(browser, service);
    await checkRetry(browser, service);
    await checkNextBatchAfterPause(browser, service);
    await checkMobileSingleRetry(browser, service);
    await checkEnglishQueue(browser, service);
    await checkClearCompleted(browser, service);
    await checkSubalbumUploadSearch(browser, service);
    await checkMobileQueueFeedback(browser, service);
    await checkMobileControls(browser, service);
    await checkMobileUploadedPhoto(browser, service);
    await checkRestrictedReceipts(browser, service);
    await service.stop();
    service = null;
    service = await startService(temp, 1, { upload_resume_max_bytes: 8 * 1024 * 1024 + 1 });
    await checkRounds(browser, service, 1);
    await checkLostReservation(browser, service, false);
    await checkLostReservation(browser, service, true);
    await checkRejectedReservation(browser, service);
    const fingerprint = spawnSync("python3", ["-c", "import runpy; print(runpy.run_path('scripts/test-deployment.py')['source_fingerprint']())"], { encoding: "utf8" });
    assert.equal(fingerprint.status, 0, fingerprint.stderr);
    const artifactHash = crypto.createHash("sha256").update(await fs.readFile(binary)).digest("hex");
    const report = {
      status: "passed", platform: os.platform() + "/" + os.arch(), timestamp_utc: new Date().toISOString(),
      source_sha256: fingerprint.stdout.trim(), artifact_sha256: artifactHash,
      check_count: checks.length, checks, controlled_rounds: controlledRounds,
      measurement_scope: "Small real uploads gated in the browser to control dispatch/completion; release rounds are simulated-latency scheduling evidence, not a real-network throughput benchmark.",
    };
    await fs.writeFile(path.join(reportDir, "upload-queue.json"), JSON.stringify(report, null, 2) + "\n");
    console.log("PASS upload queue: " + checks.length + " browser checks");
  } finally {
    if (browser) await browser.close();
    if (service) await service.stop();
    await fs.rm(temp, { recursive: true, force: true });
  }
})().catch((error) => {
  console.error(error);
  process.exitCode = 1;
});
