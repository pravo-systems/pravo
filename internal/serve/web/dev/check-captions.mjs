// Checks what a card says in headless Chrome, on the fixtures that have notes (platform) and on a first view that is too small
// to read (groups: 12 groups of 5, 278 resources):
//
//   - a resource with a note shows its first sentence as the caption of its card, on at most two lines, cut at a word; the type
//     is on the second line when one line holds the caption, and a card with no note is drawn as before
//   - the caption shows and hides with the name when the picture is zoomed
//   - a card of a group with a note shows its caption in place of the count
//   - at the zoom of a picture that fits all of an estate, the names of the groups at the top level are drawn larger than the
//     text that is too small to read, with the caption after them as far as it fits, and a card of a collapsed group says its name
//
//   node check-captions.mjs
//
// It needs Chrome (the CHROME variable names it) and skips itself, with exit status 0, when it finds none.

import { Browser, findChrome, serve } from './cdp-driver.mjs';

const chrome = findChrome();
if (!chrome) { console.log('skipped: no Chrome (set CHROME)'); process.exit(0); }

let failed = 0;
const check = (ok, msg) => { if (!ok) { failed++; console.log('FAIL', msg); } return ok; };

const srv = await serve();
const b = await Browser.launch(chrome, 1440, 900);
try {
  await b.init();
  await b.size(1440, 900);
  const wait = (ms) => new Promise((r) => setTimeout(r, ms));
  let n = 0;
  // the query changes each time, so that the page is loaded again and not only moved by its fragment
  const open = async (q) => { await b.load(`http://127.0.0.1:${srv.port}/index.html?${q.replace('#', `&n=${++n}#`)}`); await wait(600); };

  // ---- the groups estate, every group open: Fit makes the cards too small to read ----
  await open('mock=groups#/?motion=off&expand=all&zoom=fit');
  const far = await b.eval(`(() => {
    const { gv } = window.__pravo;
    const heads = [...document.querySelectorAll('.lane-head:not(.deep)')].map((h) => {
      const t = h.querySelector('.bandl'), c = h.querySelector('.bandcap');
      return { name: t.textContent, px: t.getBoundingClientRect().height, cap: c ? c.textContent : '', capPx: c ? c.getBoundingClientRect().height : 0 };
    });
    return { k: gv.view.k, heads, lab: getComputedStyle(document.querySelector('.node .nm') || document.body).opacity };
  })()`);
  check(far.k < 0.3, `the estate does not fit legibly: k = ${far.k}`);
  check(far.heads.length === 12, `12 top-level groups have a title: ${far.heads.length}`);
  check(far.heads.every((h) => h.px >= 9), `the titles of the groups at the top level are legible (at least 9 px high): ${JSON.stringify(far.heads.map((h) => [h.name, Math.round(h.px)]))}`);
  const withNote = far.heads.filter((h) => ['accounts', 'audit', 'billing', 'alerts'].includes(h.name));
  check(withNote.some((h) => h.cap), 'a group with a note shows its caption beside its title when it fits');
  check(far.heads.every((h) => !h.cap || /^[A-Z][^]*[.…]$/.test(h.cap)), `a caption is whole words ending at a stop or an ellipsis: ${JSON.stringify(far.heads.map((h) => h.cap).filter(Boolean))}`);

  // ---- every group closed, and a zoom that is too small for the names of the cards ----
  await open('mock=groups#/?motion=off&collapse=all&zoom=0.2');
  const cards = await b.eval(`(() => [...document.querySelectorAll('.ns-item')].map((c) => { const f = c.querySelector('.nmf'); return { name: c.querySelector('.nm') && c.getAttribute('aria-label'), far: f ? f.textContent : null, shown: f ? getComputedStyle(f).display !== 'none' && getComputedStyle(f).opacity > 0.5 : false }; }))()`);
  check(cards.length >= 12, `the cards are there: ${cards.length}`);
  check(cards.every((c) => c.far && c.shown), `a card too small for its name says it in its place: ${JSON.stringify(cards.slice(0, 3))}`);
  await open('mock=groups#/?motion=off&collapse=all&zoom=1');
  const near = await b.eval(`(() => [...document.querySelectorAll('.ns-item .nmf')].every((f) => getComputedStyle(f).display === 'none' || getComputedStyle(f).opacity < 0.05))()`);
  check(near, 'the far name is gone when the name of the card can be read');

  // ---- one name per card at every zoom: the large name takes the place of the name, the type and the caption ----
  // The switch is at lab < 0.5 (k < about 0.41); the sweep runs across it.
  for (const z of [0.2, 0.28, 0.35, 0.4, 0.41, 0.42, 0.45, 0.5, 0.6, 1]) {
    await open(`mock=groups#/?motion=off&collapse=all&zoom=${z}`);
    const names = await b.eval(`(() => {
      const shown = (e) => { if (!e) return false; const c = getComputedStyle(e); return c.display !== 'none' && +c.opacity > 0.02 && !!e.textContent; };
      return [...document.querySelectorAll('.ns-item')].map((c) => ({
        id: c.dataset.id,
        names: [...c.querySelectorAll('.nm, .nmf')].filter(shown).map((e) => e.textContent),
        others: [...c.querySelectorAll('.cap, .ty')].filter(shown).length,
      }));
    })()`);
    check(names.length >= 12, `zoom ${z}: the cards are there`);
    for (const c of names) {
      const lowered = z <= 0.4;
      if (lowered && c.names.length) check(c.names.length === 1 && c.others === 0, `zoom ${z}: ${c.id} has one name and no caption or type under it: ${JSON.stringify(c)}`);
      else check(c.names.length <= 1, `zoom ${z}: ${c.id} has at most one name: ${JSON.stringify(c)}`);
    }
    if (z <= 0.4) check(names.every((c) => c.names.length === 1), `zoom ${z}: every card says its name`);
  }

  // ---- captions on the cards ----
  await open('mock=groups#/?motion=off&collapse=all&zoom=1');
  const group = await b.eval(`(() => [...document.querySelectorAll('.ns-item')].map((c) => ({ id: c.dataset.id, caps: [...c.querySelectorAll('.cap')].map((t) => t.textContent), ty: [...c.querySelectorAll('.ty')].map((t) => t.textContent), h: c.querySelector('.box').getAttribute('height') })))()`);
  const noted = group.find((g) => g.id === 'ns:accounts');
  const plain = group.find((g) => g.id === 'ns:auth');
  check(noted && noted.caps.length >= 1 && noted.caps.length <= 2, `a group with a note has a caption of one or two lines: ${JSON.stringify(noted)}`);
  check(plain && plain.caps.length === 0 && +plain.h < +noted.h, `a group with no note has none and is the shorter card: ${JSON.stringify(plain)}`);

  // a resource with a note: platform has none, so the groups estate does (a node in every third group)
  await open('mock=groups#/?motion=off&expand=all&zoom=1&sel=accounts');
  const nodes = await b.eval(`(() => [...document.querySelectorAll('.node')].map((c) => ({ caps: [...c.querySelectorAll('.cap')].map((t) => t.textContent), ty: [...c.querySelectorAll('.ty')].map((t) => t.textContent), h: +c.querySelector('.box').getAttribute('height') })))()`);
  const capped = nodes.filter((n) => n.caps.length);
  const bare = nodes.filter((n) => !n.caps.length);
  check(capped.length > 0 && bare.length > 0, `some resources have a note and some have none: ${capped.length} and ${bare.length}`);
  check(capped.every((n) => n.caps.length <= 2 && n.h > 52), 'a captioned card has at most two lines and is taller');
  check(capped.every((n) => n.caps.length === 2 || n.ty.length === 1), 'the type takes the second line when the caption has one');
  check(bare.every((n) => n.h === 52 && n.ty.length === 1), 'a card with no note is drawn as before');
  check(capped.every((n) => n.caps.every((c) => !/\s…$/.test(c))), 'an ellipsis follows a word');

  // zoomed out, the caption hides with the name
  await open('mock=groups#/?motion=off&expand=all&zoom=0.35&sel=accounts');
  const hid = await b.eval(`(() => { const c = document.querySelector('.node .cap'); const n = document.querySelector('.node .nm'); return c && n ? [getComputedStyle(c).opacity, getComputedStyle(n).opacity] : null; })()`);
  check(hid && hid[0] === hid[1], `the caption and the name fade together: ${JSON.stringify(hid)}`);
} finally {
  await b.close();
  srv.close();
}
if (failed) process.exit(1);
console.log('captions: ok');
