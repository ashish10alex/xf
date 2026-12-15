// The palette's query: a file, "#" or "$kind" an action, ">" a command,
// "@" a symbol (docs/adr/0014), and how it ranks the files and commands.

import { test } from 'node:test';
import assert from 'node:assert/strict';
import { S, rankFiles, fileQuery, actionQuery, commandQuery, symbolQuery, byRecent } from '../assets/state.js';

test('the query says what the palette lists', () => {
  for (const [q, want] of [
    ['', { file: '', action: null }],
    ['orders', { file: 'orders', action: null }],
    ['#', { file: null, action: '' }],
    ['#orders', { file: null, action: 'orders' }],
    ['  #orders', { file: null, action: 'orders' }],
    ['$view orders', { file: null, action: '$view orders' }],
    ['>run', { file: null, action: null, command: 'run' }],
    ['@ref', { file: null, action: null, symbol: 'ref' }],
  ]) {
    S.palette.query = q;
    assert.equal(fileQuery(), want.file, q);
    assert.equal(actionQuery(), want.action, q);
    assert.equal(commandQuery(), want.command ?? null, q);
    assert.equal(symbolQuery(), want.symbol ?? null, q);
  }
  S.palette.query = '';
});

const files = [
  { path: 'README.md' },
  { path: 'definitions/orders.sqlx', git: 'M' },
  { path: 'definitions/sources.js' },
  { path: 'definitions/reporting/orders_daily.sqlx' },
  { path: 'includes/constants.js', git: 'U' },
  { path: 'workflow_settings.yaml' },
];
const paths = (list) => list.map((f) => f.path);

test('an empty query lists first, then git changes, then by path', () => {
  assert.deepEqual(paths(rankFiles(files, '', ['definitions/sources.js', 'README.md'])), [
    'definitions/sources.js', 'README.md',
    'definitions/orders.sqlx', 'includes/constants.js',
    'definitions/reporting/orders_daily.sqlx', 'workflow_settings.yaml',
  ]);
});

test('a name match beats a path match, which beats scattered letters', () => {
  assert.deepEqual(paths(rankFiles(files, 'orders', [])), ['definitions/orders.sqlx', 'definitions/reporting/orders_daily.sqlx']);
  // "reporting" is only in a folder; "rep" scattered is in README's path too.
  assert.deepEqual(paths(rankFiles(files, 'reporting', [])), ['definitions/reporting/orders_daily.sqlx']);
  assert.deepEqual(paths(rankFiles(files, 'def ord', [])), ['definitions/orders.sqlx', 'definitions/reporting/orders_daily.sqlx']);
  // "wfs" is scattered in the name: before a file it's scattered in the path of.
  const r = paths(rankFiles([{ path: 'a/w/f/s.txt' }, { path: 'workflow_settings.yaml' }], 'wfs', []));
  assert.deepEqual(r, ['workflow_settings.yaml', 'a/w/f/s.txt']);
});

test('first files lead within a tier', () => {
  assert.deepEqual(paths(rankFiles(files, 'orders', ['definitions/reporting/orders_daily.sqlx'])),
    ['definitions/reporting/orders_daily.sqlx', 'definitions/orders.sqlx']);
});

test('commands done before come first, the last done first', () => {
  const was = S.commandUses;
  S.commandUses = {
    'Git: Pull': { count: 9, last: '2026-10-01T10:00:00Z' },
    'View: Log': { count: 1, last: '2026-10-20T10:00:00Z' },
  };
  const titles = byRecent([{ title: 'Run' }, { title: 'Git: Pull' }, { title: 'Compile' }, { title: 'View: Log' }]).map((c) => c.title);
  assert.deepEqual(titles, ['View: Log', 'Git: Pull', 'Run', 'Compile']);
  S.commandUses = was;
});

test('pane-local and overlay-local commands show no key badge in the command palette', async () => {
  const { paletteList, openPalette, setPaletteQuery, cancelPalette, pickFromPalette } = await import('../assets/state.js');
  const sc = await import('../assets/scm.js');
  const fg = await import('../assets/forge.js');
  const { BUF } = await import('../assets/buffers.js');
  const { setVimMode } = await import('../assets/editor.js');

  setVimMode(true);
  S.caps = { ...(S.caps || {}), branches: true, changed: true };
  S.boot = { ...(S.boot || {}), defaultBranch: 'main' };
  sc.G.st = { branch: 'feat', head: 'abc', conflicts: [], staged: [], changes: [], stashes: [] };
  fg.F.v = { state: 'ok', kind: 'gitlab', host: 'gitlab.example.com', path: 'g/p', branch: 'feat', base: 'main',
    mr: { number: 42, title: 'Feat', state: 'open', source: 'feat', target: 'main' }, pipeline: { id: 1, status: 'success', url: 'u' }, checkedAt: 1 };
  BUF.root = '';
  BUF.list = [{ n: 1, file: 'definitions/orders.sqlx', action: '' }];

  openPalette('>git');
  const gitCmds = paletteList();
  assert.ok(gitCmds.some((c) => c.title === 'Git: pull (fast-forward only)'));
  assert.ok(gitCmds.some((c) => c.title === 'Git: open last pipeline'));
  const withKeys = gitCmds.filter((c) => c.key).map((c) => [c.title, c.key]);
  assert.deepEqual(withKeys, [
    ['Git: switch branch', 'B'],
    ['Git: checkout branch', 'B'],
  ]);
  // It opens B's list in its worktree mode, not the switcher.
  const wt = gitCmds.findIndex((c) => c.title === 'Git: open branch in a worktree');
  assert.ok(wt >= 0);
  pickFromPalette(wt);
  assert.equal(S.overlay, 'branches');
  assert.equal(S.branches.worktree, true);
  assert.equal(S.branches.fromTab, false);
  S.overlay = null; S.branches = null;
  openPalette('>git');

  setPaletteQuery('>buffers');
  assert.ok(paletteList().some((c) => c.title === 'Buffers: show open buffers'));
  assert.deepEqual(paletteList().filter((c) => c.key), []);

  cancelPalette();
  fg.F.v = null;
  BUF.list = [];
  setVimMode(false);
});

test('opened from an editor, it shows no single-letter keys: they type there', async () => {
  const { openPalette, openScratchPalette, paletteList, paletteKeyHint, cancelPalette, hooks } = await import('../assets/state.js');
  const { SC } = await import('../assets/scratch.js');
  const was = { editing: hooks.sourceEditing, file: hooks.sourceFile, view: S.view };
  S.view = { id: 'p.d.orders', file: 'definitions/orders.sqlx', pane: [{ id: 'p.d.orders', file: 'definitions/orders.sqlx' }] };
  hooks.sourceFile = () => 'definitions/orders.sqlx';
  const hints = () => Object.fromEntries(paletteList().map((c) => [c.title, paletteKeyHint(c)]));

  hooks.sourceEditing = () => false;
  openPalette('>');
  assert.equal(hints()['Copy: `table` name'], 'y');
  assert.equal(hints()['Copy: relative path'], 'Y');

  hooks.sourceEditing = () => true;
  openPalette('>');
  assert.equal(hints()['Copy: `table` name'], '');
  assert.equal(hints()['Copy: relative path'], '');
  assert.equal(hints()['View: settings and project info'], 'ctrl+,', 'a key that works in the editor stays');
  assert.deepEqual(Object.values(hints()).filter((k) => k && k.length === 1), []);
  hooks.sourceEditing = was.editing;
  cancelPalette();

  Object.assign(SC, { open: true, focus: 'results', cur: { id: 'scratch_1', project: 'p', location: 'EU', sql: 'SELECT 1' } });
  openScratchPalette();
  assert.equal(hints()['Scratch: delete this scratch'], 'd');
  SC.focus = 'editor';
  openScratchPalette();
  assert.equal(hints()['Scratch: delete this scratch'], '');
  S.overlay = null;
  Object.assign(SC, { open: false, cur: null });
  hooks.sourceFile = was.file;
  S.view = was.view;
});

function deferred() {
  let resolve, reject;
  const promise = new Promise((res, rej) => { resolve = res; reject = rej; });
  return { promise, resolve, reject };
}

const jsonResp = (body, status = 200) => new Response(JSON.stringify(body), {
  status,
  headers: { 'Content-Type': 'application/json' },
});

test('rapid setPaletteQuery on a cold palette issues only one /api/files request', async () => {
  const { openPalette, setPaletteQuery, paletteList, paletteResults, paletteSettled, cancelPalette } = await import('../assets/state.js');
  const prevFetch = globalThis.fetch;
  const prevKey = S.key;
  const reqs = [];
  globalThis.fetch = (url) => {
    if (url === '/api/files') {
      const d = deferred();
      reqs.push(d);
      return d.promise;
    }
    return Promise.resolve(jsonResp({}));
  };
  try {
    S.key = 'palette-dedup-cold';
    openPalette('');
    setPaletteQuery('o');
    setPaletteQuery('or');
    setPaletteQuery('ord');
    assert.equal(reqs.length, 1, 'typing while /api/files is in flight coalesces to one request');

    reqs[0].resolve(jsonResp({ files }));
    await paletteSettled();

    assert.deepEqual(paths(paletteList()), ['definitions/orders.sqlx', 'definitions/reporting/orders_daily.sqlx']);
    assert.equal(paletteResults().count, 2);
    assert.equal(paletteResults().total, files.length);
  } finally {
    cancelPalette();
    S.key = prevKey;
    globalThis.fetch = prevFetch;
  }
});

test('cold palette recovers cleanly after an in-flight /api/files failure', async () => {
  const { openPalette, setPaletteQuery, paletteFilesState, paletteList, paletteSettled, cancelPalette } = await import('../assets/state.js');
  const prevFetch = globalThis.fetch;
  const prevKey = S.key;
  const reqs = [];
  globalThis.fetch = (url) => {
    if (url === '/api/files') {
      const d = deferred();
      reqs.push(d);
      return d.promise;
    }
    return Promise.resolve(jsonResp({}));
  };
  try {
    S.key = 'palette-dedup-fail';
    openPalette('');
    setPaletteQuery('o');
    setPaletteQuery('or');
    assert.equal(reqs.length, 1);

    reqs[0].resolve(jsonResp({ error: 'git failed' }, 500));
    await paletteSettled();
    assert.equal(paletteFilesState().files, null);
    assert.equal(paletteFilesState().error, 'git failed');

    // A follow-up query retries cleanly instead of staying wedged on the failed promise.
    setPaletteQuery('ord');
    setPaletteQuery('orde');
    assert.equal(reqs.length, 2, 'retry after failure starts one new request and coalesces subsequent edits');

    reqs[1].resolve(jsonResp({ files }));
    await paletteSettled();
    assert.equal(paletteFilesState().error, '');
    assert.deepEqual(paths(paletteList()), ['definitions/orders.sqlx', 'definitions/reporting/orders_daily.sqlx']);
  } finally {
    cancelPalette();
    S.key = prevKey;
    globalThis.fetch = prevFetch;
  }
});

test('project switches invalidate cached and in-flight /api/files requests', async () => {
  const { openPalette, setPaletteQuery, paletteFilesState, paletteList, paletteSettled, cancelPalette } = await import('../assets/state.js');
  const prevFetch = globalThis.fetch;
  const prevKey = S.key;
  const reqs = [];
  globalThis.fetch = (url, opts) => {
    if (url === '/api/files') {
      const d = deferred();
      reqs.push({ d, key: opts && opts.headers && opts.headers['X-Xf-Project'] });
      return d.promise;
    }
    return Promise.resolve(jsonResp({}));
  };
  try {
    S.key = 'palette-proj-a';
    openPalette('');
    assert.equal(reqs.length, 1);
    assert.equal(reqs[0].key, 'palette-proj-a');

    // Switch project while proj-a's fetch is still in flight.
    S.key = 'palette-proj-b';
    assert.equal(paletteFilesState().files, null);
    setPaletteQuery('beta');
    assert.equal(reqs.length, 2);
    assert.equal(reqs[1].key, 'palette-proj-b');

    // Stale proj-a response arriving late must not populate proj-b.
    reqs[0].d.resolve(jsonResp({ files: [{ path: 'alpha/beta.sqlx' }] }));
    await Promise.resolve();
    await Promise.resolve();
    assert.equal(paletteFilesState().files, null);

    reqs[1].d.resolve(jsonResp({ files: [{ path: 'beta/only.sqlx' }] }));
    await paletteSettled();
    assert.deepEqual(paths(paletteList()), ['beta/only.sqlx']);

    // Switching again after proj-b settled invalidates cached files and fetches proj-c.
    S.key = 'palette-proj-c';
    assert.equal(paletteFilesState().files, null);
    setPaletteQuery('gamma');
    assert.equal(reqs.length, 3);
    assert.equal(reqs[2].key, 'palette-proj-c');
    reqs[2].d.resolve(jsonResp({ files: [{ path: 'gamma/model.sqlx' }] }));
    await paletteSettled();
    assert.deepEqual(paths(paletteList()), ['gamma/model.sqlx']);
  } finally {
    cancelPalette();
    S.key = prevKey;
    globalThis.fetch = prevFetch;
  }
});

test('normalized file paths are cached across queries and selection moves do not re-rank', async () => {
  const { openPalette, setPaletteQuery, paletteResults, paletteSettled, cancelPalette } = await import('../assets/state.js');
  const { Palette } = await import('../assets/view.js');
  const { readFileSync } = await import('node:fs');

  // 1. WeakMap caches normalized paths/basenames per file list across keystrokes.
  let reads = 0;
  const tracked = files.map((f) => {
    const raw = f.path;
    const entry = { git: f.git };
    Object.defineProperty(entry, 'path', {
      enumerable: true,
      get() { reads++; return raw; },
    });
    return entry;
  });
  const lead = ['definitions/sources.js', 'README.md'];
  assert.deepEqual(paths(rankFiles(tracked, 'o', lead)), [
    'definitions/sources.js', 'definitions/orders.sqlx', 'includes/constants.js',
    'definitions/reporting/orders_daily.sqlx', 'workflow_settings.yaml',
  ]);
  // Rank reads each entry's path once while building the index (paths() reads each returned item once).
  const afterFirst = reads;
  assert.equal(afterFirst, tracked.length + 5);
  rankFiles(tracked, 'or', lead);
  rankFiles(tracked, 'ord', lead);
  rankFiles(tracked, 'def ord', lead);
  rankFiles(tracked, 'wfs', lead);
  assert.equal(reads, afterFirst, 'subsequent queries reuse cached normalized metadata without re-reading path');

  // 2. Selection changes reuse the memoized ranked result & counts without re-ranking.
  const prevFetch = globalThis.fetch;
  const prevKey = S.key;
  const big = Array.from({ length: 520 }, (_, i) => ({ path: `definitions/item_${String(i).padStart(3, '0')}.sqlx` }));
  globalThis.fetch = async (url) => (url === '/api/files' ? jsonResp({ files: big }) : jsonResp({}));
  try {
    S.key = 'palette-memo-render';
    openPalette('');
    await paletteSettled();
    setPaletteQuery('item');

    const r1 = paletteResults();
    assert.equal(r1.items.length, 500, 'visible list capped at maxFileRows');
    assert.equal(r1.count, 520, 'count reflects all matching files');
    assert.equal(r1.total, 520);

    // Moving cursor does not re-rank or re-slice.
    S.palette.cursor = 1;
    const r2 = paletteResults();
    S.palette.cursor = 2;
    const r3 = paletteResults();
    assert.equal(r2, r1);
    assert.equal(r3, r1);
    assert.equal(r2.items, r1.items);

    // Rendering Palette() produces the count and list from a single paletteResults() call.
    const vnode = Palette();
    const textOf = (n) => (n == null || typeof n === 'boolean' ? '' : Array.isArray(n) ? n.map(textOf).join('') : typeof n === 'object' ? textOf(n.props && n.props.children) : String(n));
    assert.ok(textOf(vnode).includes('520/520'));
    assert.equal(paletteResults(), r1, 'Palette render did not invalidate or recompute cached file ranking');

    const viewSrc = readFileSync(new URL('../assets/view.js', import.meta.url), 'utf8');
    const palSrc = viewSrc.slice(viewSrc.indexOf('export function Palette()'), viewSrc.indexOf('function helpSections()'));
    assert.ok(palSrc.includes('st.paletteResults()'), 'Palette renders from combined paletteResults()');
    assert.ok(!palSrc.includes('st.matchedFiles('), 'Palette does not call matchedFiles() separately for counts');
  } finally {
    cancelPalette();
    S.key = prevKey;
    globalThis.fetch = prevFetch;
  }
});
