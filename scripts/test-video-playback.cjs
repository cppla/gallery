const assert = require("node:assert/strict");
const { execFileSync } = require("node:child_process");
const fs = require("node:fs/promises");
const path = require("node:path");

module.exports = async function testVideoPlayback({ browser, context, base, data, record }) {
  const dir = "手机视频", other = dir + "/另一相册", name = "散步.mp4";
  const original = path.join(data, dir, name);
  await fs.mkdir(path.join(data, other), { recursive: true });
  execFileSync("ffmpeg", [
    "-loglevel", "error", "-f", "lavfi", "-i", "color=c=blue:s=64x128:r=5:d=30",
    "-f", "lavfi", "-i", "sine=frequency=330:duration=30",
    "-c:v", "libx264", "-pix_fmt", "yuv420p", "-c:a", "aac", "-movflags", "+faststart", original,
  ]);
  await fs.copyFile(original, path.join(data, other, name));
  await fs.copyFile(original, path.join(data, dir, "下一段.mp4"));
  const mobile = await browser.newContext({
    storageState: await context.storageState(), viewport: { width: 390, height: 844 },
    isMobile: true, hasTouch: true,
  });
  try {
    const page = await mobile.newPage();
    page.setDefaultTimeout(10000);
    const player = page.locator("#viewer-stage video");
    const metadata = () => page.waitForFunction(() => document.querySelector("#viewer-stage video")?.readyState >= 1);
    const elapsed = () => player.evaluate(m => m.currentTime);
    async function open() {
      await page.getByRole("article", { name, exact: true }).tap();
      await metadata();
    }
    async function close() {
      await page.locator("#viewer-close").tap();
      await page.locator("#viewer").waitFor({ state: "hidden" });
    }
    const seek = time => player.evaluate((m, time) => new Promise(resolve => {
      m.addEventListener("seeked", resolve, { once: true });
      m.currentTime = time;
    }), time);
    async function playPast(time) {
      await player.evaluate(m => { m.muted = true; return m.play(); });
      await page.waitForFunction(t => document.querySelector("#viewer-stage video").currentTime > t, time);
    }

    await page.goto(base + "/?dir=" + encodeURIComponent(dir));
    const isClip = url => url.pathname === "/api/file" &&
      url.searchParams.get("file") === dir + "/" + name &&
      !url.searchParams.has("video_thumb") && !url.searchParams.has("video_preview");
    const card = page.getByRole("article", { name, exact: true });
    const cover = card.locator(".file-preview img[data-ready]");
    await cover.waitFor();
    const coverURL = await cover.evaluate(img => img.currentSrc);
    const playerVersion = () => player.evaluate(m => new URL(m.src).searchParams.get("v"));
    let release, version;
    const hold = new Promise(resolve => { release = resolve; });
    await page.route(isClip, async route => {
      if (new URL(route.request().url()).searchParams.has("retry")) return route.continue();
      await hold;
      await route.fulfill({ status: 503, body: "Temporarily unavailable" });
    });
    try {
      await card.tap();
      await player.waitFor();
      version = await playerVersion();
      assert.ok(version, "the player identifies the video version before retrying");
      assert.equal(await player.evaluate(m => document.activeElement === m), false, "a tap leaves native player focus alone");
      assert.ok(coverURL && await player.getAttribute("poster") === coverURL, "show the open clip's decoded album cover");
      assert.equal(await page.locator("#viewer-status").innerText(), "正在加载视频…");
    } finally { release(); }
    await page.getByText("视频未能加载或播放。", { exact: true }).waitFor();
    assert.notEqual(await page.locator("#viewer-status").innerText(), "正在加载视频…");
    await page.getByRole("button", { name: "重新加载视频" }).tap();
    await metadata();
    assert.equal(await playerVersion(), version, "a failed load retries the same video version");
    assert.equal(await player.evaluate(m => m.paused), true);
    assert.notEqual(await page.locator("#viewer-status").innerText(), "正在加载视频…");
    const bounds = await player.boundingBox();
    assert.ok(bounds.width >= 389, "a low-resolution clip should use the available phone width");
    for (const viewport of [{ width: 320, height: 568 }, { width: 390, height: 844 }, { width: 844, height: 390 }]) {
      await page.setViewportSize(viewport);
      let right = 0;
      for (const control of await page.locator("#viewer-tools > :visible, #viewer-close").all()) {
        const box = await control.boundingBox();
        assert.ok(box.width >= 44 && box.height >= 44,
          `${await control.getAttribute("aria-label")} is ${box.width}×${box.height} on a ${viewport.width}px phone`);
        assert.ok(box.x >= right && box.x + box.width <= viewport.width);
        right = box.x + box.width;
      }
      const video = await player.boundingBox();
      for (const id of ["viewer-prev", "viewer-next"]) {
        const button = await page.locator("#" + id).boundingBox();
        assert.ok(button.y >= video.y + video.height - 1, "navigation must leave the video unobstructed");
        assert.ok(button.width >= 44 && button.height >= 44 && button.y + button.height <= viewport.height);
      }
    }
    await page.setViewportSize({ width: 390, height: 844 });
    await playPast(0.4);
    assert.equal(await player.getAttribute("poster"), null, "the decoded frame replaces the temporary cover");
    await close();
    await page.unroute(isClip);
    record("slow phone video opening retains the album cover and indicates loading, then restores details on failure or retry");
    record("mobile video retries in place, uses the phone width and keeps 44px toolbar and navigation controls in portrait and landscape");

    // Deliver a playable prefix, then withhold the next range until the user retries.
    const clipBytes = await fs.readFile(original), cutoff = 32768;
    let unblock;
    const blockedRange = new Promise(resolve => { unblock = resolve; });
    await page.route(isClip, async route => {
      if (new URL(route.request().url()).searchParams.has("retry")) return route.continue();
      const range = (route.request().headers().range || "bytes=0-").match(/^bytes=(\d+)-(\d*)$/);
      const start = Number(range[1]);
      if (start >= cutoff) {
        await blockedRange;
        // Reloading the video may have already cancelled this request.
        return route.abort().catch(() => {});
      }
      const end = Math.min(cutoff - 1, range[2] ? Number(range[2]) : cutoff - 1);
      await route.fulfill({
        status: 206, body: clipBytes.subarray(start, end + 1),
        headers: { "content-type": "video/mp4", "accept-ranges": "bytes", "content-range": `bytes ${start}-${end}/${clipBytes.length}` },
      });
    });
    const retry = page.getByRole("button", { name: "重新加载视频" });
    try {
      await page.setViewportSize({ width: 320, height: 568 });
      await open();
      await player.evaluate(m => { m.muted = true; return m.play(); });
      await page.getByText("正在缓冲视频…", { exact: true }).waitFor();
      const stopped = await elapsed();
      assert.ok(stopped > 0);
      await player.evaluate(m => m.pause());
      await retry.waitFor({ state: "hidden" });
      assert.notEqual(await page.locator("#viewer-status").innerText(), "正在缓冲视频…");
      await player.evaluate(m => { m.play().catch(() => {}); });
      await retry.waitFor();
      for (const control of await page.locator("#viewer-tools > :visible, #viewer-close").all())
        await control.tap({ trial: true });
      await player.evaluate(m => m.addEventListener("seeked", () => {
        m.dataset.retryPosition = String(m.currentTime);
      }, { once: true }));
      await retry.tap();
      await page.waitForFunction(t => {
        const m = document.querySelector("#viewer-stage video");
        return !m.paused && m.currentTime > t + 0.2;
      }, stopped);
      assert.ok(Math.abs(Number(await player.getAttribute("data-retry-position")) - stopped) < 0.25);
      assert.equal(await playerVersion(), version, "a stalled stream retries the same video version");
      await retry.waitFor({ state: "hidden" });
      assert.notEqual(await page.locator("#viewer-status").innerText(), "正在缓冲视频…");
    } finally {
      unblock();
      await page.unroute(isClip);
    }
    await close();
    record("a stalled video on a 320px phone offers an in-place retry, resumes playing at the buffered position and clears the status");

    const speed = page.getByRole("combobox", { name: "播放速度", exact: true });
    await open();
    await page.setViewportSize({ width: 320, height: 568 });
    const speedBox = await speed.boundingBox();
    assert.ok(speedBox.height >= 44 && speedBox.width >= 44 && speedBox.x + speedBox.width <= 320);
    assert.equal(await speed.inputValue(), "1");
    await speed.selectOption("1.5");
    await playPast(1);
    assert.equal(await player.evaluate(m => m.playbackRate), 1.5);
    await page.locator("#viewer-next").tap();
    await metadata();
    assert.notEqual(await page.locator("#viewer-title").textContent(), name);
    assert.equal(await player.evaluate(m => m.playbackRate), 1.5);
    assert.equal(await speed.inputValue(), "1.5");
    // A native player's rate menu can also change playback speed.
    await player.evaluate(m => { m.playbackRate = 1.75; });
    await page.waitForFunction(() => document.querySelector(".video-speed").value === "1.75");
    await page.reload();
    await metadata();
    assert.equal(await player.evaluate(m => m.playbackRate), 1.75);
    await speed.selectOption("1");
    await page.setViewportSize({ width: 390, height: 844 });
    await close();
    record("the phone's playback speed is kept across clips and reloads, including changes made in the native player");

    await open();
    await player.evaluate(m => { m.volume = 0.25; m.muted = true; });
    const volume = await player.evaluate(m => m.volume);
    await playPast(0.5);
    await page.locator("#viewer-next").tap();
    await metadata();
    assert.deepEqual(await player.evaluate(m => [m.muted, m.volume]), [true, volume]);
    await player.evaluate(m => { m.muted = false; });
    await page.reload();
    await metadata();
    assert.deepEqual(await player.evaluate(m => [m.muted, m.volume]), [false, volume]);
    await close();
    record("muting a playing video carries over to the next clip, and unmuting and the supported volume survive a tab reload");

    await open();
    await seek(12);
    await playPast(13);
    await close();
    await open();
    assert.ok(await elapsed() >= 13, "reopening should use the last playing position");
    await seek(20);
    await playPast(21);
    await page.reload();
    await metadata();
    assert.ok(await elapsed() >= 21, "reload should keep the new playing position");
    assert.equal(await player.evaluate(m => m.paused), true);
    await close();
    await page.goto(base + "/?dir=" + encodeURIComponent(other));
    await open();
    assert.equal(await elapsed(), 0, "another album's video with the same name starts at zero");
    await playPast(0.1);
    const onlyClip = await player.elementHandle();
    await page.locator("#viewer-close").press("ArrowRight");
    assert.ok(await onlyClip.evaluate(m => m.isConnected && !m.paused),
      "album navigation should not restart the only playing video");
    await close();
    record("mobile video preview resumes the same file after closing or reloading, and keeps identically named videos separate");

    await page.goto(base + "/?dir=" + encodeURIComponent(dir));
    await open();
    await player.evaluate(async m => {
      m.muted = true;
      m.currentTime = m.duration - 0.35;
      await m.play();
    });
    await page.waitForFunction(() => document.querySelector("#viewer-stage video")?.ended);
    await close();
    await open();
    assert.equal(await elapsed(), 0, "a finished video starts at zero");
    await seek(10);
    await close();
    const st = await fs.stat(original);
    await fs.utimes(original, st.atime, new Date(st.mtimeMs + 5000));
    await page.reload();
    await open();
    assert.equal(await elapsed(), 0, "a new version of the video starts at zero");
    record("finished videos and new versions at an existing path open from the beginning");

    await close();
    const soundOnly = "只有音轨.mp4";
    execFileSync("ffmpeg", ["-loglevel", "error", "-i", original, "-vn", "-c:a", "copy", path.join(data, dir, soundOnly)]);
    const recording = "随手录音.m4a";
    await fs.copyFile(path.join(data, dir, soundOnly), path.join(data, dir, recording));
    await page.reload();
    await page.getByRole("article", { name: soundOnly, exact: true }).tap();
    await playPast(0.25);
    assert.equal(await player.evaluate(m => m.videoWidth), 0);
    assert.match(await page.locator("#viewer-status").innerText(), /仅可播放音频/);
    assert.ok(await page.getByRole("button", { name: "下载", exact: true }).isVisible());
    await close();
    await open();
    await playPast(0.25);
    assert.ok(await player.evaluate(m => m.videoWidth > 0));
    assert.doesNotMatch(await page.locator("#viewer-status").innerText(), /仅可播放音频/);
    record("a phone reports audio-only playback without interrupting sound or hiding the original download");

    const clipVolume = await player.evaluate(m => {
      m.muted = true;
      m.volume = 0.35;
      return m.volume;
    });
    await close();
    await page.getByRole("article", { name: recording, exact: true }).tap();
    const audio = page.locator("#viewer-stage audio");
    await audio.evaluate(m => m.play());
    await page.waitForFunction(() => document.querySelector("#viewer-stage audio").currentTime > 0.2);
    assert.deepEqual(await audio.evaluate(m => [m.muted, m.volume]), [true, clipVolume]);
    const recordingVolume = await audio.evaluate(m => {
      m.muted = false;
      m.volume = 0.65;
      return m.volume;
    });
    await close();
    await open();
    assert.deepEqual(await player.evaluate(m => [m.muted, m.volume]), [false, recordingVolume]);
    record("playing a recording keeps the previous video's mute and volume, and sound changes in the recording carry back to video");

    const desktop = await browser.newPage({ storageState: await context.storageState() });
    try {
      await desktop.goto(base + "/?dir=" + encodeURIComponent(dir));
      for (const [filename, tag, menu] of [[name, "video"], [recording, "audio"], [name, "video", true]]) {
        const item = desktop.getByRole("article", { name: filename, exact: true });
        if (menu) {
          await item.locator(".file-menu-button").press("Enter");
          await desktop.getByRole("menuitem", { name: "预览", exact: true }).press("Enter");
        } else await item.press("Enter");
        const selector = "#viewer-stage " + tag;
        const media = desktop.locator(selector);
        await desktop.waitForFunction(s => document.querySelector(s)?.readyState >= 1, selector);
        assert.ok(await media.evaluate(m => m === document.activeElement && m.paused));
        await desktop.keyboard.press("Space");
        await desktop.waitForFunction(s => {
          const m = document.querySelector(s);
          return m && !m.paused && m.currentTime > 0;
        }, selector);
        await desktop.keyboard.press("Space");
        assert.ok(await media.evaluate(m => m.paused));
        await desktop.keyboard.press("Escape");
        await desktop.locator("#viewer").waitFor({ state: "hidden" });
      }
      record("keyboard preview from a card or menu gives Space to the native player, while a tap keeps its original focus");
    } finally {
      await desktop.close();
    }
  } finally {
    await mobile.close();
  }
  await testVideoPreviews({ browser, context, base, data, record });
  await testVideoReplacement({ browser, context, base, data, record });
};

async function testVideoReplacement({ browser, context, base, data, record }) {
  const dir = "替换视频", name = "同名.mp4", album = path.join(data, dir);
  const page = await browser.newPage({ storageState: { cookies: await context.cookies(), origins: [] } });
  page.setDefaultTimeout(15000);
  const card = page.getByRole("article", { name, exact: true });
  const player = page.locator("#viewer-stage video");
  const close = async () => {
    await page.locator("#viewer-close").click();
    await page.locator("#viewer").waitFor({ state: "hidden" });
  };
  async function replace(color) {
    const staging = path.join(album, "new.mp4");
    execFileSync("ffmpeg", ["-loglevel", "error", "-f", "lavfi", "-i", "color=c=" + color + ":s=160x90:r=8:d=6",
      "-c:v", "libx264", "-pix_fmt", "yuv420p", "-threads", "1", "-movflags", "+faststart", staging]);
    // Pad both valid MP4s to the same byte length and restore the exact timestamp.
    const free = Buffer.alloc(65536 - (await fs.stat(staging)).size);
    free.writeUInt32BE(free.length);
    free.write("free", 4);
    await fs.appendFile(staging, free);
    await fs.utimes(staging, 1700000000, 1700000000);
    await fs.rename(staging, path.join(album, name));
  }
  const checkFrame = (selector, yellow) => page.waitForFunction(([selector, yellow]) => {
    const media = document.querySelector(selector);
    if (!(media?.naturalWidth || (media?.videoWidth && media.currentTime > 0))) return false;
    const ctx = document.createElement("canvas").getContext("2d");
    ctx.drawImage(media, 0, 0, 1, 1);
    const [r, g, b] = ctx.getImageData(0, 0, 1, 1).data;
    return yellow ? r > 180 && g > 180 && b < 80 : r < 80 && g < 80 && b > 180;
  }, [selector, yellow]);
  await fs.mkdir(album);
  try {
    let previous;
    for (const yellow of [false, true]) {
      await replace(yellow ? "yellow" : "blue");
      if (yellow) await page.locator("#refresh-tree").click();
      else await page.goto(base + "/?dir=" + encodeURIComponent(dir));
      await checkFrame("#files .file-preview img[data-ready=true]", yellow);
      await card.locator(".file-preview").hover();
      await checkFrame("#files .file-preview video", yellow);
      await page.waitForFunction(() => {
        const transform = document.querySelector("#files .video-preview-progress")?.style.transform;
        const fraction = transform && new DOMMatrix(transform).a;
        return fraction > 0 && fraction < 1;
      });
      const version = await card.locator("video").evaluate(v => new URL(v.src).searchParams.get("v"));
      assert.ok(version && version !== previous);
      previous = version;
      await card.press("Enter");
      await page.waitForFunction(() => document.querySelector("#viewer-stage video")?.readyState >= 1);
      assert.equal(await player.evaluate(v => new URL(v.src).searchParams.get("v")), version);
      assert.equal(await player.evaluate(v => v.currentTime), 0, "a replacement starts at zero");
      await player.evaluate(v => { v.muted = true; return v.play(); });
      await checkFrame("#viewer-stage video", yellow);
      await player.evaluate(v => new Promise(resolve => {
        v.pause();
        v.addEventListener("seeked", resolve, { once: true });
        v.currentTime = 3;
      }));
      await close();
      await card.press("Enter");
      await page.waitForFunction(() => Math.abs(document.querySelector("#viewer-stage video")?.currentTime - 3) < 0.1);
      await close();
    }
    record("same-name, same-size and same-mtime video replacement refreshes the poster, hover clip, progress, player and resume position");
  } finally {
    await page.close();
    await fs.rm(album, { recursive: true, force: true });
  }
}

async function testVideoPreviews({ browser, context, base, data, record }) {
  const dir = "悬停视频", album = path.join(data, dir);
  const names = ["海边 01.mp4", "雪山 02.mp4", "回退 03.mp4"];
  const source = path.join(album, names[0]);
  const storageState = { cookies: await context.cookies(), origins: [] };
  await fs.mkdir(album);
  try {
    // The first two seconds are black. Even a fixed one-second seek misses the scene.
    execFileSync("ffmpeg", [
      "-loglevel", "error", "-f", "lavfi", "-i",
      "color=c=yellow:s=160x90:r=5:d=25,drawbox=x=80:w=80:h=90:color=blue:t=fill,drawbox=color=black:t=fill:enable='lt(t,2)'",
      "-f", "lavfi", "-i", "sine=frequency=330:duration=25",
      "-c:v", "libx264", "-pix_fmt", "yuv420p", "-g", "5", "-c:a", "aac", "-b:a", "32k",
      "-movflags", "+faststart", source,
    ]);
    await fs.copyFile(source, path.join(album, names[1]));
    await checkTouch({ singleScreen: true });
    await fs.copyFile(source, path.join(album, names[2]));
    await check({ isMobile: true, hasTouch: true, reducedMotion: "reduce" });
    await check({ isMobile: true, hasTouch: true, saveData: true });
    await check({ reducedMotion: "reduce" });
    record("reduced motion and data saver keep video covers still without fetching clips");
    // Keep all three cards in view. Scrolling during a hover cancels its preview.
    await check({ viewport: { width: 1440, height: 1000 } });
    for (let i = 4; i <= 12; i++) await fs.copyFile(source, path.join(album, i + ".mp4"));
    await checkTouch();
  } finally {
    await fs.rm(album, { recursive: true, force: true });
  }

  async function check({ saveData, ...options }) {
    const page = await browser.newPage({ storageState, ...options });
    page.setDefaultTimeout(15000);
    const errors = [], previews = [], originals = [];
    const cards = names.map(name => page.getByRole("article", { name, exact: true }).locator(".file-preview"));
    const [first, second, fallback] = cards;
    const cover = card => card.locator("img[data-ready=true]");
    const isPreview = url => url.pathname === "/api/file" && url.searchParams.get("video_preview") === "1";
    page.on("pageerror", error => errors.push(error.message));
    page.on("request", request => {
      const url = new URL(request.url()), file = url.searchParams.get("file");
      if (url.pathname !== "/api/file" || !file?.startsWith(dir + "/") || url.searchParams.has("video_thumb")) return;
      (isPreview(url) ? previews : originals).push(file);
    });
    async function playing(card) {
      const video = await card.locator("video").elementHandle();
      await page.waitForFunction(v => !v.hidden && !v.paused && v.currentTime > 0 && v.videoWidth > 0, video);
      assert.equal(await page.locator("#files video").count(), 1);
      return video;
    }
    async function stopped(video) {
      await page.waitForFunction(v => !v.isConnected && v.paused && !v.hasAttribute("src"), video);
      await video.dispose();
    }
    try {
      if (saveData) await page.addInitScript(() => {
        Object.defineProperty(navigator, "connection", { value: { saveData: true } });
      });
      await page.clock.install({ time: new Date("2026-01-01T12:00:00Z") });
      await page.goto(base + "/?dir=" + encodeURIComponent(dir));
      await Promise.all(cards.map(card => cover(card).waitFor()));
      await page.clock.pauseAt(new Date("2026-01-01T12:01:00Z"));
      assert.deepEqual([...previews, ...originals], [], "the album only fetches poster images");
      await first.hover();
      if (options.reducedMotion || saveData) {
        await page.clock.fastForward(1200);
        assert.equal(await page.locator("#files video").count(), 0);
        assert.deepEqual([...previews, ...originals], []);
        assert.equal(await cover(first).evaluate(img => getComputedStyle(img).transform), "none");
        return;
      }
      await page.clock.fastForward(250);
      await page.mouse.move(1, 1);
      await page.clock.fastForward(1000);
      assert.deepEqual([...previews, ...originals], [], "passing over a clip does not request video");
      const rgb = await cover(first).evaluate(img => {
        const ctx = document.createElement("canvas").getContext("2d");
        ctx.drawImage(img, 0, 0, 4, 2);
        return Array.from(ctx.getImageData(0, 0, 1, 1).data);
      });
      assert.ok(rgb[0] > 150 && rgb[1] > 150, "the cover shows the bright scene after the black intro");
      record("video covers skip a black intro and a brief pointer pass never downloads a clip");

      await first.hover();
      await page.clock.fastForward(300);
      assert.equal(await page.locator("#files video").count(), 0);
      const [response] = await Promise.all([
        page.waitForResponse(r => isPreview(new URL(r.url()))),
        page.clock.fastForward(250),
      ]);
      await page.clock.resume();
      assert.ok(response.ok());
      assert.match(response.headers()["content-type"], /^video\/mp4/);
      let video = await playing(first);
      assert.deepEqual([...new Set(previews)], [dir + "/" + names[0]]);
      assert.deepEqual(await video.evaluate(v => [v.muted, v.controls, v.playsInline,
        getComputedStyle(v).pointerEvents]), [true, false, true, "none"]);
      const duration = await video.evaluate(v => v.duration);
      assert.ok(duration > 0 && duration <= 20, "expected a short preview, got " + duration + " seconds");
      await first.dispatchEvent("pointerleave", { pointerType: "pen", pointerId: 2 });
      assert.ok(await video.evaluate(v => v.isConnected && !v.paused), "a pen leaving cannot cancel the mouse preview");
      await second.hover();
      await stopped(video);
      video = await playing(second);
      await page.mouse.move(1, 1);
      await stopped(video);
      await cover(second).waitFor();
      record("a sustained desktop hover plays just one short muted MP4 and releases it on switch or exit");

      await first.hover();
      video = await playing(first);
      await first.click({ button: "right" });
      await page.locator("#context-menu").waitFor();
      await stopped(video);
      await page.keyboard.press("Escape");
      await first.hover({ position: { x: 60, y: 45 } });
      video = await playing(first);
      const search = page.locator("#search");
      await search.fill("雪山");
      await stopped(video);
      await page.mouse.move(1, 1);
      await search.fill("");
      await cover(first).waitFor();
      record("opening a menu or filtering a hovered video stops playback without moving the mouse");

      const failed = url => isPreview(url) && url.searchParams.get("file") === dir + "/" + names[2];
      await page.route(failed, route => route.fulfill({ status: 503, body: "No preview" }));
      await Promise.all([page.waitForResponse(r => failed(new URL(r.url()))), fallback.hover()]);
      await fallback.locator("video").waitFor({ state: "detached" });
      await cover(fallback).waitFor();
      assert.equal(await page.locator("#toast-region .toast.error").count(), 0);
      await first.hover();
      video = await playing(first);
      assert.deepEqual(originals, [], "hover never requests the full video, even after a failed preview");
      await first.click();
      await stopped(video);
      await page.waitForFunction(() => document.querySelector("#viewer-stage video")?.duration > 24);
      assert.deepEqual([...new Set(originals)], [dir + "/" + names[0]]);
      await page.locator("#viewer-close").click();
      await page.locator("#viewer").waitFor({ state: "hidden" });
      record("a failed video preview quietly restores the cover and clicking a playing card opens the original");

      await first.hover();
      video = await playing(first);
      // A streaming response may have no seekable range. Exercise natural
      // completion, including the end of this 18-second clip, at higher speed.
      await video.evaluate(v => { v.playbackRate = 8; });
      await page.waitForFunction(v => v.currentTime > 15, video);
      await stopped(video);
      await cover(first).waitFor();
      await first.hover({ position: { x: 60, y: 45 } });
      await page.clock.fastForward(1000);
      assert.equal(await page.locator("#files video").count(), 0, "a finished clip does not loop under the pointer");
      await second.hover();
      video = await playing(second);
      await page.locator("#breadcrumbs").getByRole("button", { name: "文件空间" }).press("Enter");
      await stopped(video);
      await page.getByRole("article", { name: dir, exact: true }).waitFor();
      record("finishing the clip or navigating away by keyboard releases the hovered video");
    } finally {
      await page.close();
      assert.deepEqual(errors, []);
    }
  }

  async function checkTouch({ singleScreen = false } = {}) {
    const page = await browser.newPage({
      storageState, isMobile: true, hasTouch: true, viewport: { width: 390, height: 740 },
    });
    page.setDefaultTimeout(15000);
    const errors = [], previews = [], originals = [];
    const cards = page.locator("#files .file-card"), clips = page.locator("#files video");
    const isPreview = url => url.pathname === "/api/file" && url.searchParams.get("video_preview") === "1";
    const item = name => page.getByRole("menuitem", { name, exact: true });
    const cover = card => card.locator(".file-preview img[data-ready]");
    page.on("pageerror", error => errors.push(error.message));
    page.on("request", request => {
      const url = new URL(request.url()), file = url.searchParams.get("file");
      if (url.pathname !== "/api/file" || !file?.startsWith(dir + "/") || url.searchParams.has("video_thumb")) return;
      if (isPreview(url)) previews.push({ file, stream: url.searchParams.get("stream"), time: Date.now() });
      else originals.push(file);
    });
    async function playing(card) {
      const video = await card.locator("video[data-ready]").elementHandle();
      await page.waitForFunction(v => v.currentTime > 0 && v.videoWidth && !v.paused, video);
      assert.equal(await clips.count(), 1);
      assert.deepEqual(await video.evaluate(v => [v.muted, v.playsInline, v.controls]), [true, true, false]);
      return video;
    }
    async function staysStill() {
      const before = previews.length;
      await page.clock.fastForward(1200);
      assert.equal(previews.length, before);
      assert.equal(await clips.count(), 0);
      assert.deepEqual(originals, []);
    }
    try {
      await page.clock.install();
      const first = cards.first();
      const url = base + "/?dir=" + encodeURIComponent(dir);
      if (singleScreen) {
        const isPoster = u => u.pathname === "/api/file" && u.searchParams.has("video_thumb");
        let release;
        const held = new Promise(resolve => { release = resolve; });
        await page.route(isPoster, async route => {
          await held;
          await route.continue().catch(() => {});
        });
        try {
          await page.goto(url);
          await first.locator(".file-menu-button").tap();
          await item("打开视频").waitFor();
          assert.ok(await item("静音预览").isDisabled());
          assert.equal(await item("预览").count(), 0);
          await staysStill();
        } finally {
          release();
        }
        await cover(first).waitFor();
        await page.unroute(isPoster);
        await item("静音预览").tap();
        await playing(first);
        assert.deepEqual(originals, []);
        record("a slow poster leaves Open video unambiguous and enables the same open menu's muted action in place");

        await page.reload();
        await cover(first).waitFor();
        assert.ok(await page.evaluate(() => document.documentElement.scrollHeight <= innerHeight));
        const layout = page.locator("#layout-button");
        await layout.tap();
        await staysStill();
        await layout.tap();
        await playing(first);
        const pick = first.getByRole("checkbox");
        await pick.tap();
        await staysStill();
        await pick.tap();
        await playing(first);
        const search = page.locator("#search");
        await search.tap();
        await search.fill("mp4");
        await staysStill();
        await search.blur();
        await playing(first);
        assert.deepEqual(originals, []);
        record("a one-screen video album restarts idle detection after closing a menu, clearing picks and leaving search");
        return;
      }
      const start = Date.now();
      await page.goto(url);
      await cover(first).waitFor();
      const video = await playing(first);
      assert.ok(previews[0].time - start >= 850, "the first request waits for idle time");
      assert.deepEqual([...new Set(previews.map(p => p.file))], [await first.getAttribute("data-path")]);
      assert.ok(previews.every(p => p.stream === "1"));
      assert.deepEqual(originals, []);
      // Keep a finger down in the right column, even after the scroll stops.
      const next = cards.nth(7);
      await next.locator(".file-preview").evaluate(el => new Promise(resolve => {
        const rect = el.getBoundingClientRect();
        const touches = [{ clientX: rect.left + rect.width / 2 }];
        document.dispatchEvent(Object.assign(new Event("touchstart"), { touches }));
        window.addEventListener("scroll", () => resolve(), { once: true });
        window.scrollBy(0, rect.top + rect.height / 2 - innerHeight / 2);
      }));
      assert.ok(await video.evaluate(v => !v.isConnected && v.paused && !v.hasAttribute("src")));
      await staysStill();
      await page.evaluate(() => document.dispatchEvent(Object.assign(new Event("touchend"), { touches: [] })));
      await playing(next);
      assert.deepEqual(originals, []);
      record("touch idle plays one inline muted stream and a scroll waits for release before choosing the nearest row and column");

      const nudge = pixels => page.evaluate(pixels => new Promise(resolve => {
        window.addEventListener("scroll", () => resolve(), { once: true });
        window.scrollBy(0, pixels);
      }), pixels);
      let releaseFirst;
      const firstFrame = new Promise(resolve => { releaseFirst = resolve; });
      await page.route(isPreview, async route => {
        await firstFrame;
        await route.abort().catch(() => {});
      }, { times: 1 });
      try {
        await Promise.all([
          page.waitForRequest(r => isPreview(new URL(r.url()))),
          nudge(14),
        ]);
        assert.equal(await clips.count(), 1);
        assert.equal(await clips.getAttribute("data-ready"), null);
        await nudge(-14);
      } finally {
        releaseFirst();
      }
      const resumed = await playing(next);
      assert.deepEqual(originals, []);
      record("a small scroll can interrupt playback or a pending first frame and the same centered card previews after settling");
      await resumed.evaluate(v => { v.playbackRate = 8; });
      await page.waitForFunction(v => v.currentTime > 15, resumed);
      await clips.waitFor({ state: "detached" });
      await nudge(14);
      await staysStill();
      record("a naturally finished touch clip stays still after a small adjustment on the same card");

      await page.locator("#layout-button").tap();
      await item("关闭视频自动预览").tap();
      await page.reload();
      await cover(first).waitFor();
      await staysStill();

      let release;
      const held = new Promise(resolve => { release = resolve; });
      await page.route(isPreview, async route => {
        await held;
        await route.abort().catch(() => {});
      });
      try {
        await page.locator("#layout-button").tap();
        await Promise.all([
          page.waitForRequest(r => isPreview(new URL(r.url()))),
          item("开启视频自动预览").tap(),
        ]);
        await page.clock.fastForward(16000);
        await clips.waitFor({ state: "detached" });
        await cover(first).waitFor();
        assert.equal(await page.locator("#toast-region .toast").count(), 0);
        await staysStill();
      } finally {
        release();
        await page.unroute(isPreview);
      }
      record("touch opt-out survives reload and re-enabling it recovers from a stalled preview without a retry loop");

      await page.locator("#layout-button").tap();
      await item("关闭视频自动预览").tap();
      const other = cards.nth(1);
      await other.locator(".file-menu-button").tap();
      await item("静音预览").tap();
      await playing(other);
      assert.deepEqual(originals, []);
      await cover(other).tap();
      await page.waitForFunction(() => document.querySelector("#viewer-stage video")?.duration > 24);
      assert.equal(await clips.count(), 0);
      assert.deepEqual([...new Set(originals)], [await other.getAttribute("data-path")]);
      record("manual preview works with autoplay off and tapping the card still opens only its original");
    } finally {
      await page.close();
      assert.deepEqual(errors, []);
    }
  }
}
