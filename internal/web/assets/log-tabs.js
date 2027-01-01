// The log pane's tabs: the run's log, its jobs, the kept runs, the
// preview of an action's rows (preview.js) and the terminal's shells.

import { S, copy, get, hooks, openLink, plainFolder, post, redraw, say, setFocus, showTerm, termFocused, togglePanel } from './state.js';

export const hasTabs = () => S.caps.history;

export function jobsShown() {
  if (S.run && S.run.ran) return S.run.jobs;
  return S.history.last;
}

// logTabs are the log pane's tabs, in the order ⌥⌘→ and t go round them.
export function logTabs() {
  if (plainFolder()) return [S.caps.terminal ? 'term' : 'log']; // nothing runs there to log
  const tabs = hasTabs() ? ['log', 'jobs', 'history'] : ['log'];
  if (S.caps.scratch) tabs.push('preview');
  if (S.caps.terminal) tabs.push('term');
  return tabs;
}

// nextTab shows the log pane's next tab (dir -1: the one before), each
// of the terminal's shells being a tab. Leaving the terminal takes the
// keys out of it, so the log pane's keys work again; the terminal takes
// them when it shows (TermBody).
export function nextTab(dir = 1) {
  const tabs = logTabs();
  if (tabs.length < 2) return false;
  if (S.logTab === 'term') {
    const i = S.terms.indexOf(activeTerm()) + dir;
    if (i >= 0 && i < S.terms.length) { S.termId = S.terms[i]; return true; }
    if (typeof document !== 'undefined' && document.activeElement instanceof HTMLElement &&
      document.activeElement.closest('.xterm')) document.activeElement.blur();
  }
  S.logTab = tabs[(tabs.indexOf(S.logTab) + dir + tabs.length) % tabs.length];
  if (S.logTab === 'term' && S.terms.length) S.termId = dir > 0 ? S.terms[0] : S.terms[S.terms.length - 1];
  if (S.logTab === 'history') get('/api/history').then((h) => { S.history = h; redraw(); }).catch(() => {});
  return true;
}

// ---- the terminal's shells ----

// activeTerm is the id of the shell the terminal tab shows: the one
// picked while it is still open, or else the first; 0 (the server's
// first) before the list has come.
export function activeTerm() {
  return S.terms.includes(S.termId) ? S.termId : (S.terms[0] || 0);
}

let listing = null;

// loadTerms asks for the project's shells, once at a time; the tab waits
// for them, so a shell is never shown as id 0 and again by its own id.
export function loadTerms() {
  if (!listing) {
    listing = get('/api/term/list').then(setTerms).finally(() => { listing = null; });
  }
  return listing;
}

// setTerms takes the shells' ids and names, from the list or the
// "terms" event: another page's new or closed shells among them, and a
// command starting or ending in one.
export function setTerms(v) {
  S.terms = (v && v.ids) || [];
  S.termNames = {};
  S.terms.forEach((id, i) => { S.termNames[id] = (v.names && v.names[i]) || ''; });
  S.termId = activeTerm();
  if (hooks.termsChanged) hooks.termsChanged();
}

// termLabel is shell id's tab's name: the command running in it, else
// its shell's (zsh); "terminal" for one not started or ended. A name
// another tab shares too gets the tab's place, counted from 1, so it
// stays put when a neighbour's command starts or ends: zsh 1 │ dbt │ zsh 3.
export function termLabel(id) {
  const name = (id) => S.termNames[id] || 'terminal';
  const n = name(id);
  if (S.terms.filter((other) => name(other) === n).length < 2) return n;
  return n + ' ' + (S.terms.indexOf(id) + 1);
}

// termPage is the page over the project that shows these shells in a
// terminal of its own, under what it shows: 'settings' (which opens over
// Checks too) or 'checks', '' for neither. S has each one's state by its
// name: checksTerm says it shows, checksTermFocus gives it the keys at
// the next draw, and checksTermZoomed fills the page with it.
export const termPage = () => (hooks.settingsOpen && hooks.settingsOpen() ? 'settings' : S.checks ? 'checks' : '');

// showPageTerm shows page's terminal and gives it the keys.
function showPageTerm(page) {
  S[page + 'Term'] = true;
  S[page + 'TermFocus'] = true;
}

// hidePageTerm hides page's terminal, taking the keys out of it.
function hidePageTerm(page) {
  if (termFocused()) document.activeElement.blur();
  S[page + 'Term'] = false;
  S[page + 'TermZoomed'] = false;
}

// togglePageTerm is ctrl+` on such a page: it shows the terminal with the
// keys, as the log pane's tab does in the project view; again, while the
// terminal has the keys, it hides it. ⌘j (panel) hides it whether it has
// the keys or not.
export function togglePageTerm(panel) {
  const page = termPage();
  if (S[page + 'Term'] && (panel || termFocused())) hidePageTerm(page);
  else showPageTerm(page);
}

// togglePageTermZoom is ⌘z (alt+z) in the page's terminal: fill the page
// with it, or put the rest back above it.
export function togglePageTermZoom() {
  const page = termPage();
  S[page + 'TermZoomed'] = !(S[page + 'Term'] && S[page + 'TermZoomed']);
  showPageTerm(page);
}

// takePageTermFocus says the page's terminal takes the keys this draw,
// once.
export function takePageTermFocus() {
  const page = termPage();
  const f = S[page + 'TermFocus'];
  S[page + 'TermFocus'] = false;
  return !!f;
}

// newTerm opens another shell, shows it and gives it the keys.
export async function newTerm() {
  if (!S.caps.terminal) return;
  try {
    const v = await post('/api/term/new');
    setTerms(v);
    S.termId = v.id;
    if (termPage()) showPageTerm(termPage()); else showTerm();
  } catch (e) { say('terminal: ' + e.message); }
  redraw();
}

// nextTermId is the shell dir steps from the active one, wrapping round,
// or 0 when fewer than two shells are open.
export function nextTermId(dir = 1) {
  if (S.terms.length < 2) return 0;
  const i = S.terms.indexOf(activeTerm());
  return S.terms[(i + dir + S.terms.length) % S.terms.length];
}

// nextTerm goes to the next open terminal (dir -1: the one before),
// showing the terminal and giving it the keys.
export function nextTerm(dir = 1) {
  const id = nextTermId(dir);
  if (!id) return false;
  S.termId = id;
  if (termPage()) showPageTerm(termPage()); else showTerm();
  return true;
}

// closeTerm stops shell id (the one shown) and drops its tab, showing
// the one beside it. Closing the last one hides the panel, as VS Code
// does; the terminal then shows a new shell.
export async function closeTerm(id = activeTerm()) {
  const i = S.terms.indexOf(id);
  const last = S.terms.length <= 1;
  const label = termLabel(id);
  // Asked before the answer, which a "terms" event may beat: either
  // takes the closed shell from the list and shows the first.
  const shown = activeTerm() === id;
  let v;
  try {
    v = await post('/api/term/close', { term: id });
  } catch (e) { say('terminal: ' + e.message); redraw(); return; }
  if (shown && v && v.ids && v.ids.length) S.termId = v.ids[Math.max(i - 1, 0)];
  setTerms(v);
  const page = termPage();
  if (page) { if (last) hidePageTerm(page); else S[page + 'TermFocus'] = true; }
  else if (last && S.logTab === 'term' && S.showLog) togglePanel();
  else if (S.logTab === 'term' && S.showLog) setFocus('log');
  say('closed ' + (label === 'terminal' ? 'the terminal' : label));
  redraw();
}

// ---- watching a workflow xf did not start ----

// openWatch asks for the workflow to watch: the ID of a workflow invocation,
// or the URL of its page in the Cloud console.
export function openWatch() {
  S.watch = { input: '', busy: false, err: '' };
  S.overlay = 'watch';
}

export function closeWatch() {
  S.watch = null;
  if (S.overlay === 'watch') S.overlay = null;
}

// submitWatch has the server follow the workflow. It takes the run's place,
// so its cost table is the jobs tab's, and it is kept in the history as
// external; a refusal (a bad ID, a run in progress) stays in the prompt.
export async function submitWatch() {
  const w = S.watch;
  if (!w || w.busy) return;
  if (!w.input.trim()) { w.err = 'paste a workflow ID, or the URL of its page in the console'; redraw(); return; }
  w.busy = true;
  w.err = '';
  redraw();
  try {
    const r = await post('/api/watch', { input: w.input });
    if (!r.ok) { w.busy = false; w.err = r.message; redraw(); return; }
    closeWatch();
    S.showLog = true;
    S.logTab = hasTabs() ? 'jobs' : 'log';
    S.jobsCursor = 0;
  } catch (e) { w.busy = false; w.err = e.message; }
  redraw();
}

export async function openKept(row) {
  try {
    S.historyJobs = await get('/api/history/jobs?id=' + encodeURIComponent(row.id));
    S.historyOpen = row.id;
    S.jobsCursor = 0;
  } catch (e) { say(e.message); }
  redraw();
}

export function openURL(url, what) {
  if (!url) return false;
  openLink(url);
  say('opening ' + what + ' in the browser');
  return true;
}

// shownJobs is the table of jobs the log pane shows: the jobs tab's, or
// that of the kept run opened in the history.
export function shownJobs() {
  if (S.logTab === 'jobs') return jobsShown();
  if (S.logTab === 'history' && S.historyOpen) return S.historyJobs;
  return null;
}

// The jobs table's columns, in the order S goes round them. A number
// column sorts biggest first and a text one A to Z; a second click on its
// header turns that round, and a third goes back to the run's order.
export const JOB_COLS = [
  { id: 'target', label: 'Target' },
  { id: 'state', label: 'State' },
  { id: 'duration', label: 'Duration', num: (r) => (r.hasDuration ? r.durationMs || 0 : undefined) },
  { id: 'slot', label: 'Slot time', num: (r) => (r.hasJob ? r.slotMs || 0 : undefined) },
  { id: 'billed', label: 'Billed', num: (r) => (r.hasJob ? r.bytes || 0 : undefined) },
  { id: 'cost', label: 'Est. cost', num: (r) => (r.hasJob ? r.costUsd || 0 : undefined) },
];
const SORT_ORDER = ['duration', 'slot', 'billed', 'cost', 'target', 'state'];

// By state, what needs looking at comes first.
const STATE_RANK = { RUNNING: 0, FAILED: 1, CANCELLED: 1, PENDING: 2, SUCCEEDED: 3, SKIPPED: 4, DISABLED: 4 };

// jobsRows are t's rows as the table lists them: those matching the
// search, in the chosen order. Every word of the query must be in the
// target, the state or the failure.
export function jobsRows(t) {
  if (!t) return [];
  const words = S.jobsQuery.toLowerCase().split(/\s+/).filter(Boolean);
  let rows = !words.length ? t.rows : t.rows.filter((r) => {
    const hay = (r.target + ' ' + r.state + ' ' + (r.failure || '')).toLowerCase();
    return words.every((w) => hay.includes(w));
  });
  const col = JOB_COLS.find((c) => c.id === S.jobsSort.col);
  if (!col) return rows;
  const dir = S.jobsSort.desc ? -1 : 1;
  const key = col.num || (col.id === 'state' ? (r) => STATE_RANK[r.raw] ?? 2 : (r) => r.target);
  // Rows with no number yet (a job not looked up) stay last either way; a
  // number that is 0 is a number.
  return rows.slice().sort((a, b) => {
    const x = key(a), y = key(b);
    if (col.num && (x === undefined) !== (y === undefined)) return x === undefined ? 1 : -1;
    if (col.num && x === undefined) return a.target.localeCompare(b.target);
    return (x < y ? -1 : x > y ? 1 : 0) * dir || a.target.localeCompare(b.target);
  });
}

// sortJobsBy sorts by col as a click on its header does: its natural way
// first, then the other way, then back to the run's order.
export function sortJobsBy(col) {
  const c = JOB_COLS.find((x) => x.id === col);
  const s = S.jobsSort;
  if (s.col !== col) S.jobsSort = { col, desc: !!c.num };
  else if (s.desc === !!c.num) S.jobsSort = { col, desc: !s.desc };
  else S.jobsSort = { col: '', desc: false };
  showJobsTop();
  say(sortSaid());
}

// nextJobsSort is S: the next column, each its natural way, and after the
// last the run's order again.
export function nextJobsSort() {
  const i = SORT_ORDER.indexOf(S.jobsSort.col);
  const col = SORT_ORDER[i + 1] || '';
  S.jobsSort = { col, desc: !!(JOB_COLS.find((c) => c.id === col) || {}).num };
  showJobsTop();
  say(sortSaid());
}

function sortSaid() {
  const c = JOB_COLS.find((x) => x.id === S.jobsSort.col);
  if (!c) return 'jobs in the run\'s order';
  return 'jobs by ' + c.label.toLowerCase() + (c.num ? (S.jobsSort.desc ? ', biggest first' : ', smallest first') : (S.jobsSort.desc ? ', reversed' : ''));
}

// showJobsTop puts the cursor on the first row of the new order and
// scrolls the table to it: the biggest or smallest is what a sort is for,
// and the table was left scrolled to where the cursor's job used to be.
function showJobsTop() {
  S.jobsCursor = 0;
  if (typeof document !== 'undefined') {
    const box = document.querySelector('.jobs-view .table-scroll');
    if (box) box.scrollTop = 0;
  }
}

export function setJobsQuery(q) {
  S.jobsQuery = q;
  S.jobsCursor = 0;
}

// jobsTableKey has the keys of a table of jobs that come before the
// global ones: / searches it, esc clears the search, S sorts.
export function jobsTableKey(k) {
  if (!shownJobs()) return false;
  switch (k) {
    case '/': S.jobsTyping = true; return true;
    case 'S': nextJobsSort(); return true;
    case 'esc':
      if (!S.jobsQuery) return false;
      setJobsQuery('');
      return true;
  }
  return false;
}

function openJob(row) {
  if (!openURL(row && row.jobUrl, 'the BigQuery job')) say('no BigQuery job for this action');
}

export function logKey(k) {
  const tableRows = () => {
    const t = shownJobs();
    if (t) return jobsRows(t);
    return S.logTab === 'jobs' || (S.logTab === 'history' && S.historyOpen) ? [] : null;
  };
  if (S.logTab === 'preview' && hooks.previewKey && hooks.previewKey(k)) return true;
  if (k === 't' && nextTab()) return true;
  if (S.logTab === 'preview') return false;
  const rows = tableRows();
  if (k === 'u') {
    // u opens an API run's page in a table of jobs (or the selected job in
    // BigQuery), and in the history opens the run's page.
    const table = rows && shownJobs();
    if (table && table.url) openURL(table.url, 'the workflow invocation');
    else if (rows) openJob(rows[S.jobsCursor]);
    else if (S.logTab === 'history') {
      const row = S.history.rows[S.historyCursor];
      if (!openURL(row && row.url, 'the workflow invocation')) say('a CLI run has no page of its own: enter lists its jobs');
    } else if (S.run && S.run.url) openURL(S.run.url, 'the workflow invocation');
    else say(S.run && S.run.api && S.run.running ? 'no workflow invocation yet: Dataform is still compiling' : 'u opens an API run\'s workflow invocation; this run has none');
    return true;
  }
  if (rows) {
    const move = (n) => { S.jobsCursor = Math.min(Math.max(S.jobsCursor + n, 0), Math.max(rows.length - 1, 0)); };
    switch (k) {
      case 'j': case 'down': move(1); return true;
      case 'k': case 'up': move(-1); return true;
      case 'g': case 'home': S.jobsCursor = 0; return true;
      case 'G': case 'end': S.jobsCursor = Math.max(rows.length - 1, 0); return true;
      case 'ctrl+d': case 'pgdown': move(10); return true;
      case 'ctrl+u': case 'pgup': move(-10); return true;
      case 'enter': openJob(rows[S.jobsCursor]); return true;
      case 'backspace':
        if (S.logTab === 'history') { S.historyOpen = null; S.historyJobs = null; }
        return true;
    }
    return true;
  }
  if (S.logTab === 'history') {
    const n = S.history.rows.length;
    const move = (d) => {
      S.historyCursor = Math.min(Math.max(S.historyCursor + d, 0), Math.max(n - 1, 0));
      const row = S.history.rows[S.historyCursor];
      if (row) post('/api/history/refresh', { id: row.id }).catch(() => {});
    };
    switch (k) {
      case 'j': case 'down': move(1); return true;
      case 'k': case 'up': move(-1); return true;
      case 'g': case 'home': S.historyCursor = 0; return true;
      case 'G': case 'end': move(n); return true;
      case 'enter': { const row = S.history.rows[S.historyCursor]; if (row) openKept(row); return true; }
      case 'X':
        if (!n) { say('no kept runs to clear'); return true; }
        S.overlay = 'confirmClear';
        return true;
    }
    return true;
  }
  // The log itself: it follows the tail until scrolled up, and G
  // follows again.
  const lh = 20;
  switch (k) {
    case 'j': case 'down': scrollLog(lh); return true;
    case 'k': case 'up': scrollLog(-lh); return true;
    case 'ctrl+d': case 'pgdown': scrollLog(10 * lh); return true;
    case 'ctrl+u': case 'pgup': scrollLog(-10 * lh); return true;
    case 'g': case 'home': scrollLog(-1e9); return true;
    case 'G': case 'end': S.logFollow = true; scrollLog(1e9); return true;
    case 'y':
      if (S.run && S.run.command) copy(S.run.command, 'copied the command: paste it into a terminal');
      else say(S.run && S.run.api ? 'a run in GCP has no command to copy' : 'no run yet: r runs the selected action');
      return true;
  }
  return false;
}

export function scrollLog(px) {
  const el = document.querySelector('.log-scroll');
  if (!el) return;
  el.scrollTop += px;
  S.logFollow = el.scrollTop + el.clientHeight >= el.scrollHeight - 2;
}

export async function clearHistory() {
  try {
    const r = await post('/api/history/clear');
    say(r.message);
    S.historyOpen = null; S.historyJobs = null; S.historyCursor = 0;
  } catch (e) { say(e.message); }
}
