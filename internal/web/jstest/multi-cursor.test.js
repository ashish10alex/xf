// The keys that edit several lines at once without vim: VS Code's add
// cursor above/below and its column select.
import { test } from 'node:test';
import assert from 'node:assert/strict';
import * as cm from '../assets/vendor/codemirror.mjs';
import { cursorKeys } from '../assets/editor.js';

const viewOf = (doc, anchor, head = anchor) => ({
  state: cm.EditorState.create({ doc, selection: { anchor, head }, extensions: [cm.EditorState.allowMultipleSelections.of(true)] }),
  dispatch(spec) { this.state = this.state.update(spec).state; },
});
const block = (view, ...arrows) => {
  for (const a of arrows) cursorKeys.find((b) => b.key === 'Shift-Mod-Alt-Arrow' + a).run(view);
};
const ranges = (view) => view.state.selection.ranges.map((r) => [r.anchor, r.head]);
const type = (view, text) => view.dispatch(view.state.replaceSelection(text));

test('VS Code\'s keys are bound beside ctrl+shift+arrows, each taken from the browser', () => {
  const keys = cursorKeys.map((b) => b.key);
  for (const k of ['Mod-Alt-ArrowUp', 'Mod-Alt-ArrowDown', 'Ctrl-Shift-ArrowUp', 'Ctrl-Shift-ArrowDown']) assert.ok(keys.includes(k), k);
  assert.ok(cursorKeys.every((b) => b.preventDefault));
});

test('a block down and across types on every line', () => {
  const v = viewOf('aaaa\nbbbb\ncccc', 1);
  block(v, 'Down', 'Down', 'Right', 'Right');
  assert.deepEqual(ranges(v), [[1, 3], [6, 8], [11, 13]]);
  type(v, 'X');
  assert.equal(v.state.doc.toString(), 'aXa\nbXb\ncXc');
});

test('the moving corner crosses the one the block started at', () => {
  const v = viewOf('aaaa\nbbbb\ncccc', 7);
  block(v, 'Down', 'Up');
  assert.deepEqual(ranges(v), [[7, 7]]);
  block(v, 'Up', 'Left');
  assert.deepEqual(ranges(v), [[2, 1], [7, 6]]);
  block(v, 'Right', 'Right');
  assert.deepEqual(ranges(v), [[2, 3], [7, 8]]);
});

test('lines too short for the block are passed over, and it keeps its columns', () => {
  const v = viewOf('aaaa\n\nb\ncccc', 3);
  block(v, 'Down', 'Down');
  assert.deepEqual(ranges(v), [[3, 3]]);
  block(v, 'Down');
  assert.deepEqual(ranges(v), [[3, 3], [11, 11]]);
});

test('a block stops at the edges of the text', () => {
  const v = viewOf('ab\ncd', 1);
  block(v, 'Up', 'Down', 'Down', 'Down', 'Up');
  assert.deepEqual(ranges(v), [[1, 1]], 'a press past an edge is not owed back');
  block(v, 'Right', 'Right', 'Right', 'Left');
  assert.deepEqual(ranges(v), [[1, 1]]);
  block(v, 'Left', 'Left', 'Right');
  assert.deepEqual(ranges(v), [[1, 1]]);
});

test('a tab counts as the columns it takes', () => {
  const v = viewOf('    ab\n\tcd', 4); // tabSize 4
  block(v, 'Down', 'Right');
  assert.deepEqual(ranges(v), [[4, 5], [8, 9]]);
});

test('typing or moving the cursor starts a new block', () => {
  const v = viewOf('aaaa\nbbbb\ncccc', 0);
  block(v, 'Down');
  v.dispatch({ selection: { anchor: 7 } });
  block(v, 'Down');
  assert.deepEqual(ranges(v), [[7, 7], [12, 12]]);
});
