import { readFileSync } from 'node:fs';
import { test } from 'node:test';
import assert from 'node:assert/strict';
import * as cm from '../assets/vendor/codemirror.mjs';
import { lensSummary, splitDiagnostic, diagnosticHint } from '../assets/editor.js';

test('lensSummary keeps a single crisp line and drops BigQuery coordinates', () => {
  assert.equal(
    lensSummary("SyntaxError: Unexpected identifier 'PIP_CODE'\n  PIP_CODE: \"Pipeline Code\",\n  ^^^^^^^^"),
    "SyntaxError: Unexpected identifier 'PIP_CODE'",
  );
  assert.equal(
    lensSummary('Unrecognized name: cust_id; Did you mean customer_id? at [5:3]'),
    'Unrecognized name: cust_id; Did you mean customer_id?',
  );
  assert.equal(lensSummary('\n\n   multiple   spaces\t\nhere'), 'multiple spaces');
});

test('splitDiagnostic extracts error class badges and falls back to source/severity', () => {
  assert.deepEqual(
    splitDiagnostic("SyntaxError: Unexpected identifier 'PIP_CODE'", 'dataform compile', 'error'),
    { badge: 'SyntaxError', body: "Unexpected identifier 'PIP_CODE'" },
  );
  assert.deepEqual(
    splitDiagnostic('Unrecognized name: id at [1:8]', 'bigquery dry run', 'error'),
    { badge: 'BigQuery', body: 'Unrecognized name: id' },
  );
  assert.deepEqual(
    splitDiagnostic('Could not resolve "raw_orders"', 'dataform compile', 'error'),
    { badge: 'Compile', body: 'Could not resolve "raw_orders"' },
  );
  assert.deepEqual(
    splitDiagnostic('unknown key', 'xf config', 'warning'),
    { badge: 'Config', body: 'unknown key' },
  );
  assert.deepEqual(
    splitDiagnostic('check failed', '', 'warning'),
    { badge: 'Warning', body: 'check failed' },
  );
});

test('diagnosticHint spots a missing trailing comma on the line above', () => {
  const src = [
    'const column_description = {',
    '  CAPAC : "Capacity for an attribute ? "',
    '  PIP_CODE: "Pipeline Code",',
    '};',
  ].join('\n');
  const doc = cm.Text.of(src.split('\n'));
  const pos = doc.line(3).from + 2;
  assert.equal(
    diagnosticHint(doc, pos, "SyntaxError: Unexpected identifier 'PIP_CODE'"),
    'Line 2 may be missing a trailing comma.',
  );

  // When line 2 already ends with a comma, no false hint is shown.
  const ok = src.replace('"Capacity for an attribute ? "', '"Capacity for an attribute ? ",');
  const okDoc = cm.Text.of(ok.split('\n'));
  assert.equal(
    diagnosticHint(okDoc, okDoc.line(3).from + 2, "SyntaxError: Unexpected identifier 'PIP_CODE'"),
    '',
  );

  // Unrelated messages don't produce a missing-comma hint.
  assert.equal(diagnosticHint(doc, pos, 'Could not resolve "foo"'), '');
});

test('gutter CSS reserves enough room for the error dot and git hunk markers', () => {
  const css = readFileSync(new URL('../assets/style.css', import.meta.url), 'utf8');

  // Must have >= 4 classes so it beats CodeMirror's 3-class adoptedStyleSheets baseTheme rule.
  const lineNum = css.match(/((?:\.[\w-]+\s+)*\.cm-lineNumbers\s+\.cm-gutterElement)\s*\{([^}]+)\}/);
  assert.ok(lineNum, 'expected a line-number gutterElement padding rule in style.css');
  const classCount = (lineNum[1].match(/\.[\w-]+/g) || []).length;
  assert.ok(classCount >= 4, `line-number selector needs >=4 classes to beat CodeMirror baseTheme, got ${classCount}: ${lineNum[1]}`);
  const pad = lineNum[2].match(/padding:\s*0\s+(\d+)px\s+0\s+(\d+)px/);
  assert.ok(pad, `expected 4-value padding on lineNumbers gutterElement, got: ${lineNum[2]}`);
  const padLeft = Number(pad[2]);

  const dot = css.match(/\.cm-lens-gutter-err::before,\s*\.cm-lineNumbers\s+\.cm-gutterElement\.cm-lens-gutter-warn::before\s*\{([^}]+)\}/);
  assert.ok(dot, 'expected diagnostic gutter dot rule in style.css');
  const dotLeft = Number(dot[1].match(/left:\s*(\d+)px/)[1]);
  const dotWidth = Number(dot[1].match(/width:\s*(\d+)px/)[1]);
  assert.ok(padLeft >= dotLeft + dotWidth + 4, `padding-left (${padLeft}px) must clear dot (${dotLeft}+${dotWidth}px) with breathing room`);

  const hunkGutter = css.match(/\.cm-hunk-gutter\s*\{[^}]*width:\s*(\d+)px/);
  const hunkDel = css.match(/\.cm-hunk-delete,\s*\.cm-hunk-topdelete\s*\{([^}]+)\}/);
  assert.ok(hunkGutter && hunkDel, 'expected git hunk gutter rules in style.css');
  const gutterW = Number(hunkGutter[1]);
  const delLeft = Number((hunkDel[1].match(/left:\s*(\d+)px/) || [0, 1])[1]);
  const delW = Number(hunkDel[1].match(/border-left:\s*(\d+)px/)[1]);
  assert.ok(gutterW >= delLeft + delW, `hunk gutter width (${gutterW}px) must fit delete triangle (${delLeft}+${delW}px) without clipping`);
});

test('inline EOL widgets space via wrapper padding-left instead of margin-left', () => {
  const css = readFileSync(new URL('../assets/style.css', import.meta.url), 'utf8');

  for (const [wrapCls, innerCls] of [['.cm-lens-wrap', '.cm-lens'], ['.cm-blame-wrap', '.cm-blame']]) {
    const wrap = css.match(new RegExp(`\\${wrapCls}\\s*\\{([^}]+)\\}`));
    const inner = css.match(new RegExp(`\\${innerCls}\\s*\\{([^}]+)\\}`));
    assert.ok(wrap, `expected ${wrapCls} rule in style.css`);
    assert.ok(inner, `expected ${innerCls} rule in style.css`);
    assert.match(wrap[1], /padding-left:/, `${wrapCls} must space with padding-left so EOL caret stays at the text edge`);
    assert.match(wrap[1], /pointer-events:\s*none/, `${wrapCls} must let gap clicks fall through to the editor`);
    assert.doesNotMatch(inner[1], /margin-left:/, `${innerCls} must not use margin-left (shifts CodeMirror EOL caret right)`);
    assert.match(inner[1], /pointer-events:\s*auto/, `${innerCls} must re-enable pointer events on the widget itself`);
  }
});
