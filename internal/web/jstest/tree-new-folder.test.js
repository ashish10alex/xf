// Adding a new folder in the file tree: A key, right-click menu's New Folder…
// on a folder or empty space, and submitting without a trailing slash.

import { test, beforeEach, afterEach } from 'node:test';
import assert from 'node:assert/strict';
import { S } from '../assets/state.js';
import { T, key, rows, rowMenu, submitPrompt, refreshNow } from '../assets/tree.js';
import { menuItems, pickMenuItem, closeMenu } from '../assets/ctx-menu.js';

let posts, dirsOnDisk;

globalThis.fetch = async (url, init = {}) => {
  const u = String(url);
  if (u.endsWith('/api/files/new')) {
    const body = JSON.parse(init.body);
    posts.push(body);
    if (dirsOnDisk.includes(body.path)) {
      return new Response(JSON.stringify({ error: body.path + '/ already exists', kind: 'exists' }), {
        status: 409, headers: { 'Content-Type': 'application/json' },
      });
    }
    if (body.path === 'bad') {
      return new Response(JSON.stringify({ error: 'no room' }), {
        status: 422, headers: { 'Content-Type': 'application/json' },
      });
    }
    if (body.dir) dirsOnDisk.push(body.path);
    return new Response(JSON.stringify({ ok: true, message: 'made ' + body.path }), {
      headers: { 'Content-Type': 'application/json' },
    });
  }
  if (u.includes('/api/files')) {
    return new Response(JSON.stringify({
      files: [{ path: 'definitions/a.sqlx' }, { path: 'README.md' }],
      dirs: [...dirsOnDisk],
      git: true,
    }), { headers: { 'Content-Type': 'application/json' } });
  }
  return new Response('{}', { headers: { 'Content-Type': 'application/json' } });
};

beforeEach(() => {
  posts = [];
  dirsOnDisk = [];
  S.mode = 'project';
  S.plainFile = '';
  S.boot = { ...(S.boot || {}), root: '/r/shop', sep: '/' };
  key('noop');
  Object.assign(T, {
    view: 'files', shown: true, loaded: true, prompt: null, filtering: false, filter: '',
    files: [{ path: 'definitions/a.sqlx' }, { path: 'README.md' }], dirs: [], open: { definitions: true },
  });
});

afterEach(() => {
  closeMenu();
});

test('A opens a new-folder prompt in the current folder (from folder or file)', () => {
  T.cursor = 'definitions';
  assert.equal(key('A'), true);
  assert.deepEqual(T.prompt, { kind: 'new', path: 'definitions', value: 'definitions/', dir: true });

  T.prompt = null;
  T.cursor = 'definitions/a.sqlx';
  assert.equal(key('A'), true);
  assert.deepEqual(T.prompt, { kind: 'new', path: 'definitions', value: 'definitions/', dir: true });

  T.prompt = null;
  T.cursor = 'README.md';
  assert.equal(key('A'), true);
  assert.deepEqual(T.prompt, { kind: 'new', path: '', value: '', dir: true });
});

test('submitting a new-folder prompt posts dir: true without needing a trailing slash', async () => {
  T.cursor = 'definitions';
  key('A');
  T.prompt.value = 'definitions/staging';
  await submitPrompt();

  assert.deepEqual(posts, [{ path: 'definitions/staging', dir: true }]);
  assert.equal(T.prompt, null);
  assert.equal(T.cursor, 'definitions/staging');
  assert.equal(T.open['definitions/staging'], true);
  assert.equal(S.plainFile, '');
});

test('submitting a new-folder prompt strips trailing slashes and ignores an unchanged folder prefix', async () => {
  T.cursor = 'definitions';
  key('A');
  await submitPrompt(); // value is still 'definitions/'
  assert.deepEqual(posts, []);
  assert.equal(T.prompt, null);

  key('A');
  T.prompt.value = 'definitions/marts/';
  await submitPrompt();
  assert.deepEqual(posts, [{ path: 'definitions/marts', dir: true }]);
});

test('a new folder that already exists closes the prompt and goes to it', async () => {
  dirsOnDisk.push('definitions/staging');
  T.cursor = 'definitions';
  key('A');
  T.prompt.value = 'definitions/staging';
  await submitPrompt();
  assert.equal(T.prompt, null);
  assert.equal(T.cursor, 'definitions/staging');
  assert.equal(S.flash, 'definitions/staging/ already exists');
});

test('another error keeps the prompt open and shows the error in it until the name changes', async () => {
  T.cursor = 'README.md';
  key('A');
  T.prompt.value = 'bad';
  await submitPrompt();
  assert.equal(T.prompt.error, 'no room');
  assert.equal(T.prompt.busy, false);
});

test('a still makes a file by default and a folder when ending with /', async () => {
  T.cursor = 'definitions';
  key('a');
  assert.equal(T.prompt.dir, false);
  T.prompt.value = 'definitions/sub/';
  await submitPrompt();
  assert.deepEqual(posts, [{ path: 'definitions/sub', dir: true }]);
});

test('right-click menu on a folder and empty space offers New Folder…, not on a file', () => {
  const dirRow = rows().find((r) => r.path === 'definitions');
  rowMenu(dirRow, { x: 10, y: 10 });
  const dirItems = menuItems();
  assert.deepEqual(dirItems.slice(0, 2), [
    { label: 'New File…', key: 'a', off: '' },
    { label: 'New Folder…', key: 'A', off: '' },
  ]);
  pickMenuItem(1);
  assert.deepEqual(T.prompt, { kind: 'new', path: 'definitions', value: 'definitions/', dir: true });

  T.prompt = null;
  rowMenu(null, { x: 10, y: 10 });
  const rootItems = menuItems();
  assert.deepEqual(rootItems.slice(0, 2), [
    { label: 'New File…', key: 'a', off: '' },
    { label: 'New Folder…', key: 'A', off: '' },
  ]);
  pickMenuItem(1);
  assert.deepEqual(T.prompt, { kind: 'new', path: '', value: '', dir: true });

  const fileRow = rows().find((r) => r.path === 'README.md');
  rowMenu(fileRow, { x: 10, y: 10 });
  const labels = menuItems().map((x) => x.label);
  assert.equal(labels.includes('New Folder…'), false);
  assert.equal(labels.includes('New File…'), false);
});

test('refreshNow immediately reloads files and folders and clears refreshing state', async () => {
  dirsOnDisk.push('external-dir');
  const p = refreshNow();
  assert.equal(T.refreshing, true);
  await p;
  assert.equal(T.refreshing, false);
  assert.deepEqual(T.dirs, ['external-dir']);
});
