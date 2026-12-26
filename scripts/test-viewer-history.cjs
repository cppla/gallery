const assert = require("node:assert/strict");
const fs = require("node:fs/promises");
const path = require("node:path");

async function testDirectoryReturn(page, base, data, record) {
  const dir = "整理相册";
  const album = path.join(data, dir);
  await fs.mkdir(album);
  const unsortedChild = "随拍精选";
  await fs.mkdir(path.join(album, unsortedChild));
  await Promise.all(Array.from({ length: 12 }, (_, i) =>
    fs.copyFile(path.join(data, "海边.png"), path.join(album, "随拍" + i + ".png"))));
  const folders = Array.from({ length: 20 }, (_, i) => "旅行地点" + String(i).padStart(2, "0"));
  const files = Array.from({ length: 205 }, (_, i) => "旅行照片" + String(i).padStart(3, "0") + ".txt");
  await Promise.all(folders.map(name => fs.mkdir(path.join(album, name))));
  await Promise.all([...files, "说明.txt"].map(name => fs.writeFile(path.join(album, name), name)));
  const card = name => page.getByRole("article", { name, exact: true });
  const search = page.locator("#search");
  const list = page.locator("#files.virtual-files");
  const folderReady = name => page.waitForFunction(name =>
    document.querySelector("#folder-name").textContent === name &&
    !document.querySelector("#files").hasAttribute("aria-busy"), name);
  await page.goto(base + "/?dir=" + encodeURIComponent(dir));
  await folderReady(dir);
  const sidebarToggle = page.locator("#sidebar-toggle");
  await page.keyboard.press("Tab");
  assert.ok(await page.locator("#main").evaluate(main => main.contains(document.activeElement)));
  await sidebarToggle.press("Enter");
  await page.waitForFunction(() => document.querySelector("#sidebar").contains(document.activeElement));
  const tree = page.locator("#directory-tree");
  const collapse = tree.getByRole("button", { name: "收起 " + dir, exact: true });
  const expand = tree.getByRole("button", { name: "展开 " + dir, exact: true });
  await collapse.press("Space");
  assert.ok(await expand.evaluate(button => button === document.activeElement && button.getAttribute("aria-expanded") === "false"));
  const arrow = await expand.boundingBox();
  assert.ok(arrow.width >= 44 && arrow.height >= 44);
  await expand.tap({ position: { x: 35, y: 20 } });
  assert.equal(await collapse.getAttribute("aria-expanded"), "true");
  assert.ok(await page.locator("#sidebar-overlay").isVisible());
  assert.ok(await tree.getByText(unsortedChild, {exact:true}).isVisible());
  record("a phone can tap beside a directory arrow to expand its children without entering the album, and keyboard expansion retains focus");
  await page.keyboard.press("PageDown");
  await page.waitForFunction(() => document.querySelector("#directory-tree").scrollTop > 0);
  await page.locator("#sidebar-overlay").press("PageDown");
  await page.evaluate(() => new Promise(resolve => requestAnimationFrame(() => requestAnimationFrame(resolve))));
  assert.equal(await page.evaluate(() => scrollY), 0);
  await page.keyboard.press("Escape");
  await page.locator("#sidebar-overlay").waitFor({ state: "hidden" });
  assert.ok(await sidebarToggle.evaluate(button => document.activeElement === button && button.getAttribute("aria-expanded") === "false"));
  record("mobile directory navigation keeps keyboard focus on visible controls and scrolls the tree independently of the album");
  const portrait = page.viewportSize();
  await page.setViewportSize({ width: 844, height: 390 });
  await collapse.scrollIntoViewIfNeeded();
  const landscapeArrow = await collapse.boundingBox();
  assert.ok(landscapeArrow.width >= 44 && landscapeArrow.height >= 44);
  await collapse.tap({ position: { x: 35, y: 20 } });
  await expand.waitFor();
  assert.equal(await page.locator("#folder-name").innerText(), dir);
  await page.setViewportSize(portrait);
  await search.fill("旅行");
  await search.blur();
  await list.waitFor();
  await page.evaluate(() => window.scrollTo(0, 1300));
  const child = folders[15];
  await card(child).scrollIntoViewIfNeeded();
  const top = await page.evaluate(() => window.scrollY);
  assert.ok(top > 500);
  await page.reload();
  await folderReady(dir);
  assert.equal(await search.inputValue(), "旅行");
  assert.ok(Math.abs(await page.evaluate(() => window.scrollY) - top) <= 1);
  assert.equal(await card("说明.txt").count(), 0);
  record("reloading a filtered album restores the search and the position in a long photo list");
  await card(child).tap();
  await folderReady(child);
  assert.equal(await search.inputValue(), "");
  await search.fill("子相册独立搜索");
  await search.blur();
  await page.goBack();
  await folderReady(dir);
  assert.equal(await search.inputValue(), "旅行");
  assert.ok(Math.abs(await page.evaluate(() => window.scrollY) - top) <= 1);
  await card(child).waitFor();
  await page.goForward();
  await folderReady(child);
  assert.equal(await search.inputValue(), "子相册独立搜索");
  await page.getByRole("button", { name: "上一级", exact: true }).tap();
  await folderReady(dir);
  assert.equal(await search.inputValue(), "旅行");
  assert.ok(Math.abs(await page.evaluate(() => window.scrollY) - top) <= 1);
  record("mobile Back, Forward and breadcrumbs restore each album's filter and virtualized scroll position");

  // A scroll event for bringing the trigger into view may arrive after its click.
  await page.evaluate(() => {
    const button = document.getElementById("more-button");
    button.scrollIntoView({ block: "center", behavior: "instant" });
    button.click();
    return new Promise(resolve => requestAnimationFrame(() => requestAnimationFrame(resolve)));
  });
  assert.equal(await page.getByRole("menuitem", { name: "刷新当前目录" }).isVisible(), true);
  await page.evaluate(y => window.scrollTo(0, y), top);
  await page.locator("#context-menu").waitFor({ state: "hidden" });
  record("the menu survives a pending scroll event and dismisses on a new scroll");

  const viewport = page.viewportSize();
  await page.evaluate(() => {
    window.scrollTo(0, 0);
    // Open at the new dimensions before the application's queued resize handler runs.
    window.addEventListener("resize", () => document.getElementById("layout-button").click(),
      { once: true, capture: true });
  });
  await page.setViewportSize({ ...viewport, width: viewport.width + 8 });
  await page.getByRole("menuitem", { name: "网格", exact: true }).waitFor();
  await page.setViewportSize(viewport);
  await page.locator("#context-menu").waitFor({ state: "hidden" });
  record("a layout menu opened at the new viewport size stays open until the size changes again");

  await search.fill("旅行照片");
  await search.blur();
  await page.evaluate(() => window.scrollTo(0, 1400));
  async function organize(action, name, submit) {
    await card(name).scrollIntoViewIfNeeded();
    const top = await page.evaluate(() => window.scrollY);
    assert.ok(top > 500);
    await card(name).getByRole("button", { name: "操作 " + name, exact: true }).tap();
    await page.getByRole("menuitem", { name: action, exact: true }).tap();
    if (submit) await page.locator("#dialog-content input").fill(submit);
    await Promise.all([
      page.waitForResponse(r => r.url().endsWith("/api/files_stream") && r.status() === 200),
      page.locator("#dialog-submit").tap(),
    ]);
    await folderReady(dir);
    assert.equal(await search.inputValue(), "旅行照片");
    assert.ok(Math.abs(await page.evaluate(() => window.scrollY) - top) <= 1, action + " preserves scroll");
  }
  const changedName = files[16].replace(".txt", "-改名.txt");
  await organize("重命名", files[16], changedName);
  await organize("移动到…", changedName, dir + "/" + child);
  await organize("删除", files[17]);
  assert.equal(await fs.readFile(path.join(album, child, changedName), "utf8"), files[16]);
  assert.ok(!(await fs.readdir(album)).includes(files[17]));
  assert.equal(await page.locator("#selection-toolbar").isHidden(), true);
  record("renaming, moving and deleting from the middle of a filtered album preserves the working position");

  await search.fill("随拍");
  await page.locator("#sort").selectOption("random");
  const photoOrder = () => page.locator("#files .file-card:not(.is-folder) .file-name").allTextContents();
  const beforeShuffle = await photoOrder();
  await page.getByRole("button", { name: "重新打乱", exact: true }).tap();
  const originalOrder = await photoOrder();
  assert.equal(originalOrder.length, 12);
  assert.notDeepEqual(originalOrder, beforeShuffle);
  await card(unsortedChild).tap();
  await folderReady(unsortedChild);
  await page.goBack();
  await folderReady(dir);
  assert.deepEqual(await photoOrder(), originalOrder);
  await card(unsortedChild).tap();
  await folderReady(unsortedChild);
  await page.getByRole("button", { name: "上一级", exact: true }).tap();
  await folderReady(dir);
  assert.deepEqual(await photoOrder(), originalOrder);
  const added = "随拍新增.png";
  await fs.copyFile(path.join(data, "海边.png"), path.join(album, added));
  await page.reload();
  await folderReady(dir);
  const updatedOrder = await photoOrder();
  assert.ok(updatedOrder.includes(added));
  assert.deepEqual(updatedOrder.filter(name => name !== added), originalOrder);
  record("a shuffled album keeps its photo order on Back, breadcrumb return and reload, including when new photos arrive");

  const previousVisit = await page.evaluate(() => history.state.visit);
  await card(unsortedChild).tap();
  await folderReady(unsortedChild);
  await page.getByRole("button", { name: "上一级", exact: true }).tap();
  await folderReady(dir);
  const laterVisit = await page.evaluate(() => history.state.visit);
  await search.fill("说明");
  // Choosing an earlier item in the browser's Back menu can skip straight to the same URL.
  await page.evaluate(() => history.go(-2));
  await page.waitForFunction(id => history.state.visit === id, previousVisit);
  await folderReady(dir);
  assert.equal(await search.inputValue(), "随拍");
  assert.deepEqual(await photoOrder(), updatedOrder);
  await page.evaluate(() => history.go(2));
  await page.waitForFunction(id => history.state.visit === id, laterVisit);
  await folderReady(dir);
  assert.equal(await search.inputValue(), "说明");
  record("the browser's history menu restores distinct filtered visits to the same album in both directions");

  await search.fill("旅行照片");
  await search.blur();
  await page.evaluate(() => window.scrollTo(0, 1200));
  await page.goBack();
  await folderReady(unsortedChild);
  await page.goBack();
  await folderReady(dir);
  assert.equal(await search.inputValue(), "随拍");
  assert.deepEqual(await photoOrder(), updatedOrder);
  await page.goForward();
  await folderReady(unsortedChild);
  await page.goForward();
  await folderReady(dir);
  assert.equal(await search.inputValue(), "旅行照片");
  assert.ok(Math.abs(await page.evaluate(() => scrollY) - 1200) <= 1);
  record("stepping through a child album keeps each parent visit's own filter, shuffle and scroll position");

  const trashSearch = page.locator("#trash-search");
  const openTrash = async query => {
    await sidebarToggle.tap();
    await page.locator("#trash-button").tap();
    await trashSearch.fill(query);
    return page.evaluate(() => history.state.trashVisit);
  };
  const firstTrash = await openTrash("第一次搜索");
  await page.locator("#breadcrumbs button").tap();
  await folderReady("全部文件");
  const secondTrash = await openTrash(files[17]);
  const recycled = card(files[17]).getByRole("checkbox");
  await recycled.check();
  for (const [steps, visit, query] of [[-2, firstTrash, "第一次搜索"], [2, secondTrash, files[17]]]) {
    await page.evaluate(n => history.go(n), steps);
    await page.waitForFunction(id => history.state?.trashVisit === id, visit);
    await page.locator("#trash-search:enabled").waitFor();
    assert.equal(await trashSearch.inputValue(), query);
    assert.ok(await page.locator("#trash-selection-toolbar").isHidden());
  }
  assert.ok(!await recycled.isChecked());
  record("jumping directly between recycle bin visits restores each search without carrying a destructive selection");
}

module.exports = async function testViewerHistory({ browser, context, base, data, record }) {
  const dir = "旅行照片/历史记录";
  const album = path.join(data, dir);
  await fs.mkdir(album);
  await fs.mkdir(path.join(album, "入选"));
  await fs.mkdir(path.join(album, "旧相册", "入选"), { recursive: true });
  for (let i = 0; i < 30; i++) {
    await fs.writeFile(path.join(album, `照片${String(i).padStart(2, "0")}.txt`), "original");
  }
  for (const name of ["照片97.png", "照片98.png", "照片99.png"]) {
    await fs.copyFile(path.join(data, "海边.png"), path.join(album, name));
  }
  const mobile = await browser.newContext({
    storageState: await context.storageState(),
    viewport: { width: 390, height: 844 },
    isMobile: true,
    hasTouch: true,
  });
  try {
    const page = await mobile.newPage();
    const card = (name) => page.getByRole("article", { name, exact: true });
    const viewer = page.locator("#viewer");
    const search = page.locator("#search");
    const title = (name) => page.waitForFunction(
      name => document.querySelector("#viewer[open] #viewer-title")?.textContent === name, name,
    );
    await page.goto(base);
    await card("旅行照片").tap();
    await card("历史记录").tap();
    await card("照片00.txt").waitFor();
    await search.fill("照片");
    await search.blur();
    await page.evaluate(() => window.scrollTo(0, document.documentElement.scrollHeight));
    await card("照片98.png").scrollIntoViewIfNeeded();
    const before = await page.evaluate(() => scrollY);
    assert.ok(before > 100, "album scrolled beyond the first screen");
    await card("照片98.png").tap();
    await page.locator("#viewer-next").tap();
    await title("照片99.png");
    await page.locator("#viewer-slideshow").tap();
    await page.goBack();
    await viewer.waitFor({ state: "hidden" });
    assert.equal(new URL(page.url()).searchParams.get("dir"), dir);
    assert.equal(await search.inputValue(), "照片");
    assert.ok(Math.abs(await page.evaluate(() => scrollY) - before) <= 1, "Back preserves the album scroll position");
    await page.goForward();
    await title("照片99.png");
    assert.equal(await page.locator("#viewer-slideshow").getAttribute("data-icon"), "play");
    await page.reload();
    await title("照片99.png");
    await page.locator("#viewer-close").tap();
    await viewer.waitFor({ state: "hidden" });
    assert.equal(await search.inputValue(), "照片");
    assert.ok(Math.abs(await page.evaluate(() => scrollY) - before) <= 1, "reloading a preview restores its album position");
    await page.goBack();
    await card("历史记录").waitFor();
    assert.equal(new URL(page.url()).searchParams.get("dir"), "旅行照片");
    record("mobile Back closes a flipped photo at the same album position, Forward and reload restore it, and closing leaves one Back to the parent");

    await page.goto(base + "/?dir=" + encodeURIComponent(dir));
    await card("照片00.txt").tap();
    const editor = page.locator(".text-editor");
    await editor.fill("unsaved draft");
    await page.goBack();
    await page.locator("#dialog-cancel").tap();
    assert.equal(await editor.inputValue(), "unsaved draft");
    await page.goBack();
    await page.locator("#dialog-submit").tap();
    await viewer.waitFor({ state: "hidden" });
    assert.equal(new URL(page.url()).searchParams.get("dir"), dir);
    assert.equal(await fs.readFile(path.join(album, "照片00.txt"), "utf8"), "original");
    record("Back from a direct album link lets an editor keep the draft or discard it and return to the album");

    const checkbox = (name) => card(name).getByRole("checkbox");
    const pick = viewer.getByRole("button", { name: "选择照片", pressed: false, exact: true });
    const unpick = viewer.getByRole("button", { name: "取消选择照片", pressed: true, exact: true });
    await checkbox("照片97.png").check();
    await card("照片97.png").locator(".file-preview").tap();
    await unpick.waitFor();
    await page.locator("#viewer-next").tap();
    await title("照片98.png");
    await pick.tap();
    await page.locator("#viewer-next").tap();
    await title("照片99.png");
    await pick.tap();
    await page.locator("#viewer-prev").tap();
    await title("照片98.png");
    await unpick.tap();
    await pick.waitFor();
    await page.goBack();
    await viewer.waitFor({ state: "hidden" });
    assert.equal(await checkbox("照片97.png").isChecked(), true);
    assert.equal(await checkbox("照片98.png").isChecked(), false);
    assert.equal(await checkbox("照片99.png").isChecked(), true);
    assert.equal(await page.locator("#selection-count").innerText(), "已选 2 项");
    await page.locator("#selection-actions").getByRole("button", { name: "移动到…" }).tap();
    const dest = page.getByLabel("目标文件夹", { exact: true });
    const choices = page.locator(".directory-picker");
    await dest.fill("没有匹配的名字");
    assert.equal(await choices.getByRole("button").count(), 0);
    assert.ok(await page.locator("#dialog-submit").isDisabled());
    await dest.fill("入选");
    assert.equal(await choices.getByRole("button").count(), 2);
    assert.ok(await page.locator("#dialog-submit").isDisabled());
    await dest.fill("历史记录/入");
    assert.equal(await choices.getByRole("button").count(), 1);
    let holdListing;
    const afterMove = new Promise(resolve => { holdListing = resolve; });
    await page.route(base + "/api/files_stream", holdListing, { times: 1 });
    await Promise.all([
      page.waitForResponse(r => r.url().endsWith("/api/move") && r.status() === 200),
      choices.getByRole("button", { name: dir + "/入选", exact: true }).tap(),
    ]);
    assert.deepEqual((await fs.readdir(path.join(album, "入选"))).sort(), ["照片97.png", "照片99.png"]);
    assert.ok((await fs.stat(path.join(album, "照片98.png"))).isFile());
    record("mobile photo preview keeps list picks, toggles each photo while browsing and moves only the final selection");
    record("destination search matches album names and partial paths, distinguishes duplicate names and moves on one tap");
    const deep = dir + "/旧相册/往年/冬季/初雪";
    await fs.mkdir(path.join(data, deep), { recursive: true });
    const listing = await afterMove;
    const remainingMenu = card("照片98.png").getByRole("button", { name: "操作 照片98.png" });
    try {
      await remainingMenu.tap();
      await page.getByRole("menuitem", { name: "复制到…" }).waitFor();
    } finally { await listing.continue(); }
    await card("照片97.png").waitFor({ state: "detached" });
    await page.evaluate(() => new Promise(resolve => requestAnimationFrame(() => requestAnimationFrame(resolve))));
    assert.equal(await remainingMenu.getAttribute("aria-expanded"), "true");
    await page.getByRole("menuitem", { name: "复制到…" }).tap();
    await dest.fill(deep);
    await choices.getByText("将使用输入的完整路径").waitFor();
    await Promise.all([
      page.waitForResponse(r => r.url().endsWith("/api/copy") && r.status() === 200),
      dest.press("Enter"),
    ]);
    assert.deepEqual(await fs.readdir(path.join(data, deep)), ["照片98.png"]);
    record("a menu opened on a remaining photo stays usable when the preceding move finishes refreshing the album");
    record("a typed destination beyond the sidebar tree depth accepts the full path");
    await testDirectoryReturn(page, base, data, record);

    const prefix = "Alpine_Expedition_Photo_Archive_2026_Summer_Trip_Mont_Blanc_";
    const originals = prefix + "Originals", favorites = prefix + "Favorites";
    const nested = [originals, favorites, "入选"].join("/");
    await fs.mkdir(path.join(data, nested), { recursive: true });
    await page.setViewportSize({ width: 320, height: 700 });
    await page.goto(base + "/?dir=" + encodeURIComponent(nested));
    await page.getByRole("button", { name: "查看上级目录" }).tap();
    const menu = page.getByRole("menu");
    for (const name of [originals, favorites]) {
      assert.ok(await menu.getByRole("menuitem", { name, exact: true }).evaluate(item => {
        const text = document.createRange();
        text.selectNodeContents(item);
        const bounds = text.getBoundingClientRect();
        return bounds.left >= 0 && bounds.right <= visualViewport.width &&
          item.parentElement.scrollWidth <= item.parentElement.clientWidth;
      }), "show the entire album name without horizontal scrolling");
    }
    assert.ok(await menu.getByRole("menuitem", { name: "文件空间" }).evaluate(item => item.offsetHeight >= 44));
    await menu.getByRole("menuitem", { name: originals, exact: true }).tap();
    await page.getByRole("heading", { name: originals, exact: true }).waitFor();
    await page.goBack();
    await page.getByRole("heading", { name: "入选", exact: true }).waitFor();
    record("320px touch navigation wraps long ancestor names and opens the chosen album without losing the return path");

    const breadcrumbs = page.locator("#breadcrumbs");
    await page.setViewportSize({ width: 2048, height: 900 });
    await breadcrumbs.getByRole("button", { name: favorites, exact: true }).waitFor();
    await page.setViewportSize({ width: 900, height: 900 });
    await breadcrumbs.getByRole("button", { name: "查看上级目录" }).click();
    await menu.getByRole("menuitem", { name: originals, exact: true }).waitFor();
    await page.keyboard.press("Escape");
    assert.ok(await breadcrumbs.evaluate(nav => nav.scrollWidth === nav.clientWidth &&
      nav.querySelector("[aria-current=page]").getBoundingClientRect().right <= nav.getBoundingClientRect().right));
    await breadcrumbs.getByRole("button", { name: "上一级", exact: true }).click();
    await page.getByRole("heading", { name: favorites, exact: true }).waitFor();
    record("long album paths switch to reachable parent navigation when a desktop window narrows");

    const disappearing = "刷新中的相册", oldPath = path.join(data, disappearing);
    await fs.mkdir(oldPath);
    await fs.copyFile(path.join(data, "海边.png"), path.join(oldPath, "照片.png"));
    await fs.mkdir(path.join(oldPath, "子相册"));
    await fs.copyFile(path.join(oldPath, "照片.png"), path.join(oldPath, "子相册", "照片.png"));
    await page.goto(base + "/?dir=" + encodeURIComponent(disappearing));
    const photo = card("照片.png"), selected = photo.getByRole("checkbox");
    await page.locator("#layout-button").click();
    await page.getByRole("menuitem", { name: "网格", exact: true }).click();
    await photo.locator("img[data-ready=true]").waitFor();
    await selected.check();
    await search.fill("照片");
    await page.locator("#search-subalbums").check();
    const subalbumPhoto = page.locator("#subalbum-list .subalbum-result");
    await subalbumPhoto.waitFor();
    const listingURL = base + "/api/files_stream";
    const retry = page.locator("#retry-directory");
    await page.route(listingURL, route => route.fulfill({ status: 503, body: "temporary outage" }), { times: 1 });
    await page.locator("#more-button").click();
    await page.getByRole("menuitem", { name: "刷新当前目录", exact: true }).click();
    await retry.waitFor();
    assert.ok(await selected.isChecked());
    assert.ok(await photo.locator("img[data-ready=true]").isVisible());
    let release;
    const gate = new Promise(resolve => { release = resolve; });
    await page.route(listingURL, async route => { await gate; await route.continue(); }, { times: 1 });
    await retry.click();
    const missing = page.waitForResponse(r => r.url() === listingURL && r.status() === 404);
    try {
      await subalbumPhoto.waitFor();
      await photo.click();
      await page.waitForFunction(() => document.querySelector("#viewer-stage img:not(.watermark)")?.naturalWidth > 1);
      await fs.rename(oldPath, oldPath + "-moved");
    } finally { release(); }
    await missing;
    await photo.waitFor({ state: "detached" });
    await viewer.waitFor({ state: "hidden" });
    assert.equal(await subalbumPhoto.count(), 0);
    assert.ok(await page.locator("#selection-toolbar").isHidden());
    assert.match(await page.locator("#folder-summary").innerText(), /0 个文件夹 · 0 个文件/);
    await fs.rename(oldPath + "-moved", oldPath);
    await retry.click();
    await photo.locator("img[data-ready=true]").waitFor();
    assert.equal(await selected.isChecked(), false);
    record("refresh keeps a selection through an outage, clears thumbnails, the open photo and subalbum matches when the album disappears, and retries with fresh cards");
  } finally {
    await mobile.close();
  }
};
