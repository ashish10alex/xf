// What a CTE's alias names in the source editor: the columns the CTE (or a
// subquery in FROM) selects, read from the file's own SQL, so `W.` lists
// them with nothing asked of the server or the warehouse.
//
// cteColumns reads the text once for each version of it, in one pass, and
// only when a name is typed after `alias.`. It takes SQL being written: a
// clause it can't follow makes the columns unknown, never wrong.

import { onSf } from './scratch.js';
import { NOT_ALIAS } from './scratch-complete.js';

const WORD = 1, QUOTED = 2, NUMBER = 3, PUNCT = 4;
const OPEN = { '(': ')', '[': ']', '{': '}' };
const TOKEN = /([A-Za-z_]\w*)|(`[^`\n]*`?)|(\d[\w.]*)|[^\s\w]/g;

// tokenize splits blanked SQL into parallel arrays; match[i] is the token
// that closes the bracket at i, or the token count while it is open.
function tokenize(sql) {
  const kind = [], low = [], start = [], end = [], match = [], open = [];
  TOKEN.lastIndex = 0;
  for (let m; (m = TOKEN.exec(sql));) {
    const t = m[0], i = kind.length;
    kind.push(m[1] ? WORD : m[2] ? QUOTED : m[3] ? NUMBER : PUNCT);
    low.push(m[1] ? t.toLowerCase() : t);
    start.push(m.index);
    end.push(m.index + t.length);
    match.push(-1);
    if (m[1] || m[2] || m[3]) continue;
    if (OPEN[t]) open.push(i);
    else if (t === ')' || t === ']' || t === '}') {
      // A bracket left open inside this one ends with it.
      let k = open.length - 1;
      while (k >= 0 && OPEN[low[open[k]]] !== t) k--;
      if (k >= 0) {
        for (let j = k; j < open.length; j++) match[open[j]] = i;
        open.length = k;
      }
    }
  }
  for (const i of open) match[i] = kind.length;
  return { sql, n: kind.length, kind, low, start, end, match };
}

// CLAUSE are the words that end a SELECT's list or its FROM.
const CLAUSE = new Set('where group having qualify window order limit union intersect select with'.split(' '));
const SET_OP = new Set(['union', 'intersect', 'except']);
// Words that end an expression, or come before its last word, so that word
// is no column's name.
const NOT_NAME = new Set('end null true false and or not is in like between case when then else distinct all from'.split(' '));
const BEFORE_NAME = new Set('and or not is in like between when then else case over distinct interval from'.split(' '));
const UNKNOWN = { unknown: true };

// parse reads the SQL's queries. Each SELECT is { from, to, parent, sources,
// items }, where it is in the text and what its FROM reads; scopes lists
// them all. A source is { alias, name, cte, query, table: [from, to],
// unnest, unknown }, one of them saying what it is.
function parse(sql, raw) {
  const T = tokenize(sql);
  const { n, kind, low, start, end, match } = T;
  const scopes = [];
  const textOf = (i) => sql.slice(start[i], end[i]).replace(/`/g, '');
  const isName = (i) => kind[i] === WORD || kind[i] === QUOTED;
  // A word right after a dot is part of a name, as in t.order; in `W.` and a
  // FROM on the next line, half typed, it is the keyword.
  const keyword = (i) => kind[i] === WORD && !(i > 0 && low[i - 1] === '.' && end[i - 1] === start[i]);
  const isClause = (i) => keyword(i) && (CLAUSE.has(low[i]) || (low[i] === 'except' && low[i - 1] !== '*' && low[i + 1] !== '('));
  const skip = (i) => (match[i] > 0 ? match[i] + 1 : i + 1);
  const startsQuery = (i, to) => {
    while (i < to && low[i] === '(') i++;
    return i < to && (low[i] === 'select' || low[i] === 'with');
  };

  // walk reads the queries in the brackets of tokens [a, b), and group those
  // in the bracket at i.
  function walk(a, b, env, parent) {
    for (let i = a; i < b; i++) if (match[i] > 0) { group(i, env, parent); i = match[i]; }
  }
  function group(i, env, parent) {
    const to = Math.min(match[i], n);
    if (low[i] === '{') statements(i + 1, to);
    else if (startsQuery(i + 1, to)) query(i + 1, to, env, parent);
    else walk(i + 1, to, env, parent);
  }

  // query reads the query at a, up to b, and returns { select, next }: its
  // first SELECT, which names its columns.
  function query(a, b, env, parent) {
    const q = { select: null, next: b };
    let i = a;
    if (low[i] === 'with') {
      i++;
      const recursive = low[i] === 'recursive' && low[i + 1] !== 'as';
      if (recursive) i++;
      while (i < b && !(low[i] === 'select' && keyword(i)) && low[i] !== '(') {
        // name [(columns)] AS [[NOT] MATERIALIZED] (
        let k = i + 1, cols = null;
        if (isName(i) && low[k] === '(' && low[match[k] + 1] === 'as') {
          cols = [];
          for (let c = k + 1; c < match[k]; c++) if (isName(c)) cols.push(textOf(c));
          k = match[k] + 1;
        }
        if (isName(i) && low[k] === 'as') {
          k++;
          if (low[k] === 'not') k++;
          if (low[k] === 'materialized') k++;
          if (low[k] === '(' && k < b) {
            const cte = { name: textOf(i), cols, query: null };
            const inner = { cte, next: env };
            cte.query = query(k + 1, Math.min(match[k], b), recursive ? inner : env, null);
            env = inner;
            i = skip(k);
            continue;
          }
        }
        i = skip(i);
      }
    }
    for (;;) {
      if (i >= b) break;
      if (low[i] === '(') {
        const inner = query(i + 1, Math.min(match[i], b), env, parent);
        if (!q.select) q.select = inner.select;
        i = skip(i);
      } else if (low[i] === 'select') {
        const s = select(i, b, env, parent);
        if (!q.select) q.select = s;
        i = s.next;
      } else break;
      // ORDER BY and LIMIT after a bracketed query.
      while (i < b && !isClauseOf(i, SET_OP) && low[i] !== ';' && !(keyword(i) && (low[i] === 'select' || low[i] === 'with'))) {
        if (match[i] > 0) group(i, env, parent);
        i = skip(i);
      }
      if (i >= b || !SET_OP.has(low[i])) break;
      i++;
      while (i < b && low[i] !== 'select' && low[i] !== '(' && low[i] !== ';') i++;
    }
    q.next = Math.max(i, a + 1);
    return q;
  }
  const isClauseOf = (i, set) => keyword(i) && set.has(low[i]);

  function select(at, b, env, parent) {
    const s = { from: start[at], to: 0, parent, sources: [], items: [], pipe: false, next: b, columns: null, busy: false };
    scopes.push(s);
    let i = at + 1;
    if (low[i] === 'distinct' || low[i] === 'all') i++;
    if (low[i] === 'as' && (low[i + 1] === 'struct' || low[i + 1] === 'value')) {
      s.pipe = low[i + 1] === 'value'; // a value's columns are its type's
      i += 2;
    }
    const ends = (k) => low[k] === ';' || (low[k] === '|' && low[k + 1] === '>') || isClause(k);
    // The list.
    let item = i;
    for (; i < b && !ends(i); i = skip(i)) {
      if (low[i] === ',') { s.items.push([item, i]); item = i + 1; }
      else if (low[i] === 'from' && keyword(i) && !(low[i - 1] === 'distinct' && (low[i - 2] === 'is' || low[i - 2] === 'not'))) break;
      else if (match[i] > 0) group(i, env, s);
      else if (low[i] === '<' && (low[i - 1] === 'struct' || low[i - 1] === 'array')) i = closeAngle(i, b);
    }
    s.items.push([item, i]);
    if (i < b && low[i] === 'from') i = from(i + 1, b, env, s, ends);
    // The rest, to a set operation, the next statement or the end.
    while (i < b && low[i] !== ';' && !isClauseOf(i, SET_OP) && !(keyword(i) && (low[i] === 'select' || low[i] === 'with'))) {
      if (low[i] === '|' && low[i + 1] === '>') s.pipe = true;
      if (match[i] > 0) group(i, env, s);
      i = skip(i);
    }
    s.next = i;
    s.to = i < n ? start[i] : sql.length;
    return s;
  }

  // closeAngle is the > that closes a STRUCT<…>'s <, or the < itself.
  function closeAngle(i, b) {
    for (let k = i, depth = 0; k < b; k++) {
      if (low[k] === '<') depth++;
      else if (low[k] === '>' && --depth === 0) return k;
      else if (low[k] === '(') break;
    }
    return i;
  }

  // from reads a FROM's tables and joins, from token i, into s.sources.
  function from(i, b, env, s, ends) {
    let want = true; // a table goes here
    while (i < b && !ends(i)) {
      if (want) {
        if (low[i] === 'lateral' && low[i + 1] === '(') i++;
        want = false;
        i = source(i, b, env, s, ends);
        continue;
      }
      if (low[i] === ',' || (low[i] === 'join' && keyword(i))) want = true;
      else if (match[i] > 0) group(i, env, s);
      i = skip(i);
    }
    // FROM or JOIN at the end, its table blank: a ${ref(…)} there.
    if (want) s.sources.push({ alias: '', name: '', table: [i > 0 ? end[i - 1] : 0, i < n ? start[i] : sql.length] });
    return i;
  }

  function source(i, b, env, s, ends) {
    const src = { alias: '', name: '' };
    const before = end[i - 1];
    if (low[i] === '(') {
      const to = Math.min(match[i], b);
      if (startsQuery(i + 1, to)) src.query = query(i + 1, to, env, s);
      else { from(i + 1, to, env, s, () => false); src.join = true; }
      i = skip(i);
    } else if (low[i] === 'unnest' && low[i + 1] === '(') {
      src.unnest = true;
      src.scalar = /^generate_/.test(low[i + 2] || '');
      group(i + 1, env, s);
      i = skip(i + 1);
    } else if (isName(i) && !(kind[i] === WORD && NOT_ALIAS.has(low[i])) && !hasTemplate(raw.slice(before, start[i]))) {
      // A name, its parts touching: a, `p.d.t`, my-project.d.t.
      let k = i;
      while (k + 1 < b && start[k + 1] === end[k] && (kind[k + 1] !== PUNCT || low[k + 1] === '.' || low[k + 1] === '-')) k++;
      const name = sql.slice(start[i], end[k]).replace(/`/g, '').trim();
      if (low[k + 1] === '(') { src.unknown = true; group(k + 1, env, s); k = skip(k + 1) - 1; }
      else {
        let e = /^\w+$/.test(name) ? env : null;
        while (e && e.cte.name.toLowerCase() !== name.toLowerCase()) e = e.next;
        if (e) src.cte = e.cte;
        else src.table = [start[i], end[k]];
        src.name = name.slice(name.lastIndexOf('.') + 1);
      }
      i = k + 1;
    } else {
      // A template, blanked, such as ${ref("orders")}, and maybe its alias.
      src.table = [before, i < n ? start[i] : sql.length];
    }
    i = alias(i, b, src);
    if (low[i] === 'with' && low[i + 1] === 'offset') {
      i += 2;
      const off = { alias: '' };
      i = alias(i, b, off);
      src.offset = off.alias || 'offset';
    }
    for (; i < b && !ends(i) && low[i] !== ',' && low[i] !== 'join'; i = skip(i)) {
      if ((low[i] === 'pivot' || low[i] === 'unpivot') && keyword(i)) {
        // Its columns are others than the table's.
        while (i < b && low[i] !== '(') i++;
        if (i < b) group(i, env, s);
        src.unknown = true;
        i = alias(skip(i), b, src) - 1;
      } else if (match[i] > 0) group(i, env, s);
    }
    if (!src.join) s.sources.push(src);
    return i;
  }

  function alias(i, b, src) {
    const k = low[i] === 'as' ? i + 1 : i;
    if (k >= b || !isName(k) || (kind[k] === WORD && NOT_ALIAS.has(low[k]))) return k;
    src.alias = textOf(k);
    return k + 1;
  }

  // statements reads tokens [a, b), outside any query: a file's, or a
  // pre_operations { } block's.
  function statements(a, b) {
    for (let i = a; i < b;) {
      if (keyword(i) && (low[i] === 'select' || (low[i] === 'with' && low[i + 1] !== 'offset'))) i = query(i, b, null, null).next;
      else { if (match[i] > 0) group(i, null, null); i = skip(i); }
    }
  }
  statements(0, n);
  return { T, scopes, raw };
}

// The columns of a query are entries { name }, { table, except }, all of a
// table's but some, or UNKNOWN, ones the SQL here doesn't tell.

function selectColumns(doc, s) {
  if (!s || s.busy || s.pipe) return [UNKNOWN];
  if (s.columns) return s.columns;
  s.busy = true;
  const out = [];
  for (const [a, b] of s.items) itemColumns(doc, s, a, b, out);
  s.busy = false;
  return (s.columns = distinct(out));
}

// distinct is entries with each name, table and UNKNOWN once, so CTEs that
// join the one before to itself don't double them each time. A table taken
// twice leaves out only what both leave out.
function distinct(entries) {
  const by = new Map();
  for (const c of entries) {
    const key = c.unknown ? '?' : c.table ? c.table[0] : c.name.toLowerCase();
    const had = by.get(key);
    if (!had) by.set(key, c);
    else if (c.table && had.except) by.set(key, { table: c.table, except: c.except && new Set([...c.except].filter((n) => had.except.has(n))) });
  }
  return [...by.values()];
}

function sourceColumns(doc, src) {
  if (src.unknown) return [UNKNOWN];
  if (src.cte) return src.cte.cols ? src.cte.cols.map((name) => ({ name })) : selectColumns(doc, src.cte.query.select);
  if (src.query) return selectColumns(doc, src.query.select);
  if (src.unnest) {
    const out = src.scalar && src.alias ? [{ name: src.alias }] : [UNKNOWN];
    return src.offset ? [...out, { name: src.offset }] : out;
  }
  return [{ table: src.table, except: null }];
}

const named = (src, name) => (src.alias || src.name || '').toLowerCase() === name;

// sourceOf is the source name calls in s, or in a query around it.
function sourceOf(s, name) {
  for (; s; s = s.parent) {
    const src = s.sources.find((x) => named(x, name));
    if (src) return src;
  }
  return null;
}

// hasTemplate is whether text has a ${ }, {{ }} or {% %}, whose SQL isn't
// in the file.
const hasTemplate = (text) => /\$\{|\{\{|\{%/.test(text);

function itemColumns(doc, s, a, b, out) {
  const { T, raw } = doc;
  const { kind, low, start, end, sql } = T;
  const from = a > 0 ? end[a - 1] : 0, to = b < T.n ? start[b] : sql.length;
  if (a >= b) { // a trailing comma, a string, or a template's columns
    if (hasTemplate(raw.slice(from, to))) out.push(UNKNOWN);
    else snowflakeName(raw.slice(from, to), out);
    return;
  }
  const last = b - 1;
  // * and t.*, with what follows them.
  let star = -1;
  if (low[a] === '*') star = a;
  else if (kind[a] !== PUNCT && kind[a] !== NUMBER && low[a + 1] === '.' && low[a + 2] === '*') star = a + 2;
  if (star >= 0 && star < b) {
    const src = star === a ? null : sourceOf(s, low[a].replace(/`/g, '').toLowerCase());
    if (star !== a && !src) { out.push(UNKNOWN); return; }
    let except = null;
    for (let i = star + 1; i < b; i++) {
      if (low[i] === 'except' || low[i] === 'exclude') {
        except = except || new Set();
        if (low[i + 1] !== '(') { if (i + 1 < b) except.add(nameOf(T, i + 1).toLowerCase()); continue; }
        const close = Math.min(T.match[i + 1], b);
        for (i += 2; i < close; i++) if (kind[i] === WORD || kind[i] === QUOTED) except.add(nameOf(T, i).toLowerCase());
      } else if (low[i] === 'rename') { out.push(UNKNOWN); break; }
      else if (T.match[i] > 0) i = T.match[i];
    }
    for (const x of src ? [src] : s.sources) {
      for (const c of sourceColumns(doc, x)) {
        if (c.unknown || !except) out.push(c);
        else if (c.table) out.push({ table: c.table, except: c.except ? new Set([...c.except, ...except]) : except });
        else if (!except.has(c.name.toLowerCase())) out.push(c);
      }
    }
    if (!s.sources.length) out.push(UNKNOWN);
    return;
  }
  // expr AS name, expr name, a.b.name, name.
  const tail = raw.slice(end[last], to);
  if (/^\s*['"]/.test(tail)) { snowflakeName(tail, out); return; } // DATE '…'
  if (kind[last] !== WORD && kind[last] !== QUOTED) {
    if (hasTemplate(tail)) out.push(UNKNOWN);
    return; // an expression with no name
  }
  const prev = last > a ? low[last - 1] : '';
  if (prev !== 'as' && kind[last] === WORD && prev !== '.' && NOT_NAME.has(low[last])) return;
  if (last > a && prev !== 'as' && prev !== '.') {
    // expr name: what is before it ends an expression.
    const ends = kind[last - 1] === PUNCT ? prev === ')' || prev === ']' : !BEFORE_NAME.has(prev);
    if (!ends || (last - 2 >= a && low[last - 2] === 'interval')) return;
  }
  // A path, t.b or f(x).b, is named by its last part; a + t.b has no name.
  if (prev === '.') {
    let i = last;
    while (i - 2 >= a && low[i - 1] === '.') {
      i -= 2;
      while (low[i] === ')' || low[i] === ']') {
        const open = T.match.indexOf(i);
        if (open < a) return;
        i = open > a && kind[open - 1] === WORD ? open - 1 : open;
      }
    }
    if (i > a) return;
  }
  out.push({ name: nameOf(T, last) });
}

const nameOf = (T, i) => T.sql.slice(T.start[i], T.end[i]).replace(/`/g, '');

// snowflakeName adds the "Name" text ends with, which BigQuery and
// Databricks read as a string.
function snowflakeName(text, out) {
  const m = onSf() && /"([^"\n]+)"\s*$/.exec(text);
  if (m) out.push({ name: m[1] });
}

// The last text read: completion asks again for the same one.
let last = null;
export const stats = { scans: 0 };

function read(sql, raw) {
  if (!last || last.T.sql !== sql || last.raw !== raw) {
    last = parse(sql, raw);
    stats.scans++;
  }
  return last;
}

// cteColumns is what alias names at pos, when that is a CTE or a subquery:
// { owner, names, tables, unknown }, the columns the SQL names; the tables it
// takes every column of, as { at: [from, to], except }, where they are in
// the text; and whether there are others it can't tell. It is null for any
// other name. sql is raw with its comments, strings and templates blanked.
export function cteColumns(sql, raw, pos, alias) {
  const doc = read(sql, raw);
  let scope = null;
  for (const s of doc.scopes) {
    if (s.from < pos && pos <= s.to && (!scope || s.to - s.from < scope.to - scope.from)) scope = s;
  }
  const src = sourceOf(scope, alias.toLowerCase());
  if (!src || !(src.cte || src.query)) return null;
  const out = { owner: src.cte ? src.cte.name : src.alias, names: [], tables: [], unknown: false };
  for (const c of sourceColumns(doc, src)) {
    if (c.unknown) out.unknown = true;
    else if (c.table) out.tables.push({ at: c.table, except: c.except });
    else out.names.push(c.name);
  }
  return out;
}
