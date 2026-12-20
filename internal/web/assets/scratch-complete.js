// Table and column completion, and table and column hover, for the Scratch
// editor.
//
// Tables come first from the project's own models, then from BigQuery as
// the name is typed (`project.` lists datasets, `dataset.` lists tables);
// columns come from the tables the query reads, alias-aware, and with them
// BigQuery's functions (see scratch-functions.js) and every other word in
// the editor, such as a CTE's columns. The server
// caches what BigQuery says (see internal/web/scratchmeta.go); this module
// keeps what it has been told for the same few minutes, so typing never
// waits twice for the same answer.

import * as cm from './vendor/codemirror.mjs';
import { S, hooks, get, post, say, copy, openLink, redraw } from './state.js';
import { SC, fmtBytes, onClearMeta, onDbx, onSf, onDemand, site } from './scratch.js';
import { functionOptions, clauseOptions, inPivotAggregate, valueOptions, isFunctionName, functionAt, functionCard, functionExtensions, docText, loadedFunctions } from './scratch-functions.js';

const TTL = 5 * 60 * 1000;
const cache = new Map();

// cached is the answer to GET url, asked once per TTL; a failed call is
// not kept, and answers null.
function cached(url) {
  const hit = cache.get(url);
  if (hit && Date.now() - hit.at < TTL) return hit.p;
  const p = get(url).catch(() => { cache.delete(url); return null; });
  cache.set(url, { at: Date.now(), p });
  return p;
}

export function clearMetaCache() { cache.clear(); }
export function clearModelsCache() { cache.delete('/api/scratch/meta/models'); }
onClearMeta(clearMetaCache);

const q = (o) => new URLSearchParams(o).toString();
const models = () => cached('/api/scratch/meta/models');
const projects = () => cached('/api/scratch/meta/projects');
const datasets = (project) => cached('/api/scratch/meta/datasets?' + q({ project }));
const tables = (project, dataset) => cached('/api/scratch/meta/tables?' + q({ project, dataset }));
// tableCard is a table's card. Completion reads it on every keystroke and
// takes the kept one; a hover asks fresh, so the last modified time is
// today's, and what it read is kept for completion.
export function tableCard(r, fresh = false) {
  const url = '/api/scratch/meta/table?' + q({ project: r.project, dataset: r.dataset, table: r.table });
  if (!fresh) return cached(url);
  const p = get(url + '&fresh=1').catch(() => { cache.delete(url); return null; });
  cache.set(url, { at: Date.now(), p });
  return p;
}

const defaultProject = () => (SC.cur && SC.cur.project) || (SC.defaults && SC.defaults.project) || '';

// ---- reading the SQL ----

const isSpace = (c) => c === 32 || (c >= 9 && c <= 13) || (c >= 128 && /\s/.test(String.fromCharCode(c)));
const isWord = (c) => (c >= 65 && c <= 90) || (c >= 97 && c <= 122) || (c >= 48 && c <= 57) || c === 95;
const isAlpha = (c) => (c >= 65 && c <= 90) || (c >= 97 && c <= 122) || c === 95;

function lruGet(map, key) {
  const v = map.get(key);
  if (v === undefined) return undefined;
  map.delete(key);
  map.set(key, v);
  return v;
}
function lruSet(map, key, val, max = 4) {
  if (map.has(key)) map.delete(key);
  else if (map.size >= max) map.delete(map.keys().next().value);
  map.set(key, val);
  return val;
}

// abortGuard returns a predicate that turns true when CodeMirror aborts
// context (either already aborted or via its 'abort' event).
export function abortGuard(context) {
  let aborted = !!context.aborted;
  if (!aborted && context.addEventListener) context.addEventListener('abort', () => { aborted = true; });
  return () => aborted || !!context.aborted;
}

// blank returns sql with its comments and string literals replaced by
// spaces, as long as they were, so offsets are the same and a keyword in a
// string is no keyword. Backticked names stay.
//
// Keeps a small LRU of recent results so providers sharing a document (or
// alternating between raw SQL and JS-blanked SQL) do not re-scan it.
const blankCache = new Map();
export function blank(sql) {
  const hit = lruGet(blankCache, sql);
  if (hit !== undefined) return hit;
  const n = sql.length;
  let parts = null, last = 0;
  const emitSpaces = (a, b, mayHaveNL) => {
    if (a >= b) return;
    if (!parts) parts = [];
    if (a > last) parts.push(sql.slice(last, a));
    if (!mayHaveNL) {
      parts.push(' '.repeat(b - a));
    } else {
      let p = a;
      for (let k = a; k < b; k++) {
        if (sql.charCodeAt(k) === 10) {
          if (k > p) parts.push(' '.repeat(k - p));
          parts.push('\n');
          p = k + 1;
        }
      }
      if (b > p) parts.push(' '.repeat(b - p));
    }
    last = b;
  };
  for (let i = 0; i < n;) {
    const c = sql.charCodeAt(i);
    if ((c === 45 && i + 1 < n && sql.charCodeAt(i + 1) === 45) || c === 35) {
      const nl = sql.indexOf('\n', i + 1);
      const j = nl < 0 ? n : nl;
      emitSpaces(i, j, false);
      i = j;
    } else if (c === 47 && i + 1 < n && sql.charCodeAt(i + 1) === 42) {
      let j = sql.indexOf('*/', i + 2);
      j = j < 0 ? n : j + 2;
      emitSpaces(i, j, true);
      i = j;
    } else if (c === 96) {
      let j = i + 1;
      while (j < n) {
        const x = sql.charCodeAt(j);
        if (x === 96 || x === 10) break;
        j++;
      }
      i = j + 1;
    } else if (c === 39 || c === 34) {
      const triple = i + 2 < n && sql.charCodeAt(i + 1) === c && sql.charCodeAt(i + 2) === c;
      let j = i + (triple ? 3 : 1);
      let hasNL = triple;
      while (j < n) {
        const x = sql.charCodeAt(j);
        if (x === 92) {
          if (j + 1 < n && sql.charCodeAt(j + 1) === 10) hasNL = true;
          j += 2;
          continue;
        }
        if (triple) {
          if (x === c && j + 2 < n && sql.charCodeAt(j + 1) === c && sql.charCodeAt(j + 2) === c) { j += 3; break; }
        } else {
          if (x === c) { j++; break; }
          if (x === 10) break;
        }
        j++;
      }
      const end = j > n ? n : j;
      emitSpaces(i, end, hasNL);
      i = end;
    } else i++;
  }
  const res = parts ? (last < n && parts.push(sql.slice(last)), parts.join('')) : sql;
  return lruSet(blankCache, sql, res);
}

export const NOT_ALIAS = new Set('where on join left right inner outer cross full natural lateral group order limit union intersect except using window qualify having tablesample pivot unpivot for set select from partition when then else end and or not in is as'.split(' '));
const REF = '(`[^`\\n]+`|[A-Za-z_][\\w-]*(?:\\.[A-Za-z_0-9][\\w-]*){0,2})(?!\\s*\\()';
// An alias is never a keyword, so FROM a JOIN b leaves JOIN b to be read.
const ALIAS = '(?:\\s+(?:as\\s+)?(?!(?:' + [...NOT_ALIAS].join('|') + ')\\b)([A-Za-z_]\\w*))?';
// TABLE_AT is the words a table's name comes after: FROM and JOIN, and the
// statements that name a table that exists (DROP TABLE, UPDATE, MERGE INTO
// … USING, …). A MERGE's THEN INSERT, UPDATE or DELETE names none.
const TABLE_AT = '(?:\\b(?:from|join|using|clone|copy)' +
  '|\\bdrop\\s+(?:(?:materialized|external|snapshot)\\s+)?(?:table|view)(?:\\s+if\\s+exists)?' +
  '|\\balter\\s+(?:materialized\\s+)?(?:table|view)(?:\\s+if\\s+exists)?' +
  '|\\btruncate\\s+table' +
  '|(?<!\\bthen\\s+)\\b(?:(?:insert|merge)(?:\\s+into)?|delete(?:\\s+from)?|update))\\s+';
const FROM = new RegExp(TABLE_AT + REF + ALIAS, 'gi');
const MORE = new RegExp('\\s*,\\s*' + REF + ALIAS, 'y');

const unquote = (s) => s.replace(/`/g, '');

// parseRefs lists the tables a query reads: where its name is in the SQL,
// the name split into its parts, and the alias it is given.
const refsCache = new Map();
export function parseRefs(sql) {
  const clean = blank(sql);
  const hit = lruGet(refsCache, clean);
  if (hit !== undefined) return hit;
  const refs = [];
  const add = (m, from, k) => {
    // m[k] is the name; its offset is where it was matched from.
    const text = m[k];
    const start = clean.indexOf(text, from);
    let alias = m[k + 1] || '';
    if (NOT_ALIAS.has(alias.toLowerCase())) alias = '';
    refs.push({ start, end: start + text.length, text, parts: unquote(text).split('.'), alias });
    return m.index + m[0].length;
  };
  FROM.lastIndex = 0;
  let m;
  while ((m = FROM.exec(clean))) {
    let end = add(m, m.index, 1);
    for (;;) { // FROM a, b, c
      MORE.lastIndex = end;
      const more = MORE.exec(clean);
      if (!more || NOT_ALIAS.has(unquote(more[1]).toLowerCase())) break;
      const start = clean.indexOf(more[1], end);
      let alias = more[2] || '';
      if (NOT_ALIAS.has(alias.toLowerCase())) alias = '';
      refs.push({ start, end: start + more[1].length, text: more[1], parts: unquote(more[1]).split('.'), alias });
      end = more.index + more[0].length;
    }
    FROM.lastIndex = Math.max(FROM.lastIndex, end);
  }
  return lruSet(refsCache, clean, refs);
}

// resolve is the table a reference names, or null: a name of one part is a
// CTE or a table that needs a project and dataset.
export function resolve(ref) {
  const p = ref.parts;
  if (p.length === 3) return { project: p[0], dataset: p[1], table: p[2] };
  if (p.length === 2) return { project: defaultProject(), dataset: p[0], table: p[1] };
  return null;
}

// cteNames are the names the WITH clauses of sql give their CTEs.
const cteCache = new Map();
function cteNames(clean) {
  const hit = lruGet(cteCache, clean);
  if (hit !== undefined) return hit;
  const out = [];
  for (const m of clean.matchAll(/(?:\bwith(?:\s+recursive)?|,)\s*(`[^`\n]+`|[A-Za-z_]\w*)\s+as\s*\(/gi)) {
    const n = unquote(m[1]);
    if (!out.includes(n)) out.push(n);
  }
  return lruSet(cteCache, clean, out);
}

// KEYWORDS are left out of the editor's words.
const KEYWORDS = new Set([...NOT_ALIAS, ...'with recursive distinct by asc desc null true false case if all any exists between like rows range over current row unbounded preceding following interval struct array cast safe_cast extract date datetime time timestamp int64 float64 numeric bignumeric bool string bytes json geography insert into values update delete merge create replace table view temp temporary declare begin commit rollback'.split(' ')]);
// DBX_KEYWORDS and SF_KEYWORDS are dialect-specific words left out too.
const DBX_KEYWORDS = new Set('int bigint smallint tinyint long short double float decimal boolean binary void map timestamp_ntz variant try_cast lateral qualify pivot unpivot'.split(' '));
const SF_KEYWORDS = new Set('number bigint smallint tinyint double float decimal boolean binary variant object array timestamp_ntz timestamp_ltz timestamp_tz geography geometry lateral flatten ilike rlike iff qualify pivot unpivot try_cast sample'.split(' '));

// scanWords collects distinct >=2-char identifiers outside backticks from
// s[start..end) into map (first spelling per lowercase key) or via emit.
function scanWords(s, start, end, map, emit) {
  const seen = new Set();
  for (let i = start; i < end;) {
    const c = s.charCodeAt(i);
    if (c === 96) {
      i++;
      while (i < end) {
        const x = s.charCodeAt(i++);
        if (x === 96 || x === 10) break;
      }
      continue;
    }
    if (isAlpha(c)) {
      let j = i + 1;
      while (j < end && isWord(s.charCodeAt(j))) j++;
      if (j - i >= 2) {
        const w = s.slice(i, j);
        if (!seen.has(w)) {
          seen.add(w);
          const lo = w.toLowerCase();
          if (emit) emit(lo, w);
          else if (!map.has(lo)) map.set(lo, w);
        }
      }
      i = j;
      continue;
    }
    i++;
  }
}

// words are the names written anywhere in the editor but the one being
// typed at [from, to): backticked names, keywords and functions left out.
// Backticks and identifiers cannot cross newlines, so prefix [0, ls) and
// suffix [le, n) word maps are reused across edits on the current line.
let wordsMemo = null;
export function words(sql, from, to) {
  const dbx = onDbx(), sf = onSf(), fns = loadedFunctions();
  if (wordsMemo && wordsMemo.sql === sql && wordsMemo.from === from && wordsMemo.to === to && wordsMemo.dbx === dbx && wordsMemo.sf === sf && wordsMemo.fns === fns) {
    return wordsMemo.result;
  }
  const n = sql.length;
  const ls = from > 0 ? sql.lastIndexOf('\n', from - 1) + 1 : 0;
  let le = sql.indexOf('\n', to);
  if (le < 0) le = n;
  const sufLen = n - le;

  let prefixMap;
  if (ls === 0) {
    prefixMap = new Map();
  } else if (wordsMemo && wordsMemo.prefixLen === ls && sql.slice(0, ls) === wordsMemo.prefix) {
    prefixMap = wordsMemo.prefixMap;
  } else if (wordsMemo && wordsMemo.prefixLen > 0 && ls > wordsMemo.prefixLen && sql.slice(0, wordsMemo.prefixLen) === wordsMemo.prefix) {
    prefixMap = new Map(wordsMemo.prefixMap);
    scanWords(sql, wordsMemo.prefixLen, ls, prefixMap);
  } else {
    prefixMap = new Map();
    scanWords(sql, 0, ls, prefixMap);
  }

  let suffixMap;
  if (sufLen === 0) {
    suffixMap = new Map();
  } else if (wordsMemo && wordsMemo.suffixLen === sufLen && sql.slice(le) === wordsMemo.suffix) {
    suffixMap = wordsMemo.suffixMap;
  } else {
    suffixMap = new Map();
    scanWords(sql, le, n, suffixMap);
  }

  const lineText = from < to ? sql.slice(ls, from) + ' '.repeat(to - from) + sql.slice(to, le) : sql.slice(ls, le);
  const out = [];
  const seen = new Set();
  const add = (lo, w) => {
    if (seen.has(lo)) return;
    seen.add(lo);
    if (KEYWORDS.has(lo) || (dbx && DBX_KEYWORDS.has(lo)) || (sf && SF_KEYWORDS.has(lo)) || isFunctionName(w)) return;
    out.push(w);
  };
  for (const [lo, w] of prefixMap) add(lo, w);
  scanWords(lineText, 0, lineText.length, null, add);
  for (const [lo, w] of suffixMap) add(lo, w);

  wordsMemo = {
    sql, from, to, dbx, sf, fns, result: out,
    prefixLen: ls, prefix: ls ? sql.slice(0, ls) : '', prefixMap,
    suffixLen: sufLen, suffix: sufLen ? sql.slice(le) : '', suffixMap,
  };
  return out;
}

// ---- completion ----

const PLAIN = /^[A-Za-z_][A-Za-z0-9_]*$/;
// quoteIdent quotes a name that needs it: GoogleSQL uses backticks with \`,
// Databricks uses backticks doubled, Snowflake uses double quotes doubled.
export const quoteIdent = (s) => (PLAIN.test(s) ? s : onSf() ? '"' + s.replace(/"/g, '""') + '"' : '`' + s.replace(/`/g, onDbx() ? '``' : '\\`') + '`');
// refText names a table as a FROM takes it: in one pair of backticks for
// BigQuery, part by part for Databricks and Snowflake.
const refText = (r) => onDemand() ? [r.project, r.dataset, r.table].map(quoteIdent).join('.') : '`' + r.project + '.' + r.dataset + '.' + r.table + '`';

// walk follows path down the fields of a table's schema.
export function walk(fields, path) {
  let cur = fields;
  for (const name of path) {
    const f = (cur || []).find((x) => x.name.toLowerCase() === name.toLowerCase());
    if (!f || !f.fields) return null;
    cur = f.fields;
  }
  return cur;
}

// columnsOf are a card's columns: BigQuery's, else those the model's config
// lists, which have no types.
export function columnsOf(card) {
  if (!card) return [];
  const doc = {};
  for (const c of (card.model && card.model.columns) || []) doc[c.name] = c.description;
  if (card.detail && card.detail.schema && card.detail.schema.length) {
    return card.detail.schema.map((f) => ({ ...f, description: f.description || doc[f.name] || '' }));
  }
  return ((card.model && card.model.columns) || []).map((c) => ({ name: c.name, type: '', description: c.description }));
}

export const typeText = (f) => (f.mode === 'REPEATED' ? 'ARRAY<' : '') + (f.type === 'RECORD' ? 'STRUCT' : (f.type || '')) + (f.mode === 'REPEATED' ? '>' : '');

// mergeColumns is one completion per column name, in any case, of tables:
// each table once, in the order the query reads them, as { name, aliases,
// owner, cols }. A name keeps its first table's spelling; one in several
// tables says how many and their types, and its info lists them. owner is
// what the detail calls a column in one table, when showOwner.
export function mergeColumns(tables, showOwner) {
  const byName = new Map();
  for (const t of tables) {
    for (const f of t.cols) {
      const key = f.name.toLowerCase();
      const m = byName.get(key) || { f, from: [] };
      if (!m.from.some((x) => x.t === t)) m.from.push({ t, f });
      byName.set(key, m);
    }
  }
  return [...byName.values()].map(({ f, from }) => {
    const types = [...new Set(from.map((x) => typeText(x.f)).filter(Boolean))].join('/');
    const where = from.length > 1 ? from.length + ' tables' : showOwner ? from[0].t.owner : '';
    const desc = (from.find((x) => x.f.description) || {}).f;
    let info = desc ? desc.description : '';
    if (from.length > 1 || from[0].t.aliases.length > 1) {
      const names = from.map((x) => x.t.name + (x.t.aliases.length ? ' (' + x.t.aliases.join(', ') + ')' : ''));
      const w = Math.max(...names.map((n) => n.length));
      info = from.map((x, i) => (names[i].padEnd(w) + '  ' + typeText(x.f)).trimEnd()).join('\n') + (info ? '\n\n' + info : '');
    }
    return {
      label: f.name, detail: [types, where].filter(Boolean).join(' · '), type: f.type === 'RECORD' ? 'namespace' : 'property',
      info: info || undefined, boost: 2,
    };
  });
}

// replaceFrom makes an apply that puts text over the name being typed,
// from where it began (backtick included) to the cursor.
function applyAt(start, text, then) {
  return (view, _completion, _from, to) => {
    // A closing backtick the cursor stands before goes too.
    const end = view.state.doc.sliceString(to, to + 1) === '`' ? to + 1 : to;
    view.dispatch({ changes: { from: start, to: end, insert: text }, selection: { anchor: start + text.length } });
    if (then) setTimeout(() => cm.startCompletion(view), 0);
  };
}

export async function tableOptions(tok, tokStart, clean, isAborted) {
  const raw = unquote(tok);
  const parts = raw.split('.');
  const ticked = tok.startsWith('`');
  const lead = ticked ? '`' : '';
  const proj = defaultProject();
  const options = [];
  const lastDot = tok.lastIndexOf('.');
  const tailStart = lastDot < 0 ? 0 : lastDot + 1;
  const from = tokStart + tailStart + (tok[tailStart] === '`' ? 1 : 0);
  const addTables = async (project, dataset) => {
    const ts = await tables(project, dataset);
    if (isAborted && isAborted()) return false;
    for (const t of ts || []) {
      options.push({ label: t.id, detail: t.type.toLowerCase().replace('_', ' '), type: 'class', boost: 1,
        apply: applyAt(tokStart, refText({ project, dataset, table: t.id })) });
    }
    return !!ts;
  };
  if (parts.length === 1) {
    const od = onDemand();
    const sf = onSf();
    const [ms, ds, ps] = await Promise.all([models(), proj ? datasets(proj) : null, projects()]);
    if (isAborted && isAborted()) return null;
    for (const n of cteNames(clean)) options.push({ label: n, detail: 'cte', type: 'class', boost: 5, apply: applyAt(tokStart, quoteIdent(n)) });
    for (const m of ms || []) {
      options.push({ label: m.dataset + '.' + m.name, detail: m.kind, type: 'class', boost: 3, info: m.description || undefined,
        apply: applyAt(tokStart, refText({ project: m.project, dataset: m.dataset, table: m.name })) });
    }
    const projBoost = od || ticked ? 2 : 1;
    for (const p of ps || []) {
      const insert = od ? quoteIdent(p) + '.' : (ticked || !PLAIN.test(p) ? '`' + p + '.' : p + '.');
      options.push({ label: p, detail: sf ? 'database' : od ? 'catalog' : 'project', type: 'namespace', boost: projBoost, apply: applyAt(tokStart, insert, true) });
    }
    for (const d of ds || []) {
      const insert = od ? quoteIdent(d) + '.' : lead + d + '.';
      options.push({ label: d, detail: od ? 'schema' : 'dataset', type: 'namespace', boost: 1, apply: applyAt(tokStart, insert, true) });
    }
    return { from, options };
  }
  if (parts.length === 2) {
    const od = onDemand();
    const ds = (proj && (await datasets(proj))) || [];
    if (isAborted && isAborted()) return null;
    if (ds.includes(parts[0])) {
      await addTables(proj, parts[0]);
    } else { // the first part is a project, catalog, or database
      const dlist = (await datasets(parts[0])) || [];
      if (isAborted && isAborted()) return null;
      for (const d of dlist) {
        const insert = od ? quoteIdent(parts[0]) + '.' + quoteIdent(d) + '.' : lead + parts[0] + '.' + d + '.';
        options.push({ label: d, detail: od ? 'schema' : 'dataset', type: 'namespace', apply: applyAt(tokStart, insert, true) });
      }
    }
    return isAborted && isAborted() ? null : { from, options };
  }
  if (parts.length === 3) await addTables(parts[0], parts[1]);
  return isAborted && isAborted() ? null : { from, options };
}

// partStart is where typed begins label or a part of it after `.`, `_` or
// `-`, any case, or -1: HOL finds 050_HOLIDAYS, as a prefix alone
// never would.
export function partStart(label, typed) {
  const l = label.toLowerCase(), t = typed.toLowerCase();
  if (l.startsWith(t)) return 0;
  for (const m of l.matchAll(/[._-]+/g)) {
    const i = m.index + m[0].length;
    if (i < l.length && l.startsWith(t, i)) return i;
  }
  return -1;
}

// partMatch is how typed matches label, or null: rank 0 when it begins the
// label, 1 when it begins a part of it, 2 when each of its words (split at
// `.`, `_` or `-`) begins a part, in order, so 0300_ROI finds
// 0300_PROMOTIONS_DATA_ROI. ranges are the [from, to, …] it covers.
export function partMatch(label, typed) {
  const at = partStart(label, typed);
  if (at >= 0) return { rank: at > 0 ? 1 : 0, ranges: typed ? [at, at + typed.length] : [] };
  const ws = typed.toLowerCase().split(/[._-]+/).filter(Boolean);
  if (ws.length < 2) return null;
  const l = label.toLowerCase();
  const starts = [0, ...[...l.matchAll(/[._-]+/g)].map((m) => m.index + m[0].length)];
  const ranges = [];
  let k = 0;
  for (const w of ws) {
    while (k < starts.length && !l.startsWith(w, starts[k])) k++;
    if (k === starts.length) return null;
    ranges.push(starts[k], starts[k] + w.length);
    k++;
  }
  return { rank: 2, ranges };
}

// byParts keeps the options typed matches (see partMatch), the best
// matches first, then by boost, as a table name is often known by a word in
// its middle or a few of its words.
export function byParts(options, typed) {
  return options
    .map((o, i) => ({ o, i, m: partMatch(o.label, typed) }))
    .filter((x) => x.m)
    .sort((a, b) => a.m.rank - b.m.rank || (b.o.boost || 0) - (a.o.boost || 0) || a.i - b.i)
    .map((x) => ({ ...x.o, ranges: x.m.ranges }));
}

// partsResult is a completion result of all, as byParts keeps them for the
// text typed since from (typedOf makes it what byParts matches), which
// filters all again at each key on the page, asking nothing, while
// stillValid says the typed text still asks for this list; when it no
// longer does, or the text before from changes, CodeMirror asks again.
// null when nothing matches.
export function partsResult(all, from, typedOf, stillValid, typed) {
  const options = byParts(all, typedOf(typed));
  if (!options.length) return null;
  return {
    from, options, filter: false, getMatch: (o) => o.ranges,
    update(current, from2, to, ctx) {
      if (from2 !== from || to < from) return null;
      const now = ctx.state.sliceDoc(from, to);
      if (!stillValid(now)) return null;
      return { ...current, options: byParts(all, typedOf(now)) };
    },
  };
}

const TABLE_SINGLE = new Set(['from', 'join', 'using', 'clone', 'copy']);
const TABLE_DML = new Set(['insert', 'merge', 'delete', 'update']);
const FROM_STOP = new Set(['where', 'select', 'on', 'having', 'qualify', 'window', 'limit']);

// prevWord reads the maximal \w+ word ending before i after skipping spaces,
// or null if the first non-space character before i is not a word character.
function prevWord(s, i) {
  while (i > 0 && isSpace(s.charCodeAt(i - 1))) i--;
  if (i === 0 || !isWord(s.charCodeAt(i - 1))) return null;
  let a = i - 1;
  while (a > 0 && isWord(s.charCodeAt(a - 1))) a--;
  return { word: s.slice(a, i).toLowerCase(), start: a };
}

// inFromList is whether a table is what the text before start asks for:
// after FROM, JOIN or another TABLE_AT word, or after a comma in a FROM list.
export function inFromList(clean, start) {
  if (start <= 0) return false;
  let i = start;
  while (i > 0 && isSpace(clean.charCodeAt(i - 1))) i--;
  // TABLE_AT words require trailing whitespace before start.
  if (i < start && i > 0 && isWord(clean.charCodeAt(i - 1))) {
    const ws = [];
    let p = i;
    for (let n = 0; n < 5; n++) {
      const w = prevWord(clean, p);
      if (!w) break;
      ws.push(w.word);
      p = w.start;
    }
    const w0 = ws[0], w1 = ws[1];
    if (TABLE_SINGLE.has(w0)) return true;
    if (TABLE_DML.has(w0)) return w1 !== 'then';
    if (w0 === 'into') return (w1 === 'insert' || w1 === 'merge') && ws[2] !== 'then';
    if (w0 === 'table' && w1 === 'truncate') return true;
    let k = 0;
    if (w0 === 'exists') {
      if (w1 !== 'if') return false;
      k = 2;
    }
    if (ws[k] === 'table' || ws[k] === 'view') {
      const prev = ws[k + 1];
      if (prev === 'drop' || prev === 'alter') return true;
      if (prev === 'materialized' && (ws[k + 2] === 'drop' || ws[k + 2] === 'alter')) return true;
      if ((prev === 'external' || prev === 'snapshot') && ws[k + 2] === 'drop') return true;
    }
    return false;
  }
  // Comma in a FROM or JOIN list: walk backward to the nearest clause keyword.
  if (i === 0 || clean.charCodeAt(i - 1) !== 44 /* ',' */) return false;
  i--;
  while (i > 0) {
    while (i > 0 && !isWord(clean.charCodeAt(i - 1))) i--;
    if (i === 0) break;
    const end = i;
    while (i > 0 && isWord(clean.charCodeAt(i - 1))) i--;
    const w = clean.slice(i, end).toLowerCase();
    if (w === 'from' || w === 'join') return true;
    if (FROM_STOP.has(w)) return false;
    if (w === 'by') {
      const prev = prevWord(clean, i);
      if (prev && (prev.word === 'group' || prev.word === 'order')) return false;
    }
  }
  return false;
}

// AFTER_TABLE is the end of a table in FROM or JOIN (or a list of them),
// with its alias: where PIVOT and UNPIVOT go.
const NOT_KEYWORD = '(?!(?:' + [...NOT_ALIAS].join('|') + ')\\b)';
const AFTER_TABLE = new RegExp('\\b(?:from|join)\\s+' + NOT_KEYWORD + REF + ALIAS + '(?:\\s*,\\s*' + REF + ALIAS + ')*\\s+$', 'i');
const AFTER_PAREN_FROM = /\b(?:from|join)\s*(?:unnest\s*)?$/i;

// afterTable is whether the text before start ends with a table in FROM or
// JOIN, a subquery or UNNEST(…) there, and its alias: where PIVOT and
// UNPIVOT go, as in FROM t PIVOT(…) or FROM (SELECT …) AS s UNPIVOT(…).
export function afterTable(clean, start) {
  if (start <= 0) return false;
  let ws = start;
  while (ws > 0 && isSpace(clean.charCodeAt(ws - 1))) ws--;
  let i;
  if (ws < start) {
    if (AFTER_TABLE.test(clean.slice(Math.max(0, start - 400), start))) return true;
    // A bracket closed after FROM or JOIN, with optional [AS] alias and trailing space.
    if (ws > 0 && clean.charCodeAt(ws - 1) === 41 /* ')' */) {
      i = ws - 1;
    } else {
      let wStart = ws;
      while (wStart > 0 && isWord(clean.charCodeAt(wStart - 1))) wStart--;
      if (wStart === ws) return false;
      const first = clean.charCodeAt(wStart);
      if (first >= 48 && first <= 57) return false;
      if (NOT_ALIAS.has(clean.slice(wStart, ws).toLowerCase())) return false;
      let p = wStart;
      while (p > 0 && isSpace(clean.charCodeAt(p - 1))) p--;
      if (p === wStart) return false;
      if (p > 0 && clean.charCodeAt(p - 1) === 41 /* ')' */) {
        i = p - 1;
      } else if (p >= 2 && (clean.charCodeAt(p - 2) | 32) === 97 && (clean.charCodeAt(p - 1) | 32) === 115) {
        let q = p - 2;
        while (q > 0 && isSpace(clean.charCodeAt(q - 1))) q--;
        if (q < p - 2 && q > 0 && clean.charCodeAt(q - 1) === 41 /* ')' */) i = q - 1;
        else return false;
      } else {
        return false;
      }
    }
  } else {
    if (clean.charCodeAt(start - 1) !== 41 /* ')' */) return false;
    i = start - 1;
  }
  for (let depth = 0; i >= 0; i--) {
    const c = clean.charCodeAt(i);
    if (c === 41) depth++;
    else if (c === 40 && --depth === 0) break;
  }
  return i > 0 && AFTER_PAREN_FROM.test(clean.slice(Math.max(0, i - 40), i));
}

// madeColumns are the columns the PIVOTs and UNPIVOTs in clean[from, to)
// make, as { name, by }: sql gives the strings' text, which clean blanks.
// A PIVOT names a column for each value as BigQuery does: by its alias or
// the value itself ('Q1' gives Q1, 1 gives _1, -1 minus_1, DATE
// '2024-01-31' _2024_01_31), after the aggregate's prefix and _ when it has
// one; a value of any other kind with no alias names none. An UNPIVOT makes
// its values and name columns.
//
// On Databricks (dbx) a value names its column by its alias or itself ('Q1'
// gives Q1, 1 gives 1, DATE '2024-01-31' 2024-01-31), and only when there is
// more than one aggregate is the aggregate's alias put after it, with _.
const PIVOT_RE = /\b(un)?pivot(?:\s+(?:include|exclude)\s+nulls)?\s*\(/gi;
export function madeColumns(sql, clean, from = 0, to = clean.length, dbx = onDbx()) {
  const out = [];
  const add = (name, by) => { if (name && !out.some((c) => c.name === name)) out.push({ name, by }); };
  PIVOT_RE.lastIndex = from;
  for (let m; (m = PIVOT_RE.exec(clean)) && m.index < to;) {
    const open = m.index + m[0].length - 1;
    const close = closeOf(clean, open);
    const forAt = close < 0 ? -1 : keywordAt(clean, open + 1, close, 'for');
    const inAt = forAt < 0 ? -1 : keywordAt(clean, forAt, close, 'in');
    if (inAt < 0) continue;
    if (m[1]) {
      for (const n of clean.slice(open + 1, forAt).match(/[A-Za-z_]\w*/g) || []) add(n, 'unpivot');
      add((/^\s*for\s+([A-Za-z_]\w*)\s*$/i.exec(clean.slice(forAt, inAt)) || [])[1], 'unpivot');
      continue;
    }
    const list = clean.indexOf('(', inAt);
    const listEnd = list < 0 ? -1 : closeOf(clean, list);
    if (listEnd < 0 || listEnd > close) continue;
    const prefixes = splitTop(clean, open + 1, forAt).filter(([a, b]) => clean.slice(a, b).trim()).map(([a, b]) => {
      const p = /(?:\bas\s+|\)\s*)([A-Za-z_]\w*)\s*$/i.exec(clean.slice(a, b));
      return p ? p[1] : '';
    });
    for (const [a, b] of splitTop(clean, list + 1, listEnd)) {
      if (dbx) {
        const name = dbxPivotName(sql.slice(a, b), clean.slice(a, b));
        // An aggregate with no alias of several names its column by its
        // SQL, which isn't worth guessing.
        if (prefixes.length === 1) add(name, 'pivot');
        else for (const p of prefixes) if (name && p) add(name + '_' + p, 'pivot');
        continue;
      }
      const name = pivotName(sql.slice(a, b), clean.slice(a, b));
      for (const p of prefixes) if (name) add(p ? p + '_' + name : name, 'pivot');
    }
  }
  return out;
}

// pivotName is the column a value of a PIVOT's IN list names, or ''.
function pivotName(raw, clean) {
  const t = raw.trim();
  const alias = (rest) => (/^\s*(?:as\s+)?([A-Za-z_]\w*)\s*$/i.exec(rest) || [])[1];
  const two = (n) => n.padStart(2, '0');
  let m, lit = null;
  if ((m = /^(['"])((?:\\.|(?!\1)[^\\])*)\1/.exec(t))) lit = m[2];
  else if ((m = /^date\s*(['"])(\d{4})-(\d{1,2})-(\d{1,2})\1/i.exec(t))) lit = '_' + m[2] + '_' + two(m[3]) + '_' + two(m[4]);
  else if ((m = /^(-)?\s*(\d+)(?![\w.])/.exec(t))) lit = (m[1] ? 'minus_' : '_') + m[2];
  else if ((m = /^(true|false|null)\b/i.exec(t))) lit = m[1].toUpperCase();
  if (lit === null) return (/\bas\s+([A-Za-z_]\w*)\s*$/i.exec(clean) || [])[1] || '';
  const rest = t.slice(m[0].length);
  return rest.trim() ? alias(rest) || '' : lit;
}

// dbxPivotName is the column a value of a PIVOT's IN list names on
// Databricks, or ''.
function dbxPivotName(raw, clean) {
  const t = raw.trim();
  let m, lit = null;
  if ((m = /^(?:date\s*)?(['"])((?:\\.|(?!\1)[^\\])*)\1/i.exec(t))) lit = m[2];
  else if ((m = /^-?\s*\d+(?:\.\d+)?(?![\w.])/.exec(t))) lit = m[0].replace(/\s/g, '');
  else if ((m = /^(true|false|null)\b/i.exec(t))) lit = m[1].toLowerCase();
  if (lit === null) return (/\bas\s+([A-Za-z_]\w*)\s*$/i.exec(clean) || [])[1] || '';
  const rest = t.slice(m[0].length);
  return rest.trim() ? (/^\s*(?:as\s+)?([A-Za-z_]\w*)\s*$/i.exec(rest) || [])[1] || '' : lit;
}

// keywordAt is where the word kw is in clean[a, b), at the level of a, or -1.
function keywordAt(clean, a, b, kw) {
  const re = new RegExp('\\b' + kw + '\\b', 'iy');
  for (let i = a, depth = 0; i < b; i++) {
    const c = clean[i];
    if (c === '(' || c === '[') depth++;
    else if (c === ')' || c === ']') depth--;
    else if (depth === 0) { re.lastIndex = i; if (re.test(clean)) return i; }
  }
  return -1;
}

// closeOf is where the bracket at open closes in clean, or -1.
function closeOf(clean, open) {
  for (let i = open, depth = 0; i < clean.length; i++) {
    if (clean[i] === '(') depth++;
    else if (clean[i] === ')' && --depth === 0) return i;
  }
  return -1;
}

// splitTop is [from, to) of each comma-separated part of clean[a, b), at
// the level of a. A string is blank in clean, so a part may look empty.
function splitTop(clean, a, b) {
  const out = [];
  let start = a;
  for (let i = a, depth = 0; i < b; i++) {
    const c = clean[i];
    if (c === '(' || c === '[') depth++;
    else if (c === ')' || c === ']') depth--;
    else if (c === ',' && depth === 0) { out.push([start, i]); start = i + 1; }
  }
  out.push([start, b]);
  return out;
}

// statementAt is where the statement the cursor is in begins and ends: the
// text between the semicolons around it, whatever the rest of a script is.
export function statementAt(sql, pos) {
  const clean = blank(sql);
  const a = clean.lastIndexOf(';', pos - 1) + 1;
  const b = clean.indexOf(';', pos);
  return [a, b < 0 ? sql.length : b];
}

async function columnOptions(tok, tokStart, sql, pos, isAborted) {
  // Only the tables the statement being written reads are active: a script
  // may query many others, and their columns have no place here.
  const [from0, to0] = statementAt(sql, pos);
  const refs = parseRefs(sql).filter((r) => r.start >= from0 && r.start < to0);
  const parts = tok.replace(/`/g, '').split('.');
  const qual = parts.slice(0, -1);
  const lastDot = tok.lastIndexOf('.');
  const from = tokStart + (lastDot < 0 ? (tok.startsWith('`') ? 1 : 0) : lastDot + 1);
  const cards = await Promise.all(refs.map(async (r) => {
    const t = resolve(r);
    return { ref: r, card: t ? await tableCard(t) : null };
  }));
  if (isAborted && isAborted()) return null;
  const options = [];
  const field = (f, owner, boost) => ({
    label: f.name, detail: [typeText(f), owner].filter(Boolean).join(' · '), type: f.type === 'RECORD' ? 'namespace' : 'property',
    info: f.description || undefined, boost,
    apply: quoteIdent(f.name) !== f.name ? (view, _c, a, b) => view.dispatch({ changes: { from: a, to: b, insert: quoteIdent(f.name) } }) : undefined,
  });
  if (qual.length) {
    // A table's name or alias lists its columns; a struct column its fields.
    const first = qual[0].toLowerCase();
    const hit = cards.find((c) => c.card && (c.ref.alias.toLowerCase() === first || c.ref.parts[c.ref.parts.length - 1].toLowerCase() === first));
    let fields = null;
    if (hit) fields = walk(columnsOf(hit.card), qual.slice(1)) || [];
    else {
      for (const c of cards) {
        const f = walk(columnsOf(c.card), qual);
        if (f) { fields = f; break; }
      }
    }
    if (fields) {
      for (const f of fields) options.push(field(f, hit ? hit.ref.alias || hit.ref.parts[hit.ref.parts.length - 1] : '', 2));
      return { from, options };
    }
    // SAFE. comes before a function, in BigQuery; on Databricks it may be a
    // schema.
    if (qual.length === 1 && first === 'safe' && !onDemand()) {
      const fns = await functionOptions(1);
      return isAborted && isAborted() ? null : { from, options: fns };
    }
    // Anything else, such as a CTE, offers everything below.
  }
  const names = new Set();
  // Each table once, however many times the statement reads it.
  const tables = new Map();
  for (const c of cards) {
    const name = c.ref.parts[c.ref.parts.length - 1];
    if (c.ref.alias) { options.push({ label: c.ref.alias, detail: name, type: 'class', boost: 0 }); names.add(c.ref.alias.toLowerCase()); }
    const r = resolve(c.ref);
    if (!r || !c.card) continue;
    const key = (r.project + '.' + r.dataset + '.' + r.table).toLowerCase();
    const t = tables.get(key) || { name, aliases: [], refs: 0, cols: columnsOf(c.card) };
    t.refs++;
    if (c.ref.alias && !t.aliases.includes(c.ref.alias)) t.aliases.push(c.ref.alias);
    tables.set(key, t);
  }
  for (const t of tables.values()) t.owner = t.refs === 1 && t.aliases.length ? t.aliases[0] : t.name;
  for (const o of mergeColumns([...tables.values()], cards.length > 1)) {
    names.add(o.label.toLowerCase());
    if (quoteIdent(o.label) !== o.label) o.apply = (view, _c, a, b) => view.dispatch({ changes: { from: a, to: b, insert: quoteIdent(o.label) } });
    options.push(o);
  }
  // The columns a PIVOT or UNPIVOT of the statement makes.
  if (!qual.length) {
    for (const c of madeColumns(sql, blank(sql), from0, to0)) {
      if (names.has(c.name.toLowerCase())) continue;
      names.add(c.name.toLowerCase());
      const o = { label: c.name, detail: c.by, type: 'property', boost: 2 };
      if (quoteIdent(c.name) !== c.name) o.apply = (view, _c, a, b) => view.dispatch({ changes: { from: a, to: b, insert: quoteIdent(c.name) } });
      options.push(o);
    }
  }
  // The warehouse's functions, below the columns, unless a backticked name
  // is being typed.
  if (!qual.length && !tok.startsWith('`')) {
    const fns = await functionOptions(1);
    if (isAborted && isAborted()) return null;
    options.push(...fns);
  }
  // Every other word in the editor: a CTE's columns and aliases, names in
  // another statement, whatever has been typed.
  for (const w of words(sql, from, pos)) {
    if (!names.has(w.toLowerCase())) options.push({ label: w, type: 'text', boost: 0 });
  }
  return { from, options };
}

// tableToken extracts the dotted identifier ending at pos, allowing either
// GoogleSQL whole-path backticks (`proj.ds.tbl) or Databricks per-part
// backticks (`my-cat`.`my-sch`.tbl).
const TABLE_TOK = /(?:`[^`\n]*`?|[\w\-]*)(?:\.(?:`[^`\n]*`?|[\w\-]*))*$/;
export function tableToken(clean, pos) {
  if (pos <= 0) return { tok: '', tokStart: 0 };
  const ls = clean.lastIndexOf('\n', pos - 1) + 1;
  let hasTick = false;
  for (let k = pos - 1; k >= ls; k--) {
    if (clean.charCodeAt(k) === 96) { hasTick = true; break; }
  }
  if (!hasTick) {
    let i = pos;
    while (i > ls) {
      const c = clean.charCodeAt(i - 1);
      if (isWord(c) || c === 45 || c === 46) i--;
      else break;
    }
    return { tok: clean.slice(i, pos), tokStart: i };
  }
  const m = TABLE_TOK.exec(clean.slice(ls, pos));
  const tok = m ? m[0].replace(/`$/, '') : '';
  return { tok, tokStart: pos - (m ? m[0].length : 0) };
}

export async function scratchCompleteSource(context) {
  const dead = abortGuard(context);
  if (dead()) return null;
  const { state, pos } = context;
  const sql = docText(state.doc);
  const clean = blank(sql);
  // Not in a comment or string.
  if (clean[pos - 1] === ' ' && sql[pos - 1] !== ' ' && sql[pos - 1] !== undefined) return null;
  const { tok, tokStart } = tableToken(clean, pos);
  const fromList = inFromList(clean, tokStart);
  // An argument of fixed values, as DATE_TRUNC's granularity, offers them
  // and nothing else, as soon as the argument begins.
  const values = !fromList && !tok.includes('.') && !tok.startsWith('`') && valueOptions(sql, tokStart);
  if (values) return { from: tokStart, options: values, validFor: /^[\w()]*$/ };
  if (!tok && !context.explicit) return null;
  if (!tok && !fromList && !context.explicit) return null;
  if (fromList) {
    // Tables match by any part of their name, not the editor's prefix, so
    // the list is filtered here, then on the page at each key while the
    // last part of the name grows; a . or ` starts a new part, and -- a
    // comment, so CodeMirror asks again.
    const r = await tableOptions(tok, tokStart, clean, dead);
    if (dead() || !r) return null;
    const namePart = (text) => /^[\w-]*$/.test(text) && !text.includes('--');
    return partsResult(r.options, r.from, unquote, namePart, sql.slice(r.from, pos));
  }
  // After a table in FROM, PIVOT and UNPIVOT, while what is typed begins one.
  if (!tok.includes('.') && !tok.startsWith('`') && afterTable(clean, tokStart)) {
    const clauses = await clauseOptions(9);
    if (dead()) return null;
    const begins = (text) => clauses.some((c) => c.label.startsWith(text.toUpperCase()));
    if (begins(tok)) return { from: tokStart, options: clauses, validFor: (text) => /^\w*$/.test(text) && begins(text) };
  }
  // PIVOT( takes an aggregate call, and nothing else, before FOR.
  if (!tok.includes('.') && !tok.startsWith('`') && inPivotAggregate(sql, tokStart)) {
    const aggs = await functionOptions(1, true);
    return dead() ? null : { from: tokStart, options: aggs, validFor: /^\w*$/ };
  }
  const r = await columnOptions(tok, tokStart, sql, pos, dead);
  if (dead() || !r || !r.options.length) return null;
  return { from: r.from, options: r.options, validFor: /^[\w]*$/ };
}
const source = scratchCompleteSource;

// ---- hover ----

// stamp formats a compact UTC timestamp like "Oct 16, 05:04 UTC" (including
// the year only when it differs from the current UTC year).
const stamp = (iso) => {
  const t = new Date(iso);
  if (!(t.getUTCFullYear() > 2000)) return '';
  const sameYear = t.getUTCFullYear() === new Date().getUTCFullYear();
  const opts = { month: 'short', day: 'numeric', hour: '2-digit', minute: '2-digit', hour12: false, timeZone: 'UTC' };
  if (!sameYear) opts.year = 'numeric';
  return t.toLocaleString('en-US', opts) + ' UTC';
};

function el(tag, cls, text) {
  const e = document.createElement(tag);
  if (cls) e.className = cls;
  if (text !== undefined) e.textContent = text;
  return e;
}

// consoleURL is the table's page, as u opens it: the server's (Catalog
// Explorer for Databricks, Snowsight for Snowflake), else the BigQuery
// console's. Empty for on-demand warehouses when the server has no URL
// (e.g. locator-style Snowflake accounts).
const consoleURL = (c) => c.url || (onDemand() ? '' : 'https://console.cloud.google.com/bigquery?project=' + encodeURIComponent(c.project) +
  `&ws=!1m5!1m4!4m3!1s${encodeURIComponent(c.project)}!2s${encodeURIComponent(c.dataset)}!3s${encodeURIComponent(c.table)}`);

// flash shows a button's done text for a moment.
function flash(btn, text) {
  const was = btn.dataset.was || btn.textContent;
  btn.dataset.was = was;
  btn.textContent = text;
  clearTimeout(btn.flashing);
  btn.flashing = setTimeout(() => { btn.textContent = was; delete btn.dataset.was; }, 1500);
}

// queryTable opens a new Scratch on a SELECT * … LIMIT 100 of the card's
// table, left to run (as the declarations table's preview is).
export async function queryTable(card) {
  if (!S.caps.scratch) { say('scratch queries need BigQuery access, which this project lacks'); return; }
  try {
    const f = await post('/api/scratch/create', { form: 'table', location: (card.detail && card.detail.location) || '',
      table: { project: card.project, dataset: card.dataset, table: card.table } });
    if (hooks.openScratch) await hooks.openScratch(f.id);
  } catch (e) { say(e.message); }
}

// cardDOM is the compact editor hover card of a table: a strip of the kind
// and the actions, the name on one line (a link to BigQuery), the stats on
// a line, the file on its own, and a scrollable schema table.
export function cardDOM(card) {
  const root = el('div', 'sc-card');
  const d = card.detail, mdl = card.model;
  const cols = columnsOf(card);
  const modelDoc = {};
  for (const c of (mdl && mdl.columns) || []) modelDoc[c.name] = c.description;
  const full = `${card.project}.${card.dataset}.${card.table}`;

  const bar = el('div', 'sc-card-bar');
  const kind = (mdl && mdl.kind) || (d && d.type && d.type.toLowerCase().replace('_', ' ')) || '';
  if (kind) bar.append(el('span', 'sc-card-kind', kind));
  const actions = el('div', 'sc-card-actions');
  const where = onDbx() ? 'Catalog Explorer' : onSf() ? 'Snowsight' : 'BigQuery';
  const ref = refText(card);
  const url = consoleURL(card);
  const nameBtn = el('button', 'sc-card-link sc-card-copyname', '⧉\u00a0name');
  // The one filled button, after the kind: the card's table in a new Scratch.
  if (S.caps.scratch) {
    const queryBtn = el('button', 'sc-card-link sc-card-query', '▷\u00a0query');
    queryBtn.title = 'New Scratch query: SELECT * FROM ' + ref + ' LIMIT 100, not run (q, on a card K showed or you clicked in)';
    queryBtn.addEventListener('click', () => queryTable(card));
    bar.append(queryBtn);
  }
  nameBtn.title = 'Copy ' + ref + ' (y, on a card K showed or you clicked in)';
  if (url) {
    const openBtn = el('button', 'sc-card-link sc-card-open', '↗\u00a0bigquery');
    if (onDbx()) openBtn.textContent = '↗\u00a0catalog';
    else if (onSf()) openBtn.textContent = '↗\u00a0snowsight';
    openBtn.title = 'Open in ' + where + ' (u, on a card K showed or you clicked in)';
    openBtn.addEventListener('click', () => openLink(url));
    actions.append(openBtn, el('span', 'sc-card-sep', ' · '), nameBtn);
  } else {
    actions.append(nameBtn);
  }
  const search = el('button', 'sc-card-link', '⌕\u00a0filter');
  search.title = 'Filter the columns (f, on a card K showed or you clicked in)';
  const copyBtn = el('button', 'sc-card-link', '⧉\u00a0columns');
  if (cols.length) actions.append(el('span', 'sc-card-sep', ' │ '), search, el('span', 'sc-card-sep', ' · '), copyBtn);
  bar.append(actions);
  root.append(bar);

  // The whole name, wrapping after a dot when it does not fit on one line.
  const name = url ? el('a', 'sc-card-nameline') : el('span', 'sc-card-nameline');
  if (url) {
    name.href = url;
    name.target = '_blank';
    name.rel = 'noopener';
    name.title = full + ': open in ' + where;
  } else {
    name.title = full;
  }
  const qual = el('span', 'sc-card-qual');
  qual.append(`${card.project}.`, document.createElement('wbr'), `${card.dataset}.`, document.createElement('wbr'));
  name.append(qual, el('span', 'sc-card-name', card.table));
  root.append(name);
  // Quoted, as y copies it, so it pastes into a FROM.
  nameBtn.addEventListener('click', () => {
    copy(ref, 'copied ' + ref);
    flash(nameBtn, '✓\u00a0copied');
  });

  // No columns says so, so the card never looks like it failed to load.
  if (!cols.length) root.append(el('div', 'sc-card-warn', 'no schema: ' + (card.error || site() + ' lists no columns for it')));
  else if (card.error) root.append(el('div', 'sc-card-warn', card.error));

  const desc = (d && d.description) || (mdl && mdl.description) || '';
  if (desc) {
    const descEl = el('div', 'sc-card-desc', desc);
    descEl.title = desc;
    root.append(descEl);
  }

  // The facts as labelled rows: size, modified, partitioning and
  // clustering (each labelled as its columns are tagged in the schema
  // below; both name top-level columns only), and the file.
  const layout = el('div', 'sc-card-layout');
  let facts = 0;
  const fact = (key, val, cls) => {
    layout.append(el('span', 'sc-card-layout-key' + (cls ? ' ' + cls : ''), key), typeof val === 'string' ? el('span', 'sc-card-layout-val', val) : val);
    facts++;
  };
  const size = [];
  if (d && d.numRows >= 0) size.push(d.numRows.toLocaleString() + ' rows');
  if (d && d.numBytes >= 0) size.push(fmtBytes(d.numBytes));
  if (d && d.location) size.push(d.location);
  if (size.length) fact(size.length > 1 || !d.location ? 'size' : 'location', size.join(' · '));
  if (d && d.modified && stamp(d.modified)) fact('modified', stamp(d.modified));
  const keyOf = {};
  const clusters = (d && d.clusterFields) || [];
  if (d && (d.partitionType || clusters.length)) {
    if (d.partitionType) {
      const field = d.partitionField || '_PARTITIONTIME (ingestion time)';
      fact('partitioned by', `${field} · ${d.partitionType.toLowerCase()}`, 'sc-card-part');
      if (d.partitionField) keyOf[d.partitionField.toLowerCase()] = ['partition', 'sc-card-part'];
    }
    if (clusters.length) {
      fact('clustered by', clusters.join(', '), 'sc-card-clus');
      clusters.forEach((f, i) => {
        const k = f.toLowerCase();
        const tag = clusters.length > 1 ? `cluster ${i + 1}` : 'cluster';
        keyOf[k] = keyOf[k] ? [keyOf[k][0] + ' · ' + tag, keyOf[k][1]] : [tag, 'sc-card-clus'];
      });
    }
  }
  // Cut from the left when long: the file's name is the end of it.
  if (mdl && mdl.file) {
    const file = el('span', 'sc-card-layout-val sc-card-file');
    file.title = mdl.file;
    file.append(el('bdi', '', mdl.file));
    fact('file', file);
  }
  if (facts) root.append(layout);

  if (cols.length) {
    const find = el('input', 'sc-card-find');
    find.placeholder = `Filter ${cols.length} columns…`;
    find.spellcheck = false;
    find.autocomplete = 'off';
    find.autocapitalize = 'off';
    find.setAttribute('autocorrect', 'off');
    find.hidden = true;
    root.append(find);
    const table = el('div', 'sc-card-table');
    const head = el('div', 'sc-card-row sc-card-head-row');
    for (const h of ['column', 'type', 'description']) head.append(el('span', 'sc-card-colhead', h));
    table.append(head);
    // A record's fields follow it, indented, each with its type, as the
    // BigQuery console lists them; their own fields further in.
    const rows = [];
    const addRows = (fields, depth, parent) => {
      for (const f of fields) {
        const row = el('div', depth ? 'sc-card-row sc-card-sub' : 'sc-card-row');
        const colDesc = f.description || (depth ? '' : modelDoc[f.name]) || '';
        const descSpan = el('span', 'sc-card-coldesc', colDesc);
        const name = el('span', 'sc-card-colname', f.name);
        if (depth) name.style.paddingLeft = 2 * depth + 'ch';
        const type = el('span', 'sc-card-coltype', typeText(f));
        const key = depth ? null : keyOf[f.name.toLowerCase()];
        if (key) type.append(el('span', 'sc-card-tag ' + key[1], key[0]));
        row.append(name, type, descSpan);
        table.append(row);
        const r = { row, parent, name: f.name.toLowerCase(), desc: colDesc.toLowerCase() };
        rows.push(r);
        if (f.fields && f.fields.length) addRows(f.fields, depth + 1, r);
      }
    };
    addRows(cols, 0, null);
    root.append(table);
    find.addEventListener('input', () => {
      const shown = filterCardRows(rows, find.value);
      const on = new Set(shown);
      for (const r of rows) r.row.hidden = !on.has(r);
      table.append(...shown.map((r) => r.row)); // moves them into their order
    });
    find.addEventListener('keydown', (e) => e.stopPropagation()); // typing here is not the editor's
    // While the filter shows, the card keeps the size and the columns'
    // widths it had: rows going would shrink it, and a card above its line
    // would jump down to stay on it. The rows scroll within that size.
    const pin = (on) => {
      if (on) {
        const r = root.getBoundingClientRect();
        table.style.gridTemplateColumns = getComputedStyle(table).gridTemplateColumns;
        root.style.width = r.width + 'px';
        // Not height, which CodeMirror clears when a tooltip has room.
        root.style.minHeight = root.style.maxHeight = r.height + 'px';
      } else {
        table.style.gridTemplateColumns = root.style.width = root.style.minHeight = root.style.maxHeight = '';
      }
    };
    search.classList.add('sc-card-filter');
    search.addEventListener('click', () => {
      if (find.hidden) pin(true);
      else if (document.activeElement === find) root.focus(); // a keyed card keeps the keys
      find.hidden = !find.hidden;
      if (!find.hidden) find.focus();
      else { find.value = ''; find.dispatchEvent(new Event('input')); pin(false); }
    });
    // One to a line with a comma after, as they paste into a SELECT.
    copyBtn.addEventListener('click', () => {
      copy(cols.map((f) => quoteIdent(f.name)).join(',\n'), 'copied ' + cols.length + ' column names');
      flash(copyBtn, '✓\u00a0copied');
    });
  }
  return root;
}

// filterCardRows are the card's rows ({name, desc, parent}, both lower case,
// a record before its fields) that q leaves, in the order to show them.
// A row shows when it matches, or a field in it does (so the path to a
// field stays), or the record it is in does (so a record shows whole).
// Names matching come before descriptions matching, a record going by the
// best match in it, its fields staying under it; the rest is as it was.
export function filterCardRows(rows, q) {
  q = q.trim().toLowerCase();
  if (!q) return rows;
  const own = (r) => (r.name.includes(q) ? 0 : r.desc.includes(q) ? 1 : 2);
  const best = new Map(rows.map((r) => [r, own(r)]));
  const fields = new Map();
  for (const r of rows) {
    if (!fields.has(r.parent)) fields.set(r.parent, []);
    fields.get(r.parent).push(r);
  }
  for (let i = rows.length - 1; i >= 0; i--) {
    const r = rows[i];
    if (r.parent) best.set(r.parent, Math.min(best.get(r.parent), best.get(r)));
  }
  const out = [];
  const add = (parent, whole) => {
    const of = fields.get(parent) || [];
    for (const rank of whole ? [0, 1, 2] : [0, 1]) {
      for (const r of of) {
        if (best.get(r) !== rank) continue;
        out.push(r);
        add(r, whole || own(r) < 2);
      }
    }
  };
  add(null, false);
  return out;
}

// keyedCard gives the keys to a card K showed, as a language server's
// hover window has them after a second K: f filters its columns, u opens
// its table in BigQuery, q (or s) starts a Scratch query of it, y copies its name (as ⧉ name does), j/k (and the arrows, ctrl+d/ctrl+u, g/G) scroll
// it, and esc or K close it (q too when there is no query button), the keys going back to the editor. In the filter, esc or enter comes back to
// the card, the filter kept. close takes the card away.
export function keyedCard(dom, view, close) {
  dom.tabIndex = -1;
  dom.classList.add('sc-card-keyed');
  const box = dom.classList.contains('sc-card') ? dom : dom.querySelector('.sc-card') || dom;
  const back = () => { close(); view.focus(); };
  const scroll = (by) => box.scrollBy({ top: by });
  dom.addEventListener('keydown', (e) => {
    const find = e.target instanceof HTMLInputElement && e.target.classList.contains('sc-card-find') ? e.target : null;
    if (find) {
      if (e.key === 'Escape' || e.key === 'Enter') { e.preventDefault(); e.stopPropagation(); dom.focus(); }
      return; // the rest is the filter's typing
    }
    if (e.metaKey || e.altKey) return; // from the card, or a button of it a click focused
    const half = Math.max(40, box.clientHeight / 2), line = 20;
    const query = () => {
      const btn = dom.querySelector('.sc-card-query');
      if (!btn) return false;
      back();
      btn.click();
      return true;
    };
    const keys = {
      Escape: back, K: back,
      q: () => { if (!query()) back(); },
      f: () => {
        const input = dom.querySelector('.sc-card-find');
        if (!input) return;
        if (input.hidden) dom.querySelector('.sc-card-filter').click(); // shows it, the card's size kept
        input.focus();
        input.select();
      },
      u: () => { const open = dom.querySelector('.sc-card-open'); if (open) open.click(); },
      s: () => { query(); },
      y: () => { const name = dom.querySelector('.sc-card-copyname'); if (name) name.click(); },
      j: () => scroll(line), ArrowDown: () => scroll(line),
      k: () => scroll(-line), ArrowUp: () => scroll(-line),
      g: () => box.scrollTo({ top: 0 }), G: () => box.scrollTo({ top: box.scrollHeight }),
    };
    const ctrl = { d: () => scroll(half), u: () => scroll(-half) };
    const run = e.ctrlKey ? ctrl[e.key] : keys[e.key];
    if (!run) return;
    e.preventDefault();
    e.stopPropagation();
    run();
  }, true); // capturing: the filter stops its keys going further
  // Leaving it for elsewhere on the page closes it; leaving the window keeps it.
  dom.addEventListener('focusout', () => setTimeout(() => {
    if (dom.isConnected && document.hasFocus() && !dom.contains(document.activeElement)) close();
  }, 0));
  // Once the tooltip is in the page, after vim has put its cursor down.
  setTimeout(() => { if (dom.isConnected) dom.focus({ preventScroll: true }); }, 0);
  return dom;
}

// keyOnFocus lets a card the mouse showed have the keys too: a click in
// it hands it to keep, which puts it in K's place (the same DOM), keyed,
// kept until esc, K or a click elsewhere. That waits for the click to
// end, as the card moving under the mouse would lose it (⌕ filter's), and
// the focus goes back where the click put it.
export function keyOnFocus(dom, keep) {
  dom.tabIndex = -1;
  let pressed = false;
  const pin = () => {
    if (dom.classList.contains('sc-card-keyed') || !dom.isConnected || !dom.contains(document.activeElement)) return;
    const was = document.activeElement;
    keep(dom);
    // After keyedCard's own focus of the card.
    setTimeout(() => { if (was !== dom && dom.contains(was)) was.focus({ preventScroll: true }); }, 0);
  };
  dom.addEventListener('mousedown', () => {
    pressed = true;
    window.addEventListener('mouseup', () => setTimeout(() => { pressed = false; pin(); }, 0), { once: true, capture: true });
  });
  dom.addEventListener('focusin', () => { if (!pressed) pin(); });
  return dom;
}

// ---- the footer's keys for a card ----

// tips are the cards up now, for the footer to show what their keys do.
const tips = new Set();

// cardTip is dom, a card, as a tooltip whose keys the footer shows while it
// is up. A click makes the mouse's card K's, the same dom in another
// tooltip, so each is a tip of its own.
export function cardTip(dom) {
  const tip = { dom };
  dom.addEventListener('focusin', redraw); // into the filter, and out of it
  return {
    dom,
    mount() { tips.add(tip); redraw(); },
    destroy() { tips.delete(tip); redraw(); },
  };
}

// cardClosesHover closes the mouse's hover cards as a card of K's (one that
// setCard sets) comes up, so one thing never has two cards.
export const cardClosesHover = (setCard) => cm.EditorState.transactionExtender.of((tr) =>
  (tr.effects.some((e) => e.is(setCard) && e.value) ? { effects: cm.closeHoverTooltips } : null));

// unlessCarded is the hover source without what K's card (cardField's) is
// already on: the mouse resting there would bring up the same card again. It
// looks once the source has answered, as K may be pressed while it asks.
export const unlessCarded = (cardField, source) => async (view, pos, side) => {
  const tip = await source(view, pos, side);
  const card = tip && view.state.field(cardField, false);
  if (!card) return tip;
  const end = tip.end ?? tip.pos;
  return tip.pos === card.pos || (tip.pos < card.end && card.pos < end) ? null : tip;
};

// shownCard is the card up now, the one with the keys before the mouse's.
function shownCard() {
  const up = [...tips].map((t) => t.dom).filter((d) => d.isConnected);
  return up.find((d) => d.classList.contains('sc-card-keyed')) || up[up.length - 1] || null;
}

// cardHints are the footer's keys while a card is up, only those that do
// something on it (keyedCard's); null when none is, or when it is the
// mouse's and has nothing to press. The mouse's card gets the keys with a
// click, which its hints say first.
export function cardHints() {
  const dom = shownCard();
  if (!dom) return null;
  const find = dom.querySelector('.sc-card-find');
  if (find && find === document.activeElement) return [['esc/enter', 'back to the card, filter kept']];
  const query = dom.querySelector('.sc-card-query'), open = dom.querySelector('.sc-card-open');
  const acts = [];
  if (query) acts.push(['q', 'query']);
  if (find) acts.push(['f', 'filter columns']);
  if (open) acts.push(['u', open.textContent.replace(/^↗\s*/, '')]);
  if (dom.querySelector('.sc-card-copyname')) acts.push(['y', 'copy name']);
  const keyed = dom.classList.contains('sc-card-keyed');
  if (!keyed && !acts.length) return null;
  const box = dom.classList.contains('sc-card') ? dom : dom.querySelector('.sc-card') || dom;
  if (box.scrollHeight > box.clientHeight + 1) acts.push(['j/k', 'scroll']);
  return [...(keyed ? [] : [['click', 'the card, then']]), ...acts, ['esc', 'close']];
}

// pressCard presses a key of the footer's on the card, for a tap on it.
export function pressCard(key) {
  const dom = shownCard();
  if (!dom) return;
  const at = dom.contains(document.activeElement) ? document.activeElement : dom;
  at.dispatchEvent(new KeyboardEvent('keydown', { key: { esc: 'Escape', enter: 'Enter' }[key] || key, cancelable: true }));
}

// ---- column hover ----

// columnWordAt is the column name clean (blank's text) has at pos, read
// from its line only: a plain or backticked name, with the names before it
// joined by dots (an alias, a struct's columns) as qual, {from, to, name,
// qual}; null anywhere else, a function's name included.
export function columnWordAt(clean, pos) {
  const ls = clean.lastIndexOf('\n', pos - 1) + 1;
  let le = clean.indexOf('\n', pos);
  if (le < 0) le = clean.length;
  const line = clean.slice(ls, le), at = pos - ls;
  const PART = /`[^`\n]+`|[A-Za-z_][A-Za-z0-9_]*/y;
  for (const m of line.matchAll(/(?:`[^`\n]+`|[A-Za-z_][A-Za-z0-9_]*)(?:\.(?:`[^`\n]+`|[A-Za-z_][A-Za-z0-9_]*))*/g)) {
    if (m.index > at) break;
    if (at > m.index + m[0].length) continue;
    if (/[\w$@.]/.test(line[m.index - 1] || '')) return null;
    const parts = [];
    for (let i = m.index; i < m.index + m[0].length;) {
      PART.lastIndex = i;
      const p = PART.exec(line)[0];
      parts.push({ from: i, to: i + p.length, name: unquote(p) });
      i += p.length + 1;
    }
    const k = parts.findIndex((p) => at <= p.to);
    const p = parts[k];
    if (k === parts.length - 1 && /^\s*\(/.test(line.slice(p.to))) return null;
    return { from: ls + p.from, to: ls + p.to, name: p.name, qual: parts.slice(0, k).map((x) => x.name) };
  }
  return null;
}

// columnMatches are the columns qual.name names in tables ({ name,
// aliases, cols }), as { t, f, path }: qual's first name a table's name or
// alias limits them to that table, the rest walk its structs.
export function columnMatches(tables, qual, name) {
  const lo = (s) => s.toLowerCase();
  let from = tables, path = qual;
  if (qual.length) {
    const named = tables.filter((t) => lo(t.name) === lo(qual[0]) || t.aliases.some((a) => lo(a) === lo(qual[0])));
    if (named.length) { from = named; path = qual.slice(1); }
  }
  const out = [];
  for (const t of from) {
    const fields = path.length ? walk(t.cols, path) : t.cols;
    const f = fields && fields.find((x) => lo(x.name) === lo(name));
    if (f) out.push({ t, f, path });
  }
  return out;
}

// columnSummary is what a column's card says: its type and description when
// the places it comes from agree, and each place's own type or description
// only where they differ. own are the columns of the same name the file's
// own actions document ({ table, description }).
export function columnSummary(matches, own = []) {
  const from = [
    ...own.map((o) => ({ where: o.table + ' (this file)', type: '', desc: (o.description || '').trim() })),
    ...matches.map((m) => ({ where: m.t.name + (m.t.aliases.length ? ' (' + m.t.aliases.join(', ') + ')' : ''), type: typeText(m.f), desc: (m.f.description || '').trim() })),
  ];
  const types = [...new Set(from.map((x) => x.type).filter(Boolean))];
  const descs = [...new Set(from.map((x) => x.desc).filter(Boolean))];
  const byType = types.length > 1, byDesc = descs.length > 1;
  const sources = [];
  if (byType || byDesc) {
    for (const x of from) {
      const type = byType ? x.type : '', desc = byDesc ? x.desc : '';
      if (!type && !desc) continue;
      const same = sources.find((s) => s.type === type && s.desc === desc);
      if (same) { if (!same.where.includes(x.where)) same.where.push(x.where); } else sources.push({ where: [x.where], type, desc });
    }
  }
  return { type: byType ? '' : types[0] || '', desc: byDesc ? '' : descs[0] || '', sources };
}

// columnCard shows a column's type, then its description, and the tables it
// is in only where they differ on them; not its name, which is what the
// card points at.
export function columnCard(matches, own = []) {
  const s = columnSummary(matches, own);
  const root = el('div', 'sc-card sc-fn sc-col');
  if (s.type) root.append(el('div', 'sc-card-coltype', s.type));
  for (const src of s.sources) {
    const where = el('div', 'sc-col-where');
    if (src.type) where.append(el('span', 'sc-card-coltype', src.type), ' · ');
    where.append(src.where.join(', '));
    root.append(where);
    if (src.desc) root.append(el('div', 'sc-col-desc', src.desc));
  }
  if (s.desc) root.append(el('div', 'sc-col-desc', s.desc));
  if (!root.childNodes.length) root.append(el('div', 'sc-col-where', 'no type or description'));
  return root;
}

// ownColumns are the columns of own (the file's own action's documented
// columns, { table, name, description }) that word ({ name, qual }) names:
// the same name, or a struct's field written with what comes before it.
export function ownColumns(own, word) {
  const full = [...word.qual, word.name].join('.').toLowerCase();
  return (own || []).filter((o) => {
    const n = o.name.toLowerCase();
    return full === n || full.endsWith('.' + n);
  });
}

// scratchColumnAt is the column the Scratch query names at pos, from the
// tables its statement reads (the cards completion keeps), and a make for
// its card; null for anything else.
async function scratchColumnAt(state, pos) {
  const sql = docText(state.doc);
  const w = columnWordAt(blank(sql), pos);
  if (!w) return null;
  const [a, b] = statementAt(sql, pos);
  const tables = new Map();
  for (const r of parseRefs(sql).filter((x) => x.start >= a && x.start < b)) {
    const t = resolve(r);
    if (!t) continue;
    const key = (t.project + '.' + t.dataset + '.' + t.table).toLowerCase();
    const e = tables.get(key) || { name: r.parts[r.parts.length - 1], aliases: [], t };
    if (r.alias && !e.aliases.some((x) => x.toLowerCase() === r.alias.toLowerCase())) e.aliases.push(r.alias);
    tables.set(key, e);
  }
  const shown = await Promise.all([...tables.values()].map(async (e) => ({ ...e, cols: columnsOf(await tableCard(e.t)) })));
  const m = columnMatches(shown, w.qual, w.name);
  return m.length ? { from: w.from, to: w.to, make: () => columnCard(m) } : null;
}

// refAt is the table the text names at pos, with its parsed reference.
function refAt(view, pos) {
  const ref = parseRefs(docText(view.state.doc)).find((r) => pos >= r.start && pos <= r.end);
  const t = ref && resolve(ref);
  return t ? { ref, t } : null;
}

const hoverSource = async (view, pos) => {
  const hit = refAt(view, pos);
  if (!hit) {
    const fn = functionAt(view.state, pos);
    if (fn) return { pos: fn.from, end: fn.to, above: true, create: () => cardTip(pinHover(view, fn.from, fn.to, functionCard(fn.fn))) };
    const col = await scratchColumnAt(view.state, pos);
    return col ? { pos: col.from, end: col.to, above: true, create: () => cardTip(pinHover(view, col.from, col.to, col.make())) } : null;
  }
  const card = await tableCard(hit.t, true);
  if (!card) return null;
  return { pos: hit.ref.start, end: hit.ref.end, above: true, create: () => cardTip(pinHover(view, hit.ref.start, hit.ref.end, cardDOM(card))) };
};

// The card K shows, kept until the cursor moves, the text changes or esc.
const setCard = cm.StateEffect.define();
const cardField = cm.StateField.define({
  create: () => null,
  update(v, tr) {
    for (const e of tr.effects) if (e.is(setCard)) return e.value;
    return v && (tr.docChanged || tr.selection) ? null : v;
  },
  provide: (f) => cm.showTooltip.compute([f], (state) => {
    const v = state.field(f);
    return v ? { pos: v.pos, end: v.end, above: true, create: () => cardTip(v.make()) } : null;
  }),
});
const hover = cm.hoverTooltip(unlessCarded(cardField, hoverSource), { hoverTime: 350 });
const closeCard = (view) => () => { if (view.state.field(cardField, false)) view.dispatch({ effects: setCard.of(null) }); };

// pinHover is a card the mouse showed, which a click in it makes K's.
const pinHover = (view, pos, end, dom) => keyOnFocus(dom, (d) => view.dispatch({ effects: setCard.of({ pos, end, make: () => keyedCard(d, view, closeCard(view)) }) }));

// hoverAtCursor is vim's K: the card of the table, function or column the
// cursor is on, or off again when it is showing. It says whether there was one to show.
export async function hoverAtCursor(view) {
  if (view.state.field(cardField, false)) { view.dispatch({ effects: setCard.of(null) }); return true; }
  const head = view.state.selection.main.head;
  const keyed = (make) => () => keyedCard(make(), view, closeCard(view));
  const hit = refAt(view, head);
  if (!hit) {
    const fn = functionAt(view.state, head);
    if (fn) { view.dispatch({ effects: setCard.of({ pos: fn.from, end: fn.to, make: keyed(() => functionCard(fn.fn)) }) }); return true; }
    const col = await scratchColumnAt(view.state, head);
    if (!col) return false;
    view.dispatch({ effects: setCard.of({ pos: col.from, end: col.to, make: keyed(col.make) }) });
    return true;
  }
  const card = await tableCard(hit.t, true);
  if (!card) return false;
  view.dispatch({ effects: setCard.of({ pos: hit.ref.start, end: hit.ref.end, make: keyed(() => cardDOM(card)) }) });
  return true;
}

export function completionExtensions() {
  return [
    cm.autocompletion({ override: [source], activateOnTyping: true, icons: false, maxRenderedOptions: 60, selectOnOpen: true, filterStrict: true }),
    hover,
    cardField,
    cardClosesHover(setCard),
    ...functionExtensions(),
    cm.EditorView.domEventHandlers({
      keydown(e, view) {
        if (e.key === 'Escape' && view.state.field(cardField, false)) view.dispatch({ effects: setCard.of(null) });
        return false;
      },
    }),
  ];
}
