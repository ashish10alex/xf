// Beside a Markdown file pane 2 is the file rendered (ADR 0027): autoHidePane2
// leaves it, its keys scroll the preview, edits/saves keep it updated, and
// links navigate headings and cross-file anchors accurately.

import { test, beforeEach } from 'node:test';
import assert from 'node:assert/strict';
import * as cm from '../assets/vendor/codemirror.mjs';
import { gitHunks } from '../assets/git-hunks.js';
import { S, hooks, rightShown, showPlainFile, previewShown, setFocus, handleKey } from '../assets/state.js';
import { SRC, setSourceEditor, onEdit, sourceJumps } from '../assets/source.js';
import { MD, H, setBox, render, markdownShown, markdownEdited, markdownCursor, markdownPainted, shownReady, shownHTML, shownError, follow, collectAnchors, previewYForLine, syncScrollTarget, syncCursorTarget, syncPreview } from '../assets/markdown.js';

// The preview's own keys, before each test puts a stand-in in their place.
const realMarkdownKey = hooks.markdownKey;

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
  Object.assign(H, { back: [], ahead: [] });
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

// The tabs of pane 2 the preview stands in for don't change unseen, which
// gave the keys to lineage.
test('tab leaves the keys in the preview', () => {
  lang = 'markdown';
  showPlainFile('README.md');
  setFocus('sql');
  const cols = S.cols.shown;
  for (const k of ['tab', 'tab', 'shift+tab', 'shift+tab', 'shift+tab']) {
    assert.equal(handleKey(k), true);
    assert.deepEqual([S.focus, S.lineageOpen, S.cols.shown], ['sql', false, cols], k);
  }
  assert.equal(handleKey('j'), true);
});

test('⌘z and ctrl+z zoom the preview, and esc unzooms it', () => {
  lang = 'markdown';
  showPlainFile('README.md');
  setFocus('sql');
  hooks.markdownKey = realMarkdownKey;
  for (const k of ['cmd+z', 'ctrl+z']) {
    assert.equal(handleKey(k), true);
    assert.equal(S.zoomed, true, k + ' zooms');
    assert.equal(handleKey(k), true);
    assert.equal(S.zoomed, false, k + ' again unzooms');
    handleKey(k);
    assert.equal(handleKey('esc'), true);
    assert.equal(S.zoomed, false, 'esc unzooms');
  }
});

test('⌘z or ctrl+z from another pane gives the preview the keys and zooms it', async () => {
  const { togglePreviewZoom } = await import('../assets/state.js');
  lang = 'markdown';
  showPlainFile('README.md');
  setFocus('source');
  assert.equal(togglePreviewZoom(), true);
  assert.equal(S.focus, 'sql');
  assert.equal(S.zoomed, true);
  assert.equal(togglePreviewZoom(), true);
  assert.equal(S.zoomed, false);
  lang = 'python';
  showPlainFile('scripts/load.py');
  assert.equal(togglePreviewZoom(), false, 'no preview, no zoom');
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

test('a footnote link finds its note and back by the id it was rendered with', () => {
  SRC.root = '/p';
  SRC.file = 'README.md';
  const note = fakeHeading(800);
  const ref = fakeHeading(300);
  const box = fakeBox({ 'md-fn:1': note, 'md-fnref:1': ref });
  setBox(box);

  follow(fakeLink('#md-fn:1'));
  assert.equal(box.scrollTop, 800 - 100 - 12);

  box.scrollTop = 0;
  follow(fakeLink('#md-fnref:1'));
  assert.equal(box.scrollTop, 300 - 100 - 12);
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

test('ctrl+o comes back from a heading link and ctrl+i goes there again', () => {
  SRC.root = '/p';
  SRC.file = 'README.md';
  const box = fakeBox({ 'md-cars': fakeHeading(700) });
  box.scrollTop = 150;
  setBox(box);
  hooks.markdownKey = realMarkdownKey;
  setFocus('sql');

  follow(fakeLink('#missing'));
  assert.equal(box.scrollTop, 150, 'a missing heading goes nowhere');
  follow(fakeLink('#cars'));
  const atCars = 150 + 700 - 100 - 12;
  assert.equal(box.scrollTop, atCars);

  assert.equal(realMarkdownKey('ctrl+o'), true);
  assert.equal(box.scrollTop, 150);
  assert.equal(realMarkdownKey('ctrl+o'), true);
  assert.equal(S.flash, 'nothing to go back to');
  assert.equal(box.scrollTop, 150);
  assert.equal(realMarkdownKey('ctrl+i'), true);
  assert.equal(box.scrollTop, atCars);
  assert.equal(realMarkdownKey('ctrl+i'), true);
  assert.equal(S.flash, 'nothing to go forward to');
});

test('ctrl+o comes back from another Markdown file to where the preview was', async () => {
  SRC.root = '/p';
  SRC.file = 'docs/README.md';
  SRC.view = { file: 'docs/README.md', text: '[Engines](DATAFLOW.md)', hash: 'h1', lang: 'markdown' };
  const box = fakeBox();
  box.scrollTop = 420;
  setBox(box);
  hooks.markdownKey = realMarkdownKey;
  const opened = [];
  hooks.openFile = async (file, opts) => {
    opened.push({ file, opts });
    SRC.file = file;
    SRC.view = { file, text: '# ' + file, hash: file, lang: 'markdown' };
  };
  postHandler = async (_u, body) => ({ html: '<h1>' + body.file + '</h1>' });
  await render();
  markdownPainted('/p', 'docs/README.md');
  box.scrollTop = 420;

  follow(fakeLink('DATAFLOW.md', 'docs/DATAFLOW.md'));
  await new Promise((r) => setTimeout(r, 0));
  await render();
  markdownPainted('/p', 'docs/DATAFLOW.md');
  assert.equal(box.scrollTop, 0);
  box.scrollTop = 90;

  assert.equal(realMarkdownKey('ctrl+o'), true);
  await new Promise((r) => setTimeout(r, 0));
  assert.deepEqual(opened.map((o) => o.file), ['docs/DATAFLOW.md', 'docs/README.md']);
  await render();
  markdownPainted('/p', 'docs/README.md');
  assert.equal(box.scrollTop, 420);

  assert.equal(realMarkdownKey('ctrl+i'), true);
  await new Promise((r) => setTimeout(r, 0));
  await render();
  markdownPainted('/p', 'docs/DATAFLOW.md');
  assert.equal(SRC.file, 'docs/DATAFLOW.md');
  assert.equal(box.scrollTop, 90);
});

test('ctrl+o stays put when unsaved changes refuse the other file', async () => {
  SRC.root = '/p';
  SRC.file = 'docs/B.md';
  const box = fakeBox({ 'md-x': fakeHeading(500) });
  setBox(box);
  hooks.markdownKey = realMarkdownKey;
  hooks.openFile = async (file) => { SRC.file = file; };
  box.scrollTop = 60;
  follow(fakeLink('A.md', 'docs/A.md'));
  await new Promise((r) => setTimeout(r, 0));
  assert.equal(SRC.file, 'docs/A.md');

  hooks.openFile = async () => {}; // refused
  realMarkdownKey('ctrl+o');
  await new Promise((r) => setTimeout(r, 0));
  assert.equal(SRC.file, 'docs/A.md');
  hooks.openFile = async (file) => { SRC.file = file; };
  realMarkdownKey('ctrl+o');
  await new Promise((r) => setTimeout(r, 0));
  assert.equal(SRC.file, 'docs/B.md', 'the place was kept');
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

// ---- editor-to-preview scroll and cursor following ----

function makeSyncFixture({ lines = 100, edHeight = 400, lineHeight = 20, pvHeight = 400, pvScrollHeight = 2400, anchorSpec = [] }) {
  const text = Array.from({ length: lines }, (_, i) => `line ${i + 1}`).join('\n');
  let state = cm.EditorState.create({ doc: text });
  const edListeners = {};
  const scroller = {
    scrollTop: 0,
    clientHeight: edHeight,
    scrollHeight: lines * lineHeight + 8,
    getBoundingClientRect: () => ({ top: 100, height: edHeight }),
    addEventListener(type, fn) { (edListeners[type] ||= new Set()).add(fn); },
    removeEventListener(type, fn) { if (edListeners[type]) edListeners[type].delete(fn); },
    emit(type) { for (const fn of (edListeners[type] || [])) fn(); },
  };
  const view = {
    get state() { return state; },
    dispatch() {},
    documentPadding: { top: 4, bottom: 4 },
    scrollDOM: scroller,
    lineBlockAtHeight(h) {
      const idx = Math.max(0, Math.min(lines - 1, Math.floor(h / lineHeight)));
      const ln = state.doc.line(idx + 1);
      return { from: ln.from, to: ln.to, top: idx * lineHeight, bottom: (idx + 1) * lineHeight, height: lineHeight };
    },
    lineBlockAt(pos) {
      const ln = state.doc.lineAt(pos);
      const idx = ln.number - 1;
      return { from: ln.from, to: ln.to, top: idx * lineHeight, bottom: (idx + 1) * lineHeight, height: lineHeight };
    },
    coordsAtPos(pos) {
      const b = this.lineBlockAt(pos);
      return { top: 100 + b.top + 4 - scroller.scrollTop, bottom: 100 + b.bottom + 4 - scroller.scrollTop };
    },
    setCursor(lineNum) {
      const ln = state.doc.line(Math.max(1, Math.min(lines, lineNum)));
      state = state.update({ selection: { anchor: ln.from } }).state;
    },
  };
  const ed = { view, doc: () => state.doc.toString(), set(t) { state = cm.EditorState.create({ doc: t }); }, setReadOnly() {} };

  const pvListeners = {};
  let currentAnchors = anchorSpec;
  const pvBox = {
    scrollTop: 0,
    clientHeight: pvHeight,
    scrollHeight: pvScrollHeight,
    getBoundingClientRect: () => ({ top: 100, height: pvHeight }),
    scrollBy({ top }) { this.scrollTop = Math.max(0, Math.min(this.scrollHeight - this.clientHeight, this.scrollTop + top)); },
    addEventListener(type, fn) { (pvListeners[type] ||= new Set()).add(fn); },
    removeEventListener(type, fn) { if (pvListeners[type]) pvListeners[type].delete(fn); },
    emit(type) { for (const fn of (pvListeners[type] || [])) fn(); },
    querySelector: () => null,
    querySelectorAll(sel) {
      if (sel !== '[data-line]') return [];
      return currentAnchors.map((_, i) => ({
        getAttribute: (k) => (k === 'data-line' && currentAnchors[i] ? String(currentAnchors[i].line) : null),
        // Matches real DOM: boxTop (100) + docPadding (12) + live docY - box.scrollTop
        getBoundingClientRect: () => ({ top: 100 + 12 + (currentAnchors[i] ? currentAnchors[i].y : 0) - pvBox.scrollTop }),
      }));
    },
    setAnchors(spec, newScrollHeight) {
      currentAnchors = spec;
      if (newScrollHeight != null) pvBox.scrollHeight = newScrollHeight;
    },
  };
  return { ed, view, scroller, pvBox, text };
}

const nextFrame = () => new Promise((r) => setTimeout(r, 15));

test('collectAnchors and previewYForLine interpolate between data-line elements and handle duplicates', () => {
  const { pvBox } = makeSyncFixture({
    lines: 40,
    pvScrollHeight: 2000,
    anchorSpec: [
      { line: 1, y: 0 },
      { line: 10, y: 200 },
      { line: 10, y: 205 }, // nested element on same line deduplicated
      { line: 20, y: 1200 }, // tall image between 10 and 20
      { line: 30, y: 1500 },
    ],
  });
  // Anchor positions must stay invariant even when the preview is already scrolled.
  pvBox.scrollTop = 450;
  const anchors = collectAnchors(pvBox, 40);
  assert.deepEqual(anchors, [
    { line: 1, y: 0 },
    { line: 10, y: 200 },
    { line: 20, y: 1200 },
    { line: 30, y: 1500 },
    { line: 41, y: 2000 },
  ]);
  assert.equal(previewYForLine(anchors, 1), 0);
  assert.equal(previewYForLine(anchors, 15), 700);
  assert.equal(previewYForLine(anchors, 20), 1200);
  assert.equal(previewYForLine(anchors, 30), 1500);
});

test('editor scroll syncs preview monotonically from top to bottom across uneven content', async () => {
  const { ed, view, scroller, pvBox, text } = makeSyncFixture({
    lines: 100,
    edHeight: 400,
    lineHeight: 20,
    pvHeight: 400,
    pvScrollHeight: 3000,
    anchorSpec: [
      { line: 1, y: 0 },
      { line: 20, y: 300 },
      { line: 30, y: 1500 }, // huge diagram image
      { line: 70, y: 1500 }, // collapsed/zero-height region (e.g. reference links)
      { line: 90, y: 2600 },
    ],
  });
  SRC.root = '/p';
  SRC.file = 'README.md';
  SRC.view = { file: 'README.md', text, hash: 'h1', lang: 'markdown' };
  setSourceEditor(ed);
  setBox(pvBox);
  postHandler = async () => ({ html: '<h1 data-line="1">Top</h1>' });
  await render();
  markdownPainted('/p', 'README.md');
  assert.equal(pvBox.scrollTop, 0);

  const maxEd = scroller.scrollHeight - scroller.clientHeight;
  const maxPv = pvBox.scrollHeight - pvBox.clientHeight;
  let prev = -1;
  for (let frac = 0; frac <= 1.0001; frac += 0.05) {
    scroller.scrollTop = Math.min(maxEd, Math.round(maxEd * frac));
    scroller.emit('scroll');
    await nextFrame();
    assert.ok(pvBox.scrollTop >= prev, `non-monotonic at frac=${frac}: ${pvBox.scrollTop} < ${prev}`);
    prev = pvBox.scrollTop;
  }
  assert.equal(pvBox.scrollTop, maxPv);

  // Scrolling back to top returns preview to 0.
  scroller.scrollTop = 0;
  scroller.emit('scroll');
  await nextFrame();
  assert.equal(pvBox.scrollTop, 0);
});

test('moving the cursor in a short editor scrolls a taller preview to match', async () => {
  // 20 lines * 20px = 408px fits nearly inside a 500px editor (no editor scroll),
  // while the rendered preview is 2000px tall due to a diagram image.
  const { ed, view, pvBox, text } = makeSyncFixture({
    lines: 20,
    edHeight: 500,
    lineHeight: 20,
    pvHeight: 500,
    pvScrollHeight: 2000,
    anchorSpec: [
      { line: 1, y: 0 },
      { line: 5, y: 100 },
      { line: 10, y: 1200 },
      { line: 20, y: 1900 },
    ],
  });
  SRC.root = '/p';
  SRC.file = 'README.md';
  SRC.view = { file: 'README.md', text, hash: 'h1', lang: 'markdown' };
  setSourceEditor(ed);
  setBox(pvBox);
  postHandler = async () => ({ html: '<h1 data-line="1">Top</h1>' });
  await render();
  markdownPainted('/p', 'README.md');
  assert.equal(pvBox.scrollTop, 0);

  // Move cursor to line 10 (at y = 9*20 + 4 = 184px in a 500px editor).
  view.setCursor(10);
  markdownCursor();
  await nextFrame();
  // Line 10 is at y=1200 in preview; aligned to frac=184/500 gives 1200 - 184 = 1016.
  assert.equal(Math.round(pvBox.scrollTop), 1016);
});

test('trailing scroll event from cursor jump does not clobber cursor alignment, while user scroll does', async () => {
  const { ed, view, scroller, pvBox, text } = makeSyncFixture({
    lines: 100,
    edHeight: 400,
    lineHeight: 20,
    pvHeight: 400,
    pvScrollHeight: 3000,
    anchorSpec: [
      { line: 1, y: 0 },
      { line: 40, y: 500 },
      { line: 60, y: 2000 }, // big gap between line 40 and 60
      { line: 100, y: 2900 },
    ],
  });
  SRC.root = '/p';
  SRC.file = 'README.md';
  SRC.view = { file: 'README.md', text, hash: 'h1', lang: 'markdown' };
  setSourceEditor(ed);
  setBox(pvBox);
  postHandler = async () => ({ html: '<h1 data-line="1">Top</h1>' });
  await render();
  markdownPainted('/p', 'README.md');

  // Simulate jump to line 60 centered in editor (line 60 top = 1180 + 4, centered -> scrollTop = 984).
  view.setCursor(60);
  scroller.scrollTop = 984;
  markdownCursor();
  await nextFrame();
  // Cursor at center (frac = 0.5): preview places line 60 (y=2000) at center -> 2000 - 200 = 1800.
  assert.equal(Math.round(pvBox.scrollTop), 1800);

  // Trailing scroll event with the SAME scrollTop is ignored.
  scroller.emit('scroll');
  await nextFrame();
  assert.equal(Math.round(pvBox.scrollTop), 1800);

  // Now the user actually scrolls the editor to a different scrollTop -> preview follows.
  scroller.scrollTop = 200;
  scroller.emit('scroll');
  await nextFrame();
  assert.ok(pvBox.scrollTop < 600, `expected preview to scroll up, got ${pvBox.scrollTop}`);
});

test('editing re-syncs preview on paint while autosave preserves manual preview scroll', async () => {
  const { ed, view, pvBox, text } = makeSyncFixture({
    lines: 50,
    edHeight: 400,
    lineHeight: 20,
    pvHeight: 400,
    pvScrollHeight: 2000,
    anchorSpec: [
      { line: 1, y: 0 },
      { line: 25, y: 1200 },
      { line: 50, y: 1900 },
    ],
  });
  SRC.root = '/p';
  SRC.file = 'README.md';
  SRC.view = { file: 'README.md', text, hash: 'h1', lang: 'markdown' };
  setSourceEditor(ed);
  setBox(pvBox);
  postHandler = async () => ({ html: '<h1 data-line="1">Top</h1>' });
  await render();
  markdownPainted('/p', 'README.md');

  // User manually scrolls preview to 1500 while cursor stays at line 1.
  pvBox.scrollTop = 1500;
  pvBox.emit('scroll');

  // Autosave triggers markdownShown(v, true) -> render -> paint: manual preview scroll stays put.
  markdownShown(SRC.view, true);
  await nextFrame();
  markdownPainted('/p', 'README.md');
  assert.equal(pvBox.scrollTop, 1500);

  // Late image load after manual preview scroll does NOT snap back to editor.
  pvBox.emit('load');
  await nextFrame();
  assert.equal(pvBox.scrollTop, 1500);

  // Now user moves cursor to line 25 and edits: paint re-syncs preview to the edited line.
  view.setCursor(25);
  view.scrollDOM.scrollTop = 300;
  markdownEdited();
  await render();
  pvBox.setAnchors([
    { line: 1, y: 0 },
    { line: 25, y: 1400 }, // content above grew
    { line: 50, y: 2100 },
  ], 2200);
  markdownPainted('/p', 'README.md');
  assert.ok(Math.abs(pvBox.scrollTop - 1216) < 5, `expected sync to new y=1400, got ${pvBox.scrollTop}`);

  // When following, a late image load re-aligns the preview to the updated layout.
  pvBox.setAnchors([
    { line: 1, y: 0 },
    { line: 25, y: 1600 }, // image above loaded and expanded by 200px
    { line: 50, y: 2300 },
  ], 2400);
  pvBox.emit('load');
  await nextFrame();
  assert.ok(Math.abs(pvBox.scrollTop - 1416) < 5, `expected re-sync after image load, got ${pvBox.scrollTop}`);
});

test('opening a markdown file at a specific line syncs preview to that line on initial paint', async () => {
  const { ed, view, scroller, pvBox, text } = makeSyncFixture({
    lines: 80,
    edHeight: 400,
    lineHeight: 20,
    pvHeight: 400,
    pvScrollHeight: 2400,
    anchorSpec: [
      { line: 1, y: 0 },
      { line: 50, y: 1500 },
      { line: 80, y: 2300 },
    ],
  });
  SRC.root = '/p';
  SRC.file = 'docs/GUIDE.md';
  SRC.view = { file: 'docs/GUIDE.md', text, hash: 'h1', lang: 'markdown' };
  setSourceEditor(ed);
  view.setCursor(50);
  scroller.scrollTop = 784; // line 50 centered (49*20 + 4 - 200 = 784)
  setBox(pvBox);
  postHandler = async () => ({ html: '<h1 data-line="1">Guide</h1>' });
  await render();
  markdownPainted('/p', 'docs/GUIDE.md');
  assert.equal(Math.round(pvBox.scrollTop), 1300);
});
