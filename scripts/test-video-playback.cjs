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
      url.searchParams.get("file") === dir + "/" + name && !url.searchParams.has("video_thumb");
    const card = page.getByRole("article", { name, exact: true });
    const cover = card.locator(".file-preview img[data-ready]");
    await cover.waitFor();
    const coverURL = await cover.evaluate(img => img.currentSrc);
    let release;
    const hold = new Promise(resolve => { release = resolve; });
    await page.route(isClip, async route => {
      if (new URL(route.request().url()).searchParams.has("retry")) return route.continue();
      await hold;
      await route.fulfill({ status: 503, body: "Temporarily unavailable" });
    });
    try {
      await card.tap();
      await player.waitFor();
      assert.ok(coverURL && await player.getAttribute("poster") === coverURL, "show the open clip's decoded album cover");
      assert.equal(await page.locator("#viewer-status").innerText(), "正在加载视频…");
    } finally { release(); }
    await page.getByText("视频未能加载或播放。", { exact: true }).waitFor();
    assert.notEqual(await page.locator("#viewer-status").innerText(), "正在加载视频…");
    await page.getByRole("button", { name: "重新加载视频" }).tap();
    await metadata();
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
  } finally {
    await mobile.close();
  }
};
