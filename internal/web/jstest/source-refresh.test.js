// checkDisk coalesces concurrent checks for the same file into a single
// /api/source request and sends ifHash/ifBase so unchanged files skip
// retransmitting their text while still picking up git base updates.

import { test, beforeEach } from 'node:test';
import assert from 'node:assert/strict';
import { S, hooks } from '../assets/state.js';
import { SRC, setSourceEditor, checkDisk } from '../assets/source.js';
import { BUF } from '../assets/buffers.js';

const fileA = 'definitions/orders.sqlx';
const fileB = 'definitions/customers.sqlx';

let requests = [];
let responder = null;
let setCount = 0;
let baseDispatches = 0;
let recheckedCount = 0;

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
    dispatch: () => { baseDispatches++; },
  };
  return {
    view,
    doc: () => docText,
    set: (t) => { docText = t; setCount++; },
    setReadOnly: () => {},
    focus: () => { view.hasFocus = true; },
    blur: () => { view.hasFocus = false; },
    save: () => ({ doc: docText }),
    restore: (s) => { docText = s.doc; },
  };
}

let ed;

globalThis.fetch = async (url) => {
  const u = new URL(url, 'http://127.0.0.1');
  if (u.pathname === '/api/source') {
    requests.push({
      file: u.searchParams.get('file'),
      ifHash: u.searchParams.get('ifHash'),
      ifBase: u.searchParams.get('ifBase'),
    });
    if (responder) return responder(u);
    return Response.json({ unchanged: true, hash: u.searchParams.get('ifHash') });
  }
  return Response.json({});
};

beforeEach(() => {
  requests = [];
  responder = null;
  setCount = 0;
  baseDispatches = 0;
  recheckedCount = 0;
  hooks.sourceRechecked = () => { recheckedCount++; };
  Object.assign(S, {
    mode: 'project', overlay: null, sel: null, view: null, anchor: null,
    recent: [], back: [], plainFile: fileA, flash: '', boot: { root: '/p', sourceAutosaveMs: 0, resume: {} },
  });
  Object.assign(SRC, {
    shown: true, root: '/p', file: fileA,
    view: { file: fileA, text: 'SELECT 1\n', hash: 'h1', lang: 'sqlx', base: 'SELECT 0\n', baseStamp: '100:1' },
    dirty: false, stale: false, deleted: false, loading: false, error: '', saving: false, conflict: null, diffing: false,
  });
  BUF.root = '/p';
  BUF.list = [{ n: 1, file: fileA, action: '' }];
  ed = fakeEditor('SELECT 1\n');
  setSourceEditor(ed);
  setCount = 0;
  baseDispatches = 0;
});

test('concurrent checkDisk calls coalesce to a single /api/source request and allow fresh checks after', async () => {
  let release;
  const gate = new Promise((r) => { release = r; });
  responder = async (u) => {
    await gate;
    return Response.json({ unchanged: true, hash: u.searchParams.get('ifHash') });
  };

  const p1 = checkDisk();
  const p2 = checkDisk();
  const p3 = checkDisk();
  assert.equal(requests.length, 1, 'three concurrent checkDisk calls fire only one request');
  assert.deepEqual(requests[0], { file: fileA, ifHash: 'h1', ifBase: '100:1' });

  release();
  await Promise.all([p1, p2, p3]);
  assert.equal(recheckedCount, 1);

  // After completion, a subsequent checkDisk runs freshly.
  responder = async (u) => Response.json({ unchanged: true, hash: u.searchParams.get('ifHash') });
  await checkDisk();
  assert.equal(requests.length, 2, 'checkDisk after completion starts a fresh request');
});

test('switching active file while checkDisk is in flight starts a fresh check for the new file', async () => {
  let releaseA;
  const gateA = new Promise((r) => { releaseA = r; });
  responder = async (u) => {
    if (u.searchParams.get('file') === fileA) {
      await gateA;
      return Response.json({ file: fileA, text: 'STALE A\n', hash: 'hA-new', lang: 'sqlx' });
    }
    return Response.json({ file: fileB, text: 'SELECT B2\n', hash: 'hB2', lang: 'sqlx', base: 'SELECT B1\n', baseStamp: '200:2' });
  };

  const pA = checkDisk();
  assert.equal(requests.length, 1);

  // Switch active file to fileB while fileA's checkDisk is still pending.
  SRC.file = fileB;
  SRC.view = { file: fileB, text: 'SELECT B1\n', hash: 'hB1', lang: 'sqlx', base: 'SELECT B1\n', baseStamp: '200:1' };
  ed.set('SELECT B1\n');

  const pB = checkDisk();
  assert.equal(requests.length, 2, 'new file does not coalesce onto previous file check');
  assert.equal(requests[1].file, fileB);
  await pB;
  assert.equal(SRC.view.hash, 'hB2');
  assert.equal(ed.doc(), 'SELECT B2\n');

  // Late response for fileA must not clobber fileB.
  releaseA();
  await pA;
  assert.equal(SRC.file, fileB);
  assert.equal(SRC.view.hash, 'hB2');
  assert.equal(ed.doc(), 'SELECT B2\n');
});

test('unchanged response keeps text and base intact, clears stale/deleted, and applies baseChanged updates', async () => {
  SRC.stale = true;
  SRC.deleted = true;
  responder = async () => Response.json({ unchanged: true, hash: 'h1' });
  await checkDisk();
  assert.equal(SRC.stale, false);
  assert.equal(SRC.deleted, false);
  assert.equal(SRC.view.base, 'SELECT 0\n');
  assert.equal(SRC.view.baseStamp, '100:1');
  assert.equal(setCount, 0, 'editor doc is not rewritten on unchanged response');
  assert.equal(baseDispatches, 0, 'gutter base is not updated when baseChanged is false');

  // When git index changed externally, unchanged + baseChanged updates base without rewriting doc.
  responder = async () => Response.json({
    unchanged: true,
    hash: 'h1',
    base: 'SELECT 1\n',
    baseChanged: true,
    baseStamp: '100:2',
  });
  await checkDisk();
  assert.equal(SRC.view.base, 'SELECT 1\n');
  assert.equal(SRC.view.baseStamp, '100:2');
  assert.equal(setCount, 0, 'editor doc stays untouched when only git base changed');
  assert.equal(baseDispatches, 1, 'gutter base updates when baseChanged is true');
});

test('modified file response reloads text and legacy full response with same hash stays compatible', async () => {
  // Legacy response (without unchanged field) with same hash still updates base.
  responder = async () => Response.json({
    file: fileA, text: 'SELECT 1\n', hash: 'h1', lang: 'sqlx', base: 'LEGACY_BASE',
  });
  await checkDisk();
  assert.equal(SRC.view.base, 'LEGACY_BASE');
  assert.equal(setCount, 0);

  // Modified file on disk reloads the editor and updates hash/baseStamp.
  responder = async () => Response.json({
    file: fileA, text: 'SELECT 2\n', hash: 'h2', lang: 'sqlx', base: 'SELECT 1\n', baseStamp: '100:3',
  });
  await checkDisk();
  assert.equal(SRC.view.hash, 'h2');
  assert.equal(SRC.view.baseStamp, '100:3');
  assert.equal(ed.doc(), 'SELECT 2\n');
  assert.equal(setCount, 1);
});
