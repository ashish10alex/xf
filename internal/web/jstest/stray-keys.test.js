// macOS's key code points (U+F700–U+F7FF) and C0 controls (including U+001B
// from AppKit's quoted Escape after ctrl+q) typed as text are dropped from an
// editor, and bare Escape in vim normal mode is consumed at lowest precedence.
import { test } from 'node:test';
import assert from 'node:assert/strict';
import * as cm from '../assets/vendor/codemirror.mjs';
import { consumeVimEscape, dropStrayKeys, setVimMode, strayText, vimEscapeConsumed, vimMode } from '../assets/editor.js';
import { diagLines } from '../assets/diag.js';

const doc = "FROM ${ref('0100_SHORTFALL_REGIONS_OFFSET')}\n";
const at = doc.indexOf('FALL');
const state = () => cm.EditorState.create({ doc, extensions: [dropStrayKeys], selection: { anchor: at } });

test('strayText matches only AppKit key code points and C0/DEL controls', () => {
  assert.ok(strayText('\u001b\u001b'));
  assert.ok(strayText('\u0011'));
  assert.ok(strayText('\uf701\uf701\uf700'));
  assert.ok(strayText('\u007f'));
  assert.ok(!strayText(''));
  assert.ok(!strayText('\t'));
  assert.ok(!strayText('\n'));
  assert.ok(!strayText('\r'));
  assert.ok(!strayText('\uf8ff')); // Apple logo (⇧⌥K) is kept
  assert.ok(!strayText('a\u001b'));
  assert.ok(!strayText('a\uf701'));
});

test('typed Escape control characters and PUA key codes are dropped and noted', () => {
  const s1 = state().update({ changes: { from: at, insert: '\u001b\u001b' }, selection: { anchor: at + 2 }, userEvent: 'input.type' }).state;
  assert.equal(s1.doc.toString(), doc);
  assert.match(diagLines().join('\n'), /editor dropped typed U\+001B U\+001B/);

  const s2 = state().update({ changes: { from: at, insert: '\uf701\uf701\uf700' }, selection: { anchor: at + 3 }, userEvent: 'input.type' }).state;
  assert.equal(s2.doc.toString(), doc);
  assert.match(diagLines().join('\n'), /editor dropped typed U\+F701 U\+F701 U\+F700/);
});

test('stray input over a selection drops the stray replacement without deleting the selection', () => {
  const s = state().update({ changes: { from: at, to: at + 4, insert: '\u001b\u001b' }, userEvent: 'input.type' }).state;
  assert.equal(s.doc.toString(), doc);
});

test('a vim edit of stray code points is dropped while the rest of the edit and its effects are kept', () => {
  const tag = cm.StateEffect.define();
  const tr = state().update({ changes: [{ from: 0, to: 5, insert: '' }, { from: at, insert: '\u0011' }], effects: tag.of('kept'), userEvent: 'input.type.compose' });
  assert.equal(tr.state.doc.toString(), doc.slice(5));
  assert.ok(tr.effects.some((e) => e.is(tag) && e.value === 'kept'));
});

test('ordinary typing, deletions, pastes, drops and loaded text are kept', () => {
  assert.equal(state().update({ changes: { from: at, insert: 'x' }, userEvent: 'input.type' }).state.doc.toString(), doc.slice(0, at) + 'x' + doc.slice(at));
  assert.equal(state().update({ changes: { from: at, insert: '\uf8ff' }, userEvent: 'input.type' }).state.doc.toString(), doc.slice(0, at) + '\uf8ff' + doc.slice(at));
  assert.equal(state().update({ changes: { from: at, to: at + 4, insert: '' }, userEvent: 'delete.backward' }).state.doc.toString(), doc.slice(0, at) + doc.slice(at + 4));
  assert.equal(state().update({ changes: { from: at, insert: '\u001b' }, userEvent: 'input.paste' }).state.doc.toString(), doc.slice(0, at) + '\u001b' + doc.slice(at));
  assert.equal(state().update({ changes: { from: at, insert: '\u001b' }, userEvent: 'input.drop' }).state.doc.toString(), doc.slice(0, at) + '\u001b' + doc.slice(at));
  assert.equal(state().update({ changes: { from: at, insert: '\uf700' } }).state.doc.toString(), doc.slice(0, at) + '\uf700' + doc.slice(at));
});

test('vimEscapeConsumed matches only bare Escape in vim mode', () => {
  const prev = vimMode();
  try {
    setVimMode(true);
    const bareEsc = { key: 'Escape', ctrlKey: false, metaKey: false, altKey: false, shiftKey: false };
    assert.equal(vimEscapeConsumed(bareEsc), true);
    assert.equal(vimEscapeConsumed({ ...bareEsc, altKey: true }), false);
    assert.equal(vimEscapeConsumed({ ...bareEsc, ctrlKey: true }), false);
    assert.equal(vimEscapeConsumed({ ...bareEsc, metaKey: true }), false);
    assert.equal(vimEscapeConsumed({ ...bareEsc, shiftKey: true }), false);
    assert.equal(vimEscapeConsumed({ ...bareEsc, key: 'j' }), false);

    setVimMode(false);
    assert.equal(vimEscapeConsumed(bareEsc), false);
  } finally {
    setVimMode(prev);
  }
});

test('consumeVimEscape runs after default handlers and preserves tab focus mode', () => {
  const prev = vimMode();
  try {
    setVimMode(true);
    const seen = [];
    const overlay = cm.EditorView.domEventHandlers({
      keydown(e) {
        if (e.key === 'Escape') seen.push('overlay');
        return false;
      },
    });
    const st = cm.EditorState.create({ doc, extensions: [consumeVimEscape, overlay] });
    const handlers = st.facet(overlay.extension[0].facet).map((p) => p.domEventHandlers);
    assert.equal(handlers.length, 2);

    const bareEsc = { key: 'Escape', ctrlKey: false, metaKey: false, altKey: false, shiftKey: false };
    let tabFocusMs = 0;
    const view = { setTabFocusMode(ms) { tabFocusMs = ms; } };
    assert.equal(handlers[0].keydown(bareEsc, view), false);
    assert.deepEqual(seen, ['overlay']);
    assert.equal(handlers[1].keydown(bareEsc, view), true);
    assert.equal(tabFocusMs, 2000);
  } finally {
    setVimMode(prev);
  }
});
