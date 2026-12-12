// A project with no graph yet shows the file it opens on at once, from the
// path the session or the tab's workspace kept, and selects the file's
// action once the first compile is in, without loading the file again.

import { test, beforeEach } from 'node:test';
import assert from 'node:assert/strict';
import { S, hooks, setState, startProject } from '../assets/state.js';
import { SRC } from '../assets/source.js';

const file = 'definitions/orders.sqlx', id = 'p.mart.orders';
const other = 'definitions/other.sqlx';
let read = [], asked = [], actions = {}, byFile = {};
globalThis.fetch = async (url) => {
  const u = new URL(url, 'http://127.0.0.1'), q = u.searchParams;
  if (u.pathname === '/api/source') {
    read.push(q.get('file'));
    return Response.json({ file: q.get('file'), text: 'select 1', hash: 'h', lang: 'sqlx' });
  }
  if (u.pathname === '/api/action') {
    asked.push(q.get('id'));
    const f = actions[q.get('id')];
    if (!f) return new Response('no such action\n', { status: 404 });
    return Response.json({ id: q.get('id'), file: f, anchor: q.get('id'), pane: [], sql: { plain: 'select 1' }, columns: { fields: [] }, lineage: { up: [], down: [] } });
  }
  if (u.pathname === '/api/files/action') return Response.json({ action: byFile[q.get('file')] || '' });
  return Response.json({});
};

const settle = () => new Promise((r) => setTimeout(r, 150));
const waiting = { hasGraph: false, compiling: true, compiles: 0, errors: 0 };
const done = { hasGraph: true, compiling: false, compiles: 1, errors: 0, focus: 'p.mart.focus' };
const open = (resume, ws, state = waiting, popout = false) => startProject({
  root: '/p', name: 'p', caps: {}, state, resume: { recent: [], ...resume }, editorFile: {},
}, ws, popout);

beforeEach(() => {
  Object.assign(S, { overlay: null, sel: null, view: null, anchor: null, recent: [], back: [], plainFile: '', openingFile: '', restoring: null, state: null });
  Object.assign(SRC, { shown: true, root: '/p', file: '', view: null, dirty: false, stale: false, deleted: false, loading: false, error: '' });
  read = []; asked = [];
  actions = { [id]: file, 'p.mart.focus': 'definitions/focus.sqlx' };
  byFile = {};
});

test("the session's action's file shows before the graph, then its action is selected", async () => {
  open({ selected: id, selectedFile: file });
  await settle();
  assert.deepEqual(read, [file]);
  assert.equal(SRC.view.file, file);
  assert.equal(S.sel, null);
  const shown = SRC.view;
  setState(done, false);
  await settle();
  assert.equal(S.sel, id);
  assert.equal(S.view.file, file);
  assert.equal(S.openingFile, '');
  assert.equal(SRC.view, shown, 'the pane keeps the file it loaded');
});

test("the workspace's file comes before the session's", async () => {
  open({ selected: 'p.mart.focus', selectedFile: 'definitions/focus.sqlx' }, { sel: id, file });
  await settle();
  assert.deepEqual(read, [file]);
  setState(done, false);
  await settle();
  assert.equal(S.sel, id);
});

test('a file with no action shows before the graph and stays', async () => {
  open({ selected: id, selectedFile: file, file: 'README.md' });
  await settle();
  assert.equal(SRC.file, 'README.md');
  setState(done, false);
  await settle();
  assert.equal(S.plainFile, 'README.md');
  assert.equal(S.sel, null);
});

test('a file picked while the first compile runs is kept, with its action', async () => {
  open({ selected: id, selectedFile: file });
  await settle();
  const { showPlainFile } = await import('../assets/state.js');
  showPlainFile(other);
  byFile[other] = 'p.mart.other';
  actions['p.mart.other'] = other;
  setState(done, false);
  await settle();
  assert.equal(S.sel, 'p.mart.other');
  assert.equal(SRC.file, other);
});

test('the file stays when its action is gone', async () => {
  delete actions[id];
  open({ selected: id, selectedFile: file });
  await settle();
  setState(done, false);
  await settle();
  assert.equal(S.plainFile, file);
  assert.equal(S.sel, null);
  assert.deepEqual(asked, [id]);
});

test("unsaved text in the file doesn't keep its action from being selected", async () => {
  open({ selected: id, selectedFile: file });
  await settle();
  SRC.dirty = true;
  setState(done, false);
  await settle();
  assert.equal(S.sel, id);
  assert.equal(SRC.dirty, true);
});

test('with a graph, or in a pop-out, nothing opens early', async () => {
  open({ selected: id, selectedFile: file }, null, waiting, true);
  await settle();
  assert.deepEqual(read, []);
  open({ selected: id, selectedFile: file }, null, done);
  assert.equal(S.openingFile, '');
  assert.equal(S.sel, id);
});
