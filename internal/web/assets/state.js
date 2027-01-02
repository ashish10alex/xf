// The page's state and everything that changes it: the server's answers,
// events, and keyboard handlers.
// The state is one mutable object; changing it and calling redraw() draws
// the page again.

import * as vim from './vim.js';
import { diagSetup, drew, drawFailed, note, requestStart } from './diag.js';
import { T, applyTheme, themeHooks, openThemePicker, themeName } from './theme.js';
import { part, setWorkspaceRoot, saveWorkspace, workspaceOf, restoreParts, unsavedNow, clearSessionWorkspace } from './workspace.js';
import { baseKey, branchesKey, closeBase, closeMerge, mergeKey, onBase, onBranch, openBase, openBranches, openMerge, openNewWorktree, readBranch } from './branches.js';
import { answerProd, askDefer, askProdOnce, changedKey, checkBranch, checkKey, checkNames, closeChecks, closeChecksPopout, deferAskKey, deferOn, dockChecks, onProgress, openChanged, openCheck, openChecksPopout, openCost, openImpact, openTags, popoutChecks, recheckShowing, removeProxies, requestChanged, runTags, scrollOverlay, toggleDefer, toggleTag } from './checks.js';
import { errorsTabKey, errorsTabShown, nextSQLTab, pickSQLTab, readErrors, showErrorsTab, sqlTabOn } from './errors-tab.js';
import { clearHistory, closeTerm, closeWatch, hasTabs, jobsTableKey, loadTerms, logKey, logTabs, newTerm, nextTab, nextTerm, nextTermId, openKept, openURL, openWatch, setTerms, termLabel, togglePageTerm, togglePageTermZoom } from './log-tabs.js';
import { askRemoveWorktreeHere, openGCP, closeScratchPicker, cycleProject, nextOpenProject, openByName, openScratchPicker, readLeftovers, openScratchWarehouse, pickScratchWarehouse, pickerKey, readOpenWorktrees, setPickerQuery, stopFind, switchProject } from './picker.js';
import { columnsKey, copySQL, searchSQLFromPalette, sqlKey } from './sql-pane.js';
import { unsavedIn, noteVimMode, vimOn } from './vim-mode.js';

// hooks are what modules that import this one (scratch.js) fill in, for the
// keys and commands here to call.
export const hooks = {};

export const S = {
  mode: 'loading', // loading, picker, project, gone (xf web quit)
  picker: [], pickerCursor: 0, pickerQuery: '', pickerTotal: 0,
  scratchWarehouses: [], scratchPick: null,
  // paths are the picker's rows while its query is a path (~/… or /…),
  // which opens a project xf has not opened before; null otherwise.
  paths: null,
  // find is the picker's folder search (picker.js), null when none shows;
  // canFind says this xf web can add the projects it finds.
  find: null, canFind: false,
  // fromGCP says this xf web can open a repository from Google Cloud: 'here',
  // 'local' only in a browser on its own computer, '' not. gcp is that while
  // it is on (from-gcp.js), and askProd a project opened from it, which has
  // yet to ask where prod lives.
  fromGCP: '', gcp: null, askProd: false,
  // pickerNew are the roots the picker just added, marked new until its
  // query changes.
  pickerNew: null,
  // leftovers are the xf webs that go on with no window (picker.js), and
  // leftPick the cursor among them, null while the projects have the keys.
  leftovers: [], leftPick: null,
  boot: null, caps: {}, state: null,
  sel: null,        // the selected action's ID
  anchor: null,     // the action whose siblings the Actions pane lists
  view: null,       // the selected action as the server sees it
  // plainFile is a file the source pane shows that is no action's (from
  // the file tree, or the editor followed into it): nothing is selected
  // then, and lastPane is the Actions pane's list it keeps showing,
  // {pane, anchor, file}.
  plainFile: '', lastPane: null,
  // openingFile is the file of the action the project opens on, which the
  // source pane shows while there is no graph to select the action in.
  openingFile: '',
  recent: [],
  // commandUses are how often the palette's commands were done, by title
  // ({count, last}); lists the most recently used first.
  commandUses: {},
  back: [],         // the actions backspace goes back to
  focus: 'source',  // source, tree, sql, actions, lineage, run, log
  zoomed: false,
  rightHidden: false, // pane 2 hidden (⌥⌘b), kept per project
  // rightPeek is the file with no action that pane 2 shows beside anyway
  // (⌥⌘b), though autoHidePane2 hides it.
  rightPeek: '',
  // errHidden says ⌥⌘b hid pane 2 while the compile fails, which shows it
  // otherwise: its errors tab is where the errors are.
  errHidden: false,
  lineageOpen: false,
  lineageCursor: 0,
  showLog: false,
  incremental: true,
  cols: { shown: false, name: '', type: '', typing: false, cursor: 0, of: null },
  flags: { deps: false, dependents: false, full: false, api: false },
  following: false,
  lastEditor: '', pendingEditor: '',
  flash: '',
  run: null,        // the server's run, with its whole log
  logFollow: true,
  logTab: 'log',    // log, jobs, history, preview, term
  // terms are the ids of the project's shells, in the terminal's tabs'
  // order (empty until asked for); termId is the one it shows;
  // termNames are their tabs' names by id (termLabel).
  terms: [], termId: 0, termNames: {},
  jobsCursor: 0, historyCursor: 0,
  // The jobs table's search and sort: / types the query, S or a column's
  // header sorts (col '' is the run's own order).
  jobsQuery: '', jobsTyping: false, jobsSort: { col: '', desc: false },
  history: { rows: [], last: null },
  historyOpen: null, historyJobs: null,
  overlay: null,    // palette, help, errors, changed, tags, prod, confirmFull, confirmQuit, confirmClose, confirmClear, confirmRemoveWorktree
  // checks is the Checks page's tab while the page shows, impact or cost:
  // I and C fill the window, as settings does (ADR 0010).
  checks: null,
  // checksPopout is true when Checks is open in its own popped-out window.
  checksPopout: false,
  // checksTerm says the Checks page shows the terminal under its report;
  // checksTermFocus gives it the keys at the next draw, and
  // checksTermZoomed fills the page with it. settingsTerm and the rest
  // are the settings page's (log-tabs.js termPage).
  checksTerm: false, checksTermFocus: false, checksTermZoomed: false,
  settingsTerm: false, settingsTermFocus: false, settingsTermZoomed: false,
  // inspector is the dependency inspector's state (inspector.js) while
  // its page shows (ADR 0033), else null.
  inspector: null,
  // depGraph is the dependency graph's state (graph.js) while its page
  // shows (ADR 0047), else null.
  depGraph: null,
  palette: { query: '', items: [], found: 0, total: 0, badKind: '', cursor: 0, commands: [], symbols: null, seq: 0 },
  help: { query: '', typing: false, cur: 0 },
  errors: null,
  // errTab is set while pane 2's errors tab is picked over sql and
  // columns; it shows while the compile fails. errCursor is its row and
  // errOpen its open groups, by diagnose kind.
  errTab: false, errCursor: 0, errOpen: {},
  changed: null, tags: null, impact: null, cost: null, prod: null, watch: null, confirm: null,
  buf: vim.newBuffer(),
  sqlSearch: { typing: false, query: '', from: null, prev: null, prevHl: false },
  copiedRel: null,
  connected: false,
  // lost is set while xf web can't be reached, which covers the page
  // (lostShown): 'stopped' once it said it was stopping (ctrl+c in its
  // terminal), 'lost' once the stream dropped twice without a word.
  lost: '',
  // reopening is set while the project opens again with new settings (reopen.go).
  reopening: false,
  compileStarted: 0,
  // git is the line under the toggles while api is on, as /api/git words
  // it: { run, check }, null until read.
  git: null,
  // branch is the status line's branch, as /api/branch words it: its
  // parts, none outside a repository; null until read.
  branch: null,
  // branches is the B switcher's state while it is open.
  branches: null,
  // merge is the "Git: merge branch" modal's state while it is open.
  merge: null,
  // pickerBranches are the picker's projects' branches by root, as read.
  pickerBranches: null,
  // removeWorktree is the worktree confirmRemoveWorktree asks about.
  removeWorktree: null,
  // closeOther is the open project confirmClose asks to close, from the
  // projects tab's Close Project: { key, name, unsaved }.
  closeOther: null,
  // pickerWorktrees are, by a project's root, its repository's worktrees
  // xf hasn't opened yet (ADR 0032), as read.
  pickerWorktrees: null,
  // openWorktrees are, by an open project's root, its repository's
  // worktrees that aren't open, for the column's projects tab, as read.
  openWorktrees: null,
  // pickerAuth are the sign-in problems the picker (and project setup banner)
  // warns of (gcpauth.Alerts), null until the server has looked.
  pickerAuth: null,
  setupDismissed: false,
  // setup is how this computer is set up for a Dataform project (setup.go's
  // setupView), null until the server has looked.
  setup: null,
  // key is the project this tab shows, as its URL names it (?project=),
  // '' on the projects; every request names it (ADR 0008).
  key: '',
  // openIn is where a project picked over this one opens: same-tab or
  // new-tab (webOpenProjectIn).
  openIn: 'same-tab',
  // pickerConfirm is the open project del asks to close: { key, name,
  // unsaved }. quitUnsaved are the files other tabs have unsaved changes
  // in, which q's confirm names.
  pickerConfirm: null, quitUnsaved: [], quitTerm: '',
  // open sums up the projects xf web has open, the last shown first
  // (projectSummary): the projects list's badges and the status line's
  // count.
  open: [],
};

let drawFn = () => {};
export function onRedraw(f) { drawFn = f; }
// afterRedraw adds f to what runs after each draw that works, beside
// onRedraw's one (agent.js's waitFor). It returns what takes f off again.
const afterDraw = new Set();
export function afterRedraw(f) { afterDraw.add(f); return () => afterDraw.delete(f); }
let pending = false;
export function redraw() {
  if (pending) return;
  pending = true;
  queueMicrotask(() => {
    pending = false;
    if (holding && !firstReady()) return;
    holding = false;
    try {
      watchAPI(); drawFn(); returnAfterLayer();
    } catch (err) {
      drawFailed(err); // noted, with a banner: the page stays as it was
      return;
    }
    drew();
    for (const f of afterDraw) {
      try { f(); } catch (err) { note('after draw: ' + (err && err.message)); }
    }
  });
}

// ---- the first draw ----

// A project page's first draw waits until what its panes show first has
// come: the selected action's view and file, the file tree's list and the
// fonts. Until a page draws, the browser keeps the page it came from on
// screen (paint holding), so a switch from another project goes from that
// one to this one whole, without a frame of empty panes. It waits holdMs
// at most.
const holdMs = 150;
let holding = false, fontsIn = false;
function holdFirstDraw() {
  holding = true;
  setTimeout(() => { holding = false; redraw(); }, holdMs);
  // The fonts load only once text uses them, after the draw: asked for
  // now, they come with the rest.
  Promise.all(['"Martian Mono"', '"Fragment Mono"'].map((f) => document.fonts.load('12px ' + f)))
    .catch(() => {}).then(() => { fontsIn = true; redraw(); });
}
function firstReady() {
  if (!fontsIn) return false;
  if (S.mode !== 'project' || S.overlay || S.checks || (hooks.scratchOpen && hooks.scratchOpen())) return true;
  if (S.sel && !(S.view && S.view.id === S.sel)) return false;
  return !(hooks.sourceLoading && hooks.sourceLoading()) && !(hooks.treeLoading && hooks.treeLoading());
}

// keysLayer names what has the keys over the project's panes: an overlay,
// the theme picker, or the Scratch, Settings or Checks page; '' while the
// panes have them.
const keysLayer = () => S.overlay || (T.pick ? 'themes' : '') || (S.checks ? 'checks' : '') || (S.inspector ? 'inspector' : '') || (S.depGraph ? 'depGraph' : '')
  || (hooks.scratchOpen && hooks.scratchOpen() ? 'scratch' : '')
  || (hooks.settingsOpen && hooks.settingsOpen() ? 'settings' : '');
let layerWas = '', focusWas = '', pickWas = false;

// returnAfterLayer gives the keys to the source editor, in vim's normal
// mode, when an overlay or page closes, whether what was picked there ran
// or not: the focus return rule. What ran there may have given them to the
// file tree, Search or the log, which keep them. The editor may have just
// been drawn again, so it gets them after this draw. Over the Scratch view
// the theme picker gives them back to Scratch's editor, if it had them.
function returnAfterLayer() {
  const picked = pickWas && !T.pick;
  pickWas = !!T.pick;
  if (picked && hooks.scratchReturn) hooks.scratchReturn();
  if (S.mode !== 'project') { layerWas = ''; return; }
  const layer = keysLayer();
  if (layer && !layerWas) focusWas = S.focus;
  const closed = layerWas && !layer;
  layerWas = layer;
  if (!closed || !sourceShown()) return;
  if (S.focus !== focusWas && S.focus !== 'source' && !rightPanes.includes(S.focus)) return;
  setTimeout(() => { if (!keysLayer() && sourceShown() && hooks.sourceReturn) hooks.sourceReturn(); }, 0);
}

// ---- what an API run runs ----

// The checkout is read again while api is on: when it turns on, whichever
// key or click did it; when a compile starts (a file changed); when the
// page gets focus back (a commit or push elsewhere); and when a run starts.
let apiWas = false, gitSeq = 0;
function watchAPI() {
  if (S.flags.api && !apiWas) readGit();
  apiWas = S.flags.api;
}

function readGit() {
  if (!S.flags.api || !S.caps.api || S.mode !== 'project') return;
  const seq = ++gitSeq;
  get('/api/git').then((v) => { if (seq === gitSeq) { S.git = v; redraw(); } }).catch((e) => {
    if (seq !== gitSeq) return;
    const line = [{ text: e.message, tone: 'error' }];
    S.git = { run: line, check: line };
    redraw();
  });
}
window.addEventListener('focus', readGit);
document.addEventListener('visibilitychange', () => { if (!document.hidden) readGit(); });

// ---- talking to xf web ----

async function call(method, path, body, key) {
  const ended = requestStart(method, path);
  try {
    const data = await request(method, path, body, key);
    ended();
    return data;
  } catch (err) {
    ended(err);
    throw err;
  }
}

// A Blob body (a file dropped onto the tree) goes as it is.
async function request(method, path, body, key = S.key) {
  const raw = typeof Blob !== 'undefined' && body instanceof Blob;
  const headers = body ? { 'Content-Type': raw ? 'application/octet-stream' : 'application/json' } : {};
  if (key) headers['X-Xf-Project'] = key;
  const res = await fetch(path, {
    method,
    headers,
    body: body ? (raw ? body : JSON.stringify(body)) : undefined,
    credentials: 'same-origin',
  });
  const text = await res.text();
  let data = null;
  try { data = text ? JSON.parse(text) : null; } catch { data = { error: text.trim() }; }
  if (!res.ok) {
    const err = new Error((data && data.error) || text.trim() || res.statusText);
    err.kind = data && data.kind;
    err.status = res.status;
    err.data = data;
    throw err;
  }
  return data;
}
// getLines asks for path's lines of JSON and gives each to each as it
// comes; it ends after the last. With body, it posts body.
export async function getLines(path, each, signal, body) {
  const headers = body ? { 'Content-Type': 'application/json' } : {};
  if (S.key) headers['X-Xf-Project'] = S.key;
  const res = await fetch(path, { method: body ? 'POST' : 'GET', headers, body: body ? JSON.stringify(body) : undefined, credentials: 'same-origin', signal });
  if (!res.ok) throw new Error((await res.text()).trim() || res.statusText);
  const reader = res.body.getReader();
  const dec = new TextDecoder();
  let buf = '';
  for (;;) {
    const { done, value } = await reader.read();
    if (value) buf += dec.decode(value, { stream: true });
    let nl;
    while ((nl = buf.indexOf('\n')) >= 0) {
      const line = buf.slice(0, nl).trim();
      buf = buf.slice(nl + 1);
      if (line) each(JSON.parse(line));
    }
    if (done) break;
  }
  if (buf.trim()) each(JSON.parse(buf));
}

export const get = (path) => call('GET', path);
export const post = (path, body) => call('POST', path, body || {});
// getAs and postAs ask of the open project key rather than this tab's,
// as the projects tab's menu does of another project (ADR 0032).
export const getAs = (key, path) => call('GET', path, undefined, key);
export const postAs = (key, path, body) => call('POST', path, body || {}, key);

// say puts msg in the footer. It goes after sayMs, or at the next key, so
// a notice about something done by a click (opening a page, copying) does
// not stay. Warnings and errors set S.flash themselves and stay until a key.
export const sayMs = 5000;
export function say(msg) { S.flash = msg || ''; fadeFlash(S.flash); redraw(); }

// fader returns a function that, given the msg just said, clears it after
// sayMs if shown() is still msg.
export function fader(shown, clear) {
  let t = 0;
  return (msg) => {
    clearTimeout(t);
    if (!msg) return;
    t = setTimeout(() => { if (shown() === msg) { clear(); redraw(); } }, sayMs);
    t.unref?.(); // in node's tests, a pending fade doesn't hold the run open
  };
}
const fadeFlash = fader(() => S.flash, () => { S.flash = ''; });
themeHooks({ post, redraw, say, inProject: () => S.mode === 'project' });

// ---- starting ----

// projectURL is the page of the project key names.
export const projectURL = (key) => '/?project=' + encodeURIComponent(key).replace(/%2F/g, '/').replace(/%7E/g, '~');

// scratchPopoutURL is a popped-out Scratch window on the project key names,
// with an optional one-time handoff token for tabs transferred from another window.
export const scratchPopoutURL = (key, handoff) => projectURL(key) + '&scratch=popout' + (handoff ? '&handoff=' + encodeURIComponent(handoff) : '');

// checksPopoutURL is a popped-out Checks window on the project key names,
// with the active check tab (impact or cost) and an optional one-time handoff token.
export const checksPopoutURL = (key, which, handoff) => projectURL(key) + '&checks=' + encodeURIComponent(which || 'cost') + (handoff ? '&handoff=' + encodeURIComponent(handoff) : '');

// depGraphPopoutURL is a popped-out Dependency graph window on the project key
// names, with an optional one-time handoff token or initial action/whole view.
export const depGraphPopoutURL = (key, handoff, opts = {}) => projectURL(key) + '&graph=popout'
  + (handoff ? '&handoff=' + encodeURIComponent(handoff) : '')
  + (!handoff && opts.id ? '&action=' + encodeURIComponent(opts.id) : '')
  + (!handoff && opts.whole ? '&view=whole' : '');

// popoutFeatures builds the window.open feature string for a popped-out window
// (Scratch or Checks): placed at dropPos when dragged outside the current window
// (preserving multi-monitor coordinates), or side-by-side beside the current
// window otherwise. In the Mac app it asks for no size unless dropped outside:
// the app then matches the current window, full screen too.
export function popoutFeatures(dropPos, env = {}) {
  const scr = env.screen || (typeof screen !== 'undefined' ? screen : {});
  const win = env.window || (typeof window !== 'undefined' ? window : {});
  const availLeft = Number.isFinite(scr.availLeft) ? scr.availLeft : 0;
  const availTop = Number.isFinite(scr.availTop) ? scr.availTop : 0;
  const availW = scr.availWidth || 1440;
  const availH = scr.availHeight || 900;
  const winX = Number.isFinite(win.screenX) ? win.screenX : availLeft;
  const winY = Number.isFinite(win.screenY) ? win.screenY : availTop;
  const winW = win.outerWidth || availW;
  const winH = win.outerHeight || Math.round(availH * 0.85);
  const width = Math.min(Math.max(Math.round(availW * 0.48), 640), Math.min(availW, 1100));
  const height = Math.min(Math.max(winH, 560), availH);

  let left, top;
  const outside = dropPos && Number.isFinite(dropPos.screenX) && Number.isFinite(dropPos.screenY) && (
    dropPos.screenX < winX || dropPos.screenX > winX + winW ||
    dropPos.screenY < winY || dropPos.screenY > winY + winH
  );
  if (outside) {
    left = Math.round(dropPos.screenX - width / 2);
    top = Math.round(dropPos.screenY - 24);
    const onThisScreen = dropPos.screenX >= availLeft && dropPos.screenX <= availLeft + availW &&
      dropPos.screenY >= availTop && dropPos.screenY <= availTop + availH;
    if (onThisScreen) {
      left = Math.min(Math.max(left, availLeft), availLeft + Math.max(availW - width, 0));
      top = Math.min(Math.max(top, availTop), availTop + Math.max(availH - height, 0));
    }
  } else if (env.app ?? globalThis.xfApp) {
    return 'popup';
  } else {
    top = Math.min(Math.max(winY, availTop), availTop + Math.max(availH - height, 0));
    if (winX + winW + 420 <= availLeft + availW) {
      left = winX + winW + 8;
    } else if (winX - availLeft >= 420) {
      left = availLeft;
    } else {
      left = availLeft + Math.max(availW - width, 0);
    }
  }
  return `popup,width=${width},height=${height},left=${left},top=${top}`;
}

// bootPath asks for the project key names, which opens it. With source=false
// (pop-outs and reconnect resyncs) the server skips reading initialSource.
const bootPath = (key, source = true) => '/api/boot' + (key ? '?project=' + encodeURIComponent(key) + (source ? '' : '&source=0') : '');

// ---- moving between projects (ADR 0008) ----

// Each tab keeps the projects it showed, the last first, so a closed
// project's tab goes back to the one before; and a word to say on the
// page it goes to.
const MRU_KEY = 'xf-web-shown', CARRY_KEY = 'xf-web-carry';
export function shownOrder() {
  try { const l = JSON.parse(sessionStorage.getItem(MRU_KEY) || '[]'); return Array.isArray(l) ? l : []; } catch { return []; }
}
function setShown(l) {
  try { sessionStorage.setItem(MRU_KEY, JSON.stringify(l.slice(0, 30))); } catch { /* this load only */ }
}
const noteShown = (key) => setShown([key, ...shownOrder().filter((k) => k !== key)]);

// carry leaves a word for the page this tab goes to, and carried is the one
// the page before left, once.
export function carry(text) {
  try { sessionStorage.setItem(CARRY_KEY, text); } catch { /* said nowhere */ }
}
function carried() {
  try { const v = sessionStorage.getItem(CARRY_KEY) || ''; sessionStorage.removeItem(CARRY_KEY); return v; } catch { return ''; }
}

// windowWord is this browser window as the windows list numbers it.
function windowWord() {
  const n = hooks.windowsOn ? hooks.windowsOn('').self : 0;
  return n ? 'Window ' + n : '';
}

// leaving is set once this tab is on its way to another page, so the
// closed project's last event doesn't send it twice.
let leaving = false;

// goAfterClose sends this tab, whose project closed, to the project it
// showed before that is still open, else the one any tab showed last,
// else the projects; flash is said there.
function goAfterClose(closedKey, open, flash) {
  leaving = true;
  closeEvents();
  const still = (open || []).filter((k) => k !== closedKey);
  const order = shownOrder().filter((k) => k !== closedKey);
  setShown(order);
  const to = order.find((k) => still.includes(k)) || still[0] || '';
  carry(flash);
  S.switching = true;
  location.href = to ? projectURL(to) : '/';
}

// goToProject shows the project key names in this tab. Unsaved text in
// the source pane is saved first when autosave is on; otherwise the
// workspace keeps it, and the page goes without asking.
export async function goToProject(key) {
  if (hooks.sourceFlush) await hooks.sourceFlush();
  if (hooks.scratchFlush) await hooks.scratchFlush();
  S.switching = true;
  location.href = projectURL(key);
}

// ---- the workspace (workspace.js) ----

// tabID names this tab to xf web, for the unsaved files it reports. It
// is kept in window.name, which lasts while the tab goes from page to
// page and isn't copied to a tab it opens, as sessionStorage would be.
// newTab is whether this is the tab's first xf web page.
export let newTab = false;
const tabID = (() => {
  if (/^xf-tab-\w+$/.test(window.name)) return window.name;
  newTab = true;
  const id = 'xf-tab-' + Math.random().toString(36).slice(2) + Date.now().toString(36);
  try { window.name = id; } catch { /* this page only */ }
  return id;
})();

// The page log (diag.js) names this tab and project, and with each key
// and error what has the keys.
diagSetup({
  tab: tabID,
  project: () => S.key,
  state: () => [
    S.mode,
    S.overlay && 'overlay=' + S.overlay,
    S.checks && 'checks=' + S.checks,
    S.mode === 'project' && 'focus=' + S.focus,
    S.depGraph && ('depGraph' + (S.depGraph.popout ? ':popout' : '')),
    hooks.settingsOpen && hooks.settingsOpen() && 'settings',
    hooks.scratchOpen && hooks.scratchOpen() && 'scratch',
    T.pick && 'themes',
    S.lost && 'lost=' + S.lost,
    S.flash && 'flash=' + JSON.stringify(String(S.flash).slice(0, 60)),
  ].filter(Boolean).join(' '),
});
note(`page loaded ${location.pathname}${location.search} · ${navigator.userAgent.replace(/^.*\) /, '')}`);

// viewPart is what the page shows of the project: the selection, the
// panes and their places, and the run's flags.
// movedIDs are the actions a reopen gave new IDs, old to new, saved
// under the new.
let movedIDs = {};
const moved = (id) => (id && movedIDs[id]) || id;
part('view', () => {
  if (S.mode !== 'project') return null;
  return {
    sel: moved(S.sel), file: S.sel ? selFile(S.sel) : '', anchor: moved(S.anchor), plainFile: S.plainFile, lastPane: S.lastPane, back: S.back.slice(-50).map(moved),
    focus: S.focus, zoomed: S.zoomed, lineageOpen: S.lineageOpen, lineageCursor: S.lineageCursor,
    showLog: S.showLog, logTab: S.logTab, jobsCursor: S.jobsCursor, jobsSort: S.jobsSort, historyCursor: S.historyCursor,
    cols: { shown: S.cols.shown, name: S.cols.name, type: S.cols.type, cursor: S.cols.cursor },
    flags: { ...S.flags }, incremental: S.incremental, errTab: S.errTab, errCursor: S.errCursor, errOpen: S.errOpen,
  };
});

// The dependency inspector's page (inspector.js, not in the first load)
// is kept as it was left, open or not, and opened again if it was.
let inspectorKept = null;
part('inspector', (light) => (hooks.inspectorSave ? hooks.inspectorSave(light) : inspectorKept), (v) => {
  inspectorKept = v;
  if (v && v.model && S.caps.inspector) import('./inspector.js').then((m) => m.restoreInspector(v));
});

// So is the dependency graph's (graph.js): its view, and whether it was open.
let depGraphKept = null;
part('depGraph', () => (hooks.depGraphSave ? hooks.depGraphSave() : depGraphKept), (v) => {
  depGraphKept = v;
  if (v && v.view) import('./graph.js').then((m) => m.restoreDepGraph(v));
});

// restoreView puts back what a page starts from; the selection is made
// once the compile has a graph (takeRestoring).
function restoreView(v) {
  S.restoring = v;
  S.lineageOpen = !!v.lineageOpen;
  S.showLog = S.showLog || !!v.showLog;
  // The terminal tab comes back only on a hidden pane, for ⌘j to show:
  // a page never opens on a new shell.
  if (['log', 'jobs', 'history'].includes(v.logTab) || (v.logTab === 'term' && !S.showLog)) S.logTab = v.logTab;
  S.jobsCursor = v.jobsCursor || 0;
  if (v.jobsSort && typeof v.jobsSort.col === 'string') S.jobsSort = { col: v.jobsSort.col, desc: !!v.jobsSort.desc };
  S.historyCursor = v.historyCursor || 0;
  if (v.cols) S.cols = { ...S.cols, ...v.cols, typing: false };
  if (v.flags) S.flags = { ...S.flags, ...v.flags };
  if (typeof v.incremental === 'boolean') S.incremental = v.incremental;
  S.errTab = !!v.errTab;
  S.errCursor = v.errCursor || 0;
  S.errOpen = v.errOpen || {};
}

// openBeforeGraph shows the file the project opens on while the first
// compile runs, as any editor would: its action is selected once there is
// a graph (setState), and the file stays as it is.
function openBeforeGraph() {
  const v = S.restoring, r = S.boot.resume;
  if (v && v.sel) S.openingFile = v.file || '';
  else if (v && v.plainFile) { takeRestoring(S.state); return; }
  else if (r.file) { showPlainFile(r.file); return; }
  else S.openingFile = r.selectedFile || '';
  if (S.openingFile && hooks.sourceView) hooks.sourceView();
}

// openedOn is how the action the project opens on is selected: should it
// be gone, its file already shown stays, else the editor's action is
// selected instead.
const openedOn = (st) => (S.openingFile ? { file: S.openingFile } : { fallback: st.focus });

// takeRestoring selects what the workspace had, once there is a graph,
// and reports whether it did.
function takeRestoring(st) {
  const v = S.restoring;
  S.restoring = null;
  if (v.sel) {
    S.anchor = v.anchor || v.sel;
    selectAction(v.sel, { ...openedOn(st), file: v.file || S.openingFile || '', keepAnchor: true });
    S.lineageCursor = v.lineageCursor || 0;
  } else if (v.plainFile) {
    showPlainFile(v.plainFile);
    S.lastPane = v.lastPane || null;
  } else return false;
  S.back = Array.isArray(v.back) ? v.back : [];
  return true;
}

// restoreFocus gives back the pane that had the keys, and the zoom.
function restoreFocus(v) {
  const panes = ['source', 'tree', 'sql', 'actions', 'lineage', 'run', 'defer', 'log'];
  if (!panes.includes(v.focus) || v.focus === S.focus) { S.zoomed = zoomOf(v); return; }
  if (v.focus === 'source' && !sourceShown()) return;
  if (v.focus === 'log' && !S.showLog) return;
  if (v.focus === 'run' && !S.caps.run) return;
  if (v.focus === 'defer' && !(S.view && S.view.defer)) return;
  if (rightPanes.includes(v.focus) && !rightShown()) return;
  if (v.focus === 'tree') { if (hooks.treeShown && hooks.treeShown()) S.focus = 'tree'; return; }
  setFocus(v.focus);
  if (S.focus === v.focus) S.zoomed = zoomOf(v);
}

// zoomOf is a kept view's zoom: 'pane2' for the whole preview panel, else
// whether its pane was zoomed.
const zoomOf = (v) => (v.zoomed === 'pane2' ? 'pane2' : !!v.zoomed);

// The workspace is kept as the page goes, a switch or a reload; not
// once xf web has quit.
window.addEventListener('pagehide', () => { if (S.mode === 'project') saveWorkspace(); });

// The tab tells xf web which files it has unsaved changes in, its own
// project's and those its workspaces keep, whenever that changes.
let unsavedSent = '';
function reportUnsaved() {
  if (S.mode !== 'project' && S.mode !== 'picker') return;
  const live = S.mode === 'project' && hooks.liveUnsaved ? hooks.liveUnsaved() : [];
  const now = JSON.stringify(unsavedNow(live));
  if (now === unsavedSent) return;
  post('/api/unsaved', { tab: tabID, unsaved: JSON.parse(now) }).then(() => { unsavedSent = now; }).catch(() => {});
}
setInterval(reportUnsaved, 1000);

// toTerm is the shell another xf web's list opened this page for, the one
// its command runs in (picker.js openLeftover); 0 for none.
let toTerm = 0;

export async function start() {
  const params = new URLSearchParams(location.search);
  const want = params.get('project') || '';
  const isScratchPopout = params.get('scratch') === 'popout';
  const checksParam = params.get('checks') || '';
  const isChecksPopout = checksParam === 'impact' || checksParam === 'cost';
  const isDepGraphPopout = params.get('graph') === 'popout';
  const graphAction = params.get('action') || '';
  const graphView = params.get('view') || '';
  const handoff = params.get('handoff') || '';
  const said = carried();
  toTerm = Number(params.get('term')) || 0;
  try {
    const path = bootPath(want, !(isScratchPopout || isChecksPopout || isDepGraphPopout));
    const early = typeof window !== 'undefined' ? window.__xfBoot : null;
    if (early) delete window.__xfBoot;
    const b = (early && early.path === path && await early.promise) || await get(path);
    applyTheme(b.theme, b.themes, b.themeOwn);
    S.openIn = b.openIn || 'same-tab';
    S.canFind = !!b.find;
    S.fromGCP = b.fromGCP || '';
    const fromGCP = params.get('from') === 'google-cloud';
    S.localClipboard = !!b.localClipboard;
    if (hooks.localClipboard) hooks.localClipboard(S.localClipboard);
    S.scratchWarehouses = b.scratchWarehouses || [];
    S.scratchPick = null;
    S.open = b.open || [];
    if (b.project) {
      holdFirstDraw();
      S.key = b.key;
      if (isScratchPopout) {
        // A fresh pop-out clears sessionStorage copied from the opener so it
        // never reports the opener's unsaved source files as its own.
        if (handoff) clearSessionWorkspace();
        history.replaceState(null, '', scratchPopoutURL(b.key));
        setWorkspaceRoot(b.project.root);
        const ws = workspaceOf(b.project.root);
        startProject(b.project, null, true);
        if (hooks.openScratchPopout) hooks.openScratchPopout(handoff, ws && ws.parts.scratch);
      } else if (isChecksPopout) {
        if (handoff) clearSessionWorkspace();
        history.replaceState(null, '', checksPopoutURL(b.key, checksParam));
        setWorkspaceRoot(b.project.root);
        startProject(b.project, null, true);
        openChecksPopout(checksParam, handoff);
      } else if (isDepGraphPopout) {
        if (handoff || graphAction || graphView) clearSessionWorkspace();
        history.replaceState(null, '', depGraphPopoutURL(b.key));
        setWorkspaceRoot(b.project.root);
        const ws = workspaceOf(b.project.root);
        startProject(b.project, null, true);
        await import('./graph.js').then((m) => { m.openDepGraphPopout(handoff, ws && ws.parts.depGraph, { id: graphAction, whole: graphView === 'whole' }); });
      } else {
        S.askProd = fromGCP;
        if (b.key !== want || fromGCP) history.replaceState(null, '', projectURL(b.key));
        noteShown(b.key);
        setWorkspaceRoot(b.project.root);
        const ws = workspaceOf(b.project.root);
        startProject(b.project, ws && ws.parts.view);
        restoreParts(ws, ['view']);
        if (toTerm && S.caps.terminal) {
          history.replaceState(null, '', projectURL(b.key));
          S.termId = toTerm;
          showTerm();
        }
        readLeftovers();
      }
      if (said) S.flash = said;
    } else {
      // A project that didn't open (forgotten, moved) leaves the
      // projects, saying why.
      if (want) history.replaceState(null, '', '/');
      S.flash = b.missing || said;
      S.mode = 'picker';
      S.picker = b.picker || [];
      arrangePicker(false);
      S.pickerTotal = b.total ?? S.picker.length;
      if (b.startScratchPicker && S.scratchWarehouses.length) openScratchPicker();
      // Each project's branch, read at once on the server; "…" until then.
      get('/api/picker/branches').then((m) => { S.pickerBranches = m; redraw(); }).catch(() => { S.pickerBranches = {}; redraw(); });
      readPickerWorktrees();
      checkPickerAuth();
      readLeftovers();
      if (fromGCP && S.fromGCP === 'here') openGCP();
    }
  } catch (e) {
    S.mode = 'error';
    S.flash = e.message;
  }
  redraw();
  connect();
}

// checkPickerAuth asks the server, after the picker shows, whether gcloud
// or xf's own Google sign-in needs attention: it runs gcloud, which takes
// a second or two. With a warning up, coming back to the page (from
// running gcloud auth login, say) asks again.
let authSeq = 0;
export function checkPickerAuth() {
  const seq = ++authSeq;
  // A Dataform project's sign-in is looked at with the rest of its setup.
  if (S.mode === 'project' && S.caps.setup) {
    const key = S.key;
    get('/api/setup').then((v) => { if (key === S.key) { takeSetup(v); redraw(); } }).catch(() => {});
    return;
  }
  get('/api/picker/auth').then((a) => { if (seq === authSeq) { S.pickerAuth = a; redraw(); } }).catch(() => {});
}
// takeSetup takes the setup's steps, from an answer or a "setup" event,
// unless it or a later one has come: the same one again would drop the
// running step a press has just set. The banner has their sign-in problems.
export function takeSetup(v) {
  if (S.setup && v.seq <= S.setup.seq) return;
  const first = !S.setup;
  S.setup = v;
  S.pickerAuth = v.alerts;
  // The palette that opened by itself makes way for the list, unless it is
  // in use.
  if (first && setupShown() && S.overlay === 'palette' && S.palette.auto && !S.palette.query && !S.palette.cursor) cancelPalette();
}

// setupShown is whether the setup list shows, over the panes: while a step
// is left to do. Until the server has looked there is nothing to say.
export const setupShown = () => S.mode === 'project' && !!S.setup && S.setup.unfinished && !S.setupDismissed;

// showSetup shows the setup list again once dismissed, and gives its first
// button the keys.
export function showSetup() {
  S.setupDismissed = false;
  S.zoomed = false;
  redraw();
  setTimeout(() => { const b = document.querySelector('.setup .fix-run, .setup .fix-copy'); if (b) b.focus(); }, 60);
}

window.addEventListener('focus', () => {
  // Back from a terminal that may have logged in again: xf web looks for
  // a new Google login, and on one every page retries its failed dry runs
  // and says so (credentials.go).
  if (S.mode === 'project') {
    post('/api/credentials').catch(() => {});
    if ((S.pickerAuth && S.pickerAuth.length) || (S.setup && S.setup.unfinished)) checkPickerAuth();
  }
  if (S.gcp && hooks.gcpFocus) hooks.gcpFocus();
  if (S.mode === 'picker' && S.pickerAuth && S.pickerAuth.length) checkPickerAuth();
  if (S.mode === 'picker' || S.overlay === 'projects' || S.leftovers.length) readLeftovers();
  if (hooks.settingsOpen && hooks.settingsOpen() && hooks.refreshSettingsInfo) hooks.refreshSettingsInfo();
});

// isOnDemandWarehouse reports whether the active project builds in Databricks
// or Snowflake (where Google ADC alerts do not apply).
export function isOnDemandWarehouse(caps = S.caps) {
  const wh = caps && caps.warehouse;
  return wh === 'databricks' || wh === 'snowflake';
}

// syncProjectAuth fetches Google sign-in alerts for BigQuery projects, and
// clears any picker Google alerts when entering a Databricks/Snowflake
// project or a plain folder.
export function syncProjectAuth(caps = S.caps) {
  if (isOnDemandWarehouse(caps) || plainFolder()) {
    ++authSeq; // cancel any in-flight /api/picker/auth response
    S.pickerAuth = null;
    return;
  }
  checkPickerAuth();
}

// startProject starts the page on project p, and with ws the workspace
// view this tab kept for it (see viewPart).
export function startProject(p, ws, popout = false) {
  S.mode = 'project';
  S.boot = p;
  S.setupDismissed = false;
  S.setup = null;
  if (hooks.vimKeys) hooks.vimKeys(p.vimKeys);
  noteVimMode(p.vimMode);
  if (hooks.vimMode) hooks.vimMode(p.vimMode);
  if (hooks.wrapLines) hooks.wrapLines(p.wrapLines);
  S.caps = p.caps;
  if (hooks.sourceAlways) hooks.sourceAlways(plainFolder());
  syncProjectAuth(S.caps);
  S.terms = [];
  S.termId = 0;
  S.termNames = {};
  S.flags.api = p.caps.apiDefault;
  S.following = p.caps.follow;
  S.recent = p.resume.recent || [];
  S.commandUses = p.commandUses || {};
  S.flash = p.notice || '';
  S.history = p.history;
  S.run = p.run;
  S.showLog = !!(p.run && p.run.seq);
  S.lastEditor = p.editorFile.file || '';
  S.editorActions = p.editorFile.actions || [];
  document.title = 'xf · ' + p.name;
  S.rightHidden = readRightHidden();
  S.errHidden = false;
  if (!rightShown() && rightPanes.includes(S.focus)) S.focus = 'source';
  S.checks = null; S.checksPopout = false; S.impact = null; S.cost = null; S.prod = null; // another project's checks
  resetPaletteFiles();
  if (S.inspector && hooks.closeInspector) hooks.closeInspector();
  // Another project's graph: its view names actions this one hasn't.
  depGraphKept = null;
  if (hooks.depGraphReset) hooks.depGraphReset();
  if (ws) restoreView(ws);
  else pane2Default(p.pane2Tab);
  S.openingFile = '';
  if (hooks.seedSource) hooks.seedSource(p.root, popout ? null : p.initialSource);
  setState(p.state, true);
  if (!popout && !p.state.hasGraph) openBeforeGraph();
  if (hooks.seedSource) hooks.seedSource('', null);
  if (sourceShown()) setFocus('source');
  else S.focus = 'sql';
  if (ws) restoreFocus(ws);
  readBranch();
  if (hooks.forgeStart) hooks.forgeStart();
  if (!popout) {
    if (p.scratch && (p.scratch.start || p.scratch.standalone) && hooks.startScratch) hooks.startScratch(p.scratch.standalone);
    if (p.check === 'impact') openImpact(); // xf impact --web
    else if (p.check === 'cost') openCost(); // xf cost --web
  }
}

// The events come over a WebSocket (ADR 0011), each {event, data}: an
// event source would hold one of the browser's six connections to the
// server for as long as the tab is open, shared by every tab. A socket
// that drops is opened again after a second, then less often; one this
// page closed (another project, the project closed, xf web quit) is not.
// A second drop without a hello between them covers the page (S.lost):
// one drop alone is often a laptop waking, back within the second.
let events = null;
let eventsFirst = true; // no hello yet since connect
let retryMs = 1000, retryTimer = 0, drops = 0;
function connect() {
  eventsFirst = true;
  retryMs = 1000;
  drops = 0;
  openEvents();
}

// lostShown is whether the page is covered because xf web can't be
// reached: its keys and clicks would only fail.
export const lostShown = () => !!S.lost && (S.mode === 'project' || S.mode === 'picker');

// unsavedHere is every file this tab has unsaved changes in, which go
// with it if it is closed while xf web can't save them.
export function unsavedHere() {
  const live = S.mode === 'project' && hooks.liveUnsaved ? hooks.liveUnsaved() : [];
  return Object.values(unsavedNow(live)).flat();
}

function openEvents() {
  closeEvents();
  const q = new URLSearchParams({ tab: tabID });
  if (S.key && !S.gcp) q.set('project', S.key);
  const ws = new WebSocket((location.protocol === 'https:' ? 'wss://' : 'ws://') + location.host + '/api/events?' + q);
  events = ws;
  const handlers = {};
  const on = (name, f) => { handlers[name] = (data) => { f(data); redraw(); }; };
  ws.onmessage = (m) => {
    if (ws !== events) return;
    let msg;
    try { msg = JSON.parse(m.data); } catch { return; }
    const f = handlers[msg.event];
    if (f) f(msg.data);
  };
  ws.onclose = () => {
    if (ws !== events) return; // closed here
    events = null;
    S.connected = false;
    if (++drops >= 2 && !S.lost) S.lost = 'lost';
    note(`events dropped (${drops} in a row)${S.lost ? ' · page covered: ' + S.lost : ''}`);
    redraw();
    retryTimer = setTimeout(openEvents, retryMs);
    retryMs = Math.min(retryMs * 2, 10000);
  };
  on('hello', () => {
    if (!eventsFirst || drops) note('events back');
    retryMs = 1000;
    drops = 0;
    S.connected = true;
    S.lost = '';
    if (!eventsFirst) unsavedSent = ''; // xf web may have started again
    if (!eventsFirst && S.mode === 'project') resync();
    if (!eventsFirst && hooks.gcpResync) hooks.gcpResync();
    eventsFirst = false;
  });
  on('state', (st) => S.mode === 'project' && setState(st, false));
  on('detail', () => {
    if (S.mode !== 'project') return;
    refreshView();
    if (hooks.sourceDetail) hooks.sourceDetail();
    if (hooks.inspectorDetail) hooks.inspectorDetail();
    if (hooks.depGraphDetail) hooks.depGraphDetail();
  });
  on('inspector', (ev) => S.mode === 'project' && hooks.inspectorEvent && hooks.inspectorEvent(ev));
  on('credentials', (m) => S.mode === 'project' && say(m.text));
  on('setup', (v) => (S.mode === 'project' || S.gcp) && takeSetup(v));
  on('clone', (v) => hooks.gcpClone && hooks.gcpClone(v));
  on('run', onRun);
  on('log', onLog);
  on('history', (h) => { S.history = h; if (S.historyCursor >= h.rows.length) S.historyCursor = Math.max(h.rows.length - 1, 0); });
  on('editor', onEditor);
  on('files', () => {
    if (hooks.filesChanged) hooks.filesChanged();
    if (hooks.sourceFiles) hooks.sourceFiles();
  });
  on('scm', (ev) => hooks.scmEvent && hooks.scmEvent(ev));
  on('terms', (v) => { if (S.mode === 'project' || S.gcp) setTerms(v); });
  on('forge', (v) => S.mode === 'project' && hooks.forgeEvent && hooks.forgeEvent(v));
  on('python', (ev) => hooks.pythonEvent && hooks.pythonEvent(ev));
  on('progress', onProgress);
  on('branch', (v) => { if (S.mode === 'project') onBranch(v.parts); });
  on('databricks', (u) => { if (S.mode === 'project' && hooks.dbxUpdated) hooks.dbxUpdated(u); });
  on('base', (v) => S.mode === 'project' && onBase(v.defaultBranch));
  // The user's theme is not a project page's when its file sets its own,
  // which its own events tell.
  on('theme', (t) => { if (!(t.global && S.mode === 'project')) applyTheme(t, null, t.own); });
  on('settings', (ev) => {
    if (!ev.vimMode) { S.buf.visual = vim.VISUAL_NONE; S.buf.pendingY = false; }
    if (hooks.settingsChanged) hooks.settingsChanged(ev);
    if (hooks.targetSettings) hooks.targetSettings();
  });
  on('update', (st) => { if (hooks.updateChanged) hooks.updateChanged(st); });
  // A reopen (reopen.go) compiles the project again beside the one on
  // show, which stays drawn; once it has, the page loads again on it. A
  // replace, not a reload, so the view transition (index.html) keeps this
  // page on screen until the new one has drawn: a reload gets none.
  // The reopen may have changed the actions' IDs (a prefix is in them):
  // this tab's view is saved under the new ones, so the new page draws
  // the same action at once. Unsaved text goes with the workspace, as on
  // a switch to another project.
  on('reopening', (b) => { S.reopening = !!b; });
  on('reload', (r) => {
    movedIDs = (r && r.moved) || {};
    S.switching = true;
    location.replace(location.href);
  });
  on('projects', (l) => { S.open = l || []; if (S.mode === 'picker' || S.overlay === 'projects') arrangePicker(true); });
  // The project closed (q or del in another tab, or this one): the
  // stream ends, and must not reconnect, which would open it again.
  on('closed', (ev) => {
    closeEvents();
    if (!leaving) goAfterClose(ev.key, ev.open, (S.boot ? S.boot.name : ev.key) + ' was closed' + (ev.by ? ' in ' + ev.by : '') + (ev.why ? ': ' + ev.why : ''));
  });
  on('quit', () => { S.mode = 'gone'; closeEvents(); });
  on('restarting', () => { S.restarting = true; S.mode = 'gone'; closeEvents(); });
  // xf web is stopping (ctrl+c in its terminal): the stream ends next,
  // and is opened again in case it comes back on the same port.
  on('stopping', () => { S.lost = 'stopped'; });
}

// closeEvents closes the events' socket for good: it is not opened again.
function closeEvents() {
  clearTimeout(retryTimer);
  const ws = events;
  events = null;
  if (ws) ws.close();
}

// A page the browser keeps to go back to (its back/forward cache) keeps
// its socket too, so xf web would never see that its last page has gone:
// the socket closes as the page goes, and opens again if it comes back.
let keptEvents = false;
window.addEventListener('pagehide', (e) => {
  keptEvents = e.persisted && !!(events || S.lost);
  if (keptEvents) closeEvents();
});
window.addEventListener('pageshow', (e) => {
  if (!e.persisted || !keptEvents) return;
  keptEvents = false;
  openEvents();
  if (S.mode === 'picker') readLeftovers();
});

// resync asks again for what may have changed while the stream was down.
async function resync() {
  try {
    const b = await get(bootPath(S.key, false));
    applyTheme(b.theme, b.themes, b.themeOwn);
    if (!b.project) return;
    S.run = b.project.run;
    S.history = b.project.history;
    setState(b.project.state, false);
    S.setup = null; // xf web may have started again, and count anew
    if (S.caps.setup) checkPickerAuth();
    readBranch();
    if (hooks.forgeStart) hooks.forgeStart();
    // Shells opened or closed while the stream was down.
    if (S.caps.terminal && S.terms.length) loadTerms().catch(() => {});
    redraw();
  } catch { /* the stream retries */ }
}

// ---- the engine's state ----

// setState takes the engine's state, from the boot or a state event.
export function setState(st, first) {
  const prev = S.state;
  S.state = st;
  // A compile can change what the project can do: its manifest says the
  // warehouse, where the dbt target stood in (ADR 0042).
  if (st.caps) {
    const wasOnDemand = isOnDemandWarehouse(S.caps);
    S.caps = st.caps;
    const nowOnDemand = isOnDemandWarehouse(S.caps);
    if (nowOnDemand) {
      ++authSeq;
      S.pickerAuth = null;
    } else if (!first && wasOnDemand) {
      checkPickerAuth();
    }
  }
  if (st.compiling && (!prev || !prev.compiling)) {
    S.compileStarted = Date.now();
    if (prev) { readGit(); readBranch(); }
  }
  if (st.watchErr && !S.watchNoticed) {
    S.watchNoticed = true;
    S.flash = 'file watching is off (' + st.watchErr + '); press ' + saveKey + ' to recompile';
  }
  if (st.notice && (!prev || prev.notice !== st.notice)) S.flash = st.notice;
  if (prev && st.impactSig !== prev.impactSig) recheckShowing();
  const hadErrors = prev ? prev.errors > 0 : false;
  const hadGraph = prev ? prev.hasGraph : false;
  // A failing compile's errors show in pane 2's errors tab, beside the
  // keys rather than over them; they are read again after each compile.
  if (st.errors > 0 && (!hadErrors || st.compiles !== prev.compiles)) readErrors(!hadErrors);
  if (st.errors > 0 && !hadErrors) S.errHidden = false;
  if (hadErrors && st.errors === 0) {
    S.errTab = false;
    if (S.overlay === 'errors') S.overlay = null;
    fitFocus();
  }
  // Opening e asks again for old failed dry runs: read their answers.
  if (S.overlay === 'errors' && !st.errors && prev && (st.dryRunErrors !== prev.dryRunErrors || st.warnings !== prev.warnings)) refreshErrorsOverlay();
  if (!prev || st.compiles !== prev.compiles) {
    if (S.sel) refreshView();
    else if (hadGraph && S.plainFile) adoptPlainFile();
    if (hooks.targetCompiled) hooks.targetCompiled();
    if (prev && hooks.sourceCompiled) hooks.sourceCompiled();
    if (prev && hooks.filesChanged) hooks.filesChanged();
    if (prev && hooks.depGraphCompiled) hooks.depGraphCompiled();
  }
  if (S.askProd) askProdOnce(st);
  if (st.hasGraph && (first || !hadGraph) && !S.sel) {
    // A file shown while there was no graph stays, with its action if it
    // has one.
    if (S.plainFile) { S.restoring = null; adoptPlainFile(); return; }
    if (S.restoring && takeRestoring(st)) return;
    // The file with no action shown last, when it is still there.
    // xf web <file> asks for one this way, which can have an action.
    if (S.boot.resume.file) { showPlainFile(S.boot.resume.file); adoptPlainFile(); return; }
    const resume = S.boot.resume.selected;
    if (resume) { selectAction(resume, { ...openedOn(st), file: S.openingFile || S.boot.resume.selectedFile || '' }); return; }
    if (st.focus) { selectAction(st.focus); return; }
    if (S.following && S.pendingEditor) { showEditorFile(S.pendingEditor); return; }
    if (S.overlay !== 'errors' && !scratchShowing() && !toTerm && !setupShown() && !S.askProd && S.overlay !== 'prod') { openPalette(); S.palette.auto = true; }
  }
  if (st.hasGraph && S.following && S.pendingEditor) showEditorFile(S.pendingEditor);
}

// plainFolder says the page is on a plain folder (ADR 0054), which has files,
// git and a terminal but no actions: what shows or runs those is left out.
export const plainFolder = () => !!(S.boot && S.boot.backend === 'folder');

export const hasErrors = () => S.state && S.state.errors > 0;

// ---- the selection ----

let viewSeq = 0;

// picked is the file an action was picked by (the tree, the palette's
// files), which may have listed it before a compile renamed it.
let picked = { id: '', file: '' };

// selectAction selects id, its file's actions in the Actions pane. With
// keepAnchor the pane stays on the actions it lists; opts.file is the
// file id was picked by.
export function selectAction(id, opts = {}) {
  if (!id) return;
  // The source pane's unsaved changes keep its file.
  if (hooks.sourceBlocks && hooks.sourceBlocks(id, opts)) return;
  picked = { id, file: opts.file || '' };
  S.plainFile = '';
  S.lastPane = null;
  S.rightPeek = '';
  const changedAction = S.sel !== id;
  S.sel = id;
  if (!opts.keepAnchor) S.anchor = id;
  S.recent = [id, ...S.recent.filter((x) => x !== id)].slice(0, 50);
  if (changedAction) {
    S.lineageCursor = 0;
  }
  // Load the file in parallel with /api/action whenever its path is already
  // known (or consume /api/boot's initialSource synchronously).
  if (selFile(id) && hooks.sourceView) hooks.sourceView();
  saveSession();
  fetchView(changedAction, opts.fallback);
  redraw();
}

// showPlainFile shows file, which has no action, in the source pane, and
// selects nothing; '' shows no file. backspace goes back to the action
// selected before.
export function showPlainFile(file) {
  if (S.view) S.lastPane = { pane: S.view.pane, anchor: S.view.anchor, file: S.view.file };
  if (S.sel) S.back.push(S.sel);
  if (S.plainFile !== file) S.rightPeek = '';
  S.plainFile = file;
  S.openingFile = '';
  S.sel = null;
  S.view = null;
  viewSeq++; // a view on its way is the old action's
  vim.setText(S.buf, [], true);
  fitFocus();
  if (hooks.sourceView) hooks.sourceView();
  saveSession();
  redraw();
}

// adoptPlainFile selects the action of the plain file shown, once a
// compile gives it one: a file opened while the compile that defines it
// ran (just after a branch switch), a new action's file, or one just
// renamed. Unsaved changes keep the file as it is.
async function adoptPlainFile() {
  const file = S.plainFile;
  if (hooks.sourceHolds && hooks.sourceHolds()) return;
  try {
    const r = await get('/api/files/action?file=' + encodeURIComponent(file));
    if (r.action && S.plainFile === file && !S.sel) selectAction(r.action);
  } catch { /* the next compile asks again */ }
}

let sessionTimer = null;
function saveSession() {
  if (!S.sel && !S.plainFile) return;
  clearTimeout(sessionTimer);
  sessionTimer = setTimeout(() => post('/api/session', { selected: S.sel || '', file: S.sel ? '' : S.plainFile, recent: S.recent }).catch(() => {}), 400);
}

function viewQuery() {
  const f = S.flags;
  const q = new URLSearchParams({
    id: S.sel, anchor: S.anchor || S.sel, incremental: S.incremental ? '1' : '0',
    deps: f.deps, dependents: f.dependents, full: f.full, api: f.api,
  });
  const file = selFile(S.sel);
  if (file) q.set('file', file);
  return '/api/action?' + q;
}

// selFile is the file action id was last seen in: the view's, or its
// buffer's. Should an edit to that file's config rename the action, the
// server answers with the action the file defines now.
export function selFile(id) {
  if (S.view && S.view.id === id && S.view.file) return S.view.file;
  if (picked.id === id && picked.file) return picked.file;
  return (hooks.bufferFile && hooks.bufferFile(id)) || '';
}

// renamed puts action now in place of id, which an edit renamed, as the
// selection and in the lists that name it.
function renamed(id, now) {
  if (S.sel === id) S.sel = now;
  const swap = (x) => (x === id ? now : x);
  S.recent = [...new Set(S.recent.map(swap))];
  S.back = S.back.map(swap);
  saveSession();
}

let refreshTimer = null;
// refreshView fetches the selected action again, soon: dry runs and table
// lookups arrive in bursts.
export function refreshView() {
  clearTimeout(refreshTimer);
  refreshTimer = setTimeout(() => fetchView(false), 80);
}

async function fetchView(reset, fallback) {
  if (!S.sel) return;
  const seq = ++viewSeq;
  const id = S.sel;
  try {
    const v = await get(viewQuery());
    if (seq !== viewSeq) return;
    // The same action under a new name keeps its place in the panes.
    const sameAction = S.view && (S.view.id === v.id || (S.view.id === id && S.view.file === v.file));
    if (v.id !== id) renamed(id, v.id);
    externalTab(S.view, v);
    if (v.external && S.focus === 'run') S.focus = 'actions'; // a declaration has no run pane
    if (!v.defer && S.focus === 'defer') { S.focus = 'sql'; S.zoomed = false; } // defer to prod went off
    S.view = v;
    S.openingFile = '';
    if (S.anchor !== v.anchor) S.anchor = v.anchor;
    vim.setText(S.buf, v.sql.plain, reset || !sameAction);
    if (hooks.sourceView) hooks.sourceView();
    if (S.cols.of !== v.id) {
      S.cols = { ...S.cols, name: '', type: '', typing: false, cursor: 0, of: v.id };
    }
    const rows = lineageRows();
    if (reset || !sameAction || S.lineageCursor >= rows.length || !rows[S.lineageCursor] || !rows[S.lineageCursor].ref) {
      S.lineageCursor = rows.findIndex((r) => r.ref);
      if (S.lineageCursor < 0) S.lineageCursor = 0;
    }
  } catch (e) {
    if (seq !== viewSeq) return;
    if (e.status === 404) {
      // Gone in a recompile: nothing is selected.
      if (fallback && fallback !== id) { selectAction(fallback); return; }
      // A file picked whose action is gone still opens, with nothing
      // selected until a compile gives it one; a file already open in the
      // source pane stays open too (so a deleted file can show that it is
      // no longer on disk rather than turning into "no action selected").
      const file = (picked.id === id && picked.file)
        || (S.view && S.view.id === id && S.view.file && hooks.sourceFile && hooks.sourceFile() === S.view.file && S.view.file);
      if (S.sel === id && file) { S.sel = null; showPlainFile(file); return; }
      if (S.sel === id) { S.sel = null; S.view = null; vim.setText(S.buf, [], true); }
    } else if (e.status !== 409) {
      S.flash = e.message;
    }
  }
  redraw();
}

// externalTab opens pane 2 on a declaration's columns, or on a declared
// view's SQL once its table's type is known (ADR 0015), each once per
// action and type, so tab still switches. The tab the other actions had
// comes back when one of them is selected.
export function externalTab(prev, v) {
  const was = !!(prev && prev.external);
  if (!v.external) {
    if (was && S.cols.ownShown != null) { S.cols.shown = S.cols.ownShown; S.cols.ownShown = null; }
    S.cols.autoFor = null;
    return;
  }
  if (!was) S.cols.ownShown = S.cols.shown;
  const key = v.id + ' ' + (v.tableType || '');
  if (S.cols.autoFor === key) return;
  S.cols.autoFor = key;
  S.cols.shown = !/VIEW$/.test(v.tableType || '');
}

// paneActions are the Actions pane's actions.
export const paneActions = () => (S.view ? S.view.pane : S.lastPane ? S.lastPane.pane : []);

export function selectInPane(id) {
  const anchor = S.view ? S.view.anchor : S.lastPane ? S.lastPane.anchor : S.sel;
  selectAction(id, { keepAnchor: true });
  S.anchor = anchor;
}

function moveInActions(dir) {
  if (S.view && S.view.externals && hooks.moveInExternals) { hooks.moveInExternals(dir); return; }
  const acts = paneActions();
  if (!acts.length) return;
  let i = Math.max(acts.findIndex((a) => a.id === S.sel), 0);
  // With nothing selected (a plain file shown), j picks the first and k
  // the last.
  if (!S.sel) i = dir < 0 ? acts.length - 1 : 0;
  else if (dir === -2) i = 0;
  else if (dir === 2) i = acts.length - 1;
  else i = Math.min(Math.max(i + dir, 0), acts.length - 1);
  if (acts[i].id !== S.sel) selectInPane(acts[i].id);
}

function cycleInFile(dir) {
  const acts = S.view && S.view.externals && hooks.externalRows ? hooks.externalRows() : paneActions();
  if (acts.length < 2) { say((S.view && S.view.alone) || 'no other actions in this file'); return; }
  const i = acts.findIndex((a) => a.id === S.sel);
  selectInPane(acts[(i + dir + acts.length) % acts.length].id);
}

// lineageRows are the Lineage pane's rows: a header per section, its
// entries, or a "none".
export function lineageRows() {
  const v = S.view;
  if (!v) return [];
  const rows = [];
  const section = (title, list) => {
    rows.push({ header: `${title} (${list.length})` });
    if (!list.length) rows.push({ none: true });
    list.forEach((ref, i) => rows.push({ ref, last: i === list.length - 1 }));
  };
  section('upstream', v.lineage.up);
  section('downstream', v.lineage.down);
  return rows;
}

const lineageSelected = () => { const r = lineageRows()[S.lineageCursor]; return r && r.ref; };

function moveLineage(dir) {
  const rows = lineageRows();
  for (let i = S.lineageCursor + dir; i >= 0 && i < rows.length; i += dir) {
    if (rows[i].ref) { S.lineageCursor = i; return; }
  }
}

function lineageToEnd(dir) {
  const rows = lineageRows();
  const idx = rows.map((r, i) => (r.ref ? i : -1)).filter((i) => i >= 0);
  if (idx.length) S.lineageCursor = dir < 0 ? idx[0] : idx[idx.length - 1];
}

export function jumpTo(ref) {
  if (!ref) return;
  if (ref.unknown) { say(ref.id + ' is not defined in this project'); return; }
  if (S.sel) S.back.push(S.sel);
  selectAction(ref.id, { file: ref.file });
}

// goBack selects the action before the last jump (enter in lineage, gd).
export function goBack() {
  const id = S.back.pop();
  if (!id) { say('no earlier action to go back to'); return; }
  selectAction(id, { fallback: null });
}

// ---- the editor ----

function onEditor(ev) {
  S.lastEditor = ev.file;
  S.editorActions = ev.actions || [];
  if (!S.following || !S.state || !S.state.hasGraph || followHeld()) {
    S.pendingEditor = ev.file;
    // With autosave on, the source pane saves and following goes on.
    if (S.following && followHeld() && hooks.sourceFlush) hooks.sourceFlush();
    return;
  }
  showEditorFile(ev.file, ev.actions);
}

// followHeld says the source pane's unsaved changes hold following the
// editor: it goes on once they are saved or discarded.
export const followHeld = () => !!(hooks.sourceHolds && hooks.sourceHolds());

// followWaits says the hold is one to show: autosave saves the changes
// as soon as the editor moves, so with it on following never waits.
export const followWaits = () => followHeld() && !(hooks.sourceAutosaves && hooks.sourceAutosaves());

// followPending shows the file the editor moved to while following was
// held.
export function followPending() {
  if (S.following && S.pendingEditor && S.state && S.state.hasGraph && !followHeld()) showEditorFile(S.pendingEditor);
}

async function showEditorFile(file, actions) {
  S.pendingEditor = '';
  if (!actions) {
    try {
      const b = await get('/api/boot');
      actions = b.project && b.project.editorFile.file === file ? b.project.editorFile.actions : null;
    } catch { actions = null; }
  }
  // A file with no action is shown on its own (ADR 0006).
  if (!actions || !actions.length) { if (S.plainFile !== file) showPlainFile(file); return; }
  if (S.view && S.view.file === file) return; // keep whichever of its actions was picked
  if (S.sel) S.back.push(S.sel);
  selectAction(actions[0]);
}

function toggleFollow() {
  if (!S.caps.follow) { say('not following an editor: open the project in an editor running xf lsp'); return; }
  S.following = !S.following;
  if (!S.following) { say('following the editor paused (F resumes)'); return; }
  say('following the editor');
  if (S.pendingEditor || S.lastEditor) showEditorFile(S.pendingEditor || S.lastEditor);
}

async function openInEditor() {
  if (!S.caps.open) { say('o needs an editor'); return; }
  if (!S.view || !S.view.file) { say('no file to open'); return; }
  try {
    const r = await post('/api/open', { id: S.view.id });
    // A terminal editor can't open from the page: pick another, which
    // then opens the file.
    if (r.kind === 'editor') { openEditorPicker(S.view.id, true); return; }
    say(r.message);
  } catch (e) { say(e.message); }
}

// ---- the editor o opens files with ----

// openEditorPicker lists the editors o could open files with; open is the
// action whose file to open once one is picked, and blocked says o just
// failed with the editor it has.
export async function openEditorPicker(open, blocked) {
  S.zoomed = false;
  S.overlay = 'editor';
  S.editor = { loading: true, open: open || null, blocked: !!blocked, cursor: 0, custom: '', project: false, saving: false, err: '' };
  redraw();
  try {
    Object.assign(S.editor, await get('/api/editor'), { loading: false });
    const rows = editorRows();
    const cur = rows.findIndex((r) => r.command === S.editor.current);
    S.editor.cursor = Math.max(cur, rows.findIndex((r) => r.found), 0);
  } catch (e) { S.overlay = null; say(e.message); }
  redraw();
}

// editorRows are the picker's rows: the editors on PATH, then the ones
// that aren't (shown, not picked), then a command of your own.
export function editorRows() {
  const e = S.editor;
  if (!e || !e.choices) return [];
  const found = e.choices.filter((c) => c.found), missing = e.choices.filter((c) => !c.found);
  return [...found, { custom: true, found: true }, ...missing];
}

export async function pickEditor() {
  const e = S.editor;
  const row = editorRows()[e.cursor];
  if (!row || !row.found || e.saving) return;
  const command = row.custom ? e.custom.trim() : row.command;
  if (!command) { e.err = 'type the command that opens your editor, e.g. code'; redraw(); return; }
  e.saving = true; e.err = '';
  redraw();
  try {
    const r = await post('/api/editor', { command, project: e.project, open: e.open || '' });
    S.overlay = null;
    S.editor = null;
    say(r.message);
  } catch (err) {
    e.saving = false;
    e.err = err.message;
  }
  redraw();
}

export function editorKey(k) {
  const e = S.editor;
  const rows = editorRows();
  const move = (d) => {
    let i = e.cursor;
    do { i += d; } while (i >= 0 && i < rows.length && !rows[i].found);
    if (i >= 0 && i < rows.length) e.cursor = i;
  };
  switch (k) {
    case 'esc': case 'q': S.overlay = null; S.editor = null; return true;
    case 'j': case 'down': move(1); return true;
    case 'k': case 'up': move(-1); return true;
    case 'tab': case 'p': e.project = !e.project; return true;
    case 'enter': pickEditor(); return true;
  }
  return true;
}

// ---- copying ----

export async function copy(text, what) {
  let ok = false;
  if (navigator.clipboard && window.isSecureContext) {
    try {
      await navigator.clipboard.writeText(text);
      ok = true;
    } catch {}
  }
  if (!ok) {
    const ta = document.createElement('textarea');
    ta.value = text;
    ta.style.position = 'fixed';
    ta.style.left = '-9999px';
    ta.style.top = '0';
    document.body.append(ta);
    ta.focus();
    ta.select();
    try {
      ok = document.execCommand('copy');
    } catch {}
    ta.remove();
  }
  if (!ok && S.localClipboard) {
    try {
      await post('/api/clipboard', { text });
      ok = true;
    } catch {}
  }
  if (what) say(what);
}

export function yank(text, lines, linewise) {
  let msg;
  if (linewise || lines > 1) msg = `copied ${lines} line${lines === 1 ? '' : 's'}`;
  else { const n = Array.from(text).length; msg = `copied ${n} character${n === 1 ? '' : 's'}`; }
  return copy(text, msg);
}

function copyTarget(ref) {
  if (!ref) { say('no action selected'); return; }
  const name = '`' + ref.id + '`';
  copy(name, 'copied ' + name);
}

// openRoot is the open project's root, '' for none: what is kept for one
// project is checked against it before it is used.
export const openRoot = () => (S.mode === 'project' && S.boot && S.boot.root) || '';

// absPath is file (relative to the root, with /) as the system writes it.
export const absPath = (file) => S.boot.root + S.boot.sep + file.split('/').join(S.boot.sep);

function copyPath(ref) {
  if (!ref) { say('no action selected'); return; }
  if (!ref.file) { say(ref.id + ' is not defined in a file of this project'); return; }
  if (S.copiedRel === ref.id) {
    S.copiedRel = null;
    const abs = absPath(ref.file);
    copy(abs, 'copied ' + abs);
    return;
  }
  copy(ref.file, 'copied ' + ref.file + ' · Y again copies the absolute path');
  S.copiedRel = ref.id;
}

// tablesSite is where u opens a table: Databricks' Catalog Explorer,
// Snowflake's Snowsight, or the BigQuery console.
export const tablesSite = () => S.caps.warehouse === 'databricks' ? 'Catalog Explorer' : S.caps.warehouse === 'snowflake' ? 'Snowsight' : 'BigQuery';

// noTable is why an action of kind has no table to open, on its dimmed
// row in a right-click menu.
export function noTable(kind) {
  if (kind === 'operation') return 'operation without output';
  return kind ? 'no table for ' + kind : 'no table to open';
}

function openTable(ref) {
  if (!ref) { say('no action selected'); return; }
  if (!ref.consoleUrl) { say('u opens a table or view in ' + tablesSite() + '; ' + ref.id + ' has none'); return; }
  openLink(ref.consoleUrl);
  say('opening ' + ref.id + ' in ' + tablesSite());
}

// openDepGraph opens the dependency graph page (graph.js, not in the
// first load) on the action id, else as it was left (ADR 0047).
export function openDepGraph(id) { import('./graph.js').then((m) => m.openDepGraph(id)); }

// popoutDepGraphFresh opens a fresh popped-out Dependency graph window
// synchronously so window.open keeps browser user activation before
// graph.js is loaded.
export function popoutDepGraphFresh(opts = {}) {
  if (!S.key) return false;
  if (!S.state || !S.state.hasGraph) { say('the project hasn\'t compiled yet'); redraw(); return false; }
  const win = window.open(depGraphPopoutURL(S.key, '', opts), '_blank', popoutFeatures(opts.dropPos));
  if (!win) { say('the browser blocked the new window: allow pop-ups for xf web'); redraw(); return false; }
  try { win.opener = null; } catch { /* cross-context */ }
  return true;
}

// checkModel checks the selected model on the Databricks SQL warehouse,
// which starts it when it is stopped (ADR 0042); the answer comes in its
// details and columns. With no warehouse chosen, it asks for one first.
export async function checkModel() {
  if (!S.caps.check) { say('K checks a Databricks or Snowflake model; this project dry runs on its own'); return; }
  const v = S.view;
  if (!v) { say('no model selected'); return; }
  const r = await post('/api/check', { id: v.id });
  if (r.kind === 'warehouse') { openWarehousePicker(); return; }
  const wh = S.caps.warehouse === 'snowflake' ? 'virtual warehouse' : 'SQL warehouse';
  say(r.ok ? 'checking ' + v.label + ' on the ' + wh : r.message);
}

// openWarehousePicker lists the workspace's SQL warehouses to choose the
// one checks and queries run on (databricks.js, loaded the first time);
// then runs once one is chosen, else the model is checked.
export function openWarehousePicker(then) {
  import('./databricks.js').then((m) => m.openWarehousePicker(then));
}

// openProfilePicker lists ~/.databrickscfg profiles for standalone Databricks
// scratch (databricks.js, loaded the first time).
export function openProfilePicker(then) {
  import('./databricks.js').then((m) => m.openProfilePicker(then));
}

// ---- panes ----

// rightPanes are the panes inside pane 2, the right-hand column.
const rightPanes = ['actions', 'lineage', 'run', 'defer', 'sql'];

export function setFocus(p) {
  clearVimSeq();
  // A hidden pane 2 comes back only with its own key.
  if (rightPanes.includes(p) && !rightShown()) { sayRightHidden(); return; }
  // Beside a Markdown file pane 2 is the preview alone.
  if (rightPanes.includes(p) && previewShown()) p = 'sql';
  // Lineage is a tab of the box the SQL is in: while it shows, that box's
  // keys are lineage's.
  else if (p === 'sql' && S.lineageOpen) p = 'lineage';
  S.focus = p;
  if (p === 'lineage') { S.lineageOpen = true; S.errTab = false; }
  if (p === 'source') {
    if (hooks.sourceFocus) hooks.sourceFocus();
  } else {
    if (hooks.sourceBlur) hooks.sourceBlur();
  }
}

// rightKey is pane 2's key, named as this machine has it.
export const rightKey = () => (onMac ? '⌥⌘b' : 'ctrl+alt+b');
const rightStoreKey = () => 'xf-web:right-hidden:' + (S.boot ? S.boot.root : '');

function readRightHidden() {
  try { return localStorage.getItem(rightStoreKey()) === '1'; } catch { return false; }
}

// autoHides says autoHidePane2 is on and the source pane shows a file
// with no action, such as a Python script or a CI file: pane 2 has
// nothing of it to show.
const autoHides = () => !!(S.boot && S.boot.autoHidePane2 && S.plainFile && !S.view && !previewShown());

// previewShown says pane 2 shows the source pane's file rendered: a
// Markdown file (markdown.js, ADR 0027).
export const previewShown = () => !!(S.plainFile && !S.view && hooks.sourceLang && hooks.sourceLang() === 'markdown');
const autoHidden = () => autoHides() && S.rightPeek !== S.plainFile;

// rightShown is whether pane 2 shows: it does unless it was hidden, or
// autoHidePane2 hides it, and always while the source pane is hidden, so
// the page is never empty (the source pane's choice is the same for every
// project, pane 2's is not). While the compile fails it shows, for its
// errors tab, unless ⌥⌘b hid it during that failure: no file has an
// action then, so autoHidePane2 would hide it beside every file. In a plain
// folder it has only a Markdown file's preview to show.
export const rightShown = () => plainFolder() ? previewShown() && !S.rightHidden : !sourceShown() || (hasErrors() ? !S.errHidden : !(S.rightHidden || autoHidden()));

// fitFocus gives the keys to the source pane when pane 2, which had them,
// has gone.
export function fitFocus() {
  if (rightShown() || !rightPanes.includes(S.focus)) return;
  S.zoomed = false;
  setFocus('source');
}

function sayRightHidden() {
  say(plainFolder() && !previewShown() ? nothingToPreview : 'preview panel hidden: ' + rightKey() + ' shows it');
}
const nothingToPreview = 'nothing to preview: in a folder the preview panel is for Markdown files';

// homeFocus is where the keys go when the pane that had them goes away.
const homeFocus = () => (rightShown() ? 'sql' : 'source');

// toggleRight is ⌥⌘b (ctrl+alt+b off a Mac): it hides and shows pane 2,
// as VS Code's secondary side bar, leaving the source pane the width, for
// a side by side difference. The keys stay where they are, unless they
// were in pane 2. Beside a file autoHidePane2 hides it for, it shows pane
// 2 for that file alone, and hides it again. While the compile fails it
// hides and shows pane 2 for that failure alone, keeping the choice made
// for a clean compile.
export function toggleRight() {
  if (!sourceShown()) { say('source is hidden: E shows it'); return; }
  if (plainFolder() && !previewShown()) { say(nothingToPreview); return; }
  if (hasErrors()) { S.errHidden = !S.errHidden; fitFocus(); return; }
  if (!rightShown()) {
    setRightHidden(false);
    if (autoHides()) S.rightPeek = S.plainFile;
  } else if (autoHides()) S.rightPeek = '';
  else setRightHidden(true);
  fitFocus();
}

function setRightHidden(hidden) {
  S.rightHidden = hidden;
  try { localStorage.setItem(rightStoreKey(), hidden ? '1' : '0'); } catch { /* hidden this page only */ }
}

// toggleLineage is O: it shows pane 2's lineage tab, with the keys, and
// from the lineage tab goes back to the SQL.
function toggleLineage() {
  if (!rightShown()) { sayRightHidden(); return; }
  if (S.lineageOpen && S.focus === 'lineage') {
    S.lineageOpen = false;
    S.focus = 'sql';
    return;
  }
  if (S.zoomed === true && S.focus !== 'sql' && S.focus !== 'lineage') S.zoomed = false;
  setFocus('lineage');
}

// panelRight says panelPosition is right: the log/terminal panel sits on the
// right of the workspace (and of the Checks page's report) instead of
// underneath.
export const panelRight = () => !!(S.boot && S.boot.panelPosition === 'right');

// togglePanelPosition moves the panel between bottom and right, saving it to
// the user's config so every open tab follows.
export async function togglePanelPosition() {
  const next = panelRight() ? 'bottom' : 'right';
  if (S.boot) S.boot.panelPosition = next;
  redraw();
  try {
    await post('/api/settings', { level: 'user', key: 'panelPosition', value: next });
    say('panel moved to the ' + next);
  } catch (e) {
    say('panel moved to the ' + next + ' (this tab only: ' + e.message + ')');
  }
}

const showHiddenFiles = () => !(S.boot && S.boot.showHiddenFiles === false);

async function toggleShowHiddenFiles() {
  const next = !showHiddenFiles();
  if (S.boot) S.boot.showHiddenFiles = next;
  if (hooks.filesChanged) hooks.filesChanged();
  redraw();
  const verb = next ? 'showing' : 'hiding';
  try {
    await post('/api/settings', { level: 'user', key: 'showHiddenFiles', value: String(next) });
    say(verb + ' hidden and ignored files');
  } catch (e) {
    say(verb + ' hidden and ignored files (this tab only: ' + e.message + ')');
  }
}

// toggleVimMode turns vim mode on or off in the editors, saving it to the
// user's config so every open tab follows.
export async function toggleVimMode(flash = say) {
  const next = !vimOn();
  if (S.boot) S.boot.vimMode = next;
  noteVimMode(next);
  if (!next) { S.buf.visual = vim.VISUAL_NONE; S.buf.pendingY = false; }
  if (hooks.vimMode) hooks.vimMode(next);
  redraw();
  const label = next ? 'vim mode on' : 'vim mode off';
  try {
    await post('/api/settings', { level: 'user', key: 'vimMode', value: String(next) });
    flash(label);
  } catch (e) {
    flash(label + ' (this tab only: ' + e.message + ')');
  }
}

// togglePanel is ⌘j (ctrl+j off a Mac), as VS Code's: it hides the log
// pane, or shows it again on the tab it showed last, the terminal's too,
// with the keys.
export function togglePanel() {
  if (S.showLog) {
    if (S.logTab === 'term' && document.activeElement instanceof HTMLElement) document.activeElement.blur();
    S.showLog = false;
    if (S.focus === 'log') S.zoomed = false;
    leaveLog();
    return;
  }
  if (!logTabs().includes(S.logTab)) S.logTab = logTabs()[0];
  S.showLog = true;
  setFocus('log');
}

// toggleLog is L. From the terminal tab it goes to the log tab. Closing the log while it has the keys gives
// them to the source editor in vim's normal mode, as VS Code's terminal
// hands them back to the editor.
export function toggleLog() {
  if (plainFolder()) { togglePanel(); return; }
  if (S.logTab === 'term') {
    S.logTab = 'log';
    if (S.showLog) { setFocus('log'); return; }
  }
  S.showLog = !S.showLog;
  if (S.showLog) { setFocus('log'); return; }
  if (S.focus === 'log') S.zoomed = false;
  leaveLog();
}

function leaveLog() {
  if (S.focus !== 'log') return;
  if (!sourceShown()) { S.focus = homeFocus(); return; }
  setFocus('source');
  if (hooks.sourceReturn) hooks.sourceReturn();
}

// toggleTerm is ctrl+` (on a Mac too, as VS Code's; ⌘` as well where
// macOS leaves it to the page): it shows the log pane's terminal tab and
// gives it the keys, or hides the pane when the terminal already has them.
export function toggleTerm() {
  if (S.showLog && S.logTab === 'term' && S.focus === 'log') {
    if (document.activeElement instanceof HTMLElement) document.activeElement.blur();
    S.showLog = false;
    S.zoomed = false;
    leaveLog();
    return;
  }
  S.showLog = true;
  S.logTab = 'term';
  setFocus('log');
}

// showTerm shows the log pane's terminal tab and gives it the keys.
export function showTerm() {
  S.showLog = true;
  S.logTab = 'term';
  setFocus('log');
}

// termReserved says xf keeps a key while the terminal has the keys:
// ctrl+0…3 (go to a pane), ctrl+j and ⌘j (the panel), ⌘f in xf app
// (find in page), ctrl+` and ⌘` (the terminal), ctrl+shift+` (a new
// one), alt+w (close it), alt+z and ⌘z (zoom it), ⌥⌘←/→ (the log pane's
// next tab) and the palette.
export function termReserved(e) {
  if (isTermZoomKey(e) || logTabKey(e) || isNewTermKey(e) || isTermCloseKey(e)) return true;
  if (e.altKey) return false;
  const k = e.key.length === 1 ? e.key.toLowerCase() : e.key;
  if (e.ctrlKey && !e.metaKey && !e.shiftKey && k.length === 1 && '0123'.includes(k)) return true;
  if ((e.ctrlKey || e.metaKey) && !e.shiftKey && k === 'j') return true;
  if (globalThis.xfApp && e.metaKey && !e.ctrlKey && !e.shiftKey && k === 'f') return true;
  if (isTermKey(e)) return true;
  return isP(e, false) || isP(e, true);
}

// isTermKey is ⌘` and ctrl+` on a Mac, ctrl+` off one: the terminal.
// Read by code, so a keyboard whose backquote key types another letter
// has it too.
export const isTermKey = (e) => e.code === 'Backquote' && !e.altKey && !e.shiftKey &&
  (e.ctrlKey ? !e.metaKey : onMac && e.metaKey);

// isNewTermKey is ctrl+shift+`, as VS Code's: another shell, in a tab of
// its own. Read by code, since shift makes the key ~ on most keyboards.
export const isNewTermKey = (e) => e.code === 'Backquote' && e.ctrlKey && e.shiftKey && !e.altKey && !e.metaKey;

// isTermCloseKey is alt+w (⌥w on a Mac) in the terminal: close the shell
// shown, as alt+z zooms it. ⌘w and ctrl+w close the browser's tab, and
// ctrl+shift+w its window. Read by code: option changes the key a Mac
// reports.
export const isTermCloseKey = (e) => e.code === 'KeyW' && e.altKey && !e.ctrlKey && !e.metaKey && !e.shiftKey;

// termZoomed says the terminal tab fills the window.
const termZoomed = () => S.showLog && S.logTab === 'term' && S.focus === 'log' && S.zoomed;

// zoomTerm shows the terminal tab zoomed, with the keys.
function zoomTerm() {
  S.showLog = true;
  S.logTab = 'term';
  setFocus('log');
  S.zoomed = true;
}

// zoomLogKey zooms the log pane, or puts it back, on ⌘z, ctrl+z or alt+z
// while it has the keys, on any tab (log, jobs, history, preview, the
// terminal's outside the shell), as ⌘z zooms the terminal from inside it.
// A box, an editor and the shell keep the key: there
// it undoes or is the shell's. It says whether it took the key.
export function zoomLogKey(e) {
  if (!(isTermZoomKey(e) || isPreviewZoomKey(e))) return false;
  if (S.mode !== 'project' || S.focus !== 'log' || !S.showLog || S.overlay || S.checks) return false;
  const t = e.target;
  if (typeof Element !== 'undefined' && t instanceof Element && t.closest('input, textarea, .xterm, .cm-editor')) return false;
  S.zoomed = !S.zoomed;
  return true;
}

// zoomPane2Key zooms the whole preview panel (pane 2), or puts it back, on
// ⌘z or ctrl+z while one of its sections has the keys (actions, lineage,
// run, defer, sql, columns, errors, preview); the palette's "View: zoom
// pane" zooms the section alone, and ⌘z over that zooms the panel. S.zoomed is then 'pane2'.
// A box, an editor and the shell keep the key: there it undoes or is the
// shell's. It says whether it took the key.
export function zoomPane2Key(e) {
  if (!isPreviewZoomKey(e)) return false;
  if (S.mode !== 'project' || !rightPanes.includes(S.focus) || !rightShown() || S.overlay || S.checks || S.depGraph || S.inspector) return false;
  const t = e.target;
  if (typeof Element !== 'undefined' && t instanceof Element && t.closest('input, textarea, .xterm, .cm-editor')) return false;
  S.zoomed = S.zoomed === 'pane2' ? false : 'pane2';
  return true;
}

// isPreviewZoomKey is ⌘z or ctrl+z (ctrl+z alone off a Mac): the
// Markdown preview's zoom. Read by code, as the terminal's zoom is.
export const isPreviewZoomKey = (e) => e.code === 'KeyZ' && !e.altKey && !e.shiftKey &&
  (e.ctrlKey ? !e.metaKey : onMac && e.metaKey);

// togglePreviewZoom gives the Markdown preview the keys and zooms it, or
// unzooms it when it is zoomed with them already.
export function togglePreviewZoom() {
  if (!previewShown()) return false;
  if (S.focus === 'sql' && S.zoomed) { S.zoomed = false; return true; }
  setFocus('sql');
  S.zoomed = true;
  return true;
}

// toggleTermZoom is ⌘z (alt+z) in the terminal, and the palette's "View:
// zoom terminal": zoom it, or put it back.
export function toggleTermZoom() {
  if (termZoomed()) S.zoomed = false;
  else zoomTerm();
}

// isTermZoomKey is alt+z everywhere (⌥z on a Mac) and ⌘z on a Mac too,
// which zooms the terminal. A terminal never sees ⌘, so
// ⌘z costs the shell nothing; ctrl+z stays the shell's (it suspends a
// command). Read by code: option changes the key a Mac reports.
export const isTermZoomKey = (e) => e.code === 'KeyZ' && !e.ctrlKey && !e.shiftKey &&
  (e.altKey ? !e.metaKey : onMac && e.metaKey);

// logTabKey is ⌥⌘→ (ctrl+alt+→ off a Mac), the log pane's next tab, as 1,
// and ⌥⌘← its tab before, as -1; any other key is 0. Read from inside
// the terminal too, where tab is the shell's.
export function logTabKey(e) {
  if (e.shiftKey || !e.altKey || !(onMac ? e.metaKey && !e.ctrlKey : e.ctrlKey && !e.metaKey)) return 0;
  return e.key === 'ArrowRight' ? 1 : e.key === 'ArrowLeft' ? -1 : 0;
}

// termHasKey says a key event is the terminal's: typed in it, and not
// one xf keeps. xf's key handlers leave such a key alone.
export function termHasKey(e) {
  return e.target instanceof Element && !!e.target.closest('.xterm') && !termReserved(e);
}

// termCopyKey says a key copies the terminal's selection off a Mac, where
// ⌘c does: ctrl+shift+c always, as in Linux's terminals, and ctrl+c while
// text is selected, else it is the shell's interrupt. Read by keyCode, as
// xterm reads ctrl+c, so a keyboard in another script has it too.
export function termCopyKey(e, selected, mac = onMac) {
  return !mac && e.keyCode === 67 && e.ctrlKey && !e.metaKey && !e.altKey && (e.shiftKey || selected);
}

// termLinkClick says a click on a link in the terminal opens it: ⌘ held on
// a Mac (ctrl+click is its right click), ctrl elsewhere, as in VS Code. A
// plain click only selects or gives the terminal the keys.
export const termLinkClick = (e, mac = onMac) => (mac ? e.metaKey : e.ctrlKey);

// termFocused says the terminal has the keys.
export const termFocused = () => typeof document !== 'undefined' && typeof Element !== 'undefined' && document.activeElement instanceof Element && !!document.activeElement.closest('.xterm');

// pageFindHasKeys says xf app's in-page find bar currently has focus, so
// views and blur handlers do not steal focus back on redraw.
export const pageFindHasKeys = () => typeof document !== 'undefined' && typeof Element !== 'undefined' && document.activeElement instanceof Element && !!document.activeElement.closest('.page-find');

// pageFindKey classifies a keydown event for xf app's window-wide find HUD
// ('open', 'next', 'prev', 'selection', 'close', or ''). Cmd+F / Cmd+G /
// Shift+Cmd+G / Cmd+E work from anywhere (including inside CodeMirror
// editors, so finding searches both code and surrounding UI like results,
// settings and previews). Ctrl+F opens it outside editors, inputs and the
// terminal (and inside editors when vimMode is off, handled after ctrl+x).
export function pageFindKey(e, { inEditor = false, inTerm = false, inInput = false, inFind = false, hasLoaded = false, barOpen = false } = {}) {
  if (e.defaultPrevented || e.altKey) return '';
  const k = e.key && e.key.length === 1 ? e.key.toLowerCase() : e.key;
  if (e.metaKey && !e.ctrlKey) {
    if (!e.shiftKey && k === 'f') return 'open';
    if (k === 'g' && hasLoaded) return e.shiftKey ? 'prev' : 'next';
    if (!e.shiftKey && k === 'e') return 'selection';
  }
  if (e.ctrlKey && !e.metaKey && !e.shiftKey && k === 'f' && !inEditor && !inTerm && (!inInput || inFind)) {
    return 'open';
  }
  if (k === 'Escape' && !e.metaKey && !e.ctrlKey && !e.shiftKey && barOpen && !inEditor && !inTerm) {
    return 'close';
  }
  return '';
}

function focusLog() {
  if (S.showLog) setFocus('log');
  else if (plainFolder()) say('the panel is hidden: ctrl+j shows it');
  else say('no log yet: r runs the selected action (L shows the log)');
}

function toggleIncremental() {
  S.incremental = !S.incremental;
  if (!S.view || !S.view.hasIncremental) say('v only applies to incremental tables with an incremental variant');
  fetchView(false);
}

function toggleColumns() {
  S.cols.shown = !S.cols.shown;
  S.cols.typing = false;
  S.buf.visual = vim.VISUAL_NONE;
  if (S.cols.shown) setFocus('sql');
}

// columnsOrSQL is c: pane 2's lower box goes round sql, columns and
// lineage, from pane 2 or the log, and it gives that section the keys, so
// z zooms it (ADR 0017). From the errors tab it goes to the columns.
function columnsOrSQL() {
  if (!rightShown()) { sayRightHidden(); return; }
  if (S.zoomed === true && S.focus !== 'sql' && S.focus !== 'lineage') S.zoomed = false;
  const on = sqlTabOn();
  const next = on === 'columns' ? 'lineage' : on === 'lineage' ? 'sql' : 'columns';
  pickSQLTab(next);
  S.cols.typing = false;
  S.buf.visual = vim.VISUAL_NONE;
  setFocus(next === 'lineage' ? 'lineage' : 'sql');
}

// pane2Default puts pane 2's lower box on the pane2Tab setting's tab, sql
// or columns: as a new browser tab starts, and once the setting changes.
// A declaration shown keeps its own tab (ADR 0015) and the setting's
// comes back with the next action.
export function pane2Default(tab) {
  const shown = tab === 'columns';
  if (S.cols.ownShown != null) S.cols.ownShown = shown;
  else S.cols.shown = shown;
}

export const columnsFocused = () => S.cols.shown && !errorsTabShown() && S.focus === 'sql';

const sourceShown = () => !!(hooks.sourceShownNow && hooks.sourceShownNow());

export function filteredColumns() {
  return filterColumns(S.view ? S.view.columns.fields : [], S.cols.name, S.cols.type);
}

// filterColumns are the fields whose name or description has name and
// whose type has type, as the columns tab's two boxes filter them: those
// whose name has it first, then those only described by it.
export function filterColumns(fields, name, type) {
  name = (name || '').trim().toLowerCase();
  type = (type || '').trim().toLowerCase();
  if (!name && !type) return fields;
  const typed = fields.filter((f) => f.type.toLowerCase().includes(type));
  const named = (f) => f.name.toLowerCase().includes(name);
  return [...typed.filter(named), ...typed.filter((f) => !named(f) && (f.description || '').toLowerCase().includes(name))];
}

// ---- runs ----

function onRun(v) {
  const had = S.run;
  if (!had || v.seq !== had.seq) {
    // A new run (maybe from another page): its log is fetched whole.
    S.run = { ...v, lines: v.lines || [] };
    if (v.seq && !S.showLog) S.showLog = true;
    if (v.seq && (S.logTab === 'history' || (S.logTab === 'term' && !termFocused()))) S.logTab = 'log';
    S.logFollow = true;
    if (!v.lines) get('/api/run').then((r) => { S.run = r; redraw(); }).catch(() => {});
    return;
  }
  S.run = { ...v, lines: had.lines };
  if (!v.running && had.running) refreshView();
}

function onLog(ev) {
  const r = S.run;
  if (!r || r.seq !== ev.seq) return;
  if (ev.from !== r.lines.length) {
    get('/api/run').then((v) => { S.run = v; redraw(); }).catch(() => {});
    return;
  }
  r.lines = r.lines.concat(ev.lines);
  r.lineCount = r.lines.length;
}

export const running = () => !!(S.run && S.run.running);

function runPreview() { return S.view ? S.view.run : null; }

function startRun() {
  if (running()) { say('a run is already in progress (ctrl+c cancels it)'); return; }
  if (!S.sel || !S.view) { say('select an action to run'); return; }
  const p = runPreview();
  if (!S.caps.run) { say('running is not available'); return; }
  if (!p.actions.length) { say(p.why); return; }
  // A run never takes code that isn't saved: unsaved source is saved
  // first. The tool compiles the files on disk as it starts, so the run
  // needn't wait for xf's own compile; a refused save (the file changed
  // on disk) asks what to keep and runs nothing.
  if (hooks.sourceHolds && hooks.sourceHolds() && hooks.sourceSave) {
    hooks.sourceSave().then((ok) => { if (ok) { startRun(); redraw(); } });
    return;
  }
  const req = { kind: 'actions', ids: p.actions, toggles: toggles() };
  if (S.flags.full) {
    S.overlay = 'confirmFull';
    S.confirm = { names: p.actions.map(shortID), req };
    return;
  }
  launch(req);
}

export function shortID(id) { const parts = id.split('.'); return parts.slice(-2).join('.'); }

export const toggles = () => ({ deps: S.flags.deps, dependents: S.flags.dependents, full: S.flags.full, api: S.flags.api });

export async function launch(req) {
  try {
    if (deferOn()) { say('checking defer to prod…'); redraw(); }
    const r = await post('/api/run', req);
    if (req.toggles && req.toggles.api) readGit(); // the line says why it couldn't, too
    if (r.ask) { say(''); askDefer(r.ask, req); return; }
    if (!r.ok) { say(r.message); return; }
    if (deferOn()) say('');
    if (!S.showLog) S.showLog = true;
    if (S.logTab === 'history' || (S.logTab === 'term' && !termFocused())) S.logTab = 'log';
  } catch (e) { say(e.message); }
}

export async function cancelRun() {
  try { await post('/api/run/cancel'); } catch (e) { say(e.message); }
}

function toggleFlag(name) {
  if (name === 'api' && !S.caps.api) { say('API runs are not available'); return; }
  S.flags[name] = !S.flags[name];
  refreshView();
}

// ---- the palette ----

// openPalette opens the palette on query: "" finds a file, "#" (or a
// "$kind") an action, ">" lists commands (docs/adr/0014).
export function openPalette(query = '') {
  const actions = /^ *[#$]/.test(query);
  if (actions && (!S.state || !S.state.hasGraph)) { say('no actions yet: waiting for a compile'); return; }
  const first = [];
  if (S.sel) first.push(S.sel);
  if (S.following && S.lastEditor) first.push(...(S.editorActions || []));
  if (S.state && S.state.changed) first.push(...S.state.changed);
  first.push(...S.recent);
  // A zoomed terminal stays zoomed under the palette, so its zoom command
  // can put it back; any other pane unzooms.
  const keptZoom = termZoomed();
  if (!keptZoom) S.zoomed = false;
  S.overlay = 'palette';
  S.palette = { ...S.palette, auto: false, scratch: false, checks: false, depGraph: false, keptZoom, query, cursor: 0, first, firstFiles: firstFiles(), commands: byRecent(commands()), symbols: null, symKind: '', items: [], found: 0, fromEditor: editingSource() };
  if (actionQuery() !== null) findAsked = findActions(true);
  else if (fileQuery() !== null) { startOnPrevious(); fetchFiles(); }
}

// openScratchPalette opens the palette on the Scratch view's own commands
// (scratch.js's scratchCommands): the project's files, actions and commands
// don't apply there. Cancelled, it gives the keys back to the Scratch
// editor it was opened from.
export function openScratchPalette() {
  S.overlay = 'palette';
  S.palette = { ...S.palette, scratch: true, checks: false, depGraph: false, keptZoom: false, query: '>', cursor: 0, commands: byRecent(hooks.scratchCommands()), symbols: null, symKind: '', items: [], found: 0, fromEditor: !!(hooks.scratchEditing && hooks.scratchEditing()) };
}

// openChecksPalette opens the palette on the Checks page's own commands
// (checksCommands): pop out / dock, switch tab, recheck, copy Markdown,
// compare branch, terminal, theme, settings, and closing the page or window.
export function openChecksPalette() {
  S.overlay = 'palette';
  S.palette = { ...S.palette, scratch: false, checks: true, depGraph: false, keptZoom: false, query: '>', cursor: 0, commands: byRecent(checksCommands()), symbols: null, symKind: '', items: [], found: 0, fromEditor: false };
}

// openDepGraphPalette opens the palette on the Dependency graph page's own
// commands (graph.js's depGraphCommands): pop out / dock, navigation, theme,
// settings, and closing the page or window.
export function openDepGraphPalette() {
  if (!hooks.depGraphCommands) return;
  S.overlay = 'palette';
  S.palette = { ...S.palette, scratch: false, checks: false, depGraph: true, keptZoom: false, query: '>', cursor: 0, commands: byRecent(hooks.depGraphCommands()), symbols: null, symKind: '', items: [], found: 0, fromEditor: false };
}

const pagePalette = () => !!(S.palette.scratch || S.palette.checks || S.palette.depGraph);

// editingSource is whether the source editor has the keys.
const editingSource = () => !!(hooks.sourceEditing && hooks.sourceEditing());

// cancelPalette closes the palette with nothing picked: the source editor
// it was opened from gets the keys back, in vim's normal mode.
export function cancelPalette() {
  S.overlay = null;
  if (S.palette.scratch) { if (S.palette.fromEditor && hooks.scratchReturn) hooks.scratchReturn(); return; }
  if (S.palette.fromEditor && S.focus === 'source' && hooks.sourceReturn) hooks.sourceReturn();
}

// symbolQuery is the query after its "@", or null when it lists actions or commands.
export function symbolQuery() {
  if (pagePalette()) return null;
  const q = S.palette.query.replace(/^ +/, "");
  return q.startsWith("@") ? q.slice(1) : null;
}

let symbolsAsked = null;
export function fetchSymbols() {
  if (!hooks.sourceSymbols) return Promise.resolve();
  const p = (async () => {
    const syms = await hooks.sourceSymbols();
    S.palette.symbols = syms || [];
    redraw();
  })();
  symbolsAsked = p;
  return p;
}

export async function openSymbols() {
  if (!shownFile()) { say("no source file open for symbols"); return; }
  if (hooks.sourceShownNow && !hooks.sourceShownNow()) {
    if (hooks.toggleSource) hooks.toggleSource();
  }
  setFocus("source");
  // The editor's ctrl+shift+o and the page's both get here; the second,
  // with the palette's box focused, keeps where the first came from.
  const fromEditor = S.overlay === "palette" ? S.palette.fromEditor : editingSource();
  S.zoomed = false;
  S.overlay = "palette";
  S.palette = { ...S.palette, scratch: false, checks: false, depGraph: false, query: "@", cursor: 0, symbols: null, symKind: "", items: [], found: 0, fromEditor };
  redraw();
  await fetchSymbols();
}
hooks.openSymbols = openSymbols;

let findTimer = null, findAsked = null, findDone = null;
export function setPaletteQuery(q) {
  S.palette.query = q;
  S.palette.cursor = 0;
  if (symbolQuery() !== null) {
    if (S.palette.symbols === undefined || S.palette.symbols === null) fetchSymbols();
    redraw();
    return;
  }
  if (actionQuery() === null) {
    if (fileQuery() !== null && currentFiles() === null) fetchFiles();
    redraw();
    return;
  }
  clearTimeout(findTimer);
  if (findDone) findDone();
  findAsked = new Promise((res) => {
    findDone = res;
    findTimer = setTimeout(() => { findDone = null; findActions(false).then(res, res); }, 25);
  });
  redraw();
}

// paletteSettled waits for any in-flight palette fetch (actions, files
// or symbols) so agent.js can pick right after opening or querying.
export async function paletteSettled() {
  for (let n = 0; n < 4; n++) {
    const a = findAsked, b = filesAsked, c = symbolsAsked;
    const p = [a, b, c].filter(Boolean);
    if (!p.length) return;
    await Promise.allSettled(p);
    if (a === findAsked && b === filesAsked && c === symbolsAsked) break;
  }
}

async function findActions(opening) {
  const p = S.palette;
  const seq = ++p.seq;
  if (!S.state || !S.state.hasGraph) { Object.assign(p, { items: [], found: 0, total: 0, badKind: '' }); redraw(); return; }
  try {
    const r = await post('/api/find', { query: actionQuery(), first: p.first, limit: 500 });
    if (seq !== S.palette.seq) return;
    Object.assign(S.palette, { items: r.items, found: r.found, total: r.total, badKind: r.badKind || '' });
    if (opening && !actionQuery() && S.sel && r.items.length > 1) S.palette.cursor = 1;
  } catch (e) { say(e.message); }
  redraw();
}

// actionQuery is what the palette asks the server for actions with: the
// query after its "#", or one that starts with a "$kind"; null when it
// lists files, symbols or commands.
export function actionQuery() {
  if (pagePalette()) return null;
  const q = S.palette.query.replace(/^ +/, '');
  if (q.startsWith('#')) return q.slice(1);
  return q.startsWith('$') ? q : null;
}

// fileQuery is the query when the palette lists files, else null.
export function fileQuery() {
  if (pagePalette()) return null;
  const q = S.palette.query.replace(/^ +/, '');
  return /^[#$>@%]/.test(q) ? null : q;
}

// ---- the palette's files ----

// paletteFiles are the files the palette lists, the file tree's
// (/api/files), kept from one opening to the next so it shows them at
// once while it asks again.
let paletteFiles = null, filesError = '', filesSeq = 0, filesAsked = null, filesInFlight = null, filesKey = '';
const currentFiles = () => (filesKey === S.key ? paletteFiles : null);
export const paletteFilesState = () => (filesKey === S.key ? { files: paletteFiles, error: filesError } : { files: null, error: '' });

function resetPaletteFiles() {
  filesSeq++;
  paletteFiles = null;
  filesError = '';
  filesInFlight = null;
  filesAsked = null;
  filesKey = S.key;
}

function fetchFiles() {
  if (filesKey !== S.key) resetPaletteFiles();
  if (filesInFlight) return filesInFlight;
  filesError = '';
  const p = askFiles();
  filesInFlight = p;
  filesAsked = p;
  return p;
}

async function askFiles() {
  const n = ++filesSeq;
  const key = S.key;
  try {
    const v = await get('/api/files');
    if (n !== filesSeq || key !== S.key) return;
    paletteFiles = v.files || [];
    filesError = '';
    startOnPrevious();
  } catch (e) {
    if (n !== filesSeq || key !== S.key) return;
    filesError = e.message;
  } finally {
    if (n === filesSeq) filesInFlight = null;
  }
  redraw();
}

// shownFile is the file the source pane is on, or would be.
const shownFile = () => S.plainFile || (S.view && S.view.file) || S.openingFile || '';

// firstFiles are the files an empty query lists first: the one shown,
// then the source pane's buffers, the last shown first.
function firstFiles() {
  const out = [];
  const add = (f) => { if (f && !out.includes(f)) out.push(f); };
  add(shownFile());
  for (const f of (hooks.recentFiles ? hooks.recentFiles() : [])) add(f);
  return out;
}

// startOnPrevious puts the cursor on the file before the one shown, as
// the action list does: enter goes back, the key again goes further.
function startOnPrevious() {
  const p = S.palette;
  if (S.overlay !== 'palette' || p.cursor !== 0 || fileQuery() !== '') return;
  const list = paletteFileRank().items;
  if (list.length > 1 && list[0].path === shownFile()) p.cursor = 1;
}

// maxFileRows bounds the rows the palette draws of the files that match.
const maxFileRows = 500;
const emptyList = [];
const fileIndexCache = new WeakMap();
let rankMemo = { files: null, len: -1, query: null, first: null, all: emptyList, items: emptyList, count: 0, total: 0, kinds: emptyList };

function fileIndex(files) {
  let idx = fileIndexCache.get(files);
  if (idx && idx.len === files.length) return idx;
  const entries = files.map((f) => {
    const raw = f.path;
    const path = raw.toLowerCase();
    return { f, raw, path, name: path.slice(path.lastIndexOf('/') + 1) };
  });
  entries.sort((a, b) => {
    if (!!a.f.git !== !!b.f.git) return a.f.git ? -1 : 1;
    return a.raw < b.raw ? -1 : a.raw > b.raw ? 1 : 0;
  });
  idx = { len: files.length, entries, base: entries.map((e) => e.f) };
  fileIndexCache.set(files, idx);
  return idx;
}

function sameStrings(a, b) {
  if (a === b) return true;
  if (!a || !b || a.length !== b.length) return false;
  for (let i = 0; i < a.length; i++) if (a[i] !== b[i]) return false;
  return true;
}

function computeRankedFiles(files, query, first) {
  const idx = fileIndex(files);
  const terms = query.toLowerCase().split(/\s+/).filter(Boolean);
  const lead = first.length ? new Map(first.map((f, i) => [f, i])) : null;
  const orderLead = (a, b) => lead.get(a.raw) - lead.get(b.raw);
  const entries = idx.entries;
  if (!terms.length) {
    if (!lead) return idx.base.slice();
    const head = [], tail = [];
    for (let i = 0; i < entries.length; i++) {
      const e = entries[i];
      if (lead.has(e.raw)) head.push(e);
      else tail.push(e.f);
    }
    if (head.length > 1) head.sort(orderLead);
    return head.map((e) => e.f).concat(tail);
  }
  const tiers = [[], [], [], []];
  const heads = lead ? [[], [], [], []] : null;
  const tlen = terms.length;
  for (let i = 0; i < entries.length; i++) {
    const e = entries[i];
    const { path, name } = e;
    let inName = true, inPath = true, ok = true;
    for (let j = 0; j < tlen; j++) {
      const w = terms[j];
      if (inName && name.includes(w)) continue;
      inName = false;
      if (path.includes(w)) continue;
      inPath = false;
      if (!fuzzy(w, path)) { ok = false; break; }
    }
    if (!ok) continue;
    let tier = inName ? 0 : inPath ? 1 : 2;
    if (tier === 2) {
      for (let j = 0; j < tlen; j++) {
        const w = terms[j];
        if (!name.includes(w) && !fuzzy(w, name)) { tier = 3; break; }
      }
    }
    if (heads && lead.has(e.raw)) heads[tier].push(e);
    else tiers[tier].push(e.f);
  }
  if (!heads) return tiers[0].concat(tiers[1], tiers[2], tiers[3]);
  const out = [];
  for (let k = 0; k < 4; k++) {
    const h = heads[k], t = tiers[k];
    if (h.length > 1) h.sort(orderLead);
    for (let i = 0; i < h.length; i++) out.push(h[i].f);
    for (let i = 0; i < t.length; i++) out.push(t[i]);
  }
  return out;
}

function rankFilesCached(files, query, first = emptyList) {
  if (rankMemo.files === files && rankMemo.len === files.length && rankMemo.query === query && sameStrings(rankMemo.first, first)) {
    return rankMemo;
  }
  const all = computeRankedFiles(files, query, first);
  const items = all.length > maxFileRows ? all.slice(0, maxFileRows) : all;
  rankMemo = { files, len: files.length, query, first: first.length ? first.slice() : emptyList, all, items, count: all.length, total: files.length, kinds: emptyList };
  return rankMemo;
}

function paletteFileRank() {
  return rankFilesCached(currentFiles() || emptyList, fileQuery() || '', S.palette.firstFiles || emptyList);
}

// matchedFiles lists the files matching the palette's query.
export function matchedFiles() {
  return paletteFileRank().all;
}

// rankFiles lists the files whose path holds every word of query, written
// or with its letters scattered. Those with every word in their name come
// first, then those with every word in their path, then the scattered
// ones in the same order. Within each, and for an empty query, first's
// files lead, then those changed in git, then the rest by path.
export function rankFiles(files, query, first = []) {
  return rankFilesCached(files, query, first).all.slice();
}

// projectQuery is the query after its "%", or null when the palette
// lists something else: the open projects.
export function projectQuery() {
  if (pagePalette()) return null;
  const q = S.palette.query.replace(/^ +/, '');
  return q.startsWith('%') ? q.slice(1) : null;
}

// matchedProjects lists the open projects holding every word of the
// query in their name or path: the one this tab shows first, then those
// it showed before, the last first, then the rest by name.
export function matchedProjects() {
  const terms = (projectQuery() || '').toLowerCase().split(/\s+/).filter(Boolean);
  const mine = shownOrder();
  const rank = (o) => { const i = mine.indexOf(o.key); return o.key === S.key ? -1 : i >= 0 ? i : 1000; };
  return openByName()
    .filter((o) => terms.every((w) => o.name.toLowerCase().includes(w) || (o.root || '').toLowerCase().includes(w)))
    .sort((a, b) => rank(a) - rank(b));
}

// openProjectList opens the palette on the open projects, to switch to
// one; the cursor starts on the project this tab showed before, so enter
// goes back and forth between two. Open already, it changes to them.
export function openProjectList() {
  if (S.overlay === 'palette') { setPaletteQuery('%'); return; }
  openPalette('%');
  if (matchedProjects().length > 1) S.palette.cursor = 1;
}

// commandQuery is the query after its ">", or null when it lists files or
// actions. Scratch's and Checks' palettes list only commands, with or without it.
export function commandQuery() {
  const q = S.palette.query.replace(/^ +/, '');
  if (pagePalette()) return q.replace(/^>/, '');
  return q.startsWith('>') ? q.slice(1) : null;
}

function fuzzy(needle, hay) {
  let at = -1;
  for (let i = 0; i < needle.length; i++) {
    at = hay.indexOf(needle[i], at + 1);
    if (at < 0) return false;
  }
  return true;
}

// matchCommands lists the commands holding every word of the query: those
// with each word as written first, then those with its letters scattered.
export function matchedCommands() {
  const q = commandQuery();
  const terms = (q || '').toLowerCase().split(/\s+/).filter(Boolean);
  const exact = [], loose = [];
  for (const c of S.palette.commands) {
    const t = c.title.toLowerCase();
    let written = true, ok = true;
    for (const w of terms) {
      if (t.includes(w)) continue;
      if (!fuzzy(w, t)) { ok = false; break; }
      written = false;
    }
    if (ok) (written ? exact : loose).push(c);
  }
  return exact.concat(loose);
}

// matchedSymbols lists the symbols holding every word of the query, of
// any kind. A ":15" word matches the symbols on lines starting 15.
export function matchedSymbols() {
  const q = (symbolQuery() || "").trim().toLowerCase();
  if (!q) return S.palette.symbols || [];
  const terms = q.split(/\s+/).filter(Boolean);
  const exact = [], loose = [];
  for (const s of (S.palette.symbols || [])) {
    const t = s.name.toLowerCase();
    const k = (s.kind || "").toLowerCase();
    let written = true, ok = true;
    for (const w of terms) {
      if (/^:\d*$/.test(w)) { if (String(s.line).startsWith(w.slice(1))) continue; ok = false; break; }
      if (t.includes(w) || k.includes(w)) continue;
      if (!fuzzy(w, t) && !fuzzy(w, k)) { ok = false; break; }
      written = false;
    }
    if (ok) (written ? exact : loose).push(s);
  }
  return exact.concat(loose);
}

// symbolKinds is each kind in the model's symbols, in the order they
// come, with how many of them the query matches.
export function symbolKinds(matched = matchedSymbols()) {
  const n = new Map();
  for (const s of (S.palette.symbols || [])) n.set(s.kind, 0);
  for (const s of matched) n.set(s.kind, n.get(s.kind) + 1);
  return [...n];
}

// cycleSymbolKind steps the symbols list's kind filter: all, then each kind.
export function cycleSymbolKind(step) {
  const kinds = ['', ...symbolKinds().map(([k]) => k)];
  const i = Math.max(kinds.indexOf(S.palette.symKind || ''), 0);
  S.palette.symKind = kinds[(i + step + kinds.length) % kinds.length];
  S.palette.cursor = 0;
}

export function paletteResults() {
  const p = S.palette;
  if (symbolQuery() !== null) {
    const all = matchedSymbols();
    const k = p.symKind;
    const items = k ? all.filter((s) => s.kind === k) : all;
    return { items, count: items.length, total: p.symbols ? p.symbols.length : 0, kinds: symbolKinds(all) };
  }
  if (commandQuery() !== null) {
    const items = matchedCommands();
    return { items, count: items.length, total: p.commands.length, kinds: emptyList };
  }
  if (projectQuery() !== null) {
    const items = matchedProjects();
    return { items, count: items.length, total: S.open.length, kinds: emptyList };
  }
  if (fileQuery() !== null) return paletteFileRank();
  return { items: p.items, count: p.found, total: p.total, kinds: emptyList };
}

export function paletteList() {
  if (symbolQuery() !== null) {
    const k = S.palette.symKind;
    return k ? matchedSymbols().filter((s) => s.kind === k) : matchedSymbols();
  }
  if (commandQuery() !== null) return matchedCommands();
  if (projectQuery() !== null) return matchedProjects();
  return fileQuery() !== null ? paletteFileRank().items : S.palette.items;
}

// paletteKeyHint is the key shown beside a command. Opened from an editor,
// a single letter is left out: there it types, or is one of vim's keys.
export const paletteKeyHint = (it) => (S.palette.fromEditor && it.key && it.key.length === 1 ? '' : it.key);

export function pickFromPalette(i, flip) {
  pickPaletteItem(i, flip);
  // A pick that takes the keys from a zoomed terminal unzooms it, rather
  // than zooming the pane they go to.
  if (S.palette.keptZoom && S.overlay !== 'palette' && !termZoomed()) S.zoomed = false;
}

function pickPaletteItem(i, flip) {
  // enter before the files come picks once they have.
  if (fileQuery() !== null && currentFiles() === null && filesInFlight) {
    const q = S.palette.query;
    filesInFlight.then(() => { if (S.overlay === 'palette' && S.palette.query === q) { pickFromPalette(i); redraw(); } });
    return;
  }
  const isSymbols = symbolQuery() !== null;
  const list = paletteList();
  const item = list[i === undefined ? S.palette.cursor : i];
  if (!item) { cancelPalette(); return; }
  S.overlay = null;
  if (projectQuery() !== null) { switchProject(item.key, flip, true); return; }
  if (isSymbols) {
    if (hooks.jumpToSymbol) hooks.jumpToSymbol(item);
    return;
  }
  if (item.run) {
    countUse(item.title);
    item.run();
    if (S.palette.scratch && S.palette.fromEditor && hooks.scratchReturn) hooks.scratchReturn();
    return;
  }
  // A file opens as the file tree opens it, its first action selected.
  if (item.path !== undefined) { if (hooks.openFile) hooks.openFile(item.path, { action: item.action }); return; }
  if (S.sel && S.sel !== item.id) S.back.push(S.sel);
  // The source pane's cursor goes to where the action is defined.
  if (hooks.placeAction) hooks.placeAction(item.id);
  selectAction(item.id, { file: item.file });
  // The picked action's file is what pane 1 shows, so the keys go there.
  if (sourceShown()) setFocus('source');
  else S.focus = 'sql';
}

// byRecent puts the commands done before first, the last done first;
// the rest keep their order.
export function byRecent(cmds) {
  const at = (c) => Date.parse(S.commandUses[c.title]?.last || '') || 0;
  return cmds.sort((a, b) => at(b) - at(a));
}

// countUse counts a use of the command titled title, here at once and on
// the server.
function countUse(title) {
  const u = S.commandUses[title] || { count: 0 };
  S.commandUses[title] = { count: u.count + 1, last: new Date().toISOString() };
  post('/api/command', { title }).then((r) => { if (r) S.commandUses = r; }).catch(() => {});
}

const movePanelTitle = () => `View: move ${S.caps && S.caps.terminal ? 'panel / terminal' : 'panel'} to ${panelRight() ? 'bottom' : 'right'}`;

// checksCommands are what the palette lists on the Checks page (cmd+shift+p):
// Checks' own actions, window pop-out / dock, terminal, theme and settings.
export function checksCommands() {
  const out = [];
  const add = (title, key, run, state) => out.push({ title, key, run, state });
  const toggle = (title, on, key, f) => add(title, key, f, on ? 'on' : 'off');
  const which = S.checks;
  const o = which && S[which];
  if (!S.checksPopout) {
    add('Checks: pop out in new window', '', () => popoutChecks(), which === 'impact' ? 'Column impact' : 'Query cost');
  } else {
    add('Checks: dock back to project', '', () => dockChecks(), S.boot && S.boot.name);
  }
  if (S.caps.impact && which !== 'impact') add('Checks: column impact', 'I', () => openCheck('impact'));
  if (S.caps.cost && which !== 'cost') add('Checks: query cost', 'C', () => openCheck('cost'));
  if (o && !o.loading) add('Checks: check again', 'c', () => checkKey(which, 'c'));
  if (o && o.report && !o.loading) add('Checks: copy report as Markdown', 'y', () => checkKey(which, 'y'));
  if (S.caps.branches) add('Git: compare with branch', 'b', openBase, 'now ' + (S.boot ? S.boot.defaultBranch : ''));
  if (S.caps.api && o) toggle('Checks: check pushed branch (Dataform API)', !!o.api, 'a', () => checkKey(which, 'a'));
  if (which === 'cost' && S.caps.warehouse !== 'databricks' && S.caps.warehouse !== 'snowflake') {
    toggle('Checks: prod only (ignore dev stand-ins)', !!S.costProdOnly, 'p', () => checkKey('cost', 'p'));
  }
  if (!S.checksPopout && hasErrors()) add('Check: show errors', 'e', () => checkKey(which, 'e'));
  if (S.caps.terminal) {
    toggle('View: terminal', S.checksTerm, termKeyLabel, () => togglePageTerm(true));
    toggle('View: zoom terminal', S.checksTerm && S.checksTermZoomed, onMac ? '⌘z' : 'alt+z', togglePageTermZoom);
    add(movePanelTitle(), '', togglePanelPosition);
    add('Terminal: new terminal', 'ctrl+shift+`', newTerm);
    const next = nextTermId(1);
    if (next) {
      add('Terminal: next terminal', '', () => nextTerm(1), termLabel(next));
      add('Terminal: previous terminal', '', () => nextTerm(-1), termLabel(nextTermId(-1)));
    }
    if (S.checksTerm) add('Terminal: close terminal', termCloseLabel, () => closeTerm());
  }
  add('View: colour theme', '', () => openThemePicker('theme'), T.choice.theme === 'auto' ? 'auto' : themeName(T.choice.theme));
  if (hooks.openSettings) add('View: settings and project info', 'ctrl+,', () => hooks.openSettings());
  if (hooks.checkUpdates) add('xf: check for updates', '', () => hooks.checkUpdates());
  if (hooks.windowCommands) hooks.windowCommands(add);
  if (S.checksPopout) {
    add('Close checks window', 'ctrl+q', () => closeChecksPopout());
  } else {
    add('Project: switch or add', '', openProjects, S.openIn === 'new-tab' ? 'in a new tab' : 'in this tab');
    add('Close checks: back to the project', 'ctrl+q', closeChecks, S.boot && S.boot.name);
  }
  return out;
}

// paletteCommands are the commands the palette's ">" would list now,
// {title, key, run, state}, for agent.js to read and pick from.
export const paletteCommands = () => commands();

// currentBranchHint is the checked-out branch name from the status line's
// branch parts, or '' when detached or unknown.
function currentBranchHint() {
  const first = S.branch && S.branch[0] && S.branch[0].text;
  if (!first || !first.startsWith('⎇ ')) return '';
  const name = first.slice(2).trim();
  return name.startsWith('(detached') ? '' : name;
}

// folderLacks are the titles of the commands a plain folder has no use for.
const folderLacks = /^(Check: |Dependency graph: |Git: compare with branch|View: (columns|lineage|log|toggle source)$|Go to: (another action|actions|sql|lineage|next action|previous action|log)|Peek: references)/;

// commands are what the palette's ">" lists.
function commands() {
  const out = projectCommands();
  return plainFolder() ? out.filter((c) => !folderLacks.test(c.title)) : out;
}

function projectCommands() {
  const out = [];
  const add = (title, key, run, state) => out.push({ title, key, run, state });
  const toggle = (title, on, key, f) => add(title, key, f, on ? 'on' : 'off');
  const v = S.view;
  if (S.setup && S.setup.unfinished) add('Setup: finish setting up', '', showSetup, S.setup.steps.filter((x) => x.state === 'done').length + ' of ' + S.setup.steps.length + ' done');
  const p = v && v.run;
  if (S.caps.run && p && p.actions.length && !running()) {
    const runWith = (d, dd) => () => { S.flags.deps = d; S.flags.dependents = dd; refreshView(); setTimeout(startRun, 150); };
    add('Run', 'r', startRun);
    add('Run with dependencies', '', runWith(true, false));
    add('Run with dependents', '', runWith(false, true));
    add('Run with dependencies and dependents', '', runWith(true, true));
  }
  if (running()) add('Run: cancel', 'ctrl+c', cancelRun);
  if (S.caps.changed) add('Run changed actions', 'R', openChanged);
  if (S.caps.run) add('Run tags', 'T', openTags);
  if (S.caps.watch) add('Run: watch a workflow by ID or URL (cost of each job)', '', openWatch);
  if (S.caps.run) {
    toggle('Run option: full refresh', S.flags.full, 'f', () => toggleFlag('full'));
    if (S.caps.api) toggle('Run option: via Dataform API', S.flags.api, 'a', () => toggleFlag('api'));
    toggle('Run option: include dependencies', S.flags.deps, 'd', () => toggleFlag('deps'));
    toggle('Run option: include dependents', S.flags.dependents, 'D', () => toggleFlag('dependents'));
  }
  if (hasTabs() && S.history.rows.length) add('History: clear kept runs', 'X', () => { S.overlay = 'confirmClear'; });
  if (S.caps.scratch) {
    if (v) add('Scratch: new query from this model', 's', () => hooks.askNew());
    add('Scratch: go to last query', '', () => hooks.openLastScratch());
    add('Scratch: open scratch queries', '', () => hooks.openScratch());
    add('Scratch: new empty query', '', () => hooks.openScratch(null, { draft: true }));
    add('Scratch: open in new window', '', () => hooks.popoutScratch && hooks.popoutScratch({ fresh: true }));
  }
  add('Check: compile', saveKey, saveAndCompile);
  add('Check: show errors', 'e', showErrorsOrSay);
  // The page's module isn't in the first load: the command loads it. A
  // page left open goes back to as it was; another model opens anew.
  if (S.caps.inspector) {
    const kept = hooks.inspectorKept && hooks.inspectorKept();
    if (kept) add(`Dependency inspector: go back to ${kept.name}`, '', () => import('./inspector.js').then((m) => m.openInspector()));
    if (v && (!kept || kept.model !== v.id)) add('Dependency inspector: filter and query this model\'s upstream tables', '', () => import('./inspector.js').then((m) => m.openInspector(v.id)));
  }
  if (v) add('Dependency graph: this action, what it reads and what reads it', 'M', () => openDepGraph(v.id));
  if (v) add('Dependency graph: open this action in new window', '', () => popoutDepGraphFresh({ id: v.id }));
  add('Dependency graph: the whole project', '', () => import('./graph.js').then((m) => m.openWhole()));
  add('Dependency graph: open whole project in new window', '', () => popoutDepGraphFresh({ whole: true }));
  if ((hooks.depGraphSave && hooks.depGraphSave()) || depGraphKept) add('Dependency graph: go back to it as it was left', '', () => import('./graph.js').then((m) => m.openDepGraph()));
  if (S.caps.check) {
    if (S.caps.warehouse === 'snowflake') {
      if (v) add('Snowflake: check the model on the virtual warehouse (resumes it when suspended)', 'K', checkModel);
      add('Snowflake: choose the virtual warehouse checks run on', '', openWarehousePicker);
    } else {
      if (v) add('Databricks: check the model on the SQL warehouse (starts it when stopped)', 'K', checkModel);
      add('Databricks: choose the SQL warehouse checks run on', '', openWarehousePicker);
    }
  }
  if (S.caps.impact || S.caps.cost) add(`Check: this branch (${checkNames()})`, '', checkBranch);
  if (S.caps.impact) {
    add('Check: column impact of changes', 'I', openImpact);
    add('Check: open column impact in new window', '', () => popoutChecks({ which: 'impact', fresh: true }));
  }
  if (S.caps.cost) {
    add('Check: query cost of changes', 'C', openCost);
    add('Check: open query cost in new window', '', () => popoutChecks({ which: 'cost', fresh: true }));
  }
  if (S.caps.defer) {
    toggle('Defer to prod', deferOn(), '', toggleDefer);
    if (S.boot.backend !== 'dbt') add('Defer to prod: remove proxy views', '', removeProxies);
  }
  if (v) {
    if (S.caps.open && v.file) add('Open: in editor', 'o', openInEditor);
    if (S.caps.editor) add('Open: choose the editor o uses', '', () => openEditorPicker(null, false));
    if (v.consoleUrl) add('Open: in ' + tablesSite(), 'u', () => openTable(v));
    add('Copy: `table` name', 'y', () => copyTarget(v));
    if (v.sql && !v.sql.empty && v.sql.plain && v.sql.plain.length) add('Copy: compiled SQL', '', copySQL);
  }
  // The paths are of the file the source pane shows, a file with no
  // action too; with the pane hidden, of the action's.
  const file = (hooks.sourceFile && hooks.sourceFile()) || (v && v.file) || '';
  if (file) {
    add('Copy: relative path', 'Y', () => copy(file, 'copied ' + file));
    add('Copy: absolute path', '', () => { const abs = absPath(file); copy(abs, 'copied ' + abs); });
  }
  if (S.run && S.run.url) add('Open: run in browser', 'u', () => openURL(S.run.url, 'the workflow invocation'));
  if (v && v.hasIncremental) toggle('View: incremental SQL', S.incremental, 'i', toggleIncremental);
  toggle('View: columns', S.cols.shown, 'c', toggleColumns);
  toggle(panelRight() ? 'View: panel (right)' : 'View: bottom panel', S.showLog, onMac ? '⌘j' : 'ctrl+j', togglePanel);
  add(movePanelTitle(), '', togglePanelPosition);
  toggle('View: log', S.showLog && S.logTab !== 'term', 'L', toggleLog);
  if (S.caps.terminal) {
    toggle('View: terminal', S.showLog && S.logTab === 'term', termKeyLabel, toggleTerm);
    toggle('View: zoom terminal', termZoomed(), onMac ? '⌘z' : 'alt+z', toggleTermZoom);
    add('Terminal: new terminal', 'ctrl+shift+`', newTerm);
    const next = nextTermId(1);
    if (next) {
      add('Terminal: next terminal', '', () => nextTerm(1), termLabel(next));
      add('Terminal: previous terminal', '', () => nextTerm(-1), termLabel(nextTermId(-1)));
    }
    if (S.showLog && S.logTab === 'term') add('Terminal: close terminal', termCloseLabel, () => closeTerm());
  }
  if (hooks.toggleTree) toggle('View: file tree', hooks.treeShown() && !hooks.scmShown() && !hooks.projectsShown(), onMac ? '⌘b' : 'ctrl+b', hooks.toggleTree);
  if (hooks.revealActive) add('View: show the open file in the file tree', revealKey, hooks.revealActive);
  if (hooks.toggleTree) toggle('View: hidden and ignored files in file tree', showHiddenFiles(), '', toggleShowHiddenFiles);
  if (hooks.toggleProjects) toggle('View: projects', hooks.projectsShown(), projectsKey, hooks.toggleProjects);
  add('View: open projects', '', openProjectList);
  if (hooks.toggleSCM) toggle('View: source control', hooks.scmShown(), 'ctrl+g', hooks.toggleSCM);
  if (hooks.searchCommands) for (const [label, key, f] of hooks.searchCommands()) add(label, key, f);
  toggle('View: preview panel', rightShown(), rightKey(), toggleRight);
  toggle('View: lineage', S.lineageOpen, 'O', toggleLineage);
  toggle('View: zoom pane', S.zoomed, '', () => { S.zoomed = !S.zoomed; });
  if (S.caps.follow) toggle('View: follow editor', S.following, 'F', toggleFollow);
  toggle('View: toggle vim mode', vimOn(), '', toggleVimMode);
  add('View: colour theme', '', () => openThemePicker('theme'), T.choice.theme === 'auto' ? 'auto' : themeName(T.choice.theme));
  add('View: settings and project info', 'ctrl+,', () => hooks.openSettings());
  if (hooks.checkUpdates) add('xf: check for updates', '', () => hooks.checkUpdates());
  add('Project: switch or add', '', openProjects, S.openIn === 'new-tab' ? 'in a new tab' : 'in this tab');
  const next = nextOpenProject();
  if (next) add('Project: next open project', '', cycleProject, next.name);
  if (hooks.windowCommands) hooks.windowCommands(add);
  if (S.caps.branches) {
    add('Git: switch branch', 'B', openBranches, 'or make one');
    add('Git: checkout branch', 'B', openBranches, 'or make one');
    const cur = currentBranchHint();
    add('Git: merge branch', '', openMerge, cur ? 'into ' + cur : 'into current branch');
  }
  const me = S.open.find((o) => o.key === S.key);
  // B's list in its worktree mode, where enter opens the branch in a
  // worktree rather than checking it out here.
  if (S.caps.branches) add('Git: open branch in a worktree', '', () => openNewWorktree(S.key, me ? me.name : 'this project', false));
  // A worktree can go from its own project (ADR 0032), once a dialog asks.
  if (me && me.worktree) add('Worktree: remove this worktree', '', () => askRemoveWorktreeHere({ ...me, path: me.root }), me.worktree);
  if (S.caps.branches && S.caps.changed) add('Git: compare with branch (R, I and C)', '', openBase, 'now ' + S.boot.defaultBranch);
  if (hooks.scmCommands) for (const [label, key, f] of hooks.scmCommands()) add(label, key, f);
  if (hooks.forgeCommands) for (const [label, key, f, state] of hooks.forgeCommands()) add(label, key, f, state);
  if (hooks.pythonCommands) for (const [label, key, f, state] of hooks.pythonCommands()) add(label, key, f, state);
  if (hooks.formatCommands) for (const [label, key, f] of hooks.formatCommands()) add(label, key, f);
  if (hooks.sourceCommands) for (const [label, key, f, state] of hooks.sourceCommands()) add(label, key, f, state);
  if (hooks.bufferCommands) for (const [label, key, f, state] of hooks.bufferCommands()) add(label, key, f, state);
  if (v) add('SQL: search', '/', searchSQLFromPalette);
  if (shownFile()) add(plainFolder() ? 'Go to: symbol in file' : 'Go to: symbol in model', 'ctrl+shift+o', openSymbols);
  add('Go to: file', paletteKey, () => openPalette());
  if (S.state && S.state.hasGraph) add('Go to: another action', paletteKey + ' #', () => openPalette('#'));
  if (paneActions().length > 1) {
    add('Go to: next action in file', ']', () => cycleInFile(1));
    add('Go to: previous action in file', '[', () => cycleInFile(-1));
  }
  if (sourceShown()) add('Go to: source', 'ctrl+1', () => setFocus('source'));
  add('Go to: actions', 'ctrl+2', () => setFocus('actions'));
  add('Go to: sql', '', () => setFocus('sql'));
  add('Go to: lineage', '', () => setFocus('lineage'));
  if (S.caps.run && !(v && v.external)) add('Go to: run', '', () => setFocus('run'));
  if (S.showLog) add('Go to: log', 'ctrl+3', focusLog);
  add('Help: every key', '?', openHelp);
  add('Close project: back to the projects', 'ctrl+q', askQuit);
  return out;
}

// ---- checks and overlays ----

function compile() { post('/api/compile').catch((e) => say(e.message)); }

// saveAndCompile is saveKey, the only key that compiles (ADR 0017): it
// saves the source pane's unsaved changes, which the file watcher
// compiles, or else compiles. With watching off it compiles after saving
// too; a save that fails says why and compiles nothing. With R open it
// then asks again what changed.
export async function saveAndCompile() {
  if (hooks.sourceHolds && hooks.sourceHolds() && hooks.sourceSave) {
    if (!(await hooks.sourceSave())) return;
    if (S.state && S.state.watchErr) compile();
  } else compile();
  if (S.overlay === 'changed') requestChanged();
}

// scratchShowing says the Scratch view is what the page shows, which draws
// no overlays: one opened behind it would only swallow its keys.
const scratchShowing = () => !!(S.scratch && S.scratch.open);

async function refreshErrorsOverlay() {
  try { S.errors = await get('/api/errors'); } catch { return; }
  redraw();
}

export async function openErrors() {
  if (scratchShowing()) return;
  S.overlay = 'errors';
  S.errorsOffset = 0;
  try { S.errors = await get('/api/errors'); } catch (e) { say(e.message); }
  redraw();
}

// showErrorsOrSay is e: the compile's errors in pane 2 while it fails,
// else the dry runs' errors and the compile's warnings in the errors
// overlay.
function showErrorsOrSay() {
  const st = S.state;
  if (hasErrors()) showErrorsTab();
  else if (st && (st.dryRunErrors > 0 || st.dryRunAuth || st.warnings > 0)) openErrors();
  else say('no errors');
}

export function openHelp() { S.overlay = 'help'; S.help = { query: '', typing: false, cur: 0 }; }

// askQuit is ctrl+q's: the project closes at once, unless closing would
// lose something (a run in progress, other tabs' unsaved changes to its
// files, a command running in the terminal tab), when the confirm names it.
export async function askQuit() {
  if (followHeld()) {
    // With autosave on, the source pane saves first.
    hooks.sourceFlush().then((ok) => { if (ok) { askQuit(); redraw(); } else say(unsavedIn('the source pane')); });
    return;
  }
  S.quitUnsaved = [];
  S.quitTerm = '';
  S.quitScratch = !!(hooks.scratchRunning && hooks.scratchRunning());
  let known = true;
  try {
    const [un, term] = await Promise.all([
      get('/api/unsaved?tab=' + tabID),
      S.caps.terminal ? get('/api/term/state') : {},
    ]);
    S.quitUnsaved = un.files || [];
    S.quitTerm = term.command || '';
  } catch (e) { known = false; }
  if (known && !S.quitUnsaved.length && !S.quitTerm && !S.quitScratch && !(S.run && S.run.running)) { closeProject(); return; }
  S.overlay = 'confirmQuit';
  redraw();
}

// quit stops xf web, from the picker.
export async function quit() {
  try { await post('/api/quit'); } catch { /* it went */ }
  S.mode = 'gone';
  redraw();
}

// closeProject is ctrl+q's: the project closes for every tab on it, and each goes
// to the project it showed before, or the projects (ADR 0008).
export async function closeProject() {
  S.overlay = null;
  S.quitScratch = false;
  if (hooks.scratchRunning && hooks.scratchRunning() && hooks.scratchCancel) {
    try { await hooks.scratchCancel(); } catch { /* closing anyway */ }
  }
  const name = S.boot.name;
  say('closing ' + name + '…');
  leaving = true;
  try {
    const r = await post('/api/close', { by: windowWord() });
    goAfterClose(S.key, r.open, 'closed ' + name);
  } catch (e) {
    leaving = false;
    say(e.message);
  }
}

// closeListed closes the open project c from the projects list or the
// projects tab, after its confirm; this tab's own is ctrl+q.
export async function closeListed(c) {
  if (S.mode === 'project' && c.key === S.key) { closeProject(); return; }
  try {
    await post('/api/close', { key: c.key, by: windowWord() });
    // From the projects tab, over a project, the projects event redraws it.
    if (S.mode === 'picker' || S.overlay === 'projects') setPickerQuery(S.pickerQuery);
    say('closed ' + c.name);
  } catch (e) { say(e.message); }
}

// askCloseListed is the projects tab's Close Project: this tab's own
// project asks as ctrl+q does; another open one asks in a dialog of its
// own, naming its unsaved files, then closes for every tab on it.
export function askCloseListed(o) {
  if (o.key === S.key) { askQuit(); return; }
  S.closeOther = { key: o.key, name: o.name, unsaved: o.unsaved || [] };
  S.overlay = 'confirmClose';
}

// arrangePicker puts the open projects first, those this tab showed
// last first, then the order xf web has; the rest follow as they were.
// With keep, the cursor stays on its project.
export function arrangePicker(keep) {
  const at = keep && S.picker[S.pickerCursor] ? S.picker[S.pickerCursor].key : null;
  const open = new Set(S.open.map((o) => o.key));
  for (const p of S.picker) p.open = open.has(p.key);
  const mine = shownOrder(), theirs = S.open.map((o) => o.key);
  const rank = (k) => { const i = mine.indexOf(k); return i >= 0 ? i : 1000 + theirs.indexOf(k); };
  S.picker = nestWorktrees([...S.picker.filter((p) => p.open && !p.found).sort((a, b) => rank(a.key) - rank(b.key)), ...S.picker.filter((p) => !p.open && !p.found)]);
  if (at) S.pickerCursor = Math.max(0, S.picker.findIndex((p) => p.key === at));
}

// nestWorktrees puts each worktree's project under its main checkout's
// project (ADR 0032), by name, with the worktrees git found that xf
// hasn't opened yet, when the search matches them. A worktree whose main
// isn't listed keeps its place.
function nestWorktrees(list) {
  const roots = new Set(list.map((p) => p.root));
  const kids = {};
  for (const p of list) if (p.main && roots.has(p.main)) (kids[p.main] ||= []).push(p);
  const words = S.pickerQuery.toLowerCase().split(/\s+/).filter(Boolean);
  for (const [main, found] of Object.entries(S.pickerWorktrees || {})) {
    if (!roots.has(main)) continue;
    for (const f of found) {
      const text = [f.name, f.path, f.branch, f.backend].join(' ').toLowerCase();
      if (!roots.has(f.root) && words.every((w) => text.includes(w))) (kids[main] ||= []).push({ ...f, key: '', when: 'not opened yet', found: true });
    }
  }
  const out = [];
  for (const p of list) {
    if (p.main && roots.has(p.main)) continue;
    p.child = false;
    out.push(p);
    for (const k of (kids[p.root] || []).sort((a, b) => a.name.localeCompare(b.name))) { k.child = true; out.push(k); }
  }
  return out;
}

// readPickerWorktrees asks for the worktrees git lists that xf hasn't
// opened, which the list then shows under their projects.
export function readPickerWorktrees() {
  S.pickerWorktrees = null;
  get('/api/picker/worktrees').then((m) => { S.pickerWorktrees = m; arrangePicker(true); redraw(); }).catch(() => {});
}

// removeListedWorktree removes the worktree that c names, once
// confirmed: the server closes its project for every tab first. One with
// work git would lose is asked about again, naming it (c.dirty), and the
// next yes removes it anyway. Asked from the remove worktree dialog, the
// dialog stays while it works and shows a refusal, closing only once the
// worktree is gone; from the switcher's footer, the footer says how it
// went, and a refusal stays until a key.
export async function removeListedWorktree(c) {
  const dialog = () => S.overlay === 'confirmRemoveWorktree' && S.removeWorktree === c;
  const inDialog = dialog();
  if (inDialog) { c.busy = true; c.err = ''; } else S.flash = 'removing the worktree ' + c.name + '…';
  redraw();
  let r;
  try {
    r = await post('/api/worktree/remove', { root: c.root, by: windowWord(), force: !!c.dirty });
  } catch (e) {
    r = { ok: false, message: e.message };
  }
  c.busy = false;
  if (!r.ok && r.kind === 'dirty') {
    c.dirty = r.message;
    if (inDialog) { if (!dialog()) return; } else { S.flash = ''; S.pickerConfirm = c; }
    redraw();
    return;
  }
  if (!r.ok) {
    if (inDialog && dialog()) c.err = r.message; else S.flash = r.message;
    redraw();
    return;
  }
  if (dialog()) { S.overlay = null; S.removeWorktree = null; }
  say(r.message);
  if (S.overlay === 'projects' || S.mode === 'picker') { setPickerQuery(S.pickerQuery); readPickerWorktrees(); }
  readOpenWorktrees(true); // the projects tab lists one not open
}

// openProjects lists the projects over this one, to switch to another or
// open one: in this tab, or a new one, as webOpenProjectIn says
// (shift+enter does the other).
export function openProjects() {
  S.scratchPick = null;
  S.leftPick = null;
  readLeftovers();
  S.overlay = 'projects';
  S.pickerConfirm = null;
  S.paths = null;
  stopFind(true);
  S.pickerBranches = null;
  setPickerQuery('');
  get('/api/picker/branches').then((m) => { S.pickerBranches = m; redraw(); }).catch(() => { S.pickerBranches = {}; redraw(); });
  readPickerWorktrees();
}

// ---- keys ----

// paletteKey finds a file in xf web, as quick open does in VS Code, and
// "#" in it an action: cmd+p on a Mac, ctrl+p elsewhere. / searches the
// focused pane as in vim (docs/adr/0005, 0014).
export const onMac = /Mac|iPhone|iPad/.test(navigator.platform);
// logTabLabel names the log pane's next-tab key in footers.
export const logTabLabel = onMac ? '⌥⌘→' : 'ctrl+alt+→';
// termCloseLabel names alt+w, which closes the terminal shown.
export const termCloseLabel = onMac ? '⌥w' : 'alt+w';
// termLinkLabel names the click that opens a link in the terminal.
export const termLinkLabel = onMac ? '⌘+click' : 'ctrl+click';

// termKeyLabel names the terminal's key.
// ctrl+` on a Mac too: macOS keeps ⌘` for its next window unless that
// shortcut is turned off, so ⌘` works only on some Macs.
export const termKeyLabel = 'ctrl+`';
export const paletteKey = onMac ? '⌘p' : 'ctrl+p';

// appWindow is whether the page is in an app window (xf web with
// webBrowser), which a browser hands ctrl+n, ctrl+t and ctrl+w, or in the
// Mac app's own (xf app), which sets xfApp before the page loads. Off a
// Mac a tab never sees ctrl+n, so ctrl+n/ctrl+p move only where ctrlNMoves.
export const appWindow = matchMedia('(display-mode: standalone)').matches || !!globalThis.xfApp;
export const ctrlNMoves = onMac || appWindow;

// openLink opens a web page in a new tab. An app window asks xf to open
// it with the system's opener, which puts it in a tab
// of the last browser window: Chrome would open a new window for it. An
// app window is on xf's machine, as xf started it; a tab may not be.
export function openLink(url) {
  const inTab = () => window.open(url, '_blank', 'noopener');
  if (!appWindow) { inTab(); return; }
  post('/api/open-url', { url }).then((r) => { if (!r.ok) inTab(); }, inTab);
}

// paletteKeyMovesDown is whether the palette's key, pressed again in the
// open palette, moves down, as in VS Code's quick open. Off a Mac in an
// app window it doesn't: there ctrl+p moves up and ctrl+n down.
// A tab off a Mac never gets ctrl+n, so there ctrl+p moves down.
export const paletteKeyMovesDown = onMac || !appWindow;

// commandsKey opens the palette on its ">" commands, as VS Code's command
// palette does: cmd+shift+p on a Mac, ctrl+shift+p elsewhere.
export const commandsKey = onMac ? '⇧⌘p' : 'ctrl+shift+p';

// saveKey saves and compiles from anywhere in the project view (see
// saveAndCompile): cmd+s on a Mac, ctrl+s elsewhere, instead of the
// browser saving the page.
export const saveKey = onMac ? '⌘s' : 'ctrl+s';
export function isSaveKey(e) {
  const mod = onMac ? e.metaKey && !e.ctrlKey : e.ctrlKey && !e.metaKey;
  return mod && !e.altKey && !e.shiftKey && (e.key === 's' || e.key === 'S');
}

function isP(e, shift) {
  const mod = onMac ? e.metaKey && !e.ctrlKey : e.ctrlKey && !e.metaKey;
  return mod && !e.altKey && e.shiftKey === shift && (e.key === 'p' || e.key === 'P');
}
export const isPaletteKey = (e) => isP(e, false);
export const isCommandsKey = (e) => isP(e, true);

// projectsKey shows and hides the column's projects tab, as ctrl+g does
// Source Control: cmd+shift+w on a Mac, ctrl+shift+w elsewhere.
export const projectsKey = onMac ? '⇧⌘w' : 'ctrl+shift+w';

// revealKey shows the open file in the file tree, as VS Code's Show
// Explorer does: cmd+shift+e on a Mac, ctrl+shift+e elsewhere.
export const revealKey = onMac ? '⇧⌘e' : 'ctrl+shift+e';
export function isRevealKey(e) {
  const mod = onMac ? e.metaKey && !e.ctrlKey : e.ctrlKey && !e.metaKey;
  return mod && !e.altKey && e.shiftKey && (e.key === 'e' || e.key === 'E');
}
export function isProjectsKey(e) {
  const mod = onMac ? e.metaKey && !e.ctrlKey : e.ctrlKey && !e.metaKey;
  return mod && !e.altKey && e.shiftKey && (e.key === 'w' || e.key === 'W');
}

// keyName normalizes a KeyboardEvent to a short key string: "j", "G",
// "ctrl+d", "enter", "shift+tab", "space".
export function keyName(e) {
  const named = {
    Enter: 'enter', Escape: 'esc', Tab: 'tab', Backspace: 'backspace', ArrowUp: 'up', ArrowDown: 'down',
    ArrowLeft: 'left', ArrowRight: 'right', Home: 'home', End: 'end', PageUp: 'pgup', PageDown: 'pgdown', ' ': 'space',
  };
  let k = named[e.key] || e.key;
  if (k === 'tab' && e.shiftKey) return 'shift+tab';
  if (e.ctrlKey && k.length === 1) return 'ctrl+' + k.toLowerCase();
  return k;
}

// vimKeyTokens splits a vim key sequence (with <leader> expanded) into
// keyName() tokens so non-editor panes can match vimFileTree too.
const vimSpecial = {
  space: 'space', cr: 'enter', enter: 'enter', return: 'enter',
  esc: 'esc', escape: 'esc', tab: 'tab', 's-tab': 'shift+tab',
  bs: 'backspace', backspace: 'backspace',
  up: 'up', down: 'down', left: 'left', right: 'right',
  home: 'home', end: 'end', pageup: 'pgup', pagedown: 'pgdown',
  lt: '<', bar: '|', bslash: '\\',
};
export function vimKeyTokens(keys) {
  const parts = (keys || '').match(/<[^>]+>|./gsu) || [];
  return parts.map((p) => {
    if (!p.startsWith('<') || !p.endsWith('>')) return p;
    const inner = p.slice(1, -1).toLowerCase();
    if (vimSpecial[inner]) return vimSpecial[inner];
    const ctrl = /^c-(.)$/.exec(inner);
    if (ctrl) return 'ctrl+' + ctrl[1];
    return p;
  });
}

function vimTreeTokens() {
  const ks = S.boot && S.boot.vimKeys;
  const leader = (ks && ks.vimLeader) || '<Space>';
  const raw = (ks && ks.vimFileTree) || '<leader>nt';
  return vimKeyTokens(raw.replace(/<leader>/gi, leader));
}

let vimSeqHeld = [], vimSeqTimer = 0, vimSeqReplaying = false;
function clearVimSeq() {
  clearTimeout(vimSeqTimer);
  vimSeqTimer = 0;
  vimSeqHeld = [];
}

function canMatchVimTree(seq) {
  if (!vimOn() || vimSeqReplaying || !hooks.toggleTree || !seq.length) return false;
  if (columnsFocused() && S.cols.typing) return false;
  if (S.focus === 'tree' && hooks.treeBlocksLeader && hooks.treeBlocksLeader(seq[0])) return false;
  if (S.focus === 'sql' && errorsTabShown() && seq[0] === 'space') return false;
  return true;
}

function matchVimTreeKey(k) {
  const seq = vimTreeTokens();
  if (!canMatchVimTree(seq)) { clearVimSeq(); return false; }
  if (k === 'esc' && vimSeqHeld.length) { clearVimSeq(); return true; }
  const typed = [...vimSeqHeld, k];
  if (typed.every((tok, i) => tok === seq[i])) {
    if (typed.length === seq.length) {
      clearVimSeq();
      hooks.toggleTree();
      return true;
    }
    vimSeqHeld = typed;
    clearTimeout(vimSeqTimer);
    vimSeqTimer = setTimeout(() => {
      const keys = vimSeqHeld;
      clearVimSeq();
      vimSeqReplaying = true;
      try { for (const hk of keys) handleKey(hk); } finally { vimSeqReplaying = false; }
      redraw();
    }, 1000);
    if (vimSeqTimer && vimSeqTimer.unref) vimSeqTimer.unref();
    return true;
  }
  if (!vimSeqHeld.length) return false;
  const prev = vimSeqHeld;
  clearVimSeq();
  vimSeqReplaying = true;
  let used = false;
  try {
    for (const hk of prev) if (handleKey(hk)) used = true;
  } finally {
    vimSeqReplaying = false;
  }
  return handleKey(k) || used;
}

// handleKey dispatches a key: overlays first, then the focused pane's
// keys, then the global ones. It reports whether it used the key.
export function handleKey(k) {
  // ctrl+n and ctrl+p move as ↓ and ↑ do in lists.
  if (k === 'ctrl+n') k = 'down';
  if (k === 'ctrl+p') k = 'up';
  if (vimSeqHeld.length && (S.mode !== 'project' || S.overlay || S.checks || S.inspector || S.depGraph || S.sqlSearch.typing ||
      (hooks.settingsOpen && hooks.settingsOpen()) || (hooks.scratchOpen && hooks.scratchOpen()) ||
      k === 'palette' || k === 'commands' || k === 'ctrl+c')) clearVimSeq();
  // The connect dialog is over any page, the Settings included.
  if (S.overlay === 'forgeConnect') return hooks.forgeConnectKey(k);
  if (hooks.settingsOpen && hooks.settingsOpen()) return hooks.settingsKey(k);
  if (S.mode === 'picker') return pickerKey(k);
  if (S.mode !== 'project') return false;
  if (hooks.scratchOpen && hooks.scratchOpen() && !S.overlay) return hooks.scratchKey(k);
  // The dependency inspector has only its own few keys (inspector.js), and
  // the SQL warehouse picker's while that is open.
  if (S.inspector && S.overlay === 'dbxWarehouse') return hooks.dbxKey ? hooks.dbxKey(k) : true;
  if (S.inspector) return k === 'palette' || k === 'commands' || !hooks.inspectorKey ? true : hooks.inspectorKey(k);
  // The dependency graph has its own keys, its command palette, and project switcher (graph.js).
  if (S.depGraph) {
    if (S.overlay === 'projects') {
      if (k === 'ctrl+c') { closeOverlay(); return true; }
      if (k === 'palette' || k === 'commands') return true;
      pickerKey(k);
      return true;
    }
    if (k === 'commands') {
      if (S.overlay === 'palette') setPaletteQuery('>');
      else if (!S.overlay && !S.depGraph.find) openDepGraphPalette();
      return true;
    }
    if (S.overlay === 'palette') return false; // its input handles keys
    return hooks.depGraphKey ? hooks.depGraphKey(k) : true;
  }
  // The Checks page has its own keys, its command palette, and its prompts.
  if (S.checks) {
    if (S.overlay === 'base') return baseKey(k);
    if (S.overlay === 'prod') {
      if (k === 'esc' || k === 'ctrl+c') { answerProd(true); return true; }
      return k === 'palette' || k === 'commands' ? true : false;
    }
    if (S.overlay === 'projects') {
      if (k === 'ctrl+c') { closeOverlay(); return true; }
      if (k === 'palette' || k === 'commands') return true;
      pickerKey(k);
      return true;
    }
    if (k === 'commands') {
      if (S.overlay === 'palette') setPaletteQuery('>');
      else if (!S.overlay) openChecksPalette();
      return true;
    }
    if (S.overlay === 'palette') return false; // its input handles keys
    if (k !== 'palette') checkKey(S.checks, k);
    return true;
  }
  // "palette" is paletteKey, named by main.js and the footer's chip;
  // "commands" is commandsKey, named by main.js.
  if (k === 'palette' || k === 'commands') {
    if (['confirmQuit', 'confirmClose', 'confirmClear', 'confirmFull', 'confirmRemoveWorktree', 'prod', 'sourceConflict', 'scratchNew', 'watch', 'deferAsk'].includes(S.overlay)) return true;
    if (k === 'commands' && S.overlay === 'palette') setPaletteQuery('>');
    else openPalette(k === 'commands' ? '>' : '');
    return true;
  }
  const prevFlash = S.flash;
  S.flash = '';
  if (k !== 'Y') S.copiedRel = null;

  if (k === 'ctrl+c') {
    if (S.overlay && S.overlay !== 'confirmQuit') { closeOverlay(); return true; }
    // On the preview tab it cancels the preview's query, before a run.
    if (S.focus === 'log' && S.logTab === 'preview' && hooks.previewCancel && hooks.previewCancel()) return true;
    if (running()) { S.overlay = null; cancelRun(); return true; }
    if (hooks.previewCancel && hooks.previewCancel()) return true;
    return true;
  }
  switch (S.overlay) {
    // y, enter or ctrl+q closes; any other key, esc included, stays.
    case 'confirmQuit':
      S.overlay = null;
      if (k === 'y' || k === 'enter' || k === 'ctrl+q') closeProject();
      return true;
    // y or enter closes the other project; any other key keeps it.
    case 'confirmClose': {
      const c = S.closeOther;
      S.overlay = null;
      S.closeOther = null;
      if (c && (k === 'y' || k === 'enter')) closeListed(c); else say('kept ' + (c ? c.name : 'it') + ' open');
      return true;
    }
    case 'confirmClear':
      S.overlay = null;
      if (k === 'y') clearHistory(); else say('history kept');
      return true;
    // y or enter removes the worktree (ADR 0032), the dialog staying until
    // it is gone, or to say why not; any other key keeps it. While the
    // removal works, keys wait.
    case 'confirmRemoveWorktree': {
      const c = S.removeWorktree;
      if (c && c.busy) return true;
      if (c && (k === 'y' || k === 'enter')) { removeListedWorktree(c); return true; }
      S.overlay = null;
      S.removeWorktree = null;
      say('worktree kept');
      return true;
    }
    case 'confirmFull':
      S.overlay = null;
      if (k === 'y') launch(S.confirm.req); else say('full refresh cancelled');
      S.confirm = null;
      return true;
    case 'prod':
      if (k === 'esc') { answerProd(true); return true; }
      return false; // its own input and buttons
    case 'deferAsk': return deferAskKey(k);
    case 'watch': return false; // its own input
    case 'dbxWarehouse': return hooks.dbxKey ? hooks.dbxKey(k) : true;
    case 'dbxProfile': return hooks.dbxProfileKey ? hooks.dbxProfileKey(k) : true;
    case 'projects': pickerKey(k); return true;
    case 'changed': changedKey(k); return true;
    case 'errors': return errorsKey(k);
    case 'help': return helpKey(k);
    case 'palette': return false; // its input handles keys
    case 'editor': return editorKey(k);
    case 'python': if (hooks.pythonKey) return hooks.pythonKey(k); S.overlay = null; return true;
    case 'tags': return tagsKey(k);
    case 'branches': return branchesKey(k);
    case 'base': return baseKey(k);
    case 'merge': return mergeKey(k);
    case 'scratchNew': return hooks.scratchNewKey(k);
    case 'sourceConflict': return hooks.conflictKey(k);
    case 'gitOutput': return hooks.gitOutputKey(k);
  }
  if (S.sqlSearch.typing) return false;
  if (matchVimTreeKey(k)) return true;

  if (S.focus === 'sql' && previewShown()) {
    if (hooks.markdownKey && hooks.markdownKey(k)) return true;
  } else if (columnsFocused()) {
    if (S.cols.typing) return false;
    if (columnsKey(k)) return true;
  } else if (S.focus === 'sql' && errorsTabShown()) {
    if (errorsTabKey(k)) return true;
  } else if (S.focus === 'sql') {
    if (sqlKey(k)) return true;
  } else if (S.focus === 'source') {
    if (hooks.sourceKey(k)) return true;
  } else if (S.focus === 'tree') {
    if (hooks.treeKey(k)) return true;
  } else if (S.focus === 'log') {
    if (jobsTableKey(k)) return true;
  }

  switch (k) {
    // esc closes what it can first; leaving is ctrl+q's (exit.js).
    case 'esc':
      if (S.zoomed) { S.zoomed = false; return true; }
      S.flash = prevFlash === S.flash ? '' : S.flash;
      return true;
    case '/': if (!plainFolder()) say(`/ searches the SQL, columns or source: ${paletteKey} then # goes to an action`); return true;
    case ']': if (!plainFolder()) cycleInFile(1); return true;
    case '[': if (!plainFolder()) cycleInFile(-1); return true;
    case 'L': toggleLog(); return true;
    case 'ctrl+j': togglePanel(); return true;
    case 'ctrl+`': if (S.caps.terminal) toggleTerm(); return true;
    case '?': openHelp(); return true;
    case 'E': hooks.toggleSource(); return true;
    case 'e': showErrorsOrSay(); return true;
    case 'B': openBranches(); return true;
    // Panes are ctrl+0…3: tab goes round pane 2's
    // errors, sql, columns and lineage tabs (ADR 0009). The log pane's
    // are ⌥⌘←/→ (ADR 0023). Elsewhere tab does nothing, so the browser
    // doesn't move focus either, nor beside a Markdown file, whose preview
    // has those tabs' place.
    case 'tab': case 'shift+tab':
      if (!previewShown() && (S.focus === 'sql' || S.focus === 'lineage')) nextSQLTab(k === 'tab' ? 1 : -1);
      return true;
    case 'ctrl+0': hooks.treeFocus(); return true;
    case 'ctrl+1': {
      if (!sourceShown()) { say('no source pane: E shows it'); return true; }
      // Out of the file tree or Source Control, in vim's normal mode.
      const fromTree = S.focus === 'tree';
      setFocus('source');
      if (fromTree && hooks.sourceReturn) hooks.sourceReturn();
      return true;
    }
    case 'ctrl+2': setFocus(S.focus === 'actions' ? 'sql' : 'actions'); return true;
    case 'ctrl+3': focusLog(); return true;
  }
  // Pane 2 keys only apply when focused outside pane 1 (source) and the
  // file tree.
  if (S.focus === 'source' || S.focus === 'tree') return false;
  if (plainFolder()) return S.focus === 'log' && logKey(k);
  switch (k) {
    // c switches the columns and the sql; only saveKey compiles (ADR 0017).
    case 'c': columnsOrSQL(); return true;
    case 'O': toggleLineage(); return true;
    case 'r': startRun(); return true;
    case 'R': openChanged(); return true;
    case 'T': openTags(); return true;
    case 'I': openImpact(); return true;
    case 'C': openCost(); return true;
    case 'K': checkModel(); return true;
    case 'M': openDepGraph(S.sel); return true;
    case 'd': toggleFlag('deps'); return true;
    case 'D': toggleFlag('dependents'); return true;
    case 'f': toggleFlag('full'); return true;
    case 'a': toggleFlag('api'); return true;
    case 's': if (S.caps.scratch) hooks.askNew(); return true;
    case 'F': toggleFollow(); return true;
    case 'o': openInEditor(); return true;
    case 'Z': say('Z shows xf full screen in neovim, which xf web isn\'t in'); return true;
    case 'i': case 'v': toggleIncremental(); return true;
  }
  switch (S.focus) {
    case 'actions': return actionsKey(k);
    case 'lineage': return lineageKey(k);
    case 'log': return logKey(k);
  }
  return false;
}

export function closeOverlay() {
  if (S.overlay === 'prod') { answerProd(true); return; }
  if (S.overlay === 'watch') { closeWatch(); return; }
  if (S.overlay === 'confirmFull') say('full refresh cancelled');
  if (S.overlay === 'deferAsk') { deferAskKey('esc'); return; }
  if (S.overlay === 'palette') { cancelPalette(); return; }
  if (S.overlay === 'base') { closeBase(); return; }
  if (S.overlay === 'merge') { closeMerge(); return; }
  if (S.overlay === 'forgeConnect') { hooks.forgeConnectClose(); return; }
  if (S.overlay === 'projects') S.scratchPick = null;
  S.overlay = null;
}

// leaveOverlay closes the open overlay as its esc does, so a conflict keeps
// your changes and a confirm says no; one whose esc only clears its box is
// closed anyway.
export function leaveOverlay() {
  if (S.overlay === 'forgeConnect') { closeOverlay(); return; }
  if (!S.overlay || S.mode !== 'project') return;
  if (S.overlay === 'palette') { closeOverlay(); return; }
  handleKey('esc');
  if (S.overlay) closeOverlay();
}

function actionsKey(k) {
  const ref = S.view;
  switch (k) {
    case 'u': openTable(ref); return true;
    case 'y': copyTarget(ref); return true;
    case 'Y': copyPath(ref); return true;
    case 'k': case 'up': case 'ctrl+p': moveInActions(-1); return true;
    case 'j': case 'down': case 'ctrl+n': moveInActions(1); return true;
    case 'g': case 'home': moveInActions(-2); return true;
    case 'G': case 'end': moveInActions(2); return true;
  }
  return false;
}

function lineageKey(k) {
  const ref = lineageSelected();
  switch (k) {
    case 'u': openTable(ref); return true;
    case 'y': copyTarget(ref); return true;
    case 'Y': copyPath(ref); return true;
    case 'k': case 'up': case 'ctrl+p': moveLineage(-1); return true;
    case 'j': case 'down': case 'ctrl+n': moveLineage(1); return true;
    case 'g': case 'home': lineageToEnd(-1); return true;
    case 'G': case 'end': lineageToEnd(1); return true;
    case 'backspace': goBack(); return true;
  }
  return false;
}

function errorsKey(k) {
  switch (k) {
    case 'esc': case 'q': case 'e': S.overlay = null; return true;
    case 'z': S.errorsZoomed = !S.errorsZoomed; return true;
    case 'y': copy(errorsText(), 'copied the errors'); return true;
    case 'j': case 'down': scrollOverlay(40); return true;
    case 'k': case 'up': scrollOverlay(-40); return true;
    case 'ctrl+d': case 'pgdown': scrollOverlay(300); return true;
    case 'ctrl+u': case 'pgup': scrollOverlay(-300); return true;
    case 'g': case 'home': scrollOverlay(-1e9); return true;
    case 'G': case 'end': scrollOverlay(1e9); return true;
  }
  return true;
}

export function errorsText() {
  const e = S.errors;
  if (!e) return '';
  const out = [];
  if (e.compileErr || e.errors.length) {
    out.push('compile errors');
    if (e.compileErr) out.push(e.tool + ' compile failed', e.compileErr);
    if (e.fix) out.push('fix: ' + e.fix.why + ': ' + e.fix.command);
    for (const x of e.errors) out.push(x.file, ...x.message.split('\n').map((l) => '  ' + l));
  }
  if (e.warnings && e.warnings.length) {
    if (out.length) out.push('');
    out.push('compile warnings');
    for (const x of e.warnings) out.push(x.file, ...x.message.split('\n').map((l) => '  ' + l));
  }
  if (e.dryRun.length || e.auth) {
    if (out.length) out.push('');
    out.push('dry run errors');
    if (e.auth) out.push(e.auth);
    for (const x of e.dryRun) {
      out.push(x.name + (x.label ? ' (' + x.label + ')' : '') + (x.file ? ' · ' + x.file : ''));
      out.push(...x.msg.split('\n').map((l) => '  ' + l));
    }
  }
  return out.join('\n');
}

// The , and ? overlays search as vim does: / types a query, enter keeps
// it, n and N go between matching rows.
function searchable(o, k, matches, scrollTo) {
  switch (k) {
    case '/': o.typing = true; o.query = ''; o.cur = 0; return true;
    case 'n': case 'N': {
      const m = matches();
      if (!m.length) return true;
      o.cur = (o.cur + (k === 'n' ? 1 : -1) + m.length) % m.length;
      scrollTo(m[o.cur]);
      return true;
    }
    case 'esc':
      if (o.query) { o.query = ''; o.cur = 0; return true; }
      S.overlay = null;
      return true;
    case 'q': S.overlay = null; return true;
    case 'j': case 'down': scrollOverlay(40); return true;
    case 'k': case 'up': scrollOverlay(-40); return true;
    case 'ctrl+d': case 'pgdown': scrollOverlay(300); return true;
    case 'ctrl+u': case 'pgup': scrollOverlay(-300); return true;
    case 'g': case 'home': scrollOverlay(-1e9); return true;
    case 'G': case 'end': scrollOverlay(1e9); return true;
  }
  return true;
}

export function scrollToMatch(i) {
  let el = document.querySelector(`.overlay [data-match="${i}"]`);
  // A row laid out with display: contents (the , overlay's) has no box
  // to scroll to: its first cell has.
  if (el && !el.getClientRects().length) el = el.firstElementChild;
  if (el) el.scrollIntoView({ block: 'center' });
}

function helpKey(k) {
  if (S.help.typing) return false;
  if (k === '?') { S.overlay = null; return true; }
  return searchable(S.help, k, helpMatches, (i) => scrollToMatch(i));
}

export let helpRowsCache = [];
export function helpMatches() {
  const q = S.help.query.trim().toLowerCase();
  if (!q) return [];
  const out = [];
  helpRowsCache.forEach((r, i) => { if ((r.title || (r.key + ' ' + r.desc)).toLowerCase().includes(q)) out.push(i); });
  return out;
}
export function setHelpRows(rows) { helpRowsCache = rows; }

function tagsKey(k) {
  const t = S.tags;
  if (!t.options) return false; // the query has the keys
  switch (k) {
    case 'esc': case 'q': S.overlay = null; return true;
    case '/': t.options = false; return true;
    case 'd': S.flags.deps = !S.flags.deps; return true;
    case 'D': S.flags.dependents = !S.flags.dependents; return true;
    case 'f': S.flags.full = !S.flags.full; return true;
    case 'a': if (S.caps.api) S.flags.api = !S.flags.api; else say('API runs are not available'); return true;
    case 'space': toggleTag(); return true;
    case 'enter': runTags(); return true;
    case 'j': case 'down': t.cursor = Math.min(t.cursor + 1, Math.max(t.list.length - 1, 0)); return true;
    case 'k': case 'up': t.cursor = Math.max(t.cursor - 1, 0); return true;
  }
  return true;
}

// ---- pane sizes ----

// The sizes panes were dragged to are this browser's, kept per project.
const sizesKey = () => 'xf-web:sizes:' + (S.boot ? S.boot.root : '');
let sizes = null;

export function paneSize(id) {
  if (!sizes) {
    try { sizes = JSON.parse(localStorage.getItem(sizesKey()) || '{}'); } catch { sizes = {}; }
  }
  return sizes[id] || 0;
}

export function setPaneSize(id, h) {
  paneSize(id);
  if (h) sizes[id] = h; else delete sizes[id];
  try { localStorage.setItem(sizesKey(), JSON.stringify(sizes)); } catch { /* sizes last this page only */ }
}

// ---- mouse helpers the panes use ----

export function clickAction(id) {
  setFocus('actions');
  if (id !== S.sel) selectInPane(id);
  redraw();
}

export function clickLineage(i, jump) {
  setFocus('lineage');
  S.lineageCursor = i;
  if (jump) jumpTo(lineageSelected());
  redraw();
}

// cutTitle is an onMouseMove that has text, which an element shows, as its
// hover only while the element (or sel in it) cuts it off. On each move, as
// a resize or a redraw changes the element in place.
export const cutTitle = (text, sel) => (e) => {
  const el = e.currentTarget, part = sel ? el.querySelector(sel) : el;
  el.title = part && part.scrollWidth > part.clientWidth ? text : '';
};

export { vim, toggleColumns, toggleIncremental, toggleFlag, startRun, toggleLineage, focusLog, nextTab, openKept, compile, openTable, copyTarget, copyPath, copySQL, openInEditor, showErrorsOrSay, openPalette as palette };

// What other modules take from here, now kept in modules of their own.
export { backToMergeList, canConfirmMerge, cancelWorktreeName, closeBase, closeMerge, confirmMerge, fetchBases, fetchBranches, fetchMerge, moveBase, moveBranches, moveMerge, nameWorktree, newBranchName, openBase, openBranches, openMerge, openNewWorktree, openSCMFromMerge, openWorktree, pickBase, selectMergeBranch, setBaseQuery, setBranchesQuery, setMergeQuery, setWorktreeName, switchBranch, toggleMergeRef, worktreeFolder } from './branches.js';
export { answerDefer, deferGroups, deferOn, toggleDefer } from './checks.js';
export { answerProd, prodBusy, checkNames, branchBills, branchLine, changedCursorRows, changedListed, changedPreview, checkBranch, checkStale, checksKey, checksTabs, closeChecks, closeChecksPopout, dockChecks, openChanged, openChecks, openCost, openImpact, openTags, popoutChecks, requestChanged, runTags, scrollOverlay, setTagsQuery, tagsRun, toggleTag } from './checks.js';
export { actOnErrorRow, runAuthFix, errorGroups, errorKinds, errorRows, errorsTabShown, fixHere, pickSQLTab, runFix, runLogFix, runStep, showErrorsTab, sqlTabOn } from './errors-tab.js';
export { activeTerm, termLabel, clearHistory, closeTerm, closeWatch, JOB_COLS, loadTerms, newTerm, nextTerm, nextTermId, jobsRows, jobsShown, logTabs, nextJobsSort, openURL, scrollLog, setJobsQuery, shownJobs, sortJobsBy, submitWatch, takePageTermFocus, termPage, togglePageTerm, togglePageTermZoom } from './log-tabs.js';
export { addFound, choices, choose, openGCP, askStopLeftover, leftWords, openLeftover, closeScratchPicker, leaveFind, openScratchPicker, openScratchWarehouse, pickProject, pickScratchWarehouse, pickerKey, setPickerQuery, toggleFound } from './picker.js';
export { endSQLSearch, setSQLSearchQuery } from './sql-pane.js';
