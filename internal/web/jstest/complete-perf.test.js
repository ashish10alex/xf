// Parity, caching and abort-handling tests for SQL autocomplete analysis and
// scanning (tableToken, afterTable, inFromList, blank, words, parseRefs,
// sqlText, scan, and completion source cancellation).

import { test, beforeEach } from 'node:test';
import assert from 'node:assert/strict';
import * as cm from '../assets/vendor/codemirror.mjs';
import { S, hooks } from '../assets/state.js';
import { SC } from '../assets/scratch.js';
import { SRC } from '../assets/source.js';
import {
  blank, parseRefs, words, tableToken, afterTable, inFromList,
  NOT_ALIAS, scratchCompleteSource, tableOptions, clearMetaCache,
} from '../assets/scratch-complete.js';
import {
  scan, scanFresh, callInfo, valueOptions, inPivotAggregate,
  loadFunctions, docText,
} from '../assets/scratch-functions.js';
import { languageFor, sqlText } from '../assets/sqlx.js';
import { serverSource, columnSource, functionSource } from '../assets/source-smart.js';

// ---- Reference (pre-optimization) implementations for exact parity ----

const REF_PAT = '(`[^`\\n]+`|[A-Za-z_][\\w-]*(?:\\.[A-Za-z_0-9][\\w-]*){0,2})(?!\\s*\\()';
const ALIAS_PAT = '(?:\\s+(?:as\\s+)?(?!(?:' + [...NOT_ALIAS].join('|') + ')\\b)([A-Za-z_]\\w*))?';
const TABLE_AT_PAT = '(?:\\b(?:from|join|using|clone|copy)' +
  '|\\bdrop\\s+(?:(?:materialized|external|snapshot)\\s+)?(?:table|view)(?:\\s+if\\s+exists)?' +
  '|\\balter\\s+(?:materialized\\s+)?(?:table|view)(?:\\s+if\\s+exists)?' +
  '|\\btruncate\\s+table' +
  '|(?<!\\bthen\\s+)\\b(?:(?:insert|merge)(?:\\s+into)?|delete(?:\\s+from)?|update))\\s+';
const REF_TABLE_SPOT = new RegExp(TABLE_AT_PAT + '$', 'i');
const REF_NOT_KW = '(?!(?:' + [...NOT_ALIAS].join('|') + ')\\b)';
const REF_AFTER_TABLE = new RegExp('\\b(?:from|join)\\s+' + REF_NOT_KW + REF_PAT + ALIAS_PAT + '(?:\\s*,\\s*' + REF_PAT + ALIAS_PAT + ')*\\s+$', 'i');
const REF_TRAILING_ALIAS = new RegExp('(?:\\s+(?:as\\s+)?(?!(?:' + [...NOT_ALIAS].join('|') + ')\\b)[A-Za-z_]\\w*)?\\s+$', 'i');

function refTableToken(clean, pos) {
  const m = /(?:`[^`\n]*`?|[\w\-]*)(?:\.(?:`[^`\n]*`?|[\w\-]*))*$/.exec(clean.slice(0, pos));
  const tok = m ? m[0].replace(/`$/, '') : '';
  return { tok, tokStart: pos - (m ? m[0].length : 0) };
}

function refInFromList(clean, start) {
  const before = clean.slice(0, start);
  if (REF_TABLE_SPOT.test(before)) return true;
  if (!/,\s*$/.test(before)) return false;
  const kw = [...before.matchAll(/\b(from|join|where|select|on|group\s+by|order\s+by|having|qualify|window|limit)\b/gi)].pop();
  return !!kw && /^(from|join)$/i.test(kw[1]);
}

function refAfterTable(clean, start) {
  const before = clean.slice(Math.max(0, start - 400), start);
  if (REF_AFTER_TABLE.test(before)) return true;
  const m = REF_TRAILING_ALIAS.exec(clean.slice(0, start));
  let i = (m ? m.index : start) - 1;
  if (clean[i] !== ')') return false;
  for (let depth = 0; i >= 0; i--) {
    if (clean[i] === ')') depth++;
    else if (clean[i] === '(' && --depth === 0) break;
  }
  return i > 0 && /\b(?:from|join)\s*(?:unnest\s*)?$/i.test(clean.slice(Math.max(0, i - 40), i));
}

function refBlank(sql) {
  const out = sql.split('');
  const n = sql.length;
  const wipe = (a, b) => { for (let i = a; i < b && i < n; i++) if (out[i] !== '\n') out[i] = ' '; };
  for (let i = 0; i < n;) {
    const c = sql[i], d = sql[i + 1];
    if ((c === '-' && d === '-') || c === '#') {
      let j = i; while (j < n && sql[j] !== '\n') j++;
      wipe(i, j); i = j;
    } else if (c === '/' && d === '*') {
      let j = sql.indexOf('*/', i + 2); j = j < 0 ? n : j + 2;
      wipe(i, j); i = j;
    } else if (c === '`') {
      let j = i + 1; while (j < n && sql[j] !== '`' && sql[j] !== '\n') j++;
      i = j + 1;
    } else if (c === "'" || c === '"') {
      const triple = sql.startsWith(c.repeat(3), i);
      let j = i + (triple ? 3 : 1);
      while (j < n) {
        if (sql[j] === '\\') { j += 2; continue; }
        if (triple ? sql.startsWith(c.repeat(3), j) : sql[j] === c) { j += triple ? 3 : 1; break; }
        if (!triple && sql[j] === '\n') break;
        j++;
      }
      wipe(i, j); i = j;
    } else i++;
  }
  return out.join('');
}

const REF_KEYWORDS = new Set([...NOT_ALIAS, ...'with recursive distinct by asc desc null true false case if all any exists between like rows range over current row unbounded preceding following interval struct array cast safe_cast extract date datetime time timestamp int64 float64 numeric bignumeric bool string bytes json geography insert into values update delete merge create replace table view temp temporary declare begin commit rollback'.split(' ')]);
function refWords(sql, from, to) {
  const text = sql.slice(0, from) + ' '.repeat(to - from) + sql.slice(to);
  const out = new Map();
  for (const m of text.replace(/`[^`\n]*`?/g, (x) => ' '.repeat(x.length)).matchAll(/[A-Za-z_][A-Za-z0-9_]*/g)) {
    const w = m[0];
    const lo = w.toLowerCase();
    if (w.length < 2 || REF_KEYWORDS.has(lo) || out.has(lo)) continue;
    out.set(lo, w);
  }
  return [...out.values()];
}

function rand(seed) {
  let a = seed >>> 0;
  return () => {
    a = (a + 0x6d2b79f5) >>> 0;
    let t = a;
    t = Math.imul(t ^ (t >>> 15), t | 1);
    t ^= t + Math.imul(t ^ (t >>> 7), t | 61);
    return ((t ^ (t >>> 14)) >>> 0) / 4294967296;
  };
}

// ---- Bounded scan parity tests ----

test('tableToken matches reference regex across edge cases and fuzz', () => {
  const cases = [
    '', 'a', 'SELECT * FROM ', 'SELECT * FROM proj.ds.tbl',
    'SELECT * FROM proj.ds.', 'SELECT * FROM .ds.tbl', 'SELECT * FROM a..b',
    'SELECT * FROM my-proj.my-ds.my-tbl',
    'SELECT * FROM `my-proj.ds.tbl`', 'SELECT * FROM `my-proj.ds.tbl',
    'SELECT * FROM `my-cat`.`my-sch`.ord', 'SELECT * FROM `my-cat`.`',
    'SELECT * FROM `my col', 'SELECT `a` FROM t', 'SELECT `a`b',
    'SELECT `a``b`', 'SELECT `.bar', 'SELECT * FROM `a`.\nFROM b.c',
    'SELECT `p.d.t`\nFROM plain_tbl.col',
    'WITH cte AS (\n  SELECT * FROM `p.d.t`\n)\nSELECT * FROM my-cat.sch.ord',
  ];
  for (const s of cases) {
    for (let pos = 0; pos <= s.length; pos++) {
      assert.deepEqual(tableToken(s, pos), refTableToken(s, pos), `${JSON.stringify(s)} @${pos}`);
    }
  }
  const r = rand(42);
  const toks = ['a', 'b1', 'my-cat', '.', '`', ' ', '\n', ',', '(', ')', '_', 'x.y'];
  for (let i = 0; i < 100; i++) {
    let s = '';
    const len = 10 + Math.floor(r() * 80);
    while (s.length < len) s += toks[Math.floor(r() * toks.length)];
    for (let k = 0; k < 10; k++) {
      const pos = Math.floor(r() * (s.length + 1));
      assert.deepEqual(tableToken(s, pos), refTableToken(s, pos), `fuzz ${i} @${pos}`);
    }
  }
});

test('afterTable matches reference across multiline, aliases, comments, parens, and fuzz', () => {
  const cases = [
    '', 'SELECT ', 'SELECT * FROM ', 'SELECT * FROM t', 'SELECT * FROM t ',
    'SELECT * FROM `p.d.t` AS x ', 'SELECT * FROM d.t x ', 'SELECT * FROM a, b ',
    'SELECT * FROM a JOIN b ', 'SELECT * FROM (SELECT 1)',
    'SELECT * FROM (SELECT 1) ', 'SELECT * FROM (SELECT 1) s ',
    'SELECT * FROM (SELECT 1) AS s ', 'SELECT * FROM (SELECT 1)   \n  AS\n  s  ',
    'SELECT * FROM (SELECT 1)s ', 'SELECT * FROM (SELECT 1)as s ',
    'SELECT * FROM (SELECT 1) xas s ', 'SELECT * FROM (SELECT 1) as as ',
    'SELECT * FROM (SELECT 1) 123 ', 'SELECT * FROM (SELECT 1) WHERE ',
    'SELECT * FROM (SELECT 1) AS ', 'SELECT * FROM UNNEST([1, 2]) ',
    'SELECT * FROM UNNEST([1, 2]) AS u ', 'SELECT * FROM UNNEST([1, 2]) u ',
    'SELECT * FROM (SELECT (a + b) FROM (SELECT 1) inner_q) AS outer_q ',
    'SELECT * FROM (SELECT 1) /* long ' + 'x'.repeat(500) + ' */ AS s ',
    'SELECT * FROM t WHERE x IN (1, 2) ', 'SELECT COUNT(*) ',
    'WITH c AS (SELECT 1)\nSELECT * FROM c\n-- comment\n',
  ];
  for (const raw of cases) {
    const clean = blank(raw);
    for (const pos of [0, Math.floor(clean.length / 2), clean.length - 1, clean.length]) {
      if (pos < 0 || pos > clean.length) continue;
      assert.equal(afterTable(clean, pos), refAfterTable(clean, pos), `${JSON.stringify(raw)} @${pos}`);
    }
  }
  const r = rand(99);
  const toks = ['FROM', 'JOIN', 'UNNEST', 'SELECT', 'WHERE', 'AS', 't', 'a1', '12', 'xas', '(', ')', ',', ' ', '\n', '\t', '`p.d.t`'];
  for (let i = 0; i < 120; i++) {
    let s = '';
    for (let j = 0; j < 25; j++) s += toks[Math.floor(r() * toks.length)];
    for (let k = 0; k < 8; k++) {
      const pos = Math.floor(r() * (s.length + 1));
      assert.equal(afterTable(s, pos), refAfterTable(s, pos), `fuzz ${i} @${pos}: ${JSON.stringify(s.slice(0, pos))}`);
    }
  }
});

test('inFromList matches reference across all TABLE_AT forms, commas, comments, and fuzz', () => {
  const cases = [
    '', 'FROM', 'FROM ', 'SELECT * FROM ', 'SELECT * FROM a JOIN ',
    'SELECT * FROM a, ', 'SELECT * FROM a, b, ', 'SELECT * FROM a JOIN b, ',
    'SELECT a, ', 'SELECT * FROM a WHERE x, ', 'SELECT * FROM a GROUP BY a, ',
    'SELECT * FROM a ORDER BY a, ', 'SELECT * FROM a ORDER /* cmt */ BY a, ',
    'SELECT * FROM a, b AS by, ', 'SELECT * FROM a ORDER, ', 'SELECT * FROM a HAVING x, ',
    'SELECT * FROM a QUALIFY x, ', 'SELECT * FROM a WINDOW w, ', 'SELECT * FROM a LIMIT 1, ',
    'SELECT * FROM a ON x, ', 'WITH c AS (SELECT 1) SELECT * FROM c, ',
    'DROP TABLE ', 'DROP TABLE IF EXISTS ', 'DROP VIEW ', 'DROP VIEW IF EXISTS ',
    'DROP MATERIALIZED VIEW IF EXISTS ', 'DROP EXTERNAL TABLE ', 'DROP SNAPSHOT TABLE IF EXISTS ',
    'ALTER TABLE ', 'ALTER TABLE IF EXISTS ', 'ALTER MATERIALIZED VIEW IF EXISTS ',
    'ALTER EXTERNAL TABLE ', 'TRUNCATE TABLE ', 'CREATE TABLE ',
    'INSERT ', 'INSERT INTO ', 'MERGE ', 'MERGE INTO ', 'DELETE ', 'DELETE FROM ', 'UPDATE ',
    'WHEN MATCHED THEN UPDATE ', 'WHEN NOT MATCHED THEN INSERT ', 'WHEN NOT MATCHED THEN INSERT INTO ',
    'WHEN MATCHED THEN DELETE ', 'WHEN MATCHED THEN DELETE FROM ', 'WHEN MATCHED THEN MERGE ',
    'WHEN MATCHED THEN MERGE INTO ', 'THEN, UPDATE ', 'foo.then UPDATE ', 'x_then UPDATE ',
    'SELECT * FROM /* ' + 'x'.repeat(600) + ' */ ',
    'DROP /* ' + 'x'.repeat(500) + ' */ MATERIALIZED /* ' + 'y'.repeat(500) + ' */ VIEW IF EXISTS ',
    'SELECT * FROM a /* ' + 'z'.repeat(600) + ' */, ',
  ];
  for (const raw of cases) {
    const clean = blank(raw);
    assert.equal(inFromList(clean, clean.length), refInFromList(clean, clean.length), raw);
    if (clean.length > 0) {
      assert.equal(inFromList(clean, 0), refInFromList(clean, 0), raw + ' @0');
    }
  }
  const r = rand(123);
  const toks = ['FROM', 'JOIN', 'USING', 'CLONE', 'COPY', 'DROP', 'ALTER', 'TRUNCATE', 'CREATE', 'MATERIALIZED', 'EXTERNAL', 'SNAPSHOT', 'TABLE', 'VIEW', 'IF', 'EXISTS', 'INSERT', 'INTO', 'MERGE', 'DELETE', 'UPDATE', 'THEN', 'SELECT', 'WHERE', 'ON', 'GROUP', 'ORDER', 'BY', 'HAVING', 'QUALIFY', 'WINDOW', 'LIMIT', 'a', 't1', ',', ' ', '\n', ';', '.'];
  for (let i = 0; i < 150; i++) {
    let s = '';
    for (let j = 0; j < 20; j++) s += toks[Math.floor(r() * toks.length)];
    for (let k = 0; k < 6; k++) {
      const pos = Math.floor(r() * (s.length + 1));
      assert.equal(inFromList(s, pos), refInFromList(s, pos), `fuzz ${i} @${pos}: ${JSON.stringify(s.slice(0, pos))}`);
    }
  }
});

test('blank matches reference across comments, strings, escapes, backticks, and LRU cache', () => {
  const cases = [
    '', 'SELECT 1', '-- line comment', '-- line\nSELECT 1', '# hash\nSELECT 1',
    '/* block */ SELECT 1', '/* multi\nline */ SELECT 1', '/* unclosed\nline',
    "'str' \"dbl\" '''tri\nple''' \"\"\"tri\nple\"\"\"",
    "'esc\\'quote' 'esc\\\nnewline' 'trailing\\",
    "`backtick 'not string' -- not comment`\nSELECT 'str'",
    "`unclosed\nSELECT 'str'",
    "'''a''b''' \"\"\"c\"\"d\"\"\" '''unclosed",
  ];
  for (const s of cases) assert.equal(blank(s), refBlank(s), JSON.stringify(s));
  // 4-entry LRU keeps 4 alternating strings cached.
  const four = cases.slice(1, 5);
  for (const s of four) assert.equal(blank(s), refBlank(s));
  for (const s of four) assert.equal(blank(s), refBlank(s));
});

test('words matches reference across typing, Enter, cursor moves, and backticks', () => {
  S.caps = {};
  const base = 'WITH cte_one AS (\n  SELECT Alpha, beta_2, `quoted_col` FROM ds.tbl_a\n)\nSELECT Alpha, gamma_3 FROM cte_one\nWHERE delta_4 = 1';
  // Check many [from, to) slices, including mid-word, mid-backtick, and multiline.
  for (const [from, to] of [[0, 0], [27, 32], [34, 40], [45, 51], [base.length - 5, base.length], [10, 60]]) {
    assert.deepEqual(words(base, from, to), refWords(base, from, to), `[${from}, ${to})`);
  }
  // Simulate typing at the end, then pressing Enter and typing on a new line.
  let doc = base + '\nAND ';
  for (const ch of 'epsil\nOR zeta') {
    doc += ch;
    const from = Math.max(0, doc.length - 3);
    assert.deepEqual(words(doc, from, doc.length), refWords(doc, from, doc.length), `typing ${JSON.stringify(ch)}`);
  }
});

test('sqlText matches tree.iterate and caches per doc/tree across edits', () => {
  const refSqlText = (state) => {
    const tree = cm.syntaxTree(state);
    const text = state.doc.toString();
    let out = '', at = 0;
    tree.iterate({
      enter(n) {
        if (!/(^|_)xfjs$/.test(n.name)) return;
        out += text.slice(at, n.from) + text.slice(n.from, n.to).replace(/[^\n]/g, ' ');
        at = n.to;
      },
    });
    return out + text.slice(at);
  };
  const doc = 'config {\n  type: "table",\n  tags: ["daily"]\n}\njs {\n  const x = 1;\n}\nSELECT a, b\nFROM ${ref("orders")} o\nJOIN ${ref("users")} u ON o.uid = u.id\nWHERE o.amt > 0';
  let state = cm.EditorState.create({ doc, extensions: [languageFor('sqlx')] });
  const s1 = sqlText(state);
  assert.equal(s1, refSqlText(state));
  assert.equal(sqlText(state), s1, 'cached per (doc, tree)');
  // Edit SQL section
  state = state.update({ changes: { from: state.doc.length, insert: ' AND u.active' } }).state;
  assert.equal(sqlText(state), refSqlText(state));
  // Edit inside JS config
  state = state.update({ changes: { from: 25, insert: ' /* c */' } }).state;
  assert.equal(sqlText(state), refSqlText(state));
});

test('scan(text, end) matches scanFresh(text.slice(0, end)) and preserves checkpoints', () => {
  S.caps = {};
  const text = 'SELECT DATE_TRUNC(a, ' + 'x, '.repeat(1200) + '/* cmt */ \'str\' ) + COALESCE(b, c)';
  const full = scan(text);
  assert.deepEqual(full, scanFresh(text));
  for (const end of [0, 10, 21, 2048, 2049, text.indexOf('/*') + 3, text.indexOf("'str'") + 2, text.length - 5, text.length]) {
    assert.deepEqual(scan(text, end), scanFresh(text.slice(0, end)), `end=${end}`);
  }
  // Alternating shorter end and full length stays exact.
  assert.deepEqual(scan(text, text.length - 2), scanFresh(text.slice(0, text.length - 2)));
  assert.deepEqual(scan(text), full);
});

test('docText caches the string per immutable CodeMirror Text', () => {
  const s1 = cm.EditorState.create({ doc: 'SELECT 1\nSELECT 2' });
  const a = docText(s1.doc);
  const b = docText(s1.doc);
  assert.equal(a, 'SELECT 1\nSELECT 2');
  assert.equal(a, b);
  const s2 = s1.update({ changes: { from: 17, insert: '\nSELECT 3' } }).state;
  assert.equal(docText(s2.doc), 'SELECT 1\nSELECT 2\nSELECT 3');
});

// ---- Abort & cancellation tests ----

const okJSON = (body) => new Response(JSON.stringify(body), { status: 200, headers: { 'Content-Type': 'application/json' } });

function makeContext(state, pos, explicit = true) {
  const listeners = [];
  const ctx = {
    state,
    pos,
    explicit,
    aborted: false,
    matchBefore(re) {
      const line = state.doc.lineAt(pos);
      const before = line.text.slice(0, pos - line.from);
      const m = re.exec(before);
      return m ? { from: line.from + m.index, to: pos, text: m[0] } : null;
    },
    addEventListener(ev, fn) { if (ev === 'abort') listeners.push(fn); },
    abort() {
      this.aborted = true;
      for (const fn of listeners) fn();
    },
  };
  return ctx;
}

test('scratchCompleteSource and tableOptions stop on context abort', async () => {
  clearMetaCache();
  S.caps = { scratch: true, warehouse: 'bigquery' };
  SC.cur = { id: 's1', project: 'proj', location: '', sql: '' };
  const fetched = [];
  let releaseDatasets;
  globalThis.fetch = async (url) => {
    const u = String(url);
    fetched.push(u);
    if (u.includes('/api/scratch/meta/datasets?project=proj')) {
      return new Promise((resolve) => { releaseDatasets = () => resolve(okJSON(['ds1'])); });
    }
    return okJSON([]);
  };

  // Pre-aborted context does no fetches.
  const state = cm.EditorState.create({ doc: 'SELECT * FROM ds1.ord' });
  const pre = makeContext(state, state.doc.length);
  pre.abort();
  assert.equal(await scratchCompleteSource(pre), null);
  assert.equal(fetched.length, 0);

  // Aborting while datasets(proj) is in-flight prevents tables(proj, ds1) fetch.
  const ctx = makeContext(state, state.doc.length);
  const p = scratchCompleteSource(ctx);
  ctx.abort();
  releaseDatasets();
  assert.equal(await p, null);
  assert.equal(fetched.some((u) => u.includes('/api/scratch/meta/tables')), false, 'must not fetch tables after abort');
});

test('source-smart completion sources stop promptly on context abort', async () => {
  clearMetaCache();
  S.caps = { warehouse: 'bigquery' };
  SRC.file = 'definitions/m.sqlx';
  SRC.view = { lang: 'sqlx', file: SRC.file, text: '' };
  hooks.sourceLoaded();

  const fetched = [];
  let releaseComplete, releaseRefs;
  globalThis.fetch = async (url) => {
    const u = String(url);
    fetched.push(u);
    if (u === '/api/source/complete') {
      return new Promise((resolve) => {
        releaseComplete = () => resolve(okJSON({ items: [{ from: 14, label: 'orders', insert: '${ref("orders")}', kind: 'ref' }] }));
      });
    }
    if (u === '/api/source/refs') {
      return new Promise((resolve) => {
        releaseRefs = () => resolve(okJSON({ refs: [{ from: 14, to: 30, project: 'p', dataset: 'd', table: 'orders', hasTable: true }], js: [] }));
      });
    }
    return okJSON([]);
  };

  // Pre-aborted serverSource / columnSource / functionSource do nothing.
  const sDollar = cm.EditorState.create({ doc: 'SELECT * FROM $ord', extensions: [languageFor('sqlx')] });
  const preServer = makeContext(sDollar, sDollar.doc.length);
  preServer.abort();
  assert.equal(await serverSource(preServer), null);
  assert.equal(fetched.length, 0);

  // Abort in-flight serverSource.
  const ctxServer = makeContext(sDollar, sDollar.doc.length);
  const pServer = serverSource(ctxServer);
  ctxServer.abort();
  releaseComplete();
  assert.equal(await pServer, null);

  // Abort in-flight columnSource during refsOf: must NOT fetch tableCard.
  const sCol = cm.EditorState.create({ doc: 'SELECT ord FROM ${ref("orders")}', extensions: [languageFor('sqlx')] });
  const ctxCol = makeContext(sCol, 10);
  const pCol = columnSource(ctxCol);
  ctxCol.abort();
  releaseRefs();
  assert.equal(await pCol, null);
  assert.equal(fetched.some((u) => u.includes('/api/scratch/meta/table')), false, 'must not fetch table card after abort');

  // Pre-aborted functionSource returns null immediately.
  const preFn = makeContext(sCol, 10);
  preFn.abort();
  assert.equal(await functionSource(preFn), null);

  // Abort in-flight columnSource while tableCard is pending.
  clearMetaCache();
  hooks.sourceLoaded();
  let releaseCard;
  globalThis.fetch = async (url) => {
    const u = String(url);
    if (u === '/api/source/refs') {
      return okJSON({ refs: [{ from: 16, to: 32, project: 'p', dataset: 'd', table: 'orders', hasTable: true }], js: [] });
    }
    if (u.startsWith('/api/scratch/meta/table')) {
      return new Promise((resolve) => {
        releaseCard = () => resolve(okJSON({ project: 'p', dataset: 'd', table: 'orders', detail: { schema: [{ name: 'order_id', type: 'INT64' }] } }));
      });
    }
    return okJSON([]);
  };
  const ctxCol2 = makeContext(sCol, 10);
  const pCol2 = columnSource(ctxCol2);
  // Wait a microtask so refsOf resolves and tableCard starts.
  await new Promise((r) => setTimeout(r, 0));
  ctxCol2.abort();
  releaseCard();
  assert.equal(await pCol2, null);
});

test('parseRefs caches per blanked text and valueOptions/inPivotAggregate accept optional end', async () => {
  S.caps = { warehouse: 'bigquery' };
  const dateTrunc = {
    name: 'DATE_TRUNC', snippet: 'DATE_TRUNC(${d}, ${g})', detail: 'DATE_TRUNC(d, g)', url: '',
    signatures: [{ label: 'DATE_TRUNC(d, g)', returns: 'DATE', params: [{ name: 'd', span: [11, 12] }, { name: 'g', span: [14, 15], values: ['DAY', 'MONTH'] }] }],
  };
  const pivotFn = {
    name: 'PIVOT', clause: true, snippet: 'PIVOT(${agg} FOR ${col} IN (${vals}))', detail: 'PIVOT', url: '',
    signatures: [{ label: 'PIVOT(agg FOR col IN (vals))', returns: '', params: [{ name: 'agg', span: [6, 9] }, { name: 'col', before: 'FOR', span: [14, 17] }] }],
  };
  globalThis.fetch = async () => okJSON([dateTrunc, pivotFn]);
  await loadFunctions();

  const sql = 'SELECT DATE_TRUNC(dt, MO) FROM `p.d.orders` o JOIN `p.d.users` u ON o.uid = u.id';
  const r1 = parseRefs(sql);
  const r2 = parseRefs(sql);
  assert.equal(r1, r2, 'parseRefs returns cached array for identical blanked SQL');
  assert.equal(r1.length, 2);

  const end = sql.indexOf('MO');
  assert.deepEqual(valueOptions(sql, end), valueOptions(sql.slice(0, end)));
  assert.deepEqual(callInfo(sql, end), callInfo(sql.slice(0, end)));

  const piv = 'SELECT * FROM t PIVOT(SU FOR q IN (1))';
  const pEnd = piv.indexOf('SU');
  assert.equal(inPivotAggregate(piv, pEnd), true);
  assert.equal(inPivotAggregate(piv, pEnd), inPivotAggregate(piv.slice(0, pEnd)));
});
