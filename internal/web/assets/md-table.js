// A Markdown file's tables (GitHub's pipe tables) as the table editor
// (md-table-widget.js, ADR 0049) sees them: where each one is in the
// file's text, its cells, and the text an edit turns it into. No DOM and
// no CodeMirror, so node runs it (jstest/md-table.test.js).
//
// An edit keeps the file's style. A table whose pipes line up stays lined
// up: it is written again whole, padded. In any other table only the rows
// an edit changed are written again, and in a row that keeps its number
// of cells only the cells that changed, so its diff stays small.

// splitRow is a table line's cells: each cell's text with the spaces
// around it trimmed, where that text is in the line (start, end) and the
// whole room between its pipes (innerStart, innerEnd); the line's pipes,
// a pipe after a backslash left out, as GitHub's tables leave it out
// whatever comes before the backslash; and whether the line starts and
// ends with a pipe. A line with no pipe is null.
export function splitRow(line) {
  const pipes = [];
  for (let i = 0; i < line.length; i++) {
    if (line[i] === '|' && line[i - 1] !== '\\') pipes.push(i);
  }
  if (!pipes.length) return null;
  const first = line.search(/\S/);
  const last = line.trimEnd().length - 1;
  const lead = pipes[0] === first;
  const trail = pipes[pipes.length - 1] === last && !(lead && pipes.length === 1);
  const inner = pipes.slice(lead ? 1 : 0, trail ? -1 : undefined);
  const edges = [lead ? pipes[0] + 1 : first, ...inner.flatMap((p) => [p, p + 1]), trail ? last : last + 1];
  const cells = [];
  for (let i = 0; i < edges.length; i += 2) {
    const a = edges[i], b = edges[i + 1];
    const raw = line.slice(a, b);
    const text = raw.trim();
    const start = text ? a + raw.search(/\S/) : a;
    cells.push({ text, start, end: start + text.length, innerStart: a, innerEnd: b });
  }
  return { cells, pipes, lead, trail };
}

const delimCell = /^:?-+:?$/;

// alignOf is a delimiter cell's alignment: left, center, right or none.
export function alignOf(marker) {
  const l = marker.startsWith(':'), r = marker.endsWith(':') && marker.length > 1;
  return l && r ? 'center' : l ? 'left' : r ? 'right' : 'none';
}

// markerOf is the delimiter cell for align, width characters wide (3 at
// least).
export function markerOf(align, width = 3) {
  const w = Math.max(3, width);
  if (align === 'left') return ':' + '-'.repeat(w - 1);
  if (align === 'right') return '-'.repeat(w - 1) + ':';
  if (align === 'center') return ':' + '-'.repeat(w - 2) + ':';
  return '-'.repeat(w);
}

const indentOf = (line) => line.length - line.trimStart().length;

// fenceOf is the fence a line opens or closes (``` or ~~~, three or more,
// indented less than four), or ''.
function fenceOf(line) {
  const m = /^ {0,3}(`{3,}|~{3,})/.exec(line);
  return m ? m[1] : '';
}

// findTables is where doc's tables are: a header row, a delimiter row
// with as many cells, and the rows below them up to the first line with no
// pipe. Tables in a fenced code block or indented as code are left out.
// doc is CodeMirror's Text, or anything with its lines and line(n).
// Each table is {from, to, fromLine, toLine, lines}: from the start of its
// first line to the end of its last, and its lines' text.
export function findTables(doc) {
  const out = [];
  let fence = '';
  for (let n = 1; n <= doc.lines; n++) {
    const text = doc.line(n).text;
    const lead = text.trimStart()[0];
    if (lead === '`' || lead === '~') {
      const f = fenceOf(text);
      // A backtick fence's info string has no backtick: ```a``` is code
      // in a line, not a fence.
      if (f && !fence && !(f[0] === '`' && text.slice(text.indexOf(f) + f.length).includes('`'))) { fence = f; continue; }
      if (f && f[0] === fence[0] && f.length >= fence.length && !text.trim().slice(f.length).trim()) { fence = ''; continue; }
    }
    if (fence || n === doc.lines || !text.includes('|') || indentOf(text) > 3) continue;
    const delim = doc.line(n + 1).text;
    if (!delim.includes('-') || indentOf(delim) > 3) continue;
    const head = splitRow(text), d = splitRow(delim);
    if (!head || !d || d.cells.length !== head.cells.length || !d.cells.every((c) => delimCell.test(c.text))) continue;
    let end = n + 1;
    while (end < doc.lines) {
      const next = doc.line(end + 1).text;
      if (!next.trim() || !splitRow(next) || fenceOf(next)) break;
      end++;
    }
    const lines = [];
    for (let i = n; i <= end; i++) lines.push(doc.line(i).text);
    out.push({ from: doc.line(n).from, to: doc.line(end).to, fromLine: n, toLine: end, lines });
    n = end;
  }
  return out;
}

// unescape is a cell's text as the editor shows it: \| a plain pipe.
export const unescape = (text) => text.replace(/\\\|/g, '|');
// escape is a cell's value as the file holds it: a pipe written \|, and a
// space after a backslash at its end, which would escape the pipe after
// it.
export const escape = (value) => value.replace(/\|/g, '\\|') + (value.endsWith('\\') ? ' ' : '');

// isAligned says whether every line of a table has the same pipes, at the
// same places, with one at each end.
export function isAligned(parsed) {
  const first = parsed[0];
  return parsed.every((p) => p.lead && p.trail && p.pipes.length === first.pipes.length && p.pipes.every((x, i) => x === first.pipes[i]));
}

// parseTable is a table's lines as an editable model:
//   ncols   the header's number of cells
//   aligns  each column's alignment
//   rows    the header and then the body rows, each {cells: values, src:
//           its line's index, dirty: false}; a body row may have fewer or
//           more cells than the header
//   delim   the delimiter row, {cells: markers, src: 1, dirty: false}
// with the lines (lines, parsed) it came from, its indent, and whether
// it is lined up (aligned).
export function parseTable(lines) {
  const parsed = lines.map(splitRow);
  const head = parsed[0];
  const markers = parsed[1].cells.map((c) => c.text);
  const rows = [{ cells: head.cells.map((c) => unescape(c.text)), src: 0, dirty: false }];
  for (let i = 2; i < lines.length; i++) rows.push({ cells: parsed[i].cells.map((c) => unescape(c.text)), src: i, dirty: false });
  return {
    lines,
    parsed,
    indent: lines[0].slice(0, indentOf(lines[0])),
    ncols: head.cells.length,
    aligns: markers.map(alignOf),
    delim: { cells: markers, src: 1, dirty: false },
    rows,
    aligned: isAligned(parsed),
  };
}

// cellValue is the value of row r's column c, '' where the row is short.
export const cellValue = (m, r, c) => (m.rows[r] && m.rows[r].cells[c]) || '';

// ---- edits: each changes the model m in place ----

// setCell puts value in row r (0 the header), column c, without the
// spaces around it, which the table's text doesn't keep.
export function setCell(m, r, c, value) {
  const row = m.rows[r];
  while (row.cells.length <= c) row.cells.push('');
  row.cells[c] = value.trim();
  row.dirty = true;
}

// insertRow adds an empty body row at index at (1 is the first body
// row).
export function insertRow(m, at) {
  const r = Math.max(1, Math.min(at, m.rows.length));
  m.rows.splice(r, 0, { cells: new Array(m.ncols).fill(''), src: null, dirty: true });
  return r;
}

// deleteRow takes body row r away; the header stays. It says whether it
// did.
export function deleteRow(m, r) {
  if (r < 1 || r >= m.rows.length) return false;
  m.rows.splice(r, 1);
  return true;
}

// insertCol adds an empty column at index at.
export function insertCol(m, at) {
  const c = Math.max(0, Math.min(at, m.ncols));
  for (const row of m.rows) {
    if (row.cells.length >= c) row.cells.splice(c, 0, '');
    else while (row.cells.length <= c) row.cells.push('');
    row.dirty = true;
  }
  m.aligns.splice(c, 0, 'none');
  m.delim.cells.splice(c, 0, markerOf('none'));
  m.delim.dirty = true;
  m.ncols++;
  return c;
}

// deleteCol takes column c away, unless it is the last one. It says
// whether it did.
export function deleteCol(m, c) {
  if (m.ncols <= 1 || c < 0 || c >= m.ncols) return false;
  for (const row of m.rows) {
    if (row.cells.length > c) { row.cells.splice(c, 1); row.dirty = true; }
  }
  m.aligns.splice(c, 1);
  m.delim.cells.splice(c, 1);
  m.delim.dirty = true;
  m.ncols--;
  return true;
}

const alignOrder = ['none', 'left', 'center', 'right'];

// nextAlign is the alignment after a in the order none, left, center,
// right.
export const nextAlign = (a) => alignOrder[(alignOrder.indexOf(a) + 1) % alignOrder.length];

// setAlign aligns column c; its delimiter cell keeps its width.
export function setAlign(m, c, align) {
  if (m.aligns[c] === align) return;
  m.aligns[c] = align;
  m.delim.cells[c] = markerOf(align, m.delim.cells[c].length);
  m.delim.dirty = true;
}

// ---- writing ----

const pad = (s, w, align) => {
  const room = w - s.length;
  if (room <= 0) return s;
  if (align === 'right') return ' '.repeat(room) + s;
  if (align === 'center') return ' '.repeat(room >> 1) + s + ' '.repeat(room - (room >> 1));
  return s + ' '.repeat(room);
};

// formatTable is the model as lined-up lines, as prettier writes a table:
// a space each side of every cell, each column as wide as its widest cell.
export function formatTable(m) {
  const rows = m.rows.map((row) => row.cells.map(escape));
  const width = [];
  const n = Math.max(m.ncols, ...rows.map((r) => r.length));
  for (let c = 0; c < n; c++) width[c] = Math.max(3, ...rows.map((r) => (r[c] || '').length));
  const line = (cells) => m.indent + '| ' + cells.join(' | ') + ' |';
  const row = (cells) => line(Array.from({ length: Math.max(m.ncols, cells.length) }, (_, c) => pad(cells[c] || '', width[c], m.aligns[c])));
  return [row(rows[0]), line(m.aligns.map((a, c) => markerOf(a, width[c]))), ...rows.slice(1).map(row)];
}

// compactRow is a row written afresh: | a | b |.
const compactRow = (m, cells) => m.indent + '| ' + cells.join(' | ') + ' |';

// spliceRow is line with only the cells whose text changed written again,
// cells being the row's new texts, as many as the line has.
function spliceRow(line, parsed, cells) {
  let out = line;
  for (let c = parsed.cells.length - 1; c >= 0; c--) {
    const old = parsed.cells[c], text = cells[c];
    if (text === old.text) continue;
    if (old.text) out = out.slice(0, old.start) + text + out.slice(old.end);
    else out = out.slice(0, old.innerStart) + (old.innerEnd > old.innerStart && text ? ' ' + text + ' ' : text || out.slice(old.innerStart, old.innerEnd)) + out.slice(old.innerEnd);
  }
  return out;
}

// writeTable is the model's text: the whole table formatted when it was
// lined up, else its unchanged rows as they were.
export function writeTable(m) {
  if (m.aligned) return formatTable(m).join('\n');
  const one = (row, cells) => {
    if (row.src != null && !row.dirty) return m.lines[row.src];
    const parsed = row.src != null ? m.parsed[row.src] : null;
    // A row with no pipe at an end that comes to have an empty cell there
    // would lose that cell: | 2 reads as one cell. It is written afresh.
    const bare = parsed && ((!parsed.lead && !cells[0]) || (!parsed.trail && !cells[cells.length - 1]));
    if (parsed && !bare && parsed.cells.length === cells.length) return spliceRow(m.lines[row.src], parsed, cells);
    return compactRow(m, cells);
  };
  const body = (row) => one(row, row.cells.map(escape));
  return [body(m.rows[0]), one(m.delim, m.delim.cells), ...m.rows.slice(1).map(body)].join('\n');
}

// cellAt is the cell of the table at a place in its text: line i of its
// lines (the delimiter row counts as the header) and offset ch in that
// line. It answers {r, c, caret}, caret the place in the cell's value.
export function cellAt(m, i, ch) {
  i = Math.max(0, Math.min(i, m.lines.length - 1));
  const r = i <= 1 ? 0 : i - 1;
  const p = m.parsed[i <= 1 ? 0 : i];
  let c = p.cells.findIndex((cell) => ch <= cell.innerEnd);
  if (c < 0) c = p.cells.length - 1;
  c = Math.min(c, m.ncols - 1);
  const cell = p.cells[c];
  const caret = i === 1 ? 0 : Math.max(0, Math.min(ch - cell.start, cell.text.length));
  return { r, c, caret };
}
