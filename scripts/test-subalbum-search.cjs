const assert = require("node:assert/strict");
const fs = require("node:fs/promises");
const path = require("node:path");

module.exports = async function testSubalbumSearch({ browser, context, base, data, record }) {
  const origin = "跨相册查找";
  const root = path.join(data, origin);
  const name = "海边.png";
  for (const year of ["2024", "2025"]) {
    await fs.mkdir(path.join(root, year), {recursive: true});
    await fs.copyFile(path.join(data, name), path.join(root, year, name));
  }
  await fs.writeFile(path.join(root, "2025", "海边笔记.txt"), "notes");
  await fs.copyFile(path.join(data, name), path.join(root, "2025", "山顶.png"));
  const greek = "ΔΡΟΜΟΣ.png";
  for (const dir of [root, path.join(root, "2024")])
    await fs.copyFile(path.join(data, name), path.join(dir, greek));
  const {cookies} = await context.storageState();
  const mobile = await browser.newContext({
    storageState: {cookies, origins: []}, viewport: {width: 390, height: 844}, isMobile: true, hasTouch: true,
  });
  try {
    const page = await mobile.newPage();
    page.setDefaultTimeout(10000);
    await page.goto(base + "/?dir=" + encodeURIComponent(origin));
    await page.getByRole("article", {name: "2024", exact: true}).waitFor();
    const input = page.locator("#search"), scope = page.getByRole("checkbox", {name: "包含子相册"});
    await input.fill("海边");
    await page.getByRole("heading", {name: "没有找到匹配的文件", exact:true}).waitFor();
    const panel = page.locator("#subalbum-results"), rows = panel.locator(".subalbum-result");
    assert.equal(await panel.isVisible(), false);
    await scope.tap();
    await rows.nth(2).waitFor();
    for (const query of ["ΔΡΟΜΟ", "ΔΡΟΜΟΣ", "δρομος", "δρομοσ"]) {
      const searched = page.waitForResponse(r => r.url().endsWith("/api/search_subalbums") &&
        r.request().postDataJSON().query === query);
      await input.fill(query);
      await searched;
      await rows.getByRole("button", { name: greek, exact: true }).waitFor();
      assert.equal(await page.getByRole("article", { name: greek, exact: true }).count(), 1);
    }
    record("current and nested albums match Greek filenames equally with either form of final sigma");
    await input.fill("海边");
    await rows.nth(2).waitFor();
    await page.getByRole("button", {name:"只看照片", exact:true}).tap();
    await page.waitForFunction(() => document.querySelector("#subalbum-status").textContent.includes("2 项"));
    assert.deepEqual(await rows.locator(".subalbum-location").allTextContents(), ["2024","2025"]);
    await page.waitForFunction(() => [...document.querySelectorAll(".subalbum-thumb")].filter(img => img.naturalWidth).length === 2);
    await page.setViewportSize({width:320, height:760});
    assert.equal(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth), true);
    await page.setViewportSize({width:390, height:844});
    await rows.nth(1).getByRole("button", {name, exact:true}).tap();
    await page.waitForFunction(() => {
      const img = document.querySelector("#viewer-stage img:not(.watermark)");
      return img?.complete && img.naturalWidth && new URL(img.src).searchParams.get("file")?.endsWith("2025/海边.png");
    });
    assert.equal(new URL(page.url()).searchParams.get("photo"), origin + "/2025/" + name);
    await page.waitForFunction(() => !document.querySelector("#files").hasAttribute("aria-busy"));
    assert.equal(await page.locator("#viewer-position").innerText(), "1 / 1", "exclude both a matching document and an unrelated photo");
    await page.reload();
    await page.locator("#viewer[open]").waitFor();
    await page.waitForFunction(() => !document.querySelector("#files").hasAttribute("aria-busy"));
    assert.equal(await page.locator("#viewer-position").innerText(), "1 / 1", "keep the search and photo filter on reload");
    await page.locator("#viewer-close").tap();
    await rows.nth(1).waitFor();
    assert.equal(await page.locator("#folder-name").innerText(), origin);
    assert.equal(await input.inputValue(),"海边");
    assert.equal(await scope.isChecked(),true);
    await rows.first().getByRole("button", {name:"打开所在相册 2024", exact:true}).tap();
    await page.getByRole("article", {name, exact:true}).waitFor();
    assert.equal(await page.locator("#folder-name").innerText(),"2024");
    record("mobile subalbum search distinguishes duplicate photos by location, filters photos, opens the right original and restores search in one tap even after reloading the photo");

    await page.goBack();
    await rows.nth(1).waitFor();
    await page.route("**/api/search_subalbums", route => route.fulfill({status:503,contentType:"application/json",body:JSON.stringify({error:"暂时无法搜索"})}), {times:1});
    await input.fill("笔记");
    const retry = page.getByRole("button", {name:"重新搜索", exact:true});
    await retry.waitFor();
    await retry.tap();
    await page.getByText("子相册中没有匹配项", {exact:true}).waitFor();
    await page.getByRole("button", {name:"只看照片", exact:true}).tap();
    await rows.getByRole("button", {name:"海边笔记.txt", exact:true}).waitFor();
    await input.fill("");
    assert.equal(await panel.isVisible(),false);
    record("mobile subalbum search retries in place, honours the photo filter and clears stale results");

    const photosOnly = page.locator("#photos-only");
    await input.fill("海边");
    await photosOnly.tap();
    await rows.nth(1).waitFor();
    await photosOnly.focus();
    for (const modifier of ["isComposing", "ctrlKey", "metaKey", "altKey"]) {
      await photosOnly.dispatchEvent("keydown", { key: "/", [modifier]: true });
      assert.ok(await photosOnly.evaluate(button => button === document.activeElement));
    }
    const querySelected = () => input.evaluate(node => document.activeElement === node &&
      node.selectionStart === 0 && node.selectionEnd === node.value.length);
    await photosOnly.dispatchEvent("keydown", { key: "/", code: "Digit7", shiftKey: true });
    assert.ok(await querySelected(), "some keyboards require Shift to type a slash");
    await input.evaluate(node => node.setSelectionRange(0, 0));
    await photosOnly.focus();
    await page.keyboard.press("/");
    assert.ok(await querySelected());
    await input.evaluate(node => {
      node.dispatchEvent(new CompositionEvent("compositionstart"));
      node.value = "er";
      node.dispatchEvent(new InputEvent("input", { isComposing: true }));
    });
    assert.equal(await rows.count(), 2, "uncommitted text must not replace the current results");
    await input.evaluate(node => {
      node.value = "2024";
      node.dispatchEvent(new CompositionEvent("compositionend"));
      node.dispatchEvent(new InputEvent("input"));
    });
    const reveal = page.getByRole("button", { name: "显示匹配的其他项目", exact: true });
    await reveal.tap();
    await page.getByRole("article", { name: "2024", exact: true }).waitFor();
    assert.ok(await scope.isChecked());
    assert.equal(await input.inputValue(), "2024");
    assert.equal(await photosOnly.getAttribute("aria-pressed"), "false");
    assert.ok(await reveal.isHidden());
    await input.fill("");
    record("slash selects the previous query, composition keeps results stable and a scoped photo search can reveal local folders");

    const large = path.join(root, "相机");
    const target = "IMG_0215_庙会.png";
    await fs.mkdir(large);
    await Promise.all(Array.from({length: 220}, (_, i) =>
      fs.writeFile(path.join(large, "IMG_" + String(i).padStart(4, "0") + ".txt"), "")));
    await fs.copyFile(path.join(data, name), path.join(large, target));
    await input.fill("庙会");
    await rows.getByRole("button", {name: "打开所在相册 相机", exact:true}).tap();
    await page.waitForFunction(() => document.querySelector("#folder-name").textContent === "相机" &&
      !document.querySelector("#files").hasAttribute("aria-busy"));
    const card = page.getByRole("article", {name: target, exact:true});
    assert.ok(await card.count(), "the matched card in a large album must be rendered");
    assert.ok(await card.evaluate(node => {
      const rect = node.getBoundingClientRect();
      return node === document.activeElement && rect.top >= 0 && rect.bottom <= innerHeight;
    }), "the matched card must be in view and focused after tapping its album");
    assert.equal(await card.getByRole("checkbox").isChecked(), false);
    await page.goBack();
    await rows.getByRole("button", {name: target, exact:true}).waitFor();
    assert.equal(await input.inputValue(), "庙会");
    record("opening the containing album from mobile search reveals the exact match in a 221-item album without changing the selection, and Back restores the search");
    await fs.unlink(path.join(large, target));
    await rows.getByRole("button", {name: "打开所在相册 相机", exact:true}).tap();
    await page.getByText("搜索结果已移动或删除", {exact:true}).waitFor();
    assert.equal(await card.count(), 0);
    record("opening a cached album rechecks the matching file and reports when it disappeared after the search");

    const deeper = path.join(large, "远足");
    await fs.mkdir(deeper);
    await fs.writeFile(path.join(deeper, "IMG_夏夜.txt"), "");
    await input.fill("IMG");
    await scope.tap();
    const jump = page.getByRole("button", {name: "查看子相册结果", exact:true});
    const nested = rows.getByRole("button", {name: "IMG_夏夜.txt", exact:true});
    await jump.waitFor();
    const inView = node => {
      const box = node.getBoundingClientRect();
      return box.top >= 0 && box.bottom <= innerHeight;
    };
    assert.ok(await jump.evaluate(inView), "the jump should be available before scrolling through local matches");
    assert.ok(!await nested.evaluate(inView), "the nested result starts below the large local album");
    await jump.tap();
    assert.ok(await nested.evaluate(inView));
    assert.deepEqual(await page.evaluate(() => [document.activeElement.id, location.hash]), ["subalbum-heading", ""]);
    await page.getByRole("button", {name:"返回搜索框", exact:true}).tap();
    assert.ok(await input.evaluate(node => node === document.activeElement));
    assert.ok(await input.evaluate(inView));
    assert.equal(await input.inputValue(), "IMG");
    await input.fill("夏夜");
    await nested.waitFor();
    assert.ok(await jump.isHidden(), "when only subalbums match their results are already next to the search");
    assert.ok(await nested.evaluate(inView));
    record("a phone jumps past 220 local hits to a subalbum match and returns to the same search in one tap");

    const trip = "十一假期", tripDir = path.join(deeper, trip);
    await fs.mkdir(tripDir);
    await fs.writeFile(path.join(tripDir, "第一天.txt"), "");
    await input.fill(trip);
    const tripResult = rows.getByRole("button", { name: trip, exact: true });
    await tripResult.tap();
    await page.getByRole("article", { name: "第一天.txt", exact: true }).waitFor();
    await page.goBack();
    await tripResult.waitFor();
    const historyLength = await page.evaluate(() => history.length);
    await fs.rename(tripDir, tripDir + "-移动");
    await Promise.all([
      page.waitForResponse(response => response.url().endsWith("/api/files") && response.status() === 404),
      tripResult.tap(),
    ]);
    await page.getByText("搜索结果已移动或删除", { exact: true }).last().waitFor();
    assert.equal(await page.locator("#folder-name").innerText(), "相机", "a missing album result keeps its search open");
    assert.equal(await input.inputValue(), trip);
    assert.equal(await page.evaluate(() => history.length), historyLength);
    await fs.rename(tripDir + "-移动", tripDir);
    await fs.writeFile(path.join(tripDir, "第二天.txt"), "");
    await tripResult.tap();
    await page.getByRole("article", { name: "第二天.txt", exact: true }).waitFor();
    record("a moved album result keeps the mobile search in place and a restored album opens with its current contents");

    const sunset = "晚霞.png";
    await fs.copyFile(path.join(data, name), path.join(tripDir, sunset));
    await page.goto(base + "/?dir=" + encodeURIComponent(origin + "/相机"));
    await scope.check();
    await input.fill("晚霞");
    await page.getByRole("button", { name: "只看照片", exact: true }).tap();
    const location = rows.getByRole("button", { name: "打开所在相册 远足/" + trip, exact: true });
    await location.waitFor();
    const searchHistory = await page.evaluate(() => history.length);
    await fs.rename(tripDir, tripDir + "-归档");
    await Promise.all([
      page.waitForResponse(response => response.status() === 404 && /\/api\/files(?:_stream)?$/.test(response.url())),
      location.tap(),
    ]);
    assert.equal(await page.locator("#folder-name").innerText(), "相机",
      "opening a removed containing album must keep the search on screen");
    assert.equal(await page.evaluate(() => history.length), searchHistory);
    await page.getByText("搜索结果已移动或删除", { exact: true }).last().waitFor();
    assert.equal(await input.inputValue(), "晚霞");
    assert.ok(await scope.isChecked());
    assert.equal(await page.getByRole("button", { name: "只看照片", exact: true }).getAttribute("aria-pressed"), "true");
    await fs.rename(tripDir + "-归档", tripDir);
    await location.tap();
    await page.getByRole("article", { name: sunset, exact: true }).waitFor();
    assert.equal(await page.locator("#folder-name").innerText(), trip);
    record("a renamed containing album keeps the mobile search, photo filter and history in place, and a restored album opens on retry");

    await page.clock.install();
    await page.setViewportSize({ width: 1140, height: 800 });
    await page.goto(base + "/?dir=" + encodeURIComponent(origin));
    await scope.check();
    const searchURL = "**/api/search_subalbums";
    let stalled;
    await page.route(searchURL, route => { stalled = route; }, { times: 1 });
    await Promise.all([page.waitForRequest(searchURL), input.fill("IMG")]);
    await page.clock.fastForward(31000);
    await retry.waitFor();
    assert.equal(await page.locator("#subalbum-status").innerText(), "读取超时，请重试。");
    await stalled.abort();
    await retry.click();
    const deepResult = rows.nth(100);
    await deepResult.scrollIntoViewIfNeeded();
    assert.ok(await deepResult.evaluate(inView));
    const top = await page.evaluate(() => scrollY);
    assert.ok(top > 500);
    const refresh = page.locator("#refresh-tree");
    await Promise.all([page.waitForResponse(searchURL), refresh.dblclick()]);
    await deepResult.waitFor();
    assert.ok(await deepResult.evaluate(inView));
    assert.ok(Math.abs(await page.evaluate(() => scrollY) - top) <= 1);
    await page.route(searchURL, route => route.fulfill({ status: 503, json: { error: "暂时无法搜索" } }), { times: 1 });
    await refresh.click();
    await retry.click();
    await deepResult.waitFor();
    assert.ok(Math.abs(await page.evaluate(() => scrollY) - top) <= 1, "retry restores the position before the outage");
    await refresh.evaluate(button => {
      button.click();
      window.dispatchEvent(new WheelEvent("wheel", { deltaY: -300 }));
      button.click();
    });
    await deepResult.waitFor();
    assert.ok(!await deepResult.evaluate(inView), "scrolling during a refresh cancels pending restoration");
    record("a stalled search retries in place and repeated refreshes preserve the result position until the user scrolls");

    await page.locator("#language-select").selectOption("en");
    await page.waitForFunction(() => document.documentElement.lang === "en");
    await input.fill("山顶");
    await page.getByText("1 match in subalbums", { exact: true }).waitFor();
    await input.fill("海边");
    await page.getByText("3 matches in subalbums", { exact: true }).waitFor();
    record("English subalbum search distinguishes one match from multiple matches");
  } finally {
    await mobile.close();
  }
};
