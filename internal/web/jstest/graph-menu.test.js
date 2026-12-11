// Right-click context menu for dependency graph nodes: selects the node,
// exposes open/inspect, graph navigation, and copy actions (full name,
// model name, relative path, absolute path), disables unavailable actions,
// and closes when the graph closes.

import { test, beforeEach, afterEach } from 'node:test';
import assert from 'node:assert/strict';
import { S, hooks } from '../assets/state.js';
import { GR, nodeMenu, closeDepGraph, depGraphKey, depGraphCommands } from '../assets/graph.js';
import { menuItems, pickMenuItem, closeMenu, menuOpen } from '../assets/ctx-menu.js';

let copied, openedRemote, prevRemoteSite, prevOpenRemote, prevFetch;

beforeEach(() => {
  copied = [];
  openedRemote = [];
  prevRemoteSite = hooks.remoteSite;
  prevOpenRemote = hooks.openFileInRemote;
  prevFetch = globalThis.fetch;

  Object.defineProperty(globalThis, 'navigator', {
    value: { platform: 'Linux x86_64', userAgent: 'node', clipboard: { writeText: async (t) => { copied.push(t); } } },
    configurable: true,
  });
  globalThis.isSecureContext = true;
  globalThis.fetch = async (url, opts) => {
    const body = opts && opts.body ? JSON.parse(opts.body) : null;
    if (String(url) === '/api/graph') {
      return new Response(JSON.stringify({ ...GR.g, view: body || GR.view }), { headers: { 'Content-Type': 'application/json' } });
    }
    return new Response(JSON.stringify({ fields: [] }), { headers: { 'Content-Type': 'application/json' } });
  };

  S.boot = { ...(S.boot || {}), root: '/r/shop', sep: '/' };
  S.caps = { ...(S.caps || {}), warehouse: 'bigquery' };
  S.flash = '';

  GR.open = true;
  GR.popout = false;
  GR.view = { base: { kind: 'table', root: 'p.d.stg' }, clicked: [] };
  GR.sel = 'p.d.raw';
  GR.back = [];
  GR.schema = null;
  GR.g = {
    nodes: [
      { id: 'p.d.raw', name: 'raw', label: 'd.raw', kind: 'declaration', schema: 'd', col: 0, row: 0, file: 'definitions/raw.sqlx', moreUp: 2 },
      { id: 'p.d.stg', name: 'stg', label: 'd.stg', kind: 'table', schema: 'd', col: 1, row: 0, file: 'definitions/stg.sqlx', consoleUrl: 'https://console.cloud.google.com/bigquery?p=p&d=d&t=stg' },
      { id: 'p.d.ext', name: 'ext', label: 'd.ext', kind: 'unknown', schema: 'd', col: 2, row: 0, unknown: true },
    ],
    edges: [{ up: 'p.d.raw', down: 'p.d.stg' }, { up: 'p.d.stg', down: 'p.d.ext' }],
    cols: 3, rows: 1, assertions: 0,
  };
  hooks.remoteSite = () => '';
  hooks.openFileInRemote = undefined;
  closeMenu();
});

afterEach(() => {
  closeMenu();
  hooks.remoteSite = prevRemoteSite;
  hooks.openFileInRemote = prevOpenRemote;
  globalThis.fetch = prevFetch;
});

const tick = () => new Promise((r) => setTimeout(r, 0));
const labels = () => menuItems().map((x) => x.label);
const byLabel = (label) => menuItems().find((x) => x.label === label);

test('nodeMenu selects the node and lists open, navigation, and copy actions', () => {
  nodeMenu('p.d.stg', { x: 100, y: 120 });
  assert.equal(GR.sel, 'p.d.stg');
  assert.deepEqual(labels(), [
    'Open File',
    'Show Columns',
    'Open in BigQuery',
    'Expand',
    'Focus on Action',
    'All Upstream',
    'All Downstream',
    'Copy Full Name',
    'Copy Model Name',
    'Copy Relative Path',
    'Copy Absolute Path',
  ]);
  assert.equal(byLabel('Open File').off, '');
  assert.equal(byLabel('Open in BigQuery').off, '');
  assert.equal(byLabel('Expand').off, 'all neighbours shown');
  assert.equal(byLabel('Focus on Action').off, 'already focused');
  assert.equal(byLabel('Copy Relative Path').off, '');
  assert.equal(byLabel('Copy Absolute Path').off, '');
});

test('copy actions copy full name, model name, relative path, and OS-native absolute path', async () => {
  nodeMenu('p.d.stg', { x: 10, y: 10 });
  pickMenuItem(labels().indexOf('Copy Full Name'));

  nodeMenu('p.d.stg', { x: 10, y: 10 });
  pickMenuItem(labels().indexOf('Copy Model Name'));

  nodeMenu('p.d.stg', { x: 10, y: 10 });
  pickMenuItem(labels().indexOf('Copy Relative Path'));

  nodeMenu('p.d.stg', { x: 10, y: 10 });
  pickMenuItem(labels().indexOf('Copy Absolute Path'));

  // Windows path separator produces backslash-separated absolute path.
  S.boot = { ...S.boot, root: 'C:\\proj', sep: '\\' };
  nodeMenu('p.d.stg', { x: 10, y: 10 });
  pickMenuItem(labels().indexOf('Copy Absolute Path'));

  await tick();
  assert.deepEqual(copied, [
    '`p.d.stg`',
    'stg',
    'definitions/stg.sqlx',
    '/r/shop/definitions/stg.sqlx',
    'C:\\proj\\definitions\\stg.sqlx',
  ]);
});

test('Y copies relative path on first press and absolute path on second press', async () => {
  GR.sel = 'p.d.stg';
  depGraphKey('Y');
  depGraphKey('Y');
  await tick();
  assert.deepEqual(copied, ['definitions/stg.sqlx', '/r/shop/definitions/stg.sqlx']);
});

test('node without a file or table dims unavailable items and omits Open on remote', () => {
  hooks.remoteSite = () => 'GitHub';
  hooks.openFileInRemote = (f) => openedRemote.push(f);

  nodeMenu('p.d.ext', { x: 10, y: 10 });
  assert.equal(byLabel('Open File').off, 'no file in this project');
  assert.equal(byLabel('Show Columns').off, 'not in this project');
  assert.equal(byLabel('Open in BigQuery').off, 'no table for unknown');
  assert.equal(byLabel('Copy Relative Path').off, 'no file in this project');
  assert.equal(byLabel('Copy Absolute Path').off, 'no file in this project');
  assert.equal(byLabel('Copy Full Name').off, '');
  assert.equal(byLabel('Copy Model Name').off, '');
  assert.equal(byLabel('Open on GitHub'), undefined);
});

test('remote host adds Open on remote when node has a file', () => {
  hooks.remoteSite = () => 'GitHub';
  hooks.openFileInRemote = (f) => openedRemote.push(f);

  nodeMenu('p.d.stg', { x: 10, y: 10 });
  const i = labels().indexOf('Open on GitHub');
  assert.ok(i >= 0, 'Open on GitHub should appear');
  pickMenuItem(i);
  assert.deepEqual(openedRemote, ['definitions/stg.sqlx']);
});

test('expand item shows hidden count, omits in full project view, and navigation items run', () => {
  nodeMenu('p.d.raw', { x: 10, y: 10 });
  assert.equal(byLabel('Expand (+2)').off, '');
  assert.equal(byLabel('Focus on Action').off, '');
  pickMenuItem(labels().indexOf('All Upstream'));
  assert.deepEqual(GR.view, { base: { kind: 'up', root: 'p.d.raw' }, clicked: [] });

  nodeMenu('p.d.raw', { x: 10, y: 10 });
  assert.equal(byLabel('All Upstream').off, 'already shown');
  closeMenu();

  GR.view = { base: { kind: 'full' }, clicked: [] };
  nodeMenu('p.d.raw', { x: 10, y: 10 });
  assert.equal(labels().some((l) => l.startsWith('Expand')), false);
});

test('columns item toggles label between Show Columns and Hide Columns', () => {
  GR.schema = { id: 'p.d.stg', cols: { fields: [] }, name: '', type: '' };
  nodeMenu('p.d.stg', { x: 10, y: 10 });
  assert.ok(byLabel('Hide Columns'));
  pickMenuItem(labels().indexOf('Hide Columns'));
  assert.equal(GR.schema, null);
});

test('closeDepGraph closes an open node menu and depGraphCommands exposes copy path commands', () => {
  nodeMenu('p.d.stg', { x: 10, y: 10 });
  assert.equal(menuOpen(), true);
  const titles = depGraphCommands().map((c) => c.title);
  assert.ok(titles.includes('Dependency graph: copy model name'));
  assert.ok(titles.includes('Dependency graph: copy relative path'));
  assert.ok(titles.includes('Dependency graph: copy path'));
  closeDepGraph();
  assert.equal(menuOpen(), false);
});
