// Window-wide floating find HUD (page-find.js) matching, whitespace/Unicode
// normalization, throttling, key routing, CSS highlight scoping, and
// terminal shortcut reservation for xf app.
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { normalizeSegment, findTextMatches, stepIndex, createThrottle } from '../assets/page-find.js';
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
