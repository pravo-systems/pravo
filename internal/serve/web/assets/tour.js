// The tour strip: a guided tour that an author wrote ($tours) is walked step by step. Each step names a place (a
// resource or a group, or a view) and says a few words about it; the strip shows the words and moves the viewer to
// the place. It only reads and moves the viewer: nothing here runs a command or writes a file.

import { h, clear } from './util.js';
import { makeCtx, inline } from './notes.js';

// tourView is the view that a step of a tour shows, given the view that is on screen; '' when the step leaves it as it is. A step
// that names a view goes to it. A step that names a place and no view goes to the inventory, since a resource and a group are
// there, and stays in the list when that is the inventory the reader has open: a step after one that showed another section
// does not stay in that section. A step with neither stays where it is.
export function tourView(st, current) {
  if (st.view) return st.view === current ? '' : st.view;
  if (!st.at || current === 'graph' || current === 'list') return '';
  return 'graph';
}

export class TourStrip {
  constructor(el, cb) {
    this.el = el;
    this.cb = cb; // go(step), model()
    this.tour = null;
    this.i = 0;
    el.addEventListener('keydown', (e) => { if (e.key === 'Escape') { e.stopPropagation(); this.stop(); } });
  }

  get active() { return !!this.tour; }

  start(tour) {
    if (!tour || !tour.steps || !tour.steps.length) return;
    this.tour = tour;
    this.i = 0;
    this.show();
  }

  stop() {
    this.tour = null;
    this.el.hidden = true;
    clear(this.el);
  }

  step(d) {
    if (!this.tour) return;
    const n = this.i + d;
    if (n < 0 || n >= this.tour.steps.length) return;
    this.i = n;
    this.show();
  }

  show() {
    const t = this.tour, st = t.steps[this.i], last = this.i === t.steps.length - 1;
    const ctx = makeCtx(this.cb.model());
    this.cb.go(st);
    clear(this.el);
    this.el.hidden = false;
    this.el.append(
      h('div', { class: 'tr-head' },
        h('span', { class: 'tr-eyebrow' }, 'Tour'),
        h('b', { class: 'tr-name' }, t.name),
        h('span', { class: 'tr-n dim' }, `${this.i + 1} of ${t.steps.length}`),
        h('span', { class: 'grow' }),
        h('button', { class: 'ps-x', type: 'button', 'aria-label': 'End the tour', 'data-tip': 'End the tour', on: { click: () => this.stop() } }, h('span', { class: 'i i-x', 'aria-hidden': 'true' }))),
      st.title ? h('h3', { class: 'tr-title' }, st.title) : null,
      h('p', { class: 'tr-say' }, inline(st.say, ctx)),
      h('div', { class: 'tr-nav' },
        h('button', { class: 'btn', type: 'button', disabled: this.i === 0, on: { click: () => this.step(-1) } }, 'Back'),
        h('button', { class: 'btn', type: 'button', on: { click: () => (last ? this.stop() : this.step(1)) } }, last ? 'Done' : 'Next')));
  }
}
