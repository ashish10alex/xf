// Column hover (source pane and Scratch): which word is a column, which
// table's column it is, and that a hover reuses what completion has asked
// for, so it adds no lookups while editing and none for words that can't be
// columns.

import { test, beforeEach } from 'node:test';
import assert from 'node:assert/strict';
import * as cm from '../assets/vendor/codemirror.mjs';
import { hooks } from '../assets/state.js';
import { SRC } from '../assets/source.js';
import { columnAt } from '../assets/source-smart.js';
import { languageFor } from '../assets/sqlx.js';
import { columnWordAt, columnMatches, columnSummary, ownColumns, clearMetaCache, blank } from '../assets/scratch-complete.js';

const okJSON = (body) => new Response(JSON.stringify(body), { status: 200, headers: { 'Content-Type': 'application/json' } });

let calls;
globalThis.fetch = async (url, opts) => {
  url = String(url);
  calls.push(url);
  if (url.startsWith('/api/source/refs')) {
    const { text } = JSON.parse(opts.body);
    const refs = [];
    for (const m of text.matchAll(/\$\{ref\("(\w+)"\)\}/g)) refs.push({ from: m.index + 2, to: m.index + m[0].length - 1, project: 'p', dataset: 'd', table: m[1], hasTable: true });
    return okJSON({ refs, js: [], own: [{ table: 'model', name: 'CAPAC', description: 'Capacity.' }, { table: 'model', name: 'ship_to.city', description: 'The city.' }] });
  }
  if (url.startsWith('/api/scratch/meta/table')) {
    const table = new URL(url, 'http://x').searchParams.get('table');
    const schema = {
      orders: [
        { name: 'order_id', type: 'INT64', mode: 'REQUIRED', description: 'The order.' },
        { name: 'customer_id', type: 'INT64' },
        { name: 'ship_to', type: 'RECORD', fields: [{ name: 'city', type: 'STRING', description: 'Where it goes.' }] },
      ],
      customers: [
        { name: 'customer_id', type: 'STRING', description: 'The customer.' },
      ],
    }[table] || [];
    return okJSON({ project: 'p', dataset: 'd', table, detail: { schema } });
  }
  return okJSON({});
};

const count = (prefix) => calls.filter((u) => u.startsWith(prefix)).length;

beforeEach(() => {
  calls = [];
  clearMetaCache();
  SRC.file = 'definitions/model.sqlx';
  SRC.view = { lang: 'sqlx', file: SRC.file, text: '' };
  hooks.sourceLoaded();
});

const at = (text, word, nth = 0) => {
  let i = -1;
  for (let n = 0; n <= nth; n++) i = text.indexOf(word, i + 1);
  return i + 1;
};

test('columnWordAt reads a plain, qualified, struct or backticked name', () => {
  const sql = 'select o.order_id, ship_to.city, `my col`, count(x) from t o';
  assert.deepEqual(columnWordAt(sql, at(sql, 'order_id')), { from: 9, to: 17, name: 'order_id', qual: ['o'] });
  assert.deepEqual(columnWordAt(sql, at(sql, 'o.order_id')), { from: 7, to: 8, name: 'o', qual: [] });
  assert.deepEqual(columnWordAt(sql, at(sql, 'city')), { from: 27, to: 31, name: 'city', qual: ['ship_to'] });
  assert.equal(columnWordAt(sql, at(sql, 'my col')).name, 'my col');
  assert.equal(columnWordAt(sql, at(sql, 'count')), null, 'a function call is not a column');
  assert.equal(columnWordAt(sql, sql.indexOf(', ') + 1), null, 'between names');
});

test('columnWordAt finds nothing in a comment or a string once blanked', () => {
  const sql = "select a -- order_id\nfrom t where b = 'order_id'";
  assert.equal(columnWordAt(blank(sql), at(sql, 'order_id')), null);
  assert.equal(columnWordAt(blank(sql), at(sql, 'order_id', 1)), null);
});

test('columnMatches limits a qualified name to its table and walks structs', () => {
  const tables = [
    { name: 'orders', aliases: ['o'], cols: [{ name: 'customer_id', type: 'INT64' }, { name: 'ship_to', type: 'RECORD', fields: [{ name: 'city', type: 'STRING' }] }] },
    { name: 'customers', aliases: ['c'], cols: [{ name: 'customer_id', type: 'STRING' }] },
  ];
  assert.equal(columnMatches(tables, [], 'CUSTOMER_ID').length, 2, 'unqualified: every table, any case');
  assert.deepEqual(columnMatches(tables, ['c'], 'customer_id').map((m) => m.t.name), ['customers']);
  assert.deepEqual(columnMatches(tables, ['o', 'ship_to'], 'city').map((m) => m.f.type), ['STRING']);
  assert.deepEqual(columnMatches(tables, ['ship_to'], 'city').map((m) => m.t.name), ['orders'], 'a struct without its table');
  assert.equal(columnMatches(tables, ['cte'], 'customer_id').length, 0, 'a CTE\'s column is no table\'s');
  assert.equal(columnMatches(tables, ['o'], 'nope').length, 0);
});

const sqlx = 'config {\n  type: "table",\n  description: "order_id"\n}\n-- order_id\nselect o.order_id, c.customer_id, customer_id, o.ship_to.city, count(o.order_id)\nfrom ${ref("orders")} o\njoin ${ref("customers")} c using (customer_id)\nwhere x = "order_id"';

test('the source pane finds a column of the file\'s tables, by alias', async () => {
  const state = cm.EditorState.create({ doc: sqlx, extensions: [languageFor('sqlx')] });
  const one = await columnAt(state, at(sqlx, 'order_id', 2));
  assert.ok(one);
  assert.equal(sqlx.slice(one.from, one.to), 'order_id');
  const c = await columnAt(state, at(sqlx, 'customer_id', 0));
  assert.ok(c, 'c.customer_id');
  const city = await columnAt(state, at(sqlx, 'city'));
  assert.ok(city, 'o.ship_to.city');
});

test('a word in the config, a comment, a string, a function name or not a column asks nothing', async () => {
  const state = cm.EditorState.create({ doc: sqlx, extensions: [languageFor('sqlx')] });
  for (const pos of [at(sqlx, 'order_id', 0), at(sqlx, 'order_id', 1), at(sqlx, 'order_id', 4), at(sqlx, 'count'), at(sqlx, 'description')]) {
    assert.equal(await columnAt(state, pos), null, sqlx.slice(pos - 1, pos + 10));
  }
  assert.equal(calls.length, 0, 'no lookup for words that cannot be columns: ' + calls.join(', '));
  assert.equal(await columnAt(state, at(sqlx, 'select')), null, 'not a column of either table');
});

test('hovering column after column reuses one lookup per table', async () => {
  const state = cm.EditorState.create({ doc: sqlx, extensions: [languageFor('sqlx')] });
  for (const w of ['order_id', 'customer_id', 'city', 'select']) await columnAt(state, at(sqlx, w, w === 'order_id' ? 2 : 0));
  assert.equal(count('/api/source/refs'), 1);
  assert.equal(count('/api/scratch/meta/table'), 2, 'one per table, the cache completion reads');
  assert.ok(calls.every((u) => !u.includes('fresh=1')), 'never a fresh (uncached) lookup');
});

test('the source pane looks columns up only in a .sqlx file or a dbt model', async () => {
  SRC.view = { lang: 'js', file: 'includes/x.js', text: '' };
  const state = cm.EditorState.create({ doc: 'const order_id = 1;' });
  assert.equal(await columnAt(state, 8), null);
  assert.equal(calls.length, 0);
});

test('ownColumns matches the file\'s documented columns by name, any case, and struct fields', () => {
  const own = [{ table: 'm', name: 'CAPAC', description: 'c' }, { table: 'm', name: 'ship_to.city', description: 's' }];
  const names = (word) => ownColumns(own, word).map((o) => o.name);
  assert.deepEqual(names({ qual: [], name: 'capac' }), ['CAPAC']);
  assert.deepEqual(names({ qual: ['ac'], name: 'CAPAC' }), ['CAPAC'], 'through an alias');
  assert.deepEqual(names({ qual: ['o', 'ship_to'], name: 'city' }), ['ship_to.city']);
  assert.deepEqual(names({ qual: [], name: 'city' }), [], 'a field is not a top-level column');
  assert.deepEqual(names({ qual: [], name: 'capacity' }), []);
  assert.deepEqual(ownColumns(undefined, { qual: [], name: 'capac' }), [], 'an answer without own');
});

test('the file\'s own documented column shows even when no table it reads has it', async () => {
  const text = 'select AC.CAPAC, max(o.order_id) as CAPAC\nfrom ${ref("orders")} o, cte AC';
  const state = cm.EditorState.create({ doc: text, extensions: [languageFor('sqlx')] });
  assert.ok(await columnAt(state, at(text, 'CAPAC', 0)), 'AC.CAPAC, a CTE\'s column');
  assert.ok(await columnAt(state, at(text, 'CAPAC', 1)), 'AS CAPAC, the output column');
  assert.equal(await columnAt(state, at(text, 'cte')), null);
  assert.equal(count('/api/source/refs'), 1);
});

test('columnSummary is one description, type and place, and each place\'s own only where they differ', () => {
  const t = (name, aliases = []) => ({ name, aliases });
  const m = (table, type, description) => ({ t: table, f: { name: 'id', type, description }, path: [] });
  const a = t('a', ['x']), b = t('b');
  const me = (description) => [{ table: 'me', name: 'id', description }];
  assert.deepEqual(columnSummary([m(a, 'INT64', 'The id.')]),
    [{ desc: 'The id.', from: [{ type: 'INT64', where: ['a'] }] }], 'one table: no alias');
  assert.deepEqual(columnSummary([m(a, 'INT64', '')]),
    [{ desc: '', from: [{ type: 'INT64', where: ['a'] }] }], 'no description');
  assert.deepEqual(columnSummary([m(a, 'INT64', 'The id.'), m(b, 'INT64', '')], me('The id.')),
    [{ desc: 'The id.', from: [{ type: 'INT64', where: ['me (this file)', 'a', 'b'] }] }], 'a missing description is no disagreement');
  assert.deepEqual(columnSummary([m(a, 'INT64', 'The id.'), m(b, 'STRING', 'The id.')]),
    [{ desc: 'The id.', from: [{ type: 'INT64', where: ['a (x)'] }, { type: 'STRING', where: ['b'] }] }], 'types differ: a line each');
  assert.deepEqual(columnSummary([m(a, 'INT64', 'One.'), m(b, 'INT64', 'Two.')], me('One.')),
    [{ desc: 'One.', from: [{ type: 'INT64', where: ['me (this file)', 'a (x)'] }] }, { desc: 'Two.', from: [{ type: 'INT64', where: ['b'] }] }], 'descriptions differ: alike ones share a block');
  assert.deepEqual(columnSummary([], me('The id.')),
    [{ desc: 'The id.', from: [{ type: '', where: ['me (this file)'] }] }], 'only the file\'s own docs: no type');
});
