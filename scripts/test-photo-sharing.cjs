const assert = require("node:assert/strict");
const fs = require("node:fs/promises");
const path = require("node:path");

module.exports = async function testPhotoSharing({ browser, context, base, data, password, record }) {
  const dir = "分享 #+&%";
  const names = ["01.png", "02 海边 #+&%.png"];
  const album = path.join(data, dir);
  await fs.mkdir(album);
  await Promise.all(names.map(name => fs.copyFile(path.join(data, "海边.png"), path.join(album, name))));
  const sender = await browser.newContext({ storageState: await context.storageState(),
    viewport: { width: 320, height: 640 }, isMobile: true, hasTouch: true });
  const recipient = await browser.newContext();
  try {
    const page = await sender.newPage();
    const share = page.getByRole("button", { name: "分享这张照片", exact: true });
    await page.goto(base + "/?dir=" + encodeURIComponent(dir));
    await page.getByRole("article", { name: names[0], exact: true }).locator(".file-preview").click();
    await page.locator("#viewer-next").click();
    await page.evaluate(() => {
      Object.defineProperty(navigator, "share", { configurable: true, value: async (value) => { window.shareResult = value; } });
    });
    await share.tap();
    const shared = await page.evaluate(() => window.shareResult);
    const link = new URL(shared.url);
    assert.equal(shared.title, names[1]);
    assert.equal(link.origin, base);
    assert.equal(link.pathname, "/");
    assert.deepEqual([...link.searchParams], [["photo", dir + "/" + names[1]]]);
    assert.equal(page.url(), shared.url);

    await sender.grantPermissions(["clipboard-read", "clipboard-write"], { origin: base });
    await page.evaluate(async () => {
      await navigator.clipboard.writeText("clipboard before sharing");
      Object.defineProperty(navigator, "share", { value: async () => { throw new DOMException("Cancelled", "AbortError"); } });
    });
    await share.tap();
    assert.equal(await page.evaluate(() => navigator.clipboard.readText()), "clipboard before sharing");
    assert.equal(await page.locator("#form-dialog").isVisible(), false);
    await page.evaluate(() => Object.defineProperty(navigator, "share", { value: undefined }));
    await share.tap();
    await page.getByRole("dialog", { name: "文件预览" }).getByRole("status")
      .getByText("已复制照片链接", { exact: true }).waitFor();
    assert.equal(await page.evaluate(() => navigator.clipboard.readText()), shared.url);
    await page.evaluate(() => Object.defineProperty(navigator, "clipboard", { value: undefined }));
    await share.tap();
    assert.equal(await page.getByRole("textbox", { name: "照片链接" }).inputValue(), shared.url);
    await page.locator("#dialog-submit").click();
    await share.tap();
    await page.getByRole("textbox", { name: "照片链接" }).waitFor();
    await page.goBack();
    await page.locator("#viewer").waitFor({ state: "hidden" });
    assert.equal(await page.locator("#form-dialog").isVisible(), false);
    await page.goForward();
    await page.locator("#viewer[open]").waitFor();
    assert.equal(await page.locator("#viewer-title").textContent(), names[1]);
    assert.equal(page.url(), shared.url);
    await page.evaluate(() => {
      Object.defineProperty(navigator, "share", { value: () => new Promise((_, reject) => {
        window.failShare = () => reject(new Error("Share unavailable"));
      }) });
    });
    await share.tap();
    await page.locator("#viewer-prev").tap();
    await page.evaluate(() => window.failShare());
    assert.equal(await page.locator("#form-dialog").isVisible(), false);
    assert.equal(await page.locator("#viewer-title").textContent(), names[0]);
    record("Back dismisses the manual link with its photo, Forward reopens the photo, and a late share failure cannot cover the next photo");
    await page.locator("#viewer-close").click();
    await page.getByRole("article", { name: names[1], exact: true }).locator(".file-menu-button").tap();
    await page.getByRole("menuitem", { name: "复制链接", exact: true }).click();
    const original = new URL(await page.getByRole("textbox", { name: "文件链接" }).inputValue());
    assert.equal(original.pathname, "/api/file");
    assert.equal(original.searchParams.get("file"), dir + "/" + names[1]);
    record("on a 320px touch screen, photo sharing handles native share, visible in-preview clipboard confirmation, manual copy and cancellation");

    const received = await recipient.newPage();
    async function signInAt(url, username) {
      await recipient.clearCookies();
      await received.goto(url);
      await received.getByLabel("用户名", { exact: true }).fill(username);
      await received.getByLabel("密码", { exact: true }).fill(password);
      await received.getByRole("button", { name: "登录", exact: true }).click();
    }
    await signInAt(link.href, "browser-test");
    const current = received.locator("#viewer[open] #viewer-title").filter({ hasText: names[1] });
    await current.waitFor();
    await received.waitForFunction(() => document.querySelector("#viewer-stage img")?.naturalWidth > 0);
    assert.equal(received.url(), shared.url);
    await received.reload();
    await current.waitFor();
    await received.locator("#viewer-close").click();
    await received.locator("#viewer").waitFor({ state: "hidden" });
    assert.equal(new URL(received.url()).searchParams.get("dir"), dir);
    await received.getByRole("article", { name: names[1], exact: true }).waitFor();
    await received.goForward();
    await current.waitFor();
    record("a new recipient signs in to the exact photo, reloads it, closes to its album and reopens it with Forward");

    await signInAt(base + "/?dir=" + encodeURIComponent(dir), "browser-test");
    await received.getByRole("article", { name: names[1], exact: true }).waitFor();
    assert.equal(new URL(received.url()).searchParams.get("dir"), dir);
    assert.equal(await received.locator("#viewer").isVisible(), false);
    record("signing in through an album link returns directly to that album");

    await signInAt(link.href, "share-list-only");
    await received.getByText("照片不存在或无权查看", { exact: true }).waitFor();
    await received.getByRole("article", { name: names[1], exact: true }).waitFor();
    assert.equal(await received.locator("#viewer").isVisible(), false);
    assert.equal(new URL(received.url()).searchParams.get("dir"), dir);
    record("an account with file access disabled stays in its permitted album when opening a photo link");

    await fs.unlink(path.join(album, names[1]));
    await signInAt(link.href, "browser-test");
    await received.getByText("照片不存在或无权查看", { exact: true }).waitFor();
    await received.waitForURL(url => url.searchParams.get("dir") === dir);
    assert.equal(await received.locator("#viewer").isVisible(), false);
    record("a removed shared photo leaves its recipient in the containing album with a clear message");

    const scopedAlbum = path.join(data, "旅行照片", dir);
    const familyPhoto = "只在家庭相册.png";
    await fs.mkdir(scopedAlbum);
    await fs.copyFile(path.join(data, "海边.png"), path.join(scopedAlbum, familyPhoto));
    await signInAt(base + "/?dir=", "share-family");
    const folder = received.getByRole("article", { name: dir, exact: true });
    // Read the actual generated link through the manual-copy dialog.
    await received.evaluate(() => Object.defineProperty(navigator, "clipboard", { value: undefined }));
    async function copiedLink(menuItem) {
      await received.getByRole("menuitem", { name: menuItem, exact: true }).click();
      const url = new URL(await received.getByRole("textbox", { name: "文件链接" }).inputValue());
      await received.locator("#dialog-submit").click();
      return url;
    }
    await folder.click({ button: "right" });
    const albumLink = await copiedLink("复制链接");
    assert.equal(albumLink.origin, base);
    assert.deepEqual([...albumLink.searchParams], [["album", "旅行照片/" + dir]]);
    await folder.click();
    await received.getByRole("article", { name: familyPhoto, exact: true }).waitFor();
    await received.locator("#more-button").click();
    assert.equal((await copiedLink("复制目录链接")).href, albumLink.href);
    await signInAt(albumLink.href, "browser-test");
    await received.getByRole("article", { name: familyPhoto, exact: true }).waitFor();
    assert.equal(await received.getByRole("article", { name: names[0], exact: true }).count(), 0);
    await received.reload();
    await received.getByRole("article", { name: familyPhoto, exact: true }).waitFor();
    record("folder and current-album sharing open the same nested album across account roots, login and reload");

    const otherAlbum = new URL(albumLink);
    otherAlbum.searchParams.set("album", dir);
    await signInAt(otherAlbum.href, "share-family");
    await received.getByText("相册不存在或无权查看", { exact: true }).waitFor();
    await folder.waitFor();
    assert.equal(await received.getByRole("article", { name: familyPhoto, exact: true }).count(), 0);
    await received.goto(base + "/?dir=" + encodeURIComponent(dir));
    await received.getByRole("article", { name: familyPhoto, exact: true }).waitFor();
    record("an inaccessible album share never opens a namesake while existing account-relative navigation links still work");
  } finally {
    await Promise.all([sender.close(), recipient.close()]);
  }
};
