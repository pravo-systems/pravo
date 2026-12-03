// A screenshot check of the Fit view of an estate of 30 top-level groups that all have notes: no card draws its name twice or
// puts its caption under a large name. It reads the drawn cards in Playwright's Chromium, then saves a picture (the first
// argument is the folder, default the temporary one) for a person to look at.
//
//   node check-fit-names.mjs [DIR]
//
// It needs `playwright` (NODE_PATH may name it) and skips itself, with exit status 0, when it finds none.

import { createRequire } from 'node:module';
import { serve } from './cdp-driver.mjs';
import os from 'node:os';
import path from 'node:path';

let chromium;
try { ({ chromium } = createRequire(import.meta.url)('playwright')); } catch { console.log('skipped: no playwright'); process.exit(0); }

let failed = 0;
const check = (ok, msg) => { if (!ok) { failed++; console.log('FAIL', msg); } };
const dir = process.argv[2] || os.tmpdir();
const srv = await serve();
const browser = await chromium.launch();
try {
  const page = await browser.newPage({ viewport: { width: 1440, height: 900 }, deviceScaleFactor: 2 });
  // every group collapsed, at a zoom between the one where the names of the cards read (0.52) and the one far out (0.3)
  for (const theme of ['light', 'dark']) {
    await page.goto(`http://127.0.0.1:${srv.port}/index.html?mock=groups#/?motion=off&collapse=all&zoom=0.4&theme=${theme}`);
    await page.waitForSelector('html[data-ready="1"]');
    await page.waitForTimeout(500);
    const cards = await page.evaluate(() => {
      const shown = (e) => { const c = getComputedStyle(e); return c.display !== 'none' && +c.opacity > 0.02 && !!e.textContent; };
      return [...document.querySelectorAll('.ns-item')].map((c) => ({
        id: c.dataset.id,
        names: [...c.querySelectorAll('.nm, .nmf')].filter(shown).map((e) => e.textContent),
        under: [...c.querySelectorAll('.cap, .ty')].filter(shown).length,
      }));
    });
    check(cards.length >= 12, `${theme}: the cards are there: ${cards.length}`);
    check(cards.every((c) => c.names.length === 1 && c.under === 0), `${theme}: one name per card, nothing under it: ${JSON.stringify(cards.filter((c) => c.names.length !== 1 || c.under))}`);
    await page.screenshot({ path: path.join(dir, `fit-names-${theme}.png`) });
  }
} finally {
  await browser.close();
  srv.close();
}
if (failed) process.exit(1);
console.log('fit-names: ok');
