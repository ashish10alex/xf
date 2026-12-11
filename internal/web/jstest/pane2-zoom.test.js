// ⌘z and ctrl+z zoom the whole preview panel (pane 2), not the section
// with the keys, and put it back: off a Mac ctrl+z, on a Mac either ⌘z or
// ctrl+z.

import { test, beforeEach } from 'node:test';
import assert from 'node:assert/strict';
import { S, hooks, zoomPane2Key } from '../assets/state.js';

const z = (mods = {}) => ({ key: 'z', code: 'KeyZ', ctrlKey: false, metaKey: false, altKey: false, shiftKey: false, target: null, ...mods });

beforeEach(() => {
  hooks.sourceShownNow = () => true;
  Object.assign(S, {
    mode: 'project', overlay: null, checks: null, depGraph: null, inspector: null,
    zoomed: false, rightHidden: false, rightPeek: '', errHidden: false,
    plainFile: '', view: { id: 'a' }, state: { errors: 0 }, boot: { autoHidePane2: true },
    focus: 'sql',
  });
});

test('ctrl+z zooms the whole panel from every section in pane 2', () => {
  for (const pane of ['actions', 'lineage', 'run', 'defer', 'sql']) {
    S.focus = pane;
    S.zoomed = false;
    assert.equal(zoomPane2Key(z({ ctrlKey: true })), true, pane);
    assert.equal(S.zoomed, 'pane2', pane);
    assert.equal(zoomPane2Key(z({ ctrlKey: true })), true, pane);
    assert.equal(S.zoomed, false, pane);
  }
});

test('ctrl+z over a section zoomed with z zooms the whole panel', () => {
  S.zoomed = true;
  assert.equal(zoomPane2Key(z({ ctrlKey: true })), true);
  assert.equal(S.zoomed, 'pane2');
});

test('off a Mac, only plain ctrl+z zooms pane 2', () => {
  for (const mods of [{}, { metaKey: true }, { altKey: true }, { ctrlKey: true, shiftKey: true }, { ctrlKey: true, altKey: true }, { ctrlKey: true, metaKey: true }]) {
    assert.equal(zoomPane2Key(z(mods)), false, JSON.stringify(mods));
    assert.equal(S.zoomed, false, JSON.stringify(mods));
  }
});

test('other panes, hidden pane 2, overlays and other pages ignore zoomPane2Key', () => {
  for (const pane of ['source', 'tree', 'log']) {
    S.focus = pane;
    assert.equal(zoomPane2Key(z({ ctrlKey: true })), false, pane);
  }
  S.focus = 'sql';
  S.rightHidden = true;
  assert.equal(zoomPane2Key(z({ ctrlKey: true })), false, 'hidden pane 2');
  S.rightHidden = false;

  for (const patch of [{ overlay: 'palette' }, { checks: 'impact' }, { depGraph: {} }, { inspector: {} }, { mode: 'picker' }]) {
    Object.assign(S, patch);
    assert.equal(zoomPane2Key(z({ ctrlKey: true })), false, JSON.stringify(patch));
    Object.assign(S, { mode: 'project', overlay: null, checks: null, depGraph: null, inspector: null });
  }
  assert.equal(S.zoomed, false);
});

test('inputs, textareas, editors and terminals keep ctrl+z for themselves', () => {
  const prev = globalThis.Element;
  class FakeElement {
    constructor(sel) { this.sel = sel; }
    closest(q) { return this.sel && q.split(',').some((s) => s.trim() === this.sel) ? this : null; }
  }
  globalThis.Element = FakeElement;
  try {
    for (const sel of ['input', 'textarea', '.xterm', '.cm-editor']) {
      assert.equal(zoomPane2Key(z({ ctrlKey: true, target: new FakeElement(sel) })), false, sel);
    }
    assert.equal(S.zoomed, false);
    assert.equal(zoomPane2Key(z({ ctrlKey: true, target: new FakeElement('div') })), true);
    assert.equal(S.zoomed, 'pane2');
  } finally {
    if (prev === undefined) delete globalThis.Element;
    else globalThis.Element = prev;
  }
});

test('on a Mac, both ⌘z and ctrl+z toggle zoom in pane 2', async () => {
  const prevNav = globalThis.navigator;
  Object.defineProperty(globalThis, 'navigator', { value: { platform: 'MacIntel', userAgent: 'node' }, configurable: true });
  try {
    const mac = await import('../assets/state.js?mac');
    assert.equal(mac.onMac, true);
    mac.hooks.sourceShownNow = () => true;
    Object.assign(mac.S, {
      mode: 'project', overlay: null, checks: null, depGraph: null, inspector: null,
      zoomed: false, rightHidden: false, rightPeek: '', errHidden: false,
      plainFile: '', view: { id: 'a' }, state: { errors: 0 }, boot: { autoHidePane2: true },
      focus: 'sql',
    });
    assert.equal(mac.zoomPane2Key(z({ metaKey: true })), true);
    assert.equal(mac.S.zoomed, 'pane2');
    assert.equal(mac.zoomPane2Key(z({ ctrlKey: true })), true);
    assert.equal(mac.S.zoomed, false);
    assert.equal(mac.zoomPane2Key(z({ metaKey: true, shiftKey: true })), false);
    assert.equal(mac.zoomPane2Key(z({ metaKey: true, ctrlKey: true })), false);
    assert.equal(mac.zoomPane2Key(z({ altKey: true })), false);
  } finally {
    Object.defineProperty(globalThis, 'navigator', { value: prevNav, configurable: true });
  }
});
