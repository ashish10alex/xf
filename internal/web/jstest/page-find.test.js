// Window-wide floating find HUD (page-find.js) matching, whitespace/Unicode
// normalization, throttling, key routing, CSS highlight scoping, and
// terminal shortcut reservation for xf app.
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { normalizeSegment, findTextMatches, stepIndex, createThrottle, open, close, run, findBarOpen } from '../assets/page-find.js';
import { termReserved, pageFindKey } from '../assets/state.js';

test('style.css does not scope ::highlight(xf-find*) to :root (WebKit requires unscoped ::highlight)', () => {
  const css = readFileSync(new URL('../assets/style.css', import.meta.url), 'utf8');
  assert.doesNotMatch(css, /:root::highlight\(xf-find/);
  assert.match(css, /^::highlight\(xf-find\)\s*\{/m);
  assert.match(css, /^::highlight\(xf-find-active\)\s*\{/m);
});

test('findTextMatches finds case-insensitive and case-sensitive hits across segments', () => {
  const segs = [
    { text: 'SELECT user_id FROM orders' },
    { text: 'WHERE user_id = 42 AND USER_ID IS NOT NULL' },
  ];
  assert.deepEqual(findTextMatches(segs, ''), []);
  assert.deepEqual(
    findTextMatches(segs, 'user_id', false).map(({ seg, start, end }) => ({ seg, start, end })),
    [
      { seg: 0, start: 7, end: 14 },
      { seg: 1, start: 6, end: 13 },
      { seg: 1, start: 23, end: 30 },
    ],
  );
  assert.deepEqual(
    findTextMatches(segs, 'user_id', true).map(({ seg, start, end }) => ({ seg, start, end })),
    [
      { seg: 0, start: 7, end: 14 },
      { seg: 1, start: 6, end: 13 },
    ],
  );
  assert.deepEqual(
    findTextMatches(segs, 'USER_ID', true).map(({ seg, start, end }) => ({ seg, start, end })),
    [{ seg: 1, start: 23, end: 30 }],
  );
});

test('findTextMatches respects the match limit', () => {
  const segs = [{ text: 'aaaaaaa' }];
  assert.equal(findTextMatches(segs, 'aa', false, 2).length, 2);
});

test('normalizeSegment and findTextMatches handle inline spans, soft-wrapped prose, NBSP, and pre whitespace', () => {
  const n1 = { id: 'kw' };
  const n2 = { id: 'sp' };
  const n3 = { id: 'id' };
  const segs = [{
    runs: [
      { node: n1, text: 'soft', preserveWS: false },
      { node: n2, text: '\n   ', preserveWS: false },
      { node: n3, text: 'wrap\u00a0here', preserveWS: false },
    ],
  }];
  const hits = findTextMatches(segs, 'soft wrap here', false);
  assert.equal(hits.length, 1);
  assert.deepEqual(hits[0].startPos, { node: n1, offset: 0 });
  assert.deepEqual(hits[0].endPos, { node: n3, offset: 9 });

  // Inside <pre>, multiple spaces are preserved while NBSP matches space.
  const preNode = { id: 'pre' };
  const preSegs = [{ runs: [{ node: preNode, text: 'a  b\u00a0c', preserveWS: true }] }];
  assert.equal(findTextMatches(preSegs, 'a b', false).length, 0);
  const preHit = findTextMatches(preSegs, 'a  b c', false);
  assert.equal(preHit.length, 1);
  assert.deepEqual(preHit[0].startPos, { node: preNode, offset: 0 });
  assert.deepEqual(preHit[0].endPos, { node: preNode, offset: 6 });
});

test('case folding with expanding Unicode code points preserves DOM offsets', () => {
  // 'İ'.toLowerCase() is 'i\u0307' (2 UTF-16 code units for 1 source char).
  const node = { id: 'u' };
  const raw = 'İİ foo';
  const segs = [{ runs: [{ node, text: raw, preserveWS: false }] }];
  const hits = findTextMatches(segs, 'foo', false);
  assert.equal(hits.length, 1);
  assert.deepEqual(hits[0].startPos, { node, offset: 3 });
  assert.deepEqual(hits[0].endPos, { node, offset: 6 });
  assert.equal(raw.slice(hits[0].startPos.offset, hits[0].endPos.offset), 'foo');

  const norm = normalizeSegment([{ node, text: raw, preserveWS: false }], false);
  assert.equal(norm.text.length, norm.starts.length);
  assert.equal(norm.text.length, norm.ends.length);
});

test('createThrottle fires during continuous mutation bursts without starving', () => {
  let runs = 0;
  let scheduled = null;
  const fakeSet = (cb) => { scheduled = cb; return 1; };
  const fakeClear = () => { scheduled = null; };
  const th = createThrottle(() => { runs++; }, 150, fakeSet, fakeClear);

  th.trigger();
  const firstCb = scheduled;
  assert.ok(firstCb);
  th.trigger();
  th.trigger();
  assert.equal(scheduled, firstCb);
  assert.equal(runs, 0);

  scheduled = null;
  firstCb();
  assert.equal(runs, 1);
  th.trigger();
  assert.ok(scheduled);
  th.cancel();
  assert.equal(scheduled, null);
});

test('stepIndex wraps forward and backward and handles empty lists', () => {
  assert.equal(stepIndex(-1, 1, 0), -1);
  assert.equal(stepIndex(-1, 1, 3), 0);
  assert.equal(stepIndex(-1, -1, 3), 2);
  assert.equal(stepIndex(0, 1, 3), 1);
  assert.equal(stepIndex(2, 1, 3), 0);
  assert.equal(stepIndex(0, -1, 3), 2);
  assert.equal(stepIndex(1, -1, 3), 0);
});

test('pageFindKey routes Cmd+F, Ctrl+F, Cmd+G, Shift+Cmd+G, Cmd+E, and Escape', () => {
  const ev = (key, mods = {}) => ({
    key,
    metaKey: false,
    ctrlKey: false,
    altKey: false,
    shiftKey: false,
    defaultPrevented: false,
    ...mods,
  });

  // Cmd+F opens the window-wide HUD from anywhere (including editors, inputs, terminal).
  assert.equal(pageFindKey(ev('f', { metaKey: true })), 'open');
  assert.equal(pageFindKey(ev('f', { metaKey: true }), { inInput: true }), 'open');
  assert.equal(pageFindKey(ev('f', { metaKey: true }), { inTerm: true }), 'open');
  assert.equal(pageFindKey(ev('f', { metaKey: true }), { inEditor: true }), 'open');
  assert.equal(pageFindKey(ev('f', { metaKey: true, defaultPrevented: true })), '');

  // Ctrl+F opens on full-page views outside editors, inputs and terminal (inEditor handled after ctrl+x).
  assert.equal(pageFindKey(ev('f', { ctrlKey: true })), 'open');
  assert.equal(pageFindKey(ev('f', { ctrlKey: true }), { inFind: true, inInput: true }), 'open');
  assert.equal(pageFindKey(ev('f', { ctrlKey: true }), { inInput: true }), '');
  assert.equal(pageFindKey(ev('f', { ctrlKey: true }), { inEditor: true }), '');
  assert.equal(pageFindKey(ev('f', { ctrlKey: true }), { inTerm: true }), '');

  // Cmd+G / Shift+Cmd+G step after find has been loaded, including from editors.
  assert.equal(pageFindKey(ev('g', { metaKey: true }), { hasLoaded: false }), '');
  assert.equal(pageFindKey(ev('g', { metaKey: true }), { hasLoaded: true }), 'next');
  assert.equal(pageFindKey(ev('G', { metaKey: true, shiftKey: true }), { hasLoaded: true }), 'prev');
  assert.equal(pageFindKey(ev('g', { metaKey: true }), { hasLoaded: true, inEditor: true }), 'next');

  // Cmd+E sets selection from anywhere, including editors.
  assert.equal(pageFindKey(ev('e', { metaKey: true })), 'selection');
  assert.equal(pageFindKey(ev('e', { metaKey: true }), { inEditor: true }), 'selection');

  // Escape closes an open find bar even when focus moved outside it, but not inside an editor/terminal.
  assert.equal(pageFindKey(ev('Escape'), { barOpen: false }), '');
  assert.equal(pageFindKey(ev('Escape'), { barOpen: true }), 'close');
  assert.equal(pageFindKey(ev('Escape'), { barOpen: true, inEditor: true }), '');
  assert.equal(pageFindKey(ev('Escape'), { barOpen: true, inTerm: true }), '');
});

test('termReserved reserves Cmd+F in xf app while leaving Ctrl+F to the shell', () => {
  const prev = globalThis.xfApp;
  try {
    const cmdF = { key: 'f', code: 'KeyF', metaKey: true, ctrlKey: false, altKey: false, shiftKey: false };
    const ctrlF = { key: 'f', code: 'KeyF', metaKey: false, ctrlKey: true, altKey: false, shiftKey: false };
    globalThis.xfApp = true;
    assert.equal(termReserved(cmdF), true);
    assert.equal(termReserved(ctrlF), false);
    globalThis.xfApp = false;
    assert.equal(termReserved(cmdF), false);
  } finally {
    if (prev === undefined) delete globalThis.xfApp;
    else globalThis.xfApp = prev;
  }
});

test('findTextMatches caches normalized text accurately across queries and handles cross-node whitespace & mutations', () => {
  const n1 = { id: 'a' };
  const n2 = { id: 'b' };
  const n3 = { id: 'c' };
  // Cross-node collapsed whitespace: end of collapsed space lands in n2.
  const crossSeg = {
    runs: [
      { node: n1, text: 'hello ', preserveWS: false },
      { node: n2, text: '  world', preserveWS: false },
    ],
  };
  const directMultiSeg = {
    runs: [
      { node: n1, text: 'SELECT ', preserveWS: true },
      { node: n2, text: 'user_id', preserveWS: true },
      { node: n3, text: ' FROM t', preserveWS: true },
    ],
  };
  const plainSeg = { text: 'İİ target' };
  const segs = [crossSeg, directMultiSeg, plainSeg];

  // Query spanning the cross-node collapsed space.
  const h1 = findTextMatches(segs, 'o w', false);
  assert.equal(h1.length, 1);
  assert.deepEqual(h1[0].startPos, { node: n1, offset: 4 });
  assert.deepEqual(h1[0].endPos, { node: n2, offset: 3 });

  // Query ending right on the cross-node collapsed space.
  const hSpace = findTextMatches(segs, 'hello ', false);
  assert.equal(hSpace.length, 1);
  assert.deepEqual(hSpace[0].startPos, { node: n1, offset: 0 });
  assert.deepEqual(hSpace[0].endPos, { node: n2, offset: 2 });

  // Direct multi-run fast path spanning run boundaries.
  const h2 = findTextMatches(segs, 'ct user_id f', false);
  assert.equal(h2.length, 1);
  assert.deepEqual(h2[0].startPos, { node: n1, offset: 4 });
  assert.deepEqual(h2[0].endPos, { node: n3, offset: 2 });

  // Case-sensitive search on the same cached segments.
  assert.equal(findTextMatches(segs, 'USER_ID', true).length, 0);
  assert.equal(findTextMatches(segs, 'user_id', true).length, 1);

  // Expanding Unicode in plain { text } segment preserves raw offsets.
  const h3 = findTextMatches(segs, 'target', false);
  assert.equal(h3.length, 1);
  assert.equal(h3[0].startPos.offset, 3);
  assert.equal(h3[0].endPos.offset, 9);

  // In-place text mutation invalidates segment cache entry.
  plainSeg.text = 'updated_token';
  assert.equal(findTextMatches(segs, 'target', false).length, 0);
  assert.equal(findTextMatches(segs, 'updated_token', false).length, 1);
});

test('page-find caches DOM segments across keystrokes while open and invalidates on DOM mutation or close', () => {
  const mkNode = (tag, children = [], opts = {}) => {
    const el = {
      nodeType: 1,
      tagName: tag,
      hidden: !!opts.hidden,
      open: !!opts.open,
      style: opts.style || {},
      isConnected: true,
      classList: { contains: () => false, add() {}, remove() {}, toggle() {} },
      parentElement: null,
      firstChild: null,
      nextSibling: null,
      scrollHeight: 100,
      clientHeight: 100,
      scrollWidth: 100,
      clientWidth: 100,
      scrollTop: 0,
      scrollLeft: 0,
      getBoundingClientRect: () => ({ top: 10, bottom: 30, left: 0, right: 100, width: 100, height: 20 }),
      scrollIntoView() {},
      querySelectorAll: () => [],
    };
    let prev = null;
    for (const c of children) {
      c.parentElement = el;
      if (!prev) el.firstChild = c;
      else prev.nextSibling = c;
      prev = c;
    }
    return el;
  };
  const mkText = (value) => ({ nodeType: 3, nodeValue: value, isConnected: true, parentElement: null, nextSibling: null });

  const t1 = mkText('SELECT user_id FROM orders');
  const t2 = mkText('WHERE user_id = 42');
  const t3 = mkText('ORDER BY user_id');
  const emptyDiv = mkNode('DIV', []);
  const row1 = mkNode('DIV', [t1]);
  const row2 = mkNode('DIV', [t2]);
  const row3 = mkNode('DIV', [t3]);
  const root = mkNode('DIV', [emptyDiv, row1, row2, row3]);

  let styledNodes = [];
  let clientRectsCalls = 0;
  let observerCb = null;
  let barHost = null;
  let barInput = null;
  let barCount = null;
  let caseBtn = null;

  const origDoc = {
    getElementById: document.getElementById,
    createElement: document.createElement,
    createRange: document.createRange,
    bodyAppend: document.body.appendChild,
  };
  const origGetCS = globalThis.getComputedStyle;
  const origMO = globalThis.MutationObserver;
  const origIH = window.innerHeight;
  const origIW = window.innerWidth;

  const mkUiEl = (tag) => {
    const elListeners = new Map();
    const el = {
      tagName: tag.toUpperCase(),
      className: '',
      hidden: false,
      disabled: false,
      value: '',
      textContent: '',
      style: {},
      classList: { add() {}, remove() {}, toggle() {}, contains: () => false },
      setAttribute() {},
      getAttribute: () => null,
      addEventListener(type, fn) {
        if (!elListeners.has(type)) elListeners.set(type, []);
        elListeners.get(type).push(fn);
      },
      removeEventListener() {},
      dispatch(type, ev = {}) {
        for (const fn of elListeners.get(type) || []) fn(ev);
      },
      append(...kids) {
        for (const k of kids) {
          if (k && typeof k === 'object') {
            if (k.className === 'page-find-input') barInput = k;
            if (k.className === 'page-find-count') barCount = k;
            if (k.className === 'page-find-tog') caseBtn = k;
          }
        }
      },
      appendChild(c) { return c; },
      remove() {},
      contains: () => false,
      focus() {},
      select() {},
    };
    return el;
  };

  try {
    window.innerHeight = 800;
    window.innerWidth = 1200;
    globalThis.getComputedStyle = (node) => {
      styledNodes.push(node);
      return { display: 'block', visibility: 'visible', whiteSpace: 'normal', overflowY: 'visible', overflowX: 'visible' };
    };
    globalThis.MutationObserver = class {
      constructor(cb) { observerCb = cb; }
      observe() {}
      disconnect() { observerCb = null; }
    };
    document.getElementById = (id) => (id === 'root' ? root : null);
    document.createElement = (tag) => mkUiEl(tag);
    document.body.appendChild = (el) => {
      if (el && el.className === 'page-find') barHost = el;
      return el;
    };
    document.createRange = () => ({
      startContainer: null,
      startOffset: 0,
      endContainer: null,
      endOffset: 0,
      collapsed: false,
      setStart(n, o) { this.startContainer = n; this.startOffset = o; },
      setEnd(n, o) { this.endContainer = n; this.endOffset = o; this.collapsed = this.startContainer === n && this.startOffset === o; },
      getClientRects() { clientRectsCalls++; return [{ top: 10, bottom: 25, left: 0, right: 50, width: 50, height: 15 }]; },
      getBoundingClientRect() { return { top: 10, bottom: 25, left: 0, right: 50, width: 50, height: 15 }; },
    });

    const walkCount = () => styledNodes.filter((n) => n === row3).length;

    open();
    assert.equal(findBarOpen(), true);
    assert.ok(barHost && barInput && barCount && caseBtn);

    // First query walks DOM once (emptyDiv skipped before getComputedStyle).
    styledNodes = [];
    barInput.value = 'u';
    barInput.dispatch('input');
    assert.equal(barCount.textContent, '1/3');
    assert.equal(styledNodes.includes(emptyDiv), false, 'empty element skipped before getComputedStyle');
    assert.equal(walkCount(), 1, 'row3 visited once during initial DOM walk');

    // Subsequent keystrokes reuse cached segments with zero DOM re-walking.
    barInput.value = 'us';
    barInput.dispatch('input');
    barInput.value = 'user';
    barInput.dispatch('input');
    barInput.value = 'user_id';
    barInput.dispatch('input');
    assert.equal(barCount.textContent, '1/3');
    assert.equal(walkCount(), 1, 'keystrokes reuse cached DOM segments');

    // Toggling case sensitivity also reuses cached segments.
    caseBtn.dispatch('click');
    assert.equal(barCount.textContent, '1/3');
    assert.equal(walkCount(), 1);
    caseBtn.dispatch('click');

    // Stepping checks only the target range's client rects (1 call, not all 3 ranges).
    clientRectsCalls = 0;
    run('next');
    assert.equal(barCount.textContent, '2/3');
    assert.equal(clientRectsCalls, 1);

    // DOM mutation invalidates the segment cache immediately; next search re-walks DOM.
    t3.nodeValue = 'ORDER BY created_at';
    assert.ok(observerCb);
    observerCb([]);
    barInput.value = 'user_id';
    barInput.dispatch('input');
    assert.equal(barCount.textContent, '1/2');
    assert.equal(walkCount(), 2, 'DOM mutation invalidates segment cache');

    // Closing and reopening clears cache and re-walks DOM on next search.
    close();
    assert.equal(findBarOpen(), false);
    open();
    assert.equal(barCount.textContent, '1/2');
    assert.equal(walkCount(), 3, 'close + reopen invalidates segment cache');
  } finally {
    close();
    document.getElementById = origDoc.getElementById;
    document.createElement = origDoc.createElement;
    document.createRange = origDoc.createRange;
    document.body.appendChild = origDoc.bodyAppend;
    if (origGetCS === undefined) delete globalThis.getComputedStyle;
    else globalThis.getComputedStyle = origGetCS;
    if (origMO === undefined) delete globalThis.MutationObserver;
    else globalThis.MutationObserver = origMO;
    window.innerHeight = origIH;
    window.innerWidth = origIW;
  }
});
