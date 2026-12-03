// pravo serve: the page. It holds the view state, keeps it in the URL fragment, and connects the model, the
// graph, the filter pills, the list, the inspector and the palette. It only reads: every request is a GET.

import * as api from './api.js';
import { buildModel, buildItems, firstView, touchedNamespaces, reveal, diffModels, CLUSTER_CAP, isChange, chain, isOut, isEnv, isSecret, tabsOf } from './model.js';
import { layout, FIT } from './layout.js';
import { GraphView, Minimap } from './graph.js';
import { Pills } from './pills.js';
import { ListView } from './list.js';
import { Inspector } from './inspector.js';
import { TourStrip, tourView } from './tour.js';
import { stripNotes } from './notes.js';
import { Plans, planStrip, avatar, statusLabel } from './plans.js';
import { AccessView } from './access.js';
import { DiscoveryView } from './discovery.js';
import { TracesView } from './traces.js';
import { PoliciesView } from './policies.js';
import { SecretsView } from './secrets.js';
import { EnvironmentsView, menuLine } from './environments.js';
import { TimeLapseView } from './timelapse.js';
import { TemplatesView } from './templates.js';
import { ChatView } from './chat.js';
import { Board } from './board.js';
import { Palette, Sheet } from './palette.js';
import { compileQuery, QueryMenu, quoted, addTerm, removeTerm, removeValues, fieldHits, fieldSpecs, fieldMatcher, LEGACY_FILTERS } from './query.js';
import { parseFragment, listOf, writeFragment } from './route.js';
import { h, s as svgEl, clear, store, baseName, relTime, clock, plural, schedule, actionOf, icon, copyText, motionOn } from './util.js';
import { initTips, busy } from './ui.js';

const $ = (id) => document.getElementById(id);
const TABKEYS = ['state', 'source', 'schema', 'history', 'change'];
const STICKY_TABS = new Set(['source', 'schema', 'history']);
const root = document.documentElement;

const S = {
  // graph is what the page draws; raw is what the server sent, and the stored plan that is laid over it (plan, with
  // its overlay when the server did not lay it itself) makes the difference
  graph: null, raw: null, plans: [], plan: null, overlay: null, model: null, vis: null, lay: null, access: null, discovery: null, policies: null, secrets: null, templates: null, environments: null,
  view: 'graph', sel: null, tab: null, q: '', dq: '', plq: '',
  collapsed: new Set(), auto: new Set(), clusters: new Map(), trail: [],
  theme: null, motion: true, reach: false, zoom: 'fit',
  // finds is how many searches the history holds the picture before; foundAt is what the last one landed on
  finds: 0, foundAt: null,
  runs: [], // the runs that pravo recorded, read when the palette opens
  live: 'connecting', focus: null, palette: false, help: false, proj: false,
};
let gv, minimap, pills, list, insp, palette, sheet, conn, backBtn, plansList, accessView, discoveryView, tracesView, policiesView, secretsView, templatesView, environmentsView, lapseView, chatView, board;
// PAGES are the views that are sections of their own: the keys and the finder of the resources are not theirs.
const PAGES = new Set(['access', 'plans', 'discovery', 'traces', 'policies', 'secrets', 'templates', 'environments', 'timelapse']);
let booted = false;

// ---------------------------------------------------------------------------------------------------------
// announcements and toasts

// copiedWhat names what a copy button copied, from its label ("Copy the reader key of ada" gives "Copied the reader key of ada").
function copiedWhat(btn) {
  const label = btn.getAttribute('aria-label') || '';
  return label.startsWith('Copy ') ? 'Copied ' + label.slice(5) : 'Copied';
}

function announce(text) {
  const el = $('live');
  el.textContent = '';
  setTimeout(() => { el.textContent = text; }, 30);
}

// toast shows a message that slides in and goes by itself; detail is a second, quieter line.
function toast(text, kind = 'info', ttl = 4200, detail = '') {
  const ico = kind === 'error' ? 'bang' : kind === 'warn' ? 'bang' : 'check';
  const t = h('div', { class: 'toast ' + kind, style: `--ttl:${ttl}ms` },
    h('span', { class: 'tico' }, icon(ico)),
    h('div', { class: 'tbody' }, h('div', { class: 'tt' }, text), detail ? h('div', { class: 'td' }, detail) : null),
    h('i', { class: 'tbar' }));
  const box = $('toasts');
  box.append(t);
  while (box.children.length > 4) box.firstElementChild.remove();
  requestAnimationFrame(() => requestAnimationFrame(() => t.classList.add('in')));
  const gone = () => { t.classList.remove('in'); t.classList.add('out'); setTimeout(() => t.remove(), motionOn() ? 260 : 0); };
  let timer = setTimeout(gone, ttl);
  t.addEventListener('click', () => { clearTimeout(timer); gone(); });
  t.addEventListener('pointerenter', () => { clearTimeout(timer); const bar = t.querySelector('.tbar'); if (bar) bar.style.animationPlayState = 'paused'; });
  t.addEventListener('pointerleave', () => { const bar = t.querySelector('.tbar'); if (bar) bar.style.animationPlayState = ''; timer = setTimeout(gone, 1600); });
  announce(detail ? `${text}. ${detail}` : text);
}

// ---------------------------------------------------------------------------------------------------------
// theme and motion

function systemDark() { return matchMedia('(prefers-color-scheme: dark)').matches; }
function effectiveTheme() { return root.getAttribute('data-theme') || (systemDark() ? 'dark' : 'light'); }

function applyTheme(t, persist) {
  S.theme = t;
  if (t) root.setAttribute('data-theme', t); else root.removeAttribute('data-theme');
  if (persist && t) store.set('pravo.theme', t);
  const dark = effectiveTheme() === 'dark';
  const b = $('theme-btn');
  b.querySelector('.i').className = 'i ' + (dark ? 'i-sun' : 'i-moon');
  b.setAttribute('aria-label', dark ? 'Switch to the light theme' : 'Switch to the dark theme');
  if (minimap) { minimap.refreshColors(); minimap.draw(); }
}

// The other theme spreads from the button (or from the middle of the window, for the key), as a circle that the browser
// draws between the two pictures. Where the browser cannot, or motion is off, the theme just changes.
function toggleTheme(ev) {
  const swap = () => {
    applyTheme(effectiveTheme() === 'dark' ? 'light' : 'dark', true);
    syncFragment();
    announce(effectiveTheme() === 'dark' ? 'Dark theme' : 'Light theme');
  };
  if (!document.startViewTransition || !motionOn()) { swap(); return; }
  const box = ev && ev.currentTarget && ev.currentTarget.getBoundingClientRect ? ev.currentTarget.getBoundingClientRect() : null;
  const x = box ? box.left + box.width / 2 : innerWidth / 2, y = box ? box.top + box.height / 2 : innerHeight / 2;
  root.style.setProperty('--vt-x', x + 'px');
  root.style.setProperty('--vt-y', y + 'px');
  root.style.setProperty('--vt-r', Math.ceil(Math.hypot(Math.max(x, innerWidth - x), Math.max(y, innerHeight - y))) + 'px');
  root.setAttribute('data-vt', '');
  const done = () => root.removeAttribute('data-vt');
  document.startViewTransition(swap).finished.then(done, done);
}

// beat makes the live dots beat for a few cycles: when the page opens and when something changes. At rest
// nothing on the page animates (see data-beat in app.css).
let beatT = 0;
function beat() {
  root.removeAttribute('data-beat');
  void root.offsetWidth;
  root.setAttribute('data-beat', '');
  clearTimeout(beatT);
  beatT = setTimeout(() => root.removeAttribute('data-beat'), 8600);
}

function applyMotion(on) {
  S.motion = on;
  if (on) root.removeAttribute('data-motion'); else root.setAttribute('data-motion', 'off');
  if (gv) gv.motion = on;
}

// ---------------------------------------------------------------------------------------------------------
// the fragment

// onPhone says whether the page has the width of a phone, the width at which the bar is one row and the graph is too small to read whole
const onPhone = () => { try { return window.matchMedia('(max-width: 40em)').matches; } catch { return false; } };

function readFragment() {
  const p = parseFragment(location.hash);
  return {
    sel: p.sel || null,
    tab: TABKEYS.includes(p.tab) ? p.tab : null,
    // a stored plan by id, 'none' for no plan at all, '' for the plan the server laid over the graph (if any)
    plan: p.plan === 'none' || /^plan-[0-9a-f]{6,64}$/.test(p.plan || '') ? p.plan : '',
    // the old filter= is the chip of that name: its term goes in the text
    // the filter box of the Discovery section has its own text
    dq: p.dq || '',
    // the finder of the Plans section has its own text
    plq: p.plq || '',
    q: Object.hasOwn(LEGACY_FILTERS, p.filter) ? addTerm(p.q || '', LEGACY_FILTERS[p.filter].col, LEGACY_FILTERS[p.filter].value, false) : p.q || '',
    // an address from before the view was renamed says table, or tree
    // a phone opens the list: the graph of a real estate cannot be read at the width of a hand (it stays a tap away, and then the address says so)
    view: !p.view && onPhone() ? 'list' : p.view === 'list' || p.view === 'table' || p.view === 'tree' ? 'list' : p.view === 'access' || p.view === 'state' ? 'access' : p.view === 'plans' ? 'plans' : p.view === 'discovery' ? 'discovery' : p.view === 'policies' ? 'policies' : p.view === 'secrets' ? 'secrets' : p.view === 'templates' ? 'templates' : p.view === 'traces' ? 'traces' : p.view === 'environments' ? 'environments' : p.view === 'timelapse' ? 'timelapse' : 'graph',
    trace: /^[0-9a-f]{32}-[0-9a-f]{16}$/.test(p.trace || '') ? p.trace : '',
    ls: /^\d{1,5}$/.test(p.ls || '') ? p.ls : '',
    lr: (p.lr || '').length <= 2048 ? p.lr || '' : '',
    lt: p.lt === 'history' ? 'history' : '',
    span: /^[0-9a-f]{16}$/.test(p.span || '') ? p.span : '',
    pol: (p.pol || '').slice(0, 512),
    tpl: (p.tpl || '').slice(0, 64),
    tn: p.tn === '1' ? '1' : '',
    ps: p.ps === '1' ? '1' : '',
    tv: p.tv === 'table' ? 'table' : '',
    tz: p.tz || '',
    tq: p.tq || '',
    theme: p.theme === 'light' || p.theme === 'dark' ? p.theme : null,
    motion: p.motion !== 'off',
    collapse: listOf(p, 'collapse'),
    expand: listOf(p, 'expand'),
    zoom: p.zoom || 'fit',
    palette: p.palette === '1',
    pq: p.pq || '',
    help: p.help === '1',
    // draw=1 opens the drawing board, which the page holds: the link carries no drawing
    draw: p.draw === '1',
  };
}

// currentHash is the fragment that says what the page shows now
function currentHash() {
  // a namespace inside a closed one says nothing that anyone can see, and a link cannot say it (expand= opens
  // what is above): only the namespaces that show are written
  const nss = S.model.namespaces;
  const hidden = (p) => { const m = nss.get(p); for (let u = m && m.up; u && !u.isRoot; u = u.up) if (S.collapsed.has(u.path)) return true; return false; };
  let collapse = [...S.collapsed].filter((x) => !S.auto.has(x) && !hidden(x)).sort();
  let expand = [...S.auto].filter((x) => !S.collapsed.has(x) && !hidden(x)).sort();
  // every namespace closed, or every namespace open, has a short name
  if (collapse.length && S.collapsed.size === S.model.namespaces.size - 1) collapse = ['all'];
  if (expand.length && S.collapsed.size === 0) expand = ['all'];
  expand = expand.concat([...S.clusters.keys()].sort());
  return writeFragment({
    sel: S.sel, tab: S.sel && S.model.nodes.has(S.sel) ? S.tab : null, collapse, expand, plan: planFragment(), q: S.q, dq: S.dq, plq: S.plq,
    view: S.view, graphChosen: onPhone(), ...(S.view === 'traces' && tracesView ? tracesView.route() : {}), ...(S.view === 'timelapse' && lapseView ? lapseView.route() : {}), ...(S.view === 'policies' && policiesView ? policiesView.route() : {}), ...(S.view === 'templates' && templatesView ? templatesView.route() : {}), theme: S.theme && (store.get('pravo.theme') === S.theme || new URLSearchParams(location.hash.replace(/^#\/?\??/, '')).has('theme')) ? S.theme : null,
    motion: S.motion ? '' : 'off', zoom: S.zoom, draw: !!(board && board.on),
  });
}

// writeHash puts the fragment in the address of the entry of the history that is shown, and keeps what the entry holds
function writeHash(hash) {
  if (hash !== location.hash && hash !== '#/?') {
    try { history.replaceState(history.state, '', location.pathname + location.search + hash); } catch { /* a sandboxed frame */ }
  } else if (hash === '#/?' && location.hash) {
    try { history.replaceState(history.state, '', location.pathname + location.search); } catch { /* a sandboxed frame */ }
  }
}

function syncFragment() {
  schedule('fragment', () => {
    if (!S.model) return;
    writeHash(currentHash());
  });
}

// pushReturn keeps the picture that a search is about to leave as an entry of the history: the entry that is left
// holds the camera, and the search goes on in a new one. The browser's Back, the Back control and Escape all return to it.
function pushReturn() {
  if (!S.model) return;
  S.trail = [];
  try {
    writeHash(currentHash());
    // the camera is kept as the point of the picture at the middle of the canvas, and a scale: the canvas is not as wide
    // when the inspector is open, and the page keeps that middle where it is when the canvas changes
    const { x, y, k } = gv.view;
    const cam = gv && S.view === 'graph' ? { cx: (gv.size.w / 2 - x) / k, cy: (gv.size.h / 2 - y) / k, k, moved: gv.userMoved } : null;
    history.replaceState(Object.assign({}, history.state, { d: S.finds, cam }), '', location.href);
    history.pushState({ d: S.finds + 1 }, '', location.href);
    S.finds++;
  } catch { /* a sandboxed frame keeps no history: the search has no way back */ }
  updateBack();
}

// findBack returns to the picture that the last search left
function findBack() {
  if (S.finds > 0) history.back();
}

// ---------------------------------------------------------------------------------------------------------
// the model and the scene

// linkHides says whether a link closes a namespace that the selection sits in: collapse= names it or one above
// it (or says all). A selection that no collapse= names is shown, however the first view was made.
function linkHides(frag, ns) {
  if (frag.collapse.includes('all')) return true;
  return chain(ns).some((m) => frag.collapse.includes(m.path));
}

// autoCollapsed is the first view for a model: which namespaces are closed before anyone has touched anything. It
// depends on the canvas and on what the plan, the drift and the state say, and on nothing the person chooses
// (the selection, a filter, a search): the fragment states the open and closed namespaces relative to it, so a
// reload, which works it out again, must reach the same answer.
function autoCollapsed(model) {
  // an output is a light item: it does not decide which namespaces open first
  const touched = touchedNamespaces(model, (n) => !isOut(n) && (isChange(n.action) || n.drifted || n.gone || n.presence === 'state' || n.presence === 'spec'));
  // the canvas as it was when the page opened, before the inspector took room from it on a narrow screen
  const sz = S.autoSize || (gv ? gv.size : { w: 0, h: 0 });
  const fv = firstView(model, new Map(), { width: sz.w, height: sz.h, touched });
  S.firstView = fv;
  return fv.collapsed;
}

// revealSel opens what hides the selection of a link: the namespaces above a resource, and above a namespace. A
// collapse= that names a namespace above it wins.
function revealSel(frag, sel) {
  if (!sel) return;
  const m = S.model;
  if (m.nodes.has(sel)) { if (!linkHides(frag, m.nodes.get(sel).ns)) reveal(m, sel, S.collapsed, S.clusters); } else if (m.namespaces.has(sel)) {
    const up = m.namespaces.get(sel).up;
    if (up && !up.isRoot && !linkHides(frag, up)) for (const c of chain(up)) S.collapsed.delete(c.path);
  }
}

// ---------------------------------------------------------------------------------------------------------
// the stored plans
//
// The state holds plans that people stored for each other to look at (pravo plan --store). One of them can be
// laid over the graph: its actions replace the actions on the nodes, and the details of a node answer for it.
// The server lays one itself when it was started with --plan ID; the page can take that one off, or lay another.

// ownPlan is the id of the stored plan that the server laid over the graph itself.
const ownPlan = (raw) => (raw && raw.plan && raw.plan.id) || null;

// shown is the graph the page draws: what the server sent, with the selected stored plan laid over it, and the drawing of
// the board when it is on.
function shown(raw) {
  const g = overlaid(raw);
  return board ? board.decorate(g) : g;
}

function overlaid(raw) {
  const own = ownPlan(raw);
  const o = S.overlay;
  if (S.plan && S.plan !== own && o && o.plan.id === S.plan) {
    const act = new Map(o.nodes.map((n) => [n.addr, n.action]));
    return Object.assign({}, raw, {
      plan: o.plan,
      // what the server says of its own plan is not said of this one; the stale plan has its own banner
      warnings: withoutPlanWarnings(raw.warnings).concat((o.warnings || []).filter((w) => !/^The plan is stale/.test(w))),
      nodes: raw.nodes.map((n) => { const c = Object.assign({}, n); if (act.has(n.addr)) c.action = act.get(n.addr); else delete c.action; return c; }),
    });
  }
  if (!S.plan && own) {
    return Object.assign({}, raw, { plan: undefined, warnings: withoutPlanWarnings(raw.warnings), nodes: raw.nodes.map((n) => { const c = Object.assign({}, n); delete c.action; return c; }) });
  }
  return raw;
}

// The sentences that the server adds to the warnings of the graph for the plan that it laid over it.
const PLAN_WARNING = /^(The plan is stale and can no longer be applied|The values of the plan are not shown|The stored plan could not be read|The plan file could not be read)/;
function withoutPlanWarnings(list) { return (list || []).filter((w) => !PLAN_WARNING.test(w)); }

// planParam says which plan the details of a node are about: a stored plan by id, 'none' when the plan of the
// server was taken off, nothing for the plan the graph has.
function planParam() {
  return S.plan || (ownPlan(S.raw) ? 'none' : null);
}

// planFragment is plan= in the fragment: a plan other than the one the page opens with, or none where it opens with one.
function planFragment() {
  const own = ownPlan(S.raw);
  if (S.plan) return S.plan === own ? null : S.plan;
  return own ? 'none' : null;
}

// wantedPlan is the stored plan a fragment asks for, null for none, and the default where it says nothing.
function wantedPlan(f) {
  if (f.plan === 'none') return null;
  if (f.plan && S.plans.some((p) => p.id === f.plan)) return f.plan;
  return f.plan ? S.plan : ownPlan(S.raw);
}

// fetchAll reads the graph and the stored plans of one revision and, when the plan to show is a stored plan that
// the server did not lay itself, its overlay. want is a plan id, 'none', or undefined for the page's own choice.
async function fetchAll(want) {
  let raw, list, access, discovery, policies, secrets, templates, environments;
  // the Access and Discovery views do not stop the page: a document that cannot be read leaves the view saying so
  const soft = (err) => {
    if (err instanceof api.Unauthorized || err instanceof api.Unreachable) throw err;
    return null;
  };
  for (let i = 0; ; i++) {
    [raw, list, access, discovery, policies, secrets, templates, environments] = await Promise.all([api.graph(), api.plans(), api.access().catch(soft), api.discovery().catch(soft), api.policies().catch(soft), api.secrets().catch(soft), api.templates().catch(soft), api.environments().catch(soft)]);
    const same = (x) => !x || !x.revision || x.revision === raw.revision;
    if ((same(list) && same(access) && same(discovery) && same(policies) && same(secrets) && same(environments)) || i >= 2) break; // the project changed between the requests
  }
  const plans = list.plans || [];
  const own = ownPlan(raw);
  let plan = want === undefined ? own : want === 'none' ? null : want;
  let gone = null; // a plan that was asked for and is not stored: the page falls back to the plan the server laid, if any
  if (plan && !plans.some((p) => p.id === plan)) { gone = plan; plan = own; }
  // The overlay of a plan carries what the author wrote with it and, for a plan other than the server's, its actions. A
  // plan whose overlay cannot be read does not stop the page: it falls back to the plan of the server, and the page says so.
  let failed = null;
  const read = async (id) => {
    try { return await api.plan(id); } catch (err) {
      if (err instanceof api.Unauthorized || err instanceof api.Unreachable) throw err;
      if (err.status === 404) gone = gone || id; else failed = { id, message: err.message };
      return null;
    }
  };
  let overlay = plan ? await read(plan) : null;
  if (plan && !overlay && plan !== own) {
    plan = own;
    overlay = plan ? await read(plan) : null;
  }
  return { raw, plans, access, discovery, policies, secrets, templates, environments, plan, overlay, gone, failed };
}

// the overlay of the plan that is laid over the graph, which has what the author wrote with it
function planText() { return S.overlay && S.plan && S.overlay.plan.id === S.plan ? S.overlay : null; }

// diffPlans says what changed in the list: plans that came, went, or stand elsewhere now
function diffPlans(before, after) {
  const was = new Map(before.map((p) => [p.id, p]));
  const now = new Map(after.map((p) => [p.id, p]));
  const added = after.filter((p) => !was.has(p.id)).map((p) => p.id);
  const removed = before.filter((p) => !now.has(p.id)).map((p) => p.id);
  const moved = after.filter((p) => was.has(p.id) && (was.get(p.id).status !== p.status || was.get(p.id).applied !== p.applied)).map((p) => `${p.id} ${statusLabel(p.status)}`);
  return { added, removed, moved };
}

// The notes of the plans, for the titles of the rows. A note is text that a person wrote, and the server masks it with
// the secrets of its own plan, so it comes with the overlay of the plan, which is asked for a few at a time and kept:
// a plan does not change.
const reasons = new Map();
const texts = new Map(); // what the author wrote with each plan, and the command that made it, by id
let reasonsAsked = false;
async function loadReasons() {
  if (reasonsAsked) return;
  const want = S.plans.filter((p) => !reasons.has(p.id)).slice(0, 40).map((p) => p.id);
  if (!want.length) return;
  reasonsAsked = true;
  for (const id of want) reasons.set(id, '');
  let drawn = false;
  const draw = () => { if (drawn) return; drawn = true; requestAnimationFrame(() => { drawn = false; renderPlans(); }); };
  const worker = async () => {
    while (want.length) {
      const id = want.shift();
      try { const o = await api.plan(id); if (o) texts.set(id, o); if (o && o.reason) { reasons.set(id, String(o.reason).replace(/\s+/g, ' ').trim()); draw(); } } catch (err) { /* the title stays the id */ }
    }
  };
  await Promise.all([worker(), worker(), worker()]);
  reasonsAsked = false;
  if (S.plans.some((p) => !reasons.has(p.id))) loadReasons();
}

function renderPlans() {
  const text = planText();
  if (text) texts.set(text.plan.id, text);
  if (text && text.reason) reasons.set(text.plan.id, String(text.reason).replace(/\s+/g, ' ').trim());
  plansList.render({ plans: S.plans, sel: S.plan, texts, reasons, model: S.model });
  renderPlanLede();
  loadReasons();
  const p = S.plan && S.plans.find((x) => x.id === S.plan);
  // a plan that was loaded from a file is laid over the graph for good: the strip names it and has no cross
  const gp = !p && S.graph && S.graph.plan && !S.graph.plan.id ? S.graph.plan : null;
  planStrip($('planstrip'), p || (gp && { id: baseName(gp.file), status: gp.stale ? 'stale' : '', author: gp.actor || '', created: gp.created, summary: gp.summary, planned: gp.planned }), {
    reason: p && reasons.get(p.id),
    replace: S.model ? S.model.list.filter((n) => n.action === 'replace').length : 0,
    onList: p ? () => openPlan(p.id) : null,
    signatures: p && S.graph && S.graph.plan && S.graph.plan.id === p.id ? S.graph.plan.signatures : null,
    approvals: p && S.graph && S.graph.plan && S.graph.plan.id === p.id ? S.graph.plan.approvals : null,
    // the warnings of the nodes that the plan changes: of a stored plan that is laid over the graph, and of a plan from a file
    notes: stripNotes(p, gp, S.graph && S.graph.plan),
    onClear: p ? () => selectPlan(null) : null,
  });
}

// renderPlanLede is the line at the head of the Plans page: how many of the stored plans can still be applied, or that there is none.
function renderPlanLede() {
  const lede = $('pl-lede');
  const open = S.plans.filter((p) => p.open).length;
  // a plan that the server was started with is laid over the graph and is not in the state: the page says so, so that the strip and this page do not seem to disagree
  const gp = S.graph && S.graph.plan && !S.graph.plan.id ? S.graph.plan : null;
  const fromFile = gp ? ` Showing ${baseName(gp.file)} from a file; it is not stored in the state.` : '';
  lede.textContent = (!S.plans.length ? 'The state holds no stored plan. Make one with pravo plan --store.'
    : open ? `${plural(open, 'stored plan')} can still be applied, of ${S.plans.length} in the state.`
      : `No stored plan can be applied. The state holds ${plural(S.plans.length, 'plan')}, applied or expired.`) + fromFile;
  $('pl-head').classList.toggle('none', !open);
}

// selectPlan lays a stored plan over the graph, or, with null, takes it off. The first view is made again for
// it: the namespaces the plan touches open first.
// planSeq counts the choices that were begun; planMark also counts the ones that were made, so that a read of the
// project that began before a choice does not put the old plan back.
let planSeq = 0;
let planMark = 0;
async function selectPlan(id) {
  id = id || null;
  if (!S.model) return;
  const seq = ++planSeq;
  planMark++;
  if (id === S.plan) { renderPlans(); return; }
  let overlay = null;
  if (id) {
    if (!S.plans.some((p) => p.id === id)) { toast(`${id} is not stored any more`, 'warn', 6000); return; }
    // the overlay has what the author wrote with the plan and, for a plan other than the server's, its actions
    try { overlay = await api.plan(id); } catch (err) {
      if (err instanceof api.Unauthorized || err instanceof api.Unreachable) return;
      if (id !== ownPlan(S.raw)) {
        toast(`Could not read ${id}: ${err.message}`, 'error', 6000);
        if (err.status === 404) onChange(null);
        return;
      }
    }
    if (seq !== planSeq) return; // another plan was picked while this one was read
  }
  planMark++;
  S.plan = id;
  S.overlay = overlay;
  applyPlan();
  const p = id && S.plans.find((x) => x.id === id);
  announce(p ? `${id} by ${p.author} is laid over the graph, ${statusLabel(p.status)}.` : 'No plan is laid over the graph.');
}

// applyPlan draws the graph again for the plan that is selected.
function applyPlan() {
  const g = shown(S.raw);
  S.graph = g;
  S.model = buildModel(g, S.plans);
  S.model.planParam = planParam();
  S.model.planText = planText();
  S.trail = [];
  updateBack();
  S.auto = autoCollapsed(S.model);
  S.collapsed = new Set(S.auto);
  S.clusters = new Map();
  if (S.sel && !(S.model.nodes.has(S.sel) || S.model.namespaces.has(S.sel))) { S.sel = null; S.reach = false; S.tab = null; }
  // the filter is of the plan, and there is none
  if (!S.model.hasPlan && /plan:/i.test(S.q)) { S.q = removeValues(S.q, 'plan', ['any']); $('filter-q').value = S.q; }
  revealSel({ collapse: [], expand: [] }, S.sel);
  insp.invalidate();
  palette.setModel(S.model);
  relayout({ animate: true });
  renderSide();
  renderBanners();
  renderLegend();
  renderPlans();
  renderStatus();
  if (S.view === 'list') renderList();
  showInspector();
  if (S.sel) list.setSelected(S.sel, false);
  gv.fit(true);
  syncFragment();
}

// setModel makes the model of the graph that the page opens with, and the namespaces that its link asks to open or close.
function setModel(g, frag) {
  fieldGen++; fieldHits.clear(); fieldWait.clear();
  ensureFields();
  S.graph = g;
  S.model = buildModel(g, S.plans);
  S.model.planParam = planParam();
  S.model.planText = planText();
  S.clusters = new Map();
  S.trail = [];
  const nss = S.model.namespaces;
  S.auto = autoCollapsed(S.model);
  S.collapsed = new Set(S.auto);
  for (const x of frag.collapse) {
    if (x === 'all') { for (const m of nss.values()) if (!m.isRoot) S.collapsed.add(m.path); } else if (nss.has(x)) S.collapsed.add(x);
  }
  for (const x of frag.expand) {
    if (x === 'all') S.collapsed.clear();
    else if (x.startsWith('c:')) S.clusters.set(x, CLUSTER_CAP);
    else if (nss.has(x)) for (const m of chain(nss.get(x))) S.collapsed.delete(m.path);
  }
}

// redrawBoard shows the graph again after the drawing changed: the model is made again from what the server sent, and
// the namespaces and clusters that are open stay open.
function redrawBoard(o = {}) {
  if (!S.raw || !S.model) return;
  S.graph = shown(S.raw);
  S.model = buildModel(S.graph, S.plans);
  S.model.planParam = planParam();
  S.model.planText = planText();
  if (S.sel && !(S.model.nodes.has(S.sel) || S.model.namespaces.has(S.sel))) { S.sel = null; S.reach = false; S.tab = null; list.setSelected(null); showInspector(); }
  palette.setModel(S.model);
  $('empty').hidden = S.model.list.length > 0 || (board && board.on);
  if (S.view === 'list') renderList();
  relayout({ animate: true });
  renderStatus();
  if (o.fit) gv.fit(true);
}

// toggleBoard shows the drawing board in the graph of the inventory, or hides it; what is drawn stays in the page.
function toggleBoard(on, o) {
  if (!board || !board.cfg) return;
  const want = on === undefined ? !board.on : on;
  if (want && S.view !== 'graph') setView('graph');
  // the strip of the board covers the bottom of the canvas: the picture is framed above it
  FIT.padBottom = want ? 150 + boardPad : 60;
  board.toggle(want, o);
  $('btn-draw').setAttribute('aria-pressed', board.on ? 'true' : 'false');
  $('app').dataset.board = board.on ? '1' : '';
  // the inspector of a selected resource offers to change it while the board is on
  if (S.sel && S.model && S.model.nodes.has(S.sel)) showInspector();
  if (chatView) chatView.boardToggled();
  syncFragment();
}

// drawFound opens the board on the graph and draws an object that a discovery found, to adopt it
async function drawFound(a, it) {
  if (!board || !board.cfg) return;
  toggleBoard(true);
  await board.addFound(a, it);
}

// boardPad is the height of what the board shows above its strip (the code drawer), which the fit leaves free
let boardPad = 0;
function padBoard(px) {
  boardPad = px;
  if (!board || !board.on) return;
  FIT.padBottom = 150 + px;
  gv.fit(true);
}

const maxRank = () => { let m = 0; if (S.lay) for (const p of S.lay.pos.values()) m = Math.max(m, p.rank || 0); return m; };

// relayout computes the items and the layout, and shows them.
function relayout(o = {}) {
  const t0 = performance.now();
  const vis = buildItems(S.model, S.collapsed, S.clusters);
  const sh = gv.shape;
  // a namespace that opens or closes keeps the lanes that it does not touch where they were (o.stable)
  const lay = layout({ root: vis.root, items: vis.items, edges: vis.edges, aspect: sh.fit.w > 0 ? sh.fit.w / sh.fit.h : 1.4, fit: sh.fit.w > 0 ? sh.fit : null });
  S.vis = vis;
  S.lay = lay;
  S.layoutMs = performance.now() - t0;
  S.shaped = sh.fit.w > 0; // false while the canvas is hidden (the list view): the layout is made again when it shows
  gv.setScene(vis, lay, { animate: o.animate !== false, intro: !!o.intro, hasPlan: S.model.hasPlan, authors: S.model.authors });
  applyMatch();
  applySelection(false);
  renderStatus();
  if (o.draw !== false) minimapDraw();
}

function minimapDraw() { schedule('minimap', () => minimap.draw()); }
// viewMoved follows a move of the graph: the minimap, and the card of a proposal beside what it drew
function viewMoved() { minimapDraw(); if (board) board.placeProposal(); }

function dist(model, start, dir) {
  const out = new Map();
  let frontier = [start];
  let d = 0;
  while (frontier.length) {
    d++;
    const next = [];
    for (const a of frontier) {
      const n = model.nodes.get(a);
      if (!n) continue;
      for (const b of dir === 'up' ? n.deps : n.used) if (b !== start && !out.has(b)) { out.set(b, d); next.push(b); }
    }
    frontier = next;
  }
  return out;
}

function applySelection(pulse) {
  if (!S.vis) return;
  const m = S.model, vis = S.vis;
  if (!S.sel) { gv.setSelection(null); renderReach(); return; }
  const out = { ids: new Set(), up: new Set(), down: new Set(), upE: new Map(), downE: new Map(), lane: null, pulse, reach: false, node: null };
  if (m.nodes.has(S.sel)) {
    const addr = S.sel;
    const id = vis.rep.get(addr);
    if (id) out.ids.add(id);
    out.node = id;
    const up = dist(m, addr, 'up'), down = dist(m, addr, 'down');
    for (const a of up.keys()) { const i = vis.rep.get(a); if (i && i !== id) out.up.add(i); }
    for (const a of down.keys()) { const i = vis.rep.get(a); if (i && i !== id) out.down.add(i); }
    const put = (map, key, d) => { const o = map.get(key); if (o === undefined || d < o) map.set(key, d); };
    for (const e of m.edges) {
      const ra = vis.rep.get(e.a), rb = vis.rep.get(e.b);
      if (!ra || !rb || ra === rb) continue;
      const key = ra + '>' + rb;
      if (up.has(e.a) && (e.b === addr || up.has(e.b))) put(out.upE, key, up.get(e.a));
      if (down.has(e.b) && (e.a === addr || down.has(e.a))) put(out.downE, key, down.get(e.b));
    }
    out.reach = S.reach;
  } else if (m.namespaces.has(S.sel)) {
    const item = 'ns:' + S.sel;
    if (vis.items.has(item)) {
      out.ids.add(item);
      out.node = item;
      // the namespace as a card: what it depends on and what depends on it, one step out
      for (const e of vis.edges) {
        if (e.b === item) { out.up.add(e.a); out.upE.set(e.key, 1); } else if (e.a === item) { out.down.add(e.b); out.downE.set(e.key, 1); }
      }
    } else out.lane = S.sel;
  }
  gv.setSelection(out);
  renderReach();
}

function renderReach() {
  const el = $('reachbar');
  if (S.reach && S.sel && S.model.nodes.has(S.sel)) {
    const n = S.model.nodes.get(S.sel);
    const reached = [...dist(S.model, S.sel, 'down').keys()].map((a) => S.model.nodes.get(a)).filter(Boolean);
    const outs = reached.filter(isOut).length;
    clear(el);
    el.hidden = false;
    el.append(h('span', null, 'Reach of ', h('b', null, n.name), ' · ', plural(reached.length - outs, 'resource'), outs ? ` and ${plural(outs, 'output')}` : ''),
      h('button', { type: 'button', 'aria-label': 'Clear the reach', on: { click: () => setReach(false) } }, h('span', { class: 'i i-x', 'aria-hidden': 'true' })));
  } else el.hidden = true;
}

function setReach(on, fitIt) {
  S.reach = on;
  // the reach is drawn in the graph: from the list, go there first
  if (on && S.view !== 'graph') setView('graph');
  applySelection(on);
  if (on && fitIt && S.sel) {
    const ids = [S.vis.rep.get(S.sel), ...[...dist(S.model, S.sel, 'down').keys()].map((a) => S.vis.rep.get(a))].filter(Boolean);
    gv.fit(true, ids, 1);
  }
  announce(on ? 'Showing the reach of the selection' : 'Reach cleared');
}

function matchSet() {
  if (!S.q) return null;
  const q = compileQuery(S.q);
  const set = new Set();
  let n = 0;
  for (const node of S.model.list) {
    if (!q || q(node)) {
      n++;
      const id = S.vis.rep.get(node.addr);
      if (id) set.add(id);
    }
  }
  S.matches = n;
  return set;
}

function applyMatch() {
  if (!S.vis) return;
  const set = matchSet();
  gv.setMatch(set);
  const c = $('match-count');
  c.textContent = set || S.q ? plural(S.matches, 'match', 'matches') : plural(S.model.list.length, 'item');
}

// ---------------------------------------------------------------------------------------------------------
// selection

function itemOf(addr) { return S.vis && S.vis.rep.get(addr); }

// onBoard says whether a node is on the drawing board: drawn there, or a resource that the drawing changes
const onBoard = (n) => !!(n && (n.draft || (board && (board.changeOf(n.addr) || board.inFold(n.addr)))));

function selectNode(addr, o = {}) {
  const n = S.model.nodes.get(addr);
  if (!n) return;
  // a thing on the drawing board shows every wire it could take while it is selected
  const was = S.sel && S.model.nodes.get(S.sel);
  if (board && board.on && S.sel !== addr && (onBoard(n) || onBoard(was))) { S.sel = addr; redrawBoard(); if (!S.model.nodes.has(addr)) return; }
  const changed = reveal(S.model, addr, S.collapsed, S.clusters);
  if (S.sel !== addr) S.reach = false;
  S.sel = addr;
  S.proj = false;
  if (board) board.selectionChanged();
  if (!STICKY_TABS.has(S.tab) && !o.keepTab) S.tab = null;
  if (changed) { relayout({ animate: o.animate !== false }); renderSide(); } else applySelection(o.pulse !== false);
  if (changed) applySelection(o.pulse !== false);
  showInspector();
  list.setSelected(addr);
  openDrawer(); // before the camera moves: on a narrow screen the panel takes room from the graph
  const id = itemOf(addr);
  S.focus = id;
  gv.setFocus(o.kbd ? id : null);
  if (S.view === 'graph' && id && (o.center || !gv.visible(id, 60))) gv.centerOn(id);
  syncFragment();
  announce(isOut(n) ? `${n.name}, output${n.sensitive ? ', sensitive' : ''}. Reads ${n.deps.length}, read by ${n.used.length}.`
    : `${n.name}, ${n.type}${n.action ? ', ' + n.action : ''}. ${plural(n.deps.length, 'dependency', 'dependencies')}, ${plural(n.used.length, 'dependent')}.`);
}

// startTour walks a tour of the specification ($tours): the strip says each step, and the viewer goes to its place.
let tourStrip = null;
function startTour(name) {
  const p = S.graph && S.graph.project;
  const t = p && (p.tours || []).find((x) => x.name === name);
  if (!t) return;
  tourStrip = tourStrip || new TourStrip($('tourstrip'), { model: () => S.model, go: goTour });
  tourStrip.start(t);
}

function goTour(st) {
  const view = tourView(st, S.view);
  if (view) setView(view);
  if (!st.at || !S.model) return;
  if (S.model.nodes.has(st.at)) selectNode(st.at, { center: true });
  else if (S.model.namespaces.has(st.at)) selectNamespace(st.at, { center: true });
}

function selectNamespace(path, o = {}) {
  const ns = S.model.namespaces.get(path);
  if (!ns) return;
  S.sel = path;
  S.proj = false;
  S.reach = false;
  S.tab = null;
  applySelection(false);
  showInspector();
  list.setSelected(path);
  openDrawer();
  const id = S.vis.items.has('ns:' + path) ? 'ns:' + path : null;
  S.focus = id;
  gv.setFocus(o.kbd ? id : null);
  if (S.view === 'graph' && o.center) {
    const lane = S.lay.lanes.find((l) => l.path === path);
    if (lane) gv.centerOnBox(lane); else if (id) gv.centerOn(id);
  }
  syncFragment();
  announce(`Group ${ns.name}, ${plural(ns.agg.n, 'resource')}${ns.agg.out ? ' and ' + plural(ns.agg.out, 'output') : ''}.`);
}

// setProject shows the project in the inspector, with nothing selected, or takes it away
function setProject(on) {
  S.proj = !!on;
  if (on && S.sel) { S.sel = null; S.reach = false; S.tab = null; applySelection(false); list.setSelected(null); gv.setFocus(null); syncFragment(); }
  showInspector();
  if (on) openDrawer(); else closeDrawer();
  announce(on ? 'The project' : 'The project is hidden');
}

// setGrouped groups the rows of the list by namespace, or lists them flat
function setGrouped(on) {
  list.setGrouped(on);
  $('app').dataset.group = list.grouped ? '1' : '0';
  $('btn-grouped').setAttribute('aria-pressed', String(list.grouped));
  $('btn-flat').setAttribute('aria-pressed', String(!list.grouped));
  if (S.model && S.view === 'list') renderList();
}

function clearSelection() {
  if (!S.sel && !S.reach) return;
  const was = S.sel && S.model.nodes.get(S.sel);
  if (board && board.on && onBoard(was)) { S.sel = null; redrawBoard(); }
  S.sel = null;
  S.reach = false;
  S.tab = null;
  applySelection(false);
  showInspector();
  list.setSelected(null);
  gv.setFocus(null);
  syncFragment();
  closeDrawer();
  announce('Selection cleared');
}

// showLapseInspector shows the resource that is picked in the Time lapse as the shown run left it, beside the film, and the
// inventory's own selection stays as it was.
function showLapseInspector() {
  const pk = lapseView && lapseView.picked();
  $('app').dataset.sel = pk ? '1' : '';
  if (!pk) { closeDrawer(); return; }
  const n = S.model.nodes.get(pk.addr) || goneNode(pk.addr);
  insp.showNode(n, S.model, pk.tab, S.graph, pk.asOf);
  openDrawer();
}

// goneNode stands for a resource that a run removed: the graph has no node for it, the film and the history do.
function goneNode(addr) {
  const name = addr.slice(addr.lastIndexOf('.') + 1) || addr;
  return { addr, name, type: '', mode: 'managed', namespace: addr.includes('.') ? addr.slice(0, addr.lastIndexOf('.')) : '', ns: null, deps: [], used: [], sensitive: 0, presence: 'state', gone: true };
}

function showInspector() {
  if (S.view === 'timelapse') { showLapseInspector(); return; }
  const m = S.model;
  // the inspector is there while something is selected, or the project is asked for
  $('app').dataset.sel = S.sel || S.proj || (chatView && chatView.isOpen) ? '1' : '';
  if (chatView) chatView.refreshContext();
  $('proj-btn').setAttribute('aria-pressed', S.proj && !S.sel ? 'true' : 'false');
  if (!S.sel) { insp.showProject(m); return; }
  if (m.nodes.has(S.sel)) {
    const n = m.nodes.get(S.sel);
    if (board && board.on && onBoard(n)) { board.showForm(n.addr, insp); return; }
    insp.showNode(n, m, effectiveTab(n), S.graph);
  } else if (m.namespaces.has(S.sel)) insp.showNamespace(m.namespaces.get(S.sel), m, S.collapsed);
  else insp.showProject(m);
}

function effectiveTab(n) {
  // a tab that the node could never fill is not there for it: the state shows instead
  if (S.tab && tabsOf(n, S.model.hasPlan).includes(S.tab)) return S.tab;
  if (S.tab && TABKEYS.includes(S.tab)) return 'state';
  return S.model.hasPlan && isChange(n.action) ? 'change' : 'state';
}

function setTab(t) {
  S.tab = t;
  if (S.sel && S.model.nodes.has(S.sel)) { insp.setTab(effectiveTab(S.model.nodes.get(S.sel))); syncFragment(); }
}

// ---------------------------------------------------------------------------------------------------------
// namespaces and clusters

// openNamespace opens a closed namespace the way a person drilling into the picture means it: the namespace opens,
// is selected, and the camera glides to frame it. What was on screen is kept on a trail, so that Escape (or
// the zoom-out control) can close the namespace again and return to the same picture. A namespace that is open
// is selected and framed.
function openNamespace(path) {
  const ns = S.model.namespaces.get(path);
  if (!ns) return;
  if (S.view !== 'graph') setView('graph');
  if (!S.collapsed.has(path)) { selectNamespace(path, { center: true }); return; }
  gv.guardUntil = performance.now() + 450;
  S.trail.push({ path, view: Object.assign({}, gv.view), moved: gv.userMoved });
  for (const m of chain(ns)) S.collapsed.delete(m.path);
  relayout({ stable: true });
  renderSide();
  selectNamespace(path, { center: true });
  updateBack();
  announce(`Opened group ${ns.name}, ${plural(ns.agg.n, 'resource')}. Escape zooms out.`);
}

// showNamespace selects a group wherever it sits: the groups above it open first, as they do for a resource that is found,
// so that it is in the picture. The group itself keeps the state it has.
function showNamespace(path) {
  const ns = S.model.namespaces.get(path);
  if (!ns) return;
  let changed = false;
  for (const m of chain(ns).slice(0, -1)) if (S.collapsed.delete(m.path)) changed = true;
  if (changed) { relayout({ stable: true }); renderSide(); }
  selectNamespace(path, { center: true });
}

// backOut undoes the last openNamespace: the namespace closes and the camera returns to where it was.
function backOut() {
  let t = S.trail.pop();
  while (t && S.collapsed.has(t.path)) t = S.trail.pop();
  updateBack();
  if (!t) return false;
  S.collapsed.add(t.path);
  // anything that the person opened inside it closes with it
  S.trail = S.trail.filter((x) => !S.collapsed.has(x.path));
  S.sel = t.path;
  S.reach = false;
  S.tab = null;
  relayout({ stable: true });
  renderSide();
  selectNamespace(t.path, { center: false });
  gv.setView(t.view, true);
  gv.userMoved = t.moved;
  updateBack();
  announce(`Closed group ${S.model.namespaces.get(t.path).name}.`);
  return true;
}

function updateBack() {
  if (!backBtn) return;
  const t = S.trail[S.trail.length - 1];
  const kind = t ? 'zoom' : S.finds > 0 ? 'back' : '';
  backBtn.hidden = !kind || S.view !== 'graph';
  backBtn.dataset.kind = kind;
  if (!kind) return;
  backBtn.querySelector('.bl').textContent = kind === 'zoom' ? 'Zoom out' : 'Back to where you were';
  backBtn.setAttribute('aria-label', kind === 'zoom' ? 'Zoom out of the group that was opened (Escape)' : 'Go back to where you were before the search (Escape)');
  backBtn.removeAttribute('data-tip');
  backBtn.dataset.tip = kind === 'zoom' ? 'Close the group and return to the picture before it' : 'Return to the picture, the selection and the open groups from before the search';
}

function toggleNamespace(path) {
  const ns = S.model.namespaces.get(path);
  if (!ns) return;
  const closing = !S.collapsed.has(path);
  // the namespace that was opened last by drilling in closes as Escape would close it
  if (closing && S.trail.length && S.trail[S.trail.length - 1].path === path && backOut()) return;
  if (closing) S.collapsed.add(path);
  else for (const m of chain(ns)) S.collapsed.delete(m.path);
  // a selection inside a namespace that closes moves to the namespace
  if (closing && S.sel && S.sel !== path) {
    const at = S.model.nodes.has(S.sel) ? S.model.nodes.get(S.sel).ns : S.model.namespaces.get(S.sel);
    for (let m = at; m; m = m.up) if (m.path === path) { S.sel = path; S.reach = false; S.tab = null; showInspector(); break; }
  }
  relayout({ stable: true });
  renderSide();
  if (S.sel) list.setSelected(S.sel, false);
  if (!closing && S.view === 'graph') {
    const lane = S.lay.lanes.find((l) => l.path === path);
    if (lane && !boxVisible(lane)) gv.centerOnBox(lane);
  }
  if (closing) S.trail = S.trail.filter((x) => !S.collapsed.has(x.path));
  updateBack();
  syncFragment();
  announce(`${closing ? 'Closed' : 'Opened'} group ${ns.name}, ${plural(ns.agg.n, 'resource')}.`);
}

function boxVisible(b) {
  const { x, y, k } = gv.view;
  const sx = b.x * k + x, sy = b.y * k + y;
  return sx > 0 && sy > 0 && sx + b.w * k < gv.size.w && sy + b.h * k < gv.size.h;
}

function setAllNamespaces(collapse) {
  S.trail = [];
  updateBack();
  if (collapse) { for (const m of S.model.namespaces.values()) if (!m.isRoot) S.collapsed.add(m.path); } else S.collapsed.clear();
  if (S.sel && collapse) {
    // a selection inside a namespace moves to the namespace at the top that now holds it
    const at = S.model.nodes.has(S.sel) ? S.model.nodes.get(S.sel).ns : S.model.namespaces.get(S.sel);
    const top = at && !at.isRoot ? chain(at)[0] : null;
    if (top) { S.sel = top.path; S.reach = false; S.tab = null; showInspector(); }
  }
  relayout();
  renderSide();
  if (S.view === 'graph') gv.fit(true);
  syncFragment();
  announce(collapse ? 'Every group is closed' : 'Every group is open');
}

// resetView goes back to the first view: the namespaces that were open when the page loaded, no group opened, the
// whole picture in frame. The selection stays when it still shows as itself; else it moves to the namespace that
// now holds it. The filter and the search stay.
function resetView() {
  if (S.view !== 'graph') return;
  S.trail = [];
  S.collapsed = new Set(S.auto);
  S.clusters = new Map();
  S.reach = false;
  if (S.sel) {
    const at = S.model.nodes.has(S.sel) ? S.model.nodes.get(S.sel).ns : S.model.namespaces.get(S.sel);
    const top = at ? chain(at).find((m) => S.collapsed.has(m.path)) : null;
    if (top) { S.sel = top.path; S.tab = null; }
  }
  updateBack();
  relayout();
  renderSide();
  if (S.sel) list.setSelected(S.sel, false);
  showInspector();
  gv.fit(true);
  syncFragment();
  announce('Back to the first view');
}

function clusterAction(cid, act) {
  if (act === 'open') S.clusters.set(cid, CLUSTER_CAP);
  else if (act === 'all') S.clusters.set(cid, Infinity);
  else S.clusters.delete(cid);
  relayout({ stable: true });
  syncFragment();
  announce(act === 'collapse' ? 'Group closed' : 'Group opened');
}

// ---------------------------------------------------------------------------------------------------------
// filters, search, views

// facetFilter is a click on a kind, a type or a provider where it is shown: only that, or with shift not that
function facetFilter(col, value, neg) {
  setQueryText(addTerm(S.q, col, value, neg));
  announce(`${neg ? 'Hiding' : 'Showing only'} ${col} ${value}`);
}

// setQueryText puts the text in the box, as a click on a pill or on a cell does
function setQueryText(q) {
  $('filter-q').value = q;
  setQuery(q);
}

// ensureFields asks the server for each field term of the filter that it has not answered, and shows the result when it
// comes. What it answered is for one revision of the state: setModel forgets it.
let fieldGen = 0;
const fieldWait = new Set();
function ensureFields() {
  for (const spec of fieldSpecs(S.q)) {
    if (fieldHits.has(spec) || fieldWait.has(spec)) continue;
    fieldWait.add(spec);
    const gen = fieldGen;
    api.fields(spec).then((r) => r.addrs, () => null).then((addrs) => {
      fieldWait.delete(spec);
      if (gen !== fieldGen) return;
      if (addrs === null) toast('The search of the values did not work.', 'error', 4000);
      fieldHits.set(spec, new Set(addrs || []));
      if (!fieldSpecs(S.q).includes(spec)) return;
      applyMatch();
      if (S.view === 'list') renderList();
      renderSide();
    });
  }
}

function setQuery(q) {
  S.q = q;
  ensureFields();
  if (insp) insp.queryChanged();
  renderSide();
  applyMatch();
  if (S.view === 'list') renderList();
  syncFragment();
}

// TITLES is the h1 of the page for each view, which a screen reader gives as the name of the page.
const TITLES = {
  graph: 'pravo serve: the specification, the state and the plan as a graph',
  list: 'pravo serve: the resources of the state as a list',
  plans: 'pravo serve: the plans stored in the state',
  access: 'pravo serve: where the state is kept, how it is protected and who can read it',
  discovery: 'pravo serve: the objects that discoveries found and that nothing manages',
  policies: 'pravo serve: the rules that every plan is judged by, and their signed versions',
  secrets: 'pravo serve: the secrets that the sealed state keeps, and the nodes that read them',
  templates: 'pravo serve: the templates of the specification, their instances, and a form for a new one',
  traces: 'pravo serve: the recorded runs of pravo, as timelines of spans',
  environments: 'pravo serve: the environments of the specification, what each runs, and the release moving along the promotion flow',
  timelapse: 'pravo serve: the history of the estate, run by run, as a film',
};

function setView(v) {
  S.view = v;
  $('page-title').textContent = TITLES[v] || TITLES.graph;
  $('graph-pane').hidden = v !== 'graph';
  $('list-pane').hidden = v !== 'list';
  $('access-pane').hidden = v !== 'access';
  $('plans-pane').hidden = v !== 'plans';
  $('discovery-pane').hidden = v !== 'discovery';
  $('traces-pane').hidden = v !== 'traces';
  $('policies-pane').hidden = v !== 'policies';
  $('secrets-pane').hidden = v !== 'secrets';
  $('templates-pane').hidden = v !== 'templates';
  $('envs-pane').hidden = v !== 'environments';
  $('timelapse-pane').hidden = v !== 'timelapse';
  if (v !== 'traces' && tracesView) tracesView.close();
  if (v !== 'timelapse' && lapseView) lapseView.close();
  if (v === 'graph' || v === 'list') S.lastResources = v;
  $('view-graph').setAttribute('aria-pressed', v === 'graph' ? 'true' : 'false');
  $('view-list').setAttribute('aria-pressed', v === 'list' ? 'true' : 'false');
  $('sec-inventory').setAttribute('aria-pressed', v === 'graph' || v === 'list' ? 'true' : 'false');
  $('sec-plans').setAttribute('aria-pressed', v === 'plans' ? 'true' : 'false');
  $('sec-discovery').setAttribute('aria-pressed', v === 'discovery' ? 'true' : 'false');
  $('sec-traces').setAttribute('aria-pressed', v === 'traces' ? 'true' : 'false');
  $('sec-timelapse').setAttribute('aria-pressed', v === 'timelapse' ? 'true' : 'false');
  $('sec-policies').setAttribute('aria-pressed', v === 'policies' ? 'true' : 'false');
  $('sec-secrets').setAttribute('aria-pressed', v === 'secrets' ? 'true' : 'false');
  $('sec-templates').setAttribute('aria-pressed', v === 'templates' ? 'true' : 'false');
  $('sec-access').setAttribute('aria-pressed', v === 'access' ? 'true' : 'false');
  $('env-btn').setAttribute('aria-pressed', v === 'environments' ? 'true' : 'false');
  $('app').dataset.view = v;
  const skip = document.querySelector('.skiplink');
  if (skip) skip.textContent = v === 'graph' ? 'Skip to the graph' : v === 'list' ? 'Skip to the list' : v === 'plans' ? 'Skip to the plans' : v === 'discovery' ? 'Skip to the discoveries' : v === 'traces' ? 'Skip to the traces' : v === 'policies' ? 'Skip to the policies' : v === 'secrets' ? 'Skip to the secrets' : v === 'templates' ? 'Skip to the templates' : v === 'environments' ? 'Skip to the environments' : v === 'timelapse' ? 'Skip to the time lapse' : 'Skip to the state';
  if (v === 'list') renderList();
  else if (v === 'access') renderAccess();
  else if (v === 'discovery') renderDiscovery();
  else if (v === 'policies') renderPolicies();
  else if (v === 'secrets') renderSecrets();
  else if (v === 'templates') renderTemplates();
  else if (v === 'environments') renderEnvironments();
  else if (v === 'traces') tracesView.open();
  else if (v === 'timelapse') lapseView.open();
  else { gv.resize(); if (S.vis && !S.shaped && gv.size.w > 0) relayout({ animate: false }); if (!gv.userMoved && gv.lay) gv.fit(false); minimapDraw(); }
  if (v === 'timelapse' || S.lapseShown) showInspector();
  S.lapseShown = v === 'timelapse';
  updateLapseBack();
  setDocTitle();
  syncFragment();
  announce(v === 'list' ? 'Inventory, list view' : v === 'access' ? 'State' : v === 'plans' ? 'Plans' : v === 'discovery' ? 'Discovery' : v === 'traces' ? 'Traces' : v === 'policies' ? 'Policies' : v === 'secrets' ? 'Secrets' : v === 'templates' ? 'Templates' : v === 'environments' ? 'Environments' : v === 'timelapse' ? 'Time lapse' : 'Inventory, graph view');
}

// openPlan goes to the Plans page with the detail of a plan open under its row.
function openPlan(id) {
  if (!S.plans.some((p) => p.id === id)) { toast(`${id} is not stored any more`, 'warn', 6000); return; }
  plansList.reveal(id);
  setView('plans');
}

function renderAccess() {
  accessView.render({ access: S.access, project: S.model && S.model.graph ? S.model.graph.project : null });
}

// renderPlansTab shows on the tab how many stored plans can still be applied: the same rule as the other two tabs, a number
// only when something waits for a decision.
function renderPlansTab() {
  const n = S.plans.filter((p) => p.open).length;
  const el = $('sec-plans-count');
  el.hidden = !(n > 0);
  el.textContent = n > 99 ? '99+' : String(n);
  $('sec-plans').setAttribute('aria-label', n > 0 ? `Plans, ${n} pending` : 'Plans');
}

function renderPolicies() {
  policiesView.render({ policies: S.policies });
}

// renderPoliciesTab shows on the tab how many policies the next apply changes: the one place outside the section where
// they are counted, in the colour that means something waits for a decision.
function renderPoliciesTab() {
  const n = S.policies ? S.policies.pending : 0;
  const el = $('sec-pol-count');
  el.hidden = !(n > 0);
  el.textContent = n > 99 ? '99+' : String(n);
  $('sec-policies').setAttribute('aria-label', n > 0 ? `Policies, ${n} pending` : 'Policies');
}

function renderTemplates() {
  templatesView.render({ templates: S.templates });
}

function renderSecrets() {
  secretsView.render({ secrets: S.secrets });
}

function renderEnvironments() {
  environmentsView.render({ environments: S.environments, switching });
}

// renderEnvButton names on the bar the environment the page reads, and counts the environments where someone has a step
// to take for the release of this directory: a number only when something waits, as on the tabs. A specification without
// environments has no button.
function renderEnvButton() {
  const p = S.graph && S.graph.project;
  const envs = (p && p.environments) || [];
  const btn = $('env-btn');
  btn.hidden = !envs.length;
  btn.classList.toggle('going', !!switching);
  btn.setAttribute('aria-busy', switching ? 'true' : 'false');
  $('env-name').textContent = switching ? '→ ' + switching : (p && p.environment) || '';
  const n = S.environments ? S.environments.waiting : 0;
  const el = $('env-count');
  el.hidden = !(n > 0);
  el.textContent = n > 99 ? '99+' : String(n);
  btn.dataset.tip = n > 0 ? `Environments: ${n} waiting for a promotion or an apply` : 'Environments';
  btn.setAttribute('aria-label', switching ? `Environments: opening ${switching}` : envs.length ? `Environments: reading ${p.environment}${n > 0 ? `, ${n} waiting for a step` : ''}` : 'Environments');
}

// The menu of the environment button: one row for each environment, the one the page reads marked, and how the release
// of this directory stands in each, so that a switch is one choice and the graph stays where it was. The page of the
// promotion flow is its last row. Arrows move along the rows, Escape and a click elsewhere close it.
function envMenuOpen() { return !!$('env-menu'); }

function closeEnvMenu(focus = false) {
  const m = $('env-menu');
  if (!m) return;
  m.remove();
  $('env-btn').setAttribute('aria-expanded', 'false');
  document.removeEventListener('pointerdown', envMenuOutside, true);
  window.removeEventListener('resize', closeEnvMenuNow);
  if (focus) $('env-btn').focus();
}

const closeEnvMenuNow = () => closeEnvMenu();

function envMenuOutside(ev) {
  if (!ev.target.closest('#env-menu, #env-btn')) closeEnvMenu();
}

function openEnvMenu() {
  if (envMenuOpen() || switching) return;
  const p = S.graph && S.graph.project;
  const names = (p && p.environments) || [];
  if (!names.length) return;
  const cur = readingEnv();
  const by = new Map(((S.environments && S.environments.environments) || []).map((e) => [e.name, e]));
  const order = by.size ? [...by.keys()] : names;
  const pick = (fn) => (ev) => { ev.preventDefault(); closeEnvMenu(true); fn(); };
  const rows = order.map((name) => {
    const [tone, line] = menuLine(by.get(name));
    const on = name === cur;
    return h('button', {
      type: 'button', class: 'em-row' + (on ? ' on' : ''), role: 'menuitemradio', 'aria-checked': on ? 'true' : 'false', 'data-env': name,
      on: { click: pick(() => switchEnvironment(name)) },
    },
    h('span', { class: 'em-mk', 'aria-hidden': 'true' }),
    h('span', { class: 'em-tx' },
      h('code', { class: 'em-nm' }, name, on ? h('span', { class: 'em-tag' }, 'reading') : null),
      line ? h('span', { class: 'em-ln' + (tone ? ' ' + tone : '') }, line) : null));
  });
  const onPage = S.view === 'environments';
  const ladder = h('button', {
    type: 'button', class: 'em-row em-page', role: 'menuitem',
    on: { click: pick(() => setView(onPage ? (S.lastResources || 'graph') : 'environments')) },
  }, icon('flow'), h('span', { class: 'em-tx' }, h('span', { class: 'em-pg' }, onPage ? 'Back to the resources' : 'Open the promotion flow'), h('span', { class: 'em-ln' }, onPage ? 'the graph of the environment the page reads' : 'what each runs, and the next promotion')));
  const btn = $('env-btn');
  const r = btn.getBoundingClientRect();
  const menu = h('div', { class: 'env-menu', id: 'env-menu', role: 'menu', 'aria-label': 'Environments', style: `left:${Math.round(r.left)}px; top:${Math.round(r.bottom)}px` },
    h('p', { class: 'em-h', 'aria-hidden': 'true' }, 'Read the environment', S.environments && S.environments.flow ? h('span', { class: 'em-fl' }, S.environments.flow) : null), rows, h('hr', { class: 'em-sep' }), ladder);
  menu.addEventListener('keydown', (ev) => {
    const items = [...menu.querySelectorAll('.em-row')];
    const i = items.indexOf(document.activeElement);
    if (ev.key === 'Escape') { ev.preventDefault(); ev.stopPropagation(); closeEnvMenu(true); }
    else if (ev.key === 'ArrowDown') { ev.preventDefault(); items[(i + 1) % items.length].focus(); }
    else if (ev.key === 'ArrowUp') { ev.preventDefault(); items[(i - 1 + items.length) % items.length].focus(); }
    else if (ev.key === 'Home') { ev.preventDefault(); items[0].focus(); }
    else if (ev.key === 'End') { ev.preventDefault(); items[items.length - 1].focus(); }
    else if (ev.key === 'Tab') closeEnvMenu();
  });
  document.body.append(menu);
  const w = menu.getBoundingClientRect().width;
  menu.style.left = Math.max(8, Math.min(Math.round(r.left), window.innerWidth - w - 8)) + 'px';
  btn.setAttribute('aria-expanded', 'true');
  document.addEventListener('pointerdown', envMenuOutside, true);
  window.addEventListener('resize', closeEnvMenuNow);
  (menu.querySelector('.em-row.on') || menu.querySelector('.em-row')).focus();
}

function toggleEnvMenu() { if (envMenuOpen()) closeEnvMenu(true); else openEnvMenu(); }

// switching is the environment the page is opening, empty when it opens none. The server reads the specification and
// the state of that environment before it answers, which takes seconds: until then the page shows the one before under
// a card that says what it waits for, and the button on the bar names where it is going.
let switching = '';

const readingEnv = () => (S.graph && S.graph.project && S.graph.project.environment) || '';

// switchEnvironment makes the server read another environment, and reads the project again. It says that it is done
// once the page shows the new environment, not when the server took the name.
async function switchEnvironment(name) {
  const from = readingEnv();
  if (switching || !name || name === from) return;
  switching = name;
  showSwitching(from);
  let failed = false;
  try {
    await api.switchEnvironment(name);
    // The read waits for the server to load the environment. An event may have read it first, and a read that found
    // nothing new returns at once, so the page asks again until it shows the environment, a few times at most.
    for (let i = 0; i < 3 && readingEnv() !== name; i++) await refresh();
  } catch (err) {
    failed = true;
    toast(`Could not open ${name}: ${err.message || err}`, 'error', 6000);
  } finally {
    switching = '';
    showSwitching();
  }
  if (failed) return;
  if (readingEnv() === name) toast(`Now reading ${name}`, 'info', 3200, `The specification and the state of ${name}.`);
  else toast(`Could not open ${name}`, 'error', 6000, `The page still reads ${readingEnv() || 'the environment it had'}.`);
}

// showSwitching lays the card over the page while an environment opens, and takes it away after. from is the
// environment the page shows meanwhile.
function showSwitching(from = '') {
  const app = $('app');
  const old = $('env-busy');
  if (old) old.remove();
  if (switching) {
    const card = busy('Opening environment');
    card.append(h('p', { class: 'env-busy-d' },
      'Reading the specification and the state of ', h('code', null, switching), '.',
      from ? [' Until it is ready, the page shows ', h('code', null, from), '.'] : null));
    app.append(h('div', { class: 'env-busy', id: 'env-busy' }, card));
    app.setAttribute('aria-busy', 'true');
  } else {
    app.removeAttribute('aria-busy');
  }
  renderEnvButton();
  if (S.view === 'environments') renderEnvironments();
}

// renderSecretsTab shows on the tab how many things the page flags: a number only when something is wrong, as the other
// tabs show a number only when something waits for a decision.
function renderSecretsTab() {
  const n = S.secrets ? S.secrets.problems : 0;
  const el = $('sec-sec-count');
  el.hidden = !(n > 0);
  el.textContent = n > 99 ? '99+' : String(n);
  $('sec-secrets').setAttribute('aria-label', n > 0 ? `Secrets, ${n} to look at` : 'Secrets');
}

function renderDiscovery() {
  discoveryView.render({ discovery: S.discovery });
}

// renderDiscoveryTab shows on the tab how many objects ask to be adopted: the one place outside the section where they
// are named, and a number only, since the objects are shown in the section and nowhere else.
function renderDiscoveryTab() {
  const n = S.discovery ? S.discovery.unmanaged : 0;
  const el = $('sec-disc-count');
  el.hidden = !(n > 0);
  el.textContent = n > 999 ? '999+' : String(n);
  const tab = $('sec-discovery');
  tab.setAttribute('aria-label', n > 0 ? `Discovery, ${n} unmanaged` : 'Discovery');
}

function renderList() {
  const n = list.render({ model: S.model, collapsed: S.collapsed, q: S.q, sel: S.sel });
  const c = $('match-count');
  c.textContent = S.q ? plural(n, 'match', 'matches') : plural(S.model.list.length, 'item');
}

// renderSide draws what the resources views share besides the graph: the filter pills, and the list when it is the view
function renderSide() {
  pills.render(S.q);
  if (S.view === 'list') renderList();
}

// ---------------------------------------------------------------------------------------------------------
// banners and the status bar

const dismissed = new Set();

function banner(kind, role, kids, key, ico = 'bang') {
  const x = key ? h('button', { class: 'bx', type: 'button', 'aria-label': 'Dismiss', on: { click: (ev) => { dismissed.add(key); ev.currentTarget.closest('.banner').remove(); } } }, icon('x')) : null;
  return h('div', { class: 'banner ' + kind, role }, h('span', { class: 'bi' }, icon(ico)), h('div', { class: 'bmsg' }, kids), x);
}

function renderBanners() {
  const box = $('banners');
  clear(box);
  const g = S.graph, p = g.project;
  if (lostSince) box.append(banner('bad', 'alert', [h('b', null, 'The viewer is not answering.'), ' pravo serve may have stopped. What is shown is the last thing it sent; the page keeps trying and reads the project again when the server is back.']));
  if (p.spec_error) {
    box.append(banner('bad', 'alert', [h('b', null, 'The specification does not load.'), ' Showing the state alone.', h('pre', null, p.spec_error)]));
  }
  // A state with no record of any resource that the specification declares, such as an environment that was never
  // applied: every resource is declared only, and the page says so once rather than leave the hatching to explain it.
  const res = S.model ? S.model.list.filter((n) => n.mode === 'managed') : [];
  const env = p.environment || '';
  if (!p.spec_error && res.length && res.every((n) => n.presence === 'spec') && !dismissed.has('empty:' + env)) {
    // the command of the promotion flow when this environment is the next step, which carries the tags of the release
    const entry = env && S.environments ? (S.environments.environments || []).find((e) => e.name === env) : null;
    const cmd = entry && entry.command ? entry.command : !env ? 'pravo apply' : entry && (entry.after || []).length ? `pravo promote ${env}` : `pravo apply --env ${env}`;
    box.append(banner('info', 'status', [h('b', null, env ? `Nothing in ${env} is created yet.` : 'Nothing is created yet.'),
      ` Its state holds no record, so the ${plural(res.length, 'resource')} here ${res.length === 1 ? 'is' : 'are'} marked declared only. `,
      h('code', null, cmd), ' creates them.'], 'empty:' + env, 'info'));
  }
  if (g.plan && g.plan.stale) {
    box.append(banner('chg', 'status', [h('b', null, g.plan.id ? `The stored plan ${g.plan.id} is stale.` : 'The saved plan is stale.'), ' It can no longer be applied.',
      (g.plan.reasons || []).length ? h('ul', null, g.plan.reasons.map((r) => h('li', null, r))) : null]));
  }
  const warn = (g.warnings || []).filter((w) => !(p.spec_error && /does not load/i.test(w)) && !dismissed.has(w));
  if (warn.length) {
    const open = warn.length === 1;
    const body = open ? h('p', { class: 'wone' }, warn[0]) : h('ul', { class: 'wlist', hidden: true }, warn.map((w) => h('li', null, w)));
    const btn = h('button', { type: 'button', class: 'wtoggle', 'aria-expanded': open ? 'true' : 'false', on: { click: () => {
      const on = body.hidden; body.hidden = !on; btn.setAttribute('aria-expanded', on ? 'true' : 'false');
    } } }, plural(warn.length, 'warning'));
    box.append(banner('warn', 'status', [warn.length > 1 ? btn : null, body], warn.join('\n')));
  }
}

function renderHeader() {
  renderWho();
  setDocTitle();
}

// the tab says where the page is: the project, then the section, so that several estates in several tabs tell apart
const SECTION = { graph: 'Inventory', list: 'Inventory', plans: 'Plans', discovery: 'Discovery', traces: 'Traces', policies: 'Policies', secrets: 'Secrets', templates: 'Templates', environments: 'Environments', timelapse: 'Time lapse', access: 'State' };
function setDocTitle() {
  const dir = S.graph && S.graph.project && S.graph.project.dir;
  document.title = dir ? `${baseName(dir)} \u00b7 ${SECTION[S.view] || 'Inventory'} \u00b7 pravo serve` : 'pravo serve';
}

// renderWho names the identity that the page is read as. An unsealed state has none to name.
const WHO = { reader: 'member', 'not-reader': 'not a member', 'no-identity': 'no key', locked: 'key locked' };
function renderWho() {
  const el = $('me'), y = S.access && S.access.you;
  el.hidden = !y;
  if (!y) return;
  el.className = 'me w-' + y.state;
  const role = WHO[y.state] || WHO['no-identity'];
  el.replaceChildren(...[icon(y.state === 'reader' ? 'check' : 'lock'), y.name ? h('b', null, y.name) : null, y.state === 'reader' ? null : h('span', { class: 'role' }, role)].filter(Boolean));
  el.setAttribute('aria-label', (y.name ? y.name + ': ' : '') + role);
  el.dataset.tip = (y.name ? y.name + '\n' : '') + y.text;
}

function renderStatus() {
  const g = S.graph;
  if (!g) return;
  const plan = g.plan;
  const set = (id, kids) => { const el = $(id); clear(el); el.hidden = !kids; if (kids) el.append(kids); };
  set('st-plan', plan ? h('span', null, plan.id ? [h('b', null, plan.id), ' · '] : null, 'planned ', h('b', null, `${plan.planned} of ${plan.total}`)) : h('span', { class: 'quiet' }, 'no plan loaded'));
  set('st-notread', plan ? h('span', null, h('b', null, String(plan.total - plan.planned)), ' not read') : null);
  set('st-rev', h('span', null, 'revision ', h('b', null, (g.revision || '').replace(/^r-/, ''))));
  set('st-time', h('span', { title: g.project.loaded_at }, 'updated ', h('b', null, clock(g.project.loaded_at)), ' ', h('span', { class: 'quiet' }, relTime(g.project.loaded_at))));
}

function renderLive() {
  const el = $('st-live');
  el.dataset.state = S.live;
  el.querySelector('span').textContent = S.live === 'live' ? 'live' : S.live === 'reconnecting' ? 'reconnecting' : S.live === 'offline' ? 'offline' : 'connecting';
}

function renderLegend() {
  const el = $('legend');
  clear(el);
  const m = S.model;
  if (!m.list.length) return;
  // the legend is one small button until it is asked for, and stays as it was left
  const open = store.get('pravo.key') === 'open';
  el.classList.toggle('open', open);
  const tg = h('button', { class: 'lg-toggle', type: 'button', 'aria-expanded': String(open), 'aria-label': 'Legend of the marks of the graph' }, icon('info'), 'Legend');
  tg.addEventListener('click', () => { store.set('pravo.key', el.classList.contains('open') ? 'closed' : 'open'); renderLegend(); });
  el.append(tg);
  const sq = (a) => h('i', { class: 'sq ' + actionOf(a).cls });
  const item = (...k) => h('span', { class: 'lg' }, ...k);
  const sel = (...k) => h('span', { class: 'lg lg-sel' }, ...k); // the keys of the edges show once something is selected
  if (m.hasPlan) {
    // only the actions that the plan has on a resource of the graph
    const acts = new Set(m.list.map((n) => n.action));
    for (const a of ['create', 'update', 'replace', 'delete']) if (acts.has(a)) el.append(item(sq(a), a));
    if (m.list.some((n) => !n.action && n.mode !== 'output')) el.append(item(h('i', { class: 'sq skip' }), 'not read'));
  }
  el.append(
    sel(h('i', { class: 'ln up' }), 'depends on'), sel(h('i', { class: 'ln down' }), 'used by'),
    ...(m.nout ? [item(h('span', { class: 'i i-output key' }), 'output')] : []),
    ...(m.list.some(isEnv) ? [item(h('span', { class: 'i i-env key' }), 'environment variable')] : []),
    ...(m.list.some(isSecret) ? [item(h('span', { class: 'i i-key key' }), 'secret')] : []),
    ...(m.list.some((n) => n.mode === 'data') ? [item(h('i', { class: 'sq k-data' }), 'data source')] : []),
    ...(m.list.some((n) => n.mode === 'ephemeral' && !isSecret(n)) ? [item(h('i', { class: 'sq k-ephemeral' }), 'ephemeral')] : []),
    ...(m.list.some((n) => n.presence === 'spec' && n.mode === 'managed') ? [item(h('i', { class: 'sq k-spec' }), 'declared only'), item(h('i', { class: 'sq k-spec-some' }), 'some declared only')] : []),
    ...(m.list.some((n) => n.sensitive > 0) ? [item(h('span', { class: 'i i-lock key' }), 'sensitive')] : []),
    ...(m.list.some((n) => n.drifted) ? [item(h('span', { class: 'i i-drift warn' }), 'drifted')] : []));
  // the badges of the authors of open plans, and the ring of a resource that two of them change
  if (m.list.some((n) => (n.plans || []).length)) el.append(item(avatar('author', 'tiny'), 'plan author'));
  if (m.list.some((n) => n.overlap)) el.append(item(h('i', { class: 'ringkey' }), 'overlap'));
}

// ---------------------------------------------------------------------------------------------------------
// drawers (narrow screens)

// Below 1100px (68.75em) the inspector is a panel under the graph: the graph keeps the
// top of the screen and shrinks, it is never covered. The size button lets the panel take the whole stage.
// (in em, like the media queries of the style sheets: a larger text size gives the narrow layout earlier)
const narrow = () => matchMedia('(max-width: 68.75em)').matches;

function openDrawer() {
  if (!narrow()) return;
  const app = $('app');
  app.classList.add('insp-open');
  $('insp-btn').setAttribute('aria-expanded', 'true');
  $('scrim').hidden = true;
  if (gv) gv.resize();
}
function closeDrawer() {
  const app = $('app');
  const was = app.classList.contains('insp-open');
  app.classList.remove('insp-open');
  $('insp-btn').setAttribute('aria-expanded', 'false');
  $('scrim').hidden = true;
  if (was && gv) gv.resize();
}
function toggleInspector() {
  const on = !$('app').classList.contains('insp-open');
  $('app').classList.toggle('insp-open', on);
  $('insp-btn').setAttribute('aria-expanded', on ? 'true' : 'false');
  $('scrim').hidden = true;
  if (gv) gv.resize();
}
function toggleInspSize() {
  const app = $('app');
  const full = app.dataset.size !== 'full';
  if (full) app.dataset.size = 'full'; else delete app.dataset.size;
  const b = $('insp-size');
  b.setAttribute('aria-pressed', full ? 'true' : 'false');
  b.setAttribute('aria-label', full ? 'Show the graph again' : 'Make the inspector taller');
  b.querySelector('.i').className = 'i ' + (full ? 'i-shrink' : 'i-expand');
  if (gv) gv.resize();
}

// ---------------------------------------------------------------------------------------------------------
// live updates

const WHAT = { state: 'the state', spec: 'the specification', plan: 'the plan', locks: 'a lock', plans: 'the stored plans', access: 'the access list', discovery: 'the discoveries', env: 'the environment' };
let pendingWhat = new Set();

async function refresh() {
  let r;
  const what = [...pendingWhat];
  pendingWhat = new Set();
  const mark = planMark, asked = S.plan;
  try { r = await fetchAll(asked === null ? 'none' : asked); } catch (err) {
    if (err instanceof api.Unauthorized) return; // the gate is up
    if (err instanceof api.Unreachable) return; // the connection says so; the page asks again when it is back
    toast(`Could not read the project again: ${err.message}`, 'error');
    return;
  }
  if (r.raw.revision === S.raw.revision) return;
  if (mark !== planMark) {
    // the person chose a plan while the project was read: that choice stands, and what was read for the old one is dropped
    r.plan = S.plan;
    r.overlay = S.overlay;
    r.gone = r.failed = null;
  }
  const old = S.model;
  const dp = diffPlans(S.plans, r.plans);
  const droppedPlan = asked && r.plan !== asked && mark === planMark ? asked : null; // the plan that was laid over the graph is not stored any more
  S.raw = r.raw;
  S.plans = r.plans;
  S.access = r.access;
  S.discovery = r.discovery;
  S.policies = r.policies;
  S.secrets = r.secrets;
  S.templates = r.templates;
  S.environments = r.environments;
  S.plan = r.plan;
  S.overlay = r.overlay;
  lapseView.changed(); // the runs are read again: the one that changed the project is in them
  const g = shown(r.raw);
  const nm = buildModel(g, S.plans);
  nm.planParam = planParam();
  nm.planText = planText();
  const d = diffModels(old, nm);
  // what the person was looking at may be gone: the page says so, and shows the project
  const moved = S.sel && !nm.nodes.has(S.sel) && board ? board.movedTo(S.sel) : '';
  if (moved && nm.nodes.has(moved)) S.sel = moved;
  const lost = S.sel && !(nm.nodes.has(S.sel) || nm.namespaces.has(S.sel)) ? S.sel : null;
  if (lost) { S.sel = null; S.reach = false; S.tab = null; }
  S.graph = g;
  S.model = nm;
  for (const p of [...S.collapsed]) if (!nm.namespaces.has(p)) S.collapsed.delete(p);
  S.auto = autoCollapsed(nm); // the fragment is relative to it: a reload works it out from the new graph
  S.trail = S.trail.filter((x) => nm.namespaces.has(x.path));
  updateBack();
  insp.invalidate();
  palette.setModel(nm);
  relayout({ animate: true });
  for (const cid of [...S.clusters.keys()]) if (!S.vis.items.has('x:' + cid)) S.clusters.delete(cid); // a group that no longer exists
  renderSide();
  renderBanners();
  renderHeader();
  renderLegend();
  renderPlans();
  if (S.view === 'list') renderList();
  if (S.view === 'access') renderAccess();
  if (S.view === 'discovery') renderDiscovery();
  if (S.view === 'policies') renderPolicies();
  if (S.view === 'secrets') renderSecrets();
  if (S.view === 'templates') renderTemplates();
  if (S.view === 'environments') renderEnvironments();
  renderDiscoveryTab();
  renderPoliciesTab();
  renderSecretsTab();
  renderEnvButton();
  renderPlansTab();
  const flash = [...d.changed, ...d.added].map((a) => S.vis.rep.get(a)).filter(Boolean);
  gv.flash(new Set(flash));
  showInspector();
  if (lost) { list.setSelected(null); gv.setFocus(null); }
  const bits = [];
  if (d.changed.length) bits.push(`${d.changed.length} changed`);
  if (d.added.length) bits.push(`${d.added.length} new`);
  if (d.removed.length) bits.push(`${d.removed.length} gone`);
  if (dp.added.length) bits.push(dp.added.length === 1 ? `${dp.added[0]} stored` : `${dp.added.length} plans stored`);
  if (dp.removed.length) bits.push(dp.removed.length === 1 ? `${dp.removed[0]} collected` : `${dp.removed.length} plans collected`);
  for (const m of dp.moved.slice(0, 2)) bits.push(m);
  const names = what.filter((w) => WHAT[w]).map((w) => WHAT[w]);
  const title = names.length ? `${names.length > 1 ? names.slice(0, -1).join(', ') + ' and ' + names[names.length - 1] : names[0]} changed` : 'The project changed';
  // the environment this page asked for says so once it is shown, so the read that brings it is not a change of its own
  if (!(switching && readingEnv() === switching)) toast(title.charAt(0).toUpperCase() + title.slice(1), 'info', 5200, bits.length ? bits.join(' · ') : 'no resource differs');
  if (lost) toast(`${lost} is no longer there`, 'warn', 7000, 'The inspector shows the project again.');
  if (droppedPlan) toast(`${droppedPlan} is not stored any more`, 'warn', 7000, 'It was collected. The graph shows no plan now.');
  if (r.failed) toast(`Could not read ${r.failed.id}: ${r.failed.message}`, 'warn', 7000, 'The page shows the plan of the server instead.');
  beat();
  syncFragment();
}

let refreshTimer = 0;
function onChange(ev) {
  for (const w of (ev && ev.what) || []) { if (w === 'traces') tracesView.changed(); else pendingWhat.add(w); }
  // an event that carries the revision the page already holds changes nothing
  if (ev && ev.revision && S.graph && ev.revision === S.graph.revision) return;
  clearTimeout(refreshTimer);
  refreshTimer = setTimeout(refresh, 120);
}

// A connection that stays down is said so: "reconnecting" is for a moment, after that the page tells the
// person what has happened. The browser keeps trying by itself, and the page reads the project again when it works.
const OFFLINE_AFTER = 12000;
let offlineTimer = 0;
let retryT = 0;
let lostSince = 0;

async function onLiveState(state) {
  if (state === 'reconnecting') {
    if (lostSince) {
      // already said offline: the word stays, and the browser's quick retries (each one a line in the console) give way to one try in a while
      if (conn) conn.close();
      clearTimeout(retryT);
      retryT = setTimeout(() => { if (conn && lostSince) conn.reopen(); }, 15000);
      return;
    }
    S.live = state;
    if (!offlineTimer) offlineTimer = setTimeout(() => { offlineTimer = 0; if (S.live === 'reconnecting') { lostSince = Date.now(); S.live = 'offline'; renderLive(); if (S.graph) renderBanners(); } }, OFFLINE_AFTER);
    renderLive();
    return;
  }
  clearTimeout(offlineTimer);
  clearTimeout(retryT);
  offlineTimer = 0;
  const wasLost = lostSince;
  lostSince = 0;
  S.live = state;
  renderLive();
  if (wasLost && S.graph) renderBanners();
  if (state === 'offline') {
    try { await api.ping(); } catch (err) { if (err instanceof api.Unauthorized) showGate(); }
  } else if (state === 'live' && booted) onChange(null);
}

function showGate() {
  $('skeleton').hidden = true;
  if (conn) conn.close();
  clearTimeout(offlineTimer);
  clearTimeout(retryT);
  const g = $('gate');
  if (booted) {
    // the page was working: the server was started again, which makes a new token, or the cookie went
    const lead = g.querySelector('.lead');
    if (lead) lead.textContent = 'This page was reading the project and is not allowed to any more. The server was probably started again: it makes a new token each time.';
  }
  g.hidden = false;
  const b = $('gate-retry');
  if (b && !b.dataset.bound) { b.dataset.bound = '1'; b.addEventListener('click', () => location.reload()); }
}

// ---------------------------------------------------------------------------------------------------------
// keyboard

function isTyping(t) {
  return t && (t.tagName === 'INPUT' || t.tagName === 'TEXTAREA' || t.tagName === 'SELECT' || t.isContentEditable);
}

function currentItem() {
  if (S.sel && S.model.nodes.has(S.sel)) return itemOf(S.sel);
  if (S.sel && S.vis.items.has('ns:' + S.sel)) return 'ns:' + S.sel;
  return S.focus && S.vis.items.has(S.focus) ? S.focus : null;
}

function goItem(id) {
  const it = S.vis.items.get(id);
  if (!it) return;
  if (it.kind === 'node') selectNode(it.n.addr, { center: !gv.visible(id, 80), pulse: true, kbd: true });
  else if (it.kind === 'namespace') { selectNamespace(it.ns.path, { center: false, kbd: true }); if (!gv.visible(id, 80)) gv.centerOn(id); } else { S.focus = id; gv.setFocus(id); if (!gv.visible(id, 80)) gv.centerOn(id); }
}

function navigate(dir) {
  const vis = S.vis, lay = S.lay;
  if (!vis || !vis.items.size) return;
  const cur = currentItem();
  if (!cur) {
    const first = [...lay.pos.entries()].sort((a, b) => a[1].rank - b[1].rank || a[1].y - b[1].y)[0];
    goItem(first[0]);
    return;
  }
  const p = lay.pos.get(cur);
  const cy = (id) => lay.pos.get(id).y + lay.pos.get(id).h / 2;
  let best = null;
  if (dir === 'left' || dir === 'right') {
    const list = vis.edges.filter((e) => (dir === 'left' ? e.b === cur : e.a === cur)).map((e) => (dir === 'left' ? e.a : e.b));
    for (const id of list) if (!best || Math.abs(cy(id) - cy(cur)) < Math.abs(cy(best) - cy(cur))) best = id;
  } else {
    const it = vis.items.get(cur);
    const sib = [...vis.items.values()].filter((o) => o.lane === it.lane && lay.pos.get(o.id).rank === p.rank).sort((a, b) => lay.pos.get(a.id).y - lay.pos.get(b.id).y);
    const i = sib.findIndex((o) => o.id === cur);
    const n = sib[i + (dir === 'up' ? -1 : 1)];
    if (n) best = n.id;
  }
  if (best) goItem(best);
}

// ---------------------------------------------------------------------------------------------------------
// the command palette: what it searches besides the resources, and what it can do

// openRun goes to the Traces section with one run open.
function openRun(id) {
  tracesView.show(id);
  setView('traces');
}

// openFromLapse goes from the Time lapse to a resource in the inventory, as it is now. The film keeps its place (the run and the
// resource that is picked), the browser's Back and a button of the section bar return to it. A resource that a run removed is not there.
function openFromLapse(addr) {
  if (!S.model || !S.model.nodes.has(addr)) { toast(`${addr} is not in the estate any more`, 'info', 4200, 'A run removed it.'); return; }
  S.lapseBack = true;
  pushEntry();
  setView(S.lastResources || 'graph');
  selectNode(addr, { center: true });
}

// pushEntry makes the place that is left an entry of the browser's history, so that Back returns to it.
function pushEntry() {
  if (!S.model) return;
  try {
    writeHash(currentHash());
    history.pushState(null, '', location.href);
  } catch { /* a sandboxed frame keeps no history */ }
}

// showInLapse goes from the history of a resource to the film, at the run that the entry names, with the resource picked. From the
// film's own panel it jumps to that run.
function showInLapse(id, addr) {
  if (S.view !== 'timelapse') pushEntry();
  S.lapseBack = false;
  lapseView.focusRun(id, addr);
  setView('timelapse');
}

// updateLapseBack shows the way back to the film in the section bar while the inventory is open on a resource that the film sent it to.
function updateLapseBack() {
  const b = $('lapse-back');
  if (!b) return;
  const on = S.lapseBack && (S.view === 'graph' || S.view === 'list') && lapseView && lapseView.model;
  b.hidden = !on;
  if (!on) return;
  const i = lapseView.step, n = lapseView.model.steps.length;
  b.querySelector('.lbl').textContent = i > 0 && i < n ? `Back to the time lapse · run ${i}` : 'Back to the time lapse';
}

// openFinding goes to the Discovery section with the filter on one object that a discovery found.
function openFinding(r) {
  setView('discovery');
  discoveryView.setQuery(`discovery:${quoted('discovery', r.d.name)} id:${quoted('id', r.it.id)}`, true);
}

// refreshRuns reads the list of the recorded runs for the palette; a server that has none, or does not answer, leaves it empty.
function refreshRuns() {
  api.traces().then((l) => { S.runs = l.traces || []; palette.refresh(); }, () => {});
}

// applyCommandOf is the command that applies the plan, as the Plans section words it; null for a plan that cannot be applied.
function applyCommandOf(p) {
  if (!p || !p.open) return null;
  return p.status === 'partly-stale' ? p.apply_live || null : p.apply || 'pravo apply ' + p.id;
}

// paletteActions lists what the palette can do now; an action that does not apply to the view is not listed.
function paletteActions() {
  const A = [];
  const res = S.view === 'graph' || S.view === 'list';
  const add = (group, title, keys, run, o = {}) => A.push(Object.assign({ group, title, keys, run }, o));
  const copy = (text, what) => () => copyText(text).then((ok) => { announce(ok ? 'Copied ' + what : 'Could not copy'); toast(ok ? 'Copied ' + what : 'Could not copy', ok ? 'info' : 'error', 2400); });
  const into = (v) => () => setView(v);
  if (!res) add('Go to', 'Go to Inventory', [], into(S.lastResources || 'graph'), { icon: 'stack', words: 'resources graph list' });
  if (S.view !== 'discovery') add('Go to', 'Go to Discovery', ['d'], into('discovery'), { icon: 'radar', words: 'findings unmanaged adopt' });
  if (S.view !== 'policies') add('Go to', 'Go to Policies', ['o'], into('policies'), { icon: 'policy', words: 'rules judge plan versions signed' });
  add('Go to', 'Open the policy studio', S.view === 'policies' ? ['s'] : [], () => { setView('policies'); policiesView.setMode('studio'); }, { icon: 'policy', words: 'try rule draft playground preview plans refuse policy test' });
  if (S.view !== 'traces') add('Go to', 'Go to Traces', ['r'], into('traces'), { icon: 'trace', words: 'runs recorded timeline spans transactions' });
  if (S.view !== 'timelapse') add('Go to', 'Go to Time lapse', ['l'], into('timelapse'), { icon: 'lapse', words: 'history film replay play runs applies over time estate grew' });
  if (S.view !== 'plans') add('Go to', 'Go to Plans', ['p'], into('plans'), { icon: 'file', words: 'stored plans' });
  if (S.view !== 'templates') add('Go to', 'Go to Templates', ['m'], into('templates'), { icon: 'template', words: 'templates catalog blueprints wizard instance new form create' });
  if (S.view !== 'secrets') add('Go to', 'Go to Secrets', ['e'], into('secrets'), { icon: 'key', words: 'secrets vault sealed values passwords tokens credentials keys' });
  const envs = (S.graph && S.graph.project && S.graph.project.environments) || [];
  if (envs.length && S.view !== 'environments') add('Go to', 'Go to Environments', ['v'], into('environments'), { icon: 'flow', words: 'environments ladder promote promotion release dev staging prod stage' });
  for (const name of envs) if (name !== S.graph.project.environment) add('Environments', `Read the environment ${name}`, [], () => switchEnvironment(name), { icon: 'flow', words: 'environment switch open ' + name });
  if (S.view !== 'access') add('Go to', 'Go to State', ['a'], into('access'), { icon: 'lock', words: 'access members readers sealed roles' });
  if (res) {
    if (S.view === 'list') add('View', 'Show the graph', ['g'], into('graph'), { words: 'view' });
    else add('View', 'Show the list', ['g'], into('list'), { words: 'view' });
  }
  if (S.view === 'graph') {
    add('View', 'Fit the graph', ['f'], () => gv.fit(true), { words: 'zoom' });
    add('View', 'Zoom in', ['+'], () => gv.zoomBy(1.25, undefined, undefined, true));
    add('View', 'Zoom out', ['-'], () => gv.zoomBy(0.8, undefined, undefined, true));
    add('View', 'Collapse every group', ['['], () => setAllNamespaces(true), { words: 'close all' });
    add('View', 'Expand every group', [']'], () => setAllNamespaces(false), { words: 'open all' });
    add('View', S.proj ? 'Hide the project' : 'Show the project', ['i'], () => setProject(!S.proj), { words: 'info directory state' });
    add('View', 'Reset the view', ['0'], resetView, { words: 'first view' });
  }
  if (S.finds > 0 && !S.trail.length) add('View', 'Back to where the search began', ['esc'], findBack, { words: 'return undo' });
  if (res && S.sel) add('View', 'Clear the selection', ['esc'], clearSelection, { words: 'deselect' });
  if (res && S.q) add('View', 'Clear the filter', [], () => { $('filter-q').value = ''; setQuery(''); }, { words: 'reset query' });
  add('View', effectiveTheme() === 'dark' ? 'Switch to the light theme' : 'Switch to the dark theme', ['t'], toggleTheme, { words: 'theme dark light mode' });
  add('View', 'Keyboard shortcuts', ['?'], () => sheet.open(), { words: 'help keys' });
  if (S.plan) {
    const p = S.plans.find((x) => x.id === S.plan);
    add('Plans', `Take ${S.plan} off the graph`, [], () => selectPlan(null), { words: 'plan overlay' });
    const cmd = applyCommandOf(p);
    if (cmd) add('Copy', 'Copy the command that applies ' + S.plan, [], copy(cmd, 'the command'), { hint: cmd, words: 'apply plan' });
  }
  if (res && S.sel) add('Copy', 'Copy the address of the selection', [], copy(S.sel, S.sel), { hint: S.sel, words: 'path name' });
  add('Copy', 'Copy pravo plan', [], copy('pravo plan', 'pravo plan'), { hint: 'pravo plan', words: 'command' });
  if (S.discovery && S.discovery.command) add('Copy', 'Copy the discovery command', [], copy(S.discovery.command, 'the discovery command'), { hint: S.discovery.command, words: 'pravo discover run' });
  add('Copy', 'Copy a link to this view', [], () => { syncFragment(); copy(location.href, 'the link')(); }, { words: 'url address share' });
  return A;
}

function paletteSources() {
  return { plans: S.plans, runs: S.runs, discovery: S.discovery, actions: paletteActions() };
}

function onKey(ev) {
  if (ev.defaultPrevented) return;
  const k = ev.key;
  const ns = ev.metaKey || ev.ctrlKey;
  if (palette.isOpen || sheet.isOpen) return;
  if (ns && (k === 'k' || k === 'K')) { ev.preventDefault(); palette.open(); return; }
  if (ev.altKey || ns) return;
  const typing = isTyping(ev.target);
  if (k === 'Escape') {
    if (chatView && chatView.isOpen && !typing) { chatView.close(); return; }
    if (S.view === 'timelapse' && lapseView.sel && !typing) { lapseView.pick(''); return; }
    if ($('app').classList.contains('insp-open')) { closeDrawer(); return; }
    if (S.proj && !S.sel && !typing) { setProject(false); return; }
    if (typing) { ev.target.blur(); return; }
    if (S.reach) { setReach(false); return; }
    // Escape goes back to where a search began, while what the search found is what is selected
    if (S.finds > 0 && S.foundAt && S.sel === S.foundAt && !S.trail.length) { findBack(); return; }
    // Escape zooms out of a namespace that was opened by drilling in, once nothing else is selected
    const top = S.trail[S.trail.length - 1];
    if (top && (!S.sel || S.sel === top.path) && backOut()) return;
    clearSelection();
    return;
  }
  if (typing) return;
  if (k === '/') { ev.preventDefault(); palette.open(); return; }
  if (k === '?') { ev.preventDefault(); sheet.open(); return; }
  if (k === 'c' && chatView && chatView.enabled) { ev.preventDefault(); chatView.toggle(); return; }
  if (k === 't') { toggleTheme(); return; }
  if (k === 'a') { setView(S.view === 'access' ? (S.lastResources || 'graph') : 'access'); return; }
  if (k === 'p') { setView(S.view === 'plans' ? (S.lastResources || 'graph') : 'plans'); return; }
  if (k === 'd') { setView(S.view === 'discovery' ? (S.lastResources || 'graph') : 'discovery'); return; }
  if (k === 'o') { setView(S.view === 'policies' ? (S.lastResources || 'graph') : 'policies'); return; }
  if (k === 'e') { setView(S.view === 'secrets' ? (S.lastResources || 'graph') : 'secrets'); return; }
  if (k === 'm') { setView(S.view === 'templates' ? (S.lastResources || 'graph') : 'templates'); return; }
  if (k === 'b' && board && board.cfg) { ev.preventDefault(); toggleBoard(); return; }
  if (k === 'v' && !$('env-btn').hidden) { ev.preventDefault(); toggleEnvMenu(); return; }
  if (k === 's' && S.view === 'policies') { policiesView.toggleStudio(); return; }
  if (k === 'l') { setView(S.view === 'timelapse' ? (S.lastResources || 'graph') : 'timelapse'); return; }
  if (k === 'r') { setView(S.view === 'traces' ? (S.lastResources || 'graph') : 'traces'); return; }
  if (PAGES.has(S.view)) return; // the keys below are for the resources
  if (k === 'g') { setView(S.view === 'graph' ? 'list' : 'graph'); return; }
  if (S.view !== 'graph') return;
  const onCanvas = ev.target === document.body || ev.target === $('canvas') || ev.target.closest('#canvas');
  // on the board, Backspace or Delete takes the selected thing out of the draft, or marks a node for deletion
  if ((k === 'Backspace' || k === 'Delete') && board && board.on && S.sel && board.deleteKey(S.sel)) { ev.preventDefault(); return; }
  if (k === 'f') { gv.fit(true); return; }
  if (k === 'i') { setProject(!S.proj); return; }
  if (k === '0') { resetView(); return; }
  if (k === '[') { setAllNamespaces(true); return; }
  if (k === ']') { setAllNamespaces(false); return; }
  if (k === '+' || k === '=') { gv.zoomBy(1.25, undefined, undefined, true); return; }
  if (k === '-' || k === '_') { gv.zoomBy(0.8, undefined, undefined, true); return; }
  if (!onCanvas) return;
  if (k === 'ArrowLeft') { ev.preventDefault(); navigate('left'); } else if (k === 'ArrowRight') { ev.preventDefault(); navigate('right'); } else if (k === 'ArrowUp') { ev.preventDefault(); navigate('up'); } else if (k === 'ArrowDown') { ev.preventDefault(); navigate('down'); } else if (k === 'Enter') {
    const id = currentItem();
    const it = id && S.vis.items.get(id);
    if (it && it.kind === 'namespace') { ev.preventDefault(); openNamespace(it.ns.path); } else if (it && it.kind === 'cluster') { ev.preventDefault(); clusterAction(it.id, 'open'); } else if (S.sel && S.model.namespaces.has(S.sel)) { ev.preventDefault(); toggleNamespace(S.sel); } else if (S.sel && S.model.nodes.has(S.sel)) {
      // Enter on a resource: the namespace it sits in, when that has a lane header, is the one to close
      const m = S.model.nodes.get(S.sel).ns;
      if (m && !m.isRoot) { ev.preventDefault(); toggleNamespace(m.path); }
    }
  }
}

// ---------------------------------------------------------------------------------------------------------
// boot

function wire() {
  gv = new GraphView($('canvas'), {
    namespaceOf: (p) => S.model && S.model.namespaces.get(p),
    onSelectNode: (a) => selectNode(a),
    onSelectNamespace: (p) => selectNamespace(p),
    onToggleNamespace: toggleNamespace,
    onOpenNamespace: openNamespace,
    onPlan: openPlan,
    onFacet: (...a) => { if (S.view !== 'timelapse') facetFilter(...a); },
    onCluster: clusterAction,
    onSocket: (addr, field, ev) => { if (board) board.socketMenu(addr, field, null, { x: ev.clientX, y: ev.clientY }); },
    onClear: clearSelection,
    onView: () => viewMoved(),
    onScene: () => viewMoved(),
    onSettled: () => viewMoved(),
  });
  gv.motion = S.motion; // motion=off in the fragment was read before the graph existed
  minimap = new Minimap($('canvas'), gv);
  board = new Board({
    raw: () => S.raw,
    redraw: (o) => redrawBoard(o),
    select: (addr) => { if (addr && S.model.nodes.has(addr)) selectNode(addr, { center: true }); else clearSelection(); },
    selected: () => S.sel,
    toast, announce,
    revision: () => S.raw && S.raw.revision,
    project: () => S.raw && S.raw.project,
    redrawInspector: () => { const n = S.sel && S.model.nodes.get(S.sel); if (n) showInspector(); },
    focusCanvas: () => $('canvas').focus(),
    pulse: (addr) => { const id = itemOf(addr); if (id) gv.flash(new Set([id])); },
    columns: maxRank,
    pad: padBoard,
    ask: (q) => { if (chatView) chatView.ask(q); },
    // where a thing is drawn on the canvas, for the card of a proposal
    boxOf: (addr) => { const id = itemOf(addr); return id && gv ? gv.screenBox(id) : null; },
    // the form of a thing in the inspector, which Ask covers while it is open
    openForm: (addr) => { if (chatView && chatView.isOpen) chatView.close(); if (S.model.nodes.has(addr)) selectNode(addr); },
    proposalChanged: () => { if (chatView) chatView.refreshProposal(); },
  });
  board.mount($('canvas'));
  $('btn-draw').addEventListener('click', () => toggleBoard());
  backBtn = h('button', { type: 'button', class: 'overlay backbtn', hidden: true, on: { click: () => (S.trail.length ? backOut() : findBack()) } },
    svgEl('svg', { class: 'bk-zoom', viewBox: '0 0 16 16', 'aria-hidden': 'true', focusable: 'false' }, svgEl('circle', { cx: 7, cy: 7, r: 4.6 }), svgEl('path', { d: 'M5 7h4M10.6 10.6L14 14' })),
    svgEl('svg', { class: 'bk-back', viewBox: '0 0 16 16', 'aria-hidden': 'true', focusable: 'false' }, svgEl('path', { d: 'M13 8H3.5M7.5 3.5L3 8l4.5 4.5' })),
    h('span', { class: 'bl' }, 'Zoom out'), h('kbd', null, 'esc'));
  $('canvas').append(backBtn);
  pills = new Pills($('pills'), { onRemoveTerm: (raw) => setQueryText(removeTerm(S.q, raw)) });
  list = new ListView($('list-pane'), {
    onFacet: facetFilter,
    onToggle: toggleNamespace,
    onSelectNode: (a) => selectNode(a),
    onSelectNamespace: (p) => selectNamespace(p),
  });
  setGrouped(list.grouped);
  plansList = new Plans($('plans-list'), {
    onView: (id) => selectPlan(id).then(() => setView(S.lastResources || 'graph')),
    onQuery: (q) => { S.plq = q; syncFragment(); },
    // a policy in the detail of a plan: the Policies section opens on it
    onPolicy: (name) => { policiesView.open(name); setView('policies'); },
    // a change in the detail of a plan: the plan is laid over the resources, and the resource is selected
    onChange: (id, addr) => selectPlan(id).then(() => { setView(S.lastResources || 'graph'); selectNode(addr, { center: true }); }),
  });
  accessView = new AccessView($('access-pane'));
  discoveryView = new DiscoveryView($('discovery-pane'), { onQuery: (dq) => { S.dq = dq; syncFragment(); }, canDraw: () => !!(board && board.cfg), onDraw: drawFound });
  policiesView = new PoliciesView($('policies-pane'), { onRoute: () => syncFragment() });
  secretsView = new SecretsView($('secrets-pane'), {
    // a node that reads a secret: the resources open on it
    onNode: (addr) => { setView(S.lastResources || 'graph'); selectNode(addr, { center: true }); },
    // a state that is not sealed: sealing is on the State page
    onState: () => setView('access'),
  });
  environmentsView = new EnvironmentsView($('envs-pane'), { onSwitch: (name) => switchEnvironment(name) });
  lapseView = new TimeLapseView($('timelapse-pane'), { nodes: () => (S.model ? S.model.list : []), revision: () => (S.raw ? S.raw.revision : ''), onRoute: () => syncFragment(), onOpen: (addr) => openFromLapse(addr),
    // the panel follows the run that is shown; while the film is scrubbed or plays, it is drawn once the hand rests
    onPick: () => schedule('lapse-panel', () => { if (S.view === 'timelapse') showInspector(); }),
    related: (addr) => { const n = S.model && S.model.nodes.get(addr); return n ? { deps: n.deps || [], used: n.used || [] } : null; } });
  templatesView = new TemplatesView($('templates-pane'), {
    // an instance: the graph opens on its group
    onNamespace: (path) => { setView(S.lastResources || 'graph'); showNamespace(path); },
    onRoute: () => syncFragment(),
  });
  tracesView = new TracesView($('traces-pane'), { onRoute: () => syncFragment() });
  addEventListener('resize', () => tracesView.resize());
  insp = new Inspector($('insp'), {
    onPlan: (id) => selectPlan(id),
    onFacet: facetFilter,
    fieldMatch: () => fieldMatcher(S.q),
    query: () => S.q,
    onSelectNode: (a) => { if (S.view === 'timelapse') lapseView.pick(a); else selectNode(a, { center: true }); },
    onSelectNamespace: (p) => { if (S.view !== 'timelapse') selectNamespace(p, { center: true }); },
    onAsOf: (what) => {
      if (what === 'prev' || what === 'next') lapseView.along(what);
      else if (what === 'open') openFromLapse(lapseView.sel);
      else lapseView.pick('');
    },
    onLapse: (id, addr) => showInLapse(id, addr),
    onTemplate: (name) => { templatesView.sel = name; templatesView.wizard = false; setView('templates'); },
    onTab: (t) => { if (S.view === 'timelapse') lapseView.setTab(t); else setTab(t); },
    onReach: (a) => { if (S.sel !== a) selectNode(a, {}); setReach(true, true); },
    onToggleNamespace: toggleNamespace,
    onFit: (p) => { const lane = S.lay.lanes.find((l) => l.path === p); if (lane) gv.centerOnBox(lane); else { const id = S.vis.items.get('ns:' + p) ? 'ns:' + p : null; if (id) gv.centerOn(id, 0.9); } if (S.view !== 'graph') setView('graph'); },
    onTour: (name) => startTour(name),
    onError: (m) => toast(m, 'error', 6000),
    nodeTool: (n) => (board && board.on ? board.nodeTool(n) : null),
    announce,
  });
  palette = new Palette($('palette'), {
    announce,
    onPick: (kind, key) => {
      const away = S.view !== 'graph' && S.view !== 'list';
      const there = !away && S.sel === key && (S.view === 'list' || kind === 'namespace' || !!(S.vis && itemOf(key) && gv.visible(itemOf(key), 60)));
      if (!there) pushReturn();
      S.foundAt = key;
      if (PAGES.has(S.view)) setView(S.lastResources || 'graph'); // a resource is found among the resources
      if (kind === 'namespace') {
        const ns = S.model.namespaces.get(key);
        for (const m of chain(ns)) S.collapsed.delete(m.path);
        relayout();
        renderSide();
        selectNamespace(key, { center: true });
      } else selectNode(key, { center: true });
    },
    onGo: (kind, v) => { if (kind === 'plan') openPlan(v); else if (kind === 'run') openRun(v); else openFinding(v); },
    sources: paletteSources,
    onOpen: (on) => { S.palette = on; if (on) refreshRuns(); },
  });
  sheet = new Sheet($('sheet'), { onOpen: () => {} });
  chatView = new ChatView($('chat'), {
    context: () => ({ addr: S.sel && S.model && S.model.nodes.has(S.sel) ? S.sel : '', plan: S.plan || '', view: S.view }),
    isAddr: (a) => !!(S.model && S.model.nodes.has(a)),
    isPlan: (id) => S.plans.some((p) => p.id === id),
    onNode: (a) => { if (S.view !== 'graph' && S.view !== 'list') setView(S.lastResources || 'graph'); selectNode(a, { center: true }); },
    onPlan: openPlan,
    // Ask can draw wherever the page has a board: a proposal opens the board on the graph when it is closed
    board: () => (board && board.cfg ? board.askContext() : null),
    propose: (p) => {
      if (!board || !board.cfg) return Promise.resolve([]);
      if (!board.on) toggleBoard(true, { focus: false });
      return board.propose(p);
    },
    proposalState: (made) => (board ? board.proposalState(made) : 'gone'),
    onToggle: (on) => {
      $('insp').classList.toggle('chat-on', on);
      if (on) $('app').dataset.chat = '1'; else delete $('app').dataset.chat;
      $('ask-btn').setAttribute('aria-pressed', on ? 'true' : 'false');
      showInspector();
      if (on) openDrawer(); else if (!S.sel && !S.proj) closeDrawer();
      if (gv) gv.resize();
    },
  });
  $('ask-btn').addEventListener('click', () => chatView.toggle());

  $('view-graph').addEventListener('click', () => setView('graph'));
  $('view-list').addEventListener('click', () => setView('list'));
  $('sec-inventory').addEventListener('click', () => { if (PAGES.has(S.view)) setView(S.lastResources || 'graph'); });
  $('sec-discovery').addEventListener('click', () => setView('discovery'));
  $('sec-traces').addEventListener('click', () => setView('traces'));
  $('sec-timelapse').addEventListener('click', () => setView('timelapse'));
  $('lapse-back').addEventListener('click', () => { S.lapseBack = false; setView('timelapse'); });
  $('sec-policies').addEventListener('click', () => setView('policies'));
  $('sec-secrets').addEventListener('click', () => setView('secrets'));
  $('env-btn').addEventListener('click', () => toggleEnvMenu());
  $('sec-templates').addEventListener('click', () => setView('templates'));
  $('sec-plans').addEventListener('click', () => setView('plans'));
  $('sec-access').addEventListener('click', () => setView('access'));
  $('search-btn').addEventListener('click', () => palette.open());
  $('help-btn').addEventListener('click', () => sheet.open());
  // the hint of the search says the key that opens it where the person is
  try { if (/Mac|iPhone|iPad/.test(navigator.platform || navigator.userAgent)) $('search-kbd').textContent = '\u2318K'; } catch { /* the hint stays Ctrl K */ }

  $('theme-btn').addEventListener('click', toggleTheme);
  $('btn-fit').addEventListener('click', () => gv.fit(true));
  $('proj-btn').addEventListener('click', () => setProject(!S.proj));
  $('btn-grouped').addEventListener('click', () => { setGrouped(true); });
  $('btn-flat').addEventListener('click', () => { setGrouped(false); });
  $('btn-zin').addEventListener('click', () => gv.zoomBy(1.3, undefined, undefined, true));
  $('btn-zout').addEventListener('click', () => gv.zoomBy(1 / 1.3, undefined, undefined, true));
  $('btn-collapse').addEventListener('click', () => setAllNamespaces(true));
  $('btn-expand').addEventListener('click', () => setAllNamespaces(false));
  $('insp-btn').addEventListener('click', toggleInspector);
  $('insp-close').addEventListener('click', () => { if (chatView && chatView.isOpen) chatView.close(); else closeDrawer(); });
  $('insp-size').addEventListener('click', toggleInspSize);
  document.addEventListener('click', (ev) => {
    const c = ev.target instanceof Element && ev.target.closest('[data-copy]');
    // the check mark is for a copy that worked; a copy that did not shows the cross, as the other copy buttons do
    if (c) copyText(c.dataset.copy).then((ok) => { c.classList.toggle('done', ok); c.classList.toggle('failed', !ok); const i = c.querySelector('.i'); if (i) i.className = 'i ' + (ok ? 'i-check' : 'i-x'); setTimeout(() => { c.classList.remove('done', 'failed'); if (i) i.className = 'i i-copy'; }, 1400); announce(ok ? copiedWhat(c) : 'Could not copy'); });
  });
  initTips();
  // the skip link goes to the graph, or to the list in the list view; it must not write #canvas into the address, which is the view
  const skip = document.querySelector('.skiplink');
  if (skip) skip.addEventListener('click', (ev) => { ev.preventDefault(); if (S.view === 'graph') $('canvas').focus(); else if (S.view === 'access') $('access-pane').focus(); else if (S.view === 'plans') $('plans-pane').focus(); else if (S.view === 'discovery') $('discovery-pane').focus(); else if (S.view === 'traces') $('traces-pane').focus(); else if (S.view === 'policies') $('policies-pane').focus(); else if (S.view === 'secrets') $('secrets-pane').focus(); else if (S.view === 'templates') $('templates-pane').focus(); else if (S.view === 'environments') $('envs-pane').focus(); else if (S.view === 'timelapse') $('timelapse-pane').focus(); else list.scroller.focus(); });
  // the mark at the top left goes back to the start: nothing selected, no filter, the first view (not the address "#/", which would drop the theme and the motion setting too)
  const brand = document.querySelector('.brand');
  if (brand) brand.addEventListener('click', (ev) => {
    ev.preventDefault();
    if (!S.model) return;
    applyExternal(Object.assign(readFragment(), { sel: null, tab: null, q: '', dq: '', plq: '', collapse: [], expand: [], zoom: 'fit', palette: false, help: false }));
    gv.fit(true);
    syncFragment();
  });
  api.onUnauthorized(showGate);
  // a page that is not on screen does not animate (see data-hidden in app.css)
  const vis = () => root.toggleAttribute('data-hidden', document.hidden);
  document.addEventListener('visibilitychange', vis);
  vis();
  $('scrim').addEventListener('click', closeDrawer);
  $('fatal-retry').addEventListener('click', () => location.reload());
  const q = $('filter-q');
  let qt = 0;
  q.addEventListener('input', () => { clearTimeout(qt); qt = setTimeout(() => setQuery(q.value), 120); });
  new QueryMenu(q, q.closest('.filterbox'), { model: () => S.model, change: (v) => { clearTimeout(qt); setQuery(v); } });
  document.addEventListener('keydown', onKey);
  // an entry that a search made says its own picture (popstate); a link that someone pasted or typed has no state (hashchange)
  window.addEventListener('popstate', (ev) => {
    const st = ev.state || {};
    const forward = (st.d || 0) > S.finds;
    S.finds = st.d || 0;
    S.foundAt = null;
    if (!booted || !S.model || st.d === undefined) return;
    applyExternal(readFragment(), st.cam || null);
    // forward again is the search as it was made: what it found is brought to the middle
    if (forward && S.view === 'graph' && S.sel && S.model.nodes.has(S.sel) && itemOf(S.sel)) gv.centerOn(itemOf(S.sel), 0.95);
    // the entry that is reached is where an earlier search landed: Escape goes on back from it, to the one before
    S.foundAt = S.finds > 0 ? S.sel : null;
    updateBack();
    announce(forward ? 'Forward to the search' : S.finds ? 'Back' : 'Back to where the search began');
  });
  window.addEventListener('hashchange', () => {
    if (!booted || (history.state && history.state.d !== undefined)) return;
    S.finds = 0;
    S.foundAt = null;
    applyExternal(readFragment());
    updateBack();
  });
  matchMedia('(prefers-color-scheme: dark)').addEventListener('change', () => applyTheme(S.theme, false));
  // the ages of the plans move on; a list that has the focus is left alone until the focus goes
  setInterval(() => { if (S.graph) { renderStatus(); if (!$('plans-list').contains(document.activeElement)) renderPlans(); } }, 30000);
}

// applyExternal brings the view in line with a fragment that someone else wrote (a pasted link).
function applyExternal(f, cam = null) {
  const want = wantedPlan(f);
  // a link that names a plan that the state does not hold: said, as it is when the page opens with it
  if (f.plan && f.plan !== 'none' && !S.plans.some((p) => p.id === f.plan)) toast(`${f.plan} is not stored`, 'warn', 7000, 'The link names a plan that the state does not hold.');
  if (want !== S.plan) {
    // another plan is laid over the graph first; the rest of the link is applied to that picture
    selectPlan(want).then(() => applyView(f, cam));
    return;
  }
  applyView(f, cam);
}

function applyView(f, cam = null) {
  if (f.theme && f.theme !== S.theme) applyTheme(f.theme, false);
  applyMotion(f.motion);
  const collapsedBefore = [...S.collapsed].sort().join('|') + '#' + [...S.clusters.keys()].sort().join('|');
  const nss = S.model.namespaces;
  const base = new Set(S.auto);
  for (const x of f.collapse) { if (x === 'all') for (const m of nss.values()) { if (!m.isRoot) base.add(m.path); } else if (nss.has(x)) base.add(x); }
  S.clusters = new Map();
  for (const x of f.expand) { if (x === 'all') base.clear(); else if (x.startsWith('c:')) S.clusters.set(x, CLUSTER_CAP); else if (nss.has(x)) for (const m of chain(nss.get(x))) base.delete(m.path); }
  S.collapsed = base;
  S.trail = [];
  updateBack();
  S.q = f.q;
  S.dq = f.dq;
  discoveryView.setQuery(f.dq);
  S.plq = f.plq;
  plansList.setQuery(f.plq);
  tracesView.setRoute(f);
  lapseView.setRoute(f);
  policiesView.setRoute(f);
  templatesView.setRoute(f);
  $('filter-q').value = f.q;
  S.tab = f.tab;
  const sel = f.sel && (S.model.nodes.has(f.sel) || nss.has(f.sel)) ? f.sel : null;
  revealSel(f, sel);
  const collapsedAfter = [...S.collapsed].sort().join('|') + '#' + [...S.clusters.keys()].sort().join('|');
  if (collapsedBefore !== collapsedAfter) relayout();
  renderSide();
  applyMatch();
  if (f.view !== S.view) setView(f.view);
  else if (S.view === 'traces') tracesView.open();
  else if (S.view === 'timelapse') lapseView.open();
  S.sel = sel;
  S.reach = false;
  applySelection(false);
  showInspector();
  list.setSelected(sel, false);
  if (S.view === 'list') renderList();
  // the camera follows the link: a resource is brought into view at a scale that can be read, a link that
  // changes which namespaces are open shows the whole picture, and zoom= is a scale
  if (S.view === 'graph') {
    const zoom = parseFloat(f.zoom);
    const id = sel && S.model.nodes.has(sel) ? itemOf(sel) : null;
    // a return from a search puts the camera where the entry kept it
    if (cam) {
      gv.setView({ x: gv.size.w / 2 - cam.cx * cam.k, y: gv.size.h / 2 - cam.cy * cam.k, k: cam.k }, true);
      gv.userMoved = !!cam.moved;
    } else if (zoom > 0 && isFinite(zoom)) {
      if (id) { const p = S.lay.pos.get(id); gv.userMoved = true; gv.setView({ x: gv.size.w / 2 - (p.x + p.w / 2) * zoom, y: gv.size.h / 2 - (p.y + p.h / 2) * zoom, k: zoom }, true); } else { gv.fit(false); gv.zoomBy(zoom / gv.view.k, undefined, undefined, true); }
    } else if (id) {
      if (gv.view.k < 0.8 || !gv.visible(id, 60)) gv.centerOn(id, 0.95);
    } else if (sel && S.model.namespaces.has(sel)) {
      const lane = S.lay.lanes.find((l) => l.path === sel);
      const box = lane || (S.lay.pos.get('ns:' + sel));
      if (box && !boxVisible(box)) gv.centerOnBox(box);
    } else if (collapsedBefore !== collapsedAfter) gv.fit(true);
  }
  if (f.palette && !palette.isOpen) palette.open(f.pq);
  if (f.help && !sheet.isOpen) sheet.open();
}

async function boot() {
  const frag = readFragment();
  applyMotion(frag.motion);
  if (/[?&]mock=/.test(location.search)) {
    try { await import('../dev/mock.js'); } catch (err) { console.error('the mock shim did not load', err); }
  }
  wire();
  applyTheme(frag.theme || (root.getAttribute('data-theme') || null), false);
  if (!frag.theme && root.getAttribute('data-theme')) S.theme = root.getAttribute('data-theme');
  $('st-note').dataset.addr = location.host || '127.0.0.1';
  renderLive();
  $('filter-q').value = frag.q;
  await load(frag);
  renderDiscoveryTab();
  renderPoliciesTab();
  renderSecretsTab();
  renderEnvButton();
  chatView.init().then((on) => { $('ask-btn').hidden = !on; });
  board.load().then((cfg) => {
    $('btn-draw').hidden = !cfg;
    if (cfg && cfg.apply) {
      $('st-note').textContent = 'apply on · localhost only';
      $('st-note').dataset.tip = 'The drawing board can save a drawing, plan it, and apply a plan of the saved files that it showed.\nIt is served on the loopback interface only.';
    } else if (cfg && cfg.edit) {
      $('st-note').textContent = 'edit on · localhost only';
      $('st-note').dataset.tip = 'The drawing board can save a drawing and plan it. It applies nothing.\nIt is served on the loopback interface only.';
    }
    // the fragment as the page opened: it is written again once the first view is drawn, before the board is on
    if (cfg && frag.draw) toggleBoard(true);
  });
}

async function load(frag) {
  let r;
  try { r = await fetchAll(frag.plan || undefined); } catch (err) {
    $('skeleton').hidden = true;
    if (err instanceof api.Unauthorized) showGate();
    else {
      const gone = err instanceof api.Unreachable;
      $('fatal-msg').textContent = gone ? 'The server did not answer.' : String(err.message || err);
      $('fatal-fine').textContent = gone ? 'pravo serve may have stopped. Start it again and open the address that it prints.' : 'The server is still running. Fix what the message says and try again: the page reads the project afresh.';
      $('fatal').hidden = false;
    }
    return;
  }
  gv.resize();
  S.autoSize = { w: gv.size.w, h: gv.size.h };
  S.raw = r.raw;
  S.plans = r.plans;
  S.access = r.access;
  S.discovery = r.discovery;
  S.policies = r.policies;
  S.secrets = r.secrets;
  S.templates = r.templates;
  S.environments = r.environments;
  S.plan = r.plan;
  S.overlay = r.overlay;
  setModel(shown(r.raw), frag);
  S.view = frag.view;
  S.q = frag.q;
  S.dq = frag.dq;
  discoveryView.setQuery(frag.dq);
  S.plq = frag.plq;
  plansList.setQuery(frag.plq);
  tracesView.setRoute(frag);
  lapseView.setRoute(frag);
  policiesView.setRoute(frag);
  templatesView.setRoute(frag);
  S.tab = frag.tab;
  S.zoom = frag.zoom;
  const sel = frag.sel && (S.model.nodes.has(frag.sel) || S.model.namespaces.has(frag.sel)) ? frag.sel : null;
  revealSel(frag, sel);
  S.sel = sel;
  $('skeleton').hidden = true;
  $('app').dataset.view = S.view;
  renderHeader();
  renderBanners();
  renderLegend();
  renderPlans();
  if (r.gone) toast(`${r.gone} is not stored`, 'warn', 7000, 'The link names a plan that the state does not hold.');
  if (r.failed) toast(`Could not read ${r.failed.id}: ${r.failed.message}`, 'warn', 7000, 'The page shows the plan of the server instead.');
  palette.setModel(S.model);
  $('empty').hidden = S.model.list.length > 0;
  $('app').classList.toggle('is-empty', S.model.list.length === 0);
  // The inspector is given its room before the picture is laid out and framed: on a wide screen its column
  // narrows the graph, on a narrow one the drawer does. Opened after the fit, the graph would stay framed for
  // the full width, as the canvas is the same size at the end of the frame and no resize is seen.
  $('app').dataset.sel = sel ? '1' : '';
  if (sel) openDrawer();
  gv.resize();
  relayout({ animate: false, intro: true, draw: false });
  const zoom = parseFloat(S.zoom);
  if (zoom > 0 && isFinite(zoom)) {
    const id = sel && S.model.nodes.has(sel) ? itemOf(sel) : null;
    if (id) { const p = S.lay.pos.get(id); gv.userMoved = true; gv.setView({ x: gv.size.w / 2 - (p.x + p.w / 2) * zoom, y: gv.size.h / 2 - (p.y + p.h / 2) * zoom, k: zoom }, false); } else { gv.fit(false); gv.zoomBy(zoom / gv.view.k); }
  } else gv.fit(false);
  setView(S.view);
  renderSide();
  showInspector();
  if (sel) {
    const isNode = S.model.nodes.has(sel);
    list.setSelected(sel, false);
    // a deep link to a resource shows it at a scale that can be read: when the whole picture does not do that, the camera goes to the resource
    if (S.view === 'graph' && isNode && !(zoom > 0) && (gv.view.k < 0.8 || !gv.visible(itemOf(sel), 60))) gv.centerOn(itemOf(sel), 0.95, false);
    openDrawer();
  }
  minimapDraw();
  // a page that was reloaded in the middle of a trail of searches still has the entries behind it
  S.finds = (history.state && history.state.d) || 0;
  updateBack();
  booted = true;
  conn = api.events(onChange, onLiveState);
  if (frag.palette) palette.open(frag.pq);
  if (frag.help) sheet.open();
  if (/[?&](mock|debug)=/.test(location.search)) window.__pravo = { S, gv, pills, plansList, list, accessView, discoveryView, tracesView, policiesView, secretsView, templatesView, environmentsView, lapseView, insp, palette, chatView, relayout, selectNode, selectNamespace, toggleNamespace, clusterAction, setQueryText, setView, refresh, toast, applyExternal, readFragment, resetView, selectPlan };
  beat();
  root.dataset.ready = '1';
}

boot();
