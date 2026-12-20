// One thing has one card: K's takes the place of the one the mouse shows,
// and the mouse resting on what K's card is on doesn't show it again.

import { test, beforeEach } from 'node:test';
import assert from 'node:assert/strict';
import * as cm from '../assets/vendor/codemirror.mjs';
import { hooks } from '../assets/state.js';
import { SRC } from '../assets/source.js';
import '../assets/source-smart.js';
import { completionExtensions, hoverAtCursor, unlessCarded, clearMetaCache } from '../assets/scratch-complete.js';

const okJSON = (body) => new Response(JSON.stringify(body), { status: 200, headers: { 'Content-Type': 'application/json' } });

globalThis.fetch = async (url) => {
  url = String(url);
  if (url.startsWith('/api/source/refs')) return okJSON({ refs: [{ from: 16, to: 29, project: 'p', dataset: 'd', table: 'orders', hasTable: true }], js: [], own: [] });
  if (url.startsWith('/api/scratch/meta/table')) return okJSON({ project: 'p', dataset: 'd', table: 'orders', detail: { schema: [{ name: 'id', type: 'INT64' }] } });
  return okJSON({});
};

// viewOf is as much of an editor's view as K needs: its state, and the
// transactions K makes.
function viewOf(doc, head, extensions) {
  const v = {
    state: cm.EditorState.create({ doc, selection: { anchor: head }, extensions }),
    trs: [],
    dispatch(spec) { const tr = v.state.update(spec); v.trs.push(tr); v.state = tr.state; },
    focus() {},
  };
  return v;
}

const closesHover = (tr) => tr.effects.includes(cm.closeHoverTooltips);

async function until(ok) {
  for (let i = 0; i < 200 && !ok(); i++) await new Promise((r) => setTimeout(r, 5));
}

beforeEach(() => clearMetaCache());

test("K's card closes the mouse's in Scratch", async () => {
  const v = viewOf('select * from `p.d.orders`', 18, completionExtensions());
  assert.equal(await hoverAtCursor(v), true);
  assert.equal(v.trs.length, 1);
  assert.ok(closesHover(v.trs[0]));
  await hoverAtCursor(v); // off again: nothing for the mouse's to make way for
  assert.equal(v.trs.length, 2);
  assert.ok(!closesHover(v.trs[1]));
});

test("K's card closes the mouse's in the source pane", async () => {
  SRC.file = 'definitions/model.sqlx';
  SRC.view = { lang: 'sqlx', file: SRC.file, text: '' };
  hooks.sourceLoaded();
  const v = viewOf('select * from ${ref("orders")}', 22, hooks.sourceExtensions());
  hooks.sourceHover(v);
  await until(() => v.trs.length);
  assert.equal(v.trs.length, 1);
  assert.ok(closesHover(v.trs[0]));
});

test("the mouse shows no second card of what K's is on", async () => {
  const set = cm.StateEffect.define();
  const field = cm.StateField.define({ create: () => null, update: (c, tr) => tr.effects.reduce((a, e) => (e.is(set) ? e.value : a), c) });
  const v = viewOf('select * from a join b', 0, [field]);
  const hover = (tip) => unlessCarded(field, async () => tip)(v, tip ? tip.pos : 0, 1);
  const a = { pos: 14, end: 15 }, b = { pos: 21, end: 22 };
  assert.equal(await hover(a), a);
  assert.equal(await hover(null), null);

  v.dispatch({ effects: set.of(a) });
  assert.equal(await hover({ ...a }), null);
  assert.equal(await hover(b), b); // another table's card still shows beside it
  const label = { pos: 15 };
  assert.equal(await hover(label), label); // the label after it is its own

  // K pressed while the mouse's card is being asked for.
  v.dispatch({ effects: set.of(null) });
  const asked = unlessCarded(field, async () => { v.dispatch({ effects: set.of(b) }); return { ...b }; });
  assert.equal(await asked(v, 21, 1), null);
});
