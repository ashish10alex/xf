// Peek References in the source pane: everywhere the project refers to
// the table of the ref at the cursor, in a box under its line, as VS
// Code's peek shows them: the file around the one selected on the left,
// the list on the right. source-smart.js loads this the first time it is
// asked for, and the server finds them (internal/navigate's References).
//
// The box has the keys while it is focused: j/k and the arrows select,
// enter (or a double click) goes there, ctrl+d/ctrl+u scroll the file, and
// esc or q close it, the keys going back to the editor. A click in the
// editor leaves it open, as VS Code's; an edit closes it, as the lines it
// lists may have moved.

import * as cm from './vendor/codemirror.mjs';
import { S, get, say } from './state.js';
import { SRC, goToPlace } from './source.js';
import { createEditor, jumpWithin } from './editor.js';
import { languageFor } from './sqlx.js';

const { EditorView, StateEffect, StateField, Decoration } = cm;

// ---- what it shows ----

// What a reference that is no ref() call is, for its label in the list.
const KINDS = {
  raw: ['id', 'the table\'s id, written out'],
  self: ['self', 'the table\'s own file'],
  depends: ['depends', 'the compile says this file depends on the table, but there is no ref() to it here: a config\'s dependencies, a macro, or a name built in code'],
};

// rowsOf is the answer's references as the list has them, one after the
// other: {file, action, ref, first} (first: its file's name goes above).
export const rowsOf = (res) => res.files.flatMap((f) => f.refs.map((ref, i) => ({ file: f.file, action: f.action || '', ref, first: i === 0 })));

// startRow is the row selected at first: the first that isn't the ref
// asked about, at line and col of file. -1 says there is no other.
export const startRow = (rows, file, line, col) => rows.findIndex((r) => r.file !== file || r.ref.line !== line || r.ref.col !== col);

const plural = (n, what) => n + ' ' + what + (n === 1 ? '' : 's');

// titleOf names the table, by its last part, and how much refers to it.
export function titleOf(res, rows) {
  const names = [...new Set(res.tables.map((t) => t.split('.').pop()))].join(', ');
  return names + ' · ' + plural(rows.length, 'reference') + ' in ' + plural(res.files.length, 'file');
}

function el(tag, cls, text) {
  const e = document.createElement(tag);
  if (cls) e.className = cls;
  if (text != null) e.textContent = text;
  return e;
}

// ---- the file on the left ----

const setHit = StateEffect.define(); // {from, to}, or null
const hitLine = Decoration.line({ class: 'ref-peek-line' });
const hitText = Decoration.mark({ class: 'ref-peek-hit' });
const hitField = StateField.define({
  create: () => Decoration.none,
  update(v, tr) {
    for (const e of tr.effects) {
      if (!e.is(setHit)) continue;
      if (!e.value) return Decoration.none;
      const { from, to } = e.value;
      const marks = [hitLine.range(tr.state.doc.lineAt(from).from)];
      if (to > from) marks.push(hitText.range(from, to));
      return Decoration.set(marks);
    }
    return tr.docChanged ? Decoration.none : v; // another file
  },
  provide: (f) => EditorView.decorations.from(f),
});

// ---- the box ----

const setPeek = StateEffect.define(); // a Peek, or null
const peekOf = (state) => state.field(peekField, false) || null;

class Box extends cm.WidgetType {
  constructor(peek) { super(); this.peek = peek; }
  eq(o) { return o.peek === this.peek; }
  // The peek keeps its element, as CodeMirror drops a widget scrolled out
  // of view and asks for it again.
  toDOM() { return this.peek.dom; }
  get estimatedHeight() { return 320; }
  ignoreEvent() { return true; }
}

const peekField = StateField.define({
  create: () => null,
  update(v, tr) {
    for (const e of tr.effects) if (e.is(setPeek)) return e.value;
    return tr.docChanged ? null : v;
  },
  provide: (f) => EditorView.decorations.compute([f], (state) => {
    const p = state.field(f);
    if (!p) return Decoration.none;
    const at = state.doc.lineAt(Math.min(p.pos, state.doc.length)).to;
    return Decoration.set([Decoration.widget({ widget: new Box(p), block: true, side: 1 }).range(at)]);
  }),
});

class Peek {
  constructor(view, res, rows, at) {
    this.view = view;
    this.pos = res.from;
    this.rows = rows;
    this.at = at;
    this.texts = new Map(); // file → a promise of {text, lang}
    this.shown = '';        // the file on the left
    this.gone = false;

    this.dom = el('div', 'ref-peek');
    this.dom.tabIndex = -1;
    this.dom.setAttribute('role', 'dialog');
    this.dom.setAttribute('aria-label', 'references');
    const head = el('div', 'ref-peek-head');
    const title = el('span', 'ref-peek-title', titleOf(res, rows));
    title.title = res.tables.join('\n');
    const x = el('button', 'ref-peek-close', '×');
    x.setAttribute('aria-label', 'close');
    x.onclick = () => this.close();
    head.append(title, el('span', 'ref-peek-keys', '↑/↓ select · enter go there · esc close'), x);

    const body = el('div', 'ref-peek-body');
    this.left = el('div', 'ref-peek-file');
    this.note = el('div', 'ref-peek-note');
    this.left.append(this.note);
    this.left.ondblclick = () => this.go();
    this.list = el('div', 'ref-peek-list');
    this.list.setAttribute('role', 'listbox');
    this.items = rows.map((r, i) => this.item(r, i));
    body.append(this.left, this.list);
    this.dom.append(head, body);
    this.dom.addEventListener('keydown', (e) => this.key(e));

    this.fit = () => {
      const s = view.scrollDOM, g = s.querySelector(':scope > .cm-gutters');
      const left = g ? g.offsetWidth : 0, width = s.clientWidth - left;
      this.dom.style.left = left + 'px';
      this.dom.style.width = width + 'px';
      this.dom.classList.toggle('narrow', width < 560);
    };
    this.watch = new ResizeObserver(this.fit);
    this.watch.observe(view.scrollDOM);
  }

  // item adds row r to the list, under its file's name when it is the first.
  item(r, i) {
    if (r.first) {
      const cut = r.file.lastIndexOf('/') + 1;
      const f = el('div', 'ref-peek-name', r.file.slice(cut));
      f.append(el('span', 'ref-peek-dir', r.file.slice(0, cut).replace(/\/$/, '')));
      f.title = r.file;
      this.list.append(f);
    }
    const e = el('div', 'ref-peek-row');
    e.setAttribute('role', 'option');
    e.title = r.file + ':' + (r.ref.line + 1);
    const code = el('span', 'ref-peek-code');
    code.append(el('span', 'ref-peek-before', r.ref.before), el('mark', '', r.ref.text), el('span', 'ref-peek-after', r.ref.after));
    e.append(el('span', 'ref-peek-no', r.ref.line + 1), code);
    const kind = KINDS[r.ref.kind];
    if (kind) {
      const k = el('span', 'ref-peek-kind', kind[0]);
      k.title = kind[1];
      e.append(k);
    }
    e.onclick = () => this.select(i);
    e.ondblclick = () => this.go();
    this.list.append(e);
    return e;
  }

  // open is once the box is in the page: its size, the first row, the keys.
  open() {
    this.fit();
    this.ed = createEditor(this.left, { readOnly: true, wrap: false, say, extensions: [EditorView.editable.of(false), hitField] });
    this.select(this.at);
    this.dom.focus({ preventScroll: true });
    // Bring the whole box into view, but not its ref out of it.
    this.view.requestMeasure({
      read: () => {
        const s = this.view.scrollDOM.getBoundingClientRect(), b = this.dom.getBoundingClientRect();
        return Math.min(b.bottom - s.bottom + 8, b.top - s.top - this.view.defaultLineHeight);
      },
      write: (by) => { if (by > 0) this.view.scrollDOM.scrollTop += by; },
    });
  }

  select(i) {
    this.at = Math.max(0, Math.min(this.rows.length - 1, i));
    this.items.forEach((e, n) => {
      e.classList.toggle('cur', n === this.at);
      e.setAttribute('aria-selected', String(n === this.at));
    });
    // Only the list scrolls to it, not what it is in.
    const row = this.items[this.at].getBoundingClientRect(), box = this.list.getBoundingClientRect();
    if (row.top < box.top) this.list.scrollTop -= row.top - box.top + (this.rows[this.at].first ? row.height : 0);
    else if (row.bottom > box.bottom) this.list.scrollTop += row.bottom - box.bottom;
    return this.preview();
  }

  // textOf is a file's text and language: the pane's own as it is typed.
  textOf(file) {
    if (file === SRC.file) return Promise.resolve({ text: this.view.state.doc.toString(), lang: SRC.view ? SRC.view.lang : '' });
    let p = this.texts.get(file);
    if (!p) {
      p = get('/api/source?base=cached&file=' + encodeURIComponent(file));
      this.texts.set(file, p);
      p.catch(() => this.texts.delete(file));
    }
    return p;
  }

  // preview shows the row selected in its file, unless another is by the
  // time the file is here.
  async preview() {
    const r = this.rows[this.at];
    let v = null, why = '';
    try { v = await this.textOf(r.file); } catch (e) { why = e.message; }
    if (this.gone || this.rows[this.at] !== r) return;
    this.note.textContent = why;
    this.left.classList.toggle('failed', !!why);
    if (why) return;
    if (this.shown !== r.file) {
      this.shown = r.file;
      this.ed.set(v.text, false, languageFor(v.lang, !!(S.boot && S.boot.backend === 'dbt')));
    }
    const inner = this.ed.view, { from, to } = placeOf(inner.state.doc, r.ref);
    inner.dispatch({ effects: setHit.of({ from, to }) });
    // Its own scrolling, which scrollIntoView would pass on to the pane.
    inner.requestMeasure({
      read: () => {
        const b = inner.lineBlockAt(from), s = inner.scrollDOM;
        const right = (to - inner.state.doc.lineAt(from).from + 4) * inner.defaultCharacterWidth;
        const code = s.clientWidth - (s.querySelector('.cm-gutters')?.offsetWidth || 0);
        return { top: b.top - (s.clientHeight - b.height) / 2, left: Math.max(0, right - code) };
      },
      write: (m) => { inner.scrollDOM.scrollTop = m.top; inner.scrollDOM.scrollLeft = m.left; },
    });
  }

  key(e) {
    if (e.metaKey || e.altKey) return;
    const half = () => this.ed.view.scrollDOM.clientHeight / 2;
    const run = (e.ctrlKey ? {
      d: () => { this.ed.view.scrollDOM.scrollTop += half(); },
      u: () => { this.ed.view.scrollDOM.scrollTop -= half(); },
    } : {
      j: () => this.select(this.at + 1), ArrowDown: () => this.select(this.at + 1),
      k: () => this.select(this.at - 1), ArrowUp: () => this.select(this.at - 1),
      g: () => this.select(0), Home: () => this.select(0),
      G: () => this.select(this.rows.length - 1), End: () => this.select(this.rows.length - 1),
      Enter: () => this.go(), Escape: () => this.close(), q: () => this.close(),
    })[e.key];
    if (run) { e.preventDefault(); run(); }
    // A plain key is the box's, whether it does anything or not: the page
    // would take it as a pane's.
    if (run || !e.ctrlKey) e.stopPropagation();
  }

  close() {
    this.view.dispatch({ effects: setPeek.of(null) });
    this.view.focus();
  }

  // go is the reference selected in the source pane; ctrl+o comes back.
  go() {
    const r = this.rows[this.at];
    this.close();
    if (r.file === SRC.file) jumpWithin(this.view, placeOf(this.view.state.doc, r.ref).from);
    else goToPlace({ file: r.file, action: r.action, line: r.ref.line, col: r.ref.col });
  }

  destroy() {
    this.gone = true;
    this.watch.disconnect();
    if (this.ed) this.ed.view.destroy();
  }
}

// placeOf is where ref is in doc, as near as a text that changed since has it.
export function placeOf(doc, ref) {
  const line = doc.line(Math.min(ref.line + 1, doc.lines));
  const from = line.from + Math.min(ref.col, line.length);
  return { from, to: Math.min(from + ref.len, line.to) };
}

// ---- wiring ----

// peekExtensions go in the source pane's editor before showPeek.
export const peekExtensions = () => [
  peekField,
  // A peek ends when it is closed, another opens, or the editor goes.
  cm.ViewPlugin.define((view) => {
    let shown = peekOf(view.state);
    const now = (p) => { if (shown && shown !== p) shown.destroy(); shown = p; };
    return { update: (u) => now(peekOf(u.state)), destroy: () => now(null) };
  }),
  // Escape in the editor closes it too, once it has nothing of its own to close.
  cm.Prec.highest(EditorView.domEventHandlers({
    keydown(e, view) {
      if (e.key !== 'Escape' || !peekOf(view.state) || cm.completionStatus(view.state)) return false;
      const vim = cm.getCM(view)?.state.vim;
      if (!vim || (!vim.insertMode && !vim.visualMode)) view.dispatch({ effects: setPeek.of(null) });
      return false;
    },
  })),
];

// showPeek opens the server's answer, res, under the ref it is about.
export function showPeek(view, res) {
  const rows = rowsOf(res);
  const line = view.state.doc.lineAt(Math.min(res.from, view.state.doc.length));
  const at = startRow(rows, SRC.file, line.number - 1, res.from - line.from);
  if (at < 0) { say('nothing else refers to ' + res.tables.join(', ')); return; }
  const peek = new Peek(view, res, rows, at);
  view.dispatch({ effects: setPeek.of(peek) });
  peek.open();
}
