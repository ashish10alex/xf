// The prod form offers the release configurations of the project's Dataform
// repository: asked for when the form opens, filled in only when one is
// picked, and never over something the user typed.

import { test, beforeEach } from 'node:test';
import assert from 'node:assert/strict';
import { S } from '../assets/state.js';
import { prodBusy } from '../assets/checks.js';
import { suggestions } from '../assets/prod-options.js';
import { Suggest, askReleases, releasesNow, prodFields, prodOptionsOf } from '../assets/prod-form-view.js';

const production = { name: 'production', gitCommitish: 'main', options: '--default-database=acme-data-prod --vars="who=it is"', noFlag: ['pipelineConfig'] };
const staging = { name: 'staging', options: '--default-database=acme-stg' };
const plain = { name: 'plain', options: '' };
const empty = { project: '', dataset: '', more: '' };

test('offered while the boxes are empty or hold one of them, not over what was typed', () => {
  const all = [production, staging];
  assert.deepEqual(suggestions(all, empty), { offers: all, picked: null });
  assert.deepEqual(suggestions(all, { ...empty, project: 'acme-stg' }), { offers: all, picked: staging });
  assert.deepEqual(suggestions(all, { ...empty, project: 'acme-s' }), { offers: [], picked: null });
  assert.deepEqual(suggestions(null, empty), { offers: [], picked: null });
});

// text is a vnode's text, and buttons its buttons.
const kids = (v) => (v && v.props ? [].concat(v.props.children ?? []) : Array.isArray(v) ? v : []);
const text = (v) => (typeof v === 'string' || typeof v === 'number' ? String(v) : kids(v).map(text).join(''));
const buttons = (v) => (v && v.type === 'button' ? [v] : kids(v).flatMap(buttons));

test('use fills the boxes, says where they came from, and another can be used instead', () => {
  const holder = {};
  const f = prodFields(holder, '');
  let told = 0;
  const draw = () => Suggest({ holder, f, releases: [production, staging], onInput: () => { told++; } });
  let v = draw();
  assert.match(text(v), /release configuration "production" \(main\): --default-database=acme-data-prod/);
  assert.match(text(v), /pipelineConfig, which dataform compile has no flag for/);
  assert.equal(prodOptionsOf(holder), ''); // nothing filled in by itself
  buttons(v)[0].props.onClick();
  assert.equal(prodOptionsOf(holder), production.options);
  assert.deepEqual([f.project, holder.more, holder.focusProject, told], ['acme-data-prod', true, true, 1]);
  v = draw();
  assert.match(text(v), /✓ from release configuration "production"/);
  assert.equal(buttons(v).length, 1);
  buttons(v)[0].props.onClick();
  assert.equal(prodOptionsOf(holder), staging.options);
  f.project = 'mine';
  assert.equal(draw(), null);
});

test("use can't be picked while the prompt's answer is on its way, as its boxes can't", () => {
  const draw = (disabled) => buttons(Suggest({ holder: {}, f: { ...empty }, releases: [production], disabled }))[0];
  for (const busy of [{ saving: true }, { leaving: true }]) assert.equal(draw(prodBusy(busy)).props.disabled, true);
  assert.equal(draw(prodBusy({})).props.disabled, false);
});

test('one that builds the default targets says to leave the boxes empty', () => {
  const v = Suggest({ holder: {}, f: { ...empty }, releases: [plain] });
  assert.match(text(v), /builds the default targets, so leave the boxes empty/);
  assert.equal(buttons(v).length, 0);
});

test('on the settings page, where empty boxes save nothing, it points to the link that does', () => {
  const v = Suggest({ holder: {}, f: { ...empty }, releases: [plain], unset: true });
  assert.match(text(v), /click “set: the default targets are prod”/);
  assert.doesNotMatch(text(v), /leave the boxes empty/);
});

test("another project's form starts from its own options", () => {
  const holder = {};
  open('/work/a');
  prodFields(holder, '').project = 'a-prod';
  assert.equal(prodFields(holder, '').project, 'a-prod');
  open('/work/b');
  assert.equal(prodFields(holder, '').project, '');
});

// open makes root the open project, and requests are those made and not
// answered yet, by answer(body).
const open = (root) => Object.assign(S, { mode: 'project', boot: { root } });
let requests = [];
beforeEach(() => {
  requests = [];
  globalThis.fetch = (path) => new Promise((resolve, reject) => {
    assert.equal(path, '/api/target/suggest');
    requests.push({
      answer: (body) => resolve({ ok: true, status: 200, text: async () => JSON.stringify(body) }),
      fail: () => reject(new Error('offline')),
    });
  });
});
const settled = () => new Promise((r) => { setTimeout(r, 0); });

test('they are asked for once a project, and again after a failure', async () => {
  open('/once');
  askReleases(); askReleases();
  assert.equal(requests.length, 1);
  requests[0].fail();
  await settled();
  askReleases();
  requests[1].answer({ releases: [], why: 'no sign-in' });
  await settled();
  askReleases();
  requests[2].answer({ releases: [production] });
  await settled();
  assert.deepEqual(releasesNow(), [production]);
  askReleases();
  assert.equal(requests.length, 3);
});

test("once another project is open, the first one's aren't offered", async () => {
  open('/first');
  askReleases();
  requests[0].answer({ releases: [production] });
  await settled();
  assert.deepEqual(releasesNow(), [production]);
  open('/second');
  assert.equal(releasesNow(), null); // before it is asked about
  askReleases();
  assert.equal(releasesNow(), null); // while it is
  requests[1].answer({ releases: [staging] });
  await settled();
  assert.deepEqual(releasesNow(), [staging]);
});

test('an answer that comes after the project was switched is dropped', async () => {
  open('/slow');
  askReleases();
  open('/other'); // its form isn't open
  requests[0].answer({ releases: [production] });
  await settled();
  assert.equal(releasesNow(), null);
  open('/slow');
  askReleases(); // asked again
  assert.equal(requests.length, 2);
  requests[1].answer({ releases: [staging] });
  await settled();
  assert.deepEqual(releasesNow(), [staging]);
});

test('a late answer never replaces a newer one', async () => {
  open('/x');
  askReleases();
  open('/y');
  askReleases();
  open('/x');
  askReleases();
  requests[2].answer({ releases: [staging] });
  await settled();
  requests[1].answer({ releases: [plain] });
  requests[0].answer({ releases: [production] });
  await settled();
  assert.deepEqual(releasesNow(), [staging]);
  askReleases();
  assert.equal(requests.length, 3);
});
