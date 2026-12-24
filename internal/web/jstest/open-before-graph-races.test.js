// Opening before the graph when answers come late or out of order.

import { test } from 'node:test';
import assert from 'node:assert/strict';
import { S, selectAction } from '../assets/state.js';
import { SRC, syncFile, checkDisk, placeAction, setSourceEditor, sourceJumps } from '../assets/source.js';
import { T, refresh as treeRefresh } from '../assets/tree.js';
import { srv, open, settle, waiting, done, file, other, id } from './open-before-graph.setup.js';

test('a hidden source pane does not keep a stale boot seed when shown later', async () => {
  SRC.shown = false;
  const init = { file, text: 'STALE', hash: 'h0', lang: 'sqlx' };
  open({ selected: id, selectedFile: file }, null, waiting, false, { initialSource: init });
  await settle();
  assert.deepEqual(srv.read, []);
  SRC.shown = true;
  syncFile();
  await settle();
  assert.deepEqual(srv.read, [file], 'showing the pane fetches fresh text from /api/source');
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
  srv.actions['p.mart.other'] = other;
  open({ selected: id, selectedFile: file }, null, done, false, { initialSource: { file, text: 'select 1', hash: 'h1', lang: 'sqlx' } });
  await settle();
  assert.equal(SRC.file, file);

  // Gate /api/source so /api/action resolves while SRC.loading is still true.
  let releaseSource;
  srv.sourceGate = new Promise((r) => { releaseSource = r; });
  placeAction('p.mart.other');
  selectAction('p.mart.other', { file: other });
  await settle();
  assert.equal(SRC.loading, true);
  assert.equal(S.view.id, 'p.mart.other');
  releaseSource();
  srv.sourceGate = null;
  await settle();
  assert.equal(SRC.file, other);

  sourceJumps.step(-1);
  await settle();
  assert.equal(SRC.file, file, 'ctrl+o jumped back to the file before the palette pick');
});

test('a late /api/source/base response does not overwrite a newer base from checkDisk', async () => {
  let releaseBase;
  srv.baseGate = new Promise((r) => { releaseBase = r; });
  srv.baseResp[file] = 'OLD_BASE';
  open({ selected: id, selectedFile: file }, null, waiting, false, {
    initialSource: { file, text: 'select 1', hash: 'h1', lang: 'sqlx', basePending: true },
  });
  await Promise.resolve();
  assert.deepEqual(srv.basesAsked, [file]);

  // checkDisk delivers a newer base before the initial /api/source/base finishes.
  srv.sourceResp[file] = { file, text: 'select 1', hash: 'h1', lang: 'sqlx', base: 'NEW_BASE' };
  await checkDisk();
  assert.equal(SRC.view.base, 'NEW_BASE');
  assert.equal(SRC.view.basePending, undefined);

  releaseBase();
  await settle();
  assert.equal(SRC.view.base, 'NEW_BASE', 'stale /api/source/base must not overwrite newer base');
});

test('rapid tree refreshes while the first load is in flight do not starve it', async () => {
  let releaseFiles;
  srv.filesGate = new Promise((r) => { releaseFiles = r; });
  Object.assign(S, { mode: 'project', boot: { root: '/p', showHiddenFiles: true } });
  Object.assign(T, { shown: true, loaded: false, error: '', files: [] });

  for (let i = 0; i < 5; i++) treeRefresh();
  assert.equal(srv.filesAsked, 1, 'only one in-flight /api/files request during initial load');

  releaseFiles();
  srv.filesGate = null;
  await settle();
  assert.equal(T.loaded, true, 'first load completed without being discarded');
  assert.equal(T.files.length, 1);
  assert.equal(srv.filesAsked, 2, 'coalesced events triggered at most one follow-up refresh');
});
