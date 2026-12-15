// In-page find bar for xf app (macOS WKWebView): a Chrome-style floating
// HUD pill anchored at the top-right of the window so it searches and
// highlights across the whole visible UI (SQL editor, results grid,
// settings, preview, checks, logs, diffs). Lazy-loaded on first ⌘F /
// ctrl+f / Edit → Find so it adds nothing to xf web's first-load budget.
//
// Walks visible text inside the active overlay (or #root) grouped by
// layout block boundaries, highlights matches via the CSS Custom
// Highlight API (zero DOM mutation against Preact's tree), and scrolls
// scrollable panes to the active match.

import { EditorView } from './vendor/codemirror.mjs';

const MAX_MATCHES = 5000;
const REFRESH_MS = 150;
const RECT_VERIFY_LIMIT = 200;
const SKIP_TAGS = new Set(['SCRIPT', 'STYLE', 'NOSCRIPT', 'TEMPLATE', 'TEXTAREA', 'INPUT', 'SELECT', 'SVG']);
const WS_RE = /[ \t\n\r\f\u00a0]+/g;
const NBSP_RE = /\u00a0/g;
const NON_WS_RE = /[^ \t\n\r\f\u00a0]/;
const segNormCache = new WeakMap();

// ---- pure helpers (unit-tested in Node without a DOM) ----

// normalizeSegment folds a block segment's runs ([{ node, text, preserveWS }])
// into a single searchable string plus per-character start/end maps back to
// original (node, offset) positions. Collapses [\s\u00a0]+ when !preserveWS,
// normalises \u00a0 to space everywhere, and folds case per code unit so
// multi-char expansions (e.g. 'İ'.toLowerCase() === 'i\u0307') never shift
// offsets of later matches.
export function normalizeSegment(runs, caseSensitive = false) {
  let text = '';
  const starts = [];
  const ends = [];
  let inWS = false;

  for (let r = 0; r < runs.length; r++) {
    const { node, text: raw, preserveWS } = runs[r];
    if (!raw) continue;
    for (let i = 0; i < raw.length; i++) {
      const ch = raw[i];
      const isWS = ch === ' ' || ch === '\t' || ch === '\n' || ch === '\r' || ch === '\f' || ch === '\u00a0';
      if (!preserveWS && isWS) {
        if (inWS) {
          ends[ends.length - 1] = { node, offset: i + 1 };
        } else {
          inWS = true;
          text += ' ';
          starts.push({ node, offset: i });
          ends.push({ node, offset: i + 1 });
        }
        continue;
      }
      inWS = false;
      const mapped = ch === '\u00a0' ? ' ' : (caseSensitive ? ch : ch.toLowerCase());
      for (let j = 0; j < mapped.length; j++) {
        text += mapped[j];
        starts.push({ node, offset: i });
        ends.push({ node, offset: i + 1 });
      }
    }
  }
  return { text, starts, ends };
}

// foldRunsText builds only the normalized case-sensitive string for runs
// without allocating per-character DOM position objects, and returns the
// total raw UTF-16 length so 1:1 segments can skip position-map allocation.
function foldRunsText(runs) {
  let out = '';
  let rawLen = 0;
  let inWS = false;
  for (let r = 0; r < runs.length; r++) {
    const { text: raw, preserveWS } = runs[r];
    if (!raw) continue;
    rawLen += raw.length;
    if (preserveWS) {
      inWS = false;
      out += raw.includes('\u00a0') ? raw.replace(NBSP_RE, ' ') : raw;
    } else {
      let part = raw.replace(WS_RE, ' ');
      if (inWS && part.charCodeAt(0) === 32) part = part.slice(1);
      if (part.length) {
        inWS = part.charCodeAt(part.length - 1) === 32;
        out += part;
      }
    }
  }
  return { text: out, rawLen };
}

function locateInRunsDirect(runs, idx, isEnd) {
  let off = 0;
  for (let r = 0; r < runs.length; r++) {
    const raw = runs[r].text;
    if (!raw) continue;
    const next = off + raw.length;
    if (idx < next) return { node: runs[r].node, offset: idx - off + (isEnd ? 1 : 0) };
    off = next;
  }
  return null;
}

// buildPosMap builds flat parallel arrays mapping normalized indices back to
// original (node, offset) positions only for segments that actually match
// and had whitespace collapsed or expanding Unicode case folding.
function buildPosMap(runs, caseSensitive) {
  const startNodes = [];
  const startOffsets = [];
  const endNodes = [];
  const endOffsets = [];
  let inWS = false;
  for (let r = 0; r < runs.length; r++) {
    const { node, text: raw, preserveWS } = runs[r];
    if (!raw) continue;
    for (let i = 0; i < raw.length; i++) {
      const cc = raw.charCodeAt(i);
      const isWS = cc === 32 || cc === 9 || cc === 10 || cc === 13 || cc === 12 || cc === 160;
      if (!preserveWS && isWS) {
        if (inWS) {
          endNodes[endNodes.length - 1] = node;
          endOffsets[endOffsets.length - 1] = i + 1;
        } else {
          inWS = true;
          startNodes.push(node);
          startOffsets.push(i);
          endNodes.push(node);
          endOffsets.push(i + 1);
        }
        continue;
      }
      inWS = false;
      const ch = raw[i];
      const mapped = cc === 160 ? ' ' : (caseSensitive ? ch : ch.toLowerCase());
      for (let j = 0; j < mapped.length; j++) {
        startNodes.push(node);
        startOffsets.push(i);
        endNodes.push(node);
        endOffsets.push(i + 1);
      }
    }
  }
  return { startNodes, startOffsets, endNodes, endOffsets };
}

function getSegEntry(seg) {
  let entry = segNormCache.get(seg);
  if (seg.runs) {
    const len = seg.runs.length;
    const t0 = len === 1 ? seg.runs[0].text : null;
    if (entry && entry.runs === seg.runs && entry.len === len && entry.t0 === t0) return entry;
    const { text: cs, rawLen } = foldRunsText(seg.runs);
    const direct = cs.length === rawLen;
    const singleNode = direct && len === 1 ? seg.runs[0].node : null;
    entry = { runs: seg.runs, len, t0, cs, ci: null, direct, single: direct && len === 1, node: singleNode, posCS: null, posCI: null };
    segNormCache.set(seg, entry);
    return entry;
  }
  const raw = seg.text || '';
  if (entry && entry.raw === raw) return entry;
  const cs = raw.includes('\u00a0') ? raw.replace(NBSP_RE, ' ') : raw;
  entry = { raw, cs, ci: null, direct: true, single: true, node: null, posCS: null, posCI: null };
  segNormCache.set(seg, entry);
  return entry;
}

function getPosMap(seg, entry, caseSensitive) {
  const sameLen = !caseSensitive && entry.ci !== null && entry.ci.length === entry.cs.length;
  if (caseSensitive || sameLen) {
    if (!entry.posCS) {
      const runs = seg.runs || [{ node: null, text: seg.text || '', preserveWS: true }];
      entry.posCS = buildPosMap(runs, true);
    }
    return entry.posCS;
  }
  if (!entry.posCI) {
    const runs = seg.runs || [{ node: null, text: seg.text || '', preserveWS: true }];
    entry.posCI = buildPosMap(runs, false);
  }
  return entry.posCI;
}

// findTextMatches finds occurrences of query across segments. Each segment
// is either { runs: [{ node, text, preserveWS }] } or a plain { text }.
// Returns [{ seg, start, end, startPos, endPos }] up to limit.
export function findTextMatches(segments, query, caseSensitive = false, limit = MAX_MATCHES) {
  if (!query) return [];
  const rawNeedle = query.includes('\u00a0') ? query.replace(NBSP_RE, ' ') : query;
  const needle = caseSensitive ? rawNeedle : rawNeedle.toLowerCase();
  if (!needle) return [];
  const nLen = needle.length;
  const out = [];
  for (let s = 0; s < segments.length; s++) {
    const seg = segments[s];
    const entry = getSegEntry(seg);
    const hay = caseSensitive ? entry.cs : (entry.ci ?? (entry.ci = entry.cs.toLowerCase()));
    if (!hay || hay.length < nLen) continue;
    let idx = hay.indexOf(needle, 0);
    if (idx < 0) continue;
    const sameLen = hay.length === entry.cs.length;
    const directSingle = entry.single && sameLen;
    const directMulti = !directSingle && entry.direct && sameLen;
    const pos = directSingle || directMulti ? null : getPosMap(seg, entry, caseSensitive);
    while (idx >= 0) {
      const end = idx + nLen;
      out.push({
        seg: s,
        start: idx,
        end,
        startPos: directSingle
          ? { node: entry.node, offset: idx }
          : directMulti
            ? locateInRunsDirect(seg.runs, idx, false)
            : { node: pos.startNodes[idx], offset: pos.startOffsets[idx] },
        endPos: directSingle
          ? { node: entry.node, offset: end }
          : directMulti
            ? locateInRunsDirect(seg.runs, end - 1, true)
            : { node: pos.endNodes[end - 1], offset: pos.endOffsets[end - 1] },
      });
      if (out.length >= limit) return out;
      idx = hay.indexOf(needle, end);
    }
  }
  return out;
}

// stepIndex advances idx by delta (+1 or -1), wrapping around total.
export function stepIndex(idx, delta, total) {
  if (total <= 0) return -1;
  if (idx < 0) return delta < 0 ? total - 1 : 0;
  return (idx + delta + total) % total;
}

// createThrottle coalesces bursts without starving under continuous updates.
export function createThrottle(fn, ms, setT = setTimeout, clearT = clearTimeout) {
  let timer = 0;
  return {
    trigger() {
      if (timer) return;
      timer = setT(() => {
        timer = 0;
        fn();
      }, ms);
    },
    cancel() {
      if (timer) { clearT(timer); timer = 0; }
    },
  };
}

// ---- state ----

const st = {
  open: false,
  query: '',
  caseSensitive: false,
  matches: [],   // DOM Range[]
  capped: false,
  index: -1,
  returnFocus: null,
  host: null,
  input: null,
  countEl: null,
  caseBtn: null,
  prevBtn: null,
  nextBtn: null,
  fallbackEl: null,
  observer: null,
  throttle: null,
  fallbackSync: null,
  segCache: null, // { root, segments } cached while bar is open, invalidated on DOM mutation
};

export const findBarOpen = () => st.open;

// ---- DOM collection, highlighting and scrolling ----

const isInlineDisplay = (d) => d === 'inline' || d === 'contents';
const isItemContainer = (d) => d === 'flex' || d === 'inline-flex' || d === 'grid' || d === 'inline-grid';
const preservesWhitespace = (ws) => ws === 'pre' || ws === 'pre-wrap' || ws === 'break-spaces';

function searchRoot() {
  const root = document.getElementById('root');
  if (!root) return null;
  const overlays = root.querySelectorAll('.overlay-back:not(.lost-back)');
  for (let i = overlays.length - 1; i >= 0; i--) {
    const ov = overlays[i];
    if (!ov.hidden && getComputedStyle(ov).display !== 'none') return ov;
  }
  return root;
}

function collectSegments(root) {
  const segments = [];
  let cur = null;
  const flush = () => {
    if (cur && cur.runs.length) {
      // Skip collapsed whitespace-only segments between block elements.
      let keep = false;
      for (let i = 0; i < cur.runs.length; i++) {
        const run = cur.runs[i];
        if (run.preserveWS || NON_WS_RE.test(run.text)) { keep = true; break; }
      }
      if (keep) segments.push(cur);
    }
    cur = null;
  };
  const walk = (node, preserveWS, splitChild) => {
    if (node.nodeType === 3) {
      const v = node.nodeValue;
      if (!v) return;
      if (!cur) cur = { runs: [] };
      cur.runs.push({ node, text: v, preserveWS });
      return;
    }
    if (node.nodeType !== 1) return;
    const tag = (node.tagName || '').toUpperCase();
    if (SKIP_TAGS.has(tag) || node.hidden) return;
    if (node.style && node.style.display === 'none') return;
    if (node.classList && (node.classList.contains('cm-gutters') || node.classList.contains('cm-panels'))) return;
    // Empty element with no open segment cannot emit text or split runs.
    if (!node.firstChild && !cur) return;
    const cs = getComputedStyle(node);
    if (cs.display === 'none' || cs.visibility === 'hidden') return;
    const breaks = splitChild || tag === 'BR' || !isInlineDisplay(cs.display);
    if (breaks) flush();
    if (!node.firstChild) return;
    const childPreserve = preservesWhitespace(cs.whiteSpace);
    const childSplits = isItemContainer(cs.display);
    if (tag === 'DETAILS' && !node.open) {
      for (let c = node.firstChild; c; c = c.nextSibling) {
        if (c.nodeType === 1 && (c.tagName || '').toUpperCase() === 'SUMMARY') {
          walk(c, childPreserve, childSplits);
        }
      }
    } else {
      for (let c = node.firstChild; c; c = c.nextSibling) walk(c, childPreserve, childSplits);
    }
    if (breaks) flush();
  };
  walk(root, false, false);
  flush();
  return segments;
}

function getSegments(root) {
  if (st.segCache && st.segCache.root === root) return st.segCache.segments;
  const segments = collectSegments(root);
  if (st.open) st.segCache = { root, segments };
  return segments;
}

function buildRanges(root, query, caseSensitive) {
  if (!query || !root) return { ranges: [], capped: false };
  const segments = getSegments(root);
  const hits = findTextMatches(segments, query, caseSensitive, MAX_MATCHES + 1);
  const capped = hits.length > MAX_MATCHES;
  if (capped) hits.length = MAX_MATCHES;
  // Verify client rects on small hit sets or whitespace-only queries; on
  // large hit sets (e.g. single-character typing), skip per-range geometry
  // reads since collectSegments already filters hidden subtrees and empty blocks.
  const verifyRects = hits.length <= RECT_VERIFY_LIMIT || !/\S/.test(query);
  const ranges = [];
  for (let i = 0; i < hits.length; i++) {
    const h = hits[i];
    if (!h.startPos || !h.endPos || !h.startPos.node || !h.endPos.node) continue;
    const r = document.createRange();
    try {
      r.setStart(h.startPos.node, h.startPos.offset);
      r.setEnd(h.endPos.node, h.endPos.offset);
      if (!r.collapsed && (!verifyRects || r.getClientRects().length > 0)) ranges.push(r);
    } catch { /* node vanished */ }
  }
  return { ranges, capped };
}

function supportsHighlights() {
  return typeof CSS !== 'undefined' && !!CSS.highlights && typeof Highlight === 'function';
}

function positionFallback() {
  if (!st.fallbackEl) return;
  if (!st.open || st.index < 0 || st.index >= st.matches.length) {
    st.fallbackEl.hidden = true;
    return;
  }
  const r = st.matches[st.index];
  if (!r.startContainer.isConnected || r.collapsed) {
    st.fallbackEl.hidden = true;
    return;
  }
  const rect = r.getBoundingClientRect();
  if (rect.width <= 0 && rect.height <= 0) {
    st.fallbackEl.hidden = true;
    return;
  }
  st.fallbackEl.hidden = false;
  st.fallbackEl.style.left = rect.left + 'px';
  st.fallbackEl.style.top = rect.top + 'px';
  st.fallbackEl.style.width = rect.width + 'px';
  st.fallbackEl.style.height = rect.height + 'px';
}

function clearHighlights() {
  if (supportsHighlights()) {
    CSS.highlights.delete('xf-find');
    CSS.highlights.delete('xf-find-active');
  }
  if (st.fallbackSync) {
    window.removeEventListener('scroll', st.fallbackSync, true);
    window.removeEventListener('resize', st.fallbackSync);
    st.fallbackSync = null;
  }
  if (st.fallbackEl) {
    st.fallbackEl.remove();
    st.fallbackEl = null;
  }
}

function paintHighlights() {
  clearHighlights();
  if (!st.open || !st.matches.length) return;
  if (supportsHighlights()) {
    const all = new Highlight();
    for (let i = 0; i < st.matches.length; i++) {
      if (i !== st.index) all.add(st.matches[i]);
    }
    CSS.highlights.set('xf-find', all);
    if (st.index >= 0 && st.index < st.matches.length) {
      CSS.highlights.set('xf-find-active', new Highlight(st.matches[st.index]));
    }
    return;
  }
  // Fallback when CSS Custom Highlight API isn't available: draw a
  // non-interactive box over the active match and track scroll/resize.
  if (st.index >= 0 && st.index < st.matches.length) {
    const box = document.createElement('div');
    box.className = 'page-find-fallback';
    document.body.appendChild(box);
    st.fallbackEl = box;
    positionFallback();
    st.fallbackSync = positionFallback;
    window.addEventListener('scroll', st.fallbackSync, { capture: true, passive: true });
    window.addEventListener('resize', st.fallbackSync, { passive: true });
  }
}

function scrollRangeIntoView(range) {
  if (!range) return;
  let el = range.startContainer;
  if (el.nodeType !== 1) el = el.parentElement;
  if (!el) return;
  let cur = el;
  while (cur && cur !== document.body && cur !== document.documentElement) {
    const cs = getComputedStyle(cur);
    const canY = /(auto|scroll|overlay)/.test(cs.overflowY) && cur.scrollHeight > cur.clientHeight + 1;
    const canX = /(auto|scroll|overlay)/.test(cs.overflowX) && cur.scrollWidth > cur.clientWidth + 1;
    if (canY || canX) {
      const r = range.getBoundingClientRect();
      const c = cur.getBoundingClientRect();
      const pad = 24;
      if (canY && (r.top < c.top + pad || r.bottom > c.bottom - pad)) {
        cur.scrollTop += (r.top - c.top) - (c.height - r.height) / 2;
      }
      if (canX && (r.left < c.left + pad || r.right > c.right - pad)) {
        cur.scrollLeft += (r.left - c.left) - (c.width - r.width) / 2;
      }
    }
    cur = cur.parentElement;
  }
  const rect = range.getBoundingClientRect();
  if (rect.bottom < 0 || rect.top > window.innerHeight) {
    el.scrollIntoView({ block: 'center', inline: 'nearest' });
  }
}

function updateUI() {
  if (!st.host) return;
  const total = st.matches.length;
  const none = !!st.query && total === 0;
  st.host.classList.toggle('no-hits', none);
  if (!st.query) {
    st.countEl.textContent = '';
  } else if (total === 0) {
    st.countEl.textContent = '0/0';
  } else {
    st.countEl.textContent = `${st.index + 1}/${total}${st.capped ? '+' : ''}`;
  }
  st.caseBtn.classList.toggle('on', st.caseSensitive);
  st.caseBtn.setAttribute('aria-pressed', String(st.caseSensitive));
  st.prevBtn.disabled = total === 0;
  st.nextBtn.disabled = total === 0;
}

function nearestVisibleIndex(ranges) {
  if (!ranges.length) return -1;
  const vh = window.innerHeight, vw = window.innerWidth;
  let offscreenEl = null;
  for (let i = 0; i < ranges.length; i++) {
    const el = ranges[i].startContainer.parentElement;
    if (el && el === offscreenEl) continue;
    const r = ranges[i].getBoundingClientRect();
    if ((r.width > 0 || r.height > 0) && r.bottom >= 0 && r.top <= vh && r.right >= 0 && r.left <= vw) {
      return i;
    }
    if (el && i + 1 < ranges.length && ranges[i + 1].startContainer.parentElement === el) {
      const pr = el.getBoundingClientRect();
      if (pr.bottom < 0 || pr.top > vh || pr.right < 0 || pr.left > vw) offscreenEl = el;
    }
  }
  return 0;
}

function matchAnchor(ranges, anchor, prevIndex) {
  if (!ranges.length) return -1;
  if (anchor) {
    for (let i = 0; i < ranges.length; i++) {
      if (ranges[i].startContainer === anchor.node && ranges[i].startOffset === anchor.offset) {
        return i;
      }
    }
    if (Number.isFinite(anchor.top)) {
      let best = 0, bestDist = Infinity;
      for (let i = 0; i < ranges.length; i++) {
        const d = Math.abs(ranges[i].getBoundingClientRect().top - anchor.top);
        if (d < bestDist) { bestDist = d; best = i; }
      }
      return best;
    }
  }
  return prevIndex >= 0 ? Math.min(prevIndex, ranges.length - 1) : 0;
}

function search(preserveIndex = false) {
  let anchor = null;
  if (preserveIndex && st.index >= 0 && st.index < st.matches.length) {
    const cur = st.matches[st.index];
    if (cur.startContainer.isConnected && !cur.collapsed) {
      const rect = cur.getBoundingClientRect();
      anchor = { node: cur.startContainer, offset: cur.startOffset, top: rect.top };
    }
  }
  const prevIndex = st.index;
  const root = searchRoot();
  const { ranges, capped } = buildRanges(root, st.query, st.caseSensitive);
  st.matches = ranges;
  st.capped = capped;
  if (!ranges.length) {
    st.index = -1;
  } else if (preserveIndex) {
    st.index = matchAnchor(ranges, anchor, prevIndex);
  } else {
    st.index = nearestVisibleIndex(ranges);
  }
  if (!preserveIndex && st.index >= 0) scrollRangeIntoView(st.matches[st.index]);
  paintHighlights();
  updateUI();
}

function rangesStale(nextIdx) {
  if (!st.segCache) return true;
  if (!st.matches.length) return !!st.query;
  for (let i = 0; i < st.matches.length; i++) {
    const r = st.matches[i];
    if (!r.startContainer.isConnected || r.collapsed) return true;
  }
  const target = st.matches[nextIdx];
  if (target && target.getClientRects().length === 0) return true;
  return false;
}

function step(delta) {
  if (!st.query) return;
  const cand = st.matches.length ? stepIndex(st.index, delta, st.matches.length) : -1;
  if (rangesStale(cand)) {
    st.segCache = null;
    if (st.throttle) st.throttle.cancel();
    search(true);
  }
  if (!st.matches.length) return;
  st.index = stepIndex(st.index, delta, st.matches.length);
  scrollRangeIntoView(st.matches[st.index]);
  paintHighlights();
  updateUI();
}

// ---- MutationObserver while open ----

function watchRoot() {
  if (st.observer || typeof MutationObserver === 'undefined') return;
  const root = document.getElementById('root');
  if (!root) return;
  st.throttle = createThrottle(() => {
    if (st.open && st.query) search(true);
  }, REFRESH_MS);
  st.observer = new MutationObserver(() => {
    st.segCache = null;
    if (!st.open || !st.query) return;
    st.throttle.trigger();
  });
  st.observer.observe(root, {
    childList: true,
    subtree: true,
    characterData: true,
    attributes: true,
    attributeFilter: ['class', 'style', 'hidden', 'open'],
  });
}

function unwatchRoot() {
  if (st.throttle) {
    st.throttle.cancel();
    st.throttle = null;
  }
  if (st.observer) {
    st.observer.disconnect();
    st.observer = null;
  }
}

// ---- Floating HUD Pill DOM (Proposal A) ----

function ensureBar() {
  if (st.host) return;
  const host = document.createElement('div');
  host.className = 'page-find';
  host.setAttribute('role', 'search');
  host.setAttribute('aria-label', 'Find in page');

  const field = document.createElement('div');
  field.className = 'page-find-field';

  const input = document.createElement('input');
  input.type = 'text';
  input.className = 'page-find-input';
  input.placeholder = 'Find in page…';
  input.setAttribute('aria-label', 'Find in page');
  input.setAttribute('autocomplete', 'off');
  input.setAttribute('autocorrect', 'off');
  input.setAttribute('autocapitalize', 'off');
  input.spellcheck = false;

  const count = document.createElement('span');
  count.className = 'page-find-count';
  count.setAttribute('role', 'status');
  count.setAttribute('aria-live', 'polite');

  const mkBtn = (cls, label, ariaLabel, title, onClick) => {
    const b = document.createElement('button');
    b.type = 'button';
    b.className = cls;
    b.textContent = label;
    b.title = title;
    b.setAttribute('aria-label', ariaLabel);
    b.addEventListener('mousedown', (e) => e.preventDefault());
    b.addEventListener('click', onClick);
    return b;
  };

  const caseBtn = mkBtn('page-find-tog', 'Aa', 'Match case', 'Match case', () => {
    st.caseSensitive = !st.caseSensitive;
    search(false);
    input.focus();
  });
  field.append(input, count, caseBtn);

  const actions = document.createElement('div');
  actions.className = 'page-find-actions';
  const prevBtn = mkBtn('page-find-btn', '↑', 'Previous match', 'Previous match (⇧Enter / ⇧⌘G)', () => step(-1));
  const nextBtn = mkBtn('page-find-btn', '↓', 'Next match', 'Next match (Enter / ⌘G)', () => step(1));
  const sep = document.createElement('span');
  sep.className = 'page-find-sep';
  sep.setAttribute('aria-hidden', 'true');
  const closeBtn = mkBtn('page-find-btn', '×', 'Close find bar', 'Close (Esc)', () => close());
  actions.append(prevBtn, nextBtn, sep, closeBtn);

  input.addEventListener('input', () => {
    st.query = input.value;
    search(false);
  });

  host.addEventListener('keydown', (e) => {
    const k = e.key.length === 1 ? e.key.toLowerCase() : e.key;
    if (e.key === 'Escape' && !e.metaKey && !e.ctrlKey && !e.altKey) {
      e.preventDefault();
      e.stopPropagation();
      close();
      return;
    }
    if (e.key === 'Enter' && e.target === input && !e.isComposing && !e.metaKey && !e.ctrlKey && !e.altKey) {
      e.preventDefault();
      e.stopPropagation();
      step(e.shiftKey ? -1 : 1);
      return;
    }
    if ((e.metaKey || e.ctrlKey) && !e.altKey && !e.shiftKey && k === 'f') {
      e.preventDefault();
      e.stopPropagation();
      input.focus();
      input.select();
      return;
    }
    if (e.metaKey && !e.ctrlKey && !e.altKey && k === 'g') {
      e.preventDefault();
      e.stopPropagation();
      step(e.shiftKey ? -1 : 1);
      return;
    }
    // Keep typing keys inside the find bar from reaching xf's global handlers.
    if (!e.metaKey && !e.ctrlKey && !e.altKey) e.stopPropagation();
  });

  host.append(field, actions);
  document.body.appendChild(host);
  st.host = host;
  st.input = input;
  st.countEl = count;
  st.caseBtn = caseBtn;
  st.prevBtn = prevBtn;
  st.nextBtn = nextBtn;
}

// ---- Selection seeding (works from CodeMirror editors and page text) ----

function selectedPageText() {
  const ae = document.activeElement;
  const isEl = typeof Element !== 'undefined' && ae instanceof Element;
  if (isEl && st.host && st.host.contains(ae)) return '';
  if (isEl) {
    const cmEl = ae.closest('.cm-editor');
    if (cmEl) {
      const view = EditorView.findFromDOM(cmEl);
      if (view) {
        const { from, to } = view.state.selection.main;
        if (to > from) {
          const s = view.state.sliceDoc(from, to).trim();
          if (s && !s.includes('\n') && s.length <= 200) return s;
        }
      }
    }
  }
  if ((typeof HTMLInputElement !== 'undefined' && ae instanceof HTMLInputElement)
    || (typeof HTMLTextAreaElement !== 'undefined' && ae instanceof HTMLTextAreaElement)) {
    const s = ae.selectionStart, e = ae.selectionEnd;
    if (typeof s === 'number' && typeof e === 'number' && e > s) {
      const txt = ae.value.slice(s, e).trim();
      if (txt && !txt.includes('\n') && txt.length <= 200) return txt;
    }
  }
  const sel = window.getSelection ? window.getSelection().toString().trim() : '';
  if (sel && !sel.includes('\n') && sel.length <= 200) return sel;
  return '';
}

// ---- public actions ----

export function open() {
  const wasOpen = st.open;
  if (!wasOpen) {
    st.segCache = null;
    const ae = document.activeElement;
    st.returnFocus = ae instanceof HTMLElement && (!st.host || !st.host.contains(ae)) ? ae : null;
  }
  const seeded = !wasOpen ? selectedPageText() : '';
  ensureBar();
  st.open = true;
  st.host.hidden = false;
  if (seeded) st.query = seeded;
  st.input.value = st.query;
  st.input.focus();
  st.input.select();
  watchRoot();
  search(false);
}

export function close() {
  if (!st.open) return;
  st.open = false;
  st.segCache = null;
  unwatchRoot();
  clearHighlights();
  st.matches = [];
  st.index = -1;
  const ae = document.activeElement;
  const hadFocus = !ae || ae === document.body || (st.host && st.host.contains(ae));
  if (st.host) st.host.hidden = true;
  const prev = st.returnFocus;
  st.returnFocus = null;
  if (hadFocus && prev && prev.isConnected) prev.focus();
}

export function useSelection() {
  const txt = selectedPageText();
  if (!txt) return;
  st.query = txt;
  if (st.open && st.input) {
    st.input.value = txt;
    search(false);
  }
}

// run handles an Edit → Find menu action or keyboard shortcut:
//   'open'      — ⌘F / ctrl+f
//   'next'      — ⌘G
//   'prev'      — ⇧⌘G
//   'selection' — ⌘E
//   'close'     — Esc
export function run(action = 'open') {
  if (action === 'close') { close(); return; }
  if (action === 'selection') { useSelection(); return; }
  if (action === 'open') { open(); return; }
  if (action === 'next' || action === 'prev') {
    if (!st.open && !st.query) return;
    if (!st.open) {
      st.segCache = null;
      ensureBar();
      st.open = true;
      st.host.hidden = false;
      st.input.value = st.query;
      watchRoot();
      search(false);
      return;
    }
    step(action === 'next' ? 1 : -1);
  }
}
