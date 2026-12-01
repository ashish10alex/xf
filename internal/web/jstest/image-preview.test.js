// Image files preview in the source pane: raster images open without a text
// editor, SVGs open in preview with a toggle to edit their XML source, and
// zoom/background keys and disk reloads behave cleanly.

import { test, beforeEach } from 'node:test';
import assert from 'node:assert/strict';
import { S, showPlainFile } from '../assets/state.js';
import {
  SRC, setSourceEditor, showingImage, imageURL, imageZoom, imageReset,
  imageCycleBg, toggleImageSource, sourceKey, editSource, save, checkDisk, goToLine,
} from '../assets/source.js';
import { formatBytes, formatLabel } from '../assets/image-view.js';
import { BUF } from '../assets/buffers.js';

let files = {};
let ed;

function fakeEditor(initial = '') {
  let docText = initial;
  const view = {
    hasFocus: false,
    scrollDOM: { scrollTop: 0 },
    state: {
      doc: {
        get length() { return docText.length; },
        get lines() { return docText.split('\n').length; },
        line: (n) => {
          const lines = docText.split('\n');
          let from = 0;
          for (let i = 0; i < n - 1 && i < lines.length; i++) from += lines[i].length + 1;
          return { from, length: (lines[n - 1] || '').length };
        },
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

const flush = () => new Promise((r) => setTimeout(r, 20));

globalThis.fetch = async (url) => {
  const u = new URL(url, 'http://127.0.0.1');
  if (u.pathname === '/api/source') {
    const f = u.searchParams.get('file');
    if (files[f]) return Response.json(files[f]);
    return new Response(JSON.stringify({ error: 'file is no longer on disk', kind: 'deleted' }), { status: 404, headers: { 'Content-Type': 'application/json' } });
  }
  return Response.json({});
};

beforeEach(() => {
  files = {
    'assets/diagram.png': { file: 'assets/diagram.png', text: '', hash: 'png-h1', lang: '', image: { mime: 'image/png', size: 20480 } },
    'assets/icon.svg': { file: 'assets/icon.svg', text: '<svg>\n<rect/>\n</svg>', hash: 'svg-h1', lang: '', image: { mime: 'image/svg+xml', size: 21, source: true } },
    'definitions/a.sqlx': { file: 'definitions/a.sqlx', text: 'SELECT 1\n', hash: 'sql-h1', lang: 'sqlx' },
  };
  Object.assign(S, {
    mode: 'project', key: 'proj', overlay: null, focus: 'source', sel: null, view: null, anchor: null,
    recent: [], back: [], plainFile: '', flash: '', boot: { root: '/p', sourceAutosaveMs: 0, resume: {} },
  });
  Object.assign(SRC, {
    shown: true, root: '/p', file: '', view: null, dirty: false, stale: false, deleted: false,
    loading: false, error: '', editing: false, saving: false, conflict: null, diffing: false,
    imageSource: false, imageZoom: 'fit', imageBg: 'checker',
  });
  BUF.root = '/p';
  BUF.list = [];
  ed = fakeEditor('');
  setSourceEditor(ed);
});

test('raster image opens in preview mode without focusing CodeMirror or allowing save', async () => {
  showPlainFile('assets/diagram.png');
  await flush();
  assert.equal(showingImage(), true);
  assert.equal(SRC.error, '');
  assert.equal(SRC.editing, false);
  assert.equal(BUF.list.some((b) => b.file === 'assets/diagram.png'), true);

  editSource();
  assert.equal(SRC.editing, false, 'editSource does not focus the editor on a raster image');
  assert.equal(await save(), false);
  assert.match(S.flash, /is an image/);
});

test('raster image loads even before CodeMirror has mounted', async () => {
  setSourceEditor(null);
  showPlainFile('assets/diagram.png');
  await flush();
  assert.equal(showingImage(), true);
  assert.equal(SRC.view.hash, 'png-h1');
  assert.equal(BUF.list.some((b) => b.file === 'assets/diagram.png'), true);
});

test('zoom, background and fit keys work in image preview and survive disk reload', async () => {
  showPlainFile('assets/diagram.png');
  await flush();

  assert.equal(SRC.imageZoom, 'fit');
  assert.equal(sourceKey('+'), true);
  assert.equal(SRC.imageZoom, 1.25);
  assert.equal(sourceKey('-'), true);
  assert.equal(SRC.imageZoom, 1);
  assert.equal(sourceKey('0'), true);
  assert.equal(SRC.imageZoom, 'fit');
  assert.equal(sourceKey('1'), true);
  assert.equal(SRC.imageZoom, 1);

  imageZoom(1, 0.4); // from explicit scale when not fit -> 1.25
  assert.equal(SRC.imageZoom, 1.25);
  imageReset('fit');
  imageZoom(1, 0.4); // from 'fit' with fitted scale 0.4 -> 0.5
  assert.equal(SRC.imageZoom, 0.5);

  assert.equal(SRC.imageBg, 'checker');
  assert.equal(sourceKey('b'), true);
  assert.equal(SRC.imageBg, 'dark');
  imageCycleBg();
  assert.equal(SRC.imageBg, 'light');
  imageCycleBg();
  assert.equal(SRC.imageBg, 'checker');

  // Disk update keeps current zoom while updating hash for cache-busted URL.
  files['assets/diagram.png'] = { ...files['assets/diagram.png'], hash: 'png-h2', image: { mime: 'image/png', size: 22000 } };
  await checkDisk();
  assert.equal(SRC.view.hash, 'png-h2');
  assert.equal(SRC.imageZoom, 0.5);
  assert.equal(imageURL(SRC.file, SRC.view.hash), '/api/source/image?file=assets%2Fdiagram.png&project=proj&v=png-h2');

  // Switching to another file resets zoom back to fit.
  showPlainFile('assets/icon.svg');
  await flush();
  assert.equal(SRC.imageZoom, 'fit');
});

test('SVG defaults to preview, toggles to editable source, and goToLine opens source', async () => {
  showPlainFile('assets/icon.svg');
  await flush();
  assert.equal(showingImage(), true);
  assert.equal(ed.doc(), '<svg>\n<rect/>\n</svg>');

  // 's' toggles SVG to source mode.
  assert.equal(sourceKey('s'), true);
  assert.equal(SRC.imageSource, true);
  assert.equal(showingImage(), false);

  toggleImageSource();
  assert.equal(showingImage(), true);

  // goToLine (e.g. from search results) switches SVG to source view.
  goToLine('assets/icon.svg', '', 1, 0);
  assert.equal(SRC.imageSource, true);
  assert.equal(showingImage(), false);
});

test('formatBytes and formatLabel format image metadata', () => {
  assert.equal(formatBytes(512), '512 B');
  assert.equal(formatBytes(2048), '2.0 KB');
  assert.equal(formatBytes(2 * 1024 * 1024), '2.00 MB');
  assert.equal(formatLabel('image/png'), 'PNG');
  assert.equal(formatLabel('image/svg+xml'), 'SVG');
});
