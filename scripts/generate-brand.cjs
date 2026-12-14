#!/usr/bin/env node
// Render the original SVG locally; no web fonts, remote assets or image services.
const fs = require("node:fs/promises");
const path = require("node:path");
const { chromium } = require(process.env.PLAYWRIGHT_MODULE || path.resolve(".cache/ui-test/node_modules/playwright"));

(async () => {
  const destination = path.resolve("internal/gallery/web");
  const svg = await fs.readFile(path.join(destination, "logo.svg"), "utf8");
  const browser = await chromium.launch({ channel: "chrome", headless: true });
  try {
    const page = await browser.newPage();
    const sizes = [16, 32, 48, 64, 128, 256];
    const render = async (size) => Buffer.from(await page.evaluate(async ({ svg, size }) => {
      const image = new Image();
      image.src = "data:image/svg+xml;charset=utf-8," + encodeURIComponent(svg);
      await image.decode();
      const canvas = document.createElement("canvas");
      canvas.width = canvas.height = size;
      const context = canvas.getContext("2d");
      context.drawImage(image, 0, 0, size, size);
      return canvas.toDataURL("image/png").split(",")[1];
    }, { svg, size }), "base64");
    const frames = [];
    for (const size of sizes) frames.push(await render(size));
    const header = Buffer.alloc(6 + sizes.length * 16);
    header.writeUInt16LE(1, 2);
    header.writeUInt16LE(sizes.length, 4);
    let offset = header.length;
    for (let i = 0; i < sizes.length; i++) {
      const entry = 6 + i * 16;
      header[entry] = header[entry + 1] = sizes[i] === 256 ? 0 : sizes[i];
      header.writeUInt16LE(1, entry + 4);
      header.writeUInt16LE(32, entry + 6);
      header.writeUInt32LE(frames[i].length, entry + 8);
      header.writeUInt32LE(offset, entry + 12);
      offset += frames[i].length;
    }
    await fs.writeFile(path.join(destination, "favicon.ico"), Buffer.concat([header, ...frames]));
    await fs.writeFile(path.join(destination, "logo.png"), await render(512));
    await fs.writeFile(path.join(destination, "apple-touch-icon.png"), await render(180));
    console.log("Generated favicon.ico (16/32/48/64/128/256), logo.png (512), apple-touch-icon.png (180).");
  } finally {
    await browser.close();
  }
})().catch((error) => { console.error(error); process.exitCode = 1; });
