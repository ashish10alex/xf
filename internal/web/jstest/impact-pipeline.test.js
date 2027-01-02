import { test } from 'node:test';
import assert from 'node:assert/strict';
import { defaultPipeStep, nextPipeState } from '../assets/check-reports.js';

test('defaultPipeStep prefers readers when active, else schema, else first', () => {
  const active = [
    { ID: 'diff', Tone: '' },
    { ID: 'schema', Tone: '' },
    { ID: 'readers', Tone: '' },
    { ID: 'verdict', Tone: 'warn' },
  ];
  assert.equal(defaultPipeStep(active), 'readers');

  const skipped = [
    { ID: 'diff', Tone: '' },
    { ID: 'schema', Tone: '' },
    { ID: 'readers', Tone: 'muted' },
    { ID: 'verdict', Tone: 'ok' },
  ];
  assert.equal(defaultPipeStep(skipped), 'schema');

  assert.equal(defaultPipeStep([{ ID: 'diff' }]), 'diff');
  assert.equal(defaultPipeStep([]), '');
});

test('nextPipeState toggles active step closed and switches or reopens on other steps', () => {
  assert.deepEqual(
    nextPipeState({ open: true, activeId: 'readers' }, 'readers'),
    { open: false, activeId: 'readers' },
  );
  assert.deepEqual(
    nextPipeState({ open: true, activeId: 'readers' }, 'schema'),
    { open: true, activeId: 'schema' },
  );
  assert.deepEqual(
    nextPipeState({ open: false, activeId: 'readers' }, 'readers'),
    { open: true, activeId: 'readers' },
  );
});
