// Syntax highlighting parses the whole viewport without waiting for
// CodeMirror's background idle timer (500 ms in macOS WKWebView where
// requestIdleCallback is absent).
import { test } from 'node:test';
import assert from 'node:assert/strict';
import * as cm from '../assets/vendor/codemirror.mjs';
import { languageFor } from '../assets/sqlx.js';

test('languageFor returns stable singletons for sql and plain text', () => {
  assert.equal(languageFor('sql', false), languageFor('sql', false));
  assert.equal(languageFor('sql', true), languageFor('sql', true));
  assert.equal(languageFor('sqlx', false), languageFor('sqlx', false));
  assert.equal(languageFor('', false), languageFor('unknown', false));
});

test('ensureSyntaxTree parses past CodeMirror InitViewport (3000 chars) immediately', () => {
  const doc = Array.from({ length: 120 }, (_, i) => `SELECT col_${i} FROM tbl_${i} WHERE x = 'v_${i}'`).join('\n');
  assert.ok(doc.length > 5000);
  const state = cm.EditorState.create({ doc, extensions: languageFor('sqlx', false) });
  // LanguageState.init stops at ~3000 chars by default.
  assert.ok(cm.syntaxTree(state).length < doc.length);
  assert.equal(cm.syntaxTreeAvailable(state, doc.length), false);

  const tree = cm.ensureSyntaxTree(state, doc.length, 50);
  assert.ok(tree);
  assert.equal(tree.length, doc.length);
  assert.equal(cm.syntaxTreeAvailable(state, doc.length), true);
});
