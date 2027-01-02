// The prod settings as forms (ADR 0037): prodCompilerOptions as a prod
// project, a prod dataset and more flags, in the compare with prod dialog
// and on the settings page; dbtProdTarget as a pick of the profile's
// targets.

import { h } from './vendor/preact.mjs';
import { useEffect } from './vendor/hooks.mjs';
import htm from './vendor/htm.mjs';
import { S, get, redraw, openRoot } from './state.js';
import { splitOptions, joinOptions, sameAsDev, boxHint, suggestions } from './prod-options.js';

const html = htm.bind(h);

// prodNames is /api/target as the forms read it: a Dataform project's
// workflow and dev names, a dbt project's profile and target; null until
// asked, and asked again each time a form opens.
let prodNames = null;
let namesRoot = '';
let asked = '';

function useProdNames() {
  useEffect(() => {
    const root = (S.boot && S.boot.root) || '';
    const ask = root + ':' + (S.state && S.state.compiles);
    if (S.mode !== 'project' || asked === ask) return;
    asked = ask;
    const again = () => { if (asked === ask) asked = ''; };
    get('/api/target').then((v) => { if (root === openRoot()) { prodNames = v; namesRoot = root; redraw(); } else again(); }).catch(again);
  }, []);
  return prodNames && namesRoot === openRoot() ? prodNames : null; // never another project's
}

// prodReleases are the release configurations of the Dataform repository of
// the project at releasesRoot, which the form suggests; asked for the first
// time a form that wants them opens, and not waited for. A failed look asks
// again with the next form. Each request has a number, so that only the
// last one's answer counts, and that only in the project it asked for:
// another project's prod must never be offered here.
let prodReleases = null;
let releasesRoot = '';
let releasesAsked = '';
let releasesSeq = 0;

// releasesNow are the open project's release configurations, null until
// they are known.
export const releasesNow = () => (prodReleases && releasesRoot === openRoot() ? prodReleases : null);

export async function askReleases() {
  const root = openRoot();
  if (!root || releasesAsked === root) return;
  const seq = ++releasesSeq;
  releasesAsked = root;
  if (prodReleases) { prodReleases = null; redraw(); }
  let v = null;
  try { v = await get('/api/target/suggest'); } catch { /* the form works without them */ }
  if (seq !== releasesSeq) return; // a later request's answer is the one
  if (!v || v.why || root !== openRoot()) releasesAsked = '';
  if (!v || root !== openRoot()) return;
  prodReleases = v.releases;
  releasesRoot = root;
  redraw();
}

function useReleases(wanted) {
  const root = openRoot();
  useEffect(() => { if (wanted) askReleases(); }, [wanted, root]);
  return wanted ? releasesNow() : null;
}

// Suggest offers releases to fill holder's boxes f from. Nothing is filled
// in until one is picked. unset says empty boxes aren't saved (ProdForm).
export function Suggest({ holder, f, releases, disabled, unset, onInput }) {
  const { offers, picked } = suggestions(releases, f);
  if (!offers.length) return null;
  const use = (r) => {
    Object.assign(f, splitOptions(r.options));
    if (f.more) holder.more = true;
    holder.focusProject = true;
    if (onInput) onInput();
    redraw();
  };
  return html`<div class="pf-suggest">
    ${offers.map((r) => html`<div class="pf-note">
      ${picked === r ? '✓ from ' : ''}release configuration "${r.name}"${r.gitCommitish ? ' (' + r.gitCommitish + ')' : ''}: ${r.options
        ? html`<code>${r.options}</code>${picked !== r && html` <button class="link" disabled=${disabled} onMouseDown=${(e) => e.preventDefault()} onClick=${() => use(r)}>use</button>`}`
        : unset ? 'builds the default targets: with the boxes empty, click “set: the default targets are prod”'
          : 'builds the default targets, so leave the boxes empty'}
      ${r.noFlag && r.noFlag.length > 0 && html`<div class="warn">⚠ it also sets ${r.noFlag.join(', ')}, which dataform compile has no flag for</div>`}
    </div>`)}
  </div>`;
}

// prodFields are a form's boxes for options, kept on holder so a redraw
// doesn't lose what was typed: holder.fields, and holder.more for whether
// more flags is open. They are of the project open then: another's start
// again from its own options, and nobody is editing them yet.
export function prodFields(holder, options) {
  const root = openRoot();
  if (!holder.fields || holder.root !== root) {
    if (holder.root !== root) holder.editing = false;
    holder.root = root;
    holder.fields = splitOptions(options || '');
    holder.more = !!holder.fields.more;
  }
  return holder.fields;
}

// prodOptionsOf are holder's boxes as prodCompilerOptions.
export const prodOptionsOf = (holder) => joinOptions(holder.fields || {});

// ProdForm draws holder's boxes; onInput is told of each change, onDone
// of leaving a box or enter. focus puts the cursor in the first box;
// unset says nothing sets the key, so empty boxes say nothing yet; suggest
// offers the project's release configurations.
export function ProdForm({ holder, options, disabled, focus, unset, suggest, onInput, onDone }) {
  const names = useProdNames();
  const releases = useReleases(!!suggest);
  const f = prodFields(holder, options);
  const set = (box) => (e) => { f[box] = e.currentTarget.value; if (onInput) onInput(); redraw(); };
  const key = (e) => { if (e.key === 'Enter' && onDone) { e.preventDefault(); onDone(true); } };
  // Moving between the form's own boxes is not leaving it.
  const leave = (e) => { if (onDone && !(e.relatedTarget && e.currentTarget.contains(e.relatedTarget))) onDone(false); };
  const box = (name, label) => html`<label class="pf-row">
    <span class="pf-label">${label}</span>
    <input class="set-input" value=${f[name]} placeholder=${boxHint(name, names)} spellcheck=${false} autocomplete="off" autocapitalize="off" autocorrect="off" disabled=${disabled}
      ref=${(e) => { if (e && name === 'project' && (holder.focusProject || (focus && !holder.focused))) { holder.focused = true; holder.focusProject = false; e.focus(); } }}
      onInput=${set(name)} onKeyDown=${key} />
  </label>`;
  const typed = !!joinOptions(f);
  const empty = !typed && !unset;
  const same = (typed || !unset) && names && sameAsDev(f, names);
  return html`<div class="prod-form" onFocusOut=${leave}>
    ${box('project', 'Prod project')}
    ${box('dataset', 'Prod dataset')}
    ${holder.more
      ? html`<label class="pf-row">
          <span class="pf-label">More flags</span>
          <input class="set-input" value=${f.more} placeholder="e.g. --vars=env=prod" spellcheck=${false} autocomplete="off" autocapitalize="off" autocorrect="off" disabled=${disabled}
            ref=${(e) => { if (e && holder.focusMore) { holder.focusMore = false; e.focus(); } }}
            onInput=${set('more')} onKeyDown=${key} />
        </label>`
      : html`<button class="link pf-more" disabled=${disabled} onMouseDown=${(e) => e.preventDefault()}
          onClick=${() => { holder.more = holder.focusMore = true; redraw(); }}>▸ more flags</button>`}
    <${Suggest} holder=${holder} f=${f} releases=${releases} disabled=${disabled} unset=${unset} onInput=${onInput} />
    ${(empty || same) && html`<div class=${'pf-note' + (same ? ' warn' : '')}>
      ${empty ? 'all empty: the default targets are prod' : ''}${empty && same ? ' · ' : ''}${same ? '⚠ prod names the same tables as dev' : ''}
    </div>`}
  </div>`;
}

// TargetPick is dbtProdTarget's control: the profile's targets, the one
// xf compiles with marked dev, with free text when no profile is read.
export function TargetPick({ value, inUse, disabled, onPick, children }) {
  const names = useProdNames();
  const prof = names && names.profile;
  if (!prof || !prof.targets || !prof.targets.length) return children;
  const dev = names.target || prof.default;
  return html`<span class="set-choices">
    ${prof.targets.map((t) => html`<button class=${'chip' + (value === t.name ? ' on' : value === null && inUse === t.name ? ' inuse' : '')} disabled=${disabled}
      title=${[t.database, t.schema].filter(Boolean).join('.')} onClick=${() => onPick(t.name)}>${t.name}${t.name === dev ? html` <span class="dim">dev</span>` : ''}</button>`)}
  </span>
  ${value && value === dev && html`<div class="pf-note warn">⚠ ${value} is the target xf compiles with (dev): prod names the same tables as dev</div>`}`;
}
