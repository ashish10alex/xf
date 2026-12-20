// The actions pane's title names its file only where the source pane
// doesn't name the same one.

import { test, beforeEach } from 'node:test';
import assert from 'node:assert/strict';
import { S } from '../assets/state.js';
import { SRC } from '../assets/source.js';
import { actionsTitle } from '../assets/view.js';

const orders = 'definitions/orders.sqlx';

beforeEach(() => {
  Object.assign(S, { view: { id: 'orders', file: orders }, sel: 'orders', plainFile: '', lastPane: null, zoomed: false });
  Object.assign(SRC, { shown: true, file: orders });
});

test('beside the same file in the source pane, the title leaves the file out', () => {
  assert.equal(actionsTitle(), 'actions');
});

test('beside a file with no action, the title names the file the list is from', () => {
  Object.assign(S, { view: null, sel: null, plainFile: 'includes/docs.js', lastPane: { pane: [], file: orders } });
  SRC.file = 'includes/docs.js';
  assert.equal(actionsTitle(), 'actions · ' + orders);
});

test('with the source pane hidden or zoomed away, the title names the file', () => {
  for (const zoomed of ['pane2', true]) {
    S.zoomed = zoomed;
    assert.equal(actionsTitle(), 'actions · ' + orders, String(zoomed));
  }
  S.zoomed = false;
  Object.assign(SRC, { shown: false, file: '' });
  assert.equal(actionsTitle(), 'actions · ' + orders);
});

test('the old file does not flash by while a picked action loads', () => {
  S.sel = 'customers';
  SRC.file = 'definitions/customers.sqlx';
  assert.equal(actionsTitle(), 'actions');
});

test('no file, or a file of declarations, is named as before', () => {
  S.view = { id: 'orders', file: '' };
  assert.equal(actionsTitle(), 'actions');
  S.view = { id: 'orders', file: orders, externals: [] };
  assert.equal(actionsTitle(), 'declarations');
});
