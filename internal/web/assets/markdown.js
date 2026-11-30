// A Markdown file in the source pane shows rendered in pane 2 (ADR 0027).
// The server renders it (internal/web/markdown.go) from the editor's
// text, so the preview follows typing, unsaved changes and all, a moment
// after each edit. markdown-view.js draws it.
//
// source.js loads this module the first time the pane shows a Markdown
// file.

import { S, post, redraw, hooks, openLink, say } from './state.js';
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
// pendingHash is {root, file, hash} waiting for file's preview to paint
// after following a cross-file link like DATAFLOW.md#cars.
let pendingHash = null;
// painted is {root, file} last drawn in box, so switching files resets
// scroll while editing the same file keeps it.
let painted = { root: '', file: '' };

export const setBox = (el) => {
  box = el;
  if (!el) painted = { root: '', file: '' };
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
  if (v && v.lang === 'markdown') {
    if (!saved && pendingHash && (pendingHash.root !== SRC.root || pendingHash.file !== v.file)) pendingHash = null;
    render();
  } else if (!saved) {
    pendingHash = null;
  }
}

// markdownEdited is told of each edit in the source pane.
export function markdownEdited() {
  if (!isMarkdown()) return;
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
  if (!rawHash) {
    if (box) box.scrollTop = 0;
    return true;
  }
  const to = findHeading(box, rawHash);
  if (to) { scrollToElement(to); return true; }
  say('no heading #' + rawHash + ' in ' + file);
  return false;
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
  const changed = painted.root !== root || painted.file !== file;
  painted = { root, file };
  if (pendingHash && pendingHash.root === root && pendingHash.file === file) {
    const { hash } = pendingHash;
    pendingHash = null;
    if (!scrollToHash(hash, file) && changed) box.scrollTop = 0;
    return;
  }
  if (changed) box.scrollTop = 0;
}

// follow is a click on a link in the preview: a place in the file
// scrolls there, a file of the project opens in the source pane (and
// scrolls to its heading or line when one is named), a web page opens
// in the browser, and any other path is said to be missing.
export function follow(a) {
  const href = a.getAttribute('href') || '';
  if (href.startsWith('#')) {
    scrollToHash(href.slice(1));
    return;
  }
  const file = a.dataset.file;
  if (file) {
    const i = href.indexOf('#');
    const hash = i >= 0 ? href.slice(i + 1) : '';
    if (file === SRC.file) {
      scrollToHash(hash, file);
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
      });
    }
    return;
  }
  if (/^[a-z][a-z0-9+.-]*:/i.test(href) || href.startsWith('//')) openLink(a.href);
  else if (href) say('no file ' + href + ' in the project');
}

// markdownKey is the preview's keys while pane 2 has them: it scrolls,
// with the SQL pane's motions.
function markdownKey(k) {
  if (!box) return false;
  const line = 40, half = box.clientHeight / 2;
  const by = {
    j: line, down: line, 'ctrl+n': line, 'ctrl+e': line,
    k: -line, up: -line, 'ctrl+p': -line, 'ctrl+y': -line,
    'ctrl+d': half, pgdown: half,
    'ctrl+u': -half, pgup: -half,
  }[k];
  if (by) { box.scrollBy({ top: by }); return true; }
  if (k === 'g' || k === 'home') { box.scrollTop = 0; return true; }
  if (k === 'G' || k === 'end') { box.scrollTop = box.scrollHeight; return true; }
  return false;
}

hooks.markdownShown = markdownShown;
hooks.markdownEdited = markdownEdited;
hooks.markdownFilesChanged = markdownFilesChanged;
hooks.markdownKey = markdownKey;
hooks.markdownTarget = (file, hash) => {
  if (!file || !hash) return;
  if (file === SRC.file && sameDoc() && box) scrollToHash(hash, file);
  else setPendingHash(file, hash);
};

// The file that brought this module in.
if (S.plainFile && isMarkdown()) render();
