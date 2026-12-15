// The result grid draws every row a query returns, on its first run and on
// every rerun. It draws only the rows its height shows (and a few more), so
// it must know its height: a grid that thought it was 0 high drew 8 rows of
// 26 and left the rest blank, with "26 rows" above them.
//
// The grid is drawn with Preact into the small DOM below, as a browser
// would: its div goes while a rerun has no schema and a new one comes with
// the rows, and a ResizeObserver tells of an element that left the page, as
// a browser's does, with clientHeight 0.

import { test, beforeEach } from 'node:test';
import assert from 'node:assert/strict';

const VIEW_H = 900; // the grid's height on the page, in px

// ---- a DOM just big enough for Preact and the grid ----

const observers = new Set();

class Node {
  constructor(nodeType, name) {
    this.nodeType = nodeType;
    this.localName = name;
    this.nodeName = name && name.toUpperCase();
    this.childNodes = [];
    this.parentNode = null;
    this.attributes = {};
    this.style = { setProperty(k, v) { this[k] = v; } };
    this.data = '';
    this.root = false; // the container: on the page
    this.scrollTop = 0;
    this.onscroll = null;
    this._listeners = new Map();
    this.ownerDocument = globalThis.document;
  }
  get firstChild() { return this.childNodes[0] || null; }
  get nextSibling() {
    const sibs = this.parentNode ? this.parentNode.childNodes : [];
    return sibs[sibs.indexOf(this) + 1] || null;
  }
  get isConnected() {
    let n = this;
    while (n.parentNode) n = n.parentNode;
    return n.root;
  }
  get clientHeight() { return this.isConnected ? VIEW_H : 0; }
  get clientWidth() { return this.isConnected ? 1600 : 0; }
  insertBefore(c, ref) {
    if (c.parentNode) c.parentNode.removeChild(c);
    const i = ref ? this.childNodes.indexOf(ref) : -1;
    if (i < 0) this.childNodes.push(c); else this.childNodes.splice(i, 0, c);
    c.parentNode = this;
    return c;
  }
  appendChild(c) { return this.insertBefore(c, null); }
  removeChild(c) {
    this.childNodes.splice(this.childNodes.indexOf(c), 1);
    c.parentNode = null;
    // A browser tells a ResizeObserver of an element that leaves the page.
    for (const ro of observers) for (const el of ro.els) if (el === c || c.contains(el)) ro.notify();
    return c;
  }
  remove() { if (this.parentNode) this.parentNode.removeChild(this); }
  contains(n) { for (; n; n = n.parentNode) if (n === this) return true; return false; }
  setAttribute(k, v) { this.attributes[k] = String(v); }
  getAttribute(k) { return k in this.attributes ? this.attributes[k] : null; }
  removeAttribute(k) { delete this.attributes[k]; }
  addEventListener(t, fn) {
    if (!this._listeners.has(t)) this._listeners.set(t, new Set());
    this._listeners.get(t).add(fn);
  }
  removeEventListener(t, fn) { this._listeners.get(t)?.delete(fn); }
  dispatchEvent(ev) {
    ev.currentTarget = this;
    for (const fn of this._listeners.get(ev.type) || []) fn.call(this, ev);
  }
  getBoundingClientRect() { return { top: 0, left: 0, right: 0, bottom: 0, width: 0, height: 0 }; }
  get className() { return this.attributes.class || ''; }
  set className(v) { this.attributes.class = v; }
  get textContent() { return this.nodeType === 3 ? this.data : this.childNodes.map((c) => c.textContent).join(''); }
  set textContent(v) { this.childNodes = []; if (v) this.appendChild(globalThis.document.createTextNode(v)); }
}

globalThis.ResizeObserver = class {
  constructor(cb) { this.cb = cb; this.els = new Set(); observers.add(this); }
  observe(el) { this.els.add(el); queueMicrotask(() => this.notify()); }
  unobserve(el) { this.els.delete(el); }
  disconnect() { this.els.clear(); observers.delete(this); }
  notify() { if (this.els.size) queueMicrotask(() => this.els.size && this.cb([...this.els].map((target) => ({ target })), this)); }
};
globalThis.document.createElement = (name) => new Node(1, name);
globalThis.document.createElementNS = (_, name) => new Node(1, name);
globalThis.document.createTextNode = (text) => Object.assign(new Node(3, '#text'), { data: String(text) });

const { h, render } = await import('../assets/vendor/preact.mjs');
const { onRedraw } = await import('../assets/state.js');
const { SC, ROW_H } = await import('../assets/scratch.js');
const { ResultGrid } = await import('../assets/scratch-view.js');

// ---- the test ----

const schema = [{ name: 'PER_ID', type: 'INTEGER' }, { name: 'MODEL_CODE', type: 'STRING' }];
const rowsOf = (n) => Array.from({ length: n }, (_, i) => [String(2714 + i), 'L460']);

// A run as the page keeps one: no schema while the job runs, then its rows.
const running = () => ({ sql: 'select 1', phase: 'running', schema: null, rows: [], next: '', total: 0, children: [] });
const done = (n) => ({ ...running(), phase: 'done', schema, rows: rowsOf(n), total: n });

const settle = async () => { for (let i = 0; i < 5; i++) await new Promise((r) => setTimeout(r, 0)); };

// drawn is the row numbers the grid shows, in order.
function drawn(root) {
  const out = [];
  const walk = (n) => {
    if ((n.attributes.class || '').split(' ').includes('sc-row') && !n.attributes.class.includes('sc-head')) {
      out.push(Number(n.childNodes[0].textContent));
    }
    n.childNodes.forEach(walk);
  };
  walk(root);
  return out;
}

function findGrid(n) {
  if ((n.attributes.class || '').split(' ').includes('sc-grid')) return n;
  for (const c of n.childNodes) { const found = findGrid(c); if (found) return found; }
  return null;
}

function rowNodesByNum(root) {
  const out = new Map();
  const walk = (n) => {
    if ((n.attributes.class || '').split(' ').includes('sc-row') && !n.attributes.class.includes('sc-head')) {
      out.set(Number(n.childNodes[0].textContent), n);
    }
    n.childNodes.forEach(walk);
  };
  walk(root);
  return out;
}

const all = (n) => Array.from({ length: n }, (_, i) => i + 1);

let root;
beforeEach(() => {
  root = new Node(1, 'div');
  root.root = true;
  Object.assign(SC, { run: null, filters: {}, sort: null, sel: null, scrollTop: 0, size: {} });
});

async function show() {
  render(h(ResultGrid, { ctx: SC }), root);
  await settle();
}

test('a grid drawn with its rows draws every row that fits', async () => {
  SC.run = done(26);
  await show();
  assert.deepEqual(drawn(root), all(26));
});

test('a run that starts before it has rows draws them all once they come', async () => {
  SC.run = running();
  await show();
  SC.run = done(40);
  await show();
  assert.deepEqual(drawn(root), all(40));
});

test('a rerun draws all its rows, not the few a grid 0 high would', async () => {
  SC.run = done(26);
  await show();
  for (let i = 0; i < 3; i++) {
    SC.run = running();
    await show();
    assert.deepEqual(drawn(root), []);
    SC.run = done(26);
    await show();
    assert.deepEqual(drawn(root), all(26), `rerun ${i + 1}`);
  }
});

test('scrolling does not snap scrollTop back when the compositor advances ahead of state', async () => {
  SC.run = done(300);
  await show();
  const grid = findGrid(root);
  assert.ok(grid);

  // Scroll to row 40, then simulate the compositor advancing scrollTop further
  // before the next scroll event while a re-render settles.
  grid.scrollTop = 40 * ROW_H;
  grid.dispatchEvent({ type: 'scroll' });
  grid.scrollTop = 44 * ROW_H;
  await settle();
  assert.equal(grid.scrollTop, 44 * ROW_H);

  // Even a parent redraw while ctx.scrollTop is still at 40 * ROW_H must not
  // yank the DOM scrollTop backward.
  await show();
  assert.equal(grid.scrollTop, 44 * ROW_H);
});

test('scrolling preserves existing row DOM nodes and avoids full-app redraws', async () => {
  let redraws = 0;
  onRedraw(() => { redraws++; });
  try {
    SC.run = done(300);
    await show();
    const grid = findGrid(root);
    const before = rowNodesByNum(root);

    // Small scroll within the chunk: no full-app redraw and same row nodes.
    grid.scrollTop = 3 * ROW_H;
    grid.dispatchEvent({ type: 'scroll' });
    await settle();
    assert.equal(redraws, 0);
    assert.equal(rowNodesByNum(root).get(20), before.get(20));

    // Scroll across chunk boundaries: still no full-app redraw, and rows that
    // remain in the window keep their exact DOM nodes instead of recycling.
    grid.scrollTop = 40 * ROW_H;
    grid.dispatchEvent({ type: 'scroll' });
    await settle();
    assert.equal(redraws, 0);
    const after = rowNodesByNum(root);
    assert.ok(after.has(41), 'row 41 is rendered around scrollTop = 40 rows');
    assert.ok(after.has(60), 'row 60 is rendered in the viewport');
    assert.equal(after.get(45), before.get(45), 'shared row keeps its DOM node');
    assert.equal(after.get(60), before.get(60), 'shared row keeps its DOM node');
  } finally {
    onRedraw(() => {});
  }
});

test('external scrollTop resets and tab/run switches still sync DOM scrollTop', async () => {
  SC.run = done(300);
  await show();
  const grid = findGrid(root);

  grid.scrollTop = 50 * ROW_H;
  grid.dispatchEvent({ type: 'scroll' });
  await settle();
  assert.equal(SC.scrollTop, 50 * ROW_H);

  // External reset (e.g. filter/sort clears SC.scrollTop to 0).
  SC.scrollTop = 0;
  await show();
  assert.equal(grid.scrollTop, 0);

  // Switching to another run with a restored scrollTop applies it.
  SC.run = done(300);
  SC.scrollTop = 30 * ROW_H;
  await show();
  assert.equal(grid.scrollTop, 30 * ROW_H);
});
