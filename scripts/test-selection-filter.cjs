const assert = require("node:assert/strict");
const fs = require("node:fs/promises");
const path = require("node:path");

module.exports = async function testSelectionFilter({ browser, context, base, data, password, record }) {
  const dir = "混合选片";
  const album = path.join(data, dir);
  const first = "01海边-2026-Café.png", note = "02海边笔记.txt", second = "03海边.png", last = "04雪山.png";
  await fs.mkdir(path.join(album, "笔记"), { recursive: true });
  await fs.writeFile(path.join(album, note), "旅行笔记");
  await fs.writeFile(path.join(album, "笔记", note), "旅行笔记");
  await Promise.all([first, second, last].map(name => fs.copyFile(path.join(data, "海边.png"), path.join(album, name))));
  for (const [i, name] of [first, last, second].entries())
    await fs.utimes(path.join(album, name), 1700000000 + i, 1700000000 + i);
  const { cookies } = await context.storageState();
  const mobile = await browser.newContext({
    storageState: { cookies, origins: [] }, viewport: { width: 320, height: 760 },
    isMobile: true, hasTouch: true, acceptDownloads: true,
  });
  try {
    const page = await mobile.newPage();
    page.setDefaultTimeout(10000);
    const albumURL = base + "/?dir=" + encodeURIComponent(dir);
    const card = name => page.getByRole("article", { name, exact: true });
    const checkbox = name => card(name).getByRole("checkbox");
    const all = page.getByRole("checkbox", { name: "全选当前结果" });
    const photosOnly = page.getByRole("button", { name: "只看照片" });
    const search = page.locator("#search");
    const visible = () => page.locator("#files .file-name").allTextContents();
    async function selection(total, hidden) {
      assert.equal(await page.locator("#selection-count").innerText(), "已选 " + total + " 项");
      assert.equal(await page.locator("#selection-hidden").isVisible(), hidden > 0);
      if (hidden) assert.equal(await page.locator("#selection-hidden").innerText(), hidden + " 项不在当前结果中");
    }
    await page.goto(albumURL);
    await card(first).waitFor();
    await search.fill("　ＣＡＦＥ\u0301　 海边   ２０２６ ");
    assert.deepEqual(await visible(), [first]);
    await search.fill("海边 雪山");
    await page.getByRole("heading", { name: "没有找到匹配的文件" }).waitFor();
    await page.locator("#more-button").tap();
    assert.equal(await page.getByRole("menuitem", { name: "选择全部" }).count(), 0);
    await page.keyboard.press("Escape");
    await photosOnly.tap();
    assert.ok(await page.locator("#show-other-matches").isHidden(), "no other files match these terms");
    await photosOnly.tap();
    await search.fill("  　");
    assert.deepEqual(await visible(), ["笔记", first, note, second, last]);
    assert.equal(await page.locator("#footer-count").innerText(), "共 5 项");
    await search.fill("");
    record("album search matches every term in any order across full-width and composed spellings, and ignores surrounding whitespace");

    await checkbox(note).check();
    await checkbox(first).check();
    await search.fill(first);
    await selection(2, 1);
    const originalNote = path.join(album, note);
    const stamp = await fs.stat(originalNote);
    await fs.writeFile(originalNote + ".new", "笔记旅行");
    await fs.utimes(originalNote + ".new", stamp.atime, stamp.mtime);
    await fs.rename(originalNote + ".new", originalNote);
    await page.reload();
    await card(first).waitFor();
    await selection(1, 0);
    await search.fill("");
    assert.ok(await checkbox(first).isChecked());
    assert.equal(await checkbox(note).isChecked(), false);
    await page.locator("#clear-selection").tap();
    record("a hidden pick cannot transfer to a same-size replacement on reload, and unchanged picks survive");

    await checkbox(first).check();
    await checkbox("笔记").dblclick();
    assert.equal(await page.locator("#folder-name").innerText(), dir);
    await selection(1, 0);
    await checkbox(first).uncheck();
    await card(last).click({ modifiers: ["Shift"] });
    await selection(1, 0);
    await page.locator("#clear-selection").tap();
    await search.fill(note);
    await photosOnly.tap();
    await page.getByRole("button", { name: "显示匹配的其他项目" }).tap();
    assert.equal(await search.inputValue(), note);
    assert.deepEqual(await visible(), [note]);
    await search.fill("");
    record("a cleared range anchor stays cleared and a filtered-out document can be revealed without retyping");

    await page.setViewportSize({ width: 844, height: 390 });
    const folder = card("笔记");
    await folder.scrollIntoViewIfNeeded();
    assert.ok(await folder.evaluate(node => [...node.querySelectorAll(".file-check, .file-menu-button")]
      .every(control => Number(getComputedStyle(control).opacity) > 0)));
    const bounds = await folder.boundingBox();
    await page.touchscreen.tap(bounds.x + 38, bounds.y + 38);
    assert.ok(await checkbox("笔记").isChecked());
    await checkbox("笔记").uncheck();
    await page.setViewportSize({ width: 320, height: 760 });
    record("landscape touch screens expose the grid controls and a tap beside the checkbox selects without opening");

    const rangeAction = page.getByRole("menuitem", { name: "连续选择到这里", exact: true });
    const openActions = name => card(name).getByRole("button", { name: "操作 " + name, exact: true }).tap();
    await checkbox("笔记").tap();
    await photosOnly.tap();
    await page.locator("#sort").selectOption("date");
    assert.deepEqual(await visible(), [first, last, second]);
    await checkbox(second).tap();
    await search.fill("CAFÉ");
    await openActions(first);
    assert.equal(await rangeAction.count(), 0, "a filtered-out starting photo is not a range anchor");
    await page.locator("#folder-name").tap();
    await search.fill("");
    await openActions(first);
    assert.ok(await rangeAction.isVisible(), "a touch user can extend their last pick without a Shift key");
    await rangeAction.tap();
    await selection(4, 1);
    assert.ok(await checkbox(last).isChecked(), "the photo between the two endpoints in date order is selected");
    await checkbox(second).tap();
    await openActions(first);
    assert.equal(await rangeAction.count(), 0, "an unchecked photo cannot start the next range");
    await page.locator("#folder-name").tap();
    await photosOnly.tap();
    await page.locator("#sort").selectOption("name");
    assert.equal(await checkbox(note).isChecked(), false);
    assert.ok(await checkbox("笔记").isChecked(), "the existing pick outside the filtered range survives");
    await checkbox(last).tap();
    await openActions("笔记");
    await page.getByRole("menuitem", { name: "打开文件夹", exact: true }).tap();
    await openActions(note);
    assert.equal(await rangeAction.count(), 0, "another folder starts without a range anchor");
    await page.goBack();
    await openActions(second);
    assert.equal(await rangeAction.count(), 0, "returning restores picks without reusing the previous range anchor");
    await page.locator("#folder-name").tap();
    await page.locator("#clear-selection").tap();
    record("a touch user selects a contiguous range in current filter order and keeps unrelated picks");

    await checkbox(note).check();
    await checkbox(first).check();
    await search.fill(first);
    await all.uncheck();
    await all.check();
    await search.fill("");
    await card(last).click({ modifiers: ["Shift"] });
    await selection(3, 0);
    assert.equal(await checkbox(second).isChecked(), false, "bulk reselect cannot revive a cleared range anchor");
    await search.fill(first);
    await all.uncheck();
    await search.fill("");
    await card(first).click({ modifiers: ["Shift"] });
    await selection(4, 0);
    assert.ok(await checkbox(second).isChecked(), "the last pick stayed selected outside the filter and anchors the range");
    await page.locator("#clear-selection").tap();
    record("deselecting results clears only a range anchor within those results");

    await checkbox(first).check();
    await checkbox(note).check();
    await card(second).getByRole("button", { name: "操作 " + second }).tap();
    await selection(2, 0);
    assert.equal(await checkbox(second).isChecked(), false);
    const [download] = await Promise.all([
      page.waitForEvent("download"), page.getByRole("menuitem", { name: "下载", exact: true }).tap(),
    ]);
    assert.equal(download.suggestedFilename(), second);
    await card(first).click({ button: "right" });
    await page.getByRole("menuitem", { name: "重命名" }).tap();
    assert.equal(await page.locator("#dialog-content input").inputValue(), first);
    await page.locator("#dialog-cancel").tap();
    await selection(2, 0);
    assert.ok(await checkbox(first).isChecked());
    assert.ok(await checkbox(note).isChecked());
    record("card menus target only their own file and keep existing picks, including on right-click");

    const more = page.locator("#selection-actions").getByRole("button", { name: "更多", exact: true });
    const remove = page.getByRole("menuitem", { name: "删除", exact: true });
    async function refreshWithOpenMenu(change) {
      let hold;
      const pending = new Promise(resolve => { hold = resolve; });
      await page.route(base + "/api/files_stream", hold, { times: 1 });
      await page.locator("#more-button").tap();
      await page.getByRole("menuitem", { name: "刷新当前目录", exact: true }).tap();
      const listing = await pending;
      try {
        await more.tap();
        await remove.waitFor();
        await change();
      } finally { await listing.continue(); }
      await page.locator("#files[aria-busy]").waitFor({ state: "hidden" });
    }
    await refreshWithOpenMenu(() => page.locator("#sort").selectOption("date"));
    assert.equal(await more.getAttribute("aria-expanded"), "true");
    assert.ok(await remove.isVisible(), "resorting and refreshing unchanged picks keeps the menu open");
    await page.keyboard.press("Escape");
    await page.locator("#sort").selectOption("name");
    async function replacePhoto() {
      const replacement = path.join(album, "replacement.png");
      await fs.copyFile(path.join(data, "海边.png"), replacement);
      await fs.utimes(replacement, 1700000000, 1700000000);
      await fs.rename(replacement, path.join(album, first));
    }
    async function reviewReplacement() {
      await selection(1, 0);
      assert.equal(await checkbox(first).isChecked(), false, "replacement cannot inherit the old pick");
      assert.ok(await checkbox(note).isChecked());
      await checkbox(first).check();
      await selection(2, 0);
    }
    await refreshWithOpenMenu(replacePhoto);
    assert.ok(await remove.isHidden(), "a replacement with the same name, size and mtime invalidates the old menu");
    await reviewReplacement();
    await refreshWithOpenMenu(async () => {
      await remove.tap();
      await page.locator("#dialog-submit").waitFor();
      await replacePhoto();
    });
    const deletion = request => new URL(request.url()).pathname === "/api/delete";
    const requests = [];
    const observe = request => { if (deletion(request)) requests.push(request); };
    page.on("request", observe);
    await page.locator("#dialog-submit").tap();
    await page.getByText("要删除的项目已变化，请重新核对后再删除。", { exact: true }).waitFor();
    page.off("request", observe);
    assert.equal(requests.length, 0, "confirmation cannot delete a different photo");
    await reviewReplacement();
    await more.tap();
    await remove.tap();
    await page.locator("#dialog-submit").waitFor();
    await replacePhoto();
    const denied = page.waitForResponse(response => deletion(response.request()));
    const reread = page.waitForResponse(response => response.url() === base + "/api/files_stream");
    await page.locator("#dialog-submit").tap();
    assert.equal((await denied).status(), 409);
    await reread;
    await page.locator("#files[aria-busy]").waitFor({ state: "hidden" });
    await reviewReplacement();
    await fs.access(path.join(album, first));
    await fs.access(path.join(album, note));
    record("the server refuses the whole deletion when a photo was replaced without a listing refresh");
    await refreshWithOpenMenu(() => fs.unlink(path.join(album, note)));
    await selection(1, 0);
    assert.ok(await remove.isHidden(), "a removed pick invalidates an open batch menu");
    await fs.writeFile(path.join(album, note), "旅行笔记");
    await page.reload();
    await checkbox(note).check();
    await selection(2, 0);
    record("a phone retains the selection menu across sorting but stops stale batch actions on missing or replaced items");

    await photosOnly.tap();
    assert.deepEqual(await visible(), [first, second, last]);
    await selection(2, 1);
    const transferNote = page.locator("#transfer-selection");
    await page.locator("#selection-actions").getByRole("button", { name: "移动到…" }).tap();
    assert.equal(await transferNote.innerText(), "已选 2 项 · 1 项不在当前结果中");
    assert.equal(await page.locator("#dialog-content input").getAttribute("aria-describedby"), "transfer-selection");
    await page.locator("#dialog-cancel").tap();
    await more.tap();
    await page.getByRole("menuitem", { name: "复制到…" }).tap();
    assert.equal(await transferNote.innerText(), "已选 2 项 · 1 项不在当前结果中");
    await page.locator("#dialog-cancel").tap();
    await openActions(second);
    await page.getByRole("menuitem", { name: "移动到…" }).tap();
    assert.equal(await transferNote.count(), 0, "a card action excludes unrelated hidden picks");
    await page.locator("#dialog-cancel").tap();
    await selection(2, 1);
    record("move and copy show hidden picks only for the items being transferred");
    assert.ok(await all.evaluate(input => input.indeterminate));
    await all.check();
    await selection(4, 1);
    await search.fill("海边");
    await selection(4, 2);
    assert.ok(await all.isChecked());
    await all.uncheck();
    await selection(2, 2);
    assert.ok(await all.evaluate(input => !input.checked && !input.indeterminate));
    await search.fill("无匹配");
    await selection(2, 2);
    assert.ok(await all.isDisabled());
    assert.ok(await all.evaluate(input => !input.checked && !input.indeterminate));
    await page.getByRole("heading", { name: "没有找到匹配的照片" }).waitFor();
    assert.ok(await page.locator("#selection-toolbar").evaluate(toolbar =>
      toolbar.scrollWidth <= toolbar.clientWidth && toolbar.getBoundingClientRect().right <= innerWidth));
    await photosOnly.tap();
    await search.fill("");
    assert.ok(await checkbox(note).isChecked());
    assert.ok(await checkbox(last).isChecked());
    assert.equal(await checkbox(first).isChecked(), false);
    await page.locator("#clear-selection").tap();
    record("filtered select-all and deselect-all preserve hidden picks and report hidden counts at 320px, including empty results");

    await photosOnly.tap();
    await page.locator("#more-button").tap();
    await page.getByRole("menuitem", { name: "选择全部" }).tap();
    await selection(3, 0);
    await search.fill("海边");
    await selection(3, 1);
    await card(first).locator(".file-preview").tap();
    assert.equal(await page.locator("#viewer-position").innerText(), "1 / 2");
    await page.locator("#viewer-next").tap();
    assert.equal(await page.locator("#viewer-title").innerText(), second);
    await page.locator("#viewer-prev").tap();
    assert.equal(await page.locator("#viewer-title").innerText(), first);
    await page.goBack();
    await page.locator("#viewer").waitFor({ state: "hidden" });
    assert.equal(await photosOnly.getAttribute("aria-pressed"), "true");
    await selection(3, 1);
    const here = page.locator('#breadcrumbs [aria-current="page"]');
    const previousLength = await page.evaluate(() => history.length);
    await here.tap();
    assert.equal(await page.evaluate(() => history.length), previousLength);
    assert.equal(await search.inputValue(), "海边");
    await selection(3, 1);
    const parent = page.getByRole("button", { name: "上一级", exact: true });
    await parent.tap();
    await card(dir).waitFor();
    assert.equal(await parent.count(), 0);
    assert.equal(await photosOnly.getAttribute("aria-pressed"), "false");
    await page.goBack();
    await card(first).waitFor();
    assert.equal(await photosOnly.getAttribute("aria-pressed"), "true");
    assert.equal(await search.inputValue(), "海边");
    assert.deepEqual(await visible(), [first, second]);
    await selection(3, 1);
    record("Photos only and search use the same results for cards, bulk picks and manual preview navigation, and restore on Back");

    await fs.unlink(path.join(album, last));
    const incomplete = page.getByRole("heading", { name: "目录读取未完成" });
    const retry = page.getByRole("button", { name: "重新读取", exact: true });
    await page.route("**/api/files_stream", route => route.fulfill({
      contentType: "application/x-ndjson", body: '{"type":"directory","directory":{}}\n',
    }), { times: 1 });
    await page.reload();
    await incomplete.waitFor();
    assert.ok(await retry.isVisible());
    assert.ok(await page.locator("#selection-toolbar").isHidden());
    // Interrupt a real listing before the final batch confirms the saved picks.
    await page.route("**/api/files_stream", async route => {
      const response = await route.fetch();
      const frames = (await response.text()).trim().split("\n").map(line => JSON.parse(line));
      const files = frames.flatMap(frame => frame.files || []).filter(file => [first, second].includes(file.basename));
      assert.equal(files.length, 2);
      await route.fulfill({ contentType: "application/x-ndjson", body:
        [frames[0], { type: "files", files }].map(frame => JSON.stringify(frame)).join("\n") + "\n" });
    }, { times: 1 });
    await page.reload();
    await card(first).waitFor();
    await incomplete.waitFor();
    assert.equal(await page.locator("#selection-toolbar").isVisible(), false);
    await checkbox(first).check();
    await checkbox(second).click({ modifiers: ["Shift"] });
    assert.equal(await checkbox(second).isChecked(), false, "an incomplete range must undo the native checkbox click");
    await card(second).press("Shift+Space");
    await selection(1, 0);
    assert.ok(await checkbox(first).isChecked());
    record("an incomplete listing allows individual picks but blocks range selection by mouse and keyboard");
    await retry.tap();
    await retry.waitFor({ state: "hidden" });
    assert.equal(await search.inputValue(), "海边");
    assert.equal(await photosOnly.getAttribute("aria-pressed"), "true");
    await selection(2, 0);
    assert.ok(await checkbox(first).isChecked());
    assert.ok(await checkbox(second).isChecked());
    record("an interrupted partial album can be retried in place with search, photo filtering and surviving picks preserved");

    await page.goto(albumURL);
    if (await photosOnly.getAttribute("aria-pressed") === "true") await photosOnly.tap();
    await search.fill("");
    await card("笔记").dblclick();
    await card(note).waitFor();
    await parent.tap();
    await card(first).waitFor();
    await selection(2, 0);
    await card("笔记").dblclick();
    await card(note).waitFor();
    await photosOnly.tap();
    await page.getByRole("heading", { name: "此文件夹里没有照片" }).waitFor();
    await page.getByRole("button", { name: "显示全部文件", exact: true }).tap();
    assert.equal(await photosOnly.getAttribute("aria-pressed"), "false");
    await card(note).waitFor();
    record("a folder of documents explains the empty photo filter and can switch straight back to all files");

    const layers = ["笔记", "往年的长目录名称", "春节全家旅行相册", "最后一级子相册"];
    const deep = [dir, ...layers].join("/");
    await fs.mkdir(path.join(data, deep), { recursive: true });
    await page.goto(base + "/?dir=" + encodeURIComponent(deep));
    const up = await parent.boundingBox();
    assert.ok(up && up.x >= 0 && up.x + up.width <= 320 && up.height >= 40);
    await parent.tap();
    assert.equal(new URL(page.url()).searchParams.get("dir"), [dir, ...layers.slice(0, -1)].join("/"));
    await page.getByRole("button", { name: "查看上级目录" }).tap();
    await page.getByRole("menuitem", { name: dir, exact: true }).tap();
    await card(first).waitFor();
    await selection(2, 0);
    record("a deep mobile link always exposes its parent and the collapsed path opens earlier ancestors");

    async function rename(from, to, whilePending) {
      let release, applied;
      if (whilePending) {
        const gate = new Promise(resolve => { release = resolve; });
        let markApplied;
        applied = new Promise(resolve => { markApplied = resolve; });
        await page.route("**/api/rename", async route => {
          const backend = route.fetch();
          markApplied(backend);
          const response = await backend;
          await gate;
          await route.fulfill({ response });
        }, { times: 1 });
      }
      await card(from).getByRole("button", { name: "操作 " + from, exact: true }).tap();
      await page.getByRole("menuitem", { name: "重命名" }).tap();
      await page.locator("#dialog-content input").fill(to);
      const response = page.waitForResponse(r => r.url().endsWith("/api/rename"));
      await page.locator("#dialog-submit").tap();
      try {
        if (whilePending) { await applied; await whilePending(); }
      } finally { release?.(); }
      return (await response).status();
    }
    await search.fill("");
    const renamed = "01海边日落.png";
    // Another uploader creates this name after the current listing was loaded.
    const conflict = "刚上传的照片.png";
    await fs.copyFile(path.join(album, first), path.join(album, conflict));
    assert.equal(await rename(first, conflict), 400);
    await fs.unlink(path.join(album, conflict));
    assert.ok(await checkbox(first).isChecked());
    await checkbox(first).uncheck();
    await checkbox(first).check(); // Make this photo the Shift-selection anchor.
    assert.equal(await rename(first, renamed), 200);
    await card(renamed).waitFor();
    await selection(2, 0);
    assert.ok(await checkbox(renamed).isChecked());
    await card(second).click({ modifiers: ["Shift"] });
    assert.ok(await checkbox(note).isChecked());
    await checkbox(note).uncheck();
    await page.reload();
    await card(renamed).waitFor();
    assert.ok(await checkbox(renamed).isChecked());
    assert.equal(await rename(renamed, first, () => checkbox(renamed).uncheck()), 200);
    await card(first).waitFor();
    assert.equal(await checkbox(first).isChecked(), false);
    assert.ok(await checkbox(second).isChecked());
    record("renaming a pick preserves it across reload, a conflict leaves it intact, and deselecting during rename wins");

    let rootRefresh;
    assert.equal(await rename(second, renamed, async () => {
      await parent.tap();
      await checkbox(dir).check();
      rootRefresh = page.waitForResponse(r => r.url().endsWith("/api/files_stream"));
    }), 200);
    await rootRefresh;
    await selection(1, 0);
    assert.ok(await checkbox(dir).isChecked());
    await page.goBack();
    await card(renamed).waitFor();
    assert.ok(await checkbox(renamed).isChecked());
    await selection(1, 0);
    record("a rename completed in another album updates its original picks and leaves the current album's picks alone");

    const original = "周末外拍", archived = "周末归档", neighbor = original + "备份", day = "第二天", unpicked = "花絮";
    async function visitFolder(relative) {
      const target = relative ? dir + "/" + relative : dir;
      await page.goto(base + "/?dir=" + encodeURIComponent(target));
      await page.waitForFunction(name => document.querySelector("#folder-name")?.textContent === name &&
        !document.querySelector("#files").hasAttribute("aria-busy"), path.basename(target));
    }
    async function addPhoto(relative) {
      await fs.mkdir(path.join(album, relative), { recursive: true });
      await fs.copyFile(path.join(data, "海边.png"), path.join(album, relative, first));
    }
    for (const folder of [original, original + "/" + day, neighbor, archived + "/" + unpicked]) {
      await addPhoto(folder);
      await visitFolder(folder);
      await checkbox(first).check();
    }
    await fs.rename(path.join(album, archived), path.join(album, "往年归档"));
    await addPhoto(original + "/" + unpicked);
    await visitFolder("");
    let activeRefresh;
    assert.equal(await rename(original, archived, async () => {
      // Another client reuses the vacated path while this tab still shows its old album card.
      await addPhoto(original + "/" + day);
      await card(original).press("Enter");
      await card(day).press("Enter");
      await checkbox(first).waitFor();
      await page.waitForFunction(() => !document.querySelector("#files").hasAttribute("aria-busy"));
      assert.equal(await checkbox(first).isChecked(), false, "even a pending rename must not select a replacement");
      activeRefresh = page.waitForResponse(r => r.url().endsWith("/api/files_stream") &&
        r.request().postDataJSON().dir === [dir, original, day].join("/"));
    }), 200);
    assert.equal((await activeRefresh).status(), 200);
    await page.waitForFunction(() => !document.querySelector("#files").hasAttribute("aria-busy"));
    assert.ok(await page.locator("#directory-error").isHidden());
    assert.equal(await checkbox(first).isChecked(), false, "a reused album that is already open must drop the departed album's picks");
    const checked = {};
    for (const folder of [archived, archived + "/" + day, archived + "/" + unpicked, neighbor, original, original + "/" + day]) {
      if (folder === original || folder.startsWith(original + "/")) await addPhoto(folder);
      await visitFolder(folder);
      checked[folder] = await checkbox(first).isChecked();
    }
    assert.deepEqual(checked, {
      [archived]: true, [archived + "/" + day]: true, [archived + "/" + unpicked]: false, [neighbor]: true,
      [original]: false, [original + "/" + day]: false,
    });
    record("renaming an album retains its picks and its subalbum's picks across reloads, without transferring them to a different album reusing the old name");

    const transfer = "转存", stay = "原地保留", dest = "整理箱", numbered = dest + "/" + transfer + "-2";
    for (const folder of [transfer + "/" + day, stay + "/" + day, dest + "/" + transfer + "/" + day]) {
      await addPhoto(folder);
      await visitFolder(folder);
      if (!folder.startsWith(dest + "/")) await checkbox(first).check();
    }
    await fs.mkdir(path.join(album, numbered));
    await visitFolder(dest);
    await checkbox(transfer).check();
    await checkbox(transfer + "-2").check();
    // A different client vacates the name the incoming album will receive.
    await fs.rename(path.join(album, numbered), path.join(album, dest, "往年转存"));
    // A destination shortcut points back to the source album, so only the other move can succeed.
    await fs.symlink("../" + stay, path.join(album, dest, stay), "dir");
    await visitFolder("");
    if (await page.locator("#clear-selection").isVisible()) await page.locator("#clear-selection").tap();
    await checkbox(transfer).check();
    await checkbox(stay).check();
    await page.locator("#selection-actions").getByRole("button", { name: "移动到…" }).tap();
    await page.getByLabel("目标文件夹", { exact: true }).fill("/" + dir + "/" + dest);
    await page.locator("#dialog-submit").tap();
    await page.locator(".toast.error").filter({ hasText: "成功 1 项 · 1 项未完成" }).waitFor();
    await visitFolder(dest);
    assert.equal(await checkbox(transfer + "-2").isChecked(), false, "the incoming album must not inherit the former occupant's checkmark");
    assert.ok(await checkbox(transfer).isChecked(), "another album in the destination keeps its checkmark");
    await addPhoto(transfer + "/" + day); // A different album reuses the vacated path.
    const afterMove = {};
    for (const folder of [transfer, stay, dest + "/" + transfer, numbered]) {
      await visitFolder(folder + "/" + day);
      afterMove[folder] = await checkbox(first).isChecked();
    }
    await visitFolder("");
    const sourceAlbums = { moved: await checkbox(transfer).isChecked(), failed: await checkbox(stay).isChecked() };
    await card(stay).getByRole("button", { name: "操作 " + stay, exact: true }).tap();
    await page.getByRole("menuitem", { name: "删除", exact: true }).tap();
    await page.locator("#dialog-submit").tap();
    await page.locator(".toast").filter({ hasText: "已将 1 项移入回收站" }).waitFor();
    await addPhoto(stay + "/" + day);
    await visitFolder(stay + "/" + day);
    const afterDelete = await checkbox(first).isChecked();
    await visitFolder("");
    const deletedAlbum = await checkbox(stay).isChecked();
    assert.deepEqual({ afterMove, afterDelete, sourceAlbums, deletedAlbum }, {
      afterMove: { [transfer]: false, [stay]: true, [dest + "/" + transfer]: false, [numbered]: true },
      afterDelete: false, sourceAlbums: { moved: false, failed: true }, deletedAlbum: false,
    });
    record("a partial album move carries nested picks to the numbered destination only, and reusing a moved or trashed album name never picks new photos");

    await mobile.clearCookies();
    await page.goto(albumURL);
    await page.getByLabel("用户名", { exact: true }).fill("share-list-only");
    await page.getByLabel("密码", { exact: true }).fill(password);
    const [login] = await Promise.all([
      page.waitForResponse(response => new URL(response.url()).pathname === "/api/login" && response.request().method() === "POST"),
      page.getByRole("button", { name: "登录", exact: true }).click(),
    ]);
    assert.equal(login.status(), 303, "the second account signed in and returned to its album");
    await card(renamed).waitFor();
    assert.equal(await checkbox(renamed).isChecked(), false);
    assert.equal(await page.locator("#selection-toolbar").isVisible(), false);
    record("accounts with the same album paths have separate picks in the same tab");
    await card(renamed).locator(".file-menu-button").tap();
    await page.getByRole("menu").waitFor();
    assert.equal(await page.getByRole("menuitem", { name: /^(预览|在新窗口打开)$/ }).count(), 0);
    await page.keyboard.press("Escape");
    await card(renamed).locator(".file-preview").tap();
    await page.getByText("当前账户不能预览此文件", { exact: true }).waitFor();
    assert.ok(await page.locator("#viewer").isHidden());
    record("list-only accounts get a clear explanation and no unusable photo actions");
  } finally {
    await mobile.close();
  }
};
