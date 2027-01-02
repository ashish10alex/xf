// What forge.js draws: the status line's merge request pill, the rows of
// its section in Source Control, and the hosts in Settings › Git.

import { h } from './vendor/preact.mjs';
import { useEffect } from './vendor/hooks.mjs';
import htm from './vendor/htm.mjs';
import { redraw, copy } from './state.js';
import * as fg from './forge.js';

const html = htm.bind(h);
const F = fg.F;

// ForgePill is the status line's: "!42 ✓", "+ MR", "⚿ connect <host>"…; a
// click opens Source Control at the section.
// last is for a line that ends with it, which the " · " then comes before.
export function ForgePill({ last } = {}) {
  const p = fg.pill();
  if (!p) return null;
  const dot = html`<span class="dim"> · </span>`;
  return html`${last && dot}<button class=${'link forge-pill ' + p.tone + (p.stale ? ' stale' : '') + (p.going ? ' going' : '')} title=${p.title}
    onClick=${() => p.run()}>${p.text}</button>${!last && dot}`;
}

const pad2 = (n) => String(n).padStart(2, '0');
const fmtSecs = (s) => {
  if (!s) return '';
  s = Math.round(s);
  if (s < 60) return s + 's';
  if (s < 3600) return Math.floor(s / 60) + 'm' + pad2(s % 60) + 's';
  return Math.floor(s / 3600) + 'h' + pad2(Math.floor(s / 60) % 60) + 'm';
};

// When a pipeline, stage or job ran, from its started and finished
// (ISO times, either missing): took is how long, at the time it started
// (14:02), when the date and time, for a tooltip.
const ms = (t) => (t ? Date.parse(t) : 0);
const took = (x) => (x.started && x.finished ? (ms(x.finished) - ms(x.started)) / 1000 : 0);
const at = (t) => { const d = new Date(t); return pad2(d.getHours()) + ':' + pad2(d.getMinutes()); };
const when = (x) => {
  if (!x.started) return '';
  const day = (t) => new Date(t).toLocaleString(undefined, { weekday: 'short', day: 'numeric', month: 'short', hour: '2-digit', minute: '2-digit' });
  const sameDay = x.finished && new Date(x.started).toDateString() === new Date(x.finished).toDateString();
  return '\nstarted ' + day(x.started) + (x.finished ? ' · finished ' + (sameDay ? at(x.finished) : day(x.finished)) + (took(x) ? ' · took ' + fmtSecs(took(x)) : '') : '');
};

// ran is the pipeline row's: "2 h ago · 4m12s" once it is done,
// "started 3 min ago" while it runs.
const ran = (p) => (p.finished ? fg.ago(ms(p.finished)) + (took(p) ? ' · ' + fmtSecs(took(p)) : '') : p.started ? 'started ' + fg.ago(ms(p.started)) : '');

// Status is a status's icon in its colour.
const Status = ({ s }) => html`<span class=${'forge-st ' + (fg.statusTone[s] || 'dim') + (fg.going(s) ? ' going' : '')} title=${s}>${fg.statusIcon[s] || '·'}</span>`;

// indent is a stage's or job's padding: ch at depth 0, 3ch more for each
// trigger job it is under.
const indent = (ch, r) => ch + 3 * (r.depth || 0) + 'ch';

// ForgeRow is one of the section's rows in Source Control's list.
export function ForgeRow({ r, cur, focused, onClick, refEl }) {
  const cls = (more) => 'scm-row forge ' + more + (cur ? ' cur' : '') + (cur && focused ? ' focused' : '');
  const down = (e) => { e.stopPropagation(); e.preventDefault(); onClick(r); };
  switch (r.kind) {
    case 'mrask': {
      const a = r.ask;
      const what = a.noUpstream ? 'push ' + fg.F.v.branch + ' to ' + a.remote + ' first?' : 'push ' + a.ahead + ' commit' + (a.ahead === 1 ? '' : 's') + ' to ' + a.remote + ' first?';
      const btn = (k, label) => html`<button class=${'confirm-btn' + (k === 'y' ? ' yes' : '')} onMouseDown=${(e) => { e.stopPropagation(); e.preventDefault(); fg.askKey(k); redraw(); }}><kbd>${k}</kbd>${label}</button>`;
      return html`<div class="tree-prompt confirm forge-ask">
        <div>${what}</div>
        <div class="dim">${fg.longWord()} pages show what is pushed</div>
        <div class="confirm-buttons">${btn('y', 'push, then open')}${btn('s', 'open anyway')}${btn('n', 'cancel')}</div>
      </div>`;
    }
    case 'mrnote':
      return html`<div class=${'scm-row note forge-note ' + r.tone + (r.wrap ? ' wrap' : '')} style="padding-left:3.5ch" title=${r.text}>${r.text}</div>`;
    case 'mrcreate':
      return html`<div class=${cls('forge-create' + (r.tone ? ' ' + r.tone : ''))} style="padding-left:3.5ch" onMouseDown=${down} ref=${refEl}>
        <span class="scm-name">${r.sign === undefined ? '+ ' : r.sign && r.sign + ' '}${r.text}</span><span class="spacer"></span>${!r.keyless && html`<kbd class="forge-key">m</kbd>`}</div>`;
    case 'mr': {
      const m = r.mr;
      const state = m.state !== 'open' ? m.state : m.draft ? 'draft' : '';
      return html`<div class=${cls('forge-mr')} style="padding-left:3.5ch" title=${fg.mrName(m) + ' ' + m.title + '\n' + m.source + ' → ' + m.target + '\no opens it'}
          onMouseDown=${down} ref=${refEl}>
        <span class="forge-num">${fg.mrName(m)}</span>
        <span class="scm-name">${fg.shownTitle(m)}</span>
        <span class="spacer"></span>
        ${state && html`<span class=${'forge-tag ' + (m.state === 'merged' ? 'ok' : m.state === 'closed' ? 'error' : 'dim')}>${state}</span>`}
        <span class="dim forge-flow">→ ${m.target}</span>
      </div>`;
    }
    case 'mrbase':
      return html`<div class=${cls('forge-base')} style="padding-left:3.5ch" title=${'R, I and C compare with ' + r.base + '; enter makes it ' + r.target}
          onMouseDown=${down} ref=${refEl}>
        <span class="warn scm-name">targets ${r.target} · xf compares with ${r.base}</span><span class="spacer"></span>
        <span class="scm-buttons" style="display:inline-flex"><button title="compare R, I and C with the target (enter)" onMouseDown=${down}>use ${r.target}</button></span>
      </div>`;
    case 'pipe': {
      const p = r.p;
      return html`<div class=${cls('forge-pipe')} style="padding-left:3.5ch" title=${'pipeline ' + p.status + (p.sha ? ' · ' + p.sha.slice(0, 8) : '') + when(p) + '\nO opens it'}
          onMouseDown=${down} ref=${refEl}>
        <${Status} s=${p.status} />
        <span class="scm-name">pipeline${p.id ? ' #' + p.id : ''}</span>
        <span class="spacer"></span>
        <span class="dim forge-ran shrink">${ran(p)}</span>
        <kbd class="forge-key">O</kbd>
      </div>`;
    }
    case 'stage': {
      const s = r.stage;
      return html`<div class=${cls('forge-stage')} style=${'padding-left:' + indent(3.5, r)} title=${s.name + ' · ' + s.status + when(s)}
          onMouseDown=${down} ref=${refEl}>
        <span class="tree-caret">${r.open ? '▾' : '▸'}</span>
        <${Status} s=${s.status} />
        <span class="scm-name">${s.name}</span>
        <span class="spacer"></span>
        <span class="dim forge-ran">${fmtSecs(took(s))}</span>
        <span class="scm-count">${(s.jobs || []).length}</span>
      </div>`;
    }
    case 'job': {
      const j = r.job;
      // A trigger job's caret sits left of its status, which lines up
      // with its siblings'.
      const title = r.down
        ? j.name + ' · its pipeline ' + (j.downstream.id ? '#' + j.downstream.id + ' ' : '') + j.status + when(j) + '\nenter shows its jobs · o opens it'
        : j.name + ' · ' + j.status + when(j) + '\nenter opens it';
      return html`<div class=${cls('forge-job')} style=${'padding-left:' + indent(r.down ? 4.9 : 6.5, r)} title=${title}
          onMouseDown=${down} ref=${refEl}>
        ${r.down && html`<span class="tree-caret">${r.open ? '▾' : '▸'}</span>`}
        <${Status} s=${j.status} />
        <span class="scm-name">${j.name}</span>
        <span class="spacer"></span>
        ${j.started && html`<span class="dim forge-ran">${at(j.started)}</span>`}
        <span class="dim forge-ran forge-took">${fmtSecs(j.seconds)}</span>
      </div>`;
    }
  }
  return null;
}

// ---- Settings › Git ----

// typed is what the connect box holds.
let typed = '';

// ConnectBox takes a repository's URL or a host to the connect dialog.
function ConnectBox() {
  const go = () => { const t = typed.trim(); typed = ''; fg.connect(t ? { typed: t } : undefined); redraw(); };
  return html`<div class="forge-add">
    <input class="set-input" placeholder="repository URL or host, e.g. gitlab.example.com" aria-label="Repository URL or host" value=${typed}
      spellcheck=${false} autocomplete="off" autocapitalize="off" autocorrect="off"
      onInput=${(e) => { typed = e.currentTarget.value; }}
      onKeyDown=${(e) => {
        if (e.key === 'Enter' && !e.isComposing) { e.preventDefault(); e.currentTarget.blur(); go(); }
        if (e.key === 'Escape') { e.preventDefault(); e.currentTarget.blur(); }
        e.stopPropagation();
      }} />
    <button class="chip on" onClick=${go}>connect</button>
  </div>`;
}

// HostCard is a host as a settings row: how it stands on the left, what to
// do and where its token comes from on the right.
function HostCard({ hv }) {
  const st = fg.hostStatus(hv);
  const env = hv.from && hv.from !== 'file';
  return html`<div class=${'set-row forge-host' + (hv.from === 'file' ? ' chg' : '')}>
    <div class="set-row-text">
      <div class="set-title">
        <span class="set-name">${hv.host}</span>
        ${hv.kind && html`<span class="set-tag">${fg.kindName(hv.kind)}</span>`}
      </div>
      <div class=${'set-doc ' + st.tone}>${st.text}</div>
    </div>
    <div class="set-ctl">
      <div class="set-field">
        ${!hv.token ? html`<button class=${'chip' + (hv.projects ? ' on' : '')} onClick=${() => fg.connect({ host: hv.host, kind: hv.kind })}>connect</button>`
          : !(env && hv.builtin) && html`<button class="chip" onClick=${() => fg.connect({ host: hv.host, kind: hv.kind })}>replace token</button>`}
        ${hv.entry && html`<button class="link dim" title="take it and its token out of tokens.json" onClick=${() => fg.deleteHost(hv)}>remove</button>`}
      </div>
      ${hv.token && html`<div class="set-src">${env ? html`from <code>$${hv.from}</code>` : html`token <code>${hv.token}</code>`}</div>`}
    </div>
  </div>`;
}

// GitHosting is the hosts xf reads merge requests and pipelines from, and
// those to connect (ADR 0020); only those in shown when given, as a search
// of the Settings finds them.
export function GitHosting({ shown }) {
  useEffect(() => { fg.loadHosts().then(fg.checkHosts); }, []);
  const v = F.hosts;
  return html`<div class="forge-hosts" id="set-git-hosts">
    <p class="dim set-file">Connect a host to show its merge requests and pipelines in xf. xf only reads from it.</p>
    ${!shown && html`<${ConnectBox} />`}
    ${F.hostsError && html`<div class="set-err set-block">${F.hostsError}</div>`}
    ${!v ? html`<div class="dim pad">reading…</div>` : (shown || fg.allHosts()).map((hv) => html`<${HostCard} key=${hv.host} hv=${hv} />`)}
    ${v && v.path && html`<details class="forge-where"><summary>where tokens are kept</summary>
      <p>In <button class="link" title="Copy the path" onClick=${() => copy(v.path, 'copied: ' + v.path)}>${v.path}</button>, which only you can read.</p>
      <p><code>$GITLAB_TOKEN</code> and <code>$GITHUB_TOKEN</code>, when set, win for gitlab.com and github.com, and stand in for another host of their kind with no token here.</p>
    </details>`}
  </div>`;
}
