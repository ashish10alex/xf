// While a check runs, the Checks page lists its steps, as the terminal does.

import { test } from 'node:test';
import assert from 'node:assert/strict';
import { S } from '../assets/state.js';
import { onProgress } from '../assets/checks.js';
import { stepTook } from '../assets/view.js';

test('only the check an event is about takes its steps', () => {
  S.impact = { loading: true, token: '1', steps: [], ahead: [] };
  S.cost = { loading: true, token: '2', steps: [], ahead: [] };
  onProgress({ token: '2', steps: [{ label: 'Dry run', done: 1, total: 2, ms: 5 }], ahead: ['Then'], partial: { basePending: true } });
  assert.equal(S.impact.steps.length, 0);
  assert.equal(S.cost.steps[0].label, 'Dry run');
  assert.deepEqual(S.cost.ahead, ['Then']);
  assert.ok(S.cost.report.basePending);
  S.impact = S.cost = null;
});

test('how long a step took is worded as in the terminal', () => {
  assert.equal(stepTook(3240, true), '3.2s');
  assert.equal(stepTook(3940), '3s');
  assert.equal(stepTook(64000, true), '1m 04s');
});
