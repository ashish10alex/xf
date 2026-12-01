// What markdown.js draws: pane 2's body beside a Markdown file, the file
// rendered (ADR 0027).

import { h } from './vendor/preact.mjs';
import { useLayoutEffect, useRef } from './vendor/hooks.mjs';
import htm from './vendor/htm.mjs';
import { hooks, redraw, setFocus, copy } from './state.js';
import { SRC } from './source.js';
import { shownReady, shownHTML, shownError, follow, setBox, markdownPainted } from './markdown.js';

const html = htm.bind(h);

// MarkdownBody is the rendered file. The server kept only the safe part of
// the file's raw HTML (markdown.go), so its HTML goes in as it comes. A
// code block's copy button copies the block.
function MarkdownBody() {
  const box = useRef(null);
  const doc = useRef(null);
  const drawn = useRef(null); // the HTML in the doc
  const ready = shownReady();
  const body = shownHTML();
  const err = shownError();
  const root = SRC.root;
  const file = SRC.file;
  useLayoutEffect(() => {
    setBox(box.current);
    return () => setBox(null);
  }, []);
  useLayoutEffect(() => {
    const el = doc.current;
    if (el && drawn.current !== body) { el.innerHTML = body; drawn.current = body; }
    if (ready) markdownPainted(root, file);
  }, [body, ready, root, file]);
  return html`<div class="md-preview scroll" ref=${box}
      onMouseDown=${(e) => { e.stopPropagation(); setFocus('sql'); redraw(); }}
      onClick=${(e) => {
        const btn = e.target instanceof Element && e.target.closest('.md-copy');
        if (btn) {
          const pre = btn.closest('.md-code-block')?.querySelector('pre');
          if (pre) copy(pre.textContent.replace(/\n$/, ''), 'copied the code');
          return;
        }
        const a = e.target instanceof Element && e.target.closest('a[href]');
        if (!a) return;
        e.preventDefault();
        follow(a);
      }}>
    <div class="md-doc" ref=${doc}></div>
    ${err && html`<div class="error pad">${err}</div>`}
    ${!ready && !err && html`<div class="dim pad">rendering…</div>`}
  </div>`;
}

hooks.markdownBody = MarkdownBody;
