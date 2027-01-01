// The prod form offers the release configurations of the project's Dataform
// repository: asked for when the form opens, filled in only when one is
// picked, and never over something the user typed.

import { test } from 'node:test';
import assert from 'node:assert/strict';
import { S } from '../assets/state.js';
import { suggestions } from '../assets/prod-options.js';
import { Suggest, askReleases, prodFields, prodOptionsOf } from '../assets/prod-form-view.js';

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

test('one that builds the default targets says to leave the boxes empty', () => {
  const v = Suggest({ holder: {}, f: { ...empty }, releases: [plain] });
  assert.match(text(v), /builds the default targets, so leave the boxes empty/);
  assert.equal(buttons(v).length, 0);
});

test('they are asked for once a project, and again after a failure', async () => {
  const answers = [() => { throw new Error('offline'); }, () => ({ releases: [], why: 'no sign-in' }), () => ({ releases: [production] })];
  const asked = [];
  globalThis.fetch = async (path) => {
    asked.push(path);
    const body = JSON.stringify(answers[asked.length - 1]());
    return { ok: true, status: 200, headers: new Headers({ 'Content-Type': 'application/json' }), text: async () => body, json: async () => JSON.parse(body) };
  };
  Object.assign(S, { mode: 'project', boot: { root: '/work/orders' } });
  await askReleases();
  await askReleases();
  assert.deepEqual(await askReleases(), [production]);
  assert.deepEqual(await askReleases(), [production]);
  assert.deepEqual(asked, Array(3).fill('/api/target/suggest'));
});
