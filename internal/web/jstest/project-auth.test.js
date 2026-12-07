// Project-level Google auth alerts are fetched only for BigQuery projects
// (never Databricks or Snowflake), and runFix('auth') dispatches to the
// terminal or falls back to clipboard when noRun / no terminal.

import { test, beforeEach, afterEach } from 'node:test';
import assert from 'node:assert/strict';
import { S, isOnDemandWarehouse, syncProjectAuth, setState } from '../assets/state.js';
import { runFix } from '../assets/errors-tab.js';

let origFetch;
let origClipboard;
let origSecure;
let calls;
let copied;

beforeEach(() => {
  origFetch = globalThis.fetch;
  origClipboard = globalThis.navigator.clipboard;
  origSecure = globalThis.window.isSecureContext;
  calls = [];
  copied = [];
  globalThis.window.isSecureContext = true;
  Object.defineProperty(globalThis.navigator, 'clipboard', {
    configurable: true,
    value: { writeText: async (text) => { copied.push(text); } },
  });
  globalThis.fetch = async (url, init = {}) => {
    calls.push({ url, method: init.method || 'GET', body: init.body ? JSON.parse(init.body) : null });
    const payload = url === '/api/picker/auth'
      ? [{ message: 'no google auth', command: 'gcloud auth application-default login' }]
      : { ok: true };
    const text = JSON.stringify(payload);
    return { ok: true, status: 200, json: async () => payload, text: async () => text };
  };
  S.mode = 'project';
  S.caps = { warehouse: 'bigquery', terminal: true };
  S.pickerAuth = null;
  S.state = null;
  S.view = null;
  S.errors = null;
  S.terms = [];
  S.termId = 0;
});

afterEach(() => {
  globalThis.fetch = origFetch;
  globalThis.window.isSecureContext = origSecure;
  Object.defineProperty(globalThis.navigator, 'clipboard', { configurable: true, value: origClipboard });
});

test('syncProjectAuth fetches Google alerts for BigQuery and clears them for Databricks and Snowflake', async () => {
  assert.equal(isOnDemandWarehouse({ warehouse: 'bigquery' }), false);
  assert.equal(isOnDemandWarehouse({ warehouse: 'databricks' }), true);
  assert.equal(isOnDemandWarehouse({ warehouse: 'snowflake' }), true);

  syncProjectAuth({ warehouse: 'bigquery' });
  await new Promise((r) => setTimeout(r, 10));
  assert.equal(calls.filter((c) => c.url === '/api/picker/auth').length, 1);
  assert.equal(S.pickerAuth.length, 1);

  calls = [];
  syncProjectAuth({ warehouse: 'databricks' });
  assert.equal(S.pickerAuth, null);
  assert.equal(calls.length, 0);

  S.pickerAuth = [{ message: 'stale' }];
  syncProjectAuth({ warehouse: 'snowflake' });
  assert.equal(S.pickerAuth, null);
  assert.equal(calls.length, 0);
});

test('setState clears Google alerts when a compile switches caps to Databricks', () => {
  S.caps = { warehouse: 'bigquery' };
  S.pickerAuth = [{ message: 'stale google alert' }];
  setState({ compiles: 1, errors: 0, caps: { warehouse: 'databricks' } }, false);
  assert.equal(S.pickerAuth, null);
});

test('runFix("auth") posts auth:true to /api/term/fix when runnable, and skips POST when noRun', async () => {
  S.view = { authFix: { why: 'need creds', command: 'gcloud auth application-default login' } };
  await runFix('auth');
  const fixCall = calls.find((c) => c.url === '/api/term/fix');
  assert.ok(fixCall, 'expected POST /api/term/fix');
  assert.equal(fixCall.body.auth, true);
  assert.equal(fixCall.body.run, false);

  calls = [];
  copied = [];
  S.view = { authFix: { why: 'no gcloud', command: 'brew install --cask gcloud-cli', noRun: true } };
  await runFix('auth');
  await new Promise((r) => setTimeout(r, 10));
  assert.equal(calls.filter((c) => c.url === '/api/term/fix').length, 0);
  assert.deepEqual(copied, ['brew install --cask gcloud-cli']);
});
