// The Time lapse view: the history of the estate as a film. The runs that wrote resources, oldest first, are replayed over a drawing of
// the estate in which every resource has a place of its own, so that between two steps only what a run did moves: what it added,
// changed, replaced, moved or removed lights up, and the readout says by whom and when. The drawing is of the nodes that the
// graph has and of the nodes that the runs named; the places are the namespaces in the order of their addresses, and the connections
// are left out, because a node that was removed has none to show.
//
// The page reads /api/timelapse, which is made from the transactions of the state. Nothing here runs a command or writes a file.

import { h, clear, icon, plural, stamp, clamp, fmt, motionOn, signatureMark } from './util.js';
import * as api from './api.js';
import { busy } from './ui.js';
import { linkify } from './notes.js';
import { build, activity, neighbours, HERE, GONE, CLASS, WORD, ORDER } from './lapse-model.js';

export const FOOTER = 'This page replays the runs that the state recorded. It runs nothing and writes nothing.';

const CELL = [6, 18]; // the smallest and the largest square, in pixels: the page takes the largest at which the whole estate is in view
const PLAY_MS = [150, 900]; // the time of a step while it plays: the whole film takes about fourteen seconds, within these bounds
const BAR_MAX = 34; // the tallest bar of the timeline, in pixels
const TICK_COLOUR = { add: 'green', change: 'amber', replace: 'amber', remove: 'red', move: 'blue' }; // the colour of a mark under the timeline, as the caption names it

const who = (s) => s.actor || s.user || '';
const shortRev = (rev) => (rev && rev.length > 7 ? rev.slice(0, 7) + (rev.endsWith('-dirty') ? '-dirty' : '') : rev || '');

export class TimeLapseView {
  constructor(root, cb = {}) {
    this.root = root;
    this.cb = cb; // nodes() lists the nodes of the graph, revision() is the revision of the project, onOpen(addr) opens a node in the inventory, onPick() says the picked resource or the run changed, related(addr) lists what a node depends on and what depends on it, onRoute() says the address changed
    this.doc = null;
    this.rev = '';
    this.model = null;
    this.error = '';
    this.step = -1; // the frame that is shown: 0 is before the first run
    this.want = 0; // the step that the address names, 1-based, until the document is read
    this.active = false;
    this.playing = false;
    this.timer = 0;
    this.seq = 0;
    this.sel = ''; // the resource that is picked: the panel shows it as the shown run left it
    this.tab = 'state'; // the tab of the panel: state or history
    this.rel = { deps: new Set(), used: new Set() };
    this.wantRun = ''; // a run to show when the runs are read
    this.els = {};
    this.watch = null; // the observer that fits the squares to the room
  }

  // ---- the address ----

  route() {
    return { ls: this.model && this.step > 0 && this.step < this.model.steps.length ? String(this.step) : '', lr: this.sel, lt: this.sel && this.tab === 'history' ? 'history' : '' };
  }

  setRoute(f) {
    const n = Number(f.ls);
    this.want = Number.isInteger(n) && n > 0 ? n : 0;
    this.sel = f.lr || '';
    this.tab = f.lt === 'history' ? 'history' : 'state';
    this.related();
    if (this.model && this.want) this.go(Math.min(this.want, this.model.steps.length), false);
    else if (this.model && this.els.stage) this.show(false);
  }

  // ---- the resource that is picked ----

  // pick shows a resource as the run that is shown left it; a second click on the same one lets it go. An address that is not a
  // square of the film (an output, a data source) is opened in the inventory.
  pick(addr) {
    if (!addr) { this.sel = ''; } else if (this.model && !this.model.byAddr.has(addr)) { if (this.cb.onOpen) this.cb.onOpen(addr); return; } else this.sel = addr === this.sel ? '' : addr;
    this.related();
    if (this.els.stage) this.show(false);
    const c = this.sel && this.model && this.model.byAddr.get(this.sel);
    if (c && this.els.cells && this.els.cells[c.i]) this.els.cells[c.i].scrollIntoView({ block: 'nearest', inline: 'nearest' });
    if (this.cb.onPick) this.cb.onPick();
    if (this.cb.onRoute) this.cb.onRoute();
  }

  setTab(t) {
    this.tab = t === 'history' ? 'history' : 'state';
    if (this.cb.onPick) this.cb.onPick();
    if (this.cb.onRoute) this.cb.onRoute();
  }

  // related reads what the picked resource is connected to, from what the state records now.
  related() {
    const r = this.sel && this.cb.related ? this.cb.related(this.sel) : null;
    this.rel = { deps: new Set((r && r.deps) || []), used: new Set((r && r.used) || []) };
  }

  // goToRun shows the film at the run with this id, and picks the resource when there is one.
  goToRun(id, addr) {
    if (!this.model) return false;
    const i = this.model.steps.findIndex((s) => s.id === id);
    if (i < 0) return false;
    this.stop();
    if (addr) { this.sel = addr; this.related(); }
    this.go(i + 1);
    return true;
  }

  // focusRun asks for the film at the run with this id, with the resource picked: at once when the runs are read, else when they are.
  focusRun(id, addr) {
    this.sel = addr || this.sel;
    this.related();
    this.wantRun = id;
    if (this.model) { this.goToRun(id); this.wantRun = ''; }
  }

  // asOf is what the panel is told: the run that is shown, and the nearest runs that wrote the resource before and after it.
  asOf() {
    const m = this.model, i = this.step;
    const c = m && m.byAddr.get(this.sel);
    if (!c) return null;
    const near = neighbours(m, this.sel, i);
    const step = i > 0 ? m.steps[i - 1] : null;
    const v = i > 0 ? m.frames[i].state[c.i] : -1;
    return { id: step ? step.id : '', label: step ? `After run ${i} of ${m.steps.length}` : 'Before the first run', when: step ? stamp(step.time) : '', by: step ? who(step) : '',
      here: !step ? 'before' : v === HERE ? 'here' : v === GONE ? 'gone' : 'not-yet', hasPrev: near.prev > 0, hasNext: near.next > 0, run: i, runs: m.steps.length };
  }

  picked() {
    const a = this.asOf();
    return a ? { addr: this.sel, tab: this.tab, asOf: a } : null;
  }

  // along walks to the run before or after the shown one that wrote the picked resource.
  along(dir) {
    const near = neighbours(this.model, this.sel, this.step);
    const to = dir === 'prev' ? near.prev : near.next;
    if (to) { this.stop(); this.go(to); }
  }

  // ---- loading ----

  async open() {
    this.active = true;
    if (!this.doc) this.render();
    await this.reload();
  }

  close() {
    this.active = false;
    this.stop();
  }

  // fit takes the largest square at which the whole drawing is in the room it has, so that the page needs no scrolling: the squares
  // are one size for every resource and the groups wrap, so a run of the same estate always has the same picture.
  fit() {
    const st = this.els.stage;
    if (!st || !st.clientHeight) return;
    const ok = (px) => {
      st.style.setProperty('--cs', px + 'px');
      st.style.setProperty('--gap', Math.max(1, Math.round(px / 5)) + 'px');
      return st.scrollHeight <= st.clientHeight + 1 && st.scrollWidth <= st.clientWidth + 1;
    };
    let lo = CELL[0], hi = CELL[1];
    if (ok(hi)) return;
    while (lo < hi) {
      const mid = Math.ceil((lo + hi) / 2);
      if (ok(mid)) lo = mid; else hi = mid - 1;
    }
    ok(lo);
  }

  // changed is the page being told that the project changed: the runs are read again when the section is next shown, or now.
  changed() {
    if (this.active) this.reload();
    else this.rev = '';
  }

  async reload() {
    const seq = ++this.seq;
    const want = this.cb.revision ? this.cb.revision() : '';
    if (this.doc && this.rev === want) return;
    let doc;
    try { doc = await api.timelapse(); } catch (err) {
      if (seq !== this.seq) return;
      if (err instanceof api.Unauthorized || err instanceof api.Unreachable) return;
      this.error = err.message || String(err);
      this.render();
      return;
    }
    if (seq !== this.seq) return;
    this.error = '';
    this.doc = doc;
    this.rev = want;
    this.model = build(doc, this.cb.nodes ? this.cb.nodes() : []);
    const n = this.model.steps.length;
    if (this.wantRun) { const k = this.model.steps.findIndex((x) => x.id === this.wantRun); if (k >= 0) this.want = k + 1; this.wantRun = ''; }
    // a film that is open stays where it is when a run lands; one that was not opened shows the end, where the news is
    const keep = this.step >= 0 && this.step < n ? this.step : -1;
    this.step = this.want ? Math.min(this.want, n) : keep >= 0 ? keep : n;
    this.want = 0;
    this.render();
  }

  // ---- the page ----

  render() {
    this.stop();
    if (this.watch) { this.watch.disconnect(); this.watch = null; }
    clear(this.root);
    this.els = {};
    let body;
    if (this.error) body = h('p', { class: 'tl-empty' }, this.error);
    else if (!this.doc) body = busy('Reading the runs…');
    else if (!this.model.steps.length) body = h('p', { class: 'tl-empty' }, 'No run has written a resource yet. The film is made from the runs that the state records, and the first apply starts it.');
    else body = this.film();
    this.root.append(h('div', { class: 'tl-root', title: FOOTER }, body));
    if (this.model && this.model.steps.length && !this.error) {
      this.show(false);
      let pending = 0;
      this.watch = new ResizeObserver(() => { cancelAnimationFrame(pending); pending = requestAnimationFrame(() => this.fit()); });
      this.watch.observe(this.els.stage);
      this.fit();
    }
  }

  film() {
    const m = this.model;
    const e = this.els;
    e.readout = h('section', { class: 'tl-readout', 'aria-live': 'polite', 'aria-label': 'The run that is shown' });
    e.stage = h('section', { class: 'tl-stage', 'aria-label': `The estate: ${plural(m.cells.length, 'resource')} in ${plural(m.groups.length, 'group')}` });
    e.cells = new Array(m.cells.length);
    for (const g of m.groups) {
      const cols = clamp(g.cells.length, 2, 10); // a group of ten squares or fewer keeps them in one row, a larger one wraps at ten
      const grid = h('div', { class: 'tl-cells' });
      for (const c of g.cells) {
        const el = h('span', { class: 'sq tiny tl-c', 'data-tip': c.addr });
        el.addEventListener('click', () => this.pick(c.addr));
        e.cells[c.i] = el;
        grid.append(el);
      }
      e.stage.append(h('div', { class: 'tl-g', style: `--cols: ${Math.min(cols, g.cells.length)}` }, h('p', { class: 'tl-gn', title: g.ns || 'the root' }, g.ns || 'root', h('span', { class: 'tl-gc' }, String(g.cells.length))), grid));
    }
    e.legend = h('ul', { class: 'tl-key', 'aria-label': 'Key' },
      ORDER.map((a) => h('li', null, h('span', { class: 'sq ' + CLASS[a], 'aria-hidden': 'true' }), WORD[a])),
      h('li', null, h('span', { class: 'sq tl-on', 'aria-hidden': 'true' }), 'there'),
      h('li', null, h('span', { class: 'sq tl-gone', 'aria-hidden': 'true' }), 'was there'));
    e.rel = h('ul', { class: 'tl-key tl-rel', 'aria-label': 'Connections of the picked resource', hidden: true });
    e.back = h('button', { type: 'button', class: 'btn tl-btn', 'aria-label': 'Previous run', on: { click: () => { this.stop(); this.go(this.step - 1); } } }, icon('arrow-l'));
    e.play = h('button', { type: 'button', class: 'btn primary tl-btn tl-play', on: { click: () => this.toggle() } });
    e.next = h('button', { type: 'button', class: 'btn tl-btn', 'aria-label': 'Next run', on: { click: () => { this.stop(); this.go(this.step + 1); } } }, icon('arrow'));
    const act = activity(m);
    const top = Math.max(1, ...act);
    e.bars = act.map((n, i) => h('i', { class: 'tl-bar', style: `height: ${Math.round(3 + (BAR_MAX - 3) * Math.sqrt(n / top))}px`, 'aria-hidden': 'true', title: `Run ${i + 1} · ${stamp(m.steps[i].time)} · ${plural(n, 'resource')} written`, data: { i: String(i + 1) } }));
    e.ticks = m.steps.map(() => h('i', { class: 'tl-tick', 'aria-hidden': 'true' }));
    e.tickrow = h('div', { class: 'tl-ticks', 'aria-hidden': 'true' }, e.ticks);
    e.tickcap = h('p', { class: 'tl-tickcap', hidden: true });
    e.strip = h('div', { class: 'tl-strip', role: 'slider', tabIndex: 0, 'aria-label': 'Run', 'aria-valuemin': '0', 'aria-valuemax': String(m.steps.length) }, e.bars);
    e.strip.addEventListener('pointerdown', (ev) => this.scrub(ev));
    e.strip.addEventListener('keydown', (ev) => this.key(ev));
    const first = m.steps[0], last = m.steps[m.steps.length - 1];
    e.changes = h('section', { class: 'tl-aside', 'aria-labelledby': 'tl-h-ch' });
    const older = this.doc.older ? h('span', { title: `${plural(this.doc.older, 'older run')} are left out. What they made is shown as there from the start.` }, `+${fmt(this.doc.older)} older`) : null;
    return h('div', { class: 'tl-film' },
      e.readout,
      h('div', { class: 'tl-main' }, e.stage, e.changes),
      h('div', { class: 'tl-keyrow' }, e.legend, e.rel, h('p', { class: 'tl-hint' }, 'Pick a square to see it as the run left it.')),
      h('div', { class: 'tl-deck' },
        h('div', { class: 'tl-btns' }, e.back, e.play, e.next),
        h('div', { class: 'tl-track' }, e.strip, e.tickrow,
          h('div', { class: 'tl-axis' }, h('span', null, stamp(first.time)), e.tickcap, older, h('span', null, stamp(last.time))))));
  }

  // ---- the step ----

  go(i, say = true) {
    if (!this.model) return;
    const n = this.model.steps.length;
    const was = this.step;
    this.step = clamp(i, 0, n);
    this.show(say);
  }

  // show draws the frame of the step that is chosen: the places stay, the states change.
  show(route = true) {
    const m = this.model, e = this.els, i = this.step;
    if (!m || !e.stage) return;
    const f = m.frames[i];
    const step = i > 0 ? m.steps[i - 1] : null;
    for (const c of m.cells) {
      const mark = f.marks.get(c.i);
      const v = f.state[c.i];
      const cls = 'sq tiny tl-c' + (mark ? ' ' + CLASS[mark] + ' fresh' : v === HERE ? ' tl-on' : v === GONE ? ' tl-gone' : ' tl-off')
        + (c.addr === this.sel ? ' sel' : this.rel.deps.has(c.addr) ? ' rel-dep' : this.rel.used.has(c.addr) ? ' rel-use' : '');
      if (e.cells[c.i].className !== cls) e.cells[c.i].className = cls;
    }
    e.stage.setAttribute('data-step', String(i));
    // the readout
    const parts = ORDER.filter((a) => f.counts.by[a]).map((a) => h('span', { class: 'tl-ct' }, h('span', { class: 'sq ' + CLASS[a], 'aria-hidden': 'true' }), `${fmt(f.counts.by[a])} ${WORD[a]}`));
    clear(e.readout);
    const sig = step && step.signature ? signatureMark(step.signature, step.signer) : null;
    e.readout.append(
      h('div', { class: 'tl-r' },
        h('p', { class: 'tl-k' }, step ? `Run ${i} of ${m.steps.length}` : 'Before the first run'),
        step ? h('p', { class: 'tl-when' }, stamp(step.time)) : h('p', { class: 'tl-when dim' }, 'before any run')),
      h('div', { class: 'tl-r tl-what' },
        step ? h('p', { class: 'tl-line', title: step.command || '' }, h('span', { class: 'tl-kind' }, step.kind), step.status !== 'applied' && step.status !== 'done' ? h('span', { class: 'tl-st' }, step.status) : null, who(step) ? h('span', null, ' by ', h('b', null, who(step))) : null,
          step.git_revision ? h('span', { class: 'dim' }, ' · ' + shortRev(step.git_revision)) : null, sig ? h('span', { class: 'tl-sig' }, sig) : null) : h('p', { class: 'tl-line dim' }, 'The resources that no run made.'),
        step && (step.chapter || step.reason) ? h('p', { class: 'tl-reason', title: step.reason || '' }, step.chapter ? h('span', { class: 'b chap', 'data-tip': 'The chapter of the history that this run belongs to' }, step.chapter) : null, step.chapter && step.reason ? ' ' : null, step.reason ? linkify(step.reason, {}) : null) : null),
      h('div', { class: 'tl-r tl-cts' }, parts.length ? parts : h('span', { class: 'dim' }, step ? 'no change' : '')),
      h('div', { class: 'tl-r tl-num' }, h('p', { class: 'tl-k' }, 'Resources'), h('p', { class: 'tl-n' }, fmt(f.counts.here))));
    // the timeline
    e.bars.forEach((b, k) => { b.classList.toggle('past', k + 1 <= i); b.classList.toggle('cur', k + 1 === i); });
    e.strip.setAttribute('aria-valuenow', String(i));
    e.strip.setAttribute('aria-valuetext', step ? `Run ${i} of ${m.steps.length}, ${stamp(step.time)}, ${step.kind}` : 'Before the first run');
    e.back.disabled = i <= 0;
    e.next.disabled = i >= m.steps.length;
    this.drawTicks();
    this.drawRel();
    this.drawPlay();
    this.drawChanges();
    if (!this.playing && this.cb.onPick) this.cb.onPick();
    if (route && this.cb.onRoute) this.cb.onRoute();
  }

  // drawTicks marks, under the timeline, the runs that wrote the picked resource, in the colour of what each did to it.
  drawTicks() {
    const e = this.els, m = this.model;
    const mine = new Map(((this.sel && m.touches.get(this.sel)) || []).map((t) => [t.step, t.action]));
    e.ticks.forEach((t, k) => {
      const a = mine.get(k + 1);
      t.className = 'tl-tick' + (a ? ' on ' + CLASS[a] : '');
      if (a) t.title = `Run ${k + 1}: ${WORD[a]}`; else t.removeAttribute('title');
    });
    e.tickrow.classList.toggle('on', mine.size > 0);
    clear(e.tickcap);
    e.tickcap.hidden = mine.size === 0;
    if (!mine.size) return;
    const seen = new Set(mine.values());
    const key = ORDER.filter((a) => seen.has(a)).map((a) => `${TICK_COLOUR[a]} ${WORD[a]}`).join(', ');
    e.tickcap.append('Marks under the bars: the runs that wrote ', h('code', null, this.sel), `. ${key[0].toUpperCase()}${key.slice(1)}.`);
  }

  // drawRel says what the outlines mean when a resource is picked: what it depends on and what depends on it, as the state records them now.
  drawRel() {
    const e = this.els, m = this.model;
    const deps = [...this.rel.deps].filter((a) => m.byAddr.has(a)).length, used = [...this.rel.used].filter((a) => m.byAddr.has(a)).length;
    clear(e.rel);
    e.rel.hidden = !this.sel;
    if (!this.sel) return;
    e.rel.append(...[
      h('li', null, h('span', { class: 'sq tl-c sel', 'aria-hidden': 'true' }), 'picked'),
      deps ? h('li', null, h('span', { class: 'sq tl-c rel-dep', 'aria-hidden': 'true' }), `it depends on ${deps}`) : null,
      used ? h('li', null, h('span', { class: 'sq tl-c rel-use', 'aria-hidden': 'true' }), `${used} depend${used === 1 ? 's' : ''} on it`) : null,
      !deps && !used ? h('li', { class: 'dim' }, 'The state records no connection for it.') : null].filter(Boolean));
    e.rel.title = 'Connections are as the state records them now, not as they were in an earlier run.';
  }

  drawPlay() {
    const e = this.els;
    const end = this.step >= this.model.steps.length;
    clear(e.play);
    e.play.append(icon(this.playing ? 'pause' : end ? 'replay' : 'play'), h('span', null, this.playing ? 'Pause' : end ? 'Replay' : 'Play'));
    e.play.setAttribute('aria-pressed', this.playing ? 'true' : 'false');
  }

  // drawChanges lists what the run did, so that a change is a name and not only a lit square.
  drawChanges() {
    const m = this.model, e = this.els;
    clear(e.changes);
    if (this.step === 0) { e.changes.append(h('h3', { class: 'tl-aside-h', id: 'tl-h-ch' }, 'Before the first run'), h('p', { class: 'tl-none' }, 'Step to a run to see what it did.')); return; }
    const step = m.steps[this.step - 1];
    const list = step.changes.slice().sort((a, b) => ORDER.indexOf(a.action) - ORDER.indexOf(b.action));
    e.changes.append(...[h('h3', { class: 'tl-aside-h', id: 'tl-h-ch' }, `What run ${this.step} did`, h('span', null, fmt(list.length + (step.more || 0)))),
      list.length ? h('ul', { class: 'tl-list' }, list.map((c) => h('li', null,
        h('span', { class: 'sq ' + CLASS[c.action], 'aria-hidden': 'true' }),
        h('button', { type: 'button', class: 'tl-addr' + (c.addr === this.sel ? ' sel' : ''), title: `${WORD[c.action]}: pick it to see it as this run left it`, 'aria-label': `${WORD[c.action]} ${c.addr}`, on: { click: () => this.pick(c.addr) } }, c.addr)))) : h('p', { class: 'tl-none' }, 'It wrote no resource.'),
      step.more ? h('p', { class: 'tl-memo' }, `${plural(step.more, 'more change')} of this run are not listed.`) : null].filter(Boolean));
    const cur = e.changes.querySelector('.tl-addr.sel');
    if (cur) cur.scrollIntoView({ block: 'nearest' });
  }

  // ---- playing ----

  toggle() {
    if (this.playing) { this.stop(); return; }
    if (this.step >= this.model.steps.length) this.go(0);
    this.playing = true;
    const ms = clamp(14000 / this.model.steps.length, PLAY_MS[0], PLAY_MS[1]);
    this.timer = setInterval(() => {
      if (this.step >= this.model.steps.length) { this.stop(); return; }
      this.go(this.step + 1);
      if (this.step >= this.model.steps.length) this.stop();
    }, motionOn() ? ms : Math.max(ms, 600));
    this.drawPlay();
  }

  stop() {
    clearInterval(this.timer);
    this.timer = 0;
    if (this.playing) { this.playing = false; if (this.els.play && this.model) { this.drawPlay(); if (this.sel && this.cb.onPick) this.cb.onPick(); } }
  }

  scrub(ev) {
    ev.preventDefault();
    this.stop();
    const strip = this.els.strip;
    const at = (x) => {
      const r = strip.getBoundingClientRect();
      return clamp(Math.round(((x - r.left) / Math.max(1, r.width)) * this.model.steps.length + 0.5), 1, this.model.steps.length);
    };
    strip.focus({ preventScroll: true });
    this.go(at(ev.clientX));
    const move = (e) => this.go(at(e.clientX));
    const up = () => { removeEventListener('pointermove', move); removeEventListener('pointerup', up); };
    addEventListener('pointermove', move);
    addEventListener('pointerup', up);
  }

  key(ev) {
    const n = this.model.steps.length;
    const to = { ArrowLeft: this.step - 1, ArrowDown: this.step - 1, ArrowRight: this.step + 1, ArrowUp: this.step + 1, PageDown: this.step - 10, PageUp: this.step + 10, Home: 0, End: n }[ev.key];
    if (ev.key === ' ' || ev.key === 'Enter') { ev.preventDefault(); this.toggle(); return; }
    if (to === undefined || ev.altKey || ev.ctrlKey || ev.metaKey) return;
    ev.preventDefault();
    this.stop();
    this.go(to);
  }
}
