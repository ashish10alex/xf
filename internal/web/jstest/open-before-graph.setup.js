// What the open-before-graph*.test.js files share: a fake server and a
// project opened on it. The tests are in several files so that node runs
// them side by side, as nearly all their time is spent in settle.

import { beforeEach } from 'node:test';
import { S, startProject } from '../assets/state.js';
import { SRC, setSourceEditor } from '../assets/source.js';

export const file = 'definitions/orders.sqlx', id = 'p.mart.orders';
export const other = 'definitions/other.sqlx';

// srv is what the server was asked, what it answers, and the promises (a
// gate each) it waits for before it does.
export const srv = {};
globalThis.fetch = async (url) => {
  const u = new URL(url, 'http://127.0.0.1'), q = u.searchParams;
  if (u.pathname === '/api/source') {
    srv.read.push(q.get('file'));
    if (srv.sourceGate) await srv.sourceGate;
    const custom = srv.sourceResp[q.get('file')];
    return Response.json(custom || { file: q.get('file'), text: 'select 1', hash: 'h', lang: 'sqlx' });
  }
  if (u.pathname === '/api/source/base') {
    srv.basesAsked.push(q.get('file'));
    if (srv.baseGate) await srv.baseGate;
    return Response.json({ base: srv.baseResp[q.get('file')] ?? null });
  }
  if (u.pathname === '/api/action') {
    srv.asked.push(q.get('id'));
    if (srv.actionGate) await srv.actionGate;
    const f = srv.actions[q.get('id')];
    if (!f) return new Response('no such action\n', { status: 404 });
    return Response.json({ id: q.get('id'), file: f, at: { line: 0, col: 0 }, anchor: q.get('id'), pane: [], sql: { plain: ['select 1'] }, columns: { fields: [] }, lineage: { up: [], down: [] } });
  }
  if (u.pathname === '/api/files') {
    srv.filesAsked++;
    if (srv.filesGate) await srv.filesGate;
    return Response.json({ files: [{ path: file }], dirs: [], git: true });
  }
  if (u.pathname === '/api/files/action') return Response.json({ action: srv.byFile[q.get('file')] || '' });
  return Response.json({});
};

export const settle = () => new Promise((r) => setTimeout(r, 150));
export const waiting = { hasGraph: false, compiling: true, compiles: 0, errors: 0 };
export const done = { hasGraph: true, compiling: false, compiles: 1, errors: 0, focus: 'p.mart.focus' };
export const open = (resume, ws, state = waiting, popout = false, extra = {}) => startProject({
  root: '/p', name: 'p', caps: {}, state, resume: { recent: [], ...resume }, editorFile: {}, ...extra,
}, ws, popout);

beforeEach(() => {
  setSourceEditor(null);
  Object.assign(S, { overlay: null, sel: null, view: null, anchor: null, recent: [], back: [], plainFile: '', openingFile: '', restoring: null, state: null });
  Object.assign(SRC, { shown: true, root: '/p', file: '', view: null, dirty: false, stale: false, deleted: false, loading: false, error: '' });
  Object.assign(srv, {
    read: [], asked: [], basesAsked: [], filesAsked: 0, baseResp: {}, sourceResp: {},
    actionGate: null, sourceGate: null, baseGate: null, filesGate: null,
    actions: { [id]: file, 'p.mart.focus': 'definitions/focus.sqlx' },
    byFile: {},
  });
});
