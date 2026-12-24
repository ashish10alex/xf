// Syntax highlighting parses the whole viewport without waiting for
// CodeMirror's background idle timer (500 ms in macOS WKWebView where
// requestIdleCallback is absent).
import { test } from 'node:test';
import assert from 'node:assert/strict';
import * as cm from '../assets/vendor/codemirror.mjs';
import { languageFor } from '../assets/sqlx.js';
import { createHighlightSync, OPEN_PARSE_BUDGET, SCROLL_PARSE_BUDGET } from '../assets/editor.js';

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

  // Far more than OPEN_PARSE_BUDGET, which is in real milliseconds: a busy
  // machine can take them all before the parse has had its turn.
  const tree = cm.ensureSyntaxTree(state, doc.length, 10000);
  assert.ok(tree);
  assert.equal(tree.length, doc.length);
  assert.equal(cm.syntaxTreeAvailable(state, doc.length), true);
});

test('highlight budgets keep scroll frames under 16ms while open paints synchronously', () => {
  assert.ok(SCROLL_PARSE_BUDGET > 0 && SCROLL_PARSE_BUDGET <= 8);
  assert.ok(OPEN_PARSE_BUDGET > SCROLL_PARSE_BUDGET);
});

test('createHighlightSync uses open budget synchronously and scroll budget in a microtask', () => {
  const calls = [];
  const microtasks = [];
  const frames = [];
  let commits = 0;
  let curTree = { length: 100 };
  const lang = { id: 'sqlx' };
  const view = { destroyed: false, viewport: { to: 5000 }, state: { doc: { length: 10000 } } };

  const sync = createHighlightSync({
    getView: () => view,
    getLanguage: () => lang,
    commit: () => { commits++; },
    syntaxTree: () => curTree,
    syntaxTreeAvailable: () => false,
    ensureSyntaxTree: (_st, upto, budget) => {
      calls.push({ upto, budget });
      curTree = { length: upto };
      return curTree;
    },
    scheduleMicrotask: (fn) => microtasks.push(fn),
    requestFrame: (fn) => { frames.push(fn); return frames.length; },
    cancelFrame: () => {},
  });

  // Initial open runs synchronously with OPEN_PARSE_BUDGET.
  sync.open();
  assert.deepEqual(calls, [{ upto: 5000, budget: OPEN_PARSE_BUDGET }]);
  assert.equal(commits, 1);
  assert.equal(frames.length, 0);

  // Scroll expands viewport; schedule runs in a microtask with SCROLL_PARSE_BUDGET.
  view.viewport = { to: 8000 };
  sync.schedule(false);
  sync.schedule(false); // coalesced
  assert.equal(microtasks.length, 1);
  assert.equal(calls.length, 1);

  microtasks.shift()();
  assert.deepEqual(calls[1], { upto: 8000, budget: SCROLL_PARSE_BUDGET });
  assert.equal(commits, 2);
  assert.equal(frames.length, 0);
});

test('createHighlightSync yields to rAF across frames on large jumps without stacking scroll microtasks', () => {
  const calls = [];
  const microtasks = [];
  const frames = new Map();
  let nextFrameId = 1;
  let canceled = 0;
  let commits = 0;
  let curTree = { length: 100 };
  let remainingSlices = 3;
  const lang = { id: 'sqlx' };
  const view = { destroyed: false, viewport: { to: 50000 }, state: { doc: { length: 100000 } } };

  const sync = createHighlightSync({
    getView: () => view,
    getLanguage: () => lang,
    commit: () => { commits++; },
    syntaxTree: () => curTree,
    syntaxTreeAvailable: () => false,
    ensureSyntaxTree: (_st, upto, budget) => {
      calls.push({ upto, budget });
      if (--remainingSlices > 0) return null;
      curTree = { length: upto };
      return curTree;
    },
    scheduleMicrotask: (fn) => microtasks.push(fn),
    requestFrame: (fn) => { const id = nextFrameId++; frames.set(id, fn); return id; },
    cancelFrame: (id) => { if (frames.delete(id)) canceled++; },
  });

  sync.schedule(false);
  assert.equal(microtasks.length, 1);
  microtasks.shift()();
  assert.equal(calls.length, 1);
  assert.equal(calls[0].budget, SCROLL_PARSE_BUDGET);
  assert.equal(commits, 0);
  assert.equal(frames.size, 1);

  // Rapid scroll events while an rAF continuation is queued must not stack extra microtasks.
  view.viewport = { to: 60000 };
  sync.schedule(false);
  assert.equal(microtasks.length, 0);

  // Frame 1: still working, schedules frame 2.
  const [[id1, fn1]] = [...frames.entries()];
  frames.delete(id1);
  fn1();
  assert.equal(calls.length, 2);
  assert.equal(calls[1].upto, 60000);
  assert.equal(calls[1].budget, SCROLL_PARSE_BUDGET);
  assert.equal(commits, 0);
  assert.equal(frames.size, 1);

  // Frame 2: finishes and commits.
  const [[id2, fn2]] = [...frames.entries()];
  frames.delete(id2);
  fn2();
  assert.equal(calls.length, 3);
  assert.equal(commits, 1);
  assert.equal(frames.size, 0);

  // Verify destroy cancels a pending frame.
  remainingSlices = 5;
  view.viewport = { to: 90000 };
  sync.schedule(false);
  microtasks.shift()();
  assert.equal(frames.size, 1);
  sync.destroy();
  assert.equal(frames.size, 0);
  assert.equal(canceled, 1);
});

test('createHighlightSync stops after frame cap until doc or language changes', () => {
  const microtasks = [];
  const frames = [];
  let attempts = 0;
  const lang = { id: 'sqlx' };
  const view = { destroyed: false, viewport: { to: 50000 }, state: { doc: { length: 100000 } } };

  const sync = createHighlightSync({
    getView: () => view,
    getLanguage: () => lang,
    commit: () => {},
    syntaxTree: () => ({ length: 100 }),
    syntaxTreeAvailable: () => false,
    ensureSyntaxTree: () => { attempts++; return null; },
    scheduleMicrotask: (fn) => microtasks.push(fn),
    requestFrame: (fn) => { frames.push(fn); return frames.length; },
    cancelFrame: () => {},
  });

  sync.schedule(false);
  microtasks.shift()();
  while (frames.length) frames.shift()();
  const cappedAttempts = attempts;
  assert.ok(cappedAttempts > 1 && cappedAttempts <= 12);

  // Same doc + lang does not spin again on scroll.
  sync.schedule(false);
  if (microtasks.length) microtasks.shift()();
  assert.equal(attempts, cappedAttempts);
  assert.equal(frames.length, 0);

  // A new doc resets the timeout and resumes parsing.
  view.state = { doc: { length: 100000 } };
  sync.schedule(true);
  microtasks.shift()();
  assert.equal(attempts, cappedAttempts + 1);
});
