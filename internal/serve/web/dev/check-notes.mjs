// Checks the small pure parts of the notes in the viewer (../assets/notes.js): when a warning is shown, and whose warnings the plan
// strip lists. No DOM, no browser.
//
//   node check-notes.mjs

import { warnOf, stripNotes, parseNote, inlineTokens } from '../assets/notes.js';

let failed = 0;
const eq = (got, want, msg) => { if (JSON.stringify(got) !== JSON.stringify(want)) { failed++; console.log(`FAIL ${msg}: got ${JSON.stringify(got)}, want ${JSON.stringify(want)}`); } };

const about = { summary: 'The web tier.', warn: 'Replacing it renames the site.' };
eq(warnOf(about, { action: 'replace' }), 'Replacing it renames the site.', 'a plan that replaces shows the warning');
eq(warnOf(about, { action: 'update' }), 'Replacing it renames the site.', 'a plan that updates shows the warning');
eq(warnOf(about, { action: 'no-op' }), '', 'no change, no warning');
eq(warnOf(about, { action: 'read' }), '', 'a read, no warning');
eq(warnOf(about, {}), '', 'no plan, no warning');
eq(warnOf({ summary: 'x' }, { action: 'update' }), '', 'a note with no warning');
eq(warnOf(null, { action: 'update' }), '', 'no note');

const notes = [{ addr: 'app.web', warn: 'Replacing it renames the site.' }];
// a stored plan that is laid over the graph: its warnings are the graph's plan, when that is the same plan
eq(stripNotes({ id: 'plan-1' }, null, { id: 'plan-1', notes }), notes, 'stored plan');
eq(stripNotes({ id: 'plan-1' }, null, { id: 'plan-2', notes }), null, 'the graph holds another plan');
// a plan from a file (pravo serve --plan plan.pravo) has no id, and the strip lists its warnings too
eq(stripNotes(null, { file: 'plan.pravo', notes }, { file: 'plan.pravo', notes }), notes, 'plan from a file');
eq(stripNotes(null, { file: 'plan.pravo' }, { file: 'plan.pravo' }), null, 'plan from a file with no warnings');
eq(stripNotes(null, null, null), null, 'no plan');

// ---- the Markdown of a note ----
const kinds = (text) => inlineTokens(text).map((k) => k.t + ':' + k.text);
eq(kinds('This is **bold** and *italic* text.'), ['text:This is ', 'strong:bold', 'text: and ', 'em:italic', 'text: text.'], 'bold and italic');
eq(kinds('__bold__ and _italic_'), ['strong:bold', 'text: and ', 'em:italic'], 'underscores');
eq(kinds('the random_pet type and snake_case_name'), ['text:the random_pet type and snake_case_name'], 'an underscore in a name is not a mark');
eq(kinds('2 * 3 * 4'), ['text:2 * 3 * 4'], 'a star between spaces is not a mark');
eq(kinds('**bold with `code`**'), ['strong:bold with `code`'], 'bold holds code, which is drawn inside it');
eq(kinds('a `**not bold**` b'), ['text:a ', 'code:**not bold**', 'text: b'], 'code is not read for marks');
eq(kinds('see [the runbook](https://x.test/r) and https://y.test/z.'), ['text:see ', 'link:the runbook', 'text: and ', 'link:https://y.test/z', 'text:.'], 'links');
eq(kinds('go to [[net.vpc]]'), ['text:go to ', 'ref:net.vpc'], 'address');
// raw HTML and images are text: nothing in the subset makes an element of them
eq(kinds('<script>x</script> ![alt](https://x.test/i.png)'), ['text:<script>x</script> !', 'link:alt'], 'html is text, an image is a link');
eq(kinds('[x](javascript:alert(1))'), ['text:[x](javascript:alert(1))'], 'only an https link is a link');

const blocks = (text) => parseNote(text).map((b) => JSON.stringify(b));
eq(parseNote('1. First step\n2. Second step\n\nThen text.'), [{ t: 'ol', items: ['First step', 'Second step'] }, { t: 'p', text: 'Then text.' }], 'numbered list');
eq(parseNote('- one\n- two\n1) three'), [{ t: 'ul', items: ['one', 'two'] }, { t: 'ol', items: ['three'] }], 'a list that changes kind is two lists');
eq(parseNote('| Name | Owner |\n|------|-------|\n| net  | platform |\n| app  | web |\n\nAfter.'),
  [{ t: 'table', head: ['Name', 'Owner'], rows: [['net', 'platform'], ['app', 'web']] }, { t: 'p', text: 'After.' }], 'pipe table');
eq(parseNote('Name | Owner\n--- | ---\nnet | platform'), [{ t: 'table', head: ['Name', 'Owner'], rows: [['net', 'platform']] }], 'a table with no outer pipes');
eq(parseNote('| a | b |\n|---|---|\n| x \\| y | z |'), [{ t: 'table', head: ['a', 'b'], rows: [['x | y', 'z']] }], 'an escaped pipe');
eq(parseNote('a line with | a pipe\nand nothing else'), [{ t: 'p', text: 'a line with | a pipe and nothing else' }], 'a pipe is not a table');
eq(parseNote('# Title\n\nBody\ncontinues.\n\n```\nraw **text**\n```\n\n> quoted\n> twice\n\n---'),
  [{ t: 'h', text: 'Title' }, { t: 'p', text: 'Body continues.' }, { t: 'code', text: 'raw **text**' }, { t: 'quote', text: 'quoted twice' }, { t: 'hr' }], 'headings, code, quotes and rules');
eq(blocks(''), [], 'no text');
if (failed) process.exit(1);
console.log('notes: ok');
