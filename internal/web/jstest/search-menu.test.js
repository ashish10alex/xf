// Search (docs/adr/0016): a right-click on a match, a file or the list's
// empty space shows a menu, as the file tree's does; collapse all, copy
// all and y/Y work from it and from the keys.

import { test, beforeEach } from 'node:test';
import assert from 'node:assert/strict';
import { S } from '../assets/state.js';
import { F, rows, key, restore, rowMenu, allOpen, toggleAll, asText, clear } from '../assets/search.js';
import { menuItems, pickMenuItem, closeMenu } from '../assets/ctx-menu.js';

globalThis.fetch = async () => new Response('{"files":[],"count":0,"searched":0}', { headers: { 'Content-Type': 'application/json' } });

const m = (line, at, lineText) => ({ line, col: at, len: 3, text: 'ref', with: 'src', before: lineText.slice(0, at), after: lineText.slice(at + 3), lineText, at });

let copied;
beforeEach(() => {
  copied = [];
  Object.defineProperty(globalThis, 'navigator', {
    value: { platform: 'Linux x86_64', userAgent: 'node', clipboard: { writeText: async (t) => { copied.push(t); } } },
    configurable: true,
  });
  globalThis.isSecureContext = true;
  S.boot = { ...(S.boot || {}), root: '/r/shop', sep: '/' };
  restore();
  Object.assign(F, {
    query: 'ref', replacing: false, dismissed: {}, closed: {}, prompt: null,
    result: { files: [{ path: 'a.sqlx', matches: [m(0, 2, '${ref("x")}'), m(3, 4, '  , ref(y)')] }, { path: 'b.sqlx', matches: [m(1, 0, 'ref z')] }], count: 3, searched: 2 },
  });
  closeMenu();
});

const tick = () => new Promise((r) => setTimeout(r, 0));
const labels = () => menuItems().map((x) => x.label);

test('a match has its own menu, the cursor goes to it, and replace waits for the field', () => {
  const r = rows()[1];
  rowMenu(r, { x: 10, y: 10 });
  assert.equal(F.cursor, r.key);
  assert.deepEqual(labels(), ['Open', 'Replace', 'Dismiss', 'Copy Line', 'Copy Path', 'Copy Relative Path', 'Reveal in File Tree',
    'Collapse All', 'Copy All', 'Replace All…', 'Search Again', 'Clear']);
  assert.equal(menuItems()[1].off, 'show the replace field');
  closeMenu();
  F.replacing = true;
  rowMenu(r, { x: 10, y: 10 });
  assert.equal(menuItems()[1].off, '');
});

test('a file has its own menu; the empty space only the list\'s', () => {
  rowMenu(rows()[0], { x: 10, y: 10 });
  assert.deepEqual(labels().slice(0, 4), ['Open File', 'Replace in File', 'Dismiss', 'Copy Matches']);
  closeMenu();
  rowMenu(null, { x: 10, y: 10 });
  assert.deepEqual(labels(), ['Collapse All', 'Copy All', 'Replace All…', 'Search Again', 'Clear']);
});

test('dismiss from the menu takes the match out', () => {
  const r = rows()[1];
  rowMenu(r, { x: 10, y: 10 });
  pickMenuItem(labels().indexOf('Dismiss'));
  assert.equal(rows().filter((x) => x.kind === 'match').length, 2);
});

test('collapse all closes every file and moves the cursor to its file; expand all opens them', () => {
  F.cursor = rows()[2].key;
  toggleAll();
  assert.equal(allOpen(), false);
  assert.deepEqual(rows().map((r) => r.kind), ['file', 'file']);
  assert.equal(F.cursor, 'f:a.sqlx');
  rowMenu(null, { x: 10, y: 10 });
  assert.equal(labels()[0], 'Expand All');
  pickMenuItem(0);
  assert.equal(allOpen(), true);
});

test('copy all writes each file and its numbered lines; y and Y copy a row\'s path', async () => {
  assert.equal(asText(), 'a.sqlx\n  1: ${ref("x")}\n  4: , ref(y)\n\nb.sqlx\n  2: ref z');
  F.cursor = rows()[1].key;
  key('y');
  key('Y');
  rowMenu(null, { x: 10, y: 10 });
  pickMenuItem(labels().indexOf('Copy All'));
  await tick();
  assert.deepEqual(copied, ['/r/shop/a.sqlx', 'a.sqlx', asText()]);
});

test('clear empties the box and the list, and the box gets the keys', () => {
  clear();
  assert.equal(F.query, '');
  assert.equal(F.result, null);
  assert.equal(F.box, 'query');
  assert.deepEqual(rows(), []);
});
