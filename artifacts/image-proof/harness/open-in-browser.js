#!/usr/bin/env node
// Open one image file in Chromium and save what the browser shows.
//
// The image proof's xdg-open wrapper calls this so a double click in Star
// reaches a real browser, not just a notice. It writes a PNG of the browser
// window and a small JSON report with the file and the image's natural size.
//
//   PW_MODULE=/path/to/node_modules/playwright \
//   PLAYWRIGHT_BROWSERS_PATH=/path/to/browsers \
//   node open-in-browser.js <file> <screenshot.png> <report.json>

const fs = require("fs");
const { chromium } = require(process.env.PW_MODULE || "/tmp/pw/node_modules/playwright");

(async () => {
  const [file, shot, report] = process.argv.slice(2);
  if (!file || !shot) {
    console.error("usage: open-in-browser.js <file> <screenshot.png> [report.json]");
    process.exit(2);
  }
  const browser = await chromium.launch();
  try {
    const page = await browser.newPage({ viewport: { width: 960, height: 720 } });
    let status = null;
    try {
      const response = await page.goto("file://" + file);
      status = response ? response.status() : null;
    } catch {
      // file:// navigation has no HTTP response; the image still loads.
    }
    const image = await page.evaluate(() => {
      const img = document.querySelector("img");
      return img ? { width: img.naturalWidth, height: img.naturalHeight } : null;
    });
    await page.waitForTimeout(400);
    await page.screenshot({ path: shot });
    if (report) {
      fs.writeFileSync(report, JSON.stringify({ file, status, image }, null, 2));
    }
  } finally {
    await browser.close();
  }
})().catch((err) => {
  console.error(err);
  process.exit(1);
});
