// The terminal tab's shells, each a tab of the log pane: ⌥⌘→/← goes
// through them in order, and ctrl+shift+` (a new one) and alt+w (close it)
// stay xf's from inside the terminal.

import { test } from 'node:test';
import assert from 'node:assert/strict';
import { S, checksCommands, isNewTermKey, isTermCloseKey, openPalette, paletteCommands, paletteList, pickFromPalette, termCloseLabel, termReserved } from '../assets/state.js';
import { activeTerm, closeTerm, nextTab, nextTerm, nextTermId, setTerms, termLabel } from '../assets/log-tabs.js';

// The server answers a close with the shells left.
let left = [];
globalThis.fetch = async () => new Response(JSON.stringify({ ids: left }), { headers: { 'Content-Type': 'application/json' } });

test('next tab goes through each shell before leaving the terminal', () => {
  S.caps = { history: true, terminal: true };
  setTerms({ ids: [3, 7, 9] });
  S.logTab = 'log';
  const seen = [];
  for (let i = 0; i < 5; i++) { nextTab(1); seen.push(S.logTab === 'term' ? 'term' + activeTerm() : S.logTab); }
  assert.deepEqual(seen, ['jobs', 'history', 'term3', 'term7', 'term9']);
  nextTab(1);
  assert.equal(S.logTab, 'log', 'past the last shell, round to the log');
  nextTab(-1);
  assert.equal(S.logTab + activeTerm(), 'term9', 'back into the terminal on its last shell');
  nextTab(-1);
  assert.equal(activeTerm(), 7);
});

test('a closed shell gives way to the first', () => {
  setTerms({ ids: [3, 7, 9] });
  S.termId = 7;
  setTerms({ ids: [3, 9] });
  assert.equal(activeTerm(), 3);
  setTerms({ ids: [] });
  assert.equal(activeTerm(), 0, 'none known: the server\'s first');
});

test('ctrl+shift+` is a new terminal, read by code, and xf keeps it', () => {
  const tick = (mods) => ({ key: '~', code: 'Backquote', ctrlKey: false, metaKey: false, altKey: false, shiftKey: false, ...mods });
  assert.equal(isNewTermKey(tick({ ctrlKey: true, shiftKey: true })), true);
  assert.equal(termReserved(tick({ ctrlKey: true, shiftKey: true })), true);
  for (const e of [tick({ shiftKey: true }), tick({ ctrlKey: true }), tick({ ctrlKey: true, shiftKey: true, altKey: true }), tick({ metaKey: true, shiftKey: true })]) {
    assert.equal(isNewTermKey(e), false, JSON.stringify(e));
  }
});

test('alt+w closes the terminal, read by code, and xf keeps it; ⌘w and ctrl+w are not it', () => {
  const w = (mods) => ({ key: '∑', code: 'KeyW', ctrlKey: false, metaKey: false, altKey: false, shiftKey: false, ...mods });
  assert.equal(isTermCloseKey(w({ altKey: true })), true);
  assert.equal(termReserved(w({ altKey: true })), true);
  assert.equal(termCloseLabel, 'alt+w');
  for (const e of [w({}), w({ ctrlKey: true }), w({ metaKey: true }), w({ altKey: true, shiftKey: true }), w({ altKey: true, metaKey: true })]) {
    assert.equal(isTermCloseKey(e), false, JSON.stringify(e));
    assert.equal(termReserved(e), false, JSON.stringify(e));
  }
});

test('closing the shell shown shows the one before it, or after the first, the one after', async () => {
  S.caps = { history: true, terminal: true };
  S.logTab = 'term';
  setTerms({ ids: [1, 3, 4] });
  S.termId = 4;
  left = [1, 3];
  await closeTerm();
  assert.equal(activeTerm(), 3);
  S.termId = 1;
  left = [3];
  await closeTerm();
  assert.equal(activeTerm(), 3);
  setTerms({ ids: [3, 5] });
  S.termId = 5;
  left = [5];
  await closeTerm(3);
  assert.equal(activeTerm(), 5, 'closing another shell keeps the one shown');
});

test('each tab is named after what runs in it, "terminal" before it has a name', () => {
  setTerms({ ids: [1, 2, 3], names: ['zsh', 'dbt', ''] });
  assert.deepEqual([1, 2, 3].map(termLabel), ['zsh', 'dbt', 'terminal']);
  setTerms({ ids: [2] });
  assert.equal(termLabel(2), 'terminal', 'a list with no names names nothing');
});

test('tabs that share a name are numbered by their place, which a neighbour\'s command doesn\'t move', () => {
  setTerms({ ids: [4, 6, 8], names: ['zsh', 'dbt', 'zsh'] });
  assert.deepEqual(S.terms.map(termLabel), ['zsh 1', 'dbt', 'zsh 3']);
  setTerms({ ids: [4, 6, 8], names: ['zsh', 'zsh', 'zsh'] });
  assert.deepEqual(S.terms.map(termLabel), ['zsh 1', 'zsh 2', 'zsh 3']);
  setTerms({ ids: [4, 8], names: ['', ''] });
  assert.deepEqual(S.terms.map(termLabel), ['terminal 1', 'terminal 2']);
  setTerms({ ids: [4, 8], names: ['zsh', 'node'] });
  assert.deepEqual(S.terms.map(termLabel), ['zsh', 'node'], 'no number once the names differ');
});

test('nextTerm cycles round open shells, shows the terminal and keeps its zoom', () => {
  Object.assign(S, { mode: 'project', checks: null, overlay: null, showLog: false, logTab: 'log', focus: 'source', zoomed: false, history: { rows: [] }, caps: { history: true, terminal: true }, boot: { defaultBranch: 'main' } });
  setTerms({ ids: [4], names: ['zsh'] });
  assert.equal(nextTermId(1), 0);
  assert.equal(nextTerm(1), false);
  assert.equal(paletteCommands().some((c) => c.title === 'Terminal: next terminal'), false);

  setTerms({ ids: [4, 6, 8], names: ['zsh', 'dbt', 'zsh'] });
  S.termId = 4;
  const cmds = paletteCommands();
  const nextCmd = cmds.find((c) => c.title === 'Terminal: next terminal');
  const prevCmd = cmds.find((c) => c.title === 'Terminal: previous terminal');
  assert.deepEqual({ key: nextCmd?.key, state: nextCmd?.state }, { key: '', state: 'dbt' });
  assert.deepEqual({ key: prevCmd?.key, state: prevCmd?.state }, { key: '', state: 'zsh 3' });

  nextCmd.run();
  assert.equal(activeTerm(), 6);
  assert.equal(S.showLog, true);
  assert.equal(S.logTab, 'term');
  assert.equal(S.focus, 'log');

  assert.equal(nextTerm(1), true);
  assert.equal(activeTerm(), 8);
  assert.equal(nextTerm(1), true);
  assert.equal(activeTerm(), 4, 'wraps past the last shell back to the first');
  assert.equal(nextTerm(-1), true);
  assert.equal(activeTerm(), 8, 'wraps before the first shell to the last');

  // Picking from the palette while zoomed keeps the terminal zoomed.
  S.zoomed = true;
  openPalette('>next terminal');
  const idx = paletteList().findIndex((c) => c.title === 'Terminal: next terminal');
  assert.ok(idx >= 0);
  pickFromPalette(idx);
  assert.equal(activeTerm(), 4);
  assert.equal(S.zoomed, true);
});

test('Checks palette lists next/previous terminal and switches without touching the log pane', () => {
  Object.assign(S, {
    mode: 'project', checks: 'cost', checksTerm: false, checksTermFocus: false, checksTermZoomed: false,
    showLog: false, logTab: 'log', focus: 'source', zoomed: false,
    caps: { impact: true, cost: true, terminal: true }, boot: { defaultBranch: 'main' },
  });
  setTerms({ ids: [2], names: ['zsh'] });
  assert.equal(checksCommands().some((c) => c.title === 'Terminal: next terminal'), false);

  setTerms({ ids: [2, 5], names: ['zsh', 'dbt'] });
  S.termId = 2;
  const nextCmd = checksCommands().find((c) => c.title === 'Terminal: next terminal');
  assert.deepEqual({ key: nextCmd?.key, state: nextCmd?.state }, { key: '', state: 'dbt' });
  nextCmd.run();
  assert.equal(activeTerm(), 5);
  assert.equal(S.checksTerm, true);
  assert.equal(S.checksTermFocus, true);
  assert.equal(S.showLog, false);
  assert.equal(S.logTab, 'log');
  assert.equal(S.focus, 'source');
});
