import { test, beforeEach, afterEach } from 'node:test';
import assert from 'node:assert/strict';
import { vimOn, unsavedIn, staleIn, deletedIn, savesWith, discardsWith, undoesWith } from '../assets/vim-mode.js';
import { setVimMode, setVimKeys, vimKey, vimMode } from '../assets/editor.js';
import { S, toggleVimMode, paletteCommands } from '../assets/state.js';
import { SC, scratchCommands } from '../assets/scratch.js';
import '../assets/settings.js';

let posted = [];
let failNext = false;
const origFetch = globalThis.fetch;

beforeEach(() => {
  posted = [];
  failNext = false;
  globalThis.fetch = async (url, opts) => {
    if (opts && opts.method === 'POST') posted.push({ url, body: JSON.parse(opts.body) });
    if (failNext) return new Response('disk full', { status: 500 });
    return new Response('{}', { headers: { 'Content-Type': 'application/json' } });
  };
  S.boot = { root: '/p', name: 'p', backend: 'dataform', defaultBranch: 'main', vimMode: false, vimKeys: {} };
  S.caps = { scratch: true, warehouse: 'bigquery' };
  S.open = [];
  S.flash = '';
  SC.flash = '';
});

afterEach(() => {
  setVimMode(false);
  globalThis.fetch = origFetch;
});

test('vimMode is off until the setting says on', () => {
  assert.equal(vimOn(), false);
  assert.equal(vimMode(), false);
  setVimMode(true);
  assert.equal(vimOn(), true, 'setVimMode tells vim-mode.js, which the messages read');
  assert.equal(vimMode(), true);
});

test('with vim, the messages name the ex commands, as they always have', () => {
  setVimMode(true);
  assert.equal(unsavedIn('a.sqlx'), 'unsaved changes in a.sqlx: :w saves, :e! discards');
  assert.equal(staleIn('a.sqlx'), 'a.sqlx changed on disk: :w to choose what to keep, :e! discards');
  assert.equal(deletedIn('a.sqlx'), 'a.sqlx was deleted from disk: :w to recreate or close');
  assert.deepEqual([savesWith(), discardsWith(), undoesWith()], [':w', ':e!', 'u']);
});

test('without vim, they name the keys and the palette command that work', () => {
  // setup.js: not a Mac.
  assert.equal(unsavedIn('a.sqlx'), 'unsaved changes in a.sqlx: ctrl+s saves, ctrl+shift+p "discard unsaved changes" discards');
  assert.equal(staleIn('a.sqlx'), 'a.sqlx changed on disk: ctrl+s to choose what to keep, ctrl+shift+p "discard unsaved changes" discards');
  assert.equal(deletedIn('a.sqlx'), 'a.sqlx was deleted from disk: ctrl+s to recreate or close');
  assert.equal(undoesWith(), 'ctrl+z');
});

test('the menus and the help show vim keys only with vim on', () => {
  setVimKeys({ vimNextHunk: ']c' });
  assert.equal(vimKey('vimNextHunk'), '', 'no key that does nothing');
  setVimMode(true);
  assert.equal(vimKey('vimNextHunk'), ']c');
  assert.equal(vimKey('vimHover'), 'K');
  setVimKeys({});
});

test('toggleVimMode flips vim mode live and saves to user settings', async () => {
  await toggleVimMode();
  assert.equal(vimOn(), true);
  assert.equal(vimMode(), true);
  assert.equal(S.boot.vimMode, true);
  assert.equal(S.flash, 'vim mode on');
  assert.equal(posted.length, 1);
  assert.equal(posted[0].url, '/api/settings');
  assert.deepEqual(posted[0].body, { level: 'user', key: 'vimMode', value: 'true' });

  await toggleVimMode();
  assert.equal(vimOn(), false);
  assert.equal(vimMode(), false);
  assert.equal(S.boot.vimMode, false);
  assert.equal(S.flash, 'vim mode off');
  assert.deepEqual(posted[1].body, { level: 'user', key: 'vimMode', value: 'false' });

  failNext = true;
  await toggleVimMode();
  assert.equal(vimOn(), true);
  assert.match(S.flash, /^vim mode on \(this tab only:/);
});

test('project and scratch palettes list View: toggle vim mode with its state', async () => {
  const projCmd = () => paletteCommands().find((c) => c.title === 'View: toggle vim mode');
  const scratchCmd = () => scratchCommands().find((c) => c.title === 'View: toggle vim mode');

  assert.equal(projCmd()?.state, 'off');
  assert.equal(scratchCmd()?.state, 'off');

  await projCmd().run();
  assert.equal(vimOn(), true);
  assert.equal(S.flash, 'vim mode on');
  assert.equal(projCmd()?.state, 'on');
  assert.equal(scratchCmd()?.state, 'on');

  await scratchCmd().run();
  assert.equal(vimOn(), false);
  assert.equal(SC.flash, 'vim mode off');
  assert.equal(projCmd()?.state, 'off');
  assert.equal(scratchCmd()?.state, 'off');
});
