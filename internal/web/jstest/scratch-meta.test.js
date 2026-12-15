// Scratch query metadata, right-click menus, filtering, background closeOtherTabs,
// pop-out/dock sync, modal focus/exit behavior, and edge cases.

import { test, beforeEach } from 'node:test';
import assert from 'node:assert/strict';
import { S, openScratchPalette, paletteList } from '../assets/state.js';
import { exitLevel, exitKey } from '../assets/exit.js';
import {
  SC, UNTAGGED, activeTab, resetTabs, setEditor, openScratchView, selectScratch,
  closeScratchView, closeOtherTabs, confirmRun, runScratch, deleteScratch, flushSave,
  scratchKey, tabLabel, scratchLabel, loadList,
  scratchTags, hasMetaFilters, filteredList, setTagFilter, toggleProtectedFilter,
  openEditMeta, closeEditMeta, saveEditMeta, setProtected, toggleProtect,
  askDeleteScratch, tabMenuItems, listMenuItems,
  startScratchDrag, dragScratchOver, dragScratchOverEnd, dragScratchLeave, endScratchDrag, dropScratch, reorderScratch,
  popoutScratch, openScratchPopout, importDockedTabs,
  saveScratchWorkspace, restoreScratchWorkspace,
} from '../assets/scratch.js';

const okJSON = (v) => ({ ok: true, status: 200, text: async () => JSON.stringify(v), json: async () => v });
const errJSON = (msg) => ({ ok: false, status: 422, text: async () => JSON.stringify({ error: msg }), json: async () => ({ error: msg }) });
const tick = () => new Promise((r) => setTimeout(r, 0));

function makeStorage() {
  const m = new Map();
  return {
    get length() { return m.size; },
    key: (i) => Array.from(m.keys())[i] || null,
    getItem: (k) => (m.has(k) ? m.get(k) : null),
    setItem: (k, v) => { m.set(k, String(v)); },
    removeItem: (k) => { m.delete(k); },
    clear: () => m.clear(),
  };
}

function makeMockEditor(initial = '') {
  let text = initial;
  let focused = false;
  return {
    doc: () => text,
    scope: () => text,
    scopeOffset: () => 0,
    block: () => false,
    set(t) { text = t; },
    save() { return { doc: text, selection: { ranges: [{ anchor: 0, head: 0 }], main: 0 } }; },
    restore(j) { text = j.doc; },
    mark() {},
    focus() { focused = true; },
    blur() { focused = false; },
    isFocused: () => focused,
    view: { scrollDOM: { scrollTop: 0 } },
  };
}

let files, fileOrder, saves, metaPosts, orderPosts, cancels, createdSeq, jobHandlers, metaHandler, orderHandler, fileHandler, ed;

beforeEach(() => {
  globalThis.localStorage = makeStorage();
  resetTabs();
  files = {
    scratch_a: { id: 'scratch_a', from: '', project: 'p1', location: 'EU', sql: 'SELECT 1', modified: '2026-12-14T11:57:00Z', preview: 'SELECT 1' },
    scratch_b: { id: 'scratch_b', from: 'shop.orders', project: 'p1', location: 'EU', sql: 'SELECT 2', modified: '2026-12-14T11:52:00Z', preview: 'SELECT 2' },
    scratch_c: { id: 'scratch_c', from: '', project: 'p1', location: 'EU', sql: 'SELECT 3', modified: '2026-12-14T11:50:00Z', preview: 'SELECT 3' },
  };
  fileOrder = [];
  saves = [];
  metaPosts = [];
  orderPosts = [];
  cancels = [];
  createdSeq = 0;
  jobHandlers = {};
  metaHandler = null;
  orderHandler = null;
  fileHandler = null;
  ed = makeMockEditor();
  setEditor(ed);

  S.key = 'proj';
  S.mode = 'project';
  S.caps = { scratch: true, warehouse: 'bigquery' };
  S.overlay = null;
  Object.assign(SC, {
    open: true, standalone: false, popout: false, focus: 'results', listOpen: true,
    delAsk: '', recentOpen: '', whOpen: false, flash: '', recent: [],
    editMeta: null, tagFilter: '', protectedOnly: false,
    defaults: { project: 'def-p', location: 'EU' },
  });

  globalThis.fetch = async (url, opts = {}) => {
    const u = String(url);
    const body = opts.body ? JSON.parse(opts.body) : null;
    if (u === '/api/scratch') {
      const list = Object.values(files);
      if (fileOrder.length) {
        const rank = new Map(fileOrder.map((id, i) => [id, i]));
        list.sort((a, b) => {
          const ra = rank.has(a.id) ? rank.get(a.id) : -1;
          const rb = rank.has(b.id) ? rank.get(b.id) : -1;
          if (ra >= 0 && rb >= 0) return ra - rb;
          if (ra !== rb) return ra < 0 ? -1 : 1;
          return 0;
        });
      }
      return okJSON(list);
    }
    if (u === '/api/scratch/defaults') return okJSON({ project: 'def-p', location: 'EU', standalone: false });
    if (u === '/api/scratch/runs') return okJSON([]);
    if (u.startsWith('/api/scratch/file?')) {
      const id = new URL(u, 'http://x').searchParams.get('id');
      if (fileHandler) return fileHandler(id);
      if (!files[id]) return errJSON('not found');
      return okJSON({ ...files[id] });
    }
    if (u === '/api/scratch/create') {
      const id = 'scratch_new' + (++createdSeq);
      files[id] = { id, from: '', project: body.project || 'def-p', location: body.location || 'EU', sql: '', modified: '2026-12-14T12:00:00Z', preview: '' };
      return okJSON({ ...files[id] });
    }
    if (u === '/api/scratch/save') {
      saves.push(body);
      if (files[body.id]) files[body.id].sql = body.sql;
      return okJSON({ ok: true });
    }
    if (u === '/api/scratch/meta') {
      metaPosts.push(body);
      if (metaHandler) return metaHandler(body);
      const f = files[body.id];
      if (!f) return errJSON('not found');
      if (body.description !== undefined) f.description = body.description.trim();
      if (body.tag !== undefined) f.tag = body.tag.trim();
      if (body.protected !== undefined) f.protected = !!body.protected;
      return okJSON({
        id: f.id, from: f.from, modified: f.modified, preview: f.preview,
        description: f.description || '', tag: f.tag || '', protected: !!f.protected,
      });
    }
    if (u === '/api/scratch/order') {
      orderPosts.push(body);
      if (orderHandler) return orderHandler(body);
      fileOrder = (body.order || []).slice();
      return okJSON({ order: fileOrder });
    }
    if (u === '/api/scratch/delete') {
      if (files[body.id] && files[body.id].protected) return errJSON('this scratch is protected');
      delete files[body.id];
      return okJSON({ ok: true });
    }
    if (u === '/api/scratch/dryrun') {
      return okJSON({ ok: true, bytes: 100, warnBytes: 1e9, confirmBytes: 2e9, writes: false, statementType: 'SELECT' });
    }
    if (u === '/api/scratch/run') {
      return okJSON({ project: 'p1', location: 'EU', id: 'job_' + body.id });
    }
    if (u.startsWith('/api/scratch/job?')) {
      const id = new URL(u, 'http://x').searchParams.get('id');
      if (jobHandlers[id]) return okJSON(await jobHandlers[id]());
      return okJSON({ state: 'DONE', statementType: 'SELECT', bytesBilled: 100 });
    }
    if (u.startsWith('/api/scratch/rows?')) {
      return okJSON({ schema: [{ name: 'val', type: 'STRING' }], rows: [['ok']], total: 1, nextToken: '' });
    }
    if (u === '/api/scratch/cancel') {
      cancels.push(body.id);
      return okJSON({ ok: true });
    }
    return okJSON({});
  };
});

test('closeOtherTabs on a background tab saves outgoing edits and switches editor without overwriting kept file', async () => {
  await openScratchView('scratch_a');
  const tabA = activeTab();
  ed.set('SELECT 111');
  await selectScratch('scratch_b');
  ed.set('SELECT 222 -- unsaved in B');

  await closeOtherTabs(tabA.key);

  assert.equal(SC.tabs.length, 1);
  assert.equal(SC.activeTab, tabA.key);
  assert.equal(SC.cur.id, 'scratch_a');
  assert.equal(ed.doc(), 'SELECT 111');
  assert.equal(files.scratch_a.sql, 'SELECT 111');
  assert.equal(files.scratch_b.sql, 'SELECT 222 -- unsaved in B');

  // A subsequent save must not clobber scratch_a with scratch_b's SQL.
  await flushSave();
  assert.equal(files.scratch_a.sql, 'SELECT 111');
});

test('closeOtherTabs confirm path on a background tab cancels running active tab and restores kept editor', async () => {
  let resolveB;
  jobHandlers.job_scratch_b = () => new Promise((r) => { resolveB = r; });

  await openScratchView('scratch_a');
  const tabA = activeTab();
  await selectScratch('scratch_b');
  ed.set('SELECT 222');
  await runScratch(true);

  const closed = await closeOtherTabs(tabA.key);
  assert.equal(closed, false);
  assert.equal(SC.confirm.action, 'closeOtherTabs');
  assert.equal(SC.confirm.tabKey, tabA.key);

  await confirmRun();
  resolveB({ state: 'DONE', cancelled: true, error: 'cancelled' });
  await tick();

  assert.deepEqual(cancels, ['job_scratch_b']);
  assert.equal(SC.tabs.length, 1);
  assert.equal(SC.activeTab, tabA.key);
  assert.equal(SC.cur.id, 'scratch_a');
  assert.equal(ed.doc(), 'SELECT 1');
  assert.equal(files.scratch_b.sql, 'SELECT 222');
  assert.equal(files.scratch_a.sql, 'SELECT 1');
});

test('edit details updates description, tag, protection across list and open tabs and sends only changed fields', async () => {
  await openScratchView('scratch_a');
  assert.equal(hasMetaFilters(), false);
  assert.equal(scratchLabel(SC.list[0]), 'scratch');
  assert.equal(tabLabel(activeTab()), 'SELECT 1');

  openEditMeta({ id: 'scratch_a' });
  assert.ok(SC.editMeta);
  const ok = await saveEditMeta({ description: 'VIN daily totals', tag: 'prod', protected: true });
  assert.equal(ok, true);
  assert.equal(SC.editMeta, null);
  assert.equal(SC.cur.description, 'VIN daily totals');
  assert.equal(SC.cur.tag, 'prod');
  assert.equal(SC.cur.protected, true);
  assert.equal(scratchLabel(SC.list.find((s) => s.id === 'scratch_a')), 'VIN daily totals');
  assert.equal(tabLabel(activeTab()), 'VIN daily totals');
  assert.equal(hasMetaFilters(), true);
  assert.deepEqual(scratchTags(), ['prod']);

  // Simulate another window updating tag/protection, then editing only description here.
  files.scratch_a.tag = 'from-other-window';
  files.scratch_a.protected = true;
  openEditMeta({ id: 'scratch_a' });
  metaPosts = [];
  await saveEditMeta({ description: 'Updated title', tag: 'prod', protected: true });
  assert.deepEqual(metaPosts, [{ id: 'scratch_a', description: 'Updated title' }]);
  assert.equal(SC.cur.tag, 'from-other-window');
  assert.equal(SC.cur.protected, true);
});

test('stale tab metadata syncs on loadList and explicit setProtected never accidentally unprotects', async () => {
  await openScratchView('scratch_a');
  assert.equal(SC.cur.protected || false, false);

  // Another window protects scratch_a on disk.
  files.scratch_a.protected = true;
  files.scratch_a.tag = 'finance';

  // Even before loadList, clicking "Protect" from a stale tab menu passes explicit true.
  await setProtected({ id: 'scratch_a' }, true);
  assert.equal(SC.cur.protected, true);
  assert.equal(files.scratch_a.protected, true);

  // loadList also propagates server-side changes onto open tabs.
  files.scratch_a.description = 'Synced title';
  files.scratch_a.protected = false;
  await loadList();
  assert.equal(SC.cur.description, 'Synced title');
  assert.equal(SC.cur.protected, false);
});

test('protected scratch blocks askDeleteScratch and d key; rejected delete clears delAsk and refreshes list', async () => {
  await openScratchView('scratch_a');
  await toggleProtect({ id: 'scratch_a' });
  assert.equal(SC.cur.protected, true);

  assert.equal(askDeleteScratch('scratch_a'), false);
  assert.equal(SC.delAsk, '');
  assert.match(SC.flash, /protected/);

  SC.flash = '';
  scratchKey('d');
  assert.equal(SC.delAsk, '');
  assert.match(SC.flash, /protected/);

  // Simulate local state thinking scratch_b is unprotected while server has it protected.
  files.scratch_b.protected = true;
  await selectScratch('scratch_b');
  SC.cur.protected = false;
  SC.list.find((s) => s.id === 'scratch_b').protected = false;
  SC.delAsk = 'scratch_b';
  await deleteScratch('scratch_b');
  assert.equal(SC.delAsk, '');
  assert.match(SC.flash, /protected/);
  assert.equal(SC.cur.protected, true);
});

test('askDeleteScratch reveals sidebar and clears filter when target scratch is hidden', async () => {
  await openScratchView('scratch_a');
  openEditMeta({ id: 'scratch_b' });
  await saveEditMeta({ tag: 'billing', description: '', protected: false });
  SC.listOpen = false;
  setTagFilter('billing');
  assert.equal(filteredList().some((s) => s.id === 'scratch_a'), false);

  assert.equal(askDeleteScratch('scratch_a'), true);
  assert.equal(SC.listOpen, true);
  assert.equal(SC.tagFilter, '');
  assert.equal(SC.delAsk, 'scratch_a');
});

test('filtering by tag, literal __untagged__ tag, untagged sentinel, protected, and arrow nav', async () => {
  await openScratchView('scratch_a');
  openEditMeta({ id: 'scratch_a' });
  await saveEditMeta({ description: 'Prod check', tag: '__untagged__', protected: true });
  openEditMeta({ id: 'scratch_b' });
  await saveEditMeta({ description: 'Billing check', tag: 'billing', protected: false });

  // A tag literally named "__untagged__" works separately from the UNTAGGED sentinel.
  setTagFilter('__untagged__');
  assert.deepEqual(filteredList().map((s) => s.id), ['scratch_a']);
  setTagFilter(UNTAGGED);
  assert.deepEqual(filteredList().map((s) => s.id), ['scratch_c']);

  // Rapid arrow presses step multiple rows even before fetches finish.
  setTagFilter('');
  let releaseFetch = [];
  fileHandler = (id) => new Promise((r) => releaseFetch.push(() => r(okJSON({ ...files[id] }))));
  scratchKey('down'); // scratch_a -> scratch_b
  scratchKey('down'); // scratch_b -> scratch_c (while scratch_b fetch still pending)
  await tick();
  while (releaseFetch.length) releaseFetch.shift()();
  await tick();
  await tick();
  fileHandler = null;
  assert.equal(SC.cur.id, 'scratch_c');

  // When active scratch is filtered out, down picks the first visible row and up picks the last.
  setTagFilter('billing'); // only scratch_b is visible; scratch_c is currently open
  scratchKey('down');
  await tick();
  assert.equal(SC.cur.id, 'scratch_b');

  // Deleting last tab under an active filter selects the next visible scratch in that filter.
  openEditMeta({ id: 'scratch_c' });
  await saveEditMeta({ description: 'Billing 2', tag: 'billing', protected: false });
  await closeOtherTabs(activeTab().key);
  await deleteScratch('scratch_b');
  assert.equal(SC.cur.id, 'scratch_c');
});

test('editing empty draft with no changes creates no file; protecting materializes it with SQL', async () => {
  await openScratchView(null, { draft: true });
  const draftTab = activeTab();
  openEditMeta({ tabKey: draftTab.key });
  await saveEditMeta({ description: '', tag: '', protected: false });
  assert.equal(draftTab.cur.draft, true);
  assert.equal(createdSeq, 0);
  assert.equal(metaPosts.length, 0);

  ed.set('SELECT 99');
  await setProtected({ tabKey: draftTab.key }, true);
  assert.equal(draftTab.cur.draft, false);
  assert.ok(draftTab.cur.id);
  assert.equal(draftTab.cur.protected, true);
  assert.equal(files[draftTab.cur.id].sql, 'SELECT 99');
});

test('modal focus restoration, ctrl+q exitLevel, closeScratchView cleanup, and late save safety', async () => {
  await openScratchView('scratch_a');
  SC.focus = 'editor';
  ed.focus();

  openEditMeta({ id: 'scratch_a' });
  assert.equal(SC.focus, 'results');
  assert.equal(ed.isFocused(), false);
  assert.equal(exitLevel(), 'editMeta');
  assert.equal(exitKey(), true);
  assert.equal(SC.editMeta, null);
  assert.equal(SC.open, true);
  assert.equal(SC.focus, 'editor');
  await tick();
  assert.equal(ed.isFocused(), true);

  // closeScratchView clears an open modal.
  openEditMeta({ id: 'scratch_a' });
  await closeScratchView();
  assert.equal(SC.editMeta, null);
  SC.open = true;

  // Late save finishing after user pressed Esc and opened another modal does not close the new modal.
  let resolveMeta;
  metaHandler = () => new Promise((r) => { resolveMeta = r; });
  openEditMeta({ id: 'scratch_a' });
  const saving = saveEditMeta({ description: 'Slow save', tag: '', protected: false });
  closeEditMeta();
  openEditMeta({ id: 'scratch_b' });
  const modalB = SC.editMeta;
  resolveMeta(okJSON({ ...files.scratch_a, description: 'Slow save' }));
  await saving;
  assert.equal(SC.editMeta, modalB);

  // Late save failure after modal was closed flashes the error.
  metaHandler = () => new Promise((r) => { resolveMeta = r; });
  const failing = saveEditMeta({ description: 'Will fail', tag: '', protected: false });
  closeEditMeta();
  resolveMeta(errJSON('disk full'));
  await failing;
  assert.match(SC.flash, /disk full/);
});

test('context menu rows, disabled states, and palette commands', async () => {
  await openScratchView(null, { draft: true });
  let rows = tabMenuItems(activeTab()).filter((x) => x !== '-');
  assert.equal(rows.find((x) => x.label === 'Close').off, 'only empty tab');
  assert.equal(rows.find((x) => x.label === 'Close Others').off, 'no other tabs');
  assert.equal(rows.find((x) => x.label === 'Delete Scratch').off, 'not saved yet');

  await openScratchView('scratch_a');
  await selectScratch('scratch_b');
  rows = tabMenuItems(activeTab()).filter((x) => x !== '-');
  assert.equal(rows.find((x) => x.label === 'Protect').off, undefined);
  assert.equal(rows.find((x) => x.label === 'Close').off, '');
  assert.equal(rows.find((x) => x.label === 'Close Others').off, '');
  assert.equal(rows.find((x) => x.label === 'Delete Scratch').off, '');

  await setProtected({ id: 'scratch_b' }, true);
  rows = tabMenuItems(activeTab()).filter((x) => x !== '-');
  assert.ok(rows.find((x) => x.label === 'Unprotect'));
  assert.equal(rows.find((x) => x.label === 'Delete Scratch').off, 'protected');

  const listRows = listMenuItems(SC.list.find((s) => s.id === 'scratch_b')).filter((x) => x !== '-');
  assert.ok(listRows.find((x) => x.label === 'Unprotect'));
  assert.equal(listRows.find((x) => x.label === 'Delete').off, 'protected');

  openScratchPalette();
  const titles = paletteList().map((c) => c.title);
  assert.ok(titles.includes('Scratch: edit info (name, tag, protection)'));
  assert.ok(titles.includes('Scratch: unprotect this scratch'));
});

test('pop-out handoff, docking into open view, and workspace restore preserve metadata', async () => {
  await openScratchView('scratch_a');
  openEditMeta({ id: 'scratch_a' });
  await saveEditMeta({ description: 'Important check', tag: 'ops', protected: true });

  // Workspace save/restore reloads metadata from server.
  const ws = saveScratchWorkspace(false);
  resetTabs();
  SC.open = false;
  await restoreScratchWorkspace(ws);
  assert.equal(SC.cur.description, 'Important check');
  assert.equal(SC.cur.tag, 'ops');
  assert.equal(SC.cur.protected, true);

  // Pop-out handoff carries metadata to the popped-out window.
  let openedURL = '';
  globalThis.window = { open: (u) => { openedURL = u; return { opener: null }; } };
  assert.equal(popoutScratch(), true);
  const token = new URL(openedURL, 'http://x').searchParams.get('handoff');
  await openScratchPopout(token);
  assert.equal(SC.cur.description, 'Important check');
  assert.equal(SC.cur.tag, 'ops');
  assert.equal(SC.cur.protected, true);

  // Docking into an already-open Scratch view refreshes SC.list so sidebar matches.
  SC.popout = false;
  SC.open = true;
  SC.list.find((s) => s.id === 'scratch_a').protected = false;
  const dockToken = 'dock1';
  globalThis.localStorage.setItem('xf-web:scratch-handoff:' + dockToken, JSON.stringify({
    at: Date.now(), project: 'proj', activeIndex: 0,
    tabs: [{ id: 'scratch_a', description: 'Important check', tag: 'ops', protected: true, sql: 'SELECT 1', savedSql: 'SELECT 1' }],
  }));
  await importDockedTabs(dockToken);
  assert.equal(SC.list.find((s) => s.id === 'scratch_a').protected, true);
  assert.equal(SC.cur.protected, true);
});

test('drag-and-drop reorders scratches, ignores no-ops, preserves hidden items under filters, and recovers on error', async () => {
  files.scratch_d = { id: 'scratch_d', from: '', project: 'p1', location: 'EU', sql: 'SELECT 4', modified: '2026-12-14T11:45:00Z', preview: 'SELECT 4' };
  files.scratch_a.tag = 'etracker';
  files.scratch_b.tag = 'dpr';
  files.scratch_c.tag = 'etracker';
  files.scratch_d.tag = 'etracker';
  await openScratchView('scratch_a');
  assert.deepEqual(SC.list.map((s) => s.id), ['scratch_a', 'scratch_b', 'scratch_c', 'scratch_d']);

  // Drag scratch_c before scratch_a in unfiltered list.
  assert.equal(startScratchDrag('scratch_c'), true);
  assert.equal(dragScratchOver('scratch_c', 'before'), false);
  assert.equal(dragScratchOver('scratch_b', 'after'), false); // already right after scratch_b
  assert.equal(dragScratchOver('scratch_d', 'before'), false); // already right before scratch_d
  assert.equal(SC.drag.over, null);
  assert.equal(dragScratchOver('scratch_a', 'before'), true);
  assert.deepEqual(SC.drag.over, { id: 'scratch_a', pos: 'before' });
  assert.equal(await dropScratch(), true);
  assert.equal(SC.drag, null);
  assert.deepEqual(SC.list.map((s) => s.id), ['scratch_c', 'scratch_a', 'scratch_b', 'scratch_d']);
  assert.equal(SC.listCursor, 1); // scratch_a is still active, now at index 1
  assert.deepEqual(orderPosts, [{ order: ['scratch_c', 'scratch_a', 'scratch_b', 'scratch_d'] }]);

  // Dragging to empty space at bottom moves item to the end.
  assert.equal(startScratchDrag('scratch_c'), true);
  assert.equal(dragScratchOverEnd(), true);
  assert.deepEqual(SC.drag.over, { id: 'scratch_d', pos: 'after' });
  dragScratchLeave();
  assert.equal(SC.drag.over, null);
  assert.equal(await dropScratch(), false); // leaving cleared the target, so no-op
  assert.equal(orderPosts.length, 1);

  assert.equal(startScratchDrag('scratch_c'), true);
  assert.equal(dragScratchOverEnd(), true);
  assert.equal(await dropScratch(), true);
  assert.deepEqual(SC.list.map((s) => s.id), ['scratch_a', 'scratch_b', 'scratch_d', 'scratch_c']);

  // Filtered view: reorder etracker scratches [a, d, c] -> [a, c, d] while keeping dpr (b) in place.
  setTagFilter('etracker');
  assert.deepEqual(filteredList().map((s) => s.id), ['scratch_a', 'scratch_d', 'scratch_c']);
  assert.equal(startScratchDrag('scratch_d'), true);
  // In the filtered list, scratch_d is already immediately after scratch_a (even though scratch_b sits between them).
  assert.equal(dragScratchOver('scratch_a', 'after'), false);
  endScratchDrag();

  assert.equal(startScratchDrag('scratch_c'), true);
  assert.equal(dragScratchOver('scratch_d', 'before'), true);
  assert.equal(await dropScratch(), true);
  assert.deepEqual(filteredList().map((s) => s.id), ['scratch_a', 'scratch_c', 'scratch_d']);
  assert.deepEqual(SC.list.map((s) => s.id), ['scratch_a', 'scratch_b', 'scratch_c', 'scratch_d']);

  // Filter with only 1 visible item refuses drag.
  setTagFilter('dpr');
  assert.equal(startScratchDrag('scratch_b'), false);
  setTagFilter('');

  // Rapid sequential reorders skip superseded intermediate POSTs.
  let releaseFirst;
  orderPosts = [];
  let calls = 0;
  orderHandler = (body) => {
    calls++;
    if (calls === 1) {
      return new Promise((r) => {
        releaseFirst = () => { fileOrder = body.order.slice(); r(okJSON({ order: fileOrder })); };
      });
    }
    fileOrder = body.order.slice();
    return okJSON({ order: fileOrder });
  };
  const p1 = reorderScratch('scratch_d', 'scratch_a', 'before'); // [d, a, b, c]
  await tick();
  const p2 = reorderScratch('scratch_c', 'scratch_a', 'before'); // [d, c, a, b] (superseded)
  const p3 = reorderScratch('scratch_b', 'scratch_d', 'before'); // [b, d, c, a]
  releaseFirst();
  await Promise.all([p1, p2, p3]);
  assert.equal(orderPosts.length, 2);
  assert.deepEqual(orderPosts[0], { order: ['scratch_d', 'scratch_a', 'scratch_b', 'scratch_c'] });
  assert.deepEqual(orderPosts[1], { order: ['scratch_b', 'scratch_d', 'scratch_c', 'scratch_a'] });

  // Server failure flashes error and reloads server order.
  orderHandler = () => errJSON('disk read-only');
  const failed = await reorderScratch('scratch_a', 'scratch_b', 'before');
  assert.equal(failed, false);
  assert.match(SC.flash, /disk read-only/);
  assert.deepEqual(SC.list.map((s) => s.id), ['scratch_b', 'scratch_d', 'scratch_c', 'scratch_a']);
});
