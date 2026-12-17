// The connect dialog: the one place a git host is connected or its token
// replaced (ADR 0020). The status line's pill, Source Control, the
// palette's "Git: connect a host" and Settings › Git all open it, over
// whatever page is shown. Loaded the first time it opens (forge.js).

import { S, post, redraw, hooks } from './state.js';
import { openURL } from './log-tabs.js';
import { F, allHosts, hostOf, sameHost, loadHosts, ignoreHost } from './forge.js';

// C is the dialog. Its phase is one of
//   hosts        the list to pick a host from, or type one in
//   detecting    asking the host what it runs
//   offline      the host didn't answer
//   http         it only speaks http: the user says whether that will do
//   kind         the host didn't say: the user does
//   unsupported  it runs neither GitLab nor GitHub
//   token        the token's box
//   checking     asking the host who the token signs in as
//   done         it is connected
export const C = { phase: 'hosts' };

let seq = 0; // the answer waited for: a later step drops it

const fresh = () => ({
  phase: 'hosts', query: '', cursor: 0, err: '', replace: false,
  // direct says it opened on one host: esc closes rather than lists.
  direct: false,
  typed: '', host: '', kind: '', tokenPage: '', token: '', user: '',
});

// open shows the dialog: on a host ({ host, kind }, or { typed } as the
// user typed it), else on the list, only of those with a token with
// { replace }.
export function open({ host, kind, typed, replace } = {}) {
  seq++;
  Object.assign(C, fresh(), { replace: !!replace });
  S.overlay = 'forgeConnect';
  loadHosts();
  if (host || typed) { C.direct = true; begin(typed || host, kind); }
  redraw();
}

export function close() {
  seq++;
  Object.assign(C, fresh()); // the token typed goes too
  if (S.overlay === 'forgeConnect') S.overlay = null;
  redraw();
}

// back is esc: to the list, or out of the dialog from there.
export function back() {
  if (C.phase === 'hosts' || C.phase === 'done' || C.direct) { close(); return; }
  if (C.phase === 'unsupported') { C.phase = 'kind'; redraw(); return; }
  seq++;
  Object.assign(C, fresh(), { replace: C.replace });
  redraw();
}

// ---- the list ----

// rows are the hosts the query matches, and one to connect the host typed
// when it isn't among them.
export function rows() {
  const q = C.query.trim().toLowerCase();
  const typed = hostOf(q);
  const all = allHosts().filter((h) => !C.replace || h.token);
  const out = all.filter((h) => !q || h.host.includes(q) || (typed && sameHost(h.host, typed)));
  if (typed && !C.replace && !all.some((h) => sameHost(h.host, typed))) out.push({ host: typed, typed: C.query.trim() });
  return out;
}

export function setQuery(q) { C.query = q; C.cursor = 0; C.err = ''; redraw(); }

export function move(n) {
  const len = C.phase === 'kind' ? kinds.length : rows().length;
  C.cursor = Math.max(0, Math.min(C.cursor + n, len - 1));
  redraw();
}

export function pick(i = C.cursor) {
  const r = rows()[i];
  if (!r) { C.err = C.query.trim() ? 'that isn\'t a host or a repository\'s URL' : ''; redraw(); return; }
  begin(r.typed || r.host, r.kind);
}

// ---- a host ----

// begin asks what the host typed runs, unless kind says, then for a token.
export async function begin(typed, kind) {
  const mine = ++seq;
  Object.assign(C, { phase: 'detecting', typed, host: hostOf(typed) || typed, kind: kind || '', cursor: 0, err: '', token: '', user: '' });
  redraw();
  let r;
  try { r = await post('/api/forge/hosts/detect', { host: typed, kind: kind || '' }); } catch (e) { r = { state: 'error', message: e.message }; }
  if (mine !== seq) return;
  if (r.host) C.host = r.host;
  switch (r.state) {
    case 'ok': Object.assign(C, { phase: 'token', kind: r.kind, tokenPage: r.tokenPage }); break;
    case 'kind': C.phase = 'kind'; break;
    case 'http': C.phase = 'http'; break;
    case 'host': Object.assign(C, fresh(), { query: typed, err: r.message }); break;
    default: Object.assign(C, { phase: 'offline', err: (r.message || '').replace(/^couldn't reach [^ ]+: /, '') });
  }
  redraw();
}

export const retry = () => begin(C.typed, C.kind);

// overHTTP connects a host that only speaks http, as the user agreed to.
export const overHTTP = () => begin('http://' + C.host, C.kind);

// kinds are what the user can say a host runs.
export const kinds = [['gitlab', 'GitLab'], ['github', 'GitHub Enterprise'], ['', 'something else']];

export function pickKind(i = C.cursor) {
  const [k] = kinds[i];
  if (k) { begin(C.typed, k); return; }
  C.phase = 'unsupported';
  redraw();
}

// wrongKind is the user correcting what the host was taken for.
export function wrongKind() { Object.assign(C, { phase: 'kind', kind: '', cursor: 0, err: '', token: '' }); redraw(); }

// offered says this branch's remote is on the host, which xf offers until
// told not to.
export const offered = () => !!F.v && F.v.state === 'unknown' && sameHost(F.v.host, C.host);

export function ignore() { const host = C.host; close(); ignoreHost(host); }

// ---- its token ----

export const scope = () => (C.kind === 'github' ? 'repo' : 'read_api');

// envWins names the variable whose token xf uses for the host whatever is
// saved, '' for none.
export function envWins() {
  const h = allHosts().find((x) => sameHost(x.host, C.host));
  return h && h.builtin && h.from && h.from !== 'file' ? h.from : '';
}

export function openTokenPage() { openURL(C.tokenPage, C.host + '\'s token page'); }

// save connects the host: it is saved once it takes the token.
export async function save() {
  if (C.phase !== 'token') return;
  if (!C.token.trim()) { C.err = 'paste a token first'; redraw(); return; }
  const mine = ++seq;
  Object.assign(C, { phase: 'checking', err: '' });
  redraw();
  let r;
  try { r = await post('/api/forge/hosts', { host: C.host, kind: C.kind, token: C.token }); } catch (e) { r = { state: 'error', message: e.message }; }
  // Closed while the host was asked, it is connected all the same.
  if (r.state === 'ok') {
    F.hosts = r.hosts;
    F.who[r.host] = { state: 'ok', user: r.user, at: Date.now() };
  }
  if (mine !== seq) { redraw(); return; }
  if (r.state === 'ok') Object.assign(C, { phase: 'done', host: r.host, user: r.user, token: '' });
  else if (r.state === 'token') Object.assign(C, { phase: 'token', token: '', err: C.host + ' refused that token, so it wasn\'t saved. Check that it has ' + scope() + ' and hasn\'t expired.' });
  else Object.assign(C, { phase: 'token', err: (r.message || 'the host didn\'t answer') + '. The token wasn\'t saved: enter tries again.' });
  redraw();
}

// outcome is what connecting the host came to for this branch, '' when
// the branch isn't on it.
export function outcome() {
  const v = F.v;
  if (!v || !v.host || !sameHost(v.host, C.host)) return '';
  const word = C.kind === 'github' ? 'pull request' : 'merge request';
  if (v.checking || v.state === 'unknown' || v.state === 'connect') return 'looking for ' + v.branch + '\'s ' + word + '…';
  if (v.state !== 'ok') return v.error || '';
  if (v.mr) return v.branch + '\'s ' + word + ' is ' + (C.kind === 'github' ? '#' : '!') + v.mr.number + ' ' + v.mr.title;
  return v.branch + ' has no ' + word + ' yet';
}

// ---- keys ----

// key takes every key while the dialog is open but those its boxes type.
export function key(k) {
  if (k === 'esc' || k === 'ctrl+c') { if (k === 'esc') back(); else close(); return true; }
  switch (C.phase) {
    case 'hosts':
      if (k === 'down') move(1); else if (k === 'up') move(-1); else if (k === 'enter') pick();
      break;
    case 'kind':
      if (k === 'down' || k === 'j') move(1); else if (k === 'up' || k === 'k') move(-1); else if (k === 'enter') pickKind();
      break;
    case 'http': if (k === 'enter') overHTTP(); break;
    case 'offline': if (k === 'enter') retry(); break;
    case 'token': if (k === 'enter') save(); else if (k === 'ctrl+o') openTokenPage(); break;
    case 'done': if (k === 'enter') close(); break;
  }
  return true;
}

hooks.forgeConnectKey = key;
hooks.forgeConnectClose = close;
