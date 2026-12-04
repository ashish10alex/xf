import { test } from 'node:test';
import assert from 'node:assert/strict';
import { Text, EditorState } from '../assets/vendor/codemirror.mjs';
import {
  splitRow, findTables, parseTable, writeTable, formatTable, setCell, insertRow, deleteRow,
  insertCol, deleteCol, setAlign, nextAlign, cellAt, cellValue, alignOf, markerOf,
} from '../assets/md-table.js';
import { tableEditor, tableText, gridsIn, textTableAt, diff } from '../assets/md-table-widget.js';

const doc = (s) => Text.of(s.split('\n'));
const edit = (lines, f) => { const m = parseTable(lines); f(m); return writeTable(m).split('\n'); };

test('a row splits at its pipes, an escaped one kept in its cell', () => {
  const r = splitRow('| a | b \\| c |  |');
  assert.deepEqual(r.cells.map((c) => c.text), ['a', 'b \\| c', '']);
  assert.ok(r.lead && r.trail);
  const bare = splitRow('a | b');
  assert.deepEqual(bare.cells.map((c) => c.text), ['a', 'b']);
  assert.ok(!bare.lead && !bare.trail);
  assert.equal(splitRow('no pipes'), null);
});

test('tables are found, but not in a code block or indented as code', () => {
  const text = [
    'intro',
    '| a | b |',
    '|---|:-:|',
    '| 1 | 2 |',
    '',
    '```',
    '| x | y |',
    '|---|---|',
    '```',
    '    | c | d |',
    '    |---|---|',
    'a | b',
    '--|--',
    '1 | 2',
    'after',
  ].join('\n');
  const found = findTables(doc(text));
  assert.deepEqual(found.map((t) => [t.fromLine, t.toLine]), [[2, 4], [12, 14]]);
  assert.equal(found[0].from, 'intro\n'.length);
  assert.equal(text.slice(found[0].from, found[0].to), '| a | b |\n|---|:-:|\n| 1 | 2 |');
});

test('a delimiter row needs as many cells as the header', () => {
  assert.equal(findTables(doc('| a | b |\n|---|')).length, 0);
  assert.equal(findTables(doc('| a | b |\n| x | y |')).length, 0);
});

test('a table ends at a blank line or a line with no pipe', () => {
  assert.deepEqual(findTables(doc('| a |\n|---|\n| 1 |\nprose\n| 2 |')).map((t) => t.toLine), [3]);
});

test('alignment comes from the delimiter row and goes back to it', () => {
  assert.deepEqual([':--', ':-:', '--:', '---'].map(alignOf), ['left', 'center', 'right', 'none']);
  assert.equal(markerOf('center', 5), ':---:');
  assert.equal(markerOf('right'), '--:');
  assert.equal(nextAlign('right'), 'none');
});

test('in a table that is not lined up only the cell typed in changes', () => {
  const lines = ['|a|b|', '|-|-|', '|1|2|', '| x | y |'];
  assert.deepEqual(edit(lines, (m) => setCell(m, 1, 1, 'two')), ['|a|b|', '|-|-|', '|1|two|', '| x | y |']);
  // An empty cell gets the spaces of its neighbours' style.
  assert.deepEqual(edit(['| a | b |', '|---|---|', '| 1 |  |'], (m) => setCell(m, 1, 1, 'z')), ['| a | b |', '|---|---|', '| 1 | z |']);
  // A pipe typed in a cell is escaped.
  assert.deepEqual(edit(lines, (m) => setCell(m, 0, 0, 'a|b')), ['|a\\|b|b|', '|-|-|', '|1|2|', '| x | y |']);
});

test('a lined-up table stays lined up', () => {
  const lines = ['| a   | b   |', '| --- | :-: |', '| 1   | 2   |'];
  assert.deepEqual(edit(lines, (m) => setCell(m, 1, 0, 'longer')), [
    '| a      |  b  |',
    '| ------ | :-: |',
    '| longer |  2  |',
  ]);
});

test('a short row gets the cell typed into, written afresh', () => {
  assert.deepEqual(edit(['| a | b |', '|---|---|', '| 1 |'], (m) => setCell(m, 1, 1, '2')), ['| a | b |', '|---|---|', '| 1 | 2 |']);
});

test('rows and columns come and go', () => {
  const lines = ['| a | b |', '|---|---:|', '| 1 | 2 |'];
  assert.deepEqual(edit(lines, (m) => insertRow(m, 2)), [...lines, '|  |  |']);
  assert.deepEqual(edit(lines, (m) => assert.ok(deleteRow(m, 1))), lines.slice(0, 2));
  assert.deepEqual(edit(lines, (m) => assert.ok(!deleteRow(m, 0))), lines);
  assert.deepEqual(edit(lines, (m) => insertCol(m, 1)), ['| a |  | b |', '| --- | --- | ---: |', '| 1 |  | 2 |']);
  assert.deepEqual(edit(lines, (m) => deleteCol(m, 0)), ['| b |', '| ---: |', '| 2 |']);
  const one = parseTable(['| a |', '|---|']);
  assert.ok(!deleteCol(one, 0));
});

test('aligning a column changes only its delimiter cell', () => {
  assert.deepEqual(edit(['| a | b |', '|-----|---|', '| 1 | 2 |'], (m) => setAlign(m, 0, 'center')), ['| a | b |', '|:---:|---|', '| 1 | 2 |']);
});

test('formatTable pads every row to the header', () => {
  const m = parseTable(['a|b', '-|-', '1|']);
  assert.deepEqual(formatTable(m), ['| a   | b   |', '| --- | --- |', '| 1   |     |']);
  assert.equal(cellValue(m, 1, 1), '');
});

test('a place in the text is a cell', () => {
  const m = parseTable(['| a | bb |', '|---|----|', '| 1 | 22 |']);
  assert.deepEqual(cellAt(m, 0, 0), { r: 0, c: 0, caret: 0 });
  assert.deepEqual(cellAt(m, 0, 7), { r: 0, c: 1, caret: 1 });
  assert.deepEqual(cellAt(m, 1, 6), { r: 0, c: 1, caret: 0 });
  assert.deepEqual(cellAt(m, 2, 9), { r: 1, c: 1, caret: 2 });
});

test('finding tables in a long file is quick', () => {
  const parts = [];
  for (let i = 0; i < 2000; i++) parts.push('# section ' + i, 'Some prose with a | pipe.', '', '| a | b |', '|---|---|', '| 1 | 2 |', '');
  const d = doc(parts.join('\n'));
  const t0 = performance.now();
  for (let i = 0; i < 10; i++) assert.equal(findTables(d).length, 2000);
  const each = (performance.now() - t0) / 10;
  assert.ok(each < 50, `findTables took ${each.toFixed(1)}ms for 14000 lines`);
});

test('backslashes in a cell round-trip, as GitHub splits rows', () => {
  // \| is a pipe in a cell whatever comes before the backslash.
  assert.deepEqual(splitRow('| a\\\\| b |').cells.map((c) => c.text), ['a\\\\| b']);
  const lines = ['|a|b|', '|-|-|', '|1|2|', '| x | y |'];
  for (const v of ['foo\\|bar', 'foo\\', 'a|b']) {
    const out = edit(lines, (m) => setCell(m, 1, 0, v));
    const m = parseTable(out);
    assert.equal(m.rows[1].cells.length, 2, out.join('\n'));
    assert.equal(cellValue(m, 1, 0), v);
    assert.equal(cellValue(m, 1, 1), '2');
  }
});

test('a cell emptied at the open end of a row with no outer pipes keeps its place', () => {
  const lines = ['a | b', '- | -', '1 | 2'];
  for (const [r, c] of [[1, 0], [1, 1], [0, 0], [0, 1]]) {
    const out = edit(lines, (m) => setCell(m, r, c, ''));
    const m = parseTable(out);
    assert.equal(findTables(doc(out.join('\n'))).length, 1, out.join('\n'));
    assert.equal(cellValue(m, r, c), '');
    assert.equal(cellValue(m, r, 1 - c), r === 0 ? (c === 0 ? 'b' : 'a') : (c === 0 ? '2' : '1'));
  }
});

test('spaces around a typed value stay out of the file', () => {
  let lines = ['|1|2|', '|-|-|', '|x|y|', '| a | b |'];
  for (const v of ['h', 'h ', 'h w', 'h w ', 'h w z']) lines = edit(lines, (m) => setCell(m, 0, 0, v));
  assert.equal(lines[0], '|h w z|2|');
});

test('a line of inline code with three backticks opens no fence', () => {
  assert.equal(findTables(doc('```a``` here\n\n| a |\n|---|\n| 1 |')).length, 1);
});

// ---- the grids in the editor (md-table-widget.js) ----

test('an edit to a table changes only what differs', () => {
  const table = '| a | b |\n|---|---|\n| 1 | 2 |';
  const apply = (after) => {
    const s = EditorState.create({ doc: 'x\n' + table + '\ny' });
    return s.update({ changes: diff(table, after, 2) }).state.doc.toString();
  };
  for (const after of [
    '| a | bee |\n|---|---|\n| 1 | 2 |',
    '| a | b |\n|---|---|\n| 1 | 2 |\n|  |  |',
    '| a | b |\n|---|---|\n|  |  |\n| 1 | 2 |',
    '| a | b |\n|---|---|',
    '| a |\n|---|\n| 1 |',
  ]) assert.equal(apply(after), 'x\n' + after + '\ny');
  assert.deepEqual(diff(table, '| a | bee |\n|---|---|\n| 1 | 2 |', 0), [{ from: 7, to: 7, insert: 'ee' }]);
});

test('a table typed in the editor stays text until the cursor leaves it', () => {
  const text = 'intro\n| a | b |\n|---|---|\n| 1 | 2 |\n\nend';
  let s = EditorState.create({ doc: text, extensions: tableEditor({}) });
  assert.deepEqual(gridsIn(s), [6]);
  // Typing in the table's last row.
  const at = text.indexOf('2 |') + 1;
  s = s.update({ changes: { from: at, insert: '0' }, selection: { anchor: at + 1 } }).state;
  assert.deepEqual(gridsIn(s), []);
  // The cursor still in it keeps it text; off it, it is a grid again.
  s = s.update({ selection: { anchor: at - 1 } }).state;
  assert.deepEqual(gridsIn(s), []);
  s = s.update({ selection: { anchor: s.doc.length } }).state;
  assert.deepEqual(gridsIn(s), [6]);
  // A new text (a file loaded) leaves its tables grids.
  s = s.update({ changes: { from: 0, to: s.doc.length, insert: text }, selection: { anchor: 8 } }).state;
  assert.deepEqual(gridsIn(s), [6]);
  // A line deleted just above a table is no edit of it.
  s = s.update({ changes: { from: 0, to: 6 }, selection: { anchor: 0 } }).state;
  assert.deepEqual(gridsIn(s), [0]);
  // A read-only file shows its tables as text.
  assert.deepEqual(gridsIn(EditorState.create({ doc: text, extensions: [tableEditor({}), EditorState.readOnly.of(true)] })), []);
});

test('an undo in a grid keeps it a grid', () => {
  const text = 'intro\n| a | b |\n|---|---|\n| 1 | 2 |\n\nend';
  let s = EditorState.create({ doc: text, extensions: tableEditor({}), selection: { anchor: 8 } });
  // An undo puts back the text with the cursor still in the table.
  s = s.update({ changes: { from: text.indexOf('2 |'), insert: '0' }, userEvent: 'undo' }).state;
  assert.deepEqual(gridsIn(s), [6]);
});

test('a table typed by hand stays text on the blank line below it', () => {
  let s = EditorState.create({ doc: '', extensions: tableEditor({}) });
  const type = (str) => { s = s.update({ changes: { from: s.doc.length, insert: str }, selection: { anchor: s.doc.length + str.length }, userEvent: 'input.type' }).state; };
  type('| a | b |\n|---|---|');
  assert.deepEqual(gridsIn(s), []);
  type('\n');
  assert.deepEqual(gridsIn(s), []);
  type('| 1 | 2 |');
  assert.deepEqual(gridsIn(s), []);
  type('\n\nprose');
  assert.deepEqual(gridsIn(s), [0]);
});

test('prose typed around tables moves them without reading the file again', () => {
  const text = 'intro\n\n| a | b |\n|---|---|\n| 1 | 2 |\n\nend';
  let s = EditorState.create({ doc: text, extensions: tableEditor({}) });
  s = s.update({ changes: { from: 2, insert: 'xyz' } }).state;
  assert.deepEqual(gridsIn(s), [10]);
  s = s.update({ changes: { from: s.doc.length, insert: ' more words' } }).state;
  assert.deepEqual(gridsIn(s), [10]);
  // A pipe typed in prose may make a table: the text is read again.
  s = s.update({ changes: { from: s.doc.length, insert: '\n\n| x |\n|---|' } }).state;
  assert.equal(gridsIn(s).length, 2);
});

test('the "edit as grid" button is over the table shown as text that the cursor is in', () => {
  const text = 'intro\n| a | b |\n|---|---|\n| 1 | 2 |\n\nend';
  const at = (s) => (textTableAt(s) || {}).from ?? null;
  // The table editor off: any table the cursor is in.
  let s = EditorState.create({ doc: text, extensions: tableText({}) });
  assert.equal(at(s), null);
  s = s.update({ selection: { anchor: 10 } }).state;
  assert.equal(at(s), 6);
  s = s.update({ changes: { from: 0, insert: 'more ' } }).state;
  assert.equal(at(s), 11);
  s = s.update({ selection: { anchor: s.doc.length } }).state;
  assert.equal(at(s), null);
  assert.equal(at(EditorState.create({ doc: text, selection: { anchor: 10 }, extensions: [tableText({}), EditorState.readOnly.of(true)] })), null);
  // On: only the table typed as text, until the button shows it as a grid.
  s = EditorState.create({ doc: text, selection: { anchor: 10 }, extensions: tableEditor({}) });
  assert.equal(at(s), null);
  const end = text.indexOf('2 |') + 1;
  s = s.update({ changes: { from: end, insert: '0' }, selection: { anchor: end + 1 } }).state;
  assert.equal(at(s), 6);
  assert.deepEqual(gridsIn(s), []);
});
