// Checks the small pure parts of the notes in the viewer (../assets/notes.js): when a warning is shown, and whose warnings the plan
// strip lists. No DOM, no browser.
//
//   node check-notes.mjs

import { warnOf, stripNotes } from '../assets/notes.js';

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
if (failed) process.exit(1);
console.log('notes: ok');
