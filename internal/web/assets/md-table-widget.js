// The table editor (ADR 0049): with it on, each table of a Markdown file
// in the source pane shows as a grid of cells, in place of its lines. The
// file's text stays what is edited: a cell typed into is one change to
// the table's text (md-table.js writes it), so undo, autosave, the
// preview, git's changes and blame see an ordinary edit.
//
// A table being typed as text stays text until the cursor leaves it, so a
// table can be written by hand. The cursor moving onto a table (j, k, the
// arrows, a search) goes into its grid: with vim's keys, out of insert
// mode, onto a cell (h/j/k/l move, i or a edit, esc leaves); else into
// the cell's text. Moving up past the first row or down past the last
// gives the keys back to the editor.
//
// With the table editor off, or a table typed as text, an "edit as grid"
// button over the table the cursor is in shows it as a grid again.
//
// source-editor.js loads this module the first time a Markdown file
// shows.

import * as cm from './vendor/codemirror.mjs';
import {
  findTables, splitRow, parseTable, writeTable, cellAt, cellValue, setCell, insertRow, deleteRow,
  insertCol, deleteCol, setAlign, nextAlign,
} from './md-table.js';

const onMac = /Mac|iPhone|iPad/.test(navigator.platform);

// fromGrid marks the grid's own transactions: its edits, and the cursor
// it puts back in the editor.
const fromGrid = cm.StateEffect.define();
const isOurs = (tr) => tr.effects.some((e) => e.is(fromGrid));

// hasKeys says whether the editor's text has the keys. view.hasFocus also
// asks that the window has the system's focus, which a key pressed in it
// always has, but a page driven from outside may not.
const hasKeys = (view) => view.root.activeElement === view.contentDOM;

const historyRun = (key) => (cm.historyKeymap.find((b) => b.key === key) || {}).run;
const undo = historyRun('Mod-z');
const redo = historyRun('Mod-y');

// opts is what source-editor.js passes: say(message); vim(), whether the
// editors have vim's keys, so that a cell has two states as vim's modes
// (esc in its text goes to the cell, esc there leaves); typing(view),
// whether a key typed in the editor now would be text (no vim, or vim's
// insert mode); off(view, pos), which turns the table editor off and puts
// the cursor at pos; on(), which turns it on; leaveEditor(), which gives the keys back to the page,
// as ctrl+w in the editor does; focused(), told that a cell has the keys.
let opts = { say: () => {}, vim: () => false, typing: () => true, off: () => {}, on: () => {}, leaveEditor: () => {}, focused: () => {} };

// ---- the tables shown as grids ----

const within = (t, pos) => pos >= t.from && pos <= t.to;

// touches says whether tr changed t's text, an edit just before or after
// it apart.
function touches(tr, t) {
  let hit = false;
  tr.changes.iterChangedRanges((_fA, _tA, fB, tB) => {
    if (fB <= t.to && tB >= t.from && !(fB === tB && (fB === t.from || fB === t.to))) hit = true;
  });
  return hit;
}

// wholeText says whether tr put in a new text whole, as a file loading
// does. Text put in an empty file is typed or pasted.
function wholeText(tr) {
  if (!tr.startState.doc.length) return false;
  let whole = false;
  tr.changes.iterChangedRanges((fA, tA) => { if (fA === 0 && tA === tr.startState.doc.length) whole = true; });
  return whole;
}

// typingIn says whether the cursor at head is typing table t as text: in
// it, or on the blank line just below it, where its next row starts.
function typingIn(doc, t, head) {
  if (within(t, head)) return true;
  if (t.to >= doc.length) return false;
  const next = doc.lineAt(t.to + 1);
  return head >= next.from && head <= next.to && !next.text.trim();
}

// An edit with none of these characters, on no fence line and not next to
// a table, leaves the tables as they were, only moved.
const structural = /[|`~:\n-]/;

// mapTables is tables moved by tr's changes, or null when they may have
// changed and the text has to be read again.
function mapTables(tr, tables) {
  let quiet = true;
  tr.changes.iterChanges((fA, tA, fB, _tB, ins) => {
    if (!quiet) return;
    if (structural.test(ins.toString()) || structural.test(tr.startState.doc.sliceString(fA, tA))) quiet = false;
    else if ('`~'.includes(tr.state.doc.lineAt(fB).text.trimStart()[0] || 'x')) quiet = false;
    else if (tables.some((t) => fA <= t.to + 1 && tA >= t.from - 1)) quiet = false;
  });
  if (!quiet) return null;
  return tables.map((t) => ({ ...t, from: tr.changes.mapPos(t.from), to: tr.changes.mapPos(t.to) }));
}

function decorate(state, tables, raw) {
  if (state.readOnly) return cm.Decoration.none;
  return cm.Decoration.set(tables.filter((t) => t.from !== raw).map((t) =>
    cm.Decoration.replace({ widget: new TableWidget(t.lines.join('\n')), block: true }).range(t.from, t.to)));
}

// asGrid shows the table typed as text as a grid again.
const asGrid = cm.StateEffect.define();

// tablesField is the file's tables, the one shown as text while it is
// typed (raw: its start), and the grids that replace the others.
const tablesField = cm.StateField.define({
  create(state) {
    const tables = findTables(state.doc);
    return { tables, raw: null, deco: decorate(state, tables, null) };
  },
  update(v, tr) {
    // Typing in prose moves the tables and their grids; only an edit that
    // may change a table reads the text again.
    let tables = v.tables, moved = null;
    if (tr.docChanged) {
      const mapped = mapTables(tr, v.tables);
      if (mapped) { tables = mapped; moved = v.deco.map(tr.changes); }
      else tables = findTables(tr.state.doc);
    }
    const doc = tr.state.doc, head = tr.state.selection.main.head;
    let raw = v.raw == null ? null : tr.changes.mapPos(v.raw, 1);
    // An edit in the editor to a table the cursor is in: not the grid's,
    // not an undo or redo (of the grid's edits, often), and not a whole
    // new text (a file loaded).
    if (tr.docChanged && !isOurs(tr) && !tr.isUserEvent('undo') && !tr.isUserEvent('redo') && !wholeText(tr)) {
      const t = tables.find((x) => within(x, head) && touches(tr, x));
      if (t) raw = t.from;
    }
    if (raw != null) {
      const t = tables.find((x) => within(x, raw));
      raw = t && typingIn(doc, t, head) ? t.from : null;
    }
    if (tr.effects.some((e) => e.is(asGrid))) raw = null;
    const same = raw === v.raw && tr.startState.readOnly === tr.state.readOnly;
    if (!tr.docChanged && same) return v;
    if (moved && same) return { tables, raw, deco: moved };
    return { tables, raw, deco: decorate(tr.state, tables, raw) };
  },
  provide: (f) => cm.EditorView.decorations.from(f, (v) => v.deco),
});

// gridsIn is where state's grids start, the tables shown as grids.
export function gridsIn(state) {
  const v = state.field(tablesField, false);
  if (!v || state.readOnly) return [];
  return v.tables.filter((t) => t.from !== v.raw).map((t) => t.from);
}

// gridAt is the table shown as a grid that holds pos, or null.
function gridAt(state, pos) {
  const v = state.field(tablesField, false);
  if (!v || state.readOnly) return null;
  return v.tables.find((t) => t.from !== v.raw && within(t, pos)) || null;
}

// tableOf is the table root draws, as the text is now.
function tableOf(view, root) {
  if (!root.isConnected) return null;
  const from = view.posAtDOM(root);
  const v = view.state.field(tablesField, false);
  return (v && v.tables.find((t) => t.from === from)) || null;
}

// rootAt is the grid of the table that starts at from, while it is drawn.
function rootAt(view, from) {
  for (const el of view.contentDOM.querySelectorAll('.md-tbl')) if (view.posAtDOM(el) === from) return el;
  return null;
}

// ---- writing an edit ----

// diff is the changes that turn table text a, at offset at, into b: the
// lines before and after that are the same are left alone, and a line
// that changed changes only between what it starts and ends with.
export function diff(a, b, at) {
  const A = a.split('\n'), B = b.split('\n');
  let s = 0;
  while (s < A.length && s < B.length && A[s] === B[s]) s++;
  let e = 0;
  while (e < A.length - s && e < B.length - s && A[A.length - 1 - e] === B[B.length - 1 - e]) e++;
  const starts = [];
  let p = at;
  for (const l of A) { starts.push(p); p += l.length + 1; }
  const midA = A.slice(s, A.length - e), midB = B.slice(s, B.length - e);
  if (midA.length === midB.length) {
    return midA.map((x, i) => {
      const y = midB[i];
      let pre = 0;
      while (pre < x.length && pre < y.length && x[pre] === y[pre]) pre++;
      let suf = 0;
      while (suf < x.length - pre && suf < y.length - pre && x[x.length - 1 - suf] === y[y.length - 1 - suf]) suf++;
      return { from: starts[s + i] + pre, to: starts[s + i] + x.length - suf, insert: y.slice(pre, y.length - suf) };
    });
  }
  const end = at + a.length;
  if (!midA.length) {
    return [s < A.length ? { from: starts[s], insert: midB.join('\n') + '\n' } : { from: end, insert: '\n' + midB.join('\n') }];
  }
  const last = s + midA.length - 1;
  if (!midB.length) {
    return [last + 1 < A.length ? { from: starts[s], to: starts[last + 1] } : { from: starts[s] - 1, to: end }];
  }
  return [{ from: starts[s], to: starts[last] + A[last].length, insert: midB.join('\n') }];
}

// change runs edit on the model of root's table and writes the table
// again. edit returning false changes nothing. It answers the model.
function change(view, root, edit, userEvent = 'input.table') {
  const t = tableOf(view, root);
  if (!t) return null;
  const m = parseTable(t.lines);
  if (edit(m) === false) return null;
  const before = t.lines.join('\n'), after = writeTable(m);
  if (after !== before) view.dispatch({ changes: diff(before, after, t.from), effects: fromGrid.of(null), userEvent });
  return m;
}

// ---- drawing ----

const bar = [
  ['row', '+ row', 'add a row below'],
  ['col', '+ col', 'add a column to the right'],
  ['delrow', '− row', 'remove the row'],
  ['delcol', '− col', 'remove the column'],
  ['align', 'align', 'align the column: none, left, center, right'],
  ['text', 'edit as text', 'show the tables as text (the "edit as grid" button over a table brings the grids back)'],
];

const shapeOf = (m) => m.rows.length + 'x' + m.ncols;

function sizeInput(input) { input.size = Math.max(3, input.value.length + 1); }

function draw(root, m) {
  root.textContent = '';
  root.xfShape = shapeOf(m);
  const tools = document.createElement('div');
  tools.className = 'md-tbl-bar';
  for (const [act, label, title] of bar) {
    const b = document.createElement('button');
    b.type = 'button';
    b.tabIndex = -1;
    b.dataset.act = act;
    b.textContent = label;
    b.title = title;
    tools.append(b);
  }
  const table = document.createElement('table');
  const head = table.createTHead(), body = table.createTBody();
  m.rows.forEach((_, r) => {
    const tr = (r === 0 ? head : body).insertRow();
    for (let c = 0; c < m.ncols; c++) {
      const cell = document.createElement(r === 0 ? 'th' : 'td');
      cell.tabIndex = -1;
      cell.dataset.r = r;
      cell.dataset.c = c;
      const input = document.createElement('input');
      input.className = 'md-tbl-in';
      input.spellcheck = false;
      input.autocomplete = 'off';
      input.autocapitalize = 'off';
      input.setAttribute('autocorrect', 'off');
      input.dataset.r = r;
      input.dataset.c = c;
      input.value = cellValue(m, r, c);
      sizeInput(input);
      cell.append(input);
      tr.append(cell);
    }
  });
  root.append(tools, table);
  alignCells(root, m);
}

function alignCells(root, m) {
  for (const input of root.querySelectorAll('input.md-tbl-in')) {
    const a = m.aligns[+input.dataset.c] || 'none';
    const want = a === 'none' ? '' : a;
    if (input.style.textAlign !== want) input.style.textAlign = want;
  }
}

// activeOf is the cell of root that has the keys: {r, c, how}, how the
// caret's place in it, or 'nav' for the cell itself.
function activeOf(root) {
  const el = document.activeElement;
  if (!(el instanceof HTMLElement) || !root.contains(el) || el.dataset.r == null) return null;
  return { r: +el.dataset.r, c: +el.dataset.c, how: el instanceof HTMLInputElement ? el.selectionStart : 'nav' };
}

// patch shows model m in root, drawn before: each cell's value, the one
// typed into apart, or all of it again when rows or columns came or went.
function patch(root, m) {
  if (root.xfShape !== shapeOf(m)) {
    const a = activeOf(root);
    draw(root, m);
    if (a) focusCell(root, Math.min(a.r, m.rows.length - 1), Math.min(a.c, m.ncols - 1), a.how);
    return;
  }
  for (const input of root.querySelectorAll('input.md-tbl-in')) {
    const v = cellValue(m, +input.dataset.r, +input.dataset.c);
    const focused = input === document.activeElement;
    if (input.value === v || (focused && root.xfTyping)) continue;
    const at = input.selectionStart;
    input.value = v;
    sizeInput(input);
    if (focused) input.setSelectionRange(Math.min(at, v.length), Math.min(at, v.length));
  }
  alignCells(root, m);
}

// focusCell gives the keys to row r's column c: its text, the caret at
// how ('end', or a place), or the cell itself (how 'nav').
function focusCell(root, r, c, how) {
  const cell = root.querySelector(`[data-r="${r}"][data-c="${c}"]:not(input)`);
  if (!cell) return;
  if (how === 'nav') { cell.focus(); return; }
  const input = cell.querySelector('input');
  input.focus();
  const at = how === 'end' || how == null ? input.value.length : Math.min(how, input.value.length);
  input.setSelectionRange(at, at);
}

class TableWidget extends cm.WidgetType {
  constructor(text) { super(); this.text = text; }
  eq(other) { return other.text === this.text; }
  get estimatedHeight() { return (this.text.split('\n').length - 1) * 23 + 36; }
  toDOM(view) {
    const root = document.createElement('div');
    root.className = 'md-tbl';
    draw(root, parseTable(this.text.split('\n')));
    wire(view, root);
    return root;
  }
  updateDOM(dom) {
    patch(dom, parseTable(this.text.split('\n')));
    return true;
  }
  ignoreEvent() { return true; }
}

// ---- the tables shown as text ----

// textField is the file's tables while the table editor is off and they
// all show as text.
const textField = cm.StateField.define({
  create: (state) => findTables(state.doc),
  update(tables, tr) {
    if (!tr.docChanged) return tables;
    return mapTables(tr, tables) || findTables(tr.state.doc);
  },
});

// textTableAt is the table shown as text that the cursor is in, or null:
// with the table editor on, the one typed as text; off, any.
export function textTableAt(state) {
  if (state.readOnly) return null;
  const sel = state.selection.main;
  const v = state.field(tablesField, false);
  const tables = v ? v.tables.filter((t) => t.from === v.raw) : state.field(textField, false) || [];
  return tables.find((t) => within(t, sel.head) && within(t, sel.anchor)) || null;
}

// toGrid shows the table shown as text that the cursor is in as a grid,
// and gives the keys to the cell the cursor is in.
function toGrid(view) {
  const t = textTableAt(view.state);
  if (!t) return;
  if (view.state.field(tablesField, false)) view.dispatch({ effects: [asGrid.of(null), fromGrid.of(null)] });
  else opts.on();
  const head = view.state.selection.main.head;
  const g = gridAt(view.state, head);
  if (g) enter(view, g.from, head);
}

// gridButton is the "edit as grid" button over the table shown as text
// that the cursor is in, field the one whose changes move it.
function gridButton(field) {
  return cm.showTooltip.compute([field, 'selection'], (state) => {
    const t = textTableAt(state);
    if (!t) return null;
    return {
      pos: t.from,
      above: true,
      create: (view) => {
        const dom = document.createElement('div');
        dom.className = 'md-tbl-hint';
        const b = document.createElement('button');
        b.type = 'button';
        b.tabIndex = -1;
        b.textContent = 'edit as grid';
        b.title = 'show the tables as grids';
        // The editor keeps the keys until the grid takes them.
        dom.addEventListener('mousedown', (e) => {
          e.preventDefault();
          e.stopPropagation();
          toGrid(view);
        });
        dom.append(b);
        return { dom };
      },
    };
  });
}

// ---- the keys and the mouse ----

// leave gives the keys back to the editor, the cursor on the line above
// the table (dir -1), below it (1), or below it if there is one (0).
function leave(view, root, dir) {
  const t = tableOf(view, root);
  if (!t) { view.focus(); return; }
  const doc = view.state.doc;
  const above = t.from > 0 ? doc.lineAt(t.from - 1).from : null;
  const below = t.to < doc.length ? t.to + 1 : null;
  const pos = dir < 0 ? above : dir > 0 ? below : below ?? above;
  if (pos == null) {
    // The table is the whole file: esc gives the keys back to the page.
    if (dir === 0) opts.leaveEditor();
    return;
  }
  view.dispatch({ selection: { anchor: pos }, effects: [fromGrid.of(null), cm.EditorView.scrollIntoView(pos)] });
  view.focus();
}

// enter gives the keys to the cell of the table at from that pos is in,
// if pos is still in it.
function enter(view, from, pos) {
  if (pos > view.state.doc.length) return;
  const t = gridAt(view.state, pos);
  if (!t || t.from !== from) return;
  const root = rootAt(view, t.from);
  if (!root) return;
  const m = parseTable(t.lines);
  const line = view.state.doc.lineAt(pos);
  const { r, c, caret } = cellAt(m, line.number - view.state.doc.lineAt(t.from).number, pos - line.from);
  focusCell(root, r, c, opts.typing(view) ? caret : 'nav');
}

// refocus gives the keys to cell (r, c) of the table at from once the
// edit has been drawn.
function refocus(view, from, r, c, how) {
  const root = rootAt(view, from);
  if (root) focusCell(root, r, c, how);
}

// act is a bar's button, or a key that adds a row, on the cell at (or the
// one with the keys): it changes the table and gives the keys to the cell
// it names after.
function act(view, root, name, at) {
  const t = tableOf(view, root);
  if (!t) return;
  const { r, c } = at || activeOf(root) || { r: 0, c: 0 };
  const how = at && at.how != null ? at.how : 'end';
  let to = null;
  if (name === 'row') {
    change(view, root, (m) => { to = [insertRow(m, r + 1), c]; });
  } else if (name === 'rowAbove') {
    change(view, root, (m) => { to = [insertRow(m, Math.max(1, r)), c]; });
  } else if (name === 'col') {
    change(view, root, (m) => { to = [r, insertCol(m, c + 1)]; });
  } else if (name === 'delrow') {
    if (r === 0) { opts.say('the header row stays: remove the table as text'); return; }
    change(view, root, (m) => { if (!deleteRow(m, r)) return false; to = [Math.min(r, m.rows.length - 1), c]; });
  } else if (name === 'delcol') {
    change(view, root, (m) => {
      if (!deleteCol(m, c)) { opts.say('a table keeps one column at least'); return false; }
      to = [r, Math.min(c, m.ncols - 1)];
    });
  } else if (name === 'align') {
    change(view, root, (m) => { const a = nextAlign(m.aligns[c]); setAlign(m, c, a); opts.say('column aligned: ' + a); to = [r, c]; });
  } else if (name === 'text') {
    const m = parseTable(t.lines);
    const i = r === 0 ? 0 : r + 1;
    const cell = m.parsed[i].cells[c];
    const line = view.state.doc.lineAt(t.from).number + i;
    opts.off(view, view.state.doc.line(line).from + (cell ? cell.end : 0));
    return;
  }
  if (to) refocus(view, t.from, to[0], to[1], how);
}

function history(view, root, run) {
  const t = tableOf(view, root);
  const a = activeOf(root);
  if (!run || !run(view)) return;
  if (!root.isConnected) {
    // The table changed shape or went: back into its grid where it is now.
    const now = t && gridAt(view.state, t.from);
    const again = now && rootAt(view, now.from);
    const cols = again && again.querySelectorAll('tr:first-child > *').length;
    if (again && a) focusCell(again, Math.min(a.r, again.querySelectorAll('tr').length - 1), Math.min(a.c, cols - 1), a.how);
    else view.focus();
  }
}

function wire(view, root) {
  root.addEventListener('input', (e) => {
    const input = e.target;
    if (!(input instanceof HTMLInputElement)) return;
    sizeInput(input);
    root.xfTyping = true;
    try { change(view, root, (m) => setCell(m, +input.dataset.r, +input.dataset.c, input.value), 'input.type'); }
    finally { root.xfTyping = false; }
  });
  root.addEventListener('mousedown', (e) => {
    const b = e.target instanceof Element && e.target.closest('button[data-act]');
    if (!b) return;
    // The pane's own mousedown would give the keys to the editor: the
    // button may be gone by then, redrawn, so not inside it any more.
    e.preventDefault();
    e.stopPropagation();
    act(view, root, b.dataset.act);
  });
  root.addEventListener('focusin', () => opts.focused());
  root.addEventListener('keydown', (e) => onKey(view, root, e));
}

function onKey(view, root, e) {
  const el = e.target;
  if (!(el instanceof HTMLElement) || el.dataset.r == null) return;
  // A key that ends an input method's composition is the composition's.
  if (e.isComposing || e.keyCode === 229) return;
  const input = el instanceof HTMLInputElement ? el : null;
  const t = tableOf(view, root);
  if (!t) return;
  const rows = t.lines.length - 1, cols = splitRow(t.lines[0]).cells.length;
  const r = +el.dataset.r, c = +el.dataset.c;
  const k = e.key;
  const mod = onMac ? e.metaKey && !e.ctrlKey : e.ctrlKey && !e.metaKey;
  const used = () => { e.preventDefault(); e.stopPropagation(); };
  const go = (r2, c2, how) => focusCell(root, r2, c2, how);
  const nav = !input;

  // The editor's undo, not the box's: the table's text is the file's.
  if (mod && !e.altKey && (k === 'z' || k === 'Z')) { used(); history(view, root, e.shiftKey ? redo : undo); return; }
  if (mod && !e.altKey && !e.shiftKey && k === 'y' && !onMac) { used(); history(view, root, redo); return; }
  // ctrl+w gives the keys back to the page, as in the editor.
  if (e.ctrlKey && !e.metaKey && !e.altKey && k === 'w') { used(); opts.leaveEditor(); return; }
  if (e.altKey || e.metaKey || (e.ctrlKey && !(nav && k === 'r'))) return;

  const how = nav ? 'nav' : 'end';
  const next = () => (c < cols - 1 ? go(r, c + 1, how) : r < rows - 1 ? go(r + 1, 0, how) : act(view, root, 'row', { r, c: 0, how }));
  const prev = () => (c > 0 ? go(r, c - 1, how) : r > 0 ? go(r - 1, cols - 1, how) : null);
  const up = () => (r > 0 ? go(r - 1, c, how) : leave(view, root, -1));
  const down = () => (r < rows - 1 ? go(r + 1, c, how) : leave(view, root, 1));

  if (k === 'Tab') { used(); if (e.shiftKey) prev(); else next(); return; }
  if (k === 'ArrowUp') { used(); up(); return; }
  if (k === 'ArrowDown') { used(); down(); return; }
  if (input) {
    const empty = input.selectionStart === input.selectionEnd;
    if (k === 'Enter') { used(); if (e.shiftKey) { if (r > 0) go(r - 1, c, 'end'); } else if (r < rows - 1) go(r + 1, c, 'end'); else act(view, root, 'row', { r, c, how: 'end' }); return; }
    if (k === 'ArrowLeft' && !e.shiftKey && empty && input.selectionStart === 0 && c > 0) { used(); go(r, c - 1, 'end'); return; }
    if (k === 'ArrowRight' && !e.shiftKey && empty && input.selectionEnd === input.value.length && c < cols - 1) { used(); go(r, c + 1, 0); return; }
    if (k === 'Escape') { used(); if (opts.vim()) go(r, c, 'nav'); else leave(view, root, 0); return; }
    return;
  }
  // A cell with vim's keys, out of its text.
  used();
  if (k === 'h' || k === 'ArrowLeft') { if (c > 0) go(r, c - 1, 'nav'); }
  else if (k === 'l' || k === 'ArrowRight') { if (c < cols - 1) go(r, c + 1, 'nav'); }
  else if (k === 'k') up();
  else if (k === 'j') down();
  else if (k === '0' || k === '^') go(r, 0, 'nav');
  else if (k === '$') go(r, cols - 1, 'nav');
  else if (k === 'i' || k === 'I') go(r, c, 0);
  else if (k === 'a' || k === 'A' || k === 'Enter') go(r, c, 'end');
  else if (k === 'o') act(view, root, 'row', { r, c, how: 0 });
  else if (k === 'O') act(view, root, 'rowAbove', { r, c, how: 0 });
  else if (k === 'u') history(view, root, undo);
  else if (k === 'r' && e.ctrlKey) history(view, root, redo);
  else if (k === 'Escape') leave(view, root, 0);
}

// ---- the cursor going onto a table ----

// crossed is the grid a move by keys from line was to line now stepped
// over, from the line just above it to the line just below (down) or
// back: ↑, ↓, j and k step over a block widget as over one line.
export function crossed(state, was, now) {
  if (Math.abs(was - now) < 2) return null;
  const v = state.field(tablesField, false);
  if (!v || state.readOnly) return null;
  const doc = state.doc;
  for (const t of v.tables) {
    if (t.from === v.raw) continue;
    const first = doc.lineAt(t.from).number, last = doc.lineAt(t.to).number;
    if (was === first - 1 && now === last + 1) return { t, down: true };
    if (was === last + 1 && now === first - 1) return { t, down: false };
  }
  return null;
}

// near says whether pos is in the grid's table at from, or on the line
// just above or below it.
function near(state, from, pos) {
  const t = gridAt(state, from);
  if (!t) return false;
  const doc = state.doc, n = doc.lineAt(pos).number;
  return n >= doc.lineAt(t.from).number - 1 && n <= doc.lineAt(t.to).number + 1;
}

// enterOnMove is the cursor moving by keys into a grid's table, or over
// it: it goes on into the grid, onto the cell it is in, or onto the first
// row going down and the last going up.
const enterOnMove = cm.ViewPlugin.fromClass(class {
  update(u) {
    if (!u.selectionSet || u.docChanged || u.transactions.some(isOurs)) return;
    if (u.transactions.some((tr) => tr.isUserEvent('select.pointer'))) return;
    const sel = u.state.selection;
    if (sel.ranges.length > 1 || !sel.main.empty) return;
    const view = u.view, head = sel.main.head;
    // Once the key is done: the editor has the keys then, and a move made
    // while it hadn't (a file loading, a jump from elsewhere) stays.
    const later = (f) => setTimeout(() => { if (hasKeys(view)) f(); });
    const t = gridAt(u.state, head);
    // The editor may put the cursor out of the hidden text again, past
    // the grid, meanwhile: the grid is still where it went.
    if (t) { later(() => { if (near(view.state, t.from, view.state.selection.main.head)) enter(view, t.from, head); }); return; }
    const doc = u.state.doc;
    const x = crossed(u.state, doc.lineAt(u.startState.selection.main.head).number, doc.lineAt(head).number);
    if (!x) return;
    later(() => {
      if (view.state.selection.main.head !== head) return;
      const root = rootAt(view, x.t.from);
      if (root) focusCell(root, x.down ? 0 : x.t.lines.length - 2, 0, opts.typing(view) ? 'end' : 'nav');
    });
  }
});

// A focus coming back to the editor with the cursor in a grid's table
// goes on into the grid.
const enterOnFocus = cm.EditorView.domEventHandlers({
  focus(_e, view) {
    const sel = view.state.selection;
    if (sel.ranges.length > 1 || !sel.main.empty) return false;
    const t = gridAt(view.state, sel.main.head);
    if (t) setTimeout(() => { if (hasKeys(view)) enter(view, t.from, view.state.selection.main.head); });
    return false;
  },
});

const theme = cm.EditorView.baseTheme({
  '.md-tbl': { padding: '4px 6px 6px', overflowX: 'auto' },
  '.md-tbl table': { borderCollapse: 'collapse' },
  '.md-tbl th, .md-tbl td': { border: '1px solid var(--rule)', padding: '0', outline: 'none' },
  '.md-tbl th': { backgroundColor: 'var(--bg-2)', textAlign: 'left' },
  '.md-tbl-in': {
    font: 'inherit', color: 'var(--fg)', background: 'transparent', border: 'none', outline: 'none',
    padding: '1px 8px', minWidth: '3ch', fieldSizing: 'content', caretColor: 'var(--focus)',
  },
  '.md-tbl th .md-tbl-in': { fontWeight: '600' },
  '.md-tbl th:focus-within, .md-tbl td:focus-within': { boxShadow: 'inset 0 0 0 1px var(--focus)' },
  '.md-tbl th:focus, .md-tbl td:focus': { boxShadow: 'inset 0 0 0 2px var(--focus)', backgroundColor: 'var(--focus-glow)' },
  // The bar keeps its room while hidden, so a grid taking the keys doesn't
  // change its height and move the lines below it.
  '.md-tbl-bar': { display: 'flex', visibility: 'hidden', gap: '4px', marginBottom: '4px', fontFamily: 'var(--chrome)', fontSize: '11px' },
  '.md-tbl:focus-within .md-tbl-bar': { visibility: 'visible' },
  '.md-tbl-bar button, .md-tbl-hint button': {
    font: 'inherit', color: 'var(--dim)', background: 'transparent', border: '1px solid var(--rule)',
    borderRadius: '3px', padding: '0 6px', cursor: 'pointer',
  },
  '.md-tbl-bar button:hover, .md-tbl-hint button:hover': { color: 'var(--fg)', borderColor: 'var(--focus)' },
  // Just the button over the line above the table, as the grid's bar is,
  // while the editor has the keys.
  '.cm-tooltip.md-tbl-hint': {
    background: 'transparent !important', border: 'none !important', boxShadow: 'none',
    padding: '0 0 2px', fontFamily: 'var(--chrome)', fontSize: '11px',
  },
  '.md-tbl-hint button': { backgroundColor: 'var(--panel)' },
  '&:not(.cm-focused) .md-tbl-hint': { display: 'none' },
});

// tableEditor is the extension that shows a Markdown file's tables as
// grids, o being opts (above).
export function tableEditor(o) {
  opts = { ...opts, ...o };
  return [tablesField, enterOnMove, enterOnFocus, gridButton(tablesField), theme];
}

// tableText is the extension for a Markdown file with the table editor
// off: its tables show as text, with the button that brings the grids
// back. o is opts (above).
export function tableText(o) {
  opts = { ...opts, ...o };
  return [textField, gridButton(textField), theme];
}
