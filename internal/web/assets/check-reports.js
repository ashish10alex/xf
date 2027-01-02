// The reports of the Checks page (checks.js): what a branch's columns break,
// and what its changes would scan and cost, as the server words them.

import { h } from './vendor/preact.mjs';
import { useEffect, useState } from './vendor/hooks.mjs';
import htm from './vendor/htm.mjs';
import { copy } from './state.js';

const html = htm.bind(h);

const raw = (s) => html`<span dangerouslySetInnerHTML=${{ __html: s || '' }}></span>`;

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

function ImpactPipeline({ steps, signature }) {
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
        <button type="button" class="run-btn" title=${pg.Access.Request} onClick=${() => { copy(pg.Access.Request, 'copied a request to send to an admin'); }}>Copy a request for an admin</button></p>`}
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

export function CostReport({ o }) {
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
