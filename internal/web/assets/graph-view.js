// The dependency graph page (ADR 0047): the view's actions, each in its
// column with its dataset's colour, the edges between them, the selected
// action's details and buttons below, and its columns at the side.
// view.js loads this module when the page first opens.

import { h, Component } from './vendor/preact.mjs';
import { useEffect, useRef } from './vendor/hooks.mjs';
import htm from './vendor/htm.mjs';
import { S, redraw, hooks, keyName, tablesSite, paletteKey, commandsKey, filterColumns, pageFindHasKeys } from './state.js';
import { Modal, ActionRow, Keys } from './view.js';
import { WindowsPill, startTearDrag, wasDragged } from './windows-view.js';
import * as gr from './graph.js';

const html = htm.bind(h);
const { GR } = gr;
const SPIN = ['⠋', '⠙', '⠹', '⠸', '⠼', '⠴', '⠦', '⠧', '⠇', '⠏'];
const spin = () => SPIN[Math.floor(Date.now() / 90) % SPIN.length];

export const NODE_W = 236, NODE_H = 48, COL_W = 330, ROW_H = 66;

// A view's boxes are as wide as its longest name needs, from NODE_W to
// MAX_W, all alike so the columns line up; GAP is the room for the edges
// between columns. A name longer still is cut, in full on hover.
export const MAX_W = 560, GAP = COL_W - NODE_W;
const PAD = 26, ROOT_W = 44;

// charWidths are the names' and the lines' under them, in the page's
// monospace font, measured once it has loaded (a fair guess before, or
// with no canvas).
let charW = null;
function charWidths() {
  if (charW) return charW;
  const guess = { name: 7.4, sub: 6.7 };
  try {
    const mono = getComputedStyle(document.documentElement).getPropertyValue('--mono').trim();
    const cx = document.createElement('canvas').getContext('2d');
    if (!mono || !cx) return guess;
    const m = (font) => { cx.font = font; return cx.measureText('0'.repeat(20)).width / 20; };
    const w = { name: m('600 12px ' + mono), sub: m('11px ' + mono) };
    if (!document.fonts || document.fonts.status === 'loaded') charW = w;
    return w;
  } catch { return guess; }
}

const subOf = (n) => [n.kind, n.schema].filter(Boolean).join(' · ');

// geometry is the view's box width (w) and column width (col), and how
// many characters of a name or a line fit.
export function geometry(g, root, cw = charWidths()) {
  let w = NODE_W;
  for (const n of g.nodes) {
    w = Math.max(w, PAD + n.name.length * cw.name + (n.id === root ? ROOT_W : 0), PAD + subOf(n).length * cw.sub);
  }
  w = Math.min(Math.ceil(w), MAX_W);
  return { w, col: w + GAP, nameFits: (isRoot) => Math.floor((w - PAD - (isRoot ? ROOT_W : 0)) / cw.name), subFits: Math.floor((w - PAD) / cw.sub) };
}
const DEFAULT_GEO = { w: NODE_W, col: COL_W };

// Each dataset's colour, the same in every view: its place in the
// project's sorted datasets (g.schemas) picks one without hash
// collisions, falling back to a hash when no list is given.
const COLOURS = [
  'var(--blue)', 'var(--amber)', 'var(--purple)', 'var(--green)', 'var(--pink)', 'var(--red)',
  'color-mix(in srgb, var(--blue) 50%, var(--green))', 'color-mix(in srgb, var(--amber) 50%, var(--red))',
  'color-mix(in srgb, var(--purple) 50%, var(--pink))', 'color-mix(in srgb, var(--green) 50%, var(--amber))',
  'color-mix(in srgb, var(--purple) 50%, var(--blue))', 'color-mix(in srgb, var(--pink) 50%, var(--amber))',
];
export function schemasOf(g) {
  if (g && Array.isArray(g.schemas) && g.schemas.length) return g.schemas;
  if (!g || !Array.isArray(g.nodes)) return [];
  return [...new Set(g.nodes.map((n) => n.schema).filter(Boolean))].sort();
}
export function colourOf(schema, schemas) {
  if (!schema) return 'var(--dim)';
  if (schemas && schemas.length) {
    const i = schemas.indexOf(schema);
    if (i >= 0) return COLOURS[i % COLOURS.length];
  }
  let x = 0;
  for (const ch of schema) x = (x * 31 + ch.charCodeAt(0)) >>> 0;
  return COLOURS[x % COLOURS.length];
}

// edgePath is an edge's line: from the right of what is read, through its
// bends (across each column it crosses), to the left of its reader.
export function edgePath(up, down, bends, geo = DEFAULT_GEO) {
  const mid = NODE_H / 2, { w, col } = geo;
  const pts = [[up.col * col + w, up.row * ROW_H + mid]];
  for (const b of bends || []) pts.push([b.col * col, b.row * ROW_H + mid], [b.col * col + w, b.row * ROW_H + mid]);
  pts.push([down.col * col - 2, down.row * ROW_H + mid]);
  let d = `M${pts[0][0]},${pts[0][1]}`;
  for (let i = 1; i < pts.length; i++) {
    const [x0, y0] = pts[i - 1], [x1, y1] = pts[i];
    // Odd steps cross a gap between columns; even ones run along a column.
    if (i % 2 === 1) { const mx = (x0 + x1) / 2; d += ` C${mx},${y0} ${mx},${y1} ${x1},${y1}`; } else d += ` L${x1},${y1}`;
  }
  return d;
}

const clip = (s, n) => (s.length > n ? s.slice(0, n - 1) + '…' : s);

export function viewTitle(v, g) {
  if (!v) return '';
  const name = (id) => { const n = g && g.nodes.find((x) => x.id === id); return n ? n.name : shortName(id); };
  const b = v.base;
  const what = b.kind === 'table' ? `${name(b.root)}: what it reads and what reads it`
    : b.kind === 'up' ? `everything upstream of ${name(b.root)}`
      : b.kind === 'down' ? `everything downstream of ${name(b.root)}`
        : b.kind === 'tag' ? `tag ${b.tag} and what it reads` : 'the whole project';
  return what + (v.clicked.length ? ` · +${v.clicked.length} opened` : '');
}

const shortName = (id) => (id || '').slice((id || '').lastIndexOf('.') + 1);

// crumb is a view in a word or two, for the trail: the action it is on.
export function crumb(v) {
  const b = v.base, n = shortName(b.root);
  const what = b.kind === 'table' ? n : b.kind === 'up' ? '‹ ' + n : b.kind === 'down' ? n + ' ›' : b.kind === 'tag' ? 'tag ' + b.tag : 'whole project';
  return what + (v.clicked.length ? ` +${v.clicked.length}` : '');
}

// Trail is the views shown before this one, the last few, each going
// back to it, then this one in full.
function Trail() {
  const shown = 4, from = Math.max(GR.back.length - shown, 0);
  const title = viewTitle(GR.view, GR.g);
  return html`<span class="dg-trail">
    ${from > 0 && html`<button class="link dim" title=${'Back ' + (from + 1) + ' views: ' + viewTitle(GR.back[from - 1], null)} onClick=${() => gr.backTo(from - 1)}>…</button><span class="dim">›</span>`}
    ${GR.back.slice(from).map((v, j) => html`<button class="link dg-crumb" title=${'Back to ' + viewTitle(v, null) + (j === GR.back.length - from - 1 ? ' (backspace)' : '')}
      onClick=${() => gr.backTo(from + j)}>${crumb(v)}</button><span class="dim">›</span>`)}
    <span class="dg-title" title=${title}>${title}</span>
  </span>`;
}

export function DepGraphPage() {
  useEffect(() => {
    document.title = GR.popout
      ? `xf · ${S.boot.name} · dependency graph`
      : 'xf · dependency graph';
    return () => { document.title = 'xf · ' + S.boot.name; };
  }, [GR.popout, S.boot && S.boot.name]);
  const g = GR.g;
  const canPopout = !GR.popout;
  const onBarDrag = canPopout ? (e) => {
    if (e.target.closest('button, a, input')) return;
    startTearDrag(e, { label: 'Dependency graph', threshold: 28, onDetach: (dropPos) => gr.popoutDepGraph({ dropPos }) });
  } : null;
  const footerKeys = [[commandsKey, 'commands'], ['hjkl', 'move'], ['space', 'expand'], ['enter', 'open file'], ['H/L', 'all up/downstream'], ['.', 'focus'], ['W', 'whole project'], ['a', 'assertions'], ['⌫', 'back'], ['/', 'find'], ['f', 'fit'], ['ctrl+q', GR.popout ? 'close' : 'back to the project']];
  return html`<div class="app ins-page dg-page">
    <header class=${'set-top' + (canPopout ? ' can-drag' : '')} onPointerDown=${onBarDrag} title=${canPopout ? 'Drag out to move Dependency graph into its own window' : ''}>
      <h1><span class="badge">XF</span> Dependency graph</h1>
      ${GR.popout && html`<span class="dim">${S.boot.name}</span>`}
      ${GR.popout && html`<button class="link" title="Move Dependency graph back to the project window" onClick=${() => gr.dockDepGraph()}>↙ dock</button>`}
      <${Trail} />
      <span class="spacer"></span>
      ${GR.loading && html`<span class="dim">${spin()} laying out…</span>`}
      ${g && html`<span class="dim">${g.nodes.length} action${g.nodes.length === 1 ? '' : 's'}</span>`}
      ${canPopout && html`<button class="link sc-popout-btn" title="Move Dependency graph into its own window — click or drag out"
        onPointerDown=${(e) => startTearDrag(e, { label: 'Dependency graph', threshold: 20, onDetach: (dropPos) => gr.popoutDepGraph({ dropPos }) })}
        onClick=${() => { if (!wasDragged()) gr.popoutDepGraph(); }}>↗ pop out</button>`}
      <${WindowsPill} />
      <button class="link set-close" title=${GR.popout ? 'Close window (ctrl+q)' : 'Close (ctrl+q)'} onClick=${() => (GR.popout ? gr.closeDepGraphPopout() : gr.closeDepGraph())}>× close</button>
    </header>
    <${Bar} />
    <div class="dg-main">
      <div class="dg-canvas">
        ${GR.error ? html`<div class="pad error">${GR.error}</div>`
          : g ? (g.nodes.length ? html`<${Graph} g=${g} />` : html`<div class="pad dim">nothing to show in this view</div>`)
            : html`<div class="pad dim">${spin()} reading the graph…</div>`}
      </div>
      ${GR.schema && html`<${Schema} s=${GR.schema} />`}
    </div>
    <${Details} />
    ${GR.find && html`<${Finder} f=${GR.find} />`}
    ${S.overlay === 'palette' && hooks.paletteOverlay && hooks.paletteOverlay()}
    ${S.overlay === 'projects' && hooks.projectsOverlay && hooks.projectsOverlay()}
    <div class="footer set-footer">
      <span class="keys">${footerKeys.map(([k, d]) => html`<span class="key"><kbd>${k}</kbd> ${d}</span>`)}</span>
      <span class="spacer"></span>${S.flash && html`<span class="warn">${S.flash}</span>`}
    </div>
  </div>`;
}

// Bar holds the search, the tag picker and the view's switches.
function Bar() {
  const v = GR.view, g = GR.g;
  const tag = v && v.base.kind === 'tag' ? v.base.tag : '';
  const tags = GR.index ? GR.index.tags : [];
  return html`<div class="ins-bar dg-bar">
    <button class="ins-model dg-find" title=${'Find an action, as the palette\'s # does (/ or ' + paletteKey + ')'} onClick=${gr.openFind}>
      <span class="dim">find an action…</span><span class="spacer"></span><kbd>/</kbd></button>
    <select class="ins-model dg-tag" title="Show the actions with a tag, and what they read" value=${tag}
      onChange=${(e) => gr.showTag(e.currentTarget.value)}>
      <option value="">${tags.length ? 'tag…' : 'no tags'}</option>
      ${tags.map((t) => html`<option value=${t.name}>${t.name} (${t.count})</option>`)}
    </select>
    <label class="ins-check" title="Show assertions (a). Hidden, a path through them is a dashed edge.">
      <input type="checkbox" checked=${GR.assertions} onChange=${gr.toggleAssertions} /> assertions <span class="dim">${g ? g.assertions : ''}</span></label>
    <span class="spacer"></span>
    <button class="run-btn" disabled=${!GR.back.length} title="The view before (backspace)" onClick=${gr.goBack}>‹ back</button>
    <button class="run-btn" disabled=${!v || v.base.kind === 'full'} title="Every action of the project (W)" onClick=${gr.showWhole}>whole project</button>
    <button class="link" title="Show or hide the datasets' colours" onClick=${() => { GR.legend = !GR.legend; redraw(); }}>${GR.legend ? 'hide' : 'show'} datasets</button>
  </div>`;
}

// Finder lists the project's actions as the palette's # does, with the
// same rows: the words typed marked, and $kind to find one kind.
function Finder({ f }) {
  const words = f.query.toLowerCase().split(/\s+/).filter((w) => w && !w.startsWith('$'));
  const empty = f.loading ? 'loading…'
    : f.badKind ? (f.badKind === '$' ? 'kinds: ' : `no kind ${f.badKind}, only `) + S.boot.kinds.map((k) => '$' + k).join(' ') : 'no matches';
  return html`<${Modal} title="dependency graph · find an action" cls="palette" onClose=${gr.closeFind}>
    <div class="query">
      <span class="prompt">#</span>
      <input value=${f.query} placeholder="find an action ($kind for one kind)" spellcheck="false" autocomplete="off" autocapitalize="off" autocorrect="off"
        ref=${(e) => e && document.activeElement !== e && !pageFindHasKeys() && e.focus()}
        onInput=${(e) => gr.findActions(e.currentTarget.value)}
        onKeyDown=${(e) => { if (gr.findKey(keyName(e))) { e.preventDefault(); e.stopPropagation(); } }} />
      <span class="dim count">${f.items.length}/${f.total}</span>
    </div>
    <div class="palette-list scroll">
      ${!f.items.length && html`<div class="dim pad">${empty}</div>`}
      ${f.items.map((it, i) => html`<${ActionRow} key=${it.id} it=${it} sel=${i === f.cursor} words=${words}
        onHover=${() => { if (f.cursor !== i) { f.cursor = i; redraw(); } }}
        onPick=${() => gr.pickFound(it)} />`)}
    </div>
    <div class="overlay-keys"><${Keys} list=${[['enter', 'show it, what it reads and what reads it'], ['↑/↓', 'move'], ['$kind', 'find one kind'], ['esc', 'cancel']]} /></div>
  <//>`;
}

// Graph is the canvas: pan by dragging, zoom with the wheel. Pan and zoom
// set the layer's transform themselves, without drawing the page again:
// a project of thousands of actions would lag behind the mouse.
function Graph({ g }) {
  const box = useRef(null), layer = useRef(null);
  const p = GR.pan = GR.pan || { x: 0, y: 0, k: 1, fit: '' };
  const geo = geometry(g, gr.rootID());
  const apply = () => { if (layer.current) layer.current.setAttribute('transform', `translate(${p.x},${p.y}) scale(${p.k})`); };
  const zoomAt = (px, py, k) => {
    k = Math.min(Math.max(k, 0.05), 2.5);
    p.x = px - ((px - p.x) * k) / p.k;
    p.y = py - ((py - p.y) * k) / p.k;
    p.k = k;
    apply();
  };
  gr.zoomActions.zoomBy = (f) => { if (!box.current) return; const r = box.current.getBoundingClientRect(); zoomAt(r.width / 2, r.height / 2, p.k * f); };
  gr.zoomActions.screenOf = (id) => {
    const n = g.nodes.find((x) => x.id === id);
    return n ? { sx: n.col * geo.col * p.k + p.x, sy: n.row * ROW_H * p.k + p.y } : null;
  };
  useEffect(() => {
    if (!box.current) return;
    placeView(p, g, geo, box.current.getBoundingClientRect());
    apply();
  });
  // Scrolling (two fingers on a trackpad) pans, as in a map or a design
  // tool; a pinch, or ctrl or ⌘ with the wheel, zooms about the pointer.
  const onWheel = (e) => {
    e.preventDefault();
    gr.closeNodeMenu();
    const unit = e.deltaMode === 1 ? 16 : e.deltaMode === 2 ? 400 : 1;
    const dx = e.deltaX * unit, dy = e.deltaY * unit;
    if (e.ctrlKey || e.metaKey) {
      const r = box.current.getBoundingClientRect();
      zoomAt(e.clientX - r.left, e.clientY - r.top, p.k * Math.exp(-Math.max(-30, Math.min(30, dy)) * 0.01));
      return;
    }
    if (e.shiftKey && !dx) { p.x -= dy; } else { p.x -= dx; p.y -= dy; }
    apply();
  };
  // A drag pans from anywhere, an action included; a press that doesn't
  // move is a click, and a click on the background clears the selection.
  const onDown = (e) => {
    if (e.button !== 0 || e.target.closest('button, .dg-more, .dg-legend')) return;
    const x0 = e.clientX, y0 = e.clientY, gx = p.x, gy = p.y;
    p.dragged = false;
    const move = (ev) => {
      if (!p.dragged && Math.abs(ev.clientX - x0) + Math.abs(ev.clientY - y0) < 4) return;
      if (!p.dragged) box.current.classList.add('panning');
      p.dragged = true;
      p.x = gx + ev.clientX - x0; p.y = gy + ev.clientY - y0; apply();
    };
    const up = () => {
      window.removeEventListener('pointermove', move); window.removeEventListener('pointerup', up);
      if (box.current) box.current.classList.remove('panning');
    };
    window.addEventListener('pointermove', move);
    window.addEventListener('pointerup', up);
  };
  const onClick = (e) => {
    if (p.dragged || e.target.closest('.dg-node')) return;
    if (GR.sel) gr.select('');
  };
  return html`<div class="dg-graph" ref=${box} onWheel=${onWheel} onPointerDown=${onDown}>
    <svg width="100%" height="100%" onClick=${onClick}>
      <defs><marker id="dg-arrow" viewBox="0 0 10 10" refX="9" refY="5" markerWidth="7" markerHeight="7" orient="auto-start-reverse"><path d="M0,0 L10,5 L0,10 z" class="dg-arrowhead" /></marker>
        <marker id="dg-arrow-on" viewBox="0 0 10 10" refX="9" refY="5" markerWidth="7" markerHeight="7" orient="auto-start-reverse"><path d="M0,0 L10,5 L0,10 z" class="dg-arrowhead on" /></marker></defs>
      <g ref=${layer} transform=${`translate(${p.x},${p.y}) scale(${p.k})`}>
        <${Layer} g=${g} geo=${geo} sel=${GR.sel} root=${gr.rootID()} legend=${GR.legend} />
      </g>
    </svg>
    ${GR.legend && html`<${Legend} g=${g} />`}
    <div class="ins-graph-tools">
      <button class="link" title="Fit the graph to the view (f)" onClick=${gr.zoomActions.fit}>fit</button>
      <button class="link" title="Zoom in (+)" onClick=${() => gr.zoomActions.zoomBy(1.25)}>+</button>
      <button class="link" title="Zoom out (-)" onClick=${() => gr.zoomActions.zoomBy(0.8)}>−</button>
      <span class="dim">${GR.view && GR.view.base.kind !== 'full'
        ? 'click to select · double-click or +N to expand · right-click for menu · drag or scroll to pan · pinch or ⌘ scroll to zoom'
        : 'click to select · double-click to focus · right-click for menu · drag or scroll to pan · pinch or ⌘ scroll to zoom'}</span>
    </div>
  </div>`;
}

// placeView fits the pan p to g when the view changed, keeps an expanded
// action where it was, and brings p.center into view. It acts only on the
// graph shown now: Preact runs a render's effect late, at the start of
// the next render, so an effect from a render while the view loaded holds
// the graph before. Fitting that one would mark the new view fitted with
// the old one's size and place, and the new view could show nothing.
export function placeView(p, g, geo, r) {
  if (g !== GR.g || GR.loading) return;
  const sig = gr.fitSig();
  const w = (g.cols - 1) * geo.col + geo.w, ht = Math.max(g.rows - 1, 0) * ROW_H + NODE_H;
  if (p.fit !== sig && r.width) {
    // Fit the graph, but never so small its names can't be read; a big
    // one starts on its root, else its top left.
    const k = Math.min(1, (r.width - 40) / w, (r.height - 40) / ht);
    p.k = Math.max(k, 0.35);
    if (k >= 0.35) {
      p.x = (r.width - w * p.k) / 2;
      p.y = (r.height - ht * p.k) / 2;
    } else {
      p.x = 20; p.y = 20;
      const root = g.nodes.find((n) => n.id === gr.rootID());
      if (root) p.center = root.id;
    }
    p.fit = sig;
  }
  // An action expanded stays where it was on screen, once the graph
  // laid out again around it is drawn.
  if (p.anchor && p.anchor.g !== g) {
    const a = p.anchor, n = g.nodes.find((x) => x.id === a.id);
    p.anchor = null;
    if (n) {
      p.x = a.sx - n.col * geo.col * p.k; p.y = a.sy - n.row * ROW_H * p.k;
      showAround(n, g, geo, p, r);
    }
  }
  if (p.center) {
    const n = g.nodes.find((x) => x.id === p.center);
    p.center = '';
    if (n) {
      const nx = n.col * geo.col * p.k + p.x, ny = n.row * ROW_H * p.k + p.y;
      const out = nx < 10 || ny < 10 || nx + geo.w * p.k > r.width - 10 || ny + NODE_H * p.k > r.height - 10;
      if (out) {
        p.x = r.width / 2 - (n.col * geo.col + geo.w / 2) * p.k;
        p.y = r.height / 2 - (n.row * ROW_H + NODE_H / 2) * p.k;
      }
    }
  }
}

// showAround moves the pan p as little as it can so that n and the
// actions joined to it are in the box r, zooming out (not below 0.35)
// when they don't fit, so what an expand added is in view.
export function showAround(n, g, geo, p, r, margin = 24) {
  const ids = new Set([n.id]);
  for (const e of g.edges) { if (e.up === n.id) ids.add(e.down); if (e.down === n.id) ids.add(e.up); }
  let x0 = Infinity, y0 = Infinity, x1 = -Infinity, y1 = -Infinity;
  for (const m of g.nodes) {
    if (!ids.has(m.id)) continue;
    x0 = Math.min(x0, m.col * geo.col); x1 = Math.max(x1, m.col * geo.col + geo.w);
    y0 = Math.min(y0, m.row * ROW_H); y1 = Math.max(y1, m.row * ROW_H + NODE_H);
  }
  const fw = r.width - 2 * margin, fh = r.height - 2 * margin;
  if (fw <= 0 || fh <= 0) return;
  const need = Math.min(fw / (x1 - x0), fh / (y1 - y0));
  if (need < p.k) {
    // Zoom out about n's place on screen, then fit around it.
    const k = Math.max(need, 0.35), sx = n.col * geo.col * p.k + p.x, sy = n.row * ROW_H * p.k + p.y;
    p.x = sx - n.col * geo.col * k; p.y = sy - n.row * ROW_H * k; p.k = k;
  }
  const shift = (lo, hi, min, max) => (hi - lo > max - min ? (min + max) / 2 - (lo + hi) / 2 : lo < min ? min - lo : hi > max ? max - hi : 0);
  p.x += shift(x0 * p.k + p.x, x1 * p.k + p.x, margin, r.width - margin);
  p.y += shift(y0 * p.k + p.y, y1 * p.k + p.y, margin, r.height - margin);
}

// Layer draws the edges and actions; it draws again only when they, the
// selection or the colours change, not on every draw of the page.
class Layer extends Component {
  shouldComponentUpdate(n) {
    const o = this.props;
    return n.g !== o.g || n.geo.w !== o.geo.w || n.sel !== o.sel || n.root !== o.root || n.legend !== o.legend;
  }

  render({ g, geo, sel, root, legend }) {
    const at = new Map(g.nodes.map((n) => [n.id, n]));
    // With an action selected, its lineage (everything it reads and that
    // reads it, directly or not) is lit and the rest fades; its own edges
    // are brightest and go last, on top of the others.
    const lin = sel && at.has(sel) ? gr.lineage(g, sel) : null;
    const inLin = (id) => !lin || id === sel || lin.up.has(id) || lin.down.has(id);
    const level = (e) => (!lin ? 0 : e.up === sel || e.down === sel ? 2
      : (lin.up.has(e.up) && (lin.up.has(e.down))) || (lin.down.has(e.down) && lin.down.has(e.up)) ? 1 : -1);
    const ranked = g.edges.map((e) => [level(e), e]).sort((a, b) => a[0] - b[0]);
    const edges = ranked.map(([lv, e]) => {
      const u = at.get(e.up), d = at.get(e.down);
      if (!u || !d) return null;
      const cls = 'dg-edge' + (lv === 2 ? ' on' : lv === 1 ? ' lin' : lv < 0 ? ' faded' : '') + (e.via ? ' via' : '');
      return html`<path class=${cls} d=${edgePath(u, d, e.bends, geo)}
        marker-end=${lv === 2 ? 'url(#dg-arrow-on)' : 'url(#dg-arrow)'}>${e.via && html`<title>${'via ' + e.via.join(', ')}</title>`}</path>`;
    });
    const schemas = schemasOf(g);
    const colourMap = new Map(schemas.map((s, i) => [s, COLOURS[i % COLOURS.length]]));
    const colour = (s) => (s ? (colourMap.get(s) || colourOf(s, schemas)) : 'var(--dim)');
    const expandable = gr.GR.view && gr.GR.view.base.kind !== 'full';
    return html`${edges}${g.nodes.map((n) => html`<${Node} n=${n} geo=${geo} sel=${n.id === sel} root=${n.id === root} legend=${legend}
      colour=${colour(n.schema)} faded=${!inLin(n.id)} more=${expandable} />`)}`;
  }
}

// openNodeMenu is a right-click on a graph node. Shift+right-click gives
// the browser's own menu, as in the source pane, file tree and search.
function openNodeMenu(e, n) {
  if (e.shiftKey) return;
  e.preventDefault();
  e.stopPropagation();
  gr.nodeMenu(n.id, { x: e.clientX, y: e.clientY });
}

// Node is an action's box. A badge on its top corner counts what it reads
// (left) or what reads it (right) that the view leaves out; clicking one,
// or double-clicking the box, adds them.
function Node({ n, geo, sel, root, legend, colour, faded, more }) {
  const cls = 'dg-node' + (sel ? ' sel' : '') + (root ? ' root' : '') + (n.external ? ' ext' : '') + (n.unknown ? ' unknown' : '')
    + (n.assertion ? ' asrt' : '') + (n.disabled ? ' off' : '') + (legend ? '' : ' plain') + (faded ? ' faded' : '');
  const dragged = () => GR.pan && GR.pan.dragged;
  const hint = more ? 'double-click: show what it reads and what reads it' : 'double-click: focus on it';
  const badge = (count, x, side) => html`<g class="dg-more" transform=${`translate(${x},0)`}
    onClick=${(e) => { e.stopPropagation(); gr.expand(n.id); }} onDblClick=${(e) => e.stopPropagation()}>
    <title>${count + (side === 'up' ? ' more it reads' : ' more that read it') + ', not shown: click to add them'}</title>
    <rect x=${-badgeW(count) / 2} y="-8" width=${badgeW(count)} height="16" rx="8" />
    <text y="4" text-anchor="middle">${side === 'up' ? '‹' : ''}+${count}${side === 'down' ? '›' : ''}</text>
  </g>`;
  return html`<g class=${cls} style=${'--ds:' + colour} transform=${`translate(${n.col * geo.col},${n.row * ROW_H})`}
    onClick=${() => { if (!dragged()) gr.select(n.id); }} onDblClick=${() => gr.expand(n.id)}
    onContextMenu=${(e) => openNodeMenu(e, n)}>
    <title>${n.id}${n.file ? '\n' + n.file : ''}${n.tags && n.tags.length ? '\ntags: ' + n.tags.join(', ') : ''}${n.disabled ? '\ndisabled' : ''}\n\nclick: select it and light up its lineage\n${hint}\nright-click: actions and copy</title>
    <rect class="dg-box" width=${geo.w} height=${NODE_H} rx="6" />
    <rect class="dg-bar" width="4" height=${NODE_H - 8} x="1" y="4" rx="2" />
    ${root && html`<text x=${geo.w - 10} y="20" text-anchor="end" class="dg-root">root</text>`}
    <text x="14" y="20" class="dg-name">${clip(n.name, geo.nameFits(root))}</text>
    <text x="14" y="37" class="dg-sub">${clip(subOf(n), geo.subFits)}</text>
    ${more && n.moreUp > 0 && badge(n.moreUp, 0, 'up')}
    ${more && n.moreDown > 0 && badge(n.moreDown, geo.w, 'down')}
  </g>`;
}

const badgeW = (count) => 22 + String(count).length * 7;

// Legend lists the datasets shown and their colours.
function Legend({ g }) {
  const ds = [...new Set(g.nodes.map((n) => n.schema).filter(Boolean))].sort();
  if (ds.length < 2) return null;
  const schemas = schemasOf(g);
  return html`<div class="dg-legend">
    ${ds.slice(0, 24).map((d) => html`<span class="dg-ds"><i style=${'background:' + colourOf(d, schemas)}></i>${d}</span>`)}
    ${ds.length > 24 && html`<span class="dim">+${ds.length - 24} more</span>`}
  </div>`;
}

// Details is the selected action, with what can be done with it.
function Details() {
  const n = gr.selected();
  if (!n) return html`<div class="dg-details dim">Click an action, or move with hjkl, to see it here and light up what it reads and what reads it.</div>`;
  const full = GR.view && GR.view.base.kind === 'full';
  const hidden = (n.moreUp || 0) + (n.moreDown || 0);
  const btn = (label, key, title, f, off) => html`<button class="run-btn" disabled=${off} title=${title + (key ? ' (' + key + ')' : '')} onClick=${f}>${label}${key && html` <span class="dim">${key}</span>`}</button>`;
  return html`<div class="dg-details">
    <span class="dg-ds-dot" style=${'background:' + colourOf(n.schema, schemasOf(GR.g))}></span>
    <b class="mono">${n.label}</b> <span class="dim">${n.kind}${n.file ? ' · ' + n.file : ''}${n.tags && n.tags.length ? ' · tags: ' + n.tags.join(', ') : ''}</span>
    <span class="spacer"></span>
    ${!full && btn(hidden ? `expand +${hidden}` : 'expand', 'space', hidden ? 'Add what it reads and what reads it that the view leaves out (or double-click it)' : 'Everything it reads and that reads it is shown', () => gr.expand(n.id), !hidden)}
    ${btn('open file', 'enter', GR.popout ? 'Open its file in the project window' : 'Open its file (leaves the page)', () => gr.openFile(), !n.file)}
    ${btn('focus', '.', 'Show it with what it reads and what reads it', () => gr.focusOn(n.id), gr.sameView(GR.view, { base: { kind: 'table', root: n.id }, clicked: [] }))}
    ${btn('‹ all upstream', 'H', 'Show everything it reads, directly or not', () => gr.upstream(n.id))}
    ${btn('all downstream ›', 'L', 'Show everything that reads it, directly or not', () => gr.downstream(n.id))}
    ${btn('copy name', 'y', 'Copy its name', () => gr.copyName(n.id))}
    ${btn('open in ' + tablesSite(), 'u', 'Open its table', () => gr.openInWarehouse(n.id), !n.consoleUrl)}
    ${btn(GR.schema && GR.schema.id === n.id ? 'hide columns' : 'columns', 'c', 'Its columns at the side, as the preview panel shows them', () => (GR.schema && GR.schema.id === n.id ? gr.closeSchema() : gr.openSchema(n.id)), n.unknown)}
  </div>`;
}

// Schema is the selected action's columns, drawn as pane 2's columns tab
// draws them: a box searching names and descriptions, one filtering the
// type, the count, and the table.
function Schema({ s }) {
  const n = gr.nodeOf(s.id);
  const c = s.cols;
  const fields = c && !c.reason ? filterColumns(c.fields, s.name, s.type) : [];
  const total = c && !c.reason ? c.fields.length : 0;
  const boxKey = (e) => {
    const k = keyName(e);
    if (k === 'esc') { e.preventDefault(); e.stopPropagation(); if (s.name || s.type) { s.name = ''; s.type = ''; redraw(); } else e.currentTarget.blur(); }
    else if (k === 'enter') { e.preventDefault(); e.currentTarget.blur(); }
  };
  const box = (which, placeholder, cls) => html`<div class=${'col-search-box' + cls + (s[which] ? ' active' : '')}>
    ${which === 'name' && html`<span class="col-search-icon" aria-hidden="true">⌕</span>`}
    <input class="col-search-input" value=${s[which]} placeholder=${placeholder} spellcheck="false" autocomplete="off" autocapitalize="off" autocorrect="off"
      onInput=${(e) => gr.setColumnFilter(which, e.currentTarget.value)} onKeyDown=${boxKey} />
    ${s[which] && html`<button class="col-search-clear" title="Clear" onMouseDown=${(e) => { e.preventDefault(); gr.setColumnFilter(which, ''); }}>×</button>`}
  </div>`;
  return html`<aside class="ins-schema dg-schema">
    <div class="sc-detail-head"><b>${n ? n.name : s.id}</b> <span class="dim">columns</span>
      <span class="spacer"></span><button class="link" title="Close (c or esc)" onClick=${gr.closeSchema}>✕</button></div>
    <div class="dim ins-schema-table">${s.id}</div>
    <div class="columns">
      ${!c ? html`<div class="dim pad">${spin()} reading its columns…</div>`
        : c.reason ? html`<div class=${'pad ' + (c.failed ? 'error' : 'dim')}>${c.pending ? spin() + ' ' : ''}${c.reason.replace(/ — press e for details$/, '')}</div>`
          : html`
      ${total > 0 && html`<div class="col-search-bar">
        ${box('name', 'Search columns by name or description…', '')}
        ${box('type', 'Type, e.g. INT64…', ' type-box')}
        <span class="dim col-count">${fields.length === total ? `${total} column${total === 1 ? '' : 's'}` : `${fields.length} of ${total}`}</span>
      </div>`}
      ${c.note && html`<div class="dim col-note">${c.note}</div>`}
      <div class="table-scroll">
        <table class="grid">
          <thead><tr><th>Column</th><th>Type</th><th>Mode</th><th>Description</th></tr></thead>
          <tbody>${fields.map((f) => html`<tr>
            <td class="mono">${f.name}</td><td class="dim">${f.type}</td><td class="dim">${(f.mode || '').toUpperCase() === 'NULLABLE' ? '' : f.mode}</td>
            <td class="desc">${f.description}</td></tr>`)}</tbody>
        </table>
        ${!fields.length && html`<div class="dim pad">${total ? 'no column matches' : 'no columns'}</div>`}
      </div>`}
    </div>
  </aside>`;
}
