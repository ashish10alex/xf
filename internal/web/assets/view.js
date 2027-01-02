// The page's panes and overlays. They draw S (see state.js) and turn
// clicks into the same changes the keys make.

import { h } from './vendor/preact.mjs';
import { useEffect, useLayoutEffect, useRef, useState } from './vendor/hooks.mjs';
import htm from './vendor/htm.mjs';
import * as st from './state.js';
import { ScratchPage, NewBox } from './scratch-view.js';
import './scratch.js';
import { PreviewBody, previewTitle, previewKeyLabel } from './preview-view.js';
import { PV } from './preview.js';
import { cardHints, pressCard } from './scratch-complete.js';
import * as src from './source.js';
import './source-smart.js';
import { sourceEditorDOM } from './source-editor.js';
import { TreePane, TreeSplitter, PlainNote, Rail } from './tree-view.js';
import './tree.js';
import * as scm from './scm.js';
import { GitOutput } from './scm-view.js';
import { ForgePill } from './forge-view.js';
import * as search from './search.js';
import { BuffersOverlay } from './buffers-view.js';
import { TargetSection } from './target-view.js';
import { ProdForm, prodOptionsOf } from './prod-form-view.js';
import { vimKey } from './editor.js';
import { vimOn } from './vim-mode.js';
import { notePress, openActionMenu } from './actions-menu.js';

// vimPair is the keys of the editor's next and previous Hunk or Error,
// as the help shows them: ]g/[g. The settings page's Vim tab sets them.
const vimPair = (what) => vimKey('vimNext' + what) + '/' + vimKey('vimPrev' + what);

// keyOr is a help row's keys: vim's with vimMode on, else plain's.
const keyOr = (vim, plain) => (vimOn() ? vim : plain);

// plainSourceHelp is the source pane's help without vim's keys.
function plainSourceHelp() {
  const cmds = st.commandsKey;
  return [['enter', 'edit'], ['/', 'find in the file (as ' + (st.onMac ? '⌘f' : 'ctrl+f') + ' in the editor)'], ['ctrl+shift+o', 'symbols'],
    ['ctrl+w', 'leave the editor'], ['esc', 'close the completions, a card, the find panel, extra cursors or a selection (nothing else)'], [st.saveKey, 'save'], [cmds + ' discard unsaved changes', 'discard changes'],
    [cmds + ' Format: file', 'format the SQL (sqlfluff) and the config block (unsaved; ' + (st.onMac ? '⌘z' : 'ctrl+z') + ' undoes)'],
    ['right-click', 'context menu: definition, references of a ref, card, next/prev change and error, stage/revert the change, copy, format (shift+right-click: the browser\'s)'],
    ['mouse', 'card of a ref, a function or an includes name (constants.X); a click in it gives it the keys: f filters its columns, u opens its table in BigQuery, q starts a Scratch query of it (SELECT * … LIMIT 100, not run), y copies its name, esc gives the keys back'],
    [(st.onMac ? '⌘' : 'ctrl+') + 'click', 'go to definition'],
    [cmds + ' Go to:', 'next/prev git change or error, the file named under the cursor, the file before'], ['ctrl+x ctrl+f', 'complete a file name'],
    [st.onMac ? '⌘/' : 'ctrl+/', 'comment out or back in (the selection\'s lines; also the Scratch editor)'], [(st.onMac ? '⌘⌥' : 'ctrl+alt+') + '↑/↓', 'add a cursor above/below, to type on several lines at once (also ctrl+shift+↑/↓; esc: one cursor again)'],
    [(st.onMac ? '⌘⌥⇧' : 'ctrl+alt+shift+') + 'arrows', 'select a block, the same columns of several lines'], ['ctrl+o/ctrl+i', 'jump back/forward'],
    [cmds + ' Buffers:', 'next/prev buffer (files opened), list, remove the one shown'], ['backspace', 'back from go to definition (outside the editor)']];
}
import { SET, openSettings } from './settings.js';
import { ThemeButton, ThemePicker } from './theme-view.js';
import { WindowsPill, WindowsList, startTearDrag, wasDragged } from './windows-view.js';
import { windowOf, windowsOn } from './windows.js';
import { T, lineHeight } from './theme.js';

const { S, vim, redraw } = st;

// scrollNearest scrolls el into view within the box that scrolls it, as
// scrollIntoView({ block: 'nearest' }) does, but never the page: on a
// phone the panes stack in a page that scrolls, and every redraw would
// pull it back to the selected row.
export function scrollNearest(el) {
  for (let box = el.parentElement; box && box !== document.body; box = box.parentElement) {
    const oy = getComputedStyle(box).overflowY;
    if ((oy === 'auto' || oy === 'scroll') && box.scrollHeight > box.clientHeight) {
      const e = el.getBoundingClientRect(), b = box.getBoundingClientRect();
      // A row taller than the box (a squeezed pane) can't fit: its top is
      // all that shows, and one that already covers the box stays where
      // it is, or each redraw would flip between its top and its bottom.
      if (e.height > b.height) {
        if (e.top > b.top || e.bottom < b.bottom) box.scrollTop += e.top - b.top;
      } else if (e.top < b.top) box.scrollTop -= b.top - e.top;
      else if (e.bottom > b.bottom) box.scrollTop += e.bottom - b.bottom;
      return;
    }
  }
}
const html = htm.bind(h);

const kindClass = (short) => 'k-' + (short || '').replace(/\W/g, '');

// Pane is a box with its title set into the top border, lazygit style,
// and a note set into the bottom one.
// Pane is a titled box. api marks one whose runs go to GCP: its title
// ends "· GCP" and, unless focused, its border takes the accent. busy is
// what the title says beside a spinner while a compile runs, and old
// marks a pane drawing the previous compile (see oldness).
function Pane({ id, num, title, note, focused, children, cls, onClick, tabs, style, api, busy, old }) {
  return html`<section class=${'pane ' + (cls || '') + (focused ? ' focused' : '') + (api ? ' api' : '') + (old ? ' ' + old : '')} data-pane=${id} style=${style || ''}
      onMouseDown=${(e) => { if (onClick) onClick(e); else if (id) { if (id === 'source' && e.target instanceof Element && e.target.closest('.cm-editor')) return; st.setFocus(id); redraw(); } }}>
    <header class="pane-title">
      ${num !== undefined && html`<span class="pane-num">${num}</span>`}
      <span class="pane-name">${title}${api && html`<span class="gcp"> · GCP</span>`}</span>
      ${tabs}
      ${busy != null && html`<${Busy} label=${busy} />`}
    </header>
    <div class="pane-body">${children}</div>
    ${note && html`<footer class="pane-note">${note}</footer>`}
  </section>`;
}

// ---- the compile animation ----

const SPIN = ['⠋', '⠙', '⠹', '⠸', '⠼', '⠴', '⠦', '⠧', '⠇', '⠏'];
function useTick(on, ms = 90) {
  const [, set] = useState(0);
  useEffect(() => {
    if (!on) return undefined;
    const t = setInterval(() => set((n) => n + 1), ms);
    return () => clearInterval(t);
  }, [on]);
}
const spinner = () => SPIN[Math.floor(Date.now() / 90) % SPIN.length];

// Busy is a pane title's spinner while a compile runs: label beside it,
// or "elapsed" for the compile's seconds so far.
function Busy({ label }) {
  useTick(true, 100);
  const text = label === 'elapsed' ? ((Date.now() - S.compileStarted) / 1000).toFixed(1) + 's' : label;
  return html`<span class="pane-busy warn">${spinner()}${text ? ' ' + text : ''}</span>`;
}

// compilingOver is whether a compile runs while the panes still draw the
// previous one's graph; oldness is the class of a pane drawing that
// graph: "pending" pulses amber while a compile runs, "stale" stays amber
// while the last compile failed and the graph is the last good one.
const compilingOver = () => !!(S.state && S.state.compiling && S.state.hasGraph);
const oldness = () => (compilingOver() ? 'pending' : S.state && S.state.stale && S.state.hasGraph ? 'stale' : '');

function Waiting() {
  useTick(true, 100);
  const secs = ((Date.now() - S.compileStarted) / 1000).toFixed(1);
  const st = S.state || {};
  return html`<div class="waiting">
    <div class="ramp"></div>
    <div><span class="warn">${spinner()} compiling${st.reason ? ' (' + st.reason + ')' : ''}…</span> <span class="dim">${secs}s</span></div>
  </div>`;
}

// ---- 1 actions ----

// actionsTitle is the actions pane's title. It names the file the actions
// are from only where the source pane doesn't: that pane is hidden or
// zoomed away, or shows another file (one with no action, beside which the
// list of the file before stays).
export function actionsTitle() {
  const v = S.view;
  // A file of declarations is the source pane's: the table names what it lists.
  if (v && v.externals) return 'declarations';
  const file = v ? v.file : S.lastPane && S.plainFile ? S.lastPane.file : '';
  if (!file) return 'actions';
  if (SRC.shown && !S.zoomed) {
    // While a picked action's view is on its way the source pane may have
    // its file already: the old one's name would only flash by.
    const coming = v && S.sel && v.id !== S.sel;
    if (coming || SRC.file === file) return 'actions';
  }
  return 'actions · ' + file;
}

function ActionsPane({ fill }) {
  const v = S.view, st0 = S.state;
  let body;
  if (!st0 || (!st0.hasGraph && st0.compiling)) body = html`<${Waiting} />`;
  else if (!st0.hasGraph) body = html`<div class="dim pad">no compile result — press <kbd>e</kbd> for details, <kbd>${st.saveKey}</kbd> to retry</div>`;
  else if ((!S.sel || !v) && !(S.plainFile && S.lastPane)) body = S.plainFile ? html`<${PlainNote} />` : html`<div class="dim pad">press <kbd>${st.paletteKey}</kbd> then <kbd>#</kbd> to find an action</div>`;
  else {
    // A plain file keeps the list it was opened from, with nothing picked.
    const list = v ? v.pane : S.lastPane.pane;
    const kindW = Math.max(...list.map((a) => a.kind.length)) + 1;
    body = html`<div class="actions">
      ${v && v.externals && html`<${ExternalsHost} />`}
      ${!(v && v.externals) && list.map((a) => html`<div class=${'action' + (a.id === S.sel ? ' sel' : '')} key=${a.id}
          onMouseDown=${(e) => { e.stopPropagation(); notePress(); st.clickAction(a.id); }}
          onContextMenu=${(e) => openActionMenu(e, a)}
          ref=${(el) => { if (el && a.id === S.sel) scrollNearest(el); }}>
        <div class="action-row">
          <span class="marker">${a.id === S.sel ? '▸' : ''}</span>
          <span class=${'kind ' + kindClass(a.short)} style=${'min-width:' + kindW + 'ch'}>${a.kind.toUpperCase()}</span>
          <span class="name">${a.id}</span>
          ${a.disabled && html`<span class="warn"> disabled</span>`}
        </div>
        ${a.details.map((d) => html`<div class="detail" onContextMenu=${(e) => openActionMenu(e, a, { detail: d })}><span class="dlabel">${d.label}</span>${d.dry && compilingOver()
          ? html`<span class="dvalue warn" title=${'before this compile: ' + d.value}><${Busy} label="waiting for compile…" /></span>`
          : html`<span class=${'dvalue ' + (d.tone || '')}>${d.value}</span>`}</div>`)}
      </div>`)}
      ${v && v.authFix ? st.fixHere(v.authFix) && html`<div class="pad"><${FixBox} fix=${v.authFix} run=${() => st.runFix('auth')} /></div>`
        : v && v.auth && html`<div class="warn pad">${v.auth}</div>`}
    </div>`;
  }
  return html`<${Pane} id="actions" title=${actionsTitle()} focused=${S.focus === 'actions'} cls="actions-pane" style=${sized('actions', fill)}
    busy=${compilingOver() ? 'elapsed' : null} old=${oldness()}>${body}<//>`;
}

// ---- 2 lineage ----

// LineageBody is pane 2's lineage tab: what the action reads and what reads
// it, one per row: its kind, then its project and dataset (dim) and table,
// in which a prefix or suffix shows.
function LineageBody() {
  const v = S.view;
  const rows = st.lineageRows();
  if (!S.state || !S.state.hasGraph) return S.state && S.state.compiling ? html`<${Waiting} />` : html`<div class="dim pad">no compile result</div>`;
  if (!v) return S.plainFile ? html`<${PlainNote} />` : html`<div class="dim pad">no action selected</div>`;
  return html`<div class="lineage scroll">${rows.map((r, i) => {
    if (r.header) return html`<div class="lin-header dim">${r.header}</div>`;
    if (r.none) return html`<div class="dim lin-none">  none</div>`;
    const a = r.ref, sel = i === S.lineageCursor && S.focus === 'lineage';
    return html`<div class=${'lin-row' + (sel ? ' sel' : '') + (a.external || a.unknown ? ' ext' : '')} onMouseMove=${st.cutTitle(a.id, '.lin-name')}
        onMouseDown=${(e) => { e.stopPropagation(); st.clickLineage(i, false); }}
        onDblClick=${() => st.clickLineage(i, true)}
        ref=${(el) => { if (el && sel) scrollNearest(el); }}>
      <span class="dim branch">${r.last ? '└' : '├'}</span>
      <span class=${'lin-kind kind-word ' + kindClass(a.short)}>${a.kind}</span>
      <span class="lin-name">${a.id.endsWith('.' + a.name) ? html`<span class="dim">${a.id.slice(0, -a.name.length)}</span>${a.name}` : a.id}</span>
    </div>`;
  })}</div>`;
}

// ---- 3 run ----

function Toggle({ on, k, label, flag }) {
  const box = !on ? '[ ]' : flag === 'full' ? '[!]' : '[✓]';
  return html`<button class=${'toggle toggle-' + flag + (on ? ' on' : '')} onMouseDown=${(e) => { e.stopPropagation(); e.preventDefault(); st.toggleFlag(flag); redraw(); }}>
    <span class="box">${box}</span> <kbd>${k}</kbd> ${label}</button>`;
}

function RunToggles() {
  const f = S.flags;
  return html`<span class="toggles">
    <${Toggle} on=${f.deps} k="d" label="deps" flag="deps" />
    <${Toggle} on=${f.dependents} k="D" label="dependents" flag="dependents" />
    <${Toggle} on=${f.full} k="f" label="full-refresh" flag="full" />
    ${S.caps.api && html`<${Toggle} on=${f.api} k="a" label="api" flag="api" />`}
  </span>`;
}

// GitLine says what an API run runs while api is on: origin/<branch> and
// how the checkout differs from it. A count shows what it counts on hover.
function GitLine({ verb }) {
  if (!S.flags.api) return null;
  const parts = S.git ? S.git[verb] : [{ text: (verb === 'check' ? 'checks' : 'runs') + ' the pushed branch', tone: 'dim' }];
  return html`<div class="git-line">${parts.map((p) => html`<span class=${(p.tone || '') + (p.detail ? ' has-detail' : '')}
    title=${p.detail ? p.detail.join('\n') : undefined}>${p.text}</span>`)}</div>`;
}

// commandParts splits a run's command line into [tone, text] to color.
// The texts joined are the line, so what is copied off the page is whole.
export function commandParts(line) {
  const out = [];
  let flag = '';
  for (const t of line.match(/\s+|(?:'[^']*'|"[^"]*"|\\\S|\S)+/g) || []) {
    const f = /^(--?[a-z][\w-]*)(=?)(.*)$/is.exec(t);
    if (!t.trim() || t === '$') out.push(['', t]);
    else if (f) {
      flag = f[1];
      out.push([flag === '--full-refresh' ? 'warn' : 'cl-flag', flag]);
      if (f[2]) out.push(['', '='], ['cl-val', f[3]]);
    } else if (!flag) out.push(['cl-prog', t]);
    else if (flag === '--job-prefix') out.push(['', t]); // a random id
    else if (flag === '--actions') { // project.dataset. steps back
      const cut = t.lastIndexOf('.') + 1;
      out.push(['', t.slice(0, cut)], ['cl-name', t.slice(cut)]);
    } else out.push([flag === '--select' ? 'cl-name' : 'cl-val', t]);
  }
  return out.filter(([, t]) => t);
}

const CommandLine = ({ line, cls = '' }) => html`<div class=${'dim command ' + cls}>${commandParts(line).map(([tone, t]) => (tone ? html`<span class=${tone}>${t}</span>` : t))}</div>`;

function RunPane() {
  const p = S.view && S.view.run;
  const r = S.run;
  const full = S.flags.full;
  // The focused pane prints the command under the button, so only an
  // unfocused one needs it on hover.
  const showCommand = S.focus === 'run' && p && p.command;
  let tail = null;
  if (r && r.running && r.cancelling) tail = html`<span class="warn">cancelling… ${r.api ? 'ctrl+c stops watching' : 'ctrl+c force-kills'}</span>`;
  else if (r && r.running) tail = html`<span class="warn">running… <button class="link" onMouseDown=${(e) => { e.stopPropagation(); st.cancelRun(); }}>ctrl+c cancels</button></span>`;
  else if (!S.view && S.plainFile) tail = html`<span>${S.plainFile}</span><span class="dim"> · no action in this file</span>`;
  else if (S.view && p && !p.actions.length) tail = html`<span class="dim">${p.why}</span>`;
  else if (p && p.actions.length) {
    const verb = full
      ? (S.flags.api ? '▸ full-refresh in GCP' : '▸ full-refresh')
      : (S.flags.api ? '▸ run in GCP' : '▸ run');
    tail = html`<button class=${'run-btn' + (full ? ' danger' : '')} title=${showCommand ? undefined : p.command} onMouseDown=${(e) => { e.stopPropagation(); e.preventDefault(); st.startRun(); redraw(); }}>
      <kbd>r</kbd> <span class=${full ? 'verb warn' : 'verb dim'}>${verb}</span></button>${p.defer && html`<span class="dim sep">·</span><span class="defer-prod" title="defer to prod: the run makes a proxy view at each, reading prod">${p.defer}</span>`}`;
  }
  const title = full ? html`run<span class="full-badge"> · ⚠ full-refresh</span>` : 'run';
  return html`<${Pane} id="run" title=${title} focused=${S.focus === 'run'} cls="run-pane" api=${S.flags.api}>
    <div class="run-line">
      <${RunToggles} />
      ${tail && html`<span class="dim sep">·</span>`}${tail}
    </div>
    <${GitLine} verb="run" />
    ${showCommand && html`<${CommandLine} line=${p.command} />`}
  <//>`;
}

// ---- 0 sql ----

// marksOf are the spans of a line to draw over its tokens: the search's
// matches, and with vimMode on the selection and the cursor.
export function marksOf(b, r, focused, vimEnabled = vimOn()) {
  const marks = [];
  const plain = b.text[r] || [];
  if (b.hlHits) {
    for (const hit of b.hits) {
      if (hit.row !== r) continue;
      marks.push([hit.from, hit.to, focused && r === b.row && hit.from === b.col ? 'hit-cur' : 'hit']);
    }
  }
  if (vimEnabled && b.visual) {
    const [sr, sc, er, ec] = vim.selection(b);
    if (r >= sr && r <= er) {
      let from = 0, to = plain.length;
      if (b.visual === vim.VISUAL_CHAR) { if (r === sr) from = sc; if (r === er) to = ec + 1; }
      if (to > plain.length || (r < er && b.visual === vim.VISUAL_CHAR) || !plain.length) to = plain.length + 1;
      marks.push([from, to, 'visual']);
    }
  }
  if (vimEnabled && focused && r === b.row) marks.push([b.col, b.col + 1, 'cursor']);
  return marks;
}

// codeLine draws a line's tokens with marks over them; a mark past the
// end draws a blank cell (an empty line's cursor or selection).
export function codeLine(tokens, plainLen, marks) {
  if (!marks.length) return tokens.map(([c, t]) => html`<span class=${c ? 't-' + c : ''}>${t}</span>`);
  const cuts = new Set([0]);
  for (const [a, b] of marks) { cuts.add(a); cuts.add(b); }
  const classAt = (i) => marks.filter(([a, b]) => i >= a && i < b).map((m) => m[2]).join(' ');
  const out = [];
  let pos = 0;
  for (const [c, t] of tokens) {
    const chars = Array.from(t);
    let start = 0;
    for (let i = 1; i <= chars.length; i++) {
      if (i === chars.length || cuts.has(pos + i)) {
        const piece = chars.slice(start, i).join('');
        out.push(html`<span class=${((c ? 't-' + c : '') + ' ' + classAt(pos + start)).trim()}>${piece}</span>`);
        start = i;
      }
    }
    pos += chars.length;
  }
  const end = marks.filter(([a, b]) => b > plainLen && a <= plainLen);
  if (end.length) out.push(html`<span class=${'code-eol ' + end.map((m) => m[2]).join(' ')} aria-hidden="true"></span>`);
  return out;
}

// sqlCopyText returns the plain SQL text to put on the clipboard for a copy
// event when the SQL pane's vim visual selection should supply it (keyboard
// v/V with no browser selection, or a selection extending past the virtualized
// rows), or null to let the browser copy its native selection.
export function sqlCopyText(b, sel, box, first, last, vimEnabled = vimOn()) {
  if (!vimEnabled || !b || !b.visual || !b.text.length) return null;
  const collapsed = !sel || sel.isCollapsed;
  if (collapsed) return vim.visualText(b)[0];
  const inBox = !!(box && sel.anchorNode && box.contains(sel.anchorNode) && sel.focusNode && box.contains(sel.focusNode));
  if (!inBox) return null;
  const [sr, , er] = vim.selection(b);
  if (sr < first || er >= last) return vim.visualText(b)[0];
  return null;
}

// sqlScrollTarget is the pixel scrollTop for a vim buffer offset, clamped to
// the container's maximum scrollTop so the last line stays flush at the bottom.
export function sqlScrollTarget(offset, scrollHeight, clientHeight, lh) {
  const maxTop = Math.max(scrollHeight - clientHeight, 0);
  return Math.min(Math.max(offset * lh, 0), maxTop);
}

// sqlScrollOffset maps a .sql-scroll element's pixel scrollTop back to a vim
// buffer offset. When clientHeight isn't a multiple of lh, the browser clamps
// scrollTop below (lineCount - height) * lh at the bottom; treating maxTop as
// the maximum offset keeps the cursor and visual selection on the last line.
export function sqlScrollOffset(scrollTop, scrollHeight, clientHeight, lineCount, height, lh) {
  const maxOff = Math.max(lineCount - height, 0);
  const maxTop = Math.max(scrollHeight - clientHeight, 0);
  if (maxTop > 0 && scrollTop >= maxTop - 0.5) return maxOff;
  return Math.min(Math.max(Math.round(scrollTop / lh), 0), maxOff);
}

function SQLBody() {
  const b = S.buf;
  const v = S.view;
  const lh = lineHeight();
  const focused = S.focus === 'sql';
  const vimEnabled = vimOn();
  const el = useRef(null);
  const charW = useRef(8);
  const drag = useRef(false);
  const syncedTop = useRef(null);

  useLayoutEffect(() => {
    const box = el.current;
    if (!box) return undefined;
    const measure = () => {
      const hgt = Math.max(Math.floor(box.clientHeight / lh), 1);
      if (hgt !== b.height) {
        b.height = hgt;
        if (vimOn()) vim.follow(b);
        else vim.scrollView(b, 0);
        redraw();
      }
      const probe = box.querySelector('.probe');
      if (probe) charW.current = probe.getBoundingClientRect().width / 10;
    };
    measure();
    const ro = new ResizeObserver(measure);
    ro.observe(box);
    return () => ro.disconnect();
  }, [!!v, lh]);

  useLayoutEffect(() => {
    const box = el.current;
    if (!box) return;
    const wantTop = sqlScrollTarget(b.offset, box.scrollHeight, box.clientHeight, lh);
    const prev = box.scrollTop;
    if (Math.abs(prev - wantTop) > 0.5) {
      box.scrollTop = wantTop;
      if (box.scrollTop !== prev) syncedTop.current = box.scrollTop;
    }
    const cur = vimEnabled ? box.querySelector('.cursor') : null;
    if (cur && focused) {
      const gutter = box.querySelector('.gutter');
      const gw = gutter ? gutter.getBoundingClientRect().width : 0;
      const x = cur.offsetLeft;
      if (x < box.scrollLeft + gw) box.scrollLeft = Math.max(x - gw - box.clientWidth / 2, 0);
      else if (x + cur.offsetWidth > box.scrollLeft + box.clientWidth) box.scrollLeft = x - box.clientWidth / 2;
    }
  });

  const n = b.text.length;
  const first = Math.max(b.offset - 10, 0), last = Math.min(b.offset + b.height + 10, n);
  const winRange = useRef({ first: 0, last: 0 });
  winRange.current = { first, last };

  useEffect(() => {
    const onCopy = (e) => {
      if (S.focus !== 'sql' || st.sqlTabOn() !== 'sql' || S.overlay || S.checks || S.depGraph || S.inspector) return;
      const t = e.target;
      if (t instanceof HTMLInputElement || t instanceof HTMLTextAreaElement) return;
      const sel = window.getSelection ? window.getSelection() : null;
      const text = sqlCopyText(S.buf, sel, el.current, winRange.current.first, winRange.current.last);
      if (text === null || !e.clipboardData) return;
      e.clipboardData.setData('text/plain', text);
      e.preventDefault();
    };
    document.addEventListener('copy', onCopy);
    return () => document.removeEventListener('copy', onCopy);
  }, []);

  if (!S.state || !S.state.hasGraph) {
    return S.state && S.state.compiling ? html`<${Waiting} />` : html`<div class="dim pad">no compile result — press <kbd>e</kbd> for details, <kbd>${st.saveKey}</kbd> to retry</div>`;
  }
  if (!v) return S.plainFile ? html`<${PlainNote} />` : html`<div class="dim pad">press <kbd>${st.paletteKey}</kbd> then <kbd>#</kbd> to find an action</div>`;

  const gw = String(n).length;
  const posAt = (e) => {
    const box = el.current;
    const rect = box.getBoundingClientRect();
    const gutter = box.querySelector('.gutter');
    const g = gutter ? gutter.getBoundingClientRect().width : 0;
    const row = Math.floor((e.clientY - rect.top + box.scrollTop) / lh);
    const col = Math.floor((e.clientX - rect.left + box.scrollLeft - g - 8) / charW.current);
    return [Math.min(Math.max(row, 0), n - 1), Math.max(col, 0)];
  };
  const rows = [];
  for (let r = first; r < last; r++) {
    const tokens = v.sql.lines[r] || [];
    const marks = v.sql.empty ? [] : marksOf(b, r, focused, vimEnabled);
    rows.push(html`<div class=${'code-line' + (vimEnabled && r === b.row && focused ? ' current' : '')} style=${'top:' + r * lh + 'px'} key=${r}>
      ${!v.sql.empty && html`<span class="gutter" data-line=${r + 1} aria-hidden="true" style=${'width:' + (gw + 2) + 'ch'}></span>`}
      <span class=${'code' + (v.sql.empty ? ' dim' : '')}>${codeLine(tokens, b.text[r] ? b.text[r].length : 0, marks)}</span>
    </div>`);
  }
  return html`<div class="sql-scroll" ref=${el}
      onScroll=${(e) => {
        const box = e.currentTarget;
        if (syncedTop.current !== null && Math.abs(box.scrollTop - syncedTop.current) <= 1) {
          syncedTop.current = null;
          return;
        }
        syncedTop.current = null;
        const off = sqlScrollOffset(box.scrollTop, box.scrollHeight, box.clientHeight, b.text.length, b.height, lh);
        if (off !== b.offset) { vim.scrollView(b, off - b.offset); redraw(); }
      }}
      onMouseDown=${(e) => {
        if (e.button !== 0 || v.sql.empty) return;
        const wasFocused = S.focus === 'sql';
        st.setFocus('sql');
        if (!vimOn()) {
          if (!wasFocused) redraw();
          return;
        }
        const [r, c] = posAt(e);
        b.visual = vim.VISUAL_NONE;
        vim.moveTo(b, r, c);
        drag.current = { r, c, moved: false };
        const move = (ev) => {
          const [r2, c2] = posAt(ev);
          if (!b.visual) { b.visual = vim.VISUAL_CHAR; b.vrow = drag.current.r; b.vcol = b.col; }
          vim.moveTo(b, r2, c2);
          redraw();
        };
        const up = () => { window.removeEventListener('mousemove', move); window.removeEventListener('mouseup', up); };
        window.addEventListener('mousemove', move);
        window.addEventListener('mouseup', up);
        redraw();
      }}>
    <span class="probe" aria-hidden="true">0000000000</span>
    <div class="sql-lines" style=${'height:' + n * lh + 'px'}>${rows}</div>
  </div>`;
}

function SQLSearchLine() {
  const s = S.sqlSearch;
  if (!s.typing) return null;
  return html`<div class="search-line">/<input autofocus value=${s.query} spellcheck=${false} autocomplete="off" autocapitalize="off" autocorrect="off"
    ref=${(e) => e && document.activeElement !== e && !st.pageFindHasKeys() && e.focus()}
    onInput=${(e) => st.setSQLSearchQuery(e.currentTarget.value)}
    onKeyDown=${(e) => {
      if (e.key === 'Enter') { e.preventDefault(); st.endSQLSearch(true); }
      if (e.key === 'Escape') { e.preventDefault(); st.endSQLSearch(false); }
    }} /></div>`;
}

function ColumnsBody() {
  const v = S.view;
  const c = S.cols;
  if (!v) return S.plainFile ? html`<${PlainNote} />` : html`<div class="dim pad">no action selected</div>`;
  if (v.columns.reason) return html`<div class=${'pad ' + (v.columns.failed ? 'error' : 'dim')}>${v.columns.reason}${S.caps.check && html` <button class="link" onMouseDown=${(e) => { e.preventDefault(); st.checkModel(); }}>Check (K)</button>`}</div>`;
  const fields = st.filteredColumns();
  const total = v.columns.fields.length;
  return html`<div class="columns">
    ${total > 0 && html`<div class="col-search-bar">
      <div class=${'col-search-box' + (c.name ? ' active' : '')}>
        <span class="col-search-icon" aria-hidden="true">⌕</span>
        <input class="col-search-input" value=${c.name} placeholder="Search columns by name or description… (/)" spellcheck=${false} autocomplete="off" autocapitalize="off" autocorrect="off"
          ref=${(e) => e && c.typing && c.focusType !== true && document.activeElement !== e && !st.pageFindHasKeys() && e.focus()}
          onInput=${(e) => { c.name = e.currentTarget.value; c.cursor = 0; redraw(); }}
          onFocus=${() => { c.typing = true; c.focusType = false; st.setFocus('sql'); }}
          onBlur=${() => { if (!c.focusType) c.typing = false; }}
          onKeyDown=${(e) => colFilterKey(e)} />
        ${c.name && html`<button class="col-search-clear" aria-label="Clear search" onMouseDown=${(e) => { e.preventDefault(); c.name = ''; c.cursor = 0; redraw(); }}>×</button>`}
      </div>
      <div class=${'col-search-box type-box' + (c.type ? ' active' : '')}>
        <input class="col-search-input" value=${c.type} placeholder="Type, e.g. INT64…" spellcheck=${false} autocomplete="off" autocapitalize="off" autocorrect="off"
          ref=${(e) => e && c.typing && c.focusType === true && document.activeElement !== e && !st.pageFindHasKeys() && e.focus()}
          onInput=${(e) => { c.type = e.currentTarget.value; c.cursor = 0; redraw(); }}
          onFocus=${() => { c.typing = true; c.focusType = true; st.setFocus('sql'); }}
          onBlur=${() => { if (c.focusType) c.typing = false; }}
          onKeyDown=${(e) => colFilterKey(e)} />
        ${c.type && html`<button class="col-search-clear" aria-label="Clear type filter" onMouseDown=${(e) => { e.preventDefault(); c.type = ''; c.cursor = 0; redraw(); }}>×</button>`}
      </div>
      <span class="dim col-count">${fields.length === total ? `${total} column${total === 1 ? '' : 's'}` : `${fields.length} of ${total}`}</span>
    </div>`}
    ${v.columns.note && html`<div class="dim col-note">${v.columns.note}</div>`}
    <div class="table-scroll">
      <table class="grid">
        <thead><tr><th>Column</th><th>Type</th><th>Mode</th><th>Description</th></tr></thead>
        <tbody>${fields.map((f, i) => html`<tr class=${i === c.cursor && S.focus === 'sql' ? 'sel' : ''}
            ref=${(e) => { if (e && i === c.cursor) scrollNearest(e); }}
            onMouseDown=${() => { c.cursor = i; st.setFocus('sql'); redraw(); }}>
          <td class="mono">${f.name}</td><td class="dim">${f.type}</td><td class="dim">${(f.mode || '').toUpperCase() === 'NULLABLE' ? '' : f.mode}</td>
          <td class="desc">${f.description}</td></tr>`)}</tbody>
      </table>
      ${!fields.length && html`<div class="dim pad">no column matches</div>`}
    </div>
  </div>`;
}

function colFilterKey(e) {
  const c = S.cols;
  if (e.key === 'Tab') { e.preventDefault(); c.focusType = !c.focusType; redraw(); }
  if (e.key === 'Enter' || e.key === 'Escape') {
    e.preventDefault();
    c.typing = false;
    if (e.key === 'Escape') { c.name = ''; c.type = ''; }
    e.currentTarget.blur();
    redraw();
  }
}

function SQLPane() {
  const v = S.view;
  const on = st.sqlTabOn();
  const errs = on === 'errors';
  const lin = on === 'lineage';
  const [copiedSQL, setCopiedSQL] = useState(false);
  const copyTimer = useRef(0);
  useEffect(() => () => clearTimeout(copyTimer.current), []);
  const tab = (name, label) => html`<span class=${'tab' + (on === name ? ' on' : '')}
    onMouseDown=${(e) => { e.stopPropagation(); st.pickSQLTab(name); st.setFocus(name === 'lineage' ? 'lineage' : 'sql'); redraw(); }}>${label}</span>`;
  const counts = v ? ` ↑${v.lineage.up.length} ↓${v.lineage.down.length}` : '';
  const lineageTab = tab('lineage', 'lineage' + counts);
  const title = st.hasErrors()
    ? html`${tab('errors', html`<span class="error">errors</span>`)} │ ${tab('sql', 'sql (stale)')} │ ${tab('columns', 'columns')} │ ${lineageTab}`
    : html`${tab('sql', 'sql')} │ ${tab('columns', 'columns')} │ ${lineageTab}`;
  const bits = [];
  if (errs || lin) {
    // The errors are the project's; lineage says what it is in its rows.
  } else if (v) {
    // Which action it is, the actions pane says.
    if (v.uncompiled) bits.push('not compiled');
    else if (v.sqlNote) bits.push(v.sqlNote);
    if (!S.cols.shown) { const note = vim.searchNote(S.buf); if (note) bits.push(note); }
  }
  // Which SQL an incremental table shows: its incremental run or its full
  // rebuild. The shown one is underlined like a tab; a click picks one.
  const side = (incr, label) => html`<span class=${'tab' + (S.incremental === incr ? ' on' : '')}
    onMouseDown=${(e) => { e.stopPropagation(); if (S.incremental !== incr) st.toggleIncremental(); redraw(); }}>${label}</span>`;
  const inc = v && v.hasIncremental
    ? html`<span class="variant" title="SQL for an incremental run or a full rebuild (i)"><span class="dim"> · </span>${side(true, 'incremental')}<span class="dim"> / </span>${side(false, 'full')}</span>` : null;
  const doCopySQL = () => {
    if (!st.copySQL()) return;
    setCopiedSQL(true);
    clearTimeout(copyTimer.current);
    copyTimer.current = setTimeout(() => setCopiedSQL(false), 1800);
  };
  const hasSQL = on === 'sql' && !!(v && v.sql && !v.sql.empty && v.sql.plain && v.sql.plain.length);
  const copyBtn = hasSQL && html`<span class=${'tab-btn sql-copy-btn' + (copiedSQL ? ' copied' : '')} role="button" tabindex="0" aria-label="Copy compiled SQL"
    onMouseDown=${(e) => { e.stopPropagation(); e.preventDefault(); doCopySQL(); }}
    onKeyDown=${(e) => { if (e.key === 'Enter' || e.key === ' ') { e.preventDefault(); e.stopPropagation(); doCopySQL(); } }}>${copiedSQL ? '✓ copied' : 'copy sql'}</span>`;
  return html`<${Pane} id="sql" focused=${S.focus === 'sql' || S.focus === 'lineage'} cls="sql-pane"
      busy=${compilingOver() && !errs ? '' : null} old=${errs ? '' : oldness()}
      title=${html`${title}${bits.length ? html`<span class="dim"> · ${bits.join(' · ')}</span>` : ''}${lin ? null : inc}${S.zoomed === true ? html`<span class="dim"> · zoom (esc)</span>` : ''}`}
      tabs=${copyBtn}
      note=${lin && st.lineageRows().length ? 'double-click jumps · ⌫ back' : ''}>
    ${errs ? html`<${ErrorsBody} />` : lin ? html`<${LineageBody} />` : S.cols.shown ? html`<${ColumnsBody} />` : html`<${SQLBody} />`}
    ${!errs && !lin && html`<${SQLSearchLine} />`}
  <//>`;
}

// ErrorsBody is pane 2's errors tab: the failing compile's errors by
// kind, each with the file:line that enter or a click takes pane 1 to.
function ErrorsBody() {
  const e = S.errors;
  const rows = st.errorRows();
  const box = useRef(null);
  useLayoutEffect(() => {
    const el = box.current && box.current.querySelector('.err-row.cur');
    if (el) scrollNearest(el);
  });
  if (!e) return html`<div class="dim pad">…</div>`;
  const count = e.errors.length + (e.compileErr ? 1 : 0);
  const meta = [];
  if (e.took) meta.push(e.took.toFixed(2) + 's');
  if (e.at) meta.push(new Date(e.at).toTimeString().slice(0, 8));
  const cmd = e.tool + ' compile';
  const focused = S.focus === 'sql';
  const cur = Math.min(S.errCursor, rows.length - 1);
  const pick = (i) => (ev) => { ev.stopPropagation(); st.setFocus('sql'); st.actOnErrorRow(i); redraw(); };
  return html`<div class="errs scroll" ref=${box}>
    <div class="errs-head"><span class="error">✗ ${e.tool} compile failed</span><span class="dim"> · ${count} error${count === 1 ? '' : 's'}</span></div>
    ${(meta.length || e.bin) && html`<div class="dim errs-meta">${meta.join(' · ')}${e.bin ? html`${meta.length ? ' · ' : ''}via <span class="mono">${e.bin}</span>` : ''}</div>`}
    ${rows.map((r, i) => {
      const cls = 'err-row' + (i === cur ? ' cur' : '') + (i === cur && focused ? ' focused' : '');
      if (r.fix) return html`<div class=${cls + ' err-fix'} onMouseDown=${pick(i)}><${FixBox} fix=${r.fix} run=${() => st.runFix()} /></div>`;
      if (r.group) {
        const open = !!S.errOpen[r.group.kind];
        return html`<div class=${cls + ' err-group'} onMouseDown=${pick(i)}>
          <span class="caret">${open ? '▾' : '▸'}</span> ${r.group.title} <span class="err-count">${r.group.list.length}</span></div>`;
      }
      const x = r.err;
      const [first, ...rest] = x.message.split('\n');
      const more = x.snippet || rest.join('\n').trim();
      const where = x.file ? x.file + (x.line ? ':' + x.line : '') : '';
      return html`<div class=${cls + ' err-item'} onMouseDown=${pick(i)}>
        <div class="err-msg">${first}</div>
        ${more && html`<pre class="err-snippet">${more}</pre>`}
        ${where && html`<div class="err-where"><span class="link">${where}</span></div>`}
      </div>`;
    })}
    <div class="dim errs-hint">run <code>${cmd}</code><button class="log-copy"
      onMouseDown=${(ev) => { ev.stopPropagation(); ev.preventDefault(); st.copy(cmd, 'copied the command'); }}>copy</button> in a terminal for the full output</div>
  </div>`;
}

// ownKeys keeps a button's own keys, and tab, from the panes' key handler.
export const ownKeys = (e) => { if (e.key === 'Enter' || e.key === ' ' || e.key === 'Tab') e.stopPropagation(); };

// FixBox is a command that may fix a failed compile or run, which run
// types into the terminal tab: drawn to be seen, in the errors tab and
// the log.
function FixBox({ fix, run }) {
  const act = (f) => (ev) => { ev.stopPropagation(); ev.preventDefault(); f(); redraw(); };
  return html`<div class="fix-box">
    <div class="fix-head">⚑ fix</div>
    <div class="fix-why">${fix.why}</div>
    ${fix.command && html`<div class="fix-cmd"><span class="dim">$ </span>${fix.command}</div>`}
    ${fix.note && html`<div class="fix-note dim">${fix.note}</div>`}
    ${fix.command && html`<div class="fix-actions">
      ${S.caps.terminal && !fix.noRun && html`<button class="fix-run" onMouseDown=${act(run)}>▸ run in terminal</button>`}
      <button class="fix-copy" onMouseDown=${act(() => st.copy(fix.command, 'copied the command'))}>copy</button>
    </div>`}
  </div>`;
}

// ---- 5 source ----

// SourceBox holds the source pane's editor, which outlives it.
function SourceBox() {
  const box = useRef(null);
  useLayoutEffect(() => {
    const ed = sourceEditorDOM();
    box.current.appendChild(ed.box);
    ed.view.requestMeasure();
    if (SRC.editing && !S.overlay && !st.pageFindHasKeys()) ed.focus();
    return () => { if (ed.box.parentNode === box.current) box.current.removeChild(ed.box); };
  }, []);
  return html`<div class="src-box" ref=${box}></div>`;
}

// ImageHost draws an image file in the source pane; its module loads with
// the first image file, outside the first load.
let imageView = null, imageLoading = null;
function ImageHost({ v }) {
  if (!imageView && !imageLoading) {
    imageLoading = import('./image-view.js').then((m) => { imageView = m.ImagePreview; redraw(); });
    imageLoading.catch((e) => { imageLoading = null; st.say(e.message); });
  }
  return imageView ? html`<${imageView} v=${v} />` : html`<div class="src-msg dim">loading…</div>`;
}

// SetupHost draws the setup list; its module loads only for a computer
// whose setup is unfinished, outside the first load.
let setupView = null, setupLoading = null;
function SetupHost() {
  if (!setupView && !setupLoading) {
    setupLoading = import('./setup-view.js').then((m) => { setupView = m.SetupList; redraw(); });
    setupLoading.catch((e) => { setupLoading = null; st.say(e.message); });
  }
  return setupView && html`<${setupView} />`;
}

const SRC = src.SRC;

function SourcePane() {
  const v = S.view;
  const bits = [];
  if (SRC.file) bits.push(SRC.deleted ? html`<span class="src-deleted-name">${SRC.file}</span>` : SRC.file);
  let msg = '';
  if (!v && !S.plainFile && !S.openingFile && !SRC.file) msg = st.plainFolder() ? 'no file open' : 'no action selected';
  else if (v && !v.file) msg = 'this action has no file of its own';
  else if (SRC.error) msg = SRC.error;
  else if (SRC.loading && !SRC.view) msg = 'loading…';
  // Source Control's difference (ADR 0007): the editor, when it shows the
  // file on disk, is its right side.
  const d = scm.diffNow();
  const img = !d && src.showingImage();
  const svgSource = !!(SRC.view && SRC.view.image && SRC.view.image.source && SRC.imageSource && !d);
  const canRecreate = SRC.view && !SRC.view.readOnly && (!SRC.view.image || SRC.view.image.source);
  const state = [];
  if (SRC.saving) state.push(html`<span class="dim">saving…</span>`);
  else if (SRC.dirty) state.push(html`<span class="warn">unsaved</span>`);
  if (SRC.deleted) state.push(html`<span class="error">deleted${src.autosaveMs() ? ' · autosave paused' : ''}</span>`);
  else if (SRC.stale) state.push(html`<span class="error">changed on disk${src.autosaveMs() ? ' · autosave paused' : ''}</span>`);
  if (!img && SRC.view && SRC.view.readOnly) state.push(html`<span class="dim">read-only: ${SRC.view.readOnly}</span>`);
  if (S.zoomed && S.focus === 'source') state.push(html`<span class="dim">zoom (esc)</span>`);
  // The file's path alone names the pane; autosave on says nothing.
  const parts = [...bits, ...state];
  const title = html`${parts.map((x, i) => html`${i ? html`<span class="dim"> · </span>` : ''}${x}`)}`;
  const w = st.paneSize('source');
  // With pane 2 hidden, the source pane is all the width there is.
  const style = w && !S.zoomed && st.rightShown() ? `flex:0 0 ${w}%` : '';
  // The source is the file itself, never old, so it has no compile
  // spinner: the panes that draw the graph do, and the status line.
  return html`<${Pane} id="source" num="1" focused=${S.focus === 'source'} cls=${'source-pane' + (SRC.editing ? ' editing' : '') + (d ? ' diffing' : '') + (SRC.deleted ? ' deleted' : '')} style=${style} title=${title}>
    ${SRC.deleted && !d && html`<div class="src-deleted-bar" role="status">
      <span class="src-deleted-msg"><span class="error">⚠</span> Deleted from disk — no longer in the file system</span>
      <span class="spacer"></span>
      ${canRecreate && html`<button class="src-bar-btn" title="write the editor’s text back to disk"
        onMouseDown=${(ev) => { ev.preventDefault(); ev.stopPropagation(); src.recreateDeleted(); }}>recreate</button>`}
      <button class="src-bar-btn"
        onMouseDown=${(ev) => { ev.preventDefault(); ev.stopPropagation(); src.closeDeleted(); }}>${SRC.dirty ? 'discard & close' : 'close'}</button>
    </div>`}
    ${svgSource && html`<div class="src-img-bar">
      <span class="src-img-meta">SVG source</span>
      <span class="spacer"></span>
      <button class="src-bar-btn"
        onMouseDown=${(ev) => { ev.preventDefault(); ev.stopPropagation(); src.toggleImageSource(); }}>preview</button>
    </div>`}
    ${d ? html`<${DiffHost} d=${d}><${SourceBox} /><//>` : img ? html`<${ImageHost} v=${SRC.view} />` : html`<${SourceBox} />`}
    ${msg && !d && !img && html`<div class="src-msg dim">${msg}</div>`}
  <//>`;
}

// marked is a difference row's text, its differing characters tinted as
// the git peek tints them.
function marked(r) {
  if (!r.marks.length) return r.text;
  const cls = r.op === '-' ? 'cm-peek-gone' : 'cm-peek-new';
  const out = [];
  let at = 0;
  for (const [from, to] of r.marks) {
    if (from > at) out.push(r.text.slice(at, from));
    out.push(html`<span class=${cls}>${r.text.slice(from, to)}</span>`);
    at = to;
  }
  if (at < r.text.length) out.push(r.text.slice(at));
  return out;
}

// SourceConflict is a refused save: the file changed or was deleted on
// disk since the pane loaded it.
function SourceConflict() {
  const c = SRC.conflict;
  if (!c) return null;
  if (c.deleted) {
    const keys = [['w', 'recreate file'], ['c', SRC.dirty ? 'discard & close' : 'close file'], ['esc', 'keep editing']];
    return html`<${Modal} title=${'⚠ ' + c.file + ' was deleted from disk'} cls="confirm amber" onClose=${() => { src.conflictCancel(); }}>
      <p class="warn">This file is no longer in the file system. Saving will recreate it with the editor’s text.</p>
      <div class="buttons">${keys.map(([k, d]) => html`<button class=${k === 'w' ? 'run-btn' : k === 'c' ? 'run-btn danger' : 'plain'}
        onClick=${() => { src.conflictKey(k); redraw(); }}><kbd>${k}</kbd> ${d}</button>`)}</div>
    <//>`;
  }
  let diff = null;
  if (SRC.diffing) {
    const ed = sourceEditorDOM();
    const rows = src.diffRows(c.text, ed.doc());
    diff = rows.length
      ? html`<pre class="src-diff">${rows.map((r) => (r ? html`<div class=${r.op === '-' ? 'del' : r.op === '+' ? 'add' : ''}>${r.op} ${marked(r)}</div>` : html`<div class="dim">⋯</div>`))}</pre>`
      : html`<p class="dim">no difference: the file on disk is your text</p>`;
  }
  const keys = [['r', 'reload: drop your changes'], ['o', 'overwrite with yours'], ['d', SRC.diffing ? 'hide the difference' : 'show the difference'], ['esc', 'keep editing']];
  return html`<${Modal} title=${'⚠ ' + c.file + ' changed on disk'} cls="confirm amber" wide=${SRC.diffing} onClose=${() => { src.conflictCancel(); }}>
    <p class="warn">Another program changed this file after the pane loaded it. Saving now would lose that change.</p>
    ${SRC.diffing && html`<p class="dim"><span class="del">- on disk only</span> · <span class="add">+ yours only</span></p>`}
    ${diff}
    <div class="buttons">${keys.map(([k, d]) => html`<button class=${k === 'o' ? 'run-btn danger' : k === 'r' ? 'run-btn' : 'plain'}
      onClick=${() => { src.conflictKey(k); redraw(); }}><kbd>${k}</kbd> ${d}</button>`)}</div>
  <//>`;
}

// ---- 4 log ----

function JobsTable({ jobs, cursorOn }) {
  // A run that has not reported yet is loading, not empty: a workflow being
  // watched takes a few seconds to read.
  const loading = !!(S.run && S.run.running && (S.run.ran || S.run.seq));
  useTick(loading, 100);
  if (loading && (!jobs || !jobs.rows.length)) {
    const what = S.run.watching ? 'reading the workflow' : S.run.api ? 'waiting for Dataform' : 'waiting for the first job';
    return html`<div class="waiting"><div class="ramp"></div><div><span class="warn">${spinner()} ${what}…</span></div></div>`;
  }
  if (!jobs) return html`<div class="dim pad">no BigQuery jobs: nothing has been run here</div>`;
  if (!jobs.rows.length) return html`<div class="dim pad">no BigQuery jobs yet: each is listed as it starts</div>`;
  const rows = st.jobsRows(jobs);
  const failures = jobs.rows.some((r) => r.failure);
  const sort = S.jobsSort;
  const hit = S.jobsQuery.trim().toLowerCase().split(/\s+/)[0];
  const head = (c) => html`<th class=${(c.num ? 'num ' : '') + 'sortable' + (sort.col === c.id ? ' sorted' : '')}
      title=${'sort by ' + c.label.toLowerCase() + ' (S goes round the columns)'}
      onMouseDown=${(e) => { e.preventDefault(); st.setFocus('log'); st.sortJobsBy(c.id); redraw(); }}>${c.label}${sort.col === c.id ? (sort.desc ? ' ▼' : ' ▲') : ''}</th>`;
  return html`<div class="jobs-view">
    <${JobsBar} jobs=${jobs} shown=${rows.length} />
    <div class="table-scroll"><table class="grid jobs">
      <thead><tr>${st.JOB_COLS.map(head)}${failures && html`<th>Failure</th>`}</tr></thead>
      <tbody>${rows.map((r, i) => html`<tr class=${cursorOn && i === S.jobsCursor ? 'sel' : ''}
          ref=${(e) => { if (e && cursorOn && i === S.jobsCursor) scrollNearest(e); }}
          onMouseDown=${() => { S.jobsCursor = i; redraw(); }}
          onDblClick=${() => r.jobUrl && st.openLink(r.jobUrl)}>
        <td class="mono">${mark(r.target, hit)}</td><td class=${stateTone(r.state)}>${r.state}</td><td class="num">${r.duration}</td><td class="num">${r.slot}</td>
        <td class="num">${r.billed}</td><td class="num">${r.cost}</td>${failures && html`<td class="error">${r.failure}</td>`}</tr>`)}</tbody>
    </table>
    ${!rows.length && html`<div class="dim pad">no job matches “${S.jobsQuery}”: esc clears the search</div>`}</div>
  </div>`;
}

// JobsBar is over the jobs table: its search, how far the run has got
// and what its jobs have cost so far.
function JobsBar({ jobs, shown }) {
  const s = jobs.summary;
  const t = jobs.total;
  const n = jobs.rows.length;
  const typing = S.jobsTyping;
  const leave = (el, clear) => { if (clear) st.setJobsQuery(''); S.jobsTyping = false; el.blur(); redraw(); };
  let progress = null;
  if (s && s.actions) {
    const done = s.succeeded + s.failed + s.skipped;
    const seg = (k, cls) => k > 0 && html`<span class=${cls} style=${{ width: (100 * k) / s.actions + '%' }}></span>`;
    const part = (k, cls, label) => k > 0 && html`<span class=${cls}>${label}</span>`;
    progress = html`<span class="jobs-progress">
        ${seg(s.succeeded, 'ok')}${seg(s.failed, 'bad')}${seg(s.skipped, 'skip')}${seg(s.running, 'run')}</span>
      <span class="jobs-done"><b>${done}</b>/${s.actions} done</span>
      ${part(s.running, 'warn', `▶ ${s.running} running`)}${part(s.pending, 'dim', `· ${s.pending} pending`)}
      ${part(s.failed, 'error', `✗ ${s.failed} failed`)}${part(s.skipped, 'dim', `– ${s.skipped} skipped`)}`;
  }
  const stat = (label, v, cls = '') => v && html`<span class="jobs-stat"><span class="dim">${label}</span> <span class=${cls}>${v}</span></span>`;
  const jobsN = t.target.match(/\((\d+) BigQuery job/);
  return html`<div class="col-search-bar jobs-bar">
    <div class=${'col-search-box' + (S.jobsQuery ? ' active' : '')}>
      <span class="col-search-icon" aria-hidden="true">⌕</span>
      <input class="col-search-input" value=${S.jobsQuery} placeholder="Search jobs… (/)" title="Search by target, state or failure" spellcheck=${false} autocomplete="off" autocapitalize="off" autocorrect="off"
        ref=${(e) => e && typing && document.activeElement !== e && !st.pageFindHasKeys() && e.focus()}
        onInput=${(e) => { st.setJobsQuery(e.currentTarget.value); redraw(); }}
        onFocus=${() => { if (!S.jobsTyping) { S.jobsTyping = true; st.setFocus('log'); redraw(); } }}
        onBlur=${() => { if (S.jobsTyping) { S.jobsTyping = false; redraw(); } }}
        onKeyDown=${(e) => {
          if (e.key === 'Escape') { e.preventDefault(); leave(e.currentTarget, true); }
          else if (e.key === 'Enter' || e.key === 'ArrowDown') { e.preventDefault(); leave(e.currentTarget, false); }
        }} />
      ${S.jobsQuery && html`<button class="col-search-clear" aria-label="Clear search" onMouseDown=${(e) => { e.preventDefault(); st.setJobsQuery(''); redraw(); }}>×</button>`}
    </div>
    ${shown !== n && html`<span class="dim col-count">${shown} of ${n}</span>`}
    <div class="jobs-summary">
      ${progress}
      ${stat('elapsed', s && s.elapsed)}
      ${stat('jobs', jobsN && jobsN[1])}
      ${stat('slot', t.slot)}
      ${stat('billed', t.billed)}
      ${stat('est.', t.cost, 'jobs-cost')}
      ${s && s.reading > 0 && S.run && S.run.running && html`<span class="jobs-stat warn">${spinner()} reading ${s.reading} job cost${s.reading === 1 ? '' : 's'}…</span>`}
    </div>
  </div>`;
}

const stateTone = (s) => (s.startsWith('✓') ? 'ok' : s.startsWith('✗') ? 'error' : s.startsWith('▶') ? 'warn' : 'dim');

function LogLines() {
  const r = S.run;
  const el = useRef(null);
  useLayoutEffect(() => {
    const box = el.current;
    if (box && S.logFollow) box.scrollTop = box.scrollHeight;
  });
  if (!r || !r.seq) return html`<div class="dim pad">no log yet: r runs the selected action</div>`;
  return html`<div class="log-scroll" ref=${el}
      onScroll=${(e) => { const b = e.currentTarget; S.logFollow = b.scrollTop + b.clientHeight >= b.scrollHeight - 2; }}>
    ${r.lines.map((l) => l.fix ? html`<${FixBox} fix=${l.fix} run=${() => st.runFix(true)} />` : html`<div class=${'log-line ' + (l.tone || '')}>${logText(l)}${l.copy && html` <button class="log-copy" title=${l.copy}
        onMouseDown=${(e) => { e.stopPropagation(); e.preventDefault(); st.copy(l.copy, 'copied the command'); }}>copy</button>`}</div>`)}
  </div>`;
}

// logText is a log line's text, in the tool's colours when it had any.
function logText(l) {
  if (!l.spans) return l.text || ' ';
  return l.spans.map((s) => (s.c ? html`<span class=${s.c}>${s.t}</span>` : s.t));
}

function HistoryList() {
  const hv = S.history;
  if (hv.err) return html`<div class="error pad">could not read the kept runs: ${hv.err}</div>`;
  if (!hv.rows.length) return html`<div class="dim pad">no runs kept yet: the runs xf starts here are listed</div>`;
  return html`<div class="table-scroll"><table class="grid">
    <thead><tr><th>When</th><th>Via</th><th class="num">Jobs</th><th>State</th><th class="num">Duration</th><th class="num">Billed</th><th class="num">Est. cost</th><th>Command</th></tr></thead>
    <tbody>${hv.rows.map((r, i) => html`<tr class=${i === S.historyCursor && S.focus === 'log' ? 'sel' : ''}
        ref=${(e) => { if (e && i === S.historyCursor) scrollNearest(e); }}
        onMouseDown=${() => { S.historyCursor = i; redraw(); }} onDblClick=${() => st.openKept(r)}>
      <td>${r.when}</td><td>${r.via}</td><td class="num">${r.jobs}</td><td class=${stateTone(r.state)}>${r.state}</td>
      <td class="num">${r.duration}</td><td class="num">${r.billed}</td><td class="num">${r.cost}</td><td class="dim mono cmd" title=${r.deferred ? 'read from prod:\n' + r.deferred.join('\n') : undefined}>${r.deferred && html`<span class="defer-prod">→ ${r.deferred.length} from prod · </span>`}${r.command}</td></tr>`)}</tbody>
  </table></div>`;
}

// TermBody is the terminal tab's box, which terminal.js fills with the
// shell shown: it loads the first time the tab shows, once the list of
// shells has come.
export function TermBody({ focused }) {
  const box = useRef(null);
  useEffect(() => {
    const el = box.current;
    const mount = () => import('./terminal.js').then((m) => m.mountTerm(el, focused, st.activeTerm()));
    if (S.terms.length) mount();
    else st.loadTerms().then(mount, (e) => { st.say('terminal: ' + e.message); redraw(); });
  });
  return html`<div class="term-box" ref=${box}></div>`;
}

// termTabs are the terminal's tabs in the log pane's title: one for each
// shell, named after the command running in it, else its shell (zsh),
// and numbered where two share a name (termLabel), × on the one shown,
// and + for another.
// With page ('checks' or 'settings') they are that page's terminal's.
function termTabs(page) {
  const shown = page || S.logTab === 'term' ? st.activeTerm() : -1;
  const pick = (id) => (e) => {
    e.stopPropagation();
    S.termId = id;
    if (page) S[page + 'TermFocus'] = true; else { S.logTab = 'term'; st.setFocus('log'); }
    redraw();
  };
  const act = (f) => (e) => { e.stopPropagation(); e.preventDefault(); f(); };
  const ids = S.terms.length ? S.terms : [0];
  const out = [];
  ids.forEach((id, i) => {
    if (i) out.push(' │ ');
    const on = id === shown || (!S.terms.length && (page || S.logTab === 'term'));
    out.push(html`<span class=${'tab' + (on ? ' on' : '')} title=${'terminal ' + (i + 1)} onMouseDown=${pick(id)}>${st.termLabel(id)}</span>`);
    if (on && S.terms.length) out.push(html`<span class="tab-btn" title=${'close this terminal (' + st.termCloseLabel + ' in it)'} onMouseDown=${act(() => st.closeTerm(id))}>×</span>`);
  });
  out.push(html`<span class="tab-btn" title="new terminal (ctrl+shift+\`)" onMouseDown=${act(st.newTerm)}>+</span>`);
  return out;
}

// panelPosBtn is the title bar's button that moves the panel between bottom
// and right, matching VS Code's panel position toggle.
function panelPosBtn(hidden) {
  if (hidden) return null;
  const right = st.panelRight();
  const tip = right ? 'Move panel to bottom' : 'Move panel to right';
  return html`<span class="tab-btn panel-pos-btn" role="button" title=${tip} aria-label=${tip}
    onMouseDown=${(e) => { e.stopPropagation(); e.preventDefault(); st.togglePanelPosition(); }}>
    <svg viewBox="0 0 16 16" width="12" height="12" aria-hidden="true">
      <rect x="1.5" y="2.5" width="13" height="11" rx="1.5" fill="none" stroke="currentColor" stroke-width="1.3" />
      ${right
        ? html`<rect x="2" y="9.5" width="12" height="3.5" fill="currentColor" opacity="0.8" />`
        : html`<rect x="10" y="3" width="4" height="10" fill="currentColor" opacity="0.8" />`}
    </svg></span>`;
}

// dockHandle hides and shows the preview panel (pane 2), as rightKey
// does, so a mouse finds it: a chevron on the seam between the source pane
// and the panel while it shows, and a slim strip at the right edge while
// it is hidden. Its title names the panel and the key; it says nothing
// itself, to keep the hidden panel's strip narrow.
export function dockHandle(on) {
  const tip = (on ? 'Hide' : 'Show') + ' preview panel (' + st.rightKey() + ')';
  const chevron = html`<svg viewBox="0 0 16 16" width="10" height="10" aria-hidden="true" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round">
    <path d=${on ? 'm6 3 5 5-5 5' : 'm10 3-5 5 5 5'} /></svg>`;
  return html`<button class=${on ? 'dock-handle' : 'dock-edge'} title=${tip} aria-label=${tip}
    onDblClick=${(e) => e.stopPropagation()}
    onMouseDown=${(e) => { e.stopPropagation(); e.preventDefault(); if (e.button === 0) { st.toggleRight(); redraw(); } }}>${chevron}</button>`;
}

function LogPane() {
  const r = S.run;
  const focused = S.focus === 'log';
  const tabs = S.caps.history;
  const termTab = S.caps.terminal;
  const previewTab = S.caps.scratch;
  let title = 'log', body;
  const jobs = st.jobsShown();
  if (st.plainFolder()) title = termTab ? termTabs() : 'log';
  else if (tabs || termTab || previewTab) {
    const n = jobs ? jobs.rows.length : 0;
    const tab = (id, label) => html`<span class=${'tab' + (S.logTab === id ? ' on' : '')}
      onMouseDown=${(e) => { e.stopPropagation(); S.logTab = id; st.setFocus('log'); if (id === 'history') st.get('/api/history').then((hv) => { S.history = hv; redraw(); }); redraw(); }}>${label}</span>`;
    title = tabs ? html`${tab('log', 'log')} │ ${tab('jobs', n ? `jobs (${n})` : 'jobs')} │ ${tab('history', 'history')}` : tab('log', 'log');
    if (previewTab) title = html`${title} │ ${tab('preview', 'preview')}`;
    if (termTab) title = html`${title} │ ${termTabs()}`;
  }
  let rest = '';
  if (S.logTab === 'preview' && previewTab) {
    rest = previewTitle();
    body = html`<${PreviewBody} />`;
  } else if (S.logTab === 'term' && termTab) {
    // An overlay (the palette, say) keeps the keys while it is open.
    body = html`<${TermBody} focused=${focused && !S.overlay} />`;
  } else if (S.logTab === 'history' && tabs) {
    if (S.historyOpen && S.historyJobs) {
      rest = S.historyJobs.title;
      body = html`<${JobsTable} jobs=${S.historyJobs} cursorOn=${focused} />`;
    } else body = html`<${HistoryList} />`;
  } else if (S.logTab === 'jobs' && tabs) {
    if (!(r && r.ran) && S.history.last) rest = 'last run · ' + S.history.last.title;
    body = html`<${JobsTable} jobs=${jobs} cursorOn=${focused} />`;
  } else {
    body = html`<${LogLines} />`;
  }
  if (!rest && r && r.seq && S.logTab !== 'history' && S.logTab !== 'term' && S.logTab !== 'preview') {
    rest = [r.label, r.title].filter(Boolean).join(' · ');
    if (r.running) rest += r.cancelling ? (r.api ? ' · ctrl+c stops watching' : ' · ctrl+c force-kills') : ' · ctrl+c cancels';
  }
  // The workflow invocation of the run shown, as u opens it: the kept
  // run's in the history, else the run's (the last run's on the jobs tab
  // before one has run here).
  let runURL = '';
  if (S.logTab === 'history') runURL = S.historyOpen && S.historyJobs ? S.historyJobs.url : '';
  else if (S.logTab === 'log' || S.logTab === 'jobs') runURL = (r && r.url) || (S.logTab === 'jobs' && jobs && jobs.url) || '';
  const runLink = runURL && html`<span class="tab-btn run-link" role="link" title="Open the workflow invocation in the Cloud console (u)"
    onMouseDown=${(e) => { e.stopPropagation(); e.preventDefault(); st.openURL(runURL, 'the workflow invocation'); redraw(); }}>workflow ↗</span>`;
  const logRight = st.panelRight();
  return html`<${Pane} id="log" focused=${focused} cls="log-pane" style=${logRight ? sizedRight('logRight', S.zoomed) : sized('log', S.zoomed)}
      title=${html`${title}${rest ? html`<span class="dim"> · ${rest}</span>` : ''}`}
      tabs=${html`${runLink}${panelPosBtn(S.zoomed)}`}>${body}<//>`;
}

// ---- the status line and the footer ----

function StatusLine() {
  const s = S.state;
  const b = S.boot;
  useTick((s && s.compiling) || !!scm.G.busy, 100);
  const parts = [];
  if (b.target) parts.push('target ' + b.target);
  const folder = st.plainFolder(); // nothing compiles there
  if (s && s.hasGraph && !folder) {
    parts.push(s.actions + ' actions');
    if (s.coreVersion) parts.push((b.backend === 'dbt' ? 'dbt ' : 'core ') + s.coreVersion);
  }
  if (s && s.compiledAt && !folder) {
    const t = new Date(s.compiledAt);
    parts.push(`compiled ${t.toTimeString().slice(0, 8)} (${s.took.toFixed(1)}s)${s.saved ? ', saved' : ''}`);
  }
  let state;
  if (folder) state = '';
  else if (!s || s.compiling) {
    state = html`${s && s.outdated ? html`<span class="warn">outdated · </span>` : ''}<span class="warn">${spinner()} compiling…${s && (s.reason || s.outdated) ? ' (' + (s.reason || s.outdated) + ')' : ''}</span>`;
  } else if (s.errors > 0) {
    state = html`${s.stale ? html`<span class="warn">stale · </span>` : ''}<button class="link error" onClick=${() => { st.showErrorsOrSay(); redraw(); }}>✗ ${s.errors} compile error${s.errors === 1 ? '' : 's'} (e)</button>`;
  } else {
    state = html`<span class="ok">idle</span>${s.dryRunErrors > 0 ? html` · <button class="link error" onClick=${() => st.openErrors()}>✗ ${s.dryRunErrors} dry run error${s.dryRunErrors === 1 ? '' : 's'} (e)</button>` : ''}${s.warnings > 0 ? html` · <button class="link warn" onClick=${() => st.openErrors()}>⚠ ${s.warnings} warning${s.warnings === 1 ? '' : 's'} (e)</button>` : ''}${FileDryRun()}`;
  }
  const r = S.run;
  return html`<div class="status">
    <span class="badge">${b.backend.toUpperCase()}</span>
    <${ProjectButton} />${(!folder || (S.branch && S.branch.length > 0)) && html`<span class="dim"> · </span>`}<${BranchIndicator} /><span class="dim status-parts" onMouseMove=${st.cutTitle(parts.join(' · '))}>${parts.map((p) => p + ' · ').join('')}</span>${state}
    ${r && r.running && html`<span class="dim"> · </span><span class="warn">▶ running ${r.short}${r.api ? ' in GCP' : ''} (ctrl+c cancels)</span>`}
    ${scm.busyShown() && html`<span class="dim"> · </span><span class="warn git-busy" title="Source Control's ✕ (ctrl+g) stops it">${spinner()} git: ${scm.busyShown()}…</span>`}
    <span class="spacer"></span>
    ${S.leftovers.length > 0 && html`<button class="link warn" title=${'Still running with no window:\n' + S.leftovers.map((l) => st.leftWords(l) + ', closed ' + l.closed).join('\n') + '\nClick to open or stop'}
      onClick=${() => { st.openProjects(); redraw(); }}>${S.leftovers.length} left running</button>`}
    ${!S.connected && html`<span class="error">● reconnecting to xf web…</span>`}
    ${S.caps.follow && html`<span class=${'follow-ind ' + (!S.following || st.followWaits() ? 'warn' : 'dim')}>${!S.following ? 'follow paused (F)' : st.followWaits() ? 'follow waits: unsaved source' : 'following editor'}</span>`}
    ${S.caps.defer && html`<${DeferIndicator} />`}${st.hooks.pythonIndicator && st.hooks.pythonIndicator()}<${WindowsPill} /><${ThemeButton} />
  </div>`;
}

// DeferIndicator is the status line's defer to prod switch: a click turns
// it on or off for every client of the project's engine.
function DeferIndicator() {
  const s = S.state;
  const on = !!(s && s.defer);
  const err = s && s.deferError;
  const title = on
    ? 'Defer to prod is on: upstream tables not built in dev are read from prod in dry runs and runs.' + (err ? '\nNot applied: ' + err : '') + '\nClick to turn it off.'
    : 'Defer to prod is off: click to read upstream tables not built in dev from prod.';
  return html`<button class=${'link defer-ind ' + (on ? (err ? 'warn' : 'defer-prod') : 'dim')} title=${title}
    onClick=${() => st.toggleDefer()}>${on ? (err ? '⚠ defer to prod' : '→ defer to prod') : 'defer off'}</button>`;
}

// FileDryRun is the status line's failed dry run of the file the page
// shows: "this file: Not found: Table …", cut short when narrow, the
// action and whole message on hover.
function FileDryRun() {
  const f = src.fileDryRun();
  if (!f) return null;
  const more = f.count > 1 ? ` (+${f.count - 1} more in this file)` : '';
  const title = f.name + (f.label ? ' (' + f.label + ')' : '') + ': ' + f.msg + more + '\ne lists them all';
  return html`<span class="dim"> · this file: </span><button class="link error file-dry" title=${title}
    onClick=${() => st.openErrors()}>${f.msg}${more}</button>`;
}

// ProjectButton is the status line's project, which opens the projects
// to switch to: "finance (+2)" with two others open, lit while one of
// them runs.
export function ProjectButton() {
  const others = S.open.filter((o) => o.key !== S.key);
  const running = others.filter((o) => o.running);
  const title = 'Switch or add a project (' + (st.onMac ? '⇧⌘p' : 'ctrl+shift+p') + ' › Project: switch or add)' +
    (others.length ? '\nalso open: ' + others.map((o) => o.name + (o.running ? ' (running)' : '')).join(', ') : '');
  return html`<button class=${'link proj-btn' + (running.length ? ' warn' : ' dim')} title=${title} onClick=${() => { st.openProjects(); redraw(); }}>${S.boot.name}${others.length ? ` (+${others.length})` : ''}${running.length ? ' ▶' : ''}</button>`;
}

// BranchIndicator is the status line's branch: "⎇ main ●3 ↑2 ↓1", whose
// hover lists the files and commits it counts. A click opens B.
function BranchIndicator() {
  const parts = S.branch;
  if (!parts || !parts.length) return null;
  const detail = parts.flatMap((p) => p.detail || []);
  const title = [...detail, (detail.length ? '\n' : '') + 'B switches branch'].join('\n');
  return html`<button class="link branch-ind" title=${title} onClick=${() => st.openBranches()}>${parts.map((p) =>
    html`<span class=${p.tone || ''}>${p.text}</span>`)}</button>${S.caps.changed && html`<button class="link base-ind dim"
    title="R, I and C compare with this branch · click to change it" onClick=${() => { st.openBase(); redraw(); }}> vs ${S.boot.defaultBranch}</button>`}${!st.plainFolder() && html`<span class="dim"> · </span>`}<${ForgePill} last=${st.plainFolder()} />`;
}

// Keys is a bar of keys and what they do. A tap on a key presses it, for
// a phone, which has no keyboard but the one that types into a box; onPress
// takes it in place of handleKey, the focus left where it is.
export function Keys({ list, onPress }) {
  return html`<span class="keys">${list.map(([k, d]) => html`<span class="key">${chipKeys(k).map((c, i) => html`${i ? '/' : ''}<kbd
    class=${c.seq ? 'tap' : ''} onMouseDown=${onPress && ((e) => e.preventDefault())} onClick=${c.seq && ((e) => { e.preventDefault(); if (onPress) c.seq.forEach(onPress); else press(c.seq); })}>${c.label}</kbd>`)} ${d}</span>`)}</span>`;
}

const keyAlias = { '⌫': 'backspace', '↑': 'up', '↓': 'down', '←': 'left', '→': 'right', del: 'Delete' };

// chipKeys splits a key's label into the keys it names, each with the
// presses it is: "j/k" is j or k, "hjkl" h, j, k or l, "yy" y twice.
// ctrl+c, which quits xf web, is not pressed by a tap.
function chipKeys(label) {
  const parts = label === '/' ? ['/'] : label.includes('/') ? label.split('/') : label === 'hjkl' ? [...label] : [label];
  return parts.map((p) => {
    p = p.trim();
    if (p === st.paletteKey) return { label: p, seq: ['palette'] };
    if (!p || p === 'click' || p === 'ctrl+c' || p === st.saveKey || /\s|-./.test(p)) return { label: p };
    if (/^(.)\1$/.test(p)) return { label: p, seq: [p[0], p[0]] };
    return { label: p, seq: [keyAlias[p] || p] };
  });
}

function press(seq) {
  for (const k of seq) st.handleKey(k);
  redraw();
}

function Footer() {
  if (S.flash) return html`<div class="footer warn">${S.flash}</div>`;
  // A card over the source has keys of its own, and the panes' do nothing on it.
  const card = cardHints();
  if (card) return html`<div class="footer"><${Keys} list=${card} onPress=${pressCard} /></div>`;
  const b = S.buf;
  let list = [];
  const target = (ref) => {
    if (!ref) return [];
    const out = [];
    if (ref.consoleUrl) out.push(['u', st.tablesSite()]);
    out.push([ref.file ? 'y/Y' : 'y', ref.file ? 'copy name/path' : 'copy name']);
    return out;
  };
  // The footer leaves out vim's own keys (hjkl, j/k, yy, ]g, gd, :w…);
  // ? lists them all.
  if (st.columnsFocused()) list = [['y', 'copy name'], ['Y', 'name and type']];
  else if (S.focus === 'sql' && st.errorsTabShown()) {
    const onFix = !!(st.errorRows()[S.errCursor] || {}).fix;
    const enter = !onFix ? 'open group / go to line' : S.caps.terminal ? 'run in terminal' : 'copy command';
    list = [['enter', enter], ['y', 'copy'], [st.saveKey, 'compile']];
  }
  else if (S.focus === 'sql' && vimOn() && b.visual) list = [['y', 'copy selection'], ['esc', 'cancel']];
  else if (S.focus === 'sql' && b.hlHits) list = [['esc', 'clear search']];
  else if (S.focus === 'source' && SRC.editing) list = [['ctrl+w', 'leave editor'], [st.saveKey, 'save'], ...(S.caps.scratch ? [[previewKeyLabel, 'preview']] : []), ['ctrl+shift+o', 'symbols'], ['right-click', 'menu']];
  else if (S.focus === 'source') list = [['enter', 'edit'], ...(S.caps.scratch ? [[previewKeyLabel, 'preview']] : []), ...(st.plainFolder() ? [] : [['E', 'hide source']])];
  else if (S.focus === 'actions') list = target(S.view);
  else if (S.focus === 'lineage') {
    const rows = st.lineageRows();
    const r = rows[S.lineageCursor];
    list = [...target(r && r.ref), ['⌫', 'back'], ['tab', 'next tab'], ['O', 'sql']];
  } else if (S.focus === 'run') {
    if (S.caps.changed) list.push(['R', 'run changed actions']);
    list.push(['T', 'run tags'], ['d', 'deps'], ['D', 'dependents'], ['f', 'full refresh']);
    if (S.caps.api) list.push(['a', 'run via Dataform API']);
  } else if (S.focus === 'log') {
    if (st.logTabs().length > 1) list.push([st.logTabLabel, 'next tab']);
    if (S.logTab === 'history') list = [[st.logTabLabel, 'next tab'], ['enter', 'open run'], ['⌫', 'back'], ['X', 'clear history']];
    if (S.logTab === 'preview') {
      if (PV.ask) list = [['y', 'preview anyway'], ['n', 'cancel']];
      else if (PV.run && ['starting', 'running'].includes(PV.run.phase)) list.unshift(['ctrl+c', 'cancel']);
      else list.unshift([previewKeyLabel, 'preview again']);
    }
    const jobs = st.shownJobs();
    if (jobs) {
      // u opens an API run's page, else the selected job.
      const row = st.jobsRows(jobs)[S.jobsCursor];
      list = [...(row && row.jobUrl ? [['enter', 'BigQuery job']] : []), ['S', 'sort'], ...list.filter(([k]) => k === st.logTabLabel || k === '⌫' || k === 'X')];
      if (jobs.url) list.unshift(['u', 'open run']);
      else if (row && row.jobUrl) list.unshift(['u', 'BigQuery job']);
    } else if (S.logTab === 'history') {
      const row = S.history.rows[S.historyCursor];
      if (row && row.url) list.unshift(['u', 'open run']);
    } else if (S.run && S.run.url) list.unshift(['u', 'open run']);
  }
  // / searches the focused pane, as in vim; the palette has its own key.
  let find = [];
  if (st.columnsFocused()) find = S.view && S.view.columns.fields.length ? [['/', 'filter']] : [];
  else if (S.focus === 'log' && st.shownJobs()) find = [['/', 'search']];
  else if (S.focus === 'sql' && b.text.length) find = [['/', 'search']];
  else if (S.focus === 'source') find = [['/', 'search']];
  if (S.focus === 'source' && SRC.editing) return html`<div class="footer"><${Keys} list=${list} /></div>`;
  // In the terminal every other key is the shell's: only xf's own show.
  if (S.focus === 'log' && S.logTab === 'term' && S.caps.terminal) {
    return html`<div class="footer"><${Keys} list=${[[st.paletteKey, 'find'], [st.commandsKey, 'commands'],
      [st.onMac ? '⌘z' : 'alt+z', S.zoomed ? 'unzoom' : 'zoom'], [st.logTabLabel, 'next tab'], ['ctrl+shift+`', 'new'], [st.termCloseLabel, 'close'], ['ctrl+j', 'hide'], ['ctrl+1', 'source']]} /></div>`;
  }
  list = [[st.paletteKey, 'find'], ...find, ...list, ...(st.plainFolder() ? [] : [['r', 'run']]), ['?', 'help'], ...(S.zoomed ? [['esc', 'unzoom']] : ['actions', 'lineage', 'run', 'defer', 'sql'].includes(S.focus) ? [['esc', 'projects']] : [])];
  return html`<div class="footer"><${Keys} list=${list} /></div>`;
}

// ---- overlays ----

export function Modal({ title, cls, children, wide, onClose, api }) {
  // A click outside closes it, leaving the keys where closing put them.
  return html`<div class="overlay-back" onMouseDown=${(e) => { if (e.target === e.currentTarget) { e.preventDefault(); (onClose || st.closeOverlay)(); redraw(); } }}>
    <div class=${'overlay pane focused ' + (cls || '') + (wide ? ' wide' : '') + (api ? ' api' : '')}>
      <header class="pane-title"><span class="pane-name">${title}${api && html`<span class="gcp"> · GCP</span>`}</span></header>
      <div class="pane-body">${children}</div>
    </div>
  </div>`;
}

// pathTail is the end of a project path, its last n parts: what tells
// files apart in a project of a few deep folders.
function pathTail(path, n) {
  const parts = path.split('/');
  return parts.length > n ? '…/' + parts.slice(-n).join('/') : path;
}

// underline marks where any of words (lower case) is in text.
export function underline(text, words) {
  if (!words.length || !text) return text;
  const lower = text.toLowerCase();
  const hit = new Array(text.length).fill(false);
  for (const w of words) {
    for (let i = lower.indexOf(w); i >= 0; i = lower.indexOf(w, i + w.length)) hit.fill(true, i, i + w.length);
  }
  const out = [];
  let start = 0;
  for (let i = 1; i <= text.length; i++) {
    if (i === text.length || hit[i] !== hit[start]) {
      const piece = text.slice(start, i);
      out.push(hit[start] ? html`<u>${piece}</u>` : piece);
      start = i;
    }
  }
  return out;
}

// A symbol's kind as its chip and its filter tab name it.
const symKindLabel = (k) => ({ bq_table: 'TABLE' })[k] || (k || '').toUpperCase();
const symKindPlural = (k) => ({ bq_table: 'tables' })[k] || k + 's';

// symName is a symbol's name with a ref's call, ref(" and "), faint
// around what it names.
function symName(it, words) {
  const m = it.kind === 'ref' && /^([^'"`]*['"`])(.*)(['"`][^'"`]*)$/.exec(it.name);
  if (!m) return underline(it.name, words);
  return html`<span class="faint">${m[1]}</span>${underline(m[2], words)}<span class="faint">${m[3]}</span>`;
}

const baseName = (path) => path.slice(path.lastIndexOf('/') + 1);
const gitWords = { M: 'changed', A: 'added', U: 'untracked', C: 'in conflict' };

// fileWhy is a palette file row's tooltip, as the tree's rows have.
function fileWhy(f) {
  return [f.path, f.git && gitWords[f.git], f.errors && f.errors + ' error' + (f.errors === 1 ? '' : 's'), f.actions && f.actions + ' action' + (f.actions === 1 ? '' : 's')].filter(Boolean).join(' · ');
}

// ProjectPick is a row of the palette's open projects: the name and path,
// and what the project is doing, as the column's projects tab marks it.
function ProjectPick({ it, i, words }) {
  const p = S.palette;
  const here = it.key === S.key;
  const errors = it.errors || it.dryRunErrors || 0;
  const unsaved = it.unsaved || [];
  return html`<div class=${'pal-row two' + (i === p.cursor ? ' sel' : '')} key=${it.key}
      title=${[it.root, here && 'shown in this tab', unsaved.length && 'unsaved: ' + unsaved.join(', ')].filter(Boolean).join('\n')}
      ref=${(e) => { if (e && i === p.cursor) scrollNearest(e); }}
      onMouseMove=${() => { if (p.cursor !== i) { p.cursor = i; redraw(); } }}
      onMouseDown=${(e) => { e.preventDefault(); st.pickFromPalette(i, e.shiftKey); redraw(); }}>
    <div class="pal-text">
      <div class="pal-name">${underline(it.name, words)}${here && html` <span class="faint">· this tab</span>`}</div>
      <div class="pal-where">${underline(it.root || '', words)}</div>
    </div>
    ${it.compiling && !it.running && html`<span class="warn proj-mark">◌</span>`}
    ${it.running && html`<span class="warn proj-mark">▶</span>`}
    ${errors > 0 && html`<span class="error proj-mark">✗${errors}</span>`}
    ${unsaved.length > 0 && html`<span class="warn proj-mark">●</span>`}</div>`;
}

// ActionRow is a found action (/api/find) as the palette lists it: its
// name, where it is and its kind, with words underlined. The dependency
// inspector's model picker lists them the same way.
export function ActionRow({ it, sel, words, onHover, onPick }) {
  return html`<div class=${'pal-row two' + (sel ? ' sel' : '') + (it.external || it.disabled ? ' ext' : '') + (it.changed ? ' changed' : '')}
      title=${it.id + (it.changed ? ' · changed on this branch' : '')}
      ref=${(e) => { if (e && sel) scrollNearest(e); }}
      onMouseMove=${onHover}
      onMouseDown=${(e) => { e.preventDefault(); onPick(); }}>
    <div class="pal-text">
      <div class="pal-name">${underline(it.name, words)}</div>
      <div class="pal-where">${underline(it.label.slice(0, Math.max(it.label.length - it.name.length - 1, 0)), words)}${it.file && html`<span class="faint"> · </span><span class="faint">${underline(pathTail(it.file, 3), words)}</span>`}</div>
    </div>
    <span class=${'kind-chip ' + kindClass(it.short)}>${it.disabled ? 'off ' : ''}${it.kind}</span></div>`;
}

export function Palette() {
  const p = S.palette;
  const { items: list, count, total, kinds } = st.paletteResults();
  const commands = st.commandQuery() !== null;
  const projects = st.projectQuery() !== null;
  const symbols = st.symbolQuery() !== null;
  const files = st.fileQuery() !== null;
  const pf = files ? st.paletteFilesState() : null;
  const subject = S.view ? ' · ' + (symbols ? (S.view.file || (S.view.schema + '.' + S.view.name)) : (S.view.schema + '.' + S.view.name)) : '';
  const title = p.scratch ? 'scratch commands' : p.checks ? 'checks commands' : p.depGraph ? 'dependency graph commands' : projects ? 'open projects' : symbols ? 'symbols' + subject : commands ? 'commands' + subject : files ? 'find file' : 'find action';
  const move = (n) => { p.cursor = Math.min(Math.max(p.cursor + n, 0), Math.max(list.length - 1, 0)); redraw(); };
  // The query's words, but for its $kind ones, are underlined where they
  // are in a row's name, dataset or path.
  const words = projects
    ? st.projectQuery().toLowerCase().split(/\s+/).filter(Boolean)
    : symbols
    ? (st.symbolQuery() || '').toLowerCase().split(/\s+/).filter(Boolean)
    : commands ? [] : (files ? st.fileQuery() : st.actionQuery()).toLowerCase().split(/\s+/).filter((w) => w && !w.startsWith('$'));
  const empty = projects ? 'no matching open project' : symbols ? (p.symbols ? 'no matching symbols' : 'loading symbols…')
    : files ? (pf.error || (pf.files ? 'no matching files' : 'loading files…'))
    : !commands && !(S.state && S.state.hasGraph) ? 'no actions yet: waiting for a compile'
    : p.badKind ? (p.badKind === '$' ? 'kinds: ' : `no kind ${p.badKind}, only `) + S.boot.kinds.map((k) => '$' + k).join(' ') : 'no matches';
  return html`<${Modal} title=${title} cls="palette">
    <div class="query">
      <span class="prompt">${(commands || symbols || projects) ? '' : '>'}</span>
      <input value=${p.query} placeholder=${projects ? 'find open project' : symbols ? 'find symbol, table or :line' : commands ? 'find command' : files ? (st.plainFolder() ? 'find file · > command · @ symbol' : 'find file · # action · > command · @ symbol') : 'find action'} spellcheck=${false} autocomplete="off" autocapitalize="off" autocorrect="off"
        ref=${(e) => e && document.activeElement !== e && !st.pageFindHasKeys() && e.focus()}
        onInput=${(e) => st.setPaletteQuery(e.currentTarget.value)}
        onKeyDown=${(e) => {
          const k = st.keyName(e);
          if (k === 'esc' || k === 'ctrl+c') { e.preventDefault(); st.cancelPalette(); redraw(); }
          else if (k === 'enter') { e.preventDefault(); st.pickFromPalette(undefined, e.shiftKey); redraw(); }
          // The palette's key again moves down, as in VS Code's quick open:
          // off a Mac a tab's ctrl+n is the browser's, so ctrl+p is the
          // pair's half that reaches the page. An app window has both.
          else if (st.paletteKeyMovesDown && st.isPaletteKey(e)) { e.preventDefault(); move(1); }
          else if (k === 'up' || k === 'ctrl+p') { e.preventDefault(); move(-1); }
          else if (k === 'down' || k === 'ctrl+n') { e.preventDefault(); move(1); }
          else if (k === 'pgup') { e.preventDefault(); move(-15); }
          else if (k === 'pgdown') { e.preventDefault(); move(15); }
          else if (symbols && (k === 'tab' || k === 'shift+tab')) { e.preventDefault(); st.cycleSymbolKind(k === 'tab' ? 1 : -1); redraw(); }
          else if (k === '/' && !p.query) e.preventDefault(); // already finding
        }} />
      <span class="dim count">${count}/${total}</span>
    </div>
    ${kinds.length > 1 && html`<div class="sym-filter">
      <span class="faint">filter</span>
      ${[['', 'all', kinds.reduce((n, [, c]) => n + c, 0)], ...kinds.map(([k, c]) => [k, symKindPlural(k), c])].map(([k, label, c]) => html`<button
        class=${'sym-tab' + ((p.symKind || '') === k ? ' on' : '')} key=${k}
        onMouseDown=${(e) => { e.preventDefault(); p.symKind = k; p.cursor = 0; redraw(); }}>${label} <span class="dim">(${c})</span></button>`)}
      <span class="faint sym-cycle">tab to cycle</span>
    </div>`}
    <div class="palette-list scroll">
      ${!list.length && html`<div class="dim pad">${empty}</div>`}
      ${list.map((it, i) => (projects
        ? html`<${ProjectPick} it=${it} i=${i} words=${words} />`
        : it.run
        ? html`<div class=${'pal-row cmd' + (i === p.cursor ? ' sel' : '')} key=${it.title}
              ref=${(e) => { if (e && i === p.cursor) scrollNearest(e); }}
              onMouseMove=${() => { if (p.cursor !== i) { p.cursor = i; redraw(); } }}
              onMouseDown=${(e) => { e.preventDefault(); st.pickFromPalette(i); redraw(); }}>
            <span class="lead">${i === p.cursor ? '▸' : ''}</span><span class="pal-name">${it.title}</span>
            <span class=${'state ' + (it.state === 'on' ? 'ok' : 'dim')} onMouseMove=${st.cutTitle(it.state || '')}>${it.state || ''}</span>${st.paletteKeyHint(it) && html`<kbd>${st.paletteKeyHint(it)}</kbd>`}</div>`
        : files
        ? html`<div class=${'pal-row two file' + (i === p.cursor ? ' sel' : '') + (it.git ? ' git-' + it.git : '') + (it.errors ? ' has-errors' : '')}
              key=${it.path} title=${fileWhy(it)}
              ref=${(e) => { if (e && i === p.cursor) scrollNearest(e); }}
              onMouseMove=${() => { if (p.cursor !== i) { p.cursor = i; redraw(); } }}
              onMouseDown=${(e) => { e.preventDefault(); st.pickFromPalette(i); redraw(); }}>
            <div class="pal-text">
              <div class="pal-name">${underline(baseName(it.path), words)}</div>
              ${it.path.includes('/') && html`<div class="pal-where">${underline(it.path.slice(0, it.path.lastIndexOf('/')), words)}</div>`}
            </div>
            ${it.actions > 1 && html`<span class="dim pal-actions">${it.actions} actions</span>`}
            ${it.errors > 0 && html`<span class="tree-err">${it.errors}</span>`}
            ${it.git && html`<span class="tree-git">${it.git}</span>`}</div>`
        : symbols
        ? html`<div class=${'pal-row sym' + (i === p.cursor ? ' sel' : '')} key=${it.name + '-' + it.from}
              title=${it.name + ' · ' + it.kind + ' (line ' + it.line + ')'}
              ref=${(e) => { if (e && i === p.cursor) scrollNearest(e); }}
              onMouseMove=${() => { if (p.cursor !== i) { p.cursor = i; redraw(); } }}
              onMouseDown=${(e) => { e.preventDefault(); st.pickFromPalette(i); redraw(); }}>
            <span class=${'sym-chip ' + kindClass(it.kind)}>${symKindLabel(it.kind)}</span>
            <span class="sym-name">${symName(it, words)}</span>
            <span class="sym-line"><span class="faint">line</span> :${it.line}</span>
            ${i === p.cursor && html`<kbd class="sym-enter">enter ↵</kbd>`}</div>`
        : html`<${ActionRow} key=${it.id} it=${it} sel=${i === p.cursor} words=${words}
              onHover=${() => { if (p.cursor !== i) { p.cursor = i; redraw(); } }}
              onPick=${() => { st.pickFromPalette(i); redraw(); }} />`))}
    </div>
    <div class="overlay-keys"><${Keys} list=${p.scratch || p.checks || p.depGraph
      ? [['enter', 'run'], ['↑/↓', 'move'], ['esc', 'cancel']]
      : projects
      ? [['enter', S.openIn === 'new-tab' ? 'open in a new tab' : 'open here'], ['shift+enter', S.openIn === 'new-tab' ? 'open here' : 'open in a new tab'], ['↑/↓', 'move'], ['esc', 'cancel']]
      : symbols
      ? [['enter', 'jump'], ['↑/↓', 'move'], ...(kinds.length > 1 ? [['tab', 'filter by kind']] : []), ['esc', 'cancel']]
      : files
      ? [['enter', 'open'], ['↑/↓', 'move'], ...(st.plainFolder() ? [] : [['#', 'actions'], ['$kind', 'find one kind']]), ['>', 'commands'], ['@', 'symbols'], ['esc', 'cancel']]
      : [['enter', 'select'], ['↑/↓', 'move'], ['$kind', 'find one kind'], ['>', 'commands'], ['ctrl+shift+o', 'symbols in model'], ['@', 'symbols'], ['esc', 'cancel']]} /></div>
  <//>`;
}

// folderLacksKeys and folderLacksHelp are the keys and the sections of the
// ? overlay a plain folder has no use for.
const folderLacksKeys = ['# in it', '$kind', ']', '[', 'i', 'E', 's', 'e', 'L', 'O', 'M', 'ctrl+c'];
const folderLacksHelp = /^(run|actions|sql|columns|target|lineage|log|b compare|M dependency)/;

// helpSections lists every key for the ? overlay, leaving out what this
// project can't do.
function helpSections() {
  const cols = projectHelp();
  if (!st.plainFolder()) return cols;
  return cols.map((col) => col.filter(([title]) => !folderLacksHelp.test(title))
    .map(([title, list]) => [title, title === 'global' || title === 'panes' ? list.filter(([key]) => !folderLacksKeys.includes(key))
      : title === '1 source' ? list.filter(([, desc]) => !/^(card of|go to definition|peek references|back from)/.test(desc))
        .map(([key, desc]) => [key, desc.replace('definition, references of a ref, card, ', '').replace(/; also the Scratch editor/, '')]) : list]));
}

function projectHelp() {
  const c = S.caps;
  const global = [[st.paletteKey, st.paletteKeyMovesDown ? 'find file (again: down the list)' : 'find file'], ['# in it', 'find action'], ['/', 'search the focused pane'], ['$kind', 'find one kind'], [st.commandsKey + ' or >', 'commands'], [']', 'next action in file'], ['[', 'prev action in file'],
    [st.saveKey, st.plainFolder() ? 'save' : 'save and compile'], ['i', 'incremental/full'], ['E', 'show/hide source'], ['ctrl+,', 'settings and project info'], ['s', 'scratch query from this model'], ...(c.scratch ? [[previewKeyLabel, 'preview the selected action\'s rows (log pane\'s preview tab)']] : []), ['e', 'errors'], ...(c.terminal ? [['ctrl+j/⌘j', 'show/hide the panel (bottom or right), on its last tab'], [st.termKeyLabel, 'show/hide terminal'], ['ctrl+shift+`', 'new terminal, in a tab of its own'], [st.termCloseLabel + ' in it', 'close that terminal'], [st.onMac ? '⌘z/⌥z in it' : 'alt+z in it', 'zoom terminal'], ['L', 'show/hide log']] : [['ctrl+j/⌘j', 'show/hide log']])];
  if (c.branches) global.push(['B', 'switch branch']);
  if (c.follow) global.push(['F', 'follow editor on/off']);
  if (c.open) global.push(['o', 'open in editor']);
  global.push(['?', 'help'], ['ctrl+q', 'go back one level: close the page, else the project or standalone scratch (asks if something would be lost)'], ['ctrl+s in projects', 'open a standalone scratch query (BigQuery or Databricks)'], ['ctrl+c', 'cancel run']);
  const run = [];
  if (c.run) run.push(['r', 'run']);
  if (c.changed) run.push(['R', 'run changed actions']);
  if (c.run) run.push(['T', 'run tags']);
  if (c.impact || c.cost) run.push(['Check this branch', st.checkNames() + ', with one press (the button over the panes, or ' + st.commandsKey + ' Check: this branch)']);
  if (c.impact) run.push(['I', 'column impact of changes']);
  if (c.cost) run.push(['C', 'query cost of changes']);
  if (c.check) run.push(['K', 'check the model on the Databricks SQL warehouse (starts it when stopped)']);
  if (c.run) run.push(['d', 'deps'], ['D', 'dependents'], ['f', 'full refresh']);
  if (c.api) run.push(['a', 'run via Dataform API']);
  const panes = [[st.onMac ? '⌘b' : 'ctrl+b', 'show/hide the file tree'], ['ctrl+g', 'show/hide source control'], [st.projectsKey, 'show/hide open projects'], [st.revealKey, 'show the open file in the file tree'], [search.searchKey + (st.onMac ? '/ctrl+shift+f' : ''), 'search in files'], ['F4/shift+F4', 'next/prev search match'], ...(globalThis.xfApp ? [['⌘f/ctrl+f', 'find in page (⌘g / ⇧⌘g: next/prev, ⌘e: use selection)']] : []), ['ctrl+0', 'file tree / source control / search'], ['ctrl+1', 'source (left)'], ['ctrl+2', st.plainFolder() ? 'Markdown preview (right)' : 'inspector / sql (right)'], ['ctrl+3', st.panelRight() ? 'panel (right)' : st.plainFolder() ? 'terminal (bottom)' : 'log (bottom)'], [st.rightKey(), 'show/hide the preview panel (right)'],
    [st.onMac ? '⌘z/ctrl+z' : 'ctrl+z', 'zoom the whole preview panel, from any of its sections'], ['esc', 'unzoom'], ['O', 'lineage tab (again: the sql)'], ['M', 'dependency graph of the action (a page)'], ...(c.terminal ? [['ctrl+j/⌘j', 'show/hide the panel (bottom or right), on its last tab'], [st.termKeyLabel, 'show/hide terminal'], ['ctrl+shift+`', 'new terminal, in a tab of its own'], [st.termCloseLabel + ' in it', 'close that terminal'], [st.onMac ? '⌘z/⌥z in it' : 'alt+z in it', 'zoom terminal'], ['L', 'show/hide log']] : [['ctrl+j/⌘j', 'show/hide log']])];
  const target = [['u', 'open in ' + st.tablesSite()], ['y', 'copy `table` name'], ['Y', 'copy file path (again: absolute)']];
  const log = [['g', 'top'], ['G', 'bottom'], ['u', 'open run in browser (or its title\'s workflow ↗)'], [st.onMac ? '⌘z/ctrl+z' : 'ctrl+z/alt+z', 'zoom the log pane, on any tab'], ['y', 'copy the run\'s command for a terminal']];
  if (c.history || c.terminal) log.push([(st.onMac ? '⌥⌘→/t' : 'ctrl+alt+→/t'), 'next tab: ' + [...(c.history ? ['log', 'jobs', 'history'] : ['log']), ...(c.terminal ? ['each terminal'] : [])].join(', ') + (st.onMac ? ' (⌥⌘← back; from the terminal too)' : ' (ctrl+alt+← back; from the terminal too)')]);
  if (c.history) log.push(['enter', 'open BigQuery job'], ['/', 'search the jobs (esc clears)'], ['S', 'sort the jobs by the next column'], ['X', 'clear history']);
  const right = [
    ['move', [['j/↓', 'down'], ['k/↑', 'up'], ...(st.ctrlNMoves ? [['ctrl+n/p', 'down/up, in boxes too']] : []), ['g', 'top'], ['G', 'bottom'], ['ctrl+d', 'page down'], ['ctrl+u', 'page up']]],
    ['actions', [...target, ['right-click', 'menu: open, dependency graph, scratch query, copy (shift+right-click: the browser\'s)']]],
    ['sql, columns, lineage, errors', [['tab', 'next tab (shift+tab back)'], ['c', 'sql, columns, lineage in turn, and go there (from any pane but source and tree)'], ['O', 'the lineage tab, and again the sql']]],
    ['target', [['enter', 'in a field: save it and reopen the project'], ['esc', 'in a field: put it back'], ['▾', 'fold the section']]],
    ['lineage', [['double-click', 'jump'], ['backspace', 'back'], ...target]],
    ['log', log],
  ];
  if (c.changed) right.push(['R run changed', [['space', 'check/uncheck file'], ['x', 'check/uncheck all files'], ['v', 'show/hide the command it runs'], ['b', 'compare with another branch']]]);
  if (c.run) right.push(['T run tags', [['space', 'check/uncheck tag'], ['enter', 'run checked tags'], ['esc', 'd D f a options (again: close)']]]);
  if (c.branches) right.push(['B switch branch', [['enter', 'switch (git switch), or make the branch typed (git switch -c)'], ['shift+enter', 'open the branch beside this one, in a git worktree (a new one asks its name, xf_ first)'], ['ctrl+r', 'fetch origin'], ['esc', 'close']]]);
  if (c.branches && c.changed) right.push(['b compare with (from R, I, C)', [['enter', 'compare with, saved for the project'], ['ctrl+r', 'fetch origin'], ['esc', 'back']]]);
  if (c.impact || c.cost) right.push([[c.impact && 'I', c.cost && 'C'].filter(Boolean).join('/') + ' checks page', [[st.commandsKey, 'commands (pop out, dock, recheck, copy, terminal…)'], ['y', 'copy report as Markdown'], ['c', 'check again'],
    ...(c.impact && c.cost ? [['tab', 'Impact/Cost'], ['I/C', 'that tab']] : []), ...(c.api ? [['a', 'working tree/pushed branch']] : []), ...(c.branches ? [['b', 'compare with another branch']] : []), ['j/k', 'scroll'], ['ctrl+q', 'back (or close pop-out window)']]]);
  right.push([', settings', [['o/s', 'Overview/Settings'], ['j/k', 'move'], ['enter', 'edit, or next choice'], ['h/l', 'choice'], ['x', 'take a key out of the file'], ['c', 'changed only / all'], ['tab', 'Global/Project'], ['/', 'filter'], ['r', 'read the Overview again'], ['R', 'reopen the project'], ['esc', 'back (asks: y goes)']]]);
  right.push(['1 source', !vimOn() ? plainSourceHelp() : [['enter', 'edit (vim keys)'], ['/', 'search (vim)'], ['ctrl+shift+o', 'symbols'], ['ctrl+w/:q', 'leave the editor'], [':w/⌘s', 'save'], [':e!', 'discard changes'], [':format/:fmt' + (vimKey('vimFormat') ? ' ' + vimKey('vimFormat') : ''), 'format the SQL (sqlfluff) and the config block (unsaved; u undoes)'], [vimPair('Hunk'), 'next/prev git change'], [vimKey('vimUndoHunk'), 'undo the git change under the cursor'], [vimKey('vimStageHunk'), 'stage the git change under the cursor (unstage, in a staged difference)'], [vimPair('Error'), 'next/prev error'], [vimKey('vimHover') + '/mouse', 'card of a ref, a function or an includes name (constants.X); ' + vimKey('vimHover') + "'s card (or the mouse's, once clicked in) has the keys: f filters its columns (esc or enter: back to the card), u opens its table in BigQuery, q starts a Scratch query of it (SELECT * … LIMIT 100, not run), y copies its name, j/k scroll, esc gives the keys back"], [vimKey('vimDefinition') + '/' + (st.onMac ? '⌘' : 'ctrl+') + 'click', 'go to definition'], [vimKey('vimReferences'), 'peek references: everywhere the project refers to the ref\'s table (j/k select, enter goes there, esc closes)'], ['gf/gF', 'go to the file named under the cursor (gF: at the line after it)'], ['gx', 'open the web link under the cursor in the browser (visual mode: the selection)'], ['ctrl+x ctrl+f', 'complete a file name (insert mode)'], ['gc{motion}/gcc/' + (st.onMac ? '⌘/' : 'ctrl+/'), 'comment out or back in (the motion\'s lines, the line, the selection; also the Scratch editor)'], [vimKey('vimMenu') + '/right-click', 'context menu (shift+right-click: the browser\'s)'], ['ctrl+o/ctrl+i', 'jump back/forward'], ['ctrl+^', 'the file before'], [vimKey('vimBufferNext') + '/' + vimKey('vimBufferPrev') + ' :bn/:bp', 'next/prev buffer (files opened)'], [vimKey('vimBuffers') + ' :ls', 'list buffers'], [vimKey('vimBufferDelete') + ' :bd', 'remove the buffer shown'], [':b N/:bd N', 'go to / remove a buffer'], [vimKey('vimFiles'), 'find a file (as ' + st.paletteKey + ')'], [vimKey('vimFileTree'), 'show/hide the file tree (as ' + (st.onMac ? '⌘b' : 'ctrl+b') + ')'], ['backspace', 'back from gd (outside the editor)']]]);
  right.push(['M dependency graph (a page)', [['j/k, h/l', 'move up and down a column, to the next column'], ['click, space', 'open what the action reads and what reads it'], ['enter', 'open its file (leaves the page)'], ['.', 'show it with what it reads and what reads it'], ['H/L', 'everything upstream / downstream of it'], ['W', 'the whole project'], ['a', 'show/hide assertions (hidden: dashed edges)'], ['backspace', 'the view before'], ['/, ' + st.paletteKey, 'find an action, as the palette\'s # does ($kind for one kind)'], ['f', 'fit'], ['+/-', 'zoom'], ['u', 'open in ' + st.tablesSite()], ['y', 'copy `table` name'], ['c', 'its columns at the side, searchable as in the preview panel'], ['esc', 'close the columns, else unselect'], ['ctrl+q', 'back']]]);
  if (c.inspector) right.push([st.commandsKey + ' Dependency inspector (a page; the mouse does the rest)', [['tab', 'rows / graph'], ['enter', 'in a filter box: dry run it (the global one: every ticked row); shift+enter: a new line'], [st.onMac ? '⌥⌘←/→' : 'ctrl+alt+←/→', 'the result before / next (rows that have run)'], ['z', 'zoom the section last clicked (rows or graph, result, schema); again to unzoom'], ['ctrl+c', 'cancel the queued and running queries'], ['esc', 'unzoom, or close what is open on the page; in the search box, clear it'], ['ctrl+q', 'back']]]);
  right.push(['markdown files (preview panel)', [['j/k, ctrl+d/u, g/G', 'scroll the preview'], [st.onMac ? '⌘z/ctrl+z' : 'ctrl+z', 'zoom the preview, from any pane (again or esc: unzoom)'], ['click a link', 'a heading scrolls there, a project file opens in the source pane, a web page in the browser'], ['ctrl+o/ctrl+i', 'back/forward through the headings and Markdown files a link went to'], ['ctrl+space', 'complete a file name in the editor (insert mode), as ctrl+x ctrl+f']]]);
  right.push(['markdown tables as grids (' + st.commandsKey + ' View: Markdown tables as grids)', [['tab/shift+tab', 'next/prev cell (tab in the last cell adds a row)'], ['enter/shift+enter', 'down/up a row (enter in the last row adds one)'], ['arrows', 'cell to cell; ↑ past the first row or ↓ past the last back to the editor'], [st.onMac ? '⌘z/⇧⌘z' : 'ctrl+z/ctrl+y', 'undo/redo in the file'], ['esc', vimOn() ? 'the cell, out of its text; again: back to the editor' : 'back to the editor'], ...(vimOn() ? [['h/j/k/l', 'move (on a cell)'], ['i/a, enter', 'edit the cell'], ['o/O', 'add a row below/above'], ['u/ctrl+r', 'undo/redo']] : []), ['the bar over the table', 'add/remove rows and columns, align a column, edit as text'], ['edit as grid', 'the button over a table shown as text, while the cursor is in it']]]);
  right.push(['image files (source pane)', [['+/-', 'zoom in / out (or ctrl/⌘ + scroll)'], ['0 / f', 'fit to pane'], ['1', 'actual size (100%)'], ['b', 'cycle background (checker / dark / light)'], ['s', 'toggle SVG source / preview']]]);
  right.push(['python files (pyrefly)', [[keyOr(vimKey('vimHover') + '/mouse', 'mouse'), "pyrefly's hover (its links go there)"], [keyOr(vimKey('vimDefinition'), 'right-click'), 'go to definition (a library file opens read-only)'], ['ctrl+space', 'completions'], ['( or ,', 'the call\'s signature'], [keyOr(vimPair('Error'), 'right-click'), 'next/prev error'], [st.commandsKey + ' Python: select interpreter', 'or click py: in the status line'], [st.commandsKey + ' Python: create pyrefly config', 'write pyrefly.toml']]]);
  right.push(['0 file tree', [['j/k', 'move'], ['l/enter', 'open file or folder'], ['h', 'close folder / to its folder'], ['a', 'new file (end with / for a folder)'], ['A', 'new folder'], ['r', 'rename or move'], ['m', 'move (the folder selected)'], ['drag', 'move a file or folder'], ['d', 'delete (to the trash)'], ['y', 'copy absolute path'], ['Y', 'copy relative path'], ['/', 'filter'], ['W', 'close all folders'], ['R', 'list again'], ...(vimOn() ? [[vimKey('vimFileTree'), 'close the file tree']] : [])]]);
  right.push(['0 source control', [['j/k', 'move'], ['enter', 'difference / open or close'], ['space', 'stage, unstage, mark resolved; on a stash: apply'], ['a', 'stage all'], ['x', 'discard (a copy to the trash)'],
    ['c', 'commit box (' + scm.commitKey + ' commits, ' + scm.commitPushKey + ' commits and pushes, esc esc back)'], ['A', 'amend HEAD'], ['P/p', 'push / pull (fast-forward only); on a stash p pops'], ['f', 'fetch origin'], ['s', 'stash every change'], ['d', 'drop the stash'],
    ['n', 'new branch (at the commit under the cursor)'], ['y', 'copy the commit\'s SHA'], ['o', 'open the file'], ['/', 'filter'], ['R', 'read the status again']]]);
  right.push(['0 source control: merge request (GitLab, GitHub)', [['tab', 'to the merge request below and back'], ['o', 'open the merge request (on a job: the job)'], ['O', 'open the last pipeline'], ['m', 'create a merge request (asks to push first)'],
    ['enter', 'open the row: the merge request, pipeline, job; a stage, or a trigger job\'s pipeline, opens or closes'], ['click the status line\'s !42', 'show this section'], [st.commandsKey + ' Git: refresh MR', 'ask the host again']]]);
  right.push(['0 search', [['alt+c/w/r', 'match case / whole word / regex (in the box)'], ['enter/↓', 'to the matches (in the box)'], ['esc', 'back to the source (in the box)'], ['j/k', 'move, showing the match'], ['enter', 'go to the match'], ['h/l', 'close/open a file\'s matches'],
    ['x', 'dismiss a match or file'], ['r', 'replace the match or the file\'s (with the replace field shown)'], [(st.onMac ? '⌘⌥↵' : 'ctrl+alt+↵'), 'replace all'], ['y/Y', 'copy the file\'s path / its path in the project'], ['/ or esc', 'back to the box'], ['R', 'search again'], ['right-click', 'a match\'s, a file\'s or the list\'s menu']]]);
  right.push(['difference (source pane)', [['t', 'side by side / inline (outside the editor)'], ['esc', 'end it'], [keyOr(vimKey('vimStageHunk'), 'right-click'), 'stage or unstage the change under the cursor']]]);
  right.push(['columns', [['/', 'filter by name (tab: by type)'], ['y', 'copy column name'], ['Y', 'copy name and type']]]);
  if (vimOn()) {
    right.push(['sql (vim keys)', [['h/l', 'left/right'], ['w/W', 'next word/WORD'], ['b/B', 'prev word/WORD'], ['0/^', 'line start'], ['$', 'line end'],
      ['ctrl+e/y', 'scroll line'], ['v', 'select'], ['V', 'select lines'], ['y', 'copy selection'], ['yy/Y', 'copy line'], ['o', 'other end'],
      ['/', 'search'], ['n/N', 'next/prev match'], ['*/#', 'search word under cursor']]]);
  } else {
    right.push(['sql', [['↑/↓', 'scroll'], ['pgup/pgdown', 'page up/down'], ['home/end', 'top/bottom'],
      ['/', 'search'], ['n/N', 'next/prev match'], ['esc', 'clear search']]]);
  }
  return [[['global', global], ['run', run], ['panes', panes]], right];
}

function SearchBox({ o, matches }) {
  if (!o.typing && !o.query) return null;
  return html`<div class="search-line">/<input value=${o.query} spellcheck=${false} autocomplete="off" autocapitalize="off" autocorrect="off" readOnly=${!o.typing}
    ref=${(e) => e && o.typing && document.activeElement !== e && !st.pageFindHasKeys() && e.focus()}
    onInput=${(e) => { o.query = e.currentTarget.value; o.cur = 0; const m = matches(); if (m.length) st.scrollToMatch(m[0]); redraw(); }}
    onKeyDown=${(e) => {
      if (e.key === 'Enter') { e.preventDefault(); o.typing = false; e.currentTarget.blur(); redraw(); }
      if (e.key === 'Escape') { e.preventDefault(); o.typing = false; o.query = ''; e.currentTarget.blur(); redraw(); }
    }} />
    <span class="dim">${o.query ? `${matches().length ? (o.cur + 1) + ' of ' + matches().length : 'no match'}` : ''}</span></div>`;
}

function mark(text, q, current) {
  if (!q || !text) return text;
  const i = text.toLowerCase().indexOf(q);
  if (i < 0) return text;
  return html`${text.slice(0, i)}<mark class=${current ? 'cur' : ''}>${text.slice(i, i + q.length)}</mark>${text.slice(i + q.length)}`;
}

function Help() {
  const cols = helpSections();
  const rows = [];
  cols.forEach((col) => col.forEach(([title, list]) => { if (!list.length) return; rows.push({ title }); list.forEach(([key, desc]) => rows.push({ key, desc })); }));
  st.setHelpRows(rows);
  const q = S.help.query.trim().toLowerCase();
  const matches = st.helpMatches();
  const curRow = matches[S.help.cur];
  let n = 0;
  const column = (col) => col.filter(([, list]) => list.length).map(([title, list]) => {
    const ti = n++;
    return html`<div class="help-sec">
      <div class="help-title" data-match=${ti}>${mark(title, q, curRow === ti)}</div>
      ${list.map(([key, desc]) => {
        const i = n++;
        // A tap on a row closes the keys and presses its (first) key.
        const seq = chipKeys(key)[0].seq;
        return html`<div class=${'help-row' + (seq ? ' tap' : '')} data-match=${i} onClick=${seq && (() => { st.handleKey('esc'); press(seq); })}>
          <kbd>${mark(key, q, curRow === i)}</kbd><span>${mark(desc, q, curRow === i)}</span></div>`;
      })}
    </div>`;
  });
  return html`<${Modal} title="keys" wide=${true}>
    <div class="help scroll"><div class="help-col">${column(cols[0])}</div><div class="help-col">${column(cols[1])}</div></div>
    <${SearchBox} o=${S.help} matches=${st.helpMatches} />
    <div class="overlay-keys"><${Keys} list=${[['/', 'search'], ['n/N', 'next/prev'], ['j/k', 'scroll'], ['esc', 'close']]} /></div>
  <//>`;
}

function ErrorsOverlay() {
  const e = S.errors;
  let body = html`<div class="dim pad">…</div>`;
  if (e) {
    const out = [];
    if (e.compileErr || e.errors.length) {
      out.push(html`<div class="sec-title">compile errors</div>`);
      if (e.compileErr) out.push(html`<div class="error">${e.tool} compile failed</div><pre>${e.compileErr}</pre>`);
      e.errors.forEach((x) => out.push(html`<div class="error">${x.file}</div><pre>${x.message}</pre>`));
      if (e.stale) out.push(html`<div class="dim">showing the last good compile until the project compiles cleanly</div>`);
    }
    if (e.warnings && e.warnings.length) {
      out.push(html`<div class="sec-title">compile warnings</div>`);
      e.warnings.forEach((x) => out.push(html`<div class="warn">${x.file}</div><pre>${x.message}</pre>`));
    }
    if (e.dryRun.length || e.auth || e.authFix) {
      out.push(html`<div class="sec-title">dry run errors</div>`);
      if (st.fixHere(e.authFix)) out.push(html`<${FixBox} fix=${e.authFix} run=${() => st.runFix('auth')} />`);
      else if (e.auth) out.push(html`<div class="warn">${e.auth}</div>`);
      e.dryRun.forEach((x) => out.push(html`<div class="error"><button class="link error" onClick=${() => { S.overlay = null; st.selectAction(x.id); }}>${x.name}${x.label ? ' (' + x.label + ')' : ''}</button><span class="dim">${x.file ? ' · ' + x.file : ''}</span></div><pre>${x.msg}</pre>`));
    }
    if (!out.length) out.push(html`<div class="dim">no errors</div>`);
    body = out;
  }
  return html`<${Modal} title="errors" wide=${true} cls=${S.errorsZoomed ? 'zoomed' : ''}>
    <div class="scroll errors">${body}</div>
    <div class="overlay-keys"><${Keys} list=${[['esc', 'close'], ['y', 'copy'], [st.saveKey, 'compile'], ['z', S.errorsZoomed ? 'unzoom' : 'zoom']]} /></div>
  <//>`;
}

function ChangedOverlay() {
  useTick(S.changed && S.changed.loading, 100);
  const c = S.changed;
  const res = c.res;
  const listed = st.changedListed();
  const header = [];
  const comparing = html`<div><span class="warn">${spinner()} comparing ${S.flags.api ? 'the pushed branch' : 'the working tree'} with ${S.boot.defaultBranch}…</span></div>`;
  if (c.loading && res) header.push(comparing, html`<div class="dim">${res.summary || res.noChanges}</div>`);
  else if (c.loading) {
    header.push(comparing, html`<div class="dim">${S.boot.backend === 'dbt'
      ? 'The first time today, this parses the merge-base, then dbt lists what state:modified selects.'
      : 'The first time today, this compiles the merge-base, which takes about as long as a compile.'}</div>`);
  } else if (c.err) {
    header.push(html`<pre class="error">${c.err.message}</pre>`);
    if (c.err.kind === 'stale') header.push(html`<div class="dim">e shows the compile errors</div>`);
    else if (c.err.kind === 'compile') header.push(html`<div class="dim">${st.saveKey} tries again</div>`);
  } else if (res && !res.count) header.push(html`<div>${res.noChanges}</div>`);
  else if (res) {
    header.push(html`<div><b>${res.count} changed action${res.count === 1 ? '' : 's'}</b> <${BaseTitle} title=${res.title} /></div>`, html`<div>${res.summary}</div>`);
    if (c.preview && c.preview.checked < c.preview.files) header.push(html`<div>${c.preview.checked} of ${c.preview.files} files checked</div>`);
  }
  const rows = res && !c.err ? res.rows : [];
  const cursorRows = st.changedCursorRows();
  const curRow = cursorRows[c.cursor];
  const pv = c.preview;
  const run = listed && pv && pv.run;
  return html`<${Modal} title="run changed" wide=${true} api=${S.flags.api}>
    <div class="changed-head">${header}</div>
    <div class=${'scroll changed-list' + (c.loading ? ' dimmed' : '')}>
      ${rows.map((r) => {
        const skipped = !r.removed && c.skip[r.file];
        const isCur = listed && r === curRow;
        const click = () => { if (!listed || r.removed) return; c.cursor = cursorRows.indexOf(r); redraw(); };
        if (r.kind === 'removed') return html`<div class="dim ch-removed">${r.label}</div>`;
        if (r.kind === 'file') {
          return html`<div class=${'ch-file' + (isCur ? ' sel' : '') + (skipped || r.removed ? ' dim' : '')} onMouseDown=${click}
              ref=${(e) => { if (e && isCur) scrollNearest(e); }}>
            ${!r.removed && html`<button class="box" onMouseDown=${(e) => { e.stopPropagation(); c.skip[r.file] = !c.skip[r.file]; st.changedPreview(); redraw(); }}>${skipped ? '[ ]' : '[x]'}</button>`}
            <span class="dim">${r.file}</span>${r.from && html`<span class="dim">  ${r.from}</span>`}</div>`;
        }
        if (r.kind === 'asserts') {
          return html`<div class=${'ch-asserts dim' + (isCur ? ' sel' : '')} onMouseDown=${click}><span>${r.label}</span><span>${r.tail}</span></div>`;
        }
        return html`<div class=${'ch-action' + (isCur ? ' sel' : '') + (skipped || r.removed || r.mark !== '●' ? ' dim' : '')} onMouseDown=${click}
            ref=${(e) => { if (e && isCur) scrollNearest(e); }}>
          <span class=${r.mark === '●' && !skipped ? 'warn' : 'dim'}>${r.mark}</span>
          <span class="ch-name">${r.label}</span><span class="dim">${r.tail}</span></div>`;
      })}
    </div>
    <div class="changed-foot">
      <div><${RunToggles} /></div>
      <${GitLine} verb="run" />
      ${S.flags.full && run && html`<div class="warn">⚠ full refresh: incremental tables lose their rows and are rebuilt</div>`}
      ${pv && pv.stillNote && html`<div class="warn">${pv.stillNote}</div>`}
      ${listed && pv && !pv.run && html`<div class="warn">nothing checked · space includes a file, x all</div>`}
      ${run && pv.command && S.changedCommand && html`<${CommandLine} line=${pv.command} cls="changed-command" />`}
      <div class="overlay-keys">
        ${run && html`<button class=${'run-btn' + (S.flags.full ? ' danger' : '')} onClick=${() => { st.handleKey('r'); redraw(); }}><kbd>r/enter</kbd> run${S.flags.full ? ' full refresh of' : ''}${S.flags.api ? ' in GCP' : ''} ${pv.label}</button>`}
        <${Keys} list=${[['esc', 'close'], ...(listed ? [['space', 'toggle file'], ['x', 'all'], ['j/k', 'move']] : []),
          ...(S.caps.branches && !c.loading ? [['b', 'compare with']] : []),
          ...(run && pv.command ? [['v', S.changedCommand ? 'hide command' : 'show command']] : [])]} />
      </div>
    </div>
  <//>`;
}

function BranchesOverlay() {
  const b = S.branches;
  const make = st.newBranchName(b);
  // The projects tab's "New worktree…" lists the branches to open in a
  // worktree, where enter does what shift+enter does in B (ADR 0032).
  const wt = !!b.worktree;
  const title = wt ? 'new worktree of ' + b.projectName : 'switch branch';
  if (b.naming) return html`<${WorktreeName} b=${b} title=${title} />`;
  const enterWord = b.cursor === b.list.length && make ? (wt ? 'make branch in a worktree' : 'make branch')
    : wt ? (b.list[b.cursor] && b.list[b.cursor].worktree ? 'open its worktree' : 'open in a worktree') : 'switch';
  return html`<${Modal} title=${title} onClose=${() => { S.overlay = null; S.branches = null; }}>
    <div class="query">
      <span class="prompt">></span>
      <input value=${b.query} placeholder=${wt ? 'find a branch to open in a worktree, or name a new one' : 'find a branch, or name a new one'} spellcheck=${false} autocomplete="off" autocapitalize="off" autocorrect="off"
        ref=${(e) => e && document.activeElement !== e && !st.pageFindHasKeys() && e.focus()}
        onInput=${(e) => st.setBranchesQuery(e.currentTarget.value)}
        onKeyDown=${(e) => {
          const k = st.keyName(e);
          if (k === 'esc') { e.preventDefault(); S.overlay = null; S.branches = null; redraw(); }
          else if (k === 'enter' && e.shiftKey) { e.preventDefault(); st.openWorktree(); }
          else if (k === 'enter') { e.preventDefault(); st.switchBranch(); }
          else if (k === 'ctrl+r') { e.preventDefault(); st.fetchBranches(); }
          else if (k === 'up' || k === 'ctrl+p') { e.preventDefault(); st.moveBranches(-1); redraw(); }
          else if (k === 'down' || k === 'ctrl+n') { e.preventDefault(); st.moveBranches(1); redraw(); }
        }} />
      <span class="dim count">${b.list.length}/${b.total}</span>
    </div>
    ${b.note && !wt && html`<div class="warn pad branch-note">${b.note}</div>`}
    ${b.detached && html`<div class="dim pad branch-note">HEAD is detached at ${b.detached}</div>`}
    <div class="scroll branch-list">
      ${b.loading && html`<div class="dim pad">${spinner()} listing branches…</div>`}
      ${b.list.map((r, i) => html`<div class=${'branch-row' + (i === b.cursor ? ' sel' : '')}
          ref=${(e) => { if (e && i === b.cursor) scrollNearest(e); }}
          onMouseMove=${() => { if (b.cursor !== i) { b.cursor = i; redraw(); } }}
          onMouseDown=${(e) => { e.preventDefault(); if (e.shiftKey) st.openWorktree(i); else st.switchBranch(i); }}>
        <span class="lead">${i === b.cursor ? '▸' : ''}</span>
        <span class=${'branch-name' + (r.current ? ' ok' : '')}>${r.name}</span>
        <span class="dim">${[r.current && 'current', r.remote && 'remote', r.worktree && 'in ' + r.worktree, r.age].filter(Boolean).join(' · ')}</span></div>`)}
      ${make && html`<div class=${'branch-row branch-new' + (b.cursor === b.list.length ? ' sel' : '')}
          ref=${(e) => { if (e && b.cursor === b.list.length) scrollNearest(e); }}
          onMouseMove=${() => { if (b.cursor !== b.list.length) { b.cursor = b.list.length; redraw(); } }}
          onMouseDown=${(e) => { e.preventDefault(); st.switchBranch(b.list.length); }}>
        <span class="lead">${b.cursor === b.list.length ? '▸' : ''}</span>
        <span class="branch-name">+ make branch <b>${make}</b>${wt ? ' in a new worktree' : ''}</span>
        <span class="dim">${(wt ? 'from ' : 'git switch -c, from ') + (b.head || b.detached || 'HEAD')}</span></div>`}
      ${!b.loading && !b.list.length && !make && html`<div class="dim pad">no matches</div>`}
    </div>
    <div class="changed-foot">
      ${b.busy ? html`<div class="warn">${spinner()} ${b.busy}…</div>`
        : b.err ? html`<pre class="error branch-err">${b.err}</pre>`
        : html`<div class="dim">remote branches as of the last fetch · type a new name to make a branch${wt ? ' in a new worktree' : ''}</div>`}
      <div class="overlay-keys"><${Keys} list=${[['enter', enterWord],
        ...(!wt && b.list[b.cursor] ? [['shift+enter', b.list[b.cursor].worktree ? 'open its worktree' : 'open in a worktree']] : []),
        ['ctrl+r', 'fetch origin'], ['↑/↓', 'move'], ['esc', 'close']]} /></div>
    </div>
  <//>`;
}

// WorktreeName is the step before a new worktree is made: its name,
// the branch's to start with, selected so typing replaces it. The folder
// is xf_ and the name, which the line under it shows as it is typed.
function WorktreeName({ b, title }) {
  const n = b.naming;
  const folder = st.worktreeFolder(n.name.trim() || n.placeholder);
  return html`<${Modal} title=${title} onClose=${() => { S.overlay = null; S.branches = null; }}>
    <div class="query">
      <span class="prompt">name</span>
      <input class="worktree-name" value=${n.name} placeholder=${n.placeholder} spellcheck=${false} autocomplete="off" autocapitalize="off" autocorrect="off"
        ref=${(e) => { if (e && document.activeElement !== e && !st.pageFindHasKeys()) { e.focus(); e.select(); } }}
        onInput=${(e) => st.setWorktreeName(e.currentTarget.value)}
        onKeyDown=${(e) => {
          const k = st.keyName(e);
          if (k === 'esc') { e.preventDefault(); st.cancelWorktreeName(); }
          else if (k === 'enter') { e.preventDefault(); st.nameWorktree(); }
        }} />
    </div>
    <div class="pad worktree-folder">
      <div><span class="dim wt-label">folder</span> .xf/worktrees/<b>${folder}</b></div>
      <div><span class="dim wt-label">branch</span> ${n.branch}${n.made ? html` <span class="dim">· new, from ${b.head || b.detached || 'HEAD'}</span>` : ''}</div>
    </div>
    <div class="changed-foot">
      ${b.busy ? html`<div class="warn">${spinner()} ${b.busy}…</div>`
        : b.err ? html`<pre class="error branch-err">${b.err}</pre>`
        : html`<div class="dim">name the worktree, or keep the branch's name · xf_ marks the worktrees xf makes</div>`}
      <div class="overlay-keys"><${Keys} list=${[['enter', 'make the worktree'], ['esc', 'back to the branches']]} /></div>
    </div>
  <//>`;
}

// BaseOverlay is b's picker: the branch R, I and C compare with.
function BaseOverlay() {
  const b = S.base;
  return html`<${Modal} title="compare with branch" onClose=${() => { st.closeBase(); redraw(); }}>
    <div class="query">
      <span class="prompt">></span>
      <input value=${b.query} placeholder="find branch" spellcheck=${false} autocomplete="off" autocapitalize="off" autocorrect="off"
        ref=${(e) => e && document.activeElement !== e && !st.pageFindHasKeys() && e.focus()}
        onInput=${(e) => st.setBaseQuery(e.currentTarget.value)}
        onKeyDown=${(e) => {
          const k = st.keyName(e);
          if (k === 'esc') { e.preventDefault(); st.closeBase(); redraw(); }
          else if (k === 'enter') { e.preventDefault(); st.pickBase(); }
          else if (k === 'ctrl+r') { e.preventDefault(); st.fetchBases(); }
          else if (k === 'up' || k === 'ctrl+p') { e.preventDefault(); st.moveBase(-1); redraw(); }
          else if (k === 'down' || k === 'ctrl+n') { e.preventDefault(); st.moveBase(1); redraw(); }
        }} />
      <span class="dim count">${b.list.length}/${b.total}</span>
    </div>
    <div class="dim pad branch-note">R, I and C compare with this branch: origin's when it has one, as of the last fetch</div>
    <div class="scroll branch-list">
      ${b.loading && html`<div class="dim pad">${spinner()} listing branches…</div>`}
      ${b.list.map((r, i) => html`<div class=${'branch-row' + (i === b.cursor ? ' sel' : '')}
          ref=${(e) => { if (e && i === b.cursor) scrollNearest(e); }}
          onMouseMove=${() => { if (b.cursor !== i) { b.cursor = i; redraw(); } }}
          onMouseDown=${(e) => { e.preventDefault(); st.pickBase(i); }}>
        <span class="lead">${i === b.cursor ? '▸' : ''}</span>
        <span class=${'branch-name' + (r.base ? ' ok' : '')}>${r.name}</span>
        <span class="dim">${r.tags}</span></div>`)}
      ${!b.loading && !b.list.length && html`<div class="dim pad">no matches</div>`}
    </div>
    <div class="changed-foot">
      ${b.busy ? html`<div class="warn">${spinner()} ${b.busy}…</div>`
        : b.err ? html`<pre class="error branch-err">${b.err}</pre>`
        : html`<div class="dim">saved as this project's defaultBranch</div>`}
      <div class="overlay-keys"><${Keys} list=${[['enter', 'compare with'], ['ctrl+r', 'fetch origin'], ['↑/↓', 'move'], ['esc', 'back']]} /></div>
    </div>
  <//>`;
}

// MergeOverlay is the palette's "Git: merge branch": step 1 picks a branch
// (default base and main/develop first), step 2 previews incoming commits,
// local vs origin/<branch>, and predicted conflicts before merging.
function MergeOverlay() {
  const m = S.merge;
  const into = m.head || (m.detached ? 'detached ' + m.detached : '');
  const title = into ? 'merge into ' + into : 'merge branch';
  if (m.previewBranch) return html`<${MergePreview} m=${m} title=${title} into=${into || 'HEAD'} />`;
  return html`<${Modal} title=${title} onClose=${() => { st.closeMerge(); redraw(); }}>
    <div class="query">
      <span class="prompt">></span>
      <input value=${m.query} placeholder=${into ? 'find branch to merge into ' + into : 'find branch to merge'} spellcheck=${false} autocomplete="off" autocapitalize="off" autocorrect="off"
        ref=${(e) => e && document.activeElement !== e && !st.pageFindHasKeys() && e.focus()}
        onInput=${(e) => st.setMergeQuery(e.currentTarget.value)}
        onKeyDown=${(e) => {
          const k = st.keyName(e);
          if (k === 'esc') { e.preventDefault(); st.closeMerge(); redraw(); }
          else if (k === 'enter') { e.preventDefault(); st.selectMergeBranch(); }
          else if (k === 'ctrl+r') { e.preventDefault(); st.fetchMerge(); }
          else if (k === 'up' || k === 'ctrl+p') { e.preventDefault(); st.moveMerge(-1); redraw(); }
          else if (k === 'down' || k === 'ctrl+n') { e.preventDefault(); st.moveMerge(1); redraw(); }
        }} />
      <span class="dim count">${m.list.length}/${m.total}</span>
    </div>
    ${m.op && html`<div class="warn pad branch-note merge-op-bar">
      <span>a <b>${m.op}</b> is in progress: finish or abort it first</span>
      <button class="link" onMouseDown=${(e) => { e.preventDefault(); st.openSCMFromMerge(); }}>Open Source Control</button>
    </div>`}
    ${m.note && html`<div class="warn pad branch-note">${m.note}</div>`}
    ${!m.op && m.dirty > 0 && html`<div class="dim pad branch-note">working tree has ${m.dirty} uncommitted file${m.dirty === 1 ? '' : 's'} · git will refuse if the merge touches them</div>`}
    <div class="scroll branch-list">
      ${m.loading && html`<div class="dim pad">${spinner()} listing branches…</div>`}
      ${m.list.map((r, i) => html`<div class=${'branch-row' + (i === m.cursor ? ' sel' : '')}
          ref=${(e) => { if (e && i === m.cursor) scrollNearest(e); }}
          onMouseMove=${() => { if (m.cursor !== i) { m.cursor = i; redraw(); } }}
          onMouseDown=${(e) => { e.preventDefault(); st.selectMergeBranch(i); }}>
        <span class="lead">${i === m.cursor ? '▸' : ''}</span>
        <span class=${'branch-name' + (r.base ? ' ok' : '')}>${r.name}</span>
        <span class="dim">${r.tags}</span></div>`)}
      ${!m.loading && !m.list.length && html`<div class="dim pad">${m.total === 0 ? 'no other branches to merge' : 'no matches'}</div>`}
    </div>
    <div class="changed-foot">
      ${m.busy ? html`<div class="warn">${spinner()} ${m.busy}…</div>`
        : m.err ? html`<pre class="error branch-err">${m.err}</pre>`
        : html`<div class="dim">enter previews incoming commits and conflicts before merging · ctrl+r fetches origin</div>`}
      <div class="overlay-keys"><${Keys} list=${[['enter', 'preview & merge'], ['ctrl+r', 'fetch origin'], ['↑/↓', 'move'], ['esc', 'close']]} /></div>
    </div>
  <//>`;
}

function MergePreview({ m, title, into }) {
  const p = m.preview;
  const can = st.canConfirmMerge(m);
  const conflicts = (p && p.conflicts) || [];
  const hasConflicts = conflicts.length > 0;
  const refLabel = p ? p.ref : m.previewBranch;
  const commitWord = (n) => n === 1 ? '1 incoming commit' : n + ' incoming commits';
  const op = m.op || (p && p.op) || '';
  const dirty = p ? p.dirty : m.dirty;

  let summary = null;
  if (p) {
    if (p.status === 'up-to-date') {
      summary = html`<div class="merge-summary"><span class="ok">✓ already up to date</span><span class="dim"> · no new commits from ${p.ref} (ctrl+r fetches origin)</span></div>`;
    } else if (p.status === 'fast-forward') {
      summary = html`<div class="merge-summary"><span class="ok">✓ fast-forward</span><span class="dim"> · ${commitWord(p.behind)} · no merge commit needed</span></div>`;
    } else if (p.status === 'unrelated') {
      summary = html`<div class="merge-summary"><span class="error">✗ unrelated histories</span><span class="dim"> · ${p.ref} and ${into} share no common history</span></div>`;
    } else if (p.conflictChecked && !hasConflicts) {
      summary = html`<div class="merge-summary"><span class="ok">✓ clean merge</span><span class="dim"> · ${commitWord(p.behind)} · no conflicts predicted</span></div>`;
    } else if (hasConflicts) {
      const shown = conflicts.slice(0, 6);
      const more = conflicts.length - shown.length;
      summary = html`<div class="merge-summary">
        <div><span class="warn">⚠ ${conflicts.length} file${conflicts.length === 1 ? '' : 's'} will conflict</span><span class="dim"> · ${commitWord(p.behind)}</span></div>
        <div class="merge-conflicts">
          ${shown.map((f) => html`<div class="merge-conflict-file mono">${f}</div>`)}
          ${more > 0 && html`<div class="dim">and ${more} more file${more === 1 ? '' : 's'}</div>`}
        </div>
        <div class="dim">merging opens Source Control so you can resolve conflicts and Commit or Abort</div>
      </div>`;
    } else {
      summary = html`<div class="merge-summary"><span>3-way merge</span><span class="dim"> · ${commitWord(p.behind)}</span></div>`;
    }
  }

  return html`<${Modal} title=${title} onClose=${() => { st.closeMerge(); redraw(); }}>
    <div class="merge-dir">
      <span class="merge-pill mono">${refLabel}</span>
      <span class="dim merge-arrow">→</span>
      <span class="merge-pill mono ok">${into}</span>
    </div>
    ${p && p.altRef && html`<div class="merge-ref-switch">
      <div class="merge-ref-tabs">
        ${[p.ref, p.altRef].sort((a, b) => (b.startsWith('origin/') ? 1 : 0) - (a.startsWith('origin/') ? 1 : 0)).map((ref) => html`<button class=${'sym-tab' + (ref === p.ref ? ' on' : '')} disabled=${!!m.busy || m.previewLoading}
          onMouseDown=${(e) => { e.preventDefault(); st.toggleMergeRef(ref); }}>${ref}</button>`)}
      </div>
      ${p.refHint && html`<span class="dim merge-ref-hint">${p.refHint}</span>`}
    </div>`}
    ${op && html`<div class="warn pad branch-note merge-op-bar">
      <span>a <b>${op}</b> is in progress: finish or abort it first</span>
      <button class="link" onMouseDown=${(e) => { e.preventDefault(); st.openSCMFromMerge(); }}>Open Source Control</button>
    </div>`}
    <div class="scroll merge-body">
      ${m.previewLoading && html`<div class="dim pad">${spinner()} checking merge with ${m.previewBranch}…</div>`}
      ${!m.previewLoading && summary}
      ${!m.previewLoading && p && dirty > 0 && p.status !== 'up-to-date' && html`<div class="warn merge-warn">working tree has ${dirty} uncommitted file${dirty === 1 ? '' : 's'} · git will refuse if the merge touches them</div>`}
      ${!m.previewLoading && p && p.commits && p.commits.length > 0 && html`<div class="merge-commits">
        <div class="dim merge-commits-head">incoming commits</div>
        ${p.commits.map((c) => html`<div class="merge-commit-row">
          <span class="dim mono merge-sha">${c.short}</span>
          <span class="merge-subj">${c.subject}</span>
          <span class="dim merge-meta">${[c.author, c.age].filter(Boolean).join(' · ')}</span>
        </div>`)}
        ${p.behind > p.commits.length && html`<div class="dim merge-more">and ${p.behind - p.commits.length} more commit${p.behind - p.commits.length === 1 ? '' : 's'}</div>`}
      </div>`}
    </div>
    <div class="changed-foot">
      ${m.busy ? html`<div class="warn">${spinner()} ${m.busy}…</div>`
        : m.err ? html`<pre class="error branch-err">${m.err}</pre>` : null}
      <div class="merge-actions">
        <button class=${'run-btn' + (hasConflicts ? ' merge-warn-btn' : '')} disabled=${!can}
          onMouseDown=${(e) => { e.preventDefault(); st.confirmMerge(); }}>${hasConflicts ? 'Merge with conflicts' : 'Merge'}</button>
        <button class="plain" disabled=${!!m.busy}
          onMouseDown=${(e) => { e.preventDefault(); st.fetchMerge(); }}>Fetch origin</button>
        <button class="plain" disabled=${!!m.busy}
          onMouseDown=${(e) => { e.preventDefault(); st.backToMergeList(); }}>Back</button>
      </div>
      <div class="overlay-keys"><${Keys} list=${[
        ...(can ? [['enter', hasConflicts ? 'merge with conflicts' : 'merge']] : []),
        ...(p && p.altRef ? [['tab', 'use ' + p.altRef]] : []),
        ['ctrl+r', 'fetch origin'],
        ['esc', 'back'],
      ]} /></div>
    </div>
  <//>`;
}

// BaseTitle is R's "in feat vs origin/develop @ abc1234 (working tree)",
// its "vs origin/develop" a button that opens b.
function BaseTitle({ title }) {
  const i = title.startsWith('vs ') ? 0 : title.indexOf(' vs ') + 1;
  const j = title.indexOf(' @ ', i);
  if (i < 0 || j < 0 || !S.caps.branches) return html`<span class="dim">${title}</span>`;
  return html`<span class="dim">${title.slice(0, i)}</span><button class="link base-link" title="b compares with another branch"
    onClick=${() => { st.openBase(); }}>${title.slice(i, j)}</button><span class="dim">${title.slice(j)}</span>`;
}

function TagsOverlay() {
  const t = S.tags;
  const [checked, actions] = st.tagsRun();
  return html`<${Modal} title="run tags" api=${S.flags.api}>
    <div class="query">
      <span class="prompt">></span>
      <input value=${t.query} placeholder="find tag" spellcheck=${false} autocomplete="off" autocapitalize="off" autocorrect="off" readOnly=${t.options}
        ref=${(e) => e && !t.options && document.activeElement !== e && !st.pageFindHasKeys() && e.focus()}
        onInput=${(e) => st.setTagsQuery(e.currentTarget.value)}
        onKeyDown=${(e) => {
          const k = st.keyName(e);
          if (t.options) return;
          if (k === 'esc') { e.preventDefault(); t.options = true; e.currentTarget.blur(); redraw(); }
          else if (k === 'enter') { e.preventDefault(); st.runTags(); redraw(); }
          else if (k === 'space') { e.preventDefault(); st.toggleTag(); redraw(); }
          else if (k === 'up' || k === 'ctrl+p') { e.preventDefault(); t.cursor = Math.max(t.cursor - 1, 0); redraw(); }
          else if (k === 'down' || k === 'ctrl+n') { e.preventDefault(); t.cursor = Math.min(t.cursor + 1, Math.max(t.list.length - 1, 0)); redraw(); }
        }} />
      <span class="dim count">${t.list.length}/${t.total}</span>
    </div>
    <div class="scroll tag-list">
      ${t.list.map((tag, i) => html`<div class=${'tag-row' + (i === t.cursor ? ' sel' : '')}
          ref=${(e) => { if (e && i === t.cursor) scrollNearest(e); }}
          onMouseDown=${(e) => { e.preventDefault(); t.cursor = i; st.toggleTag(); redraw(); }}>
        <span class=${t.checked[tag.name] ? 'ok' : 'dim'}>${t.checked[tag.name] ? '[x]' : '[ ]'}</span>
        <span class="tag-name">${tag.name}</span>
        <span class="dim">${tag.actions.length} action${tag.actions.length === 1 ? '' : 's'}</span></div>`)}
      ${!t.list.length && html`<div class="dim pad">no matches</div>`}
    </div>
    <div class="changed-foot">
      <div>${checked.length ? html`run <b>${checked.join(', ')}</b> <span class="dim">· ${actions} action${actions === 1 ? '' : 's'}</span>` : html`<span class="dim">nothing checked · space checks a tag</span>`}</div>
      <div class=${t.options ? '' : 'faded'}><${RunToggles} /></div>
      <${GitLine} verb="run" />
      ${S.flags.api && html`<div class="dim">the counts are your working tree's</div>`}
      <div class="overlay-keys"><${Keys} list=${t.options
        ? [['d D f a', 'options'], ['space', 'check'], ['enter', 'run'], ['/', 'search'], ['esc', 'close']]
        : [['space', 'check'], ['enter', 'run'], ['↑/↓', 'move'], ['esc', 'run options']]} /></div>
    </div>
  <//>`;
}

// stepTook is "3.2s" or, without tenths, "3s"; "1m 04s" from a minute.
export function stepTook(ms, tenths) {
  const s = Math.floor(ms / 1000);
  if (s >= 60) return Math.floor(s / 60) + 'm ' + String(s % 60).padStart(2, '0') + 's';
  return tenths ? (ms / 1000).toFixed(1) + 's' : s + 's';
}

// CheckSteps are o's steps as the terminal lists them: those done with the
// time they took, the one running with a bar once it can be counted and a
// hint of why, and the labels of those known to come. Until the server says,
// a check is on its first.
function CheckSteps({ o }) {
  const since = Date.now() - o.stepsAt;
  const line = (cls, mark, s, took) => html`<li class=${cls}><span class="cs-mark" aria-hidden="true">${mark}</span><span class="cs-label">${s.label}</span>
    <span>${s.total > 0 && !s.over && html`<span class="cs-bar" aria-hidden="true"><i style=${`width:${100 * Math.min(s.done || 0, s.total) / s.total}%`}></i></span>`}</span>
    <span class="cs-num">${s.total > 0 && (s.done || 0) + '/' + s.total}</span><span class="cs-num dim">${took}</span>
    ${s.hint && !s.over && html`<span class="cs-hint dim">${s.hint}</span>`}</li>`;
  return html`<ol class="check-steps">
    ${o.steps.length === 0 && line('on', spinner(), { label: 'Find what changed against ' + S.boot.defaultBranch }, '')}
    ${o.steps.map((s) => s.over
      ? line('over', '✓', s, stepTook(s.ms, true))
      : line('on', spinner(), s, s.ms + since >= 1000 && stepTook(s.ms + since)))}
    ${o.ahead.map((label) => line('ahead', '○', { label }, ''))}
  </ol>`;
}

// warehouseBills are what a check costs where warehouse time is billed: on
// BigQuery its dry runs are free, as their steps say.
const warehouseBills = {
  databricks: {
    impact: 'This runs on the SQL warehouse, which starts if it is stopped and bills while it runs.',
    cost: 'Query History starts no SQL warehouse. Databricks bills warehouse time, so nothing is estimated before a run.',
  },
  snowflake: {
    impact: 'This runs on the virtual warehouse, which resumes if suspended and bills while it runs.',
    cost: 'Query History is read on the virtual warehouse, which resumes if suspended and bills while it runs. Snowflake bills warehouse time, so nothing is estimated before a run.',
  },
};

function CheckHeader({ which, o, verb }) {
  useTick(o.loading, 100);
  const out = [];
  const what = o.api ? 'the pushed branch' : 'the working tree';
  if (o.loading) {
    const bills = (warehouseBills[S.caps.warehouse] || {})[which];
    out.push(html`<div class="check-running">
      <div>${verb(what)}</div>
      <${CheckSteps} o=${o} />
      ${bills && html`<div class="dim">${bills}</div>`}</div>`);
  } else if (o.err) {
    out.push(html`<pre class="error">${o.err.message}</pre><div class="dim">${o.err.kind !== 'stale' ? 'c tries again' : !S.state || S.state.errors || S.state.compiling ? 'e shows the compile errors' : 'the project compiles now: c checks again'}</div>`);
  } else if (o.report) {
    if (st.checkStale(o)) out.push(html`<div class="warn">⚠ the branch has changed since this was checked at ${o.report.checkedAt} · c checks again</div>`);
    else out.push(html`<div class="dim">checked at ${o.report.checkedAt}${o.report.headLabel ? ' · ' + o.report.headLabel : ''}</div>`);
  }
  return out;
}

const raw = (s) => html`<span dangerouslySetInnerHTML=${{ __html: s || '' }}></span>`;

// The Checks page: I and C fill the window, as settings does, with a tab
// each (ADR 0010). The tables take its width, the words keep to a line
// you can read.
function ChecksPage() {
  const which = S.checks;
  const o = S[which];
  useEffect(() => {
    document.title = S.checksPopout
      ? `xf · ${S.boot.name} · ${which === 'impact' ? 'column impact' : 'query cost'}`
      : 'xf · checks';
    return () => { document.title = 'xf · ' + S.boot.name; };
  }, [S.checksPopout, which, S.boot && S.boot.name]);
  const tabs = st.checksTabs();
  const key = (k) => () => { st.checksKey(k); redraw(); };
  const canPopout = !S.checksPopout;
  const tearLabel = which === 'impact' ? 'Column impact' : 'Query cost';
  const onBarDrag = canPopout ? (e) => {
    if (e.target.closest('button, a, input')) return;
    startTearDrag(e, { label: tearLabel, threshold: 28, onDetach: (dropPos) => st.popoutChecks({ dropPos }) });
  } : null;
  const tab = (w, label, k) => html`<button class=${'tab' + (which === w ? ' on' : '')}
    onPointerDown=${canPopout ? (e) => startTearDrag(e, { label, threshold: 36, verticalOnly: true, onDetach: (dropPos) => st.popoutChecks({ which: w, dropPos }) }) : null}
    onClick=${() => { if (!wasDragged()) key(k)(); }}><kbd>${k}</kbd> ${label}</button>`;
  const against = (api, label) => html`<button class=${'tab' + (o.api === api ? ' on' : '')}
    onClick=${o.api === api ? undefined : key('a')}>${label}</button>`;
  const standInMode = (prodOnly, label) => html`<button class=${'tab' + (!!S.costProdOnly === prodOnly ? ' on' : '')} title="p switches between sizing missing prod tables from dev vs prod only"
    onClick=${!!S.costProdOnly === prodOnly ? undefined : key('p')}>${label}</button>`;
  const showStandInToggle = which === 'cost' && S.caps.warehouse !== 'databricks' && S.caps.warehouse !== 'snowflake';
  const footerKeys = pageTermKeys()
    || [[st.commandsKey, 'commands'], ['j/k', 'scroll'], ...(tabs.length > 1 ? [['tab', 'Impact/Cost']] : []),
      ...(S.caps.terminal ? [[st.termKeyLabel, 'terminal']] : []), ['ctrl+q', S.checksPopout ? 'close' : 'back']];
  return html`<div class=${'app checks-page' + (o.api ? ' api' : '')}>
    <header class=${'set-top' + (canPopout ? ' can-drag' : '')} onPointerDown=${onBarDrag}>
      <h1><span class="badge">XF</span> Checks${o.api && html`<span class="gcp"> · GCP</span>`}</h1>
      <span class="dim">${S.boot.name}</span>
      ${S.checksPopout && html`<button class="link" title="Move Checks back to the project window" onClick=${() => st.dockChecks()}>↙ dock</button>`}
      ${tabs.length > 1 && html`<span class="set-tabs" role="group" aria-label="Check">${tabs.map((w) => w === 'impact' ? tab(w, 'Column impact', 'I') : tab(w, 'Query cost', 'C'))}</span>`}
      <span class="spacer"></span>
      ${S.caps.branches && html`<button class="link base-link" title="b compares with another branch" onClick=${key('b')}><kbd>b</kbd> vs ${S.boot.defaultBranch}</button>`}
      ${showStandInToggle && html`<span class="set-tabs" role="group" aria-label="Missing prod tables"><span class="tab-key"><kbd>p</kbd></span>${standInMode(false, 'Dev stand-ins')}${standInMode(true, 'Prod only')}</span>`}
      ${S.caps.api && html`<span class="set-tabs" role="group" aria-label="Checked from"><span class="tab-key"><kbd>a</kbd></span>${against(false, 'Working tree')}${against(true, 'Pushed branch')}</span>`}
      <button class="run-btn" disabled=${!o.report || o.loading} onClick=${key('y')}><kbd>y</kbd> Copy Markdown</button>
      <button class="run-btn" disabled=${o.loading} onClick=${key('c')}><kbd>c</kbd> Check again</button>
      ${canPopout && html`<button class="link sc-popout-btn" title="Move Checks into its own window — click or drag out"
        onPointerDown=${(e) => startTearDrag(e, { label: tearLabel, threshold: 20, onDetach: (dropPos) => st.popoutChecks({ dropPos }) })}
        onClick=${() => { if (!wasDragged()) st.popoutChecks(); }}>↗ pop out</button>`}
      <${WindowsPill} />
      <button class="link set-close" onClick=${() => { if (S.checksPopout) st.closeChecksPopout(); else { st.closeChecks(); redraw(); } }}>× close</button>
    </header>
    <${WithTerm}>
      <div class="checks-main">
        <div class="changed-head"><${CheckHeader} which=${which} o=${o} verb=${which === 'impact'
          ? (w) => `checking the column impact of ${w} against ${S.boot.defaultBranch}…`
          : (w) => `estimating what ${w} changes against ${S.boot.defaultBranch} would scan…`} /></div>
        ${which === 'impact' ? html`<${ImpactReport} o=${o} />` : html`<${CostReport} o=${o} />`}
        <${GitLine} verb="check" />
      </div>
    <//>
    <div class="footer set-footer"><${Keys} list=${footerKeys} />
      <span class="spacer"></span>${S.flash && html`<span class="warn">${S.flash}</span>`}</div>
    ${S.overlay === 'palette' && html`<${Palette} />`}
    ${S.overlay === 'projects' && html`<${Picker} overlay=${true} />`}
    ${S.overlay === 'prod' && S.prod && html`<${ProdPrompt} />`}
    ${S.overlay === 'base' && S.base && html`<${BaseOverlay} />`}
  </div>`;
}

// pageTermShown says the page (the Checks page or the settings) shows its
// terminal. Settings opens outside a project too, which has no shells.
const pageTermShown = () => S.mode === 'project' && S.caps.terminal && S[st.termPage() + 'Term'];
const termZoomKey = () => (st.onMac ? '⌘z' : 'alt+z');

// pageTermKeys are the footer's keys while the page's terminal has the
// keys, else null.
export function pageTermKeys() {
  if (!pageTermShown() || !st.termFocused()) return null;
  return [[termZoomKey(), S[st.termPage() + 'TermZoomed'] ? 'unzoom' : 'zoom'], [st.logTabLabel, 'next tab'], ['ctrl+shift+`', 'new'], [st.termCloseLabel, 'close'], [st.termKeyLabel, 'hide']];
}

// WithTerm is what the Checks page or the settings shows (children), and
// under it, or beside it with the panel on the right, its terminal while
// ctrl+` shows it: the project's shells, the log pane's terminal tab's. A
// click in it gives it the keys; outlined while it has them.
export function WithTerm({ children }) {
  const page = st.termPage();
  const shown = pageTermShown();
  const zoomed = shown && S[page + 'TermZoomed'];
  const right = st.panelRight() && !zoomed;
  const size = page + 'TermRight';
  return html`<div class=${'page-split' + (right ? ' panel-right' : '') + (zoomed ? ' term-zoomed' : '')}>
    ${children}
    ${shown && right && html`<${PanelVSplitter} id=${size} paneSelector=".page-term" containerSelector=".page-split" />`}
    ${shown && html`<${Pane} cls="page-term" focused=${st.termFocused()} style=${right ? sizedRight(size, false) : ''}
        title=${html`${termTabs(page)}<span class="dim"> · ${termZoomKey()} ${zoomed ? 'unzooms' : 'zooms'} · ${st.termKeyLabel} hides</span>`}
        tabs=${panelPosBtn(zoomed)}>
      <div class="page-term-body" onfocusin=${() => redraw()} onfocusout=${() => redraw()}><${TermBody} focused=${st.takePageTermFocus()} /></div><//>`}
  </div>`;
}

// A table scrolls sideways in its own box, so the page never does.
const wrapTable = (t) => html`<div class="table-wrap">${t}</div>`;

function ImpactChanged({ row }) {
  if (!row.Changes || row.Changes.length === 0) return raw(row.Changed);
  return html`<div class="imp-changes">
    ${row.Changes.map((c) => html`<div class=${'imp-change' + (c.Muted ? ' is-muted' : '')}>
      ${c.Label && html`<span class=${'imp-verb imp-verb-' + (c.Verb || 'info')}>${c.Label}</span>`}
      ${c.HTML && html`<span class="imp-change-body">${raw(c.HTML)}</span>`}
      ${c.OnBase && html`<span class="imp-pill imp-pill-base">already on <span class="mono">${c.OnBase}</span></span>`}
    </div>`)}
    ${row.SchemaNote && html`<div class="imp-caveat"><span class="imp-pill imp-pill-warn" title="Columns read statically from the SQL's outermost SELECT list">SQL SELECT fallback</span><span>${row.SchemaNote}</span></div>`}
  </div>`;
}

function ImpactAffectedItem({ a }) {
  if (!a.Kind) {
    return html`<div class=${'imp-item' + (a.ToFix ? ' tofix' : '') + (a.None ? ' dim' : '')}>${raw(a.HTML)}</div>`;
  }
  if (a.Kind === 'none') return html`<div class="imp-none dim">${raw(a.NoteHTML || a.HTML)}</div>`;
  if (a.Kind === 'more') return html`<div class="imp-more dim">${raw(a.NoteHTML || a.HTML)}</div>`;
  const tone = a.Tone ? ' tone-' + a.Tone : '';
  if (a.Kind === 'ownRun' || a.Kind === 'error') {
    const pillCls = a.Tone === 'error' ? ' imp-pill-err' : a.Tone === 'ok' ? ' imp-pill-ok' : a.Tone === 'warn' ? ' imp-pill-warn' : ' imp-pill-base';
    return html`<div class=${'imp-item imp-' + a.Kind + (a.ToFix ? ' tofix' : '') + tone}>
      <div class="imp-item-head">
        <span class="imp-own-title">${raw(a.TargetHTML)}</span>
        ${a.Badge && html`<span class=${'imp-pill' + pillCls}>${a.Badge}</span>`}
      </div>
      ${a.NoteHTML && html`<div class="imp-item-detail">${raw(a.NoteHTML)}</div>`}
    </div>`;
  }
  return html`<div class=${'imp-item imp-reader' + (a.ToFix ? ' tofix' : '') + tone}>
    <div class="imp-item-head">
      <span class=${'imp-target' + (a.External ? ' is-ext' : '')}>${raw(a.TargetHTML)}</span>
      ${a.Link && html`<span class="imp-pill imp-pill-link">${a.Link}</span>`}
      ${a.PassThrough && html`<span class="imp-pill imp-pill-pt">SELECT * pass-through</span>`}
      ${a.NoteHTML && html`<span class=${'imp-status' + (a.Tone ? ' st-' + a.Tone : '')}>${raw(a.NoteHTML)}</span>`}
    </div>
    ${a.ColumnsHTML && html`<div class="imp-item-cols dim">reads ${raw(a.ColumnsHTML)}</div>`}
  </div>`;
}

const pipeShortLabel = { diff: 'Diff', schema: 'Dry-run', readers: 'Readers', verdict: 'Risk' };

export function defaultPipeStep(steps) {
  if (!steps || steps.length === 0) return '';
  const readers = steps.find((s) => s.ID === 'readers' && s.Tone !== 'muted');
  if (readers) return readers.ID;
  const schema = steps.find((s) => s.ID === 'schema');
  return (schema || steps[0]).ID;
}

export function nextPipeState(state, clickedId) {
  if (state.open && state.activeId === clickedId) {
    return { open: false, activeId: state.activeId };
  }
  return { open: true, activeId: clickedId };
}

export function ImpactPipeline({ steps, signature }) {
  const [open, setOpen] = useState(false);
  const [activeId, setActiveId] = useState(() => defaultPipeStep(steps));
  useEffect(() => {
    setActiveId(defaultPipeStep(steps));
  }, [signature]);
  const current = steps.find((s) => s.ID === activeId) || steps[0];
  const onStep = (id) => {
    const next = nextPipeState({ open, activeId: current ? current.ID : activeId }, id);
    setActiveId(next.activeId);
    setOpen(next.open);
  };
  if (!open) {
    return html`<div class="imp-pipe imp-pipe-collapsed">
      <button type="button" class="imp-pipe-summary-lead" aria-expanded="false" onClick=${() => setOpen(true)}>
        <span class="imp-pipe-caret">▸</span><span>How checked</span>
      </button>
      <div class="imp-pipe-summary-flow" role="group" aria-label="How this report was generated">
        ${steps.map((s, i) => html`${i > 0 && html`<span class="imp-pipe-arrow" aria-hidden="true">→</span>`}<button type="button"
            class=${'imp-pipe-chip' + (s.Tone ? ' tone-' + s.Tone : '')}
            title=${s.Heading + ' — click for details'}
            onClick=${() => onStep(s.ID)}>
          <span class="imp-pipe-chip-k">${pipeShortLabel[s.ID] || s.Title}</span>
          <span class="imp-pipe-chip-v">${s.Stat}</span>
        </button>`)}
      </div>
      <button type="button" class="imp-pipe-toggle" aria-expanded="false" onClick=${() => setOpen(true)}>Details ▾</button>
    </div>`;
  }
  const badgeTone = current && current.Tone === 'error' ? ' imp-pill-err'
    : current && current.Tone === 'warn' ? ' imp-pill-warn'
    : current && current.Tone === 'ok' ? ' imp-pill-ok'
    : ' imp-pill-pt';
  return html`<div class="imp-pipe">
    <div class="imp-pipe-bar">
      <span>How this report was generated — click any stage for details</span>
      <button type="button" class="imp-pipe-toggle" aria-expanded="true" onClick=${() => setOpen(false)}>Hide ▴</button>
    </div>
    <div class="imp-pipe-steps" role="group" aria-label="How this report was generated">
      ${steps.map((s, i) => {
        const selected = current && current.ID === s.ID;
        return html`<button type="button" class=${'imp-pipe-step' + (selected ? ' is-active' : '') + (s.Tone ? ' tone-' + s.Tone : '')}
            aria-expanded=${selected} onClick=${() => onStep(s.ID)}>
          <div class="imp-pipe-num"><span>STEP ${s.Number}</span><span>${i < steps.length - 1 ? '→' : '✓'}</span></div>
          <div class="imp-pipe-title">${s.Title}</div>
          <div class="imp-pipe-stat">${s.Stat}</div>
        </button>`;
      })}
    </div>
    ${current && html`<div class="imp-pipe-detail">
      <div class="imp-pipe-detail-head">
        <span>${current.Heading}</span>
        ${current.Badge && html`<span class=${'imp-pill' + badgeTone}>${current.Badge}</span>`}
      </div>
      <div class="imp-pipe-body">${raw(current.BodyHTML)}</div>
      ${current.Chips && current.Chips.length > 0 && html`<div class="imp-pipe-chips">
        ${current.Chips.map((c) => html`<span class="imp-pill">${c}</span>`)}
      </div>`}
      ${current.NotCovered && current.NotCovered.length > 0 && html`<div class="imp-pipe-limits dim">
        <strong>Not covered:</strong> ${current.NotCovered.join(' · ')}
      </div>`}
    </div>`}
  </div>`;
}

export function ImpactReport({ o }) {
  const r = o.report;
  const pg = r && r.page;
  if (!pg) return null;
  // The table names every reader but those it cut off a row.
  const cut = (pg.Rows || []).some((row) => (row.Affected || []).some((a) => a.Kind === 'more'));
  return html`<div class=${'report report-impact' + (o.loading ? ' dimmed' : '')}>
      <h2 class="report-title">${raw(pg.Title)}</h2>
      <p class=${'verdict v-' + pg.Verdict}><b>${raw(pg.Summary)}</b> <span class="dim">${raw(pg.Context)}</span></p>
      ${pg.Pipeline && pg.Pipeline.length > 0
        ? html`<${ImpactPipeline} steps=${pg.Pipeline} signature=${r.signature} />`
        : pg.Explain && html`<p class="explain">${raw(pg.Explain)}</p>`}
      ${r.unset && html`<p class="warn">${r.unset}</p>`}
      ${pg.Access && html`<p class="imp-access"><span class="warn">⚠ ${pg.Access.Text}</span>
        <button type="button" class="run-btn" title=${pg.Access.Request} onClick=${() => { st.copy(pg.Access.Request, 'copied a request to send to an admin'); }}>Copy a request for an admin</button></p>`}
      ${r.empty ? pg.Verdict !== 'none' && html`<p class="dim">No table, view or incremental table changed.</p>` : wrapTable(html`<table class="grid ledger">
        <thead><tr><th>#</th><th></th><th>Model</th><th>What changed</th><th>Who is affected</th></tr></thead>
        <tbody>${pg.Rows.map((row) => html`<tr>
          <td class="dim">${row.Number}</td><td><span class=${'mark m-' + row.Class}>${row.Label}</span></td>
          <td class="imp-model">${raw(row.Model)}</td><td><${ImpactChanged} row=${row} /></td>
          <td><div class="imp-affected">${(row.Affected || []).map((a) => html`<${ImpactAffectedItem} a=${a} />`)}</div></td></tr>`)}</tbody>
      </table>`)}
      ${pg.ReadersTotal > 0 && html`<details class="imp-every" open=${cut}><summary>Every reader <span class="dim">(${pg.ReadersTotal})</span></summary>
        ${wrapTable(html`<table class="grid imp-readers"><thead><tr><th>Reader</th><th>Reads</th><th>Of</th><th>On this branch</th></tr></thead>
        <tbody>${(pg.Readers || []).map((e) => html`<tr><td class="imp-model">${raw(e.Reader)}</td><td>${raw(e.Reads)}</td><td class="imp-model"><span class="dim">${e.Row} · </span>${raw(e.Of)}</td><td class="dim">${raw(e.Note)}</td></tr>`)}
        ${pg.MoreReaders > 0 && html`<tr><td class="dim">+${pg.MoreReaders} more</td><td></td><td></td><td></td></tr>`}</tbody></table>`)}</details>`}
      <div class="legend">${(pg.Legend || []).map((l) => html`<span><span class=${'mark m-' + l.Class}>${l.Label}</span> ${l.Text}</span>`)}</div>
      ${(pg.Notes || []).filter((n) => !r.unset || n.replace(/<[^>]*>/g, '') !== r.unset.slice(2)).map((n) => html`<p class="dim small">${raw(n)}</p>`)}
    </div>`;
}

// costCells are a figure's scans and dollars, in classes scans and cost;
// a new action's change is marked new.
const costCells = (f, scans, cost = scans) => f.scans === 'new'
  ? html`<td class="num"><span class="mark m-new">new</span></td><td class="num"></td>`
  : html`<td class=${'num ' + scans}>${f.scans}</td><td class=${'num ' + cost}>${f.cost}</td>`;

// costTrend is the class of a change that way: more red, less green.
const costTrend = { up: 'error', down: 'ok', same: 'dim', new: '' };

// FilterWarnings are the partition filters a model's query is missing, for
// under its name.
const FilterWarnings = ({ list }) => (list || []).map((w) => html`<div class="cost-warn">⚠ ${w}</div>`);

// CostVerdict is what a run of the branch comes to, coloured as the impact
// report's verdict is; a report with nothing in it has none.
const CostVerdict = ({ r }) => r.summary && html`<p class=${'verdict v-' + (r.verdict || 'none')}><b>${r.summary}</b></p>`;

// CostTable is the estimated actions as the text report lays them out:
// what each scanned and cost at the merge-base, on the branch, and the
// change, with their total; a note too long for a row is numbered on it
// and said once under the table.
function CostTable({ r }) {
  const notes = r.rows.some((x) => x.notes);
  const groups = r.baseLabel ? 3 : 1;
  const row = (x, total) => html`
    ${r.baseLabel && costCells(x.base, 'dim')}
    ${costCells(x.head, 'counted', total ? 'counted' : 'dim')}
    ${r.baseLabel && costCells(x.change, 'change ' + (costTrend[x.trend] ?? 'dim'))}`;
  return html`${wrapTable(html`<table class="grid cost-table">
      <thead><tr><th rowspan="2" class=${r.dataset ? 'mono as-is' : ''} title=${r.dataset ? 'Every action is in this dataset' : ''}>${r.dataset || 'Action'}</th>
        ${r.baseLabel && html`<th colspan="2" class="run as-is" title="The same action at the merge-base, dry run now">${r.baseLabel}</th>`}
        <th colspan="2" class="run as-is" title="Dry-run estimate of each changed action on this branch; nothing was run">${r.headLabel}</th>
        ${r.baseLabel && html`<th colspan="2" class="run" title="Against the same action at the merge-base">Change</th>`}
        ${notes && html`<th rowspan="2">Notes</th>`}</tr>
        <tr>${Array.from({ length: groups }, () => html`<th class="num">Scans</th><th class="num">Cost</th>`)}</tr></thead>
      <tbody>${r.rows.map((x) => {
        const extra = x.standIns && x.standIns.length > 0 && x.notes
          ? x.notes.split(' · ').filter((s) => !s.startsWith('dev stand-in:')).join(' · ')
          : '';
        return html`<tr><td class="mono">${x.name}${x.marks && html`<sup class="fn">${x.marks.join(' ')}</sup>`}<${FilterWarnings} list=${x.warnings} /></td>
          ${row(x, false)}${notes && html`<td class="dim">${x.standIns && x.standIns.length > 0
            ? html`<span class="cost-notes">${extra && html`<span>${extra}</span>`}${x.standIns.map((s) => html`<span class="standin-pill" title=${'Read from dev copy ' + s.table}>dev stand-in${s.built ? ' · built ' + s.built : ''}</span>`)}</span>`
            : x.notes}</td>`}</tr>`;
      })}</tbody>
      <tfoot><tr><td>Total</td>${row(r.totalRow, true)}${notes && html`<td></td>`}</tr></tfoot>
    </table>`)}
    ${r.footnotes && html`<ol class="cost-footnotes dim">${r.footnotes.map((n) => html`<li>${n}</li>`)}</ol>`}`;
}

function CostSafety({ r }) {
  if (!(r.prodRisks && r.prodRisks.length) && !(r.prerequisites && r.prerequisites.length) && !r.prodUnbuiltNote) return null;
  return html`<div class="cost-safety-wrap">
    ${r.prodRisks && r.prodRisks.length > 0 && html`<div class="cost-safety risk">
      <div class="cost-safety-head"><span class="mark m-fix">prod breakage risk</span> <span>Existing prod ${r.prodRisks.length === 1 ? 'table reads a table' : 'tables read tables'} missing in prod</span></div>
      <ul>${r.prodRisks.map((x) => html`<li>Next prod run of ${tableName(x.action)} will fail unless ${tableName(x.missing)} is built first${x.hint && html` <span class="dim small">(${x.hint})</span>`}</li>`)}</ul>
    </div>`}
    ${r.prerequisites && r.prerequisites.length > 0 && html`<div class="cost-safety prereq">
      <div class="cost-safety-head"><span class="mark m-review">prerequisite</span> <span>External ${r.prerequisites.length === 1 ? 'table declared on this branch is' : 'tables declared on this branch are'} missing in prod — load before running</span></div>
      <ul>${r.prerequisites.map((p) => html`<li>${tableName(p.table)}${p.from && html` <span class="dim small">retargeted from ${tableName(p.from)}</span>`}${p.fileName && html` <span class="dim small">in <span class="mono">${p.fileName}</span></span>`}${p.sizedFromDev && html` <span class="standin-pill">sized on dev's copy</span>`}</li>`)}</ul>
    </div>`}
    ${r.prodUnbuiltNote && html`<p class="warn">⚠ ${r.prodUnbuiltNote}</p>`}
  </div>`;
}

function CostReport({ o }) {
  const r = o.report && o.report.report;
  if (!r) return null;
  if (r.past) return html`<${PastRuns} o=${o} r=${r} />`;
  return html`<div class=${'report' + (o.loading && !o.report.basePending ? ' dimmed' : '')}>
      <${CostVerdict} r=${r} />
      ${r.compared && html`<div>${r.compared}</div>`}
      ${(r.dryRunIn || r.compiled) && html`<div class="dim">${[
        r.dryRunIn && html`dry run in <span class="fg">${r.dryRunIn}</span>`,
        r.compiled && `compiled with ${r.compiled}`,
      ].filter(Boolean).map((x, i) => html`${i ? ' · ' : ''}${x}`)}</div>`}
      ${r.explain && html`<p class="explain">${raw(r.explain)}</p>`}
      ${r.fromDev && html`<div class="dim">${r.fromDev}</div>`}
      ${r.unset && html`<p class="warn">${r.unset}</p>`}
      <${CostSafety} r=${r} />
      ${r.empty ? html`<p class="dim">${r.empty}</p>` : r.rows.length > 0 ? html`<${CostTable} r=${r} />` : null}
      ${r.later && html`<p class="dim">${r.later}</p>`}
      ${r.baseError && html`<p class="warn">${r.baseError}</p>`}
      ${r.notEstimated && html`<${NotEstimated} n=${r.notEstimated} />`}
      <p class="dim small">${r.footnote}</p>
    </div>`;
}

// PastRuns is a Databricks cost report (ADR 0042): each changed model's
// latest run from Query History, with no estimate and no dollar figure.
function PastRuns({ o, r }) {
  const p = r.past;
  return html`<div class=${'report' + (o.loading ? ' dimmed' : '')}>
      <${CostVerdict} r=${r} />
      ${r.compared && html`<div>${r.compared}</div>`}
      <p class="explain">${p.line}</p>
      ${r.unset && html`<p class="warn">${r.unset}</p>`}
      ${p.why && html`<p class="warn">⚠ ${p.why}</p>`}
      ${r.empty ? html`<p class="dim">${r.empty}</p>` : wrapTable(html`<table class="grid">
        <thead><tr><th>Model</th><th>Type</th><th title="When its latest build with this target started">Last run</th><th class="num">Took</th>
          <th class="num" title="What the run read">Read</th>${!p.noReadRows && html`<th class="num" title="The rows the run read">Rows read</th>`}<th>Warehouse</th></tr></thead>
        <tbody>${p.rows.map((x) => x.note
          ? html`<tr><td class="mono">${x.action}<${FilterWarnings} list=${x.warnings} /></td><td class="dim">${x.type}</td><td class="dim" colspan=${p.noReadRows ? 4 : 5}>${x.note}</td></tr>`
          : html`<tr><td class="mono">${x.action}<${FilterWarnings} list=${x.warnings} /></td><td class="dim">${x.type}</td><td>${/^https?:\/\//.test(x.queryUrl || '') ? html`<a href=${x.queryUrl} target="_blank" rel="noopener" title="Open query in workspace history">${x.when}</a>` : x.when}</td><td class="num">${x.took}</td>
            <td class="num">${x.read}</td>${!p.noReadRows && html`<td class="num">${x.readRows}</td>`}<td class="dim">${x.warehouse}</td></tr>`)}</tbody>
      </table>`)}
      <p class="dim small">${r.footnote}</p>
    </div>`;
}

// tableName draws dataset.name with the dataset dim, so the names stand out.
const tableName = (t) => {
  const i = t.lastIndexOf('.');
  return html`<span class="mono"><span class="dim">${t.slice(0, i + 1)}</span>${t.slice(i + 1)}</span>`;
};
const chipClass = { new: 'm-new', neverBuilt: 'm-low', prereq: 'm-review', missing: 'm-fix', other: 'm-none' };

// NotEstimated is the actions C couldn't price, grouped by root cause:
// 1. Root-cause missing tables (with direct + transitive cascades).
// 2. Legacy per-action Missing / Waiting tables (when Roots aren't provided).
// 3. Columns added on this branch, with the actions waiting on each.
// 4. Other reasons (external tables, scripts), grouped by why.
function NotEstimated({ n }) {
  const where = n.where || 'BigQuery';
  return html`<h3>Not estimated <span class="dim">${n.count} ${n.count === 1 ? 'action' : 'actions'}, not in the total</span></h3>
    <div class="cost-chips">${n.chips.map((c) => html`<span class=${'mark ' + (chipClass[c.kind] || 'm-none')}>${c.text}</span>`)}</div>
    ${n.roots && n.roots.length > 0 && wrapTable(html`<table class="grid not-estimated missing-alert">
      <thead><tr><th>Root cause missing in <span class="as-is">${where}</span></th><th>Status</th><th>Blocks</th></tr></thead>
      <tbody>${n.roots.map((g) => html`<tr>
        <td>${tableName(g.table)}</td>
        <td class="status"><span class=${'mark ' + (chipClass[g.kind] || 'm-review')}>${g.status}</span>
          ${g.note && html`<span class="dim small">${g.note}</span>`}</td>
        <td><div class="cost-deps">
          ${(g.direct || []).map((a) => html`<span class="cost-dep">${tableName(a)}</span>`)}
          ${(g.via || []).map((v) => html`<span class="cost-via"><span class="dim small">via</span> ${tableName(v.table)} <span class="dim">→</span> ${v.actions.map((a) => html`<span class="cost-dep">${tableName(a)}</span>`)}</span>`)}
        </div></td></tr>`)}</tbody>
    </table>`)}
    ${n.missing && wrapTable(html`<table class="grid not-estimated missing-alert">
      <thead><tr><th>Reads a missing table</th><th>Type</th><th>Missing in <span class="as-is">${where}</span></th><th>Status</th></tr></thead>
      <tbody>${n.missing.map((x) => html`<tr>
        <td>${x.assertions
          ? html`<details><summary class="dim">${x.assertions.length} assertions</summary>${x.assertions.map((a) => html`<div>${tableName(a)}</div>`)}</details>`
          : tableName(x.action)}</td>
        <td class="dim">${x.type}</td><td>${tableName(x.reads)}</td>
        <td class="status"><span class=${'mark ' + (chipClass[x.kind] || 'm-review')}>${x.status}</span>
          <span class="dim small">${x.note}</span></td></tr>`)}</tbody>
    </table>`)}
    ${n.waiting && wrapTable(html`<table class="grid not-estimated">
      <thead><tr><th>New table on this branch (not built in <span class="as-is">${where}</span> yet)</th><th>Blocks (${n.waits})</th></tr></thead>
      <tbody>${n.waiting.map((g) => html`<tr>
        <td>${tableName(g.reads)} <span class="mark m-new" title="A dry run needs every table it reads to exist. A table this branch adds exists only once a run builds it.">not built yet</span></td>
        <td><div class="cost-deps">${(g.actions || []).map((a) => html`<span class="cost-dep">${tableName(a.action)} <span class="dim small">${a.type}</span></span>`)}${g.assertions && g.assertions.length > 0 && html`<details class="cost-asserts"><summary class="dim">${g.assertions.length} ${g.assertions.length === 1 ? 'assertion' : 'assertions'}</summary><div class="cost-assert-list">${g.assertions.map((a) => html`<div>${tableName(a)}</div>`)}</div></details>`}</div></td></tr>`)}</tbody>
    </table>`)}
    ${n.columns && wrapTable(html`<table class="grid not-estimated">
      <thead><tr><th>New column on this branch (not built in <span class="as-is">${where}</span> yet)</th><th>Blocks (${n.columns.reduce((s, g) => s + g.actions.length, 0)})</th></tr></thead>
      <tbody>${n.columns.map((g) => html`<tr>
        <td><span class="mono">${g.column}</span> <span class="dim">of</span> ${tableName(g.table)} <span class="mark m-new" title="A dry run reads the tables in BigQuery, which have a column this branch adds only once a run builds them.">not built yet</span></td>
        <td><div class="cost-deps">${g.actions.map((a) => html`<span class="cost-dep">${tableName(a.action)} <span class="dim small">${a.type}</span></span>`)}</div></td></tr>`)}</tbody>
    </table>`)}
    ${n.other && wrapTable(html`<table class="grid not-estimated">
      <thead><tr><th>Why BigQuery gave no byte count</th><th>Actions (${n.other.reduce((s, g) => s + g.actions.length, 0)})</th></tr></thead>
      <tbody>${n.other.map((g) => html`<tr>
        <td class="dim">${g.why}</td>
        <td><div class="cost-deps">${g.actions.map((x) => html`<span class="cost-dep">${tableName(x.action)} <span class="dim small">${x.type}</span>${x.new && html` <span class="mark m-new">new</span>`}</span>`)}</div></td></tr>`)}</tbody>
    </table>`)}`;
}

function ProdPrompt() {
  const p = S.prod;
  const busy = st.prodBusy(p);
  useTick(p.saving, 100);
  const key = (e) => {
    e.stopPropagation(); // the prompt has the keys
    if (e.key === 'Escape') { e.preventDefault(); st.answerProd(true); }
  };
  const errLines = p.err ? p.err.trim().split('\n').slice(0, 2).join('\n') : '';
  const empty = !prodOptionsOf(p);
  return html`<${Modal} title=${p.after === 'open' ? 'where does prod live?' : 'compare with prod'} onClose=${() => st.answerProd(true)}>
    <div class="prod" tabindex="-1" onKeyDown=${key}>
      <p class="dim">The checks compare the branch with the tables this project's prod runs build. Left empty, they use its default targets: if those are dev tables, a run of the branch there hides what it drops.</p>
      <p>Where this project's prod runs build:</p>
      <${ProdForm} holder=${p} options="" disabled=${busy} focus=${true} suggest=${true}
        onInput=${() => { p.err = ''; }} onDone=${(enter) => { if (enter) st.answerProd(false); }} />
      ${p.saving && html`<p class="warn">${spinner()} ${empty ? 'saving…' : 'compiling with these options…'}</p>`}
      ${p.err && html`<pre class="error">${errLines}</pre><p class="dim">More flags are flags of dataform compile, such as --vars=env=prod.</p>`}
      <div class="buttons">
        <button class="run-btn" disabled=${busy} onClick=${() => st.answerProd(false)}><kbd>enter</kbd> save to .xf/config.json</button>
        <button class="plain" disabled=${busy} onClick=${() => st.answerProd(true)}><kbd>esc</kbd> not now</button>
      </div>
    </div>
  <//>`;
}

// WatchPrompt takes the ID (or console URL) of a workflow xf did not start,
// to follow it and show what each of its BigQuery jobs cost.
function WatchPrompt() {
  const w = S.watch;
  useTick(w.busy, 100);
  const key = (e) => {
    e.stopPropagation(); // the prompt has the keys
    if (e.key === 'Escape') { e.preventDefault(); st.closeWatch(); redraw(); return; }
    if (e.key === 'Enter') { e.preventDefault(); st.submitWatch(); }
  };
  return html`<${Modal} title="watch a workflow" onClose=${() => st.closeWatch()} api=${true}>
    <div class="prod" tabindex="-1" onKeyDown=${key}>
      <p class="dim">Paste the ID of a workflow, or the URL of its page in the Cloud console. xf adds it to the history as external and shows what each action's BigQuery job cost; if it is still running, xf follows it until it ends.</p>
      <label class="opt on">
        <span class="prompt">></span>
        <input class="text" value=${w.input} placeholder="1700000000-aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee" spellcheck=${false} autocomplete="off" autocapitalize="off" autocorrect="off" disabled=${w.busy}
          ref=${(e) => e && !w.busy && document.activeElement !== e && !st.pageFindHasKeys() && e.focus()}
          onInput=${(e) => { w.input = e.currentTarget.value; w.err = ''; }} /></label>
      <p class="dim small">An ID alone is looked for in this project's Dataform repository; the URL says which repository, location and project.</p>
      ${w.busy && html`<p class="warn">${spinner()} looking it up…</p>`}
      ${w.err && html`<p class="error">${w.err}</p>`}
      <div class="buttons">
        <button class="run-btn" disabled=${w.busy} onClick=${() => st.submitWatch()}><kbd>enter</kbd> watch</button>
        <button class="plain" onClick=${() => { st.closeWatch(); redraw(); }}><kbd>esc</kbd> cancel</button>
      </div>
    </div>
  <//>`;
}

// EditorPicker changes the editor o opens files with: a window editor on
// PATH, or a command of your own, saved for every project or this one.
function EditorPicker() {
  const e = S.editor;
  useTick(e.saving, 100);
  const rows = st.editorRows();
  const custom = rows[e.cursor] && rows[e.cursor].custom;
  return html`<${Modal} title="editor for o" onClose=${() => { S.overlay = null; S.editor = null; redraw(); }}>
    <div class="editor-pick">
      ${e.loading ? html`<p class="dim">…</p>` : html`
        <p class=${e.blocked ? 'warn' : ''}>${e.blocked
          ? html`o opens files with <code>${e.current}</code>, which runs in a terminal, so xf web can't open it. Pick an editor with a window:`
          : html`o opens files with <code>${e.current}</code>${e.usable ? '' : ', which xf web can\'t run'}. Pick another:`}</p>
        <p class="dim small">now from ${e.from}. When an editor runs xf lsp (the VS Code extension, neovim's plugin), o uses that one instead.</p>
        <div class="ed-list">
          ${rows.map((r, i) => html`<div class=${'ed-row' + (i === e.cursor ? ' sel' : '') + (r.found ? '' : ' missing')}
              onMouseMove=${() => { if (r.found && e.cursor !== i) { e.cursor = i; redraw(); } }}
              onClick=${() => { if (!r.found) return; e.cursor = i; if (!r.custom) st.pickEditor(); redraw(); }}>
            <span class="lead">${i === e.cursor ? '▸' : ''}</span>
            ${r.custom
              ? html`<span class="ed-name">another command</span>
                  <input class="text" value=${e.custom} placeholder="e.g. code --reuse-window" spellcheck=${false} autocomplete="off" autocapitalize="off" autocorrect="off"
                    ref=${(el) => el && custom && document.activeElement !== el && !st.pageFindHasKeys() && el.focus()}
                    onFocus=${() => { e.cursor = i; redraw(); }}
                    onInput=${(ev) => { e.custom = ev.currentTarget.value; e.err = ''; }}
                    onKeyDown=${(ev) => {
                      const k = st.keyName(ev);
                      if (k === 'enter') { ev.preventDefault(); st.pickEditor(); }
                      else if (k === 'esc') { ev.preventDefault(); S.overlay = null; S.editor = null; redraw(); }
                      else if (k === 'up' || k === 'down' || k === 'tab' || k === 'ctrl+n' || k === 'ctrl+p') {
                        ev.preventDefault();
                        st.editorKey(k === 'ctrl+n' ? 'down' : k === 'ctrl+p' ? 'up' : k);
                        ev.currentTarget.blur();
                        redraw();
                      }
                    }} />`
              : html`<span class="ed-name">${r.name}</span><code class="dim">${r.command}</code>
                  ${r.command === e.current && html`<span class="ok small">current</span>`}
                  ${!r.found && html`<span class="dim small">not on PATH</span>`}`}
          </div>`)}
        </div>
        <label class="ed-scope" onMouseDown=${(ev) => { ev.preventDefault(); e.project = !e.project; redraw(); }}>
          <span class=${e.project ? 'dim' : 'ok'}>${e.project ? '( )' : '(•)'}</span> every project <span class="dim">(your config)</span>
          <span class=${e.project ? 'ok' : 'dim'}>${e.project ? '(•)' : '( )'}</span> this project <span class="dim">(.xf/config.json, shared with the team)</span>
        </label>
        ${e.saving && html`<p class="warn">${spinner()} saving…</p>`}
        ${e.err && html`<p class="error">${e.err}</p>`}`}
      <div class="overlay-keys"><${Keys} list=${[['enter', e.open ? 'save and open the file' : 'save'], ['↑/↓', 'move'], ['tab', 'every project / this one'], ['esc', 'cancel']]} /></div>
    </div>
  <//>`;
}

function Confirm() {
  const o = S.overlay;
  if (o === 'confirmQuit') {
    const r = S.run;
    let ask = `close ${S.boot.name}?`;
    if (r && r.running && r.api) ask = `a run is in progress and carries on in GCP: close ${S.boot.name}?`;
    else if (r && r.running) ask = `a run is in progress: closing cancels it. close ${S.boot.name}?`;
    const others = alsoOpenIn(S.key);
    return html`<${Modal} title="close project" cls="confirm">
      <p class="warn">${ask}</p>
      ${others && html`<p>It is open in ${others} too: ${others.includes(',') || others.includes(' and ') ? 'they go' : 'it goes'} to the project shown before.</p>`}
      ${S.quitUnsaved.length > 0 && html`<p class="warn">${unsavedWords(S.quitUnsaved)}</p>`}
      ${S.quitScratch && html`<p class="warn">a scratch query is running: closing cancels it.</p>`}
      ${S.quitTerm && html`<p class="warn">${S.quitTerm === 'a command' ? 'a command' : html`<code>${S.quitTerm}</code>`} is running in the terminal: closing stops it.</p>`}
      <p class="dim">This tab goes to the project it showed before, or the projects. xf web keeps running: ctrl+c in its terminal, or in the projects page, stops it.</p>
      <div class="buttons"><button class="run-btn" onClick=${() => st.closeProject()}><kbd>y</kbd>/<kbd>ctrl+q</kbd> close</button>
        <button class="plain" onClick=${() => { S.overlay = null; redraw(); }}><kbd>any other key</kbd> stay</button></div>
    <//>`;
  }
  // The projects tab's Close Project, on a project this tab doesn't show.
  if (o === 'confirmClose') {
    const c = S.closeOther;
    if (!c) return null;
    const others = alsoOpenIn(c.key);
    const keep = () => { S.overlay = null; S.closeOther = null; st.say('kept ' + c.name + ' open'); };
    return html`<${Modal} title="close project" cls="confirm" onClose=${keep}>
      <p class="warn">close ${c.name}?</p>
      ${others && html`<p>It is open in ${others}: ${others.includes(',') || others.includes(' and ') ? 'they go' : 'it goes'} to the project shown before.</p>`}
      ${c.unsaved.length > 0 && html`<p class="warn">${unsavedWords(c.unsaved)}</p>`}
      <p class="dim">This tab stays on ${S.boot.name}.</p>
      <div class="buttons"><button class="run-btn" onClick=${() => { S.overlay = null; S.closeOther = null; st.closeListed(c); }}><kbd>y</kbd>/<kbd>enter</kbd> close</button>
        <button class="plain" onClick=${keep}><kbd>any other key</kbd> keep it open</button></div>
    <//>`;
  }
  // The projects tab's Remove Worktree and the palette's (ADR 0032).
  if (o === 'confirmRemoveWorktree') {
    const c = S.removeWorktree;
    if (!c) return null;
    const others = c.key && alsoOpenIn(c.key);
    const keep = () => { if (c.busy) return; S.overlay = null; S.removeWorktree = null; st.say('worktree kept'); };
    // A press keeps the focus where it was, so nothing (the source pane's
    // editor taking its keys back) moves it while the click is under way.
    const hold = (e) => e.preventDefault();
    return html`<${Modal} title="remove worktree" cls="confirm" onClose=${keep}>
      <p class="warn">remove the worktree ${c.name}?</p>
      <p>Its folder${c.folder ? html` <code>${c.folder}</code>` : ''} goes and xf forgets it; its branch stays.${c.key === S.key ? ' This tab goes to the project it showed before.' : ''}${others ? ' It is open in ' + others + ' too.' : ''}</p>
      ${c.unsaved.length > 0 && html`<p class="warn">${unsavedWords(c.unsaved)}</p>`}
      ${c.busy ? html`<p class="warn">${spinner()} removing the worktree…</p>`
        : c.err ? html`<pre class="error branch-err">${c.err}</pre>`
        : c.dirty ? html`<pre class="error branch-err">${c.dirty}</pre><p class="warn">remove it anyway, losing them?</p>`
        : html`<p class="dim">If it holds uncommitted or untracked work, xf names it and asks again.</p>`}
      <div class="buttons"><button class="run-btn danger" disabled=${!!c.busy} onMouseDown=${hold} onClick=${() => st.removeListedWorktree(c)}><kbd>y</kbd>/<kbd>enter</kbd> ${c.err ? 'try again' : c.dirty ? 'remove anyway' : 'remove'}</button>
        <button class="plain" disabled=${!!c.busy} onMouseDown=${hold} onClick=${keep}><kbd>any other key</kbd> keep it</button></div>
    <//>`;
  }
  if (o === 'confirmClear') {
    const n = S.history.rows.length;
    return html`<${Modal} title="clear history" cls="confirm">
      <p class="warn">forget the ${n} kept run${n === 1 ? '' : 's'} of this project?</p>
      <div class="buttons"><button class="run-btn" onClick=${() => { S.overlay = null; st.clearHistory(); }}><kbd>y</kbd> clear</button>
        <button class="plain" onClick=${() => { S.overlay = null; redraw(); }}><kbd>any other key</kbd> keep them</button></div>
    <//>`;
  }
  const c = S.confirm;
  const names = c.names.length > 9 ? [...c.names.slice(0, 8), `… and ${c.names.length - 8} more`] : c.names;
  const f = S.flags;
  const withWhat = f.deps && f.dependents ? 'deps and dependents' : f.deps ? 'deps' : f.dependents ? 'dependents' : '';
  return html`<${Modal} title="⚠ confirm full refresh" cls="confirm amber">
    <p class="warn"><b>Full refresh drops and rebuilds:</b></p>
    <ul class="names">${names.map((n) => html`<li>${n}</li>`)}${withWhat && html`<li class="dim">+ ${c.names.length === 1 ? 'its' : 'their'} ${withWhat}</li>`}</ul>
    <p class="dim">${S.boot.backend === 'dbt' ? 'Incremental models lose their existing rows and seeds are reloaded: both rebuilt from scratch.' : 'Incremental tables lose their existing rows and are rebuilt from scratch.'}</p>
    <div class="buttons"><button class="run-btn danger" onClick=${() => { S.overlay = null; st.launch(c.req); }}><kbd>y</kbd> run full refresh</button>
      <button class="plain" onClick=${() => { S.overlay = null; redraw(); }}><kbd>any other key</kbd> cancel</button></div>
  <//>`;
}

// DeferAsk is what a run asks before it starts with defer to prod, or
// what turning it off offers (ADR 0031).
function DeferAsk() {
  const { ask, remove } = S.deferAsk;
  const detail = ask.detail || [];
  const shown = detail.length > 12 ? [...detail.slice(0, 11), `… and ${detail.length - 11} more`] : detail;
  return html`<${Modal} title=${remove ? 'defer to prod: proxy views' : 'defer to prod'} cls="confirm amber">
    <p class="warn">${ask.title}</p>
    ${shown.length > 0 && html`<ul class="names mono">${shown.map((n) => html`<li>${n}</li>`)}</ul>`}
    ${ask.note && html`<p class="dim">${ask.note}</p>`}
    <div class="buttons">${ask.choices.map((c, i) => html`<button class=${i === 0 ? 'run-btn' : 'plain'} onClick=${() => st.answerDefer(i)}><kbd>${i + 1}</kbd> ${c.label}</button>`)}
      <button class="plain" onClick=${() => st.answerDefer(-1)}><kbd>any other key</kbd> ${remove ? 'keep them' : 'cancel'}</button></div>
  <//>`;
}

function Overlay() {
  switch (S.overlay) {
    case 'palette': return html`<${Palette} />`;
    case 'help': return html`<${Help} />`;
    case 'errors': return html`<${ErrorsOverlay} />`;
    case 'changed': return S.changed && html`<${ChangedOverlay} />`;
    case 'tags': return S.tags && html`<${TagsOverlay} />`;
    case 'branches': return S.branches && html`<${BranchesOverlay} />`;
    case 'base': return S.base && html`<${BaseOverlay} />`;
    case 'merge': return S.merge && html`<${MergeOverlay} />`;
    case 'prod': return S.prod && html`<${ProdPrompt} />`;
    case 'watch': return S.watch && html`<${WatchPrompt} />`;
    case 'editor': return S.editor && html`<${EditorPicker} />`;
    case 'scratchNew': return html`<${NewBox} />`;
    case 'confirmQuit': case 'confirmClose': case 'confirmClear': case 'confirmFull': case 'confirmRemoveWorktree': return html`<${Confirm} />`;
    case 'deferAsk': return S.deferAsk && html`<${DeferAsk} />`;
    case 'projects': return html`<${Picker} overlay=${true} />`;
    case 'sourceConflict': return html`<${SourceConflict} />`;
    case 'gitOutput': return html`<${GitOutput} />`;
    case 'buffers': return html`<${BuffersOverlay} />`;
    case 'python': return st.hooks.pythonOverlay ? st.hooks.pythonOverlay() : null;
    case 'dbxWarehouse': return st.hooks.dbxOverlay ? st.hooks.dbxOverlay() : null;
  }
  return null;
}

// ---- pages ----

// sized is a pane's height as dragged, or nothing to let it size itself;
// a zoomed pane fills the body. A dragged pane still gives way when the
// window is too short for it, as the SQL keeps its minimum.
function sized(id, fill) {
  const h = st.paneSize(id);
  return h && !fill ? `flex:0 1 ${h}px;max-height:none` : '';
}

function sizedRight(id, fill) {
  const w = st.paneSize(id);
  return w && !fill ? `flex:0 1 ${w}px;max-width:none` : '';
}

// Splitter is the handle between two stacked panes, which drags the size
// of the pane id: the one above it, or with below the one under it. A
// double-click gives the pane its own size back.
function Splitter({ id, below }) {
  return html`<div class="splitter" title="drag to resize · double-click to reset"
    onDblClick=${() => { st.setPaneSize(id, 0); redraw(); }}
    onMouseDown=${(e) => {
      e.preventDefault();
      const pane = document.querySelector(`[data-pane="${id}"]`);
      const body = document.querySelector('.body');
      if (!pane || !body) return;
      const y0 = e.clientY, h0 = pane.getBoundingClientRect().height;
      const max = body.getBoundingClientRect().height - 140;
      document.body.classList.add('resizing');
      const move = (ev) => {
        const dy = ev.clientY - y0;
        st.setPaneSize(id, Math.round(Math.min(Math.max(h0 + (below ? -dy : dy), 48), max)));
        redraw();
      };
      const up = () => {
        document.body.classList.remove('resizing');
        window.removeEventListener('mousemove', move);
        window.removeEventListener('mouseup', up);
      };
      window.addEventListener('mousemove', move);
      window.addEventListener('mouseup', up);
    }}><span></span></div>`;
}

// VSplitter is the vertical handle between the full-height source column on
// the left and the inspector + compiled SQL column on the right.
function VSplitter() {
  return html`<div class="v-splitter" title="drag to resize · double-click to reset"
    onDblClick=${() => { st.setPaneSize('source', 0); redraw(); }}
    onMouseDown=${(e) => {
      e.preventDefault();
      const ws = document.querySelector('.workspace');
      if (!ws) return;
      const rect = ws.getBoundingClientRect();
      if (!rect.width) return;
      document.body.classList.add('v-resizing');
      const move = (ev) => {
        const pct = ((ev.clientX - rect.left) / rect.width) * 100;
        st.setPaneSize('source', Math.round(Math.min(Math.max(pct, 25), 75)));
        redraw();
      };
      const up = () => {
        document.body.classList.remove('v-resizing');
        window.removeEventListener('mousemove', move);
        window.removeEventListener('mouseup', up);
      };
      window.addEventListener('mousemove', move);
      window.addEventListener('mouseup', up);
    }}><span></span>${dockHandle(true)}</div>`;
}

// PanelVSplitter is the vertical handle beside the panel when panelPosition
// is right, dragging its width from the left edge.
function PanelVSplitter({ id = 'logRight', paneSelector = '[data-pane="log"]', containerSelector = '.body' }) {
  return html`<div class="v-splitter panel-v-splitter" title="drag to resize · double-click to reset"
    onDblClick=${() => { st.setPaneSize(id, 0); redraw(); }}
    onMouseDown=${(e) => {
      e.preventDefault();
      const pane = document.querySelector(paneSelector);
      const box = document.querySelector(containerSelector);
      if (!pane || !box) return;
      const x0 = e.clientX, w0 = pane.getBoundingClientRect().width;
      const max = Math.max(220, box.getBoundingClientRect().width - 260);
      document.body.classList.add('v-resizing');
      const move = (ev) => {
        const dx = x0 - ev.clientX;
        st.setPaneSize(id, Math.round(Math.min(Math.max(w0 + dx, 220), max)));
        redraw();
      };
      const up = () => {
        document.body.classList.remove('v-resizing');
        window.removeEventListener('mousemove', move);
        window.removeEventListener('mouseup', up);
      };
      window.addEventListener('mousemove', move);
      window.addEventListener('mouseup', up);
    }}><span></span></div>`;
}

// PreviewPane is pane 2 beside a Markdown file: the file rendered
// (markdown.js, ADR 0027).
function PreviewPane() {
  const Body = st.hooks.markdownBody;
  return html`<${Pane} id="sql" focused=${S.focus === 'sql'} cls="sql-pane md-pane" title=${html`preview${S.zoomed === true ? html`<span class="dim"> · zoom (esc)</span>` : ''}`}>
    ${Body ? html`<${Body} />` : html`<div class="dim pad">…</div>`}
  <//>`;
}

// DeferSection is pane 2's list of what defer to prod reads the action's
// upstream tables from (ADR 0031), while it is on.
function DeferSection() {
  const d = S.view && S.view.defer;
  if (!d) return null;
  const rows = d.rows || [];
  let body;
  if (d.loading) body = html`<div class="dim">${spinner()} looking up which upstream tables are built in dev…</div>`;
  else if (d.error) body = html`<div class="warn" title=${d.error}>not applied: ${d.error}</div>`;
  else if (!rows.length) body = html`<div class="dim">no upstream tables to read from prod</div>`;
  else {
    // One line per label and dataset, its tables after it, so a dataset
    // read for several tables is written once.
    body = html`<div class="defer-grid">${st.deferGroups(rows).map((g) => html`
      <span class=${'defer-label defer-' + g.tone}>${g.head}</span>
      <span class="defer-ds mono" onMouseMove=${st.cutTitle(g.ds)}>${g.ds}</span>
      <span class="defer-tables">${g.rows.map((r) => {
        const name = r.prod || r.dev;
        const t = name.slice(name.lastIndexOf('.') + 1);
        return html`<span class="defer-table" title=${r.hover}>${r.url ? html`<a class="mono" href=${r.url} target="_blank" rel="noopener">${t}</a>` : html`<span class="mono">${t}</span>`}${r.note && html`<span class="dim"> ${r.note}</span>`}</span>`;
      })}</span>`)}</div>`;
  }
  const n = rows.filter((r) => r.tone === 'prod' || r.label.startsWith('⚠ prod')).length;
  // A click gives it the keys, so z zooms it.
  return html`<section class=${'pane defer-pane' + (S.focus === 'defer' ? ' focused' : '')} data-pane="defer"
      onMouseDown=${() => { st.setFocus('defer'); redraw(); }}>
    <header class="pane-title"><span class="pane-name">defer to prod${n ? html`<span class="dim"> · ${n} read from prod</span>` : ''}${d.stale ? html`<span class="warn"> · changed on this branch</span>` : ''}${S.zoomed === true && S.focus === 'defer' ? html`<span class="dim"> · zoom (esc)</span>` : ''}</span></header>
    <div class="pane-body defer-body">${body}</div>
  </section>`;
}

// RightPane wraps the right-hand side (actions, lineage, run, compiled SQL)
// as pane 2 when the source pane is on the left. Its title is the number
// alone: the actions pane inside says which action it shows, and its file
// when the source pane doesn't (actionsTitle).
// Zoomed, the way out is at the right end of its top border, clear of the
// title of the pane inside (the body clips a note in the bottom border).
function RightPane({ children }) {
  const rightFocused = ['actions', 'lineage', 'run', 'defer', 'sql'].includes(S.focus);
  return html`<section class=${'pane right-pane' + (rightFocused ? ' right-focused' : '')} data-pane="right"
      onMouseDown=${(e) => { if (e.target === e.currentTarget) { st.setFocus('sql'); redraw(); } }}>
    <header class="pane-title">
      <span class="pane-num">2</span>${S.zoomed === 'pane2' && html`<span class="zoom-hint">zoom (esc)</span>`}
    </header>
    <div class="right-col">${children}</div>
  </section>`;
}

// BranchCheck is the line over the panes that checks the branch: the
// button, what changed and what is billed (ADR 0010). It takes its room
// from the panes, so it is one line, or a few on a narrow window.
export function BranchCheck() {
  if (st.plainFolder() || !(S.caps.impact || S.caps.cost)) return null;
  if (S.branch && !S.branch.length) return null; // not a git repository
  const { count, compared, none } = st.branchLine();
  const [bills, more] = none ? ['', ''] : st.branchBills();
  const names = st.checkNames();
  // A press leaves the focus where it was, so the editor has it on coming
  // back; on the button, enter and space are its own, not the panes'.
  return html`<section class="branch-check" aria-label="Check this branch">
    <button type="button" class="run-btn" aria-describedby=${bills ? 'bc-what bc-bills' : 'bc-what'} title=${names[0].toUpperCase() + names.slice(1) + ' of what this branch changes' + (!bills && more ? '. ' + more : '')}
      onMouseDown=${(e) => e.preventDefault()} onKeyDown=${(e) => { if (e.key === 'Enter' || e.key === ' ') e.stopPropagation(); }}
      onClick=${() => { st.checkBranch(); redraw(); }}>Check this branch</button>
    <span id="bc-what" class=${'bc-what' + (none ? ' bc-none' : '')} title=${none || [count, compared].filter(Boolean).join(' · ')}>${none || html`${count && html`<b>${count}</b>`}${count && compared ? ' · ' : ''}<span class="dim">${compared}</span>`}</span>
    ${bills && html`<span id="bc-bills" class="bc-bills dim" title=${more}>${bills}</span>`}
  </section>`;
}

// Project lays the panes out: when the source pane is open it takes the full
// height on the left (1) while actions, lineage, run and the compiled SQL
// sit inside the right-hand pane (2); the log spans the full width across the bottom.
function Project() {
  const panes = {
    actions: html`<${ActionsPane} fill=${S.zoomed === true} />`, lineage: html`<${SQLPane} />`, run: html`<${RunPane} />`,
    sql: html`<${SQLPane} />`, log: html`<${LogPane} />`, source: html`<${SourcePane} />`, defer: html`<${DeferSection} />`,
  };
  const preview = st.previewShown();
  if (preview) panes.sql = html`<${PreviewPane} />`;
  const rightPane = preview ? html`<${RightPane}>${panes.sql}<//>` : html`<${RightPane}>
    ${panes.actions}
    <${Splitter} id="actions" />
    <${TargetSection} />
    ${panes.defer}
    ${S.caps.run && !(S.view && S.view.external) && panes.run}
    ${panes.sql}
  <//>`;
  const logRight = st.panelRight();
  let body;
  // ⌘z zooms the whole preview panel (S.zoomed 'pane2'), the palette's
  // "View: zoom pane" the section with the keys.
  if (S.zoomed === 'pane2' && ['actions', 'lineage', 'run', 'defer', 'sql'].includes(S.focus) && st.rightShown()) {
    body = html`<div class="body zoomed">${rightPane}</div>`;
  } else if (S.zoomed && panes[S.focus]) {
    body = html`<div class="body zoomed">${panes[S.focus]}</div>`;
  } else {
    body = html`<div class=${'body' + (logRight ? ' panel-right' : '')}>
      ${!SRC.shown ? rightPane : st.rightShown() ? html`<div class="workspace">${panes.source}<${VSplitter} />${rightPane}</div>`
        : html`<div class="workspace right-hidden">${panes.source}${(!st.plainFolder() || preview) && dockHandle(false)}</div>`}
      ${S.showLog && (logRight ? html`<${PanelVSplitter} />` : html`<${Splitter} id="log" below=${true} />`)}
      ${S.showLog && panes.log}
    </div>`;
  }
  // The file tree is a column on the far left, beside everything else
  // (ADR 0006); zoomed, the pane zoomed is all there is. The row is there
  // with the tree hidden too, so cmd+b doesn't remount the panes: the
  // source pane's editor would lose the keys.
  // The rail of icons is left of it (ADR 0035), and goes with a zoom too.
  const tree = st.hooks.treeShown && st.hooks.treeShown() && !S.zoomed;
  body = html`<div class="main-row">${!S.zoomed && html`<${Rail} />`}${tree && html`<${TreePane} />`}${tree && html`<${TreeSplitter} />`}${body}</div>`;
  const compiling = S.state && S.state.compiling;
  return html`<div class="app">
    <div class=${'compile-bar' + (compiling ? ' on' : '')}></div>
    ${st.setupShown() ? !S.zoomed && html`<${SetupHost} />` : !S.setupDismissed && html`<${AuthWarning} cls="project-setup-warn" onDismiss=${() => { S.setupDismissed = true; redraw(); }} />`}
    ${!S.zoomed && html`<${BranchCheck} />`}
    ${body}
    <div class="loc" ref=${() => T.drawn && T.drawn()}></div>
    <${StatusLine} />
    <${Footer} />
    <${Overlay} />
  </div>`;
}

// PickDetail is the selected project's path, under the search and never
// cut: its folder steps back, its own name does not.
function PickDetail({ p, words }) {
  const cut = Math.max(p.path.lastIndexOf('/'), p.path.lastIndexOf('\\')) + 1;
  return html`<div class="pick-detail"><span class="dim">${underline(p.path.slice(0, cut), words)}</span>${underline(p.path.slice(cut), words)}</div>`;
}

// boldCh is the ch a picker column needs for n letters: the selected row's
// are bold, which WebKit draws about 5% wider.
const boldCh = (n) => Math.ceil(n * 1.06) + 1;

// Picker is the projects xf has opened: the page with none open, or with
// overlay the list over a project's page that opens another (ADR 0008).
function Picker({ overlay }) {
  // The columns line up: as wide as the longest name and backend.
  const nameW = boldCh(Math.max(14, ...S.picker.map((p) => (p.child ? p.worktree.length + 3 : p.name.length))));
  // Each project's branch, "…" until the server has read them all.
  const pb = S.pickerBranches;
  const branchOf = (p) => (p.found ? p.branch : pb ? pb[p.root] || '' : '…');
  // A worktree's project under its main checkout's goes by its folder.
  const nameOf = (p) => (p.child ? '└ @' + p.worktree : p.name);
  const branchW = boldCh(Math.min(28, Math.max(1, ...S.picker.map((p) => branchOf(p).length))));
  // No path column: the selected project's path is the line under the
  // search, whole, rather than a column too narrow to tell projects apart.
  const cols = `grid-template-columns:2ch ${nameW}ch ${branchW}ch minmax(9ch,1fr) auto`;
  const words = S.pickerQuery.toLowerCase().split(/\s+/).filter(Boolean);
  // Where enter opens, and shift+enter: over a project as
  // webOpenProjectIn says, on this page here.
  const newTab = overlay && S.openIn === 'new-tab';
  const where = (n) => (n ? 'open in a new tab' : 'open here');
  const ways = st.choices();
  const canGCP = S.fromGCP === 'here' && S.pickerTotal > 0;
  const list = html`<div class="picker-list">
        <div class="query">
          <span class="prompt">></span>
          <input value=${S.pickerQuery} placeholder=${S.pickerTotal ? 'search projects by name, path or tool, or type a path: ~/…' : S.canFind ? 'type a folder to find the projects in it, or a project\'s path: ~/…' : 'type a path to a project: ~/…'}
            spellcheck=${false} autocomplete="off" autocapitalize="off" autocorrect="off"
            ref=${(e) => e && document.activeElement !== e && !st.pageFindHasKeys() && e.focus()}
            onInput=${(e) => st.setPickerQuery(e.currentTarget.value)}
            onBlur=${(e) => { const el = e.currentTarget; setTimeout(() => (S.mode === 'picker' || S.overlay === 'projects') && !T.pick && !st.pageFindHasKeys() && el.focus(), 0); }}
            onKeyDown=${(e) => {
              let k = st.keyName(e);
              if (k === 'enter' && e.shiftKey) k = 'shift+enter';
              if (k === 'Delete' && e.shiftKey) k = 'shift+Delete';
              if (k === 'ctrl+n') k = 'down';
              if (k === 'ctrl+p') k = 'up';
              if (st.pickerKey(k)) { e.preventDefault(); redraw(); }
            }} />
          ${!S.paths && html`<span class="dim count">${S.picker.length}/${S.pickerTotal}</span>`}
          ${!S.paths && S.picker[S.pickerCursor] && html`<${PickDetail} p=${S.picker[S.pickerCursor]} words=${words} />`}
        </div>
        ${S.paths ? html`<${PathRows} />` : html`
        ${!S.picker.length && (S.pickerTotal || !S.canFind
          ? html`<div class="dim pad">${S.pickerTotal ? 'no project matches' + (S.pickerQuery ? ' · esc clears the search' : '') : 'no projects yet · type a path, e.g. ~/repos/…'}</div>`
          : ways.length ? html`<${Choices} ways=${ways} />` : html`<div class="find-empty"><p>No projects yet.</p><${FindButton} /><p class="dim">or type the path to a Dataform or dbt project above</p></div>`)}
        ${S.picker.map((p, i) => html`<div class=${'pick-row' + (i === S.pickerCursor ? ' sel' : '') + (afterOpen(i) ? ' after-open' : '')} style=${cols}
          ref=${(e) => { if (e && i === S.pickerCursor) scrollNearest(e); }}
          onMouseMove=${() => { if (S.pickerCursor !== i) { S.pickerCursor = i; redraw(); } }}
          onClick=${(e) => st.pickProject(i, false, e.shiftKey)}>
        <span class="lead">${i === S.pickerCursor ? '▸' : ''}</span>
        <span class=${'pick-name' + (p.child ? ' pick-child' : '') + (p.found ? ' dim' : '')} title=${p.child ? p.name : undefined} onMouseMove=${p.child ? undefined : st.cutTitle(p.name)}>${underline(nameOf(p), words)}</span><span class="pick-meta"><span class="pick-branch" onMouseMove=${st.cutTitle(branchOf(p))}>${branchOf(p)}</span><span class=${'kind-word ' + toolClass(p.backend)}>${underline(p.backend, words)}</span></span><span class="dim pick-when"><${Badges} p=${p} />${p.when}</span></div>`)}`}
      </div>`;
  const f = S.find;
  const sp = S.scratchPick;
  const canScratch = !!(S.scratchWarehouses && S.scratchWarehouses.length);
  const scKey = canScratch ? [['ctrl+s', 'scratch']] : [];
  // shift+del removes a worktree (ADR 0032).
  const cur = S.picker[S.pickerCursor];
  const rm = cur && cur.worktree ? [['shift+del', 'remove worktree']] : [];
  // On a folder that is no project, enter finds the projects in it.
  const pathRow = S.paths && S.paths[S.pickerCursor];
  const findHere = S.canFind && pathRow && !pathRow.backend && pathRow.search;
  const pathOpen = (here, there) => (findHere ? [['enter', 'find projects in it']] : [['enter', here], ['shift+enter', there]]);
  const keys = f
    ? (f.searching ? [['enter', 'add those found so far'], ['space', 'tick'], ['↑/↓', 'move'], ['esc', 'stop searching']]
      : [['enter', 'add the ticked'], ['space', 'tick'], ['ctrl+a', 'all or none'], ['↑/↓', 'move'], ['esc', 'back']])
    : sp
    ? (overlay
      ? [['enter', where(newTab)], ['shift+enter', where(!newTab)], ['↑/↓', 'move'], ['esc', 'back']]
      : [['enter', 'open'], ['shift+enter', 'new tab'], ['↑/↓', 'move'], ['esc', 'back']])
    : S.leftPick !== null
    ? [['enter', overlay ? 'open in a new tab' : 'open here'], ...(overlay ? [] : [['shift+enter', 'new tab']]), ['del', 'stop'], ['↑/↓', 'move'], ['esc', 'back to the projects']]
    : overlay
    ? (S.paths ? [...pathOpen(where(newTab), where(!newTab)), ['tab', 'complete'], ['ctrl+y', 'copy path'], ...scKey, ['esc', 'close']]
      : [['enter', where(newTab)], ['shift+enter', where(!newTab)], ['↑/↓', 'move'], ['ctrl+y', 'copy path'], ['del', delWord()], ...rm, ...scKey, ['esc', 'close']])
    : S.paths ? [...pathOpen('open', 'new tab'), ['tab', 'complete'], ['↑/↓', 'move'], ['ctrl+y', 'copy path'], ...scKey, ['esc', 'clear'], ['ctrl+c', 'quit']]
      : [['enter', 'open'], ['shift+enter', 'new tab'], ['↑/↓', 'move'], ['ctrl+y', 'copy path'], ['del', delWord()], ...rm, ...scKey, ['esc', 'clear search'], ['ctrl+c', 'quit']];
  const body = f ? html`<${FindList} />` : sp ? html`<${ScratchPick} />` : html`<${Leftovers} />${list}`;
  const scratchBtn = canScratch && !sp && html`<button class="tool scratch-pick-btn" onMouseDown=${(e) => { e.preventDefault(); st.openScratchPicker(); redraw(); }}>Scratch <kbd>ctrl+s</kbd></button>`;
  const sure = S.pickerConfirm;
  const footer = sure && sure.left
    ? html`<div class="footer warn">stop ${st.leftWords(sure.left)}? that xf stops, and what runs in it ends. <kbd>y</kbd> stops it, any other key keeps it</div>`
    : sure && sure.remove && sure.dirty
    ? html`<div class="footer warn">the worktree ${sure.name}: ${sure.dirty}. <kbd>y</kbd> removes it anyway, losing them; any other key keeps it</div>`
    : sure && sure.remove
    ? html`<div class="footer warn">remove the worktree ${sure.name}? its folder${sure.folder ? ' ' + sure.folder : ''} goes and xf forgets it; its branch stays.${sure.key && alsoOpenIn(sure.key) ? ' it is open in ' + alsoOpenIn(sure.key) + '.' : ''} <kbd>y</kbd> removes, any other key keeps it</div>`
    : sure
    ? html`<div class="footer warn">close ${sure.name}?${alsoOpenIn(sure.key) ? ' it is open in ' + alsoOpenIn(sure.key) + '.' : ''}${sure.unsaved.length ? ' ' + unsavedWords(sure.unsaved) : ''} <kbd>y</kbd> closes, any other key keeps it</div>`
    : S.flash ? html`<div class="footer warn">${S.flash}</div>` : html`<div class="footer"><${Keys} list=${keys} /></div>`;
  if (overlay) {
    return html`<div class="overlay-back" onMouseDown=${(e) => { if (e.target === e.currentTarget) { S.scratchPick = null; S.overlay = null; redraw(); } }}>
      <div class="picker picker-over">
        <h1>switch or add a project<span class="dim">${'\u00a0· ' + (newTab ? 'in a new tab' : 'in this tab')}</span><span class="spacer"></span>${canGCP && !f && !sp && html`<button class="tool" onMouseDown=${(e) => { e.preventDefault(); st.openGCP(); }}>From Google Cloud <kbd>ctrl+g</kbd></button>`}${scratchBtn}</h1>
        ${body}${footer}
      </div>
    </div>`;
  }
  return html`<div class="app picker-page">
    <div class="picker">
      <h1><span class="badge">XF</span> pick a project<span class="spacer"></span>${scratchBtn}<${WindowsPill} /><${ThemeButton} iconOnly /><${GearButton} /></h1>
      <p class="dim">${f
        ? html`Ticked projects join this list, ready to open; xf doesn't open them yet.`
        : sp
        ? html`Run ad-hoc SQL outside any project. Pick a warehouse below, or press <kbd>esc</kbd> to go back to projects.`
        : S.pickerTotal && S.canFind
        ? html`These are the projects xf has opened or found. Type a path (<code>~/…</code> or <code>/…</code>) to open another, ${canGCP ? '' : 'or '}<${FindButton} link=${true} />${canGCP && html`, or <button class="link find-link" title="ctrl+g" onMouseDown=${(e) => { e.preventDefault(); st.openGCP(); }}>download one from Google Cloud</button>`}.`
        : S.pickerTotal
        ? html`These are the projects xf has opened or <code>xf search</code> found; type a path (<code>~/…</code> or <code>/…</code>) to open another.`
        : ways.length
        ? html`xf hasn't opened a project yet. Where is yours?`
        : S.canFind
        ? html`xf hasn't opened a project yet. Type a folder, such as <code>~/repos</code>, to find the Dataform and dbt projects in it.`
        : html`xf hasn't opened a project yet. Type the path to a Dataform or dbt project: <code>~/…</code> or <code>/…</code>.`}</p>
      <${AuthWarning} />
      ${body}${footer}
    </div>
  </div>`;
}

// Leftovers are the xf webs that go on with no window, as a command still
// runs in their terminal (ADR 0052): a click or ctrl+o then enter opens
// one again, and Stop ends it.
function Leftovers() {
  if (!S.leftovers.length) return null;
  const act = (f) => (e) => { e.preventDefault(); e.stopPropagation(); f(e); redraw(); };
  return html`<section class="left-on" aria-label="xf sessions still running">
    <div class="left-head"><span class="left-title">Still running with no window</span><span class="dim">xf stops once these end</span><span class="spacer"></span><kbd>ctrl+o</kbd></div>
    ${S.leftovers.map((l, i) => html`<div class=${'left-row' + (i === S.leftPick ? ' sel' : '')} key=${l.id}>
      <span class="lead">${i === S.leftPick ? '▸' : ''}</span>
      <div class="left-work">${l.work.map((w) => html`<div title=${w.path}><b>${w.what}</b> in ${w.project}${w.output && html`<span class="dim"> · last output ${w.output}</span>`}</div>`)}</div>
      <span class="dim left-when">window closed ${l.closed}</span>
      <button class="run-btn" onMouseDown=${act((e) => st.openLeftover(i, e.shiftKey))}>Open</button>
      <button class="run-btn" onMouseDown=${act(() => st.askStopLeftover(i))}>Stop…</button>
    </div>`)}
  </section>`;
}

// afterOpen says the picker's row i starts the projects no tab shows,
// under the open ones: the first that is neither open nor a worktree
// under the row above it.
function afterOpen(i) {
  const p = S.picker[i];
  if (p.open || p.child || i === 0) return false;
  const above = S.picker.slice(0, i);
  return above.some((x) => x.open) && !above.some((x) => !x.open && !x.child);
}

// unsavedWords says which files tabs have unsaved changes in, which
// closing the project leaves in those tabs, unsaved.
function unsavedWords(files) {
  const shown = files.slice(0, 3).join(', ') + (files.length > 3 ? ' and ' + (files.length - 3) + ' more' : '');
  return 'A tab has unsaved changes in ' + shown + ': it keeps them, still unsaved.';
}

// delWord is what del does to the project under the cursor.
function delWord() {
  const p = S.picker[S.pickerCursor];
  return p && p.open ? 'close' : 'forget';
}

// alsoOpenIn words the other browser windows on the project key names:
// "Window 2", "Window 2 and Window 3"; '' for none.
function alsoOpenIn(key) {
  const ns = windowsOn(key).others;
  const ws = ns.map((n) => 'Window ' + n);
  return ws.length > 1 ? ws.slice(0, -1).join(', ') + ' and ' + ws[ws.length - 1] : ws[0] || '';
}

// toolClass colors a picker row's tool.
const toolClass = (tool) => (tool === 'dbt' ? 'k-inc' : tool === 'folder' ? 'dim' : 'k-tbl');

// openWord is what a picker row says of a project a tab shows: this
// tab's, the browser window that shows it, or just open (no window of
// this browser shows it).
// Badges are what a picker row says of its project as it is now: whether
// a tab shows it, and while open, whether it compiles or runs and its
// errors; and whether tabs have unsaved changes to its files.
function Badges({ p }) {
  const o = S.open.find((x) => x.key === p.key);
  const unsaved = (o ? o.unsaved : p.unsaved) || [];
  const bits = [];
  if (S.pickerNew && S.pickerNew.has(p.root)) bits.push(html`<span class="pick-new">new</span>`);
  if (p.open) bits.push(html`<span class="pick-open">${openWord(p)}</span>`);
  if (o && o.compiling) bits.push(html`<span class="warn">compiling…</span>`);
  if (o && o.running) bits.push(html`<span class="warn">running…</span>`);
  if (o && o.errors) bits.push(html`<span class="error">${o.errors} error${o.errors === 1 ? '' : 's'}</span>`);
  else if (o && o.dryRunErrors) bits.push(html`<span class="error">${o.dryRunErrors} dry run error${o.dryRunErrors === 1 ? '' : 's'}</span>`);
  if (unsaved.length) bits.push(html`<span class="warn" title=${unsaved.join('\n')}>● unsaved</span>`);
  return bits.map((b, i) => html`${b}${i < bits.length - 1 || p.when ? ' · ' : ''}`);
}

function openWord(p) {
  if (p.key === S.key && S.mode === 'project') return 'this tab';
  const n = windowOf(p.key);
  return n ? 'open · Window ' + n : 'open';
}

// AuthWarning is the banner for a Google sign-in that needs attention
// (shown on the picker and, dismissibly, at the top of a BigQuery project).
// In a project with a terminal tab it runs the command too: as a step of the
// setup list, or where there is none, xf's own sign-in alone.
function AuthWarning({ cls = '', onDismiss = null } = {}) {
  const [copiedCmd, setCopiedCmd] = useState('');
  const alerts = S.pickerAuth;
  if (!alerts || !alerts.length) return null;
  const doCopy = (cmd) => {
    const sel = window.getSelection && window.getSelection().toString();
    if (sel && sel.length > 0) return;
    st.copy(cmd, 'copied: ' + cmd);
    setCopiedCmd(cmd);
    setTimeout(() => setCopiedCmd(''), 1800);
  };
  const canRun = (a) => S.mode === 'project' && S.caps.terminal && a.step && a.command && (S.caps.setup || a.step !== 'gcloud-login');
  const running = S.setup && S.setup.running;
  return html`<div class=${'auth-warn' + (cls ? ' ' + cls : '')} role="alert">
    ${alerts.map((a) => {
      const isCopied = copiedCmd === a.command;
      return html`<div class="auth-line">
        <span class="auth-msg">⚠ ${a.message}</span>
        ${a.command && html`<span class="auth-run">run <span class=${'auth-cmd' + (isCopied ? ' copied' : '')} role="button" tabindex="0" title="Click to copy, or select text"
          onClick=${() => doCopy(a.command)}
          onKeyDown=${(e) => { if (e.key === 'Enter' || e.key === ' ') { e.preventDefault(); doCopy(a.command); } }}><code>${isCopied ? '✓ copied' : a.command}</code></span></span>`}
        ${canRun(a) && html`<button type="button" class="fix-run" aria-label=${'Run in the terminal: ' + a.command} aria-disabled=${running ? 'true' : 'false'}
          onKeyDown=${ownKeys} onClick=${() => (S.caps.setup ? st.runStep(a.step) : st.runAuthFix())}>${running === a.step ? 'running…' : '▸ run in terminal'}</button>`}
        ${a.note && html`<span class="dim auth-note">${a.note}</span>`}
      </div>`;
    })}
    <span class="auth-actions">
      <button class="link auth-more" onClick=${() => st.hooks.openSettings()}>details in settings</button>
      ${onDismiss && html`<button class="link auth-dismiss" aria-label="Dismiss" onClick=${onDismiss}>✕</button>`}
    </span>
  </div>`;
}

// PathRows are the picker's rows while its query is a path: the folder
// typed, then the folders it completes to, each labelled with the tool
// whose project it is the root of. The folder typed, when it is no
// project, is the row that finds the projects in it.
function PathRows() {
  return S.paths.map((r, i) => {
    const sel = i === S.pickerCursor;
    const find = S.canFind && r.search && !r.backend;
    const label = find && !r.folder
      ? html`<span class="find-go">⌕ find projects in it</span>`
      : html`${r.backend && html`<span class=${'kind-word ' + toolClass(r.backend)}>${r.backend}</span>`}${r.note && html` <span class="dim">${r.note}</span>`}${find && sel && html`<span class="dim">enter finds projects in it · tab goes in</span>`}`;
    return html`<div class=${'pick-row path-row' + (sel ? ' sel' : '') + (r.more ? ' more' : '') + (find && !r.folder ? ' find-row-go' : '')}
    ref=${(e) => { if (e && sel) scrollNearest(e); }}
    onMouseMove=${() => { if (S.pickerCursor !== i) { S.pickerCursor = i; redraw(); } }}
    onClick=${(e) => st.pickProject(i, true, e.shiftKey)}>
    <span class="lead">${sel ? '▸' : ''}</span>
    <span class=${'pick-root' + (r.backend || find ? '' : ' dim')} title=${r.root || ''}>${r.path}</span>
    <span class="path-label">${label}</span>
  </div>`;
  });
}

// FindButton starts finding projects: it types ~/ in the picker, which
// lists the home folder's folders to pick one from, the home folder
// itself first.
// Choices are the ways to a first project, on the empty picker.
function Choices({ ways }) {
  return html`<div class="ways">${ways.map((w, i) => html`<button type="button" class=${'way' + (i === S.pickerCursor ? ' sel' : '')} tabindex="-1" key=${w.id}
      onMouseMove=${() => { if (S.pickerCursor !== i) { S.pickerCursor = i; redraw(); } }} onMouseDown=${(e) => e.preventDefault()} onClick=${() => { st.choose(i); redraw(); }}>
      <span class="lead">${i === S.pickerCursor ? '▸' : ''}</span><b>${w.name}</b><span class="dim">${w.what}</span></button>`)}
    <p class="dim">Just looking? <a href="https://xf.dataformtools.com/#web" target="_blank" rel="noopener" onMouseDown=${(e) => e.preventDefault()}>See xf on a sample project ↗</a></p></div>`;
}

function FindButton({ link }) {
  const go = (e) => { e.preventDefault(); st.setPickerQuery('~/'); };
  return link
    ? html`<button class="link find-link" onMouseDown=${go}>find the projects in a folder</button>`
    : html`<button class="run-btn find-btn" onMouseDown=${go}>⌕ Find projects in a folder…</button>`;
}

// FindList is the picker while it finds the projects in a folder: those
// found so far, each ticked to add unless the picker lists it already,
// and the buttons that add them or go back.
function FindList() {
  const f = S.find;
  const fresh = f.rows.filter((r) => !r.known);
  const ticked = fresh.filter((r) => r.on).length;
  const known = f.rows.length - fresh.length;
  const nameW = boldCh(Math.min(36, Math.max(12, ...f.rows.map((r) => r.name.length))));
  const cols = `grid-template-columns:2ch 3ch ${nameW}ch 9ch minmax(0,1fr) auto`;
  const count = f.rows.length + ' found' + (f.searching ? ' so far' : '') + (known ? ' · ' + known + ' listed already' : '');
  const empty = f.error ? '' : f.searching ? 'looking in every folder below ' + f.shown + '…' : 'no Dataform or dbt projects in ' + f.shown;
  return html`<div class="picker-list find-list">
      <div class="query">
        <span class="prompt">⌕</span>
        <span class="find-title" onMouseMove=${st.cutTitle(f.shown)}>${f.searching ? 'finding projects in ' : 'projects in '}<b>${f.shown}</b></span>
        <span class="dim count">${count}</span>
      </div>
      <div class=${'find-progress' + (f.searching ? ' on' : '')}></div>
      ${f.error && html`<div class="error pad">${f.error}</div>`}
      ${!f.rows.length && empty && html`<div class="dim pad">${empty}</div>`}
      ${f.rows.map((r, i) => html`<div class=${'pick-row find-row' + (i === f.cursor ? ' sel' : '') + (r.known ? ' known' : '')} style=${cols}
        ref=${(e) => { if (e && i === f.cursor) scrollNearest(e); }}
        onMouseMove=${() => { if (f.cursor !== i) { f.cursor = i; redraw(); } }}
        onClick=${() => { f.cursor = i; st.toggleFound(i); redraw(); }}>
        <span class="lead">${i === f.cursor ? '▸' : ''}</span>
        <span class=${'find-tick' + (r.on ? ' on' : '')} role="checkbox" aria-checked=${r.on ? 'true' : 'false'} aria-disabled=${r.known ? 'true' : 'false'}>${r.known ? '·' : r.on ? '✓' : ''}</span>
        <span class="pick-name" onMouseMove=${st.cutTitle(r.name)}>${r.name}</span>
        <span class=${'kind-word ' + (r.backend === 'dbt' ? 'k-inc' : 'k-tbl')}>${r.backend}</span>
        <span class="dim pick-root" title=${r.root}>${r.rel === '.' ? r.path : r.rel}</span>
        <span class="dim pick-when">${r.known ? 'listed already' : ''}</span>
      </div>`)}
      <div class="find-actions">
        <button class="run-btn" disabled=${!ticked || f.adding} onMouseDown=${(e) => { e.preventDefault(); st.addFound(); }}>${f.adding ? 'adding…' : 'Add ' + ticked + ' project' + (ticked === 1 ? '' : 's')}</button>
        <button class="plain" onMouseDown=${(e) => { e.preventDefault(); st.leaveFind(); redraw(); }}>${f.searching ? 'Stop searching' : 'Back'}</button>
      </div>
    </div>`;
}

// ScratchPick is the picker while choosing a warehouse for a standalone
// scratch query (BigQuery or Databricks).
function ScratchPick() {
  const sp = S.scratchPick;
  const list = S.scratchWarehouses || [];
  const desc = {
    bigquery: 'GoogleSQL · dry runs and cost estimates',
    databricks: 'Databricks SQL · SQL warehouse and Unity Catalog',
  };
  return html`<div class="picker-list scratch-pick-list">
    <div class="query">
      <span class="prompt">></span>
      <span class="find-title"><b>scratch query</b><span class="dim"> · choose a warehouse</span></span>
    </div>
    ${list.map((w, i) => {
      const key = 'scratch-' + w.id;
      const isOpen = S.open.some((o) => o.key === key);
      return html`<div class=${'pick-row scratch-pick-row' + (i === sp.cursor ? ' sel' : '')}
        onMouseMove=${() => { if (sp.cursor !== i) { sp.cursor = i; redraw(); } }}
        onClick=${(e) => st.pickScratchWarehouse(i, e.shiftKey)}>
        <span class="lead">${i === sp.cursor ? '▸' : ''}</span>
        <kbd>${i + 1}</kbd>
        <span class="pick-name">${w.name}</span>
        <span class="dim pick-root">${desc[w.id] || ''}</span>
        <span class="dim pick-when">${isOpen ? html`<span class="pick-open">${openWord(key)}</span>` : ''}</span>
      </div>`;
    })}
    <div class="find-actions">
      <button class="plain" onMouseDown=${(e) => { e.preventDefault(); st.closeScratchPicker(); redraw(); }}>Back</button>
    </div>
  </div>`;
}

st.hooks.projectsOverlay = () => html`<${Picker} overlay=${true} />`;
st.hooks.paletteOverlay = () => html`<${Palette} />`;
st.hooks.quitOverlay = () => html`<${Confirm} />`;

export function App() {
  return html`<${Page} /><${ThemePicker} /><${WindowsList} />${st.hooks.forgeConnectOverlay && st.hooks.forgeConnectOverlay()}`;
}

// LostNotice covers the page while xf web can't be reached (st.lostShown):
// it was stopped, or the stream keeps dropping. The page behind it takes
// no keys or clicks, which could only fail, and comes back as it was if
// xf web does, on the same port.
export function LostNotice() {
  if (!st.lostShown()) return null;
  const stopped = S.lost === 'stopped';
  const unsaved = st.unsavedHere();
  const shown = unsaved.slice(0, 3).join(', ') + (unsaved.length > 3 ? ' and ' + (unsaved.length - 3) + ' more' : '');
  return html`<div class="overlay-back lost-back">
    <div class="overlay pane focused confirm lost" role="alertdialog" aria-labelledby="lost-title">
      <header class="pane-title"><span class="pane-name" id="lost-title">${stopped ? '■ xf web has stopped' : '● xf web can\'t be reached'}</span></header>
      <div class="pane-body">
        <p>${stopped ? 'It was stopped in its terminal (ctrl+c), or its process ended.' : 'This window lost its connection to xf web: it may have stopped or crashed.'} Nothing here can be saved, compiled or run until it is back.</p>
        ${unsaved.length > 0 && html`<p class="warn">Unsaved changes in ${shown}: closing this window loses them.</p>`}
        <p class="dim">Start it again with <code>xf web</code>. This window picks up where it was if xf web comes back at ${location.host}; if not, close it.</p>
        <p class="dim lost-retry">trying again…</p>
      </div>
    </div>
  </div>`;
}

function Page() {
  switch (S.mode) {
    case 'loading': return html`<div class="app center"><div class="ramp wide"></div></div>`;
    case 'error': return html`<div class="app center"><p class="error">${S.flash}</p></div>`;
    case 'gone': return S.restarting
      ? html`<div class="app center gone"><p><span class="badge">XF</span> Restarting xf…</p><p class="dim">Opening the updated app.</p></div>`
      : html`<div class="app center gone"><p><span class="badge">XF</span> xf web has quit.</p><p class="dim">Start it again with <code>xf web</code>.</p></div>`;
  }
  if (SET.open) return html`<${SettingsHost} />`;
  if (S.mode === 'picker') return S.gcp ? html`<${GCPHost} />` : html`<${Picker} />`;
  if (S.checks && S[S.checks]) return html`<${ChecksPage} />`;
  if (S.scratch && S.scratch.open) return html`<${ScratchPage} />`;
  if (S.inspector) return html`<${InspectorHost} />`;
  if (S.depGraph) return html`<${DepGraphHost} />`;
  return html`<${Project} />`;
}

const gearIcon = html`<svg viewBox="0 0 24 24" width="15" height="15" aria-hidden="true"><path fill="currentColor" d="M19.4 13a7.6 7.6 0 0 0 0-2l2.1-1.6a.5.5 0 0 0 .1-.6l-2-3.5a.5.5 0 0 0-.6-.2l-2.5 1a7.3 7.3 0 0 0-1.7-1l-.4-2.6a.5.5 0 0 0-.5-.5h-4a.5.5 0 0 0-.5.4l-.4 2.7a7.3 7.3 0 0 0-1.7 1l-2.5-1a.5.5 0 0 0-.6.2l-2 3.5a.5.5 0 0 0 .1.6L4.6 11a7.6 7.6 0 0 0 0 2l-2.1 1.6a.5.5 0 0 0-.1.6l2 3.5c.1.2.4.3.6.2l2.5-1c.5.4 1.1.7 1.7 1l.4 2.6c0 .3.2.5.5.5h4c.3 0 .5-.2.5-.4l.4-2.7c.6-.3 1.2-.6 1.7-1l2.5 1c.2.1.5 0 .6-.2l2-3.5a.5.5 0 0 0-.1-.6L19.4 13ZM12 15.5a3.5 3.5 0 1 1 0-7 3.5 3.5 0 0 1 0 7Z"/></svg>`;
export function GearButton({ cls }) {
  return html`<button class=${'gear ' + (cls || '')} title="Settings (ctrl+,)" aria-label="Settings" onClick=${() => openSettings()}>${gearIcon}</button>`;
}

// GCPHost draws From Google Cloud, whose modules load when it is opened.
let gcpPage = null, gcpLoading = null;
function GCPHost() {
  if (gcpPage && S.gcp.step !== 'loading') return html`<${gcpPage} />`;
  if (!gcpLoading) {
    gcpLoading = import('./from-gcp-view.js').then((m) => { gcpPage = m.FromGCP; redraw(); }, (e) => { gcpLoading = null; S.gcp = null; st.say(e.message); });
  }
  return html`<div class="app center"><div class="ramp wide"></div></div>`;
}

let settingsPage = null, settingsLoading = null;
function SettingsHost() {
  if (settingsPage) return html`<${settingsPage} />`;
  if (!settingsLoading) {
    settingsLoading = import('./settings-view.js').then((m) => { settingsPage = m.SettingsPage; redraw(); }, () => { settingsLoading = null; });
  }
  return html`<div class="app"><div class="dim pad">loading settings…</div></div>`;
}

let diffPane = null, diffLoading = null;
function DiffHost({ d, children }) {
  if (diffPane) return html`<${diffPane} d=${d}>${children}<//>`;
  if (!diffLoading) {
    diffLoading = import('./diff-view.js').then((m) => { diffPane = m.DiffPane; redraw(); }, () => { diffLoading = null; });
  }
  return html`<div class="dim pad">loading diff…</div>`;
}

let externalsTable = null, externalsLoading = null;
function ExternalsHost() {
  if (externalsTable) return html`<${externalsTable} />`;
  if (!externalsLoading) {
    externalsLoading = import('./externals-view.js').then((m) => { externalsTable = m.ExternalsTable; redraw(); }, () => { externalsLoading = null; });
  }
  return html`<div class="dim pad">loading declarations…</div>`;
}

// DepGraphHost draws the dependency graph's page (ADR 0047), whose module
// is loaded the first time it opens: it is not in the first load.
let depGraphPage = null, depGraphLoading = null;
function DepGraphHost() {
  if (depGraphPage) return html`<${depGraphPage} />`;
  if (!depGraphLoading) {
    depGraphLoading = import('./graph-view.js').then((m) => { depGraphPage = m.DepGraphPage; redraw(); });
  }
  return html`<div class="app"><div class="dim pad">loading the dependency graph…</div></div>`;
}

// InspectorHost draws the dependency inspector's page (ADR 0033), whose
// module is loaded the first time it opens: it is not in the first load.
let inspectorPage = null, inspectorLoading = null;
function InspectorHost() {
  if (inspectorPage) return html`<${inspectorPage} />`;
  if (!inspectorLoading) {
    inspectorLoading = import('./inspector-view.js').then((m) => { inspectorPage = m.InspectorPage; redraw(); });
  }
  return html`<div class="app"><div class="dim pad">loading the dependency inspector…</div></div>`;
}
