// Settings update banner classification and restart confirmation.

import { test, beforeEach } from 'node:test';
import assert from 'node:assert/strict';
import { SET, restartApp, cancelRestart } from '../assets/settings.js';
import { updateNotice } from '../assets/settings-view.js';

beforeEach(() => {
  Object.assign(SET, {
    open: true,
    tab: 'user',
    json: {},
    update: null,
    restartAsk: null,
    restarting: false,
  });
});

test('updateNotice returns null when updates are unavailable', () => {
  assert.equal(updateNotice(null), null);
});

test('updateNotice classifies available self-updatable vs manual installs', () => {
  const selfUp = updateNotice({
    state: 'available', current: 'v0.1.0', latest: 'v0.2.0',
    canUpdate: true, note: 'installed with Homebrew', releaseUrl: 'https://example.com/tag/v0.2.0',
  });
  assert.equal(selfUp.tone, 'info');
  assert.equal(selfUp.title, 'xf v0.2.0 is available');
  assert.equal(selfUp.action, 'update');
  assert.equal(selfUp.command, '');
  assert.equal(selfUp.releaseUrl, 'https://example.com/tag/v0.2.0');

  const manual = updateNotice({
    state: 'available', current: 'v0.1.0', latest: 'v0.2.0',
    canUpdate: false, command: 'scoop update xf', note: 'run xf stop first',
  });
  assert.equal(manual.action, '');
  assert.equal(manual.command, 'scoop update xf');
});

test('updateNotice shows restart action only when canRestart is true', () => {
  const app = updateNotice({ state: 'updated', updatedTo: 'v0.2.0', canRestart: true });
  assert.equal(app.tone, 'ok');
  assert.equal(app.action, 'restart');
  assert.match(app.detail, /Restart xf to apply/);

  const web = updateNotice({ state: 'updated', updatedTo: 'v0.2.0', canRestart: false });
  assert.equal(web.tone, 'ok');
  assert.equal(web.action, '');
  assert.match(web.detail, /Restart xf web/);
});

test('updateNotice handles up-to-date, source builds, updating and error', () => {
  const ok = updateNotice({ state: 'up-to-date', current: 'v0.2.0', version: 'v0.2.0' });
  assert.equal(ok.tone, 'idle');
  assert.equal(ok.title, 'xf v0.2.0 is up to date');
  assert.equal(ok.action, 'check');

  const src = updateNotice({ state: 'up-to-date', current: '', version: 'devel abc123', message: 'latest release is v0.2.0', note: 'built from source', releaseUrl: 'https://example.com/tag/v0.2.0' });
  assert.equal(src.title, 'xf devel abc123');
  assert.match(src.detail, /latest release is v0.2.0/);
  assert.equal(src.releaseUrl, 'https://example.com/tag/v0.2.0');

  const busy = updateNotice({ state: 'updating', message: 'Updating with Homebrew…' });
  assert.equal(busy.tone, 'busy');
  assert.equal(busy.busy, true);

  const err = updateNotice({ state: 'error', error: 'proxy blocked download' });
  assert.equal(err.tone, 'error');
  assert.equal(err.detail, 'proxy blocked download');
  assert.equal(err.action, 'check');
});

test('restartApp asks before restarting when settings has an unsaved JSON draft', async () => {
  SET.json = { user: { loaded: true, base: '{}', draft: '{"editor":"zed"}' } };
  await restartApp(false);
  assert.equal(SET.restarting, false);
  assert.ok(SET.restartAsk && SET.restartAsk.draft);
  cancelRestart();
  assert.equal(SET.restartAsk, null);
});
