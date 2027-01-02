// The setup list: what each step says and offers, when the list shows, and
// that pressing Run names the step, once, and never sends a command.

import { test, beforeEach, afterEach } from 'node:test';
import assert from 'node:assert/strict';
import { S, checkPickerAuth, openPalette, runAuthFix, fixHere, runStep, setupShown, takeSetup } from '../assets/state.js';
import { setupCount, stepRow } from '../assets/setup-view.js';

const step = (id, state, over = {}) => ({ id, name: id, for: 'x', state, command: 'install ' + id, ...over });
const setup = (over = {}) => ({
  steps: [step('git', 'done'), step('gcloud', 'todo'), step('signin', 'waiting', { after: 'Google Cloud CLI' }), step('node', 'todo')],
  unfinished: true, alerts: [], seq: 1, ...over,
});

let origFetch, calls, answer;
beforeEach(() => {
  origFetch = globalThis.fetch;
  calls = [];
  answer = { ok: true, status: 200, body: { ok: true, term: 1 } };
  globalThis.fetch = async (url, init = {}) => {
    calls.push({ url, body: init.body ? JSON.parse(init.body) : null });
    const a = url === '/api/setup' ? { ok: true, status: 200, body: setup() } : answer;
    const text = typeof a.body === 'string' ? a.body : JSON.stringify(a.body);
    return { ok: a.ok, status: a.status, json: async () => a.body, text: async () => text };
  };
  S.mode = 'project';
  S.caps = { warehouse: 'bigquery', terminal: true, setup: true };
  S.setup = null;
  S.setupDismissed = false;
  S.pickerAuth = null;
  S.terms = [1];
  S.termId = 1;
  S.toast = null;
});
afterEach(() => { globalThis.fetch = origFetch; });

test('a step says how it stands, and offers what can be done about it', () => {
  const v = setup();
  const row = (s, over = {}, terminal = true) => stepRow(s, { ...v, ...over }, terminal);
  const [git, gcloud, signin, node] = v.steps;
  assert.deepEqual(row(git), { state: 'done', word: 'done', act: '', blocked: false });
  assert.deepEqual(row(gcloud), { state: 'todo', word: 'to do', act: 'run', blocked: false });
  assert.deepEqual(row(signin), { state: 'waiting', word: 'after Google Cloud CLI', act: '', blocked: false });
  // Running: it says so, and no other step can start.
  assert.deepEqual(row(gcloud, { running: 'gcloud' }), { state: 'running', word: 'running in the terminal', act: 'run', blocked: true });
  assert.deepEqual(row(node, { running: 'gcloud' }), { state: 'todo', word: 'to do', act: 'run', blocked: true });
  // Checked again: what is done stays so, and a button stays to be pressed.
  assert.equal(row(git, { checking: true }).state, 'done');
  assert.deepEqual(row(gcloud, { checking: true }), { state: 'checking', word: 'checking…', act: 'run', blocked: false });
});

test('with no terminal tab a step is copied, and with no command here it links to its installer', () => {
  const v = setup();
  assert.equal(stepRow(v.steps[1], v, false).act, 'copy');
  const link = step('node', 'todo', { command: undefined, url: 'https://nodejs.org' });
  assert.equal(stepRow(link, v, true).act, 'link');
  assert.equal(stepRow(link, v, false).act, 'link');
});

test('the progress counts the steps and names the one that runs', () => {
  assert.equal(setupCount(setup()), '1 of 4 done');
  assert.equal(setupCount(setup({ running: 'node' })), '1 of 4 done · node is running in the terminal');
  const there = setup({ running: 'node', runningIn: 'shop' });
  assert.equal(setupCount(there), "1 of 4 done · node is running in shop's terminal");
  assert.equal(stepRow(there.steps[3], there, true).word, "running in shop's terminal");
});

test('the list shows only once the server found something missing', () => {
  assert.equal(setupShown(), false, 'before the server has looked');
  takeSetup(setup({ unfinished: false }));
  assert.equal(setupShown(), false, 'with nothing missing');
  takeSetup(setup({ seq: 2 }));
  assert.equal(setupShown(), true);
  S.setupDismissed = true;
  assert.equal(setupShown(), false, 'once hidden');
  S.setupDismissed = false;
  takeSetup(setup({ seq: 3, unfinished: false }));
  assert.equal(setupShown(), false, 'after the last step');
});

test('an answer that comes after a later event is dropped', () => {
  takeSetup(setup({ seq: 5, alerts: [{ message: 'new' }] }));
  takeSetup(setup({ seq: 4, unfinished: false, alerts: [] }));
  assert.equal(S.setup.seq, 5);
  assert.deepEqual(S.pickerAuth, [{ message: 'new' }], 'the banner has the same look');
  S.setup = { ...S.setup, running: 'node' }; // a press
  takeSetup(setup({ seq: 5 }));
  assert.equal(S.setup.running, 'node', 'the same view again keeps the step just pressed');
});

test('a Dataform project asks for its setup, and another backend only for its sign-in', async () => {
  checkPickerAuth();
  assert.deepEqual(calls.map((c) => c.url), ['/api/setup']);
  calls = [];
  S.caps = { warehouse: 'bigquery', terminal: true };
  checkPickerAuth();
  assert.deepEqual(calls.map((c) => c.url), ['/api/picker/auth']);
  await new Promise((r) => setTimeout(r, 10));
});

test('run names the step, sends no command, and a second press does nothing', async () => {
  takeSetup(setup());
  const first = runStep('gcloud');
  assert.equal(S.setup.running, 'gcloud');
  await Promise.all([first, runStep('gcloud'), runStep('node')]);
  const posts = calls.filter((c) => c.url === '/api/term/fix');
  assert.deepEqual(posts.map((c) => c.body), [{ step: 'gcloud', term: 1 }]);
});

test('run shows the shell the server picked', async () => {
  takeSetup(setup());
  answer.body = { ok: true, term: 2 };
  await runStep('node');
  assert.equal(S.termId, 2);
  assert.deepEqual(S.terms, [1, 2]);
});

test('a step the server refuses is to do again', async () => {
  takeSetup(setup());
  answer = { ok: false, status: 409, body: 'vim is running in the terminal' };
  await runStep('gcloud');
  assert.ok(!S.setup.running);
});

test('a fix that is a step shows in the list alone while the list does', () => {
  const fix = { command: 'npm i -g @dataform/cli', step: 'dataform' };
  assert.equal(fixHere(fix), true);
  takeSetup(setup());
  assert.equal(fixHere(fix), false);
  assert.equal(fixHere({ command: 'dataform install' }), true, 'one that is no step');
  assert.equal(fixHere(null), false);
});

test('the palette that opened by itself makes way for the list, one in use stays', () => {
  const opened = (over) => {
    S.setup = null;
    S.overlay = null;
    openPalette();
    Object.assign(S.palette, { auto: true, ...over });
    takeSetup(setup(over.done ? { unfinished: false } : {}));
    return S.overlay;
  };
  assert.equal(opened({}), null);
  assert.equal(opened({ query: 'ord' }), 'palette');
  assert.equal(opened({ auto: false }), 'palette');
  assert.equal(opened({ done: true }), 'palette');
  S.overlay = null;
});

test('without a setup list the banner has the server pick the sign-in to run', async () => {
  S.caps = { warehouse: 'bigquery', terminal: true };
  await runAuthFix();
  assert.deepEqual(calls.filter((c) => c.url === '/api/term/fix').map((c) => c.body), [{ run: false, auth: true, term: 1 }]);
});
