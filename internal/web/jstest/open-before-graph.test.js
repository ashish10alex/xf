// A project with no graph yet shows the file it opens on at once, from the
// path the session or the tab's workspace kept, and selects the file's
// action once the first compile is in, without loading the file again.

import { test } from 'node:test';
import assert from 'node:assert/strict';
import { S, setState } from '../assets/state.js';
import { SRC } from '../assets/source.js';
import { srv, open, settle, done, file, other, id } from './open-before-graph.setup.js';

test("the session's action's file shows before the graph, then its action is selected", async () => {
  open({ selected: id, selectedFile: file });
  await settle();
  assert.deepEqual(srv.read, [file]);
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
  assert.deepEqual(srv.read, [file]);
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
  srv.byFile[other] = 'p.mart.other';
  srv.actions['p.mart.other'] = other;
  setState(done, false);
  await settle();
  assert.equal(S.sel, 'p.mart.other');
  assert.equal(SRC.file, other);
});

test('the file stays when its action is gone', async () => {
  delete srv.actions[id];
  open({ selected: id, selectedFile: file });
  await settle();
  setState(done, false);
  await settle();
  assert.equal(S.plainFile, file);
  assert.equal(S.sel, null);
  assert.deepEqual(srv.asked, [id]);
});
