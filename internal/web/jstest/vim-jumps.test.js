import { test, before } from 'node:test';
import assert from 'node:assert/strict';
import * as cm from '../assets/vendor/codemirror.mjs';
import { installJumps, installHold, setVimKeys } from '../assets/editor.js';

before(() => {
  setVimKeys({});
  installHold();
  installJumps();
});

// Minimal CM5-compatible adapter backed by a real CodeMirror 6 EditorState,
// matching @replit/codemirror-vim's bookmark semantics: setBookmark stores an
// offset tied to this adapter and posFromIndex calls doc.lineAt(offset)
// directly (which throws RangeError if offset > doc.length).
function makeEditorView(doc) {
  let state = cm.EditorState.create({ doc });
  let activeAdapter = null;

  const indexFromPos = (d, pos) => {
    const ln = Math.min(Math.max(1, pos.line + 1), d.lines);
    const line = d.line(ln);
    return Math.min(line.from + Math.max(0, pos.ch || 0), line.to);
  };
  const posFromIndex = (d, off) => {
    const line = d.lineAt(off); // throws RangeError when off > d.length, as codemirror-vim's ii() does
    return { line: line.number - 1, ch: off - line.from };
  };

  const view = {
    get state() { return state; },
    contentDOM: { addEventListener() {}, removeEventListener() {}, blur() {} },
    dispatch(...specs) {
      const tr = state.update(...specs);
      state = tr.state;
      if (tr.docChanged && activeAdapter) {
        for (const id of Object.keys(activeAdapter.marks)) {
          activeAdapter.marks[id].update(tr.changes);
        }
      }
    },
    // setState mirrors EditorView.setState (used by editor.js restore()):
    // replaces state and detaches the old Vim adapter without firing onChange
    // on its marks, creating a fresh adapter on the same view.
    setState(newDoc) {
      state = cm.EditorState.create({ doc: newDoc });
      activeAdapter = makeAdapter();
      return activeAdapter;
    },
  };

  function makeAdapter() {
    let mid = 0;
    const adapter = {
      cm6: view,
      state: {},
      marks: {},
      curOp: null,
      on() {},
      off() {},
      signal() {},
      getInputField: () => view.contentDOM,
      firstLine: () => 0,
      lastLine: () => view.state.doc.lines - 1,
      lineCount: () => view.state.doc.lines,
      getLine: (r) => (r < 0 || r >= view.state.doc.lines ? '' : view.state.doc.line(r + 1).text),
      getValue: () => view.state.doc.toString(),
      indexFromPos: (p) => indexFromPos(view.state.doc, p),
      posFromIndex: (off) => posFromIndex(view.state.doc, off),
      getOption: () => false,
      setOption(k, v) { this.state[k] = v; },
      toggleOverwrite(v) { this.state.overwrite = v; },
      getCursor(which) {
        const s = view.state.selection.main;
        const off = which === 'anchor' ? s.anchor : which === 'start' ? s.from : which === 'end' ? s.to : s.head;
        return posFromIndex(view.state.doc, off);
      },
      setCursor(line, ch) {
        const p = typeof line === 'object' ? line : { line, ch: ch || 0 };
        view.dispatch({ selection: { anchor: indexFromPos(view.state.doc, p) } });
      },
      listSelections: () => view.state.selection.ranges.map((r) => ({
        anchor: posFromIndex(view.state.doc, r.anchor),
        head: posFromIndex(view.state.doc, r.head),
      })),
      setSelections(sels) {
        const first = sels[0];
        view.dispatch({ selection: { anchor: indexFromPos(view.state.doc, first.anchor), head: indexFromPos(view.state.doc, first.head) } });
      },
      setSelection(a, h) {
        view.dispatch({ selection: { anchor: indexFromPos(view.state.doc, a), head: indexFromPos(view.state.doc, h) } });
      },
      somethingSelected: () => view.state.selection.ranges.some((r) => !r.empty),
      isInMultiSelectMode: () => false,
      getSelections: () => view.state.selection.ranges.map((r) => view.state.sliceDoc(r.from, r.to)),
      getSelection() { return this.getSelections().join('\n'); },
      getRange: (s, e) => view.state.sliceDoc(indexFromPos(view.state.doc, s), indexFromPos(view.state.doc, e)),
      setBookmark(pos, opts) {
        const id = mid++;
        const assoc = opts && opts.insertLeft ? 1 : -1;
        const mark = {
          cm: adapter,
          offset: adapter.indexFromPos(pos),
          clear() { delete adapter.marks[id]; },
          find() { return this.offset == null ? null : this.cm.posFromIndex(this.offset); },
          update(changes) {
            if (this.offset != null) this.offset = changes.mapPos(this.offset, assoc, 1); // MapMode.TrackDel = 1
          },
        };
        adapter.marks[id] = mark;
        return mark;
      },
      clipPos(p) {
        const ln = Math.min(Math.max(0, p.line), view.state.doc.lines - 1);
        const text = view.state.doc.line(ln + 1).text;
        return { line: ln, ch: Math.min(Math.max(0, p.ch), text.length) };
      },
      operation(fn) {
        if (!this.curOp) this.curOp = { $d: 0 };
        this.curOp.$d++;
        try { return fn(); } finally {
          if (this.curOp && !--this.curOp.$d) this.curOp = null;
        }
      },
      scrollIntoView() {},
    };
    cm.Vim.maybeInitVimState_(adapter);
    return adapter;
  }

  activeAdapter = makeAdapter();
  return { view, adapter: activeAdapter };
}

function press(adapter, ...keys) {
  let last;
  for (const k of keys) last = cm.Vim.multiSelectHandleKey(adapter, k, 'user');
  return last;
}

test('gg and } keep working after setState switches to a shorter scratch tab', () => {
  const longSQL = Array.from({ length: 40 }, (_, i) => `SELECT ${i} AS col_${i}`).join('\n');
  const shortSQL = 'SELECT 1\n\nSELECT 2\n\nSELECT 3';

  const ed = makeEditorView(longSQL);
  // Jump to end of the long query (stores a bookmark near offset ~700).
  assert.equal(press(ed.adapter, 'G'), true);
  assert.equal(ed.adapter.getCursor().line, 39);

  // Switching scratch tabs calls view.setState with the shorter tab's state,
  // creating a fresh adapter on the same view.
  const tab2 = ed.view.setState(shortSQL);
  tab2.setCursor(4, 0);

  // gg (through installHold) must jump to line 0 without throwing RangeError.
  assert.equal(press(tab2, 'g', 'g'), true);
  assert.equal(tab2.getCursor().line, 0);

  // } must advance by paragraph to the blank line at line 1, then line 3.
  assert.equal(press(tab2, '}'), true);
  assert.equal(tab2.getCursor().line, 1);
  assert.equal(press(tab2, '}'), true);
  assert.equal(tab2.getCursor().line, 3);

  // { moves back a paragraph, and ctrl+o walks back through tab2's own jumps.
  assert.equal(press(tab2, '{'), true);
  assert.equal(tab2.getCursor().line, 1);
  assert.equal(press(tab2, '<C-o>'), true);
  assert.equal(tab2.getCursor().line, 3);
  assert.equal(press(tab2, '<C-i>'), true);
  assert.equal(tab2.getCursor().line, 1);
});

test('jump lists are isolated per editor adapter', () => {
  const a = makeEditorView('line0\nline1\nline2\nline3\nline4');
  const b = makeEditorView('top\n\nmid\n\nbot');

  // Jump in editor A from line 0 to line 4.
  assert.equal(press(a.adapter, 'G'), true);
  assert.equal(a.adapter.getCursor().line, 4);

  // In editor B, ctrl+o before any jump in B stays at line 0 (does not jump to A's line 4).
  assert.equal(press(b.adapter, '<C-o>'), true);
  assert.equal(b.adapter.getCursor().line, 0);

  // Now jump in B with }, verify '' jumps back to line 0, and <C-o>/<C-i> walk B's own jumps.
  assert.equal(press(b.adapter, '}'), true);
  assert.equal(b.adapter.getCursor().line, 1);
  assert.equal(press(b.adapter, "'", "'"), true);
  assert.equal(b.adapter.getCursor().line, 0);
  assert.equal(press(b.adapter, '<C-o>'), true);
  assert.equal(b.adapter.getCursor().line, 1);
  assert.equal(press(b.adapter, '<C-i>'), true);
  assert.equal(b.adapter.getCursor().line, 0);
});

test('jumping after a bookmarked line is deleted still records the new jump and skips stale marks', () => {
  const ed = makeEditorView('a\nb\nc\nd\ne');
  assert.equal(press(ed.adapter, 'G'), true); // jump 0 -> 4
  assert.equal(ed.adapter.getCursor().line, 4);

  // Replace entire document (simulating ed.set), invalidating prior bookmarks.
  ed.view.dispatch({ changes: { from: 0, to: ed.view.state.doc.length, insert: 'one\n\ntwo\n\nthree' }, selection: { anchor: 10 } });
  assert.equal(ed.adapter.getCursor().line, 4);

  // Jump to top via gg; from (line 4) must be recorded even though previous mark was deleted.
  assert.equal(press(ed.adapter, 'g', 'g'), true);
  assert.equal(ed.adapter.getCursor().line, 0);
  assert.equal(press(ed.adapter, '<C-o>'), true);
  assert.equal(ed.adapter.getCursor().line, 4);
});
