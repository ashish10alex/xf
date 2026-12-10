// The dependency graph page (ADR 0047): a project's actions and what reads
// what, as the Dataform Tools extension's dependency graph shows them. A
// view starts from the whole project, an action with what it reads and
// what reads it, an action with everything upstream or downstream of it,
// or a tag. A click selects an action and lights up its lineage; a
// double-click (or space) adds what it reads and what reads it.
// Assertions are hidden at first, a path through them drawn dashed. The
// server works out what a view shows and where (frontend.BuildDepGraph);
// this module keeps the view, the selection, pan and zoom, and the keys.
// state.js doesn't import it: M, the palette, or a workspace that kept
// the page, loads it.

import { S, get, post, redraw, hooks, say, copy, openTable, selectAction } from './state.js';

export const GR = {
  open: false,
  view: null,        // { base: { kind, root, tag }, clicked: [] }, as the server last answered it
  assertions: false, // assertions show
  back: [],          // the views before, for backspace
  g: null,           // the server's laid-out view
  loading: false,
  error: '',
  sel: '',           // the selected action's id
  pan: null,         // { x, y, k, fit, center, anchor }: fit is the view last fitted, center an action to bring into view,
                     // anchor { id, sx, sy, g } an action to keep where it was on screen once g is redrawn
  index: null,       // { tags }: for the tag picker
  find: null,        // the finder: { query, items, cursor, total, badKind, loading }
  schema: null,      // the side panel: { id, loading, fields, error }
  legend: true,      // the datasets' colours show
};

const full = () => ({ base: { kind: 'full' }, clicked: [] });
const on = (kind, root) => ({ base: { kind, root }, clicked: [] });

// ---- opening and leaving ----

// openDepGraph opens the page on the action id with what it reads and
// what reads it; with none, as it was left, else on the action selected,
// else the whole project.
export function openDepGraph(id) {
  if (!S.state || !S.state.hasGraph) { say('the project hasn\'t compiled yet'); return; }
  GR.open = true;
  S.depGraph = GR;
  S.overlay = null; // the page draws none, and one left open would take its keys
  const root = id || (!GR.view ? S.sel : '');
  if (root) setView(on('table', root), { select: root });
  else if (GR.view) load();
  else setView(full());
  if (!GR.index) readIndex();
  redraw();
}

export function closeDepGraph() {
  GR.open = false;
  GR.find = null;
  S.depGraph = null;
  redraw();
}

// openWhole opens the page on the whole project.
export function openWhole() {
  openDepGraph();
  showWhole();
}

hooks.closeDepGraph = closeDepGraph;
// Another project's view names actions this one hasn't.
hooks.depGraphReset = () => {
  Object.assign(GR, { open: false, view: null, back: [], g: null, loading: false, error: '', sel: '', pan: null, index: null, find: null, schema: null });
  seq++;
  if (S.depGraph) S.depGraph = null;
};
hooks.depGraphKey = depGraphKey;
hooks.depGraphSave = () => (GR.view ? { open: GR.open, view: GR.view, assertions: GR.assertions, sel: GR.sel, legend: GR.legend } : null);
// A compile can change every action: the page asks again, keeping its view.
hooks.depGraphCompiled = () => {
  GR.index = null;
  if (!GR.open) { GR.g = null; return; }
  readIndex();
  load(true);
};

// restoreDepGraph puts back the page a workspace kept, open if it was;
// while the project compiles it waits for its graph.
export async function restoreDepGraph(w) {
  if (!w || !w.view) return;
  GR.view = w.view;
  GR.assertions = !!w.assertions;
  GR.sel = w.sel || '';
  GR.legend = w.legend !== false;
  if (!w.open) return;
  GR.open = true;
  S.depGraph = GR;
  for (let i = 0; i < 60 && !(S.state && S.state.hasGraph); i++) await new Promise((ok) => setTimeout(ok, 1000));
  if (GR.open) { readIndex(); load(); }
}

// ---- the server's view ----

let seq = 0;
// load asks for the view; keep keeps pan and zoom (a recompile), else the
// page fits a new base, and brings the selection into view on a click.
async function load(keep) {
  const n = ++seq;
  GR.loading = true;
  GR.error = '';
  redraw();
  let g;
  try {
    g = await post('/api/graph', { ...GR.view, assertions: GR.assertions });
  } catch (e) {
    if (n !== seq) return;
    GR.loading = false; GR.error = e.message; redraw();
    return;
  }
  if (n !== seq) return;
  GR.loading = false;
  if (g.error) { GR.error = g.error; GR.g = null; redraw(); return; }
  GR.g = g;
  GR.view = g.view;
  if (!g.nodes.some((x) => x.id === GR.sel)) GR.sel = g.view.base.root && g.nodes.some((x) => x.id === g.view.base.root) ? g.view.base.root : '';
  if (!keep && GR.pan) GR.pan.fit = '';
  if (GR.schema && !g.nodes.some((x) => x.id === GR.schema.id)) GR.schema = null;
  redraw();
}

async function readIndex() {
  try { GR.index = await get('/api/graph/index'); } catch { GR.index = null; }
  redraw();
}

// fitSig names what the page fits when it changes: the base and whether
// assertions show. A click keeps the zoom and brings the action clicked
// into view, as the extension's graph does.
export const fitSig = () => (GR.view ? JSON.stringify(GR.view.base) + ':' + GR.assertions : '');

// setView shows v, keeping the view before for backspace.
// The view already shown isn't kept again: back would seem to do nothing.
function setView(v, { select = '', center = '' } = {}) {
  if (GR.view && sameView(GR.view, v) && GR.g) {
    if (select) GR.sel = select;
    if (GR.pan && (center || select)) GR.pan.center = center || select;
    redraw();
    return;
  }
  if (GR.view) GR.back.push(GR.view);
  if (GR.back.length > 50) GR.back.shift();
  GR.view = v;
  if (select) GR.sel = select;
  if (center) { GR.pan = GR.pan || { x: 0, y: 0, k: 1, fit: '' }; GR.pan.center = center; }
  load(!!center);
}

export const nodeOf = (id) => (GR.g ? GR.g.nodes.find((n) => n.id === id) : null);
export const selected = () => nodeOf(GR.sel);
export const rootID = () => (GR.view ? GR.view.base.root || '' : '');

// ---- views ----

// expand adds what id reads and what reads it, as a click in the
// extension's graph does. The action stays where it is on screen, so the
// graph grows around it instead of jumping. In the whole project, where
// nothing is left out, it focuses on the action instead.
export function expand(id) {
  if (!GR.view || !id) return;
  GR.sel = id;
  if (GR.view.base.kind === 'full') { focusOn(id); return; }
  const n = nodeOf(id);
  if (GR.view.clicked.includes(id) || (n && !n.moreUp && !n.moreDown)) {
    say('everything ' + (n ? n.name : id) + ' reads and that reads it is shown');
    redraw();
    return;
  }
  const at = zoomActions.screenOf && zoomActions.screenOf(id);
  if (at && GR.pan) GR.pan.anchor = { id, ...at, g: GR.g };
  setView({ base: GR.view.base, clicked: [...GR.view.clicked, id] }, { center: id });
}

// lineage is everything id reads (up) and everything that reads it
// (down), directly or not, among g's edges.
export function lineage(g, id) {
  const up = new Set(), down = new Set();
  if (!g || !id) return { up, down };
  const ups = new Map(), downs = new Map();
  const add = (m, k, v) => { const l = m.get(k); if (l) l.push(v); else m.set(k, [v]); };
  for (const e of g.edges) { add(ups, e.down, e.up); add(downs, e.up, e.down); }
  const walk = (m, set) => {
    const stack = [id];
    while (stack.length) {
      for (const next of m.get(stack.pop()) || []) {
        if (next !== id && !set.has(next)) { set.add(next); stack.push(next); }
      }
    }
  };
  walk(ups, up);
  walk(downs, down);
  return { up, down };
}

// focusOn shows id with what it reads and what reads it.
export function focusOn(id) { if (id) setView(on('table', id), { select: id }); }

// upstream and downstream show everything one side of id: the selected
// action, else the view's root.
export function upstream(id = GR.sel || rootID()) { if (id) setView(on('up', id), { select: id }); else say('select an action first'); }
export function downstream(id = GR.sel || rootID()) { if (id) setView(on('down', id), { select: id }); else say('select an action first'); }

export function showWhole() { if (GR.view && GR.view.base.kind !== 'full') setView(full()); }

export function showTag(tag) {
  if (!tag) { if (GR.view && GR.view.base.kind === 'tag') setView(full()); return; }
  setView({ base: { kind: 'tag', tag }, clicked: [] });
}

export function toggleAssertions() {
  GR.assertions = !GR.assertions;
  if (GR.pan) GR.pan.fit = '';
  load();
}

// goBack shows the view before.
export function goBack() {
  if (!GR.back.length) { say('no view before this one'); return; }
  backTo(GR.back.length - 1);
}

// backTo shows the view i of the trail (GR.back), forgetting those after.
export function backTo(i) {
  const v = GR.back[i];
  if (!v) return;
  GR.back = GR.back.slice(0, i);
  GR.view = v;
  if (GR.pan) GR.pan.fit = '';
  load();
}

// sameView is whether a and b show the same: their base and clicks.
export const sameView = (a, b) => !!a && !!b && JSON.stringify(a.base) === JSON.stringify(b.base)
  && JSON.stringify(a.clicked || []) === JSON.stringify(b.clicked || []);

// ---- the selection ----

export function select(id) {
  GR.sel = id;
  if (GR.schema && GR.schema.id !== id) openSchema(id);
  redraw();
}

// move goes up or down the column (dy), or to the next column (dx): to
// the action there joined to the selected one nearest its row, else the
// nearest.
export function move(dx, dy) {
  const g = GR.g;
  if (!g || !g.nodes.length) return;
  const cur = selected();
  if (!cur) { GR.sel = (nodeOf(rootID()) || g.nodes[0]).id; ensureShown(); return; }
  let pick = null;
  if (dy) {
    const col = g.nodes.filter((n) => n.col === cur.col).sort((a, b) => a.row - b.row);
    const i = col.indexOf(cur);
    pick = col[Math.min(Math.max(i + dy, 0), col.length - 1)];
  } else {
    const joined = new Set(g.edges.filter((e) => e.up === cur.id || e.down === cur.id).map((e) => (e.up === cur.id ? e.down : e.up)));
    const near = (ns) => ns.reduce((best, n) => (!best || Math.abs(n.row - cur.row) < Math.abs(best.row - cur.row) ? n : best), null);
    // The nearest column that side with an action, joined ones first.
    for (let c = cur.col + dx; c >= 0 && c < g.cols && !pick; c += dx) {
      const col = g.nodes.filter((n) => n.col === c);
      pick = near(col.filter((n) => joined.has(n.id))) || near(col);
    }
  }
  if (pick) { select(pick.id); ensureShown(); }
}

function ensureShown() {
  if (GR.pan) GR.pan.center = GR.sel;
  redraw();
}

// ---- the selected action ----

export function openFile(id = GR.sel) {
  const n = nodeOf(id);
  if (!n) return;
  if (!n.file) { say(n.id + ' is not defined in a file of this project'); return; }
  closeDepGraph();
  selectAction(n.id);
}

export function copyName(id = GR.sel) {
  const n = nodeOf(id);
  if (n) copy('`' + n.id + '`', 'copied `' + n.id + '`');
}

export function openInWarehouse(id = GR.sel) { openTable(nodeOf(id)); }

// openSchema shows the action's columns at the side, as pane 2's columns
// tab shows them: from its dry run, with its config's descriptions, so an
// action not built yet has them too. Its two boxes filter them as that
// tab's do, and are kept from one action to the next.
export async function openSchema(id = GR.sel) {
  const n = nodeOf(id);
  if (!n) return;
  if (n.unknown) { say(n.id + ' is not defined in this project'); return; }
  const was = GR.schema;
  const s = GR.schema = { id, cols: null, name: was ? was.name : '', type: was ? was.type : '' };
  // The panel narrows the graph: the action stays in view.
  if (!was && GR.pan) GR.pan.center = id;
  redraw();
  await readColumns(s);
}

async function readColumns(s) {
  try {
    const cols = await get('/api/graph/columns?id=' + encodeURIComponent(s.id));
    if (GR.schema !== s) return;
    s.cols = cols;
  } catch (e) {
    if (GR.schema !== s) return;
    s.cols = { fields: [], reason: e.message, failed: true };
  }
  redraw();
}

// A dry run done may be the one the columns wait for.
hooks.depGraphDetail = () => {
  const s = GR.schema;
  if (GR.open && s && (!s.cols || s.cols.pending)) readColumns(s);
};

export function setColumnFilter(which, text) {
  if (!GR.schema) return;
  GR.schema[which] = text;
  redraw();
}

export function closeSchema() { GR.schema = null; redraw(); }

// ---- the search ----

// openFind lists the project's actions as the palette's find action does
// (POST /api/find: its words, $kind, the same order), the selected action
// first.
export function openFind() {
  GR.find = { query: '', items: [], cursor: 0, total: 0, badKind: '', loading: true };
  findActions('');
}

let findSeq = 0;
export async function findActions(query) {
  const f = GR.find;
  if (!f) return;
  f.query = query;
  const n = ++findSeq;
  redraw();
  const first = GR.sel || rootID();
  try {
    const r = await post('/api/find', { query, first: first ? [first] : [], limit: 500 });
    if (GR.find !== f || n !== findSeq) return;
    // A target no action defines has nothing around it to draw.
    f.items = (r.items || []).filter((a) => !a.unknown);
    f.total = r.total || 0;
    f.badKind = r.badKind || '';
    f.cursor = 0;
  } catch { /* keep the last */ }
  f.loading = false;
  redraw();
}

export function closeFind() { GR.find = null; redraw(); }

// pickFound shows the action picked with what it reads and what reads
// it; an assertion picked while they are hidden shows them.
export function pickFound(it) {
  GR.find = null;
  if (!it) { redraw(); return; }
  if (!GR.assertions && /assertion|test/i.test(it.kind)) GR.assertions = true;
  focusOn(it.id);
}

// findKey takes the finder's keys: the arrows and page keys move in its
// list, enter picks, esc closes it; typing is its box's.
export function findKey(k) {
  const f = GR.find;
  if (!f) return false;
  const move = (d) => { f.cursor = Math.min(Math.max(f.cursor + d, 0), Math.max(f.items.length - 1, 0)); };
  switch (k) {
    case 'down': case 'ctrl+n': move(1); break;
    case 'up': case 'ctrl+p': move(-1); break;
    case 'pgdown': move(15); break;
    case 'pgup': move(-15); break;
    case 'enter': pickFound(f.items[f.cursor]); return true;
    case 'esc': case 'ctrl+c': closeFind(); return true;
    default: return false;
  }
  redraw();
  return true;
}

// ---- pan and zoom ----

// zoomBy zooms about the middle of the graph's box; fit fits the graph;
// screenOf is where an action's box is on screen, { sx, sy }.
export const zoomActions = { zoomBy: null, screenOf: null, fit: () => { if (GR.pan) GR.pan.fit = ''; redraw(); } };

// ---- keys ----

// depGraphKey takes the page's keys; ctrl+q, which leaves, is exit.js's.
export function depGraphKey(k) {
  if (GR.find) return findKey(k) || true;
  switch (k) {
    case 'palette': openFind(); return true;
    case 'commands': return true;
    case 'esc':
      if (GR.schema) GR.schema = null;
      else GR.sel = '';
      break;
    case 'j': case 'down': move(0, 1); return true;
    case 'k': case 'up': move(0, -1); return true;
    case 'h': case 'left': move(-1, 0); return true;
    case 'l': case 'right': move(1, 0); return true;
    case 'space': expand(GR.sel); return true;
    case 'enter': openFile(); return true;
    case '.': focusOn(GR.sel || rootID()); return true;
    case 'H': upstream(); return true;
    case 'L': downstream(); return true;
    case 'W': showWhole(); return true;
    case 'a': toggleAssertions(); return true;
    case 'backspace': goBack(); return true;
    case 'f': zoomActions.fit(); return true;
    case '+': case '=': if (zoomActions.zoomBy) zoomActions.zoomBy(1.25); return true;
    case '-': if (zoomActions.zoomBy) zoomActions.zoomBy(0.8); return true;
    case '/': openFind(); return true;
    case 'u': openInWarehouse(); return true;
    case 'y': copyName(); return true;
    case 'c': if (GR.schema) closeSchema(); else openSchema(); return true;
    default: return true;
  }
  redraw();
  return true;
}
