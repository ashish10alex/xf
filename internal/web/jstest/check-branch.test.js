// Check: this branch, in the palette: one press runs both checks and opens
// the Checks page, and the rail has an icon for the page.

import { test, beforeEach } from 'node:test';
import assert from 'node:assert/strict';
import { S, onRedraw, paletteCommands } from '../assets/state.js';
import { answerProd, checkBranch, prodBusy, closeChecks, onProgress, openChecks, openCheck, openCost, openImpact } from '../assets/checks.js';
import { ImpactReport } from '../assets/check-reports.js';
import { Rail } from '../assets/tree-view.js';

let asked; // the requests, each with answer(reply) and fail(message)
globalThis.fetch = (path, init = {}) => new Promise((resolve) => {
  const body = init.body ? JSON.parse(init.body) : {};
  const send = (v, status = 200) => resolve(new Response(JSON.stringify(v), { status, headers: { 'Content-Type': 'application/json' } }));
  const a = { path, body, answer: (v) => send(v), fail: (kind) => send({ error: 'failed', kind }, 500) };
  if (/^\/api\/(impact|cost|prod|defer|compile)$/.test(path)) asked.push(a);
  else send({});
});
const settle = () => new Promise((r) => setTimeout(r, 5));
const paths = () => asked.map((a) => a.path);
const to = (which) => asked.filter((a) => a.path === '/api/' + which);
const report = (signature, extra) => ({ signature, ...extra });
const done = (signature, token) => ({ report: report(signature), token, api: false, base: 'main', prodOnly: false });

beforeEach(() => {
  asked = [];
  Object.assign(S, {
    mode: 'project', caps: { impact: true, cost: true, warehouse: 'bigquery' }, boot: { backend: 'dataform', defaultBranch: 'main' },
    flags: { api: false }, state: { impactSig: 'new' }, impact: null, cost: null, costProdOnly: false,
    checks: null, overlay: null, prod: null, zoomed: false, open: [], branch: [{ text: '⎇ feat/orders' }, { text: ' ●2' }],
  });
});

test('one press starts both checks and opens the page, and neither cancels the other', async () => {
  checkBranch();
  await settle();
  assert.deepEqual(paths(), ['/api/impact', '/api/cost']);
  assert.equal(S.checks, 'impact');
  assert.ok(S.impact.loading && S.cost.loading);
  assert.notEqual(S.impact.token, S.cost.token);

  // Each has its own progress, whichever tab shows.
  onProgress({ token: S.cost.token, steps: [{ label: 'Dry running' }], ahead: [] });
  assert.equal(S.cost.steps.length, 1);
  assert.equal(S.impact.steps.length, 0);
  openCost();
  openImpact();
  await settle();
  assert.equal(asked.length, 2, 'switching tabs starts nothing');

  to('cost')[0].answer(report('new'));
  await settle();
  assert.ok(S.impact.loading);
  assert.equal(S.cost.report.signature, 'new');
  assert.equal(S.checks, 'impact', 'the one that ends leaves the tab alone');
  to('impact')[0].answer(report('new'));
  await settle();
  assert.equal(S.impact.report.signature, 'new');
});

test('a press while one runs or is current starts only the other', async () => {
  S.cost = done('new', '90');
  checkBranch();
  await settle();
  assert.deepEqual(paths(), ['/api/impact']);
  closeChecks();
  checkBranch();
  await settle();
  assert.equal(asked.length, 1, 'both are running or current');
  assert.equal(S.checks, 'impact');
});

test('the prod options are asked for once, then both checks run', async () => {
  for (const dismiss of [true, false]) {
    for (const first of ['impact', 'cost']) {
      asked = [];
      Object.assign(S, { impact: null, cost: null, prod: null, overlay: null, checks: null });
      checkBranch();
      await settle();
      const [impact] = to('impact'), [cost] = to('cost');
      (first === 'impact' ? impact : cost).answer({ prod: true });
      await settle();
      const shown = first === 'impact';
      assert.equal(S.overlay, shown ? 'prod' : null, 'only the tab showing asks');
      if (!shown) {
        impact.answer({ prod: true });
        await settle();
        assert.equal(S.overlay, 'prod');
      }
      const answering = answerProd(dismiss);
      await settle();
      to('prod')[0].answer({ message: 'saved' });
      await answering;
      if (shown) cost.answer({ prod: true }); // late: asked before the answer
      await settle();
      assert.equal(S.overlay, null, 'not asked twice');
      assert.equal(to('impact').length, 2);
      assert.equal(to('cost').length, 2);
      assert.ok(S.impact.loading && S.cost.loading);
      assert.equal(S.checks, 'impact');
    }
  }
});

test('the prod prompt of a check already running restarts both after a press', async () => {
  openImpact();
  await settle();
  checkBranch();
  await settle();
  to('cost')[0].answer({ prod: true });
  to('impact')[0].answer({ prod: true });
  await settle();
  const answering = answerProd(true);
  await settle();
  to('prod')[0].answer({});
  await answering;
  await settle();
  assert.deepEqual([to('impact').length, to('cost').length], [2, 2]);
});

test('I alone still runs only its check after the prod prompt', async () => {
  openImpact();
  await settle();
  to('impact')[0].answer({ prod: true });
  await settle();
  const answering = answerProd(true);
  await settle();
  to('prod')[0].answer({});
  await answering;
  await settle();
  assert.deepEqual([to('impact').length, to('cost').length], [2, 0]);
});

test('a press checks a failed or outdated report afresh, on a warehouse that bills too', async () => {
  S.impact = { err: { kind: 'query', message: 'x' }, token: '91', api: false, base: 'main', prodOnly: false };
  S.cost = done('old', '92');
  S.caps.warehouse = 'snowflake';
  checkBranch();
  await settle();
  assert.deepEqual(asked.map((a) => [a.path, a.body.refresh]), [['/api/impact', true], ['/api/cost', true]]);

  // One the server kept from before the branch moved on is, too.
  asked = [];
  S.impact = S.cost = null;
  checkBranch();
  await settle();
  to('cost')[0].answer(report('old', { stale: true }));
  await settle();
  assert.deepEqual(to('cost').map((a) => a.body.refresh), [false, true]);
  assert.equal(S.checks, 'impact');
});

test('a press asks for the kept report when only another comparison was stale or failed', async () => {
  const another = [
    ['another base', { base: 'develop' }], ['the pushed branch', { api: true }], ['prod only', { prodOnly: true }],
  ];
  for (const warehouse of ['snowflake', 'databricks']) {
    for (const [name, differs] of another) {
      for (const was of [done('old', '95'), { err: { kind: 'compile', message: 'x' }, token: '95', api: false, base: 'main', prodOnly: false }]) {
        asked = [];
        S.caps.warehouse = warehouse;
        S.impact = { ...was, ...differs, prodOnly: false };
        S.cost = { ...was, ...differs };
        if (name === 'prod only') S.impact = null;
        checkBranch();
        await settle();
        assert.deepEqual(asked.map((a) => [a.path, a.body.refresh]), [['/api/impact', false], ['/api/cost', false]], `${warehouse}, ${name}`);
      }
    }
  }
});

test('the prod prompt takes one answer', async () => {
  const prompt = async () => {
    asked = [];
    Object.assign(S, { impact: null, cost: null, prod: null, overlay: null, checks: null });
    checkBranch();
    await settle();
    to('impact')[0].answer({ prod: true });
    to('cost')[0].answer({ prod: true });
    await settle();
    assert.equal(S.overlay, 'prod');
    assert.equal(prodBusy(S.prod), false);
  };
  for (const [first, second] of [[true, true], [false, true], [true, false], [false, false]]) {
    await prompt();
    const answers = [answerProd(first), answerProd(second)];
    assert.equal(prodBusy(S.prod), true);
    await settle();
    assert.equal(to('prod').length, 1);
    assert.equal(!!to('prod')[0].body.dismiss, first);
    to('prod')[0].answer({});
    await Promise.all(answers);
    await settle();
    assert.deepEqual([to('impact').length, to('cost').length], [2, 2]);
    assert.equal(S.overlay, null);
    await answerProd(true); // the prompt has gone
    assert.equal(to('prod').length, 1);
  }

  // A save that fails can be tried again.
  await prompt();
  const failing = answerProd(false);
  await settle();
  to('prod')[0].fail('');
  await failing;
  assert.equal(prodBusy(S.prod), false);
  assert.ok(S.prod.err);

  // The page closed while the answer was on its way: nothing starts.
  for (const dismiss of [true, false]) {
    await prompt();
    const answering = answerProd(dismiss);
    await settle();
    closeChecks();
    to('prod')[0].answer({});
    await answering;
    await settle();
    assert.equal(S.checks, null);
    assert.deepEqual([to('impact').length, to('cost').length], [1, 1]);
  }
});

test("defer to prod's prompt goes as soon as it is dismissed", async () => {
  let drawn = 0;
  onRedraw(() => { drawn++; });
  S.overlay = 'prod';
  S.prod = { after: 'defer', saving: false, err: '' };
  S.caps.defer = true;
  const answering = answerProd(true);
  await settle();
  const before = drawn;
  to('prod')[0].answer({});
  await answering; // /api/defer hasn't answered
  await settle();
  assert.equal(to('defer').length, 1);
  assert.equal(S.overlay, null);
  assert.ok(drawn > before, 'drawn without it');
  onRedraw(() => {});
});

test('a login refused is an error on each tab, and the next press checks both again', async () => {
  checkBranch();
  await settle();
  for (const w of ['impact', 'cost']) to(w)[0].fail('auth');
  await settle();
  for (const w of ['impact', 'cost']) {
    assert.equal(S[w].loading, false);
    assert.equal(S[w].err.kind, 'auth');
  }
  checkBranch();
  await settle();
  for (const w of ['impact', 'cost']) {
    assert.equal(to(w)[1].body.refresh, true);
    to(w)[1].answer(report('new'));
  }
  await settle();
  for (const w of ['impact', 'cost']) assert.deepEqual([S[w].err, S[w].report.signature], [null, 'new']);
});

test('whichever tab asks for the prod options, both checks start again', async () => {
  checkBranch();
  await settle();
  to('cost')[0].answer({ prod: true }); // not showing, so not asked
  await settle();
  openCost();
  await settle();
  to('impact')[0].answer({ prod: true });
  to('cost')[1].answer({ prod: true });
  await settle();
  assert.equal(S.prod.after, 'cost');
  const answering = answerProd(true);
  await settle();
  to('prod')[0].answer({});
  await answering;
  await settle();
  assert.deepEqual([to('impact').length, to('cost').length], [2, 3]);
  assert.ok(S.impact.loading && S.cost.loading);
  assert.equal(S.checks, 'cost');

  // The page closed since the press: C alone is C alone.
  closeChecks();
  Object.assign(S, { impact: null, cost: null });
  checkBranch();
  await settle();
  closeChecks();
  Object.assign(S, { impact: null, cost: null });
  asked = [];
  openCost();
  await settle();
  to('cost')[0].answer({ prod: true });
  await settle();
  assert.equal(S.prod.both, false);
});

test("a window's tokens are its own", async () => {
  checkBranch();
  await settle();
  const [a, b] = [S.impact.token, S.cost.token].map((t) => /^(\w{8})-\d+$/.exec(t));
  assert.ok(a && b);
  assert.equal(a[1], b[1]);
});

test('a project with one check runs that one', async () => {
  S.caps.impact = false;
  checkBranch();
  await settle();
  assert.deepEqual(paths(), ['/api/cost']);
  assert.equal(S.checks, 'cost');
});

// The vnodes of a drawn tree, components left undrawn.
function nodes(v, out = []) {
  if (Array.isArray(v)) v.forEach((c) => nodes(c, out));
  else if (v && v.props) { out.push(v); nodes(v.props.children, out); }
  return out;
}
const text = (v) => (Array.isArray(v) ? v.map(text).join('') : v && v.props ? text(v.props.children) : v === 0 || v ? String(v === true ? '' : v) : '');
const buttons = (v) => nodes(v).filter((n) => n.type === 'button');

test("the rail's icon names the keys and opens the tab shown last", async () => {
  const icon = () => buttons(Rail()).find((b) => /^Checks/.test(b.props.title));
  assert.equal(icon().props.title, 'Checks: column impact (I), query cost (C)');
  assert.equal(icon().props['aria-label'], icon().props.title);
  S.caps = { cost: true };
  assert.equal(icon().props.title, 'Checks: query cost (C)');
  S.caps = {};
  assert.equal(icon(), undefined);

  S.caps = { impact: true, cost: true };
  await Promise.race([openCheck('cost'), settle()]);
  closeChecks();
  openChecks();
  assert.equal(S.checks, 'cost');
  S.caps = { impact: true };
  openChecks();
  assert.equal(S.checks, 'impact');
});

test('the palette has the command', async () => {
  const command = () => paletteCommands().find((c) => c.title.startsWith('Check: this branch'));
  command().run();
  await settle();
  assert.equal(asked.length, 2);
  assert.equal(command().title, 'Check: this branch (column impact and query cost)');
  S.caps = { cost: true };
  assert.equal(command().title, 'Check: this branch (query cost)');
  S.caps = {};
  assert.equal(command(), undefined);
});

test('missing Data Lineage access is said, with a request to copy', async () => {
  const copied = [];
  globalThis.window.isSecureContext = true;
  Object.defineProperty(globalThis.navigator, 'clipboard', { configurable: true, value: { writeText: async (t) => { copied.push(t); } } });
  const page = { Title: 't', Summary: 's', Context: 'c', Verdict: 'ok', Rows: [], Readers: [], Legend: [], Notes: [] };
  const shown = ImpactReport({ o: { report: { empty: true, page: { ...page, Access: { Text: 'some readers may be missing', Request: 'role please' } } } } });
  assert.match(text(shown), /some readers may be missing/);
  buttons(shown).find((b) => text(b) === 'Copy a request for an admin').props.onClick();
  await settle();
  assert.deepEqual(copied, ['role please']);
  assert.equal(buttons(ImpactReport({ o: { report: { empty: true, page } } })).length, 0);
});

test('nothing to compare on the default branch has no "nothing changed" line', () => {
  const page = { Title: 't', Summary: "You're on main", Context: '', Rows: [], Readers: [], Legend: [], Notes: [] };
  const shown = (Verdict) => text(ImpactReport({ o: { report: { empty: true, page: { ...page, Verdict } } } }));
  assert.match(shown('ok'), /No table, view or incremental table changed/);
  assert.doesNotMatch(shown('none'), /No table, view/);
});
