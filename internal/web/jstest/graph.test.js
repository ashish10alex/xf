// The dependency graph page (ADR 0047): hjkl move along a column and to
// the next one, preferring an action joined to the selected one; the
// search finds actions by name, assertions only while they show; an edge
// runs through its bends; the title says what the view shows.

import { test, beforeEach } from 'node:test';
import assert from 'node:assert/strict';
import { GR, move, found, setFind, findKey, depGraphKey } from '../assets/graph.js';
import { edgePath, viewTitle, colourOf, geometry, NODE_W, NODE_H, COL_W, ROW_H, MAX_W, GAP } from '../assets/graph-view.js';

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
  GR.schema = null;
  GR.assertions = false;
  GR.index = { actions: [
    { id: 'p.d.orders', label: 'd.orders', short: 'tbl' },
    { id: 'p.d.stg_orders', label: 'd.stg_orders', short: 'view' },
    { id: 'p.d.orders_check', label: 'd.orders_check', short: 'asrt', assertion: true },
  ], tags: [] };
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

test('the search finds names that start with the text first, assertions only when they show', () => {
  setFind('ord');
  assert.deepEqual(found().map((a) => a.id), ['p.d.orders', 'p.d.stg_orders']);
  GR.assertions = true;
  assert.deepEqual(found().map((a) => a.id), ['p.d.orders', 'p.d.orders_check', 'p.d.stg_orders']);
  assert.equal(findKey('down'), true);
  assert.equal(GR.find.cursor, 1);
  assert.equal(findKey('esc'), true);
  assert.equal(GR.find, null);
  assert.equal(findKey('x'), false, 'typing is the box\'s');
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

test('a dataset keeps its colour', () => {
  assert.equal(colourOf('mart'), colourOf('mart'));
  assert.match(colourOf(''), /var\(--/);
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
