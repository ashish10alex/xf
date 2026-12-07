// Tests for pane 2's SQL copy action and bottom-line scroll sync in vim mode.

import { test, beforeEach, afterEach } from 'node:test';
import assert from 'node:assert/strict';
import { S, copySQL } from '../assets/state.js';
import { sqlKey } from '../assets/sql-pane.js';
import * as vim from '../assets/vim.js';
import { sqlScrollOffset, sqlScrollTarget } from '../assets/view.js';

const origClip = Object.getOwnPropertyDescriptor(navigator, 'clipboard');
const origSecure = window.isSecureContext;

beforeEach(() => {
  S.view = null;
  S.flash = '';
  S.buf = vim.newBuffer();
});

afterEach(() => {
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
