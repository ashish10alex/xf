// From Google Cloud (ADR 0058): open a Dataform repository on a computer that
// has no copy of it. What this computer needs first, then the repositories of
// a Google Cloud project, then the download, which the server does
// (fromgcp.go). S.gcp is its state, null while the projects show.

import { S, carry, get, goToProject, hooks, post, projectURL, redraw, say, takeSetup } from './state.js';
import { showStepTerm } from './errors-tab.js';

// setupKey names the projects page's own setup list and terminal to the
// server, in place of a project's key.
export const setupKey = 'google-cloud/setup';

// begin starts it, or takes up a download a reloaded page left going.
export async function begin() {
  const g = S.gcp = { step: 'setup', input: '', typed: false, suggested: [], listing: false, list: null, filter: '', cursor: 0, folder: '', folderErr: '',
    clone: null, mine: 0, starting: false, opening: '', err: '', term: false };
  S.key = setupKey;
  S.caps = {};
  S.setup = null;
  S.terms = [];
  S.termId = 0;
  S.flash = '';
  if (location.search !== '?from=google-cloud') history.replaceState(null, '', '/?from=google-cloud');
  document.title = 'xf · From Google Cloud';
  redraw();
  try {
    const s = await get('/api/gcp/clone');
    if (S.gcp !== g) return;
    S.caps = { terminal: s.terminal };
    takeClone(s.clone);
    redraw();
    await checkSetup();
    // Nothing to do here: straight to the repositories.
    if (S.gcp === g && g.step === 'setup' && ready()) toRepos();
  } catch (e) { if (S.gcp === g) g.err = e.message; }
  redraw();
}

// leave goes back to the projects.
export function leave() {
  S.gcp = null;
  S.key = '';
  S.caps = {};
  S.setup = null;
  S.terms = [];
  location.href = '/'; // the list may have a new project
}

// back is esc and the Back button: one screen back, or the terminal hidden.
export function back() {
  const g = S.gcp;
  if (!g) return;
  g.err = '';
  if (g.term) g.term = false;
  else if (shown() === 'clone') {
    if (g.clone && g.clone.state === 'running') { leave(); return; } // it goes on
    clearClone();
  } else leave();
  redraw();
}

// shown is the screen: setup, repos or clone.
export const shown = () => (S.gcp.clone && S.gcp.clone.state ? 'clone' : S.gcp.step);

// ---- setup ----

export const ready = () => !!S.setup && !S.setup.unfinished;

export async function checkSetup() {
  const v = await get('/api/setup');
  if (S.gcp) { takeSetup(v); redraw(); }
}

export function toRepos() {
  const g = S.gcp;
  openRepos(g);
  g.term = false;
  g.err = '';
  redraw();
}

// ---- the repositories ----

// openRepos shows them, and asks which projects to suggest: only now, as there
// are none before the sign-in that the setup steps may have just made.
function openRepos(g) {
  g.step = 'repos';
  get('/api/gcp/projects').then((r) => { if (S.gcp === g) suggest(r.projects); }).catch(() => {});
}

// suggest takes the projects to suggest: the first goes in the box, which
// says where it is from, unless something is there or was typed.
export function suggest(projects) {
  const g = S.gcp;
  if (!g) return;
  g.suggested = projects || [];
  if (!g.typed && !g.input && g.suggested[0]) g.input = g.suggested[0].id;
  redraw();
}

export function typeProject(v) { S.gcp.input = v; S.gcp.typed = true; }

// projectNote says where the project in the box is from, '' when typed.
export function projectNote(g) {
  const s = g.suggested.find((x) => x.id === g.input.trim());
  return s ? s.from : '';
}

let listSeq = 0;
export async function listRepos(project) {
  const g = S.gcp;
  if (project !== undefined) g.input = project;
  const seq = ++listSeq;
  const was = selected(g);
  Object.assign(g, { listing: true, err: '', folderErr: '' });
  redraw();
  try {
    const list = await post('/api/gcp/repos', { project: g.input.trim() });
    if (seq !== listSeq || S.gcp !== g) return;
    const same = !!was && g.list && g.list.project === list.project;
    g.list = list;
    if (!same) g.filter = '';
    const at = same ? rows(g).findIndex((r) => r.name === was.name && r.location === was.location) : rows(g).findIndex((r) => r.git);
    select(Math.max(at, 0));
  } catch (e) {
    if (seq === listSeq) g.err = e.message;
  }
  if (seq === listSeq) g.listing = false;
  redraw();
}

// rows are the repositories the filter keeps.
export function rows(g) {
  const words = g.filter.toLowerCase().split(/\s+/).filter(Boolean);
  const all = (g.list && g.list.repos) || [];
  return words.length ? all.filter((r) => words.every((w) => `${r.name} ${r.displayName || ''} ${r.location} ${r.git || ''}`.toLowerCase().includes(w))) : all;
}

export const selected = (g) => rows(g)[g.cursor] || null;

export function filterRepos(v) { S.gcp.filter = v; select(0); }

// select puts the cursor on row i, with the folder the server suggests.
export function select(i) {
  const g = S.gcp;
  g.cursor = Math.max(0, Math.min(i, rows(g).length - 1));
  const r = selected(g);
  g.folder = (r && r.folder) || '';
  g.folderErr = '';
  redraw();
}

// repoKey is the list's keys: false for one it leaves to the browser.
export function repoKey(k) {
  const g = S.gcp;
  const r = selected(g);
  switch (k) {
    case 'down': select(g.cursor + 1); return true;
    case 'up': select(g.cursor - 1); return true;
    case 'home': select(0); return true;
    case 'end': select(rows(g).length - 1); return true;
    case 'enter':
      if (!r) return true;
      if (r.known && r.known.length) openProject(r.known[0].root);
      else if (r.git) download();
      return true;
  }
  return false;
}

const ref = (r, project) => ({ project, location: r.location, name: r.name });

// ---- the download ----

// download asks for the selected repository. A second press while the first is
// asked for does nothing, and the server runs one at a time.
export const download = () => start({ ...ref(selected(S.gcp), S.gcp.list.project), folder: S.gcp.folder });

// again tries the download that failed again, over protocol when given.
export function again(protocol) {
  const c = S.gcp.clone;
  return start({ project: c.project, location: c.location, name: c.name, folder: c.folder, protocol: protocol || c.protocol });
}

async function start(req) {
  const g = S.gcp;
  if (g.starting) return;
  Object.assign(g, { starting: true, err: '', folderErr: '' });
  redraw();
  try {
    const r = await post('/api/gcp/clone', req);
    if (S.gcp !== g) return;
    if (r.clone) {
      if (!r.busy) g.mine = r.clone.id;
      else g.err = `${r.clone.name} is being downloaded: ${req.name} can go after it.`;
      g.term = false;
      takeClone(r.clone);
    } else {
      g.clone = null; // back on the list, where its row says what is wrong
      g.step = 'repos';
      if (r.known) {
        const row = g.list && g.list.repos.find((x) => x.name === req.name && x.location === req.location);
        if (row) row.known = r.known;
      } else {
        g.folderErr = r.error || '';
        g.folder = r.folder || req.folder;
        if (r.folder) g.folderErr += ' This name is free.';
      }
    }
  } catch (e) { g.err = e.message; }
  g.starting = false;
  redraw();
}

// takeClone takes the download as the server has it, from an answer or a
// "clone" event, unless a later one has come. The page that started it opens
// the project by itself.
export function takeClone(v) {
  const g = S.gcp;
  // One already left is told of twice: by the answer and by the event.
  if (!g || !v || v.state && v.id === g.left) return;
  const was = g.clone;
  if (was && v.state && (v.id < was.id || v.id === was.id && v.seq <= was.seq)) return;
  g.clone = v.state ? v : null;
  if (!g.clone) return;
  if (v.state === 'failed' && v.kind === 'cancelled' && !v.left) { clearClone(); say('download cancelled: what it had written is removed'); return; }
  if (v.state === 'done' && v.id === g.mine && v.found && v.found.length === 1 && !g.opening) openProject(v.found[0].root);
}

// cancel stops the download, and clearClone leaves one that has ended.
export async function cancel() {
  const g = S.gcp, c = g.clone;
  if (!c || g.cancelling) return;
  g.cancelling = true;
  redraw();
  try { takeClone(await post('/api/gcp/clone/cancel', { id: c.id })); } catch (e) { g.err = e.message; }
  g.cancelling = false;
  redraw();
}

function clearClone() {
  const g = S.gcp, c = g.clone;
  g.clone = null;
  if (c && !g.input) g.input = c.project;
  if (ready()) openRepos(g); else g.step = 'setup';
  if (!c) return;
  g.left = c.id;
  post('/api/gcp/clone/clear', { id: c.id }).catch(() => {}).then(() => { if (S.gcp === g && g.step === 'repos' && !g.listing && (g.list || g.typed || c.project)) listRepos(g.list ? g.list.project : c.project); });
}

// signIn runs step i of what to do about a host that refused, in the
// terminal: the server has the command.
export async function signIn(i) {
  if (S.setup && S.setup.running) return;
  try { showStepTerm(await post('/api/gcp/signin', { id: S.gcp.clone.id, step: i, term: S.termId })); } catch (e) { say(e.message); }
}

// branchNote says that the branch Dataform reads wasn't there to check out.
export const branchNote = (c) => `the Git repository has no branch ${c.noBranch}, which Dataform reads: this is its default branch`;

// openProject opens the project at root, downloaded or here already; plain
// opens a download with no Dataform project as a folder.
export async function openProject(root, plain) {
  const g = S.gcp;
  if (g.opening) return;
  const c = shown() === 'clone' ? g.clone : null;
  const r = c || selected(g);
  g.opening = root;
  redraw();
  try {
    const { key } = await post('/api/gcp/open', { root, plain: !!plain, project: c ? c.project : g.list.project, location: r.location, name: r.name });
    if (c) await post('/api/gcp/clone/clear', { id: c.id }).catch(() => {});
    if (c && c.noBranch) carry(branchNote(c));
    if (plain) goToProject(key);
    else location.href = projectURL(key) + '&from=google-cloud';
  } catch (e) { g.opening = ''; g.err = e.message; redraw(); }
}

// resync asks again for what the events may have missed, or of an xf web that
// has started again, which counts anew and has no download.
async function resync() {
  const g = S.gcp;
  if (!g) return;
  try {
    const s = await get('/api/gcp/clone');
    if (S.gcp !== g) return;
    if (g.clone && g.clone.state === 'running' && !s.clone.state) g.err = 'The download stopped, as xf did.';
    g.clone = null;
    takeClone(s.clone);
    S.setup = null;
    await checkSetup();
  } catch { /* the next one */ }
  redraw();
}

hooks.gcpResync = resync;
hooks.gcpClone = takeClone;
hooks.gcpBack = back;
hooks.gcpFocus = () => { if (S.gcp && shown() === 'setup' && !ready()) checkSetup().catch(() => {}); };
