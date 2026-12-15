// Tests for pane 2's SQL copy action and bottom-line scroll sync in vim mode.

import { test, beforeEach, afterEach } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { S, copySQL, toggleVimMode } from '../assets/state.js';
import { endSQLSearch, setSQLSearchQuery, sqlKey } from '../assets/sql-pane.js';
import * as vim from '../assets/vim.js';
import { noteVimMode } from '../assets/vim-mode.js';
import { codeLine, marksOf, sqlCopyText, sqlScrollOffset, sqlScrollTarget } from '../assets/view.js';

const origClip = Object.getOwnPropertyDescriptor(navigator, 'clipboard');
const origSecure = window.isSecureContext;

beforeEach(() => {
  S.view = null;
  S.flash = '';
  S.buf = vim.newBuffer();
  S.sqlSearch = { typing: false, query: '', from: null, prev: null, prevHl: false };
  noteVimMode(false);
});

afterEach(() => {
  noteVimMode(false);
  if (origClip) Object.defineProperty(navigator, 'clipboard', origClip);
  else delete navigator.clipboard;
  window.isSecureContext = origSecure;
});

test('copySQL copies the displayed SQL lines and reports the line count', async () => {
  let copied = '';
  window.isSecureContext = true;
  Object.defineProperty(navigator, 'clipboard', {
    configurable: true,
    value: { writeText: async (text) => { copied = text; } },
  });

  S.view = { sql: { plain: ['-- query', 'SELECT 1', 'FROM orders'], empty: false } };
  assert.equal(copySQL(), true);
  await Promise.resolve();
  assert.equal(copied, '-- query\nSELECT 1\nFROM orders');
  assert.equal(S.flash, 'copied SQL (3 lines)');
});

test('copySQL says when there is no SQL to copy', () => {
  assert.equal(copySQL(), false);
  assert.equal(S.flash, 'no SQL to copy');

  S.view = { sql: { plain: ['no SQL'], empty: true } };
  assert.equal(copySQL(), false);
  assert.equal(S.flash, 'no SQL to copy');
});

test('SQL pane scroll sync keeps visual selection on the last line for every pane height remainder', () => {
  noteVimMode(true);
  const LH = 20;
  const lines = Array.from({ length: 30 }, (_, i) => `SELECT ${i}`);

  for (let rem = 0; rem < LH; rem++) {
    const clientHeight = 15 * LH + rem;
    const scrollHeight = lines.length * LH;
    const height = Math.floor(clientHeight / LH);
    const b = vim.newBuffer();
    b.height = height;
    vim.setText(b, lines, true);
    S.buf = b;

    // Enter visual-line mode on line 0 and jump to the last line with G.
    assert.equal(sqlKey('V'), true);
    assert.equal(sqlKey('G'), true);
    assert.equal(b.row, lines.length - 1, `rem=${rem}: cursor reaches last line`);

    // Simulate the browser clamping scrollTop to scrollHeight - clientHeight
    // and firing onScroll back into vim.scrollView.
    const maxTop = scrollHeight - clientHeight;
    const scrollTop = Math.min(sqlScrollTarget(b.offset, scrollHeight, clientHeight, LH), maxTop);
    const off = sqlScrollOffset(scrollTop, scrollHeight, clientHeight, b.text.length, b.height, LH);
    assert.equal(off, b.offset, `rem=${rem}: bottom scrollTop maps back to max offset`);
    if (off !== b.offset) vim.scrollView(b, off - b.offset);

    assert.equal(b.row, lines.length - 1, `rem=${rem}: last line stays selected after scroll event`);
    assert.deepEqual(vim.selection(b).slice(0, 3), [0, 0, lines.length - 1]);

    const [text, count] = vim.yankVisual(b);
    assert.equal(count, lines.length, `rem=${rem}: yank includes all lines`);
    assert.equal(text.endsWith('SELECT 29'), true, `rem=${rem}: yank includes last line`);
  }
});

test('sqlScrollOffset distinguishes second-to-last offset from bottom even when remainder is LH - 1', () => {
  const LH = 20;
  const lineCount = 30;
  const clientHeight = 15 * LH + 19; // maxTop = 281, offset 14 target = 280
  const scrollHeight = lineCount * LH;
  const height = 15;

  assert.equal(sqlScrollTarget(14, scrollHeight, clientHeight, LH), 280);
  assert.equal(sqlScrollTarget(15, scrollHeight, clientHeight, LH), 281);
  assert.equal(sqlScrollOffset(280, scrollHeight, clientHeight, lineCount, height, LH), 14);
  assert.equal(sqlScrollOffset(281, scrollHeight, clientHeight, lineCount, height, LH), 15);
});

test('visualText reads selected SQL without ending visual mode', () => {
  const b = vim.newBuffer();
  vim.setText(b, ['SELECT a', 'FROM t', 'WHERE x = 1'], true);
  b.visual = vim.VISUAL_LINE;
  b.vrow = 0; b.vcol = 0;
  b.row = 1; b.col = 3;

  const [text, count] = vim.visualText(b);
  assert.equal(text, 'SELECT a\nFROM t');
  assert.equal(count, 2);
  assert.equal(b.visual, vim.VISUAL_LINE);
  assert.equal(b.row, 1);
});

test('sqlCopyText supplies clean SQL for keyboard visual selection and virtualized overflow only', () => {
  noteVimMode(true);
  const b = vim.newBuffer();
  const lines = Array.from({ length: 40 }, (_, i) => `SELECT ${i}`);
  vim.setText(b, lines, true);

  // Without visual selection, let the browser copy its native selection.
  assert.equal(sqlCopyText(b, { isCollapsed: true }, null, 0, 20), null);

  // Keyboard visual selection (collapsed native selection) copies plain SQL.
  b.visual = vim.VISUAL_LINE;
  b.vrow = 1; b.vcol = 0;
  b.row = 2; b.col = 0;
  assert.equal(sqlCopyText(b, { isCollapsed: true }, null, 0, 20), 'SELECT 1\nSELECT 2');

  // Native selection outside the SQL box is never hijacked.
  const inside = {};
  const outside = {};
  const box = { contains: (n) => n === inside };
  assert.equal(sqlCopyText(b, { isCollapsed: false, anchorNode: outside, focusNode: outside }, box, 0, 20), null);

  // Native selection within rendered rows lets the browser keep exact boundaries.
  assert.equal(sqlCopyText(b, { isCollapsed: false, anchorNode: inside, focusNode: inside }, box, 0, 20), null);

  // Native selection extending past the virtualized window falls back to full buffer text.
  b.vrow = 0; b.row = 25;
  assert.equal(
    sqlCopyText(b, { isCollapsed: false, anchorNode: inside, focusNode: inside }, box, 10, 30),
    lines.slice(0, 26).join('\n'),
  );
});

test('SQL preview gutters and EOL marks keep line numbers out of copied DOM text', () => {
  // codeLine renders an end-of-line mark without a space text node.
  const nodes = codeLine([['k', 'SELECT']], 6, [[0, 7, 'visual']]);
  const eol = nodes[nodes.length - 1];
  assert.equal(eol.props.class, 'code-eol visual');
  assert.equal(eol.props['aria-hidden'], 'true');
  assert.equal(eol.props.children, undefined);

  // SQLBody renders gutter numbers via data-line (CSS ::before), not text children.
  const viewJS = readFileSync(new URL('../assets/view.js', import.meta.url), 'utf8');
  assert.match(viewJS, /class="gutter"\s+data-line=\$\{r \+ 1\}\s+aria-hidden="true"[^>]*><\/span>/);

  // CSS renders .gutter via ::before and disables selection in Safari/WebKit too.
  const css = readFileSync(new URL('../assets/style.css', import.meta.url), 'utf8');
  const gutter = css.match(/\.gutter\s*\{([^}]+)\}/);
  assert.ok(gutter, 'expected .gutter rule in style.css');
  assert.match(gutter[1], /user-select:\s*none/);
  assert.match(gutter[1], /-webkit-user-select:\s*none/);
  assert.match(css, /\.gutter::before\s*\{\s*content:\s*attr\(data-line\);\s*\}/);

  const cmGutter = css.match(/\.cm-editor\s+\.cm-gutters\s*\{([^}]+)\}/);
  assert.ok(cmGutter, 'expected .cm-editor .cm-gutters rule in style.css');
  assert.match(cmGutter[1], /user-select:\s*none/);
  assert.match(cmGutter[1], /-webkit-user-select:\s*none/);
});

test('with vimMode disabled, SQL preview disables vim keys, cursor, visual marks, and copy hijack', () => {
  noteVimMode(false);
  const lines = Array.from({ length: 30 }, (_, i) => `SELECT col_${i} FROM tbl`);
  const b = vim.newBuffer();
  b.height = 10;
  vim.setText(b, lines, true);
  S.buf = b;

  // Vim navigation, visual mode, yank, and word-under-cursor keys are disabled.
  for (const k of ['h', 'j', 'k', 'l', 'w', 'W', 'b', 'B', '0', '^', '$', 'g', 'G', 'v', 'V', 'y', 'Y', 'o', '*', '#', 'ctrl+d', 'ctrl+u', 'ctrl+e', 'ctrl+y', 'ctrl+n', 'ctrl+p', 'n', 'N']) {
    assert.equal(sqlKey(k), false, `vim key ${k} should be ignored when vimMode is off`);
  }
  assert.equal(b.row, 0);
  assert.equal(b.col, 0);
  assert.equal(b.offset, 0);
  assert.equal(b.visual, vim.VISUAL_NONE);
  assert.equal(b.pendingY, false);
  assert.equal(S.flash, '');

  // Standard non-vim scrolling keys still scroll the preview.
  assert.equal(sqlKey('down'), true);
  assert.equal(b.offset, 1);
  assert.equal(sqlKey('up'), true);
  assert.equal(b.offset, 0);
  assert.equal(sqlKey('pgdown'), true);
  assert.equal(b.offset, 9);
  assert.equal(sqlKey('pgup'), true);
  assert.equal(b.offset, 0);
  assert.equal(sqlKey('end'), true);
  assert.equal(b.offset, 20);
  assert.equal(sqlKey('home'), true);
  assert.equal(b.offset, 0);

  // / search still works without vim mode, and esc clears highlights.
  assert.equal(sqlKey('/'), true);
  assert.equal(S.sqlSearch.typing, true);
  setSQLSearchQuery('col_15');
  endSQLSearch(true);
  assert.equal(b.hlHits, true);
  assert.equal(b.row, 15);
  assert.equal(sqlKey('n'), true);
  assert.equal(sqlKey('N'), true);

  // marksOf shows search hits without vim cursor or visual highlights.
  b.visual = vim.VISUAL_LINE;
  b.vrow = 14;
  const marks = marksOf(b, 15, true);
  assert.equal(marks.some((m) => m[2] === 'cursor'), false);
  assert.equal(marks.some((m) => m[2] === 'visual'), false);
  assert.equal(marks.some((m) => m[2] === 'hit-cur'), true);

  // sqlCopyText never intercepts copy when vimMode is off.
  assert.equal(sqlCopyText(b, { isCollapsed: true }, null, 0, 20), null);

  // esc clears active search highlights, then falls through.
  assert.equal(sqlKey('esc'), true);
  assert.equal(b.hlHits, false);
  assert.equal(sqlKey('esc'), false);
  assert.equal(sqlKey('n'), false);
});

test('toggling vimMode off clears active SQL preview visual state', async () => {
  const origFetch = globalThis.fetch;
  globalThis.fetch = async () => new Response('{}', { headers: { 'Content-Type': 'application/json' } });
  try {
    noteVimMode(true);
    vim.setText(S.buf, ['SELECT 1', 'SELECT 2'], true);
    assert.equal(sqlKey('V'), true);
    assert.equal(S.buf.visual, vim.VISUAL_LINE);
    S.buf.pendingY = true;

    await toggleVimMode(() => {});
    assert.equal(S.buf.visual, vim.VISUAL_NONE);
    assert.equal(S.buf.pendingY, false);
  } finally {
    globalThis.fetch = origFetch;
  }
});
