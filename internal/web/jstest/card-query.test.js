// A table card's ▷ query (s on a keyed card): a new Scratch on a
// SELECT * … LIMIT 100 of the card's table, in the card's location.

import { test } from 'node:test';
import assert from 'node:assert/strict';
import { S, hooks } from '../assets/state.js';
import { queryTable } from '../assets/scratch-complete.js';

test('▷ query makes a table scratch and opens it', async () => {
  let sent = null;
  globalThis.fetch = (url, init) => {
    if (init && init.method === 'POST' && String(url).includes('/api/scratch/create')) {
      sent = JSON.parse(init.body);
      return Promise.resolve(new Response('{"id":"s1"}'));
    }
    return new Promise(() => {});
  };
  let opened = null;
  hooks.openScratch = async (id) => { opened = id; };
  S.caps = { ...S.caps, scratch: true };
  await queryTable({ project: 'p', dataset: 'shop', table: 'daily_orders', detail: { location: 'EU' } });
  assert.deepEqual(sent, { form: 'table', location: 'EU', table: { project: 'p', dataset: 'shop', table: 'daily_orders' } });
  assert.equal(opened, 's1');
});

test('▷ query without BigQuery access says so and makes nothing', async () => {
  let posted = false;
  globalThis.fetch = () => { posted = true; return new Promise(() => {}); };
  S.caps = { ...S.caps, scratch: false };
  await queryTable({ project: 'p', dataset: 'shop', table: 'daily_orders' });
  assert.equal(posted, false);
  assert.match(S.flash, /BigQuery access/);
});
