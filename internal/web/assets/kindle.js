// What the Kindle themes need beyond kindle.css: your place in the file
// along the foot of the page, and the editors measured again when their type
// comes or goes. theme.js loads and starts it when one of them shows.

import { EditorView } from './vendor/codemirror.mjs';
import { T, lineHeight } from './theme.js';

const root = document.documentElement;
const shown = () => (root.getAttribute('data-theme') || '').startsWith('kindle');
const SCROLLERS = '.source-pane .cm-scroller, .sql-pane .md-preview, .sql-pane .sql-scroll';

// placeOf is how far down a box scrolled there has been read, 0 to 1, and
// the last of its lines on screen: the whole of one that doesn't scroll.
export function placeOf({ scrollTop, clientHeight, scrollHeight }, lines) {
  const at = scrollHeight > 0 ? Math.min((scrollTop + clientHeight) / scrollHeight, 1) : 1;
  return { at, line: Math.min(Math.max(Math.round(at * lines), 1), lines) };
}

// wheeled is the box the wheel last scrolled: the one being read, though
// another pane has the keys, until a key or a click.
let wheeled = null;

// reading is the box whose place shows: a Markdown file's page, else the
// source, or the compiled SQL while it has the keys.
function reading() {
  if (wheeled && wheeled.isConnected) return wheeled;
  const find = (s) => document.querySelector(s);
  return find('.sql-pane .md-preview') || find('.sql-pane.focused .sql-scroll') || find('.source-pane .cm-scroller') || find('.sql-pane .sql-scroll');
}

// linesOf is how many lines box has, 0 for a rendered Markdown file.
function linesOf(box) {
  const ed = box.closest('.cm-editor');
  const view = ed && EditorView.findFromDOM(ed);
  if (view) return view.state.doc.lines;
  const sql = box.querySelector('.sql-lines');
  return sql ? Math.round(sql.offsetHeight / lineHeight()) : 0;
}

function draw() {
  const loc = document.querySelector('.loc');
  if (!loc || !shown()) return;
  const box = reading();
  if (!box) { loc.replaceChildren(); return; }
  if (!loc.firstChild) loc.append(document.createElement('span'), document.createElement('i'), document.createElement('span'));
  const lines = linesOf(box), { at, line } = placeOf(box, lines), pc = Math.round(at * 100) + '%';
  const [where, bar, percent] = loc.children;
  where.textContent = lines ? `Line ${line} of ${lines}` : 'Preview';
  bar.style.setProperty('--at', pc);
  percent.textContent = pc;
}

let asked = false;
function place() {
  if (asked || !shown()) return;
  asked = true;
  requestAnimationFrame(() => { asked = false; draw(); });
}

// An editor keeps the line height and letter width it measured.
function measure() {
  for (const el of document.querySelectorAll('.cm-editor')) {
    const view = EditorView.findFromDOM(el);
    if (view) view.requestMeasure();
  }
  place();
}

let started = false;
export function start() {
  if (started) return;
  started = true;
  T.drawn = place; // view.js calls it each time the page is drawn
  new MutationObserver(measure).observe(root, { attributes: true, attributeFilter: ['data-theme'] });
  document.fonts.addEventListener('loadingdone', measure);
  document.addEventListener('scroll', place, { capture: true, passive: true });
  document.addEventListener('wheel', (e) => { wheeled = e.target.closest(SCROLLERS); place(); }, { capture: true, passive: true });
  for (const ev of ['keydown', 'mousedown']) document.addEventListener(ev, () => { wheeled = null; place(); }, true);
  measure();
}
