// A Markdown file in the source pane shows rendered in pane 2 (ADR 0027).
// The server renders it (internal/web/markdown.go) from the editor's
// text, so the preview follows typing, unsaved changes and all, a moment
// after each edit, and tracks the editor's scroll and cursor via the
// data-line anchors on each rendered block. markdown-view.js draws it.
//
// source.js loads this module the first time the pane shows a Markdown
// file.

import { S, post, redraw, hooks, openLink, say, togglePreviewZoom } from './state.js';
import { SRC, sourceEditor } from './source.js';
import './markdown-view.js';

export const MD = {
  root: '',  // the project html is of
  file: '',  // the file html is of
  html: '',
  error: '',
  ready: false,
};

// renderMs is how long after an edit the text goes to be rendered.
const renderMs = 150;

let seq = 0;
let timer = null;
// box is the preview's scroll box while it shows (markdown-view.js).
let box = null;
// lineEls caches the [data-line] elements inside box for the last paint.
let lineEls = [];
// scrollEl is the editor's scrollDOM while we listen to its scroll events.
let scrollEl = null;
let resizeObs = null;
let syncRaf = 0;
let pendingSync = '';
let pendingEditSync = false;
let following = false;
let lastSyncMode = 'scroll';
let lastPreviewScroll = -1;
let lastSyncedEditorScroll = -1;
// pendingHash is {root, file, hash} waiting for file's preview to paint
// after following a cross-file link like DATAFLOW.md#cars, or {root,
// file, top} after ctrl+o or ctrl+i back to a place in another file.
let pendingHash = null;
// painted is {root, file} last drawn in box, so switching files resets
// scroll while editing the same file keeps it.
let painted = { root: '', file: '' };

function cancelPendingSync() {
  if (syncRaf) { cancelAnimationFrame(syncRaf); syncRaf = 0; }
  pendingSync = '';
}

function detachEditorScroll() {
  if (scrollEl && typeof scrollEl.removeEventListener === 'function') {
    scrollEl.removeEventListener('scroll', onEditorScroll);
  }
  scrollEl = null;
}

function ensureEditorScroll() {
  const ed = sourceEditor();
  const scroller = ed && ed.view && ed.view.scrollDOM;
  if (scroller === scrollEl) return;
  detachEditorScroll();
  if (scroller && typeof scroller.addEventListener === 'function') {
    scrollEl = scroller;
    scrollEl.addEventListener('scroll', onEditorScroll, { passive: true });
  }
}

function onPreviewScroll() {
  if (!box) return;
  if (Math.abs(box.scrollTop - lastPreviewScroll) > 2) {
    following = false;
    lastPreviewScroll = box.scrollTop;
  }
}

function onPreviewLoad() {
  if (following && box && sameDoc()) scheduleSync(lastSyncMode);
}

export const setBox = (el) => {
  if (box && box !== el) {
    if (typeof box.removeEventListener === 'function') {
      box.removeEventListener('scroll', onPreviewScroll);
      box.removeEventListener('load', onPreviewLoad, true);
    }
    if (resizeObs) { resizeObs.disconnect(); resizeObs = null; }
  }
  cancelPendingSync();
  box = el;
  lineEls = [];
  following = false;
  lastPreviewScroll = -1;
  lastSyncedEditorScroll = -1;
  if (!el) {
    detachEditorScroll();
    painted = { root: '', file: '' };
    return;
  }
  if (typeof el.addEventListener === 'function') {
    el.addEventListener('scroll', onPreviewScroll, { passive: true });
    el.addEventListener('load', onPreviewLoad, true);
  }
  if (typeof ResizeObserver === 'function' && typeof Element !== 'undefined' && el instanceof Element) {
    resizeObs = new ResizeObserver(() => { if (following && box && sameDoc()) scheduleSync(lastSyncMode); });
    resizeObs.observe(el);
  }
  ensureEditorScroll();
};

const isMarkdown = () => !!(SRC.view && SRC.view.lang === 'markdown' && SRC.view.file === SRC.file);
const isMarkdownFile = (file) => /\.(md|markdown)$/i.test(file || '');
const sameDoc = () => MD.ready && MD.root === SRC.root && MD.file === SRC.file;

export async function render() {
  if (!isMarkdown()) return;
  const root = SRC.root;
  const file = SRC.file;
  const ed = sourceEditor();
  const text = ed ? ed.doc() : SRC.view.text;
  const n = ++seq;
  try {
    const r = await post('/api/markdown', { file, text });
    if (n !== seq || file !== SRC.file || root !== SRC.root) return;
    Object.assign(MD, { root, file, html: r.html, error: '', ready: true });
  } catch (e) {
    if (n !== seq || file !== SRC.file || root !== SRC.root) return;
    const same = MD.root === root && MD.file === file;
    Object.assign(MD, { root, file, html: same ? MD.html : '', error: e.message, ready: true });
    if (pendingHash && pendingHash.root === root && pendingHash.file === file) pendingHash = null;
  }
  redraw();
}

// markdownShown is told of each file the source pane loads or saves.
export function markdownShown(v, saved) {
  clearTimeout(timer);
  seq++;
  if (!saved) pendingEditSync = false;
  if (v && v.lang === 'markdown') {
    if (!saved && pendingHash && (pendingHash.root !== SRC.root || pendingHash.file !== v.file)) pendingHash = null;
    if (box) ensureEditorScroll();
    render();
  } else if (!saved) {
    pendingHash = null;
  }
}

// markdownEdited is told of each edit in the source pane.
export function markdownEdited() {
  if (!isMarkdown()) return;
  pendingEditSync = true;
  clearTimeout(timer);
  timer = setTimeout(render, renderMs);
}

// markdownFilesChanged refreshes links and images when project files
// change on disk (e.g. a linked file was just created or removed).
function markdownFilesChanged() {
  if (!isMarkdown()) return;
  clearTimeout(timer);
  timer = setTimeout(render, renderMs);
}

// shownHTML is the preview of the file the pane shows, '' before it has
// come. shownReady says whether a render for the current file has landed
// (even if its HTML is '', for an empty file).
export const shownReady = () => sameDoc();
export const shownHTML = () => (sameDoc() ? MD.html : '');
export const shownError = () => (sameDoc() ? MD.error : '');

// slug matches markdown.go's GitHub heading slugger.
function slug(s) {
  let out = '';
  for (const ch of s.trim().toLowerCase()) {
    if (ch === ' ') out += '-';
    else if (ch === '-' || ch === '_' || /[\p{L}\p{N}]/u.test(ch)) out += ch;
  }
  return out;
}

function decodeHash(raw) {
  try { return decodeURIComponent(raw); } catch { return raw; }
}

const cssEscape = (s) => (typeof CSS !== 'undefined' && typeof CSS.escape === 'function'
  ? CSS.escape(s)
  : s.replace(/([^\w-])/g, '\\$1'));

// findHeading finds the heading element in container matching a URL
// fragment (case-insensitive, handling user-content- and GitHub slugs).
export function findHeading(container, rawHash) {
  if (!container || !rawHash) return null;
  const decoded = decodeHash(rawHash);
  const low = decoded.toLowerCase();
  // A footnote's link names its id as rendered, "md-" and all.
  if (decoded.startsWith('md-')) {
    const own = container.querySelector('[id="' + cssEscape(decoded) + '"]');
    if (own) return own;
  }
  const candidates = [decoded, low];
  if (low.startsWith('user-content-')) candidates.push(low.slice('user-content-'.length));
  const sl = slug(decoded);
  if (sl) candidates.push(sl);
  const seen = new Set();
  for (const c of candidates) {
    if (!c || seen.has(c)) continue;
    seen.add(c);
    const hit = container.querySelector('[id="md-' + cssEscape(c) + '"]');
    if (hit) return hit;
  }
  return null;
}

function scrollToElement(to) {
  if (!box || !to) return;
  if (typeof box.getBoundingClientRect === 'function' && typeof to.getBoundingClientRect === 'function') {
    const b = box.getBoundingClientRect();
    const t = to.getBoundingClientRect();
    if (b.height || t.top || b.top) {
      box.scrollTop = Math.max(0, box.scrollTop + t.top - b.top - 12);
      return;
    }
  }
  if (typeof to.scrollIntoView === 'function') to.scrollIntoView({ block: 'start' });
}

function scrollToHash(rawHash, file = SRC.file) {
  following = false;
  if (!rawHash) {
    if (box) { box.scrollTop = 0; lastPreviewScroll = box.scrollTop; }
    return true;
  }
  const to = findHeading(box, rawHash);
  if (to) {
    scrollToElement(to);
    if (box) lastPreviewScroll = box.scrollTop;
    return true;
  }
  say('no heading #' + rawHash + ' in ' + file);
  return false;
}

// ---- editor-to-preview scroll and cursor following ----

// collectAnchors builds a monotonically non-decreasing list of {line, y}
// points from the rendered [data-line] elements in container, bounded by
// line 1 at y=0 and totalLines+1 at scrollHeight.
export function collectAnchors(container, totalLines, els) {
  const list = els || (typeof container.querySelectorAll === 'function' ? container.querySelectorAll('[data-line]') : []);
  const bTop = typeof container.getBoundingClientRect === 'function' ? container.getBoundingClientRect().top : 0;
  const base = container.scrollTop || 0;
  const anchors = [];
  for (const el of list) {
    const line = Number(el.getAttribute && el.getAttribute('data-line'));
    if (!Number.isFinite(line) || line < 1) continue;
    if (typeof el.getBoundingClientRect !== 'function') continue;
    const rawY = Math.max(0, base + el.getBoundingClientRect().top - bTop - 12);
    const prev = anchors[anchors.length - 1];
    if (prev && line <= prev.line) continue;
    anchors.push({ line, y: prev ? Math.max(prev.y, rawY) : rawY });
  }
  if (!anchors.length || anchors[0].line > 1) anchors.unshift({ line: 1, y: 0 });
  else anchors[0].y = 0;
  const last = anchors[anchors.length - 1];
  const endLine = Math.max(totalLines + 1, last.line + 1);
  const endY = Math.max(last.y, container.scrollHeight || 0);
  anchors.push({ line: endLine, y: endY });
  return anchors;
}

// previewYForLine linearly interpolates the document Y coordinate in the
// preview for a (possibly fractional) 1-based source line.
export function previewYForLine(anchors, line) {
  if (!anchors.length) return 0;
  if (line <= anchors[0].line) return anchors[0].y;
  const last = anchors[anchors.length - 1];
  if (line >= last.line) return last.y;
  let lo = 0, hi = anchors.length - 1;
  while (lo + 1 < hi) {
    const mid = (lo + hi) >> 1;
    if (anchors[mid].line <= line) lo = mid;
    else hi = mid;
  }
  const a = anchors[lo], b = anchors[hi];
  const t = b.line > a.line ? (line - a.line) / (b.line - a.line) : 0;
  return a.y + t * (b.y - a.y);
}

// editorLineAtY returns the fractional 1-based source line at document
// coordinate docY in a CodeMirror EditorView.
function editorLineAtY(view, docY) {
  const doc = view.state.doc;
  if (typeof view.lineBlockAtHeight !== 'function') {
    const sh = Math.max(1, view.scrollDOM.scrollHeight || 1);
    return 1 + Math.max(0, Math.min(1, docY / sh)) * doc.lines;
  }
  const pad = (view.documentPadding && view.documentPadding.top) || 0;
  const h = Math.max(0, docY - pad);
  const block = view.lineBlockAtHeight(h);
  const fromLine = doc.lineAt(block.from).number;
  const toLine = doc.lineAt(block.to).number;
  const span = Math.max(1, toLine - fromLine + 1);
  const frac = block.height > 0 ? Math.max(0, Math.min(1, (h - block.top) / block.height)) : 0;
  return fromLine + frac * span;
}

// editorCursorFraction returns where the cursor sits vertically in the
// editor viewport: 0 at the top, 1 at the bottom (null if off-screen).
function editorCursorFraction(view, head) {
  const scroller = view.scrollDOM;
  const h = scroller.clientHeight || 0;
  if (h <= 0) return null;
  if (typeof view.coordsAtPos === 'function' && typeof scroller.getBoundingClientRect === 'function') {
    const c = view.coordsAtPos(head);
    const s = scroller.getBoundingClientRect();
    if (c && s && s.height > 0) return (c.top - s.top) / s.height;
  }
  if (typeof view.lineBlockAt === 'function') {
    const pad = (view.documentPadding && view.documentPadding.top) || 0;
    const b = view.lineBlockAt(head);
    return (b.top + pad - scroller.scrollTop) / h;
  }
  return null;
}

function cursorInView(view) {
  const f = editorCursorFraction(view, view.state.selection.main.head);
  return f != null && f >= 0 && f <= 1;
}

// syncScrollTarget maps the editor's scroll position to the preview's
// scrollTop. Blending yTop toward yBot with the editor's scroll fraction s
// keeps the mapping monotonically non-decreasing while guaranteeing top
// aligns with top (s=0) and bottom aligns with bottom (s=1).
export function syncScrollTarget(view, container, anchors) {
  const maxPv = Math.max(0, (container.scrollHeight || 0) - (container.clientHeight || 0));
  if (maxPv <= 0) return 0;
  const scroller = view.scrollDOM;
  const scrollTop = scroller.scrollTop || 0;
  const maxEd = Math.max(0, (scroller.scrollHeight || 0) - (scroller.clientHeight || 0));
  if (scrollTop <= 0) return 0;
  if (maxEd > 0 && scrollTop >= maxEd - 1) return maxPv;
  const s = maxEd > 0 ? Math.max(0, Math.min(1, scrollTop / maxEd)) : 0;
  const topLine = editorLineAtY(view, scrollTop);
  const botLine = editorLineAtY(view, scrollTop + (scroller.clientHeight || 0));
  const yTop = previewYForLine(anchors, topLine);
  const yBot = Math.max(0, previewYForLine(anchors, botLine) - (container.clientHeight || 0));
  const target = yTop + s * Math.max(0, yBot - yTop);
  return Math.max(0, Math.min(maxPv, target));
}

// syncCursorTarget aligns the cursor's source line in the preview to the
// same vertical fraction it occupies in the editor viewport.
export function syncCursorTarget(view, container, anchors) {
  const maxPv = Math.max(0, (container.scrollHeight || 0) - (container.clientHeight || 0));
  if (maxPv <= 0) return 0;
  const doc = view.state.doc;
  const scroller = view.scrollDOM;
  const head = view.state.selection.main.head;
  const line = doc.lineAt(head).number;
  const maxEd = Math.max(0, (scroller.scrollHeight || 0) - (scroller.clientHeight || 0));
  if (maxEd > 0 && scroller.scrollTop >= maxEd - 1 && line === doc.lines) return maxPv;
  const rawFrac = editorCursorFraction(view, head);
  const frac = rawFrac == null ? 0 : Math.max(0, Math.min(1, rawFrac));
  const y = previewYForLine(anchors, line);
  return Math.max(0, Math.min(maxPv, y - frac * (container.clientHeight || 0)));
}

export function syncPreview(mode = 'scroll') {
  if (!box || !sameDoc() || !isMarkdown()) return false;
  if (pendingHash && pendingHash.root === SRC.root && pendingHash.file === SRC.file) return false;
  const ed = sourceEditor();
  const view = ed && ed.view;
  if (!view || !view.state || !view.scrollDOM) return false;
  ensureEditorScroll();
  const anchors = collectAnchors(box, view.state.doc.lines, lineEls);
  const target = mode === 'cursor'
    ? syncCursorTarget(view, box, anchors)
    : syncScrollTarget(view, box, anchors);
  box.scrollTop = target;
  lastPreviewScroll = box.scrollTop;
  lastSyncedEditorScroll = view.scrollDOM.scrollTop;
  lastSyncMode = mode;
  following = true;
  return true;
}

function scheduleSync(mode) {
  if (!box || !sameDoc() || !isMarkdown()) return;
  if (pendingHash && pendingHash.root === SRC.root && pendingHash.file === SRC.file) return;
  if (mode === 'cursor' || !pendingSync) pendingSync = mode;
  if (syncRaf) return;
  syncRaf = requestAnimationFrame(() => {
    syncRaf = 0;
    const m = pendingSync;
    pendingSync = '';
    if (m) syncPreview(m);
  });
}

function onEditorScroll() {
  if (!box || !sameDoc() || !isMarkdown()) return;
  const ed = sourceEditor();
  const scroller = ed && ed.view && ed.view.scrollDOM;
  if (!scroller) return;
  if (scroller.scrollTop === lastSyncedEditorScroll) return;
  scheduleSync('scroll');
}

export function markdownCursor() {
  if (!box || !sameDoc() || !isMarkdown()) return;
  ensureEditorScroll();
  scheduleSync('cursor');
}

// setPendingHash schedules scrolling to rawHash once file's preview
// paints (cross-file markdown links and gf on file.md#heading).
export function setPendingHash(file, rawHash) {
  if (!file || !rawHash) { pendingHash = null; return null; }
  pendingHash = { root: SRC.root, file, hash: rawHash };
  return pendingHash;
}

// markdownPainted is called by markdown-view.js after putting the file's
// rendered HTML in the DOM.
export function markdownPainted(root, file) {
  if (!box || !sameDoc() || root !== SRC.root || file !== SRC.file) return;
  ensureEditorScroll();
  lineEls = typeof box.querySelectorAll === 'function' ? Array.from(box.querySelectorAll('[data-line]')) : [];
  const changed = painted.root !== root || painted.file !== file;
  const fromEdit = pendingEditSync;
  pendingEditSync = false;
  painted = { root, file };
  if (pendingHash && pendingHash.root === root && pendingHash.file === file) {
    const { hash, top } = pendingHash;
    pendingHash = null;
    following = false;
    if (top != null) {
      box.scrollTop = top;
      lastPreviewScroll = box.scrollTop;
      return;
    }
    if (!scrollToHash(hash, file) && changed) {
      box.scrollTop = 0;
      lastPreviewScroll = box.scrollTop;
    }
    return;
  }
  if (changed) {
    const ed = sourceEditor();
    const view = ed && ed.view;
    if (view && view.state && view.scrollDOM) {
      const line = view.state.doc.lineAt(view.state.selection.main.head).number;
      syncPreview(line > 1 && cursorInView(view) ? 'cursor' : 'scroll');
    } else {
      box.scrollTop = 0;
      lastPreviewScroll = box.scrollTop;
    }
    return;
  }
  if (fromEdit) syncPreview('cursor');
}

// ---- the preview's history ----

// Following a link to a heading or to another Markdown file records
// where the preview was, as a browser's history does: ctrl+o goes back
// there and ctrl+i forward again. A place is {root, file, top}, top the
// preview's scrollTop. A new link drops the places ahead.
const historyMax = 100;
export const H = { back: [], ahead: [] };

// herePlace is where the preview is, null while it doesn't show.
const herePlace = () => (box ? { root: SRC.root, file: SRC.file, top: box.scrollTop } : null);

function remember(place) {
  if (!place) return;
  H.back.push(place);
  if (H.back.length > historyMax) H.back.shift();
  H.ahead = [];
}

// stepHistory is ctrl+o (n < 0) and ctrl+i (n > 0). Places in another
// project are dropped on the way.
function stepHistory(n) {
  const from = n < 0 ? H.back : H.ahead;
  const to = n < 0 ? H.ahead : H.back;
  let e;
  while ((e = from.pop()) && e.root !== SRC.root);
  if (!e) { say(n < 0 ? 'nothing to go back to' : 'nothing to go forward to'); return true; }
  const here = herePlace();
  if (e.file === SRC.file) {
    to.push(here);
    following = false;
    box.scrollTop = e.top;
    lastPreviewScroll = box.scrollTop;
    return true;
  }
  if (!hooks.openFile) { from.push(e); return true; }
  const mine = pendingHash = { root: e.root, file: e.file, top: e.top };
  to.push(here);
  Promise.resolve(hooks.openFile(e.file, { edit: false })).then(() => {
    if (SRC.file === e.file) return;
    // Refused (unsaved changes): the place stays where it was.
    if (pendingHash === mine) pendingHash = null;
    if (to[to.length - 1] === here) to.pop();
    from.push(e);
  });
  return true;
}

// follow is a click on a link in the preview: a place in the file
// scrolls there, a file of the project opens in the source pane (and
// scrolls to its heading or line when one is named), a web page opens
// in the browser, and any other path is said to be missing. ctrl+o comes
// back from a heading or another Markdown file.
export function follow(a) {
  const href = a.getAttribute('href') || '';
  const here = herePlace();
  if (href.startsWith('#')) {
    if (scrollToHash(href.slice(1))) remember(here);
    return;
  }
  const file = a.dataset.file;
  if (file) {
    const i = href.indexOf('#');
    const hash = i >= 0 ? href.slice(i + 1) : '';
    if (file === SRC.file) {
      if (scrollToHash(hash, file)) remember(here);
      return;
    }
    const lineMatch = !isMarkdownFile(file) && /^L(\d+)(?:-L?\d+)?$/i.exec(hash);
    if (lineMatch) {
      pendingHash = null;
      if (hooks.openFile) hooks.openFile(file, { edit: false, line: Math.max(0, Number(lineMatch[1]) - 1) });
      return;
    }
    const mine = setPendingHash(file, isMarkdownFile(file) ? hash : '');
    if (hooks.openFile) {
      Promise.resolve(hooks.openFile(file, { edit: false })).then(() => {
        if (mine && pendingHash === mine && SRC.file !== file) pendingHash = null;
        if (SRC.file === file && isMarkdownFile(file)) remember(here);
      });
    }
    return;
  }
  if (/^[a-z][a-z0-9+.-]*:/i.test(href) || href.startsWith('//')) openLink(a.href);
  else if (href) say('no file ' + href + ' in the project');
}

// markdownKey is the preview's keys while pane 2 has them: it scrolls,
// with the SQL pane's motions, ⌘z or ctrl+z zooms it, as z does (the
// preview has nothing to undo; main.js sends these from the other panes),
// and ctrl+o and ctrl+i walk the links followed.
function markdownKey(k) {
  if (k === 'ctrl+z' || k === 'cmd+z') return togglePreviewZoom();
  if (!box) return false;
  if (k === 'ctrl+o') return stepHistory(-1);
  if (k === 'ctrl+i') return stepHistory(1);
  const line = 40, half = box.clientHeight / 2;
  const by = {
    j: line, down: line, 'ctrl+n': line, 'ctrl+e': line,
    k: -line, up: -line, 'ctrl+p': -line, 'ctrl+y': -line,
    'ctrl+d': half, pgdown: half,
    'ctrl+u': -half, pgup: -half,
  }[k];
  if (by) { following = false; box.scrollBy({ top: by }); lastPreviewScroll = box.scrollTop; return true; }
  if (k === 'g' || k === 'home') { following = false; box.scrollTop = 0; lastPreviewScroll = box.scrollTop; return true; }
  if (k === 'G' || k === 'end') { following = false; box.scrollTop = box.scrollHeight; lastPreviewScroll = box.scrollTop; return true; }
  return false;
}

hooks.markdownShown = markdownShown;
hooks.markdownEdited = markdownEdited;
hooks.markdownCursor = markdownCursor;
hooks.markdownFilesChanged = markdownFilesChanged;
hooks.markdownKey = markdownKey;
hooks.markdownTarget = (file, hash) => {
  if (!file || !hash) return;
  if (file === SRC.file && sameDoc() && box) scrollToHash(hash, file);
  else setPendingHash(file, hash);
};

// The file that brought this module in.
if (S.plainFile && isMarkdown()) render();
