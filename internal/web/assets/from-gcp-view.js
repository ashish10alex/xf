// The screens of From Google Cloud (from-gcp.js).

import { h } from './vendor/preact.mjs';
import { useEffect, useRef } from './vendor/hooks.mjs';
import htm from './vendor/htm.mjs';
import { S, copy, keyName, redraw } from './state.js';
import { GearButton, TermBody } from './view.js';
import { ThemeButton } from './theme-view.js';
import { SetupList } from './setup-view.js';
import * as gcp from './from-gcp.js';

const html = htm.bind(h);

// useFocus gives the element the keys as it appears, and as state changes.
function useFocus(on = true, state = '') {
  const ref = useRef(null);
  useEffect(() => { if (on && ref.current) ref.current.focus(); }, [on, state]);
  return ref;
}

const Link = ({ href, children }) => html`<a href=${href} target="_blank" rel="noopener">${children} ↗</a>`;

export function FromGCP() {
  const g = S.gcp;
  const at = gcp.shown();
  // Its own keys: the browser's, with esc to go back.
  const keys = (e) => {
    if (e.target.closest && e.target.closest('.xterm')) return;
    if (e.key === 'Escape') { e.preventDefault(); e.stopPropagation(); gcp.back(); } else if (!e.metaKey && !e.ctrlKey && !e.altKey) e.stopPropagation();
  };
  return html`<div class="app picker-page">
    <main class="picker gcp" onKeyDown=${keys}>
      <h1><span class="badge">XF</span> open from Google Cloud<span class="spacer"></span><${ThemeButton} iconOnly /><${GearButton} /></h1>
      ${at === 'setup' ? html`<${SetupScreen} />` : at === 'repos' ? html`<${Repos} g=${g} />` : html`<${Clone} g=${g} c=${g.clone} />`}
      ${g.err && html`<p class="error" role="alert">${g.err}</p>`}
      ${g.term && S.caps.terminal && html`<section class="gcp-term" aria-label="Terminal">
        <header class="gcp-row"><span class="dim">terminal</span><span class="spacer"></span><button type="button" class="link" onClick=${() => { g.term = false; redraw(); }}>hide</button></header>
        <${TermBody} focused=${!!(S.setup && S.setup.running)} /></section>`}
      ${S.flash && html`<p class="warn" role="status">${S.flash}</p>`}
      <div class="footer"><button type="button" class="link" onClick=${gcp.back}><kbd>esc</kbd> ${at === 'clone' && g.clone.state === 'running' ? 'back to the projects; the download goes on' : at === 'clone' ? 'back to the repositories' : 'back to the projects'}</button></div>
    </main>
  </div>`;
}

function SetupScreen() {
  const ready = gcp.ready();
  const next = useFocus(ready);
  return html`<p class="dim">xf downloads your Dataform repository and opens it here. This computer needs these first; each command runs when you press its button.</p>
    ${S.setup ? html`<${SetupList} title="Set up this computer" keep=${true} />` : !S.gcp.err && html`<p class="dim" role="status">checking this computer…</p>`}
    ${S.setup && html`<div class="buttons gcp-row"><button type="button" ref=${next} class="run-btn" disabled=${!ready} onClick=${gcp.toRepos}>Continue</button>
      ${!ready && html`<span class="dim">once the steps are done</span>`}</div>`}`;
}

function Repos({ g }) {
  const box = useFocus();
  const note = gcp.projectNote(g);
  const others = g.suggested.filter((s) => s.id !== g.input.trim());
  const list = g.list;
  const submit = (e) => { e.preventDefault(); gcp.listRepos(); };
  return html`<form class="gcp-form" onSubmit=${submit}>
      <label for="gcp-project">Google Cloud project</label>
      <div class="gcp-row"><input id="gcp-project" class="set-input" ref=${box} value=${g.input} placeholder="its ID, such as acme-data-dev" spellcheck=${false} autocomplete="off" autocapitalize="off" autocorrect="off"
        aria-describedby="gcp-from" onInput=${(e) => { gcp.typeProject(e.currentTarget.value); redraw(); }} />
      <button type="submit" class="run-btn" disabled=${g.listing}>${g.listing ? 'listing…' : list ? 'List again' : 'List repositories'}</button></div>
      <p class="dim gcp-from" id="gcp-from">${note && html`<span key="from">from ${note}</span>`}
        ${others.map((s) => html`<span key=${s.id}>use <button type="button" class="link" onClick=${() => gcp.listRepos(s.id)}>${s.id}</button> (${s.from})</span>`)}</p>
    </form>
    ${!g.listing && list && (list.problem ? html`<${Problem} p=${list.problem} />` : html`<${RepoList} g=${g} list=${list} />`)}`;
}

function Problem({ p }) {
  return html`<div class="gcp-box" role="alert"><p>${p.text}</p>
    ${p.link && html`<p><${Link} href=${p.link}>${p.linkText}<//></p>`}
    ${p.kind === 'auth' && html`<button type="button" class="run-btn" onClick=${() => { S.gcp.step = 'setup'; gcp.checkSetup().catch(() => {}); redraw(); }}>Sign in…</button>`}</div>`;
}

function RepoList({ g, list }) {
  const rows = gcp.rows(g);
  const r = gcp.selected(g);
  const box = useFocus(list.repos.length > 0);
  const missing = list.unreachable && list.unreachable.length > 0 && html`<p class="warn">Google Cloud didn't answer for ${list.unreachable.join(', ')}: repositories there are missing from this list.</p>`;
  if (!list.repos.length) return html`<div class="gcp-box" role="status"><p>${list.project} has no Dataform repositories${missing ? ' that xf could reach' : ''}. Is it another project?</p>${missing}</div>`;
  const key = (e) => { if (gcp.repoKey(keyName(e))) { e.preventDefault(); e.stopPropagation(); } };
  return html`${list.repos.length > 10 && html`<input class="set-input gcp-filter" value=${g.filter} placeholder="filter" aria-label="Filter the repositories" spellcheck=${false} autocomplete="off" autocapitalize="off" autocorrect="off"
      onInput=${(e) => gcp.filterRepos(e.currentTarget.value)} onKeyDown=${(e) => { if (/^(Arrow(Up|Down)|Enter)$/.test(e.key)) key(e); }} />`}
    <div class="picker-list gcp-list" role="listbox" tabindex="0" ref=${box} aria-label=${'Dataform repositories in ' + list.project} aria-activedescendant=${r ? 'gcp-repo-' + g.cursor : undefined} onKeyDown=${key}>
      ${rows.map((x, i) => html`<div key=${x.location + '/' + x.name} id=${'gcp-repo-' + i} role="option" aria-selected=${i === g.cursor ? 'true' : 'false'} class=${'gcp-repo' + (i === g.cursor ? ' sel' : '')}
        ref=${(e) => { if (e && i === g.cursor) e.scrollIntoView({ block: 'nearest' }); }} onClick=${() => gcp.select(i)}>
        <span class="lead">${i === g.cursor ? '▸' : ''}</span><b>${x.displayName || x.name}</b><span class="dim">${x.location}</span>
        <span class=${x.git ? '' : 'dim'}>${x.git || x.why}${x.known && x.known.length > 0 && html` <span class="pick-open">on this computer</span>`}</span></div>`)}
      ${!rows.length && html`<div class="dim pad">no repository matches</div>`}
    </div>
    ${missing}
    ${r && html`<${Chosen} g=${g} r=${r} />`}`;
}

// Chosen is what can be done with the repository under the cursor.
function Chosen({ g, r }) {
  if (r.known && r.known.length) {
    return html`<div class="gcp-box"><p>${r.known.length > 1 ? 'Already on this computer. Which one?' : 'Already on this computer.'}</p>
      ${r.known.map((k) => html`<div class="gcp-row" key=${k.root}><code>${k.path}</code><button type="button" class="run-btn" disabled=${!!g.opening} onClick=${() => gcp.openProject(k.root)}>${g.opening === k.root ? 'opening…' : 'Open'}</button></div>`)}</div>`;
  }
  if (!r.git) {
    return html`<div class="gcp-box"><p>${r.why}</p><p class="dim">Its Git connection is in its settings in Google Cloud. After a change there, list the repositories again.</p>
      <p><${Link} href=${r.console}>Open ${r.name} in Google Cloud<//></p></div>`;
  }
  const submit = (e) => { e.preventDefault(); gcp.download(); };
  return html`<form class="gcp-box" onSubmit=${submit}>
    <label for="gcp-folder">Saves to</label>
    <div class="gcp-row"><input id="gcp-folder" class="set-input" value=${g.folder} spellcheck=${false} autocomplete="off" autocapitalize="off" autocorrect="off" aria-invalid=${g.folderErr ? 'true' : undefined} aria-describedby="gcp-folder-note"
      onInput=${(e) => { g.folder = e.currentTarget.value; g.folderErr = ''; redraw(); }} />
    <button type="submit" class="run-btn" disabled=${g.starting}>${g.starting ? 'starting…' : 'Download and open'}</button></div>
    <p id="gcp-folder-note" class=${g.folderErr ? 'warn' : 'dim'} role=${g.folderErr ? 'alert' : undefined}>${g.folderErr || 'A new folder. Git downloads it with the sign-in this computer has.'}</p>
  </form>`;
}

function Clone({ g, c }) {
  // A sign-in running in the terminal has the keys until it ends.
  const main = useFocus(!(S.setup && S.setup.running), c.state);
  const p = c.progress;
  if (c.state === 'running') {
    const pct = p.percent >= 0 ? p.percent : undefined;
    return html`<div class="gcp-box"><p><b>Downloading ${c.name}</b> <span class="dim">from ${c.git} over ${c.protocol}</span></p>
      <progress max="100" value=${pct} aria-label=${'Downloading ' + c.name}></progress>
      <p><span role="status">${p.phase}</span>${pct !== undefined && ' ' + pct + '%'} <span class="dim">· to ${c.folder}</span></p>
      <button type="button" class="run-btn" ref=${main} disabled=${g.cancelling} onClick=${gcp.cancel}>${g.cancelling ? 'cancelling…' : 'Cancel'}</button></div>`;
  }
  if (c.state === 'failed') return html`<${Failed} g=${g} c=${c} main=${main} />`;
  const found = c.found || [];
  if (!found.length) {
    return html`<div class="gcp-box" role="status"><p><b>${c.name} is downloaded, but it has no Dataform project.</b></p>
      <p>xf found no workflow_settings.yaml or dataform.json in it. It may be on another branch. The download stays in <code>${c.folder}</code>.</p>
      ${c.noBranch && html`<p>Note: ${gcp.branchNote(c)}.</p>`}
      <button type="button" class="run-btn" ref=${main} disabled=${!!g.opening} onClick=${() => gcp.openProject(c.root, true)}>Open it as a folder</button></div>`;
  }
  return html`<div class="gcp-box"><p role="status"><b>${c.name} is downloaded</b> <span class="dim">to ${c.folder}</span></p>
    ${c.noBranch && html`<p>Note: ${gcp.branchNote(c)}.</p>`}
    ${found.length > 1 && html`<p>It has ${found.length} Dataform projects. Which one do you want to open?</p>`}
    ${found.map((f, i) => html`<div class="gcp-row" key=${f.root}><code>${f.rel === '.' ? f.path : f.rel}</code>
      <button type="button" class="run-btn" ref=${i === 0 ? main : undefined} disabled=${!!g.opening} onClick=${() => gcp.openProject(f.root)}>${g.opening === f.root ? 'opening…' : 'Open'}</button></div>`)}</div>`;
}

function Failed({ g, c, main }) {
  const busy = !!(S.setup && S.setup.running);
  const steps = c.steps || [];
  return html`<div class="gcp-box"><p role="alert"><b>${c.name} wasn't downloaded.</b> ${c.text}</p>
    ${steps.length > 0 && html`<ol class="gcp-steps">${steps.map((s, i) => html`<li key=${i}>${s.text}
      ${s.link && html` <${Link} href=${s.link}>${s.linkText}<//>`}
      ${s.copy && html`<div class="gcp-row"><code class="setup-cmd">${s.copy}</code><button type="button" class="fix-copy" onClick=${() => copy(s.copy, 'copied the public key')}>copy</button></div>`}
      ${s.command && html`<div class="gcp-row"><code class="setup-cmd">${s.command}</code>
        ${S.caps.terminal && html`<button type="button" class="fix-run" disabled=${busy} aria-label=${'Run in the terminal: ' + s.command} onClick=${() => gcp.signIn(i)}>▸ run in terminal</button>`}
        <button type="button" class="fix-copy" aria-label=${'Copy ' + s.command} onClick=${() => copy(s.command, 'copied the command: run it in a terminal, then come back here')}>copy</button></div>`}</li>`)}</ol>`}
    <div class="gcp-row"><button type="button" class="run-btn" ref=${main} disabled=${g.starting} onClick=${() => gcp.again()}>Try again</button>
      ${c.other && html`<button type="button" class="run-btn" disabled=${g.starting} onClick=${() => gcp.again(c.other)}>Try over ${c.other} instead</button>`}</div>
    ${c.output && html`<details><summary>What Git said</summary><pre>${c.output}</pre></details>`}</div>`;
}
