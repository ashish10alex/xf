// Beside a Markdown file pane 2 is the file rendered (ADR 0027): autoHidePane2
// leaves it, its keys scroll the preview, edits/saves keep it updated, and
// links navigate headings and cross-file anchors accurately.

import { test, beforeEach } from 'node:test';
import assert from 'node:assert/strict';
import * as cm from '../assets/vendor/codemirror.mjs';
import { gitHunks } from '../assets/git-hunks.js';
import { S, hooks, rightShown, showPlainFile, previewShown, setFocus, handleKey } from '../assets/state.js';
import { SRC, setSourceEditor, onEdit, sourceJumps } from '../assets/source.js';
import { MD, setBox, render, markdownShown, markdownPainted, shownReady, shownHTML, shownError, follow } from '../assets/markdown.js';

let postHandler = async () => ({ html: '' });
globalThis.fetch = async (url, init) => {
  const body = init && init.body ? JSON.parse(init.body) : null;
  const res = await postHandler(String(url), body);
  if (res && res._error) return new Response(JSON.stringify({ error: res._error }), { status: res._status || 500, headers: { 'Content-Type': 'application/json' } });
  return new Response(JSON.stringify(res || {}), { headers: { 'Content-Type': 'application/json' } });
};

let lang = '';
let keys = [];

function fakeBox(headings = {}, height = 400) {
  const box = {
    scrollTop: 0,
    clientHeight: height,
    scrollHeight: 2000,
    getBoundingClientRect: () => ({ top: 100, height }),
    scrollBy({ top }) { this.scrollTop += top; },
    querySelector(sel) {
      const m = /^\[id="(.+)"\]$/.exec(sel);
      if (!m) return null;
      const id = m[1].replace(/\\(.)/g, '$1');
      return headings[id] || null;
    },
  };
  return box;
}

function fakeHeading(top) {
  return {
    scrolled: false,
    getBoundingClientRect: () => ({ top }),
    scrollIntoView() { this.scrolled = true; },
  };
}

function fakeLink(href, file) {
  return {
    href,
    dataset: file ? { file } : {},
    getAttribute: (k) => (k === 'href' ? href : null),
  };
}

beforeEach(() => {
  Object.assign(S, { mode: 'project', overlay: null, zoomed: false, rightHidden: false, rightPeek: '', flash: '', focus: 'source', sel: null, view: null, plainFile: '', lineageOpen: false });
  S.boot = { root: '/p', autoHidePane2: true };
  Object.assign(SRC, { shown: true, root: '/p', file: '', view: null, dirty: false, stale: false, deleted: false, loading: false, error: '', editing: false, saving: false, conflict: null, diffing: false, inserting: false });
  Object.assign(MD, { root: '', file: '', html: '', error: '', ready: false });
  setSourceEditor(null);
  setBox(null);
  postHandler = async () => ({ html: '' });
  hooks.sourceShownNow = () => true;
  hooks.sourceLang = () => lang;
  hooks.markdownKey = (k) => { keys.push(k); return k === 'j'; };
  hooks.openFile = null;
  lang = '';
  keys = [];
});

test('pane 2 stays beside a Markdown file', () => {
  lang = 'markdown';
  showPlainFile('README.md');
  assert.equal(previewShown(), true);
  assert.equal(rightShown(), true);
});

test('pane 2 still hides beside another file with no action', () => {
  lang = 'python';
  showPlainFile('scripts/load.py');
  assert.equal(previewShown(), false);
  assert.equal(rightShown(), false);
});

test("pane 2's keys go to the preview", () => {
  lang = 'markdown';
  showPlainFile('README.md');
  setFocus('sql');
  assert.equal(handleKey('j'), true);
  assert.deepEqual(keys, ['j']);
});

test('the panes the preview stands for give it their keys', () => {
  lang = 'markdown';
  showPlainFile('README.md');
  S.lineageOpen = true;
  for (const p of ['actions', 'lineage', 'run', 'sql']) {
    setFocus(p);
    assert.equal(S.focus, 'sql', p);
  }
});

test('empty markdown file finishes rendering instead of staying stuck on rendering…', async () => {
  SRC.root = '/p';
  SRC.file = 'EMPTY.md';
  SRC.view = { file: 'EMPTY.md', text: '', hash: 'h0', lang: 'markdown' };
  postHandler = async () => ({ html: '' });
  assert.equal(shownReady(), false);
  await render();
  assert.equal(shownReady(), true);
  assert.equal(shownHTML(), '');
  assert.equal(shownError(), '');
});

test('project switch with the same filename does not show the old project HTML', async () => {
  SRC.root = '/proj-a';
  SRC.file = 'README.md';
  SRC.view = { file: 'README.md', text: '# A', hash: 'ha', lang: 'markdown' };
  postHandler = async () => ({ html: '<h1>A</h1>' });
  await render();
  assert.equal(shownHTML(), '<h1>A</h1>');

  SRC.root = '/proj-b';
  SRC.view = { file: 'README.md', text: '# B', hash: 'hb', lang: 'markdown' };
  assert.equal(shownReady(), false);
  assert.equal(shownHTML(), '');
});

test('render error for a new file clears the previous file HTML', async () => {
  SRC.root = '/p';
  SRC.file = 'A.md';
  SRC.view = { file: 'A.md', text: '# A', hash: 'ha', lang: 'markdown' };
  postHandler = async () => ({ html: '<h1>A</h1>' });
  await render();
  assert.equal(shownHTML(), '<h1>A</h1>');

  SRC.file = 'B.md';
  SRC.view = { file: 'B.md', text: '# B', hash: 'hb', lang: 'markdown' };
  postHandler = async () => ({ _error: 'boom', _status: 500 });
  await render();
  assert.equal(shownHTML(), '');
  assert.equal(shownError(), 'boom');
});

test('same-file heading links match case-insensitively, user-content-, encoded slugs and bare #', () => {
  SRC.root = '/p';
  SRC.file = 'docs/DATAFLOW.md';
  const cars = fakeHeading(350);
  const report = fakeHeading(600);
  const box = fakeBox({ 'md-cars': cars, 'md-daily-production-report': report });
  box.scrollTop = 50;
  setBox(box);

  follow(fakeLink('#Cars'));
  assert.equal(box.scrollTop, 50 + 350 - 100 - 12);

  box.scrollTop = 0;
  follow(fakeLink('#user-content-cars'));
  assert.equal(box.scrollTop, 350 - 100 - 12);

  box.scrollTop = 0;
  follow(fakeLink('#Daily%20Production%20Report'));
  assert.equal(box.scrollTop, 600 - 100 - 12);

  follow(fakeLink('#'));
  assert.equal(box.scrollTop, 0);

  follow(fakeLink('#missing'));
  assert.equal(S.flash, 'no heading #missing in docs/DATAFLOW.md');
});

test('cross-file markdown link scrolls to its #heading once the target file paints', async () => {
  SRC.root = '/p';
  SRC.file = 'docs/README.md';
  SRC.view = { file: 'docs/README.md', text: '[Engines](DATAFLOW.md#engines)', hash: 'h1', lang: 'markdown' };
  const engines = fakeHeading(520);
  const box = fakeBox({ 'md-engines': engines });
  box.scrollTop = 180;
  setBox(box);

  const opened = [];
  hooks.openFile = async (file, opts) => {
    opened.push({ file, opts });
    // Simulate autosave flushing README.md before switching files.
    markdownShown(SRC.view, true);
    SRC.file = file;
    SRC.view = { file, text: '## Engines', hash: 'h2', lang: 'markdown' };
  };
  postHandler = async (_u, body) => ({ html: body.file === 'docs/DATAFLOW.md' ? '<h2 id="md-engines">Engines</h2>' : '<p>readme</p>' });

  follow(fakeLink('DATAFLOW.md#engines', 'docs/DATAFLOW.md'));
  await new Promise((r) => setTimeout(r, 0));
  assert.deepEqual(opened, [{ file: 'docs/DATAFLOW.md', opts: { edit: false } }]);

  await render();
  markdownPainted('/p', 'docs/DATAFLOW.md');
  assert.equal(box.scrollTop, 180 + 520 - 100 - 12);
});

test('switching markdown files without a hash resets scroll while editing keeps it', async () => {
  SRC.root = '/p';
  SRC.file = 'docs/A.md';
  SRC.view = { file: 'docs/A.md', text: '# A', hash: 'ha', lang: 'markdown' };
  const box = fakeBox();
  box.scrollTop = 300;
  setBox(box);

  postHandler = async () => ({ html: '<h1>A</h1>' });
  await render();
  markdownPainted('/p', 'docs/A.md');
  assert.equal(box.scrollTop, 0);

  // User scrolls down and edits the same file: scroll stays put.
  box.scrollTop = 240;
  postHandler = async () => ({ html: '<h1>A edited</h1>' });
  await render();
  markdownPainted('/p', 'docs/A.md');
  assert.equal(box.scrollTop, 240);

  // Switching to B.md resets scroll to top.
  SRC.file = 'docs/B.md';
  SRC.view = { file: 'docs/B.md', text: '# B', hash: 'hb', lang: 'markdown' };
  postHandler = async () => ({ html: '<h1>B</h1>' });
  await render();
  markdownPainted('/p', 'docs/B.md');
  assert.equal(box.scrollTop, 0);
});

test('non-markdown link with #L42 passes 0-based line to openFile', () => {
  SRC.root = '/p';
  SRC.file = 'docs/README.md';
  const opened = [];
  hooks.openFile = (file, opts) => { opened.push({ file, opts }); };

  follow(fakeLink('../definitions/orders.sqlx#L42', 'definitions/orders.sqlx'));
  assert.deepEqual(opened, [{ file: 'definitions/orders.sqlx', opts: { edit: false, line: 41 } }]);
});

test('onEdit clamps stale jump-list positions instead of throwing and freezing dirty, autosave and preview', async () => {
  const mkState = (doc) => cm.EditorState.create({ doc, extensions: [gitHunks(() => {})] });
  let state = mkState('x'.repeat(200));
  const fakeEd = {
    view: {
      get state() { return state; },
      dispatch() {},
      scrollDOM: { scrollTop: 0 },
    },
    doc: () => state.doc.toString(),
    set(text) { state = mkState(text); },
    setReadOnly() {},
  };

  S.boot = { root: '/p', autoHidePane2: true, sourceAutosaveMs: 10 };
  SRC.root = '/p';
  SRC.file = 'docs/README.md';
  SRC.view = { file: 'docs/README.md', text: 'x'.repeat(200), hash: 'h1', lang: 'markdown' };
  setSourceEditor(fakeEd);

  // Record a jump near the end of the 200-char file.
  sourceJumps.addAt(0, 190);

  // Now simulate the file shrinking externally to 20 chars and reloading.
  state = mkState('# Short\n\nhello world');
  SRC.view = { file: 'docs/README.md', text: state.doc.toString(), hash: 'h2', lang: 'markdown' };

  let edited = 0;
  const saved = [];
  postHandler = async (url, body) => {
    if (url.includes('/api/source/save')) {
      saved.push(body);
      return { file: body.file, text: body.text, hash: 'h3', lang: 'markdown' };
    }
    return { html: '<p>ok</p>' };
  };
  const prev = hooks.markdownEdited;
  hooks.markdownEdited = () => { edited++; };
  try {
    const tr = state.update({ changes: { from: state.doc.length, insert: '\nmore' } });
    state = tr.state;
    onEdit({ docChanged: true, changes: tr.changes, state });
    assert.equal(SRC.dirty, true);
    assert.equal(edited, 1);
    await new Promise((r) => setTimeout(r, 30));
    assert.equal(saved.length, 1);
    assert.equal(saved[0].file, 'docs/README.md');
    assert.match(saved[0].text, /more$/);
    assert.equal(SRC.dirty, false);
  } finally {
    hooks.markdownEdited = prev;
  }
});
