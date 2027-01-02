// What forge-connect.js draws: the connect dialog.

import { h } from './vendor/preact.mjs';
import htm from './vendor/htm.mjs';
import { S, redraw, hooks, keyName, pageFindHasKeys } from './state.js';
import { hostStatus, kindName, F, sameHost } from './forge.js';
import * as fc from './forge-connect.js';
import { Modal } from './view.js';

const html = htm.bind(h);
const { C } = fc;

// grab gives the dialog the keys, whatever had them.
const grab = (e) => e && !e.contains(document.activeElement) && !pageFindHasKeys() && e.focus();
const Keys = ({ list }) => html`<div class="overlay-keys"><span class="keys">${list.map(([k, d]) => html`<span class="key"><kbd>${k}</kbd> ${d}</span>`)}</span></div>`;

// Btn leaves the keys in the box it is pressed beside, where a token made
// on the host's page is then pasted.
const Btn = ({ cls, onClick, children }) => html`<button class=${cls} onMouseDown=${(e) => e.preventDefault()} onClick=${() => onClick()}
  onKeyDown=${(e) => { if (e.key === 'Enter') e.stopPropagation(); }}>${children}</button>`;

// boxKeys are the keys of a box the dialog has a use for.
const boxKeys = ['esc', 'enter', 'up', 'down', 'ctrl+n', 'ctrl+p', 'ctrl+o', 'ctrl+c'];
function onKey(e) {
  let k = keyName(e);
  if (e.metaKey || e.altKey || e.isComposing || !boxKeys.includes(k)) return;
  // ctrl+c copies what is selected in the box.
  if (k === 'ctrl+c' && e.currentTarget.selectionStart !== e.currentTarget.selectionEnd) return;
  if (k === 'ctrl+n') k = 'down';
  if (k === 'ctrl+p') k = 'up';
  e.preventDefault();
  e.stopPropagation();
  fc.key(k);
}

const Box = (p) => html`<div class="query">
  <span class="prompt">${p.prompt}</span>
  <input type=${p.type || 'text'} value=${p.value} placeholder=${p.placeholder} aria-label=${p.placeholder} readOnly=${!!p.busy}
    spellcheck=${false} autocomplete="off" autocapitalize="off" autocorrect="off" ref=${grab}
    onInput=${(e) => p.onInput(e.currentTarget.value)} onPaste=${p.onPaste} onKeyDown=${onKey} />
</div>`;

function Hosts() {
  const list = fc.rows();
  return html`
    <${Box} key="hosts" prompt=">" value=${C.query} onInput=${fc.setQuery}
      placeholder=${C.replace ? 'find a connected host' : 'pick a host, or paste a repository URL'} />
    ${C.err && html`<div class="error pad">${C.err}</div>`}
    <div class="scroll branch-list">
      ${list.map((r, i) => {
        const st = r.typed ? { text: 'not in your projects yet', tone: 'dim' } : hostStatus(r);
        return html`<div class=${'pal-row two' + (i === C.cursor ? ' sel' : '')} key=${r.host}
            onMouseMove=${() => { if (C.cursor !== i) { C.cursor = i; redraw(); } }}
            onMouseDown=${(e) => { e.preventDefault(); fc.pick(i); }}>
          <span class="pal-text"><span class="pal-name">${r.typed ? 'connect ' : ''}${r.host}</span>
            <span class=${'pal-where ' + st.tone}>${st.text}</span></span>
          ${r.kind && html`<span class="set-tag">${kindName(r.kind)}</span>`}
        </div>`;
      })}
      ${!list.length && html`<div class="dim pad">${!F.hosts && !F.hostsError ? 'reading the hosts…' : F.hostsError || (C.query ? 'no host matches: paste a repository URL to add one' : 'no host has a token yet')}</div>`}
    </div>
    <${Keys} list=${[['enter', C.replace ? 'replace its token' : 'connect'], ['↑/↓', 'move'], ['esc', 'close']]} />`;
}

function Token() {
  const busy = C.phase === 'checking';
  const env = fc.envWins();
  return html`
    <${Box} key="token" prompt="⚿" type="password" value=${C.token} placeholder="paste the token" busy=${busy}
      onInput=${(v) => { C.token = v; C.err = ''; redraw(); }} onPaste=${() => setTimeout(fc.save, 0)} />
    <div class="fc-body">
      ${busy && html`<p class="dim">checking the token with ${C.host}…</p>`}
      ${C.err && html`<p class="error" role="alert">${C.err}</p>`}
      ${env && html`<p class="warn">$${env} is set, and xf uses it for ${C.host} over a token saved here.</p>`}
      ${!busy && html`<p>No token yet? <${Btn} cls="link blue" onClick=${fc.openTokenPage}>make one on ${C.host} ↗<//><span class="dim"> with ${fc.scope()} ticked.</span></p>
        ${C.kind === 'github' && html`<p class="dim">A fine-grained token works too: it needs read access to pull requests, actions and checks.</p>`}
        <p class="dim">xf checks the token, then keeps it in <span title=${(F.hosts && F.hosts.path) || ''}>tokens.json</span>, which only you can read.</p>`}
    </div>
    <${Keys} list=${[['enter', 'check and save'], ['ctrl+o', 'token page'], ['esc', C.direct ? 'close' : 'back']]} />`;
}

function Body() {
  const esc = ['esc', C.direct ? 'close' : 'back'];
  switch (C.phase) {
    case 'hosts': return html`<${Hosts} />`;
    case 'token': case 'checking': return html`<${Token} />`;
    case 'detecting':
      return html`<div class="fc-body"><p class="dim">asking ${C.host} what it runs…</p></div><${Keys} list=${[esc]} />`;
    case 'offline':
      return html`<div class="fc-body"><p class="warn">Couldn't reach ${C.host}. Is your VPN on?</p>
        ${C.err && html`<p class="dim">${C.err}</p>`}
        <div class="buttons"><${Btn} cls="run-btn" onClick=${fc.retry}>try again<//></div></div>
        <${Keys} list=${[['enter', 'try again'], esc]} />`;
    case 'http':
      return html`<div class="fc-body"><p class="warn">${C.host} only speaks http, so your token would travel to it unencrypted.</p>
        <div class="buttons"><${Btn} cls="run-btn" onClick=${fc.overHTTP}>connect it anyway<//></div></div>
        <${Keys} list=${[['enter', 'connect anyway'], esc]} />`;
    case 'kind':
      return html`<div class="fc-body"><p>xf couldn't tell what ${C.host} runs. Which is it?</p></div>
        <div class="branch-list">${fc.kinds.map(([, label], i) => html`<div class=${'pal-row two' + (i === C.cursor ? ' sel' : '')}
          onMouseMove=${() => { if (C.cursor !== i) { C.cursor = i; redraw(); } }}
          onMouseDown=${(e) => { e.preventDefault(); fc.pickKind(i); }}><span class="pal-name">${label}</span></div>`)}</div>
        <${Keys} list=${[['enter', 'choose'], ['↑/↓', 'move'], esc]} />`;
    case 'unsupported':
      return html`<div class="fc-body"><p>xf shows merge requests and pipelines from GitLab and GitHub only. Commit, push and pull work with ${C.host} as they are.</p>
        ${fc.offered() && html`<div class="buttons"><${Btn} cls="plain" onClick=${fc.ignore}>don't ask about ${C.host} again<//></div>`}</div>
        <${Keys} list=${[['esc', 'back']]} />`;
    case 'done': {
      const what = fc.outcome();
      return html`<div class="fc-body"><p class="ok">✓ signed in to ${C.host} as ${C.user}</p>
        <p class="dim">${what || 'Projects on it show their branch\'s ' + (C.kind === 'github' ? 'pull request' : 'merge request') + ' and pipeline now.'}</p></div>
        <${Keys} list=${[['enter', 'close']]} />`;
    }
  }
  return null;
}

function ConnectDialog() {
  const list = C.phase === 'hosts';
  const title = C.replace && list ? 'replace a host\'s token' : 'connect a git host';
  return html`<${Modal} title=${title} cls="forge-connect" onClose=${fc.close}>
    ${!list && html`<div class="fc-head">
      ${!C.direct && C.phase !== 'done' && html`<${Btn} cls="link" onClick=${fc.back}>hosts<//><span class="dim">/</span>`}
      <b class="fc-host">${C.host}</b>
      ${C.kind && html`<span class="set-tag">${kindName(C.kind)}</span>`}
      ${C.kind && C.phase === 'token' && !known() && html`<${Btn} cls="link dim" onClick=${fc.wrongKind}>not ${kindName(C.kind)}?<//>`}
    </div>`}
    <div class="fc-page" tabindex="-1" ref=${grab}><${Body} /></div>
  <//>`;
}

// known says xf had the host before, so what it runs isn't a guess.
const known = () => !!(F.hosts && F.hosts.hosts.some((x) => sameHost(x.host, C.host)));

hooks.forgeConnectOverlay = () => S.overlay === 'forgeConnect' && html`<${ConnectDialog} />`;
