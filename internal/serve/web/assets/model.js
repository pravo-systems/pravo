// The graph held by the page: indexes over the answer of /api/graph, the items that are visible for a
// given set of collapsed namespaces and open clusters, and the diff of two graphs. No DOM.

import { G, FIT, fitScale, padX, layout } from './layout.js';
import { setProviders } from './provider.js';

export const CLUSTER_MIN = 8;
export const CLUSTER_CAP = 200;

// isOut says that a node is an output of the root. An output is not a resource: it has no record, and the counts
// of resources, of the chips and of the namespaces leave it out.
export const isOut = (n) => n.mode === 'output';
// isEnv says that a node is an environment variable that the project reads. It is built in, like an output, and has no provider.
export const isEnv = (n) => n.type === 'env' || n.type === 'secret_env';
// isSecret says that a node is a secret of the sealed state that the project reads, or the number of its version. It is built in too, has no
// provider and no record, and is read when a command runs. Its value is never on the page.
export const isSecret = (n) => !n.provider && (n.type === 'secret' || n.type === 'secret_version');

// tabsOf lists the tabs of the inspector that a node can ever fill, so that none of them is an empty room. An output has a
// value and a declaration. An ephemeral resource, a call and a variable are evaluated when a command runs and no transaction
// writes them: no history, and no change in a plan. A call has no attributes, a variable and a secret a declaration that
// is the same for all of them, so only an ephemeral resource has a schema to show. A secret keeps its versions in the History.
export function tabsOf(n, hasPlan) {
  if (isOut(n)) return ['state', 'source'];
  if (isSecret(n)) return ['state', 'source', 'history'];
  if (isEnv(n) || n.mode === 'call') return ['state', 'source'];
  if (n.mode === 'ephemeral') return ['state', 'source', 'schema'];
  return hasPlan ? ['state', 'source', 'schema', 'history', 'change'] : ['state', 'source', 'schema', 'history'];
}

const collator = new Intl.Collator('en', { numeric: true, sensitivity: 'base' });
export const natural = (a, b) => collator.compare(a, b);

const CHANGING = new Set(['create', 'update', 'replace', 'delete', 'move', 'import']);
export const isChange = (a) => CHANGING.has(a);

// n counts the resources of a namespace, out its outputs
const zero = () => ({ n: 0, out: 0, plan: 0, create: 0, update: 0, replace: 0, delete: 0, read: 0, drifted: 0, gone: 0, sensitive: 0, locked: 0, orphan: 0, spec: 0, managed: 0, decl: 0 });

// FILTERS match a node; the key is the value of filter= in the fragment. The outputs chip and the sensitive one match outputs; the others match resources only.
export const FILTERS = {
  resources: (n) => n.mode === 'managed',
  data: (n) => n.mode === 'data',
  ephemeral: (n) => n.mode === 'ephemeral' && !isSecret(n),
  plan: (n) => !isOut(n) && !!n.action && n.action !== 'no-op',
  drifted: (n) => !isOut(n) && !!(n.drifted || n.gone),
  sensitive: (n) => n.sensitive > 0,
  orphans: (n) => !isOut(n) && n.presence === 'state',
  declared: (n) => !isOut(n) && n.presence === 'spec',
  outputs: (n) => isOut(n),
  env: (n) => !isOut(n) && isEnv(n),
  secret: (n) => !isOut(n) && isSecret(n),
};

// The counts that a sealed record leaves out: its attributes and its marks are not read, so a zero beside sealed
// records says nothing, and the page shows a dash for it. A count above zero is shown: it is at least that many.
const SEALED_COUNTS = new Set(['drifted', 'sensitive']);
export const notCounted = (counts, key) => counts.sealed > 0 && counts[key] === 0 && SEALED_COUNTS.has(key);

// buildModel indexes a graph. plans are the stored plans (the answer of /api/plans), which the badges on the
// nodes name by id.
export function buildModel(graph, plans) {
  const g = graph;
  const nodes = new Map();
  const list = [];
  // when the specification does not load every node is "state only": that says nothing about any one node
  const specError = !!(g.project && g.project.spec_error);
  // an output has no provider: it must not take a look from the providers
  setProviders((g.nodes || []).filter((n) => n.mode !== 'output'), g.project);
  for (const raw of g.nodes || []) {
    const n = Object.assign({}, raw, { deps: [], used: [], sensitive: raw.sensitive || 0 });
    if (specError) n.presence = 'both';
    nodes.set(n.addr, n);
    list.push(n);
  }
  const root = { path: '', parent: null, name: '', depth: -1, kids: [], nodes: [], total: 0, agg: zero(), isRoot: true };
  const namespaces = new Map([['', root]]);
  for (const m of g.namespaces || []) namespaces.set(m.path, Object.assign({}, m, { kids: [], nodes: [], total: m.resources || 0, agg: zero() }));
  // a node whose namespace the list left out still gets a place
  for (const n of list) {
    const p = n.namespace || '';
    if (!namespaces.has(p)) namespaces.set(p, { path: p, parent: '', name: p, depth: 0, kids: [], nodes: [], total: 0, agg: zero() });
  }
  for (const m of namespaces.values()) {
    if (m.isRoot) continue;
    const parent = namespaces.get(m.parent || '') || root;
    m.up = parent;
    parent.kids.push(m);
  }
  const setDepth = (m, d) => { m.depth = d; for (const k of m.kids) setDepth(k, d + 1); };
  for (const k of root.kids) setDepth(k, 0);
  for (const n of list) {
    n.ns = namespaces.get(n.namespace || '') || root;
    n.ns.nodes.push(n);
  }
  const edges = [];
  for (const e of g.edges || []) {
    const a = nodes.get(e.dependency), b = nodes.get(e.dependent);
    if (!a || !b || a === b) continue;
    // a wire that the board offers is drawn, and is no dependency yet
    if (e.offer) { edges.push({ a: a.addr, b: b.addr, offer: true }); continue; }
    a.used.push(b.addr);
    b.deps.push(a.addr);
    edges.push({ a: a.addr, b: b.addr });
  }
  const nout = list.filter(isOut).length;
  const nenv = list.filter((n) => !isOut(n) && (isEnv(n) || isSecret(n))).length;
  // All is the resources: what the state records and what a plan counts. Outputs, environment variables and secrets are not resources, and their chips count them.
  const counts = { all: list.length - nout - nenv, resources: 0, data: 0, ephemeral: 0, plan: 0, drifted: 0, sensitive: 0, orphans: 0, declared: 0, outputs: 0, env: 0, secret: 0, sealed: 0 };
  for (const n of list) {
    for (const k of Object.keys(FILTERS)) if (FILTERS[k](n)) counts[k]++;
    if (n.sealed) counts.sealed++;
  }
  // aggregates, bottom-up
  const add = (agg, n) => {
    if (isOut(n)) { agg.out++; return; }
    agg.n++;
    if (n.action && n.action !== 'no-op') agg.plan++;
    if (n.action === 'create') agg.create++;
    else if (n.action === 'update') agg.update++;
    else if (n.action === 'replace') agg.replace++;
    else if (n.action === 'delete') agg.delete++;
    else if (n.action === 'read') agg.read++;
    if (n.drifted) agg.drifted++;
    if (n.gone) agg.gone++;
    if (n.sensitive > 0) agg.sensitive++;
    if (n.locked) agg.locked++;
    if (n.presence === 'state') agg.orphan++;
    if (n.presence === 'spec') agg.spec++;
    // the resources that an apply creates, and of them the ones it has not created yet: the marker of a group
    if (n.mode === 'managed') { agg.managed++; if (n.presence === 'spec') agg.decl++; }
  };
  const sum = (m) => {
    m.kids.sort((p, q) => natural(p.name, q.name));
    m.nodes.sort((p, q) => natural(p.name, q.name));
    for (const n of m.nodes) add(m.agg, n);
    for (const k of m.kids) {
      sum(k);
      for (const key of Object.keys(m.agg)) m.agg[key] += k.agg[key];
    }
    m.total = m.agg.n;
  };
  sum(root);
  const planned = list.filter((n) => n.action).length;
  const stored = plans || [];
  return {
    graph: g, nodes, list, namespaces, root, edges, counts, planned, hasPlan: !!g.plan, specError, nres: counts.all, nout,
    plans: stored, planById: new Map(stored.map((p) => [p.id, p])), authors: new Map(stored.map((p) => [p.id, p.author])),
  };
}

// descendants calls fn for every node below a namespace.
export function eachNode(ns, fn) {
  for (const n of ns.nodes) fn(n);
  for (const k of ns.kids) eachNode(k, fn);
}

// ancestors of a namespace, from the root's child down to the namespace itself.
export function chain(ns) {
  const out = [];
  for (let m = ns; m && !m.isRoot; m = m.up) out.unshift(m);
  return out;
}

export const isUnder = (ns, path) => { for (let m = ns; m; m = m.up) if (m.path === path) return true; return false; };

// ---- items ----

export const clusterId = (modPath, n) => 'c:' + modPath + '|' + n.mode + '|' + n.type;

function groupsOf(ns) {
  const groups = new Map();
  for (const n of ns.nodes) {
    // a thing on the drawing board is never folded into a group of its siblings: it is being worked on
    const k = n.draft ? 'draft|' + n.addr : n.mode + '|' + n.type;
    let a = groups.get(k);
    if (!a) groups.set(k, (a = []));
    a.push(n);
  }
  return groups;
}

// a card for a namespace or a group is taller when it has room for two rows of cells
export const CELLS_ROW = 18;
export const CELLS_MAX = 36;
export const cardHeight = (n, noted) => (n > CELLS_ROW ? G.MH2 : G.MH) + (noted ? G.CAP : 0);
// the caption of a resource is the first sentence of its note, which its card shows in place of the type; an output, an
// environment variable and a secret are drawn without a type, and keep the mark of the note
export const captionOf = (n) => (n.note && !isOut(n) && !isEnv(n) && !isSecret(n) ? n.note : '');
export const nodeHeight = (n) => (captionOf(n) ? G.HN : G.H);

const aggOf = (nodes) => { const a = zero(); for (const n of nodes) { a.n++; if (isOut(n)) a.out++; if (n.action && n.action !== 'no-op') a.plan++; if (n.action === 'create') a.create++; else if (n.action === 'update') a.update++; else if (n.action === 'replace') a.replace++; else if (n.action === 'delete') a.delete++; else if (n.action === 'read') a.read++; if (n.drifted) a.drifted++; if (n.gone) a.gone++; if (n.sensitive > 0) a.sensitive++; if (n.locked) a.locked++; if (n.presence === 'state') a.orphan++; if (n.presence === 'spec') a.spec++; if (n.mode === 'managed') { a.managed++; if (n.presence === 'spec') a.decl++; } } return a; };

// buildItems computes what is visible: the lane tree for the layout, the items, the merged edges and, for
// every node, the item that stands for it.
//   collapsed: Set of namespace paths shown as one item
//   clusters:  Map cluster id -> number of members shown (an entry means the cluster is open)
export function buildItems(model, collapsed, clusters) {
  const items = new Map();
  const rep = new Map();
  const order = [];
  const put = (it) => { items.set(it.id, it); order.push(it); return it; };

  function walk(ns, lane) {
    for (const [k, grp] of groupsOf(ns)) {
      const cid = 'c:' + ns.path + '|' + k;
      if (grp.length >= CLUSTER_MIN) {
        const lim = clusters.get(cid);
        if (lim === undefined) {
          const it = put({ id: cid, kind: 'cluster', type: grp[0].type, mode: grp[0].mode, members: grp, ns, agg: aggOf(grp), w: G.CW, h: cardHeight(grp.length), lane: ns.path });
          lane.items.push(it.id);
          for (const n of grp) rep.set(n.addr, it.id);
          continue;
        }
        const shown = Math.min(lim, grp.length);
        for (let i = 0; i < shown; i++) {
          const n = grp[i];
          const it = put({ id: 'n:' + n.addr, kind: 'node', n, w: G.W, h: nodeHeight(n), lane: ns.path, cluster: cid });
          lane.items.push(it.id);
          rep.set(n.addr, it.id);
        }
        const ctl = put({ id: 'x:' + cid, kind: 'ctl', cluster: cid, type: grp[0].type, mode: grp[0].mode, total: grp.length, shown, w: G.CW, h: G.CTL, lane: ns.path, with: shown ? 'n:' + grp[0].addr : '' });
        lane.items.push(ctl.id);
        for (let i = shown; i < grp.length; i++) rep.set(grp[i].addr, ctl.id);
        continue;
      }
      for (const n of grp) {
        const it = put({ id: 'n:' + n.addr, kind: 'node', n, w: G.W, h: nodeHeight(n), lane: ns.path });
        lane.items.push(it.id);
        rep.set(n.addr, it.id);
      }
    }
    for (const cm of ns.kids) {
      if (collapsed.has(cm.path)) {
        const it = put({ id: 'ns:' + cm.path, kind: 'namespace', ns: cm, agg: cm.agg, w: G.CW, h: cardHeight(cm.agg.n, !!(cm.about && cm.about.summary)), lane: ns.path });
        lane.items.push(it.id);
        eachNode(cm, (n) => rep.set(n.addr, it.id));
      } else {
        const sub = { path: cm.path, label: cm.name, ns: cm, items: [], sub: [] };
        lane.sub.push(sub);
        walk(cm, sub);
      }
    }
  }
  const root = { path: '', label: '', ns: model.root, items: [], sub: [] };
  walk(model.root, root);

  const merged = new Map();
  for (const e of model.edges) {
    const a = rep.get(e.a), b = rep.get(e.b);
    if (!a || !b || a === b) continue;
    const k = a + '>' + b + (e.offer ? '~' : '');
    const m = merged.get(k);
    if (m) m.n++;
    else merged.set(k, e.offer ? { key: k, a, b, n: 1, offer: true } : { key: k, a, b, n: 1 });
  }
  return { root, items, order, rep, edges: [...merged.values()] };
}

// countItems is buildItems without the work: how many items a set of collapsed namespaces leaves.
export function countItems(model, collapsed, clusters) {
  const memo = new Map();
  function direct(ns) {
    let c = 0;
    for (const [k, grp] of groupsOf(ns)) {
      const lim = clusters.get('c:' + ns.path + '|' + k);
      if (grp.length >= CLUSTER_MIN) c += lim === undefined ? 1 : Math.min(lim, grp.length) + 1;
      else c += grp.length;
    }
    return c;
  }
  function count(ns) {
    let c = direct(ns);
    for (const k of ns.kids) c += collapsed.has(k.path) ? 1 : count(k);
    memo.set(ns.path, c);
    return c;
  }
  return { total: count(model.root), memo };
}

// ---- the first view ----
//
// firstView chooses which namespaces are open when the page loads. The aim is a picture that can be read at
// once: at the fit zoom the text is at least about 11 pixels high, and no more items are on the canvas than
// a person takes in (the budget, which grows with the area of the canvas: about 75 at 1440 by 900).
//
// The policy goes level by level, breadth first. It starts with every namespace closed (a card each) and
// walks the closed namespaces that are in view, those whose parents are open, in this order: first the ones
// that the plan, the drift, a filter or the selection touch, then the larger before the smaller. A namespace
// opens when the picture that follows still fits (a trial layout, bounds only) at a zoom of at least minK
// and within the budget; a namespace that does not fit stays a card, and so does everything below it. When a
// level is done the namespaces that its openings revealed are the next level. A namespace opened by the
// selection (must) is open whatever it costs. The result is the set of closed namespaces.
//
//   o.width, o.height  the canvas in pixels
//   o.minK             the least fit zoom (0.8 makes a 14 px name 11 px)
//   o.budget           the most items
//   o.touched          Set of namespace paths that deserve to open first
//   o.must             Set of namespace paths that open at any price
export const budgetFor = (w, h) => Math.min(220, Math.max(40, Math.round((w * h) / 8500)));

export function firstView(model, clusters, o = {}) {
  const width = o.width > 0 ? o.width : 780, height = o.height > 0 ? o.height : 820;
  const minK = o.minK === undefined ? 0.8 : o.minK;
  const budget = o.budget || budgetFor(width, height);
  const touched = o.touched || new Set();
  const must = o.must || new Set();
  const fit = { w: width - padX(width) * 2, h: height - FIT.padTop - FIT.padBottom };
  const collapsed = new Set();
  for (const m of model.namespaces.values()) if (!m.isRoot) collapsed.add(m.path);
  for (const p of must) { const m = model.namespaces.get(p); if (m) for (const c of chain(m)) collapsed.delete(c.path); }

  let trials = 0, lastK = 0;
  const measure = () => {
    const count = countItems(model, collapsed, clusters).total;
    if (count > budget) return false;
    trials++;
    const vis = buildItems(model, collapsed, clusters);
    const lay = layout({ root: vis.root, items: vis.items, edges: vis.edges, aspect: fit.w / fit.h, fit, route: false, sweeps: 0 });
    lastK = fitScale(lay.bounds, width, height, 99);
    return lastK >= minK;
  };
  measure();
  const failed = new Set();
  for (let level = 0; level < 12; level++) {
    const cands = [];
    for (const m of model.namespaces.values()) {
      if (m.isRoot || !collapsed.has(m.path) || failed.has(m.path) || (!m.total && !m.agg.out)) continue;
      if (m.up && !m.up.isRoot && collapsed.has(m.up.path)) continue;
      cands.push(m);
    }
    if (!cands.length) break;
    // peers (the same depth, the same size, the same number of namespaces inside) open together or not at all,
    // so that three regions of one shape do not end as one deep and two shallow; what is touched goes alone
    const groups = new Map();
    for (const m of cands) {
      const key = touched.has(m.path) ? 't|' + m.path : [m.depth, m.total, m.kids.length].join('|');
      let g = groups.get(key);
      if (!g) groups.set(key, (g = { size: m.total, touched: touched.has(m.path), nss: [] }));
      g.nss.push(m);
    }
    const order = [...groups.values()].sort((a, b) => (b.touched - a.touched) || b.size - a.size || natural(a.nss[0].path, b.nss[0].path));
    let opened = 0;
    for (const g of order) {
      for (const m of g.nss) collapsed.delete(m.path);
      if (measure()) opened++;
      else for (const m of g.nss) { collapsed.add(m.path); failed.add(m.path); }
      if (trials > 160) break;
    }
    if (!opened || trials > 160) break;
  }
  measure();
  return { collapsed, k: lastK, items: countItems(model, collapsed, clusters).total, trials, budget };
}

// touchedNamespaces is the set of namespace paths that hold a node for which pred is true.
export function touchedNamespaces(model, pred) {
  const out = new Set();
  for (const n of model.list) if (pred(n)) for (let m = n.ns; m && !m.isRoot; m = m.up) { if (out.has(m.path)) break; out.add(m.path); }
  return out;
}

// cellsOf turns nodes into at most max cells, in order; a cell that stands for several nodes takes the most
// telling state among them. States, most telling first: delete, replace, update, create, gone, drifted,
// read (and move, import), sensitive, plain.
const CELL_ORDER = ['delete', 'replace', 'update', 'create', 'gone', 'drift', 'read', 'sens', 'plain'];
export function cellState(n) {
  const a = n.action;
  if (a === 'delete') return 'delete';
  if (a === 'replace') return 'replace';
  if (a === 'update') return 'update';
  if (a === 'create') return 'create';
  if (n.gone) return 'gone';
  if (n.drifted) return 'drift';
  if (a === 'read' || a === 'move' || a === 'import') return 'read';
  if (n.sensitive > 0) return 'sens';
  return 'plain';
}
export function cellsOf(nodes, max = CELLS_MAX) {
  const per = Math.max(1, Math.ceil(nodes.length / max));
  const out = [];
  for (let i = 0; i < nodes.length; i += per) {
    let best = 8;
    for (let j = i; j < Math.min(nodes.length, i + per); j++) best = Math.min(best, CELL_ORDER.indexOf(cellState(nodes[j])));
    out.push(CELL_ORDER[best]);
  }
  return out;
}

// reveal opens whatever hides a node: collapsed namespaces above it and the cluster it sits in.
export function reveal(model, addr, collapsed, clusters) {
  const n = model.nodes.get(addr);
  if (!n) return false;
  let changed = false;
  for (const m of chain(n.ns)) if (collapsed.delete(m.path)) changed = true;
  const same = n.ns.nodes.filter((x) => x.mode === n.mode && x.type === n.type);
  if (same.length >= CLUSTER_MIN) {
    const cid = clusterId(n.ns.path, n);
    const lim = clusters.get(cid);
    const idx = same.indexOf(n);
    if (lim === undefined) { clusters.set(cid, idx < CLUSTER_CAP ? CLUSTER_CAP : Infinity); changed = true; }
    else if (idx >= lim) { clusters.set(cid, Infinity); changed = true; }
  }
  return changed;
}

// ---- search ----

// fuzzy scores a subsequence match of q in text; -1 when it does not match. cs are the matched positions.
export function fuzzy(q, text) {
  if (!q) return { score: 0, cs: [] };
  const t = text.toLowerCase();
  let ti = 0, score = 0, run = 0;
  const cs = [];
  for (let qi = 0; qi < q.length; qi++) {
    const ch = q[qi];
    const at = t.indexOf(ch, ti);
    if (at < 0) return null;
    const boundary = at === 0 || '._-/ '.includes(t[at - 1]);
    if (at === ti && qi > 0) run++; else run = 0;
    score += 1 + run * 2 + (boundary ? 4 : 0) - Math.min(at - ti, 6) * 0.15;
    cs.push(at);
    ti = at + 1;
  }
  const sub = t.indexOf(q);
  if (sub >= 0) score += 10 + (sub === 0 ? 6 : 0);
  return { score: score - t.length * 0.02, cs };
}

// ---- diff of two graphs ----

const FIELDS = ['action', 'drifted', 'gone', 'locked', 'sealed', 'sensitive', 'revision', 'presence', 'overlap'];
export function diffModels(a, b) {
  const added = [], removed = [], changed = [];
  for (const [addr, n] of b.nodes) {
    const o = a.nodes.get(addr);
    if (!o) { added.push(addr); continue; }
    if (FIELDS.some((f) => (o[f] || 0) !== (n[f] || 0)) || (o.plans || []).join() !== (n.plans || []).join()) changed.push(addr);
  }
  for (const addr of a.nodes.keys()) if (!b.nodes.has(addr)) removed.push(addr);
  const edgeKey = (m) => m.edges.length + ':' + m.edges.map((e) => e.a + '>' + e.b).sort().join('|');
  return { added, removed, changed, edges: edgeKey(a) !== edgeKey(b), n: added.length + removed.length + changed.length };
}

// ---- walking the graph ----

// closure returns the set of addresses reached from start along deps (up) or used (down), start excluded.
export function closure(model, start, dir) {
  const out = new Set();
  const stack = [start];
  while (stack.length) {
    const n = model.nodes.get(stack.pop());
    if (!n) continue;
    for (const a of dir === 'up' ? n.deps : n.used) if (!out.has(a)) { out.add(a); stack.push(a); }
  }
  out.delete(start);
  return out;
}
