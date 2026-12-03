'use strict';
// Generates fixtures/graph.groups.json: 12 groups at the top level with 5 groups in each, a few resources in each of those,
// notes on a third of the groups and of the resources. It stands for the real estate where the first view is a row of cards that are too small to read: the
// test of what a card says when its name is not legible. Deterministic. Run: node gen-groups.js

const fs = require('fs');
const path = require('path');
const { iso, rng, Builder } = require('./gen-lib');

const rand = rng(20261203);
const int = (lo, hi) => lo + Math.floor(rand() * (hi - lo + 1));
const NAMES = ['accounts', 'alerts', 'analytics', 'archive', 'audit', 'auth', 'backups', 'batch', 'billing', 'cache', 'catalog', 'cdn', 'checkout', 'ci', 'compliance', 'console',
  'crypto', 'data', 'dns', 'edge', 'events', 'export', 'feeds', 'finance', 'fraud', 'gateway', 'growth', 'identity', 'images', 'import', 'inbox', 'ingest', 'jobs', 'keys',
  'ledger', 'logs', 'mail', 'media', 'metrics', 'mobile', 'network', 'notify', 'orders', 'partners', 'payments', 'platform', 'pricing', 'queues', 'reports', 'search',
  'security', 'sessions', 'shipping', 'storage', 'streams', 'support', 'tenants', 'tracing', 'users', 'vault', 'warehouse', 'web', 'workers', 'zones'];
const NOTES = ['The services customers use.', 'Owned by payments.', 'Everything that leaves the building.', 'Deploys go through staging first.', 'Takes card payments. Every order passes through it.'];
const TYPES = ['aws_s3_bucket', 'aws_sqs_queue', 'aws_iam_role', 'aws_lambda_function', 'aws_cloudwatch_log_group'];

const b = new Builder();
const notes = new Map();
const TOPS = NAMES.slice(0, 12);
TOPS.forEach((top, ti) => {
  b.ref(top, { file: 'main.cue', line: 10 + ti, col: 1, end_line: 12 + ti });
  if (ti % 2 === 0) notes.set(top, { summary: NOTES[ti % NOTES.length], text: NOTES[ti % NOTES.length] });
  for (let si = 0; si < 5; si++) {
    const i = ti * 5 + si, sub = NAMES[12 + (i % (NAMES.length - 12))] + (i >= NAMES.length - 12 ? '_' + Math.floor(i / (NAMES.length - 12)) : '');
    const ns = `${top}.${sub}`;
    const count = int(3, 6);
    for (let k = 0; k < count; k++) {
      const t = TYPES[(i + k) % TYPES.length];
      const n = b.add(`${ns}.${t.replace(/^aws_/, '')}_${k}`, t, { source: { file: `${top}.cue`, line: 4 + k * 6, col: 2, end_line: 9 + k * 6 }, revision: int(1, 9) });
      if (k === 0 && i % 3 === 0) n.note = NOTES[i % NOTES.length];
      if (k > 0) b.dep(`${ns}.${TYPES[(i + k - 1) % TYPES.length].replace(/^aws_/, '')}_${k - 1}`, n.addr);
    }
    b.ref(ns, { file: `${top}.cue`, line: 2 + si, col: 1, end_line: 3 + si });
    if (i % 3 === 1) notes.set(ns, { summary: NOTES[i % NOTES.length], text: NOTES[i % NOTES.length] });
  }
});
const g = b.graph({
  revision: 'r-groups-5d1a0c77',
  project: {
    dir: '/srv/infra/groups', package: 'groups', version: '0.9.0-dev',
    state: { location: 's3://acme-state/groups', backend: 's3', lineage: '2f7a1c3e-9b4d-4e61-8a05-7d3c1b2a9f10', format: 3, records: b.nodes.length, locks: 0 },
    providers: [{ local: 'aws', source: 'registry.opentofu.org/hashicorp/aws', version: '5.61.0' }],
    loaded_at: iso(0),
  },
  outputs: [],
});
for (const ns of g.namespaces) if (notes.has(ns.path)) ns.about = notes.get(ns.path);
fs.writeFileSync(path.join(__dirname, 'fixtures', 'graph.groups.json'), JSON.stringify(g) + '\n');
console.log('groups', g.nodes.length, 'nodes', g.edges.length, 'edges', g.namespaces.length, 'namespaces');

// timelapse.groups.json: sixty runs that wrote the groups estate, the size of a real one (278 resources in 60 groups), with a reason,
// a chapter and a signature on some of them, and a few changes, a removal and a move late on. Deterministic.
{
  const { H } = require('./gen-lib');
  const managed = g.nodes.filter((n) => n.mode === 'managed').map((n) => n.addr);
  const ch = (addr, action) => ({ addr, namespace: addr.includes('.') ? addr.slice(0, addr.lastIndexOf('.')) : '', action });
  const steps = [];
  const per = Math.ceil(managed.length / 44);
  for (let k = 0; k * per < managed.length; k++) steps.push({ kind: 'apply', changes: managed.slice(k * per, (k + 1) * per).map((a) => ch(a, 'add')) });
  const later = [['change', 3], ['change', 1], ['replace', 2], ['change', 6], ['remove', 1], ['change', 2], ['move', 1], ['change', 4], ['change', 1], ['change', 9], ['add', 3], ['change', 2], ['change', 5], ['replace', 1], ['change', 1], ['change', 2]];
  later.forEach(([action, n], k) => steps.push({ kind: k % 5 === 4 ? 'destroy' : 'apply', changes: Array.from({ length: n }, (_, j) => ch(managed[(k * 17 + j * 5) % managed.length], action)) }));
  const out = steps.map((s, k) => ({
    id: (0x1000 + k * 7919).toString(16).padStart(16, '0'), kind: s.kind, status: 'applied', time: iso((steps.length - k) * 7 * H + (k % 5) * 20 * 60 * 1000),
    actor: k % 3 === 0 ? 'github-apply' : 'marcin', command: 'pravo apply', changes: s.changes,
    ...(k % 4 === 0 ? { reason: k === 0 ? '[Foundations] The first estate' : 'Roll out ' + s.changes[0].addr.split('.')[0] } : {}),
    ...(k === 0 ? { git_revision: '4c35d83a1b' } : {}),
    ...(k === steps.length - 3 ? { status: 'failed', git_revision: '3c1667ea1934c67acd164f8e7c296fdefca75ecb-dirty', reason: 'harebellhq/infra@3c1667ea1934c67acd164f8e7c296fdefca75ecb', actor: 'github-apply' } : {}),
  }));
  fs.writeFileSync(path.join(__dirname, 'fixtures', 'timelapse.groups.json'), JSON.stringify({ version: 1, revision: g.revision, steps: out }) + '\n');
  console.log('timelapse groups', out.length, 'runs');
}
