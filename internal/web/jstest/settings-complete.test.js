// Completion of xf's config files as JSON (settings-complete.js): what is
// offered where the cursor is (| in each text), and the text once taken.

import { test } from 'node:test';
import assert from 'node:assert/strict';
import { optionsAt, exactDefault } from '../assets/settings-complete.js';

const KEYS = [
  { key: 'dataformBin', title: 'Dataform binary', kind: 'text', doc: 'the dataform to run', hint: 'path', default: 'dataform on PATH ($DATAFORM_BIN first)' },
  { key: 'runMode', title: 'Run mode', kind: 'choice', choices: ['cli', 'api'], default: 'cli' },
  { key: 'defaultBranch', title: 'Default branch', kind: 'text', default: 'main' },
  { key: 'usdPerTiB', title: 'Price', kind: 'number', default: '6.25' },
  { key: 'webTheme', title: 'Web theme', kind: 'choice', choices: ['auto', 'solarized-light'], default: 'auto' },
  { key: 'vimMode', title: 'Vim mode', kind: 'bool', default: 'false', userOnly: true },
];

const at = (marked, { project = false, explicit = false } = {}) => {
  const pos = marked.indexOf('|');
  const text = marked.replace('|', '');
  return { text, res: optionsAt(text, pos, KEYS, project, explicit) };
};
const labels = (marked, opts) => { const { res } = at(marked, opts); return res ? res.options.map((o) => o.label) : null; };

// take is the text after taking label, the cursor as |.
const take = (marked, label, opts) => {
  const { text, res } = at(marked, opts);
  let out = null;
  res.options.find((o) => o.label === label).apply({
    dispatch({ changes, selection }) {
      let t = text;
      for (const c of [changes].flat().sort((a, b) => b.from - a.from)) t = t.slice(0, c.from) + c.insert + t.slice(c.to ?? c.from);
      out = t.slice(0, selection.anchor) + '|' + t.slice(selection.anchor);
    },
    state: { field: () => undefined }, // what startCompletion looks at
  });
  return out;
};

test('a key lists those the file does not set, and a part of one finds it', () => {
  assert.deepEqual(labels('{\n  "|\n}'), KEYS.map((k) => k.key));
  assert.deepEqual(labels('{\n  "runMode": "cli",\n  "|\n}'), KEYS.map((k) => k.key).filter((k) => k !== 'runMode'));
  assert.deepEqual(labels('{\n  "|",\n  "runMode": "cli"\n}'), KEYS.map((k) => k.key).filter((k) => k !== 'runMode'));
  assert.deepEqual(labels('{ "mode|'), ['runMode', 'vimMode']);
  assert.deepEqual(labels('{ run|'), ['runMode']);
  assert.deepEqual(labels('{ "d|'), ['dataformBin', 'defaultBranch']);
});

test('a project\'s file is not offered the user\'s own keys', () => {
  assert.deepEqual(labels('{ "mode|', { project: true }), ['runMode']);
});

test('a value lists the fixed ones, else the default', () => {
  assert.deepEqual(labels('{ "runMode": |'), ['cli', 'api']);
  assert.deepEqual(labels('{ "runMode": "a|"'), ['api']);
  assert.deepEqual(labels('{ "webTheme": "light|"'), ['solarized-light']);
  assert.deepEqual(labels('{ "vimMode": t|'), ['true']);
  assert.deepEqual(labels('{ "usdPerTiB": |'), ['6.25']);
  assert.deepEqual(labels('{ "defaultBranch": "|"'), ['main']);
  assert.equal(labels('{ "dataformBin": "|"'), null);
  assert.equal(labels('{ "nope": "|"'), null);
});

test('nothing is offered elsewhere', () => {
  for (const t of ['|', '{|', '{\n  |\n}', '{ "runMode"|', '{ "runMode"|: "cli" }', '{ "runMode":|', '{ "runMode": "cli"|', '{ "runMode": "cli|" }', '{ "vimMode": true|', '{ "runMode": "cli" }\n"|', '{ "x": { "r|" } }', '{ "x": ["r|"] }']) {
    assert.equal(labels(t), null, t);
  }
});

test('ctrl+space asks where a word can go', () => {
  assert.equal(labels('{\n  |\n}', { explicit: true }).length, KEYS.length);
  assert.deepEqual(labels('{ "runMode":|', { explicit: true }), ['cli', 'api']);
  assert.equal(labels('{ "runMode"| }', { explicit: true }), null);
  assert.equal(labels('{ }|', { explicit: true }), null);
});

test('taking a key writes its colon, its quotes and the commas around it', () => {
  assert.equal(take('{\n  "da|\n}', 'dataformBin'), '{\n  "dataformBin": "|"\n}');
  assert.equal(take('{\n  run|\n}', 'runMode'), '{\n  "runMode": |\n}');
  assert.equal(take('{\n  "vimMode": true\n  "run|\n}', 'runMode'), '{\n  "vimMode": true,\n  "runMode": |\n}');
  assert.equal(take('{\n  "da|\n  "vimMode": true\n}', 'dataformBin'), '{\n  "dataformBin": "|",\n  "vimMode": true\n}');
  assert.equal(take('{ "run|Mod": "cli" }', 'runMode'), '{ "runMode"|: "cli" }');
});

test('taking a value writes it as the file does', () => {
  assert.equal(take('{ "runMode": |\n}', 'api'), '{ "runMode": "api"|\n}');
  assert.equal(take('{ "runMode": "c|li",\n}', 'cli'), '{ "runMode": "cli"|,\n}');
  assert.equal(take('{ "runMode": "|,\n}', 'cli'), '{ "runMode": "cli"|,\n}');
  assert.equal(take('{ "vimMode": "t|"\n}', 'true'), '{ "vimMode": true|\n}');
  assert.equal(take('{ "usdPerTiB": |\n  "runMode": "cli" }', '6.25'), '{ "usdPerTiB": 6.25|,\n  "runMode": "cli" }');
});

test('a default is offered only when it is a value', () => {
  for (const [text, want] of [['main', 'main'], ['0 (off)', '0'], ['none (dbtTarget\'s)', ''], ['none', ''], ['the profile\'s target ($DBT_TARGET first)', ''], ['<leader>nt', '<leader>nt']]) {
    assert.equal(exactDefault({ default: text }), want, text);
  }
});
