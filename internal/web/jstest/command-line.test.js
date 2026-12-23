import { test } from 'node:test';
import assert from 'node:assert/strict';
import { commandParts } from '../assets/view.js';

const toned = (line) => commandParts(line).filter(([tone]) => tone);

test('a dataform run: the action name stands out, its dataset and the job prefix step back', () => {
  assert.deepEqual(toned('$ dataform run --actions p-dev.mart.orders p-dev.mart.items --full-refresh --job-prefix xf-1'), [
    ['cl-prog', 'dataform'], ['cl-prog', 'run'], ['cl-flag', '--actions'], ['cl-name', 'orders'], ['cl-name', 'items'],
    ['warn', '--full-refresh'], ['cl-flag', '--job-prefix'],
  ]);
});

test('a dbt run: a versioned model keeps its whole name', () => {
  assert.deepEqual(toned('$ dbt build --select +orders.v2+ --target dev'), [
    ['cl-prog', 'dbt'], ['cl-prog', 'build'], ['cl-flag', '--select'], ['cl-name', '+orders.v2+'], ['cl-flag', '--target'], ['cl-val', 'dev'],
  ]);
});

test('the parts joined are the line', () => {
  for (const line of [
    '', '$ dataform run --tags daily --table-prefix=mine', 'Dataform API run --actions p.s.t --include-deps',
    "$ '/my tools/dataform' run --actions 'p.s.a b' 'it'\\''s'", '$ "C:\\my tools\\dbt.exe" build --state C:\\x\\', "$ dbt build it's  --x=",
  ]) assert.equal(commandParts(line).map(([, t]) => t).join(''), line);
});
