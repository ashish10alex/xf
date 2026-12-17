// The footer shows what the keys do on the hover card that is up, not the
// pane's keys, which do nothing while a card has them.

import { test, afterEach } from 'node:test';
import assert from 'node:assert/strict';
import { cardTip, cardHints, pressCard } from '../assets/scratch-complete.js';

const TABLE = { '.sc-card-query': {}, '.sc-card-find': {}, '.sc-card-open': { textContent: '↗\u00a0bigquery' }, '.sc-card-copyname': {} };

function card(parts = {}, { keyed = false, tall = false } = {}) {
  const classes = new Set(keyed ? ['sc-card', 'sc-card-keyed'] : ['sc-card']);
  const sent = [];
  return {
    sent, classes,
    isConnected: true,
    clientHeight: 200,
    scrollHeight: tall ? 400 : 200,
    classList: { contains: (c) => classes.has(c) },
    addEventListener() {},
    querySelector: (sel) => parts[sel] || null,
    contains: () => false,
    dispatchEvent(e) { sent.push(e.key); },
  };
}

const up = [];
const show = (dom) => { const t = cardTip(dom); t.mount(); up.push(t); return t; };
afterEach(() => { for (const t of up.splice(0)) t.destroy(); document.activeElement = null; });

test('no card, no hints', () => assert.equal(cardHints(), null));

test("K's table card shows its own keys", () => {
  const t = show(card(TABLE, { keyed: true }));
  assert.deepEqual(cardHints(), [['q', 'query'], ['f', 'filter columns'], ['u', 'bigquery'], ['y', 'copy name'], ['esc', 'close']]);
  t.destroy();
  assert.equal(cardHints(), null);
});

test('only what the card has is named', () => {
  show(card({ '.sc-card-copyname': {} }, { keyed: true, tall: true }));
  assert.deepEqual(cardHints(), [['y', 'copy name'], ['j/k', 'scroll'], ['esc', 'close']]);
});

test("the mouse's card says a click gives it the keys", () => {
  show(card(TABLE));
  assert.deepEqual(cardHints()[0], ['click', 'the card, then']);
  assert.deepEqual(cardHints()[1], ['q', 'query']);
});

test("the mouse's card with nothing to press leaves the pane's keys", () => {
  show(card());
  assert.equal(cardHints(), null);
});

test('in the filter, the keys are the filter\'s', () => {
  show(card(TABLE, { keyed: true }));
  document.activeElement = TABLE['.sc-card-find'];
  assert.deepEqual(cardHints(), [['esc/enter', 'back to the card, filter kept']]);
});

test("a click making the mouse's card K's keeps the hints, whichever tooltip goes first", () => {
  const dom = card(TABLE);
  const mouse = show(dom);
  dom.classes.add('sc-card-keyed');
  show(dom);
  mouse.destroy();
  assert.deepEqual(cardHints()[0], ['q', 'query']);
});

test("K's card wins over one the mouse shows beside it", () => {
  show(card({ '.sc-card-copyname': {} }, { keyed: true }));
  show(card(TABLE));
  assert.deepEqual(cardHints(), [['y', 'copy name'], ['esc', 'close']]);
});

test('a tap on a hint presses the key on the card', () => {
  globalThis.KeyboardEvent ||= class { constructor(type, o) { Object.assign(this, o, { type }); } };
  const dom = card(TABLE, { keyed: true });
  show(dom);
  pressCard('q');
  pressCard('esc');
  assert.deepEqual(dom.sent, ['q', 'Escape']);
});
