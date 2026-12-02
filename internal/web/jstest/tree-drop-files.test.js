// Files dropped onto the file tree from outside the page (Finder, the
// desktop) are copied into the folder under them via /api/files/drop,
// folders walked; when some are there already the tree asks y (replace),
// n (copy the rest) or esc (copy nothing).

import { test, beforeEach, afterEach } from 'node:test';
import assert from 'node:assert/strict';
import { S } from '../assets/state.js';
import { SRC } from '../assets/source.js';
import { T, key, outsideOver, dragOver, dragLeave, endDrag, readDropped, dropFiles, startDrag, hasFiles, maxDropFiles } from '../assets/tree.js';

let drops = [];   // {path, replace, body}
let made = [];    // folders /api/files/new made
let taken = [];   // paths the check says are there

globalThis.fetch = async (url, opts) => {
  const u = new URL(url, 'http://x');
  const json = (v, status = 200) => new Response(JSON.stringify(v), { status, headers: { 'Content-Type': 'application/json' } });
  if (u.pathname === '/api/files/drop/check') {
    const { paths } = JSON.parse(opts.body);
    return json({ exists: paths.filter((p) => taken.includes(p)).map((path) => ({ path, kind: 'file' })) });
  }
  if (u.pathname === '/api/files/drop') {
    assert.equal(opts.headers['Content-Type'], 'application/octet-stream');
    drops.push({ path: u.searchParams.get('path'), replace: u.searchParams.get('replace') === '1', body: await opts.body.text() });
    return json({ ok: true, message: 'copied' });
  }
  if (u.pathname === '/api/files/new') { made.push(JSON.parse(opts.body).path); return json({ ok: true }); }
  if (u.pathname === '/api/files') return json({ files: [], dirs: [], git: true });
  return json({});
};

// Fake file system entries, as webkitGetAsEntry gives them.
const fileEntry = (name, text) => ({ isFile: true, isDirectory: false, name, file: (ok) => ok(new Blob([text])) });
const dirEntry = (name, children) => ({
  isFile: false, isDirectory: true, name,
  createReader() {
    // Two batches, as Chrome gives a big folder's entries.
    const batches = [children.slice(0, 1), children.slice(1), []];
    return { readEntries: (ok) => ok(batches.shift() || []) };
  },
});

beforeEach(() => {
  drops = []; made = []; taken = [];
  S.mode = 'project';
  S.boot = { ...(S.boot || {}), root: '/r/drop', sep: '/' };
  SRC.file = ''; SRC.dirty = false;
  key('noop');
  Object.assign(T, { view: 'files', shown: true, loaded: true, prompt: null, filtering: false, filter: '', drag: null, open: {} });
});

afterEach(() => { endDrag(); T.prompt = null; });

test('hasFiles tells a drag of files from outside from anything else', () => {
  assert.equal(hasFiles({ types: ['Files'] }), true);
  assert.equal(hasFiles({ types: ['text/plain'] }), false);
  assert.equal(hasFiles(null), false);
});

test('a drag of files from outside marks the folder under it, and ends when it leaves the tree', () => {
  assert.equal(outsideOver('assets', null), true);
  assert.deepEqual(T.drag, { from: '', files: true, over: 'assets' });
  assert.equal(outsideOver('', null), true, 'the root takes files too');
  assert.equal(T.drag.over, '');
  dragLeave();
  assert.equal(T.drag, null);
});

test('a drag of files from outside does not start while a prompt is open, nor take over a move', () => {
  T.prompt = { kind: 'new', path: '', value: '' };
  assert.equal(outsideOver('assets', null), false);
  assert.equal(T.drag, null);
  T.prompt = null;
  startDrag('README.md');
  assert.equal(outsideOver('assets', null), false);
  assert.equal(T.drag.files, undefined);
  assert.equal(dragOver('assets', null), true, 'the move still goes on');
});

test('readDropped walks folders, batch by batch, and keeps empty ones', async () => {
  const got = await readDropped([
    { entry: fileEntry('logo.png', 'png') },
    { entry: dirEntry('icons', [fileEntry('a.svg', 'a'), dirEntry('empty', []), fileEntry('b.svg', 'b')]) },
    { file: new Blob(['plain']), name: 'plain.txt' },
  ]);
  assert.deepEqual(got.files.map((f) => f.path), ['logo.png', 'icons/a.svg', 'icons/b.svg', 'plain.txt']);
  assert.deepEqual(got.dirs, ['icons/empty']);
});

test('dropped files are copied into the folder, their bodies as they are', async () => {
  outsideOver('assets', null);
  const ok = await dropFiles('assets', [{ entry: fileEntry('logo.png', 'png') }, { entry: dirEntry('icons', [fileEntry('a.svg', 'a'), dirEntry('empty', [])]) }]);
  assert.equal(ok, true);
  assert.equal(T.drag, null);
  assert.deepEqual(drops.map((d) => [d.path, d.replace, d.body]).sort(), [['assets/icons/a.svg', false, 'a'], ['assets/logo.png', false, 'png']]);
  assert.deepEqual(made, ['assets/icons/empty']);
  assert.equal(T.open.assets, true, 'the folder opens to show them');
  assert.match(S.flash, /copied 2 files into assets\//);
});

test('a drop onto the root copies to the root', async () => {
  await dropFiles('', [{ entry: fileEntry('notes.md', 'n') }]);
  assert.deepEqual(drops.map((d) => d.path), ['notes.md']);
  assert.match(S.flash, /copied notes\.md into the project root/);
});

test('files there already are asked about: y replaces them', async () => {
  taken = ['assets/logo.png'];
  const items = [{ entry: fileEntry('logo.png', 'new') }, { entry: fileEntry('other.png', 'o') }];
  assert.equal(await dropFiles('assets', items), false);
  assert.equal(T.prompt.kind, 'drop');
  assert.deepEqual(T.prompt.taken.map((t) => t.path), ['assets/logo.png']);
  assert.equal(drops.length, 0, 'nothing copied before the answer');
  key('y');
  await new Promise((r) => setTimeout(r, 10));
  assert.equal(T.prompt, null);
  assert.deepEqual(drops.map((d) => [d.path, d.replace]).sort(), [['assets/logo.png', true], ['assets/other.png', false]]);
});

test('n copies only the files not there; esc copies nothing', async () => {
  taken = ['assets/logo.png'];
  const items = () => [{ entry: fileEntry('logo.png', 'new') }, { entry: fileEntry('other.png', 'o') }];
  await dropFiles('assets', items());
  key('n');
  await new Promise((r) => setTimeout(r, 10));
  assert.deepEqual(drops.map((d) => d.path), ['assets/other.png']);
  assert.match(S.flash, /kept the 1 there/);

  drops = [];
  await dropFiles('assets', items());
  key('esc');
  await new Promise((r) => setTimeout(r, 10));
  assert.equal(T.prompt, null);
  assert.equal(drops.length, 0);
});

test('a drop over the open file with unsaved changes is refused', async () => {
  SRC.file = 'assets/logo.png';
  SRC.dirty = true;
  assert.equal(await dropFiles('assets', [{ entry: fileEntry('logo.png', 'x') }]), false);
  assert.equal(drops.length, 0);
  assert.equal(T.prompt, null);
});

test('a drop of more than maxDropFiles files is refused', async () => {
  const many = Array.from({ length: maxDropFiles + 1 }, (_, i) => fileEntry('f' + i, ''));
  assert.equal(await dropFiles('', [{ entry: dirEntry('big', many) }]), false);
  assert.equal(drops.length, 0);
  assert.match(S.flash, /over 2000 files/);
});
