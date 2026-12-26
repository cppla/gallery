const assert = require("node:assert/strict");
const fs = require("node:fs/promises");
const path = require("node:path");

module.exports = async function testAlbumSession({ browser, base, data, password, record }) {
  const dir = "双标签相册";
  for (const [root, name] of [[data, "旧账户.png"], [path.join(data, "旅行照片"), "当前账户.png"]]) {
    await fs.mkdir(path.join(root, dir));
    await fs.copyFile(path.join(data, "海边.png"), path.join(root, dir, name));
  }
  await fs.writeFile(path.join(data, dir, "草稿.txt"), "original");
  const same = "同名相册";
  for (const root of [data, path.join(data, "旅行照片")]) {
    await fs.mkdir(path.join(root, same));
    await fs.writeFile(path.join(root, same, "同名.txt"), root === data ? "original" : "another account");
    await fs.copyFile(path.join(data, "海边.png"), path.join(root, same, "照片.png"));
  }
  // Give this test its own real session so logging out in the second tab
  // doesn't change the session used by the surrounding test suite.
  const context = await browser.newContext();
  try {
    const album = await context.newPage(), loginTab = await context.newPage();
    const login = async (page, name) => {
      await page.getByLabel("用户名", { exact: true }).fill(name);
      await page.getByLabel("密码", { exact: true }).fill(password);
      await page.getByRole("button", { name: "登录", exact: true }).click();
      await page.locator("#gallery-app").waitFor();
    };
    const logout = async () => {
      await loginTab.locator("#session-link").click();
      await loginTab.getByLabel("用户名", { exact: true }).waitFor();
    };
    const oldAlbumIsEmpty = async () => {
      assert.equal(await album.locator("#files article").count(), 0);
      assert.equal(await album.locator("#directory-tree").getByRole("button", { name: dir, exact: true }).count(), 0);
    };
    const ready = name => album.getByRole("article", { name, exact: true }).locator("img[data-ready=true]").waitFor();
    await album.goto(base + "/?dir=" + encodeURIComponent(dir));
    await login(album, "browser-test");
    await ready("旧账户.png");
    await loginTab.goto(base + "/?dir=" + encodeURIComponent("已删除的相册"));
    const missingFolder = loginTab.getByText("请求的目录不存在，已返回文件空间", { exact: true });
    await missingFolder.waitFor();
    assert.equal(loginTab.url(), base + "/?dir=");
    await loginTab.reload();
    await loginTab.getByRole("article", { name: dir, exact: true }).waitFor();
    assert.equal(await loginTab.evaluate(() => globalThis.__GALLERY__.query_path_invalid), false);
    assert.equal(await missingFolder.count(), 0);
    record("a missing folder link falls back to the root URL without repeating its warning on reload");
    const recycle = await context.newPage();
    const removed = "重新登录后恢复.txt";
    await fs.writeFile(path.join(data, removed), "restore once");
    const token = await album.evaluate(() => globalThis.__GALLERY__.session_token);
    const deleted = await context.request.post(base + "/api/delete", {
      headers: { "X-Gallery-CSRF": token }, data: { items: [{ path: removed, is_dir: false }] },
    });
    assert.equal(deleted.status(), 200);
    await recycle.goto(base + "/?trash=1");
    const row = recycle.getByRole("article", { name: removed, exact: true });
    await row.waitFor();
    let captured;
    const pending = new Promise(resolve => { captured = resolve; });
    await album.route(base + "/api/files_stream", captured, { times: 1 });
    await album.locator("#more-button").click();
    await album.getByRole("menuitem", { name: "刷新当前目录", exact: true }).click();
    const listing = await pending;
    const editor = album.locator(".text-editor");
    await album.getByRole("article", { name: "草稿.txt", exact: true }).click();
    await editor.fill("unsaved draft");
    await logout();
    const rejected = await listing.fetch();
    assert.equal(rejected.status(), 401);
    await listing.fulfill({ response: rejected });
    await album.waitForFunction(() => document.querySelector(".text-editor")?.readOnly);
    assert.equal(await editor.inputValue(), "unsaved draft");
    await oldAlbumIsEmpty();
    await album.locator("#viewer-close").click();
    await album.locator("#dialog-submit").click();
    await login(loginTab, "browser-test");
    const refreshed = recycle.waitForResponse(base + "/api/trash_list");
    await recycle.locator("#trash-refresh").click();
    assert.equal((await refreshed).status(), 200);
    const restored = recycle.waitForResponse(base + "/api/trash_restore");
    await row.getByRole("button", { name: "恢复", exact: true }).click();
    assert.equal((await restored).status(), 200);
    await row.waitFor({ state: "detached" });
    assert.equal(await fs.readFile(path.join(data, removed), "utf8"), "restore once");
    await recycle.close();
    record("refreshing the recycle bin after a same-account sign-in renews the old tab before its first restore");
    await album.locator("#retry-directory").click();
    await ready("旧账户.png");
    assert.ok(await album.evaluate(async () => {
      const session = await (await fetch("/api/session?probe=1")).json();
      return !!session.csrf_token && session.csrf_token === globalThis.__GALLERY__.session_token;
    }), "retry must renew the document's write credentials after the same account signs in again");

    const mobile = await context.newPage();
    await mobile.setViewportSize({ width: 390, height: 844 });
    await mobile.goto(base + "/?dir=" + encodeURIComponent(dir));
    const card = name => mobile.getByRole("article", { name, exact: true });
    const ascend = async () => {
      await mobile.locator("#breadcrumbs .breadcrumb-up").click();
      await card(dir).waitFor();
    };
    const revisit = async () => {
      const [response] = await Promise.all([
        mobile.waitForResponse(r => r.url() === base + "/api/files_stream" && r.request().postDataJSON().dir === dir),
        card(dir).click(),
      ]);
      return response;
    };
    await card("草稿.txt").waitFor();
    await ascend();
    const unchanged = await revisit();
    if (unchanged.request().postDataJSON().known_version)
      assert.equal(unchanged.status(), 204, "unchanged albums reuse the listing without transferring the entries");
    await card("草稿.txt").waitFor();
    await ascend();
    await fs.rename(path.join(data, dir, "草稿.txt"), path.join(data, dir, "新名称.txt"));
    assert.equal((await revisit()).status(), 200);
    await card("新名称.txt").waitFor();
    assert.equal(await card("草稿.txt").count(), 0);
    await ascend();
    record("a phone reuses unchanged albums and picks up files renamed outside the tab on the next visit");

    const reader = await context.newPage(), grid = await context.newPage();
    for (const page of [reader, grid]) {
      await page.goto(base + "/?dir=" + encodeURIComponent(same));
      await page.locator("#files img[data-ready=true]").waitFor();
    }
    const layout = async (page, label) => {
      await page.locator("#layout-button").click();
      await page.getByRole("menuitem", { name: label, exact: true }).click();
    };
    // Keep the cached-album check independent of late folder cover reads.
    // A rejected thumbnail would otherwise clear its cards before the tap.
    await layout(mobile, "列表");
    await layout(grid, "列表");
    await logout();
    await login(loginTab, "share-family");
    const textRead = reader.waitForResponse(base + "/api/load_text_file");
    await reader.getByRole("article", { name: "同名.txt", exact: true }).click();
    assert.equal((await textRead).status(), 409);
    const thumbnailRead = grid.waitForResponse(r => new URL(r.url()).pathname === "/api/file" && r.status() === 409);
    await layout(grid, "网格");
    await thumbnailRead;
    for (const page of [reader, grid]) {
      await page.locator("#directory-error").waitFor();
      assert.equal(await page.locator("#files article, .text-editor").count(), 0);
      await page.close();
    }
    record("a stale tab cannot display another account's same-path text or thumbnail after a switch");
    assert.equal((await revisit()).status(), 409);
    await mobile.locator("#directory-error").waitFor();
    assert.equal(await mobile.locator("#files article").count(), 0);
    await mobile.close();
    record("returning to a cached album after a different account signs in discards the old listing");
    const conflict = album.waitForResponse(r => r.status() === 409 && ["/api/files_stream", "/api/dirs"].includes(new URL(r.url()).pathname));
    await album.locator("#more-button").click();
    await album.getByRole("menuitem", { name: "刷新当前目录", exact: true }).click();
    await conflict;
    await album.locator("#directory-error").waitFor();
    await oldAlbumIsEmpty();
    await album.locator("#retry-directory").click();
    await ready("当前账户.png");
    assert.equal(await album.locator("#files article").count(), 1);
    await album.locator(".sidebar-bottom").getByText("share-family", { exact: true }).waitFor();
    assert.ok(await album.locator("#storage-button").isHidden(), "the new account has no deployment administrator panel");
    const legacy = await context.request.post(base + "/api/files", { data: { dir } });
    assert.equal(legacy.status(), 200, "clients can continue reading the current library without a scope header");
    record("expired and switched sessions discard old album cards and folder trees; retry opens the current account with its own library, permissions and credentials");
  } finally {
    await context.close();
  }
};
