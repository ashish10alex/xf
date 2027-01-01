// The file tree (ADR 0006): the project's files in a column on the far
// left, as VS Code's explorer is. cmd+b (ctrl+b off a Mac) shows and hides
// it, ctrl+0 gives it the keys, and its keys are nvim-tree's. Opening a
// file shows it in the source pane: an action's file selects its action,
// any other file is shown with nothing selected (see showPlainFile).
//
// The server lists the files (GET /api/files) and says when they change
// (the "files" event); the page lists them again then, after a compile
// and on focus, while the tree shows.
//
// The column shows the tree, Source Control (ADR 0007, scm.js) or Search
// (ADR 0016, search.js), one at a time: ctrl+g shows Source Control, cmd+b
// the tree, each hiding the column when its view already shows, and cmd+
// shift+f Search, which cmd+b hides. Its fourth view lists the projects
// open in xf web (ADR 0008), to switch to another. The rail's icons (ADR
// 0035) switch between the four; the header names the one showing.

import { S, get, post, redraw, hooks, setFocus, selectAction, showPlainFile, plainFolder, onMac, copy, absPath, say, openNewWorktree, askCloseListed } from './state.js';
import { SRC } from './source.js';
import { part } from './workspace.js';
import { askRemoveWorktreeHere, openFoundRow, projectTabRows, switchProject } from './picker.js';
import { showMenu } from './ctx-menu.js';
import { unsavedIn, staleIn, deletedIn } from './vim-mode.js';

export const T = {
  shown: false,
  view: 'files',   // what the column shows: 'files', 'scm', 'search' or 'projects'
  width: 0,        // px; 0 is the default
  open: {},        // the open folders, by path
  files: [],       // fileRow from the server: {path, git, ignored, action, actions, errors}
  dirs: [],        // the folders without files
  lazyDirs: [],    // ignored folders whose children load on expand
  dirEntries: {},  // path -> {files, dirs} for expanded lazy folders
  loadingDirs: {}, // path -> true while /api/files/dir is in flight
  git: false,
  truncated: false,
  loaded: false,
  refreshing: false,
  error: '',
  cursor: '',      // the row the keys act on, by path
  // centre is a reveal the list hasn't scrolled to yet: {path, always};
  // always centres the row, else only a row out of view is centred.
  centre: null,
  projCursor: '',  // the projects tab's row the keys act on, by key
  filter: '',      // what / narrowed the tree to
  filtering: false, // typing the filter
  // prompt is what a/A/r/m/d asks: {kind: 'new' | 'rename' | 'delete',
  // path, value, dir, move, check, busy}; check is the rename's renameCheck
  // once the server says the rename renames actions.
  prompt: null,
  // drag is an in-progress drag-and-drop move: {from, over}, where over
  // is the destination folder path ('' for the project's root, null when
  // not over a valid drop target). A drag of files from outside the page
  // (Finder, the desktop) is {from: '', files: true, over}: they are
  // copied in.
  drag: null,
};

export const treeKey = onMac ? '⌘b' : 'ctrl+b';

// ---- what the browser keeps, per project ----

const root = () => (S.boot && S.boot.root) || '';
const storeKey = () => 'xf-web:tree:' + root();
let loadedFor = null;

// restore reads the project's tree settings, once per project.
function restore() {
  if (loadedFor === root()) return;
  loadedFor = root();
  inFlight = false;
  queued = false;
  cancelDragExpand();
  Object.assign(T, { projCursor: '', shown: false, view: 'files', width: 0, open: {}, files: [], dirs: [], lazyDirs: [], dirEntries: {}, loadingDirs: {}, loaded: false, refreshing: false, error: '', cursor: '', centre: null, filter: '', filtering: false, prompt: null, drag: null });
  hierCache = null;
  rowsCache = null;
  try {
    const v = JSON.parse(localStorage.getItem(storeKey()) || '{}');
    // A plain folder's files are all there is to start from: shown at first.
    T.shown = (v.shown ?? plainFolder()) && !phone(); // on a phone it would cover the page
    T.width = v.width || 0;
    if (v.view === 'scm' || v.view === 'search' || v.view === 'projects') T.view = v.view;
    for (const d of v.open || []) T.open[d] = true;
  } catch { /* no storage */ }
  if (T.shown) refresh();
}

function keep() {
  try {
    localStorage.setItem(storeKey(), JSON.stringify({ shown: T.shown, view: T.view, width: T.width, open: Object.keys(T.open) }));
  } catch { /* no storage */ }
}

export function setTreeWidth(px) { T.width = px; keep(); }

// showColumnFor makes the column show its projects tab when the project
// at r loads next, as a switch from that tab wants: the list is there to
// switch back by.
export function showColumnFor(r) {
  try {
    const k = 'xf-web:tree:' + r;
    const v = JSON.parse(localStorage.getItem(k) || '{}');
    v.shown = true;
    v.view = 'projects';
    localStorage.setItem(k, JSON.stringify(v));
  } catch { /* no storage */ }
}

// ---- the projects tab ----

// projectRows are the projects open in xf web (ADR 0008) by name, so a
// row stays where it was after a switch, each with its worktrees that
// aren't open under it (ADR 0032).
export const projectRows = () => projectTabRows();

// openProjectRow opens the project of a row: an open one as the switcher
// does, a worktree not open yet by its folder.
export function openProjectRow(o, flip) {
  if (o.found) openFoundRow(o, flip);
  else switchProject(o.key, flip);
}

// openProjectMenu is a row's right-click menu (ADR 0032): open it here or
// in a new tab; New Worktree… lists its repository's branches to open in
// a worktree, or a new branch to make in one; Close Project asks before
// closing an open one for every tab on it; Remove Worktree asks before
// removing a worktree, xf's or another's; and its path.
export function openProjectMenu(e, o) {
  e.preventDefault();
  e.stopPropagation();
  T.projCursor = o.key;
  const here = o.key === S.key;
  const newTab = S.openIn === 'new-tab';
  // A worktree not open yet asks through its main checkout's project.
  const via = o.found ? S.open.find((x) => x.root === o.main) : o;
  const repo = o.child && o.main ? (S.open.find((x) => x.root === o.main) || o) : o;
  const items = [
    { label: 'Open', key: newTab ? 'shift+click' : 'click', off: here ? 'shown in this tab' : '', run: () => openProjectRow(o, newTab) },
    { label: 'Open in a New Tab', key: newTab ? 'click' : 'shift+click', off: here ? 'shown in this tab' : '', run: () => openProjectRow(o, !newTab) },
    '-',
    { label: 'New Worktree…', key: 'shift+enter in B', off: !S.caps.branches ? 'not available' : !via ? 'open its project first' : '',
      run: () => openNewWorktree(via.key, repo.name) },
  ];
  items.push('-', { label: 'Close Project', key: here ? 'ctrl+q' : '', off: o.found ? 'not open' : '', run: () => askCloseListed(o) });
  if (o.worktree) {
    items.push({ label: 'Remove Worktree',
      run: () => askRemoveWorktreeHere({ ...o, key: o.found ? '' : o.key, path: o.path || o.root }) });
  }
  items.push('-', { label: 'Copy Path', run: () => copy(o.root, 'copied ' + o.root) });
  showMenu(items, { x: e.clientX, y: e.clientY }, { scrollEl: e.currentTarget.closest('.pane-body') });
  redraw();
}

// projectsKey is the projects tab's keys: move, and enter opens the
// project under the cursor as the switcher does.
function projectsKey(k) {
  const rs = projectRows();
  let i = rs.findIndex((o) => o.key === T.projCursor);
  if (i < 0) i = Math.max(0, rs.findIndex((o) => o.key === S.key));
  const go = (n) => { if (rs.length) T.projCursor = rs[Math.min(Math.max(n, 0), rs.length - 1)].key; };
  switch (k) {
    case 'j': case 'down': go(i + 1); return true;
    case 'k': case 'up': go(i - 1); return true;
    case 'g': case 'home': go(0); return true;
    case 'G': case 'end': go(rs.length - 1); return true;
    case 'enter': case 'o': case 'l': if (rs[i]) openProjectRow(rs[i], false); return true;
  }
  return false;
}

// ---- listing ----

let seq = 0, timer = 0, inFlight = false, queued = false;

// refresh lists the files again, soon: events come in bursts. The first load
// starts immediately so opening a project doesn't wait for the debounce; any
// refreshes arriving while it is in flight coalesce into one follow-up rather
// than aborting and starving the first response.
export function refresh() {
  if (!T.shown || S.mode !== 'project') return;
  if (!T.loaded && inFlight) { queued = true; return; }
  clearTimeout(timer);
  if (!T.loaded && !T.error) { load(); return; }
  timer = setTimeout(load, 80);
}

// refreshNow lists the files immediately (R and the header's refresh button).
export function refreshNow() {
  if (S.mode !== 'project') return;
  clearTimeout(timer);
  return load(true);
}

const showHidden = () => !(S.boot && S.boot.showHiddenFiles === false);

async function load(explicit) {
  const n = ++seq;
  inFlight = true;
  queued = false;
  if (explicit) {
    T.refreshing = true;
    redraw();
  }
  try {
    const v = await get(showHidden() ? '/api/files?ignored=1' : '/api/files?hidden=0');
    if (n !== seq) return;
    T.files = v.files || [];
    T.dirs = v.dirs || [];
    T.lazyDirs = v.lazyDirs || [];
    T.git = !!v.git;
    T.truncated = !!v.truncated;
    T.error = '';
    T.loaded = true;
    pruneDirEntries();
    if (!T.cursor || !rowPaths().has(T.cursor)) T.cursor = SRC.file || '';
    redraw();
    await loadOpenLazyDirs(n);
    if (n !== seq) return;
    if (!T.cursor || !rowPaths().has(T.cursor)) T.cursor = SRC.file || '';
  } catch (e) {
    if (n !== seq) return;
    T.error = e.message;
  } finally {
    if (n === seq) {
      inFlight = false;
      T.refreshing = false;
      if (queued) { queued = false; refresh(); }
    }
  }
  redraw();
}

const underLazy = (p) => T.lazyDirs.some((d) => p === d || p.startsWith(d + '/'));

function isLazyPath(path) {
  if (T.lazyDirs.includes(path)) return true;
  for (const e of Object.values(T.dirEntries)) {
    if ((e.dirs || []).includes(path)) return true;
  }
  return false;
}

// pruneDirEntries drops cached lazy folders that are no longer under any
// lazyDir or are no longer open (so closed node_modules doesn't stay stale).
function pruneDirEntries() {
  for (const d of Object.keys(T.dirEntries)) {
    if (!underLazy(d) || !T.open[d]) delete T.dirEntries[d];
  }
}

// loadDir fetches the immediate children of one lazy folder, and continues
// into any child folders already marked open.
export async function loadDir(path, forSeq = null) {
  if (!path) return;
  const interactive = forSeq == null;
  if (interactive) {
    T.loadingDirs[path] = true;
    redraw();
  }
  try {
    const v = await get('/api/files/dir?path=' + encodeURIComponent(path));
    if (!interactive && forSeq !== seq) return;
    const dirs = v.dirs || [];
    T.dirEntries[path] = { files: v.files || [], dirs };
    delete T.loadingDirs[path];
    const dirSet = new Set(dirs);
    const prefix = path + '/';
    for (const k of Object.keys(T.dirEntries)) {
      if (!k.startsWith(prefix)) continue;
      const rest = k.slice(prefix.length);
      const child = prefix + (rest.includes('/') ? rest.slice(0, rest.indexOf('/')) : rest);
      if (!dirSet.has(child)) delete T.dirEntries[k];
    }
    redraw();
    const openSubs = dirs.filter((sub) => T.open[sub]);
    if (openSubs.length) {
      await Promise.all(openSubs.map((sub) => loadDir(sub, forSeq)));
    }
  } catch (e) {
    delete T.loadingDirs[path];
    if (interactive) say(e.message);
    redraw();
  }
}

async function loadOpenLazyDirs(forSeq) {
  const openTop = T.lazyDirs.filter((d) => T.open[d]);
  if (!openTop.length) return;
  await Promise.all(openTop.map((d) => loadDir(d, forSeq)));
}

// ---- the rows ----

const EMPTY = [];
const byName = new Intl.Collator(undefined, { sensitivity: 'base', numeric: true }).compare;
const gitRank = { C: 4, M: 3, A: 2, U: 1 };
let hierCache = null, hierVer = 0, rowsCache = null;

function snapFiles(fs) {
  const out = new Array(fs.length * 7);
  for (let i = 0, j = 0; i < fs.length; i++, j += 7) {
    const f = fs[i];
    out[j] = f; out[j + 1] = f.path; out[j + 2] = f.git; out[j + 3] = f.ignored;
    out[j + 4] = f.errors; out[j + 5] = f.action; out[j + 6] = f.actions;
  }
  return out;
}
function sameFiles(fs, s) {
  if (fs.length * 7 !== s.length) return false;
  for (let i = 0, j = 0; i < fs.length; i++, j += 7) {
    const f = fs[i];
    if (f !== s[j] || f.path !== s[j + 1] || f.git !== s[j + 2] || f.ignored !== s[j + 3]
      || f.errors !== s[j + 4] || f.action !== s[j + 5] || f.actions !== s[j + 6]) return false;
  }
  return true;
}
function sameArr(a, s) {
  if (a.length !== s.length) return false;
  for (let i = 0; i < a.length; i++) if (a[i] !== s[i]) return false;
  return true;
}
function snapEntries(es) {
  const out = [];
  for (const k in es) {
    const e = es[k];
    out.push([k, e, snapFiles((e && e.files) || EMPTY), ((e && e.dirs) || EMPTY).slice()]);
  }
  return out;
}
function sameEntries(es, snap) {
  let n = 0;
  for (const k in es) {
    if (n >= snap.length) return false;
    const s = snap[n++], e = es[k];
    if (k !== s[0] || e !== s[1] || !sameFiles((e && e.files) || EMPTY, s[2]) || !sameArr((e && e.dirs) || EMPTY, s[3])) return false;
  }
  return n === snap.length;
}
function snapMap(o) { const out = []; for (const k in o) if (o[k]) out.push(k); return out; }
function sameMap(o, s) {
  let n = 0;
  for (const k in o) if (o[k]) { if (n >= s.length || s[n] !== k) return false; n++; }
  return n === s.length;
}

// buildHierarchy builds the folder tree, sorts children once, and rolls up
// git status, error counts, and ignored flags in one O(n) pass.
function buildHierarchy() {
  const files = T.files || EMPTY, dirs = T.dirs || EMPTY, lazyDirs = T.lazyDirs || EMPTY, dirEntries = T.dirEntries || {};
  const top = { path: '', name: '', dirs: new Map(), files: [], ignored: false, lazy: false };
  const dirByPath = new Map([['', top]]), fileMap = new Map();
  const dirOf = (p) => {
    if (!p) return top;
    let n = dirByPath.get(p);
    if (n) return n;
    const i = p.lastIndexOf('/'), part = i < 0 ? p : p.slice(i + 1);
    n = { path: p, name: part, dirs: new Map(), files: [], ignored: false, lazy: false };
    dirOf(i < 0 ? '' : p.slice(0, i)).dirs.set(part, n);
    dirByPath.set(p, n);
    return n;
  };
  for (const d of dirs) dirOf(d);
  for (const d of lazyDirs) { const n = dirOf(d); n.ignored = true; n.lazy = !dirEntries[d]; }
  for (const f of files) {
    const i = f.path.lastIndexOf('/');
    dirOf(i < 0 ? '' : f.path.slice(0, i)).files.push(f);
    if (!fileMap.has(f.path)) fileMap.set(f.path, f);
  }
  for (const d in dirEntries) {
    const e = dirEntries[d], parent = dirOf(d);
    parent.ignored = true; parent.lazy = false;
    for (const sub of (e && e.dirs) || EMPTY) { const sn = dirOf(sub); sn.ignored = true; sn.lazy = !dirEntries[sub]; }
    for (const f of (e && e.files) || EMPTY) { parent.files.push(f); if (!fileMap.has(f.path)) fileMap.set(f.path, f); }
  }
  const finalize = (n) => {
    const sd = [...n.dirs.values()].sort((a, b) => byName(a.path, b.path));
    const sf = n.files.sort((a, b) => byName(a.path, b.path));
    const names = new Array(sf.length);
    n.sd = sd; n.sf = sf; n.fn = names;
    let git = '', gitR = 0, errors = 0, allIgn = true, has = false;
    for (let i = 0; i < sf.length; i++) {
      const f = sf[i], r = gitRank[f.git] || 0;
      names[i] = f.path.slice(f.path.lastIndexOf('/') + 1);
      has = true;
      if (r > gitR) { gitR = r; git = f.git; }
      errors += f.errors || 0;
      if (!f.ignored) allIgn = false;
    }
    for (const d of sd) {
      has = true; finalize(d);
      const r = gitRank[d.git] || 0;
      if (r > gitR) { gitR = r; git = d.git; }
      errors += d.errors;
      if (!d.ignored) allIgn = false;
    }
    n.git = git; n.errors = errors; n.ignored = !!n.ignored || (has && allIgn);
  };
  finalize(top);
  return { ver: ++hierVer, top, dirByPath, fileMap, fs: snapFiles(files), ds: dirs.slice(), ls: lazyDirs.slice(), es: snapEntries(dirEntries) };
}

function hierarchy() {
  const f = T.files || EMPTY, d = T.dirs || EMPTY, l = T.lazyDirs || EMPTY, e = T.dirEntries || {};
  if (hierCache && sameFiles(f, hierCache.fs) && sameArr(d, hierCache.ds) && sameArr(l, hierCache.ls) && sameEntries(e, hierCache.es)) return hierCache;
  return (hierCache = buildHierarchy());
}

function visibleRows() {
  const h = hierarchy(), filter = T.filter || '';
  const dirtyPath = SRC.dirty && SRC.file && h.fileMap.has(SRC.file) ? SRC.file : '';
  const openMap = T.open || {}, loadMap = T.loadingDirs || {};
  if (rowsCache && rowsCache.v === h.ver && rowsCache.f === filter && rowsCache.d === dirtyPath
    && sameMap(openMap, rowsCache.o) && sameMap(loadMap, rowsCache.l)) return rowsCache;
  const words = filter.toLowerCase().split(/\s+/).filter(Boolean), flt = words.length > 0;
  const matches = (p) => { const l = p.toLowerCase(); return words.every((w) => l.includes(w)); };
  const childHit = flt ? new Set() : null;
  if (flt) {
    const mark = (n) => {
      let hit = false;
      for (const d of n.sd) { const sub = mark(d); if (sub) childHit.add(d); if (sub || (d.lazy && matches(d.path))) hit = true; }
      if (!hit) for (const f of n.sf) if (matches(f.path)) return true;
      return hit;
    };
    mark(h.top);
  }
  const out = [], index = new Map();
  const walk = (n, depth) => {
    for (const d of n.sd) {
      const cm = flt ? childHit.has(d) : true;
      if (flt && !cm && !(d.lazy && matches(d.path))) continue;
      const open = flt ? cm : !!openMap[d.path];
      if (!index.has(d.path)) index.set(d.path, out.length);
      out.push({
        path: d.path, name: d.name, dir: true, depth, open,
        git: d.git, errors: d.errors, dirty: !!dirtyPath && dirtyPath.startsWith(d.path + '/'),
        ignored: d.ignored, lazy: !!d.lazy, loading: !!loadMap[d.path],
      });
      if (open) walk(d, depth + 1);
    }
    for (let i = 0; i < n.sf.length; i++) {
      const f = n.sf[i];
      if (flt && !matches(f.path)) continue;
      if (!index.has(f.path)) index.set(f.path, out.length);
      out.push({
        path: f.path, name: n.fn[i], dir: false, depth,
        git: f.git || '', ignored: !!f.ignored, errors: f.errors || 0,
        dirty: f.path === dirtyPath, action: f.action || '', actions: f.actions || 0,
      });
    }
  };
  walk(h.top, 0);
  return (rowsCache = { v: h.ver, f: filter, d: dirtyPath, o: snapMap(openMap), l: snapMap(loadMap), list: out, index });
}

// rows are the tree's rows as drawn: {path, name, dir, depth, open, git,
// ignored, errors, dirty, action}. A filter shows the files whose path has
// each of its words, in their folders, open (and lazy folders whose own
// path matches, kept closed until expanded).
export function rows() { return visibleRows().list; }
export function rowIndex(path) { const i = visibleRows().index.get(path); return i == null ? -1 : i; }

// ---- file-type icons ----

// Generic file-type icons (drawn in CSS via ::before mask-image, zero extra
// DOM nodes). Lookup tables use null-prototype maps so filenames like
// "constructor" or "toString" never collide with Object.prototype.
const ICON_BY_NAME = Object.create(null);
const ICON_BY_EXT = Object.create(null);
function mapIcons(dst, groups) {
  for (const [icon, list] of groups) {
    for (const k of list.split(' ')) dst[k] = icon;
  }
}
mapIcons(ICON_BY_NAME, [
  ['git', '.gitignore .gitattributes .gitmodules .gitkeep .gitmessage'],
  ['lock', 'package-lock.json pnpm-lock.yaml yarn.lock bun.lock bun.lockb npm-shrinkwrap.json composer.lock gemfile.lock poetry.lock pipfile.lock uv.lock cargo.lock flake.lock go.sum podfile.lock mix.lock pubspec.lock'],
  ['config', 'dockerfile containerfile makefile gnumakefile justfile procfile vagrantfile jenkinsfile brewfile gemfile rakefile pipfile cmakelists.txt go.mod go.work .env .editorconfig .dockerignore .npmignore .npmrc .nvmrc .node-version .python-version .ruby-version .tool-versions .sqlfluff .sqlfluffignore .eslintrc .prettierrc .babelrc .prettierignore .eslintignore .browserslistrc requirements.txt constraints.txt'],
  ['sh', '.bashrc .bash_profile .zshrc .zprofile .profile'],
  ['md', 'readme'],
  ['txt', 'license licence copying notice authors contributors codeowners changelog todo'],
]);
mapIcons(ICON_BY_EXT, [
  ['sql', 'sql sqlx ddl dml bq psql pgsql plsql sqlite db'],
  ['js', 'js mjs cjs jsx'],
  ['ts', 'ts mts cts tsx'],
  ['py', 'py pyi pyw ipynb pyx'],
  ['code', 'go rs rb java kt kts c h cpp cc cxx hpp hh cs fs php swift m mm lua r scala sc clj cljs ex exs erl hs ml zig nim dart groovy pl pm jl v sol proto graphql gql wasm wat vim'],
  ['json', 'json jsonc json5 jsonl ndjson geojson webmanifest har map'],
  ['yaml', 'yml yaml'],
  ['config', 'toml ini cfg conf config properties props env plist dockerfile nix'],
  ['hcl', 'tf tfvars hcl nomad'],
  ['md', 'md mdx markdown rst adoc org tex'],
  ['txt', 'txt text log out diff patch rtf'],
  ['csv', 'csv tsv psv parquet avro orc xls xlsx ods feather arrow'],
  ['sh', 'sh bash zsh fish ksh csh ps1 psm1 psd1 bat cmd awk sed'],
  ['web', 'html htm xhtml xml xsl xslt vue svelte astro jinja jinja2 j2 ejs hbs pug twig tmpl gotmpl'],
  ['css', 'css scss sass less styl pcss'],
  ['img', 'png jpg jpeg gif webp svg ico bmp avif tif tiff heic psd ai eps'],
  ['lock', 'lock lockb pem key crt cer pub p12'],
  ['archive', 'zip tar gz tgz bz2 xz 7z rar zst lz4 jar war whl deb rpm dmg pkg'],
]);

// fileIcon returns the CSS icon key (.fi-<key>) for a tree row in O(1).
export function fileIcon(name, dir, open) {
  if (dir) return open ? 'dir-open' : 'dir';
  if (!name) return 'file';
  const lower = name.toLowerCase();
  const exact = ICON_BY_NAME[lower];
  if (exact) return exact;
  if (lower.startsWith('.env.') || lower.startsWith('dockerfile.')) return 'config';
  const dot = lower.lastIndexOf('.');
  if (dot > 0) {
    const ext = ICON_BY_EXT[lower.slice(dot + 1)];
    if (ext) return ext;
  }
  return 'file';
}

function rowPaths() { return visibleRows().index; }
function findFile(path) { return hierarchy().fileMap.get(path) || null; }
function filesIn(path) {
  const pfx = path + '/';
  let n = 0;
  for (const p of hierarchy().fileMap.keys()) if (p.startsWith(pfx)) n++;
  return n;
}
const isFolder = (path) => !!path && hierarchy().dirByPath.has(path);

// ---- showing ----

// toSource gives the source pane's editor the keys in vim's normal mode, as
// every way out of the column into pane 1 does.
function toSource() {
  setFocus('source');
  if (hooks.sourceReturn) hooks.sourceReturn();
}

// toggleTree is cmd+b: it shows the column on the tree, or hides it when
// the tree shows.
export function toggleTree() { toggleView('files'); }

// revealActive is cmd+shift+e (ctrl+shift+e off a Mac), VS Code's Show
// Explorer: it shows the tree with the open file's row in the middle and
// gives it the keys. Pressed while the tree has them, it gives them back
// to the source editor and leaves the tree showing.
export function revealActive() {
  restore();
  if (T.shown && T.view === 'files' && S.focus === 'tree') {
    if (hooks.sourceShownNow && hooks.sourceShownNow()) toSource();
    else setFocus('sql');
    return;
  }
  T.shown = true;
  T.view = 'files';
  keep();
  refresh();
  reveal(SRC.file, true);
  focusTree();
}

// toggleSCM is ctrl+g: the same for Source Control.
export function toggleSCM() { toggleView('scm'); }

// toggleProjects is cmd+shift+w (ctrl+shift+w off a Mac): the same for
// the projects tab.
export function toggleProjects() { toggleView('projects'); }

// toggleColumn is the cmd+b key: it hides the column whichever view it
// shows, Source Control too, and shows it on the tree when hidden.
export function toggleColumn() { toggleView(T.shown ? T.view : 'files'); }

// toggleView shows the column on view, or hides it when view shows: the
// keys above, and the rail's icons (ADR 0035).
export function toggleView(view) {
  restore();
  if (T.shown && T.view === view) {
    T.shown = false;
    keep();
    if (S.focus === 'tree') {
      T.prompt = null;
      T.filtering = false;
      if (hooks.sourceShownNow && hooks.sourceShownNow()) toSource();
      else setFocus('sql');
    }
    return;
  }
  T.shown = true;
  T.view = view;
  if (view === 'scm' && hooks.scmOpenChanges) hooks.scmOpenChanges();
  keep();
  refresh();
  // The open file's row shows in the middle of the list, as VS Code's
  // explorer reveals it.
  if (view === 'files') reveal(SRC.file, true);
  focusTree();
  // ctrl+g goes on into the commit box, ready to type.
  if (view === 'scm' && hooks.scmTypeOnShow) hooks.scmTypeOnShow();
}

// showView shows the column on view, as a click on its tab does.
export function showView(view) {
  restore();
  if (T.view === view && T.shown) return;
  T.shown = true;
  T.view = view;
  if (view === 'scm' && hooks.scmOpenChanges) hooks.scmOpenChanges();
  keep();
  refresh();
  focusTree();
}

// focusTree gives the column the keys, showing it if hidden.
export function focusTree() {
  restore();
  if (!T.shown) { toggleView(T.view); return; }
  S.zoomed = false;
  if (T.view === 'scm' && hooks.scmFocus) { hooks.scmFocus(); return; }
  if (T.view === 'search' && hooks.searchFocus) { hooks.searchFocus(); return; }
  if (!T.cursor) T.cursor = SRC.file || (rows()[0] || {}).path || '';
  setFocus('tree');
}

// closeOnPhone hides the tree that covers the page on a phone, once a file
// is picked.
function phone() { return !!(window.matchMedia && window.matchMedia('(max-width: 760px)').matches); }

// reveal opens the folders file is in and puts the cursor on it, which
// the list scrolls to the middle when out of view, or always when centre
// (cmd+b showing the tree).
export function reveal(file, centre) {
  restore();
  if (!file) return;
  T.cursor = file;
  if (!T.shown) return;
  T.centre = { path: file, always: !!centre };
  const parts = file.split('/');
  let changed = false;
  let needLazy = false;
  for (let i = 1; i < parts.length; i++) {
    const d = parts.slice(0, i).join('/');
    if (!T.open[d]) { T.open[d] = true; changed = true; }
    if (T.loaded && underLazy(d) && !T.dirEntries[d]) needLazy = true;
  }
  if (changed) keep();
  if (needLazy) loadOpenLazyDirs(seq);
}

// ---- opening ----

// openFile shows file in the source pane: its first action selected, or
// with none, the file alone. opts.action names that action when the tree
// hasn't listed the file (the palette's pick). Unsaved changes in another
// file refuse it, unless autosave saves them first.
export async function openFile(file, opts = {}) {
  if (!file) return;
  if (SRC.dirty && SRC.file !== file) {
    const saved = hooks.sourceFlush ? await hooks.sourceFlush() : false;
    if (!saved) {
      say(SRC.deleted ? deletedIn(SRC.file) : SRC.stale ? staleIn(SRC.file) : unsavedIn(SRC.file));
      return;
    }
  }
  if (!SRC.shown && hooks.toggleSource) hooks.toggleSource();
  const f = findFile(file);
  const action = (f && f.action) || opts.action || (S.view && S.view.file === file && S.sel);
  // The file goes with the action, which a compile since the files were
  // listed may have renamed (the tree re-lists them only while it shows).
  if (opts.line != null && hooks.goToLine) {
    hooks.goToLine(file, action || '', opts.line, 0, { preview: opts.edit === false });
  } else if (S.view && S.view.file === file) { /* already shown, its action kept */ }
  else if (action) selectAction(action, { file });
  else showPlainFile(file);
  reveal(file);
  if (phone()) { T.shown = false; keep(); }
  if (opts.edit !== false && opts.line == null) toSource();
  redraw();
}

// ---- keys ----

function move(n) {
  const { list: rs, index } = visibleRows();
  if (!rs.length) return;
  let i = index.has(T.cursor) ? index.get(T.cursor) : -1;
  if (n === -Infinity) i = 0;
  else if (n === Infinity) i = rs.length - 1;
  else i = Math.min(Math.max((i < 0 ? 0 : i) + n, 0), rs.length - 1);
  T.cursor = rs[i].path;
}

function current() {
  const { list, index } = visibleRows();
  const i = index.get(T.cursor);
  return i == null ? undefined : list[i];
}

function setOpen(path, open) {
  if (open) {
    T.open[path] = true;
    if (isLazyPath(path) && !T.dirEntries[path] && !T.loadingDirs[path]) loadDir(path);
  } else {
    delete T.open[path];
  }
  keep();
}

// enter is l or enter on a row: a folder opens (or, open, its first
// row is next), a file opens in the source pane.
function enter(r, l) {
  if (!r) return;
  if (r.dir) {
    if (r.open && l) move(1);
    else setOpen(r.path, !r.open || l);
    return;
  }
  openFile(r.path);
}

// up is h: an open folder closes, else the cursor goes to the folder the
// row is in.
function up(r) {
  if (!r) return;
  if (r.dir && r.open && !T.filter) { setOpen(r.path, false); return; }
  const i = r.path.lastIndexOf('/');
  if (i > 0) T.cursor = r.path.slice(0, i);
}

// folderAt is the folder a new file goes in: the row's, or the folder
// the row is in.
function folderAt(r) {
  if (!r) return '';
  if (r.dir) return r.path;
  const i = r.path.lastIndexOf('/');
  return i < 0 ? '' : r.path.slice(0, i);
}

// holdsDirty says whether path, or a file under it, has unsaved changes.
const holdsDirty = (path) => SRC.dirty && (SRC.file === path || SRC.file.startsWith(path + '/'));

// askNew is a (file) and A (folder): a file or folder in the row's folder,
// or in dir when given (the menu's New File… / New Folder… on the list's
// empty space gives the root, '').
export function askNew(dir, isDir = false) {
  const d = dir == null ? folderAt(current()) : dir;
  T.prompt = { kind: 'new', path: d, value: d ? d + '/' : '', dir: !!isDir };
}

// askRename is r, and with move m: the same box with the row's path,
// r's with the name selected, m's with the folder, to type another.
export function askRename(move) {
  const r = current();
  if (!r) return;
  if (holdsDirty(r.path)) { say(unsavedIn(SRC.file)); return; }
  T.prompt = { kind: 'rename', path: r.path, value: r.path, dir: r.dir, move: !!move };
}

export function askDelete() {
  const r = current();
  if (!r) return;
  if (holdsDirty(r.path)) { say(unsavedIn(SRC.file)); return; }
  T.prompt = { kind: 'delete', path: r.path, dir: r.dir, count: r.dir ? filesIn(r.path) : 0 };
}

// copyPath is y (abs) and Y: the row's path as the system writes it, or
// as the project does.
export function copyPath(r, abs) {
  if (!r) return;
  const p = abs ? absPath(r.path) : r.path;
  copy(p, 'copied ' + p);
}

export function cancelPrompt() { T.prompt = null; redraw(); }

// submitPrompt does what the prompt asked, with the name typed.
export async function submitPrompt() {
  const p = T.prompt;
  if (!p || p.busy) return;
  const value = (p.value || '').trim().replace(/^\/+/, '');
  try {
    if (p.kind === 'new') {
      const path = value.replace(/\/+$/, '');
      if (!path || path === p.path) { T.prompt = null; redraw(); return; }
      const dir = !!p.dir || value.endsWith('/');
      p.busy = true;
      p.error = '';
      redraw();
      try {
        await post('/api/files/new', { path, dir });
      } catch (e) {
        if (e.kind !== 'exists') throw e;
        // Already there: show it in the tree, not an error the box hides.
        T.prompt = null;
        reveal(path, true);
        say(e.message);
        await load();
        return;
      }
      T.prompt = null;
      reveal(path);
      if (dir) setOpen(path, true);
      await load();
      if (!dir) openFile(path);
      else say('made ' + path + '/');
      return;
    }
    if (p.kind === 'rename') {
      const to = value.replace(/\/+$/, '');
      if (!to || to === p.path) { T.prompt = null; redraw(); return; }
      if (!p.check || p.check.to !== to) {
        p.busy = true;
        redraw();
        const c = await post('/api/files/rename', { from: p.path, to, check: true });
        p.busy = false;
        if (c.exists && holdsDirty(to)) { say(unsavedIn(SRC.file)); return; }
        if (c.renames.length || c.exists) { p.check = { ...c, to }; redraw(); return; } // asks y/n
      }
      await rename(p.path, to);
      return;
    }
    if (p.kind === 'delete') {
      p.busy = true;
      redraw();
      const r = await post('/api/files/delete', { path: p.path });
      T.prompt = null;
      if (SRC.file === p.path || SRC.file.startsWith(p.path + '/')) showPlainFile('');
      say(r.message);
      await load();
    }
  } catch (e) {
    // The box stays open, so the error shows in it, by what was typed.
    if (T.prompt === p) { p.busy = false; p.error = e.message; redraw(); }
    say(e.message);
  }
}

// rename moves from to to; replace moves what is at to to the trash first.
async function rename(from, to, replace) {
  if (T.prompt) { T.prompt = { ...T.prompt, busy: true }; redraw(); }
  const r = await post('/api/files/rename', replace ? { from, to, replace } : { from, to });
  T.prompt = null;
  const open = SRC.file;
  if (open === from || open.startsWith(from + '/')) {
    // The file shown keeps showing, by its new name; its action, renamed
    // or not, is selected again once the compile lists it.
    const now = to + open.slice(from.length);
    showPlainFile(now);
    reveal(now);
  } else {
    // A file shown that was replaced shows what replaced it, or nothing
    // when it was in a folder replaced.
    if (replace && open === to) showPlainFile(to);
    else if (replace && open.startsWith(to + '/')) showPlainFile('');
    reveal(to);
  }
  let openChanged = false;
  for (const k of Object.keys(T.open)) {
    if (k === from || k.startsWith(from + '/')) {
      delete T.open[k];
      T.open[to + k.slice(from.length)] = true;
      openChanged = true;
    }
  }
  if (openChanged) keep();
  say(r.message);
  await load();
}

// ---- drag and drop ----

let dragExpandTimer = 0, dragExpandPath = '';

function cancelDragExpand() {
  clearTimeout(dragExpandTimer);
  dragExpandTimer = 0;
  dragExpandPath = '';
}

const parentDir = (path) => {
  const i = path.lastIndexOf('/');
  return i < 0 ? '' : path.slice(0, i);
};

const baseName = (path) => path.slice(path.lastIndexOf('/') + 1);

// dropDir is the folder dropping onto row r moves into: r itself for a
// folder, its parent folder for a file ('' for a top-level file or empty
// space).
export function dropDir(r) {
  return folderAt(r);
}

// targetPath is where moving from into folder dir lands.
export function targetPath(from, dir) {
  const name = baseName(from);
  return dir ? dir + '/' + name : name;
}

// canDrop says whether from can be moved into folder dir ('' for root):
// not into its current folder, not onto itself or a descendant, and not
// while it holds unsaved changes.
export function canDrop(from, dir) {
  if (!from || dir == null) return false;
  if (holdsDirty(from)) return false;
  if (dir === parentDir(from)) return false;
  if (dir === from || dir.startsWith(from + '/')) return false;
  return true;
}

// startDrag starts dragging path; returns false when refused (an open
// prompt or unsaved changes in path).
export function startDrag(path) {
  if (!path || T.prompt) return false;
  if (holdsDirty(path)) { say(unsavedIn(SRC.file)); return false; }
  cancelDragExpand();
  T.drag = { from: path, over: null };
  // Next frame so the browser captures the drag ghost before .dragging dims the row.
  requestAnimationFrame(() => redraw());
  return true;
}

// dragOver tracks the target folder under the pointer during a drag,
// opening a collapsed folder after hovering over it briefly, as VS Code
// does. Returns true when dropping here is valid.
export function dragOver(dir, r) {
  if (!T.drag) return false;
  if (r && r.dir && !r.open && r.path !== T.drag.from && !r.path.startsWith(T.drag.from + '/')) {
    if (dragExpandPath !== r.path) {
      cancelDragExpand();
      dragExpandPath = r.path;
      dragExpandTimer = setTimeout(() => {
        dragExpandTimer = 0;
        if (T.drag && dragExpandPath === r.path && !T.open[r.path]) {
          setOpen(r.path, true);
          redraw();
        }
      }, 500);
    }
  } else {
    cancelDragExpand();
  }
  const ok = T.drag.files ? dir != null : canDrop(T.drag.from, dir);
  const next = ok ? dir : null;
  if (T.drag.over !== next) {
    T.drag.over = next;
    redraw();
  }
  return ok;
}

export function dragLeave() {
  cancelDragExpand();
  // Files from outside get no dragend here: leaving the tree ends them.
  if (T.drag && T.drag.files) { endDrag(); return; }
  if (T.drag && T.drag.over !== null) {
    T.drag.over = null;
    redraw();
  }
}

export function endDrag() {
  cancelDragExpand();
  if (T.drag) {
    T.drag = null;
    redraw();
  }
}

// dropInto finishes a drag by moving T.drag.from into folder dir.
export async function dropInto(dir) {
  const d = T.drag;
  endDrag();
  if (!d || !canDrop(d.from, dir)) return false;
  const to = targetPath(d.from, dir);
  try {
    await rename(d.from, to);
    return true;
  } catch (e) {
    if (e.kind === 'exists') return askReplace(d.from, to);
    say(e.message);
    return false;
  }
}

// askReplace asks y/n before a move over a file or folder that exists,
// unless that holds unsaved changes. Returns false: nothing moved yet.
async function askReplace(from, to) {
  if (holdsDirty(to)) { say(unsavedIn(SRC.file)); return false; }
  try {
    const c = await post('/api/files/rename', { from, to, check: true });
    T.prompt = { kind: 'rename', path: from, value: to, move: true, dropped: true, check: { ...c, to } };
    setFocus('tree');
    redraw();
  } catch (e) {
    say(e.message);
  }
  return false;
}

// ---- files dropped from outside the page ----

// maxDropFiles bounds one drop, which a folder as big as a home folder
// would otherwise send file by file.
export const maxDropFiles = 2000;

// hasFiles says whether a drag carries files from outside the page.
export const hasFiles = (dt) => !!dt && Array.from(dt.types || []).includes('Files');

// Files dropped anywhere else on the page would open in the tab, leaving
// xf web: only the tree (and the editors, which take them as text) takes
// them.
window.addEventListener('dragover', (e) => {
  if (e.defaultPrevented || !hasFiles(e.dataTransfer)) return;
  e.preventDefault();
  e.dataTransfer.dropEffect = 'none';
});
window.addEventListener('drop', (e) => { if (hasFiles(e.dataTransfer)) e.preventDefault(); });

// outsideOver is dragOver for a drag of files from outside the page,
// which starts one the first time it comes over the tree.
export function outsideOver(dir, r) {
  if (T.prompt) return false;
  if (!T.drag) T.drag = { from: '', files: true, over: null };
  return T.drag.files ? dragOver(dir, r) : false;
}

// dropEntries are what a drop's DataTransfer holds, read while the drop
// event lasts (the browser empties it after): each item's file system
// entry, which lets a folder be walked, or its File when there is none.
export function dropEntries(dt) {
  const out = [];
  for (const it of Array.from(dt.items || [])) {
    if (it.kind !== 'file') continue;
    const entry = it.webkitGetAsEntry && it.webkitGetAsEntry();
    if (entry) out.push({ entry });
    else { const f = it.getAsFile(); if (f) out.push({ file: f, name: f.name }); }
  }
  if (!out.length) for (const f of Array.from(dt.files || [])) out.push({ file: f, name: f.name });
  return out;
}

// readDropped walks the dropped entries into the files to copy, by path
// below the drop ({path, file}), and the folders with nothing in them.
export async function readDropped(items) {
  const files = [], dirs = [];
  const walk = async (entry, at) => {
    const path = at ? at + '/' + entry.name : entry.name;
    if (entry.isFile) {
      files.push({ path, file: await new Promise((ok, fail) => entry.file(ok, fail)) });
      return;
    }
    if (!entry.isDirectory) return;
    const reader = entry.createReader();
    let any = false;
    for (;;) {
      // readEntries gives a folder's entries a batch at a time.
      const batch = await new Promise((ok, fail) => reader.readEntries(ok, fail));
      if (!batch.length) break;
      any = true;
      for (const e of batch) {
        await walk(e, path);
        if (files.length > maxDropFiles) return;
      }
    }
    if (!any) dirs.push(path);
  };
  for (const it of items) {
    if (it.entry) await walk(it.entry, '');
    else files.push({ path: it.name, file: it.file });
    if (files.length > maxDropFiles) break;
  }
  return { files, dirs };
}

// dropFiles copies files dropped from outside the page into folder dir
// ('' for the root), asking first when some are there already.
export async function dropFiles(dir, items) {
  endDrag();
  let got;
  try {
    got = await readDropped(items);
  } catch (e) {
    say("can't read what was dropped: " + (e && e.message ? e.message : e));
    return false;
  }
  if (got.files.length > maxDropFiles) { say('that drop holds over ' + maxDropFiles + ' files: copy it in another way'); return false; }
  const at = (p) => (dir ? dir + '/' + p : p);
  const files = got.files.map((f) => ({ to: at(f.path), file: f.file }));
  const dirs = got.dirs.map(at);
  if (!files.length && !dirs.length) { say('nothing to copy: drop files or folders'); return false; }
  const dirty = files.find((f) => holdsDirty(f.to));
  if (dirty) { say(unsavedIn(SRC.file)); return false; }
  let taken;
  try {
    taken = (await post('/api/files/drop/check', { paths: files.map((f) => f.to) })).exists || [];
  } catch (e) {
    say(e.message);
    return false;
  }
  const d = { dir, files, dirs, tops: [...new Set(items.map((it) => at(it.entry ? it.entry.name : it.name)))] };
  if (taken.length) {
    T.prompt = { kind: 'drop', path: dir, drop: d, taken };
    setFocus('tree');
    redraw();
    return false;
  }
  return copyDropped(d, new Set());
}

// copyDropped copies a drop's files in, replacing those in replace, and
// makes its empty folders.
async function copyDropped(d, replace, skip = new Set()) {
  const todo = d.files.filter((f) => !skip.has(f.to));
  let done = 0, failed = '';
  const one = async (f) => {
    const q = '?path=' + encodeURIComponent(f.to) + (replace.has(f.to) ? '&replace=1' : '');
    try {
      await post('/api/files/drop' + q, f.file);
      done++;
      if (todo.length > 1) say('copying ' + done + ' of ' + todo.length + '…');
    } catch (e) {
      failed = failed || e.message;
    }
  };
  // A few at a time: a big folder's files don't all wait on one request.
  const queue = todo.slice();
  await Promise.all(Array.from({ length: Math.min(4, queue.length) }, async () => {
    while (queue.length && !failed) await one(queue.shift());
  }));
  for (const p of d.dirs) {
    if (failed) break;
    try { await post('/api/files/new', { path: p, dir: true }); } catch (e) { if (e.kind !== 'exists') failed = e.message; }
  }
  if (d.dir) setOpen(d.dir, true);
  const shown = d.tops.find((p) => !skip.has(p)) || d.tops[0];
  if (shown) reveal(shown, true);
  if (SRC.file && replace.has(SRC.file)) showPlainFile(SRC.file);
  await load();
  const into = d.dir ? d.dir + '/' : 'the project root';
  const what = done === 1 && todo.length === 1 ? todo[0].to.slice(d.dir ? d.dir.length + 1 : 0) : done + ' file' + (done === 1 ? '' : 's');
  if (failed) say((done ? 'copied ' + done + ' of ' + todo.length + ' files into ' + into + ', then: ' : '') + failed);
  else if (!todo.length) say('kept what was there: nothing copied');
  else say('copied ' + what + ' into ' + into + (skip.size ? ', kept the ' + skip.size + ' there' : replace.size ? (replace.size === 1 ? ', the one there' : ', the ones there') + ' to the trash' : ''));
  return !failed;
}

// dropKey is a key while a drop asks whether to replace what is there:
// y replaces them, n copies only the rest, esc copies nothing.
function dropKey(k) {
  const p = T.prompt;
  const taken = new Set(p.taken.map((t) => t.path));
  if (k === 'y' || k === 'enter') { T.prompt = null; redraw(); copyDropped(p.drop, taken); return true; }
  if (k === 'n') { T.prompt = null; redraw(); copyDropped(p.drop, new Set(), taken); return true; }
  if (k === 'esc' || k === 'q') { T.prompt = null; say('copied nothing'); redraw(); return true; }
  return true;
}

// promptKey is a key while the rename's confirmation shows.
function confirmKey(k) {
  const p = T.prompt;
  if (k === 'y' || k === 'enter') { rename(p.path, p.check.to, !!p.check.exists).catch((e) => { T.prompt = null; say(e.message); }); return true; }
  if (k === 'n' || k === 'esc' || k === 'q') {
    // A drop's question has no box to go back to.
    if (p.dropped) { T.prompt = null; say('kept ' + p.check.to); } else T.prompt.check = null;
    redraw();
    return true;
  }
  return true;
}

function deleteKey(k) {
  if (k === 'y' || k === 'enter') { submitPrompt(); return true; }
  T.prompt = null;
  say('kept');
  return true;
}

// key is the tree's keys while it has focus; the prompt's input has its
// own.
export function key(k) {
  restore();
  if (T.view === 'scm') return hooks.scmKey ? hooks.scmKey(k) : false;
  if (T.view === 'search') return hooks.searchKey ? hooks.searchKey(k) : false;
  if (T.view === 'projects') return projectsKey(k);
  const p = T.prompt;
  if (p && p.kind === 'delete') return deleteKey(k);
  if (p && p.kind === 'drop') return dropKey(k);
  if (p && p.check) return confirmKey(k);
  if (p || T.filtering) return false;
  switch (k) {
    case 'j': case 'down': move(1); return true;
    case 'k': case 'up': move(-1); return true;
    case 'g': case 'home': move(-Infinity); return true;
    case 'G': case 'end': move(Infinity); return true;
    case 'ctrl+d': case 'pgdown': move(15); return true;
    case 'ctrl+u': case 'pgup': move(-15); return true;
    case 'l': case 'right': enter(current(), true); return true;
    case 'enter': case 'o': enter(current(), false); return true;
    case 'h': case 'left': up(current()); return true;
    case 'a': askNew(); return true;
    case 'A': askNew(null, true); return true;
    case 'r': askRename(); return true;
    case 'm': askRename(true); return true;
    case 'd': askDelete(); return true;
    case 'y': copyPath(current(), true); return true;
    case 'Y': copyPath(current(), false); return true;
    case 'R': refreshNow(); say('listing the files again'); return true;
    case '/': T.filtering = true; return true;
    case 'esc':
      if (T.filter) { T.filter = ''; return true; }
      return false;
    case 'W': T.open = {}; keep(); return true; // collapse all, as nvim-tree's W
  }
  return false;
}

// setFilter is the filter as typed: the cursor goes to the first match.
export function setFilter(q) {
  T.filter = q;
  const first = rows().find((r) => !r.dir);
  if (first) T.cursor = first.path;
  redraw();
}

export function endFilter(accept) {
  T.filtering = false;
  if (!accept) T.filter = '';
  redraw();
}

// clickRow is a click on a row: a folder opens or closes, a file opens
// in the source pane while the tree keeps the keys, as VS Code's explorer
// does; a double-click on a file gives the editor the keys (dblClickRow).
export function clickRow(r) {
  T.cursor = r.path;
  setFocus('tree');
  if (r.dir) setOpen(r.path, !r.open);
  else openFile(r.path, { edit: false });
  redraw();
}

export function dblClickRow(r) {
  if (r.dir) return; // its first click opened it
  toSource();
  redraw();
}

// rowMenu is a right-click on a row, or with r null on the list's empty
// space (the project's root): the cursor goes there and the menu shows at
// xy. Each item does what its key does.
export function rowMenu(r, xy, scrollEl) {
  restore();
  T.prompt = null;
  T.filtering = false;
  if (r) T.cursor = r.path;
  setFocus('tree');
  redraw();
  const items = [];
  if (!r || r.dir) {
    items.push(
      { label: 'New File…', key: 'a', run: () => askNew(r ? r.path : '') },
      { label: 'New Folder…', key: 'A', run: () => askNew(r ? r.path : '', true) },
    );
  }
  if (r && !r.dir) items.push({ label: 'Open', key: 'enter', run: () => openFile(r.path) });
  if (r) {
    const remote = hooks.remoteSite && hooks.remoteSite();
    items.push('-',
      { label: 'Copy Path', key: 'y', run: () => copyPath(r, true) },
      { label: 'Copy Relative Path', key: 'Y', run: () => copyPath(r, false) },
      ...(remote && hooks.openFileInRemote ? [{ label: 'Open on ' + remote, run: () => hooks.openFileInRemote(r.path) }] : []),
      '-');
    const busy = holdsDirty(r.path) ? 'unsaved changes in ' + SRC.file : '';
    items.push({ label: 'Rename…', key: 'r', off: busy, run: () => askRename() });
    items.push({ label: 'Move…', key: 'm', off: busy, run: () => askRename(true) });
    items.push({ label: 'Delete', key: 'd', off: busy, run: () => askDelete() });
  } else {
    items.push('-', { label: 'Copy Path', run: () => copy(S.boot.root, 'copied ' + S.boot.root) });
  }
  showMenu(items, xy, { scrollEl });
}

// The row the keys act on and the filter go into the tab's workspace
// (workspace.js); whether the column shows is kept per project already.
part('tree', () => ({ cursor: T.cursor, filter: T.filter }), (v) => {
  restore();
  T.cursor = v.cursor || '';
  T.filter = v.filter || '';
});

hooks.treeKey = key;
hooks.treeBlocksLeader = (first) => !!(T.prompt || T.filtering || (T.view === 'scm' && first === 'space'));
hooks.treeFocus = focusTree;
hooks.toggleTree = toggleTree;
hooks.revealActive = revealActive;
hooks.toggleColumn = toggleColumn;
hooks.toggleSCM = toggleSCM;
hooks.toggleProjects = toggleProjects;
hooks.scmShown = () => { restore(); return T.shown && T.view === 'scm'; };
hooks.treeShown = () => { restore(); return T.shown; };
hooks.treeLoading = () => { restore(); return T.shown && T.view === 'files' && !T.loaded && !T.error; };
hooks.showColumnFor = showColumnFor;
hooks.projectsShown = () => { restore(); return T.shown && T.view === 'projects'; };
hooks.treeReveal = reveal;
hooks.filesChanged = refresh;
hooks.openFile = openFile;
hooks.isFolder = isFolder;

window.addEventListener('focus', () => refresh());
document.addEventListener('visibilitychange', () => { if (!document.hidden) refresh(); });
