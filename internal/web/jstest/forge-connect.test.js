import { test, beforeEach, afterEach } from 'node:test';
import assert from 'node:assert/strict';
import { S, handleKey, leaveOverlay } from '../assets/state.js';
import { F } from '../assets/forge.js';
import * as fc from '../assets/forge-connect.js';

const { C } = fc;
const origFetch = globalThis.fetch;
const origView = { mode: S.mode };
let posts; // what the page asked, [path, body]
let answers; // path → what the server says, or a function of the body

const wait = () => new Promise((r) => setTimeout(r, 5));

beforeEach(() => {
  posts = [];
  answers = {
    '/api/forge/hosts': { path: 'tokens.json', hosts: [{ host: 'github.com', kind: 'github', builtin: true }] },
    '/api/forge/hosts/found': [{ host: 'git.example.com', projects: 2 }],
    '/api/forge/hosts/detect': (b) => ({ state: 'ok', host: 'git.example.com', kind: b.kind || 'gitlab', tokenPage: 'https://git.example.com/tokens' }),
  };
  globalThis.fetch = async (url, init) => {
    const path = '/' + String(url).split('/').slice(1).join('/').replace(/^.*?api\//, 'api/');
    const body = init && init.body ? JSON.parse(init.body) : null;
    if (body) posts.push([path, body]);
    const key = body && path === '/api/forge/hosts' ? 'save' : path;
    const a = typeof answers[key] === 'function' ? await answers[key](body) : answers[key];
    return { ok: true, async text() { return JSON.stringify(a); } };
  };
  Object.assign(F, { v: null, hosts: null, found: [], who: {} });
});
afterEach(() => { fc.close(); globalThis.fetch = origFetch; S.mode = origView.mode; Object.assign(F, { v: null, hosts: null, found: [], who: {} }); });

test('a pasted URL is connected: what it runs, its token, who it signs in as', async () => {
  fc.open();
  await wait();
  assert.equal(S.overlay, 'forgeConnect');
  assert.deepEqual(fc.rows().map((r) => r.host), ['git.example.com', 'github.com']);
  fc.setQuery('https://git.example.com/g/r');
  fc.key('enter');
  assert.equal(C.phase, 'detecting');
  await wait();
  assert.deepEqual([C.phase, C.kind, C.tokenPage], ['token', 'gitlab', 'https://git.example.com/tokens']);

  answers.save = { state: 'ok', host: 'git.example.com', kind: 'gitlab', user: 'sam', hosts: { path: 't', hosts: [{ host: 'git.example.com', kind: 'gitlab', token: 'glpat…' }] } };
  C.token = 'glpat-x';
  fc.key('enter');
  await wait();
  assert.deepEqual([C.phase, C.user, C.token], ['done', 'sam', ''], 'and the token is forgotten');
  assert.deepEqual(posts.at(-1)[1], { host: 'git.example.com', kind: 'gitlab', token: 'glpat-x' });
  fc.key('enter');
  assert.equal(S.overlay, null);
});

test('a refused token is cleared; one the host didn\'t answer for is kept', async () => {
  fc.open({ host: 'git.example.com', kind: 'gitlab' });
  await wait();
  answers.save = { state: 'token', message: 'refused' };
  C.token = 'bad';
  await fc.save();
  assert.deepEqual([C.phase, C.token], ['token', '']);
  assert.match(C.err, /refused that token, so it wasn't saved.*read_api/);
  answers.save = { state: 'unreachable', message: 'couldn\'t reach git.example.com' };
  C.token = 'good';
  await fc.save();
  assert.deepEqual([C.phase, C.token], ['token', 'good']);
  assert.match(C.err, /enter tries again/);
});

test('a host that doesn\'t say what it runs asks the user; one that is down is tried again', async () => {
  answers['/api/forge/hosts/detect'] = (b) => (b.kind ? { state: 'ok', host: 'git.example.com', kind: b.kind, tokenPage: 't' } : { state: 'kind', host: 'git.example.com' });
  fc.open({ host: 'git.example.com' });
  await wait();
  assert.equal(C.phase, 'kind');
  fc.key('j');
  fc.key('enter');
  await wait();
  assert.deepEqual([C.phase, C.kind], ['token', 'github']);

  answers['/api/forge/hosts/detect'] = { state: 'unreachable', host: 'git.example.com', message: 'no answer in time' };
  fc.open({ host: 'git.example.com' });
  await wait();
  assert.deepEqual([C.phase, C.err], ['offline', 'no answer in time']);
  answers['/api/forge/hosts/detect'] = { state: 'ok', host: 'git.example.com', kind: 'gitlab', tokenPage: 't' };
  fc.key('enter');
  await wait();
  assert.equal(C.phase, 'token');
});

// A token over http can be read on the way, so it is asked about first.
test('a host that only speaks http is connected so only once the user agrees', async () => {
  answers['/api/forge/hosts/detect'] = (b) => (b.host.startsWith('http://')
    ? { state: 'ok', host: b.host, kind: 'gitlab', tokenPage: 't' } : { state: 'http', host: 'git.example.com' });
  fc.open({ host: 'git.example.com' });
  await wait();
  assert.equal(C.phase, 'http');
  fc.key('enter');
  await wait();
  assert.deepEqual([C.phase, C.host], ['token', 'http://git.example.com']);
});

test('esc goes back to the list, or closes when it opened on one host, and drops late answers', async () => {
  fc.open();
  fc.begin('git.example.com');
  fc.key('esc');
  assert.deepEqual([C.phase, S.overlay], ['hosts', 'forgeConnect']);
  await wait();
  assert.equal(C.phase, 'hosts', 'the host\'s answer came too late');
  fc.open({ host: 'git.example.com' });
  fc.key('esc');
  assert.equal(S.overlay, null);
});

// The Settings open from the project picker too, where no project is.
test('the dialog has the keys and ctrl+q closes it, without a project too', async () => {
  S.mode = 'picker';
  fc.open({ host: 'git.example.com', kind: 'gitlab' });
  await wait();
  C.token = 'secret';
  assert.equal(handleKey('q'), true);
  assert.equal(S.overlay, 'forgeConnect');
  leaveOverlay();
  assert.equal(S.overlay, null);
  assert.equal(C.token, '');
});

test('replacing a token lists only the hosts that have one', async () => {
  answers['/api/forge/hosts'].hosts.push({ host: 'gitlab.example.com', kind: 'gitlab', token: 'glpat…' });
  fc.open({ replace: true });
  await wait();
  assert.deepEqual(fc.rows().map((r) => r.host), ['gitlab.example.com']);
});
