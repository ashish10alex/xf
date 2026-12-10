// Tests for vim mode's gx (open web link under cursor or in visual selection).
import { test, before, afterEach } from 'node:test';
import assert from 'node:assert/strict';
import * as cm from '../assets/vendor/codemirror.mjs';
import { urlAt, urlInText, openLinkAtCursor, setVimKeys, installHold, installJumps } from '../assets/editor.js';

const origOpen = window.open;

before(() => {
  setVimKeys({});
  installHold();
  installJumps();
});

afterEach(() => {
  window.open = origOpen;
});

// Minimal CM5-compatible adapter backed by a real CodeMirror 6 EditorState,
// for exercising cm.Vim.multiSelectHandleKey with installHold().
function makeAdapter(doc) {
  let state = cm.EditorState.create({ doc });
  const indexFromPos = (d, pos) => {
    const ln = Math.min(Math.max(1, pos.line + 1), d.lines);
    const line = d.line(ln);
    return Math.min(line.from + Math.max(0, pos.ch || 0), line.to);
  };
  const posFromIndex = (d, off) => {
    const line = d.lineAt(off);
    return { line: line.number - 1, ch: off - line.from };
  };
  const view = {
    get state() { return state; },
    contentDOM: { addEventListener() {}, removeEventListener() {}, blur() {} },
    dispatch(...specs) { state = state.update(...specs).state; },
  };
  const adapter = {
    cm6: view,
    state: {},
    curOp: null,
    on() {},
    off() {},
    signal() {},
    getInputField: () => view.contentDOM,
    firstLine: () => 0,
    lastLine: () => view.state.doc.lines - 1,
    lineCount: () => view.state.doc.lines,
    getLine: (r) => (r < 0 || r >= view.state.doc.lines ? '' : view.state.doc.line(r + 1).text),
    getValue: () => view.state.doc.toString(),
    indexFromPos: (p) => indexFromPos(view.state.doc, p),
    posFromIndex: (off) => posFromIndex(view.state.doc, off),
    getOption: () => false,
    setOption(k, v) { this.state[k] = v; },
    toggleOverwrite(v) { this.state.overwrite = v; },
    getCursor(which) {
      const s = view.state.selection.main;
      const off = which === 'anchor' ? s.anchor : which === 'start' ? s.from : which === 'end' ? s.to : s.head;
      return posFromIndex(view.state.doc, off);
    },
    setCursor(line, ch) {
      const p = typeof line === 'object' ? line : { line, ch: ch || 0 };
      view.dispatch({ selection: { anchor: indexFromPos(view.state.doc, p) } });
    },
    listSelections: () => view.state.selection.ranges.map((r) => ({
      anchor: posFromIndex(view.state.doc, r.anchor),
      head: posFromIndex(view.state.doc, r.head),
    })),
    setSelections(sels) {
      const first = sels[0];
      view.dispatch({ selection: { anchor: indexFromPos(view.state.doc, first.anchor), head: indexFromPos(view.state.doc, first.head) } });
    },
    setSelection(a, h) {
      view.dispatch({ selection: { anchor: indexFromPos(view.state.doc, a), head: indexFromPos(view.state.doc, h) } });
    },
    somethingSelected: () => view.state.selection.ranges.some((r) => !r.empty),
    isInMultiSelectMode: () => false,
    getSelections: () => view.state.selection.ranges.map((r) => view.state.sliceDoc(r.from, r.to)),
    getSelection() { return this.getSelections().join('\n'); },
    getRange: (s, e) => view.state.sliceDoc(indexFromPos(view.state.doc, s), indexFromPos(view.state.doc, e)),
    setBookmark(pos) {
      const off = indexFromPos(view.state.doc, pos);
      return { cm: adapter, clear() {}, find: () => posFromIndex(view.state.doc, off) };
    },
    charCoords: () => ({ left: 0, right: 0, top: 0, bottom: 0 }),
    clipPos(p) {
      const ln = Math.min(Math.max(0, p.line), view.state.doc.lines - 1);
      const text = view.state.doc.line(ln + 1).text;
      return { line: ln, ch: Math.min(Math.max(0, p.ch), text.length) };
    },
    operation(fn) {
      if (!this.curOp) this.curOp = { $d: 0 };
      this.curOp.$d++;
      try { return fn(); } finally { this.curOp.$d--; if (this.curOp.$d === 0) this.curOp = null; }
    },
  };
  cm.Vim.maybeInitVimState_(adapter);
  return adapter;
}

function press(adapter, ...keys) {
  for (const k of keys) cm.Vim.multiSelectHandleKey(adapter, k, 'user');
}

test('urlAt finds bare http/https URLs under or after the cursor', () => {
  const line = '-- see https://cloud.google.com/bigquery/docs?a=1&b=2#top and http://localhost:8080/api.';
  assert.equal(urlAt(line, 0), 'https://cloud.google.com/bigquery/docs?a=1&b=2#top');
  assert.equal(urlAt(line, line.indexOf('bigquery')), 'https://cloud.google.com/bigquery/docs?a=1&b=2#top');
  assert.equal(urlAt(line, line.indexOf('and')), 'http://localhost:8080/api');
  assert.equal(urlAt(line, line.indexOf('8080')), 'http://localhost:8080/api');
  assert.equal(urlAt(line, line.length - 1), null, 'trailing period after the last URL');
  assert.equal(urlAt('no links here', 0), null);
  assert.equal(urlAt('https://', 0), null);
  assert.equal(urlAt('HTTPS://Example.COM/Path', 0), 'https://Example.COM/Path');
});

test('urlAt strips quotes, brackets, and trailing punctuation while keeping balanced parens', () => {
  assert.equal(urlAt('const u = "https://example.com/a";', 0), 'https://example.com/a');
  assert.equal(urlAt("SELECT 'https://example.com/b' AS url", 10), 'https://example.com/b');
  assert.equal(urlAt('`<https://example.com/c>`', 2), 'https://example.com/c');
  assert.equal(urlAt('(see https://example.com/d.), next', 5), 'https://example.com/d');
  assert.equal(urlAt('[https://example.com/e]', 1), 'https://example.com/e');
  assert.equal(urlAt('**https://example.com/f**', 2), 'https://example.com/f');
  assert.equal(urlAt('https://example.com/foo_bar_', 0), 'https://example.com/foo_bar_');
  const wiki = 'See (https://en.wikipedia.org/wiki/SQL_(programming_language)).';
  assert.equal(urlAt(wiki, 5), 'https://en.wikipedia.org/wiki/SQL_(programming_language)');
});

test('urlAt handles bare www. links without matching SQL identifiers', () => {
  assert.equal(urlAt('Visit www.example.com/guide.', 0), 'https://www.example.com/guide');
  assert.equal(urlAt('SELECT my_proj.www.orders FROM t', 0), null);
  assert.equal(urlAt('www.onlyone', 0), null);
});

test('urlAt resolves Markdown inline and reference links from the label or destination', () => {
  const inline = 'See [BigQuery docs](https://cloud.google.com/bigquery/docs "BQ") and [local](README.md).';
  assert.equal(urlAt(inline, 0), 'https://cloud.google.com/bigquery/docs');
  assert.equal(urlAt(inline, inline.indexOf('BigQuery')), 'https://cloud.google.com/bigquery/docs');
  assert.equal(urlAt(inline, inline.indexOf('cloud.google.com')), 'https://cloud.google.com/bigquery/docs');
  assert.equal(urlAt(inline, inline.indexOf('local')), null);

  const balanced = '[SQL](https://en.wikipedia.org/wiki/SQL_(programming_language))';
  assert.equal(urlAt(balanced, 1), 'https://en.wikipedia.org/wiki/SQL_(programming_language)');

  const angle = '![logo](<https://example.com/a_(b).png>)';
  assert.equal(urlAt(angle, 0), 'https://example.com/a_(b).png');

  const doc = [
    'Read [the guide][Guide] or [short][] or [bare].',
    '',
    '[guide]: https://example.com/guide "Guide"',
    '[short]: <https://example.com/short>',
    '[bare]: https://example.com/bare',
  ].join('\n');
  const first = doc.split('\n')[0];
  assert.equal(urlAt(first, first.indexOf('the guide'), doc), 'https://example.com/guide');
  assert.equal(urlAt(first, first.indexOf('short'), doc), 'https://example.com/short');
  assert.equal(urlAt(first, first.indexOf('bare'), doc), 'https://example.com/bare');
  assert.equal(urlAt('[guide]: https://example.com/guide', 1, doc), 'https://example.com/guide');
});

test('urlInText extracts the first web link from a selection', () => {
  assert.equal(urlInText('"https://example.com/one"'), 'https://example.com/one');
  assert.equal(urlInText('line 1\nsee https://example.com/two'), 'https://example.com/two');
  assert.equal(urlInText('just plain text'), null);
});

test('openLinkAtCursor reports status and opens links from cursor or selection', () => {
  const opened = [], said = [];
  const state = cm.EditorState.create({ doc: 'see https://example.com/docs\nno link' });
  const view = { state };
  assert.equal(openLinkAtCursor(view, (m) => said.push(m), (u) => opened.push(u)), 'https://example.com/docs');
  assert.deepEqual(opened, ['https://example.com/docs']);
  assert.deepEqual(said, ['opening https://example.com/docs']);

  const state2 = cm.EditorState.create({ doc: 'see https://example.com/docs\nno link', selection: { anchor: 30 } });
  assert.equal(openLinkAtCursor({ state: state2 }, (m) => said.push(m), (u) => opened.push(u)), null);
  assert.equal(said.at(-1), 'no link under the cursor');
});

test('vim normal mode gx opens the link under or after the cursor via window.open', () => {
  const opened = [];
  window.open = (url, target, features) => { opened.push({ url, target, features }); };

  const adapter = makeAdapter('-- [docs](https://example.com/docs)\nSELECT 1');
  adapter.setCursor(0, 0);
  press(adapter, 'g', 'x');
  assert.deepEqual(opened, [{ url: 'https://example.com/docs', target: '_blank', features: 'noopener' }]);

  // No link on line 2: nothing opened.
  adapter.setCursor(1, 0);
  press(adapter, 'g', 'x');
  assert.equal(opened.length, 1);
});

test('vim visual mode gx opens the selected link and exits visual mode', () => {
  const opened = [];
  window.open = (url) => { opened.push(url); };

  const line = 'url = "https://example.com/v" and https://example.com/other';
  const adapter = makeAdapter(line);
  adapter.setCursor(0, line.indexOf('https://example.com/other'));
  press(adapter, 'v', '$', 'g', 'x');
  assert.deepEqual(opened, ['https://example.com/other']);
  assert.equal(adapter.state.vim.visualMode, false, 'visual mode exits after gx');

  // Visual selection without a link opens nothing and still exits visual mode.
  adapter.setCursor(0, 0);
  press(adapter, 'v', 'l', 'l', 'g', 'x');
  assert.equal(opened.length, 1);
  assert.equal(adapter.state.vim.visualMode, false);
});

test('gx does not interfere with gg or other g-prefixed commands', () => {
  const adapter = makeAdapter('line 1\nline 2\nline 3');
  adapter.setCursor(2, 0);
  press(adapter, 'g', 'g');
  assert.equal(adapter.getCursor().line, 0);
});
