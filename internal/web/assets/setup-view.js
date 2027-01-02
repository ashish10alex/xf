// The setup list (ADR 0057): the steps that set this computer up for a
// Dataform project, over the panes while one is left to do. Each step's
// command runs only when its button is pressed.

import { h } from './vendor/preact.mjs';
import htm from './vendor/htm.mjs';
import { S, copy, redraw, runStep } from './state.js';
import { ownKeys } from './view.js';

const html = htm.bind(h);

const marks = { done: '✓', todo: '○', waiting: '·', checking: '◌', running: '▸' };

// stepRow is what the list says of step s of the setup v: how it stands
// (state, and the words for it) and what its button does: 'run' its command
// in the terminal tab, 'copy' it where there is none, 'link' to its
// installer where no command installs it, or '' for no button. A step being
// looked at again keeps its button, so the keys stay on it.
export function stepRow(s, v, terminal) {
  const state = v.running === s.id ? 'running' : s.state !== 'done' && v.checking && !v.running ? 'checking' : s.state;
  const words = { done: 'done', todo: 'to do', waiting: 'after ' + s.after, checking: 'checking…', running: v.runningIn ? 'running in ' + v.runningIn + "'s terminal" : 'running in the terminal' };
  const act = s.state !== 'todo' ? '' : s.command ? (terminal ? 'run' : 'copy') : s.url ? 'link' : '';
  return { state, word: words[state], act, blocked: act === 'run' && !!v.running };
}

// setupCount is the list's progress in words, which a screen reader is told
// as it changes.
export function setupCount(v) {
  const done = v.steps.filter((s) => s.state === 'done').length;
  const running = v.steps.find((s) => s.id === v.running);
  return done + ' of ' + v.steps.length + ' done' + (running ? ' · ' + running.name + ' is running in ' + (v.runningIn ? v.runningIn + "'s" : 'the') + ' terminal' : '');
}

const copyStep = (s) => copy(s.command, 'copied the command: run it in a terminal, then come back here');

function Step({ s, v }) {
  const r = stepRow(s, v, !!S.caps.terminal);
  const open = s.state !== 'done';
  return html`<li class=${'setup-step ' + r.state}>
    <span class="setup-mark" aria-hidden="true">${marks[r.state]}</span>
    <div class="setup-what">
      <div><b class="setup-name">${s.name}</b> <span class="setup-word">${r.word}</span>${s.detail && html` <span class=${'setup-detail' + (open ? ' warn' : ' dim')}>${s.detail}</span>`}${!open && html` <span class="dim">${s.for}</span>`}</div>
      ${open && html`<div class="dim">${s.for}</div>`}
    </div>
    ${open && html`<div class="setup-do">
      ${s.command && html`<code class="setup-cmd">${s.command}</code>`}
      ${r.act && html`<span class="setup-btns">
        ${r.act === 'run' && html`<button type="button" class="fix-run" aria-label=${'Run ' + s.name + ' in the terminal: ' + s.command} aria-disabled=${r.blocked ? 'true' : 'false'}
          onClick=${() => { if (!r.blocked) runStep(s.id); }}>▸ run in terminal</button>`}
        ${r.act !== 'link' && html`<button type="button" class="fix-copy" aria-label=${'Copy ' + s.command} onClick=${() => copyStep(s)}>copy</button>`}
        ${r.act === 'link' && html`<a class="fix-run" href=${s.url} target="_blank" rel="noopener">install ${s.name} ↗</a>`}
      </span>`}
      ${s.note && s.state === 'todo' && html`<div class="dim setup-note">${s.note}</div>`}
      ${r.act === 'link' && html`<div class="dim setup-note">Install it, then come back to this page.</div>`}
    </div>`}
  </li>`;
}

// SetupList lists the steps, under title. With keep it can't be hidden: it is
// what the page is on (from-gcp-view.js).
export function SetupList({ title = 'Finish setting up', keep }) {
  const v = S.setup;
  return html`<section class="setup" aria-label=${title} onKeyDown=${keep ? undefined : ownKeys}>
    <header class="setup-head">
      <b>${title}</b>
      <span class="dim" role="status">${setupCount(v)}</span>
      ${!keep && html`<button type="button" class="link auth-dismiss" aria-label="Hide the setup steps" title=${'Hide the steps: Setup: finish setting up, in the command palette, shows them again'}
        onClick=${() => { S.setupDismissed = true; redraw(); }}>✕</button>`}
    </header>
    <ol class="setup-steps">${v.steps.map((s) => html`<${Step} key=${s.id} s=${s} v=${v} />`)}</ol>
  </section>`;
}
