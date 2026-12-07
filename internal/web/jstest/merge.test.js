import { test } from 'node:test';
import assert from 'node:assert/strict';
import {
  S, hooks, openPalette, paletteList, pickFromPalette, cancelPalette, handleKey,
  openMerge, closeMerge, setMergeQuery, moveMerge, selectMergeBranch,
  backToMergeList, toggleMergeRef, confirmMerge, canConfirmMerge,
} from '../assets/state.js';

function withFetch(handler, fn) {
  const prev = globalThis.fetch;
  globalThis.fetch = async (url, init = {}) => {
    const body = init.body ? JSON.parse(init.body) : null;
    const res = await handler(String(url), body, init);
    return {
      ok: res.status ? res.status < 400 : true,
      status: res.status || 200,
      async json() { return res.body; },
      async text() { return JSON.stringify(res.body); },
    };
  };
  return Promise.resolve().then(fn).finally(() => { globalThis.fetch = prev; });
}

test('command palette lists Git: merge branch with current branch hint and opens merge modal', async () => {
  const prevCaps = S.caps;
  const prevBranch = S.branch;
  S.caps = { ...(S.caps || {}), branches: true };
  S.branch = [{ text: '⎇ feat/orders' }];

  await withFetch((url) => {
    if (url.startsWith('/api/scm/merge/branches')) {
      return { body: { branches: [{ name: 'develop', base: true, tags: 'base · 2m' }, { name: 'main', tags: '1h' }], total: 2, head: 'feat/orders', base: 'develop' } };
    }
    return { body: { ok: true } };
  }, async () => {
    openPalette('>merge');
    const cmds = paletteList();
    const idx = cmds.findIndex((c) => c.title === 'Git: merge branch');
    assert.ok(idx >= 0, 'Git: merge branch should appear in palette');
    assert.equal(cmds[idx].state, 'into feat/orders');

    pickFromPalette(idx);
    await new Promise((r) => setTimeout(r, 0));
    assert.equal(S.overlay, 'merge');
    assert.equal(S.merge.head, 'feat/orders');
    assert.equal(S.merge.list.length, 2);
    assert.equal(S.merge.list[0].name, 'develop');

    closeMerge();
    assert.equal(S.overlay, null);
    assert.equal(S.merge, null);
  });

  cancelPalette();
  S.caps = prevCaps;
  S.branch = prevBranch;
});

test('merge workflow previews branch, toggles origin/local ref, and completes clean merge', async () => {
  const prevCaps = S.caps;
  const prevRefresh = hooks.scmRefresh;
  let refreshed = false;
  let mergedRef = '';
  hooks.scmRefresh = () => { refreshed = true; };
  S.caps = { ...(S.caps || {}), branches: true };

  await withFetch((url, body) => {
    if (url.startsWith('/api/scm/merge/branches')) {
      return { body: { branches: [{ name: 'main', base: true, tags: 'base · origin newer · 5m' }, { name: 'develop', tags: '1h' }], total: 2, head: 'feat/orders', base: 'main' } };
    }
    if (url.startsWith('/api/scm/merge/preview')) {
      const u = new URL(url, 'http://localhost');
      const ref = u.searchParams.get('ref');
      if (ref === 'main') {
        return { body: { branch: 'main', ref: 'main', altRef: 'origin/main', refHint: 'origin/main is 2 commits ahead of local main', head: 'feat/orders', status: 'up-to-date', ahead: 1, behind: 0, commits: [], conflictChecked: false, conflicts: [] } };
      }
      return { body: { branch: 'main', ref: 'origin/main', altRef: 'main', refHint: 'origin/main is 2 commits ahead of local main', head: 'feat/orders', status: 'merge', ahead: 1, behind: 2, commits: [{ short: 'abc1234', subject: 'update orders', author: 'Alex', age: '5m' }], conflictChecked: true, conflicts: [] } };
    }
    if (url === '/api/scm/merge') {
      mergedRef = body.ref;
      return { body: { ok: true, message: 'merged ' + body.ref + ' into feat/orders' } };
    }
    return { body: { ok: true } };
  }, async () => {
    await openMerge();
    assert.equal(S.overlay, 'merge');
    assert.equal(S.merge.cursor, 0);

    moveMerge(1);
    assert.equal(S.merge.cursor, 1);
    moveMerge(-1);
    assert.equal(S.merge.cursor, 0);

    await selectMergeBranch();
    assert.equal(S.merge.previewBranch, 'main');
    assert.equal(S.merge.preview.ref, 'origin/main');
    assert.equal(S.merge.preview.altRef, 'main');
    assert.equal(canConfirmMerge(), true);

    // Toggle to local main -> up-to-date disables confirm.
    await toggleMergeRef();
    assert.equal(S.merge.preview.ref, 'main');
    assert.equal(canConfirmMerge(), false);

    // Toggle back to origin/main and confirm.
    await toggleMergeRef();
    assert.equal(S.merge.preview.ref, 'origin/main');
    assert.equal(canConfirmMerge(), true);

    await confirmMerge();
    assert.equal(mergedRef, 'origin/main');
    assert.equal(S.overlay, null);
    assert.equal(S.merge, null);
    assert.equal(refreshed, true);
    assert.match(S.flash, /merged origin\/main into feat\/orders/);
  });

  hooks.scmRefresh = prevRefresh;
  S.caps = prevCaps;
});

test('merge conflict closes modal and hands off to Source Control conflicts view', async () => {
  const prevCaps = S.caps;
  const prevShow = hooks.scmShowConflicts;
  let showedConflicts = false;
  hooks.scmShowConflicts = () => { showedConflicts = true; };
  S.caps = { ...(S.caps || {}), branches: true };

  await withFetch((url) => {
    if (url.startsWith('/api/scm/merge/branches')) {
      return { body: { branches: [{ name: 'main', base: true, tags: 'base · 1m' }], total: 1, head: 'feat/orders' } };
    }
    if (url.startsWith('/api/scm/merge/preview')) {
      return { body: { branch: 'main', ref: 'main', head: 'feat/orders', status: 'merge', ahead: 1, behind: 1, commits: [], conflictChecked: true, conflicts: ['definitions/orders.sqlx'] } };
    }
    if (url === '/api/scm/merge') {
      return { body: { ok: false, kind: 'conflict', message: 'merged main with 1 conflict: resolve them in Source Control, then Commit or Abort' } };
    }
    return { body: { ok: true } };
  }, async () => {
    await openMerge();
    await selectMergeBranch();
    assert.deepEqual(S.merge.preview.conflicts, ['definitions/orders.sqlx']);

    await confirmMerge();
    assert.equal(S.overlay, null);
    assert.equal(S.merge, null);
    assert.equal(showedConflicts, true);
    assert.match(S.flash, /1 conflict/);
  });

  hooks.scmShowConflicts = prevShow;
  S.caps = prevCaps;
});

test('esc in merge preview goes back to branch picker, second esc closes modal', async () => {
  const prevCaps = S.caps;
  const prevMode = S.mode;
  S.mode = 'project';
  S.caps = { ...(S.caps || {}), branches: true };

  await withFetch((url) => {
    if (url.startsWith('/api/scm/merge/branches')) {
      return { body: { branches: [{ name: 'develop', base: true, tags: 'base · 1m' }], total: 1, head: 'feat/x' } };
    }
    if (url.startsWith('/api/scm/merge/preview')) {
      return { body: { branch: 'develop', ref: 'develop', head: 'feat/x', status: 'fast-forward', ahead: 0, behind: 1, commits: [], conflictChecked: false, conflicts: [] } };
    }
    return { body: { ok: true } };
  }, async () => {
    await openMerge();
    await selectMergeBranch();
    assert.equal(S.merge.previewBranch, 'develop');

    handleKey('esc');
    assert.equal(S.overlay, 'merge');
    assert.equal(S.merge.previewBranch, '');

    handleKey('esc');
    assert.equal(S.overlay, null);
    assert.equal(S.merge, null);
  });

  S.mode = prevMode;
  S.caps = prevCaps;
});
