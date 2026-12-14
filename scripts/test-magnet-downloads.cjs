const assert = require("node:assert/strict");
const fs = require("node:fs/promises");
const path = require("node:path");

module.exports = async function testMagnetDownloads({ browser, context, base, data, password, record }) {
  const album = "磁力下载测试", file = "测试照片.png";
  await fs.mkdir(path.join(data, album));
  const browsingAlbum = album + "/查看进度时的相册";
  await fs.mkdir(path.join(data, browsingAlbum));
  await Promise.all(Array.from({ length: 16 }, (_, i) =>
    fs.writeFile(path.join(data, browsingAlbum, i + ".txt"), "album item")));
  const mobile = await browser.newContext({
    storageState: await context.storageState(), viewport: { width: 320, height: 720 },
    isMobile: true, hasTouch: true,
  });
  try {
    const page = await mobile.newPage();
    // Control only the engine availability and task API. Folder reads and navigation use Gallery.
    await page.addInitScript(() => Object.defineProperty(window, "__GALLERY__", {
      configurable: true,
      set(value) {
        value.magnet_download_enabled = sessionStorage.getItem("engine-missing") !== "yes";
        Object.defineProperty(window, "__GALLERY__", { configurable: true, writable: true, value });
      },
    }));
    const magnet = "magnet:?xt=urn:btih:" + "a".repeat(40);
    const tasks = [], adds = [], sources = new Map();
    let rejectAdd = true, listReads = 0, listStatus = 200;
    await page.route("**/api/magnet_*", async route => {
      const action = new URL(route.request().url()).pathname.split("/").pop();
      assert.equal(route.request().method(), "POST");
      const body = route.request().postDataJSON();
      if (action === "magnet_list") {
        listReads++;
        if (listStatus === 401) return route.continue();
        if (listStatus !== 200) return route.fulfill({ status: listStatus, json: { error: "Unavailable" } });
        return route.fulfill({ json: { success: true, tasks } });
      }
      if (action === "magnet_add") {
        if (rejectAdd) {
          rejectAdd = false;
          return route.fulfill({ status: 503, json: { success: false, error: "下载服务暂不可用" } });
        }
        const link = new URL(body.magnet).searchParams;
        const interrupted = tasks.find(item => item.dir === body.dir && item.status === "failed" && item.has_partial
          && sources.get(item.id)?.hash === link.get("xt"));
        if (interrupted) {
          Object.assign(interrupted, { status: "waiting", has_partial: false, retryable: false, error: "" });
          return route.fulfill({ json: { success: true, resumed: true, task: interrupted } });
        }
        const existing = tasks.find(item => item.dir === body.dir && ["waiting", "downloading", "paused"].includes(item.status)
          && sources.get(item.id)?.hash === link.get("xt"));
        if (existing) {
          const trackers = sources.get(existing.id).trackers;
          const size = trackers.size;
          for (const tr of link.getAll("tr")) trackers.add(tr);
          return route.fulfill({ json: { success: true, task: existing, already_exists: true, trackers_added: trackers.size - size } });
        }
        adds.push(body);
        const task = { id: String(adds.length), name: file, dir: body.dir, status: "waiting", completed_bytes: 0, total_bytes: 0 };
        sources.set(task.id, { hash: link.get("xt"), trackers: new Set(link.getAll("tr")) });
        tasks.unshift(task);
        return route.fulfill({ json: { success: true, task } });
      }
      if (action === "magnet_retry") {
        const task = tasks.find(item => item.id === body.id);
        assert.deepEqual(body, { id: task.id });
        assert.equal(task.status, "failed");
        Object.assign(task, { status: "waiting", retryable: false, has_partial: false, error: "" });
        return route.fulfill({ json: { success: true, task } });
      }
      const task = tasks.find(item => item.id === body.id);
      assert.ok(task);
      if (action === "magnet_pause" || action === "magnet_resume") {
        assert.deepEqual(body, { id: task.id });
        if (action === "magnet_pause") {
          assert.ok(["downloading", "waiting"].includes(task.status));
          task.status = "paused";
        } else {
          assert.equal(task.status, "paused");
          task.status = "waiting";
        }
        return route.fulfill({ json: { success: true, task } });
      }
      if (action === "magnet_delete") {
        assert.deepEqual(body, { id: task.id });
        assert.ok(["cancelled", "done", "failed"].includes(task.status) && !task.has_partial);
        tasks.splice(tasks.indexOf(task), 1);
        return route.fulfill({ json: { success: true } });
      }
      assert.equal(action, "magnet_cancel");
      if (body.partial_only) {
        assert.ok(task.has_partial && task.status === "failed");
        Object.assign(task, { has_partial: false, completed_bytes: 0 });
        return route.fulfill({ json: { success: true } });
      }
      task.status = "cancelled";
      return route.fulfill({ json: { success: true } });
    });
    const open = async () => {
      await page.getByRole("button", { name: "更多操作", exact: true }).tap();
      await page.getByRole("menuitem", { name: "磁力下载", exact: true }).tap();
    };
    const dialog = page.getByRole("dialog", { name: "磁力下载" });
    const input = dialog.getByLabel("磁力链接", { exact: true });
    const submit = dialog.getByRole("button", { name: "开始下载" });
    const close = dialog.getByRole("button", { name: "关闭磁力下载" });
    const activity = page.locator("#magnet-activity");
    await page.clock.install();
    tasks.push({ id: "already-running", name: "先前的下载", dir: album, status: "downloading", total_bytes: 100, completed_bytes: 25 });
    listStatus = 503;
    await page.goto(base + "/?dir=" + encodeURIComponent(album));
    await page.locator("#magnet-list-status").filter({ hasText: "暂时无法读取下载进度" }).waitFor({ state: "attached" });
    assert.ok(await activity.isHidden(), "an unverified first lookup cannot show a previous task");
    listStatus = 200;
    await page.clock.fastForward(5000);
    await activity.filter({ hasText: /25%/ }).waitFor();
    listStatus = 503;
    await page.clock.fastForward(2000);
    await activity.getByText("下载进度待更新", { exact: true }).waitFor();
    assert.ok(await activity.locator("progress").isHidden());
    assert.ok(!(await activity.innerText()).includes("25%"));
    await mobile.setOffline(true);
    tasks[0].completed_bytes = 35;
    listStatus = 200;
    const backOnline = page.waitForResponse("**/api/magnet_list", { timeout: 3000 });
    await mobile.setOffline(false);
    await backOnline;
    await activity.filter({ hasText: /35%/ }).waitFor();
    record("a fresh phone recovers from an initial queue error; a disrupted transfer keeps a shortcut and reconnects without a refresh");
    await activity.tap();
    await dialog.getByText("先前的下载").waitFor();
    const gib = 1024 ** 3;
    Object.assign(tasks[0], { completed_bytes: 2 * gib - 4096, total_bytes: 2 * gib, download_bytes_per_second: 0 });
    await page.clock.fastForward(2000);
    await activity.filter({ hasText: "99%" }).waitFor({ state: "attached" });
    const nearEnd = dialog.locator(".magnet-status");
    assert.ok((await nearEnd.textContent()).includes("剩余 4 KB"), "rounding to 2 GB / 2 GB must not hide the missing 4 KB");
    assert.ok(!(await nearEnd.textContent()).includes("节点"), "a missing peer measurement does not mean zero peers");
    tasks[0].transfer_connections = 0;
    await page.clock.fastForward(2000);
    await nearEnd.filter({hasText: "等待下载节点"}).waitFor();
    tasks[0].transfer_connections = 2;
    await page.clock.fastForward(2000);
    await nearEnd.filter({hasText: "已连接 2 个节点"}).waitFor();
    assert.ok((await nearEnd.textContent()).includes("等待剩余分片"));
    tasks[0].download_bytes_per_second = 4096;
    await page.clock.fastForward(2000);
    await nearEnd.filter({hasText: "4 KB/s"}).waitFor();
    assert.ok(!(await nearEnd.textContent()).includes("等待"));
    record("a nearly complete download shows the remaining bytes and distinguishes missing, zero and connected peer measurements when stalled");

    let holdRequest;
    const held = new Promise(resolve => { holdRequest = resolve; });
    await page.route("**/api/magnet_list", holdRequest, { times: 1 });
    await page.clock.fastForward(2000);
    const heldRoute = await held;
    try {
      tasks[0].status = "saving";
      await page.clock.fastForward(16000);
      await dialog.getByText("暂时无法读取下载进度，正在重试。", {exact: true}).waitFor({ timeout: 3000 });
      assert.ok(!((await activity.textContent()).includes("99%")), "an unanswered poll must not present the previous 99% as current");
      await page.clock.fastForward(5000);
      await dialog.getByText("正在保存到相册", {exact: true}).waitFor();
    } finally { await heldRoute.abort().catch(() => {}); }
    record("a stalled progress request clears the stale 99% and automatically recovers the current saving state");
    await close.tap();
    tasks.length = 0;
    await page.clock.fastForward(2000);
    await activity.waitFor({ state: "hidden" });
    record("a fresh phone tab discovers an already active magnet without opening More");

    const partialName = "正在下载的相册.txt";
    const partial = page.getByRole("article", { name: partialName, exact: true });
    const kept = page.getByRole("article", { name: "查看进度时的相册", exact: true }).getByRole("checkbox");
    await kept.check();
    await page.locator("#search").fill("相册");
    const writing = { id: "direct", name: partialName, dir: album, status: "downloading", completed_bytes: 10, total_bytes: 100 };
    tasks.push(writing);
    await open();
    await dialog.getByText(partialName, { exact: true }).waitFor();
    await close.tap();
    const listingReads = [];
    const countListing = request => {
      if (new URL(request.url()).pathname === "/api/files_stream") listingReads.push(request);
    };
    page.on("request", countListing);
    try {
      await fs.writeFile(path.join(data, album, partialName), "partial");
      Object.assign(writing, { files_visible: true, result: { path: album + "/" + partialName, is_dir: false } });
      await page.clock.fastForward(2000);
      await partial.waitFor();
      assert.equal(await page.locator("#search").inputValue(), "相册");
      assert.ok(await kept.isChecked());
      assert.equal(listingReads.length, 1);
      writing.completed_bytes = 20;
      await page.clock.fastForward(2000);
      await activity.filter({hasText: "20%"}).waitFor();
      assert.equal(listingReads.length, 1, "a byte count change does not reload the album");
      await fs.unlink(path.join(data, album, partialName));
      Object.assign(writing, { files_visible: false, status: "cancelled" });
      await page.clock.fastForward(2000);
      await partial.waitFor({ state: "detached" });
      assert.equal(listingReads.length, 2);
      assert.ok(await kept.isChecked());
    } finally { page.off("request", countListing); }
    await page.locator("#search").fill("");
    await kept.uncheck();
    tasks.length = 0;
    record("a phone shows a partial file before completion, keeps the filtered album and selection, and removes a cancelled output without reloading on each byte change");

    const nestedName = "家庭旅行下载目录", nestedPath = browsingAlbum + "/" + nestedName;
    const nested = { id: "nested", name: nestedName, dir: browsingAlbum, status: "downloading" };
    tasks.push(nested);
    await open();
    await dialog.getByText(nestedName, { exact: true }).waitFor();
    await close.tap();
    await page.locator("#search").fill(nestedName);
    const searchNested = page.getByRole("checkbox", { name: "包含子相册" });
    await searchNested.tap();
    await page.getByText("子相册中没有匹配项", { exact: true }).waitFor();
    const directoryToggle = page.locator(`.tree-row[data-path="${browsingAlbum}"] .tree-toggle`);
    assert.equal(await directoryToggle.evaluate(button => button.style.visibility), "hidden");
    const nestedMatch = page.locator("#subalbum-results").getByRole("button", { name: nestedName, exact: true });
    await fs.mkdir(path.join(data, nestedPath));
    Object.assign(nested, { files_visible: true, result: { path: nestedPath, is_dir: true } });
    await page.clock.fastForward(2000);
    await nestedMatch.waitFor({ timeout: 3000 });
    assert.equal(await directoryToggle.evaluate(button => button.style.visibility), "visible");
    await fs.rmdir(path.join(data, nestedPath));
    Object.assign(nested, { status: "cancelled", files_visible: false });
    await page.clock.fastForward(2000);
    await page.getByText("子相册中没有匹配项", { exact: true }).waitFor();
    assert.equal(await directoryToggle.evaluate(button => button.style.visibility), "hidden");
    assert.equal(await page.locator("#search").inputValue(), nestedName);
    await searchNested.tap();
    await page.locator("#search").fill("");
    tasks.length = 0;
    record("a downloaded subalbum appears in and disappears from the parent album's active search and directory tree");

    await fs.mkdir(path.join(data, nestedPath));
    await fs.writeFile(path.join(data, nestedPath, partialName), "partial");
    tasks.push({ ...nested, id: "browsing-partial", status: "downloading", files_visible: true });
    await page.goto(base + "/?dir=" + encodeURIComponent(nestedPath));
    await partial.waitFor();
    await activity.tap();
    await dialog.getByText(nestedName, { exact: true }).waitFor();
    await input.fill(magnet);
    const historyLength = await page.evaluate(() => history.length);
    await fs.rm(path.join(data, nestedPath), { recursive: true });
    Object.assign(tasks[0], { status: "cancelled", files_visible: false });
    await page.clock.fastForward(2000);
    await page.waitForURL(url => url.searchParams.get("dir") === browsingAlbum);
    await page.getByRole("article", { name: "0.txt", exact: true }).waitFor();
    assert.equal(await page.evaluate(() => history.length), historyLength);
    assert.ok(await dialog.isHidden());
    assert.ok(await page.locator("#directory-error").isHidden());
    await open();
    assert.equal(await input.inputValue(), magnet);
    assert.equal(await dialog.locator("#magnet-dir").textContent(), "/" + browsingAlbum);
    await input.fill("");
    await close.tap();
    await page.getByRole("button", { name: "上一级" }).tap();
    await kept.waitFor();
    tasks.length = 0;
    record("cancelling the folder being browsed returns the phone to its album, replaces the missing visit and preserves its magnet draft");

    await open();
    await dialog.getByText("暂无下载任务").waitFor();
    const history = Array.from({ length: 8 }, (_, index) => ({ id: "done-" + index, name: "已保存的相册 " + index, status: "done" }));
    const mixed = [
      ...history, { id: "queue-new", name: "较晚排队", status: "waiting" }, { id: "paused", name: "暂停的相册", status: "paused" },
      { id: "queue-old", name: "先排的相册", status: "waiting" }, { id: "live", name: "正在传输的相册", status: "downloading", total_bytes: 800, completed_bytes: 120 },
    ];
    tasks.push(...mixed.map(task => ({ ...task, dir: album })));
    await page.clock.fastForward(10000);
    const activeRow = dialog.locator('[data-id="live"]');
    await activeRow.waitFor();
    assert.deepEqual(await dialog.locator(".magnet-task").evaluateAll(rows => rows.map(row => row.dataset.id)),
      ["live", "queue-old", "queue-new", "paused", ...history.map(task => task.id)]);
    assert.ok(await activeRow.evaluate(row => row.getBoundingClientRect().bottom <= innerHeight), "live progress is on the first phone screen");
    record("a phone sees active transfers first, queued tasks in execution order, then paused work and recent history");
    await close.tap();
    await activity.filter({ hasText: "3 项任务" }).waitFor();
    assert.ok(await activity.locator("progress").isHidden(), "only a single measured transfer shows a percentage");
    await page.getByRole("article", { name: "查看进度时的相册", exact: true }).tap();
    await page.getByRole("article", { name: "0.txt", exact: true }).waitFor();
    const transfer = tasks.find(task => task.id === "live");
    tasks.splice(0, tasks.length, transfer);
    transfer.completed_bytes = 400;
    await page.clock.fastForward(2000);
    await activity.filter({ hasText: /50%/ }).waitFor();
    await page.evaluate(() => window.scrollTo(0, document.documentElement.scrollHeight));
    await page.waitForFunction(() => window.scrollY > 100);
    transfer.completed_bytes = 600;
    await page.clock.fastForward(2000);
    await activity.filter({ hasText: /75%/ }).waitFor();
    const bounds = await activity.boundingBox();
    assert.ok(bounds.width >= 44 && bounds.height >= 44 && bounds.x >= 0 && bounds.x + bounds.width <= 321);
    assert.ok(await activity.evaluate(el => {
      const box = el.getBoundingClientRect();
      return box.top >= 0 && box.bottom <= innerHeight &&
        el.contains(document.elementFromPoint(box.left + box.width / 2, box.top + box.height / 2));
    }), "live progress remains tappable when the album is scrolled");
    await activity.tap();
    await activeRow.waitFor();
    assert.equal(await dialog.locator("#magnet-dir").textContent(), "/" + browsingAlbum);
    await input.fill(magnet);
    await page.goBack();
    await page.waitForFunction(name => document.getElementById("folder-name").textContent === name, album);
    assert.ok(await dialog.isHidden(), "Back closes the magnet form belonging to the previous album");
    await open();
    assert.equal(await dialog.locator("#magnet-dir").textContent(), "/" + album);
    assert.equal(await input.inputValue(), magnet);
    await input.fill("");
    await close.tap();
    record("Back dismisses a phone's old magnet destination and the reopened draft targets the current album");
    await page.getByRole("article", { name: "查看进度时的相册", exact: true }).tap();
    await page.getByRole("article", { name: "0.txt", exact: true }).waitFor();
    tasks.unshift(...history.map(task => ({ ...task, dir: album })), { id: "old-failure", status: "failed", dir: album });
    Object.assign(transfer, { status: "failed", retryable: true, has_partial: true, error: "下载目录空间不足" });
    await page.clock.fastForward(2000);
    const failureNotice = page.locator("#toast-region .toast").filter({ hasText: "1 项磁力下载失败" });
    await failureNotice.getByRole("button", { name: "查看任务" }).tap();
    await activeRow.getByText("下载目录空间不足").waitFor();
    assert.equal(await activeRow.getByRole("button", { name: "继续下载" }).evaluate(b => b === document.activeElement), true);
    assert.ok(await activeRow.evaluate(row => {
      const r = row.getBoundingClientRect(), d = row.closest("dialog").getBoundingClientRect();
      return r.top >= d.top && r.bottom <= d.bottom;
    }), "the failed row is in view even with older history above it");
    assert.equal(new URL(page.url()).searchParams.get("dir"), browsingAlbum);
    await activeRow.getByRole("button", { name: "继续下载" }).tap();
    await activeRow.getByRole("button", { name: "暂停下载" }).waitFor();
    await close.tap();
    await page.getByRole("article", { name: "0.txt", exact: true }).tap();
    const editor = page.locator("#viewer-stage .text-editor");
    await editor.fill("unsaved draft");
    Object.assign(transfer, { status: "failed", error: "下载目录空间不足" });
    Object.assign(tasks.find(task => task.id === "done-0"), {
      dir: browsingAlbum, result: { path: browsingAlbum + "/1.txt", is_dir: false },
    });
    await page.clock.fastForward(2000);
    await page.locator("#viewer-notices").getByRole("button", { name: "查看任务" }).tap();
    const openFile = dialog.locator('[data-id="done-0"]').getByRole("button", { name: "打开文件" });
    await openFile.tap();
    await page.locator("#dialog-cancel").tap({ timeout: 3000 });
    assert.equal(await editor.inputValue(), "unsaved draft");
    await openFile.tap();
    await page.locator("#dialog-submit").tap();
    await page.waitForFunction(() => document.querySelector("#viewer[open] #viewer-title")?.textContent === "1.txt");
    assert.equal(await fs.readFile(path.join(data, browsingAlbum, "0.txt"), "utf8"), "album item");
    await page.locator("#viewer-close").tap();
    await page.locator("#viewer").waitFor({ state: "hidden" });
    await page.getByRole("button", { name: "上一级" }).tap();
    await kept.waitFor();
    record("a phone browsing another album can open a newly failed transfer directly from its notification without resurfacing old failures");
    record("opening a download from a notification over an editor preserves a cancelled draft and opens the requested file after confirmation");
    tasks.length = 0;
    await page.clock.fastForward(2000);
    await activity.waitFor({ state: "hidden" });
    await open();
    await dialog.getByText("暂无下载任务").waitFor();
    record("a 320px phone sees live progress while browsing another album and opens its queue with one tap after scrolling");
    tasks.push({ id: "other-device", name: "电脑添加的下载", dir: album, status: "waiting" });
    await page.clock.fastForward(10000);
    await dialog.getByText("电脑添加的下载").waitFor();
    listStatus = 503;
    await page.clock.fastForward(2000);
    await dialog.getByText("暂时无法读取下载进度，正在重试。").waitFor();
    assert.equal(await dialog.locator(".magnet-task").count(), 0);
    assert.equal(await dialog.getByRole("link", { name: "重新登录" }).count(), 0);
    listStatus = 200;
    await page.clock.fastForward(5000);
    await dialog.getByText("电脑添加的下载").waitFor();
    record("an interrupted list read removes stale progress and restores it when polling succeeds");
    let holdPause;
    const pendingPause = new Promise(resolve => { holdPause = resolve; });
    await page.route("**/api/magnet_pause", holdPause, { times: 1 });
    await dialog.getByRole("button", { name: "暂停下载" }).tap();
    const pauseRoute = await pendingPause;
    try {
      tasks[0].status = "paused"; // The server applied the pause but its reply never arrived.
      await page.clock.fastForward(2000);
      await dialog.getByText("已暂停", { exact: true }).waitFor();
      assert.ok(await dialog.getByRole("button", { name: "继续下载" }).isDisabled());
      await page.clock.fastForward(16000);
      await dialog.getByText("未收到操作结果，请核对最新任务状态。", { exact: true }).waitFor();
      await dialog.locator('button[data-action="resume"]:enabled').waitFor();
    } finally { await pauseRoute.abort().catch(() => {}); }
    record("a lost pause response does not lock the phone's Resume button after the server reports that the task paused");
    assert.equal(await dialog.getByRole("progressbar").count(), 0, "paused metadata has no running indicator");
    await close.tap();
    assert.ok(await activity.isHidden(), "paused-only history has no active shortcut");
    const pausedReads = listReads;
    await page.clock.fastForward(30000);
    assert.equal(listReads, pausedReads);
    await open();
    await dialog.getByRole("button", { name: "继续下载" }).tap();
    await dialog.getByText("等待下载", { exact: true }).waitFor();
    await dialog.getByRole("button", { name: "暂停下载" }).tap();
    await dialog.getByText("已暂停", { exact: true }).waitFor();
    await dialog.getByRole("button", { name: "取消下载" }).tap();
    await dialog.getByText("已取消").waitFor();
    await dialog.getByRole("button", { name: "删除任务" }).tap();
    await dialog.getByText("暂无下载任务").waitFor();
    await close.tap();
    const readsAfterClose = listReads;
    await page.clock.fastForward(30000);
    assert.equal(listReads, readsAfterClose);
    record("an open idle mobile queue picks up another device's task and stops polling when closed with no active downloads");
    await open();
    await dialog.getByText("暂无下载任务").waitFor();
    record("a cancelled task can be deleted by touch and stays out of the reopened queue");
    record("a waiting mobile task can be paused, reopened, resumed or cancelled while paused, without idle background polling");
    assert.equal(await dialog.locator("#magnet-dir").textContent(), "/" + album);
    await input.fill("https://example.invalid/photo");
    await submit.tap();
    assert.equal(await input.evaluate(el => el.validationMessage), "请粘贴磁力链接");
    await input.fill(magnet);
    await submit.tap();
    await dialog.getByRole("alert").getByText("下载服务暂不可用").waitFor();
    assert.equal(await input.inputValue(), magnet);
    await submit.tap();
    await dialog.getByText("等待下载").waitFor();
    await dialog.getByText("已加入下载队列").waitFor();
    assert.equal(await input.inputValue(), "");
    assert.deepEqual(adds, [{ dir: album, magnet }]);
    tasks[0].status = "downloading";
    await page.clock.fastForward(2000);
    await dialog.getByText("正在获取种子信息", { exact: true }).waitFor();
    tasks[0].metadata_connections = 0;
    await page.clock.fastForward(2000);
    await dialog.getByText("正在获取种子信息 · 暂未连上节点", { exact: true }).waitFor();
    tasks[0].metadata_connections = 2;
    await page.clock.fastForward(2000);
    await dialog.getByText("正在获取种子信息 · 已连接 2 个节点", { exact: true }).waitFor();
    delete tasks[0].metadata_connections;
    record("metadata discovery distinguishes an unreported connection count from zero and connected peers");
    await dialog.locator("#magnet-link-help").waitFor();
    await input.fill(magnet);
    await submit.tap();
    await dialog.getByText("任务已存在，链接中没有新的 Tracker").waitFor();
    assert.equal(await input.inputValue(), magnet, "a duplicate link remains editable");
    const withTracker = magnet + "&tr=" + encodeURIComponent("https://tracker.example.invalid/announce?key=fixture");
    await input.fill(withTracker);
    rejectAdd = true;
    await submit.tap();
    await dialog.getByRole("alert").getByText("下载服务暂不可用").waitFor();
    assert.equal(await input.inputValue(), withTracker);
    await submit.tap();
    await dialog.getByText("已为原任务补充 1 个 Tracker").waitFor();
    assert.equal(await input.inputValue(), "");
    assert.equal(await dialog.locator(".magnet-task").count(), 1);
    assert.equal(await dialog.locator(".magnet-task").getAttribute("data-id"), tasks[0].id);
    assert.ok(!(await dialog.textContent()).includes("tracker.example.invalid"), "tracker credentials stay out of task feedback");
    record("a repeated magnet keeps the existing mobile row, reports new trackers and preserves the draft on duplicate or request failure");
    Object.assign(tasks[0], { status: "failed", retryable: true, error: "连接种源超时" });
    await dialog.getByText("连接种源超时").waitFor();
    await dialog.getByRole("button", { name: "重试下载" }).tap();
    await dialog.getByText("等待下载").waitFor();
    assert.equal(await input.inputValue(), "");
    assert.equal(adds.length, 1);
    record("a failed magnet download can be retried by touch without finding or pasting the original link");
    Object.assign(tasks[0], { status: "failed", retryable: true, has_partial: true, error: "连接种源超时",
      completed_bytes: 1024, total_bytes: 2048 });
    await input.fill(withTracker);
    await submit.tap();
    await dialog.getByText("已继续原任务，保留已下载的分片", { exact: true }).waitFor();
    assert.equal(await input.inputValue(), "");
    assert.equal(await dialog.locator(".magnet-task").count(), 1);
    await dialog.getByText(/等待下载.*1 KB \/ 2 KB/).waitFor();
    record("repasting an interrupted magnet on a phone confirms the original download resumed with its saved progress");
    Object.assign(tasks[0], { status: "failed", retryable: true, has_partial: true, error: "连接种源超时" });
    const resume = dialog.getByRole("button", { name: "继续下载", exact: true });
    const discard = dialog.getByRole("button", { name: "清除未完成文件", exact: true });
    await dialog.getByText(/下载失败.*1 KB \/ 2 KB/).waitFor();
    assert.equal(await dialog.getByRole("button", { name: "移除记录" }).count(), 0);
    await resume.tap();
    await dialog.getByText(/等待下载.*1 KB \/ 2 KB/).waitFor();
    assert.ok(await discard.isHidden());
    Object.assign(tasks[0], { status: "failed", retryable: true, has_partial: true, error: "连接种源超时" });
    await discard.tap();
    await dialog.getByRole("button", { name: "移除记录" }).waitFor();
    await dialog.getByRole("button", { name: "重试下载" }).tap();
    await dialog.getByText(/等待下载/).waitFor();
    assert.equal(adds.length, 1);
    record("a 320px touch user can resume retained magnet data or discard it and retry from scratch");
    Object.assign(tasks[0], { status: "downloading", completed_bytes: 1024, total_bytes: 2048 });
    await dialog.getByText(/下载中.*1 KB \/ 2 KB/).waitFor();
    assert.equal(await dialog.locator("progress").evaluate(el => el.position), 0.5);
    const liveStatus = dialog.locator(".magnet-status").first();
    assert.ok(!(await liveStatus.textContent()).includes("/s"), "no rate before an engine measurement");
    tasks[0].download_bytes_per_second = 8192;
    await page.clock.fastForward(2000);
    await dialog.getByText("下载中 · 1 KB / 2 KB · 8 KB/s", { exact: true }).waitFor();
    tasks[0].download_bytes_per_second = 0;
    await page.clock.fastForward(2000);
    await dialog.getByText("下载中 · 1 KB / 2 KB · 0 B/s", { exact: true }).waitFor();
    await dialog.getByRole("button", { name: "暂停下载" }).tap();
    await dialog.getByText(/已暂停.*1 KB \/ 2 KB/).waitFor();
    assert.ok(!(await liveStatus.textContent()).includes("/s"), "a paused download has no live rate");
    record("the mobile queue displays the engine's current rate, including zero, only during file transfer");
    assert.equal(await dialog.getByRole("progressbar", { name: "已暂停" }).evaluate(el => el.position), 0.5);
    await input.fill(withTracker + "&tr=udp%3A%2F%2Ftracker2.example.invalid%3A80");
    await submit.tap();
    await dialog.getByText("已为原任务补充 1 个 Tracker").waitFor();
    await dialog.getByRole("button", { name: "继续下载" }).tap();
    await dialog.getByText(/等待下载.*1 KB \/ 2 KB/).waitFor();
    record("a touch user retains half-downloaded progress while paused, adds a tracker and explicitly resumes");
    await dialog.getByRole("button", { name: "取消下载" }).tap();
    await dialog.getByText("已取消").waitFor();
    await input.fill(magnet);
    await submit.tap();
    await dialog.getByText("等待下载").waitFor();
    assert.equal(adds.length, 2);
    assert.equal((await dialog.textContent()).includes(magnet), false);
    assert.ok(await dialog.evaluate(el => el.scrollWidth <= el.clientWidth), "no horizontal overflow at 320px");
    Object.assign(tasks[0], { status: "saving", files_visible: true, completed_bytes: 2048, total_bytes: 2048 });
    await dialog.getByText("正在确认下载完成", { exact: true }).waitFor();
    assert.equal(await dialog.getByRole("button", { name: "取消下载" }).count(), 0);
    assert.equal(await dialog.getByRole("progressbar").count(), 0);
    record("a transfer already visible in the album shows its final check and removes the cancel button");
    await close.tap();
    await page.reload();
    await page.locator("#files:not([aria-busy])").waitFor();
    await activity.waitFor();
    assert.equal(await page.getByRole("article", { name: file, exact: true }).count(), 0);
    await fs.copyFile(path.join(data, "海边.png"), path.join(data, album, file));
    tasks[0].status = "done";
    await page.getByRole("article", { name: file, exact: true }).waitFor({ timeout: 8000 });
    assert.ok(!await dialog.isVisible());
    assert.ok(await activity.isHidden(), "the shortcut clears when the last download completes");
    record("a mobile page reload keeps tracking the download and the saved photo appears in the album without reopening the queue");
    await page.getByRole("button", { name: "上一级" }).tap();
    await page.getByRole("article", { name: album, exact: true }).waitFor();
    await open();
    await dialog.getByRole("button", { name: "查看相册" }).tap();
    await page.getByRole("article", { name: file, exact: true }).waitFor();
    assert.equal(new URL(page.url()).searchParams.get("dir"), album);
    record("mobile magnet downloads validate links, preserve input on failure, poll progress, cancel, resubmit and open the freshly saved album");

    const numbered = "测试照片-2.png";
    const savedPath = path.join(data, album, numbered);
    await fs.copyFile(path.join(data, "海边.png"), savedPath);
    Object.assign(tasks[0], { name: numbered, result: { path: album + "/" + numbered, is_dir: false } });
    const search = page.locator("#search");
    await search.fill("过滤掉刚下载的照片");
    tasks.push({ id: "first-result", dir: album, name: file, status: "done", result: { path: album + "/" + file, is_dir: false } });
    await open();
    let holdListing;
    const listing = new Promise(resolve => { holdListing = resolve; });
    await page.route("**/api/files_stream", holdListing, { times: 1 });
    await dialog.locator('[data-id="first-result"]').getByRole("button", { name: "打开文件" }).tap();
    const firstListing = await listing;
    try {
      await open();
      await dialog.locator(".magnet-task").filter({ hasText: numbered }).getByRole("button", { name: "打开文件" }).tap();
      await page.locator("#viewer[open]").waitFor({ timeout: 5000 });
      assert.equal(await page.locator("#viewer-title").textContent(), numbered);
      await page.waitForFunction(() => {
        const image = document.querySelector("#viewer[open] #viewer-stage img");
        return image?.naturalWidth > 0;
      }, null, { timeout: 5000 });
    } finally { await firstListing.abort().catch(() => {}); }
    tasks.pop();
    await page.locator("#viewer-close").tap();
    await page.locator("#viewer").waitFor({ state: "hidden" });
    assert.equal(await search.inputValue(), "过滤掉刚下载的照片");
    record("opening a second download during a directory refresh shows the last requested file and retains the album filter");
    await fs.unlink(savedPath);
    await open();
    await dialog.getByRole("button", { name: "打开文件", exact: true }).tap();
    const resultError = dialog.locator(".magnet-task").getByRole("alert").filter({ hasText: "下载结果已移动或删除" });
    await resultError.waitFor();
    assert.ok(await page.locator("#viewer").isHidden());

    await page.goto(base + "/");
    await search.fill("旅行照片");
    await page.getByRole("article", { name: "旅行照片", exact: true }).waitFor();
    const historyBeforeMissingFile = await page.evaluate(() => history.length);
    await open();
    await dialog.getByRole("button", { name: "打开文件", exact: true }).tap();
    await resultError.waitFor();
    assert.equal(new URL(page.url()).searchParams.get("dir"), null);
    assert.equal(await search.inputValue(), "旅行照片");
    assert.equal(await page.evaluate(() => history.length), historyBeforeMissingFile);
    await fs.copyFile(path.join(data, "海边.png"), savedPath);
    await dialog.getByRole("button", { name: "打开文件", exact: true }).tap();
    await page.waitForFunction(name => {
      const image = document.querySelector("#viewer[open] #viewer-stage img");
      return image?.alt === name && image.naturalWidth > 0;
    }, numbered);
    record("a missing cross-album download preserves the phone's search and history, and the restored file opens on the next tap");

    const folder = "周末-2";
    await fs.mkdir(path.join(data, album, "周末"));
    await fs.mkdir(path.join(data, album, folder));
    await fs.copyFile(path.join(data, "海边.png"), path.join(data, album, folder, file));
    Object.assign(tasks[0], { name: folder, result: { path: album + "/" + folder, is_dir: true } });
    await page.goto(base + "/");
    await search.fill("旅行照片");
    await page.getByRole("article", { name: "旅行照片", exact: true }).waitFor();
    await open();
    await dialog.getByRole("button", { name: "打开文件夹", exact: true }).tap();
    await page.getByRole("article", { name: file, exact: true }).waitFor();
    assert.equal(new URL(page.url()).searchParams.get("dir"), album + "/" + folder);
    record("mobile task results open the saved photo or numbered folder despite active filters, and report a removed result");
    await page.goBack();
    assert.equal(new URL(page.url()).searchParams.get("dir"), null, "one Back returns to the album where the task was opened");
    await page.getByRole("article", { name: "旅行照片", exact: true }).waitFor();
    assert.equal(await search.inputValue(), "旅行照片");
    await fs.rename(path.join(data, album, folder), path.join(data, album, "已归档"));
    await open();
    await dialog.getByRole("button", { name: "打开文件夹", exact: true }).tap();
    await resultError.waitFor();
    assert.equal(new URL(page.url()).searchParams.get("dir"), null);
    assert.equal(await search.inputValue(), "旅行照片");
    record("opening a downloaded folder takes one history entry and a moved folder leaves the original search in place");

    const completedID = tasks[0].id;
    tasks.push({ id: "failed-no-payload", name: "无可用种源", dir: album, status: "failed", retryable: true });
    const completedRow = dialog.locator(".magnet-task").filter({ hasText: folder });
    await completedRow.getByRole("button", { name: "移除记录", exact: true }).tap();
    await completedRow.waitFor({ state: "detached" });
    assert.ok(!tasks.some(task => task.id === completedID));
    const failedRow = dialog.locator(".magnet-task").filter({ hasText: "无可用种源" });
    await failedRow.getByRole("button", { name: "移除记录", exact: true }).tap();
    await failedRow.waitFor({ state: "detached" });
    await fs.access(path.join(data, album, "已归档", file));
    await close.tap();
    record("a phone removes completed and failed history entries while the downloaded album remains available");

    const batch = ["1", "2", "3"].map(char => "magnet:?xt=urn:btih:" + char.repeat(40));
    const addedBefore = adds.length;
    let interrupted = false;
    const interrupt = route => {
      if (!interrupted && route.request().postDataJSON().magnet === batch[1]) {
        interrupted = true;
        return route.fulfill({ status: 503, json: { error: "暂时无法添加第二条" } });
      }
      return route.fallback();
    };
    await page.route("**/api/magnet_add", interrupt);
    await open();
    const badLink = "https://example.invalid/photo";
    const draft = [batch[0], "", batch[0], badLink, batch[2], ...Array(12).fill(batch[0])].join("\n");
    await input.fill(draft);
    await submit.tap();
    const invalidLine = await input.evaluate(el => ({
      message: el.validationMessage, selected: el.value.slice(el.selectionStart, el.selectionEnd),
      lineHeight: parseFloat(getComputedStyle(el).lineHeight), scrollTop: el.scrollTop,
    }));
    assert.match(invalidLine.message, /第 4 行/);
    assert.equal(invalidLine.selected, badLink);
    assert.ok(Math.abs(invalidLine.scrollTop - 3 * invalidLine.lineHeight) < 2, "the fourth line is in view");
    assert.equal(await input.inputValue(), draft);
    assert.equal(adds.length, addedBefore);
    await page.keyboard.insertText(batch[1]);
    record("a phone identifies and selects the invalid magnet line for replacement, counting blank and duplicate lines");
    await submit.tap();
    await dialog.getByText("暂时无法添加第二条").waitFor();
    assert.equal(await input.inputValue(), batch.slice(1).join("\n"));
    assert.deepEqual(adds.slice(addedBefore).map(entry => entry.magnet), batch.slice(0, 1));
    await submit.tap();
    await dialog.getByText("已添加 2 项，已有 0 项").waitFor();
    assert.equal(await input.inputValue(), "");
    assert.deepEqual(adds.slice(addedBefore), batch.map(magnet => ({ magnet, dir: "" })));
    await page.unroute("**/api/magnet_add", interrupt);
    const interruptedHash = new URL(batch[1]).searchParams.get("xt");
    const interruptedTask = tasks.find(task => sources.get(task.id)?.hash === interruptedHash);
    Object.assign(interruptedTask, { status: "failed", has_partial: true, retryable: true, completed_bytes: 8, total_bytes: 16 });
    await input.fill([batch[0], batch[1], "magnet:?xt=urn:btih:" + "4".repeat(40)].join("\n"));
    await submit.tap();
    await dialog.getByText("已添加 1 项，继续 1 项，已有 1 项", { exact: true }).waitFor();
    await dialog.locator(`[data-id="${interruptedTask.id}"] .magnet-status`).filter({ hasText: "8 B / 16 B" }).waitFor();
    await close.tap();
    record("a phone submits one magnet per line and retries only the remaining links after a partial batch failure");

    const deep = album + "/2026-11家庭旅行素材/Camera-Originals-Unedited-2026-11-27";
    await fs.mkdir(path.join(data, deep), { recursive: true });
    tasks.splice(0, tasks.length, ...Array.from({ length: 12 }, (_, i) => ({
      id: "history-" + i, name: "家庭旅行高清原片-2026-11-27-" + i, dir: deep, status: "done",
    })));
    await page.goto(base + "/?dir=" + encodeURIComponent(deep));
    const touch = await mobile.newCDPSession(page);
    for (const [width, height] of [[320, 568], [390, 390], [844, 390]]) {
      await page.setViewportSize({ width, height });
      await page.waitForFunction(([w, h]) => innerWidth === w && innerHeight === h, [width, height]);
      await open();
      const last = dialog.getByText(tasks.at(-1).name, { exact: true });
      await last.waitFor({ state: "attached" });
      const start = await close.boundingBox();
      const albumScroll = await page.evaluate(() => scrollY);
      // Start in the list margin and wait for the actual swipe to settle.
      // Otherwise the next tap can stop a fling instead of closing the dialog.
      const content = page.locator("#magnet-content");
      const box = await content.boundingBox();
      const x = Math.round(box.x + 12), y = Math.round(box.y + box.height * 0.35);
      const swipe = (type, fraction = 0) => touch.send("Input.dispatchTouchEvent", {
        type, touchPoints: type === "touchEnd" ? [] : [{ x, y: y - Math.round(box.height * fraction) }],
      });
      await content.evaluate(el => {
        window.queueScrollDone = false;
        el.addEventListener("scrollend", () => { window.queueScrollDone = true; }, { once: true });
      });
      await swipe("touchStart");
      for (const fraction of [0.07, 0.15, 0.21, 0.32]) await swipe("touchMove", fraction);
      await swipe("touchEnd");
      await page.waitForFunction(() => window.queueScrollDone, null, { timeout: 4000 });
      assert.ok(await content.evaluate(el => el.scrollTop > 0), "a touch swipe scrolls the task list");
      // Fling distance varies by device. Check the worst-case layout at the very end.
      await content.evaluate(el => { el.scrollTop = el.scrollHeight; });
      await page.waitForFunction(el => {
        const list = document.getElementById("magnet-content").getBoundingClientRect();
        const row = el.getBoundingClientRect();
        return row.height > 0 && row.top >= list.top && row.bottom <= list.bottom;
      }, await last.elementHandle(), { timeout: 4000 });
      assert.ok(await content.evaluate(el => el.scrollTop > 0 && el.scrollHeight - el.clientHeight - el.scrollTop <= 1));
      assert.equal(await page.evaluate(() => scrollY), albumScroll, "the album behind the dialog stays in place");
      const target = await close.boundingBox();
      assert.equal(await dialog.evaluate(el => el.scrollTop), 0, "only the content scrolls");
      assert.deepEqual(target, start, "the close control stays in the header outside the scrolling list");
      assert.ok(target.width >= 44 && target.height >= 44, "a finger-sized close button in both orientations");
      assert.ok(await close.evaluate(el => {
        const r = el.getBoundingClientRect();
        return el.contains(document.elementFromPoint(r.left + 4, r.top + 4));
      }), "the close control is still reachable from the end of a long queue");
      // A single tap near the edge must work after the list has moved.
      await close.tap({ position: { x: 4, y: 4 } });
      await dialog.waitFor({ state: "hidden", timeout: 4000 });
    }
    await touch.detach();
    record("touch scrolling a long magnet queue keeps Close within reach on narrow, short and landscape screens");

    tasks[0].status = "downloading";
    await open();
    await dialog.getByText("正在获取种子信息", { exact: true }).waitFor();
    await mobile.clearCookies();
    listStatus = 401;
    await page.clock.fastForward(2000);
    const login = dialog.getByRole("link", { name: "重新登录" });
    await login.waitFor();
    assert.equal(await dialog.getByRole("progressbar").count(), 0);
    assert.equal(await dialog.locator(".magnet-task").count(), 0);
    assert.ok(await submit.isDisabled());
    await input.fill(magnet);
    const expiredReads = listReads;
    await close.tap();
    assert.ok(await activity.isHidden(), "an expired login cannot show old download activity");
    await page.clock.fastForward(30000);
    await open();
    await login.waitFor();
    assert.equal(listReads, expiredReads);
    async function loginElsewhere(username) {
      const other = await mobile.newPage();
      try {
        await other.goto(base + "/api/login");
        await other.getByLabel("用户名", { exact: true }).fill(username);
        await other.getByLabel("密码", { exact: true }).fill(password);
        await other.getByRole("button", { name: "登录", exact: true }).tap();
        await other.locator("#gallery-app").waitFor();
      } finally {
        await other.close();
      }
    }
    const oldToken = await page.evaluate(() => window.__GALLERY__.session_token);
    listStatus = 200;
    await loginElsewhere("browser-test");
    await page.bringToFront();
    await page.evaluate(() => document.dispatchEvent(new Event("visibilitychange")));
    await dialog.getByText("正在获取种子信息", { exact: true }).waitFor();
    assert.equal(await input.inputValue(), magnet);
    assert.equal(new URL(page.url()).searchParams.get("dir"), deep);
    const current = await (await mobile.request.get(base + "/api/session")).json();
    assert.ok(current.csrf_token !== oldToken);
    const submitted = page.waitForRequest(req => new URL(req.url()).pathname === "/api/magnet_add");
    await submit.tap();
    assert.ok(await (await submitted).headerValue("x-gallery-csrf") === current.csrf_token);
    await dialog.getByText("等待下载", { exact: true }).waitFor();
    record("signing in on another tab resumes the original album's progress and draft with the renewed CSRF token");

    await close.tap();
    const galleryLink = dialog.getByRole("link", { name: "打开当前账户的相册" });
    await page.route("**/api/session?probe=1", route => route.fulfill({ json: { ...current, upload_scope: "different-library" } }), { times: 1 });
    await open();
    await galleryLink.waitFor();
    assert.ok(await submit.isDisabled());
    await close.tap();
    assert.ok(await activity.isHidden(), "a changed library cannot see the previous queue shortcut");
    listStatus = 403;
    await open();
    await dialog.getByText("当前账户无权查看下载任务，请打开当前账户的相册。").waitFor();
    assert.ok(await submit.isDisabled());
    await close.tap();
    listStatus = 200;
    await loginElsewhere("share-family");
    const oldReads = listReads;
    await open();
    await galleryLink.waitFor();
    assert.ok(await submit.isDisabled());
    assert.equal(await dialog.locator(".magnet-task").count(), 0);
    assert.equal(listReads, oldReads);
    assert.ok(await page.evaluate(token => window.__GALLERY__.session_token === token, current.csrf_token));
    record("a changed library, lost permission or different account cannot reuse the old album's queue and form");

    await close.tap();
    await mobile.clearCookies();
    await open();
    await login.waitFor();
    await login.tap();
    await page.getByLabel("用户名", { exact: true }).fill("browser-test");
    await page.getByLabel("密码", { exact: true }).fill(password);
    tasks[0].status = "done";
    listStatus = 200;
    await page.getByRole("button", { name: "登录", exact: true }).tap();
    await page.locator("#gallery-app").waitFor();
    assert.equal(new URL(page.url()).searchParams.get("dir"), deep);
    await open();
    await dialog.getByText(tasks[0].name, { exact: true }).waitFor();
    assert.equal(await login.count(), 0);
    assert.ok(await submit.isEnabled());
    await close.tap();
    record("a real expired session stops stale magnet progress and polling, and signing in returns to the original album");

    const readsBeforeReload = listReads;
    await page.evaluate(() => sessionStorage.setItem("engine-missing", "yes"));
    await page.reload();
    await page.getByRole("button", { name: "更多操作", exact: true }).tap();
    assert.equal(await page.getByRole("menuitem", { name: "磁力下载", exact: true }).count(), 0);
    assert.ok(await activity.isHidden());
    assert.equal(listReads, readsBeforeReload);
    record("an unavailable magnet engine leaves the album menu and task API idle");

    await mobile.clearCookies();
    await loginElsewhere("magnet-list-only");
    await page.evaluate(() => sessionStorage.removeItem("engine-missing"));
    tasks.splice(0, tasks.length,
      { id: "saved-file", name: file, dir: album, status: "done", result: { path: album + "/" + file, is_dir: false } },
      { id: "saved-dir", name: "已归档", dir: album, status: "done", result: { path: album + "/已归档", is_dir: true } });
    await page.goto(base + "/");
    await open();
    const saved = dialog.locator('[data-id="saved-file"]');
    await saved.waitFor();
    assert.equal(await saved.getByRole("button", { name: "打开文件", exact: true }).count(), 0);
    await saved.getByRole("button", { name: "查看相册" }).tap();
    await page.getByRole("article", { name: file, exact: true }).waitFor();
    assert.equal(new URL(page.url()).searchParams.get("dir"), album);
    assert.ok(await page.locator("#viewer").isHidden());
    await open();
    await dialog.getByRole("button", { name: "打开文件夹" }).tap();
    await page.waitForURL(url => url.searchParams.get("dir") === album + "/已归档");
    await page.getByRole("article", { name: file, exact: true }).waitFor();
    record("a phone account with album listing and upload permissions can visit downloaded albums without an unavailable file preview");
  } finally {
    await mobile.close();
  }
};
