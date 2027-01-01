import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { splitOptions, joinOptions, optionArgs, sameAsDev, boxHint } from '../assets/prod-options.js';

test('the project and dataset flags go to their boxes, in either form', () => {
  assert.deepEqual(splitOptions('--default-database=acme-prod'), { project: 'acme-prod', dataset: '', more: '' });
  assert.deepEqual(splitOptions('--default-database prod-01 --vars=a=1'), { project: 'prod-01', dataset: '', more: '--vars=a=1' });
  assert.deepEqual(splitOptions(' --default-schema "analytics" --default-database=p '), { project: 'p', dataset: 'analytics', more: '' });
});

test('other flags stay in more flags as written', () => {
  assert.deepEqual(splitOptions(`--vars='a=1, b=2' --assertion-schema=qa`), { project: '', dataset: '', more: `--vars='a=1, b=2' --assertion-schema=qa` });
});

test('a flag with no value stays in more flags', () => {
  assert.deepEqual(splitOptions('--default-database --vars=a=1'), { project: '', dataset: '', more: '--default-database --vars=a=1' });
});

test('a quote not closed goes whole into more flags', () => {
  assert.deepEqual(splitOptions('--default-database=p --vars="a=1'), { project: '', dataset: '', more: '--default-database=p --vars="a=1' });
});

test('saving writes the = form, boxes first', () => {
  assert.equal(joinOptions({ project: ' prod-01 ', dataset: '', more: '--vars=a=1' }), '--default-database=prod-01 --vars=a=1');
  assert.equal(joinOptions({ project: '', dataset: '', more: '' }), '');
  assert.equal(joinOptions(splitOptions('--default-database prod-01 --vars=a=1')), '--default-database=prod-01 --vars=a=1');
});

const names = {
  workflow: { project: 'p-dev', dataset: 'ds', prefix: '', schemaSuffix: '', databaseSuffix: '' },
  dev: { project: 'p-dev', dataset: 'ds', prefix: '', schemaSuffix: '', databaseSuffix: '' },
};

test('prod names dev tables when nothing differs', () => {
  assert.equal(sameAsDev({ project: '', dataset: '', more: '' }, names), true);
  assert.equal(sameAsDev({ project: 'p-dev', dataset: '', more: '' }, names), true);
  assert.equal(sameAsDev({ project: 'p-prod', dataset: '', more: '' }, names), false);
  assert.equal(sameAsDev({ project: '', dataset: 'other', more: '' }, names), false);
});

test('a dev suffix, or a name flag in more flags, is not the same', () => {
  assert.equal(sameAsDev({ project: '', dataset: '', more: '' }, { ...names, dev: { ...names.dev, schemaSuffix: 'ashish' } }), false);
  assert.equal(sameAsDev({ project: '', dataset: '', more: '--schema-suffix=x' }, names), false);
  assert.equal(sameAsDev({ project: '', dataset: '', more: '' }, { workflow: names.workflow }), false);
});

test('an empty box says what it gives', () => {
  assert.equal(boxHint('project', names), 'same as dev: p-dev');
  assert.equal(boxHint('dataset', { ...names, dev: { ...names.dev, dataset: 'mine' } }), 'workflow_settings.yaml: ds');
  assert.equal(boxHint('project', null), 'e.g. acme-prod');
});

// The same cases as Go's TestOptionsAsThePageHasThem.
const cases = JSON.parse(readFileSync(new URL('./options-cases.json', import.meta.url), 'utf8'));

test('a value with quotes, spaces or backslashes reads back as one argument, as Go writes it', () => {
  for (const c of cases.values) {
    const s = joinOptions({ project: '', dataset: c.value, more: '' });
    assert.equal(s, '--default-schema=' + c.written);
    assert.deepEqual(optionArgs(s), ['--default-schema=' + c.value]);
    assert.deepEqual(splitOptions(s), { project: '', dataset: c.value, more: '' });
  }
});

test('options split as Go splits them', () => {
  for (const c of cases.splits) assert.deepEqual(optionArgs(c.options), c.args, c.options);
});
