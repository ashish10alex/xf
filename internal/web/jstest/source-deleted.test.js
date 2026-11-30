// An open file deleted from the file system is flagged in SRC.deleted
// (on file-watcher events, compiles, focus, or save), pauses autosave,
// stays open when its action disappears on recompile, and can be
// recreated on disk or closed.

import { test, beforeEach } from 'node:test';
import assert from 'node:assert/strict';
import { S, hooks, refreshView } from '../assets/state.js';
import { SRC, setSourceEditor, checkDisk, save, recreateDeleted, closeDeleted, conflictKey } from '../assets/source.js';
import { BUF } from '../assets/buffers.js';

const file = 'definitions/orders.sqlx';
const id = 'p.mart.orders';

let diskText = 'SELECT 1\n';
let diskHash = 'h1';
let diskStatus = 200;
let actionStatus = 200;
let posted = [];

function fakeEditor(initial = '') {
  let docText = initial;
  const view = {
    hasFocus: false,
    scrollDOM: { scrollTop: 0 },
    state: {
      doc: {
        get length() { return docText.length; },
        get lines() { return docText.split('\n').length; },
        line: () => ({ from: 0, length: docText.length }),
        lineAt: () => ({ number: 1, from: 0 }),
        toString: () => docText,
      },
      selection: { main: { head: 0 } },
      field: () => ({ base: null }),
    },
    dispatch: () => {},
  };
  return {
    view,
    doc: () => docText,
    set: (t) => { docText = t; },
    setReadOnly: () => {},
    focus: () => { view.hasFocus = true; },
    blur: () => { view.hasFocus = false; },
    save: () => ({ doc: docText }),
    restore: (s) => { docText = s.doc; },
  };
}

let ed;
const settle = () => new Promise((r) => setTimeout(r, 150));

globalThis.fetch = async (url, init) => {
  const u = new URL(url, 'http://127.0.0.1');
  if (u.pathname === '/api/source') {
    if (diskStatus === 404) {
      return new Response(JSON.stringify({ error: 'file is no longer on disk', kind: 'deleted' }), { status: 404, headers: { 'Content-Type': 'application/json' } });
    }
    if (diskStatus !== 200) {
      return new Response('server error', { status: diskStatus });
    }
    return Response.json({ file, text: diskText, hash: diskHash, lang: 'sqlx' });
  }
  if (u.pathname === '/api/source/save') {
    const body = JSON.parse(init.body);
    posted.push(body);
    if (diskStatus === 404 && !body.recreate) {
      return new Response(JSON.stringify({ error: 'file is no longer on disk', kind: 'deleted' }), { status: 404, headers: { 'Content-Type': 'application/json' } });
    }
    diskStatus = 200;
    diskText = body.text;
    diskHash = 'h-saved';
    return Response.json({ file: body.file, text: diskText, hash: diskHash, lang: 'sqlx' });
  }
  if (u.pathname === '/api/action') {
    if (actionStatus === 404) return new Response('no such action\n', { status: 404 });
    return Response.json({ id, file, anchor: id, sql: { plain: 'select 1' }, lineage: { up: [], down: [] } });
  }
  return Response.json({});
};

beforeEach(() => {
  diskText = 'SELECT 1\n';
  diskHash = 'h1';
  diskStatus = 200;
  actionStatus = 200;
  posted = [];
  Object.assign(S, {
    mode: 'project', overlay: null, sel: null, view: null, anchor: null,
    recent: [], back: [], plainFile: file, flash: '', boot: { root: '/p', sourceAutosaveMs: 500, resume: {} },
  });
  Object.assign(SRC, {
    shown: true, root: '/p', file, view: { file, text: diskText, hash: diskHash, lang: 'sqlx' },
    dirty: false, stale: false, deleted: false, loading: false, error: '', saving: false, conflict: null, diffing: false,
  });
  BUF.root = '/p';
  BUF.list = [{ n: 1, file, action: '' }];
  ed = fakeEditor(diskText);
  setSourceEditor(ed);
});

test('checkDisk marks SRC.deleted on 404 and ignores transient server errors', async () => {
  diskStatus = 500;
  await checkDisk();
  assert.equal(SRC.deleted, false);

  diskStatus = 404;
  SRC.stale = true;
  await checkDisk();
  assert.equal(SRC.deleted, true);
  assert.equal(SRC.stale, false);
  assert.equal(SRC.file, file, 'the open file stays visible in the editor');
});

test('a files event triggers checkDisk and flags a deleted file', async () => {
  diskStatus = 404;
  await hooks.sourceFiles();
  assert.equal(SRC.deleted, true);
});

test('reappearing on disk clears SRC.deleted and reloads if changed', async () => {
  SRC.deleted = true;
  diskStatus = 200;
  diskText = 'SELECT 2\n';
  diskHash = 'h2';
  await checkDisk();
  assert.equal(SRC.deleted, false);
  assert.equal(ed.doc(), 'SELECT 2\n');
  assert.match(S.flash, /back on disk/);
});

test('autosave pauses while deleted and manual save opens the deleted-file prompt', async () => {
  SRC.dirty = true;
  SRC.deleted = true;
  assert.equal(hooks.sourceAutosaves(), false);

  diskStatus = 404;
  const autoOk = await save(null, true);
  assert.equal(autoOk, false);
  assert.equal(S.overlay, null, 'autosave does not open a modal');

  const ok = await save();
  assert.equal(ok, false);
  assert.equal(S.overlay, 'sourceConflict');
  assert.deepEqual(SRC.conflict, { file, deleted: true });

  // Cancelling keeps SRC.deleted and does not mark SRC.stale.
  conflictKey('esc');
  assert.equal(S.overlay, null);
  assert.equal(SRC.deleted, true);
  assert.equal(SRC.stale, false);
});

test('recreateDeleted writes the file back and clears SRC.deleted', async () => {
  diskStatus = 404;
  SRC.deleted = true;
  SRC.dirty = true;
  ed.set('SELECT 99\n');
  const ok = await recreateDeleted();
  assert.equal(ok, true);
  assert.equal(SRC.deleted, false);
  assert.equal(SRC.dirty, false);
  assert.equal(posted.length, 1);
  assert.equal(posted[0].recreate, true);
  assert.equal(posted[0].text, 'SELECT 99\n');
});

test('closeDeleted closes the file, drops its buffer, and clears dirty/deleted state', () => {
  SRC.deleted = true;
  SRC.dirty = true;
  S.overlay = 'sourceConflict';
  SRC.conflict = { file, deleted: true };
  closeDeleted();
  assert.equal(SRC.deleted, false);
  assert.equal(SRC.dirty, false);
  assert.equal(S.overlay, null);
  assert.equal(S.plainFile, '');
  assert.equal(SRC.file, '');
  assert.equal(BUF.list.length, 0);
});

test('an open action whose file is deleted stays open as a plain file after recompile', async () => {
  S.sel = id;
  S.anchor = id;
  S.plainFile = '';
  S.view = { id, file, anchor: id, sql: { plain: 'select 1' }, lineage: { up: [], down: [] } };
  SRC.deleted = true;
  actionStatus = 404;
  refreshView();
  await settle();
  assert.equal(S.sel, null);
  assert.equal(S.view, null);
  assert.equal(S.plainFile, file);
  assert.equal(SRC.file, file);
  assert.equal(SRC.deleted, true);
});
