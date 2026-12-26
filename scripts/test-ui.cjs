#!/usr/bin/env node
// An isolated browser test: never accepts an existing data directory or site URL.
const fs = require("node:fs/promises");
const os = require("node:os");
const path = require("node:path");
const crypto = require("node:crypto");
const net = require("node:net");
const http = require("node:http");
const assert = require("node:assert/strict");
const testViewerHistory = require("./test-viewer-history.cjs");
const testAlbumSession = require("./test-album-session.cjs");
const testViewerPhotos = require("./test-viewer-photos.cjs");
const testVideoPlayback = require("./test-video-playback.cjs");
const testPhotoSharing = require("./test-photo-sharing.cjs");
const testOrganizeAlbum = require("./test-organize-album.cjs");
const testMagnetDownloads = require("./test-magnet-downloads.cjs");
const testSelectionFilter = require("./test-selection-filter.cjs");
const testEditorAlbumChange = require("./test-editor-album-change.cjs");
const testSubalbumSearch = require("./test-subalbum-search.cjs");
const testSelectionDownload = require("./test-selection-download.cjs");
const { spawn, spawnSync } = require("node:child_process");
const { chromium } = require(
  process.env.PLAYWRIGHT_MODULE ||
    path.resolve(".cache/ui-test/node_modules/playwright"),
);
const checks = [];
const record = (name) => {
  checks.push(name);
  console.log("PASS " + name);
};
async function assertTheme(page, theme) {
  const state = await page.evaluate(() => ({
    theme: document.documentElement.dataset.theme,
    scheme: getComputedStyle(document.documentElement).colorScheme,
    nativeScheme: document.querySelector('meta[name="color-scheme"]').content,
    browserColor: document.querySelector('meta[name="theme-color"]').content.toLowerCase(),
  }));
  assert.deepEqual(state, { theme, scheme: theme, nativeScheme: theme,
    browserColor: theme === "dark" ? "#1f1f1f" : "#fcfcfc" });
}
(async () => {
  const temp = await fs.mkdtemp(path.join(os.tmpdir(), "gallery-ui-"));
  const reportDir = path.resolve("test-results");
  await fs.mkdir(reportDir, { recursive: true });
  let browser, service, page, sameSiteServer;
  try {
    const data = path.join(temp, "data"),
      state = path.join(temp, "state");
    await fs.mkdir(data);
    await fs.mkdir(state);
    await fs.mkdir(path.join(data, "旅行照片"));
    await fs.writeFile(
      path.join(data, "说明.txt"),
      "Gallery browser fixture\n",
    );
    await fs.writeFile(
      path.join(data, "<img onerror=alert(1)>.txt"),
      "inert filename",
    );
    const fixture = spawnSync(
      "python3",
      [
        "-c",
        "import runpy,pathlib,sys; m=runpy.run_path('scripts/test-deployment.py'); p=pathlib.Path(sys.argv[1]); (p/'海边.png').write_bytes(m['png']()); (p/'文档.pdf').write_bytes(m['pdf']())",
        data,
      ],
      { encoding: "utf8" },
    );
    assert.equal(fixture.status, 0, fixture.stderr);
    const album = path.join(data, "旅行照片");
    await fs.copyFile(path.join(data, "海边.png"), path.join(album, "01.png"));
    await fs.writeFile(path.join(album, "02.txt"), "Travel notes");
    await fs.copyFile(path.join(data, "海边.png"), path.join(album, "03.png"));
    for (const [file, args] of [
      [
        "视频.mp4",
        [
          "-f",
          "lavfi",
          "-i",
          "color=c=blue:s=320x180:d=1",
          "-c:v",
          "libx264",
          "-pix_fmt",
          "yuv420p",
        ],
      ],
      ["音频.wav", ["-f", "lavfi", "-i", "sine=frequency=440:duration=1"]],
    ]) {
      const media = spawnSync(
        "ffmpeg",
        [
          "-hide_banner",
          "-loglevel",
          "error",
          ...args,
          "-y",
          path.join(data, file),
        ],
        { encoding: "utf8" },
      );
      assert.equal(media.status, 0, media.stderr);
    }
    const port = await new Promise((resolve) => {
      const server = net.createServer();
      server.listen(0, "127.0.0.1", () => {
        const p = server.address().port;
        server.close(() => resolve(p));
      });
    });
    const password = crypto.randomBytes(24).toString("hex");
    const longSettingsUser = "W".repeat(100);
    const config = path.join(temp, "config.json");
    await fs.writeFile(
      config,
      JSON.stringify({
        root: data,
        state_dir: state,
        listen: `127.0.0.1:${port}`,
        username: "browser-test",
        password,
        users: {
          "share-list-only": { password, allow_file: false },
          "magnet-list-only": { password, allow_upload: true, allow_file: false },
          "share-family": { password, root: "旅行照片" },
          "move-without-create": { password, allow_all: false, allow_move: true },
          [longSettingsUser]: { password },
        },
        allow_all: true,
        allow_settings: true,
        allow_tests: true,
        allow_tasks: true,
        clean_cache_allow_manual: true,
        layout: "grid",
        slideshow_interval: 2,
      }),
      { mode: 0o600 },
    );
    const logHandle = await fs.open(path.join(temp, "service.log"), "w");
    const env = { ...process.env };
    for (const k of Object.keys(env))
      if (k.startsWith("GALLERY_")) delete env[k];
    service = spawn(
      path.resolve(process.argv[2] || "bin/gallery"),
      ["-config", config],
      { env, stdio: ["ignore", logHandle.fd, logHandle.fd] },
    );
    const base = `http://127.0.0.1:${port}`;
    for (let i = 0; i < 100; i++) {
      try {
        if ((await fetch(base + "/healthz")).ok) break;
      } catch {}
      await new Promise((r) => setTimeout(r, 100));
      if (i === 99) throw Error("service startup timeout");
    }
    browser = await chromium.launch({ channel: "chrome", headless: true });
    const context = await browser.newContext({
      viewport: { width: 1440, height: 1000 },
      acceptDownloads: true,
      colorScheme: "dark",
    });
    page = await context.newPage();
    page.setDefaultTimeout(10000);
    const errors = [],
      external = [];
    page.on("pageerror", (e) => errors.push(e.message));
    page.on("request", (r) => {
      if (
        !r.url().startsWith(base) &&
        !r.url().startsWith("blob:") &&
        !r.url().startsWith("data:") &&
        // Chrome's built-in PDF viewer can load bundled browser styles.
        !r.url().startsWith("chrome://resources/") &&
        !r.url().startsWith("chrome-extension:")
      )
        external.push(r.url());
    });
    await page.goto(base);
    await page.locator(".login-brand img").waitFor();
    await page.locator("#username:focus").waitFor();
    await assertTheme(page, "light");
    assert.equal(await page.locator(".login-brand h1").innerText(), "Gallery");
    await page.waitForFunction(() => document.querySelector(".login-brand img").naturalWidth > 0);
    const favicon = await context.request.get(base + "/favicon.ico");
    assert.equal(favicon.status(), 200);
    assert.match(favicon.headers()["content-type"], /image\/x-icon/);
    assert.equal((await favicon.body()).readUInt16LE(2), 1);
    await page.screenshot({ path: path.join(reportDir, "login-brand.png"), fullPage: true, animations: "disabled" });
    record("public logo and multi-size favicon on login page");
    await page.getByLabel("用户名", { exact: true }).fill("browser-test");
    await page.getByLabel("密码", { exact: true }).fill(password + "-mistyped");
    const rejectedSignIn = page.waitForResponse(r => r.url() === base + "/api/login" && r.request().method() === "POST");
    await page.getByRole("button", { name: "登录", exact: true }).click();
    assert.equal((await rejectedSignIn).status(), 401);
    await page.getByRole("alert").filter({ hasText: "用户名或密码错误" }).waitFor();
    await page.locator('#password:focus[aria-describedby="login-error"]').waitFor();
    assert.equal(await page.getByLabel("密码", { exact: true }).inputValue(), "");
    assert.equal(await page.getByLabel("用户名", { exact: true }).inputValue(), "browser-test");
    await page.keyboard.insertText(password);
    await page.keyboard.press("Enter");
    await page.locator("#gallery-app").waitFor();
    record("login focuses the username first and lets users retry the password directly after rejection");
    await page.waitForFunction(() => document.querySelector(".brand-mark").naturalWidth > 0);
    assert.equal((await page.locator(".brand").innerText()).split("\n")[0].trim(), "Gallery");
    await assertTheme(page, "light");
    record("new session defaults to light even with dark system preference");
    await page.locator(".sidebar-bottom").getByRole("combobox", { name: "语言", exact: true }).selectOption("en");
    const languageSelect = page.getByRole("combobox", { name: "Language", exact: true });
    await languageSelect.waitFor();
    assert.equal(await languageSelect.inputValue(), "en");
    await page.getByRole("button", { name: "Cache usage", exact: true }).click();
    await page.locator("#dialog-content").getByText("Storage limit", { exact: true }).waitFor();
    assert.match(await page.locator("#dialog-content").innerText(), /video previews/);
    assert.doesNotMatch(await page.locator("#dialog-content").innerText(), /[一-龥]/);
    await page.locator("#dialog-submit").click();
    await page.getByRole("button", { name: "About Gallery", exact: true }).click();
    assert.match(await page.locator("#dialog-content").innerText(), /Search this folder/);
    await page.locator("#dialog-submit").click();
    await page.setViewportSize({ width: 825, height: 800 });
    const scope = page.getByRole("checkbox", { name: "Include subalbums" });
    await scope.check();
    const scopedSearch = page.getByRole("searchbox", { name: "Search this album and subalbums" });
    await scopedSearch.fill("海边");
    const searchBounds = await scopedSearch.boundingBox();
    assert.ok(searchBounds.width >= 160 && searchBounds.x + searchBounds.width <= (await scope.boundingBox()).x);
    await page.getByRole("button", { name: "More actions", exact: true }).click();
    await page.getByRole("menuitem", { name: "Select matches in the current album" }).waitFor();
    assert.ok(await page.locator("#context-menu").evaluate(menu => menu.getBoundingClientRect().right <= innerWidth));
    await page.keyboard.press("Escape");
    await page.getByRole("button", { name: "Clear search" }).click();
    assert.equal(await scopedSearch.inputValue(), "");
    assert.ok(await scopedSearch.evaluate(input => input === document.activeElement));
    await scope.uncheck();
    record("English cache details, shortcuts, search scope and menu labels fit a narrow desktop");
    await page.getByRole("article", { name: "说明.txt", exact: true }).getByRole("checkbox").check();
    await page.keyboard.press("Delete");
    const deleteDialog = page.getByRole("dialog", { name: "Delete items (1)" });
    await deleteDialog.waitFor();
    assert.match(await deleteDialog.innerText(), /move to the recycle bin/);
    assert.match(await deleteDialog.innerText(), /说明\.txt/);
    await deleteDialog.getByRole("button", { name: "Cancel" }).click();
    await page.locator("#clear-selection").click();
    record("the English delete dialog explains recovery and preserves the original filename");
    await page.setViewportSize({ width: 320, height: 720 });
    for (const name of ["说明.txt", "海边.png"]) {
      await page.getByRole("article", { name, exact: true }).getByRole("checkbox").check();
    }
    const pickBar = page.locator("#selection-toolbar");
    await pickBar.getByRole("button", { name: "Download ZIP", exact: true }).waitFor();
    assert.ok(await pickBar.evaluate(bar => bar.scrollWidth <= bar.clientWidth),
      "English multi-selection actions overflow on a 320px phone");
    await page.locator("#search").fill("海边");
    await page.locator("#selection-hidden").waitFor();
    await page.waitForFunction(() => {
      const height = document.getElementById("selection-toolbar").offsetHeight;
      return ["toast-region", "upload-panel"].every(id =>
        parseFloat(getComputedStyle(document.getElementById(id)).bottom) >= height + 7);
    });
    await page.locator("#clear-selection").click();
    await page.locator("#search").fill("");
    await page.locator("#sidebar-toggle").click();
    assert.ok((await languageSelect.boundingBox()).height >= 44);
    await page.setViewportSize({ width: 740, height: 320 });
    await page.locator("#session-link").scrollIntoViewIfNeeded();
    assert.ok(await page.locator("#session-link").evaluate(link => link.getBoundingClientRect().bottom <= innerHeight));
    await languageSelect.selectOption("zh");
    await page.waitForFunction(() => document.documentElement.lang === "zh");
    await page.setViewportSize({ width: 1440, height: 1000 });
    await page.locator(".sidebar-bottom").getByRole("combobox", { name: "语言", exact: true }).waitFor();
    record("desktop and phone switch languages from the sidebar and retain the choice after reload");
    const card = (name) => page.getByRole("article", { name, exact: true });
    async function logout(signInLabel = "登录") {
      const token = await page.evaluate(() => globalThis.__GALLERY__.session_token);
      let responseBody;
      // Save the real backend JSON before the app navigates away and Chrome
      // discards the old document's response body. Return it unchanged.
      await page.route(base + "/logout", async (route) => {
        const backendResponse = await route.fetch({ maxRedirects: 0 });
        responseBody = await backendResponse.json();
        await route.fulfill({ response: backendResponse });
      }, { times: 1 });
      const responsePromise = page.waitForResponse((r) => r.url() === base + "/logout");
      await page.locator("#session-link").click();
      const response = await responsePromise;
      assert.equal(response.request().method(), "POST");
      assert.equal(await response.request().headerValue("x-gallery-csrf"), token);
      assert.equal(response.status(), 200);
      assert.equal(responseBody.success, true);
      await page.getByRole("button", { name: signInLabel, exact: true }).waitFor();
      const session = await context.request.get(base + "/api/session");
      assert.equal((await session.json()).authenticated, false);
    }
    await card("说明.txt").waitFor();
    assert.equal(await page.locator("#folder-view").getByText("文件空间", { exact: true }).count(), 0);
    assert.doesNotMatch(await card("旅行照片").locator(".file-subtitle").innerText(), /— 项/);
    record("browser login and initial listing");
    const moreActions = page.locator("#more-button"), menuItems = page.getByRole("menuitem");
    await moreActions.click();
    await page.keyboard.press("ArrowDown");
    assert.equal(await menuItems.nth(1).evaluate(b => b === document.activeElement), true);
    await page.keyboard.press("End");
    assert.equal(await menuItems.last().evaluate(b => b === document.activeElement), true);
    await page.keyboard.press("ArrowDown");
    assert.equal(await menuItems.first().evaluate(b => b === document.activeElement), true);
    await page.keyboard.press("Escape");
    assert.equal(await moreActions.evaluate(b => b === document.activeElement), true);
    await moreActions.click();
    await moreActions.click();
    assert.equal(await page.getByRole("menu").isVisible(), false);
    await card("旅行照片").click();
    await card("01.png").getByRole("button", { name: "操作 01.png" }).click();
    await page.getByRole("menuitem", { name: "预览", exact: true }).waitFor();
    await page.goBack();
    await card("旅行照片").waitFor();
    assert.equal(await page.getByRole("menu").isVisible(), false);
    record("album menus follow keyboard navigation, restore focus and close on repeat taps or browser Back");
    await card("旅行照片").click();
    const firstPick = card("01.png").getByRole("checkbox");
    await page.mouse.move(1, 1);
    await card("01.png").focus();
    await page.keyboard.press("Tab");
    assert.ok(await firstPick.evaluate(input => input === document.activeElement &&
      getComputedStyle(input.closest("label")).opacity === "1"), "keyboard focus disappeared on the album checkbox");
    await firstPick.check();
    assert.ok(await firstPick.evaluate(input => input === document.activeElement));
    await page.keyboard.press("ControlOrMeta+a");
    assert.equal(await page.locator("#selection-count").textContent(), "已选 3 项");
    await page.keyboard.press("Delete");
    await page.getByRole("heading", { name: "删除 3 项", exact: true }).waitFor();
    await page.locator("#dialog-cancel").click();
    await firstPick.press("Escape");
    assert.equal(await page.locator("#selection-toolbar").isVisible(), false);
    await firstPick.press("Space");
    assert.ok(await firstPick.isChecked());
    await page.keyboard.press("F2");
    assert.equal(await page.locator("#dialog-content input").inputValue(), "01.png");
    await page.locator("#dialog-cancel").click();
    await firstPick.press("Escape");
    const searchField = page.locator("#search");
    await searchField.fill("png");
    await searchField.press("ControlOrMeta+a");
    assert.equal(await searchField.evaluate(input => input.value.slice(input.selectionStart, input.selectionEnd)), "png");
    assert.equal(await page.locator("#selection-toolbar").isVisible(), false);
    record("album shortcuts work with a focused photo checkbox and preserve native text selection in search");
    await firstPick.check();
    await searchField.fill("02.png");
    // Synthetic keys exercise the app even in browsers that clear search fields natively.
    await searchField.dispatchEvent("keydown", { key: "Escape", isComposing: true });
    assert.equal(await searchField.inputValue(), "02.png");
    await searchField.dispatchEvent("keydown", { key: "Escape" });
    assert.ok(await searchField.evaluate(input => !input.value && input === document.activeElement));
    assert.ok(await firstPick.isChecked());
    await firstPick.press("Escape");
    record("Escape clears the album query without losing picks or interrupting composition");
    // Hold the metadata response while the real file endpoint serves the image.
    let releaseMetadata;
    const metadataGate = new Promise(resolve => { releaseMetadata = resolve; });
    const metadataURL = base + "/api/file_metadata";
    await page.route(metadataURL, async route => {
      await metadataGate;
      await route.continue();
    }, { times: 1 });
    const requested = page.waitForRequest(metadataURL);
    try {
      await card("01.png").press("Enter");
      await requested;
      await page.waitForFunction(() => document.querySelector("#viewer-stage img")?.naturalWidth === 800);
      await page.keyboard.press("Space");
      await page.getByRole("button", { name: "暂停幻灯片", exact: true }).waitFor();
      await page.keyboard.press("Space");
      await page.getByRole("button", { name: "播放幻灯片", exact: true }).waitFor();
      record("Space starts and pauses slides immediately after opening a photo from the keyboard");
      const pickPhoto = page.getByRole("button", { name: "选择照片", pressed: false, exact: true });
      await pickPhoto.press("Space");
      await page.getByRole("button", { name: "取消选择照片", pressed: true, exact: true }).waitFor();
      await page.keyboard.press("Space");
      await pickPhoto.waitFor();
      assert.equal(await page.locator("#viewer-slideshow").getAttribute("data-icon"), "play");
      record("desktop keyboard can pick and unpick the displayed photo before metadata arrives");
      await page.getByRole("button", { name: "文件信息", exact: true }).click();
      assert.doesNotMatch(await page.locator("#viewer-info").innerText(), /800 × 400/);
    } finally {
      releaseMetadata();
    }
    await page.waitForFunction(() => document.querySelector("#viewer-info").innerText.includes("800 × 400"));
    await page.getByRole("button", { name: "文件信息", exact: true }).click();
    record("photo displays before metadata returns and details update in place");

    await page.getByRole("button", { name: "播放幻灯片", exact: true }).click();
    await page.waitForFunction(() => document.querySelector("#viewer-title").textContent !== "01.png");
    assert.equal(await page.locator("#viewer-title").innerText(), "03.png");
    await page.getByRole("button", { name: "暂停幻灯片", exact: true }).click();
    await page.locator("#viewer-prev").click();
    await page.getByRole("textbox", { name: "文本内容" }).waitFor();
    assert.equal(await page.getByRole("button", { name: "选择照片", exact: true }).count(), 0);
    assert.equal(await page.locator("#viewer-title").innerText(), "02.txt");
    await page.locator("#viewer-close").click();
    await page.goBack();
    await card("说明.txt").waitFor();
    record("slideshow skips text files while manual navigation can open them");
    await testViewerHistory({ browser, context, base, data, record });
    await testAlbumSession({ browser, base, data, password, record });
    await testViewerPhotos({ browser, context, base, data, record });
    await testVideoPlayback({ browser, context, base, data, record });
    await testPhotoSharing({ browser, context, base, data, password, record });
    await testSelectionFilter({ browser, context, base, data, password, record });
    await testEditorAlbumChange({ browser, context, base, data, record });
    await testSubalbumSearch({ browser, context, base, data, record });
    await testOrganizeAlbum({ browser, context, base, data, password, record });
    await testMagnetDownloads({ browser, context, base, data, password, record });
    // Different ports are different origins but the same site. Strict cookies
    // still accompany this navigation, so GET must leave the session intact.
    sameSiteServer = http.createServer((_request, response) => {
      response.setHeader("Content-Type", "text/html; charset=utf-8");
      response.end('<!doctype html><a href="' + base + '/logout">GET logout fixture</a>');
    });
    await new Promise((resolve, reject) => {
      sameSiteServer.once("error", reject);
      sameSiteServer.listen(0, "127.0.0.1", resolve);
    });
    const peerPage = await context.newPage();
    try {
      await peerPage.goto(`http://127.0.0.1:${sameSiteServer.address().port}`);
      const responsePromise = peerPage.waitForResponse((r) => r.url() === base + "/logout");
      await peerPage.getByRole("link", { name: "GET logout fixture" }).click();
      const response = await responsePromise;
      assert.equal(response.request().method(), "GET");
      assert.equal(await response.request().headerValue("sec-fetch-site"), "same-site");
      assert.match(await response.request().headerValue("cookie"), /(?:^|;\s*)gallery_session=/);
      assert.equal(response.status(), 405);
      assert.equal(response.headers().allow, "POST");
      const session = await context.request.get(base + "/api/session");
      const sessionData = await session.json();
      assert.equal(sessionData.authenticated, true);
      assert.equal(sessionData.username, "browser-test");
      await page.reload();
      await card("说明.txt").waitFor();
    } finally {
      await peerPage.close();
      await new Promise((resolve) => sameSiteServer.close(resolve));
      sameSiteServer = null;
    }
    record("same-site different-origin GET logout preserves authenticated session");
    // Drop only the CSRF header once to exercise an actual backend rejection.
    await page.route(base + "/logout", async (route) => {
      const headers = await route.request().allHeaders();
      delete headers["x-gallery-csrf"];
      await route.continue({ headers });
    }, { times: 1 });
    const rejectedLogout = page.waitForResponse((r) => r.url() === base + "/logout");
    await page.locator("#session-link").click();
    assert.equal((await rejectedLogout).status(), 403);
    await page.locator("#toast-region .toast.error").waitFor();
    await card("说明.txt").waitFor();
    assert.equal(new URL(page.url()).pathname, "/");
    const stillLoggedIn = await context.request.get(base + "/api/session");
    assert.equal((await stillLoggedIn.json()).authenticated, true);
    record("rejected logout shows error and preserves current page and session");
    await page.locator("#search").fill("海边");
    await page.waitForFunction(
      () => document.querySelectorAll(".file-card").length === 1,
    );
    assert.equal(await card("海边.png").count(), 1);
    await page.locator("#search").fill("");
    record("Unicode file search");
    for (const [label, css] of [
      ["列表", "list"],
      ["缩略列表", "image-list"],
      ["网格", "grid"],
      ["方块", "blocks"],
      ["横向瀑布流", "rows"],
      ["纵向瀑布流", "columns"],
    ]) {
      await page.locator("#layout-button").click();
      await page.getByRole("menuitem", { name: label, exact: true }).click();
      assert.match(
        await page.locator("#files").getAttribute("class"),
        new RegExp("layout-" + css + "(?: |$)"),
      );
    }
    record("six layout modes");
    const landscape = await browser.newPage({
      storageState: { cookies: await context.cookies(), origins: [] },
      hasTouch: true, viewport: { width: 844, height: 320 },
    });
    try {
      await landscape.goto(base);
      await landscape.locator("#files.layout-grid .file-card").first().waitFor();
      await landscape.locator("#layout-button").tap();
      const layouts = landscape.getByRole("menuitem");
      await layouts.first().waitFor();
      assert.ok(await layouts.evaluateAll(items => items.every(item => item.getBoundingClientRect().height >= 44)));
      await landscape.getByRole("menuitem", { name: "纵向瀑布流", exact: true }).tap();
      await landscape.locator("#files.layout-columns").waitFor();
      record("landscape touch menus keep 44px rows and the last layout is reachable");
    } finally {
      await landscape.close();
    }
    await page.locator("#sort").selectOption("size");
    await page.locator("#sort-direction").click();
    record("sorting controls");
    await page.locator("#theme-button").click();
    await assertTheme(page, "dark");
    const darkMode = page.getByRole("button", { name: "深色模式", exact: true });
    assert.equal(await darkMode.getAttribute("aria-pressed"), "true");
    await page.reload();
    await card("海边.png").waitFor();
    await assertTheme(page, "dark");
    assert.equal(await darkMode.getAttribute("aria-pressed"), "true");
    const darkIcon = await darkMode.locator("path").getAttribute("d");
    await page.screenshot({ path: path.join(reportDir, "album-dark.png"), fullPage: true, animations: "disabled" });
    await page.locator("#theme-button").click();
    assert.equal(await darkMode.getAttribute("aria-pressed"), "false");
    assert.notEqual(await darkMode.locator("path").getAttribute("d"), darkIcon);
    await page.reload();
    await card("海边.png").waitFor();
    await assertTheme(page, "light");
    record("manual theme choices persist after reload");
    await page.locator("#layout-button").click();
    await page.getByRole("menuitem", { name: "网格", exact: true }).click();
    await card("海边.png").click();
    await page.locator("#viewer-stage img").waitFor();
    await page.waitForFunction(
      () => document.querySelector("#viewer-stage img")?.naturalWidth > 0,
    );
    await page.getByRole("button", { name: "顺时针旋转", exact: true }).click();
    await page
      .getByRole("button", { name: "缩放 / 还原", exact: true })
      .click();
    await page.getByRole("button", { name: "文件信息", exact: true }).click();
    await page.locator("#viewer-info").waitFor();
    await page.screenshot({ path: path.join(reportDir, "album-viewer.png"), fullPage: true, animations: "disabled" });
    await page.locator("#viewer-close").click();
    record("image preview, zoom, rotation and information");
    await card("文档.pdf").click();
    await page.locator("#viewer-stage iframe").waitFor();
    await page.locator("#viewer-close").click();
    record("PDF viewer");
    for (const [name, tag] of [
      ["视频.mp4", "video"],
      ["音频.wav", "audio"],
    ]) {
      await card(name).click();
      await page.locator("#viewer-stage " + tag).waitFor();
      await page.waitForFunction(
        (tag) =>
          document.querySelector("#viewer-stage " + tag)?.readyState >= 1,
        tag,
      );
      const player = page.locator("#viewer-stage " + tag);
      await player.press("ArrowRight");
      await page.waitForFunction(tag => document.querySelector("#viewer-stage " + tag)?.currentTime > 0, tag);
      await player.press("ArrowLeft");
      await page.waitForFunction(tag => document.querySelector("#viewer-stage " + tag)?.currentTime === 0, tag);
      assert.equal(await page.locator("#viewer-title").textContent(), name);
      await page.locator("#viewer-close").click();
    }
    record("video and audio load and their focused controls seek in both directions without switching files");
    await card("说明.txt").click();
    await page
      .getByRole("textbox", { name: "文本内容" })
      .fill("Edited from browser\n中文内容");
    await page.getByRole("button", { name: "保存文本" }).click();
    await page.waitForFunction(() =>
      document
        .querySelector("#viewer-status")
        ?.textContent.startsWith("已保存"),
    );
    await page.locator("#viewer-close").click();
    assert.equal(
      await fs.readFile(path.join(data, "说明.txt"), "utf8"),
      "Edited from browser\n中文内容",
    );
    record("text editing persists to disk");
    await page.locator("#create-button").click();
    await page
      .getByRole("menuitem", { name: "新建文件夹", exact: true })
      .click();
    await page.locator("#dialog-content input").fill("浏览器新目录");
    await page.screenshot({ path: path.join(reportDir, "album-dialog.png"), fullPage: true, animations: "disabled" });
    await page.locator("#dialog-submit").click();
    await card("浏览器新目录").waitFor();
    record("create directory");
    await page.locator("#create-button").click();
    await page
      .getByRole("menuitem", { name: "新建文本文件", exact: true })
      .click();
    await page.keyboard.insertText("新建说明");
    assert.equal(await page.locator("#dialog-content input").inputValue(), "新建说明.txt");
    await page.locator("#dialog-submit").click();
    await page.getByRole("textbox", { name: "文本内容" }).fill("Created in UI");
    await page.getByRole("button", { name: "保存文本" }).click();
    await page.waitForFunction(() =>
      document
        .querySelector("#viewer-status")
        ?.textContent.startsWith("已保存"),
    );
    await page.locator("#viewer-close").click();
    assert.equal(
      await fs.readFile(path.join(data, "新建说明.txt"), "utf8"),
      "Created in UI",
    );
    record("create file and open editor");
    const [filePicker] = await Promise.all([
      page.waitForEvent("filechooser"), page.locator("#upload-button").click(),
    ]);
    assert.equal(filePicker.isMultiple(), true);
    await filePicker.setFiles({
      name: "上传记录.txt",
      mimeType: "text/plain",
      buffer: Buffer.from("upload fixture"),
    });
    await card("上传记录.txt").waitFor();
    assert.equal(
      await fs.readFile(path.join(data, "上传记录.txt"), "utf8"),
      "upload fixture",
    );
    await page.locator("#file-input").setInputFiles({
      name: "上传记录.txt", mimeType: "text/plain", buffer: Buffer.from("second upload"),
    });
    await page.locator("#upload-list").getByText("上传记录-2.txt", { exact: true }).waitFor();
    assert.equal(await fs.readFile(path.join(data, "上传记录-2.txt"), "utf8"), "second upload");
    assert.equal(await fs.readFile(path.join(data, "上传记录.txt"), "utf8"), "upload fixture");
    await page.locator("#upload-list").getByRole("button", { name: "上传记录-2.txt", exact: true }).click();
    await page.waitForFunction(() => document.querySelector("#viewer-stage textarea")?.value === "second upload");
    await page.locator("#viewer-close").click();
    await page.locator("#viewer").waitFor({ state: "hidden" });
    record("one click opens the multi-file picker and the numbered upload receipt previews the newly saved file");
    // Untrusted XML must remain a download even without a known active suffix.
    // The fixture has no external requests and only changes its own title.
    const documentMarker = "Gallery XML isolation marker";
    const xmlDocument =
      '<?xml version="1.0"?><html xmlns="http://www.w3.org/1999/xhtml">' +
      '<head><title>Local XML fixture</title></head><body>' +
      '<script>document.title="' + documentMarker + '";</script>' +
      "<p>Generated browser fixture</p></body></html>";
    for (const name of ["uploaded-document.unknown", "uploaded-document"]) {
      await page.locator("#file-input").setInputFiles({
        name,
        mimeType: "application/octet-stream",
        buffer: Buffer.from(xmlDocument),
      });
      await card(name).waitFor();
      assert.equal(await fs.readFile(path.join(data, name), "utf8"), xmlDocument);
      for (const route of [
        "/api/file?file=" + encodeURIComponent(name),
        "/" + encodeURIComponent(name),
      ]) {
        const response = await context.request.get(base + route);
        assert.equal(response.status(), 200);
        assert.match(response.headers()["content-disposition"], /^attachment;/);
        assert.equal(
          response.headers()["content-security-policy"],
          "sandbox; default-src 'none'",
        );
        assert.equal(response.headers()["x-content-type-options"], "nosniff");
        const documentPage = await context.newPage();
        try {
          const [download] = await Promise.all([
            documentPage.waitForEvent("download", { timeout: 10000 }),
            documentPage.goto(base + route).catch((error) => {
              assert.match(error.message, /Download is starting/);
            }),
          ]);
          assert.equal(download.suggestedFilename(), name);
          assert.equal(await fs.readFile(await download.path(), "utf8"), xmlDocument);
          assert.notEqual(await documentPage.title(), documentMarker);
          assert.equal(documentPage.url(), "about:blank");
        } finally {
          await documentPage.close();
        }
      }
    }
    record("uploaded XML with unknown or missing suffix downloads without executing");
    const uploadDir = path.join(temp, "批量上传");
    await fs.mkdir(uploadDir);
    await fs.mkdir(path.join(uploadDir, "子目录"));
    await fs.writeFile(
      path.join(uploadDir, "子目录", "层级.txt"),
      "folder upload",
    );
    await page.locator("#more-button").click();
    const [folderPicker] = await Promise.all([
      page.waitForEvent("filechooser"), page.getByRole("menuitem", { name: "上传文件夹" }).click(),
    ]);
    await folderPicker.setFiles(uploadDir);
    await card("批量上传").waitFor();
    await page.waitForFunction(() =>
      [...document.querySelectorAll(".upload-row-status")].every(
        (e) => e.textContent === "已完成",
      ),
    );
    assert.equal(
      await fs.readFile(
        path.join(data, "批量上传", "子目录", "层级.txt"),
        "utf8",
      ),
      "folder upload",
    );
    record("folder upload preserves nested paths");
    if (await page.locator("#upload-close").isVisible())
      await page.locator("#upload-close").click();
    await page.locator("#more-button").click();
    await page.getByRole("menuitem", { name: "查看上传队列" }).click();
    await page.locator("#upload-close").click();
    async function fileMenu(name, action) {
      if (await page.locator("#clear-selection").isVisible())
        await page.locator("#clear-selection").click();
      await card(name).click({ button: "right" });
      await page.getByRole("menuitem", { name: action, exact: true }).click();
    }
    await fileMenu("上传记录.txt", "重命名");
    await page.locator("#dialog-content input").press("Backspace");
    await page.locator("#dialog-submit").click();
    assert.equal(await page.locator("#dialog-content input").inputValue(), ".txt");
    assert.match(await page.locator("#dialog-content input").evaluate(input => input.validationMessage), /点开头/);
    await page.locator("#dialog-content input").fill("已重命名.txt");
    await page.locator("#dialog-submit").click();
    await card("已重命名.txt").waitFor();
    record("rename through context menu");
    const newPage = context.waitForEvent("page");
    await fileMenu("已重命名.txt", "在新窗口打开");
    const opened = await newPage;
    await opened.waitForLoadState();
    assert.equal(new URL(opened.url()).pathname, "/api/file");
    assert.equal(await opened.evaluate(() => window.opener === null), true);
    await opened.close();
    record("open file in isolated new window");
    const existingCopy = path.join(data, "浏览器新目录", "已重命名.txt");
    await fs.writeFile(existingCopy, "earlier album file");
    await fs.utimes(existingCopy, new Date(0), new Date(0));
    await fileMenu("已重命名.txt", "复制到…");
    await page.locator("#dialog-content input").fill("浏览器新目录");
    async function submitAndWaitForListing() {
      // Chromium can report an aborted request after the app has consumed
      // a stream. Wait for the app to finish rendering a successful listing.
      await Promise.all([
        page.waitForResponse(r => r.url().endsWith("/api/files_stream") && r.status() === 200),
        page.locator("#dialog-submit").click(),
      ]);
      await page.waitForFunction(() => !document.querySelector("#files").hasAttribute("aria-busy"));
      assert.ok(await page.locator("#directory-error").isHidden());
    }
    await submitAndWaitForListing();
    assert.equal(
      await fs.readFile(
        path.join(data, "浏览器新目录", "已重命名-2.txt"),
        "utf8",
      ),
      "upload fixture",
    );
    assert.equal(await fs.readFile(existingCopy, "utf8"), "earlier album file");
    record("copy to another album preserves both files when their names match");
    const folderDownload = page.waitForEvent("download");
    await fileMenu("浏览器新目录", "下载");
    const folderZip = await folderDownload;
    assert.equal(
      (await fs.readFile(await folderZip.path())).subarray(0, 2).toString(),
      "PK",
    );
    record("directory ZIP download with default configuration");
    await fileMenu("已重命名.txt", "压缩为 ZIP");
    await page.locator("#dialog-content input").fill("浏览器归档.zip");
    await page.locator("#dialog-submit").click();
    await card("浏览器归档.zip").waitFor();
    record("ZIP creation");
    await fileMenu("浏览器归档.zip", "解压到…");
    await page.locator("#dialog-content input").fill("旅行照片");
    await submitAndWaitForListing();
    assert.equal(
      await fs.readFile(path.join(data, "旅行照片", "已重命名.txt"), "utf8"),
      "upload fixture",
    );
    record("ZIP extraction to selected directory");
    await testSelectionDownload({ browser, context, base, data, record });
    await fileMenu("已重命名.txt", "删除");
    assert.match(await page.locator("#dialog-content").innerText(), /已重命名/);
    await page.locator("#dialog-submit").click();
    await card("已重命名.txt").waitFor({ state: "hidden" });
    record("itemized delete confirmation");
    await page.locator("#settings-button").click();
    await page.locator("#settings-editor").waitFor();
    const settings = JSON.parse(
      await page.locator("#settings-editor").inputValue(),
    );
    assert.equal(settings.allow_settings, true);
    const settingsViewport = page.viewportSize();
    await page.setViewportSize({ width: 320, height: 680 });
    await page.locator("#settings-users").getByText(longSettingsUser, { exact: true }).click();
    const settingsEditor = page.locator("#settings-editor");
    const originalUserSettings = await settingsEditor.inputValue();
    await settingsEditor.fill("{");
    await page.locator("#settings-save").focus();
    const settingsPosition = () => page.evaluate(() =>
      [window.scrollY, document.querySelector("#settings-dialog").scrollTop, document.activeElement.id]);
    const beforeError = await settingsPosition();
    await page.keyboard.press("Enter");
    const settingsError = page.locator("#settings-message.error");
    await settingsError.waitFor();
    assert.ok(await settingsError.evaluate(status => {
      const box = status.getBoundingClientRect(), pane = status.parentElement.getBoundingClientRect();
      return box.top >= pane.top - 1 && box.bottom <= pane.bottom + 1;
    }), "a wrapped username must not hide the settings error below the editor");
    assert.deepEqual(await settingsPosition(), beforeError);
    assert.equal(await settingsEditor.inputValue(), "{");
    await settingsEditor.fill(originalUserSettings);
    await page.locator("#settings-global").click();
    await page.setViewportSize(settingsViewport);
    record("a 320px settings error stays visible without moving focus or the surrounding page");
    // Deliver a response even after cancellation, as if it was already in flight.
    await page.evaluate(() => {
      const fetch = window.fetch;
      window.fetch = async (input, options) => {
        if (new URL(input, location.href).pathname !== "/api/tests") return fetch(input, options);
        window.fetch = fetch;
        await new Promise(resolve => { window.releaseDiagnostics = resolve; });
        return Response.json({ success: true });
      };
    });
    await page.locator("#settings-diagnostics").click();
    await page.locator("#dialog-content").getByRole("status").filter({ hasText: "正在加载…" }).waitFor();
    await page.keyboard.press("Escape");
    await page.locator("#settings-add-user").click();
    const draftName = page.locator("#dialog-content").getByLabel("用户名", { exact: true });
    await draftName.fill("draft-user");
    await page.evaluate(() => {
      window.releaseDiagnostics();
      delete window.releaseDiagnostics;
      return new Promise(resolve => requestAnimationFrame(resolve));
    });
    assert.equal(await page.locator("#dialog-title").innerText(), "添加用户");
    assert.equal(await draftName.inputValue(), "draft-user");
    assert.ok(await draftName.evaluate(input => document.activeElement === input));
    await page.locator("#dialog-cancel").click();
    record("late diagnostics cannot replace a new user form or steal focus");
    await page.route(base + "/api/tests", route =>
      route.fulfill({ status: 503, json: { error: "诊断暂时不可用" } }), { times: 1 });
    await page.locator("#settings-diagnostics").click();
    await page.locator("#dialog-content").getByText("诊断暂时不可用", { exact: true }).waitFor();
    await page.locator("#dialog-submit").click();
    record("diagnostics errors appear in the open dialog");
    await page.route(base + "/api/tests", route =>
      route.fulfill({ json: { summary: "diagnostic details" } }), { times: 1 });
    await page.locator("#settings-diagnostics").click();
    const diagnostics = page.locator("#dialog-content pre").filter({ hasText: "diagnostic details" });
    await diagnostics.waitFor();
    assert.ok(await diagnostics.evaluate(node => !node.closest('[role="status"],[aria-live]')));
    await page.locator("#dialog-submit").click();
    record("the diagnostics report stays outside the live status announcement");
    const cacheButton = page.locator("#settings-cache");
    const cacheURL = base + "/api/clean_cache";
    let cleanupRequests = 0, releaseFirstCleanup;
    const firstCleanup = new Promise(resolve => { releaseFirstCleanup = resolve; });
    await page.route(cacheURL, async route => {
      if (++cleanupRequests === 1) {
        await firstCleanup;
        await route.fulfill({ json: { removed: 2 } });
      } else await route.fulfill({ status: 503, json: { error: "暂时无法清理缓存" } });
    });
    await cacheButton.click();
    assert.ok(await cacheButton.isDisabled());
    assert.ok(await cacheButton.evaluate(node => Number(getComputedStyle(node).opacity) < 1));
    await page.locator("#settings-close").click();
    await page.locator("#more-button").click();
    const cacheAction = page.getByRole("menuitem", { name: "清理缓存", exact: true });
    assert.ok(await cacheAction.isDisabled());
    assert.ok(await cacheAction.evaluate(node => Number(getComputedStyle(node).opacity) < 1));
    await cacheAction.press("Enter");
    assert.ok(await cacheAction.isVisible());
    releaseFirstCleanup();
    await page.locator("#toast-region").getByText("已清理 2 个缓存文件", { exact: true }).waitFor();
    assert.ok(await cacheAction.isEnabled());
    assert.equal(cleanupRequests, 1);
    await cacheAction.click();
    await page.locator("#toast-region").getByText("暂时无法清理缓存", { exact: true }).waitFor();
    assert.equal(cleanupRequests, 2);
    await page.unroute(cacheURL);
    record("cache cleanup stays locked across settings and the menu and reports results after closing settings");
    record("administrator JSON settings");
    let settingsLoads = 0, releaseSettingsLoad;
    const settingsLoadGate = new Promise(resolve => { releaseSettingsLoad = resolve; });
    await page.route(base + "/api/settings", async route => {
      settingsLoads++;
      const response = await route.fetch(); assert.equal(response.status(), 200);
      await settingsLoadGate; await route.fulfill({response});
    });
    await page.locator("#settings-button").dblclick({delay:10});
    await page.waitForTimeout(50);
    assert.equal(settingsLoads, 1, "double opening must issue one settings load");
    releaseSettingsLoad(); await page.locator("#settings-editor").waitFor();
    assert.ok(await page.locator("#settings-save").isDisabled());
    const settingsDraft = JSON.stringify({...settings, slideshow_interval:8}, null, 2);
    await page.locator("#settings-editor").fill(settingsDraft);
    assert.ok(await page.locator("#settings-save").isEnabled());
    const settingsMessage = page.locator("#settings-dialog #settings-message");
    const checkCacheMessage = async (status, json, expected) => {
      await page.route(base + "/api/clean_cache", route => route.fulfill({status, json}), {times: 1});
      await cacheButton.click();
      await settingsMessage.filter({hasText: expected}).waitFor();
      assert.equal(await page.locator("#settings-editor").inputValue(), settingsDraft);
      assert.ok(await page.locator("#settings-save").isEnabled());
      return settingsMessage.evaluate(node => getComputedStyle(node).color);
    };
    const cacheErrorColor = await checkCacheMessage(500, {error: "清理失败，请重试"}, "清理失败，请重试");
    const cacheSuccessColor = await checkCacheMessage(200, {removed: 3}, "已清理 3 个缓存文件");
    assert.notEqual(cacheErrorColor, cacheSuccessColor);
    record("cache cleanup reports errors and successful retries inside settings without losing the draft");
    await page.locator("#settings-global").click();
    assert.equal(await page.locator("#form-dialog").isVisible(), false);
    assert.equal(await page.locator("#settings-editor").inputValue(), settingsDraft);
    record("clicking the active settings tab keeps its draft without prompting");
    await page.locator("#settings-button").evaluate(button => button.click());
    await page.waitForTimeout(50);
    assert.equal(settingsLoads, 1, "already open settings must not reload over a draft");
    assert.equal(await page.locator("#settings-editor").inputValue(), settingsDraft);
    await page.unroute(base + "/api/settings");
    record("duplicate settings opening cannot reload over an editable draft");
    const invalidSettings = {...settings, username: "x".repeat(101)};
    await page.locator("#settings-editor").fill(JSON.stringify(invalidSettings, null, 2));
    assert.equal(await page.evaluate(() => {
      const event = new Event("beforeunload", {cancelable:true});
      window.dispatchEvent(event); return event.defaultPrevented;
    }), true, "unsaved settings must warn before navigation");
    record("unsaved settings participate in navigation warnings");
    const holdSettings = async expectedStatus => {
      let fetchedResolve, releaseResolve;
      const fetched = new Promise(resolve => { fetchedResolve = resolve; });
      const release = new Promise(resolve => { releaseResolve = resolve; });
      let requests = 0;
      await page.route(base + "/api/settings", async route => {
        requests++;
        const response = await route.fetch();
        assert.equal(response.status(), expectedStatus);
        fetchedResolve(); await release; await route.fulfill({response});
      });
      return {fetched, release:releaseResolve, requests:() => requests};
    };
    let releaseCleanup;
    const cleanupGate = new Promise(resolve => { releaseCleanup = resolve; });
    await page.route(base + "/api/clean_cache", async route => {
      await cleanupGate;
      await route.fulfill({json: {removed: 5}});
    }, {times: 1});
    await cacheButton.click();
    await settingsMessage.filter({hasText: "正在清理缓存…"}).waitFor();
    assert.ok(await cacheButton.isDisabled());
    let settingsResponse = await holdSettings(400);
    await page.locator("#settings-save").click(); await settingsResponse.fetched;
    releaseCleanup();
    await page.waitForFunction(() => !document.querySelector("#settings-cache").hasAttribute("aria-busy"));
    assert.equal(await settingsMessage.innerText(), "正在保存设置…");
    assert.ok(await cacheButton.isDisabled());
    record("a late cleanup response cannot overwrite the settings save status or unlock controls");
    assert.equal(await page.locator("#settings-editor").isEditable(), false);
    assert.equal(await page.locator("#settings-add-user").isDisabled(), true);
    assert.equal(await page.locator("#settings-global").isDisabled(), true);
    assert.equal(await page.locator("#settings-close").isDisabled(), true);
    const submittedInvalid = await page.locator("#settings-editor").inputValue();
    await page.locator("#settings-editor").focus(); await page.keyboard.type("newer edits");
    assert.equal(await page.locator("#settings-editor").inputValue(), submittedInvalid);
    await page.keyboard.press("Escape");
    assert.equal(await page.locator("#settings-dialog").evaluate(node => node.open), true);
    await page.locator("#settings-save").evaluate(button => button.click());
    assert.equal(settingsResponse.requests(), 1, "save cannot be submitted twice while waiting");
    settingsResponse.release();
    await page.waitForFunction(() => !document.querySelector("#settings-editor").readOnly);
    assert.equal(await page.locator("#settings-save").isDisabled(), false);
    assert.ok(await cacheButton.isEnabled());
    assert.equal(await page.locator("#settings-close").isDisabled(), false);
    assert.equal(await page.locator("#settings-editor").inputValue(), submittedInvalid);
    await page.unroute(base + "/api/settings");
    record("failed settings save unlocks controls and preserves the submitted draft");

    const savedSettings = {...settings, slideshow_interval:7};
    await page.locator("#settings-editor").fill(JSON.stringify(savedSettings, null, 2));
    settingsResponse = await holdSettings(200);
    await page.locator("#settings-save").click(); await settingsResponse.fetched;
    assert.equal(await page.locator("#settings-editor").isEditable(), false);
    const submittedSettings = await page.locator("#settings-editor").inputValue();
    await page.locator("#settings-editor").focus(); await page.keyboard.type("newer edits");
    assert.equal(await page.locator("#settings-editor").inputValue(), submittedSettings);
    settingsResponse.release();
    await page.getByRole("button", {name:"登录", exact:true}).waitFor();
    await page.unroute(base + "/api/settings");
    await page.getByLabel("用户名", {exact:true}).fill("browser-test");
    await page.getByLabel("密码", {exact:true}).fill(password);
    await page.getByRole("button", {name:"登录", exact:true}).click();
    await page.locator("#gallery-app").waitFor();
    await page.locator("#settings-button").click();
    await page.locator("#settings-editor").waitFor();
    assert.equal(JSON.parse(await page.locator("#settings-editor").inputValue()).slideshow_interval, 7);
    await page.locator("#settings-close").click();
    record("successful settings save locks later edits through reload and persists the submitted snapshot");
    await page.locator("#settings-button").click();
    await page.locator("#settings-editor").waitFor();
    await page.locator("#settings-users").getByText("share-family", { exact: true }).click();
    const initialUser = await page.locator("#settings-editor").inputValue();
    const userDraft = JSON.stringify({ ...JSON.parse(initialUser), slideshow_interval: 9 }, null, 2);
    await page.locator("#settings-editor").fill(userDraft);
    await page.locator("#settings-rename-user").click();
    assert.equal(await page.locator("#dialog-submit").innerText(), "重命名并保存");
    await page.locator("#dialog-cancel").click();
    assert.equal(await page.locator("#settings-editor").inputValue(), userDraft);
    await page.locator("#settings-editor").fill(initialUser);
    assert.ok(await page.locator("#settings-save").isDisabled());
    record("settings save is disabled until edited and after restoring the original draft");
    await page.locator("#settings-global").click();
    record("renaming a user with pending edits explains the save and Cancel keeps the draft");
    const beforeAddingUser = await page.locator("#settings-editor").inputValue();
    const pendingSettings = JSON.stringify({...JSON.parse(beforeAddingUser), slideshow_interval:9}, null, 2);
    await page.locator("#settings-editor").fill(pendingSettings);
    await page.locator("#settings-add-user").click();
    await page.getByRole("heading", {name:"放弃未保存的设置", exact:true}).waitFor();
    await page.locator("#dialog-cancel").click();
    assert.equal(await page.locator("#settings-editor").inputValue(), pendingSettings);
    await page.locator("#settings-add-user").click();
    await page.getByRole("heading", {name:"放弃未保存的设置", exact:true}).waitFor();
    await page.locator("#dialog-submit").click();
    await page.getByRole("heading", {name:"添加用户", exact:true}).waitFor();
    await page.locator("#dialog-cancel").click();
    assert.equal(await page.locator("#settings-editor").inputValue(), beforeAddingUser);
    record("adding a user preserves an existing settings draft until explicit discard");
    // Simulate delayed zero-delay callbacks: opening a form must not later
    // steal focus from a field that the user has already chosen.
    await page.evaluate(() => {
      window.originalTimeoutForFocusTest = window.setTimeout;
      window.setTimeout = (callback, delay, ...args) =>
        window.originalTimeoutForFocusTest(callback, delay ? delay : 500, ...args);
    });
    await page.locator("#settings-add-user").click();
    await page
      .locator("#dialog-content")
      .getByLabel("用户名", { exact: true })
      .fill("readonly-browser");
    await page
      .locator("#dialog-content")
      .getByLabel("密码", { exact: true })
      .fill(password);
    await page
      .locator("#dialog-content")
      .getByLabel("用户目录（留空使用默认目录）", { exact: true })
      .fill("浏览器新目录");
    await page.waitForTimeout(550);
    assert(await page.locator("#dialog-content").getByLabel("用户目录（留空使用默认目录）", {exact:true}).evaluate(input => document.activeElement === input), "dialog opening stole focus from the chosen field");
    await page.evaluate(() => {
      window.setTimeout = window.originalTimeoutForFocusTest;
      delete window.originalTimeoutForFocusTest;
    });
    assert.equal(await page.locator("#dialog-content").getByLabel("用户名",{exact:true}).inputValue(),"readonly-browser");
    assert.equal(await page.locator("#dialog-content").getByLabel("密码",{exact:true}).inputValue(),password);
    const userRequest=page.waitForRequest(r=>r.url().endsWith("/api/settings") && r.postDataJSON()?.is_new===true);
    await page.locator("#dialog-submit").click();
    const createPayload=(await userRequest).postDataJSON();
    assert.equal(JSON.parse(createPayload.data).password,password,"created user's password changed before submission");
    await page.getByRole("button", { name: "登录", exact: true }).waitFor();
    await page.getByLabel("用户名", { exact: true }).fill("readonly-browser");
    await page.getByLabel("密码", { exact: true }).fill(password);
    await page.getByRole("button", { name: "登录", exact: true }).click();
    await card("已重命名.txt").waitFor();
    assert.equal(await page.locator("#upload-button").isVisible(), false);
    assert.equal(await page.locator("#settings-button").isVisible(), false);
    assert.equal(await card("说明.txt").count(), 0);
    record("create scoped read-only user and enforce UI permissions");
    await logout();
    await page.getByLabel("用户名", { exact: true }).fill("browser-test");
    await page.getByLabel("密码", { exact: true }).fill(password);
    await page.getByRole("button", { name: "登录", exact: true }).click();
    await card("说明.txt").waitFor();
    record("authenticated POST logout and subsequent login");
    await page.waitForFunction(
      () => document.querySelectorAll("#toast-region .toast").length === 0,
    );
    await page.screenshot({
      path: path.join(reportDir, "desktop.png"),
      fullPage: true,
      animations: "disabled",
    });
    await page.setViewportSize({ width: 390, height: 844 });
    await page.locator("#sidebar-toggle").click();
    await page
      .locator("#directory-tree")
      .getByText("浏览器新目录", { exact: true })
      .click();
    await page.waitForFunction(
      () =>
        document.querySelector("#folder-name")?.textContent === "浏览器新目录",
    );
    await card("已重命名.txt").waitFor();
    assert(
      await page.evaluate(
        () => document.documentElement.scrollWidth <= innerWidth + 1,
      ),
    );
    await page.waitForFunction(
      () =>
        document.querySelector("#sidebar").getBoundingClientRect().right <= 0,
    );
    await page.screenshot({
      path: path.join(reportDir, "mobile.png"),
      fullPage: true,
      animations: "disabled",
    });
    record("mobile navigation and viewport fit");
    await page.setViewportSize({ width: 1440, height: 1000 });
    await page.locator("#theme-button").click();
    await page.locator("#language-select").selectOption("en");
    await page.getByRole("button", { name: "Dark mode", pressed: true }).waitFor();
    await logout("Sign in");
    await page.getByRole("textbox", { name: "Username", exact: true }).waitFor();
    assert.ok(await page.getByLabel("Password", { exact: true }).isVisible());
    assert.equal(await page.locator("html").getAttribute("lang"), "en");
    await assertTheme(page, "dark");
    record("login retains the selected language, dark palette and browser theme color after logout");
    record("authenticated POST logout");
    assert.deepEqual(errors, []);
    assert.deepEqual(external, []);
    record("no JavaScript errors or external runtime requests");
    const fingerprint = spawnSync(
      "python3",
      [
        "-c",
        "import runpy; print(runpy.run_path('scripts/test-deployment.py')['source_fingerprint']())",
      ],
      { encoding: "utf8" },
    );
    assert.equal(fingerprint.status, 0);
    const binaryHash = crypto
      .createHash("sha256")
      .update(await fs.readFile(path.resolve(process.argv[2] || "bin/gallery")))
      .digest("hex");
    await fs.writeFile(
      path.join(reportDir, "ui.json"),
      JSON.stringify(
        {
          status: "passed",
          platform: os.platform() + "/" + os.arch(),
          timestamp: new Date().toISOString(),
          source_sha256: fingerprint.stdout.trim(),
          artifact_sha256: binaryHash,
          checks,
          check_count: checks.length,
        },
        null,
        2,
      ) + "\n",
    );
    console.log(`PASS ${checks.length} browser checks`);
  } catch (error) {
    if (page)
      await page
        .screenshot({
          path: path.join(reportDir, "ui-failure.png"),
          fullPage: true,
        })
        .catch(() => {});
    throw error;
  } finally {
    if (browser) await browser.close();
    if (sameSiteServer) await new Promise((resolve) => sameSiteServer.close(resolve));
    if (service) {
      service.kill("SIGTERM");
      await new Promise((r) => {
        service.once("exit", r);
        setTimeout(r, 5000).unref();
      });
    }
    await fs.rm(temp, { recursive: true, force: true });
  }
})().catch((error) => {
  console.error(error);
  process.exitCode = 1;
});
