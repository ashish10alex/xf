// alt+t and alt+w (⌥t and ⌥w on a Mac) open and close a scratch tab from
// inside the editor in vim's normal mode, which stops every key that types
// a character on its way back up: main.js has to take them before it.

import { test, before, beforeEach } from 'node:test';
import assert from 'node:assert/strict';

const listeners = [];
let S, SC, scratch;

before(async () => {
  globalThis.addEventListener = (type, f, capture) => { if (type === 'keydown') listeners.push({ f, capture: !!capture }); };
  globalThis.Element ||= class Element {};
  const root = document.createElement('div');
  document.getElementById = () => root;
// The page log is taken, or it would retry and keep the process alive;
  // nothing else is answered.
  globalThis.fetch = (url) => (String(url) === '/api/pagelog'
    ? Promise.resolve({ ok: true, status: 200, json: async () => ({}), text: async () => '{}' })
    : new Promise(() => {}));
  const state = await import('../assets/state.js');
  S = state.S;
  await import('../assets/main.js');
  state.onRedraw(() => {});
  scratch = await import('../assets/scratch.js');
  SC = scratch.SC;
});

beforeEach(async () => {
  scratch.resetTabs();
  S.mode = 'project';
  S.overlay = null;
  S.caps = { scratch: true, warehouse: 'bigquery' };
  Object.assign(SC, { open: true, delAsk: '', recentOpen: '', whOpen: false, editMeta: null, defaults: { project: 'p', location: 'EU' } });
  await scratch.newDraft();
  await scratch.newDraft();
  assert.equal(SC.tabs.length, 2);
});

// press sends a key through the page's capture listeners, then to vim,
// which stops it, and says whether vim got it.
async function press(code, key, mods = {}) {
  let stopped = false;
  const e = {
    code, key, target: null, altKey: true, ctrlKey: false, metaKey: false, shiftKey: false, defaultPrevented: false,
    preventDefault() { this.defaultPrevented = true; },
    stopPropagation() { stopped = true; }, stopImmediatePropagation() { stopped = true; },
    ...mods,
  };
  for (const l of listeners) if (l.capture) l.f(e);
  await new Promise((r) => setTimeout(r, 5));
  return !stopped;
}

test('alt+t opens a tab and alt+w closes it before vim has the key', async () => {
  assert.equal(await press('KeyT', '†'), false);
  assert.equal(SC.tabs.length, 3);
  assert.equal(await press('KeyW', '∑'), false);
  assert.equal(SC.tabs.length, 2);
});

test('other keys, and the same ones where Scratch asks something or is closed, go on', async () => {
  assert.equal(await press('KeyT', 't', { altKey: false }), true);
  assert.equal(await press('KeyT', '†', { shiftKey: true }), true);
  SC.delAsk = 'scratch_a';
  assert.equal(await press('KeyW', '∑'), true);
  SC.delAsk = '';
  S.overlay = 'palette';
  assert.equal(await press('KeyT', '†'), true);
  S.overlay = null;
  SC.open = false;
  assert.equal(await press('KeyT', '†'), true);
  assert.equal(SC.tabs.length, 2);
});
