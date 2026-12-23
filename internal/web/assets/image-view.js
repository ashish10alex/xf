// ImagePreview draws an image file in the source pane, loaded with the
// first image file so it stays outside the first load.

import { h } from './vendor/preact.mjs';
import { useEffect, useRef, useState } from './vendor/hooks.mjs';
import htm from './vendor/htm.mjs';
import { redraw, setFocus } from './state.js';
import { SRC, imageURL, imageZoom, imageReset, imageCycleBg, toggleImageSource, sourceEditor } from './source.js';

const html = htm.bind(h);

const formatNames = {
  'image/png': 'PNG',
  'image/jpeg': 'JPEG',
  'image/gif': 'GIF',
  'image/webp': 'WEBP',
  'image/avif': 'AVIF',
  'image/bmp': 'BMP',
  'image/x-icon': 'ICO',
  'image/svg+xml': 'SVG',
};

export function formatBytes(n) {
  if (n == null || n < 0) return '';
  if (n < 1024) return n + ' B';
  if (n < 1024 * 1024) return (n / 1024).toFixed(1) + ' KB';
  return (n / (1024 * 1024)).toFixed(2) + ' MB';
}

export function formatLabel(mime) {
  return formatNames[mime] || mime || '';
}

export function ImagePreview({ v }) {
  const stageRef = useRef(null);
  const imgRef = useRef(null);
  const panRef = useRef(null);
  const [dims, setDims] = useState(null);
  const [failed, setFailed] = useState(false);
  const [panning, setPanning] = useState(false);
  const [blobUrl, setBlobUrl] = useState('');

  // Preview unsaved SVG edits directly from the editor via a Blob URL.
  // Browsers never run scripts inside <img src="blob:..."> for SVG.
  const dirtySvg = !!(v.image && v.image.source && SRC.dirty && sourceEditor());
  const dirtyText = dirtySvg ? sourceEditor().doc() : '';
  useEffect(() => {
    if (!dirtySvg) { setBlobUrl(''); return; }
    const url = URL.createObjectURL(new Blob([dirtyText], { type: 'image/svg+xml' }));
    setBlobUrl(url);
    return () => URL.revokeObjectURL(url);
  }, [dirtySvg, dirtyText]);

  const src = blobUrl || imageURL(v.file, v.hash);

  useEffect(() => {
    setDims(null);
    setFailed(false);
  }, [src]);

  const fitScale = () => {
    const el = imgRef.current;
    if (!el || !dims || !dims.w) return 1;
    return el.clientWidth / dims.w;
  };

  const onWheel = (e) => {
    if (!e.ctrlKey && !e.metaKey) return;
    e.preventDefault();
    imageZoom(e.deltaY < 0 ? 1 : -1, fitScale());
  };

  const onPointerDown = (e) => {
    if (e.button !== 0) return;
    setFocus('source');
    redraw();
    const st = stageRef.current;
    if (!st || (st.scrollWidth <= st.clientWidth && st.scrollHeight <= st.clientHeight)) return;
    e.preventDefault();
    panRef.current = { id: e.pointerId, x: e.clientX, y: e.clientY, sl: st.scrollLeft, st: st.scrollTop };
    st.setPointerCapture(e.pointerId);
    setPanning(true);
  };

  const onPointerMove = (e) => {
    const p = panRef.current;
    const st = stageRef.current;
    if (!p || !st) return;
    st.scrollLeft = p.sl - (e.clientX - p.x);
    st.scrollTop = p.st - (e.clientY - p.y);
  };

  const endPan = () => {
    if (!panRef.current) return;
    panRef.current = null;
    setPanning(false);
  };

  const z = SRC.imageZoom;
  const zoomLabel = z === 'fit' ? 'fit' : Math.round(z * 100) + '%';
  const imgStyle = z === 'fit' ? null
    : dims && dims.w > 0 && dims.h > 0
      ? { width: Math.max(1, Math.round(dims.w * z)) + 'px', height: Math.max(1, Math.round(dims.h * z)) + 'px' }
      : { transform: 'scale(' + z + ')' };

  const meta = [];
  if (dims && dims.w > 0 && dims.h > 0) meta.push(dims.w + ' × ' + dims.h);
  const fmt = formatLabel(v.image.mime);
  if (fmt) meta.push(fmt);
  const size = formatBytes(v.image.size);
  if (size) meta.push(size);

  const stage = stageRef.current;
  const pannable = !!(stage && (stage.scrollWidth > stage.clientWidth || stage.scrollHeight > stage.clientHeight));

  return html`<div class="src-img-wrap" onMouseDown=${() => { setFocus('source'); redraw(); }}>
    <div class="src-img-bar">
      <button class="src-bar-btn" aria-label="Zoom out"
        onClick=${(e) => { e.stopPropagation(); imageZoom(-1, fitScale()); }}>−</button>
      <button class="src-bar-btn src-img-zoom" title="Toggle fit / 100% (0 / 1)"
        onClick=${(e) => { e.stopPropagation(); imageReset(z === 'fit' ? 1 : 'fit'); }}>${zoomLabel}</button>
      <button class="src-bar-btn" aria-label="Zoom in"
        onClick=${(e) => { e.stopPropagation(); imageZoom(1, fitScale()); }}>+</button>
      <button class="src-bar-btn" title="Cycle background: checker / dark / light (b)"
        onClick=${(e) => { e.stopPropagation(); imageCycleBg(); }}>bg: ${SRC.imageBg}</button>
      <span class="spacer"></span>
      ${meta.length > 0 && html`<span class="src-img-meta">${meta.join(' · ')}</span>`}
      ${v.image.source && html`<button class="src-bar-btn" title="View SVG source (s)"
        onClick=${(e) => { e.stopPropagation(); toggleImageSource(); }}>source</button>`}
    </div>
    <div class=${'src-img-stage bg-' + SRC.imageBg + (panning ? ' panning' : pannable ? ' pannable' : '')}
        ref=${stageRef}
        onWheel=${onWheel}
        onPointerDown=${onPointerDown}
        onPointerMove=${onPointerMove}
        onPointerUp=${endPan}
        onPointerCancel=${endPan}>
      ${failed
        ? html`<div class="src-img-err error">couldn’t display image</div>`
        : html`<img class=${'src-img' + (z === 'fit' ? ' fit' : '')}
            ref=${imgRef}
            src=${src}
            alt=${v.file}
            style=${imgStyle}
            draggable="false"
            onDblClick=${() => imageReset(z === 'fit' ? 1 : 'fit')}
            onLoad=${(e) => {
              const el = e.currentTarget;
              setFailed(false);
              setDims({ w: el.naturalWidth || 0, h: el.naturalHeight || 0 });
            }}
            onError=${() => setFailed(true)} />`}
    </div>
  </div>`;
}
