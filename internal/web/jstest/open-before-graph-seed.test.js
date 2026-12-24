// Opening before the graph, or as it comes in: what loads early, and that
// a file sent with the page (initialSource) isn't asked for again.

import { test } from 'node:test';
import assert from 'node:assert/strict';
import { S, setState } from '../assets/state.js';
import { SRC } from '../assets/source.js';
import { srv, open, settle, waiting, done, file, other, id } from './open-before-graph.setup.js';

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
  assert.deepEqual(srv.read, []);
  open({ selected: id, selectedFile: file }, null, done);
  assert.equal(S.openingFile, '');
  assert.equal(S.sel, id);
  await settle();
});

test('boot initialSource renders synchronously without a loading state or /api/source round-trip', async () => {
  srv.baseResp[file] = 'select 0';
  const init = { file, text: 'select 1', hash: 'h1', lang: 'sqlx', basePending: true };
  open({ selected: id, selectedFile: file }, null, waiting, false, { initialSource: init });
  // Synchronously populated before any microtasks or fetches!
  assert.equal(SRC.loading, false);
  assert.equal(SRC.file, file);
  assert.equal(SRC.view.text, 'select 1');
  assert.deepEqual(srv.read, []);
  await settle();
  assert.deepEqual(srv.read, [], 'no /api/source request when boot carried initialSource');
  assert.deepEqual(srv.basesAsked, [file], 'git base fetched asynchronously');
  assert.equal(SRC.view.base, 'select 0');
  assert.equal(SRC.view.basePending, undefined);
});

test('with a graph already compiled, initialSource shows synchronously while /api/action is still in flight', async () => {
  let releaseAction;
  srv.actionGate = new Promise((r) => { releaseAction = r; });
  const init = { file, text: 'select 1', hash: 'h1', lang: 'sqlx' };
  open({ selected: id, selectedFile: file }, null, done, false, { initialSource: init });
  assert.equal(SRC.loading, false);
  assert.equal(SRC.view.file, file);
  assert.equal(S.view, null, '/api/action has not resolved yet');
  assert.deepEqual(srv.read, []);
  releaseAction();
  await settle();
  assert.equal(S.view.id, id);
  assert.deepEqual(srv.read, [], 'source is not fetched again once /api/action resolves');
});

test('with a graph and a different workspace file, /api/source starts in parallel with /api/action', async () => {
  let releaseAction;
  srv.actionGate = new Promise((r) => { releaseAction = r; });
  srv.actions['p.mart.other'] = other;
  open({ selected: id, selectedFile: file }, { sel: 'p.mart.other', file: other }, done);
  // /api/source starts immediately without waiting for /api/action!
  await settle();
  assert.deepEqual(srv.read, [other]);
  assert.equal(SRC.view.file, other);
  assert.equal(S.view, null, '/api/action is still blocked');
  releaseAction();
  await settle();
  assert.equal(S.view.id, 'p.mart.other');
  assert.deepEqual(srv.read, [other], 'file is not loaded a second time after /api/action');
});
