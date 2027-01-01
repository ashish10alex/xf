// The settings page of a project opened after another's: nothing of the
// first one's settings, or of what was typed into its prod form, may reach
// the second's form, which saves itself on leaving it.

import { test, beforeEach } from 'node:test';
import assert from 'node:assert/strict';
import { S } from '../assets/state.js';
import { SET, openSettings, closeSettings, hasProject, save } from '../assets/settings.js';
import { ProdRow } from '../assets/settings-view.js';
import { prodFields } from '../assets/prod-form-view.js';

const A = { root: '/work/a', prod: '--default-database=a-prod' };
const B = { root: '/work/b', prod: '--default-database=b-prod' };
const blank = { root: '/work/blank', prod: null };
const KEY = 'prodCompilerOptions';

const settingsOf = (p) => ({
  root: p.root, levels: [{ level: 'user' }, { level: 'project', found: true }], warnings: [], pending: [],
  keys: [{ key: KEY, section: 'Dataform', value: p.prod || '', project: p.prod, user: null }],
});

// gets are the settings asked for and not answered yet, posts what was
// saved; the page's other requests fail.
let gets = [], posts = [];
beforeEach(() => {
  gets = []; posts = [];
  Object.assign(SET, { open: false, data: null, prodForm: null, tab: 'project', mode: 'ui' });
  globalThis.fetch = (path, opts) => {
    if (path !== '/api/settings') return Promise.reject(new Error('not here'));
    return new Promise((resolve) => {
      const r = { body: opts && opts.body ? JSON.parse(opts.body) : null,
        answer: (p) => resolve({ ok: true, status: 200, text: async () => JSON.stringify({ ...settingsOf(p), saved: 'config.json' }) }) };
      (r.body ? posts : gets).push(r);
    });
  };
});
const settled = () => new Promise((r) => { setTimeout(r, 0); });
const open = (p) => Object.assign(S, { mode: 'project', boot: { root: p.root } });

// draw draws the prod row as the page does, when it does, and answers with
// its boxes and what leaving them does.
function draw() {
  const k = SET.data && SET.data.keys.find((x) => x.key === KEY);
  if (!k || !hasProject()) return null;
  const form = [].concat(ProdRow({ k, i: 0 }).props.children).find((c) => c && c.props && c.props.holder).props;
  return { f: prodFields(form.holder, form.options), type: form.onInput, leave: form.onDone };
}

async function show(p) {
  open(p);
  openSettings('settings');
  const early = draw(); // openSettings draws before the settings are read
  gets.at(-1).answer(p);
  await settled();
  return { early, form: draw() };
}

for (const [from, to, want] of [[A, B, 'b-prod'], [A, blank, ''], [blank, A, 'a-prod']]) {
  test(`typed in ${from.root}, closed without leaving the box, then ${to.root}`, async () => {
    const { form } = await show(from);
    form.f.project = 'typed-there';
    form.type();
    closeSettings(); // ctrl+, and ctrl+q: no blur, so nothing is saved
    const next = await show(to);
    assert.equal(next.early, null);
    assert.equal(next.form.f.project, want);
    next.form.leave(false);
    await settled();
    assert.deepEqual(posts, []);
  });
}

test('what was typed stays while the same project is open', async () => {
  const { form } = await show(A);
  form.f.project = 'half-typed';
  form.type();
  closeSettings();
  assert.equal((await show(A)).form.f.project, 'half-typed');
});

test("an answer for the project open before isn't taken for this one's", async () => {
  open(A);
  openSettings('settings');
  closeSettings();
  const { form } = await show(B);
  gets[0].answer(A);
  await settled();
  assert.equal(SET.data.root, B.root);
  assert.equal(SET.tab, 'project');
  // Nor is a save's.
  save(SET.data.keys[0], '--default-database=b-two', false, true);
  open(A);
  posts[0].answer(B);
  await settled();
  assert.equal(SET.data.keys[0].project, B.prod);
  assert.equal(form.f.project, 'b-prod');
});

test('the boxes of a form drawn in another project are not being edited', () => {
  open(A);
  const holder = {};
  prodFields(holder, A.prod);
  holder.editing = true;
  open(B);
  assert.equal(prodFields(holder, B.prod).project, 'b-prod');
  assert.equal(holder.editing, false);
});
