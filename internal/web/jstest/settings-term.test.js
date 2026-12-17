// ctrl+` on the settings page shows the project's shells under the
// settings with the keys, and leaves the project view's log pane and the
// Checks page's terminal as they were, also when Settings is over Checks.

import { test, beforeEach } from 'node:test';
import assert from 'node:assert/strict';
import { S } from '../assets/state.js';
import { SET, closeSettings, settingsKey } from '../assets/settings.js';
import { closeTerm, newTerm, nextTerm, setTerms, takePageTermFocus, termPage, togglePageTerm, togglePageTermZoom } from '../assets/log-tabs.js';

const answer = (v) => { globalThis.fetch = async () => new Response(JSON.stringify(v), { headers: { 'Content-Type': 'application/json' } }); };

beforeEach(() => {
  Object.assign(S, {
    mode: 'project', caps: { impact: true, cost: true, terminal: true }, boot: { defaultBranch: 'main' },
    checks: null, checksTerm: false, checksTermFocus: false, checksTermZoomed: false,
    settingsTerm: false, settingsTermFocus: false, settingsTermZoomed: false,
    showLog: false, logTab: 'log', focus: 'source', zoomed: false,
  });
  Object.assign(SET, { open: true, closing: false, typing: false, json: {} });
});

const logPaneAlone = () => assert.deepEqual([S.showLog, S.logTab, S.focus, S.zoomed], [false, 'log', 'source', false]);

test('ctrl+` shows the terminal with the keys, once, and ⌘j hides it', () => {
  togglePageTerm();
  assert.equal(S.settingsTerm, true);
  assert.equal(takePageTermFocus(), true);
  assert.equal(takePageTermFocus(), false);
  togglePageTerm(true);
  assert.equal(S.settingsTerm, false);
  logPaneAlone();
});

test('over the Checks page the settings have the terminal, then Checks again', () => {
  S.checks = 'cost';
  assert.equal(termPage(), 'settings');
  togglePageTerm();
  assert.deepEqual([S.settingsTerm, S.checksTerm], [true, false]);
  closeSettings();
  assert.equal(termPage(), 'checks');
});

test('zoom fills the page; esc or leaving the settings puts them back', () => {
  togglePageTermZoom();
  assert.deepEqual([S.settingsTerm, S.settingsTermZoomed], [true, true]);
  settingsKey('esc');
  assert.deepEqual([S.settingsTerm, S.settingsTermZoomed], [true, false]);
  togglePageTermZoom();
  closeSettings();
  assert.deepEqual([S.settingsTerm, S.settingsTermZoomed], [true, false]);
  logPaneAlone();
});

test('new, next and close terminal stay on the settings page', async () => {
  answer({ ids: [1, 2], id: 2 });
  await newTerm();
  assert.equal(S.termId, 2);
  assert.deepEqual([S.settingsTerm, takePageTermFocus()], [true, true]);
  nextTerm();
  assert.equal(S.termId, 1);
  assert.equal(takePageTermFocus(), true);
  setTerms({ ids: [1] });
  answer({ ids: [] });
  await closeTerm(1);
  assert.equal(S.settingsTerm, false);
  logPaneAlone();
});
