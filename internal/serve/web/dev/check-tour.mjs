// Checks which view a step of a tour shows (tourView in ../assets/tour.js). No DOM, no browser.
//
//   node check-tour.mjs

import { tourView } from '../assets/tour.js';

let failed = 0;
const eq = (got, want, msg) => { if (got !== want) { failed++; console.log(`FAIL ${msg}: got ${JSON.stringify(got)}, want ${JSON.stringify(want)}`); } };

eq(tourView({ view: 'environments', say: 'x' }, 'graph'), 'environments', 'a step with a view goes to it');
eq(tourView({ view: 'environments', say: 'x' }, 'environments'), '', 'a step with the view that is open stays');
// the step after a view step, which names a place and no view, goes back to the inventory
eq(tourView({ at: 'net', say: 'x' }, 'environments'), 'graph', 'at after a section goes to the graph');
eq(tourView({ at: 'net', say: 'x' }, 'policies'), 'graph', 'at after policies goes to the graph');
eq(tourView({ at: 'net', say: 'x' }, 'graph'), '', 'at in the graph stays');
eq(tourView({ at: 'net', say: 'x' }, 'list'), '', 'at in the list stays in the inventory');
eq(tourView({ at: 'net', view: 'graph', say: 'x' }, 'environments'), 'graph', 'an explicit view still works');
eq(tourView({ say: 'only words' }, 'environments'), '', 'a step with neither stays where it is');
if (failed) process.exit(1);
console.log('tour: ok');
