// The source pane's editor: the shared editor (editor.js) with the file's
// language (sqlx.js), and its saves and reloads (source.js). There is one,
// made the first time the pane shows and kept while the page lives: the
// pane moves it from place to place (zoomed, side by side) rather than
// making it again, so its unsaved text and undo history stay.

import * as cm from './vendor/codemirror.mjs';
import { createEditor, formatText, jumpToError, inserting, vimMode, openLinkAtCursor } from './editor.js';
import { languageFor, loadLanguage } from './sqlx.js';
import { gitHunks, jumpToHunk, undoHunk, stageHunk } from './git-hunks.js';
import { SRC, setSourceEditor, save, discard, recreateDeleted, closeDeleted, onEdit, onMode, onLeave, sourceJumps, altFile, altFileName, showingImage, imageZoom, imageReset, imageCycleBg, toggleImageSource } from './source.js';
import { S, redraw, setFocus, hooks, say, openPalette, post } from './state.js';
import { onContextMenu, onMenuKey, openAtCursor } from './source-menu.js';
import { stepBuffer, openBuffers, bufferCommand, deleteCommand } from './buffers.js';
import { goToFile, completeFileName } from './source-paths.js';

let made = null;

// formatable says why the file shown can't be formatted, or '' when it can.
export function unformatable() {
  const v = SRC.view;
  if (!v) return 'no file to format';
  if (v.image && !v.image.source) return v.file + ' is an image';
  if (v.readOnly) return v.file + " can't be formatted here: " + v.readOnly;
  if (S.boot && S.boot.backend === 'dbt') return "formatting is for Dataform projects: a dbt model's Jinja isn't hidden from sqlfluff";
  if (v.lang !== 'sqlx' && v.lang !== 'sql') return 'formatting is for .sqlx and .sql files';
  return '';
}

// formatSource formats the file in the pane, in the editor: its SQL and
// its config block.
export function formatSource() {
  const why = unformatable();
  if (why) { say(why); return; }
  if (!made) { say('no file to format'); return; }
  const file = SRC.file;
  formatText(made, (text) => post('/api/format', { file, text }), say);
}

hooks.formatSource = formatSource;
hooks.unformatable = unformatable;
hooks.formatCommands = () => (unformatable() ? [] : [['Format: file', '', formatSource]]);

// sourceCommands are the palette's commands for what vim's keys and ex
// commands do in the editor, so they can be done without vim too. Each
// moves the editor's cursor, and the keys go back to the editor after.
hooks.sourceCommands = () => {
  if (!SRC.view) return [];
  if (showingImage()) {
    const out = [
      ['Image: zoom in', '+', () => imageZoom(1)],
      ['Image: zoom out', '-', () => imageZoom(-1)],
      ['Image: fit to pane', '0', () => imageReset('fit')],
      ['Image: actual size (100%)', '1', () => imageReset(1)],
      ['Image: cycle background', 'b', imageCycleBg],
    ];
    if (SRC.view.image && SRC.view.image.source) out.push(['Image: view SVG source', 's', toggleImageSource]);
    if (altFileName()) out.push(['Go to: the file before', '', altFile, altFileName()]);
    out.push(['Buffers: next buffer', '', () => stepBuffer(1)]);
    out.push(['Buffers: previous buffer', '', () => stepBuffer(-1)]);
    out.push(['Buffers: remove the buffer shown', '', () => deleteCommand('')]);
    if (SRC.deleted) out.push(['File: close deleted file', '', closeDeleted, SRC.file]);
    return out;
  }
  if (!made) return [];
  const v = made.view;
  const out = [
    ['Go to: next git change in file', '', () => jumpToHunk(v, 1, say)],
    ['Go to: previous git change in file', '', () => jumpToHunk(v, -1, say)],
    ['Go to: next error in file', '', () => jumpToError(v, 1, say)],
    ['Go to: previous error in file', '', () => jumpToError(v, -1, say)],
    ['Go to: file named under the cursor', '', () => goToFile(v, false)],
    ['Peek: references of the ref under the cursor', '', () => hooks.sourceReferences && hooks.sourceReferences(v)],
    ['Open: link under the cursor in browser', '', () => openLinkAtCursor(v, say)],
  ];
  if (SRC.view.image && SRC.view.image.source) out.push(['Image: preview SVG', '', toggleImageSource]);
  if (altFileName()) out.push(['Go to: the file before', '', altFile, altFileName()]);
  out.push(['Buffers: next buffer', '', () => stepBuffer(1)]);
  out.push(['Buffers: previous buffer', '', () => stepBuffer(-1)]);
  out.push(['Buffers: remove the buffer shown', '', () => deleteCommand('')]);
  if (SRC.deleted && !SRC.view.readOnly) out.push(['File: recreate deleted file', '', recreateDeleted, SRC.file]);
  if (SRC.deleted) out.push(['File: close deleted file', '', closeDeleted, SRC.file]);
  if (SRC.dirty && !SRC.deleted) out.push(['File: discard unsaved changes', '', discard, SRC.file]);
  out.push(['View: inline git blame', '', toggleBlame, blameOn ? 'on' : 'off']);
  if (SRC.view.lang === 'markdown') out.push(['View: Markdown tables as grids', '', toggleTables, tablesOn ? 'on' : 'off']);
  return out;
};

// ---- the table editor (md-table-widget.js, ADR 0049) ----

// The table editor is on or off for this browser, off at first. With it
// on, a Markdown file's tables show as grids of cells; off, as text, with
// an "edit as grid" button over the one the cursor is in. Its module
// comes the first time a Markdown file shows, into tableSlot: tableExt,
// its two extensions, {grids, text}.
const tablesKey = 'xf-web:md-tables';
let tablesOn = false;
try { tablesOn = localStorage.getItem(tablesKey) === '1'; } catch { /* no storage */ }
const tableSlot = new cm.Compartment();
let tableExt = null;
let tableImport = null;

const tableOpts = {
  say: (m) => say(m),
  vim: () => vimMode(),
  typing: (view) => inserting(view),
  off: (view, pos) => {
    setTables(false);
    view.dispatch({ selection: { anchor: Math.min(pos, view.state.doc.length) }, scrollIntoView: true });
    view.focus();
  },
  on: () => setTables(true),
  // ctrl+w in a cell, as in the editor: the keys go back to the page.
  leaveEditor: () => {
    if (document.activeElement instanceof HTMLElement) document.activeElement.blur();
    SRC.editing = false;
    redraw();
  },
  // A cell has the keys: the source pane has them, as when the editor has,
  // a click on a cell from another pane included.
  focused: () => {
    if (SRC.editing && S.focus === 'source') return;
    SRC.editing = true;
    S.focus = 'source';
    redraw();
  },
};

// The side-by-side difference (diff-view.js) lines the editor up with the
// base a line at a time, which a grid in place of a table's lines breaks:
// the grids show as text while it is open.
let tablesHeld = false;
hooks.holdTables = (on) => {
  tablesHeld = !!on;
  if (made) tablesShown(made.view, SRC.view);
};

// tablesShown puts the table editor in view's editor or takes it out, as
// the setting and file v want. A restored editor state has the slot empty
// again, so it is asked of the state, not remembered.
function tablesShown(view, v) {
  const want = !tablesHeld && !!v && v.lang === 'markdown' ? (tablesOn ? 'grids' : 'text') : '';
  const now = tableSlot.get(view.state);
  const has = tableExt == null ? '' : now === tableExt.grids ? 'grids' : now === tableExt.text ? 'text' : '';
  if (want === has) return;
  if (!want) { view.dispatch({ effects: tableSlot.reconfigure([]) }); return; }
  if (tableExt) { view.dispatch({ effects: tableSlot.reconfigure(tableExt[want]) }); return; }
  if (!tableImport) tableImport = import('./md-table-widget.js');
  tableImport.then((m) => {
    if (!tableExt) tableExt = { grids: m.tableEditor(tableOpts), text: m.tableText(tableOpts) };
    if (made && made.view === view) tablesShown(view, SRC.view);
  }, (e) => { tableImport = null; say(e.message); });
}

function setTables(on) {
  tablesOn = on;
  try { localStorage.setItem(tablesKey, on ? '1' : '0'); } catch { /* no storage */ }
  if (made) tablesShown(made.view, SRC.view);
  say(on ? 'Markdown tables show as grids' : 'Markdown tables show as text');
}

function toggleTables() { setTables(!tablesOn); }

// ---- inline blame (blame.js) ----

// Inline blame is on or off for this browser, off at first. Its module
// comes once inline blame is on or Source Control's blame summary is
// open, into blameSlot.
const blameKey = 'xf-web:blame';
let blameOn = false;
try { blameOn = localStorage.getItem(blameKey) === '1'; } catch { /* no storage */ }
const blameSlot = new cm.Compartment();
let blameMod = null;
let blameImport = null;
let blameEditTimer = 0;

const blameWanted = () => blameOn || !!(hooks.blameSummaryWanted && hooks.blameSummaryWanted());
const notifyBlame = (info) => { if (hooks.blameUpdated) hooks.blameUpdated(info); };

// blamedHead is HEAD (Source Control's gitHead) when the blame shown was
// last asked for. A recheck asks again only when HEAD moved since:
// edits since then stay mapped onto that blame (blame.js).
let blamedHead = null;

// recheckForces says whether a recheck of the same file asks git again:
// yes with no HEAD known (no status, or it failed), or a HEAD that moved.
export function recheckForces(blamedHead, head) {
  if (head == null) return true;
  return head !== blamedHead;
}

// blameShown asks for the blame of v, the file view shows, or clears it
// when neither inline blame nor the blame summary wants it.
function blameShown(view, v, force = true) {
  const want = blameWanted();
  const file = v ? v.file : '';
  const base = v ? v.base : null;
  if (want && file && v && v.basePending) {
    notifyBlame({ file, state: 'loading', summary: null });
    return;
  }
  if (!want || !file || base == null || base === '') {
    if (blameMod) {
      view.dispatch({ effects: blameMod.setBlameInline.of(blameOn) });
      blameMod.refreshBlame(view, file, base, false, notifyBlame);
    } else {
      notifyBlame({ file, state: !file ? 'none' : base == null ? 'notgit' : base === '' ? 'untracked' : 'off', summary: null });
    }
    return;
  }
  const ask = (m) => {
    view.dispatch({ effects: m.setBlameInline.of(blameOn) });
    // 'loading' means a request went out; record the HEAD it is for. A
    // later error forgets it, so the next recheck asks again. A cached
    // answer is 'ok' and is not a request.
    const head = hooks.gitHead ? hooks.gitHead() : null;
    const before = blamedHead;
    m.refreshBlame(view, file, base, true, (info) => {
      if (info && info.state === 'loading' && head != null) blamedHead = head;
      else if (info && info.state === 'error') blamedHead = before;
      notifyBlame(info);
    }, { force });
  };
  if (blameMod) { ask(blameMod); return; }
  notifyBlame({ file, state: 'loading', summary: null });
  if (!blameImport) blameImport = import('./blame.js');
  blameImport.then((m) => {
    if (!blameMod) { blameMod = m; view.dispatch({ effects: blameSlot.reconfigure(m.inlineBlame(blameOn)) }); }
    if (SRC.view === v && blameWanted()) ask(m);
  }, (e) => {
    blameImport = null;
    notifyBlame({ file, state: 'error', error: e.message, summary: null });
    say(e.message);
  });
}

function toggleBlame() {
  blameOn = !blameOn;
  try { localStorage.setItem(blameKey, blameOn ? '1' : '0'); } catch { /* no storage */ }
  if (made) blameShown(made.view, SRC.view, false);
  say(blameOn ? 'inline git blame on' : 'inline git blame off');
}

function enableBlame() {
  const was = blameOn;
  blameOn = true;
  try { localStorage.setItem(blameKey, '1'); } catch { /* no storage */ }
  if (made) blameShown(made.view, SRC.view, false);
  if (!was) say('inline git blame on');
}

hooks.enableBlame = enableBlame;
hooks.blameRefresh = (force = false) => { if (made) blameShown(made.view, SRC.view, force); };

// sourceEditorDOM is the editor's element, made on first use.
export function sourceEditorDOM() {
  if (!made) {
    const box = document.createElement('div');
    box.className = 'src-cm';
    made = mountSourceEditor(box);
    made.box = box;
  }
  return made;
}

// completeMarkdownPath is ctrl+space in a Markdown file the editor can
// change; elsewhere it leaves the key to the other completions.
function completeMarkdownPath(view) {
  if (!SRC.view || SRC.view.lang !== 'markdown' || view.state.readOnly || !inserting(view) || !view.state.selection.main.empty) return false;
  completeFileName(view);
  return true;
}

function mountSourceEditor(parent) {
  const dbt = () => !!(S.boot && S.boot.backend === 'dbt');
  const ed = createEditor(parent, {
    readOnly: true,
    save: () => save(),
    keys: [
      { key: 'Mod-Shift-o', run: () => { if (hooks.openSymbols) hooks.openSymbols(); return true; }, preventDefault: true },
      { key: 'Mod-Shift-O', run: () => { if (hooks.openSymbols) hooks.openSymbols(); return true; }, preventDefault: true },
      { key: 'Ctrl-Shift-o', run: () => { if (hooks.openSymbols) hooks.openSymbols(); return true; }, preventDefault: true },
      { key: 'Ctrl-Shift-O', run: () => { if (hooks.openSymbols) hooks.openSymbols(); return true; }, preventDefault: true },
      // In a Markdown file ctrl+space completes a file name, as ctrl+x
      // ctrl+f does: a link's path is what the prose there asks for.
      { key: 'Ctrl-Space', run: (view) => completeMarkdownPath(view) },
    ],
    // :e reads the file again; with unsaved changes it needs :e!.
    ex: {
      edit: (params) => {
        if (SRC.dirty && !(params && (params.argString || '').trim().startsWith('!'))) { say('unsaved changes: :e! discards them'); return; }
        discard();
      },
      symbols: () => { if (hooks.openSymbols) hooks.openSymbols(); },
      // The file's SQL (sqlfluff) and config block (ADR 0024); nothing is saved.
      format: () => formatSource(),
      fmt: () => formatSource(),
      // The buffers (buffers.js), as vim's.
      bnext: () => stepBuffer(1),
      bprevious: () => stepBuffer(-1),
      buffer: (params) => bufferCommand(params && params.argString),
      buffers: () => openBuffers(),
      ls: () => openBuffers(),
      bdelete: (params) => deleteCommand(params && params.argString),
    },
    exShort: { edit: 'e', format: 'fo', fmt: 'fmt', symbols: 'sym', bnext: 'bn', bprevious: 'bp', buffer: 'b', buffers: 'buffers', ls: 'ls', bdelete: 'bd' },
    leave: () => { SRC.editing = false; redraw(); },
    hover: (view) => (hooks.sourceHover ? hooks.sourceHover(view) : say('no table under the cursor')),
    definition: (view) => (hooks.sourceDefinition ? hooks.sourceDefinition(view) : say('no definition under the cursor')),
    references: (view) => { if (hooks.sourceReferences) hooks.sourceReferences(view); },
    hunk: (view, dir) => jumpToHunk(view, dir, say),
    undoHunk: (view) => undoHunk(view, say),
    stageHunk: (view) => stageHunk(view, say),
    menu: (view) => openAtCursor(view),
    format: () => formatSource(),
    goToFile: (view, line) => goToFile(view, line),
    completeFile: (view) => completeFileName(view),
    jumps: sourceJumps,
    // A switch of vimMode starts out of insert mode.
    vimChanged: (on) => { onMode('normal'); if (on) followMode(); },
    altFile: () => { if (hooks.altFile) hooks.altFile(); },
    buffer: (dir) => stepBuffer(dir),
    buffers: () => openBuffers(),
    bufferDelete: () => deleteCommand(''),
    files: () => { openPalette(); redraw(); },
    fileTree: () => { if (hooks.toggleTree) { hooks.toggleTree(); redraw(); } },
    // gsh stages through Source Control (scm.js).
    // A right-click, the menu key and shift+F10 open the context menu
    // (source-menu.js).
    extensions: [cm.EditorView.domEventHandlers({ contextmenu: onContextMenu, keydown: onMenuKey }), gitHunks(say, (view, text, base) => (hooks.stageText ? hooks.stageText(view, text, base) : say('no git here'))), blameSlot.of([]), tableSlot.of([]), ...(hooks.sourceExtensions ? hooks.sourceExtensions() : [])],
    onFocus: () => { SRC.editing = true; setFocus('source'); redraw(); },
    onBlur: () => { SRC.editing = false; onLeave(); redraw(); },
    onUpdate: (u) => {
      if (u.docChanged) {
        onEdit(u);
        if (blameMod && hooks.blameSummaryWanted && hooks.blameSummaryWanted() && SRC.view) {
          clearTimeout(blameEditTimer);
          blameEditTimer = setTimeout(() => {
            if (blameMod && SRC.view && hooks.blameSummaryWanted && hooks.blameSummaryWanted()) {
              const summary = blameMod.summaryOf(ed.view);
              if (summary) notifyBlame({ file: SRC.view.file, state: 'ok', summary });
            }
          }, 150);
        }
      }
      if (hooks.sourceUpdate) hooks.sourceUpdate(u);
      // The declarations table (externals.js) follows the cursor's line.
      if (u.selectionSet && SRC.view && hooks.sourceCursor) {
        const head = u.state.selection.main.head, line = u.state.doc.lineAt(head);
        hooks.sourceCursor(SRC.file, line.number - 1, head - line.from);
      }
      // The Markdown preview (markdown.js) follows the editor's cursor.
      if (u.selectionSet && hooks.markdownCursor) hooks.markdownCursor();
    },
    say,
  });
  hooks.sourceLanguage = (v) => (v ? languageFor(v.lang, dbt()) : languageFor('', false));
  hooks.sourceShown = (v) => {
    if (v) {
      ed.setLanguage(languageFor(v.lang, dbt()));
      loadLanguage(v.lang, () => { if (SRC.view && SRC.view.lang === v.lang) ed.setLanguage(languageFor(v.lang, dbt())); });
    }
    blameShown(ed.view, v, true);
    tablesShown(ed.view, v);
  };
  hooks.sourceBase = (v) => {
    if (v) blameShown(ed.view, v, true);
  };
  // The file is as it was: blame again only when HEAD moved since the
  // blame shown (a commit, amend, reset, pull or checkout).
  hooks.sourceRechecked = () => blameShown(ed.view, SRC.view, recheckForces(blamedHead, hooks.gitHead ? hooks.gitHead() : null));
  // Source Control read a new HEAD.
  hooks.headMoved = () => { if (SRC.view) blameShown(ed.view, SRC.view, true); };
  // Autosave waits for the end of insert mode; without vim, for a pause
  // in typing (source.js). Vim switched on afresh is a new adapter.
  const followMode = () => { const adapter = cm.getCM(ed.view); if (adapter) adapter.on('vim-mode-change', (e) => onMode(e.mode)); };
  followMode();
  setSourceEditor(ed);
  return ed;
}
