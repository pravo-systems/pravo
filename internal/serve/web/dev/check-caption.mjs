// Checks wrapCaption (../assets/caption.js): the caption of a card wraps to a second line before it is cut, and is cut at a
// word. No DOM, no browser.
//
//   node check-caption.mjs

import { wrapCaption, fitLine } from '../assets/caption.js';
import { captionOf, nodeHeight, cardHeight } from '../assets/model.js';
import { G } from '../assets/layout.js';

let failed = 0;
const check = (ok, msg) => { if (!ok) { failed++; console.log('FAIL', msg); } };
const eq = (got, want, msg) => check(JSON.stringify(got) === JSON.stringify(want), `${msg}: got ${JSON.stringify(got)}, want ${JSON.stringify(want)}`);

eq(wrapCaption('The order ledger.', 24), { lines: ['The order ledger.'], cut: false }, 'short');
eq(wrapCaption('The roles AI sessions sign in with.', 24), { lines: ['The roles AI sessions', 'sign in with.'], cut: false }, 'wraps before it cuts');
eq(wrapCaption('', 24), { lines: [], cut: false }, 'empty');
// a long sentence ends its second line at a word
const long = wrapCaption('A pet that names the primary thing, which is a rather long sentence that goes on and on', 24);
check(long.cut && long.lines.length === 2, 'long sentence has two lines and is cut');
check(long.lines[1].endsWith('…') && !/\s…$/.test(long.lines[1]), `ellipsis follows a word: ${long.lines[1]}`);
const words = new Set('A pet that names the primary thing, which is a rather long sentence that goes on and on'.split(' '));
for (const l of long.lines) for (const w of l.replace(/…$/, '').split(' ')) check(words.has(w), `"${w}" is a whole word of the text`);
check(long.lines.every((l) => l.length <= 24), 'no line is over its width');
// the first line may be narrower than the second
const narrow = wrapCaption('Takes card payments every order passes', 10, 24);
check(narrow.lines[0].length <= 10 && narrow.lines[1].length <= 24, `narrow first line: ${JSON.stringify(narrow)}`);
// a word wider than a line is cut, since nothing else fits it
eq(wrapCaption('Supercalifragilisticexpialidocious end', 10, 10).lines[0], 'Supercali…', 'a single long word');
// every width: no line is over it, and a cut ends in an ellipsis
for (let w = 6; w < 40; w++) {
  const r = wrapCaption('The roles AI sessions sign in with, and then some more words follow here', w, w);
  check(r.lines.length <= 2 && r.lines.every((l) => l.length <= w), `width ${w}: ${JSON.stringify(r)}`);
  if (r.cut) check(r.lines[r.lines.length - 1].endsWith('…'), `width ${w}: a cut ends in an ellipsis`);
}
// a resource with a note has a taller card, one without keeps the size it had; an output, an environment variable and a secret keep theirs
const res = { mode: 'managed', type: 'aws_s3_bucket', provider: '$aws' };
check(nodeHeight({ ...res, note: 'Holds the exports.' }) === G.HN && nodeHeight({ ...res, note: 'Holds the exports.' }) > G.H, 'a noted resource is taller');
check(nodeHeight(res) === G.H, 'a resource with no note keeps its height');
check(nodeHeight({ mode: 'output', type: 'output', note: 'x' }) === G.H && captionOf({ type: 'env', note: 'x' }) === '', 'outputs and variables have no caption');
check(cardHeight(3, true) === cardHeight(3, false) + G.CAP, 'a group card with a note is taller by one line');
// one line: whole when it fits, else cut at a word, and nothing when not even a word fits
eq(fitLine('The services customers use.', 40), 'The services customers use.', 'fitLine whole');
eq(fitLine('The services customers use.', 20), 'The services…', 'fitLine cut at a word');
eq(fitLine('The services customers use.', 15), 'The services…', 'fitLine at the end of a word');
eq(fitLine('The services customers use.', 8), 'The…', 'fitLine keeps the first word');
eq(fitLine('The services customers use.', 5), '', 'fitLine too narrow for a word and its ellipsis');
eq(fitLine('Supercalifragilistic words', 12), '', 'fitLine drops a word that does not fit alone');
eq(fitLine('', 20), '', 'fitLine empty');
for (let w = 6; w < 40; w++) {
  const r = fitLine('The roles AI sessions sign in with, and then some more words follow here', w);
  check(r.length <= w, `fitLine width ${w}: ${r}`);
  if (r.endsWith('…')) check(!/\s…$/.test(r) && r.length > 1, `fitLine width ${w}: ellipsis follows a word: ${r}`);
}
// the room of a caption on a card with no marks, which pravo validate states (ResourceCaptionLine and GroupCaptionLine in
// internal/serve/captionfit.go): the width of the card less the margins of the text, over the advance of the face (0.6 em)
check(Math.floor((G.W - 53 - 12) / (11 * 0.6)) === 24, 'a resource has room for 24 characters on a line');
check(Math.floor((G.CW - 38 - 14) / (12 * 0.6)) === 23, 'a group has room for 23 characters on a line');
if (failed) process.exit(1);
console.log('caption: ok');
