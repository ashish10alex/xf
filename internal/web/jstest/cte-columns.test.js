// Completion after a CTE's alias in the source pane: which columns the SQL
// says it has, that those the SQL names ask nothing of the server, that a *
// looks up only the tables behind the alias, and that a version of the text
// is read once.

import { test, beforeEach } from 'node:test';
import assert from 'node:assert/strict';
import * as cm from '../assets/vendor/codemirror.mjs';
import { S, hooks } from '../assets/state.js';
import { SRC } from '../assets/source.js';
import { languageFor } from '../assets/sqlx.js';
import { blank, clearMetaCache } from '../assets/scratch-complete.js';
import { columnSource, cteTableSource } from '../assets/source-smart.js';
import { cteColumns, stats } from '../assets/cte-columns.js';

const okJSON = (body) => new Response(JSON.stringify(body), { status: 200, headers: { 'Content-Type': 'application/json' } });
const SCHEMAS = {
  orders: [{ name: 'order_id', type: 'INT64' }, { name: 'plant_id', type: 'STRING' }, { name: 'ship_to', type: 'RECORD', fields: [{ name: 'city', type: 'STRING' }] }],
  closures: [{ name: 'plant_id', type: 'STRING' }, { name: 'closed_on', type: 'DATE' }],
  other: [{ name: 'other_col', type: 'STRING' }],
};

let calls;
beforeEach(() => {
  calls = [];
  clearMetaCache();
  S.caps = { warehouse: 'bigquery' };
  SRC.file = 'definitions/model.sqlx';
  SRC.view = { lang: 'sqlx', file: SRC.file, text: '' };
  hooks.sourceLoaded();
  globalThis.fetch = async (url, opts) => {
    url = String(url);
    if (url.startsWith('/api/source/refs')) {
      calls.push('refs');
      const { text } = JSON.parse(opts.body);
      const refs = [...text.matchAll(/ref\("(\w+)"\)/g)].map((m) => ({ from: m.index, to: m.index + m[0].length, project: 'p', dataset: 'd', table: m[1], hasTable: true, source: 'ref' }));
      return okJSON({ refs, js: [] });
    }
    if (url.startsWith('/api/scratch/meta/table')) {
      const table = new URL(url, 'http://x').searchParams.get('table');
      calls.push(table);
      return okJSON({ project: 'p', dataset: 'd', table, detail: { schema: SCHEMAS[table] || [] } });
    }
    return okJSON([]);
  };
});

// at splits text at its ¦ into the text and where the cursor is.
const at = (text) => ({ doc: text.replace('¦', ''), pos: text.indexOf('¦') });

function context(text, explicit = false) {
  const { doc, pos } = at(text);
  const state = cm.EditorState.create({ doc, extensions: [languageFor('sqlx')] });
  const listeners = [];
  const ctx = {
    state, pos, explicit, aborted: false,
    matchBefore(re) {
      const line = state.doc.lineAt(pos);
      const m = re.exec(line.text.slice(0, pos - line.from));
      return m ? { from: line.from + m.index, to: pos, text: m[0] } : null;
    },
    addEventListener(ev, fn) { if (ev === 'abort') listeners.push(fn); },
    abort() { ctx.aborted = true; for (const fn of listeners) fn(); },
  };
  return ctx;
}
const labels = (r) => r && r.options.map((o) => o.label);

// cols is what the SQL says alias x has at the ¦, as 'a b', with +table for
// each table it takes every column of and ? when there are others.
function cols(text, alias = 'x') {
  const { doc, pos } = at(text);
  // Templates are blanked as sqlText blanks them.
  const sql = blank(doc.replace(/\$\{[^}]*\}/g, (m) => ' '.repeat(m.length)));
  const c = cteColumns(sql, doc, pos, alias);
  if (!c) return null;
  return [...c.names, ...c.tables.map((t) => '+' + doc.slice(...t.at).replace(/\s+/g, ' ').trim() + (t.except ? '-' + [...t.except] : '')), ...(c.unknown ? ['?'] : [])].join(' ');
}
const inCTE = (body) => cols('WITH c AS (' + body + ') SELECT x.¦ FROM c AS x');

const JOINED = `config { type: "table" }

WITH orders AS (
  SELECT * FROM \${ref("orders")}
)

, closed_days AS (
  SELECT * FROM \${ref("closures")}
)

, counted AS (
  SELECT
    o.order_id
    , o.plant_id -- the plant's id
    , CAST(NULL AS STRING) AS port
    , report_day
    , 1 AS counter
  FROM orders AS o
  , UNNEST(GENERATE_DATE_ARRAY(o.a, COALESCE(DATE_SUB(o.b, INTERVAL 1 DAY), CURRENT_DATE()))) AS report_day
)

, joined AS (
  SELECT
    W.*
    , P.closed_on
  FROM counted AS W
  LEFT JOIN closed_days AS P
    ON W.plant_id = P.plant_id
    AND @@
    AND W.report_day = P.closed_on
)

SELECT * FROM joined JOIN \${ref("other")} USING (order_id)
`;
const joined = (typed) => JOINED.replace('@@', () => typed);

test('a join on a CTE completes the columns its SQL names, asking nothing', async () => {
  const r = await columnSource(context(joined('W.¦')));
  assert.deepEqual(labels(r), ['order_id', 'plant_id', 'port', 'report_day', 'counter']);
  assert.equal(r.options[0].detail, 'counted');
  assert.equal(await cteTableSource(context(joined('W.¦'))), null);
  assert.deepEqual(calls, []);
  // A name half typed begins after the dot.
  const half = context(joined('w.rep¦'));
  assert.equal((await columnSource(half)).from, half.pos - 3);
});

test('a SELECT * looks up the tables behind the alias alone', async () => {
  assert.equal(await columnSource(context(joined('P.¦'))), null);
  const r = await cteTableSource(context(joined('P.¦')));
  assert.deepEqual(labels(r), ['plant_id', 'closed_on']);
  assert.equal(r.options[1].detail, 'DATE · closures');
  assert.deepEqual(calls, ['refs', 'closures']);
});

test('columns the SQL names show without waiting for those of a *', async () => {
  const text = 'WITH c AS (SELECT o.*, 1 AS plant_id, 2 AS extra FROM ${ref("orders")} AS o)\nSELECT x.¦ FROM c AS x';
  assert.deepEqual(labels(await columnSource(context(text))), ['plant_id', 'extra']);
  assert.deepEqual(calls, []);
  assert.deepEqual(labels(await cteTableSource(context(text))), ['order_id', 'ship_to']);
  assert.deepEqual(labels(await cteTableSource(context(text.replace('x.¦', 'x.ship_to.¦')))), ['city']);
});

test('a key typed before the refs answer asks for no table', async () => {
  const answer = globalThis.fetch;
  let release = null;
  globalThis.fetch = async (...args) => {
    const res = await answer(...args);
    await new Promise((r) => { release = r; });
    return res;
  };
  const ctx = context(joined('P.¦'));
  const p = cteTableSource(ctx);
  while (!release) await new Promise((r) => setTimeout(r, 0));
  ctx.abort();
  release();
  assert.equal(await p, null);
  assert.deepEqual(calls, ['refs']);
});

test('a CTE that cannot be read offers what a name with no alias gets', async () => {
  const text = 'WITH c AS (SELECT 1 AS known, ${cols()} FROM ${ref("orders")})\nSELECT x.¦ FROM c AS x JOIN ${ref("other")} USING (k)';
  assert.deepEqual(labels(await columnSource(context(text))), ['known']);
  const r = labels(await cteTableSource(context(text)));
  assert.ok(r.includes('order_id') && r.includes('other_col'), String(r));
  assert.ok(!r.includes('known'), 'offered once');
  // So does a * of a table with no schema to read.
  const gone = labels(await cteTableSource(context('WITH c AS (SELECT * FROM ${ref("gone")})\nSELECT x.¦ FROM c AS x JOIN ${ref("other")} USING (k)')));
  assert.ok(gone.includes('other_col'));
});

test("a table's own alias, and a name of nothing, are as they were", async () => {
  const text = 'WITH c AS (SELECT 1 AS n)\nSELECT o.¦ FROM ${ref("orders")} AS o JOIN c ON TRUE';
  assert.deepEqual(labels(await columnSource(context(text))), ['order_id', 'plant_id', 'ship_to']);
  assert.equal(await cteTableSource(context(text)), null);
  assert.equal(await columnSource(context(text.replace('o.¦', 'zz.¦'))), null);
});

test('a version of the text is read once, and only after an alias', async () => {
  const before = stats.scans;
  const plain = context(joined('rep¦'));
  await columnSource(plain);
  await cteTableSource(plain);
  assert.equal(stats.scans, before);
  const ctx = context(joined('P.¦'));
  await columnSource(ctx);
  await cteTableSource(ctx);
  await columnSource(ctx);
  assert.equal(stats.scans, before + 1);
});

test('the names a SELECT gives its columns', () => {
  for (const [list, want] of [
    ['a, t.b, t.s.c, `d e`, t.order', 'a b c d e order'],
    ['COUNT(*), a + t.b, a + 1 AS n, SUM(a) total, 1 one', 'n total one'],
    ["'x' AS s, 'y' t2, 'z', DATE '2024-01-01', DATE '2024-01-01' AS d", 's t2 d'],
    ['CASE WHEN a THEN b ELSE c END, CASE WHEN a THEN b END AS k, NOT a, NULL', 'k'],
    ['SUM(a) OVER (PARTITION BY b ORDER BY c) AS r, SUM(a) OVER w, EXTRACT(YEAR FROM a) AS y', 'r y'],
    ['STRUCT<a INT64, b STRING>(1, "x") AS st, [1, 2][OFFSET(0)] AS el, ARRAY(SELECT z FROM u) AS arr', 'st el arr'],
    ['a IS DISTINCT FROM b AS same, c', 'same c'],
    ['d + INTERVAL 1 DAY, f(x).g, arr[OFFSET(0)].h', 'g h'],
    ['DISTINCT a, b,', 'a b'],
    ['a, -- b, c\n /* d, */ e', 'a e'],
    ['a, A, a AS b', 'a b'],
    ['a, ${cols}', 'a ?'],
    ['${when(incremental(), "x")} AS a, b', 'a b'],
    ['t.', ''],
  ]) assert.equal(inCTE('SELECT ' + list + ' FROM t'), want, list);
});

test('a * takes the columns of what the FROM reads', () => {
  assert.equal(inCTE('SELECT * FROM ${ref("orders")}'), '+${ref("orders")}');
  assert.equal(inCTE('SELECT * FROM ${ref("a")} l LEFT JOIN `p.d.b` AS r ON l.x = r.x WHERE TRUE'), '+${ref("a")} +`p.d.b`');
  assert.equal(inCTE('SELECT r.* FROM ${ref("a")} l LEFT JOIN my-proj.d.b AS r USING (x)'), '+my-proj.d.b');
  assert.equal(inCTE('SELECT * EXCEPT (a, B), 1 AS n FROM ${ref("t")}'), 'n +${ref("t")}-a,b');
  assert.equal(inCTE('SELECT * REPLACE (1 AS a) FROM (SELECT a, b FROM t)'), 'a b');
  assert.equal(inCTE('SELECT * EXCEPT (a) FROM (SELECT a, b FROM t) AS s'), 'b');
  assert.equal(inCTE('SELECT * FROM t PIVOT (SUM(a) FOR q IN (1, 2)) AS p'), '?');
  assert.equal(inCTE('SELECT s.* FROM t'), '?');
  assert.equal(inCTE('SELECT * FROM t, UNNEST(GENERATE_ARRAY(1, 3)) AS i WITH OFFSET AS n'), 'i n +t');
  assert.equal(inCTE('SELECT * FROM fn(1)'), '?');
});

test('set operations, nested WITHs, column lists and pipes', () => {
  assert.equal(inCTE('SELECT a FROM t UNION ALL SELECT b FROM u'), 'a');
  assert.equal(inCTE('(SELECT a FROM t) EXCEPT DISTINCT (SELECT b FROM u) ORDER BY 1'), 'a');
  assert.equal(inCTE('WITH i AS (SELECT a FROM t) SELECT *, 1 AS n FROM i'), 'a n');
  assert.equal(inCTE('FROM t |> SELECT a'), '?');
  assert.equal(inCTE('SELECT a FROM t |> EXTEND 1 AS b'), '?');
  assert.equal(inCTE(''), '?');
  assert.equal(cols('WITH c (p, q) AS (SELECT 1, 2) SELECT x.¦ FROM c x'), 'p q');
  assert.equal(cols('WITH RECURSIVE c AS (SELECT 1 AS n UNION ALL SELECT x.¦ FROM c AS x) SELECT * FROM c'), 'n');
  assert.equal(cols('WITH RECURSIVE c AS (SELECT * FROM c) SELECT x.¦ FROM c AS x'), '?');
  // Without RECURSIVE a CTE of a table's name reads the table.
  assert.equal(cols('WITH c AS (SELECT * FROM c) SELECT x.¦ FROM c AS x'), '+c');
});

test('an alias is the one of the query the cursor is in', () => {
  const two = (a, b) => `WITH one AS (SELECT 1 AS a), two AS (SELECT 2 AS b),
    l AS (SELECT * FROM one AS x WHERE ${a}), r AS (SELECT * FROM two AS x WHERE ${b}) SELECT * FROM l`;
  assert.equal(cols(two('x.¦', 'TRUE')), 'a');
  assert.equal(cols(two('TRUE', 'x.¦')), 'b');
  // A subquery sees the query around it, and its own alias first.
  assert.equal(cols('WITH c AS (SELECT 1 AS a) SELECT * FROM c AS x WHERE EXISTS (SELECT 1 FROM t WHERE t.a = x.¦)'), 'a');
  assert.equal(cols('SELECT x.¦ FROM (SELECT 1 AS a, 2 AS b) AS x'), 'a b');
  assert.equal(cols('WITH c AS (SELECT 1 AS a) SELECT c.¦ FROM c', 'c'), 'a');
  assert.equal(cols('WITH c AS (SELECT 1 AS a) SELECT x.¦ FROM c AS y'), null);
  assert.equal(cols('SELECT x.¦ FROM ${ref("t")} AS x'), null);
  // Another statement's CTE is not this one's.
  assert.equal(cols('WITH c AS (SELECT 1 AS a) SELECT * FROM c; SELECT x.¦ FROM c AS x'), null);
  assert.equal(cols('pre_operations { WITH c AS (SELECT 1 AS a) SELECT x.¦ FROM c AS x }\nSELECT 1'), 'a');
});

test('SQL half written is still read', () => {
  const c = 'WITH c AS (SELECT 1 AS a, 2 AS b)';
  for (const rest of [
    ' SELECT x.¦\nFROM c AS x',
    ' SELECT x.¦, x.b FROM c AS x',
    ' SELECT * FROM c AS x WHERE x.¦',
    ' SELECT * FROM c AS x WHERE x.¦\nGROUP BY 1',
    ' SELECT * FROM c AS x JOIN t ON x.¦ = ',
    ' SELECT * FROM c AS x JOIN t ON x.¦\nJOIN',
    ', d AS (SELECT x.¦ FROM c AS x',
    ', d AS (SELECT * FROM c AS x ORDER BY x.¦), e AS',
  ]) assert.equal(cols(c + rest), 'a b', rest);
  // Text that never ends, or never begins, is read without throwing.
  for (const t of ['WITH', 'WITH c AS', 'WITH c AS (', 'SELECT', 'SELECT x.', ')) SELECT x.', 'SELECT * FROM', 'SELECT * FROM (', 'WITH c AS (SELECT * EXCEPT', 'SELECT STRUCT<', 'FROM t UNNEST(', 'SELECT a FROM t PIVOT', 'SELECT a UNION ALL', 'WITH c (a']) {
    for (let i = 0; i <= t.length; i++) cols(t.slice(0, i) + '¦');
  }
});

test('CTEs that each join the last one to itself do not double its columns', () => {
  let sql = 'WITH c0 AS (SELECT *, 1 AS a, 2 AS b FROM t)';
  for (let i = 1; i < 60; i++) sql += `, c${i} AS (SELECT * FROM c${i - 1} AS l JOIN c${i - 1} AS r USING (a))`;
  assert.equal(cols(sql + ' SELECT x.¦ FROM c59 AS x'), 'a b +t');
  assert.equal(inCTE('SELECT l.* EXCEPT (a, b), r.* EXCEPT (b, c) FROM (SELECT * FROM t) l JOIN (SELECT * FROM t) r ON TRUE'), '+t-a,b +t-b,c');
});
