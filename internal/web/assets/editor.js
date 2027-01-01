// xf web's code editor: CodeMirror 6 with vim keys (vendor/codemirror.mjs,
// built by scripts/vendor-codemirror), shared by the Scratch view and the
// source pane. It owns every key while it has focus; ctrl+w (or :q) gives
// focus back to the page. What a view adds (its language, completions, run
// keys, what :w does) it passes to createEditor.

import * as cm from './vendor/codemirror.mjs';
import { toggleSelection, toggleRange } from './comment.js';
import { undoesWith, vimOn as vimSetting, noteVimMode } from './vim-mode.js';
import { note } from './diag.js';
import { openLink as openWebLink } from './state.js';

const { EditorView, EditorState, keymap, Prec, tags } = cm;

// historyField is the undo history's state field, which the vendored
// bundle doesn't export by name: history() is [field, config, handlers].
const historyField = cm.history()[0];
const savedFields = { history: historyField };

// ---- BigQuery's SQL ----

// The BigQuery dialect: GoogleSQL's backtick-quoted names, and # comments.
// Its functions are colored as such once the server has listed them, but
// for a name that is a keyword or a type too, as LEFT or DATE. Standard
// SQL's words are read from its dialect, whose spec is empty: keywords
// given here replace them all.
const std = cm.StandardSQL.dialect.words;
const stdWords = (kind) => Object.keys(std).filter((w) => std[w] === kind).join(' ');
export const sqlKeywords = stdWords(std.select) + ' qualify unnest struct array offset ordinal';
export const sqlTypes = stdWords(std.varchar) + ' int64 float64 bignumeric bool string bytes json geography datetime';
const dialectOf = (functions) => cm.SQLDialect.define({
  identifierQuotes: '`',
  hashComments: true,
  keywords: sqlKeywords,
  types: sqlTypes,
  builtin: functions.join(' '),
});

// bigquerySQL is the language of a BigQuery query, its functions (names
// from builtins) colored as such.
export const bigquerySQL = (functions) => cm.sql({ dialect: dialectOf(functions), upperCaseKeywords: false });

// Databricks SQL: backtick-quoted names too, but no # comments, and Spark's
// types.
const dbxTypes = sqlTypes + ' bigint smallint tinyint long short double float decimal boolean binary void map timestamp_ntz variant';
const dbxDialectOf = (functions) => cm.SQLDialect.define({
  identifierQuotes: '`',
  keywords: sqlKeywords + ' lateral pivot unpivot try_cast',
  types: dbxTypes,
  builtin: functions.join(' '),
});

// Snowflake SQL: double-quoted identifiers, $$ strings, and Snowflake types/keywords.
const sfTypes = sqlTypes + ' number bigint smallint tinyint double float decimal boolean binary variant object array timestamp_ntz timestamp_ltz timestamp_tz geography geometry';
const sfDialectOf = (functions) => cm.SQLDialect.define({
  identifierQuotes: '"',
  doubleDollarQuotedStrings: true,
  keywords: sqlKeywords + ' lateral flatten ilike rlike iff pivot unpivot try_cast sample tablesample',
  types: sfTypes,
  builtin: functions.join(' '),
});

// warehouseSQL is the language of a query in BigQuery, Databricks, or Snowflake.
export const warehouseSQL = (wh, functions) => {
  if (wh === 'databricks') return cm.sql({ dialect: dbxDialectOf(functions), upperCaseKeywords: false });
  if (wh === 'snowflake') return cm.sql({ dialect: sfDialectOf(functions), upperCaseKeywords: false });
  return bigquerySQL(functions);
};

// builtins are the names of the functions to color: one word each, and no
// keyword or type.
export function builtins(list) {
  const taken = new Set((sqlKeywords + ' ' + sqlTypes).split(' '));
  return list.map((f) => f.name.toLowerCase()).filter((n) => /^\w+$/.test(n) && !taken.has(n));
}

// ---- the look ----

const theme = EditorView.theme({
  '&': { height: '100%', color: 'var(--fg)', backgroundColor: 'transparent', fontSize: '13px' },
  '.cm-scroller': { fontFamily: 'var(--mono)', lineHeight: 'var(--lh)', overflow: 'auto' },
  '.cm-content': { caretColor: 'var(--focus)', padding: '4px 0' },
  // Opaque, so a long line scrolled sideways slides under the line
  // numbers rather than showing through them.
  '.cm-gutters': { backgroundColor: 'var(--panel)', color: 'var(--dim)', border: 'none', userSelect: 'none', WebkitUserSelect: 'none' },
  '.cm-activeLine': { backgroundColor: 'var(--focus-glow)' },
  '.cm-activeLineGutter': { backgroundColor: 'transparent', color: 'var(--fg)' },
  '.cm-selectionBackground, &.cm-focused > .cm-scroller > .cm-selectionLayer .cm-selectionBackground': { backgroundColor: 'var(--visual) !important' },
  '.cm-cursor, .cm-dropCursor': { borderLeftColor: 'var(--focus)' },
  '.cm-fat-cursor': { backgroundColor: 'var(--focus) !important', color: 'var(--bg) !important' },
  '&:not(.cm-focused) .cm-fat-cursor': { background: 'none !important', outline: '1px solid var(--focus)', color: 'inherit !important' },
  '.cm-selectionMatch': { backgroundColor: 'var(--hit)' },
  '.cm-matchingBracket': { backgroundColor: 'var(--hit)', outline: 'none' },
  '.cm-vim-panel': { fontFamily: 'var(--mono)', padding: '2px 8px', backgroundColor: 'var(--bg-2)', color: 'var(--fg)' },
  '.cm-vim-panel input': { fontFamily: 'var(--mono)', color: 'var(--fg)', background: 'transparent', border: 'none', outline: 'none' },
  '.cm-placeholder': { color: 'var(--dim)' },
});

const highlight = cm.syntaxHighlighting(cm.HighlightStyle.define([
  { tag: tags.keyword, color: 'var(--t-kw)', fontWeight: 'var(--w-kw, inherit)' },
  { tag: [tags.function(tags.variableName), tags.function(tags.propertyName)], color: 'var(--t-fn)', fontWeight: 'var(--w-kw, inherit)' },
  { tag: tags.standard(tags.name), color: 'var(--t-builtin)', fontWeight: 'var(--w-kw, inherit)' },
  { tag: [tags.string, tags.special(tags.string)], color: 'var(--t-str)' },
  { tag: tags.number, color: 'var(--t-num)' },
  { tag: [tags.bool, tags.null, tags.atom], color: 'var(--t-const)' },
  { tag: [tags.comment, tags.lineComment, tags.blockComment], color: 'var(--t-com)', fontStyle: 'italic' },
  { tag: [tags.operator, tags.punctuation], color: 'var(--t-op)' },
  { tag: tags.propertyName, color: 'var(--t-prop)' },
  { tag: tags.special(tags.name), color: 'var(--t-var)' },
  { tag: [tags.name, tags.variableName], color: 'var(--t-name)' },
  { tag: tags.typeName, color: 'var(--t-type)' },
  // Markdown's prose (sqlx.js's markdown mode).
  { tag: tags.heading, color: 'var(--t-kw)', fontWeight: 'bold' },
  { tag: [tags.list, tags.contentSeparator], color: 'var(--t-op)' },
  { tag: tags.quote, color: 'var(--t-com)', fontStyle: 'italic' },
  { tag: tags.link, color: 'var(--t-fn)' },
  { tag: tags.url, color: 'var(--t-prop)' },
  { tag: tags.monospace, color: 'var(--t-str)' },
  { tag: tags.emphasis, fontStyle: 'italic' },
  { tag: tags.strong, fontWeight: 'bold' },
  { tag: tags.strikethrough, textDecoration: 'line-through' },
]));

// ---- keys ----

// vimOwns says whether a CodeMirror key binding is one vim keeps: a
// ctrl+letter (ctrl+v's block, ctrl+d's half page, ctrl+a's increment), or
// escape, which CodeMirror spends on collapsing a block's cursors before
// vim can leave insert mode. Its keymaps would otherwise have them first,
// the ctrl keys as emacs keys on a Mac (ctrl+v pages down, ctrl+d deletes a
// character) and as Mod keys elsewhere. The search panel keeps its escape.
const onMac = /Mac|iPhone|iPad/.test(navigator.platform);
function vimOwns(b) {
  if (b.key === 'Escape') return !b.scope;
  const key = (onMac ? b.mac : (b.win || b.linux)) || b.key || '';
  return (onMac ? /^Ctrl-[a-z]$/ : /^(Ctrl|Mod)-[a-z]$/).test(key);
}

// insertOnly keeps a default binding of enter, backspace, delete or tab
// (shift or not) to insert mode. Those keymaps come before vim's handler,
// so in normal mode enter would break the line rather than move down,
// backspace and delete would edit rather than move and x, and tab would
// indent. Outside insert mode the binding declines and vim has the key;
// tab, which vim's normal mode leaves alone, does nothing there rather
// than take focus out of the editor.
const vimPlainKey = /^(Shift-)?(Enter|Backspace|Delete|Tab)$/;
export function inserting(view) {
  const adapter = cm.getCM(view);
  const vim = adapter && adapter.state.vim;
  return !vim || vim.insertMode;
}
function insertOnly(b) {
  if (!vimPlainKey.test(b.key || '')) return b;
  const tab = /Tab$/.test(b.key);
  const only = (f) => f && ((v) => (inserting(v) ? f(v) : tab));
  return { ...b, run: only(b.run), shift: only(b.shift) };
}

// ---- vim or not ----

// The vimMode setting gives every editor vim's keys; off, they have
// CodeMirror's own, as VS Code's: the default keymap whole, and esc
// leaving the editor once nothing is left for it to close. setVimMode
// switches every editor made, at once. Vim's handler and the default
// keymap each sit in a compartment where they always were, so with vim
// on the editor is as it was before the setting.
let vimOn = vimSetting();
const vimSlot = new cm.Compartment();
const keysSlot = new cm.Compartment();
const defaultKeys = () => [...cm.defaultKeymap, ...cm.historyKeymap, ...cm.searchKeymap, cm.indentWithTab];
const vimExt = (on) => (on ? cm.vim() : []);
const keysExt = (on) => cm.keymap.of(on ? defaultKeys().filter((b) => !vimOwns(b)).map(insertOnly) : [...cursorKeys, ...defaultKeys()]);

// addCursor puts one more cursor on the line above (or below) the top (or
// bottom) one, at the column it keeps, as VS Code's add cursor above/below:
// what is typed then goes to every line. esc takes the extra cursors away.
function addCursor(view, below) {
  const sel = view.state.selection;
  const edge = sel.ranges.reduce((a, r) => ((below ? r.head > a.head : r.head < a.head) ? r : a));
  const next = view.moveVertically(edge, below);
  const line = (pos) => view.state.doc.lineAt(pos).number;
  if (line(next.head) === line(edge.head)) return true;
  view.dispatch({ selection: sel.addRange(next), scrollIntoView: true });
  return true;
}

// Columns count a tab as running to the next tab stop, so a column is the
// same place on screen on every line.
function columnAt(text, offset, tabSize) {
  let col = 0;
  for (const c of text.slice(0, offset)) col += c === '\t' ? tabSize - (col % tabSize) : 1;
  return col;
}
function offsetAt(text, column, tabSize) {
  let col = 0, offset = 0;
  for (const c of text) {
    if (col >= column) break;
    col += c === '\t' ? tabSize - (col % tabSize) : 1;
    offset += c.length;
  }
  return offset;
}

// columnSelect grows or shrinks a block of text by a line (dLine) or a
// column (dCol), as VS Code's column select keys: a range per line from the
// corner it started at to the one that moves. A line too short to reach the
// block has no range. boxes keeps each editor's corners, as the ranges alone
// don't say where a skipped line left them; any other change of the
// selection or the text starts a new block from the main range.
const boxes = new WeakMap();
function columnSelect(view, dLine, dCol) {
  const { doc, selection: sel, tabSize } = view.state;
  const corner = (pos) => {
    const line = doc.lineAt(pos);
    return { line: line.number, col: columnAt(line.text, pos - line.from, tabSize) };
  };
  let box = boxes.get(view);
  if (!box || box.doc !== doc || !box.sel.eq(sel)) box = { anchor: corner(sel.main.anchor), head: corner(sel.main.head) };
  const { anchor } = box;
  const headLine = Math.max(1, Math.min(doc.lines, box.head.line + dLine));
  const lines = [];
  for (let n = anchor.line, step = headLine < n ? -1 : 1; ; n += step) {
    const line = doc.line(n);
    lines.push({ line, width: columnAt(line.text, line.length, tabSize) });
    if (n === headLine) break;
  }
  const widest = Math.max(...lines.map((l) => l.width));
  const headCol = Math.max(0, dCol ? Math.min(widest, box.head.col + dCol) : box.head.col);
  const left = Math.min(anchor.col, headCol);
  const at = ({ from, text }, col) => from + offsetAt(text, col, tabSize);
  const Selection = sel.constructor;
  // The anchor's line always reaches the block, so there is a range.
  const ranges = lines.filter((l) => l.width >= left).map(({ line }) => Selection.range(at(line, anchor.col), at(line, headCol)));
  const next = Selection.create(ranges, ranges.length - 1);
  view.dispatch({ selection: next, scrollIntoView: true, userEvent: 'select' });
  boxes.set(view, { doc, sel: view.state.selection, anchor, head: { line: headLine, col: headCol } });
  return true;
}

// VS Code's keys: cmd+option+↑/↓ (ctrl+alt off a Mac) add a cursor, and
// with shift the arrows select a block. ctrl+shift+↑/↓ add a cursor too,
// with ctrl on a Mac as well, for the Linux desktops that keep
// ctrl+alt+arrows to themselves. Without vim only: CodeMirror's own keys
// for ctrl+shift+↑/↓ (select a page on a Mac, to the start or end of the
// file elsewhere) give way.
export const cursorKeys = [
  ...['Mod-Alt-', 'Ctrl-Shift-'].flatMap((mods) => [
    { key: mods + 'ArrowUp', run: (v) => addCursor(v, false), preventDefault: true },
    { key: mods + 'ArrowDown', run: (v) => addCursor(v, true), preventDefault: true },
  ]),
  { key: 'Shift-Mod-Alt-ArrowUp', run: (v) => columnSelect(v, -1, 0), preventDefault: true },
  { key: 'Shift-Mod-Alt-ArrowDown', run: (v) => columnSelect(v, 1, 0), preventDefault: true },
  { key: 'Shift-Mod-Alt-ArrowLeft', run: (v) => columnSelect(v, 0, -1), preventDefault: true },
  { key: 'Shift-Mod-Alt-ArrowRight', run: (v) => columnSelect(v, 0, 1), preventDefault: true },
];

// vimMode says whether the editors have vim's keys.
export const vimMode = () => vimOn;

// setVimMode gives every editor vim's keys (on) or the usual ones.
export function setVimMode(on) {
  on = !!on;
  noteVimMode(on);
  if (on === vimOn) return;
  vimOn = on;
  for (const ref of views) {
    const view = ref.deref();
    if (!view || view.destroyed) views.delete(ref);
    else applyVim(view);
  }
}

function applyVim(view) {
  view.dispatch({ effects: [vimSlot.reconfigure(vimExt(vimOn)), keysSlot.reconfigure(keysExt(vimOn))] });
  const o = owners.get(view);
  if (o && o.vimChanged) o.vimChanged(vimOn);
}

const bindingOf = (keys, key) => keys.find((b) => b.key === key && b.run);
const closeSearch = bindingOf(cm.searchKeymap, 'Escape');
const simplifySelection = bindingOf(cm.defaultKeymap, 'Escape');
const openSearch = bindingOf(cm.searchKeymap, 'Mod-f');

// openFind opens the find panel in view, as cmd+f (ctrl+f) does.
export function openFind(view) { if (openSearch) openSearch.run(view); }

// ---- stray key codes ----

// macOS names keys with no character (arrows, function keys, Home, End…)
// by Private Use Area code points (AppKit reserves U+F700–U+F7FF; U+F8FF
// is the typed Apple logo and is kept) and control keys by C0 controls
// (for example, U+001B when AppKit's NSQuotedKeystrokeBinding quotes
// Escape after ctrl+q). An input change made only of those code points is
// dropped and noted in the page log with its code points so it can never
// corrupt or autosave a file. Tab, newline, CR, pastes, drops, loaded
// files and changes containing ordinary text are kept as they are.
const strayRE = /^[\u0000-\u0008\u000b\u000c\u000e-\u001f\u007f\uf700-\uf7ff]+$/u;
export const strayText = (s) => s.length > 0 && strayRE.test(s);

export const dropStrayKeys = EditorState.transactionFilter.of((tr) => {
  if (!tr.docChanged || !tr.isUserEvent('input') || tr.isUserEvent('input.paste') || tr.isUserEvent('input.drop')) return tr;
  const keep = [], dropped = [];
  tr.changes.iterChanges((from, to, _fb, _tb, text) => {
    const s = text.toString();
    if (strayText(s)) dropped.push(s);
    else keep.push({ from, to, insert: text });
  });
  if (!dropped.length) return tr;
  note('editor dropped typed ' + dropped.map((s) => [...s].map((c) => 'U+' + c.codePointAt(0).toString(16).toUpperCase().padStart(4, '0')).join(' ')).join(', '), true);
  if (!keep.length) return [];
  const changes = tr.startState.changes(keep);
  return { changes, selection: tr.startState.selection.map(changes, 1), effects: tr.effects, scrollIntoView: tr.scrollIntoView, userEvent: tr.annotation(tr.constructor.userEvent) };
});

// In vim normal mode, Escape falls past vim and the editor's overlays
// without calling preventDefault(). Under WebKit/AppKit (Safari as well
// as xf app), an un-prevented Escape after ctrl+q triggers AppKit's
// quoted-keystroke binding and inserts literal U+001B characters.
// Consuming bare Escape at lowest precedence lets every keymap, vim mode,
// panel, card and tooltip run first, keeps CodeMirror's Esc→Tab focus
// escape hatch working, and stops the browser acting on the leftover key.
export const vimEscapeConsumed = (e) => vimOn && e.key === 'Escape' && !e.ctrlKey && !e.metaKey && !e.altKey && !e.shiftKey;

export const consumeVimEscape = Prec.lowest(EditorView.domEventHandlers({
  keydown(e, v) {
    if (!vimEscapeConsumed(e)) return false;
    if (v && typeof v.setTabFocusMode === 'function') v.setTabFocusMode(2000);
    return true;
  },
}));

// escapeOff is esc without vim: it closes the first thing open of the
// completions, the card, the mouse's hover card, the find panel and the
// extra cursors or the selection; with none, it does nothing, as VS Code's
// esc: the editor keeps the keys, and ctrl+w gives them back to the page.
function escapeOff(view) {
  if (cm.completionStatus(view.state)) { cm.closeCompletion(view); return true; }
  if (view.state.field(cardField, false)) { view.dispatch({ effects: setCard.of(null) }); return true; }
  if (view.dom.querySelector('.cm-tooltip-hover')) { view.dispatch({ effects: cm.closeHoverTooltips }); return true; }
  if (view.dom.querySelector('.cm-panel.cm-search') && closeSearch && closeSearch.run(view)) return true;
  if (simplifySelection && simplifySelection.run(view)) return true;
  const sel = view.state.selection.main;
  if (!sel.empty) { view.dispatch({ selection: { anchor: sel.head } }); return true; }
  return true;
}

// cursorLine and cursorLineNumber light the main cursor's line and its
// number, as vim's cursorline does. CodeMirror's highlightActiveLine lights
// the line of every cursor, so ctrl+v's block, a cursor per line, lit each
// of its rows end to end.
const cursorLineOf = (state) => state.doc.lineAt(state.selection.main.head).from;
const cursorLineDeco = cm.Decoration.line({ class: 'cm-activeLine' });
const cursorLine = cm.ViewPlugin.fromClass(class {
  constructor(view) { this.decorations = this.draw(view.state); }
  update(u) { if (u.docChanged || u.selectionSet) this.decorations = this.draw(u.state); }
  draw(state) { return cm.Decoration.set([cursorLineDeco.range(cursorLineOf(state))]); }
}, { decorations: (p) => p.decorations });
const cursorNumberMark = new class extends cm.GutterMarker { elementClass = 'cm-activeLineGutter'; }();
const cursorLineNumber = cm.gutterLineClass.compute(['selection'], (state) => cm.RangeSet.of([cursorNumberMark.range(cursorLineOf(state))]));

// isBlock says whether the selection is a ctrl+v block that covers text: a
// range per line.
export function isBlock(view) {
  const ranges = view.state.selection.ranges;
  return ranges.length > 1 && ranges.some((r) => !r.empty);
}

// Vim's ex commands and K are global; each goes to the editor it was typed
// in, by the options that editor was made with.
const owners = new WeakMap(); // EditorView → its options
const ownerOf = (adapter) => adapter && owners.get(adapter.cm6);
const exDefined = new Set();

// defineEx has :name (or :short) call the editor's ex[name], or say it has
// none.
function defineEx(name, short) {
  if (exDefined.has(name)) return;
  cm.Vim.defineEx(name, short, (adapter, params) => {
    const o = ownerOf(adapter);
    const f = o && o.ex && o.ex[name];
    if (f) f(params);
    else if (o && o.say) o.say('not an editor command here: ' + name);
  });
  exDefined.add(name);
}

// ---- format ----

// replaceWith turns the editor's text into text as one change, which is
// one undo step, changing only the characters that differ (the cursor
// stays where it was, as near as the new text allows).
export function replaceWith(view, text) {
  const before = view.state.doc, after = cm.Text.of(text.split('\n'));
  const changes = [];
  for (const c of cm.Chunk.build(before, after, { timeout: 500 })) {
    const inner = c.toA > c.fromA && c.toB > c.fromB ? c.changes : [];
    if (!inner.length) { changes.push({ from: c.fromA, to: c.toA, insert: after.sliceString(c.fromB, c.toB) }); continue; }
    for (const ch of inner) changes.push({ from: c.fromA + ch.fromA, to: c.fromA + ch.toA, insert: after.sliceString(c.fromB + ch.fromB, c.fromB + ch.toB) });
  }
  if (changes.length) view.dispatch({ changes });
}

let formatting = false;

// formatText sends the editor's text through call (the server's
// formatter: it answers {text, changed, note}) and puts what comes back in
// the editor, unsaved, as one undo step. Text typed meanwhile is kept: the
// answer is for the text sent. say shows the outcome, or the note when a
// part was left as it was (ADR 0024).
export async function formatText(ed, call, say) {
  if (formatting) { say('already formatting'); return false; }
  const sent = ed.doc();
  if (!sent.trim()) { say('nothing to format'); return false; }
  formatting = true;
  say('formatting…');
  try {
    const res = await call(sent);
    if (ed.doc() !== sent) { say('typed while formatting: not applied'); return false; }
    if (!res.changed) { say(res.note || 'already formatted'); return true; }
    replaceWith(ed.view, res.text);
    say(res.note ? res.note + ' (' + undoesWith() + ' undoes it)' : 'formatted: ' + undoesWith() + ' undoes it');
    return true;
  } catch (e) {
    say(e.message);
    return false;
  } finally {
    formatting = false;
  }
}

// ---- go to definition ----

// firstUse moves to the first use of the word under the cursor.
function firstUse(view) {
  const word = view.state.wordAt(view.state.selection.main.head);
  if (!word) return;
  const m = new RegExp('\\b' + view.state.sliceDoc(word.from, word.to) + '\\b').exec(view.state.doc.toString());
  if (m) jumpWithin(view, m.index);
}

// makeJumpList is a per-adapter vim jump list (100 entries, as vim's).
// Vim's built-in jumpList is one global ring buffer whose bookmarks hold
// an adapter + offset: replacing a view's state (restore() on a scratch
// tab switch) or toggling vimMode creates a new adapter on the same view,
// leaving old bookmarks detached from onChange while still reading the
// view's new, shorter doc — so bookmark.find() -> doc.lineAt(offset)
// throws RangeError and breaks every toJumplist motion (gg, G, }, {, /,
// %, H, M, L) from then on. Keeping one list per adapter isolates each
// editor and tab state and drops stale bookmarks cleanly.
function makeJumpList() {
  const max = 100;
  const buf = new Array(max);
  let cur = -1, head = 0, tail = 0;
  const same = (a, b) => !!a && !!b && a.line === b.line && a.ch === b.ch;
  const posOf = (mark, adapter) => {
    if (!mark || (mark.cm && mark.cm !== adapter)) return null;
    try { return mark.find(); } catch { return null; }
  };
  const push = (adapter, pos) => {
    const slot = ++cur % max;
    if (buf[slot]) buf[slot].clear();
    buf[slot] = adapter.setBookmark(pos);
  };
  return {
    add(adapter, from, to) {
      const prev = cur >= 0 ? posOf(buf[cur % max], adapter) : null;
      if (!prev || !same(prev, from)) push(adapter, from);
      push(adapter, to);
      head = cur;
      tail = Math.max(0, cur - max + 1);
    },
    move(adapter, offset) {
      if (cur < 0) return undefined;
      cur = Math.max(tail, Math.min(head, cur + offset));
      let pos = posOf(buf[cur % max], adapter);
      if (!pos) {
        const dir = offset > 0 ? 1 : -1;
        const here = adapter.getCursor();
        while (dir > 0 ? cur < head : cur > tail) {
          cur += dir;
          const p = posOf(buf[cur % max], adapter);
          if (p && !same(here, p)) { pos = p; break; }
        }
      }
      return pos ? { find: () => pos } : undefined;
    },
    find(adapter, offset) {
      const saved = cur;
      const hit = this.move(adapter, offset);
      cur = saved;
      return hit ? hit.find() : undefined;
    },
    clear() {
      for (let i = 0; i < max; i++) {
        if (buf[i]) { buf[i].clear(); buf[i] = undefined; }
      }
      cur = -1; head = 0; tail = 0;
    },
  };
}

// Vim keeps one jump list (G, gg, }, {, /, n, %, gd), which ctrl+o and
// ctrl+i walk. An editor whose jumps go further than its own text (the
// source pane's, from file to file) passes its own as opts.jumps, with
// vim's calls: add(adapter, from, to) records a jump between two of the
// editor's positions, move(adapter, n) steps n entries and answers the
// one there ({find() → position}) or nothing (it went elsewhere), and
// find(adapter, n) peeks without moving. Every other adapter gets its
// own isolated jump list via adapterJumps.
const adapterJumps = new WeakMap();
let jumpsInstalled = false;
export function installJumps() {
  if (jumpsInstalled) return;
  jumpsInstalled = true;
  const g = cm.Vim.getVimGlobalState_();
  const listFor = (adapter) => {
    const o = ownerOf(adapter);
    if (o && o.jumps) return o.jumps;
    let list = adapterJumps.get(adapter);
    if (!list) { list = makeJumpList(); adapterJumps.set(adapter, list); }
    return list;
  };
  g.jumpList = {
    cachedCursor: undefined,
    add: (a, from, to) => listFor(a).add(a, from, to),
    move: (a, n) => listFor(a).move(a, n),
    find: (a, n) => listFor(a).find(a, n),
  };
}

// jumpWithin moves the cursor to pos, remembered in vim's jump list so
// ctrl+o comes back. Without vim the editor's own jump list, where it has
// one, remembers it (jumps.addAt, with the two offsets).
export function jumpWithin(view, pos) {
  const adapter = cm.getCM(view);
  if (!adapter) {
    const from = view.state.selection.main.head;
    view.dispatch({ selection: { anchor: pos }, effects: EditorView.scrollIntoView(pos, { y: 'center' }) });
    const o = owners.get(view);
    if (o && o.jumps && o.jumps.addAt) o.jumps.addAt(from, pos);
    return;
  }
  const from = adapter.getCursor();
  view.dispatch({ selection: { anchor: pos }, effects: EditorView.scrollIntoView(pos, { y: 'center' }) });
  cm.Vim.getVimGlobalState_().jumpList.add(adapter, from, adapter.getCursor());
}

// ---- the card at the cursor ----

// showCard shows build()'s element in a card at pos until the cursor
// moves, the text changes or escape: what ]e says of an error, ]g of a
// change.
const setCard = cm.StateEffect.define();
const cardField = cm.StateField.define({
  create: () => null,
  update(v, tr) {
    for (const e of tr.effects) if (e.is(setCard)) return e.value;
    return v && (tr.docChanged || tr.selection) ? null : v;
  },
  provide: (f) => cm.showTooltip.compute([f], (state) => {
    const v = state.field(f);
    return v ? { pos: v.pos, above: false, create: () => ({ dom: v.build() }) } : null;
  }),
});

export function showCard(view, pos, build) {
  // After vim has put its cursor down, which would close a card set with it.
  setTimeout(() => view.dispatch({ effects: setCard.of({ pos, build }) }), 0);
}

// cardOf is a card's element: its lines (each [class, text]) and a dim
// line below them.
export function cardOf(lines, meta) {
  const root = document.createElement('div');
  root.className = 'cm-card';
  for (const [cls, text] of lines) {
    const row = document.createElement('div');
    row.className = cls;
    row.textContent = text;
    root.append(row);
  }
  const m = document.createElement('div');
  m.className = 'cm-card-meta';
  m.textContent = meta;
  root.append(m);
  return root;
}

// ---- jumping between errors ----

// The next and previous error (]e and [e) wrap at the ends, as
// vim.diagnostic.goto_next does, and show its message in a card.
export function jumpToError(view, dir, say) {
  const list = [];
  cm.forEachDiagnostic(view.state, (d, from, to) => list.push({ ...d, from, to }));
  if (!list.length) { if (say) say('no errors'); return; }
  list.sort((a, b) => a.from - b.from);
  const head = view.state.selection.main.head;
  let i = dir > 0 ? list.findIndex((d) => d.from > head) : list.findLastIndex((d) => d.from < head);
  if (i < 0) i = dir > 0 ? 0 : list.length - 1;
  const d = list[i];
  view.dispatch({ selection: { anchor: d.from }, scrollIntoView: true });
  showCard(view, d.from, () => diagnosticCard(view, [d], { index: i + 1, total: list.length, close: () => view.dispatch({ effects: setCard.of(null) }) }));
}

// ---- gx: open web link under cursor ----

const urlTrail = /[.,;:!?'"`*~]$/;
const bracketPairs = { ')': '(', ']': '[', '}': '{' };
const bareURLRE = /^(?:https?:\/\/|www\.[A-Za-z0-9-]+(?:\.[A-Za-z0-9-]+)+)/i;
const bareStopRE = /[\s<>"'`]/;
const beforeWWW = /[A-Za-z0-9_./:@-]/;
const refDefRE = /^[ ]{0,3}\[([^\]]+)\]:[ \t]*(?:<([^>\n]+)>|([^\s]+))/;
const normRef = (s) => s.trim().replace(/\s+/g, ' ').toLowerCase();

function countChar(s, ch) {
  let n = 0;
  for (let i = 0; i < s.length; i++) if (s[i] === ch) n++;
  return n;
}

function cleanURL(raw) {
  let s = raw;
  while (s.length) {
    const last = s[s.length - 1];
    if (urlTrail.test(s)) { s = s.slice(0, -1); continue; }
    const open = bracketPairs[last];
    if (open && countChar(s, last) > countChar(s, open)) { s = s.slice(0, -1); continue; }
    break;
  }
  if (!s) return null;
  const www = /^www\./i.test(s);
  const full = (www ? 'https://' + s : s).replace(/^https?:/i, (m) => m.toLowerCase());
  if (!/^https?:\/\//.test(full)) return null;
  try {
    const u = new URL(full);
    if ((u.protocol !== 'http:' && u.protocol !== 'https:') || !u.hostname || !/[^.]/.test(u.hostname)) return null;
    if (www && (u.hostname.match(/\./g) || []).length < 2) return null;
    return { url: full, len: s.length };
  } catch {
    return null;
  }
}

function findBracketEnd(text, open) {
  let depth = 0;
  for (let i = open; i < text.length; i++) {
    if (text[i] === '\\' && i + 1 < text.length) { i++; continue; }
    if (text[i] === '[') depth++;
    else if (text[i] === ']') {
      depth--;
      if (depth === 0) return i;
    }
  }
  return -1;
}

function parseMarkdownTarget(text, openParen) {
  let i = openParen + 1;
  while (i < text.length && (text[i] === ' ' || text[i] === '\t')) i++;
  if (i >= text.length) return null;
  let dest = '';
  if (text[i] === '<') {
    const gt = text.indexOf('>', i + 1);
    if (gt < 0) return null;
    dest = text.slice(i + 1, gt);
    i = gt + 1;
  } else {
    const start = i;
    let depth = 0;
    while (i < text.length && !/\s/.test(text[i])) {
      if (text[i] === '\\' && i + 1 < text.length) { i += 2; continue; }
      if (text[i] === '(') depth++;
      else if (text[i] === ')') {
        if (depth === 0) break;
        depth--;
      }
      i++;
    }
    dest = text.slice(start, i);
  }
  if (!dest) return null;
  while (i < text.length && (text[i] === ' ' || text[i] === '\t')) i++;
  if (i < text.length && (text[i] === '"' || text[i] === "'" || text[i] === '(')) {
    const closeQ = text[i] === '(' ? ')' : text[i];
    i++;
    while (i < text.length && text[i] !== closeQ) {
      if (text[i] === '\\' && i + 1 < text.length) i++;
      i++;
    }
    if (i >= text.length) return null;
    i++;
    while (i < text.length && (text[i] === ' ' || text[i] === '\t')) i++;
  }
  if (text[i] !== ')') return null;
  return { dest, end: i };
}

function refDefsOf(doc) {
  const defs = new Map();
  if (!doc) return defs;
  const add = (line) => {
    const m = refDefRE.exec(line);
    if (!m) return;
    const key = normRef(m[1]);
    if (key && !defs.has(key)) defs.set(key, m[2] || m[3]);
  };
  if (typeof doc === 'string') {
    for (const l of doc.split('\n')) add(l);
  } else if (typeof doc.iterLines === 'function') {
    for (const it = doc.iterLines(); !it.next().done;) add(it.value);
  }
  return defs;
}

function findLinks(text, doc) {
  const links = [];
  let defs = null;
  const lookupRef = (label) => {
    const k = normRef(label);
    if (!k) return null;
    if (!defs) defs = refDefsOf(doc);
    return defs.get(k) || null;
  };
  for (let i = 0; i < text.length;) {
    if (text[i] === '[' || (text[i] === '!' && text[i + 1] === '[')) {
      const open = text[i] === '!' ? i + 1 : i;
      const close = findBracketEnd(text, open);
      if (close > open) {
        if (text[close + 1] === '(') {
          const target = parseMarkdownTarget(text, close + 1);
          if (target) {
            const c = cleanURL(target.dest);
            if (c) links.push({ from: i, to: target.end + 1, url: c.url });
            i = target.end + 1;
            continue;
          }
        } else if (text[close + 1] === '[') {
          const refEnd = findBracketEnd(text, close + 1);
          if (refEnd > close + 1) {
            const label = text.slice(close + 2, refEnd) || text.slice(open + 1, close);
            const def = lookupRef(label);
            const c = def && cleanURL(def);
            if (c) {
              links.push({ from: i, to: refEnd + 1, url: c.url });
              i = refEnd + 1;
              continue;
            }
          }
        } else if (text[close + 1] !== ':') {
          const def = lookupRef(text.slice(open + 1, close));
          const c = def && cleanURL(def);
          if (c) {
            links.push({ from: i, to: close + 1, url: c.url });
            i = close + 1;
            continue;
          }
        }
      }
      i++;
      continue;
    }
    const rest = text.slice(i);
    if (bareURLRE.test(rest) && (!/^www\./i.test(rest) || i === 0 || !beforeWWW.test(text[i - 1]))) {
      let end = i;
      while (end < text.length && !bareStopRE.test(text[end])) end++;
      const c = cleanURL(text.slice(i, end));
      if (c) links.push({ from: i, to: i + c.len, url: c.url });
      i = end;
      continue;
    }
    i++;
  }
  return links;
}

// urlAt is the web link in text under col, or the first after it on the
// line (including Markdown inline and reference links); null with none.
export function urlAt(text, col, doc) {
  const links = findLinks(text, doc);
  for (const l of links) {
    if (col >= l.from && col < l.to) return l.url;
  }
  for (const l of links) {
    if (l.from > col) return l.url;
  }
  return null;
}

// urlInText is the first web link in text (e.g. a visual selection), or null.
export function urlInText(text, doc) {
  for (const line of text.split('\n')) {
    const u = urlAt(line, 0, doc);
    if (u) return u;
  }
  return null;
}

// openLinkAtCursor opens the web link under the cursor (or in the selection
// when visual is true, or when visual is omitted and text is selected).
export function openLinkAtCursor(view, sayFn, openFn, visual) {
  const sel = view.state.selection.main;
  const doc = view.state.doc;
  const useSel = visual === true || (visual === undefined && !sel.empty);
  const url = useSel
    ? urlInText(view.state.sliceDoc(sel.from, sel.to), doc)
    : (() => {
      const line = doc.lineAt(sel.head);
      return urlAt(line.text, sel.head - line.from, doc);
    })();
  if (!url) {
    if (sayFn) sayFn(useSel ? 'no link in the selection' : 'no link under the cursor');
    return null;
  }
  (openFn || openWebLink)(url);
  if (sayFn) sayFn('opening ' + url);
  return url;
}

// ---- xf's vim keys ----

// The commands xf adds to vim's normal mode, by the config key that names
// their keys (config.VimKeys in Go, where the defaults are too: these are
// the keys until the page has the server's). setVimKeys maps them; the
// settings page's Vim tab changes them.
const vimCommands = {
  vimNextHunk: { keys: ']g', run: (a, o) => (o && o.hunk ? o.hunk(a.cm6, 1) : say(o, 'no git changes here')) },
  vimPrevHunk: { keys: '[g', run: (a, o) => (o && o.hunk ? o.hunk(a.cm6, -1) : say(o, 'no git changes here')) },
  vimUndoHunk: { keys: 'guh', run: (a, o) => (o && o.undoHunk ? o.undoHunk(a.cm6) : say(o, 'no git changes here')) },
  vimStageHunk: { keys: 'gsh', run: (a, o) => (o && o.stageHunk ? o.stageHunk(a.cm6) : say(o, 'no git changes here to stage')) },
  vimNextError: { keys: ']e', run: (a, o) => jumpToError(a.cm6, 1, o && o.say) },
  vimPrevError: { keys: '[e', run: (a, o) => jumpToError(a.cm6, -1, o && o.say) },
  // The documentation of what is under the cursor, as in an editor with a
  // language server.
  vimHover: { keys: 'K', run: (a, o) => { if (o && o.hover) o.hover(a.cm6); } },
  // Where what is under the cursor is defined; an editor that can't ask
  // a language server goes to the first use of the word, as vim's own gd
  // does.
  vimDefinition: { keys: 'gd', run: (a, o) => (o && o.definition ? o.definition(a.cm6) : firstUse(a.cm6)) },
  // Everywhere the project refers to the table of the ref under the
  // cursor (peek-refs.js), on the keys Neovim has for a language server's.
  vimReferences: { keys: 'grr', run: (a, o) => (o && o.references ? o.references(a.cm6) : say(o, 'no references here')) },
  // The editor's context menu at the cursor, as a right-click opens it
  // at the pointer (the source pane's: source-menu.js).
  vimMenu: { keys: 'gm', run: (a, o) => (o && o.menu ? o.menu(a.cm6) : say(o, 'no menu here')) },
  // The source pane's buffers, the files it has shown: the previous and
  // next one, and their list (buffers.js).
  vimBufferPrev: { keys: '<leader>[', run: (a, o) => (o && o.buffer ? o.buffer(-1) : say(o, 'no buffers here')) },
  vimBufferNext: { keys: '<leader>]', run: (a, o) => (o && o.buffer ? o.buffer(1) : say(o, 'no buffers here')) },
  vimBuffers: { keys: '<leader>b', run: (a, o) => (o && o.buffers ? o.buffers() : say(o, 'no buffers here')) },
  // :bd, the buffer shown out of the list.
  vimBufferDelete: { keys: '<leader>x', run: (a, o) => (o && o.bufferDelete ? o.bufferDelete() : say(o, 'no buffers here')) },
  // The palette's file finder, as cmd+p (ctrl+p off a Mac) opens it.
  vimFiles: { keys: '<leader>f', run: (a, o) => (o && o.files ? o.files() : say(o, 'no files here')) },
  // The file tree (tree.js), as cmd+b (ctrl+b off a Mac) toggles it.
  vimFileTree: { keys: '<leader>nt', run: (a, o) => (o && o.fileTree ? o.fileTree() : say(o, 'no file tree here')) },
  // Format the file's SQL and config block (ADR 0024): :format, with a key
  // only when one is set; no keys, no mapping.
  vimFormat: { keys: '', run: (a, o) => (o && o.format ? o.format() : say(o, 'nothing to format here')) },
};
// <leader> in a command's keys is vimLeader's keys, as vim's mapleader.
const leaderDefault = '<Space>';
const leaderRE = /<leader>/gi;
const hasLeader = /<leader>/i;
const say = (o, msg) => { if (o && o.say) o.say(msg); };

let vimDefined = false;
const vimMapped = {}; // config key → the keys mapped now

// Vim runs a key's own command at once, though longer keys start with
// it, so while a command uses the leader, vim's own mapping of the leader
// goes: <Space>'s l, in normal mode (visual mode keeps it). Another
// leader's own mapping, a comma's say, comes back on a reload.
let leaderTaken = null;
function takeLeader(leader) {
  if (leaderTaken === leader) return;
  if (leaderTaken === '<Space>') { cm.Vim.unmap('<Space>', 'visual'); cm.Vim.noremap('<Space>', 'l'); }
  leaderTaken = leader;
  if (!leader) return;
  cm.Vim.unmap(leader); // the keymap's own, which has no mode
  if (leader === '<Space>') cm.Vim.noremap('<Space>', 'l', 'visual');
}

// setVimKeys maps each command to keys[name], or with none to its
// default, <leader> written out as keys.vimLeader.
export function setVimKeys(keys) {
  if (!vimDefined) {
    vimDefined = true;
    for (const [name, c] of Object.entries(vimCommands)) {
      cm.Vim.defineAction('xf:' + name, (adapter) => c.run(adapter, ownerOf(adapter)));
    }
    // ctrl+^ is vim's alternate file: the editor's altFile, where it has
    // files to go between (the source pane).
    cm.Vim.defineAction('xf:altFile', (adapter) => {
      const o = ownerOf(adapter);
      if (o && o.altFile) o.altFile(); else say(o, 'no alternate file');
    });
    for (const k of ['<C-^>', '<C-6>']) cm.Vim.mapCommand(k, 'action', 'xf:altFile', {}, { context: 'normal' });
    // gf is vim's go to the file named under the cursor, gF at the line
    // written after it: the editor's goToFile, where it has files.
    cm.Vim.defineAction('xf:goToFile', (adapter, args) => {
      const o = ownerOf(adapter);
      if (o && o.goToFile) o.goToFile(adapter.cm6, !!(args && args.line)); else say(o, 'no files here');
    });
    cm.Vim.mapCommand('gf', 'action', 'xf:goToFile', {}, { context: 'normal' });
    cm.Vim.mapCommand('gF', 'action', 'xf:goToFile', { line: true }, { context: 'normal' });
    // gx opens the web link under the cursor (or after it on the line, or
    // the visual selection's) in the browser, as vim's gx does.
    cm.Vim.defineAction('xf:openLink', (adapter, args) => {
      const o = ownerOf(adapter);
      const visual = !!(args && args.visual);
      openLinkAtCursor(adapter.cm6, o && o.say, o && o.openLink, visual);
      if (visual) cm.Vim.exitVisualMode(adapter);
    });
    cm.Vim.mapCommand('gx', 'action', 'xf:openLink', {}, { context: 'normal' });
    cm.Vim.mapCommand('gx', 'action', 'xf:openLink', { visual: true }, { context: 'visual' });
    // gc comments out the lines a motion covers, or the visual selection's,
    // or brings them back in, as vim-commentary's: gcc the line, 3gcc
    // three, gcip the paragraph, . again (comment.js).
    cm.Vim.defineOperator('xf:comment', (adapter, args, ranges) => {
      let from = Infinity, to = -1;
      for (const r of ranges) {
        const [a, b] = r.anchor.line < r.head.line || (r.anchor.line === r.head.line && r.anchor.ch <= r.head.ch) ? [r.anchor, r.head] : [r.head, r.anchor];
        from = Math.min(from, a.line);
        // An end at the start of a line, as a linewise motion's, leaves that line out.
        to = Math.max(to, b.ch === 0 && b.line > a.line ? b.line - 1 : b.line);
      }
      const ch = toggleRange(adapter.cm6, from + 1, to + 1);
      return { line: from, ch: ch ?? ranges[0].anchor.ch };
    });
    cm.Vim.mapCommand('gc', 'operator', 'xf:comment', {}, {});
  }
  const leader = (keys && keys.vimLeader) || leaderDefault;
  const want = (name) => ((keys && keys[name]) || vimCommands[name].keys).replace(leaderRE, leader);
  const changed = Object.keys(vimCommands).filter((name) => (vimMapped[name] || '') !== want(name));
  // Every old mapping goes first, so two commands can swap keys.
  for (const name of changed) if (vimMapped[name]) cm.Vim.unmap(vimMapped[name], 'normal');
  for (const name of changed) {
    if (want(name)) cm.Vim.mapCommand(want(name), 'action', 'xf:' + name, {}, { context: 'normal' });
    vimMapped[name] = want(name);
  }
  const usesLeader = Object.keys(vimCommands).some((name) => hasLeader.test((keys && keys[name]) || vimCommands[name].keys));
  takeLeader(usesLeader ? leader : null);
}

// vimKey is the keys of a command, for the help and the menus; without
// vim, none.
export const vimKey = (name) => (vimOn ? vimMapped[name] || vimCommands[name].keys : '');

// ---- holding keys back for a mapping ----

// Vim runs a command as soon as the keys typed are one, so a mapping that
// begins with another command's keys would never run: guh would be gu
// (lowercase) then h. As vim's timeoutlen does, keys typed in normal mode
// that begin one of these commands' keys are held back until they make
// them, or until the next key or a second shows they don't; vim then has
// them, so gu{motion} still lowercases.
const holdMs = 1000;
const tokens = (keys) => keys.match(/<[^>]+>|./gsu) || [];
let holdInstalled = false;

export function installHold() {
  if (holdInstalled) return;
  holdInstalled = true;
  const Vim = cm.Vim;
  const pass = Vim.multiSelectHandleKey.bind(Vim);
  let held = [], heldBy = null, timer = 0;
  const release = () => {
    clearTimeout(timer);
    const keys = held, adapter = heldBy;
    held = [];
    heldBy = null;
    for (const k of keys) pass(adapter, k, 'user');
  };
  Vim.multiSelectHandleKey = (adapter, key, origin) => {
    if (held.length && heldBy !== adapter) release();
    const vim = adapter.state.vim;
    const st = vim && vim.inputState;
    const idle = st && !vim.insertMode && !vim.visualMode && !st.keyBuffer.length && !st.operator && !st.registerName;
    if (origin !== 'user' || (!held.length && !idle)) return pass(adapter, key, origin);
    const typed = [...held, key];
    let begins = false;
    for (const [name, keys] of Object.entries(vimMapped)) {
      const want = tokens(keys);
      if (want.length < 2 || want.length < typed.length || typed.some((k, i) => k !== want[i])) continue;
      if (want.length > typed.length) { begins = true; continue; }
      clearTimeout(timer);
      held = [];
      heldBy = null;
      vim.status = '';
      vimCommands[name].run(adapter, ownerOf(adapter));
      return true;
    }
    if (begins) {
      held = typed;
      heldBy = adapter;
      clearTimeout(timer);
      timer = setTimeout(release, holdMs);
      return true;
    }
    held = typed.slice(0, -1);
    release();
    return pass(adapter, key, origin);
  };
}

// ---- the system clipboard ----

// Yanks, deletes and changes to the unnamed register also go to the system
// clipboard, and p and P paste from it, as vim's clipboard=unnamedplus
// does. The clipboard keeps only text: when it still holds what vim last
// put there, p pastes the register itself, which knows whether that was
// whole lines or a block. For a local browser (not --allow-host), xf web
// serves /api/clipboard so p, P and Paste read this machine's clipboard
// directly without a browser clipboard-read permission prompt; remotely,
// or if /api/clipboard fails, it falls back to navigator.clipboard and
// then vim's register.
let clipboardShared = false;
let localClipboard = false;

export function setLocalClipboard(on) { localClipboard = !!on; }

async function readSystemClipboard() {
  if (localClipboard && typeof fetch === 'function') {
    try {
      const r = await fetch('/api/clipboard', { credentials: 'same-origin' });
      if (r.ok) {
        const d = await r.json();
        return { ok: true, text: typeof d.text === 'string' ? d.text : '' };
      }
    } catch {}
  }
  const c = navigator.clipboard;
  if (c && typeof c.readText === 'function') {
    try {
      return { ok: true, text: await c.readText() };
    } catch {}
  }
  return { ok: false, text: '' };
}

function writeSystemClipboard(text) {
  const local = () => {
    if (!localClipboard || typeof fetch !== 'function') return;
    fetch('/api/clipboard', { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ text }), credentials: 'same-origin' }).catch(() => {});
  };
  const c = navigator.clipboard;
  if (c && typeof c.writeText === 'function') {
    c.writeText(text).catch(local);
  } else {
    local();
  }
}

export function shareClipboard() {
  if (clipboardShared) return;
  clipboardShared = true;
  const Vim = cm.Vim;
  const rc = Vim.getRegisterController();

  const push = rc.pushText.bind(rc);
  rc.pushText = (name, operator, text, linewise, blockwise) => {
    push(name, operator, text, linewise, blockwise);
    if (name && name !== '"' && rc.isValidRegister(name)) return; // "a, "_, and "+ (which writes itself)
    writeSystemClipboard(rc.unnamedRegister.toString());
  };

  Vim.defineAction('paste', function (cmAdapter, args, vim) {
    if (cmAdapter.cm6 && cmAdapter.cm6.state.readOnly) return;
    const register = rc.getRegister(args.registerName);
    const unnamed = !args.registerName || args.registerName === '"';
    const syncClip = unnamed || args.registerName === '+';
    const run = (text, shape) => {
      if (cmAdapter.cm6 && (cmAdapter.cm6.destroyed || cmAdapter.cm6.state.readOnly)) return;
      const wasVisual = !!vim.visualMode;
      const prevUnnamed = { text: rc.unnamedRegister.toString(), linewise: !!rc.unnamedRegister.linewise, blockwise: !!rc.unnamedRegister.blockwise };
      // Run inside a vim operation so async clipboard pastes keep their own
      // undo step, scroll into view, and don't trigger external-selection
      // handling mid-paste (such as visual-block replacement).
      cmAdapter.operation(() => {
        if (cmAdapter.curOp) cmAdapter.curOp.isVimOp = true;
        this.continuePaste(cmAdapter, args, vim, text, shape);
      });
      if (text) {
        if (wasVisual && !args.after) {
          // Visual P keeps the register (Neovim's :h v_P) instead of
          // overwriting it with the replaced selection.
          if (syncClip) rc.unnamedRegister.setText(text, !!shape.linewise, !!shape.blockwise);
          else rc.unnamedRegister.setText(prevUnnamed.text, prevUnnamed.linewise, prevUnnamed.blockwise);
        } else if (!wasVisual && syncClip) {
          // Sync unnamed register so dot repeat (.) pastes what we just pasted.
          rc.unnamedRegister.setText(text, !!shape.linewise, !!shape.blockwise);
        }
      }
      if (cmAdapter.signal) cmAdapter.signal('vim-command-done');
    };
    const own = () => run(register.toString(), register);
    // A macro's or dot-repeat's keys run synchronously, so its pastes can't wait.
    if (!syncClip || Vim.getVimGlobalState_().macroModeState.isPlaying) { own(); return; }
    readSystemClipboard().then((res) => {
      if (!res.ok) {
        if (register.toString()) { own(); return; }
        say(ownerOf(cmAdapter), 'clipboard read blocked by the browser: use ' + (onMac ? '⌘v' : 'ctrl+v') + ' or allow clipboard permission');
        return;
      }
      const text = res.text.replace(/\r\n?/g, '\n');
      if (text === register.toString()) { own(); return; }
      // Text from elsewhere that ends a line pastes as lines, as in vim.
      const shape = { linewise: text.endsWith('\n'), blockwise: false };
      run(text, shape);
    });
  });
}

// clipCopy puts the text from..to in the unnamed register, and so on the
// clipboard, as y does (d with cut, which takes it out too).
export function clipCopy(view, from, to, cut) {
  const text = view.state.sliceDoc(from, to);
  cm.Vim.getRegisterController().pushText('"', cut ? 'delete' : 'yank', text, false, false);
  if (cut) view.dispatch({ changes: { from, to }, selection: { anchor: from }, userEvent: 'delete.cut' });
  return text;
}

// clipText is what a paste puts in: the clipboard's text, or the unnamed
// register's where no clipboard is reachable.
export async function clipText() {
  const res = await readSystemClipboard();
  if (res.ok) return res.text.replace(/\r\n?/g, '\n');
  return cm.Vim.getRegisterController().getRegister('"').toString();
}

// ---- the error lens & diagnostic card ----

const errPrefixRE = /^([A-Za-z]*Error):\s*(.+)$/;
const missingCommaRE = /\bUnexpected (?:identifier|string|number|token)\b/i;
const valueEndRE = /(?:["'`\]})]|\b(?:true|false|null|\d+|[A-Za-z_$][\w$]*))$/;
const contEndRE = /(?:[,;{[(?:+]|=>|&&|\|\|)$/;

// lensSummary turns any diagnostic message into a clean single-line summary:
// first non-empty line, BigQuery's trailing "at [L:C]" dropped, whitespace
// collapsed so the inline pill never wraps or stretches a line's height.
export function lensSummary(message) {
  const first = String(message || '').split(/\r?\n/).find((l) => l.trim()) || '';
  return first.replace(/\s*at \[\d+:\d+\]\s*$/, '').replace(/\s+/g, ' ').trim();
}

// splitDiagnostic splits "SyntaxError: Unexpected identifier" into its badge
// label and body, falling back to a source- or severity-derived badge.
export function splitDiagnostic(message, source, severity) {
  const clean = lensSummary(message);
  const m = errPrefixRE.exec(clean);
  if (m) return { badge: m[1], body: m[2] };
  const s = String(source || '').toLowerCase();
  if (s.includes('bigquery')) return { badge: 'BigQuery', body: clean };
  if (s === 'pyrefly') return { badge: 'Python', body: clean };
  if (s === 'xf config') return { badge: 'Config', body: clean };
  if (s === 'dbt yaml' || s === 'workflow_settings') return { badge: 'YAML', body: clean };
  if (s.includes('compile')) return { badge: 'Compile', body: clean };
  return { badge: severity === 'warning' ? 'Warning' : 'Error', body: clean };
}

// diagnosticHint suggests a likely cause on the line above when JS/SQLX hits
// an unexpected token right after a line that looks like a missing comma.
export function diagnosticHint(doc, from, message) {
  if (!doc || !missingCommaRE.test(message || '')) return '';
  const line = doc.lineAt(Math.min(Math.max(from, 0), doc.length));
  for (let n = line.number - 1; n >= Math.max(1, line.number - 3); n--) {
    const prev = doc.line(n).text.replace(/\/\/.*$/, '').trimEnd();
    if (!prev) continue;
    if (!contEndRE.test(prev) && valueEndRE.test(prev)) {
      return `Line ${n} may be missing a trailing comma.`;
    }
    break;
  }
  return '';
}

// diagnosticCard builds the rich hover / click card for one or more
// diagnostics on a line: badge, source + Ln:Col, copy/close buttons, message,
// optional contextual hint, BigQuery quick fix, and collapsible raw stack.
export function diagnosticCard(view, items, opts = {}) {
  const doc = view.state.doc;
  const first = items[0];
  const warning = first.severity === 'warning';
  const line = doc.lineAt(Math.min(Math.max(first.from, 0), doc.length));
  const col = first.from - line.from + 1;
  const { badge } = splitDiagnostic(first.message, first.source, first.severity);

  const root = document.createElement('div');
  root.className = 'cm-dcard' + (warning ? ' cm-dcard-warn' : '');

  const head = document.createElement('div');
  head.className = 'cm-dcard-head';

  const left = document.createElement('div');
  left.className = 'cm-dcard-left';
  const badgeEl = document.createElement('span');
  badgeEl.className = 'cm-dcard-badge';
  badgeEl.textContent = badge;
  const meta = document.createElement('span');
  meta.className = 'cm-dcard-meta';
  const bits = [];
  if (first.source) bits.push(first.source);
  bits.push(`Ln ${line.number}:${col}`);
  if (opts.index && opts.total > 1) bits.push(`${opts.index} of ${opts.total}`);
  else if (items.length > 1) bits.push(`${items.length} issues`);
  meta.textContent = bits.join(' · ');
  left.append(badgeEl, meta);

  const actions = document.createElement('div');
  actions.className = 'cm-dcard-actions';
  const copyBtn = document.createElement('button');
  copyBtn.type = 'button';
  copyBtn.className = 'cm-dcard-btn';
  copyBtn.textContent = 'copy';
  copyBtn.onmousedown = (e) => e.preventDefault();
  copyBtn.onclick = () => {
    const text = items.map((d) => {
      const headLine = lensSummary(d.message);
      const raw = d.detail || (d.full && d.full !== d.message ? d.full : '');
      return raw ? `${headLine}\n${raw}` : headLine;
    }).join('\n\n');
    writeSystemClipboard(text);
    copyBtn.textContent = 'copied';
    setTimeout(() => { copyBtn.textContent = 'copy'; }, 1400);
  };
  actions.append(copyBtn);

  if (opts.close) {
    const closeBtn = document.createElement('button');
    closeBtn.type = 'button';
    closeBtn.className = 'cm-dcard-btn cm-dcard-close';
    closeBtn.textContent = '×';
    closeBtn.setAttribute('aria-label', 'Close');
    closeBtn.onmousedown = (e) => e.preventDefault();
    closeBtn.onclick = () => opts.close();
    actions.append(closeBtn);
  }
  head.append(left, actions);
  root.append(head);

  const body = document.createElement('div');
  body.className = 'cm-dcard-body';

  for (let idx = 0; idx < items.length; idx++) {
    const d = items[idx];
    const entry = document.createElement('div');
    entry.className = 'cm-dcard-item' + (d.severity === 'warning' ? ' is-warn' : '');

    const msg = document.createElement('div');
    msg.className = 'cm-dcard-msg';
    msg.textContent = lensSummary(d.message);
    entry.append(msg);

    const hint = diagnosticHint(doc, d.from, d.message);
    if (hint) {
      const hintEl = document.createElement('div');
      hintEl.className = 'cm-dcard-hint';
      hintEl.textContent = 'hint: ' + hint;
      entry.append(hintEl);
    }

    const raw = d.detail || (d.full && d.full !== d.message ? d.full : '');
    const canFix = !!(d.fix && !view.state.readOnly);
    if (canFix || raw) {
      const foot = document.createElement('div');
      foot.className = 'cm-dcard-foot';
      if (canFix) {
        const fixBtn = document.createElement('button');
        fixBtn.type = 'button';
        fixBtn.className = 'cm-dcard-fix';
        fixBtn.textContent = 'Replace with ' + d.fix;
        fixBtn.onmousedown = (e) => e.preventDefault();
        fixBtn.onclick = () => {
          let from = Math.min(Math.max(d.from, 0), view.state.doc.length);
          let to = Math.min(Math.max(d.to, from), view.state.doc.length);
          cm.forEachDiagnostic(view.state, (cur, cFrom, cTo) => {
            if (cur.fix === d.fix && cur.message === d.message) { from = cFrom; to = cTo; }
          });
          view.dispatch({ changes: { from, to, insert: d.fix }, effects: setCard.of(null) });
          view.focus();
        };
        foot.append(fixBtn);
      }
      if (raw) {
        const toggle = document.createElement('button');
        toggle.type = 'button';
        toggle.className = 'cm-dcard-toggle';
        toggle.textContent = 'Raw stack ▾';
        const pre = document.createElement('pre');
        pre.className = 'cm-dcard-stack';
        pre.textContent = raw;
        pre.hidden = true;
        toggle.onmousedown = (e) => e.preventDefault();
        toggle.onclick = () => {
          pre.hidden = !pre.hidden;
          toggle.textContent = pre.hidden ? 'Raw stack ▾' : 'Hide stack ▴';
        };
        foot.append(toggle);
        entry.append(foot, pre);
      } else {
        entry.append(foot);
      }
    }
    body.append(entry);
  }

  root.append(body);
  return root;
}

// The line an error names is tinted, marked in the gutter, and summarised in a
// single-line pill at its end; clicking the pill pins the full diagnostic card.
class LensWidget extends cm.WidgetType {
  constructor(items, warning, lineNum) {
    super();
    this.items = items;
    this.summary = lensSummary(items[0].message);
    this.count = items.length;
    this.warning = warning;
    this.lineNum = lineNum;
  }
  eq(other) {
    return other.summary === this.summary && other.count === this.count && other.warning === this.warning && other.lineNum === this.lineNum;
  }
  toDOM(view) {
    // Wrap the pill in an inline span whose padding-left holds the gap instead
    // of margin-left on the pill: CodeMirror measures an EOL side:1 widget via
    // dom.getClientRects()[0].left, which sits outside margin-left and would
    // push the caret across the gap to the pill's border.
    const wrap = document.createElement('span');
    wrap.className = 'cm-lens-wrap';

    const pill = document.createElement('span');
    pill.className = 'cm-lens' + (this.warning ? ' cm-lens-warn' : '');
    pill.setAttribute('role', 'button');
    pill.title = this.summary + ' (click for details)';

    const dot = document.createElement('span');
    dot.className = 'cm-lens-dot';
    dot.setAttribute('aria-hidden', 'true');

    const text = document.createElement('span');
    text.className = 'cm-lens-text';
    text.textContent = this.summary;
    pill.append(dot, text);

    if (this.count > 1) {
      const more = document.createElement('span');
      more.className = 'cm-lens-count';
      more.textContent = '+' + (this.count - 1);
      pill.append(more);
    }

    pill.onmousedown = (e) => {
      e.preventDefault();
      e.stopPropagation();
      const key = 'lens:' + this.lineNum;
      const cur = view.state.field(cardField, false);
      if (cur && cur.key === key) {
        view.dispatch({ effects: setCard.of(null) });
        return;
      }
      // Read live diagnostic positions in case the buffer was edited since setMarks.
      const line = view.state.doc.line(Math.min(this.lineNum, view.state.doc.lines));
      const live = [];
      cm.forEachDiagnostic(view.state, (d, from, to) => {
        if (from >= line.from && from <= line.to && (d.severity === 'error' || d.severity === 'warning')) {
          live.push({ ...d, from, to });
        }
      });
      const shown = live.length ? live : this.items;
      shown.sort((a, b) => (a.severity === 'error' ? 0 : 1) - (b.severity === 'error' ? 0 : 1));
      const pos = Math.min(Math.max(shown[0].from, line.from), line.to);
      view.dispatch({
        effects: setCard.of({
          pos,
          key,
          build: () => diagnosticCard(view, shown, { close: () => view.dispatch({ effects: setCard.of(null) }) }),
        }),
      });
    };
    wrap.append(pill);
    return wrap;
  }
  coordsAt(dom) {
    // When line wrapping pushes the pill onto the next visual line, anchor the
    // caret on CodeMirror's widgetBuffer at the end of the text line above it.
    const prev = dom.previousSibling;
    if (prev && prev.className === 'cm-widgetBuffer') {
      const wr = dom.getClientRects()[0];
      const br = prev.getBoundingClientRect();
      if (br.top < br.bottom && (!wr || wr.top >= br.bottom)) return br;
    }
    return null;
  }
  ignoreEvent() { return true; }
}

const lensErrGutterMark = new class extends cm.GutterMarker { elementClass = 'cm-lens-gutter-err'; }();
const lensWarnGutterMark = new class extends cm.GutterMarker { elementClass = 'cm-lens-gutter-warn'; }();

const emptyLens = { deco: cm.Decoration.none, gutter: cm.RangeSet.empty };
const setLens = cm.StateEffect.define();
const lensField = cm.StateField.define({
  create: () => emptyLens,
  update(val, tr) {
    let next = tr.docChanged
      ? { deco: val.deco.map(tr.changes), gutter: val.gutter.map(tr.changes) }
      : val;
    for (const e of tr.effects) if (e.is(setLens)) next = e.value;
    return next;
  },
  provide: (f) => [
    EditorView.decorations.from(f, (v) => v.deco),
    cm.gutterLineClass.from(f, (v) => v.gutter),
  ],
});

// lensOf builds the line tint, gutter dot, and single-line EOL pill for each
// line that has an error (or warning when warnings is true, or the
// diagnostic's lens is). Multiple
// diagnostics on the same line collapse into one pill with a +N counter.
function lensOf(doc, diags, warnings) {
  const byLine = new Map();
  const shown = diags.filter((d) => d.severity === 'error' || ((warnings || d.lens) && d.severity === 'warning'));
  shown.sort((a, b) => (a.severity === 'error' ? 0 : 1) - (b.severity === 'error' ? 0 : 1));
  for (const d of shown) {
    const line = doc.lineAt(Math.min(Math.max(d.from, 0), doc.length));
    let entry = byLine.get(line.number);
    if (!entry) { entry = { line, items: [] }; byLine.set(line.number, entry); }
    entry.items.push(d);
  }
  const ranges = [];
  const gutterRanges = [];
  for (const { line, items } of [...byLine.values()].sort((a, b) => a.line.from - b.line.from)) {
    const warning = items[0].severity !== 'error';
    ranges.push(cm.Decoration.line({ class: warning ? 'cm-lens-line cm-lens-warn-line' : 'cm-lens-line' }).range(line.from));
    ranges.push(cm.Decoration.widget({ widget: new LensWidget(items, warning, line.number), side: 1 }).range(line.to));
    gutterRanges.push((warning ? lensWarnGutterMark : lensErrGutterMark).range(line.from));
  }
  return {
    deco: cm.Decoration.set(ranges.sort((a, b) => a.from - b.from || a.value.startSide - b.value.startSide), true),
    gutter: cm.RangeSet.of(gutterRanges, true),
  };
}

// ---- wrapping long lines ----

// The wrapLines setting wraps long lines in every editor, rather than
// scrolling them sideways, but those held unwrapped: a side-by-side
// difference, whose two sides line up a line at a time.
let wrapOn = false;
const wrapping = new cm.Compartment();
const views = new Set(); // WeakRefs of the editors made
const unwrapped = new WeakSet(); // the editors held unwrapped

function applyWrap(view) {
  if (view.destroyed) return;
  const want = wrapOn && !unwrapped.has(view);
  if (want === (wrapping.get(view.state) === EditorView.lineWrapping)) return;
  view.dispatch({ effects: wrapping.reconfigure(want ? EditorView.lineWrapping : []) });
}

// setWrap turns wrapping on or off in every editor.
export function setWrap(on) {
  wrapOn = !!on;
  for (const ref of views) {
    const view = ref.deref();
    if (!view || view.destroyed) views.delete(ref);
    else applyWrap(view);
  }
}

// holdUnwrapped keeps view's lines unwrapped (on) whatever wrapLines
// says, or lets them follow it again.
export function holdUnwrapped(view, on) {
  if (on) unwrapped.add(view); else unwrapped.delete(view);
  applyWrap(view);
}

// CodeMirror's LanguageState.init only parses the first 3000 chars and
// StreamLanguage stops at the viewport, leaving the rest to ParseWorker's
// idle timer (100–500 ms, and a full 500 ms in macOS WKWebView where
// requestIdleCallback is absent). Initial open/set/restore/setLanguage get
// a synchronous budget so the viewport paints highlighted without flash;
// scrolling and edits use a tight frame-friendly budget and yield to
// requestAnimationFrame to finish large unparsed jumps across frames.
export const OPEN_PARSE_BUDGET = 25;
export const SCROLL_PARSE_BUDGET = 6;
const MAX_PARSE_FRAMES = 10;

export function createHighlightSync({
  getView,
  getLanguage,
  commit,
  syntaxTree = cm.syntaxTree,
  syntaxTreeAvailable = cm.syntaxTreeAvailable,
  ensureSyntaxTree = cm.ensureSyntaxTree,
  scheduleMicrotask = queueMicrotask,
  requestFrame = (f) => requestAnimationFrame(f),
  cancelFrame = (id) => cancelAnimationFrame(id),
}) {
  let timedOut = null;
  let slices = null;
  let parsePending = false;
  let frameId = 0;

  const hasLang = (lang) => (Array.isArray(lang) ? lang.length > 0 : !!lang);
  const cancelContinuation = () => {
    if (frameId) { cancelFrame(frameId); frameId = 0; }
  };
  const scheduleFrame = () => {
    if (frameId) return;
    frameId = requestFrame(() => {
      frameId = 0;
      ensure(SCROLL_PARSE_BUDGET, false);
    });
  };

  const ensure = (budget = OPEN_PARSE_BUDGET, isOpen = false) => {
    const view = getView();
    if (!view || view.destroyed) { cancelContinuation(); return; }
    const { state } = view;
    const lang = getLanguage(state);
    if (!hasLang(lang)) { cancelContinuation(); return; }
    if (isOpen) { cancelContinuation(); timedOut = null; slices = null; }
    if (timedOut && timedOut.doc === state.doc && timedOut.lang === lang) return;
    const upto = Math.min(view.viewport.to, state.doc.length);
    if (upto <= 0) return;
    const curTree = syntaxTree(state);
    if (curTree.length >= upto && (upto > 200000 || syntaxTreeAvailable(state, upto))) {
      timedOut = null;
      slices = null;
      return;
    }
    const tree = ensureSyntaxTree(state, upto, budget);
    if (!tree) {
      if (!slices || slices.doc !== state.doc || slices.lang !== lang) {
        slices = { doc: state.doc, lang, count: 0 };
      }
      if (++slices.count >= MAX_PARSE_FRAMES) {
        timedOut = { doc: state.doc, lang };
        slices = null;
      } else {
        scheduleFrame();
      }
      return;
    }
    timedOut = null;
    slices = null;
    if (tree !== curTree) commit(view);
  };

  const schedule = (resetSlices = false) => {
    if (resetSlices) { timedOut = null; slices = null; }
    if (parsePending || frameId) return;
    parsePending = true;
    scheduleMicrotask(() => {
      parsePending = false;
      if (!frameId) ensure(SCROLL_PARSE_BUDGET, false);
    });
  };

  return {
    open: () => ensure(OPEN_PARSE_BUDGET, true),
    schedule,
    destroy: () => { parsePending = false; cancelContinuation(); },
  };
}

// ---- the editor ----

// createEditor makes an editor in parent. opts:
//   doc          the text it starts with
//   language     its language (an extension), which setLanguage changes
//   placeholder  what an empty editor says
//   extensions   the view's own (completion, hover, signature help…)
//   keys         the view's own key bindings, before vim's
//   ex           the view's ex commands, by name: write and quit come with
//                defaults (save, leave); short names are in exShort
//   save         what :w and cmd+s do
//   leave        what ctrl+w and :q do after giving focus back
//   hover        what K does, given the view
//   definition   what gd does, given the view
//   hunk         what ]g (dir 1) and [g (dir -1) do, given the view and dir
//   undoHunk     what guh does, given the view
//   stageHunk    what gsh does, given the view
//   menu         what gm does, given the view: opens a context menu
//   goToFile     what gf (and gF, line true) does, given the view and line
//   openLink     optional opener for gx (defaults to state.js's openLink)
//   completeFile what ctrl+x ctrl+f does in insert mode, given the view
//   jumps        its own jump list, for ctrl+o and ctrl+i (see installJumps);
//                without vim, its addAt(from, to) and step(n) do them
//   vimChanged   called with whether vim is on when setVimMode switches it
//   onFocus      called when the editor gets focus, onBlur when it loses it
//   onUpdate     called with each update but those set() makes
//   readOnly     whether the text can't be changed
//   say          shows a message
//   lensWarnings whether a warning's message follows its line too, as an
//                error's does
//   wrap         false to keep its lines unwrapped whatever wrapLines says
// It returns a handle: { view, doc(), set(text, keepCursor), save(light),
// restore(json), setLanguage(ext),
// setMarks(diags), setReadOnly(on), focus(), blur() }.
export function createEditor(parent, opts) {
  let quiet = false; // set while the page replaces the text
  const madeWithVim = vimOn; // what extensions (and so restore) start with
  const language = new cm.Compartment();
  const editable = new cm.Compartment();
  const undo = new cm.Compartment(); // the undo history, which set() starts again

  const leave = (view) => {
    view.contentDOM.blur();
    if (opts.leave) opts.leave();
  };
  const save = () => { if (opts.save) opts.save(); return true; };

  // ctrl+x in insert mode waits for the key after it, as vim's ctrl+x
  // mode: ctrl+f then completes a file name (opts.completeFile). Any other
  // key ends the wait and does what it does.
  let ctrlX = false;
  const startCtrlX = (v) => {
    if (!opts.completeFile || !inserting(v) || !v.state.selection.main.empty) return false;
    ctrlX = true;
    if (opts.say) opts.say('-- ^X mode (^F file names)');
    return true;
  };
  const afterCtrlX = (v) => {
    if (!ctrlX) return false;
    ctrlX = false;
    if (opts.say) opts.say('');
    opts.completeFile(v);
    return true;
  };

  let view = null;
  const hlSync = createHighlightSync({
    getView: () => view,
    getLanguage: (state) => language.get(state),
    commit: (v) => {
      const wasQuiet = quiet;
      quiet = true;
      try { v.dispatch({}); } finally { quiet = wasQuiet; }
    },
  });
  const viewportHighlight = cm.ViewPlugin.fromClass(class {
    constructor() { hlSync.schedule(false); }
    update(u) {
      const changed = u.docChanged || u.transactions.some((tr) => tr.reconfigured);
      if (u.viewportChanged || changed) hlSync.schedule(changed);
    }
    destroy() { hlSync.destroy(); }
  });

  const extensions = [
    // ctrl+n and ctrl+p move through the completions as vim's popup menu
    // does; with none open they are vim's. It comes before vim's own
    // handler, which would otherwise have the keys first.
    Prec.highest(keymap.of([
      { key: 'Ctrl-n', run: (v) => cm.completionStatus(v.state) === 'active' && cm.moveCompletionSelection(true)(v), preventDefault: true },
      { key: 'Ctrl-p', run: (v) => cm.completionStatus(v.state) === 'active' && cm.moveCompletionSelection(false)(v), preventDefault: true },
      // tab takes the completion in focus, as VS Code's does; with none
      // open it indents, or moves to a snippet's next argument.
      { key: 'Tab', run: (v) => cm.completionStatus(v.state) === 'active' && cm.acceptCompletion(v) },
      // Escape closes the completions and goes on to vim, which leaves
      // insert mode: one press, as in vim, not one for each. Without vim
      // it closes one thing open, or does nothing (escapeOff).
      { key: 'Escape', run: (v) => {
        if (!vimOn) return escapeOff(v);
        if (cm.completionStatus(v.state)) cm.closeCompletion(v);
        return false;
      } },
      { key: 'Ctrl-x', run: startCtrlX },
      // After ctrl+x, ctrl+f completes a file name; otherwise in xf app
      // with vim off, ctrl+f opens the window-wide page find HUD.
      { key: 'Ctrl-f', run: (v) => afterCtrlX(v) || (!!globalThis.xfApp && !vimOn && typeof globalThis.xfFind === 'function' && (globalThis.xfFind('open'), true)) },
    ])),
    // vim goes next, so its keys win over the default keymap's.
    vimSlot.of(vimExt(vimOn)),
    Prec.highest(keymap.of([
      ...(opts.keys || []),
      // Without vim, ctrl+o and ctrl+i walk the editor's own jump list, as
      // vim's do; with vim they are vim's.
      ...(opts.jumps && opts.jumps.step ? [
        { key: 'Ctrl-o', run: () => !vimOn && (opts.jumps.step(-1), true) },
        { key: 'Ctrl-i', run: () => !vimOn && (opts.jumps.step(1), true) },
      ] : []),
      { key: 'Mod-s', run: save, preventDefault: true },
      // cmd+/ (ctrl+/ off a Mac) comments out the selection's lines, or
      // brings them back in, as VS Code's.
      { key: 'Mod-/', run: (v) => { toggleSelection(v); return true; }, preventDefault: true },
      { key: 'Ctrl-w', run: (v) => { leave(v); return true; }, preventDefault: true },
    ])),
    // ctrl+v's block is a range per line.
    EditorState.allowMultipleSelections.of(true),
    dropStrayKeys,
    consumeVimEscape,
    undo.of(cm.history()),
    keysSlot.of(keysExt(vimOn)),
    cm.lineNumbers(),
    cursorLine,
    cursorLineNumber,
    cm.drawSelection(),
    cm.bracketMatching(),
    cm.highlightSelectionMatches(),
    language.of(opts.language || []),
    wrapping.of([]),
    editable.of(EditorState.readOnly.of(!!opts.readOnly)),
    highlight,
    viewportHighlight,
    theme,
    opts.placeholder ? cm.placeholder(opts.placeholder) : [],
    ...(opts.extensions || []),
    lensField,
    cardField,
    EditorView.domEventHandlers({
      keydown(e, v) {
        if (ctrlX && !/^(Control|Shift|Alt|Meta)$/.test(e.key) && !(e.ctrlKey && /^[xf]$/i.test(e.key))) {
          ctrlX = false;
          if (opts.say) opts.say('');
        }
        // Without vim, escapeOff closes these, one a press.
        if (e.key === 'Escape' && vimOn && v.state.field(cardField, false)) v.dispatch({ effects: setCard.of(null) });
        // The mouse's hover card stays until the pointer leaves it, so esc closes it too.
        if (e.key === 'Escape' && vimOn && v.dom.querySelector('.cm-tooltip-hover')) v.dispatch({ effects: cm.closeHoverTooltips });
        return false;
      },
      focus: () => { if (opts.onFocus) opts.onFocus(); },
      blur: () => { if (opts.onBlur) opts.onBlur(); },
    }),
    EditorView.updateListener.of((u) => {
      if (!quiet && opts.onUpdate) opts.onUpdate(u);
    }),
  ];
  view = new EditorView({ parent, state: EditorState.create({ doc: opts.doc || '', extensions }) });
  hlSync.open();

  owners.set(view, { ...opts, ex: { write: save, quit: () => leave(view), ...(opts.ex || {}) } });
  if (opts.wrap === false) unwrapped.add(view);
  views.add(new WeakRef(view));
  applyWrap(view);
  shareClipboard();
  defineEx('write', 'w');
  defineEx('quit', 'q');
  for (const [name, short] of Object.entries(opts.exShort || {})) defineEx(name, short);
  if (!vimDefined) setVimKeys();
  installHold();
  installJumps();

  return {
    view,
    doc: () => view.state.doc.toString(),
    // set replaces the text, the cursor at the top, or with keepCursor where
    // it was (as near as the new text allows) with the scroll kept. Another
    // text (no keepCursor: another file) starts a new undo history, so u
    // never brings back the text before it, which autosave would then
    // write over this file. The same file read again (keepCursor) keeps its
    // history, as vim's undoreload does, and the same text adds nothing.
    set(text, keepCursor, lang) {
      if (keepCursor && text === view.state.doc.toString()) {
        if (lang !== undefined && lang !== language.get(view.state)) {
          quiet = true;
          try {
            view.dispatch({ effects: language.reconfigure(lang) });
            hlSync.open();
          } finally { quiet = false; }
        }
        return;
      }
      quiet = true;
      try {
        const head = Math.min(view.state.selection.main.head, text.length);
        const top = view.scrollDOM.scrollTop;
        const effects = keepCursor ? [] : [undo.reconfigure([])];
        if (lang !== undefined && lang !== language.get(view.state)) effects.push(language.reconfigure(lang));
        view.dispatch({ changes: { from: 0, to: view.state.doc.length, insert: text }, selection: { anchor: keepCursor ? head : 0 }, effects });
        if (!keepCursor) {
          view.dispatch({ effects: undo.reconfigure(cm.history()) });
          const a = cm.getCM(view);
          const list = a && adapterJumps.get(a);
          if (list) { list.clear(); adapterJumps.delete(a); }
        }
        view.scrollDOM.scrollTop = keepCursor ? top : 0;
        hlSync.open();
      } finally { quiet = false; }
    },
    // save is the text, selection and undo history as JSON, for a tab's
    // workspace (workspace.js); light leaves the history out. restore puts
    // one back, the language and read-only kept.
    save: (light) => view.state.toJSON(light ? undefined : savedFields),
    restore(json, nextLang) {
      const lang = nextLang !== undefined ? nextLang : language.get(view.state);
      const ro = editable.get(view.state);
      quiet = true;
      try {
        view.setState(EditorState.fromJSON(json, { extensions }));
        view.dispatch({ effects: [language.reconfigure(lang || []), editable.reconfigure(ro || [])] });
        applyWrap(view);
        if (madeWithVim !== vimOn) applyVim(view);
        else if (opts.vimChanged) opts.vimChanged(vimOn);
        // The history goes back in its compartment, where set() can start
        // it again: fromJSON would add it outside. It is taken out first,
        // or the empty one would be kept over the saved one.
        if (json.history) {
          const past = EditorState.fromJSON(json, { extensions: cm.history() }, savedFields).field(historyField);
          view.dispatch({ effects: undo.reconfigure([]) });
          view.dispatch({ effects: undo.reconfigure([historyField.init(() => past), cm.history()]) });
        }
        hlSync.open();
      } finally { quiet = false; }
    },
    setLanguage(ext) {
      if (language.get(view.state) === ext) return;
      view.dispatch({ effects: language.reconfigure(ext) });
      hlSync.open();
    },
    setReadOnly: (on) => view.dispatch({ effects: editable.reconfigure(EditorState.readOnly.of(!!on)) }),
    // setMarks underlines each diagnostic ({from, to, severity, message}),
    // shows a single-line pill at the end of its line, and renders a rich
    // hover card on the underlined range; none clears them.
    setMarks(diags) {
      const list = (diags || []).map((d) => (
        d.renderMessage
          ? d
          : { ...d, renderMessage: (v) => diagnosticCard(v, [d], { hover: true }) }
      ));
      view.dispatch(cm.setDiagnostics(view.state, list), { effects: setLens.of(lensOf(view.state.doc, list, opts.lensWarnings)) });
    },
    focus: () => view.focus(),
    blur: () => view.contentDOM.blur(),
  };
}
