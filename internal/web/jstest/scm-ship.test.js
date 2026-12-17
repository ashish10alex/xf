// The commit card's button does what comes next (ship), with the rest in
// its menu (shipMenu): commit what is staged, or everything, amend, finish
// a merge, and on a clean tree push, pull or publish the branch.

import { test, beforeEach } from 'node:test';
import assert from 'node:assert/strict';
import { S } from '../assets/state.js';
import { G, ship, shipMenu, boxShown, commit, key, setDraft, getDraft, failedLine, lineCounts, rows } from '../assets/scm.js';
import { danger } from '../assets/agent.js';

const f = (path, more) => ({ path, file: path, kind: 'M', ...more });
const st = (more) => ({ branch: 'feat', head: 'abc', upstream: 'origin/feat', ahead: 0, behind: 0, op: '', conflicts: [], staged: [], changes: [], stashes: [], ...more });
const says = (s, amending = false) => { const v = ship(s, amending); return [v.mode, v.label, v.key || '', !!v.off]; };

let posts = [];
let busyAfter = '';
beforeEach(() => {
  S.mode = 'project';
  S.boot = { ...(S.boot || {}), root: '/r/ship', sep: '/' };
  getDraft(); // restore() resets G the first time
  setDraft('');
  Object.assign(G, { st: st(), amend: false, prompt: null, busy: '', failed: '' });
  posts = [];
  busyAfter = '';
  globalThis.fetch = async (url, opts) => {
    if (opts && opts.method === 'POST') {
      posts.push([String(url), JSON.parse(opts.body || '{}')]);
      if (String(url).endsWith('/commit')) G.busy = busyAfter;
    }
    const got = String(url).includes('/api/scm/log') ? { commits: [], more: false } : st();
    return new Response(JSON.stringify(opts && opts.method === 'POST' ? { ok: true, message: 'done' } : got), { headers: { 'Content-Type': 'application/json' } });
  };
});

test('with changes it commits what is staged, or says it stages all', () => {
  assert.deepEqual(says(st({ staged: [f('a'), f('b')], changes: [f('c')] })), ['commit', 'Commit 2 staged', 'ctrl+↵', false]);
  // ctrl+enter asks first here, so the button doesn't claim that key.
  assert.deepEqual(says(st({ changes: [f('c')] })), ['commit', 'Stage & commit all (1)', '', false]);
  assert.deepEqual(says(st(), true), ['amend', 'Amend message', 'ctrl+↵', false]);
  assert.deepEqual(says(st({ staged: [f('a')] }), true), ['amend', 'Amend with 1 staged', 'ctrl+↵', false]);
});

test('on a clean tree it does what is left to do with the remote', () => {
  assert.deepEqual(says(st({ ahead: 1 })), ['push', 'Push 1 commit', 'P', false]);
  assert.deepEqual(says(st({ behind: 2 })), ['push', 'Pull 2 commits', '', false]);
  assert.deepEqual(says(st({ ahead: 1, behind: 2 })), ['muted', 'Diverged', '', true]);
  assert.deepEqual(says(st({ upstream: '', canPublish: true })), ['push', 'Publish branch', 'P', false]);
  for (const s of [st(), st({ upstream: '' }), st({ gone: true }), st({ branch: '' })]) assert.deepEqual(says(s), ['muted', 'Nothing to commit', '', true]);
});

test('it says up to date only of an upstream that is there', () => {
  assert.equal(ship(st()).note, 'up to date with origin/feat');
  assert.equal(ship(st({ gone: true })).note, 'origin/feat is gone from the remote');
  assert.ok(!/up to date/.test(ship(st({ upstream: '' })).note));
});

test('an operation is finished once its conflicts are', () => {
  assert.deepEqual(says(st({ op: 'merge', conflicts: [f('a')] })), ['muted', 'Resolve 1 conflict', '', true]);
  assert.deepEqual(says(st({ op: 'merge' })), ['commit', 'Commit merge', 'ctrl+↵', false]);
  assert.deepEqual(says(st({ op: 'rebase' })), ['commit', 'Continue rebase', '', false]);
});

test('the message box shows while there is a message to write, or a draft', () => {
  assert.equal(boxShown(st()), false);
  assert.equal(boxShown(st(), true), true);
  assert.equal(boxShown(st({ changes: [f('a')] })), true);
  assert.equal(boxShown(st({ op: 'merge' })), true);
  setDraft('half a message');
  assert.equal(boxShown(st()), true);
});

test('the menu dims what can\'t be done, saying why', () => {
  const off = (s, amending) => Object.fromEntries(shipMenu(s, amending).filter((i) => i !== '-').map((i) => [i.label, i.off || '']));
  const clean = off(st());
  assert.equal(clean['Commit & push'], 'nothing to commit');
  assert.equal(clean.Push, '');
  const merging = off(st({ op: 'merge' }));
  assert.equal(merging['Commit & push'], '');
  assert.equal(merging.Pull, 'merge in progress');
  assert.equal(off(st({ branch: '' })).Push, 'detached HEAD');
  assert.ok('Stop amending' in off(st(), true));
  // agent.js refuses to pick what changes the repository.
  for (const i of shipMenu(st({ staged: [f('a')] }))) if (i !== '-' && !/amending|output/.test(i.label)) assert.ok(danger(i.label), i.label);
});

test('commit & push pushes once the commit is made, though its event is late', async () => {
  G.st = st({ staged: [f('a')] });
  setDraft('feat: a');
  busyAfter = 'committing'; // the event that ends it hasn't come
  await commit({ push: true });
  assert.deepEqual(posts.map((p) => p[0]), ['/api/scm/commit', '/api/scm/push']);
  assert.equal(getDraft(), '');
});

test('commit & push with nothing staged asks, and remembers to push', async () => {
  G.st = st({ changes: [f('a')] });
  setDraft('feat: a');
  await commit({ push: true });
  assert.deepEqual(posts, []);
  assert.equal(G.prompt.push, true);
  key('y');
  await new Promise((r) => setTimeout(r, 30));
  assert.deepEqual(posts.map((p) => [p[0], p[1].all]), [['/api/scm/commit', true], ['/api/scm/push', undefined]]);
});

test('a refused push shows git\'s error, not its advice', () => {
  assert.equal(failedLine(' ! [rejected] a -> a\nerror: failed to push some refs to \'x\'\nhint: Updates were rejected\nhint: See the \'Note\'\n'), 'error: failed to push some refs to \'x\'');
  assert.equal(failedLine('hint: only this'), 'hint: only this');
});

test('a section adds its files\' lines', () => {
  assert.deepEqual(lineCounts([f('a', { add: 2, del: 1 }), f('b')]), { add: 2, del: 1 });
  G.st = st({ staged: [f('a', { add: 2 }), f('b', { add: 1, del: 4 })] });
  const head = rows().find((r) => r.key === 's:staged');
  assert.deepEqual([head.add, head.del], [3, 4]);
});
