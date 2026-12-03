// What authors wrote for the people who read the estate: notes, the README, reasons and the terms of the glossary. The
// server sends plain text; this file draws it as elements and never as markup, so a note can hold nothing that runs. The
// subset is paragraphs, lists, headings, `code`, [text](https://link), a bare https link, [[address]] (a link to a node or
// a group) and the terms of the glossary, which get a dotted underline and one line on hover.

import { h } from './util.js';

// the words of Pravo that a newcomer meets in the viewer; the glossary of the specification adds its own and may replace these
export const BUILTIN_TERMS = {
  drift: 'The real object changed outside Pravo.',
  orphan: 'Recorded in the state, and no longer declared in the specification.',
  sealed: 'Encrypted, so that only the members of the access list can read it.',
  reach: 'Everything that depends on a resource, directly or not.',
};

const INLINE = /(`[^`\n]+`)|\[\[([^\]\n]+)\]\]|\[([^\]\n]+)\]\((https?:\/\/[^\s)]+)\)|(https?:\/\/[^\s<>)"'`]+[^\s<>)"'`.,;:!?])/g;

function termRx(terms) {
  const list = Object.keys(terms || {}).filter(Boolean).sort((a, b) => b.length - a.length);
  if (!list.length) return null;
  const esc = list.map((t) => t.replace(/[.*+?^${}()|[\]\\]/g, '\\$&'));
  return new RegExp(`(?<![\\w-])(${esc.join('|')})(?![\\w-])`, 'gi');
}

// ctx: {terms: {term: sentence}, nodes: Map of addresses, namespaces: Map of paths}. Both maps are optional.
function words(text, ctx, out) {
  const rx = ctx.termRx;
  if (!rx || !text) { out.push(text); return; }
  rx.lastIndex = 0;
  let last = 0, m;
  while ((m = rx.exec(text))) {
    if (m.index > last) out.push(text.slice(last, m.index));
    const def = ctx.termsLower.get(m[1].toLowerCase());
    out.push(h('span', { class: 'term', tabindex: '0', 'data-def': def, role: 'note' }, m[1]));
    last = m.index + m[1].length;
  }
  if (last < text.length) out.push(text.slice(last));
}

export function inline(text, ctx = {}) {
  const out = [];
  let last = 0, m;
  INLINE.lastIndex = 0;
  while ((m = INLINE.exec(text))) {
    if (m.index > last) words(text.slice(last, m.index), ctx, out);
    if (m[1]) out.push(h('code', null, m[1].slice(1, -1)));
    else if (m[2]) {
      const a = m[2].trim();
      if (ctx.nodes && ctx.nodes.has(a)) out.push(h('button', { type: 'button', class: 'ref nref', 'data-goto': a }, a));
      else if (ctx.namespaces && ctx.namespaces.has(a)) out.push(h('button', { type: 'button', class: 'ref nref', 'data-gons': a }, a));
      else out.push(h('span', { class: 'ref gone', title: 'No resource or group has this address' }, a));
    } else if (m[3]) out.push(h('a', { href: m[4], target: '_blank', rel: 'noopener noreferrer', class: 'xlink' }, m[3]));
    else out.push(h('a', { href: m[5], target: '_blank', rel: 'noopener noreferrer', class: 'xlink' }, m[5]));
    last = m.index + m[0].length;
  }
  if (last < text.length) words(text.slice(last), ctx, out);
  return out;
}

// makeCtx prepares what inline needs: the terms of the page (built in and the specification's) and the nodes it can link.
export function makeCtx(model) {
  const terms = Object.assign({}, BUILTIN_TERMS, model && model.graph && model.graph.project && model.graph.project.glossary || {});
  return { terms, termRx: termRx(terms), termsLower: new Map(Object.entries(terms).map(([k, v]) => [k.toLowerCase(), v])), nodes: model && model.nodes, namespaces: model && model.namespaces };
}

// noteBody draws the text of a note.
export function noteBody(text, ctx) {
  const root = h('div', { class: 'nbody' });
  const lines = String(text || '').replace(/\r/g, '').split('\n');
  let para = [], list = null, fence = null;
  const flush = () => {
    if (para.length) root.append(h('p', null, inline(para.join(' '), ctx)));
    para = [];
    if (list) { root.append(h('ul', null, list.map((t) => h('li', null, inline(t, ctx))))); list = null; }
  };
  for (const raw of lines) {
    const line = raw.replace(/\s+$/, '');
    if (fence) {
      if (/^```/.test(line)) { root.append(h('pre', { class: 'ncode' }, fence.join('\n'))); fence = null; } else fence.push(raw);
      continue;
    }
    if (/^```/.test(line)) { flush(); fence = []; continue; }
    if (!line.trim()) { flush(); continue; }
    const head = /^(#{1,4})\s+(.*)$/.exec(line);
    if (head) { flush(); root.append(h('h4', { class: 'nh' }, inline(head[2], ctx))); continue; }
    const item = /^\s*[-*]\s+(.*)$/.exec(line);
    if (item) {
      if (para.length) { root.append(h('p', null, inline(para.join(' '), ctx))); para = []; }
      (list = list || []).push(item[1]);
      continue;
    }
    if (list) { flush(); }
    para.push(line.trim());
  }
  if (fence) root.append(h('pre', { class: 'ncode' }, fence.join('\n')));
  flush();
  return root;
}

// linkify draws a reason or a comment: its https links are links, the rest is text. It is for a line that someone typed
// into a command, so it takes no other markup.
export function linkify(text, ctx) {
  const out = [];
  const rx = /(https?:\/\/[^\s<>)"'`]+[^\s<>)"'`.,;:!?])/g;
  let last = 0, m;
  while ((m = rx.exec(text))) {
    if (m.index > last) words(text.slice(last, m.index), ctx || {}, out);
    out.push(h('a', { href: m[1], target: '_blank', rel: 'noopener noreferrer', class: 'xlink' }, shortLink(m[1])));
    last = m.index + m[0].length;
  }
  if (last < text.length) words(text.slice(last), ctx || {}, out);
  return out;
}

// shortLink is a link as a reader wants it: a pull request or an issue as "#412", else the host and the end of the path.
function shortLink(url) {
  try {
    const u = new URL(url);
    const pr = /\/(?:pull|issues|merge_requests)\/(\d+)\/?$/.exec(u.pathname);
    if (pr) return '#' + pr[1];
    const path = u.pathname.replace(/\/$/, '');
    return u.host + (path.length > 24 ? '/…' + path.slice(-20) : path);
  } catch (e) {
    return url;
  }
}

// about draws the About section of a node or a group: the note, and the owner and the runbook when the author gave them.
export function aboutSection(a, ctx, title = 'About') {
  if (!a) return null;
  const meta = [];
  if (a.owner) meta.push(h('span', null, h('b', null, 'Owner'), a.owner));
  if (a.runbook) meta.push(h('span', null, h('b', null, 'Runbook'), /^https?:\/\//.test(a.runbook) ? h('a', { href: a.runbook, target: '_blank', rel: 'noopener noreferrer', class: 'xlink' }, shortLink(a.runbook)) : a.runbook));
  return h('section', { class: 'sec about' },
    h('h3', { class: 'h' }, title),
    a.text ? noteBody(a.text, ctx) : null,
    meta.length ? h('div', { class: 'ameta' }, meta) : null);
}

// warnOf is the warning of the author of a node ($about.warn) while a plan changes it, "" otherwise. A plan that only reads the node,
// or finds nothing to change, has nothing to warn about.
export function warnOf(about, node) {
  if (!about || !about.warn || !node || !node.action) return '';
  return node.action === 'no-op' || node.action === 'read' ? '' : about.warn;
}

// stripNotes are the warnings that the plan strip lists: those of the nodes that the plan changes. The plan is either one of the
// stored plans (stored, which the graph carries as graphPlan when it is laid over it) or a plan that the server was started with,
// from a file (fromFile, which the graph carries as its plan and which has no id).
export function stripNotes(stored, fromFile, graphPlan) {
  if (stored) return graphPlan && graphPlan.id === stored.id ? graphPlan.notes || null : null;
  return fromFile && fromFile.notes || null;
}
