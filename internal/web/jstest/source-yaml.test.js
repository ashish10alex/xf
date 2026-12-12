// The source pane's YAML (ADR 0051): where completion asks the server as a
// key or value is typed, and which word a hover asks about. What it answers
// is tested in Go (internal/yamlschema).

import { test, beforeEach } from 'node:test';
import assert from 'node:assert/strict';
import * as cm from '../assets/vendor/codemirror.mjs';
import { hooks } from '../assets/state.js';
import { SRC } from '../assets/source.js';
import { configKeyAt, mayCompleteYAML } from '../assets/source-smart.js';
import { languageFor } from '../assets/sqlx.js';
import { byParts } from '../assets/scratch-complete.js';

let asked;
globalThis.fetch = async (url, opts) => {
  const body = opts && opts.body ? JSON.parse(opts.body) : null;
  if (String(url).startsWith('/api/source/configkey')) asked.push(body.offset);
  return new Response(JSON.stringify({ key: null }), { status: 200, headers: { 'Content-Type': 'application/json' } });
};

beforeEach(() => {
  asked = [];
  SRC.file = 'models/schema.yml';
  SRC.view = { lang: 'yaml', file: SRC.file, text: '' };
  hooks.sourceLoaded();
});

const may = (text) => mayCompleteYAML(cm.EditorState.create({ doc: text }), text.length);

test('a key, an item and a value ask for completions', () => {
  for (const text of ['mod', 'models:\n  - ', 'models:\n  - na', '    +mat', 'model-pa', 'enabled: ', 'enabled: t', 'materialized: "ta', 'tests: [', 'tests: [unique, no', "to: ref('", "to: ref('ord"]) {
    assert.equal(may(text), true, text);
  }
});

test('a colon, a blank line, a comment and prose ask for none', () => {
  for (const text of ['', '    ', 'enabled:', '# mod', 'name: a # th', 'description: two wo', 'tests: [unique] ']) {
    assert.equal(may(text), false, text);
  }
});

test('a hover asks about the whole key, and not about a value', async () => {
  const text = 'model-paths: [models]\nmodels:\n  shop:\n    +materialized: table\n  - "name": x\n';
  const state = cm.EditorState.create({ doc: text });
  for (const [word, key] of [['paths', 'model-paths'], ['materialized', '+materialized'], ['name', 'name']]) {
    asked = [];
    await configKeyAt(state, text.indexOf(word) + 1);
    assert.deepEqual(asked, [text.indexOf(key)], word);
  }
  asked = [];
  assert.equal(configKeyAt(state, text.indexOf('table') + 1), null);
  assert.deepEqual(asked, []);
});

test('a + or a dash in what is typed matches the key', () => {
  const options = ['+materialized', '+meta', 'model-paths', 'macro-paths'].map((label) => ({ label }));
  assert.deepEqual(byParts(options, '+mat').map((o) => o.label), ['+materialized']);
  assert.deepEqual(byParts(options, 'model-p').map((o) => o.label), ['model-paths']);
});

test('enter starts the next line where a key can go', () => {
  for (const [text, want] of [
    ['models:', 2],
    ['models:\n  - name: orders', 4],
    ['models:\n  - name: orders  # the shop\'s', 4],
    ['models:\n  - name: orders\n    config:', 6],
    ['  - relationships:', 6],
    ['    access: public', 4],
    ['tags:\n  - daily', 2],
    ['values: {a: 1,', 0],
    ['  - {name: a, to: b}', 2],
    ['a:\n  description: |', 4],
    ['a:\n  description: |\n    Such as:', 4],
    ['a: 1\n', 0],
  ]) {
    const state = cm.EditorState.create({ doc: text, extensions: [languageFor('yaml'), cm.keymap.of(cm.defaultKeymap)], selection: { anchor: text.length } });
    let next = state;
    cm.defaultKeymap.find((k) => k.key === 'Enter').run({ state, dispatch: (tr) => { next = tr.state; } });
    assert.equal(next.doc.line(next.doc.lines).length, want, JSON.stringify(text));
  }
});
