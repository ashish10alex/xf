// The projects page lists the xf webs that go on with no window (ADR
// 0052): ctrl+o gives them the keys, enter opens one, del then y stops it.

import { test, beforeEach } from 'node:test';
import assert from 'node:assert/strict';
import { S } from '../assets/state.js';
import { pickerKey, readLeftovers } from '../assets/picker.js';
import { exitKey } from '../assets/exit.js';

const shop = { id: 'a1', url: 'http://127.0.0.1:5001/?project=shop&term=1', closed: '3d ago', work: [{ project: 'shop', path: '~/shop', what: 'claude', output: '2d ago' }] };
const ads = { id: 'b2', url: 'http://127.0.0.1:5002/?project=ads', closed: '5d ago', work: [{ project: 'ads', path: '~/ads', what: 'a run' }] };

let left = [], asked = [], opened = [], refuse = '';
globalThis.fetch = async (path, opts = {}) => {
  asked.push({ path, body: opts.body ? JSON.parse(opts.body) : null });
  if (path === '/api/leftovers') return new Response(JSON.stringify(left));
  if (path === '/api/leftovers/stop') {
    if (refuse) return new Response(JSON.stringify({ error: refuse }), { status: 422 });
    left = left.filter((l) => l.id !== JSON.parse(opts.body).id);
  }
  return new Response('{}');
};
globalThis.open = () => { const t = { location: {}, closed: false, close() { this.closed = true; } }; opened.push(t); return t; };
const settle = () => new Promise((r) => setTimeout(r, 10));

beforeEach(async () => {
  left = [shop, ads]; opened = []; refuse = '';
  Object.assign(S, { mode: 'picker', key: '', overlay: null, find: null, scratchPick: null, pickerConfirm: null, paths: null, pickerQuery: '', flash: '',
    picker: [{ root: '/h/x', name: 'x', key: 'x' }], pickerCursor: 0, leftovers: [], leftPick: null });
  await readLeftovers();
  asked = [];
});

test('ctrl+o gives them the keys, and esc or ctrl+q gives them back', () => {
  assert.equal(S.leftPick, null, 'the projects have the keys first');
  assert.ok(pickerKey('ctrl+o'));
  pickerKey('down'); pickerKey('down');
  assert.equal(S.leftPick, 1);
  assert.equal(S.pickerCursor, 0, 'the projects stay put');
  pickerKey('esc');
  assert.equal(S.leftPick, null);
  pickerKey('ctrl+o');
  assert.ok(exitKey());
  assert.equal(S.leftPick, null);
  S.leftovers = [];
  assert.equal(pickerKey('ctrl+o'), false, 'nothing to go to');
});

test('del asks, y stops it, and any other key keeps it', async () => {
  pickerKey('ctrl+o');
  pickerKey('Delete');
  assert.equal(S.pickerConfirm.left.id, 'a1');
  pickerKey('n');
  assert.deepEqual(asked, []);
  pickerKey('Delete');
  pickerKey('y');
  await settle();
  assert.deepEqual(asked[0], { path: '/api/leftovers/stop', body: { id: 'a1' } });
  assert.deepEqual(S.leftovers.map((l) => l.id), ['b2']);
  assert.match(S.flash, /stopped claude in shop/);
});

test('one that could not be stopped says why, and stays', async () => {
  refuse = 'a window has opened it again';
  pickerKey('ctrl+o'); pickerKey('Delete'); pickerKey('y');
  await settle();
  assert.equal(S.flash, 'not stopped: a window has opened it again');
  assert.equal(S.leftovers.length, 2);
});

test('over a project enter opens it in a new tab; one that has ended says so', async () => {
  Object.assign(S, { mode: 'project', key: 'x', overlay: 'projects' });
  pickerKey('ctrl+o');
  pickerKey('enter');
  await settle();
  assert.equal(opened[0].location.href, shop.url);
  assert.equal(S.overlay, null);

  S.overlay = 'projects';
  left = [ads];
  S.leftovers = [shop, ads]; S.leftPick = 0;
  pickerKey('enter');
  await settle();
  assert.ok(opened[1].closed);
  assert.match(S.flash, /claude in shop has ended/);
});
