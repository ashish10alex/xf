// The Mac app hands a window the files Finder gave it (xfOpenFiles), which
// it takes only when it is on their project with the source pane in view.

import { test, beforeEach } from 'node:test';
import assert from 'node:assert/strict';
import { S, hooks } from '../assets/state.js';
import { SC } from '../assets/scratch.js';
import { SET } from '../assets/settings.js';
import '../assets/windows.js';

globalThis.fetch = async () => new Response('{}', { headers: { 'Content-Type': 'application/json' } });

let opened;
beforeEach(() => {
  Object.assign(S, { mode: 'project', key: 'shop', lost: null, overlay: null, checks: null, depGraph: null, inspector: null });
  SC.open = false;
  opened = [];
  hooks.openFile = async (f) => { opened.push(f); };
});

test('a window on the project opens the files in turn', async () => {
  assert.equal(globalThis.xfOpenFiles('shop', ['a.sql', 'b.sql']), true);
  await new Promise((r) => setTimeout(r));
  assert.deepEqual(opened, ['a.sql', 'b.sql']);
});

test('a folder opened again only brings its window forward', () => {
  S.overlay = 'help';
  assert.equal(globalThis.xfOpenFiles('shop', []), true);
  assert.equal(S.overlay, 'help');
});

test('a window elsewhere, or with the source pane covered, refuses', () => {
  assert.equal(globalThis.xfOpenFiles('other', ['a.sql']), false);
  SC.open = true;
  assert.equal(globalThis.xfOpenFiles('shop', ['a.sql']), false);
  SC.open = false;
  S.mode = 'picker';
  assert.equal(globalThis.xfOpenFiles('shop', ['a.sql']), false);
  assert.deepEqual(opened, []);
});

test('the list of projects goes to a project the File menu opens, and nothing else does', async () => {
  assert.equal(globalThis.xfOpenProject('notes'), false);
  S.mode = 'picker';
  SET.open = true;
  assert.equal(globalThis.xfOpenProject('notes'), false);
  SET.open = false;
  const was = Object.getOwnPropertyDescriptor(globalThis, 'location');
  const at = { href: '' };
  Object.defineProperty(globalThis, 'location', { value: at, configurable: true, writable: true });
  try {
    assert.equal(globalThis.xfOpenProject('notes'), true);
    await new Promise((r) => setTimeout(r));
    assert.match(at.href, /project=notes/);
  } finally {
    if (was) Object.defineProperty(globalThis, 'location', was); else delete globalThis.location;
    S.switching = false;
  }
});
