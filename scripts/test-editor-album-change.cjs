const assert = require("node:assert/strict");
const fs = require("node:fs/promises");
const path = require("node:path");

async function testDraftAfterChange({ browser, context, base, data, record }, action, album = false) {
  const parent = "编辑器位置变更-" + (album ? "相册" : "文件") + "-" + action;
  const name = "笔记.txt", source = album ? "原相册" : name, renamed = album ? "归档相册" : "归档笔记.txt";
  const original = "original note", replacement = "new album note", draft = "unsaved original draft";
  const oldPath = path.join(data, parent, source, album ? name : "");
  let movedPath = path.join(data, parent, renamed, album ? name : "");
  await fs.mkdir(path.dirname(oldPath), { recursive: true });
  await fs.writeFile(oldPath, original);
  const { cookies } = await context.storageState();
  const client = await browser.newContext({ storageState: { cookies, origins: [] } });
  try {
    const page = await client.newPage();
    page.setDefaultTimeout(10000);
    await page.goto(base + "/?dir=" + encodeURIComponent(parent));
    const card = value => page.getByRole("article", { name: value, exact: true });
    const editor = page.locator(".text-editor");
    const writes = [];
    page.on("request", request => {
      if (new URL(request.url()).pathname === "/api/text_edit") writes.push(request.response());
    });
    let capture;
    const intercepted = new Promise(resolve => { capture = resolve; });
    await page.route("**/api/" + action, capture, { times: 1 });
    await card(source).getByRole("button", { name: "操作 " + source, exact: true }).click();
    await page.getByRole("menuitem", { name: action === "rename" ? "重命名" : "删除", exact: true }).click();
    if (action === "rename") await page.locator("#dialog-content input").fill(renamed);
    await page.locator("#dialog-submit").click();
    const operation = await intercepted;
    await card(source).click();
    if (album) await card(name).click();
    await editor.waitFor();
    assert.equal(await editor.inputValue(), original);
    await editor.fill(draft);

    const response = await operation.fetch();
    assert.equal(response.status(), 200);
    const headers = await page.evaluate(() => ({
      "X-Gallery-CSRF": globalThis.__GALLERY__.session_token, "X-Gallery-Scope": globalThis.__GALLERY__.upload_scope,
    }));
    const post = async (action, body) => {
      const reply = await context.request.post(base + "/api/" + action, { data: body, headers });
      assert.equal(reply.status(), 200);
      return reply.json();
    };
    const dir = album ? parent + "/" + source : parent;
    if (album) await post("new_folder", { items: [{ path: parent, is_dir: true }], name: source });
    await post("new_file", { items: [{ path: dir, is_dir: true }], name });
    await post("text_edit", { items: [{ path: dir + "/" + name, is_dir: false }], text: replacement });
    if (action === "delete") {
      const trash = await post("trash_list", {});
      const entry = trash.items.find(item => item.path === dir + "/" + name);
      assert.ok(entry);
      const restored = await post("trash_restore", { id: entry.id, conflict: "keep_both" });
      movedPath = path.join(data, restored.path);
      assert.notEqual(movedPath, oldPath);
    }

    const trySave = async () => {
      await editor.press("Control+s");
      // Let the key event's promise jobs and any resulting request reach the browser.
      await page.evaluate(() => new Promise(resolve => requestAnimationFrame(resolve)));
      for (const pending of writes) await (await pending)?.finished();
      assert.equal(await fs.readFile(oldPath, "utf8"), replacement);
      assert.equal(await fs.readFile(movedPath, "utf8"), original);
    };
    await trySave(); // The operation has committed but this tab has not received its response.
    await operation.fulfill({ response });
    const status = page.locator("#viewer-status");
    await status.filter({ hasText: album ? "相册位置已变更" : "文件位置已变更" }).waitFor();
    assert.match(await status.innerText(), /复制草稿/);
    assert.ok(await page.getByRole("button", { name: "保存文本", exact: true }).isDisabled());
    await trySave();
    assert.equal(await editor.inputValue(), draft);
    await editor.press("ControlOrMeta+a");
    assert.equal(await editor.evaluate(node => node.value.slice(node.selectionStart, node.selectionEnd)), draft);
    await page.locator("#viewer-close").click();
    await page.getByRole("heading", { name: "放弃未保存的修改", exact: true }).waitFor();
    await page.locator("#dialog-cancel").click();
    assert.equal(await editor.inputValue(), draft);
    await page.locator("#viewer-close").click();
    await page.locator("#dialog-submit").click();
    await page.locator("#viewer").waitFor({ state: "hidden" });
    assert.equal(await fs.readFile(oldPath, "utf8"), replacement);
    assert.equal(await fs.readFile(movedPath, "utf8"), original);
    record("a draft opened during a " + (album ? "folder" : "file") + " " + action + " remains selectable and cannot overwrite the replacement file before or after the reply");
  } finally {
    await client.close();
  }
}

async function testPartialMove({ context, base, data, record }) {
  const parent = "部分移动后编辑", moved = "已移走.txt", stayed = "保留.txt", dest = parent + "/归档";
  const sourcePath = name => path.join(data, parent, name);
  await fs.mkdir(path.join(data, dest), { recursive: true });
  await fs.writeFile(sourcePath(moved), "original");
  await fs.writeFile(sourcePath(stayed), "before edit");
  // A destination hard link to the source rejects just this item's move.
  await fs.link(sourcePath(stayed), path.join(data, dest, stayed));
  const page = await context.newPage();
  try {
    await page.goto(base + "/?dir=" + encodeURIComponent(parent));
    const card = name => page.getByRole("article", { name, exact: true });
    for (const name of [moved, stayed]) await card(name).getByRole("checkbox").check();
    let capture;
    const intercepted = new Promise(resolve => { capture = resolve; });
    await page.route("**/api/move", capture, { times: 1 });
    await page.locator("#selection-actions").getByRole("button", { name: "移动到…" }).click();
    await page.locator("#dialog-content input").fill("/" + dest);
    await page.locator("#dialog-submit").click();
    const move = await intercepted;
    await card(stayed).press("Enter");
    const editor = page.locator(".text-editor");
    await editor.fill("save after partial move");
    await editor.selectText();
    await editor.press("Shift+Tab");
    assert.equal(await editor.inputValue(), "save after partial move");
    assert.equal(await editor.evaluate(input => document.activeElement === input), false);
    const response = await move.fetch();
    const result = await response.json();
    assert.equal(result.success, 1);
    assert.equal(result.fail, 1);
    await fs.writeFile(sourcePath(moved), "replacement", { flag: "wx" });
    const refreshed = page.waitForResponse(r => new URL(r.url()).pathname === "/api/files_stream" &&
      r.request().postDataJSON().dir === parent);
    await move.fulfill({ response });
    assert.equal((await refreshed).status(), 200);
    // A streamed listing can finish rendering before Chromium emits requestfinished.
    await page.waitForFunction(() => !document.querySelector("#files").hasAttribute("aria-busy"));
    assert.ok(await page.locator("#directory-error").isHidden());
    const saved = page.waitForResponse(r => new URL(r.url()).pathname === "/api/text_edit");
    await editor.press("Control+s");
    assert.equal((await saved).status(), 200);
    assert.equal(await fs.readFile(sourcePath(stayed), "utf8"), "save after partial move");
    assert.equal(await fs.readFile(sourcePath(moved), "utf8"), "replacement");
    assert.equal(await fs.readFile(path.join(data, dest, moved), "utf8"), "original");
    await page.locator("#viewer-status").filter({ hasText: "已保存" }).waitFor();
    await page.locator("#viewer-close").click();
    await page.locator("#viewer").waitFor({ state: "hidden" });
    assert.ok(await card(stayed).getByRole("checkbox").isChecked());
    assert.ok(!(await card(moved).getByRole("checkbox").isChecked()));
    record("a partial move keeps the failed file selected and editable and clears selection from a new file at the vacated path");
  } finally {
    await page.close();
  }
}

module.exports = async function testEditorAlbumChange(fixture) {
  await testDraftAfterChange(fixture, "rename", true);
  await testDraftAfterChange(fixture, "rename");
  await testDraftAfterChange(fixture, "delete");
  await testPartialMove(fixture);
};
