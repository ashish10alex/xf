// The branch's merge request and its last pipeline, on GitLab or GitHub
// (ADR 0020): the status line's pill, the region docked at the bottom of Source
// Control, the palette's commands and Create MR. The server asks the host
// and sends what it found as the "forge" event; the page asks it to ask
// again on focus and on Refresh MR. Settings › Git lists the hosts and
// their tokens, and the connect dialog (forge-connect.js) adds one.

import { S, get, post, redraw, hooks, copy, say } from './state.js';
import { openURL } from './log-tabs.js';

export const F = {
  v: null,       // forgeView from the server
  // ask is Create MR's question, while it shows: push first?
  ask: null,
  open: {},      // a stage's or trigger job's row key → open, when toggled
  hosts: null,   // the hosts xf knows: hostsView
  hostsError: '',
  found: [],     // the hosts the user's projects push to: {host, projects}
  // who is what a host last said of its token, by the host's name:
  // {state, user, message, at}.
  who: {},
};

// ---- reading ----

export async function load() {
  if (S.mode !== 'project') return;
  try { F.v = await get('/api/forge'); } catch { /* the event comes */ }
  redraw();
}

// check asks the server to ask the host again; soft only when its answer
// is old.
export function check(soft) {
  if (S.mode !== 'project') return;
  post('/api/forge/check', { soft: !!soft }).catch(() => {});
}

// on says the section has something to show.
export const on = () => !!(F.v && F.v.state && F.v.state !== 'off');

const github = () => !!(F.v && F.v.kind === 'github');
// site is the host's product name when known, '' otherwise.
export const site = () => (on() && F.v.kind ? kindName(F.v.kind) : '');
export const kindName = (k) => (k === 'github' ? 'GitHub' : 'GitLab');
// word is what the host calls a merge request, short and long.
export const word = () => (github() ? 'PR' : 'MR');
export const longWord = () => (github() ? 'pull request' : 'merge request');
export const sigil = () => (github() ? '#' : '!');
export const mrName = (m) => sigil() + m.number;

// shownTitle is a merge request's title as its row says it: a draft's
// without the "Draft:" (or [Draft], (Draft), WIP:) its draft pill says.
export const shownTitle = (m) => (m.draft ? m.title.replace(/^\s*(?:\[draft\]|\(draft\)|draft:|wip:)[\s:]*/i, '') || m.title : m.title);
const hostName = () => (F.v && F.v.host) || 'the host';
// unconnected says the branch's host has no token yet: "unknown" is a host
// xf only has from the remote, "connect" one it knows.
export const unconnected = () => !!F.v && (F.v.state === 'unknown' || F.v.state === 'connect');

export const going = (s) => s === 'pending' || s === 'running';
export const statusIcon = { pending: '●', running: '●', success: '✓', failed: '✗', canceled: '⊘', skipped: '»', manual: '▶' };
export const statusTone = { pending: 'warn', running: 'warn', success: 'ok', failed: 'error', canceled: 'dim', skipped: 'dim', manual: 'warn' };

// openMR is the open merge request, or the branch's last one.
const mr = () => (F.v && F.v.state === 'ok' ? F.v.mr : null);
const openOne = () => { const m = mr(); return m && m.state === 'open' ? m : null; };
const onBase = () => !!(F.v && F.v.branch && F.v.branch === F.v.base);

// ago is how long ago ms was, in words.
export function ago(ms) {
  if (!ms) return 'never';
  const s = Math.max(0, Math.round((Date.now() - ms) / 1000));
  if (s < 60) return s + ' s ago';
  if (s < 3600) return Math.round(s / 60) + ' min ago';
  if (s < 48 * 3600) return Math.round(s / 3600) + ' h ago';
  return Math.round(s / 86400) + ' d ago';
}

// ---- the pill ----

// pill is the status line's: {text, tone, title, stale, run}, or null
// for nothing to show.
export function pill() {
  const v = F.v;
  if (!on()) return null;
  const where = v.host + (v.path ? '/' + v.path : '');
  switch (v.state) {
    case 'unknown': case 'connect':
      return { text: '⚿ connect ' + v.host, tone: 'ask', title: 'connect ' + v.host + ' to see this branch\'s ' + longWord() + ' and pipeline here', run: connectThis };
    case 'token':
      return { text: '⚿ token', tone: 'warn', title: v.host + ' refused the token\nclick: replace it', run: connectThis };
    case 'error':
      return { text: '⚠ ' + word(), tone: 'warn', title: v.error + '\nclick: Source Control', run: showSection };
  }
  const m = v.mr;
  const p = v.pipeline;
  const stale = v.stale ? '\ncouldn\'t reach ' + v.host + ' · last checked ' + ago(v.checkedAt) : '';
  if (!m || m.state !== 'open' && !p) {
    if (onBase()) return null;
    if (m) return { text: mrName(m) + ' ' + m.state, tone: 'dim', stale: v.stale, title: mrName(m) + ' ' + m.title + ' (' + m.state + ')' + stale + '\nclick: Source Control', run: showSection };
    return { text: '+ ' + word(), tone: 'dim', stale: v.stale, title: 'no ' + longWord() + ' for ' + v.branch + ' on ' + where + stale + '\nclick: create one into ' + v.base, run: () => create(false) };
  }
  let text = mrName(m);
  let tone = 'dim';
  if (p) { text += ' ' + statusIcon[p.status]; tone = statusTone[p.status] || 'dim'; }
  if (m.state !== 'open') text += ' ' + m.state;
  else if (m.draft) text += ' draft';
  const title = [mrName(m) + ' ' + m.title, p ? 'pipeline ' + p.status : 'no pipeline', stale.trim(), 'click: Source Control'].filter(Boolean).join('\n');
  return { text, tone, stale: v.stale, title, run: showSection, going: p && going(p.status) };
}

// showSection shows Source Control at the merge request's section.
export function showSection() {
  if (hooks.scmShowMR) hooks.scmShowMR();
  check(true);
  redraw();
}

export function openHosts() {
  if (hooks.openSettings) hooks.openSettings();
  if (hooks.settingsShowAll) hooks.settingsShowAll();
  const started = Date.now();
  const go = () => {
    const el = document.getElementById('set-git-hosts') || document.getElementById('set-sec-git');
    if (el) el.scrollIntoView({ block: 'start' });
    else if (Date.now() - started < 3000) setTimeout(go, 100);
  };
  setTimeout(go, 100);
}

// connect opens the dialog that connects a host, loaded the first time
// (forge-connect.js, whose open takes the options).
export async function connect(opts) {
  let m;
  try { [m] = await Promise.all([import('./forge-connect.js'), import('./forge-connect-view.js')]); } catch (e) { say('can\'t open the connect dialog: ' + e.message); redraw(); return; }
  m.open(opts);
}

// connectThis connects the host the branch is on.
export const connectThis = () => connect({ host: F.v.host, kind: F.v.kind });

// ---- acting ----

const notConnected = () => { say(hostName() + ' isn\'t connected yet: m in Source Control connects it'); };

export function openMR() {
  const m = mr();
  if (unconnected()) { notConnected(); return; }
  if (!on()) { say('no merge request here: the branch\'s remote isn\'t on a host xf knows (Settings › Git)'); return; }
  if (!m) { say('no ' + longWord() + ' for ' + (F.v.branch || 'this branch') + ': m creates one'); return; }
  openURL(m.url, mrName(m));
}

export function openPipeline() {
  const p = F.v && F.v.state === 'ok' ? F.v.pipeline : null;
  if (unconnected()) { notConnected(); return; }
  if (!p) { say(on() ? 'no pipeline for ' + (F.v.branch || 'this branch') + ' on ' + hostName() : 'no pipeline: the branch\'s remote isn\'t on a host xf knows'); return; }
  openURL(p.url, 'the pipeline');
}

export function copyLink() {
  const m = mr();
  if (!m) { say('no ' + (on() ? longWord() : 'merge request') + ' to copy'); return; }
  copy(m.url, 'copied ' + m.url);
}

export function refresh() {
  if (!on()) { say('no merge request here: the branch\'s remote isn\'t on a host xf knows (Settings › Git)'); load(); return; }
  if (unconnected()) { notConnected(); return; }
  check(false);
  say('asking ' + hostName() + ' again');
}

const isLibrary = (file) => /^\/|^[A-Za-z]:[\\/]/.test(file || '');

function activeFile() {
  const f = (hooks.sourceFile && hooks.sourceFile()) || (S.view && S.view.file) || '';
  return f && !isLibrary(f) ? f : '';
}

// openFileInRemote opens file (default: the open file) on the repository's
// GitHub or GitLab host.
export async function openFileInRemote(file) {
  const target = file !== undefined ? file : activeFile();
  if (!target) { say('no file to open'); return; }
  if (isLibrary(target)) { say('file is outside the project'); return; }
  const q = new URLSearchParams({ file: target });
  let r;
  try { r = await get('/api/forge/file?' + q.toString()); } catch (e) { say(e.message); return; }
  if (r.url) {
    openURL(r.url, target);
    if (r.message) say(r.message);
    return;
  }
  say(r.message || 'no remote host configured for this repository');
}

// create is Create MR: the host's page for a new merge request, once the
// branch is pushed; skip opens it without pushing.
export async function create(skip) {
  if (unconnected()) { connectThis(); return; }
  let r;
  try { r = await post('/api/forge/create', { skip: !!skip }); } catch (e) { say(e.message); return; }
  if (r.push) {
    F.ask = r;
    showSection();
    return;
  }
  F.ask = null;
  if (r.url) {
    openURL(r.url, r.exists ? mrName(mr()) : 'the new ' + longWord() + ' page');
    if (r.message) say(r.message);
    // The new one shows once it is made: ask again when the page is back.
    return;
  }
  say(r.message || 'can\'t create one here');
}

// askKey answers Create MR's question: y pushes then opens, s opens
// without pushing, anything else keeps things as they are.
export async function askKey(k) {
  if (!F.ask) return false;
  F.ask = null;
  if (k === 'y' || k === 'enter') {
    const ok = hooks.scmPush ? await hooks.scmPush() : false;
    if (ok) create(true);
    return true;
  }
  if (k === 's') { create(true); return true; }
  say('kept');
  return true;
}

// useTarget makes the merge request's target the base, as b does.
export async function useTarget() {
  const m = openOne();
  if (!m) return;
  try {
    const r = await post('/api/base', { name: m.target });
    say(r.message || 'R, I and C compare with ' + m.target + ' now');
  } catch (e) { say(e.message); }
}

// ---- the section's rows (Source Control lists them: scm.js) ----

// rows are the section's rows below its header: kind 'mr' the merge
// request, 'mrnote' a line about it, 'mrbase' the target ≠ base hint,
// 'mrcreate' Create MR (or connecting the host it would be on), 'pipe' the pipeline, 'stage' and 'job', each
// with its depth: 1 for the stages and jobs of a pipeline a trigger job
// started, and so on.
export function rows() {
  const v = F.v;
  const out = [];
  const note = (key, text, tone, more) => out.push({ key: 'f:' + key, kind: 'mrnote', text, tone: tone || 'dim', ...more });
  if (F.ask) out.push({ key: 'f:ask', kind: 'mrask', ask: F.ask });
  if (unconnected()) {
    note('why', 'this branch\'s ' + longWord() + ' and pipeline can show here', 'dim', { wrap: true });
    out.push({ key: 'f:hosts', kind: 'mrcreate', sign: '⚿', text: 'connect ' + v.host, run: connectThis });
    if (v.state === 'unknown') out.push({ key: 'f:ignore', kind: 'mrcreate', sign: '', keyless: true, tone: 'dim', text: 'don\'t ask for this host', run: () => ignoreHost(v.host) });
    return out;
  }
  if (v.state === 'token') {
    out.push({ key: 'f:hosts', kind: 'mrcreate', sign: '⚿', text: v.host + ' refused the token: replace it', run: connectThis, tone: 'warn' });
    return out;
  }
  if (v.state === 'error') {
    note('err', v.error, 'error');
    return out;
  }
  if (v.stale) note('stale', 'couldn\'t reach ' + v.host + ' · last checked ' + ago(v.checkedAt), 'warn');
  const m = v.mr;
  if (!m || m.state !== 'open') {
    if (!onBase()) out.push({ key: 'f:create', kind: 'mrcreate', text: 'create ' + longWord() + ' into ' + v.base, run: () => create(false) });
    else note('base', v.branch + ' is the base: switch to a branch to merge');
  }
  if (m) {
    out.push({ key: 'f:mr', kind: 'mr', mr: m });
    if (m.state === 'open') {
      if (m.target !== v.base) out.push({ key: 'f:base', kind: 'mrbase', target: m.target, base: v.base });
      const bits = [];
      bits.push(m.approvals + (m.required ? '/' + m.required : '') + ' approval' + (m.approvals === 1 && !m.required ? '' : 's'));
      if (m.unresolved >= 0) bits.push(m.unresolved + ' unresolved');
      note('rev', bits.join(' · '));
      for (const [i, b] of (m.blockers || []).entries()) note('block' + i, '⚠ ' + b, 'warn');
    }
  }
  const p = v.pipeline;
  if (!p) { note('nopipe', v.checking && !v.checkedAt ? 'asking ' + v.host + '…' : 'no pipeline'); return out; }
  out.push({ key: 'f:pipe', kind: 'pipe', p });
  addStages(out, p, 'f:st:', 0);
  return out;
}

// isOpen says the stage or trigger job at row key k shows what is in it:
// as toggled, else while it runs or once it failed.
const isOpen = (k, status) => (F.open[k] !== undefined ? F.open[k] : status === 'failed' || going(status));

// addStages adds pipeline p's stages, each open one's jobs below it; a
// trigger job opens like a stage, to the pipeline it started.
function addStages(out, p, prefix, depth) {
  for (const s of p.stages || []) {
    const k = prefix + s.name;
    const open = isOpen(k, s.status);
    out.push({ key: k, kind: 'stage', stage: s, open, depth });
    if (!open) continue;
    for (const [i, j] of (s.jobs || []).entries()) {
      const jk = k + ':' + i;
      const d = j.downstream;
      const jopen = !!d && isOpen(jk, j.status);
      out.push({ key: jk, kind: 'job', job: j, depth, down: !!d, open: jopen });
      if (jopen) addStages(out, d, jk + '>', depth + 1);
    }
  }
}

// opens says enter on row r opens or closes it, not a page.
const opens = (r) => !!r && (r.kind === 'stage' || (r.kind === 'job' && r.down));

export const isRow = (r) => !!r && r.key.startsWith('f:');

// act is enter (or a click) on one of the section's rows.
export function act(r) {
  switch (r.kind) {
    case 'mr': openURL(r.mr.url, mrName(r.mr)); return;
    case 'mrbase': useTarget(); return;
    case 'mrcreate': r.run(); return;
    case 'pipe': openPipeline(); return;
    case 'stage': case 'job':
      if (opens(r)) { F.open[r.key] = !r.open; redraw(); return; }
      openURL(r.job.url, r.job.name); return;
  }
}

// key is a key of Source Control's that the section takes: its question,
// o, O and m.
export function key(k, r) {
  if (F.ask) { askKey(k); return true; }
  switch (k) {
    case 'o':
      if (!isRow(r)) return false;
      if (r.kind === 'job') openURL(r.job.url, r.job.name);
      else if (r.kind === 'pipe') act(r);
      else openMR();
      return true;
    case 'O': openPipeline(); return true;
    case 'm': if (!on()) return false; if (F.v.state === 'token') connectThis(); else if (openOne()) say(mrName(openOne()) + ' is open: o opens it'); else create(false); return true;
    case 'enter': if (!isRow(r) || r.kind === 'mrnote') return false; act(r); return true;
    case 'l': case 'right': if (opens(r) && !r.open) { act(r); return true; } return false;
    case 'h': case 'left': if (opens(r) && r.open) { act(r); return true; } return false;
  }
  return false;
}

// ---- the palette ----

function commands() {
  const out = [];
  const file = activeFile();
  const git = !!(S.caps && S.caps.branches);
  if (on() && !unconnected()) {
    const w = word();
    if (!openOne() && !onBase()) out.push(['Git: create ' + w, '', () => create(false)]);
    if (mr()) {
      out.push(['Git: open ' + w, '', openMR]);
      out.push(['Git: copy ' + w + ' link', '', copyLink]);
    }
    out.push(['Git: open last pipeline', '', openPipeline]);
    out.push(['Git: refresh ' + w, '', refresh]);
  }
  if (file && (on() || git)) out.push(['Git: open file on remote' + (site() ? ' (' + site() + ')' : ''), '', () => openFileInRemote(), on() ? F.v.host : undefined]);
  if (on() || git) {
    out.push(['Git: connect a host', '', () => connect(), unconnected() ? F.v.host + ' isn\'t connected' : 'GitLab or GitHub']);
    out.push(['Git: replace a host\'s token', '', () => connect({ replace: true }), on() && F.v.state === 'token' ? F.v.host + ' refused it' : '']);
    out.push(['Git: hosts and tokens (Settings › Git)', '', openHosts]);
  }
  return out;
}

// ---- the hosts (Settings › Git and the connect dialog list them) ----

// bare is a host's name as it is compared: an entry may keep its http://.
const bare = (h) => (h || '').toLowerCase().replace(/^https?:\/\//, '');
export const sameHost = (a, b) => bare(a) === bare(b);

// hostOf is the host in what the user typed or pasted (a host, a page's
// address, a repository's URL), '' for none. It is to show: the server
// reads what was typed itself, SSH's aliases too (forge.HostName).
export function hostOf(text) {
  const t = (text || '').trim().toLowerCase();
  const url = /^[a-z][a-z+.-]*:\/\/(?:[^@/\s]*@)?([a-z0-9][\w.-]*)(:\d+)?(?:[/?#]|$)/.exec(t);
  if (url) return url[1] + (t.startsWith('http') ? url[2] || '' : '');
  const scp = /^[\w.-]+@([a-z0-9][\w.-]*):/.exec(t);
  if (scp) return scp[1];
  const name = /^((?:[a-z0-9][\w-]*\.)+[a-z0-9][\w-]*(?::\d+)?)(?:\/\S*)?$/.exec(t);
  return name ? name[1] : '';
}

const isHere = (h) => on() && sameHost(F.v.host, h.host);

// allHosts are the hosts xf knows and those the projects push to: first
// the ones to connect (this project's, then by how many use it), then the
// connected, then the rest.
export function allHosts() {
  const out = ((F.hosts && F.hosts.hosts) || []).map((h) => ({ ...h, projects: 0 }));
  const add = (host, projects) => {
    const h = out.find((x) => sameHost(x.host, host));
    if (h) h.projects = Math.max(h.projects, projects);
    else out.push({ host, kind: '', token: '', from: '', projects });
  };
  for (const f of F.found) add(f.host, f.projects);
  if (on()) add(F.v.host, 1);
  const rank = (h) => (h.token ? 2 : h.projects ? (isHere(h) ? 0 : 1) : 3);
  return out.map((h, i) => [h, i]).sort(([a, i], [b, j]) => rank(a) - rank(b) || b.projects - a.projects || i - j).map(([h]) => h);
}

const usedBy = (h) => (isHere(h) && h.projects < 2 ? 'this project\'s host' : h.projects ? 'used by ' + h.projects + ' of your projects' : '');

// hostStatus is how host h stands: { text, tone }.
export function hostStatus(h) {
  const used = usedBy(h);
  const and = used ? ' · ' + used : '';
  if (!h.token) return { text: 'not connected' + and, tone: 'dim' };
  const w = F.who[h.host];
  switch (w && w.state) {
    case 'ok': return { text: '✓ signed in as ' + w.user + and, tone: 'ok' };
    case 'token': return { text: 'refused the token: replace it' + and, tone: 'error' };
    case 'unreachable': return { text: 'couldn\'t reach it: is your VPN on?' + and, tone: 'warn' };
    case 'error': return { text: w.message + and, tone: 'warn' };
    case 'checking': return { text: 'checking the token…' + and, tone: 'dim' };
  }
  return { text: 'has a token' + and, tone: 'dim' };
}

// hostWords are what the hosts list is about, which a search of the
// Settings finds it by.
const hostWords = 'git hosting hosts tokens gitlab github merge requests pipelines connect';

// hostsMatching are the hosts a search of the Settings shows, q
// lowercase: all of them when q is empty or in hostWords (e.g. "git
// hosting", "token"), else those whose name or kind has q; null when
// none does, and the list stays hidden.
export function hostsMatching(q) {
  const hs = allHosts();
  if (!q || hostWords.includes(q)) return hs;
  const m = hs.filter((h) => (h.host + ' ' + h.kind).toLowerCase().includes(q));
  return m.length ? m : null;
}

// loadHosts reads the hosts, and those the projects push to, which takes
// git longer.
export async function loadHosts() {
  get('/api/forge/hosts/found').then((l) => { F.found = l || []; redraw(); }, () => { /* only the known ones list */ });
  try {
    F.hosts = await get('/api/forge/hosts');
    F.hostsError = F.hosts.error || '';
  } catch (e) { F.hostsError = e.message; }
  redraw();
}

// checkHosts asks each host with a token who it signs in as, unless it
// said so in the last whoFor.
const whoFor = 5 * 60 * 1000;
export function checkHosts() {
  for (const h of (F.hosts && F.hosts.hosts) || []) {
    const w = F.who[h.host];
    if (!h.token || (w && (w.state === 'checking' || (w.state === 'ok' && Date.now() - w.at < whoFor)))) continue;
    const mine = F.who[h.host] = { state: 'checking', at: Date.now() };
    const done = (r) => { if (F.who[h.host] === mine) F.who[h.host] = { ...r, at: Date.now() }; redraw(); };
    post('/api/forge/hosts/test', { host: h.host }).then(done, (e) => done({ state: 'error', message: e.message }));
  }
  redraw();
}

async function changeHost(path, host) {
  try {
    F.hosts = await post(path, { host });
    F.hostsError = '';
    delete F.who[host];
    return true;
  } catch (e) { F.hostsError = e.message; say(e.message); return false; } finally { redraw(); }
}

export const deleteHost = (h) => changeHost('/api/forge/hosts/delete', h.host);

// ignoreHost stops xf offering to connect the host.
export async function ignoreHost(host) {
  if (!await changeHost('/api/forge/hosts/ignore', host)) return;
  F.found = F.found.filter((f) => !sameHost(f.host, host));
  say('xf won\'t ask about ' + host + ' again: the palette\'s "Git: connect a host" still connects it');
  redraw();
}

// ---- wiring ----

hooks.forgeEvent = (v) => { F.v = v; redraw(); };
hooks.forgeStart = () => { F.v = null; F.ask = null; load(); };
hooks.forgeCommands = commands;
hooks.openFileInRemote = openFileInRemote;
hooks.remoteSite = () => site() || (S.caps && S.caps.branches ? 'Remote' : '');
window.addEventListener('focus', () => check(true));
