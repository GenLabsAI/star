/* Capture every Watchtower mockup screen to PNG with a local headless browser. */
const path = require('path');
const fs = require('fs');
const { chromium } = require(process.env.PLAYWRIGHT_PATH || '/tmp/pwtest/node_modules/playwright');

const OUT_DIR = path.join(__dirname, 'screens');
const BASE = process.env.WT_BASE || 'http://127.0.0.1:8123';
const ONLY = process.argv[2] || '';

const SCREENS = [
  { id: 'main-canvas', file: '01-main-canvas', w: 1440, h: 900 },
  { id: 'cloud-card-detail', file: '02-cloud-card-detail', w: 1440, h: 900 },
  { id: 'live-thread', file: '03-live-thread', w: 1440, h: 900 },
  { id: 'pending-question', file: '04-pending-question', w: 1440, h: 900 },
  { id: 'queued-prompt', file: '05-queued-prompt', w: 1440, h: 900 },
  { id: 'stopped', file: '06-stopped', w: 1440, h: 900 },
  { id: 'empty', file: '07-empty', w: 1440, h: 900 },
  { id: 'narrow', file: '08-narrow', w: 480, h: 900 }
];

(async () => {
  fs.mkdirSync(OUT_DIR, { recursive: true });
  const browser = await chromium.launch({ args: ['--no-sandbox', '--font-render-hinting=none'] });
  for (const s of SCREENS) {
    if (ONLY && s.id !== ONLY) continue;
    const page = await browser.newPage({ viewport: { width: s.w, height: s.h }, deviceScaleFactor: 1 });
    await page.goto(BASE + '/capture.html?screen=' + s.id, { waitUntil: 'networkidle' });
    await page.evaluate(() => document.fonts.ready);
    await page.waitForTimeout(250);
    const out = path.join(OUT_DIR, s.file + '.png');
    await page.screenshot({ path: out, fullPage: false });
    console.log('saved', out);
    await page.close();
  }
  await browser.close();
})().catch((e) => { console.error(e); process.exit(1); });
