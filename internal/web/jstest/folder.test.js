// A plain folder (ADR 0054) has files, git and a terminal but no actions:
// pane 2 is for a Markdown preview alone, and the palette leaves out what
// has nothing to act on there.

import { test, beforeEach } from 'node:test';
import assert from 'node:assert/strict';
import * as cm from '../assets/vendor/codemirror.mjs';
import { S, handleKey, hooks, logTabs, paletteCommands, rightShown, showPlainFile, toggleRight } from '../assets/state.js';
import { SRC } from '../assets/source.js';
import { languageFor, loadLanguage } from '../assets/sqlx.js';

globalThis.fetch = async () => new Response('{}', { headers: { 'Content-Type': 'application/json' } });

const open = (backend) => {
  Object.assign(S, { mode: 'project', overlay: null, zoomed: false, rightHidden: false, rightPeek: '', flash: '', focus: 'source', sel: null, view: null, plainFile: '', errHidden: false, errTab: false, errors: { groups: [] }, state: { errors: 0 } });
  S.boot = { root: '/p', backend, autoHidePane2: true };
  S.caps = { terminal: true };
  hooks.sourceShownNow = () => true;
};
beforeEach(() => open('folder'));

test('pane 2 is hidden in a folder', () => {
  assert.equal(rightShown(), false, 'with no file open');
  showPlainFile('main.go');
  assert.equal(rightShown(), false);
  toggleRight();
  assert.equal(rightShown(), false);
  assert.match(S.flash, /nothing to preview/);
});

test('tab in a Markdown preview keeps the keys there', () => {
  hooks.sourceLang = () => 'markdown';
  showPlainFile('README.md');
  Object.assign(S, { focus: 'sql', lineageOpen: false });
  const cols = S.cols.shown;
  assert.equal(rightShown(), true);
  for (const k of ['tab', 'tab', 'shift+tab']) handleKey(k);
  assert.equal(S.focus, 'sql');
  assert.equal(S.cols.shown, cols);
  hooks.sourceLang = () => '';
});

test('a folder shows the source, and a project the choice made for it', () => {
  SRC.shown = false;
  hooks.sourceAlways(true);
  hooks.sourceAlways(true); // from one folder to another
  assert.equal(SRC.shown, true);
  hooks.sourceAlways(false);
  assert.equal(SRC.shown, false);
  SRC.shown = true;
  hooks.sourceAlways(false);
  assert.equal(SRC.shown, true, 'from one project to another it stays');
});

test('the log pane is the terminal alone in a folder', () => {
  assert.deepEqual(logTabs(), ['term']);
});

test('the palette leaves out the commands a folder has no use for', () => {
  const lacks = /^(Dependency graph: |View: lineage|Go to: (actions|sql|lineage))/;
  const titles = () => paletteCommands().map((c) => c.title);
  assert.deepEqual(titles().filter((t) => lacks.test(t)), []);
  assert.ok(titles().some((t) => t.startsWith('Terminal: ')));
  open('dbt');
  assert.notDeepEqual(titles().filter((t) => lacks.test(t)), [], 'a project has them');
});

// tokens is each coloured piece of text with its token's name.
function tokens(lang, text) {
  const state = cm.EditorState.create({ doc: text, extensions: languageFor(lang, false) });
  const out = {};
  cm.syntaxTree(state).iterate({ enter(n) { if (!n.type.isTop) out[state.doc.sliceString(n.from, n.to)] = n.name; } });
  return out;
}

test('a language outside the first load is fetched for its first file', async () => {
  const go = 'func main() {}';
  assert.deepEqual(tokens('go', go), {}, 'plain text until it is');
  await new Promise((done) => { assert.equal(loadLanguage('go', done), true); });
  assert.equal(tokens('go', go).func, 'keyword');
  for (const [lang, text, word] of [
    ['typescript', 'const a: string = 1', 'const'], ['rust', 'fn main() {}', 'fn'],
    ['css', 'a { color: red }', 'color'], ['html', '<p class="x">', 'class'], ['dockerfile', 'FROM alpine', 'FROM'],
  ]) assert.ok(tokens(lang, text)[word], lang + ' is coloured');
  assert.equal(loadLanguage('go', assert.fail), false, 'and only once');
  assert.equal(loadLanguage('sql', assert.fail), false, 'sql is in the first load');
});
