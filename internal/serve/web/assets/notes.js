// What authors wrote for the people who read the estate: notes, the README, reasons and the terms of the glossary. The
// server sends plain text; this file draws it as elements and never as markup, so a note can hold nothing that runs. The
// subset is paragraphs, bulleted and numbered lists, simple pipe tables, headings, quotes, code fences, **bold**, *italic*,
// `code`, [text](https://link), a bare https link, [[address]] (a link to a node or a group) and the terms of the glossary,
// which get a dotted underline and one line on hover. Raw HTML and images are not in it: they are text.

import { h } from './util.js';

// the words of Pravo that a newcomer meets in the viewer; the glossary of the specification adds its own and may replace these
export const BUILTIN_TERMS = {
  drift: 'The real object changed outside Pravo.',
  orphan: 'Recorded in the state, and no longer declared in the specification.',
  sealed: 'Encrypted, so that only the members of the access list can read it.',
  reach: 'Everything that depends on a resource, directly or not.',
};

// one alternative for each kind of mark: `code`, [[address]], [text](https://link), a bare https link, **bold** or __bold__,
// *italic* or _italic_ (the single marks need a space or a boundary around them, so that random_pet and 2 * 3 stay as they are)
const INLINE = /(`[^`\n]+`)|\[\[([^\]\n]+)\]\]|\[([^\]\n]+)\]\((https?:\/\/[^\s)]+)\)|(https?:\/\/[^\s<>)"'`]+[^\s<>)"'`.,;:!?])|\*\*(?=\S)([^*\n]+?)(?<=\S)\*\*|(?<![\w_])__(?=\S)([^_\n]+?)(?<=\S)__(?![\w_])|(?<![\w*])\*(?![\s*])([^*\n]+?)(?<![\s*])\*(?![\w*])|(?<![\w_])_(?![\s_])([^_\n]+?)(?<![\s_])_(?![\w_])/g;

// inlineTokens splits a line into its marks: {t: 'text'|'code'|'ref'|'link'|'strong'|'em', ...}. It is the whole of what the
// viewer takes from the Markdown of a line, and it makes no element.
export function inlineTokens(text) {
  const out = [];
  let last = 0, m;
  const rx = new RegExp(INLINE.source, 'g');
  while ((m = rx.exec(text))) {
    if (m.index > last) out.push({ t: 'text', text: text.slice(last, m.index) });
    if (m[1]) out.push({ t: 'code', text: m[1].slice(1, -1) });
    else if (m[2]) out.push({ t: 'ref', text: m[2].trim() });
    else if (m[3]) out.push({ t: 'link', text: m[3], href: m[4] });
    else if (m[5]) out.push({ t: 'link', text: m[5], href: m[5] });
    else if (m[6] !== undefined || m[7] !== undefined) out.push({ t: 'strong', text: m[6] !== undefined ? m[6] : m[7] });
    else out.push({ t: 'em', text: m[8] !== undefined ? m[8] : m[9] });
    last = m.index + m[0].length;
  }
  if (last < text.length) out.push({ t: 'text', text: text.slice(last) });
  return out;
}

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
  for (const k of inlineTokens(text)) {
    if (k.t === 'text') words(k.text, ctx, out);
    else if (k.t === 'code') out.push(h('code', null, k.text));
    else if (k.t === 'strong') out.push(h('strong', null, inline(k.text, ctx)));
    else if (k.t === 'em') out.push(h('em', null, inline(k.text, ctx)));
    else if (k.t === 'link') out.push(h('a', { href: k.href, target: '_blank', rel: 'noopener noreferrer', class: 'xlink' }, k.text));
    else {
      const a = k.text;
      if (ctx.nodes && ctx.nodes.has(a)) out.push(h('button', { type: 'button', class: 'ref nref', 'data-goto': a }, a));
      else if (ctx.namespaces && ctx.namespaces.has(a)) out.push(h('button', { type: 'button', class: 'ref nref', 'data-gons': a }, a));
      else out.push(h('span', { class: 'ref gone', title: 'No resource or group has this address' }, a));
    }
  }
  return out;
}

// makeCtx prepares what inline needs: the terms of the page (built in and the specification's) and the nodes it can link.
export function makeCtx(model) {
  const terms = Object.assign({}, BUILTIN_TERMS, model && model.graph && model.graph.project && model.graph.project.glossary || {});
  return { terms, termRx: termRx(terms), termsLower: new Map(Object.entries(terms).map(([k, v]) => [k.toLowerCase(), v])), nodes: model && model.nodes, namespaces: model && model.namespaces };
}

const TABLE_RULE = /^\s*\|?\s*:?-{1,}:?\s*(\|\s*:?-{1,}:?\s*)+\|?\s*$|^\s*\|\s*:?-{1,}:?\s*\|\s*$/;

// cells splits a row of a table into its cells: the pipes at the ends are not cells, and \| is a pipe in a cell.
function cells(line) {
  let t = line.trim();
  if (t.startsWith('|')) t = t.slice(1);
  if (t.endsWith('|') && !t.endsWith('\\|')) t = t.slice(0, -1);
  return t.split(/(?<!\\)\|/).map((c) => c.replace(/\\\|/g, '|').trim());
}

// parseNote reads the text of a note into blocks: {t: 'p', text}, {t: 'h', text}, {t: 'ul'|'ol', items: [text]},
// {t: 'table', head: [text], rows: [[text]]}, {t: 'quote', text}, {t: 'code', text} and {t: 'hr'}. It is the whole of the Markdown
// that a block takes, and it makes no element. A line that no block takes is a line of a paragraph.
export function parseNote(text) {
  const lines = String(text || '').replace(/\r/g, '').split('\n');
  const out = [];
  let para = [], list = null, quote = [], fence = null;
  const flush = () => {
    if (para.length) out.push({ t: 'p', text: para.join(' ') });
    para = [];
    if (list) out.push(list);
    list = null;
    if (quote.length) out.push({ t: 'quote', text: quote.join(' ') });
    quote = [];
  };
  for (let i = 0; i < lines.length; i++) {
    const raw = lines[i];
    const line = raw.replace(/\s+$/, '');
    if (fence) {
      if (/^```/.test(line)) { out.push({ t: 'code', text: fence.join('\n') }); fence = null; } else fence.push(raw);
      continue;
    }
    if (/^```/.test(line)) { flush(); fence = []; continue; }
    if (!line.trim()) { flush(); continue; }
    const head = /^(#{1,4})\s+(.*)$/.exec(line);
    if (head) { flush(); out.push({ t: 'h', text: head[2] }); continue; }
    if (/^\s*([-*_])(\s*\1){2,}\s*$/.test(line)) { flush(); out.push({ t: 'hr' }); continue; }
    // a table: a row with a pipe, and under it the rule that names the columns
    if (line.includes('|') && i + 1 < lines.length && TABLE_RULE.test(lines[i + 1]) && cells(line).length > 1) {
      flush();
      const head = cells(line), rows = [];
      i += 2;
      while (i < lines.length && lines[i].trim() && lines[i].includes('|')) { rows.push(cells(lines[i])); i++; }
      i--;
      out.push({ t: 'table', head, rows });
      continue;
    }
    const q = /^\s*>\s?(.*)$/.exec(line);
    if (q) {
      if (para.length || list) flush();
      quote.push(q[1].trim());
      continue;
    }
    const item = /^\s*([-*+]|\d+[.)])\s+(.*)$/.exec(line);
    if (item) {
      const t = /\d/.test(item[1]) ? 'ol' : 'ul';
      if (para.length) { out.push({ t: 'p', text: para.join(' ') }); para = []; }
      if (quote.length) { out.push({ t: 'quote', text: quote.join(' ') }); quote = []; }
      if (list && list.t !== t) { out.push(list); list = null; }
      (list = list || { t, items: [] }).items.push(item[2]);
      continue;
    }
    if (list || quote.length) flush();
    para.push(line.trim());
  }
  if (fence) out.push({ t: 'code', text: fence.join('\n') });
  flush();
  return out;
}

// noteBody draws the text of a note.
export function noteBody(text, ctx) {
  const root = h('div', { class: 'nbody' });
  for (const b of parseNote(text)) {
    if (b.t === 'p') root.append(h('p', null, inline(b.text, ctx)));
    else if (b.t === 'h') root.append(h('h4', { class: 'nh' }, inline(b.text, ctx)));
    else if (b.t === 'ul' || b.t === 'ol') root.append(h(b.t, null, b.items.map((t) => h('li', null, inline(t, ctx)))));
    else if (b.t === 'quote') root.append(h('blockquote', { class: 'nq' }, inline(b.text, ctx)));
    else if (b.t === 'code') root.append(h('pre', { class: 'ncode' }, b.text));
    else if (b.t === 'hr') root.append(h('hr', { class: 'nhr' }));
    else if (b.t === 'table') {
      root.append(h('div', { class: 'ntw' }, h('table', { class: 'ntable' },
        h('thead', null, h('tr', null, b.head.map((c) => h('th', null, inline(c, ctx))))),
        h('tbody', null, b.rows.map((r) => h('tr', null, b.head.map((_, i) => h('td', null, inline(r[i] || '', ctx)))))))));
    }
  }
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
