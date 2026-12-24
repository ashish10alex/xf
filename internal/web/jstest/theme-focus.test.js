// The theme picker is a layer over the panes, as the palette that opens it
// is: the editor gets the keys back when it closes, whether a theme was
// picked or not, and not before.

import { test, beforeEach } from 'node:test';
import assert from 'node:assert/strict';
import { S, hooks, redraw, openPalette, openScratchPalette, paletteList, pickFromPalette } from '../assets/state.js';
import { T, closeThemePicker, pickTheme } from '../assets/theme.js';
import { SC, setEditor } from '../assets/scratch.js';

const tick = () => new Promise((r) => setTimeout(r, 5));
const draw = async () => { redraw(); await tick(); };
// drawn waits for what a draw leads to, which takes longer on a busy machine.
const drawn = async (done) => {
  redraw();
  for (const end = Date.now() + 5000; !done() && Date.now() < end;) await tick();
};

let returned;
beforeEach(async () => {
  globalThis.fetch = async () => new Response('{}', { headers: { 'Content-Type': 'application/json' } });
  hooks.sourceShownNow = () => true;
  hooks.sourceEditing = () => true;
  hooks.sourceReturn = () => { returned++; };
  S.boot = { name: 'demo' };
  S.caps = { scratch: true, warehouse: 'bigquery' };
  Object.assign(S, { mode: 'project', overlay: null, checks: null, inspector: null, depGraph: null, focus: 'source', view: null, sel: null });
  Object.assign(SC, { open: false, confirm: null, delAsk: '', recentOpen: '' });
  T.themes = [{ id: 'xf-light', name: 'xf light', kind: 'light' }, { id: 'xf-dark', name: 'xf dark', kind: 'dark' }];
  T.pick = null;
  await draw();
  returned = 0;
});

async function pickThemeCommand() {
  await draw();
  pickFromPalette(paletteList().findIndex((c) => c.title === 'View: colour theme'));
  await draw();
  assert.ok(T.pick, 'the theme picker is open');
}

for (const [how, close] of [['enter', () => pickTheme(1)], ['esc', closeThemePicker]]) {
  test('the source editor gets the keys back on ' + how, async () => {
    openPalette('>');
    await pickThemeCommand();
    assert.equal(returned, 0, 'the picker keeps the keys while it is open');
    close();
    await drawn(() => returned);
    assert.equal(returned, 1);
  });

  test('the Scratch editor gets the keys back on ' + how, async () => {
    let focused = 0;
    setEditor({ focus: () => { focused++; } });
    Object.assign(SC, { open: true, focus: 'editor', cur: { id: 'scratch_1', project: 'p', location: 'EU', sql: 'SELECT 1' } });
    await draw();
    openScratchPalette();
    await pickThemeCommand();
    assert.equal(focused, 0, 'the picker keeps the keys while it is open');
    close();
    await drawn(() => focused);
    assert.equal(focused, 1);
    assert.equal(returned, 0, 'the project\'s editor is under Scratch');
    setEditor(null);
  });
}
