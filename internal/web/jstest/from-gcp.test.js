// From Google Cloud: the choice on the empty picker, and what each screen does
// with the server's answers. The page names a repository and a folder, and
// never sends an address or a command.

import { test, beforeEach, afterEach } from 'node:test';
import assert from 'node:assert/strict';
import { S, choices, hooks, pickerKey } from '../assets/state.js';
import { askProdOnce } from '../assets/checks.js';
import * as gcp from '../assets/from-gcp.js';

const repo = (name, over = {}) => ({ name, location: 'europe-west2', console: 'https://console', git: 'github.com/acme/' + name, folder: '~/repos/' + name, ...over });
const list = (repos, over = {}) => ({ project: 'acme-data-dev', repos, ...over });
const clone = (over = {}) => ({ id: 1, state: 'running', seq: 1, project: 'acme-data-dev', location: 'europe-west2', name: 'orders', folder: '~/repos/orders', protocol: 'HTTPS', progress: { phase: 'Connecting', percent: -1 }, ...over });
const flow = (over = {}) => ({ step: 'repos', input: 'acme-data-dev', typed: false, suggested: [], listing: false, list: null, filter: '', cursor: 0, folder: '', folderErr: '', clone: null, mine: 0, starting: false, opening: '', err: '', term: false, ...over });
const settle = async () => { for (let i = 0; i < 20; i++) await Promise.resolve(); };

let origFetch, origHistory, calls, answers;
beforeEach(() => {
  origFetch = globalThis.fetch;
  origHistory = globalThis.history;
  globalThis.history = { replaceState() {} };
  calls = [];
  answers = {};
  globalThis.fetch = async (url, init = {}) => {
    calls.push({ url, body: init.body ? JSON.parse(init.body) : null, key: (init.headers || {})['X-Xf-Project'] });
    const a = answers[url];
    const body = a instanceof Error ? { error: a.message } : a || {};
    return { ok: !(a instanceof Error), status: a instanceof Error ? 409 : 200, text: async () => JSON.stringify(body) };
  };
  Object.assign(S, { mode: 'picker', key: '', caps: {}, gcp: null, setup: null, picker: [], pickerTotal: 0, pickerQuery: '', paths: null, pickerCursor: 0, find: null,
    scratchPick: null, leftPick: null, pickerConfirm: null, canFind: true, fromGCP: 'here', flash: '', overlay: null, prod: null, askProd: false, terms: [], termId: 0, sel: null });
});
afterEach(() => { globalThis.fetch = origFetch; globalThis.history = origHistory; S.gcp = null; S.mode = 'project'; });
const posts = (url) => calls.filter((c) => c.url === url && c.body);

test('the empty picker offers Google Cloud and a folder, by the keys too', () => {
  assert.deepEqual(choices().map((c) => c.id), ['gcp', 'folder']);
  pickerKey('down');
  assert.equal(S.pickerCursor, 1);
  pickerKey('down');
  assert.equal(S.pickerCursor, 1, 'past the last');
  pickerKey('enter');
  assert.equal(S.pickerQuery, '~/', 'from a folder types the home folder');
  assert.deepEqual(choices(), [], 'typing takes them away');
  Object.assign(S, { pickerQuery: '', pickerTotal: 2 });
  assert.deepEqual(choices(), [], 'nor do they show with projects');
  Object.assign(S, { pickerTotal: 0, fromGCP: '' });
  assert.deepEqual(choices(), []);
});

test('on another device it says why it cannot', () => {
  S.fromGCP = 'local';
  pickerKey('enter');
  assert.equal(S.gcp, null);
  assert.match(S.flash, /computer xf runs on/);
  assert.equal(pickerKey('ctrl+g'), false);
});

test('a computer that is ready goes straight to the repositories, and one that is not waits', async () => {
  answers['/api/gcp/projects'] = { projects: [{ id: 'acme-data-dev', from: "gcloud's current project" }] };
  answers['/api/gcp/clone'] = { terminal: true, clone: { state: '' } };
  answers['/api/setup'] = { steps: [], alerts: [], unfinished: false, seq: 1 };
  await gcp.begin();
  assert.equal(gcp.shown(), 'repos');
  await settle();
  assert.equal(S.gcp.input, 'acme-data-dev');
  assert.equal(gcp.projectNote(S.gcp), "gcloud's current project");
  assert.equal(calls.find((c) => c.url === '/api/setup').key, gcp.setupKey);
  assert.equal(posts('/api/gcp/repos').length, 0, 'nothing is listed before it is asked for');

  answers['/api/setup'] = { steps: [{ id: 'git', state: 'todo' }], alerts: [], unfinished: true, seq: 1 };
  await gcp.begin();
  assert.equal(gcp.shown(), 'setup');
  // Once it is done the page waits for Continue.
  answers['/api/setup'] = { steps: [{ id: 'git', state: 'done' }], alerts: [], unfinished: false, seq: 2 };
  hooks.gcpFocus();
  await settle();
  assert.equal(gcp.ready(), true);
  assert.equal(gcp.shown(), 'setup');
  // gcloud had no project until the sign-in, which was one of the steps.
  assert.equal(S.gcp.input, '');
  answers['/api/gcp/projects'] = { projects: [{ id: 'signed-in-dev', from: "gcloud's current project" }] };
  gcp.toRepos();
  assert.equal(gcp.shown(), 'repos');
  await settle();
  assert.equal(S.gcp.input, 'signed-in-dev');
});

test('a suggestion never replaces what was typed', () => {
  S.gcp = flow({ input: '' });
  gcp.typeProject('my-own');
  gcp.suggest([{ id: 'other', from: 'gcloud' }]);
  assert.equal(S.gcp.input, 'my-own');
  assert.equal(gcp.projectNote(S.gcp), '');
  gcp.typeProject(''); // emptied to type another
  gcp.suggest([{ id: 'other', from: 'gcloud' }]);
  assert.equal(S.gcp.input, '');
  S.gcp = flow({ input: 'listed-before' });
  gcp.suggest([{ id: 'other', from: 'gcloud' }]);
  assert.equal(S.gcp.input, 'listed-before');
});

test('the cursor starts on the first repository that can be downloaded', async () => {
  S.gcp = flow();
  answers['/api/gcp/repos'] = list([repo('a', { git: undefined, folder: undefined, why: 'Not connected to Git' }), repo('orders')]);
  await gcp.listRepos();
  assert.equal(gcp.selected(S.gcp).name, 'orders');
  assert.equal(S.gcp.folder, '~/repos/orders');
  gcp.repoKey('up');
  assert.equal(gcp.selected(S.gcp).name, 'a');
  gcp.repoKey('enter');
  await settle();
  assert.equal(posts('/api/gcp/clone').length, 0, 'one that is not connected starts nothing');
  gcp.filterRepos('ord');
  assert.equal(gcp.selected(S.gcp).name, 'orders');
});

test('a slow answer about another project is dropped', async () => {
  S.gcp = flow();
  let first;
  const fetched = globalThis.fetch;
  globalThis.fetch = (url, init) => (JSON.parse(init.body).project === 'slow' ? new Promise((r) => { first = () => r({ ok: true, status: 200, text: async () => JSON.stringify(list([repo('old')], { project: 'slow' })) }); }) : fetched(url, init));
  const slow = gcp.listRepos('slow');
  answers['/api/gcp/repos'] = list([repo('new')]);
  await gcp.listRepos('acme-data-dev');
  first();
  await slow;
  assert.equal(S.gcp.list.repos[0].name, 'new');
  assert.equal(S.gcp.listing, false);
});

test('a download names the repository and the folder, once', async () => {
  S.gcp = flow({ list: list([repo('orders')]), folder: '~/mine' });
  answers['/api/gcp/clone'] = { clone: clone() };
  await Promise.all([gcp.download(), gcp.download()]);
  assert.deepEqual(posts('/api/gcp/clone').map((c) => c.body), [{ project: 'acme-data-dev', location: 'europe-west2', name: 'orders', folder: '~/mine' }]);
  assert.equal(gcp.shown(), 'clone');
  assert.equal(S.gcp.mine, 1);
});

test('a taken folder stays on the list with a free name', async () => {
  S.gcp = flow({ list: list([repo('orders')]), folder: '~/repos/orders' });
  answers['/api/gcp/clone'] = { error: '~/repos/orders is there already.', folder: '~/repos/orders-2' };
  await gcp.download();
  assert.equal(gcp.shown(), 'repos');
  assert.equal(S.gcp.folder, '~/repos/orders-2');
  assert.match(S.gcp.folderErr, /there already.*free/);
});

test('progress comes by events, the newest last', () => {
  S.gcp = flow({ clone: clone({ seq: 5, progress: { phase: 'Downloading', percent: 40 } }) });
  gcp.takeClone(clone({ seq: 4, progress: { phase: 'Downloading', percent: 10 } }));
  assert.equal(S.gcp.clone.progress.percent, 40);
  gcp.takeClone(clone({ seq: 6, progress: { phase: 'Unpacking', percent: 1 } }));
  assert.equal(S.gcp.clone.progress.phase, 'Unpacking');
});

test('the window that asked opens the project, and another offers it', async () => {
  const done = clone({ seq: 9, state: 'done', found: [{ root: '/r/orders', rel: '.', path: '~/r/orders' }], root: '/r/orders' });
  answers['/api/gcp/open'] = { ok: true, key: 'orders' };
  S.gcp = flow({ clone: clone() });
  gcp.takeClone(done);
  await settle();
  assert.equal(posts('/api/gcp/open').length, 0, 'another window');
  S.gcp = flow({ clone: clone(), mine: 1 });
  gcp.takeClone(done);
  await settle();
  assert.deepEqual(posts('/api/gcp/open').map((c) => c.body), [{ root: '/r/orders', plain: false, project: 'acme-data-dev', location: 'europe-west2', name: 'orders' }]);
});

test('several projects, or none, wait for a choice', async () => {
  for (const found of [[{ root: '/r/a', rel: 'a' }, { root: '/r/b', rel: 'b' }], []]) {
    S.gcp = flow({ clone: clone(), mine: 1 });
    gcp.takeClone(clone({ seq: 9, state: 'done', found, root: '/r' }));
    await settle();
    assert.equal(posts('/api/gcp/open').length, 0);
    assert.equal(gcp.shown(), 'clone');
  }
});

test('a refused sign-in runs a step by its number, and tries again over the protocol asked for', async () => {
  S.gcp = flow({ clone: clone({ state: 'failed', kind: 'signin', other: 'SSH', steps: [{ text: 'x', command: 'gh auth login' }] }) });
  answers['/api/gcp/signin'] = { ok: true, term: 3 };
  await gcp.signIn(0);
  assert.deepEqual(posts('/api/gcp/signin')[0].body, { id: 1, step: 0, term: 0 });
  assert.equal(S.gcp.term, true, 'its terminal shows');
  assert.equal(S.termId, 3);
  S.setup = { running: 'git-signin', steps: [], seq: 1 };
  await gcp.signIn(0);
  assert.equal(posts('/api/gcp/signin').length, 1, 'one step at a time');
  answers['/api/gcp/clone'] = { clone: clone({ id: 2, protocol: 'SSH' }) };
  await gcp.again('SSH');
  assert.equal(posts('/api/gcp/clone')[0].body.protocol, 'SSH');
  assert.equal(S.gcp.clone.id, 2);
});

test('a cancelled download goes back to the list', () => {
  S.setup = { unfinished: false, steps: [], seq: 1 };
  S.gcp = flow({ clone: clone(), list: list([repo('orders')]) });
  gcp.takeClone(clone({ seq: 2, state: 'failed', kind: 'cancelled' }));
  assert.equal(gcp.shown(), 'repos');
  assert.match(S.flash, /cancelled/);
});

test('a cancelled download that left files behind says where', () => {
  S.setup = { unfinished: false, steps: [], seq: 1 };
  S.gcp = flow({ clone: clone(), list: list([repo('orders')]) });
  gcp.takeClone(clone({ seq: 2, state: 'failed', kind: 'cancelled', left: true, text: 'look in ~/repos/orders' }));
  assert.equal(gcp.shown(), 'clone');
  assert.match(S.gcp.clone.text, /look in/);
  assert.equal(S.flash, '');
});

test('the page a download opens on says that Dataform\'s branch was missing', async () => {
  const kept = {}, origSession = globalThis.sessionStorage, origLocation = globalThis.location;
  globalThis.sessionStorage = { getItem: (k) => kept[k] || null, setItem: (k, v) => { kept[k] = v; }, removeItem: (k) => { delete kept[k]; } };
  globalThis.location = { href: '', search: '' };
  try {
    answers['/api/gcp/open'] = { key: 'orders' };
    const done = { seq: 2, state: 'done', found: [{ root: 'r', rel: '.' }] };
    S.gcp = flow({ clone: clone(), mine: 1 });
    gcp.takeClone(clone(done));
    await settle();
    assert.match(location.href, /orders/);
    assert.deepEqual(Object.values(kept), []);
    S.gcp = flow({ clone: clone(), mine: 1 });
    gcp.takeClone(clone({ ...done, noBranch: 'dev' }));
    await settle();
    assert.match(Object.values(kept).join(), /no branch dev/);
  } finally { globalThis.sessionStorage = origSession; globalThis.location = origLocation; }
});

test('a project opened from it is asked where prod lives, once it compiles cleanly', async () => {
  S.mode = 'project';
  S.askProd = true;
  await askProdOnce({ hasGraph: false, errors: 1 });
  assert.equal(S.askProd, true, 'the Dataform CLI may still be missing');
  answers['/api/prod'] = { ask: true };
  await askProdOnce({ hasGraph: true, errors: 0 });
  assert.equal(S.overlay, 'prod');
  assert.equal(S.prod.after, 'open');
  Object.assign(S, { overlay: null, prod: null, askProd: true });
  await askProdOnce({ hasGraph: true, errors: 2 });
  assert.equal(S.askProd, false);
  assert.equal(S.overlay, null, 'its errors come first');
});
