// <leader>[ and <leader>] (:bp, :bn) move one buffer per press, even when
// pressed again before the file the last press went to has loaded: the
// file shown only changes once the action's view comes back, so a step
// counted from it would go to the same buffer twice.

import { test, beforeEach } from 'node:test';
import assert from 'node:assert/strict';
import { S, selectAction } from '../assets/state.js';
import { SRC } from '../assets/source.js';
import { BUF, stepBuffer } from '../assets/buffers.js';

const files = ['a.sqlx', 'b.sqlx', 'c.sqlx', 'd.sqlx'];
const idOf = (f) => 'p.x.' + f.replace('.sqlx', '');
const fileOf = (id) => id.replace('p.x.', '') + '.sqlx';
const json = (v) => new Response(JSON.stringify(v), { headers: { 'Content-Type': 'application/json' } });
const wait = (ms) => new Promise((r) => setTimeout(r, ms));

// A server whose action views take a while, as a big project's do. It
// counts the requests it is answering and notes when it last had one.
let inFlight = 0, lastBusy = 0;
globalThis.fetch = async (url, opts) => {
  inFlight++;
  try {
    return await answer(url, opts);
  } finally {
    inFlight--;
    lastBusy = performance.now();
  }
};

const answer = async (url, opts = {}) => {
  const u = new URL(url, 'http://127.0.0.1');
  if (u.pathname === '/api/buffers/files') {
    const req = JSON.parse(opts.body);
    return json({ files: req.files.map((file) => ({ file, actions: [{ id: idOf(file), name: file }] })) });
  }
  if (u.pathname === '/api/action') {
    await wait(40);
    const id = u.searchParams.get('id');
    return json({ id, file: fileOf(id), anchor: id, sql: { plain: ['select 1'] }, lineage: { up: [], down: [] } });
  }
  if (u.pathname === '/api/source') {
    const file = u.searchParams.get('file');
    return json({ file, text: 'select 1', hash: 'h' });
  }
  return json({});
};

// at opens file's action and waits for the file to load.
async function at(file) {
  SRC.shown = true;
  selectAction(idOf(file));
  await settle();
  assert.equal(SRC.file, file);
}

// settle waits until the page has asked for nothing for quietMs: longer
// than the 80ms state.js and tree.js hold a refresh back, so one still to
// come is waited for too.
const quietMs = 120;
async function settle() {
  lastBusy = performance.now();
  while (inFlight || performance.now() - lastBusy < quietMs) await wait(10);
}

beforeEach(() => {
  Object.assign(S, { mode: 'project', overlay: null, recent: [], back: [] });
  BUF.root = (S.boot && S.boot.root) || '';
  BUF.list = files.map((file, i) => ({ n: i + 1, file, action: idOf(file) }));
  BUF.next = files.length + 1;
});

test('one step back goes to the buffer before', async () => {
  await at('d.sqlx');
  await stepBuffer(-1);
  await settle();
  assert.equal(SRC.file, 'c.sqlx');
  assert.equal(S.sel, idOf('c.sqlx'));
});

test('two steps back pressed at once go two buffers back', async () => {
  await at('d.sqlx');
  stepBuffer(-1);
  stepBuffer(-1);
  await settle();
  assert.equal(SRC.file, 'b.sqlx');
  assert.equal(S.sel, idOf('b.sqlx'));
});

test('three steps back pressed before the files load go three back', async () => {
  await at('d.sqlx');
  stepBuffer(-1);
  await wait(5);
  stepBuffer(-1);
  await wait(5);
  stepBuffer(-1);
  await settle();
  assert.equal(SRC.file, 'a.sqlx');
});

test('back then forward pressed at once comes back to the file shown', async () => {
  await at('b.sqlx');
  stepBuffer(-1);
  stepBuffer(1);
  await settle();
  assert.equal(SRC.file, 'b.sqlx');
  assert.equal(S.sel, idOf('b.sqlx'));
});

test('steps forward pressed at once wrap past the last buffer', async () => {
  await at('c.sqlx');
  stepBuffer(1);
  stepBuffer(1);
  await settle();
  assert.equal(SRC.file, 'a.sqlx');
});
