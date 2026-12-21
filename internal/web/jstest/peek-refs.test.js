// Peek References: what is asked for, what the list has, which reference
// is selected first, and when there is nothing to show.

import { test, beforeEach } from 'node:test';
import assert from 'node:assert/strict';
import * as cm from '../assets/vendor/codemirror.mjs';
import { S, hooks } from '../assets/state.js';
import { SRC } from '../assets/source.js';
import '../assets/source-smart.js';
import { rowsOf, startRow, titleOf, placeOf } from '../assets/peek-refs.js';

const okJSON = (body) => new Response(JSON.stringify(body), { status: 200, headers: { 'Content-Type': 'application/json' } });
let answer, asked;
globalThis.fetch = async (url, opts) => {
  if (!String(url).startsWith('/api/source/references')) return okJSON({});
  asked.push(JSON.parse(opts.body));
  return answer();
};

const ref = (line, col, kind = 'ref') => ({ line, col, len: 13, before: 'from ${', text: 'ref("orders")', after: '}', kind });
const here = { file: 'definitions/model.sqlx', action: 'p.d.model', refs: [ref(0, 16)] };
const others = [{ file: 'definitions/a.sqlx', action: 'p.d.a', refs: [ref(3, 7), ref(9, 7)] }, here, { file: 'includes/f.js', refs: [ref(1, 2)] }];
const res = (files) => ({ tables: ['p.d.orders'], from: 16, to: 29, files });
const doc = 'select * from ${ref("orders")}';

function viewOf(head) {
  const v = {
    state: cm.EditorState.create({ doc, selection: { anchor: head }, extensions: hooks.sourceExtensions() }),
    dispatch(spec) { v.state = v.state.update(spec).state; },
    focus() {},
  };
  return v;
}

async function until(ok) {
  for (let i = 0; i < 200 && !ok(); i++) await new Promise((r) => setTimeout(r, 5));
}

beforeEach(() => {
  asked = [];
  answer = () => okJSON(res([here]));
  S.flash = '';
  S.plainFile = '';
  SRC.file = here.file;
  SRC.view = { lang: 'sqlx', file: SRC.file, text: doc };
});

test('the list is every file\'s references, each file named once', () => {
  const rows = rowsOf(res(others));
  assert.deepEqual(rows.map((r) => [r.file, r.ref.line, r.first, r.action]), [
    ['definitions/a.sqlx', 3, true, 'p.d.a'], ['definitions/a.sqlx', 9, false, 'p.d.a'],
    ['definitions/model.sqlx', 0, true, 'p.d.model'], ['includes/f.js', 1, true, ''],
  ]);
  assert.equal(titleOf(res(others), rows), 'orders · 4 references in 3 files');
  assert.equal(titleOf(res([here]), rowsOf(res([here]))), 'orders · 1 reference in 1 file');
});

test('the first selected is the first that is not the ref asked about', () => {
  assert.equal(startRow(rowsOf(res([here, others[0]])), here.file, 0, 16), 1);
  assert.equal(startRow(rowsOf(res(others)), here.file, 0, 16), 0);
  assert.equal(startRow(rowsOf(res([here])), here.file, 0, 16), -1);
});

test('a reference past the end of a file that changed is placed at its end', () => {
  const text = cm.Text.of(['ab', 'cdef']);
  assert.deepEqual(placeOf(text, { line: 1, col: 1, len: 2 }), { from: 4, to: 6 });
  assert.deepEqual(placeOf(text, { line: 7, col: 9, len: 2 }), { from: 7, to: 7 });
});

test('it asks about the text as typed, and says when nothing else refers to it', async () => {
  hooks.sourceReferences(viewOf(20));
  await until(() => S.flash);
  assert.deepEqual(asked, [{ file: here.file, text: doc, offset: 20 }]);
  assert.equal(S.flash, 'nothing else refers to p.d.orders');
});

test('with no ref under the cursor, or no action, it says so', async () => {
  answer = () => okJSON({ tables: [], from: 0, to: 0, files: [] });
  hooks.sourceReferences(viewOf(2));
  await until(() => S.flash);
  assert.match(S.flash, /no ref/);

  S.flash = '';
  S.plainFile = 'README.md';
  hooks.sourceReferences(viewOf(2));
  assert.match(S.flash, /README\.md has no action/);
  assert.equal(asked.length, 1);
});
