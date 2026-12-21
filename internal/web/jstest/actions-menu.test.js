// The Actions pane's right-click menu: it selects the action, does what the
// pane's keys do, copies the detail clicked or the text selected, and dims
// what the action can't do.

import { test, beforeEach, afterEach } from 'node:test';
import assert from 'node:assert/strict';
import { S, hooks } from '../assets/state.js';
import { actionMenu, notePress, openActionMenu } from '../assets/actions-menu.js';
import { menuItems, menuOpen, pickMenuItem, closeMenu } from '../assets/ctx-menu.js';

const orders = { id: 'p.d.orders', name: 'orders', kind: 'table', short: 'tbl', file: 'definitions/orders.sqlx', consoleUrl: 'https://console.example/orders', details: [] };
const check = { id: 'p.d.check', name: 'check', kind: 'assertion', short: 'asrt', file: 'definitions/orders.sqlx', details: [] };
const xy = { x: 10, y: 10 };

const viewOf = (a, plain = ['select 1', 'from t']) => ({ ...a, anchor: orders.id, pane: [orders, check], lineage: { up: [], down: [] }, sql: { plain, lines: [] }, run: { actions: [] } });

let copied, asked, prev;

beforeEach(() => {
  copied = []; asked = 0;
  prev = { fetch: globalThis.fetch, getSelection: globalThis.getSelection, site: hooks.remoteSite, remote: hooks.openFileInRemote, askNew: hooks.askNew };
  Object.defineProperty(globalThis, 'navigator', {
    value: { platform: 'Linux x86_64', userAgent: 'node', clipboard: { writeText: async (t) => { copied.push(t); } } },
    configurable: true,
  });
  globalThis.isSecureContext = true;
  globalThis.fetch = () => new Promise(() => {}); // a picked action's view never comes
  hooks.remoteSite = () => '';
  hooks.openFileInRemote = undefined;
  hooks.askNew = () => { asked++; };
  S.boot = { root: '/r/shop', sep: '/' };
  S.caps = { warehouse: 'bigquery', scratch: true, open: true };
  Object.assign(S, { sel: orders.id, anchor: orders.id, view: viewOf(orders), focus: 'sql', flash: '', plainFile: '' });
});

afterEach(() => {
  closeMenu();
  globalThis.fetch = prev.fetch;
  globalThis.getSelection = prev.getSelection;
  hooks.remoteSite = prev.site;
  hooks.openFileInRemote = prev.remote;
  hooks.askNew = prev.askNew;
});

const labels = () => menuItems().map((x) => x.label);
const off = (label) => menuItems().find((x) => x.label === label).off;
const pick = (label) => { const i = labels().indexOf(label); assert.ok(i >= 0, label + ' in ' + labels()); pickMenuItem(i); };
const tick = () => new Promise((r) => setTimeout(r, 0));

test('an action lists what opens it and what copies it', () => {
  actionMenu(orders, xy);
  assert.deepEqual(labels(), ['Open in BigQuery', 'Open in Editor', 'Dependency Graph', 'New Scratch Query…',
    'Copy Full Name', 'Copy Model Name', 'Copy Compiled SQL', 'Copy Relative Path', 'Copy Absolute Path']);
  assert.deepEqual(menuItems().filter((x) => x.off), []);
});

test('the copies are of the action clicked', async () => {
  for (const l of ['Copy Full Name', 'Copy Model Name', 'Copy Compiled SQL', 'Copy Relative Path', 'Copy Absolute Path']) {
    actionMenu(orders, xy);
    pick(l);
  }
  await tick();
  assert.deepEqual(copied, ['`p.d.orders`', 'orders', 'select 1\nfrom t', 'definitions/orders.sqlx', '/r/shop/definitions/orders.sqlx']);
});

test('a detail line copies its value', async () => {
  actionMenu(orders, xy, { detail: { label: 'dry run', value: '≤ 2.13 GiB $0.013' } });
  pick('Copy Dry Run');
  await tick();
  assert.deepEqual(copied, ['≤ 2.13 GiB $0.013']);
  actionMenu(orders, xy, { detail: { label: 'incremental', dry: true, value: '✗ Table not found' } });
  pick('Copy Dry Run');
  await tick();
  assert.equal(copied[1], 'Table not found');
});

test('another action is selected, and never gets the one before\'s SQL or scratch', async () => {
  actionMenu(check, xy);
  assert.equal(S.sel, check.id);
  assert.equal(S.focus, 'actions');
  assert.equal(off('Open in BigQuery'), 'no table for assertion');
  pick('Copy Compiled SQL');
  actionMenu(check, xy);
  pick('New Scratch Query…');
  await tick();
  assert.deepEqual(copied, []);
  assert.equal(asked, 0);
  S.view = viewOf(check);
  actionMenu(check, xy);
  pick('New Scratch Query…');
  assert.equal(asked, 1);
});

test('no SQL, no file and a remote', () => {
  const opened = [];
  hooks.remoteSite = () => 'GitHub';
  hooks.openFileInRemote = (f) => opened.push(f);
  S.view = viewOf(orders, []);
  actionMenu(orders, xy);
  assert.equal(off('Copy Compiled SQL'), 'no SQL');
  pick('Open on GitHub');
  assert.deepEqual(opened, [orders.file]);
  actionMenu({ ...orders, file: '' }, xy);
  assert.equal(off('Copy Relative Path'), 'no file in this project');
  assert.ok(!labels().includes('Open on GitHub') && !labels().includes('Open in Editor'));
});

test('a declaration has its own items first, and no SQL or model scratch', () => {
  actionMenu({ ...orders, kind: 'declaration', external: true }, xy, { first: [{ label: 'Go to Line', run() {} }] });
  assert.equal(labels()[0], 'Go to Line');
  assert.ok(!labels().includes('Copy Compiled SQL') && !labels().includes('New Scratch Query…'));
});

test('a selection stays to copy; a word the right-click itself selected goes; shift leaves the browser\'s menu', async () => {
  let text = 'report_date', cleared = 0;
  globalThis.getSelection = () => ({ toString: () => text, anchorNode: {}, removeAllRanges() { cleared++; } });
  const event = (o = {}) => ({ clientX: 1, clientY: 1, preventDefault() {}, stopPropagation() {}, currentTarget: { contains: () => true }, ...o });
  notePress();
  openActionMenu(event(), orders);
  pick('Copy Selection');
  await tick();
  assert.deepEqual(copied, ['report_date']);
  assert.equal(cleared, 0);

  text = '';
  notePress();
  text = 'orders';
  openActionMenu(event(), orders);
  assert.ok(!labels().includes('Copy Selection'));
  assert.equal(cleared, 1);

  closeMenu();
  openActionMenu(event({ shiftKey: true }), orders);
  assert.equal(menuOpen(), false);
});
