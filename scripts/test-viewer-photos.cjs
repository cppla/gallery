const assert = require("node:assert/strict");
const fs = require("node:fs/promises");
const path = require("node:path");
const { execFileSync } = require("node:child_process");

function fixturePNG(width, height) {
  return execFileSync("python3", ["-c",
    "import runpy,sys; sys.stdout.buffer.write(runpy.run_path('scripts/test-deployment.py')['png'](int(sys.argv[1]),int(sys.argv[2])).ljust(4096,b'\\0'))",
    String(width), String(height)]);
}

async function checkPhotoDuringRefresh(page, base, data) {
  const dir = "浏览时刷新", name = "current.png", folder = path.join(data, dir), file = path.join(folder, name);
  await fs.mkdir(folder);
  const stamp = new Date("2020-01-01T00:00:00Z");
  await fs.writeFile(file, fixturePNG(120, 60)); await fs.utimes(file, stamp, stamp);
  await page.goto(base + "/?dir=" + encodeURIComponent(dir));
  const photo = page.locator("#viewer-stage > img:not(.watermark)");
  const viewer = page.locator("#viewer");
  const listing = url => url.pathname === "/api/files_stream";
  const originals = [];
  page.on("request", request => {
    const url = new URL(request.url());
    if (url.pathname === "/api/file" && url.searchParams.get("file") === dir + "/" + name &&
        !url.searchParams.has("resize")) originals.push(url.href);
  });
  async function refreshWhileViewing(change, width) {
    let release;
    const gate = new Promise(resolve => { release = resolve; });
    await page.route(listing, async route => { await gate; await route.continue(); }, {times:1});
    const pending = page.waitForRequest(request => listing(new URL(request.url())));
    await page.locator("#more-button").click();
    await page.getByRole("menuitem", {name:"刷新当前目录", exact:true}).click();
    await pending;
    const response = page.waitForResponse(r => listing(new URL(r.url())) && r.status() === 200);
    let before;
    try {
      await page.getByRole("article", {name, exact:true}).click();
      await page.waitForFunction(expected => document.querySelector("#viewer-stage > img:not(.watermark)")?.naturalWidth === expected, width);
      await page.waitForFunction(() => document.querySelector("#viewer-info").textContent.includes(" × "));
      before = originals.length;
      await change();
    } finally { release(); }
    // Check Gallery consumed the stream. Chromium's headless shell can leave
    // response.finished() pending after the directory has already rendered.
    await response;
    await page.waitForFunction(() => !document.querySelector("#files").hasAttribute("aria-busy"));
    return before;
  }
  const before = await refreshWhileViewing(async () => {}, 120);
  assert.equal(originals.length, before, "an unchanged open photo does not restart its download after a directory refresh");
  await page.locator("#viewer-close").click(); await viewer.waitFor({state:"hidden"});
  await refreshWhileViewing(async () => {
    const replacement = path.join(data, "new-photo.tmp");
    await fs.writeFile(replacement, fixturePNG(60, 120)); await fs.utimes(replacement, stamp, stamp);
    await fs.rename(replacement, file);
  }, 120);
  await page.waitForFunction(() => document.querySelector("#viewer-stage > img:not(.watermark)")?.naturalWidth === 60 &&
    document.querySelector("#viewer-info").textContent.includes("60 × 120"));
  assert.equal(await photo.evaluate(img => img.naturalHeight), 120);
  await page.locator("#viewer-close").click(); await viewer.waitFor({state:"hidden"});
  await refreshWhileViewing(() => fs.unlink(file), 60);
  await viewer.waitFor({state:"hidden"});
  assert.equal(await page.getByRole("article", {name, exact:true}).count(), 0);
}

module.exports = async function testViewerPhotos({ browser, context, base, data, record }) {
  const dir = "触屏看图";
  const album = path.join(data, dir);
  await fs.mkdir(album);
  for (const name of ["01.png", "03.png"])
    await fs.copyFile(path.join(data, "海边.png"), path.join(album, name));
  execFileSync("ffmpeg", [
    "-loglevel", "error", "-f", "lavfi", "-i", "color=c=blue:s=1200x2400:d=1",
    "-frames:v", "1", "-threads", "1", "-pix_fmt", "rgb24", path.join(album, "02.tiff"),
  ]);
  await fs.copyFile(path.join(album, "02.tiff"), path.join(album, "04.tiff"));
  const mobile = await browser.newContext({
    storageState: await context.storageState(), viewport: { width: 390, height: 844 },
    isMobile: true, hasTouch: true,
  });
  try {
    const page = await mobile.newPage();
    await checkPhotoDuringRefresh(page, base, data);
    record("an album refresh keeps an unchanged open photo, updates a same-size same-date replacement and closes a removed photo");
    const cdp = await mobile.newCDPSession(page);
    const viewerTitle = () => page.locator("#viewer-title").innerText();
    const play = page.getByRole("button", { name: "播放幻灯片", exact: true });
    const pause = page.getByRole("button", { name: "暂停幻灯片", exact: true });
    const photo = page.locator("#viewer-stage > img:not(.watermark)");
    const touch = (type, touchPoints) => cdp.send("Input.dispatchTouchEvent", { type, touchPoints });
    async function swipe(dx, dy, inMargin = false) {
      const area = await page.locator("#viewer-stage").boundingBox();
      const x = area.x + area.width / 2;
      const y = inMargin ? area.y + 20 : area.y + area.height / 2;
      await cdp.send("Input.dispatchTouchEvent", { type: "touchStart", touchPoints: [{ x, y }] });
      for (let i = 1; i <= 4; i++) {
        await cdp.send("Input.dispatchTouchEvent", {
          type: "touchMove", touchPoints: [{ x: x + dx * i / 4, y: y + dy * i / 4 }],
        });
      }
      await cdp.send("Input.dispatchTouchEvent", { type: "touchEnd", touchPoints: [] });
    }
    await page.goto(base + "/?dir=" + encodeURIComponent(dir));
    const tiffCard = page.getByRole("article", { name: "02.tiff", exact: true });
    await tiffCard.locator(".file-preview img:visible").waitFor();
    assert.equal(await tiffCard.locator(".file-preview img").evaluate(img => img.naturalHeight), 320);
    const nextCard = page.getByRole("article", { name: "03.png", exact: true });
    await nextCard.locator(".file-preview img:visible").waitFor();
    const belongsTo = (url, name, resize) => url.pathname === "/api/file" &&
      url.searchParams.get("file") === dir + "/" + name && url.searchParams.get("resize") === resize;
    const held = new Map();
    const isLarge = url => belongsTo(url, "02.tiff", "2048") || belongsTo(url, "03.png", null);
    await page.route(isLarge, route => held.set(new URL(route.request().url()).searchParams.get("file"), route));
    await Promise.all([
      page.waitForRequest(r => belongsTo(new URL(r.url()), "02.tiff", "2048")),
      tiffCard.locator(".file-preview").tap(),
    ]);
    const preview = page.locator("#viewer-stage canvas.photo-placeholder");
    await preview.waitFor();
    assert.deepEqual(await preview.evaluate(c => [c.width, c.height]), [160, 320]);
    assert.equal(await photo.evaluate(img => img.naturalWidth), 0);
    const rotate = page.getByRole("button", { name: "顺时针旋转", exact: true });
    await rotate.tap();
    await page.waitForFunction(() => {
      const stage = document.getElementById("viewer-stage");
      const canvas = stage.querySelector(".photo-placeholder");
      const rect = canvas.getBoundingClientRect();
      return canvas.clientWidth === stage.clientHeight &&
        Math.abs(rect.width - stage.clientWidth) < 1 && Math.abs(rect.height - stage.clientHeight) < 1;
    });
    await Promise.all([
      page.waitForRequest(r => belongsTo(new URL(r.url()), "03.png", null)),
      page.locator("#viewer-next").tap(),
    ]);
    assert.equal(await viewerTitle(), "03.png");
    await held.get(dir + "/02.tiff").continue();
    assert.deepEqual(await preview.evaluate(c => [c.width, c.height]), [320, 160]);
    await held.get(dir + "/03.png").continue();
    await page.unroute(isLarge);
    await page.waitForFunction(() => document.querySelector("#viewer-stage img")?.naturalWidth === 800);
    await preview.waitFor({ state: "detached" });
    record("a slow photo displays its decoded thumbnail immediately and a rapid flip replaces it with the next photo's own thumbnail and full image");

    await page.locator("#viewer-prev").tap();
    await page.waitForFunction(() => document.querySelector("#viewer-stage img")?.naturalHeight === 2048);
    assert.equal(await photo.evaluate(img => img.naturalWidth), 1024);
    record("a portrait TIFF opens at 1024×2048 while its gallery thumbnail stays at 160×320");

    const pick = page.locator("#viewer-select");
    for (const viewport of [{ width: 320, height: 640 }, { width: 844, height: 390 }, { width: 390, height: 844 }]) {
      await page.setViewportSize(viewport);
      await page.waitForFunction(({ width, height }) => innerWidth === width && innerHeight === height, viewport);
      // Compare the stage and controls in the same layout frame on rotation.
      const [stage, ...controls] = await page.evaluate(() =>
        ["viewer-stage", "viewer-select", "viewer-prev", "viewer-next"].map(id =>
          document.getElementById(id).getBoundingClientRect().toJSON()));
      for (const box of controls) {
        assert.ok(box.y >= stage.y + stage.height - 1 && box.y + box.height <= viewport.height);
        assert.ok(box.x >= 0 && box.x + box.width <= viewport.width && box.width >= 44 && box.height >= 44);
      }
    }
    await pick.tap();
    assert.equal(await pick.getAttribute("aria-pressed"), "true");
    await page.locator("#viewer-next").tap();
    assert.equal(await viewerTitle(), "03.png");
    await page.locator("#viewer-prev").tap();
    assert.equal(await pick.getAttribute("aria-pressed"), "true");
    await pick.tap();
    await page.waitForFunction(() => document.querySelector("#viewer-stage img")?.naturalHeight === 2048);
    record("phone portrait and landscape layouts keep 44px navigation and selection targets entirely outside the photo");

    const zoom = page.getByRole("button", { name: "缩放 / 还原", exact: true });
    async function expectPortraitFit(turned, zoom = 1) {
      await page.waitForFunction(([turned, zoom]) => {
        const stage = document.getElementById("viewer-stage").getBoundingClientRect();
        const img = document.querySelector("#viewer-stage > img").getBoundingClientRect();
        const ratio = turned ? 2 : 0.5;
        const width = Math.min(stage.width, stage.height * ratio) * zoom;
        return Math.abs(img.width - width) < 1 && Math.abs(img.height - width / ratio) < 1 &&
          Math.abs(img.x + img.width / 2 - stage.x - stage.width / 2) < 1 &&
          Math.abs(img.y + img.height / 2 - stage.y - stage.height / 2) < 1;
      }, [turned, zoom]);
    }
    await rotate.tap();
    await expectPortraitFit(true);
    await page.setViewportSize({ width: 844, height: 390 });
    await expectPortraitFit(true);
    await page.setViewportSize({ width: 390, height: 844 });
    await zoom.tap();
    await expectPortraitFit(true, 2);
    await zoom.tap();
    await expectPortraitFit(true);
    for (const turned of [false, true, false]) {
      await rotate.tap();
      await expectPortraitFit(turned);
    }
    assert.match(await photo.evaluate(img => img.style.transform), /rotate\(360deg\)/);
    assert.match(await page.locator("#viewer-status").textContent(), / · 0° · /);
    record("rotation fits the entire portrait at each quarter turn, after a screen rotation and after zooming back out");

    await swipe(-90, 5);
    assert.equal(await viewerTitle(), "03.png");
    await page.waitForFunction(() => document.querySelector("#viewer-stage img")?.naturalWidth > 0);
    for (const width of [320, 430, 390]) {
      await page.setViewportSize({ width, height: 844 });
      assert.equal((await photo.boundingBox()).width, width);
      const controls = page.locator("#viewer-tools > button:visible, #viewer-close");
      for (const button of await controls.all()) {
        const box = await button.boundingBox();
        assert.ok(box.x >= 0 && box.x + box.width <= width && box.width >= 44 && box.height >= 44);
      }
    }
    record("mobile photos fill 320px, 390px and 430px screens with all photo controls reachable");

    const fit = await photo.boundingBox();
    const x = 135, y = Math.round(fit.y + fit.height / 3);
    async function expectZoomAt(scale) {
      await page.waitForFunction(({ fit, x, y, scale }) => {
        const rect = document.querySelector("#viewer-stage > img").getBoundingClientRect();
        return Math.abs(rect.width - fit.width * scale) < 1 &&
          Math.abs(rect.x + (x - fit.x) * scale - x) < 1 &&
          Math.abs(rect.y + (y - fit.y) * scale - y) < 1;
      }, { fit, x, y, scale });
    }
    async function doubleTap() {
      await page.touchscreen.tap(x, y);
      await page.touchscreen.tap(x, y);
    }
    await doubleTap();
    await expectZoomAt(2);
    await doubleTap();
    await expectZoomAt(1);
    await page.mouse.move(x, y);
    await page.mouse.wheel(0, -80);
    await expectZoomAt(1.1);
    await page.mouse.wheel(0, 80);
    await expectZoomAt(1);
    await page.mouse.dblclick(x, y);
    await expectZoomAt(2);
    await page.mouse.dblclick(x, y);
    await expectZoomAt(1);
    assert.equal(await viewerTitle(), "03.png");
    record("wheel zoom returns to fit without drift and double-click zooms in at the same detail");
    const pair = (centerX, centerY, radius) => [
      { id: 1, x: centerX - radius, y: centerY }, { id: 2, x: centerX + radius, y: centerY },
    ];
    await play.tap();
    await touch("touchStart", pair(x, y, 25));
    await play.waitFor();
    await touch("touchMove", pair(x + 12, y + 6, 50));
    const enlarged = await photo.boundingBox();
    assert.ok(Math.abs(enlarged.width - fit.width * 2) < 1);
    assert.ok(Math.abs(enlarged.x + (x - fit.x) * 2 - (x + 12)) < 1);
    assert.ok(Math.abs(enlarged.y + (y - fit.y) * 2 - (y + 6)) < 1);
    assert.equal(await page.evaluate(() => visualViewport.scale), 1);
    await touch("touchEnd", [pair(x + 12, y + 6, 50)[1]]);
    await touch("touchMove", [{ id: 1, x: x + 12 - 50 - 55, y: y + 6 + 12 }]);
    await touch("touchEnd", []);
    const dragged = await photo.boundingBox();
    assert.ok(Math.abs(dragged.x - enlarged.x + 55) < 1);
    assert.ok(Math.abs(dragged.y - enlarged.y - 12) < 1);
    await touch("touchStart", pair(x, y, 50));
    await touch("touchMove", pair(x, y, 20));
    // Drop the second contact, then move the remaining one far enough for a swipe.
    await touch("touchEnd", [pair(x, y, 20)[1]]);
    await touch("touchMove", [{ id: 1, x: x + 75, y }]);
    await touch("touchEnd", []);
    assert.equal(await viewerTitle(), "03.png");
    assert.deepEqual(await photo.boundingBox(), fit);
    record("two touch contacts zoom at their moving midpoint, pan, and return to fit without changing photos");

    await swipe(8, 90);
    await swipe(-15, 0);
    assert.equal(await viewerTitle(), "03.png");
    await play.tap();
    await page.getByRole("button", { name: "缩放 / 还原" }).tap();
    await play.waitFor();
    const beforePan = await photo.evaluate(img => img.style.transform);
    await swipe(-70, 10);
    assert.notEqual(await photo.evaluate(img => img.style.transform), beforePan);
    assert.equal(await viewerTitle(), "03.png");
    // Drag repeatedly in one direction, as when inspecting a corner of the photo.
    for (const direction of [-1, 1]) {
      for (let i = 0; i < 4; i++) await swipe(150 * direction, 210 * direction);
      const area = await page.locator("#viewer-stage").boundingBox();
      const image = await photo.boundingBox();
      // The wider image stops at its edge. Its shorter dimension stays visible in full.
      const edge = direction < 0 ? image.x + image.width - (area.x + area.width) : image.x - area.x;
      assert.ok(Math.abs(edge) < 1, "panning stops at the photo's horizontal edge");
      assert.ok(image.y >= area.y - 1 && image.y + image.height <= area.y + area.height + 1,
        "a short photo cannot be dragged off the screen");
    }
    await page.setViewportSize({ width: 844, height: 390 });
    await page.waitForFunction(() => {
      const stage = document.getElementById("viewer-stage").getBoundingClientRect();
      const img = document.querySelector("#viewer-stage > img").getBoundingClientRect();
      const overlap = (a, b, c, d) => Math.min(b, d) - Math.max(a, c);
      return stage.width > stage.height &&
        overlap(img.left, img.right, stage.left, stage.right) >= Math.min(img.width, stage.width) - 1 &&
        overlap(img.top, img.bottom, stage.top, stage.bottom) >= Math.min(img.height, stage.height) - 1;
    });
    await page.setViewportSize({ width: 390, height: 844 });
    record("a zoomed photo stays within panning bounds after repeated touch drags and a screen rotation");
    // Tap immediately after the pan. A native fling used to swallow this tap on Linux.
    await zoom.tap();
    await page.waitForFunction(width => {
      const image = document.querySelector("#viewer-stage > img");
      return image && Math.abs(image.getBoundingClientRect().width - width) < 1;
    }, fit.width);
    await swipe(100, 0, true);
    assert.equal(await viewerTitle(), "02.tiff");
    record("mobile photos swipe both ways, ignore vertical and short touches, and pan while zoomed");

    const info = page.getByRole("button", { name: "文件信息", exact: true });
    await play.tap();
    await info.tap();
    await play.waitFor();
    await page.locator("#viewer-info").waitFor();
    // Cover one full slideshow interval while the user is reading the details.
    await page.evaluate(() => new Promise(resolve =>
      setTimeout(resolve, Math.max(2, Number(window.__GALLERY__.slideshow_interval) || 5) * 1000 + 100)));
    assert.equal(await viewerTitle(), "02.tiff");
    await info.tap();
    await play.tap();
    await page.evaluate(() => Object.defineProperty(navigator, "share", { configurable: true,
      value: () => new Promise(resolve => { window.finishPhotoShare = resolve; }),
    }));
    await page.getByRole("button", { name: "分享这张照片", exact: true }).tap();
    await play.waitFor();
    await page.evaluate(() => window.finishPhotoShare());
    await play.tap();
    await page.waitForFunction(() => document.getElementById("viewer-title").textContent === "03.png");
    await pause.tap();
    record("inspecting a photo by pinch, zoom, info or sharing pauses the slideshow until Play is tapped again");

    await page.locator("#viewer-close").tap();
    await page.locator("#viewer").waitFor({ state: "hidden" });
    await page.route("**/api/file?**", route => {
      const query = new URL(route.request().url()).searchParams;
      if (query.get("file") === dir + "/04.tiff" && query.get("resize") === "2048")
        return route.fulfill({ status: 422, body: "Image exceeds configured memory limit" });
      return route.continue();
    });
    await page.getByRole("article", { name: "04.tiff", exact: true }).locator(".file-preview").tap();
    await page.waitForFunction(() => document.querySelector("#viewer-stage img")?.naturalHeight === 480);
    record("a converted photo can still open when the decoder cannot generate the large preview");

    await page.locator("#viewer-close").tap();
    await page.locator("#viewer").waitFor({ state: "hidden" });
    await page.locator("#layout-button").tap();
    await page.getByRole("menuitem", { name: "列表", exact: true }).tap();
    const single = url => belongsTo(url, "01.png", null);
    let pending;
    await page.route(single, route => { pending = route; });
    await Promise.all([
      page.waitForRequest(r => single(new URL(r.url()))),
      page.getByRole("article", { name: "01.png", exact: true }).tap(),
    ]);
    await page.getByText("正在加载照片…", { exact: true }).waitFor();
    await play.tap();
    // The image disappears mid-gesture. Lift over the toolbar, outside the stage.
    const pendingBox = await photo.boundingBox();
    const drag = { x: pendingBox.x + pendingBox.width / 2, y: pendingBox.y + pendingBox.height / 2 };
    await touch("touchStart", [drag]);
    await touch("touchMove", [{ x: drag.x, y: drag.y - 20 }]);
    assert.equal(await page.locator("#viewer-stage.photo-gesture").count(), 1);
    await pending.fulfill({ status: 404 });
    await page.locator("#viewer-stage .unsupported").waitFor();
    await touch("touchMove", [{ x: drag.x, y: pendingBox.y - 20 }]);
    await touch("touchEnd", []);
    assert.equal(await page.locator("#viewer-stage.photo-gesture").count(), 0);
    assert.equal(await page.locator("#viewer-stage .viewer-loading").count(), 0);
    await page.waitForFunction(() => document.getElementById("viewer-title").textContent === "02.tiff");
    await pause.tap();
    record("a failed photo replaces its loading feedback with an error and the slideshow continues to the next photo");

    await page.locator("#viewer-next").tap();
    await page.waitForFunction(() => document.querySelector("#viewer-stage > img")?.naturalWidth > 0);
    const viewer = page.locator("#viewer");
    const startingPhoto = await viewerTitle();
    for (const modifier of ["altKey", "metaKey", "ctrlKey", "shiftKey"]) {
      // Probe whether Gallery cancels the event without invoking an OS-specific shortcut.
      assert.ok(await viewer.evaluate((el, modifier) => el.dispatchEvent(new KeyboardEvent("keydown", {
        key: "ArrowLeft", [modifier]: true, bubbles: true, cancelable: true,
      })), modifier));
    }
    assert.equal(await viewerTitle(), startingPhoto);
    await viewer.press("ArrowLeft");
    assert.notEqual(await viewerTitle(), startingPhoto);
    await viewer.press("ArrowRight");
    assert.equal(await viewerTitle(), startingPhoto);
    record("unmodified arrow keys flip photos and browser or system key combinations stay available");
    await info.focus();
    await page.keyboard.press("Space");
    assert.equal(await page.locator("#viewer-info").isVisible(), true);
    assert.equal(await play.isVisible(), true);
    await page.keyboard.press("Space");
    assert.equal(await page.locator("#viewer-info").isVisible(), false);
    await zoom.focus();
    await page.keyboard.press("Space");
    assert.match(await photo.getAttribute("style"), /scale\(2\)/);
    await page.keyboard.press("Space");
    assert.match(await photo.getAttribute("style"), /scale\(1\)/);
    assert.equal(await play.isVisible(), true);
    await page.locator("#viewer").focus();
    await page.keyboard.press("Space");
    await pause.waitFor();
    await pause.focus();
    await page.keyboard.press("Space");
    await play.waitFor();
    await page.locator("#viewer-close").focus();
    await page.keyboard.press("Space");
    await page.locator("#viewer").waitFor({ state: "hidden" });
    record("Space activates the focused photo control and still toggles the slideshow from the preview");

    // Hold the original longer than the play interval, independently of the album thumbnails.
    const interval = await page.evaluate(() => Math.max(2, Number(window.__GALLERY__.slideshow_interval) || 5) * 1000);
    await page.clock.install({ time: new Date("2026-01-01T12:00:00Z") });
    await page.clock.pauseAt(new Date("2026-01-01T12:01:00Z"));
    await Promise.all([
      page.waitForRequest(r => single(new URL(r.url()))),
      page.getByRole("article", { name: "01.png", exact: true }).tap(),
    ]);
    await play.tap();
    await page.clock.fastForward(interval * 2);
    assert.equal(await viewerTitle(), "01.png", "the slideshow waits for the slow original");
    await pending.continue();
    await page.locator("#viewer-stage > img:not(.photo-pending)").waitFor();
    await page.clock.fastForward(interval - 1);
    assert.equal(await viewerTitle(), "01.png", "the decoded photo gets its full viewing interval");
    await page.clock.fastForward(1);
    assert.equal(await viewerTitle(), "02.tiff");
    record("a slideshow waits for a slow photo and shows it for the full play interval");

    await page.unroute(single);
    await page.locator("#viewer-stage > img:not(.photo-pending)").waitFor();
    const slideArea = await photo.boundingBox();
    const finger = { x: slideArea.x + slideArea.width / 2, y: slideArea.y + slideArea.height / 2 };
    await page.clock.fastForward(interval - 1);
    await touch("touchStart", [finger]);
    await page.clock.fastForward(1);
    assert.equal(await viewerTitle(), "02.tiff", "the timer must not change the photo underneath a swipe");
    await touch("touchMove", [{ ...finger, x: finger.x + 80 }]);
    await touch("touchEnd", []);
    assert.equal(await viewerTitle(), "01.png", "swiping right goes back exactly one photo");
    await page.locator("#viewer-stage > img:not(.photo-pending)").waitFor();
    await page.clock.fastForward(interval);
    assert.equal(await viewerTitle(), "02.tiff", "automatic playback resumes on the displayed photo");
    record("a phone can swipe backwards across a slideshow tick without losing the gesture or skipping a photo");

    await page.locator("#viewer-stage > img:not(.photo-pending)").waitFor();
    const pickBox = await pick.boundingBox();
    await page.clock.fastForward(interval - 1);
    await touch("touchStart", [{ x: pickBox.x + pickBox.width / 2, y: pickBox.y + pickBox.height / 2 }]);
    await page.clock.fastForward(1);
    await touch("touchEnd", []);
    assert.equal(await viewerTitle(), "02.tiff");
    assert.equal(await pick.getAttribute("aria-pressed"), "true");
    await play.tap();
    await pick.focus();
    await page.clock.fastForward(interval - 1);
    await page.keyboard.down("Space");
    await page.clock.fastForward(1);
    await page.keyboard.up("Space");
    assert.equal(await viewerTitle(), "02.tiff");
    assert.equal(await pick.getAttribute("aria-pressed"), "false");
    assert.ok(await play.isVisible());
    record("holding Select across a slideshow tick by touch or Space acts on the photo that was visible when pressed");

    await page.clock.resume();
    await page.locator("#viewer-close").tap();
    await page.locator("#viewer").waitFor({ state: "hidden" });
    const broken = "05-damaged.jpg";
    await fs.writeFile(path.join(album, broken), "incomplete JPEG");
    await page.reload();
    await page.getByRole("article", { name: broken, exact: true }).tap();
    const unavailable = page.locator("#viewer-stage .unsupported");
    await unavailable.waitFor();
    const [original] = await Promise.all([
      page.waitForEvent("download"), unavailable.getByRole("button", { name: "下载原文件" }).tap(),
    ]);
    assert.equal(original.suggestedFilename(), broken);
    assert.equal(await fs.readFile(await original.path(), "utf8"), "incomplete JPEG");
    await swipe(-100, 0, true);
    assert.equal(await viewerTitle(), "01.png");
    await swipe(100, 0, true);
    await unavailable.waitFor();
    await page.evaluate(() => {
      document.addEventListener("touchmove", event => { window.photoSwipeHandled = event.defaultPrevented; },
        { once: true, passive: true });
    });
    await swipe(100, 0, true);
    assert.equal(await page.evaluate(() => window.photoSwipeHandled), true,
      "photo swipe must suppress a native fling before the next toolbar tap");
    assert.equal(await viewerTitle(), "04.tiff");
    assert.ok(await zoom.isEnabled());
    assert.ok(await rotate.isEnabled());
    record("a damaged photo keeps its original download and supports swiping forward and back on mobile");

    await page.setViewportSize({ width: 320, height: 640 });
    await info.tap();
    const details = page.locator("#viewer-info");
    await details.getByText("04.tiff", { exact: true }).waitFor();
    const stage = page.locator("#viewer-stage");
    const portrait = await stage.boundingBox();
    assert.ok((await details.boundingBox()).y >= portrait.y + portrait.height - 1);
    await page.locator("#viewer-next").tap();
    await details.getByText(broken, { exact: true }).waitFor();
    await page.setViewportSize({ width: 740, height: 360 });
    const landscape = await stage.boundingBox();
    assert.ok((await details.boundingBox()).x >= landscape.x + landscape.width - 1);
    await page.locator("#viewer-prev").tap();
    await details.getByText("04.tiff", { exact: true }).waitFor();
    await page.locator("#viewer-close").tap();
    await viewer.waitFor({ state: "hidden" });
    await page.getByRole("article", { name: "03.png", exact: true }).tap();
    await page.waitForFunction(() => document.querySelector("#viewer[open] #viewer-title")?.textContent === "03.png");
    assert.ok(await details.isHidden());
    assert.equal(await info.getAttribute("aria-expanded"), "false");
    record("mobile photo details stay beside or below the photo, allow touch navigation and close with the preview");
    await page.locator("#viewer-close").tap();
    await page.locator("#viewer").waitFor({ state: "hidden" });

    const retryName = "网络重试.png";
    await fs.copyFile(path.join(data, "海边.png"), path.join(album, retryName));
    await page.setViewportSize({ width: 390, height: 844 });
    await page.reload();
    await page.locator("#layout-button").tap();
    await page.getByRole("menuitem", { name: "网格", exact: true }).tap();
    const retryCard = page.getByRole("article", { name: retryName, exact: true });
    await retryCard.locator("img[data-ready=true]").waitFor();
    const retryRequests = [];
    await page.route(url => belongsTo(url, retryName, null), route => {
      retryRequests.push(route.request().url());
      if (retryRequests.length === 1)
        return route.fulfill({ status: 200, contentType: "image/png",
          headers: { "Cache-Control": "max-age=3600" }, body: "incomplete image" });
      return route.continue();
    });
    await retryCard.tap();
    const retry = unavailable.getByRole("button", { name: "重新加载照片" });
    await retry.waitFor();
    assert.ok(await zoom.isDisabled());
    assert.ok(await rotate.isDisabled());
    await page.locator("#viewer-select").tap();
    assert.equal(await page.locator("#viewer-select").getAttribute("aria-pressed"), "true");
    const entry = await page.evaluate(() => [location.href, history.length]);
    await page.waitForFunction(() => document.querySelector("#viewer-info").textContent.includes("800 × 400"));
    await fs.writeFile(path.join(album, retryName), fixturePNG(400, 800));
    await retry.tap();
    await page.waitForFunction(() => document.querySelector("#viewer-stage > img")?.naturalWidth === 400 &&
      document.querySelector("#viewer-info").textContent.includes("400 × 800"));
    assert.equal(await viewerTitle(), retryName);
    assert.ok(await zoom.isEnabled());
    assert.ok(await rotate.isEnabled());
    await page.waitForFunction(() => !document.querySelector("#files").hasAttribute("aria-busy"));
    assert.equal(await page.locator("#viewer-select").getAttribute("aria-pressed"), "false");
    await page.locator("#viewer-select").tap();
    assert.deepEqual(await page.evaluate(() => [location.href, history.length]), entry);
    assert.equal(retryRequests.length, 2);
    assert.notEqual(retryRequests[0], retryRequests[1]);
    await page.locator("#viewer-next").tap();
    assert.notEqual(await viewerTitle(), retryName);
    await page.locator("#viewer-prev").tap();
    await page.waitForFunction(() => document.querySelector("#viewer-stage > img")?.naturalWidth === 400 &&
      document.querySelector("#viewer-info").textContent.includes("400 × 800"));
    await page.locator("#viewer-close").tap();
    await viewer.waitFor({ state: "hidden" });
    assert.equal(await retryCard.getByRole("checkbox").isChecked(), true);
    await retryCard.locator("img[data-ready=true]").waitFor();
    assert.equal(await retryCard.locator("img").evaluate(img => img.naturalHeight / img.naturalWidth), 2);
    record("retrying a photo keeps the viewer history and only an explicit new pick selects its replacement");
    record("a replacement loaded on retry keeps its new dimensions across flips and refreshes its album thumbnail");
    await page.locator("#layout-button").tap();
    await page.getByRole("menuitem", { name: "列表", exact: true }).tap();
    await page.reload();
    let releaseDetails;
    const detailsPending = new Promise(resolve => { releaseDetails = resolve; });
    await page.route(base + "/api/file_metadata", async route => {
      await detailsPending;
      await route.continue();
    }, { times: 1 });
    // A refresh requested before the replacement cannot confirm its version.
    let holdListing;
    const listing = new Promise(resolve => { holdListing = resolve; });
    await page.route(base + "/api/files_stream", holdListing, { times: 1 });
    await page.locator("#more-button").tap();
    await page.getByRole("menuitem", { name: "刷新当前目录", exact: true }).tap();
    const stale = await listing;
    try {
      await retryCard.tap();
      await page.waitForFunction(() => document.querySelector("#viewer-stage > img")?.naturalWidth === 400);
      await fs.writeFile(path.join(album, retryName), fixturePNG(720, 360));
      releaseDetails();
      await page.waitForFunction(() => document.querySelector("#viewer-stage > img")?.naturalWidth === 720 &&
        document.querySelector("#viewer-info").textContent.includes("720 × 360"));
    } finally {
      releaseDetails();
      await stale.abort();
    }
    await page.locator("#viewer-close").tap();
    await viewer.waitFor({ state: "hidden" });
    record("a replacement detected by delayed photo details supersedes an older refresh and updates the pixels and dimensions");

    await page.reload();
    await page.route(url => belongsTo(url, retryName, null), route => route.fulfill({ status: 503 }), { times: 1 });
    await retryCard.tap();
    await retry.waitFor();
    await page.waitForFunction(() => document.querySelector("#viewer-info").textContent.includes("720 × 360"));
    let resumeRetry;
    const retryDetails = new Promise(resolve => { resumeRetry = resolve; });
    await page.route(base + "/api/file_metadata", async route => {
      await retryDetails;
      await route.continue();
    }, { times: 1 });
    try {
      await retry.tap();
      await page.waitForFunction(() => document.querySelector("#viewer-stage > img")?.naturalWidth === 720);
      await fs.writeFile(path.join(album, retryName), fixturePNG(360, 720));
    } finally { resumeRetry(); }
    await page.waitForFunction(() => document.querySelector("#viewer-stage > img")?.naturalWidth === 360 &&
      document.querySelector("#viewer-info").textContent.includes("360 × 720"));
    await page.locator("#viewer-close").tap();
    await viewer.waitFor({ state: "hidden" });
    record("a retry shows the image before slow details arrive and catches a replacement made after the retry downloaded");

    const archive = "老照片.jp2", smallArchive = "小原图.jp2", scan = "扫描.tiff";
    for (const [name, args] of [
      [archive, ["-c:v", "jpeg2000"]],
      [scan, ["-vf", "scale=1200:600", "-pix_fmt", "rgb24", "-compression_algo", "raw"]],
    ]) {
      execFileSync("ffmpeg", ["-loglevel", "error", "-i", path.join(data, "海边.png"),
        "-frames:v", "1", "-threads", "1", ...args, path.join(album, name)]);
    }
    await fs.copyFile(path.join(album, archive), path.join(album, smallArchive));
    await page.reload();
    // Supply the same photo's decoded pixels even on test hosts without an ImageMagick JP2 delegate.
    const archivePreview = url => belongsTo(url, archive, "2048");
    await page.route(archivePreview, route => route.fulfill({ path: path.join(data, "海边.png") }));
    const archiveCard = page.getByRole("article", { name: archive, exact: true });
    await archiveCard.tap();
    await page.waitForFunction(() => document.querySelector("#viewer-stage img")?.naturalWidth === 800);
    assert.equal(new URL(await photo.getAttribute("src")).searchParams.get("resize"), "2048");
    await page.locator("#viewer-close").tap();
    await viewer.waitFor({ state: "hidden" });
    await page.unroute(archivePreview);
    const unavailablePreview = url => [smallArchive, scan].some(name =>
      ["2048", "480"].some(size => belongsTo(url, name, size)));
    await page.route(unavailablePreview, route => route.fulfill({ status: 422 }));
    const originalRequest = name => page.waitForRequest(r => belongsTo(new URL(r.url()), name, null));
    await Promise.all([originalRequest(smallArchive),
      page.getByRole("article", { name: smallArchive, exact: true }).tap()]);
    await page.locator("#viewer-close").tap();
    await viewer.waitFor({ state: "hidden" });
    let scanOriginals = 0;
    page.on("request", r => { if (belongsTo(new URL(r.url()), scan, null)) scanOriginals++; });
    await page.getByRole("article", { name: scan, exact: true }).tap();
    const showOriginal = page.getByRole("button", { name: "查看原图", exact: true });
    await showOriginal.waitFor();
    assert.equal(scanOriginals, 0);
    const previousViewport = page.viewportSize();
    await info.tap();
    for (const viewport of [{ width: 320, height: 480 }, { width: 568, height: 320 }]) {
      await page.setViewportSize(viewport);
      const actions = await unavailable.getByRole("button").evaluateAll(buttons => buttons.map(button => {
        const rect = button.getBoundingClientRect(), stage = button.closest("#viewer-stage").getBoundingClientRect();
        const hit = document.elementFromPoint(rect.x + rect.width / 2, rect.y + rect.height / 2);
        return rect.height >= 44 && rect.top >= stage.top && rect.bottom <= stage.bottom && button.contains(hit);
      }));
      assert.deepEqual(actions, [true, true, true], "all failed-preview actions stay reachable with file information open");
    }
    const [scanDownload] = await Promise.all([
      page.waitForEvent("download"), unavailable.getByRole("button", { name: "下载原文件" }).tap(),
    ]);
    assert.deepEqual(await fs.readFile(await scanDownload.path()), await fs.readFile(path.join(album, scan)));
    await info.tap();
    await page.setViewportSize(previousViewport);
    record("a phone can retry, open or download a failed photo with file information open in portrait and landscape");
    const beforeOriginal = await page.evaluate(() => [location.href, history.length]);
    await Promise.all([originalRequest(scan), showOriginal.tap()]);
    assert.deepEqual(await page.evaluate(() => [location.href, history.length]), beforeOriginal);
    await page.locator("#viewer-close").tap();
    await viewer.waitFor({ state: "hidden" });
    record("JPEG 2000 opens through a converted preview, and a failed conversion only fetches a large original on request");

    const panorama = "360.png";
    execFileSync("ffmpeg", ["-loglevel", "error", "-f", "lavfi", "-i", "testsrc2=size=2400x1200",
      "-frames:v", "1", "-threads", "1", path.join(album, panorama)]);
    await page.reload();
    const enter = page.getByRole("button", { name: "环视全景", exact: true });
    const originalPanorama = url => belongsTo(url, panorama, null);
    let failPanorama;
    const pendingPanorama = new Promise(resolve => { failPanorama = resolve; });
    await page.route(originalPanorama, async route => {
      await pendingPanorama;
      await route.fulfill({ status: 200, contentType: "image/png", body: "incomplete" });
    });
    await page.getByRole("article", { name: panorama, exact: true }).tap();
    await page.waitForFunction(() => document.getElementById("viewer-info").textContent.includes("2400 × 1200"));
    assert.equal(await enter.count(), 0, "a pending panorama cannot be opened");
    failPanorama();
    const retryPanorama = stage.getByRole("button", { name: "重新加载照片" });
    await retryPanorama.waitFor();
    assert.equal(await enter.count(), 0, "a failed panorama cannot be opened");
    await page.unroute(originalPanorama);
    await retryPanorama.tap();
    await photo.evaluate(img => img.decode());
    const originalStatus = await page.locator("#viewer-status").innerText();
    await enter.tap();
    record("the phone only offers 360° viewing once the photo loads, including after a failed download and retry");
    if (await page.getByText("当前浏览器不支持全景渲染", { exact: true }).isVisible()) {
      assert.equal(await page.evaluate(() => !!document.createElement("canvas").getContext("webgl")), false);
      assert.equal(await enter.getAttribute("aria-pressed"), "false");
      assert.ok(await photo.isVisible());
      record("a phone browser without WebGL explains panorama availability and keeps the flat photo open");
      return;
    }
    const exit = page.getByRole("button", { name: "返回平面照片", exact: true });
    assert.equal(await exit.getAttribute("aria-pressed"), "true");
    assert.ok(await rotate.isDisabled());
    const canvas = stage.locator("canvas.panorama");
    const area = await canvas.boundingBox();
    assert.equal(area.width, (await stage.boundingBox()).width);
    // Inspect the actual camera uniforms after native touch input.
    const camera = () => canvas.evaluate(c => {
      const gl = c.getContext("webgl"), program = gl.getParameter(gl.CURRENT_PROGRAM);
      return { zoom: gl.getUniform(program, gl.getUniformLocation(program, "zoom")),
        angle: Array.from(gl.getUniform(program, gl.getUniformLocation(program, "angle"))) };
    });
    const initialCamera = await camera();
    const px = Math.round(area.x + area.width / 2), py = Math.round(area.y + area.height / 2);
    await page.evaluate(() => {
      document.addEventListener("touchmove", event => { window.panoramaTouchHandled = event.defaultPrevented; },
        { once: true, passive: true });
    });
    await play.tap();
    await pause.waitFor();
    await touch("touchStart", pair(px, py, 25));
    assert.ok(await play.isVisible(), "touching a panorama pauses the slideshow before the next slide");
    await touch("touchMove", pair(px, py, 50));
    const magnified = await camera();
    assert.ok(Math.abs(initialCamera.zoom / magnified.zoom - 2) < 0.01);
    assert.deepEqual(magnified.angle, initialCamera.angle);
    await touch("touchEnd", [pair(px, py, 50)[1]]);
    await touch("touchMove", [{ id: 1, x: px - 50 + 30, y: py }]);
    await touch("touchEnd", []);
    const panned = await camera();
    assert.ok(Math.abs(panned.angle[0] + 0.15) < 0.01);
    assert.equal(panned.zoom, magnified.zoom);
    await zoom.tap();
    assert.equal((await camera()).zoom, initialCamera.zoom);
    assert.equal(await page.evaluate(() => window.panoramaTouchHandled), true,
      "panorama gestures must suppress a native fling before the next toolbar tap");
    // Dispatch individual steps so the browser cannot coalesce wheel events.
    const wheelTwice = deltaY => canvas.evaluate((c, deltaY) => {
      for (let i = 0; i < 2; i++) c.dispatchEvent(new WheelEvent("wheel", { deltaY, cancelable: true }));
    }, deltaY);
    await play.tap();
    await pause.waitFor();
    await wheelTwice(-80);
    assert.ok(await play.isVisible(), "wheel zoom pauses the slideshow in a panorama");
    assert.ok(Math.abs(initialCamera.zoom / (await camera()).zoom - 1.21) < 0.001);
    await wheelTwice(80);
    assert.deepEqual(await camera(), { ...panned, zoom: initialCamera.zoom });
    await play.tap();
    await pause.waitFor();
    await zoom.tap();
    assert.ok(await play.isVisible(), "toolbar zoom pauses the slideshow in a panorama");
    assert.ok(Math.abs((await camera()).zoom - magnified.zoom) < 0.01);
    record("touch, wheel and toolbar zoom each pause a slideshow restarted in a panorama");
    await exit.tap();
    await photo.waitFor();
    assert.ok(await rotate.isEnabled());
    assert.equal(await enter.getAttribute("aria-pressed"), "false");
    assert.equal(await page.locator("#viewer-status").innerText(), originalStatus);
    assert.equal((await photo.boundingBox()).width, area.width);
    record("a phone pinches and drags the 360° view, zooms it from the toolbar and returns to the original flat photo");
  } finally {
    await mobile.close();
  }
};
