const assert = require("node:assert/strict");
const fs = require("node:fs/promises");
const path = require("node:path");

module.exports = async function testOrganizeAlbum({ browser, context, base, data, password, record }) {
  const album = "整理五月相册";
  const source = path.join(data, album);
  const url = base + "/?dir=" + encodeURIComponent(album);
  await fs.mkdir(path.join(source, "路线.v2"), { recursive: true });
  await fs.mkdir(path.join(source, "现场#留档"));
  await fs.mkdir(path.join(data, "精选"));
  await fs.mkdir(path.join(data, "根目录旧相册"));
  await fs.mkdir(path.join(source, "精选"));
  await fs.writeFile(path.join(source, "草稿.txt"), "original");
  for (const name of ["IMG.05.JPG", "无后缀", "封面.png", "海边.png", "山景.png", "路线.v2/山景.png"])
    await fs.copyFile(path.join(data, "海边.png"), path.join(source, name));
  const partialTarget = path.join(source, "核对结果");
  await fs.mkdir(partialTarget);
  for (const name of ["新照片.png", "已归档.png"])
    await fs.copyFile(path.join(data, "海边.png"), path.join(source, name));
  // The destination already references the same file. Only the other move can succeed.
  await fs.link(path.join(source, "已归档.png"), path.join(partialTarget, "已归档.png"));
  const mobile = await browser.newContext({
    storageState: await context.storageState(), isMobile: true, hasTouch: true, viewport: { width: 390, height: 844 },
  });
  const restricted = await browser.newContext();
  try {
    const page = await mobile.newPage();
    const card = name => page.getByRole("article", { name, exact: true });
    const field = page.locator("#dialog-content input");
    const create = page.getByRole("button", { name: /新建相册并移入/ });
    async function fileMenu(name, action) {
      await card(name).getByRole("button", { name: "操作 " + name, exact: true }).tap();
      await page.getByRole("menuitem", { name: action, exact: true }).tap();
    }
    async function selectedText() {
      return field.evaluate(input => input.value.slice(input.selectionStart, input.selectionEnd));
    }
    await page.goto(url);
    for (const action of ["新建文件夹", "移动到…"]) {
      await card("路线.v2").tap();
      await card("山景.png").waitFor();
      if (action === "新建文件夹") {
        await page.locator("#create-button").tap();
        await page.getByRole("menuitem", { name: action, exact: true }).tap();
        await field.fill("只建在子相册");
      } else {
        await fileMenu("山景.png", action);
        await field.fill("/精选");
      }
      await page.goBack();
      await page.waitForFunction(name => document.querySelector("#folder-name").textContent === name, album);
      assert.ok(await page.locator("#form-dialog").isHidden(), "Back dismisses the previous album's " + action);
    }
    assert.deepEqual(await fs.readdir(path.join(source, "路线.v2")), ["山景.png"]);
    await assert.rejects(fs.stat(path.join(source, "只建在子相册")), { code: "ENOENT" });
    record("Back from a phone's create or move dialog returns to the parent album without leaving an actionable form");
    await page.setViewportSize({ width: 320, height: 700 });
    let currentName = "IMG.05.JPG";
    for (const [layout, newName] of [["列表", "手机列表.JPG"], ["缩略列表", "IMG.05.JPG"]]) {
      await page.locator("#layout-button").tap();
      await page.getByRole("menuitem", { name: layout, exact: true }).tap();
      const row = card(currentName);
      const checkbox = row.getByRole("checkbox");
      const more = row.getByRole("button", { name: "操作 " + currentName, exact: true });
      assert.ok(await more.isVisible(), "the row menu is available without a long press");
      await row.locator(".file-check").tap({ position: { x: 4, y: 12 } });
      assert.ok(await checkbox.isChecked(), "tapping the selection area only selects the item");
      await row.locator(".file-preview").tap();
      await page.locator("#viewer[open]").waitFor();
      await page.locator("#viewer-close").tap();
      assert.ok(await checkbox.isChecked(), "tapping the photo opens its preview and preserves its selection");
      await more.tap({ position: { x: 4, y: 12 } });
      await page.getByRole("menuitem", { name: "重命名", exact: true }).tap();
      await field.fill(newName);
      await page.locator("#dialog-submit").tap();
      await card(newName).waitFor();
      assert.deepEqual(await fs.readFile(path.join(source, newName)), await fs.readFile(path.join(data, "海边.png")));
      await card(newName).getByRole("checkbox").uncheck();
      currentName = newName;
    }
    record("320px touch list layouts have separate working targets for selection, photo preview and renaming");
    await page.locator("#layout-button").tap();
    await page.getByRole("menuitem", { name: "网格", exact: true }).tap();
    await page.setViewportSize({ width: 390, height: 844 });
    await fileMenu("封面.png", "复制到…");
    await field.fill("精选");
    const choices = page.locator(".directory-picker");
    for (const name of ["精选", album + "/精选"])
      assert.ok(await choices.getByRole("button", { name, exact: true }).isVisible());
    const matches = choices.getByRole("button");
    for (const [key, target] of [
      ["ArrowDown", matches.first()], ["ArrowDown", matches.nth(1)],
      ["ArrowUp", matches.first()], ["ArrowUp", field],
    ]) {
      await page.keyboard.press(key);
      assert.ok(await target.evaluate(node => node === document.activeElement), key + " moves focus in the folder picker");
    }
    assert.equal(await field.inputValue(), "精选");
    for (const dir of [data, source]) assert.deepEqual(await fs.readdir(path.join(dir, "精选")), []);
    record("arrow keys browse matching folders and return to the search field without copying");
    await field.press("Enter");
    assert.ok(await page.locator("#dialog-submit").isDisabled(), "a shared album name requires choosing a path");
    assert.ok(await page.locator("#form-dialog").isVisible());
    await field.fill("根目录旧相册");
    assert.ok(await page.getByRole("button", { name: /新建相册并复制到这里/ }).isVisible());
    assert.ok(await page.locator("#dialog-submit").isDisabled(), "an exact root match still competes with creating a local album");
    await field.press("Enter");
    assert.ok(await page.locator("#form-dialog").isVisible());
    await field.fill("/根目录旧相册");
    assert.ok(await page.locator("#dialog-submit").isEnabled(), "an explicit path resolves the ambiguity");
    record("a root album and a possible new local album with the same name require an explicit choice");
    await field.fill("/精选");
    let holdCopy;
    const heldCopy = new Promise(resolve => { holdCopy = resolve; });
    await page.route("**/api/copy", holdCopy, { times: 1 });
    await field.press("Enter");
    const route = await heldCopy;
    await card("草稿.txt").tap();
    const editor = page.locator("#viewer-stage .text-editor");
    await editor.fill("unsaved draft");
    await route.continue();
    const copyResult = page.locator("#viewer-notices .toast").filter({ hasText: "已复制到「精选」" });
    await copyResult.getByRole("link").tap();
    await page.locator("#dialog-cancel").tap({ timeout: 3000 });
    assert.equal(await editor.inputValue(), "unsaved draft");
    assert.equal(new URL(page.url()).searchParams.get("dir"), album);
    await copyResult.getByRole("link").tap();
    await page.locator("#form-dialog[open]").waitFor();
    await page.goBack();
    await page.locator("#form-dialog").waitFor({ state: "hidden", timeout: 3000 });
    assert.equal(await editor.inputValue(), "unsaved draft");
    await copyResult.getByRole("link").tap();
    await page.locator("#dialog-submit").tap();
    await page.waitForURL(u => u.searchParams.get("dir") === "精选");
    assert.ok(await page.locator("#viewer").isHidden());
    await page.goBack();
    await editor.waitFor();
    assert.equal(await editor.inputValue(), "original");
    await page.locator("#viewer-close").tap();
    await page.locator("#viewer").waitFor({ state: "hidden" });
    record("opening a copy receipt from an editor honors draft cancellation and Back returns to the original file");
    await fileMenu("封面.png", "移动到…");
    await field.fill("精选");
    await choices.getByRole("button", { name: album + "/精选", exact: true }).tap();
    await page.locator(".toast").filter({ hasText: "已移入「" + album + "/精选」" }).waitFor();
    for (const dest of [path.join(data, "精选"), path.join(source, "精选")])
      assert.deepEqual(await fs.readdir(dest), ["封面.png"]);
    await assert.rejects(fs.stat(path.join(source, "封面.png")), { code: "ENOENT" });
    record("identically named root and nested albums require a path choice, and an explicit root path still submits");

    const targetName = "周末原片";
    const nestedTarget = path.join(source, targetName);
    const rootTarget = path.join(data, targetName);
    await fs.mkdir(nestedTarget);
    await fs.copyFile(path.join(data, "海边.png"), path.join(source, "周末照片.png"));
    await page.reload();
    await fileMenu("周末照片.png", "移动到…");
    // The album at the requested path was created elsewhere after the picker loaded.
    await fs.mkdir(rootTarget);
    await field.fill("/" + targetName);
    const [moveResponse] = await Promise.all([
      page.waitForResponse(r => r.url().endsWith("/api/move")),
      field.press("Enter"),
    ]);
    assert.ok(moveResponse.ok());
    assert.deepEqual(await fs.readdir(rootTarget), ["周末照片.png"], "the typed root path wins over a nested namesake");
    assert.deepEqual(await fs.readdir(nestedTarget), []);
    record("entering an explicit album path moves the photo to that exact folder even when only a namesake is in the picker");
    const search = page.locator("#search");
    const photosOnly = page.locator("#photos-only");
    const newAlbum = "亲友 & 周末";
    await search.fill("海边");
    await photosOnly.tap();
    await card("海边.png").getByRole("checkbox").check();
    await page.locator("#create-button").tap();
    await page.getByRole("menuitem", { name: "新建文件夹", exact: true }).tap();
    await field.fill("亲友 #1");
    await page.locator("#dialog-submit").tap();
    assert.equal(await field.inputValue(), "亲友 #1");
    assert.match(await field.evaluate(input => input.validationMessage), /#/);
    await field.fill("路线.v2");
    await page.locator("#dialog-submit").tap();
    assert.equal(await page.locator("#form-dialog").isVisible(), true);
    assert.equal(await field.inputValue(), "路线.v2");
    assert.match(await field.evaluate(input => input.validationMessage), /已有同名/);
    await field.fill(newAlbum);
    await page.locator("#dialog-submit").tap();
    const created = page.locator(".toast").filter({ hasText: "已新建相册「" + newAlbum + "」" });
    await created.getByRole("link", { name: "查看相册" }).tap();
    await page.waitForFunction(name => document.querySelector("#folder-name").textContent === name, newAlbum);
    assert.ok((await fs.stat(path.join(source, newAlbum))).isDirectory());
    assert.equal(new URL(page.url()).searchParams.get("dir"), album + "/" + newAlbum);
    await page.goBack();
    await card("海边.png").waitFor();
    assert.equal(await search.inputValue(), "海边");
    assert.equal(await photosOnly.getAttribute("aria-pressed"), "true");
    assert.ok(await card("海边.png").getByRole("checkbox").isChecked());
    await card("海边.png").getByRole("checkbox").uncheck();
    await photosOnly.tap();
    await search.fill("");
    record("an invalid album name stays editable and a newly created album can be opened directly from filtered photos");

    for (const name of ["无后缀", "路线.v2"]) {
      await fileMenu(name, "重命名");
      assert.equal(await selectedText(), name);
      await page.locator("#dialog-cancel").tap();
    }
    await fileMenu("IMG.05.JPG", "重命名");
    assert.equal(await selectedText(), "IMG.05");
    await page.keyboard.insertText("全家合影");
    assert.equal(await field.inputValue(), "全家合影.JPG");
    await field.fill("海边.png");
    await page.locator("#dialog-submit").tap();
    assert.equal(await page.locator("#form-dialog").isVisible(), true);
    assert.equal(await field.inputValue(), "海边.png");
    assert.match(await field.evaluate(input => input.validationMessage), /已有同名/);
    await field.fill("全家合影.JPG");
    assert.equal(await field.inputValue(), "全家合影.JPG");
    await page.locator("#dialog-submit").tap();
    await card("全家合影.JPG").waitFor();
    assert.deepEqual(await fs.readFile(path.join(source, "全家合影.JPG")), await fs.readFile(path.join(data, "海边.png")));
    record("photo rename selects the stem and existing names stay editable, including albums hidden by a photo filter");

    for (const [action, saved, verb] of [["复制到…", "山景-2.png", "已复制到"], ["移动到…", "山景-3.png", "已移入"]]) {
      await fileMenu("山景.png", action);
      await field.fill(album + "/路线.v2");
      await page.locator("#dialog-submit").tap();
      const receipt = page.locator(".toast").filter({ hasText: "保存为「" + saved + "」" });
      await receipt.waitFor();
      assert.ok((await receipt.innerText()).includes(verb + "「" + album + "/路线.v2」"));
      await receipt.getByRole("link", { name: "查看相册" }).tap();
      await card(saved).waitFor();
      assert.deepEqual(await fs.readFile(path.join(source, "路线.v2", saved)), await fs.readFile(path.join(data, "海边.png")));
      await page.goBack();
      await card("路线.v2").waitFor();
    }
    assert.equal(await card("山景.png").count(), 0);
    record("copy and move receipts give the actual numbered filename and open the exact destination album");

    for (const name of ["全家合影.JPG", "海边.png"]) await card(name).getByRole("checkbox").check();
    const move = page.locator("#selection-actions").getByRole("button", { name: "移动到…" });
    await page.setViewportSize({ width: 320, height: 700 });
    await page.locator("#selection-actions").getByRole("button", { name: "更多", exact: true }).tap();
    await page.getByRole("menuitem", { name: "复制到…", exact: true }).tap();
    await field.fill("亲友精选");
    await page.getByRole("button", { name: /新建相册并复制到这里/ }).tap();
    const copied = page.locator(".toast").filter({ hasText: "已复制到「" + album + "/亲友精选」" });
    await copied.getByRole("link", { name: "查看相册" }).tap();
    await page.waitForFunction(() => document.querySelector("#folder-name").textContent === "亲友精选");
    await page.goBack();
    await card("亲友精选").waitFor();
    for (const name of ["全家合影.JPG", "海边.png"]) {
      assert.deepEqual(await fs.readFile(path.join(source, "亲友精选", name)), await fs.readFile(path.join(source, name)));
      assert.ok(await card(name).getByRole("checkbox").isChecked());
    }
    record("a phone can copy its selected photos into a new album and return to the original files and picks");
    await move.tap();
    for (const [name, problem] of [["现场:黄昏", "名称不能包含「:」"], ["海边.png", "已有同名文件或相册，请换个名称"]]) {
      await field.fill(name);
      assert.ok(await create.isDisabled(), "prevent creation without losing the destination text");
      assert.equal(await field.inputValue(), name);
      await page.locator("#form-dialog").getByText(problem, { exact: true }).waitFor();
    }
    await field.fill("留档");
    assert.ok(await create.isEnabled());
    assert.ok(await page.locator("#dialog-submit").isDisabled(), "a partial match must not silently win over a new name");
    await field.press("Enter");
    assert.ok(await page.locator("#form-dialog").isVisible());
    await field.fill("现场#");
    assert.ok(await create.isDisabled());
    assert.ok(await choices.getByRole("button", { name: album + "/现场#留档", exact: true }).isEnabled());
    assert.ok(await page.locator("#dialog-submit").isDisabled(), "an invalid new name must not select a partial match");
    await field.fill("现场#留档");
    assert.ok(await page.locator("#dialog-submit").isEnabled(), "an existing folder can use special characters");
    await field.fill("五月踏青");
    assert.ok(await create.isEnabled());
    assert.ok(await page.locator("#destination-album-name-error").isHidden());
    assert.match(await create.innerText(), /整理五月相册\/五月踏青/);
    await create.tap();
    const target = path.join(source, "五月踏青");
    await card("五月踏青").waitFor();
    assert.deepEqual((await fs.readdir(target)).sort(), ["全家合影.JPG", "海边.png"].sort());
    record("a 320px move dialog keeps invalid or conflicting album names editable until corrected and permits searching existing names");
    assert.equal(await card("海边.png").count(), 0);
    const batchReceipt = page.locator(".toast").filter({ hasText: "已移入「" + album + "/五月踏青」" });
    assert.match(await batchReceipt.innerText(), /成功 2 项/);
    await batchReceipt.getByRole("link", {name: "查看相册"}).tap();
    await card("海边.png").waitFor();
    await page.goBack();
    await card("五月踏青").waitFor();
    await page.setViewportSize({ width: 390, height: 844 });
    record("one tap in the move picker creates the named album under the displayed parent and moves both selected photos");

    for (const name of ["新照片.png", "已归档.png"]) await card(name).getByRole("checkbox").check();
    await move.tap();
    await field.fill(album + "/核对结果");
    await page.locator("#dialog-submit").tap();
    const partialReceipt = page.locator(".toast.error").filter({ hasText: "已移入「" + album + "/核对结果」" });
    await partialReceipt.waitFor();
    assert.match(await partialReceipt.innerText(), /成功 1 项 · 1 项未完成/);
    await partialReceipt.getByRole("link", { name: "查看相册" }).tap();
    await card("新照片.png").waitFor();
    assert.deepEqual((await fs.readdir(partialTarget)).sort(), ["已归档.png", "新照片.png"].sort());
    await assert.rejects(fs.stat(path.join(source, "新照片.png")), { code: "ENOENT" });
    assert.ok((await fs.stat(path.join(source, "已归档.png"))).isFile());
    await page.goBack();
    await page.locator("#selection-toolbar").waitFor();
    assert.ok(await card("已归档.png").getByRole("checkbox").isChecked());
    await page.locator("#clear-selection").tap();
    record("a real partially successful move reports both counts, opens the destination, and keeps the failed item selected at its source");

    await card("无后缀").getByRole("checkbox").check();
    await move.tap();
    await field.fill("同时新建");
    await fs.mkdir(path.join(source, "同时新建")); // Created elsewhere since opening the picker.
    await create.tap();
    await card("同时新建").waitFor();
    assert.deepEqual(await fs.readdir(path.join(source, "同时新建")), []);
    assert.ok(await card("无后缀").getByRole("checkbox").isChecked());
    await move.tap();
    await field.fill("旅行照片/待整理");
    await page.route("**/api/move", route => route.fulfill({
      status: 503, contentType: "application/json", body: JSON.stringify({ error: "move temporarily unavailable" }),
    }), { times: 1 });
    await create.tap();
    await page.locator("#toast-region").getByText(/已新建相册「旅行照片\/待整理」/).waitFor();
    assert.deepEqual(await fs.readdir(path.join(data, "旅行照片", "待整理")), []);
    assert.ok(await card("无后缀").getByRole("checkbox").isChecked());
    record("a racing album creation leaves files in place, and a move failure identifies the new folder and retains the picks");

    await page.locator("#clear-selection").tap();
    const child = "待归档";
    const savedPhoto = "毕业合影.png";
    await fs.mkdir(path.join(source, child));
    await fs.copyFile(path.join(data, "海边.png"), path.join(source, child, savedPhoto));
    await page.goto(url);
    await search.fill(child);
    await card(child).tap();
    await fileMenu(savedPhoto, "移动到…");
    await field.fill("/" + album);
    await page.locator("#dialog-submit").tap();
    const moved = page.locator(".toast").filter({ hasText: "已移入「" + album + "」" });
    await moved.getByRole("link", { name: "查看相册" }).tap();
    await page.waitForFunction(name => document.querySelector("#folder-name").textContent === name &&
      !document.querySelector("#files").hasAttribute("aria-busy"), album);
    assert.equal(await card(savedPhoto).count(), 1, "the old parent search must not hide the photo that was just moved there");
    assert.deepEqual(await fs.readFile(path.join(source, savedPhoto)), await fs.readFile(path.join(data, "海边.png")));
    assert.deepEqual(await fs.readdir(path.join(source, child)), []);
    await page.goBack();
    await page.getByRole("heading", { name: child, exact: true }).waitFor();
    await page.goBack();
    await card(child).waitFor();
    assert.equal(await search.inputValue(), child, "the original parent visit keeps its filter on Back");
    record("a move receipt shows the saved photo in its parent album and Back retains the original filtered visit");

    await search.fill("");
    await fileMenu(savedPhoto, "压缩为 ZIP");
    await field.fill("合影.ZIP");
    await page.locator("#dialog-submit").tap();
    await card("合影.ZIP").waitFor();
    const archive = await fs.readFile(path.join(source, "合影.ZIP"));
    assert.equal(archive.subarray(0, 2).toString(), "PK");
    await fileMenu(savedPhoto, "压缩为 ZIP");
    await field.fill("合影.ZIP");
    await page.locator("#dialog-submit").tap();
    assert.ok(await field.evaluate(input => input.validity.customError));
    assert.equal(await field.inputValue(), "合影.ZIP");
    await field.fill("另一份");
    await page.locator("#dialog-submit").tap();
    await card("另一份.zip").waitFor();
    assert.deepEqual(await fs.readFile(path.join(source, "合影.ZIP")), archive);
    record("ZIP creation accepts uppercase extensions and lets a phone correct a name collision in place");

    const existing = path.join(source, child, savedPhoto);
    await fs.writeFile(existing, "original photo");
    let unzipRequests = 0;
    const countUnzip = request => {
      if (new URL(request.url()).pathname === "/api/unzip") unzipRequests++;
    };
    page.on("request", countUnzip);
    await fileMenu("另一份.zip", "解压到…");
    await choices.getByRole("button", { name: album + "/" + child, exact: true }).tap();
    assert.equal(await field.inputValue(), "/" + album + "/" + child);
    await page.getByText("解压会替换目标文件夹内的同名文件。", { exact: true }).waitFor();
    await page.locator("#dialog-cancel").tap();
    assert.equal(await fs.readFile(existing, "utf8"), "original photo");
    await fileMenu("另一份.zip", "解压到…");
    await field.fill("/" + album + "/" + child);
    await field.press("Shift+Enter");
    assert.ok(await page.locator("#form-dialog").isVisible());
    const extractHere = page.getByRole("button", { name: "解压到这里", exact: true });
    assert.ok(await extractHere.evaluate(button => button === document.activeElement));
    await field.focus();
    await page.keyboard.down("Enter");
    await page.keyboard.down("Enter");
    await page.keyboard.up("Enter");
    assert.ok(await extractHere.evaluate(button => button === document.activeElement));
    assert.equal(unzipRequests, 0, "neither modified nor held Enter may extract files from the search field");
    assert.equal(await fs.readFile(existing, "utf8"), "original photo");
    const [extraction, refreshed] = await Promise.all([
      page.waitForResponse("**/api/unzip"),
      page.waitForResponse(r => r.url().endsWith("/api/files_stream") && r.request().postDataJSON().dir === album),
      page.keyboard.press("Enter"),
    ]);
    page.off("request", countUnzip);
    assert.equal(unzipRequests, 1);
    assert.ok(extraction.ok());
    assert.equal(refreshed.status(), 200);
    // Let the post-extraction refresh finish before changing the destination again.
    await page.waitForFunction(() => !document.querySelector("#files").hasAttribute("aria-busy"));
    assert.ok(await page.locator("#directory-error").isHidden());
    assert.deepEqual(await fs.readFile(existing), await fs.readFile(path.join(source, savedPhoto)));
    await fs.unlink(existing);
    record("choosing a ZIP destination preserves an existing file until the user explicitly confirms replacement");

    await card(savedPhoto).getByRole("checkbox").check();
    await move.tap();
    await field.fill("/" + album + "/" + child);
    await page.route("**/api/move", async route => {
      const response = await route.fetch();
      assert.equal(response.status(), 200);
      await route.abort("failed");
    }, { times: 1 });
    await Promise.all([
      page.waitForEvent("requestfailed", request => request.url().endsWith("/api/move")),
      page.locator("#dialog-submit").tap(),
    ]);
    await page.getByText("无法确认操作结果，请核对文件后再重试。", { exact: true }).waitFor();
    assert.equal(await card(savedPhoto).count(), 0);
    assert.ok(await page.locator("#selection-toolbar").isHidden());
    assert.deepEqual(await fs.readdir(path.join(source, child)), [savedPhoto]);
    await page.reload();
    await card(child).waitFor();
    assert.ok(await page.locator("#selection-toolbar").isHidden());
    record("a lost response after a committed move refreshes the source and removes its stale selection without retrying the move");

    const spaced = " 片单.txt", plain = spaced.trim();
    await fs.writeFile(path.join(source, spaced), "original");
    await page.reload();
    let renames = 0;
    const countRename = request => { if (request.url() === base + "/api/rename") renames++; };
    page.on("request", countRename);
    await fileMenu(plain, "重命名");
    assert.equal(await field.inputValue(), spaced);
    await field.press("Enter");
    await page.locator("#form-dialog").waitFor({ state: "hidden" });
    assert.equal(renames, 0);
    assert.equal(await fs.readFile(path.join(source, spaced), "utf8"), "original");
    await fileMenu(plain, "重命名");
    await field.fill(plain);
    await field.press("Enter");
    await page.locator('#files [data-path="' + album + '/' + plain + '"]').waitFor();
    record("an unchanged name keeps leading spaces until the user explicitly edits them");

    async function replaceDuringPrompt(action, value, contents) {
      let holdRefresh;
      const pendingRefresh = new Promise(resolve => { holdRefresh = resolve; });
      await page.route(base + "/api/files_stream", holdRefresh, { times: 1 });
      await page.locator("#more-button").tap();
      await page.getByRole("menuitem", { name: "刷新当前目录", exact: true }).tap();
      const listing = await pendingRefresh;
      try {
        await fileMenu(plain, action);
        await field.fill(value);
        const replacement = path.join(source, "替换.tmp");
        await fs.writeFile(replacement, contents);
        await fs.rename(replacement, path.join(source, plain));
      } finally { await listing.continue(); }
      await page.waitForFunction(() => !document.querySelector("#files").hasAttribute("aria-busy"));
    }
    await replaceDuringPrompt("重命名", "原始片单.txt", "new edition");
    await field.press("Enter");
    await page.getByText("要重命名的项目已变化，请重新核对后再重命名。", { exact: true }).waitFor();
    page.off("request", countRename);
    assert.equal(renames, 1, "only the explicit removal of the leading space renames a file");
    assert.equal(await fs.readFile(path.join(source, plain), "utf8"), "new edition");
    record("a refresh that replaces the original file invalidates an open rename prompt");

    const pendingAlbum = "片单归档";
    await replaceDuringPrompt("移动到…", pendingAlbum, "different document");
    await create.tap();
    await page.getByText("项目已变化，请重新核对后再操作。", { exact: true }).waitFor();
    await assert.rejects(fs.stat(path.join(source, pendingAlbum)), { code: "ENOENT" });
    assert.equal(await fs.readFile(path.join(source, plain), "utf8"), "different document");
    record("a replaced source blocks the move before its destination album is created");

    for (const [action, label, target, message] of [
      ["rename", "重命名", "应该不存在.txt", "要重命名的项目已变化，请重新核对后再重命名。"],
      ["move", "移动到…", "/精选", "项目已变化，请重新核对后再操作。"],
    ]) {
      // Another client replaces the entry while this page still has the old listing.
      await fileMenu(plain, label);
      await field.fill(target);
      const replacement = path.join(source, "另一份.tmp");
      await fs.writeFile(replacement, "different document");
      await fs.rename(replacement, path.join(source, plain));
      const [response] = await Promise.all([
        page.waitForResponse(base + "/api/" + action),
        page.locator("#dialog-submit").tap(),
      ]);
      assert.equal(response.status(), 409);
      assert.equal((await response.json()).code, "item_changed");
      await page.getByText(message, { exact: true }).first().waitFor();
      await page.waitForFunction(() => !document.querySelector("#files").hasAttribute("aria-busy"));
      assert.equal(await fs.readFile(path.join(source, plain), "utf8"), "different document");
    }
    record("stale rename and move prompts cannot change a replacement even without a browser refresh");

    const destinations = await fs.mkdtemp(path.join(data, "分页目标-"));
    await Promise.all(Array.from({ length: 81 }, (_, i) => fs.mkdir(path.join(destinations, "候选相册" + i))));
    await page.reload();
    await fileMenu(plain, "移动到…");
    await field.fill("候选相册");
    await choices.getByRole("button", { name: "显示更多文件夹" }).focus();
    await page.keyboard.down("Enter");
    await page.keyboard.down("Enter");
    await page.keyboard.up("Enter");
    assert.ok(await matches.nth(80).evaluate(button => button === document.activeElement));
    assert.equal(await fs.readFile(path.join(source, plain), "utf8"), "different document");
    const destination = await matches.nth(80).innerText();
    await Promise.all([page.waitForResponse("**/api/move"), page.keyboard.press("Enter")]);
    assert.equal(await fs.readFile(path.join(data, destination, plain), "utf8"), "different document");
    await fs.rm(destinations, { recursive: true });
    record("holding Enter on more folders focuses the new result without moving until a separate press");

    const guest = await restricted.newPage();
    await guest.goto(url);
    await guest.getByLabel("用户名", { exact: true }).fill("move-without-create");
    await guest.getByLabel("密码", { exact: true }).fill(password);
    await guest.getByRole("button", { name: "登录", exact: true }).click();
    await guest.getByRole("article", { name: "无后缀", exact: true }).click({ button: "right" });
    await guest.getByRole("menuitem", { name: "移动到…", exact: true }).click();
    await guest.getByLabel("目标文件夹", { exact: true }).fill("新名字");
    assert.equal(await guest.getByRole("button", { name: /新建相册并移入/ }).count(), 0);
    await guest.getByLabel("目标文件夹", { exact: true }).fill("留档");
    assert.equal(await guest.locator(".directory-picker button").count(), 1);
    assert.ok(await guest.locator("#dialog-submit").isDisabled());
    record("a user who can move but cannot create folders only sees existing destination options");
  } finally {
    await Promise.all([mobile.close(), restricted.close()]);
  }
};
