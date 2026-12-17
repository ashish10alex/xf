// The dependency graph page (ADR 0047): hjkl move along a column and to
// the next one, preferring an action joined to the selected one; a
// selection lights its lineage; expanding adds only what is left out and
// keeps it in view; the finder has the keys while open; an edge
// runs through its bends; the title says what the view shows.

import { test, beforeEach } from 'node:test';
import assert from 'node:assert/strict';
import { GR, move, findKey, depGraphKey, focusOn, backTo, sameView, expand, lineage } from '../assets/graph.js';
import { edgePath, viewTitle, crumb, colourOf, schemasOf, geometry, showAround, placeView, NODE_W, NODE_H, COL_W, ROW_H, MAX_W, GAP } from '../assets/graph-view.js';

const n = (name, col, row) => ({ id: 'p.d.' + name, name, label: 'd.' + name, col, row });

beforeEach(() => {
  // raw ─► stg ─► orders; other sits by stg, joined to nothing.
  GR.g = {
    nodes: [n('raw', 0, 1), n('stg', 1, 2), n('other', 1, 0), n('orders', 2, 1)],
    edges: [{ up: 'p.d.raw', down: 'p.d.stg' }, { up: 'p.d.stg', down: 'p.d.orders' }],
    cols: 3, rows: 3, assertions: 0,
  };
  GR.view = { base: { kind: 'table', root: 'p.d.stg' }, clicked: [] };
  GR.sel = 'p.d.raw';
  GR.pan = null;
  GR.find = null;
  GR.back = [];
  GR.schema = null;
  GR.assertions = false;
  GR.index = { tags: [] };
});

test('l goes to the joined action in the next column, not the nearer one', () => {
  move(1, 0);
  assert.equal(GR.sel, 'p.d.stg'); // other (row 0) is as near raw (row 1), but not joined
  move(1, 0);
  assert.equal(GR.sel, 'p.d.orders');
  move(1, 0);
  assert.equal(GR.sel, 'p.d.orders', 'no column further right');
  move(-1, 0);
  assert.equal(GR.sel, 'p.d.stg');
});

test('j and k go down and up the column, stopping at its ends', () => {
  GR.sel = 'p.d.stg';
  depGraphKey('k');
  assert.equal(GR.sel, 'p.d.other');
  depGraphKey('k');
  assert.equal(GR.sel, 'p.d.other');
  depGraphKey('j');
  assert.equal(GR.sel, 'p.d.stg');
});

test('with nothing selected, a move selects the root', () => {
  GR.sel = '';
  move(0, 1);
  assert.equal(GR.sel, 'p.d.stg');
});

test('the finder takes the keys while open: the arrows move in its list, esc closes it', () => {
  GR.find = { query: 'ord', items: [{ id: 'p.d.orders', kind: 'table' }, { id: 'p.d.stg_orders', kind: 'view' }], cursor: 0, total: 9, badKind: '', loading: false };
  depGraphKey('j');
  assert.equal(GR.sel, 'p.d.raw', 'j is the box\'s while the finder is open');
  assert.equal(findKey('down'), true);
  assert.equal(findKey('down'), true);
  assert.equal(GR.find.cursor, 1, 'stops at the end');
  assert.equal(findKey('x'), false, 'typing is the box\'s');
  depGraphKey('esc');
  assert.equal(GR.find, null);
});

test('esc closes the columns, then unselects', () => {
  GR.schema = { id: 'p.d.raw' };
  depGraphKey('esc');
  assert.equal(GR.schema, null);
  assert.equal(GR.sel, 'p.d.raw');
  depGraphKey('esc');
  assert.equal(GR.sel, '');
});

test('an edge runs from the right of what is read, along each bend, to the left of its reader', () => {
  const d = edgePath({ col: 0, row: 0 }, { col: 2, row: 1 }, [{ col: 1, row: 0.5 }]);
  const y = (r) => r * ROW_H + NODE_H / 2;
  assert.ok(d.startsWith(`M${NODE_W},${y(0)} C`), d);
  assert.ok(d.includes(` L${COL_W + NODE_W},${y(0.5)}`), d);
  assert.ok(d.endsWith(`${2 * COL_W - 2},${y(1)}`), d);
});

test('the title says what the view shows', () => {
  assert.equal(viewTitle(GR.view, GR.g), 'stg: what it reads and what reads it');
  assert.equal(viewTitle({ base: { kind: 'up', root: 'p.d.orders' }, clicked: ['p.d.x'] }, GR.g), 'everything upstream of orders · +1 opened');
  assert.equal(viewTitle({ base: { kind: 'tag', tag: 'daily' }, clicked: [] }, GR.g), 'tag daily and what it reads');
  assert.equal(viewTitle({ base: { kind: 'full' }, clicked: [] }, GR.g), 'the whole project');
});

test('the columns panel filters as pane 2\'s columns tab does: name or description, and type', async () => {
  const { filterColumns } = await import('../assets/state.js');
  const fields = [
    { name: 'order_id', type: 'STRING', description: '' },
    { name: 'amount', type: 'NUMERIC', description: 'order total' },
    { name: 'placed_at', type: 'TIMESTAMP', description: '' },
  ];
  assert.deepEqual(filterColumns(fields, 'order', '').map((f) => f.name), ['order_id', 'amount']);
  // A name matching comes before a description matching, whatever the schema's order.
  assert.deepEqual(filterColumns([...fields].reverse(), 'order', '').map((f) => f.name), ['order_id', 'amount']);
  assert.deepEqual(filterColumns(fields, '', 'time').map((f) => f.name), ['placed_at']);
  assert.equal(filterColumns(fields, '  ', '').length, 3);
});

test('each dataset gets a distinct colour and keeps it across views', () => {
  assert.equal(colourOf('mart'), colourOf('mart'));
  assert.match(colourOf(''), /var\(--/);
  // Names whose 31-multiplier hashes collide mod 10 still get distinct colours.
  const all = ['JLR_DL_EDW_PLO_RAW_ACCESS', 'JLR_DL_EDW_VISTA_RAW_ACCESS', 'z_aalex'];
  const full = { schemas: all, nodes: all.map((schema, i) => ({ id: 'p.' + schema + '.t' + i, schema })) };
  const picked = all.map((s) => colourOf(s, schemasOf(full)));
  assert.equal(new Set(picked).size, 3, 'all three datasets have distinct colours: ' + picked.join(', '));
  // A smaller view carrying the project's full schemas list keeps each dataset's colour.
  const sub = { schemas: all, nodes: [{ id: 'p.z_aalex.t', schema: 'z_aalex' }] };
  assert.equal(colourOf('z_aalex', schemasOf(sub)), picked[2]);
  // Without g.schemas, schemasOf derives the sorted datasets from g.nodes.
  const fallback = { nodes: all.map((schema, i) => ({ id: 'p.' + schema + '.t' + i, schema })) };
  assert.deepEqual(schemasOf(fallback), all);
  assert.equal(new Set(all.map((s) => colourOf(s, schemasOf(fallback)))).size, 3);
});

test('boxes widen to the longest name, all alike, up to a cap', () => {
  const cw = { name: 7, sub: 6 };
  const short = geometry(GR.g, 'p.d.stg', cw);
  assert.equal(short.w, NODE_W, 'short names keep the narrowest box');
  assert.equal(short.col, NODE_W + GAP);
  const long = 'x'.repeat(40);
  GR.g.nodes.push(n(long, 0, 3));
  const g = geometry(GR.g, 'p.d.stg', cw);
  assert.ok(g.w >= 40 * 7 + 20 && g.w < MAX_W, String(g.w));
  assert.ok(g.nameFits(false) >= 40, 'the long name fits whole');
  const asRoot = geometry(GR.g, 'p.d.' + long, cw);
  assert.ok(asRoot.w > g.w && asRoot.nameFits(true) >= 40, 'the root leaves room for its label');
  GR.g.nodes.push(n('y'.repeat(200), 0, 4));
  const capped = geometry(GR.g, '', cw);
  assert.equal(capped.w, MAX_W);
  assert.ok(capped.nameFits(false) < 200, 'a longer name still is cut');
});

test('focus on the view already shown keeps no copy of it, so back goes somewhere', () => {
  focusOn('p.d.stg');
  assert.equal(GR.back.length, 0);
  assert.equal(GR.sel, 'p.d.stg');
});

test('the trail goes back to any view before, forgetting those after', () => {
  const v = (root) => ({ base: { kind: 'table', root }, clicked: [] });
  GR.back = [{ base: { kind: 'full' }, clicked: [] }, v('p.d.raw'), v('p.d.orders')];
  backTo(1);
  assert.ok(sameView(GR.view, v('p.d.raw')));
  assert.equal(GR.back.length, 1);
  assert.equal(crumb(GR.back[0]), 'whole project');
  assert.equal(crumb({ base: { kind: 'up', root: 'p.d.orders' }, clicked: ['x'] }), '‹ orders +1');
});

test('the lineage is everything read and everything reading, directly or not', () => {
  const { up, down } = lineage(GR.g, 'p.d.stg');
  assert.deepEqual([...up], ['p.d.raw']);
  assert.deepEqual([...down], ['p.d.orders']);
  const r = lineage(GR.g, 'p.d.orders');
  assert.deepEqual([...r.up].sort(), ['p.d.raw', 'p.d.stg']);
  assert.equal(r.down.size, 0);
  assert.equal(lineage(GR.g, 'p.d.other').up.size, 0, 'joined to nothing');
});

test('expand with nothing left out keeps the view; in the whole project it focuses', () => {
  expand('p.d.orders'); // no moreUp or moreDown
  assert.equal(GR.back.length, 0);
  assert.equal(GR.view.clicked.length, 0);
  assert.equal(GR.sel, 'p.d.orders');
  GR.g.nodes.find((x) => x.id === 'p.d.raw').moreUp = 2;
  expand('p.d.raw');
  assert.deepEqual(GR.view.clicked, ['p.d.raw']);
  assert.equal(GR.back.length, 1, 'back undoes an expand');
  GR.view = { base: { kind: 'full' }, clicked: [] };
  GR.back = [];
  expand('p.d.stg');
  assert.ok(sameView(GR.view, { base: { kind: 'table', root: 'p.d.stg' }, clicked: [] }));
});

test('after an expand, the action and its neighbours are brought into view, moving as little as it can', () => {
  const geo = { w: NODE_W, col: COL_W };
  const box = { width: 2000, height: 1000 };
  // In view already: nothing moves.
  let p = { x: 50, y: 50, k: 1 };
  showAround(GR.g.nodes.find((x) => x.id === 'p.d.stg'), GR.g, geo, p, box);
  assert.deepEqual(p, { x: 50, y: 50, k: 1 });
  // raw (column 0) off the left edge: it pans right just enough.
  p = { x: -100, y: 50, k: 1 };
  showAround(GR.g.nodes.find((x) => x.id === 'p.d.stg'), GR.g, geo, p, box);
  assert.equal(p.x, 24);
  assert.equal(p.k, 1);
  // Too wide for the box: it zooms out to fit, not below 0.35.
  p = { x: 0, y: 0, k: 1 };
  showAround(GR.g.nodes.find((x) => x.id === 'p.d.stg'), GR.g, geo, p, { width: 500, height: 1000 });
  assert.ok(p.k < 1 && p.k >= 0.35, 'zoomed out to ' + p.k);
});

test('a late effect holding the graph before a new view does not fit, so the new view is fitted to its own size', () => {
  const geo = { w: NODE_W, col: COL_W };
  const box = { width: 1000, height: 600 };
  const old = { nodes: GR.g.nodes, edges: GR.g.edges, cols: 40, rows: 40, assertions: 0 }; // a big whole project
  const p = { x: 0, y: 0, k: 1, fit: '' };
  // The view loads: an effect of a render from before still holds old.
  GR.loading = true;
  placeView(p, old, geo, box);
  assert.deepEqual(p, { x: 0, y: 0, k: 1, fit: '' }, 'nothing placed while the view loads');
  GR.loading = false;
  placeView(p, old, geo, box);
  assert.equal(p.fit, '', 'nothing placed from a graph no longer shown');
  // The new view's own effect fits it: three columns fit at full size.
  placeView(p, GR.g, geo, box);
  assert.equal(p.k, 1);
  assert.equal(p.fit, JSON.stringify(GR.view.base) + ':false');
  assert.ok(p.x > 0 && p.y > 0, 'centred, not stuck in the corner');
});
