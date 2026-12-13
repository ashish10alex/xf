// Completion of xf's config files as JSON text: their keys, and the values
// of a key that takes a fixed set or has a default. The settings page's JSON
// view uses it, and the source pane in .xf/config.json; both load it the
// first time it is asked for.
//
// What the keys are comes with /api/settings (cmd/xf/websettings.go), the
// rows of the page's UI view. Where the cursor is comes from a scan of the
// text's tokens, as a file being typed is rarely whole JSON.

import * as cm from './vendor/codemirror.mjs';

// TOKEN is a string (one not closed ends with its line), a mark, or a bare
// word: a number, true, or a key typed without its quote.
const TOKEN = /"(?:[^"\\\n]|\\.)*"?|[{}[\],:]|[^\s{}[\],:"]+/g;

const isWord = (t) => !/^[{}[\],:]$/.test(t.text);
const closed = (t) => /^"(?:[^"\\\n]|\\.)*"$/.test(t.text);
const bare = (t) => t.text.replace(/^"/, '').replace(/"$/, '');

// placeAt is what pos of a config file's text is: null where nothing is
// completed, else
//   role    'key' or 'value'
//   key     the key the value is of
//   from    where the word being typed starts (its quote included), to where
//           what a completion replaces ends
//   typed   the word up to pos, without its quote
//   whole   whether the word is finished: a closed string, or a bare word
//   inWord  whether there is a word, rather than a space where one can go
//   used    the keys the file has, but for the one being typed
//   comma   where a comma is missing before a key, or -1
//   colon   whether a key has its colon already
//   more    whether another key follows with no comma before it
export function placeAt(text, pos) {
  const tokens = [...text.matchAll(TOKEN)].map((m) => ({ text: m[0], from: m.index, to: m.index + m[0].length }));
  const used = new Set();
  let place = null;
  let depth = 0;
  let want = 'key'; // what comes next in the object: key, colon, value or comma
  let key = '';
  let last = null;  // the token before
  // at is the place of the word t, or of the gap at pos (t null) before
  // tokens[next].
  const at = (t, next) => {
    if (depth !== 1 || want === 'colon') return null;
    const role = want === 'value' ? 'value' : 'key';
    const n = tokens[next];
    return {
      role, key: role === 'value' ? key : '',
      from: t ? t.from : pos, to: t && (closed(t) || t.text[0] !== '"') ? t.to : pos,
      typed: t ? text.slice(t.from, pos).replace(/^"/, '') : '',
      whole: !!t && (closed(t) || t.text[0] !== '"'), inWord: !!t, used,
      comma: want === 'comma' ? last.to : -1,
      colon: !!n && n.text === ':',
      more: !!n && isWord(n),
    };
  };
  for (let i = 0; i < tokens.length; i++) {
    const t = tokens[i];
    if (!place && pos <= t.from && last && last.to <= pos) {
      // Touching the word before or after the gap isn't a place for another.
      if (pos < t.from || !isWord(t)) place = at(null, i) || { role: '' };
    }
    let mine = false;
    if (!place && isWord(t) && pos > t.from && (pos < t.to || (pos === t.to && !closed(t)))) {
      place = at(t, i + 1) || { role: '' };
      mine = true;
    }
    if (t.text === '{' || t.text === '[') depth++;
    else if (t.text === '}' || t.text === ']') { depth--; if (depth === 1) want = 'comma'; }
    else if (depth === 1) {
      if (t.text === ',') want = 'key';
      else if (t.text === ':') want = 'value';
      else if (want === 'value') want = 'comma';
      else { key = bare(t); if (!mine) used.add(key); want = 'colon'; }
    }
    last = t;
  }
  if (!place && last && pos >= last.to) place = at(null, tokens.length);
  return place && place.role ? place : null;
}

// exactDefault is the default a key's "(…)" aside is cut from, "" when the
// default is worked out ("dataform on PATH") or there is none.
export function exactDefault(k) {
  const d = (k.default || '').replace(/\s+\(.*\)$/, '');
  return d === 'none' || /\s/.test(d) ? '' : d;
}

// valuesOf are the values offered for a key, as a person reads them.
export function valuesOf(k) {
  const fixed = k.kind === 'bool' ? ['true', 'false'] : k.choices || [];
  const d = exactDefault(k);
  return fixed.length || !d ? fixed : [d];
}

// jsonOf is a value as the file writes it: true and 6.25 bare, else a string.
const jsonOf = (k, v) => (k.kind === 'bool' || (k.kind === 'number' && /^\d+(\.\d+)?$/.test(v)) ? v : JSON.stringify(v));

// infoOf says what a key does, in the panel beside the list.
function infoOf(k) {
  const out = [k.doc];
  if (k.hint) out.push('value: ' + k.hint);
  if (k.default) out.push('default: ' + k.default);
  return out.filter(Boolean).join('\n\n');
}

// putKey writes the key, its colon and, for text, the quotes the cursor
// goes between, with the commas the lines around it lack; a key that has
// its colon is only renamed. Values there are to offer are offered next.
function putKey(k, p) {
  return (view) => {
    const offers = valuesOf(k).length > 0;
    let insert = JSON.stringify(k.key);
    let cursor = insert.length;
    if (!p.colon) {
      const quotes = !offers && k.kind === 'text' ? '""' : '';
      insert += ': ' + quotes;
      cursor = insert.length - (quotes ? 1 : 0);
      if (p.more) insert += ',';
    }
    const changes = [{ from: p.from, to: p.to, insert }];
    if (p.comma >= 0) changes.unshift({ from: p.comma, insert: ',' });
    view.dispatch({ changes, selection: { anchor: p.from + cursor + (p.comma >= 0 ? 1 : 0) }, userEvent: 'input.complete' });
    if (!p.colon && offers) setTimeout(() => cm.startCompletion(view), 0);
  };
}

// putValue writes a value over the one being typed, with the comma it lacks
// before another key.
function putValue(json, p) {
  return (view) => {
    view.dispatch({
      changes: { from: p.from, to: p.to, insert: json + (p.more ? ',' : '') },
      selection: { anchor: p.from + json.length }, userEvent: 'input.complete',
    });
  };
}

// startsOf is where typed begins label, or a word of it after a capital or a
// `-`, any case, or -1: bin finds dataformBin.
function startsOf(label, typed) {
  const l = label.toLowerCase(), t = typed.toLowerCase();
  for (let i = l.indexOf(t); i >= 0; i = l.indexOf(t, i + 1)) {
    if (i === 0 || /[A-Z]/.test(label[i]) || label[i - 1] === '-') return i;
    if (!t) break;
  }
  return -1;
}

// matching are the options typed finds, those it begins first.
function matching(options, typed) {
  return options.map((o) => ({ o, at: startsOf(o.label, typed) })).filter((x) => x.at >= 0)
    .sort((a, b) => (a.at > 0) - (b.at > 0))
    .map(({ o, at }) => ({ ...o, ranges: typed ? [at, at + typed.length] : [] }));
}

// optionsAt are the completions at pos of a config file's text, given the
// settings' keys and whether it is a project's file, which can't set the
// user's own; null for none. explicit is ctrl+space: typing offers them only
// in a word, or after a key's colon and a space.
export function optionsAt(text, pos, keys, project, explicit) {
  const p = placeAt(text, pos);
  if (!p) return null;
  let all;
  if (p.role === 'key') {
    if (!p.inWord && !explicit) return null;
    all = keys.filter((k) => !p.used.has(k.key) && !(project && k.userOnly))
      .map((k) => ({ label: k.key, detail: k.title, type: 'property', info: infoOf(k) || undefined, apply: putKey(k, p) }));
  } else {
    if (!p.inWord && !explicit && !/:[ \t]+$/.test(text.slice(0, pos))) return null;
    const k = keys.find((x) => x.key === p.key);
    if (!k) return null;
    const d = exactDefault(k);
    all = valuesOf(k).map((v) => ({ label: v, detail: v === d ? 'default' : '', type: 'enum', apply: putValue(jsonOf(k, v), p) }));
  }
  // A word typed whole has nothing to complete, and enter after it is a new
  // line.
  if (p.whole && all.some((o) => o.label === p.typed)) return null;
  const options = matching(all, p.typed);
  if (!options.length) return null;
  return { from: p.inWord && text[p.from] === '"' ? p.from + 1 : p.from, options, filter: false, getMatch: (o) => o.ranges };
}
