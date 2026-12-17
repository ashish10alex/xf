// The hover card's filter lists the columns named like the query before
// those only described by it, a record's fields staying under it.

import { test } from 'node:test';
import assert from 'node:assert/strict';
import { filterCardRows } from '../assets/scratch-complete.js';

const row = (name, desc = '', parent = null) => ({ name, desc, parent });
const names = (rows, q) => filterCardRows(rows, q).map((r) => r.name);

test('names matching come before descriptions matching, each in schema order', () => {
  const rows = [
    row('plan', 'target corresponding to table_type'), row('report_date'),
    row('loss_qty', 'cars away from plan for a table_type'), row('table_type', 'one of build, abs, wip'), row('old_table_type'),
  ];
  assert.deepEqual(names(rows, ' TABLE_TYPE '), ['table_type', 'old_table_type', 'plan', 'loss_qty']);
  assert.deepEqual(names(rows, ''), rows.map((r) => r.name));
  assert.deepEqual(names(rows, 'nope'), []);
});

test('a record goes by the best match in it, its path kept', () => {
  const note = row('note', 'the city');
  const address = row('address');
  const geo = row('geo', '', address);
  const rows = [note, address, row('street', '', address), geo, row('lat', '', geo), row('city', '', geo)];
  assert.deepEqual(names(rows, 'city'), ['address', 'geo', 'city', 'note']);
});

test('a record that matches shows whole, its matching fields first', () => {
  const address = row('address');
  const rows = [address, row('street', '', address), row('address_id', '', address), row('other')];
  assert.deepEqual(names(rows, 'address'), ['address', 'address_id', 'street']);
});
