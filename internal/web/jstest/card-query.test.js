// A table card's ▷ query (q or s on a keyed card): a new Scratch on a
// SELECT * … LIMIT 100 of the card's table, in the card's location.

import { test } from 'node:test';
import assert from 'node:assert/strict';
import { S, hooks } from '../assets/state.js';
import { queryTable, keyedCard } from '../assets/scratch-complete.js';

globalThis.HTMLInputElement ||= class HTMLInputElement {};

function fakeCard(selectors = {}) {
  const handlers = {};
  const classes = new Set(['sc-card']);
  const dom = {
    isConnected: false,
    clientHeight: 200,
    scrollHeight: 400,
    classList: {
      add: (c) => classes.add(c),
      contains: (c) => classes.has(c),
    },
    addEventListener: (type, fn) => { (handlers[type] ||= []).push(fn); },
    querySelector: (sel) => selectors[sel] || null,
    scrollBy() {},
    scrollTo() {},
    focus() {},
    contains: () => false,
  };
  let closed = 0, focused = 0;
  keyedCard(dom, { focus() { focused++; } }, () => { closed++; });
  const press = (key, mods = {}) => {
    let prevented = false, stopped = false;
    const e = {
      key, target: dom, metaKey: false, altKey: false, ctrlKey: false, ...mods,
      preventDefault() { prevented = true; },
      stopPropagation() { stopped = true; },
    };
    for (const fn of handlers.keydown || []) fn(e);
    return { prevented, stopped };
  };
  return { press, state: () => ({ closed, focused }) };
}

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

test('q on a table card closes the card and triggers ▷ query', () => {
  let clicked = 0;
  const card = fakeCard({ '.sc-card-query': { click() { clicked++; } } });
  const res = card.press('q');
  assert.equal(res.prevented, true);
  assert.equal(res.stopped, true);
  assert.equal(clicked, 1);
  assert.deepEqual(card.state(), { closed: 1, focused: 1 });
});

test('s remains an alias for ▷ query on a table card', () => {
  let clicked = 0;
  const card = fakeCard({ '.sc-card-query': { click() { clicked++; } } });
  card.press('s');
  assert.equal(clicked, 1);
  assert.deepEqual(card.state(), { closed: 1, focused: 1 });
});

test('q on a card without ▷ query still closes it', () => {
  const card = fakeCard();
  card.press('q');
  assert.deepEqual(card.state(), { closed: 1, focused: 1 });
});

test('Escape and K close a table card without querying', () => {
  let clicked = 0;
  const card = fakeCard({ '.sc-card-query': { click() { clicked++; } } });
  card.press('Escape');
  card.press('K');
  assert.equal(clicked, 0);
  assert.deepEqual(card.state(), { closed: 2, focused: 2 });
});
