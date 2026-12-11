// Pane 2 is called the preview panel wherever a user reads its name: the
// palette's command shows and hides it, as ⌥⌘b and the source pane's dock
// button do.

import { test, beforeEach } from 'node:test';
import assert from 'node:assert/strict';
import { S, hooks, paletteCommands, rightShown } from '../assets/state.js';

beforeEach(() => {
  hooks.sourceShownNow = () => true;
  Object.assign(S, {
    mode: 'project', overlay: null, checks: null, depGraph: null, inspector: null,
    zoomed: false, rightHidden: false, rightPeek: '', errHidden: false, showLog: false, logTab: 'log',
    plainFile: '', view: null, state: { errors: 0 }, focus: 'source', caps: {}, open: [],
  });
  S.boot = { root: '/p', name: 'p', backend: 'dataform', defaultBranch: 'main', autoHidePane2: true, vimKeys: {} };
});

const command = () => paletteCommands().find((c) => c.title === 'View: preview panel');

test('the palette names pane 2 the preview panel, never pane 2', () => {
  assert.ok(command(), 'View: preview panel is listed');
  assert.ok(!paletteCommands().some((c) => /pane 2/i.test(c.title)));
});

test('View: preview panel hides and shows it', () => {
  assert.equal(rightShown(), true);
  command().run();
  assert.equal(rightShown(), false);
  command().run();
  assert.equal(rightShown(), true);
});
