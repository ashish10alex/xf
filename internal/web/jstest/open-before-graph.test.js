// A project with no graph yet shows the file it opens on at once, from the
// path the session or the tab's workspace kept, and selects the file's
// action once the first compile is in, without loading the file again.

import { test, beforeEach } from 'node:test';
import assert from 'node:assert/strict';
import { S, hooks, setState, startProject, selectAction } from '../assets/state.js';
import { SRC, syncFile, checkDisk, placeAction, setSourceEditor, sourceJumps } from '../assets/source.js';
import { T, refresh as treeRefresh } from '../assets/tree.js';

const file = 'definitions/orders.sqlx', id = 'p.mart.orders';
const other = 'definitions/other.sqlx';
let read = [], asked = [], basesAsked = [], filesAsked = 0, actions = {}, byFile = {}, baseResp = {}, sourceResp = {};
let actionGate = null, sourceGate = null, baseGate = null, filesGate = null;
globalThis.fetch = async (url) => {
  const u = new URL(url, 'http://127.0.0.1'), q = u.searchParams;
  if (u.pathname === '/api/source') {
    read.push(q.get('file'));
    if (sourceGate) await sourceGate;
    const custom = sourceResp[q.get('file')];
    return Response.json(custom || { file: q.get('file'), text: 'select 1', hash: 'h', lang: 'sqlx' });
  }
  if (u.pathname === '/api/source/base') {
    basesAsked.push(q.get('file'));
    if (baseGate) await baseGate;
    return Response.json({ base: baseResp[q.get('file')] ?? null });
  }
  if (u.pathname === '/api/action') {
    asked.push(q.get('id'));
    if (actionGate) await actionGate;
    const f = actions[q.get('id')];
    if (!f) return new Response('no such action\n', { status: 404 });
    return Response.json({ id: q.get('id'), file: f, at: { line: 0, col: 0 }, anchor: q.get('id'), pane: [], sql: { plain: ['select 1'] }, columns: { fields: [] }, lineage: { up: [], down: [] } });
  }
  if (u.pathname === '/api/files') {
    filesAsked++;
    if (filesGate) await filesGate;
    return Response.json({ files: [{ path: file }], dirs: [], git: true });
  }
  if (u.pathname === '/api/files/action') return Response.json({ action: byFile[q.get('file')] || '' });
  return Response.json({});
};

const settle = () => new Promise((r) => setTimeout(r, 150));
const waiting = { hasGraph: false, compiling: true, compiles: 0, errors: 0 };
const done = { hasGraph: true, compiling: false, compiles: 1, errors: 0, focus: 'p.mart.focus' };
const open = (resume, ws, state = waiting, popout = false, extra = {}) => startProject({
  root: '/p', name: 'p', caps: {}, state, resume: { recent: [], ...resume }, editorFile: {}, ...extra,
}, ws, popout);

beforeEach(() => {
  setSourceEditor(null);
  Object.assign(S, { overlay: null, sel: null, view: null, anchor: null, recent: [], back: [], plainFile: '', openingFile: '', restoring: null, state: null });
  Object.assign(SRC, { shown: true, root: '/p', file: '', view: null, dirty: false, stale: false, deleted: false, loading: false, error: '' });
  read = []; asked = []; basesAsked = []; filesAsked = 0; baseResp = {}; sourceResp = {};
  actionGate = null; sourceGate = null; baseGate = null; filesGate = null;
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
  await settle();
});

test('boot initialSource renders synchronously without a loading state or /api/source round-trip', async () => {
  baseResp[file] = 'select 0';
  const init = { file, text: 'select 1', hash: 'h1', lang: 'sqlx', basePending: true };
  open({ selected: id, selectedFile: file }, null, waiting, false, { initialSource: init });
  // Synchronously populated before any microtasks or fetches!
  assert.equal(SRC.loading, false);
  assert.equal(SRC.file, file);
  assert.equal(SRC.view.text, 'select 1');
  assert.deepEqual(read, []);
  await settle();
  assert.deepEqual(read, [], 'no /api/source request when boot carried initialSource');
  assert.deepEqual(basesAsked, [file], 'git base fetched asynchronously');
  assert.equal(SRC.view.base, 'select 0');
  assert.equal(SRC.view.basePending, undefined);
});

test('with a graph already compiled, initialSource shows synchronously while /api/action is still in flight', async () => {
  let releaseAction;
  actionGate = new Promise((r) => { releaseAction = r; });
  const init = { file, text: 'select 1', hash: 'h1', lang: 'sqlx' };
  open({ selected: id, selectedFile: file }, null, done, false, { initialSource: init });
  assert.equal(SRC.loading, false);
  assert.equal(SRC.view.file, file);
  assert.equal(S.view, null, '/api/action has not resolved yet');
  assert.deepEqual(read, []);
  releaseAction();
  await settle();
  assert.equal(S.view.id, id);
  assert.deepEqual(read, [], 'source is not fetched again once /api/action resolves');
});

test('with a graph and a different workspace file, /api/source starts in parallel with /api/action', async () => {
  let releaseAction;
  actionGate = new Promise((r) => { releaseAction = r; });
  actions['p.mart.other'] = other;
  open({ selected: id, selectedFile: file }, { sel: 'p.mart.other', file: other }, done);
  // /api/source starts immediately without waiting for /api/action!
  await settle();
  assert.deepEqual(read, [other]);
  assert.equal(SRC.view.file, other);
  assert.equal(S.view, null, '/api/action is still blocked');
  releaseAction();
  await settle();
  assert.equal(S.view.id, 'p.mart.other');
  assert.deepEqual(read, [other], 'file is not loaded a second time after /api/action');
});

test('a hidden source pane does not keep a stale boot seed when shown later', async () => {
  SRC.shown = false;
  const init = { file, text: 'STALE', hash: 'h0', lang: 'sqlx' };
  open({ selected: id, selectedFile: file }, null, waiting, false, { initialSource: init });
  await settle();
  assert.deepEqual(read, []);
  SRC.shown = true;
  syncFile();
  await settle();
  assert.deepEqual(read, [file], 'showing the pane fetches fresh text from /api/source');
  assert.equal(SRC.view.text, 'select 1');
});

test('ctrl+o returns after a palette pick even when /api/action resolves before /api/source', async () => {
  // Minimal mock editor matching what source.js uses for jump recording.
  const makeEd = () => {
    let text = '';
    let head = 0;
    const makeDoc = () => ({
      get length() { return text.length; },
      get lines() { return text.split('\n').length; },
      line(n) {
        const ls = text.split('\n');
        let from = 0;
        for (let i = 0; i < n - 1; i++) from += ls[i].length + 1;
        return { from, length: (ls[n - 1] || '').length, number: n };
      },
      lineAt(pos) {
        const before = text.slice(0, pos).split('\n');
        return { number: before.length };
      },
    });
    const view = {
      state: { get doc() { return makeDoc(); }, get selection() { return { main: { head } }; } },
      dispatch(tr) { if (tr && tr.selection) head = tr.selection.anchor; },
    };
    return {
      view,
      set(t) { text = t; head = 0; },
      setReadOnly() {},
      focus() {},
      blur() {},
      doc() { return text; },
    };
  };
  setSourceEditor(makeEd());
  actions['p.mart.other'] = other;
  open({ selected: id, selectedFile: file }, null, done, false, { initialSource: { file, text: 'select 1', hash: 'h1', lang: 'sqlx' } });
  await settle();
  assert.equal(SRC.file, file);

  // Gate /api/source so /api/action resolves while SRC.loading is still true.
  let releaseSource;
  sourceGate = new Promise((r) => { releaseSource = r; });
  placeAction('p.mart.other');
  selectAction('p.mart.other', { file: other });
  await settle();
  assert.equal(SRC.loading, true);
  assert.equal(S.view.id, 'p.mart.other');
  releaseSource();
  sourceGate = null;
  await settle();
  assert.equal(SRC.file, other);

  sourceJumps.step(-1);
  await settle();
  assert.equal(SRC.file, file, 'ctrl+o jumped back to the file before the palette pick');
});

test('a late /api/source/base response does not overwrite a newer base from checkDisk', async () => {
  let releaseBase;
  baseGate = new Promise((r) => { releaseBase = r; });
  baseResp[file] = 'OLD_BASE';
  open({ selected: id, selectedFile: file }, null, waiting, false, {
    initialSource: { file, text: 'select 1', hash: 'h1', lang: 'sqlx', basePending: true },
  });
  await Promise.resolve();
  assert.deepEqual(basesAsked, [file]);

  // checkDisk delivers a newer base before the initial /api/source/base finishes.
  sourceResp[file] = { file, text: 'select 1', hash: 'h1', lang: 'sqlx', base: 'NEW_BASE' };
  await checkDisk();
  assert.equal(SRC.view.base, 'NEW_BASE');
  assert.equal(SRC.view.basePending, undefined);

  releaseBase();
  await settle();
  assert.equal(SRC.view.base, 'NEW_BASE', 'stale /api/source/base must not overwrite newer base');
});

test('rapid tree refreshes while the first load is in flight do not starve it', async () => {
  let releaseFiles;
  filesGate = new Promise((r) => { releaseFiles = r; });
  Object.assign(S, { mode: 'project', boot: { root: '/p', showHiddenFiles: true } });
  Object.assign(T, { shown: true, loaded: false, error: '', files: [] });

  for (let i = 0; i < 5; i++) treeRefresh();
  assert.equal(filesAsked, 1, 'only one in-flight /api/files request during initial load');

  releaseFiles();
  filesGate = null;
  await settle();
  assert.equal(T.loaded, true, 'first load completed without being discarded');
  assert.equal(T.files.length, 1);
  assert.equal(filesAsked, 2, 'coalesced events triggered at most one follow-up refresh');
});
