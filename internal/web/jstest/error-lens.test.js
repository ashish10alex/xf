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
