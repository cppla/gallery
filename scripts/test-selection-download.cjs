const assert = require("node:assert/strict");
const fs = require("node:fs/promises");
const path = require("node:path");
const { spawnSync } = require("node:child_process");

async function checkArchive(download, expectedNames) {
  const contents = spawnSync("python3", ["-c", [
    "import json,sys,zipfile",
    "with zipfile.ZipFile(sys.argv[1]) as z:",
    "    assert all(z.read(name) == name.encode('utf-8') for name in z.namelist())",
    "    print(json.dumps(z.namelist()))",
  ].join("\n"), await download.path()], { encoding: "utf8" });
  assert.equal(contents.status, 0, contents.stderr);
  assert.deepEqual(JSON.parse(contents.stdout).sort(), [...expectedNames].sort());
}

module.exports = async function testSelectionDownload({ browser, context, base, data, record }) {
  const dir = "批量下载";
  const names = Array.from({ length: 100 }, (_, i) => `旅行照片 #+& 海边 ${i}.txt`);
  await fs.mkdir(path.join(data, dir));
  await Promise.all([...names, "未选中.txt"].map(name => fs.writeFile(path.join(data, dir, name), name)));
  const mobile = await browser.newContext({
    storageState: await context.storageState(), viewport: { width: 390, height: 844 },
    isMobile: true, hasTouch: true, acceptDownloads: true,
  });
  let releaseFirst;
  const firstGate = new Promise(resolve => { releaseFirst = resolve; });
  try {
    const page = await mobile.newPage();
    page.setDefaultTimeout(10000);
    const albumURL = base + "/?dir=" + encodeURIComponent(dir);
    const endpoint = base + "/api/download_selection_zip";
    let newTabs = 0;
    let preparations = 0;
    page.on("request", request => {
      if (request.url() === endpoint && request.method() === "POST") preparations++;
    });
    mobile.on("page", () => newTabs++);
    await page.goto(albumURL);
    const search = page.locator("#search");
    const checkbox = name => page.getByRole("article", { name, exact: true }).getByRole("checkbox");
    const button = page.locator("#selection-actions").getByRole("button", { name: "打包下载" });
    await search.fill("旅行照片");
    await checkbox(names[0]).check();
    await page.locator("#select-all").check();
    await page.evaluate(() => window.scrollTo(0, document.documentElement.scrollHeight / 2));
    const toolbar = page.locator("#selection-toolbar");
    const visibleAtBottom = await toolbar.evaluate(bar => {
      const rect = bar.getBoundingClientRect();
      return window.scrollY > innerHeight && rect.top > innerHeight / 2 &&
        Math.abs(rect.bottom - innerHeight) < 2 && rect.width <= innerWidth;
    });
    assert.ok(visibleAtBottom, "mobile actions stay at the bottom when picking far down the album");
    const more = toolbar.getByRole("button", { name: "更多", exact: true });
    await more.tap();
    await page.getByRole("menuitem", { name: "复制到…" }).waitFor();
    assert.equal(await page.getByRole("menuitem", { name: "删除" }).isVisible(), true);
    await page.keyboard.press("Escape");
    record("mobile selection actions stay in reach after scrolling and expose additional actions under More");

    // Hold the first selection's response while the user changes the selection
    // and downloads a second ZIP. Both requests use the real archive service.
    await page.route(endpoint, async route => {
      const response = await route.fetch();
      await firstGate;
      await route.fulfill({ response });
    }, { times: 1 });
    const [firstRequest] = await Promise.all([page.waitForRequest(endpoint), button.tap()]);
    assert.equal(firstRequest.method(), "POST");
    const form = new URLSearchParams(firstRequest.postData());
    assert.equal(form.get("prepare"), "1");
    const manifest = form.get("items");
    assert.ok(new URLSearchParams({ items: manifest }).toString().length > 8192);
    assert.deepEqual(JSON.parse(manifest).map(i => i.path).sort(), names.map(name => dir + "/" + name).sort());
    const preparing = toolbar.getByRole("button", { name: "正在准备", exact: true });
    await preparing.waitFor();
    assert.ok(await preparing.isDisabled());
    const at = await preparing.boundingBox();
    await page.touchscreen.tap(at.x + at.width / 2, at.y + at.height / 2);

    await page.locator("#clear-selection").tap();
    const smaller = names.slice(0, 2);
    for (const name of smaller) await checkbox(name).check();
    const [second] = await Promise.all([page.waitForEvent("download"), button.tap()]);
    await checkArchive(second, smaller);
    const firstDownload = page.waitForEvent("download");
    releaseFirst();
    const first = await firstDownload;
    await checkArchive(first, names);
    assert.equal(preparations, 2, "two taps on the pending selection and one different selection prepare just two ZIPs");
    assert.notEqual(first.url(), second.url());
    for (const download of [first, second]) {
      assert.equal(download.suggestedFilename(), "selection.zip");
      const url = new URL(download.url());
      assert.equal(url.origin + url.pathname, endpoint);
      assert.deepEqual([...url.searchParams.keys()], ["ticket"]);
      assert.ok(url.searchParams.get("ticket"));
    }
    assert.equal(newTabs, 0);
    assert.equal(page.url(), albumURL);
    record("mobile overlapping ZIP downloads keep one tab and return exactly the 100-file and 2-file selections");

    // A stale list can still show a file removed from disk after selection.
    await fs.unlink(path.join(data, dir, smaller[0]));
    const [failed] = await Promise.all([page.waitForResponse(endpoint), button.tap()]);
    assert.equal(failed.status(), 400);
    const { error } = await failed.json();
    assert.ok(error);
    await page.locator("#toast-region").getByText(error, { exact: true }).waitFor();
    assert.equal(page.url(), albumURL);
    assert.equal(await search.inputValue(), "旅行照片");
    assert.equal(await page.locator("#selection-count").innerText(), "已选 2 项");
    assert.equal(newTabs, 0);
    await fs.writeFile(path.join(data, dir, smaller[0]), smaller[0]);
    const [retry] = await Promise.all([page.waitForEvent("download"), button.tap()]);
    await checkArchive(retry, smaller);
    record("a failed ZIP preparation shows its error and can retry the same selection in the same tab");

    const extra = Array.from({ length: 900 }, (_, i) => "补充-" + i + ".txt");
    for (let i = 0; i < extra.length; i += 50)
      await Promise.all(extra.slice(i, i + 50).map(name => fs.writeFile(path.join(data, dir, name), name)));
    await search.fill("");
    await page.reload();
    await page.locator('#files:not([aria-busy]) article[aria-setsize="1001"]').first().waitFor();
    await page.locator("#select-all").check();
    const before = preparations;
    await button.tap();
    await page.locator(".toast.error").filter({ hasText: "一次最多打包下载 1000 项" }).waitFor();
    assert.equal(preparations, before);
    assert.equal(await page.locator("#selection-count").innerText(), "已选 1001 项");
    await search.fill("未选中");
    await checkbox("未选中.txt").uncheck();
    const [full] = await Promise.all([page.waitForEvent("download"), button.tap()]);
    await checkArchive(full, [...names, ...extra]);
    record("a phone explains the ZIP limit before sending 1001 picks and lets the user remove one to download all 1000 remaining picks");
  } finally {
    releaseFirst();
    await mobile.close();
  }
};
