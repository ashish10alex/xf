// Check this branch: one press runs both checks and opens the Checks page,
// its line says what the branch changes and what is billed, and the rail
// has an icon for the page.

import { test, beforeEach } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { S, onRedraw, branchBills, branchLine, paletteCommands } from '../assets/state.js';
import { answerProd, checkBranch, prodBusy, closeChecks, onProgress, openChecks, openCheck, openCost, openImpact } from '../assets/checks.js';
import { BranchCheck } from '../assets/view.js';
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

test("the line counts the branch's models only when the count is the branch's", () => {
  const line = (branchChanges, more) => { S.state = { branchChanges }; Object.assign(S, more); return branchLine(); };
  const compared = 'feat/orders compared with main';
  assert.deepEqual(line({ head: 'feat/orders', models: 3 }), { count: '3 models changed', compared, none: '' });
  assert.equal(line({ head: 'feat/orders', models: 1, others: 4 }).count, '1 model changed');
  assert.equal(line({ head: 'feat/orders', models: 0, others: 2 }).count, '2 actions changed');
  assert.equal(line({ head: 'feat/orders', models: 0 }).count, 'no models changed');
  // Unknown, or another branch's: what is compared, and no number.
  assert.deepEqual(line(undefined), { count: '', compared, none: '' });
  assert.deepEqual(line({ head: 'feat/two', models: 3 }), { count: '', compared, none: '' });
  assert.deepEqual(line({ head: 'feat/orders', models: 3 }, { flags: { api: true } }), { count: '', compared: 'origin/feat/orders compared with main', none: '' });
  S.flags = { api: false };
  assert.equal(line({ head: 'abc1234', models: 2 }, { branch: [{ text: '⎇ (detached abc1234)' }] }).compared, 'abc1234 compared with main');
  S.flags = { api: true };
  assert.doesNotMatch(line(undefined).compared, /origin\/|compared with/);
  S.flags = { api: false };
  // The default branch.
  S.branch = [{ text: '⎇ main' }];
  assert.deepEqual(line({ head: 'main', models: 0, none: "You're on main" }), { count: '', compared: '', none: "You're on main" });
  assert.deepEqual(line({ head: 'main', models: 2 }), { count: '2 models changed', compared: 'your edits on main', none: '' });
  assert.deepEqual(line(undefined), { count: '', compared: 'on main', none: '' });
});

test('what is billed follows the warehouse', () => {
  assert.match(branchBills()[0], /^dry runs are free; a drop, retype or delete adds a small billed query/);
  S.caps = { cost: true, warehouse: 'bigquery' };
  assert.equal(branchBills()[0], 'dry runs are free');
  for (const warehouse of ['databricks', 'snowflake']) {
    S.caps = { impact: true, cost: true, warehouse };
    assert.match(branchBills()[0], /warehouse, which bills while it runs$/);
    assert.doesNotMatch(branchBills()[0], /dry run/);
  }
  for (const impact of [true, false]) {
    S.caps = { impact, cost: true, warehouse: 'databricks' };
    assert.match(branchBills()[1], /with databricksSystemTables set, it queries system\.query\.history on the SQL warehouse/);
  }
});

// The vnodes of a drawn tree, components left undrawn.
function nodes(v, out = []) {
  if (Array.isArray(v)) v.forEach((c) => nodes(c, out));
  else if (v && v.props) { out.push(v); nodes(v.props.children, out); }
  return out;
}
const text = (v) => (Array.isArray(v) ? v.map(text).join('') : v && v.props ? text(v.props.children) : v === 0 || v ? String(v === true ? '' : v) : '');
const buttons = (v) => nodes(v).filter((n) => n.type === 'button');

test('the button has a name, a description, and its own enter and space', async () => {
  S.state.branchChanges = { head: 'feat/orders', models: 3 };
  const line = BranchCheck();
  const [button] = buttons(line);
  assert.equal(text(button), 'Check this branch');
  const ids = nodes(line).map((n) => n.props.id).filter(Boolean);
  for (const id of button.props['aria-describedby'].split(' ')) assert.ok(ids.includes(id), id);
  assert.match(text(line), /3 models changed · feat\/orders compared with main/);
  let stopped = 0;
  for (const key of ['Enter', ' ', 'j']) button.props.onKeyDown({ key, stopPropagation: () => { stopped++; } });
  assert.equal(stopped, 2);
  button.props.onClick();
  await settle();
  assert.equal(asked.length, 2);
});

test('the button names the checks there are, and describes itself only by what is drawn', () => {
  const cases = [
    [{ impact: true, cost: true, warehouse: 'bigquery' }, /^Column impact and query cost of/],
    [{ impact: true, warehouse: 'bigquery' }, /^Column impact of/],
    [{ cost: true, warehouse: 'bigquery' }, /^Query cost of/],
    [{ cost: true, warehouse: 'databricks' }, /^Query cost of.*databricksSystemTables/],
  ];
  for (const none of ['', "You're on main"]) {
    S.branch = [{ text: '⎇ main' }];
    S.state.branchChanges = { head: 'main', models: none ? 0 : 1, none };
    for (const [caps, title] of cases) {
      S.caps = caps;
      const line = BranchCheck();
      const [button] = buttons(line);
      assert.match(button.props.title, none ? /./ : title);
      const ids = nodes(line).map((n) => n.props.id).filter(Boolean);
      assert.deepEqual(button.props['aria-describedby'].split(' '), ids);
      assert.equal(nodes(line).some((n) => /bc-none/.test(n.props.class)), !!none);
    }
  }
  const css = readFileSync(new URL('../assets/style.css', import.meta.url), 'utf8');
  assert.match(css, /\.bc-none \{[^}]*max-width: none;[^}]*white-space: normal;/, 'what there is to do is said whole');
});

test('no line in a plain folder, outside git or without the checks', () => {
  assert.ok(BranchCheck());
  S.branch = [];
  assert.equal(BranchCheck(), null);
  S.branch = [{ text: '⎇ feat' }];
  S.boot.backend = 'folder';
  assert.equal(BranchCheck(), null);
  S.boot.backend = 'dataform';
  S.caps = {};
  assert.equal(BranchCheck(), null);
});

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
