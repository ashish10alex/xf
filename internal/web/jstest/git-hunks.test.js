import { test } from 'node:test';
import assert from 'node:assert/strict';
import * as cm from '../assets/vendor/codemirror.mjs';
import { hunksOf, textOf, gitHunks, setBase, setDiffMode, onHunks, hunkUnder, undoHunk, jumpToHunk } from '../assets/git-hunks.js';

// fresh is hunksOf with the base given as a Text, so it never reads the
// memo of the last base string.
const doc = (s) => cm.Text.of(s.split('\n'));
const fresh = (base, text) => hunksOf(doc(base), text);
const shape = (hunks) => hunks.map(({ start, added, removed }) => ({ start, added, removed }));

test('the same base string gives the same Text', () => {
  const base = 'select a\nfrom t';
  const t = textOf(base);
  assert.equal(textOf(base), t);
  assert.equal(t.toString(), base);
});

test('the editor Text comes back as it is and keeps the base', () => {
  const base = 'a\nb';
  const t = textOf(base);
  const d = doc('a\nc');
  assert.equal(textOf(d), d);
  assert.equal(textOf(base), t);
});

test('a different base string builds its own Text', () => {
  const t = textOf('a\nb');
  const u = textOf('a\nc');
  assert.notEqual(u, t);
  assert.equal(u.toString(), 'a\nc');
  const again = textOf('a\nb');
  assert.notEqual(again, u);
  assert.equal(again.toString(), 'a\nb');
});

test('the same base against two docs gives what two fresh calls give', () => {
  const base = 'select a\nfrom t\nwhere x = 1\norder by a';
  const docA = doc('select a, b\nfrom t\nwhere x = 1\norder by a');
  const docB = doc('select a\nfrom t\norder by a\nlimit 10');
  const a = hunksOf(base, docA);
  const b = hunksOf(base, docB);
  assert.deepEqual(shape(a), shape(fresh(base, docA)));
  assert.deepEqual(shape(b), shape(fresh(base, docB)));
  assert.notDeepEqual(shape(a), shape(b));
});

test('a different base never reads the first base\'s Text', () => {
  const text = doc('one\ntwo\nthree');
  const base1 = 'one\ntwo\nthree';
  const base2 = 'zero\none\nthree';
  assert.deepEqual(hunksOf(base1, text), []);
  const h2 = hunksOf(base2, text);
  // Had the memo given base1's Text, there would be no hunks.
  assert.notDeepEqual(h2, []);
  assert.deepEqual(shape(h2), shape(fresh(base2, text)));
  // base1 again after base2 took the memo: built again, still no hunks.
  assert.deepEqual(hunksOf(base1, text), []);
});

test('a string doc takes the memo and the base is built again', () => {
  const base = 'a\nb\nc';
  assert.deepEqual(shape(hunksOf(base, 'a\nx\nc')), shape(fresh(base, 'a\nx\nc')));
  assert.equal(textOf('a\nx\nc').toString(), 'a\nx\nc');
  assert.equal(textOf(base).toString(), base);
  assert.deepEqual(shape(hunksOf(base, doc('a\nb\nc\nd'))), shape(fresh(base, doc('a\nb\nc\nd'))));
});

const makeView = (text) => ({
  state: cm.EditorState.create({ doc: doc(text), extensions: gitHunks() }),
  dispatch(spec) { this.state = this.state.update(spec).state; },
});

const fieldOf = (view) => {
  let val;
  onHunks(view, (v) => { val = v; });
  onHunks(view, null);
  return val;
};

const fullShape = (hunks) => hunks.map(({ start, added, removed, chunk }) => ({
  start,
  added,
  removed,
  fromA: chunk.fromA,
  toA: chunk.toA,
  fromB: chunk.fromB,
  toB: chunk.toB,
}));

test('incremental Chunk.updateB matches full hunksOf across insertions, deletions, multi-line edits, and base resets', () => {
  const base = [
    'SELECT',
    '  id,',
    '  name,',
    '  email,',
    '  created_at',
    'FROM users',
    'WHERE active = true',
    'ORDER BY id;',
  ].join('\n');
  const view = makeView(base);

  const origBuild = cm.Chunk.build;
  const origUpdateB = cm.Chunk.updateB;
  let buildCalls = 0;
  let updateBCalls = 0;
  cm.Chunk.build = (...args) => { buildCalls++; return origBuild.apply(cm.Chunk, args); };
  cm.Chunk.updateB = (...args) => { updateBCalls++; return origUpdateB.apply(cm.Chunk, args); };

  try {
    setBase(view, base);
    setDiffMode(view, 'inline');
    assert.equal(buildCalls, 1);
    assert.equal(updateBCalls, 0);
    assert.deepEqual(fieldOf(view).hunks, []);

    const checkStep = (changes) => {
      const prevBuilds = buildCalls;
      const prevUpdates = updateBCalls;
      view.dispatch({ changes });
      assert.equal(buildCalls, prevBuilds, 'edits must not call Chunk.build');
      assert.equal(updateBCalls, prevUpdates + 1, 'edits must use Chunk.updateB');
      const expected = origBuild.call(cm.Chunk, doc(base), view.state.doc, { scanLimit: 500, timeout: 200 });
      const actual = fieldOf(view).hunks;
      assert.deepEqual(
        fullShape(actual),
        expected.map((c) => {
          const b = view.state.doc;
          const a = doc(base);
          const start = c.fromB > b.length ? b.lines : b.lineAt(c.fromB).number - 1;
          return {
            start,
            added: c.toB > c.fromB ? b.lineAt(c.endB).number - start : 0,
            removed: c.toA > c.fromA ? a.sliceString(c.fromA, c.endA).split('\n') : [],
            fromA: c.fromA,
            toA: c.toA,
            fromB: c.fromB,
            toB: c.toB,
          };
        }),
      );
    };

    // Mid-line insertion
    checkStep({ from: view.state.doc.line(3).to, insert: ' /* user name */' });
    // Multi-line insertion at top (line 1)
    checkStep({ from: 0, insert: '-- header 1\n-- header 2\n' });
    // Multi-line deletion in middle
    checkStep({ from: view.state.doc.line(6).from, to: view.state.doc.line(8).from, insert: '' });
    // Multi-line append at end
    checkStep({ from: view.state.doc.length, insert: '\nLIMIT 100\nOFFSET 0' });
    // Revert everything back to base
    checkStep({ from: 0, to: view.state.doc.length, insert: base });
    assert.deepEqual(fieldOf(view).hunks, []);

    // Base reset falls back to Chunk.build once and clears stale chunks.
    const nextBase = base + '\n-- old tail';
    setBase(view, nextBase);
    assert.equal(buildCalls, 2);
    assert.equal(fieldOf(view).hunks.length, 1);

    // Clearing base sets chunks/hunks to null without building.
    setBase(view, null);
    assert.equal(buildCalls, 2);
    assert.equal(fieldOf(view).hunks, null);
  } finally {
    cm.Chunk.build = origBuild;
    cm.Chunk.updateB = origUpdateB;
  }
});

test('composed pending changes update incrementally via Chunk.updateB when peek/diff is closed', () => {
  const base = 'line 1\nline 2\nline 3\nline 4\nline 5\nline 6';
  const view = makeView(base);

  const origBuild = cm.Chunk.build;
  const origUpdateB = cm.Chunk.updateB;
  let buildCalls = 0;
  let updateBCalls = 0;
  cm.Chunk.build = (...args) => { buildCalls++; return origBuild.apply(cm.Chunk, args); };
  cm.Chunk.updateB = (...args) => { updateBCalls++; return origUpdateB.apply(cm.Chunk, args); };

  try {
    setBase(view, base);
    assert.equal(buildCalls, 1);

    // Three separate edits while peek/diff are closed compose into pending ChangeDesc.
    view.dispatch({ changes: { from: view.state.doc.line(2).to, insert: ' edited' } });
    view.dispatch({ changes: { from: view.state.doc.line(4).from, to: view.state.doc.line(5).from, insert: '' } });
    view.dispatch({ changes: { from: view.state.doc.length, insert: '\nline 7' } });
    assert.equal(buildCalls, 1);
    assert.equal(updateBCalls, 0);

    // hunkUnder / jumpToHunk / undoHunk resolve incrementally via Chunk.updateB, never Chunk.build.
    view.dispatch({ selection: { anchor: view.state.doc.line(2).from } });
    assert.equal(hunkUnder(view), true);
    assert.equal(buildCalls, 1);
    assert.ok(updateBCalls >= 1);

    jumpToHunk(view, 1);
    assert.equal(buildCalls, 1);
    const incHunks = fieldOf(view).hunks;
    // Restore origBuild temporarily to compare against fresh hunksOf.
    cm.Chunk.build = origBuild;
    assert.deepEqual(shape(incHunks), shape(fresh(base, view.state.doc)));

    // Undo the hunk under cursor and verify hunk count drops cleanly.
    cm.Chunk.build = (...args) => { buildCalls++; return origBuild.apply(cm.Chunk, args); };
    const beforeCount = incHunks.length;
    undoHunk(view);
    assert.equal(buildCalls, 1);
    assert.equal(fieldOf(view).hunks.length, beforeCount - 1);
  } finally {
    cm.Chunk.build = origBuild;
    cm.Chunk.updateB = origUpdateB;
  }
});
