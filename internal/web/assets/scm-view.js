// Source Control's pane (see scm.js): the commit box, the changes,
// stashes and recent commits, and the git output. The branch's merge
// request and pipeline (forge.js) are in a region docked at the bottom,
// below a sash: git's part keeps the top of the pane as it was.

import { h } from './vendor/preact.mjs';
import { useLayoutEffect, useRef, useState } from './vendor/hooks.mjs';
import htm from './vendor/htm.mjs';
import * as cm from './vendor/codemirror.mjs';
import { S, redraw, setFocus, hooks, pageFindHasKeys } from './state.js';
import { openBranches } from './branches.js';
import { showMenu } from './ctx-menu.js';
import { createEditor } from './editor.js';
import * as sc from './scm.js';
import { ForgeRow } from './forge-view.js';
import * as fg from './forge.js';

const html = htm.bind(h);
const G = sc.G;

const gitWord = { M: 'modified', A: 'added', D: 'deleted', T: 'type changed', U: 'untracked', C: 'in conflict', R: 'renamed' };
const conflictWord = { UU: 'both modified', AA: 'both added', DD: 'both deleted', AU: 'added by us', UA: 'added by them', DU: 'deleted by us', UD: 'deleted by them' };

// hover buttons on a row act without moving the focus.
const act = (f) => (e) => { e.stopPropagation(); e.preventDefault(); f(); redraw(); };

// Confirm is a y/n question's two buttons: yes says what it does (red when
// it loses work), no keeps things as they are. A click is the key.
export function Confirm({ yes, no, danger, onKey }) {
  return html`<div class="confirm-buttons">
    <button class=${'confirm-btn yes' + (danger ? ' danger' : '')} onMouseDown=${act(() => onKey('y'))}><kbd>y</kbd>${yes}</button>
    <button class="confirm-btn" onMouseDown=${act(() => onKey('n'))}><kbd>n</kbd>${no}</button>
  </div>`;
}

// The pane's icons: line drawings on a 16px grid, in the text's colour.
const icon = (...d) => html`<svg class="scm-ico" viewBox="0 0 16 16" aria-hidden="true" fill="none" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round">${d.map((p) => html`<path d=${p} />`)}</svg>`;
const icons = {
  branch: icon('M4.5 5.5v5', 'M4.5 5.5a1.75 1.75 0 1 0 0-3.5 1.75 1.75 0 0 0 0 3.5z', 'M4.5 14a1.75 1.75 0 1 0 0-3.5 1.75 1.75 0 0 0 0 3.5z', 'M11.5 7.5a1.75 1.75 0 1 0 0-3.5 1.75 1.75 0 0 0 0 3.5z', 'M11.5 7.5c0 2.5-3 2.6-5.6 3.6'),
  commit: icon('M8 10.75a2.75 2.75 0 1 0 0-5.5 2.75 2.75 0 0 0 0 5.5z', 'M1.5 8h3.75', 'M10.75 8h3.75'),
  push: icon('M8 10.5v-8', 'M4.75 5.75 8 2.5l3.25 3.25', 'M3 13.5h10'),
  pull: icon('M8 2.5v8', 'M4.75 7.25 8 10.5l3.25-3.25', 'M3 13.5h10'),
  sync: icon('M5 13V3', 'M2.5 5.5 5 3l2.5 2.5', 'M11 3v10', 'M8.5 10.5 11 13l2.5-2.5'),
  fetch: icon('M13.5 8a5.5 5.5 0 1 1-1.4-3.7', 'M13.5 2.5v2.8h-2.8'),
  down: icon('m4.5 6.5 3.5 3.5 3.5-3.5'),
  stop: icon('m4.5 4.5 7 7', 'm11.5 4.5-7 7'),
  plus: icon('M8 3.5v9', 'M3.5 8h9'),
  minus: icon('M3.5 8h9'),
  undo: icon('M5.5 3 2.75 5.75 5.5 8.5', 'M3 5.75h6.25a3.75 3.75 0 0 1 0 7.5H6'),
};

// Counts is the lines put in and taken out; nothing where git has no count.
function Counts({ add, del }) {
  if (!add && !del) return null;
  return html`<span class="scm-lines">${add > 0 && html`<span class="ok">+${add}</span>`}${del > 0 && html`<span class="error">−${del}</span>`}</span>`;
}

function FileRow({ r, cur, focused }) {
  const g = r.kind === 'file' && r.section === 'conflicts' ? 'C' : r.git;
  const cls = 'scm-row file' + (cur ? ' cur' : '') + (cur && focused ? ' focused' : '') + ' git-' + g + (r.file ? '' : ' outside');
  const why = [r.file || r.path, r.section === 'conflicts' ? conflictWord[r.xy] || 'in conflict' : gitWord[r.git], !r.file && 'outside the project'].filter(Boolean).join(' · ');
  const buttons = [];
  if (r.kind === 'file' && r.section === 'changes') {
    buttons.push(html`<button class="lose" title="discard (x)" aria-label="discard" onMouseDown=${act(() => { G.cursor = r.key; sc.key('x'); })}>${icons.undo}</button>`);
    buttons.push(html`<button title="stage (space)" aria-label="stage" onMouseDown=${act(() => { G.cursor = r.key; sc.key(' '); })}>${icons.plus}</button>`);
  } else if (r.kind === 'file' && r.section === 'staged') {
    buttons.push(html`<button title="unstage (space)" aria-label="unstage" onMouseDown=${act(() => { G.cursor = r.key; sc.key(' '); })}>${icons.minus}</button>`);
  } else if (r.kind === 'file' && r.section === 'conflicts') {
    buttons.push(html`<button title="mark resolved (space)" aria-label="mark resolved" onMouseDown=${act(() => { G.cursor = r.key; sc.key(' '); })}>${icons.plus}</button>`);
  }
  return html`<div class=${cls} title=${why} style=${r.kind === 'file' ? '' : 'padding-left:3.5ch'}
      onMouseDown=${(e) => { e.stopPropagation(); e.preventDefault(); sc.clickRow(r); }}
      ref=${(el) => { if (el && cur) nearest(el); }}>
    <span class="scm-git">${g}</span>
    <span class="scm-name">${r.name}</span>
    ${r.dir && html`<span class="scm-dir">${r.dir}</span>`}
    <span class="spacer"></span>
    <${Counts} add=${r.add} del=${r.del} />
    ${buttons.length > 0 && html`<span class="scm-buttons">${buttons}</span>`}
  </div>`;
}

function SectionRow({ r, cur, focused }) {
  const cls = 'scm-row section' + (cur ? ' cur' : '') + (cur && focused ? ' focused' : '');
  const buttons = []; // shown on hover, or with the keys
  let all = null; // the section's own, which always shows
  if (r.id === 'changes') {
    // Stashing is here too, as Stashes isn't listed until there is one.
    if (G.st && (G.st.staged.length || G.st.changes.length)) buttons.push(html`<button title="stash every change (s)" onMouseDown=${act(() => sc.key('s'))}>stash</button>`);
    if (r.count) {
      buttons.push(html`<button class="lose" title="discard all (x)" aria-label="discard all" onMouseDown=${act(() => { G.cursor = r.key; sc.key('x'); })}>${icons.undo}</button>`);
      all = html`<button class="scm-all" title="stage all (a)" onMouseDown=${act(() => sc.key('a'))}>stage all</button>`;
    }
  } else if (r.id === 'staged' && r.count) {
    all = html`<button class="scm-all" title="unstage all (space)" onMouseDown=${act(() => { G.cursor = r.key; sc.key(' '); })}>unstage all</button>`;
  } else if (r.id === 'stashes') {
    buttons.push(html`<button title="stash every change (s)" aria-label="stash every change" onMouseDown=${act(() => sc.key('s'))}>${icons.plus}</button>`);
  }
  return html`<div class=${cls} onMouseDown=${(e) => { e.stopPropagation(); e.preventDefault(); sc.clickRow(r); }}
      ref=${(el) => { if (el && cur) nearest(el); }}>
    <span class="tree-caret">${r.open ? '▾' : '▸'}</span>
    <span class="scm-label">${r.label}</span>
    ${r.sub && html`<span class="scm-section-sub" title=${r.file || r.sub}>${r.sub}</span>`}
    ${r.count >= 0 && html`<span class="scm-count">${r.count}</span>`}
    <${Counts} add=${r.add} del=${r.del} />
    <span class="spacer"></span>
    ${buttons.length > 0 && html`<span class="scm-buttons">${buttons}</span>`}
    ${all}
    ${r.meta && html`<span class="scm-section-meta">${r.meta}</span>`}
  </div>`;
}

function StashRow({ r, cur, focused }) {
  const cls = 'scm-row stash' + (cur ? ' cur' : '') + (cur && focused ? ' focused' : '');
  return html`<div class=${cls} title=${'stash@{' + r.index + '} · ' + r.subject} style="padding-left:2ch"
      onMouseDown=${(e) => { e.stopPropagation(); e.preventDefault(); sc.clickRow(r); }}
      ref=${(el) => { if (el && cur) nearest(el); }}>
    <span class="tree-caret">${r.open ? '▾' : '▸'}</span>
    <span class="scm-name">${r.subject}</span>
    <span class="spacer"></span>
    <span class="scm-buttons">
      <button title="apply (space)" onMouseDown=${act(() => { G.cursor = r.key; sc.key(' '); })}>apply</button>
      <button title="pop (p)" onMouseDown=${act(() => { G.cursor = r.key; sc.key('p'); })}>pop</button>
      <button title="drop (d)" onMouseDown=${act(() => { G.cursor = r.key; sc.key('d'); })}>✕</button>
    </span>
    <span class="dim">${r.age}</span>
  </div>`;
}

const graphStep = 12;
const graphRowH = 22;
const laneX = (col) => 8 + col * graphStep;

function GraphSVG({ g, cols, head }) {
  const w = Math.max(1, cols) * graphStep + 4;
  const mid = graphRowH / 2;
  const cx = laneX(g.lane);
  return html`<svg class="scm-g-svg" width=${w} height=${graphRowH} viewBox=${`0 0 ${w} ${graphRowH}`} aria-hidden="true">
    ${g.segs.map((s) => {
      const x1 = laneX(s.from), x2 = laneX(s.to);
      if (s.kind === 'v') return html`<line x1=${x1} y1="0" x2=${x1} y2=${graphRowH} stroke=${s.color} stroke-width="1.5" />`;
      if (s.kind === 'top') return html`<line x1=${x1} y1="0" x2=${x1} y2=${mid} stroke=${s.color} stroke-width="1.5" />`;
      if (s.kind === 'bot') return html`<line x1=${x1} y1=${mid} x2=${x1} y2=${graphRowH} stroke=${s.color} stroke-width="1.5" />`;
      if (s.kind === 'in') return html`<path d=${`M ${x1} 0 C ${x1} ${mid * 0.7}, ${x2} ${mid * 0.3}, ${x2} ${mid}`} fill="none" stroke=${s.color} stroke-width="1.5" />`;
      return html`<path d=${`M ${x1} ${mid} C ${x1} ${mid + (graphRowH - mid) * 0.7}, ${x2} ${mid + (graphRowH - mid) * 0.3}, ${x2} ${graphRowH}`} fill="none" stroke=${s.color} stroke-width="1.5" />`;
    })}
    ${head
      ? html`<circle cx=${cx} cy=${mid} r="3.8" fill="var(--panel)" stroke=${g.color} stroke-width="2" />`
      : g.merge
        ? html`<g><circle cx=${cx} cy=${mid} r="4.4" fill="var(--panel)" stroke=${g.color} stroke-width="1.35" /><circle cx=${cx} cy=${mid} r="1.8" fill=${g.color} /></g>`
        : html`<circle cx=${cx} cy=${mid} r="3.3" fill=${g.color} />`}
  </svg>`;
}

function GraphContSVG({ lanes, cols, height = 20 }) {
  const w = Math.max(1, cols) * graphStep + 4;
  return html`<svg class="scm-g-svg" width=${w} height=${height} viewBox=${`0 0 ${w} ${height}`} aria-hidden="true">
    ${(lanes || []).map((l) => html`<line x1=${laneX(l.col)} y1="0" x2=${laneX(l.col)} y2=${height} stroke=${l.color} stroke-width="1.5" />`)}
  </svg>`;
}

function CommitFileRow({ r, cur, focused }) {
  const g = r.git;
  const cls = 'scm-row scm-g-file' + (cur ? ' cur' : '') + (cur && focused ? ' focused' : '') + ' git-' + g + (r.file ? '' : ' outside');
  const why = [r.file || r.path, gitWord[r.git], !r.file && 'outside the project'].filter(Boolean).join(' · ');
  return html`<div class=${cls} title=${why}
      onMouseDown=${(e) => { e.stopPropagation(); e.preventDefault(); sc.clickRow(r); }}
      ref=${(el) => { if (el && cur) nearest(el); }}>
    <${GraphContSVG} lanes=${r.afterLanes} cols=${r.cols} height=${20} />
    <span class="scm-git">${g}</span>
    <span class="scm-name">${r.name}</span>
    ${r.dir && html`<span class="scm-dir">${r.dir}</span>`}
  </div>`;
}

function RefPill({ rf, color }) {
  const cls = 'scm-g-ref ref-' + rf.kind + (rf.compact ? ' compact' : '');
  const style = rf.kind === 'head' || rf.kind === 'remote' ? '--ref-c:' + color : '';
  if (rf.compact) return html`<span class=${cls} style=${style} title=${rf.name}>☁</span>`;
  const icon = rf.kind === 'head' ? '◎' : rf.kind === 'remote' ? '☁' : rf.kind === 'tag' ? '⚑' : '⎇';
  return html`<span class=${cls} style=${style} title=${rf.name}><span class="scm-g-ref-ico">${icon}</span><span class="scm-g-ref-name">${rf.name}</span></span>`;
}

function CommitGraphRow({ r, cur, focused }) {
  const g = r.graph;
  const refs = sc.compactRefs(r.refs);
  const cls = 'scm-row scm-g-row' + (r.head ? ' head' : '') + (r.open ? ' open' : '') + (cur ? ' cur' : '') + (cur && focused ? ' focused' : '');
  const tip = [r.short, r.subject, r.author, r.age, r.unpushed && 'not pushed', refs.length && refs.map((x) => x.name).join(', ')].filter(Boolean).join(' · ');
  return html`<div class=${cls} title=${tip}
      onMouseDown=${(e) => { e.stopPropagation(); e.preventDefault(); sc.clickRow(r); }}
      ref=${(el) => { if (el && cur) nearest(el); }}>
    <${GraphSVG} g=${g} cols=${r.cols} head=${!!r.head} />
    <span class="scm-g-subj">${r.subject}</span>
    <span class="scm-g-author">${r.author}</span>
    ${refs.length > 0 && html`<span class="scm-g-refs">${refs.map((rf) => html`<${RefPill} key=${rf.kind + ':' + rf.name} rf=${rf} color=${g.color} />`)}</span>`}
  </div>`;
}

function blameWho(p) {
  if (p.fresh) return 'Uncommitted';
  return p.you ? 'You' : p.author;
}

function rangeWords(rg) {
  const span = rg.start === rg.end ? 'line ' + rg.start : 'lines ' + rg.start + '–' + rg.end;
  return span + ' (' + rg.lines + ' line' + (rg.lines === 1 ? '' : 's') + ')';
}

function BlameAuthorRow({ r, cur, focused }) {
  const p = r.person;
  const cls = 'scm-row scm-blame-author' + (p.fresh ? ' blame-fresh' : '') + (r.active ? ' lens-on' : '') + (r.dimmed ? ' lens-dim' : '') + (cur ? ' cur' : '') + (cur && focused ? ' focused' : '');
  const who = p.fresh ? 'Uncommitted changes' : (p.you ? p.author + ' (you)' : p.author) + (p.mail ? ' <' + p.mail + '>' : '');
  const age = p.fresh ? '' : sc.shortAge(p.time);
  const tip = [
    who,
    p.lines + ' line' + (p.lines === 1 ? '' : 's') + ' (' + r.pct + '%) in ' + p.ranges.length + ' range' + (p.ranges.length === 1 ? '' : 's'),
    age,
    r.solo ? 'click to jump and enable inline blame' : (r.active ? 'click to show all contributors' : 'click to filter ranges to ' + blameWho(p)),
  ].filter(Boolean).join(' · ');
  return html`<div class=${cls} title=${tip} style=${'--bl-c:' + r.color}
      onMouseDown=${(e) => { e.stopPropagation(); e.preventDefault(); sc.clickRow(r); }}
      ref=${(el) => { if (el && cur) nearest(el); }}>
    <span class="scm-blame-fill" style=${'width:' + Math.max(r.pct, 3) + '%'}></span>
    <span class="scm-blame-swatch"></span>
    <span class="scm-name">${blameWho(p)}</span>
    <span class="scm-blame-x" title=${p.ranges.length + ' range' + (p.ranges.length === 1 ? '' : 's')}>${p.ranges.length}×</span>
    <span class="scm-blame-pct">${r.pct}%</span>
  </div>`;
}

function BlameRangeRow({ r, cur, focused, hovered, active, onHover }) {
  const p = r.person, rg = r.range;
  const cls = 'scm-row scm-blame-item' + (p.fresh ? ' blame-fresh' : '') + (active ? ' active' : '') + (hovered ? ' hovered' : '') + (cur ? ' cur' : '') + (cur && focused ? ' focused' : '');
  const who = p.fresh ? 'Uncommitted changes' : (p.you ? p.author + ' (you)' : p.author);
  const age = p.fresh ? rg.lines + 'L' : sc.shortAge(rg.time);
  const tip = [who, rangeWords(rg), !p.fresh && rg.summary, 'click to jump and enable inline blame'].filter(Boolean).join(' · ');
  const mid = r.lensed ? (!p.fresh && rg.summary ? rg.summary : 'uncommitted') : sc.blameShortName(p);
  return html`<div class=${cls} title=${tip} style=${'--bl-c:' + r.color}
      onMouseEnter=${() => onHover(rg.start)}
      onMouseLeave=${() => onHover(0)}
      onMouseDown=${(e) => { e.stopPropagation(); e.preventDefault(); sc.clickRow(r); }}
      ref=${(el) => { if (el && cur) nearest(el); }}>
    <span class="scm-blame-tick"></span>
    <span class="scm-blame-range">${sc.formatRange(rg.start, rg.end)}</span>
    <span class="scm-blame-msg">${mid}</span>
    ${age && html`<span class="scm-blame-age">${age}</span>`}
  </div>`;
}

// BlameMapPanel renders Option C's vertical file minimap rail beside the
// scrollable file-order (or author-filtered) range feed.
function BlameMapPanel({ rangeRows, focused }) {
  const [hover, setHover] = useState(0);
  const { totalLines, segments } = sc.blameSegments();
  if (!segments.length) return null;
  const lens = G.blameLens;
  const active = G.blameActive;
  const isAct = (seg) => !!(active && active.file === seg.file && active.start === seg.range.start && active.end === seg.range.end);
  const minWeight = Math.max(1, Math.ceil(totalLines / 30));
  return html`<div class="scm-blame-split">
    <div class="scm-blame-rail" title=${'file map · L1–' + totalLines}>
      ${segments.map((seg) => {
        const rg = seg.range;
        const dim = !!lens && lens !== seg.person.id;
        const lit = hover === rg.start || isAct(seg) || G.cursor === seg.key;
        const tip = [sc.formatRange(rg.start, rg.end), blameWho(seg.person) + ' (' + rg.lines + 'L)', !seg.person.fresh && rg.summary].filter(Boolean).join(' · ');
        return html`<button class=${'scm-blame-band' + (dim ? ' dim' : '') + (lit ? ' lit' : '')}
            key=${'m:' + rg.start}
            title=${tip}
            style=${`flex-grow:${Math.max(rg.lines, minWeight)};--bl-c:${seg.color}`}
            onMouseEnter=${() => setHover(rg.start)}
            onMouseLeave=${() => setHover(0)}
            onMouseDown=${(e) => { e.stopPropagation(); e.preventDefault(); sc.openBlameRange(seg); }}></button>`;
      })}
    </div>
    <div class="scm-blame-right">
      <div class="scm-blame-feed-head">
        <span>${lens ? 'filtered ranges' : 'top → bottom'}</span>
        ${lens && html`<button class="scm-blame-all" onMouseDown=${act(sc.clearBlameLens)}>all</button>`}
      </div>
      <div class="scm-blame-feed">
        ${rangeRows.map((r) => html`<${BlameRangeRow}
            key=${r.key}
            r=${r}
            cur=${r.key === G.cursor}
            focused=${focused}
            hovered=${hover === r.range.start}
            active=${isAct(r)}
            onHover=${setHover} />`)}
      </div>
    </div>
  </div>`;
}

function Row({ r, cur, focused }) {
  if (r.key === 's:mr') return html`<${DockHead} r=${r} cur=${cur} focused=${focused} />`;
  if (r.key.startsWith('f:')) return html`<${ForgeRow} r=${r} cur=${cur} focused=${focused} onClick=${sc.clickRow} refEl=${(el) => { if (el && cur) nearest(el); }} />`;
  switch (r.kind) {
    case 'section': return html`<${SectionRow} r=${r} cur=${cur} focused=${focused} />`;
    case 'file': case 'sfile': return html`<${FileRow} r=${r} cur=${cur} focused=${focused} />`;
    case 'cfile': return html`<${CommitFileRow} r=${r} cur=${cur} focused=${focused} />`;
    case 'stash': return html`<${StashRow} r=${r} cur=${cur} focused=${focused} />`;
    case 'commit': return html`<${CommitGraphRow} r=${r} cur=${cur} focused=${focused} />`;
    case 'blame': return html`<${BlameAuthorRow} r=${r} cur=${cur} focused=${focused} />`;
    case 'more': return html`<div class=${'scm-row more' + (cur ? ' cur' : '') + (cur && focused ? ' focused' : '')} style="padding-left:3.5ch"
        onMouseDown=${(e) => { e.stopPropagation(); e.preventDefault(); sc.clickRow(r); }} ref=${(el) => { if (el && cur) nearest(el); }}>more…</div>`;
    case 'note': return html`<div class="scm-row note dim" style="padding-left:3.5ch">${r.text}</div>`;
  }
  return null;
}

// nearest scrolls el into view within its nearest scrollable list.
function nearest(el) {
  const box = el.closest('.scm-blame-feed') || el.closest('.scm-list');
  if (!box) return;
  const e = el.getBoundingClientRect(), b = box.getBoundingClientRect();
  if (e.top < b.top) box.scrollTop -= b.top - e.top;
  else if (e.bottom > b.bottom) box.scrollTop += e.bottom - b.bottom;
}

// ---- the commit box ----

// The box's editor is made once and moved into the pane each time it
// mounts, so its text, undo and vim state stay.
let made = null;

// The subject (the first line) is amber past 72 characters.
const longSubject = cm.Decoration.mark({ class: 'scm-long' });
const subjectMarks = cm.EditorView.decorations.compute(['doc'], (state) => {
  const first = state.doc.line(1);
  if (first.length <= 72) return cm.Decoration.none;
  return cm.Decoration.set([longSubject.range(first.from + 72, first.to)]);
});

function boxEditor() {
  if (made) return made;
  const el = document.createElement('div');
  el.className = 'scm-cm';
  const leave = () => { setFocus('tree'); redraw(); };
  const ed = createEditor(el, {
    doc: sc.getDraft(),
    placeholder: 'message (' + sc.commitKey + ' commits)',
    keys: [
      // tab goes on to the card's button, where enter presses it.
      { key: 'Tab', run: (v) => { const b = v.dom.closest('.scm-commit')?.querySelector('.scm-commit-buttons button:not(:disabled)'); if (!b) return false; b.focus(); return true; }, preventDefault: true },
      { key: 'Mod-Shift-Enter', run: () => { sc.commit({ push: true }); return true; }, preventDefault: true },
      { key: 'Mod-Enter', run: () => { sc.commit(); return true; }, preventDefault: true },
      { key: 'Ctrl-Enter', run: () => { sc.commit(); return true; }, preventDefault: true },
    ],
    save: () => sc.commit(),
    leave,
    say: (m) => { S.flash = m; redraw(); },
    extensions: [
      cm.EditorView.lineWrapping,
      subjectMarks,
      // A second escape, in normal mode, goes back to the list.
      cm.Prec.highest(cm.EditorView.domEventHandlers({
        keydown(e, view) {
          if (e.key !== 'Escape') return false;
          const vim = cm.getCM(view)?.state.vim;
          if (vim && !vim.insertMode && !vim.visualMode && !vim.inputState.keyBuffer.length && !vim.inputState.operator) {
            view.contentDOM.blur();
            leave();
            return true;
          }
          return false;
        },
      })),
    ],
    onFocus: () => { S.focus = 'tree'; redraw(); },
    onUpdate: (u) => { if (u.docChanged) sc.setDraft(u.state.doc.toString()); },
  });
  made = { el, ed };
  sc.box.ed = ed;
  return made;
}

// typeInBox focuses the box at the end of its text, in insert mode.
function typeInBox(ed) {
  const view = ed.view;
  view.focus();
  view.dispatch({ selection: { anchor: view.state.doc.length } });
  const c = cm.getCM(view);
  if (c && c.state.vim && !c.state.vim.insertMode) cm.Vim.handleKey(c, 'A', 'user');
}

// A focused button of the box takes its own enter, space and tab, which
// the list's keys would have; escape goes back to the list.
function buttonKeys(e) {
  if (!(e.target instanceof HTMLButtonElement) || e.metaKey || e.ctrlKey || e.altKey) return;
  if (e.key === 'Enter' || e.key === ' ') {
    e.preventDefault();
    e.stopPropagation();
    if (e.target.disabled) return;
    e.target.dispatchEvent(new MouseEvent('mousedown', { bubbles: true, cancelable: true }));
  } else if (e.key === 'Tab') {
    e.stopPropagation();
  } else if (e.key === 'Escape') {
    e.preventDefault();
    e.stopPropagation();
    e.target.blur();
    setFocus('tree');
    redraw();
  }
}

// MessageBox is the editor, with the subject's length on a hairline under
// it: green to 50 characters, amber to 72, red past that.
function MessageBox() {
  const ref = useRef(null);
  const subject = (text) => text.split('\n', 1)[0].length;
  const [len, setLen] = useState(() => subject(sc.getDraft()));
  useLayoutEffect(() => {
    const b = boxEditor();
    ref.current.appendChild(b.el);
    b.ed.view.requestMeasure();
    sc.box.onDraft = (text) => setLen(subject(text));
    return () => {
      sc.box.onDraft = null;
      if (b.el.parentNode === ref.current) ref.current.removeChild(b.el);
    };
  }, []);
  useLayoutEffect(() => {
    if (sc.box.typeNext) typeInBox(boxEditor().ed);
    else if (sc.box.focusNext) boxEditor().ed.focus();
    sc.box.typeNext = sc.box.focusNext = false;
  });
  const tone = len > 72 ? ' over' : len > 50 ? ' long' : '';
  return html`<div class=${'scm-message' + tone}>
    <div class="scm-box" ref=${ref}></div>
    ${len > 0 && html`<span class="scm-len" title="the subject's characters: 50 reads well everywhere, past 72 is cut short">${len}</span>`}
    <div class="scm-meter"><span style=${'width:' + Math.min(100, len / 0.72) + '%'}></span></div>
  </div>`;
}

// openShipMenu shows the rest of what the card can do, below its button.
function openShipMenu(e) {
  const at = e.currentTarget.closest('.scm-ship').getBoundingClientRect();
  showMenu(sc.shipMenu(), { x: at.left, y: at.bottom + 4 });
}

// ShipCard is the message box and one button that does what comes next:
// commit what is staged (or everything), amend, finish a merge, and on a
// clean tree push or pull (see ship in scm.js). While a git command runs
// the button says which, and the one beside it stops it.
function ShipCard() {
  const st = G.st;
  const open = sc.boxShown();
  const s = sc.ship();
  const busy = sc.busyShown();
  const ref = useRef(null);
  useLayoutEffect(() => {
    // With no box to type in, ctrl+g's wish to isn't kept for later; and a
    // button that has just been dimmed lets go of the keys it would swallow.
    if (!open) sc.box.typeNext = sc.box.focusNext = false;
    const el = document.activeElement;
    if (el && el.disabled && ref.current && ref.current.contains(el)) el.blur();
  });
  const staged = st.staged.length, changed = st.changes.length;
  const scope = G.amend ? ['amend', 'amending HEAD']
    : st.conflicts.length ? ['conflict', 'in conflict']
    : st.op ? ['amend', 'finishing the ' + st.op]
    : staged ? ['staged', staged + ' staged']
    : changed ? ['all', 'nothing staged']
    : ['clean', open ? 'clean' : s.note];
  const canAmend = !st.op && !!st.head;
  return html`<div class=${'scm-commit scm-mode-' + s.mode} ref=${ref}>
    <div class="scm-card-top">
      <span class=${'scm-scope ' + scope[0]} title=${scope[1]}><span>${scope[1]}</span></span>
      <span class="spacer"></span>
      ${canAmend && html`<button class=${'scm-amend' + (G.amend ? ' on' : '')} aria-pressed=${G.amend ? 'true' : 'false'}
        title=${G.amend ? 'stop amending HEAD (A)' : 'amend the last commit, unless it is pushed (A)'} onMouseDown=${act(sc.amend)}>amend</button>`}
    </div>
    ${open && html`<${MessageBox} />`}
    <div class="scm-commit-buttons" onKeyDown=${buttonKeys}>
      <div class="scm-ship">
        <button class="scm-ship-main" disabled=${!!busy || !!s.off} title=${busy ? busy + '…' : s.title} onMouseDown=${(e) => { if (!busy && !s.off) act(s.run)(e); }}>
          ${busy ? html`<span class="scm-spin"></span>` : s.off ? null : s.pull ? icons.pull : s.mode === 'push' ? icons.push : icons.commit}
          <span class="scm-ship-label">${busy ? busy + '…' : s.label}</span>
          ${!busy && s.key && html`<kbd>${s.key}</kbd>`}
        </button>
        ${busy
          ? html`<button class="scm-ship-more" title="stop it" aria-label="stop it" onMouseDown=${act(sc.cancelGit)}>${icons.stop}</button>`
          : html`<button class="scm-ship-more" title="commit & push, amend, stash…" aria-label="more" aria-haspopup="menu" onMouseDown=${(e) => { e.stopPropagation(); e.preventDefault(); openShipMenu(e); }}>${icons.down}</button>`}
      </div>
    </div>
  </div>`;
}

// ---- prompts ----

function Prompt() {
  const p = G.prompt;
  const input = useRef(null);
  useLayoutEffect(() => {
    const el = input.current;
    if (el && document.activeElement !== el) el.focus();
  }, [p.kind]);
  if (p.kind === 'discard') {
    const what = p.all ? 'every change (' + p.count + ' file' + (p.count === 1 ? '' : 's') + ')' : p.name;
    return html`<div class="tree-prompt confirm">
      <div>discard <b>${what}</b>?</div>
      <div class="dim">${p.untracked ? 'it isn\'t in git: it goes to the trash' : 'a copy of it as it is goes to the trash first'}</div>
      <${Confirm} yes="discard" no="keep" danger onKey=${sc.key} />
    </div>`;
  }
  if (p.kind === 'drop') {
    return html`<div class="tree-prompt confirm">
      <div>drop <b>stash@{${p.index}}</b> ${p.subject}?</div>
      <${Confirm} yes="drop" no="keep" danger onKey=${sc.key} />
    </div>`;
  }
  if (p.kind === 'commitAll') {
    return html`<div class="tree-prompt confirm">
      <div>nothing staged: stage <b>every change (${p.count} file${p.count === 1 ? '' : 's'})</b> and commit?</div>
      <div class="dim">the new files too${p.push ? '; then push' : ''}</div>
      <${Confirm} yes=${p.push ? 'stage, commit and push' : 'stage and commit'} no="not now" onKey=${sc.key} />
    </div>`;
  }
  if (p.kind === 'abort') {
    return html`<div class="tree-prompt confirm">
      <div>abort the <b>${p.op}</b>?</div>
      <div class="dim">everything goes back as it was before it began: the conflicts you resolved too</div>
      <${Confirm} yes="abort" no="go on" danger onKey=${sc.key} />
    </div>`;
  }
  const label = p.kind === 'branch' ? 'new branch' + (p.from ? ' at ' + p.short : ' from HEAD, with your changes') : 'stash every change, the new files too: message (optional)';
  return html`<div class="tree-prompt">
    <div class="dim">${label}</div>
    <input ref=${input} value=${p.value} spellcheck="false" autocomplete="off" autocapitalize="off" autocorrect="off"
      onInput=${(e) => { p.value = e.target.value; }}
      onKeyDown=${(e) => {
        if (e.key === 'Enter') { e.preventDefault(); sc.submitPrompt(); setFocus('tree'); }
        else if (e.key === 'Escape') { e.preventDefault(); sc.cancelPrompt(); setFocus('tree'); }
      }}
      onBlur=${() => { if (G.prompt === p) sc.cancelPrompt(); }} />
  </div>`;
}

function Filter() {
  const input = useRef(null);
  useLayoutEffect(() => { if (G.filtering && input.current && document.activeElement !== input.current && !pageFindHasKeys()) input.current.focus(); });
  if (!G.filtering && !G.filter) return null;
  return html`<div class="tree-filter">
    <span class="dim">/</span>
    <input ref=${input} value=${G.filter} spellcheck="false" autocomplete="off" autocapitalize="off" autocorrect="off" readOnly=${!G.filtering}
      onInput=${(e) => sc.setFilter(e.target.value)}
      onKeyDown=${(e) => {
        if (e.key === 'Enter') { e.preventDefault(); sc.endFilter(true); }
        else if (e.key === 'Escape') { e.preventDefault(); sc.endFilter(false); }
        else if (e.key === 'ArrowDown' || e.key === 'ArrowUp') { e.preventDefault(); sc.key(e.key === 'ArrowDown' ? 'down' : 'up'); redraw(); }
      }}
      onBlur=${() => { if (G.filtering) sc.endFilter(true); }} />
  </div>`;
}

// ---- the pane ----

// Branch is the header's branch, which opens the branch switcher, how it
// stands with its upstream (a click pushes or pulls), and the remote's
// buttons.
function Branch() {
  const st = G.st;
  if (!st || st.notGit) return null;
  const name = st.branch || '(detached ' + st.head + ')';
  const stands = st.gone ? st.upstream + ' is gone from the remote' : st.upstream ? 'tracks ' + st.upstream : 'no upstream: P pushes it to origin';
  const busy = !!sc.busyShown();
  return html`<div class="scm-branch">
    <button class="scm-branch-name" title=${name + ' · ' + stands + ' · switch branch (B)'} onMouseDown=${act(openBranches)}>${icons.branch}<span>${name}</span></button>
    ${st.ahead > 0 && html`<button class="scm-ahead" disabled=${busy} title=${'push ' + st.ahead + ' (P)'} onMouseDown=${act(sc.push)}>↑${st.ahead}</button>`}
    ${st.behind > 0 && html`<button class="scm-behind" disabled=${busy} title=${'pull ' + st.behind + ' (p): fast-forward only'} onMouseDown=${act(sc.pull)}>↓${st.behind}</button>`}
    <span class="spacer"></span>
    <span class="scm-remote">
      <${Remote} busy="pulling" title="pull (p): fast-forward only" run=${sc.pull} icon=${icons.pull} />
      <${Remote} busy="syncing" title="sync: pull, then push" run=${sc.sync} icon=${icons.sync} />
      <${Remote} busy="fetching" title="fetch origin (f)" run=${sc.fetch} icon=${icons.fetch} />
    </span>
  </div>`;
}

// Remote is a button that goes to origin: it spins while its command
// runs, and is dimmed while another git command does.
function Remote({ busy, title, run, icon }) {
  const shown = sc.busyShown();
  const mine = shown === busy;
  return html`<button class=${'scm-icon' + (mine ? ' running' : shown ? ' idle' : '')} disabled=${!!shown}
    title=${mine ? busy + '…' : title} aria-label=${busy === 'pulling' ? 'pull' : busy === 'syncing' ? 'sync' : 'fetch'} onMouseDown=${act(run)}>${mine ? html`<span class="scm-spin"></span>` : icon}</button>`;
}

// Failed is the last command's last line of error; the card's button says
// what runs.
function Failed() {
  if (!G.failed || sc.busyShown()) return null;
  const last = sc.failedLine(G.failed);
  return html`<div class="scm-status failed" title="show the git output" onMouseDown=${act(sc.openOutput)}>
    <span>${last}</span><span class="spacer"></span><span class="dim">output ›</span></div>`;
}

// OpBanner names the operation in progress; the card's button finishes it.
function OpBanner() {
  const st = G.st;
  if (!st || !st.op) return null;
  const left = st.conflicts.length;
  return html`<div class="scm-op">
    <span class="scm-op-what"><b>${st.op}</b> in progress${left ? html` · <span class="warn">${left} in conflict</span>` : ' · conflicts resolved'}</span>
    <button class="plain danger" title=${'abort the ' + st.op} onMouseDown=${act(sc.askAbort)}>Abort</button>
  </div>`;
}

// ---- the merge request's region ----

// dockH is the region's height, the same in every project; dockKey keeps
// it in the browser.
const dockKey = 'xf-web:scm-dock';
const dockDefault = 240;
let dockH = (() => {
  try { return Number(localStorage.getItem(dockKey)) || dockDefault; } catch { return dockDefault; }
})();

// DockHead is the region's header bar (the s:mr row): the host and the
// project, its buttons, and folded the pill instead.
function DockHead({ r, cur, focused }) {
  const v = fg.F.v;
  const gh = v.kind === 'github';
  const p = !r.open && fg.pill();
  const where = v.host + (v.path ? '/' + v.path : '');
  return html`<div class=${'scm-row scm-dock-head' + (cur ? ' cur' : '') + (cur && focused ? ' focused' : '')} title=${where}
      onMouseDown=${(e) => { e.stopPropagation(); e.preventDefault(); sc.clickRow(r); }}>
    <span class="tree-caret">${r.open ? '▾' : '▸'}</span>
    ${v.kind && html`<span class=${gh ? 'gh-mark' : 'gl-mark'}></span>
    <span class="scm-dock-host">${gh ? 'GitHub' : 'GitLab'}</span>`}
    <span class="scm-dock-proj">${v.kind && v.path ? v.path : where}</span>
    <span class="spacer"></span>
    ${r.open
      ? !fg.unconnected() && html`<span class="scm-dock-btns">
          <button title=${'open the ' + fg.longWord() + ' (o)'} onMouseDown=${act(fg.openMR)}>↗</button>
          <button title=${'ask the host again (Git: refresh ' + fg.word() + ')'} onMouseDown=${act(fg.refresh)}>⟳</button></span>`
      : p && html`<span class=${'scm-dock-pill ' + p.tone + (p.stale ? ' stale' : '') + (p.going ? ' going' : '')} title=${p.title}>${fg.unconnected() ? '⚿ connect' : p.text}</span>`}
  </div>`;
}

// Sash is the handle above the region: a drag sets its height, kept on
// release.
function Sash() {
  return html`<div class="scm-sash" title="drag to resize"
    onPointerDown=${(e) => {
      e.preventDefault();
      e.stopPropagation();
      const dock = e.currentTarget.nextElementSibling;
      const body = e.currentTarget.closest('.pane-body');
      if (!dock || !body) return;
      const y0 = e.clientY, h0 = dock.getBoundingClientRect().height;
      // As the region's max-height: git keeps at least 120px and 40%.
      const bh = body.getBoundingClientRect().height;
      const most = Math.max(Math.min(bh - 120, bh * 0.6), 90);
      document.body.classList.add('resizing');
      const move = (ev) => {
        dockH = Math.round(Math.min(Math.max(h0 - (ev.clientY - y0), 90), most));
        redraw();
      };
      const up = () => {
        document.body.classList.remove('resizing');
        window.removeEventListener('pointermove', move);
        window.removeEventListener('pointerup', up);
        try { localStorage.setItem(dockKey, String(dockH)); } catch { /* no storage */ }
      };
      window.addEventListener('pointermove', move);
      window.addEventListener('pointerup', up);
    }}></div>`;
}

// fileSections are drawn each on a card of its own.
const fileSections = ['conflicts', 'staged', 'changes'];

export function ScmPane({ header, style }) {
  const focused = S.focus === 'tree';
  let body, dock = null;
  const st = G.st;
  if (!G.loaded && G.error) body = html`<div class="dim pad">${G.error}</div>`;
  else if (!G.loaded) body = html`<div class="dim pad">reading git…</div>`;
  else if (st.notGit) body = html`<div class="dim pad">not a git repository</div>`;
  else if (st.error) body = html`<div class="error pad">${st.error}</div>`;
  else {
    const rows = sc.rows();
    const row = (r) => html`<${Row} key=${r.key} r=${r} cur=${r.key === G.cursor} focused=${focused} />`;
    const gitRows = rows.filter((r) => !sc.inDock(r));
    body = [];
    for (let i = 0; i < gitRows.length; ) {
      const sec = gitRows[i].kind === 'section' && fileSections.includes(gitRows[i].id) && gitRows[i];
      if (sec) {
        const group = [row(gitRows[i++])];
        while (i < gitRows.length && gitRows[i].section === sec.id) group.push(row(gitRows[i++]));
        body.push(html`<div class=${'scm-card ' + sec.id} key=${'card:' + sec.id}>${group}</div>`);
      } else if (gitRows[i].kind === 'blame') {
        const group = [];
        while (i < gitRows.length && gitRows[i].kind === 'blame') group.push(row(gitRows[i++]));
        body.push(html`<div class="scm-blame-authors" key="bl:authors">${group}</div>`);
      } else if (gitRows[i].kind === 'blamerange') {
        const group = [];
        while (i < gitRows.length && gitRows[i].kind === 'blamerange') group.push(gitRows[i++]);
        body.push(html`<${BlameMapPanel} key="bl:map" rangeRows=${group} focused=${focused} />`);
      } else if (gitRows[i].kind === 'commit') {
        const items = [];
        while (i < gitRows.length && (gitRows[i].kind === 'commit' || gitRows[i].commitChild)) {
          const item = gitRows[i++];
          items.push(item.kind === 'note'
            ? html`<div key=${item.key} class="scm-row note dim scm-g-file"><${GraphContSVG} lanes=${item.afterLanes} cols=${item.cols} height=${20} /><span>${item.text}</span></div>`
            : row(item));
        }
        body.push(html`<div class="scm-graph" key="c:graph">${items}</div>`);
      } else {
        body.push(row(gitRows[i++]));
      }
    }
    const head = rows.find((r) => r.key === 's:mr');
    if (head) {
      dock = head.open
        ? html`<${Sash} /><div class="scm-dock" style=${'height:' + dockH + 'px'}>
            ${row(head)}
            <div class="tree-list scm-list scm-dock-list">${rows.filter((r) => sc.inDock(r) && r !== head).map(row)}</div>
          </div>`
        : html`<div class="scm-dock folded">${row(head)}</div>`;
    }
  }
  const inDock = sc.inDock(sc.current());
  const note = !focused ? sc.scmKey + ' hides'
    : inDock && fg.unconnected() ? 'm connect · tab git · ? keys'
    : inDock ? 'o open · O pipeline · tab git'
    : dock ? 'space stage · c commit · tab ' + fg.word() + ' · ? keys'
    : 'space stage · c commit · ? keys';
  return html`<section class=${'pane tree-pane scm-pane' + (focused ? ' focused' : '')} data-pane="tree" style=${style}
      onMouseDown=${() => { setFocus('tree'); redraw(); }}>
    ${header}
    <div class="pane-body">
      <${Branch} />
      <${Failed} />
      <${OpBanner} />
      ${G.loaded && st && !st.notGit && !st.error && html`<${ShipCard} />`}
      <${Filter} />
      ${G.prompt && html`<${Prompt} />`}
      <div class="tree-list scm-list">${body}</div>
      ${dock}
    </div>
    <footer class="pane-note">${note}</footer>
  </section>`;
}

// ---- the git output ----

export function GitOutput() {
  const list = G.output || [];
  const end = useRef(null);
  useLayoutEffect(() => { if (end.current) end.current.scrollIntoView({ block: 'end' }); }, [list.length]);
  return html`<div class="overlay-back" onMouseDown=${(e) => { if (e.target === e.currentTarget) sc.closeOutput(); }}>
    <div class="overlay pane focused wide git-output">
      <header class="pane-title"><span class="pane-name">git output<span class="dim"> · every command Source Control ran · esc closes</span></span></header>
      <div class="pane-body">
        ${!list.length && html`<div class="dim pad">no git commands yet</div>`}
        ${list.map((e) => html`<div class=${'git-out-entry' + (e.ok ? '' : ' failed')}>
          <div class="git-out-cmd"><span class="dim">${new Date(e.at).toLocaleTimeString()}</span> <span>$ ${e.args.join(' ')}</span>
            <span class="dim"> · ${e.took < 1 ? Math.round(e.took * 1000) + ' ms' : e.took.toFixed(1) + ' s'}</span>${e.ok ? '' : html` <span class="error">failed</span>`}</div>
          ${e.out && html`<pre class="git-out-text">${e.out}</pre>`}
        </div>`)}
        <div ref=${end}></div>
      </div>
    </div>
  </div>`;
}

export function gitOutputKey(k) {
  if (k === 'esc' || k === 'q' || k === 'enter') { sc.closeOutput(); return true; }
  return true;
}

hooks.gitOutputKey = gitOutputKey;
