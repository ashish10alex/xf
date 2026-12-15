// File tree caching, invalidation, sort order parity, keyboard navigation,
// and view memoization/virtualization regressions.

import { test, beforeEach } from 'node:test';
import assert from 'node:assert/strict';
import { S } from '../assets/state.js';
import { SRC } from '../assets/source.js';
import { T, key, rows, rowIndex } from '../assets/tree.js';
import { h, render } from '../assets/vendor/preact.mjs';
import { TreePane } from '../assets/tree-view.js';

globalThis.fetch = async () => new Response('{}', { headers: { 'Content-Type': 'application/json' } });

beforeEach(() => {
  S.mode = 'project';
  S.focus = 'tree';
  S.boot = { ...(S.boot || {}), root: '/r/perf-test', sep: '/' };
  SRC.file = '';
  SRC.dirty = false;
  key('noop');
  Object.assign(T, {
    view: 'files', shown: true, loaded: true, git: true, prompt: null,
    filtering: false, filter: '', drag: null, centre: null, cursor: '',
    files: [
      { path: 'definitions/marts/orders.sqlx' },
      { path: 'definitions/staging/stg_users.sqlx' },
      { path: 'README.md' },
    ],
    dirs: ['definitions/empty'],
    lazyDirs: [],
    dirEntries: {},
    loadingDirs: {},
    open: { definitions: true, 'definitions/marts': true },
  });
});

test('sort order matches localeCompare({ sensitivity: base, numeric: true })', () => {
  const names = [
    'model_10.sqlx', 'model_2.sqlx', 'model_1.sqlx', 'Model_3.sqlx',
    'alpha.sqlx', 'Beta.sqlx', 'a-10.sqlx', 'a-2.sqlx', '.env', '_init.sqlx', 'z.sqlx',
  ];
  const dirs = ['dir10', 'dir2', 'Dir1', 'dir_a', 'dir-b'];
  T.files = names.map((n) => ({ path: n }));
  T.dirs = dirs;
  T.open = {};

  const cmp = (a, b) => a.localeCompare(b, undefined, { sensitivity: 'base', numeric: true });
  const want = [...dirs.slice().sort(cmp), ...names.slice().sort(cmp)];
  assert.deepEqual(rows().map((r) => r.path), want);
});

test('rows() returns the cached array reference when inputs are unchanged', () => {
  const r1 = rows();
  const r2 = rows();
  assert.equal(r1, r2);
  // Cursor moves do not invalidate the visible rows cache.
  key('down');
  key('down');
  assert.equal(rows(), r1);
});

test('cache invalidates on file list replacement and in-place push', () => {
  const r1 = rows();
  assert.equal(r1.some((r) => r.path === 'extra.sqlx'), false);

  T.files.push({ path: 'extra.sqlx' });
  const r2 = rows();
  assert.notEqual(r2, r1);
  assert.equal(r2.some((r) => r.path === 'extra.sqlx'), true);

  T.files = [{ path: 'only.sqlx' }];
  T.dirs = [];
  assert.deepEqual(rows().map((r) => r.path), ['only.sqlx']);
});

test('cache invalidates on folder open/close mutations via property, delete, and reassignment', () => {
  assert.equal(rows().some((r) => r.path === 'definitions/staging/stg_users.sqlx'), false);

  T.open['definitions/staging'] = true;
  assert.equal(rows().some((r) => r.path === 'definitions/staging/stg_users.sqlx'), true);

  delete T.open['definitions/staging'];
  assert.equal(rows().some((r) => r.path === 'definitions/staging/stg_users.sqlx'), false);

  T.open['definitions/staging'] = true;
  T.open['definitions/staging'] = false;
  assert.equal(rows().some((r) => r.path === 'definitions/staging/stg_users.sqlx'), false);

  T.open = {};
  assert.deepEqual(rows().map((r) => r.path), ['definitions', 'README.md']);
});

test('cache invalidates on git status, error, ignored, loading, filter, and dirty changes', () => {
  // In-place git status mutation rolls up with precedence C > M > A > U.
  T.files[0].git = 'U';
  let byPath = Object.fromEntries(rows().map((r) => [r.path, r]));
  assert.equal(byPath.definitions.git, 'U');
  assert.equal(byPath['definitions/marts'].git, 'U');

  T.files[1].git = 'M';
  byPath = Object.fromEntries(rows().map((r) => [r.path, r]));
  assert.equal(byPath.definitions.git, 'M');
  assert.equal(byPath['definitions/marts'].git, 'U');

  T.files[0].git = 'C';
  byPath = Object.fromEntries(rows().map((r) => [r.path, r]));
  assert.equal(byPath.definitions.git, 'C');

  T.files[0].git = '';
  T.files[1].git = '';
  byPath = Object.fromEntries(rows().map((r) => [r.path, r]));
  assert.equal(byPath.definitions.git, '');

  // In-place errors and ignored mutations.
  T.files[0].errors = 2;
  T.files[1].errors = 1;
  byPath = Object.fromEntries(rows().map((r) => [r.path, r]));
  assert.equal(byPath.definitions.errors, 3);
  assert.equal(byPath['definitions/marts'].errors, 2);

  T.files[0].ignored = true;
  byPath = Object.fromEntries(rows().map((r) => [r.path, r]));
  assert.equal(byPath['definitions/marts'].ignored, true);
  assert.equal(byPath.definitions.ignored, false);

  // Loading dirs & empty dirs mutations.
  T.loadingDirs.definitions = true;
  assert.equal(rows().find((r) => r.path === 'definitions').loading, true);
  delete T.loadingDirs.definitions;
  assert.equal(rows().find((r) => r.path === 'definitions').loading, false);

  T.dirs.push('notes');
  assert.equal(rows().some((r) => r.path === 'notes'), true);

  // Dirty state propagates to file and ancestor folders only.
  SRC.file = 'definitions/marts/orders.sqlx';
  SRC.dirty = true;
  byPath = Object.fromEntries(rows().map((r) => [r.path, r]));
  assert.equal(byPath['definitions/marts/orders.sqlx'].dirty, true);
  assert.equal(byPath['definitions/marts'].dirty, true);
  assert.equal(byPath.definitions.dirty, true);
  assert.equal(byPath['README.md'].dirty, false);

  SRC.dirty = false;
  byPath = Object.fromEntries(rows().map((r) => [r.path, r]));
  assert.equal(byPath.definitions.dirty, false);

  // Filter change and clear.
  T.filter = 'orders';
  assert.deepEqual(rows().map((r) => r.path), ['definitions', 'definitions/marts', 'definitions/marts/orders.sqlx']);
  T.filter = '';
  assert.ok(rows().some((r) => r.path === 'README.md'));
});

test('keyboard navigation moves accurately across large trees without rebuilding rows', () => {
  T.files = Array.from({ length: 1000 }, (_, i) => ({
    path: `definitions/group${String(Math.floor(i / 100)).padStart(3, '0')}/model_${String(i).padStart(6, '0')}.sqlx`,
  }));
  T.dirs = [];
  T.open = { definitions: true };
  for (let i = 0; i < 10; i++) T.open[`definitions/group${String(i).padStart(3, '0')}`] = true;

  const list = rows();
  assert.equal(list.length, 1011);
  T.cursor = list[0].path;
  assert.equal(rowIndex(T.cursor), 0);

  key('down');
  assert.equal(T.cursor, list[1].path);
  key('pgdown');
  assert.equal(T.cursor, list[16].path);
  key('up');
  assert.equal(T.cursor, list[15].path);
  key('G');
  assert.equal(T.cursor, list[1010].path);
  assert.equal(rowIndex(T.cursor), 1010);
  key('g');
  assert.equal(T.cursor, list[0].path);
  assert.equal(rows(), list);
});

// Minimal DOM implementation for rendering TreePane with Preact in Node.
function makeDom() {
  class Node {
    constructor(tag, text) {
      this.nodeType = text != null ? 3 : 1;
      this.localName = tag || '';
      this.data = text || '';
      this.childNodes = [];
      this.parentNode = null;
      this.attributes = [];
      this.attrs = {};
      this.style = { cssText: '' };
      this.className = '';
      this.scrollTop = 0;
      this.clientHeight = 0;
      this.offsetHeight = tag === 'div' ? 20 : 0;
      this.listeners = {};
    }
    get firstChild() { return this.childNodes[0] || null; }
    get nextSibling() {
      if (!this.parentNode) return null;
      const i = this.parentNode.childNodes.indexOf(this);
      return i >= 0 ? this.parentNode.childNodes[i + 1] || null : null;
    }
    insertBefore(c, ref) {
      if (c.parentNode) c.parentNode.removeChild(c);
      c.parentNode = this;
      const i = ref ? this.childNodes.indexOf(ref) : -1;
      if (i < 0) this.childNodes.push(c); else this.childNodes.splice(i, 0, c);
      return c;
    }
    appendChild(c) { return this.insertBefore(c, null); }
    removeChild(c) {
      const i = this.childNodes.indexOf(c);
      if (i >= 0) this.childNodes.splice(i, 1);
      c.parentNode = null;
      return c;
    }
    setAttribute(k, v) {
      this.attrs[k] = String(v);
      if (k === 'class') this.className = String(v);
    }
    removeAttribute(k) {
      delete this.attrs[k];
      if (k === 'class') this.className = '';
    }
    addEventListener(k, fn) { (this.listeners[k] ||= []).push(fn); }
    removeEventListener(k, fn) {
      if (!this.listeners[k]) return;
      this.listeners[k] = this.listeners[k].filter((x) => x !== fn);
    }
    contains(n) {
      for (let x = n; x; x = x.parentNode) if (x === this) return true;
      return false;
    }
    matches(sel) {
      const classes = String(this.className || '').split(/\s+/).filter(Boolean);
      return sel.split('.').filter(Boolean).every((c) => classes.includes(c));
    }
    closest(sel) {
      for (let x = this; x; x = x.parentNode) if (x.nodeType === 1 && x.matches(sel)) return x;
      return null;
    }
    querySelector(sel) {
      for (const c of this.childNodes) {
        if (c.nodeType !== 1) continue;
        if (c.matches(sel)) return c;
        const sub = c.querySelector(sel);
        if (sub) return sub;
      }
      return null;
    }
    querySelectorAll(sel) {
      const out = [];
      const walk = (n) => {
        for (const c of n.childNodes) {
          if (c.nodeType !== 1) continue;
          if (c.matches(sel)) out.push(c);
          walk(c);
        }
      };
      walk(this);
      return out;
    }
    getBoundingClientRect() { return { top: 0, bottom: this.offsetHeight, height: this.clientHeight || this.offsetHeight, left: 0, right: 200, width: 200 }; }
    get classList() {
      const self = this;
      return {
        add(c) { const s = new Set(self.className.split(/\s+/).filter(Boolean)); s.add(c); self.className = [...s].join(' '); },
        remove(c) { self.className = self.className.split(/\s+/).filter((x) => x && x !== c).join(' '); },
        contains(c) { return self.className.split(/\s+/).includes(c); },
      };
    }
  }
  const origNS = document.createElementNS, origText = document.createTextNode;
  document.createElementNS = (_, tag) => new Node(tag);
  document.createTextNode = (t) => new Node('', String(t));
  return {
    root: new Node('div'),
    restore() { document.createElementNS = origNS; document.createTextNode = origText; },
  };
}

test('TreePane renders all rows when viewport height is 0 and virtualizes large trees when viewport height > 0', async () => {
  const dom = makeDom();
  try {
    T.files = Array.from({ length: 400 }, (_, i) => ({
      path: `definitions/model_${String(i).padStart(4, '0')}.sqlx`,
    }));
    T.dirs = [];
    T.open = { definitions: true };
    T.cursor = 'definitions/model_0000.sqlx';

    // 1. With clientHeight === 0 (jsdom/mock fallback), renders all 401 rows.
    render(h(TreePane, null), dom.root);
    const listEl = dom.root.querySelector('.tree-list');
    assert.equal(listEl.querySelectorAll('.tree-row').length, 401);

    // 2. With a real viewport height (200px = 10 rows), virtualizes to a small window + spacer.
    listEl.clientHeight = 200;
    T.cursor = 'definitions/model_0001.sqlx';
    render(h(TreePane, null), dom.root);
    await new Promise((r) => setTimeout(r, 0));
    const renderedRows = listEl.querySelectorAll('.tree-row');
    assert.ok(renderedRows.length < 100, `expected windowed render, got ${renderedRows.length}`);
    assert.ok(renderedRows.length >= 10);

    // 3. Jumping cursor far down scrolls the virtual window so the new cursor row is mounted.
    T.cursor = 'definitions/model_0350.sqlx';
    render(h(TreePane, null), dom.root);
    await new Promise((r) => setTimeout(r, 0));
    assert.ok(listEl.scrollTop > 6000, `expected scrollTop near row 350, got ${listEl.scrollTop}`);
    assert.ok(listEl.querySelector('.tree-row.cur'), 'cursor row should be mounted after jump');

    // 4. Unrelated re-render skips touching row DOM nodes.
    let attrWrites = 0;
    for (const r of listEl.querySelectorAll('.tree-row')) {
      const orig = r.setAttribute.bind(r);
      r.setAttribute = (...args) => { attrWrites++; return orig(...args); };
    }
    S.flash = 'unrelated panel update';
    render(h(TreePane, null), dom.root);
    assert.equal(attrWrites, 0, 'unrelated redraw should not mutate tree row DOM');

    // 5. Reveal/centre scrolls to a far row, mounts it, and clears T.centre.
    T.cursor = 'definitions/model_0050.sqlx';
    T.centre = { path: 'definitions/model_0050.sqlx', always: true };
    render(h(TreePane, null), dom.root);
    await new Promise((r) => setTimeout(r, 0));
    assert.equal(T.centre, null, 'centre should complete once target row mounts');
    assert.ok(listEl.querySelector('.tree-row.cur'), 'revealed row should be mounted');

    // Unmount cleanly.
    render(null, dom.root);
  } finally {
    dom.restore();
  }
});
