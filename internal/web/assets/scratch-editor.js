// The Scratch view's SQL editor: the shared editor (editor.js) with
// Scratch's completions, its run keys and its saves.
//
// cmd+enter (ctrl+enter elsewhere) runs the selection, else the whole file.

import * as cm from './vendor/codemirror.mjs';
import { createEditor, warehouseSQL, builtins, isBlock, formatText } from './editor.js';
import { completionExtensions, hoverAtCursor } from './scratch-complete.js';
import { loadFunctions, loadedFunctions, dialect } from './scratch-functions.js';
import { SC, setEditor, refreshMeta, scratchSay, onEdit, scheduleDry, runScratch, flushSave, cancelRun, isRunning, nextScratchTab, closeTab, newDraft } from './scratch.js';
import { redraw, post } from './state.js';

// sqlOf is the language of the project's warehouse, its functions colored,
// cached per dialect so re-opening Scratch doesn't rebuild the SQLDialect.
const sqlCache = new Map();
const sqlOf = (functions) => {
  const d = dialect();
  const key = d + ':' + (functions ? functions.length : 0);
  let lang = sqlCache.get(key);
  if (!lang) {
    lang = warehouseSQL(d, functions);
    sqlCache.set(key, lang);
  }
  return lang;
};

// scope is the SQL a run runs: the selection, else the whole file.
function scopeOf(view) {
  const sel = view.state.selection.main;
  if (!sel.empty) return view.state.sliceDoc(sel.from, sel.to);
  return view.state.doc.toString();
}

// scratchExShort maps each scratch-editor ex command to its Vim short prefix
// (each value must be a prefix of its key, or cm.Vim.defineEx throws).
export const scratchExShort = {
  run: 'ru', refresh: 'ref', format: 'fo', fmt: 'fmt',
  bnext: 'bn', bprevious: 'bp', bdelete: 'bd', tabnew: 'tabnew', tabedit: 'tabe',
};

export function mountEditor(parent, onFocus) {
  const run = () => { runScratch(); return true; };

  const had = loadedFunctions();
  const ed = createEditor(parent, {
    language: had ? sqlOf(builtins(had.list)) : sqlOf([]),
    placeholder: 'SELECT … then cmd+enter runs it',
    extensions: [...completionExtensions()],
    keys: [
      { key: 'Mod-Enter', run },
      { key: 'Ctrl-Enter', run },
      { key: 'Ctrl-c', run: () => isRunning() && (cancelRun(), true) },
    ],
    // sqlfluff formats the query (ADR 0024); nothing is saved but by the
    // scratch's own autosave.
    ex: {
      run: () => runScratch(), refresh: () => refreshMeta(), format: () => format(), fmt: () => format(),
      bnext: () => nextScratchTab(1), bprevious: () => nextScratchTab(-1), bdelete: () => closeTab(),
      tabnew: () => newDraft(), tabedit: () => newDraft(),
    },
    exShort: scratchExShort,
    buffer: (dir) => nextScratchTab(dir),
    bufferDelete: () => closeTab(),
    format: () => format(),
    save: () => flushSave(),
    leave: () => { SC.focus = 'results'; redraw(); },
    hover: (view) => hoverAtCursor(view).then((shown) => { if (!shown) scratchSay('no table or function under the cursor'); }),
    onFocus: () => { SC.focus = 'editor'; SC.leaveAsk = ''; onFocus && onFocus(); redraw(); },
    onUpdate: (u) => {
      if (u.docChanged) onEdit();
      else if (u.selectionSet) scheduleDry(400);
    },
    say: scratchSay,
  });
  const view = ed.view;
  function format() { formatText(ed, (text) => post('/api/format', { scratch: true, text }), scratchSay); }

  if (!had) loadFunctions().then((F) => { if (F && !view.destroyed) ed.setLanguage(sqlOf(builtins(F.list))); });

  const handle = {
    doc: ed.doc,
    scope: () => scopeOf(view),
    block: () => isBlock(view),
    set: (text) => ed.set(text),
    // scopeOffset is where the scope begins in the text: 0 for the whole
    // file, the start of the selection else.
    scopeOffset() {
      const sel = view.state.selection.main;
      return sel.empty ? 0 : sel.from;
    },
    // mark underlines the place a SQL error names, with its message at the
    // end of the line, or clears the marks.
    mark(info) {
      let diags = [];
      if (info) {
        const lines = info.sql.split('\n');
        let off = 0;
        for (let i = 0; i < Math.min(info.line - 1, lines.length); i++) off += lines[i].length + 1;
        off += Math.max(info.col - 1, 0);
        const doc = view.state.doc;
        const from = Math.min(info.base + off, doc.length);
        const word = /^(?:[\w.`$-]+|\S)/.exec(doc.sliceString(from, Math.min(from + 80, doc.length)));
        diags = [{ from, to: Math.min(from + (word ? word[0].length : 1), doc.length), severity: 'error', message: info.message }];
        if (from >= doc.length && doc.length) diags = [{ from: doc.length - 1, to: doc.length, severity: 'error', message: info.message }];
      }
      ed.setMarks(diags);
    },
    focus: ed.focus,
    blur: ed.blur,
    // normal leaves vim's insert or visual mode, as esc does.
    normal() {
      const cmv = cm.getCM(view);
      const vim = cmv && cmv.state.vim;
      if (!vim) return;
      if (vim.insertMode) cm.Vim.exitInsertMode(cmv);
      else if (vim.visualMode) cm.Vim.exitVisualMode(cmv);
    },
    format,
    save: ed.save,
    restore: ed.restore,
    view,
  };
  setEditor(handle);
  return handle;
}

// mountRunSQL is the results' SQL tab: the SQL a run ran, read only, with
// vim's keys to move, search, select and yank part of it (a CTE to run on
// its own). ctrl+w gives the keys back to the results.
export function mountRunSQL(parent) {
  const had = loadedFunctions();
  const ed = createEditor(parent, {
    language: had ? sqlOf(builtins(had.list)) : sqlOf([]),
    readOnly: true,
    say: scratchSay,
    leave: () => { SC.focus = 'results'; redraw(); },
  });
  if (!had) loadFunctions().then((F) => { if (F && !ed.view.destroyed) ed.setLanguage(sqlOf(builtins(F.list))); });
  return ed;
}
