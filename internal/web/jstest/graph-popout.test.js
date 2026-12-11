// Popping out the Dependency graph page into a separate side-by-side browser
// window, restoring transferred view/graph/trail/schema state, closing a
// pop-out with ctrl+q without closing the project in other windows, docking
// back into a peer project window, opening files in the peer project window,
// and the Dependency graph command palette.

import { test, beforeEach } from 'node:test';
import assert from 'node:assert/strict';
import {
  S, hooks, handleKey, openPalette, openDepGraphPalette, cancelPalette,
  paletteList, paletteCommands, pickFromPalette, setPaletteQuery,
  commandQuery, fileQuery, actionQuery, symbolQuery, projectQuery,
  popoutDepGraphFresh,
} from '../assets/state.js';
import {
  GR, openDepGraph, popoutDepGraph, openDepGraphPopout, importDockedDepGraph,
  dockDepGraph, closeDepGraphPopout, openFile, depGraphCommands,
} from '../assets/graph.js';
import { exitKey, exitLevel } from '../assets/exit.js';
import { act, snapshot } from '../assets/agent.js';

const okJSON = (v) => ({ ok: true, status: 200, text: async () => JSON.stringify(v), json: async () => v });
const tick = () => new Promise((r) => setTimeout(r, 0));

const sampleGraph = {
  view: { base: { kind: 'table', root: 'p.d.stg' }, clicked: ['p.d.raw'] },
  nodes: [
    { id: 'p.d.raw', name: 'raw', label: 'd.raw', kind: 'declaration', schema: 'raw', col: 0, row: 0, file: 'definitions/raw.sqlx' },
    { id: 'p.d.stg', name: 'stg', label: 'd.stg', kind: 'view', schema: 'd', col: 1, row: 0, file: 'definitions/stg.sqlx', moreDown: 1, consoleUrl: 'https://console.cloud.google.com/bigquery?p=p&d=d&t=stg' },
    { id: 'p.d.orders', name: 'orders', label: 'd.orders', kind: 'table', schema: 'd', col: 2, row: 0, file: 'definitions/orders.sqlx' },
  ],
  edges: [{ up: 'p.d.raw', down: 'p.d.stg' }, { up: 'p.d.stg', down: 'p.d.orders' }],
  cols: 3, rows: 1, assertions: 2,
};

const sampleWholeGraph = {
  view: { base: { kind: 'full' }, clicked: [] },
  nodes: sampleGraph.nodes,
  edges: sampleGraph.edges,
  cols: 3, rows: 1, assertions: 2,
};

const sampleIndex = { tags: [{ name: 'daily', count: 3 }] };
const sampleCols = { fields: [{ name: 'order_id', type: 'INT64', mode: 'REQUIRED', description: 'pk' }] };

let opened, closeCalls, closedProject, fetched, prevOpen, prevClose, prevHistory, replacedURLs;

beforeEach(() => {
  localStorage.clear();
  opened = [];
  closeCalls = 0;
  closedProject = 0;
  fetched = [];
  replacedURLs = [];

  Object.assign(S, {
    mode: 'project',
    key: 'demo_proj',
    boot: { name: 'demo_proj', root: '/demo', defaultBranch: 'main', panelPosition: 'bottom', backend: 'dataform', vimKeys: {}, kinds: ['table', 'view'] },
    caps: { impact: true, cost: true, branches: true, api: true, terminal: true, warehouse: 'bigquery' },
    state: { hasGraph: true, errors: 0 },
    sel: 'p.d.stg',
    view: { id: 'p.d.stg', name: 'stg', schema: 'd', file: 'definitions/stg.sqlx', pane: [] },
    overlay: null,
    checks: null,
    checksPopout: false,
    inspector: null,
    depGraph: null,
    flash: '',
    open: [],
    commandUses: {},
  });

  Object.assign(GR, {
    open: false, popout: false, view: null, assertions: false, back: [], g: null,
    loading: false, error: '', sel: '', pan: null, index: null, find: null, schema: null, legend: true,
  });

  prevOpen = globalThis.window.open;
  prevClose = globalThis.window.close;
  prevHistory = globalThis.history;
  globalThis.window.closed = false;
  globalThis.window.open = (url, target, features) => {
    const win = { url, target, features, opener: globalThis.window };
    opened.push(win);
    return win;
  };
  globalThis.window.close = () => {
    closeCalls++;
    globalThis.window.closed = true;
  };
  globalThis.history = {
    replaceState: (_s, _t, url) => {
      replacedURLs.push(String(url));
    },
  };

  globalThis.fetch = async (url, opts) => {
    const u = String(url);
    const body = opts && opts.body ? JSON.parse(opts.body) : null;
    fetched.push({ url: u, body });
    if (u === '/api/graph') {
      return okJSON(body && body.base && body.base.kind === 'full' ? sampleWholeGraph : sampleGraph);
    }
    if (u === '/api/graph/index') return okJSON(sampleIndex);
    if (u.startsWith('/api/graph/columns')) return okJSON(sampleCols);
    if (u.startsWith('/api/close')) { closedProject++; return okJSON({ open: [] }); }
    return okJSON({});
  };
});

test('popoutDepGraph moves Dependency graph to a new window with state and graph, returning original window to project', async () => {
  try {
    openDepGraph('p.d.stg');
    await tick();
    assert.equal(GR.open, true);
    assert.equal(S.depGraph, GR);
    GR.assertions = true;
    GR.legend = false;
    GR.back = [{ base: { kind: 'full' }, clicked: [] }];
    GR.sel = 'p.d.orders';
    GR.schema = { id: 'p.d.orders', cols: sampleCols, name: 'order', type: 'INT' };

    assert.equal(popoutDepGraph(), true);
    assert.equal(opened.length, 1);
    assert.equal(opened[0].opener, null);
    assert.match(opened[0].features, /^popup,width=\d+,height=\d+,left=-?\d+,top=-?\d+$/);
    assert.equal(GR.open, false);
    assert.equal(S.depGraph, null);

    const parsed = new URL(opened[0].url, 'http://127.0.0.1');
    assert.equal(parsed.searchParams.get('project'), 'demo_proj');
    assert.equal(parsed.searchParams.get('graph'), 'popout');
    const token = parsed.searchParams.get('handoff');
    assert.ok(token);

    // Restore in the popped-out window: graph, index, and schema columns are reused without re-fetching.
    fetched = [];
    Object.assign(GR, {
      open: false, popout: false, view: null, assertions: false, back: [], g: null,
      sel: '', index: null, schema: null, legend: true,
    });

    await openDepGraphPopout(token);
    assert.equal(GR.open, true);
    assert.equal(GR.popout, true);
    assert.equal(S.depGraph, GR);
    assert.deepEqual(GR.view, sampleGraph.view);
    assert.equal(GR.assertions, true);
    assert.equal(GR.legend, false);
    assert.equal(GR.sel, 'p.d.orders');
    assert.equal(GR.back.length, 1);
    assert.equal(GR.g.nodes.length, 3);
    assert.equal(GR.schema.id, 'p.d.orders');
    assert.equal(GR.schema.name, 'order');
    assert.equal(GR.schema.type, 'INT');
    assert.equal(GR.schema.cols.fields.length, 1);
    assert.equal(fetched.length, 0);
  } finally {
    globalThis.window.open = prevOpen;
    globalThis.window.close = prevClose;
    globalThis.history = prevHistory;
  }
});

test('popoutDepGraphFresh opens a fresh window for an action or whole project without changing current view', async () => {
  try {
    assert.equal(popoutDepGraphFresh({ id: 'p.d.stg' }), true);
    assert.equal(opened.length, 1);
    let parsed = new URL(opened[0].url, 'http://127.0.0.1');
    assert.equal(parsed.searchParams.get('project'), 'demo_proj');
    assert.equal(parsed.searchParams.get('graph'), 'popout');
    assert.equal(parsed.searchParams.get('action'), 'p.d.stg');
    assert.equal(parsed.searchParams.get('handoff'), null);
    assert.equal(S.depGraph, null);

    // Boot fresh action pop-out: fetches from server.
    await openDepGraphPopout('', null, { id: 'p.d.stg' });
    assert.equal(GR.open, true);
    assert.equal(GR.popout, true);
    assert.equal(GR.sel, 'p.d.stg');
    assert.equal(fetched.filter((f) => f.url === '/api/graph').length, 1);
    assert.equal(fetched.filter((f) => f.url === '/api/graph/index').length, 1);

    // Whole project fresh pop-out.
    assert.equal(popoutDepGraphFresh({ whole: true }), true);
    parsed = new URL(opened[1].url, 'http://127.0.0.1');
    assert.equal(parsed.searchParams.get('view'), 'whole');

    fetched = [];
    await openDepGraphPopout('', null, { whole: true });
    assert.equal(GR.view.base.kind, 'full');
    assert.equal(GR.popout, true);
    assert.equal(fetched.filter((f) => f.url === '/api/graph').length, 1);

    // Reload of a popped-out window restores its saved workspace view.
    fetched = [];
    await openDepGraphPopout('', {
      open: true,
      view: { base: { kind: 'up', root: 'p.d.orders' }, clicked: [] },
      assertions: true,
      sel: 'p.d.orders',
      legend: false,
      back: [{ base: { kind: 'full' }, clicked: [] }],
    });
    assert.equal(GR.popout, true);
    assert.equal(GR.assertions, true);
    assert.equal(GR.legend, false);
    assert.equal(GR.back.length, 1);
    assert.equal(fetched.filter((f) => f.url === '/api/graph').length, 1);
  } finally {
    globalThis.window.open = prevOpen;
    globalThis.window.close = prevClose;
    globalThis.history = prevHistory;
  }
});

test('popoutDepGraph cleans up and stays open when the browser blocks the popup', async () => {
  try {
    globalThis.window.open = () => null;
    openDepGraph('p.d.stg');
    await tick();
    assert.equal(popoutDepGraph(), false);
    assert.equal(GR.open, true);
    assert.equal(S.depGraph, GR);
    assert.match(S.flash, /blocked the new window/);
  } finally {
    globalThis.window.open = prevOpen;
    globalThis.window.close = prevClose;
    globalThis.history = prevHistory;
  }
});

test('ctrl+q in a popped-out Dependency graph closes only the pop-out and never the project', async () => {
  try {
    openDepGraph('p.d.stg');
    await tick();
    GR.popout = true;

    assert.equal(exitLevel(), 'depGraphPopout');
    assert.equal(exitKey(), true);
    await tick();
    assert.equal(closeCalls, 1);
    assert.equal(closedProject, 0);

    // If window.close() does not close the tab, fall back to the project view.
    globalThis.window.close = () => { closeCalls++; };
    globalThis.window.closed = false;
    GR.open = true;
    GR.popout = true;
    S.depGraph = GR;
    closeDepGraphPopout();
    assert.equal(GR.popout, false);
    assert.equal(GR.open, false);
    assert.equal(S.depGraph, null);
    assert.ok(replacedURLs.some((u) => u === '/?project=demo_proj'));
  } finally {
    globalThis.window.open = prevOpen;
    globalThis.window.close = prevClose;
    globalThis.history = prevHistory;
  }
});

test('dockDepGraph sends graph state back to a peer project window and closes the pop-out', async () => {
  const prevDock = hooks.dockDepGraphToPeer;
  try {
    openDepGraph('p.d.stg');
    await tick();
    GR.popout = true;
    GR.assertions = true;
    GR.sel = 'p.d.orders';
    let dockedToken = '';
    hooks.dockDepGraphToPeer = async (projectKey, token) => {
      assert.equal(projectKey, 'demo_proj');
      dockedToken = token;
      return true;
    };
    await dockDepGraph();
    assert.ok(dockedToken);
    assert.equal(closeCalls, 1);

    // Peer window imports the docked Dependency graph state without re-fetching.
    Object.assign(GR, { open: false, popout: false, view: null, g: null, index: null, assertions: false, sel: '' });
    S.depGraph = null;
    fetched = [];
    await importDockedDepGraph(dockedToken);
    assert.equal(GR.open, true);
    assert.equal(GR.popout, false);
    assert.equal(S.depGraph, GR);
    assert.equal(GR.assertions, true);
    assert.equal(GR.sel, 'p.d.orders');
    assert.equal(GR.g.nodes.length, 3);
    assert.equal(fetched.length, 0);

    // Without a peer window, dockDepGraph switches this window back to the project.
    hooks.dockDepGraphToPeer = async () => false;
    GR.open = true;
    GR.popout = true;
    S.depGraph = GR;
    await dockDepGraph();
    assert.equal(GR.popout, false);
    assert.equal(GR.open, false);
    assert.equal(S.depGraph, null);
    assert.ok(replacedURLs.some((u) => u === '/?project=demo_proj'));
  } finally {
    hooks.dockDepGraphToPeer = prevDock;
    globalThis.window.open = prevOpen;
    globalThis.window.close = prevClose;
    globalThis.history = prevHistory;
  }
});

test('openFile in a popped-out graph opens the action in the peer project window and keeps the graph open', async () => {
  const prevOpenPeer = hooks.openActionInPeer;
  try {
    openDepGraph('p.d.stg');
    await tick();
    GR.popout = true;
    const sent = [];
    hooks.openActionInPeer = async (projectKey, actionId) => {
      sent.push({ projectKey, actionId });
      return true;
    };

    await openFile('p.d.orders');
    assert.deepEqual(sent, [{ projectKey: 'demo_proj', actionId: 'p.d.orders' }]);
    assert.equal(GR.open, true);
    assert.equal(GR.popout, true);
    assert.equal(S.depGraph, GR);

    // Without a peer project window, openFile switches this window to the project on that action.
    hooks.openActionInPeer = async () => false;
    await openFile('p.d.orders');
    assert.equal(GR.open, false);
    assert.equal(GR.popout, false);
    assert.equal(S.depGraph, null);
    assert.equal(S.sel, 'p.d.orders');
    assert.ok(replacedURLs.some((u) => u === '/?project=demo_proj'));
  } finally {
    hooks.openActionInPeer = prevOpenPeer;
    globalThis.window.open = prevOpen;
    globalThis.window.close = prevClose;
    globalThis.history = prevHistory;
  }
});

test('Dependency graph command palette lists graph commands only, adapts to popout state, and runs picks', async () => {
  try {
    // Project palette includes fresh pop-out commands.
    const projTitles = paletteCommands().map((c) => c.title);
    assert.ok(projTitles.includes('Dependency graph: open this action in new window'));
    assert.ok(projTitles.includes('Dependency graph: open whole project in new window'));

    openDepGraph('p.d.stg');
    await tick();
    assert.equal(handleKey('commands'), true);
    assert.equal(S.overlay, 'palette');
    assert.equal(S.palette.depGraph, true);
    assert.equal(S.palette.checks, false);
    assert.equal(S.palette.scratch, false);

    let titles = paletteList().map((c) => c.title);
    assert.ok(titles.includes('Dependency graph: pop out in new window'));
    assert.ok(titles.includes('Dependency graph: find an action'));
    assert.ok(titles.includes('Dependency graph: whole project'));
    assert.ok(titles.includes('Dependency graph: show assertions'));
    assert.ok(titles.includes('Project: switch or add'));
    assert.ok(titles.includes('Close dependency graph: back to the project'));
    assert.ok(!titles.includes('Dependency graph: dock back to project'));
    assert.ok(!titles.includes('Check: compile'), 'project-only command should not appear on Dependency graph');

    for (const q of ['>pop out', 'pop out', '  pop out']) {
      setPaletteQuery(q);
      assert.equal(commandQuery(), 'pop out', q);
      for (const f of [fileQuery, actionQuery, symbolQuery, projectQuery]) assert.equal(f(), null, q);
      assert.deepEqual(paletteList().map((c) => c.title), ['Dependency graph: pop out in new window'], q);
    }

    // Picking pop out runs it and closes the palette.
    pickFromPalette(0);
    assert.equal(S.overlay, null);
    assert.equal(opened.length, 1);
    assert.equal(S.depGraph, null);

    // Popped-out palette lists dock & close window, not pop out or switch project.
    openDepGraph('p.d.stg');
    await tick();
    GR.popout = true;
    openDepGraphPalette();
    titles = paletteList().map((c) => c.title);
    assert.ok(titles.includes('Dependency graph: dock back to project'));
    assert.ok(titles.includes('Close dependency graph window'));
    assert.ok(!titles.includes('Dependency graph: pop out in new window'));
    assert.ok(!titles.includes('Project: switch or add'));

    // After closing Dependency graph palette, the project palette behaves normally again.
    cancelPalette();
    assert.equal(S.overlay, null);
    GR.open = false;
    GR.popout = false;
    S.depGraph = null;
    openPalette('>');
    assert.equal(S.palette.depGraph, false);
    setPaletteQuery('');
    assert.equal(fileQuery(), '');
  } finally {
    globalThis.window.open = prevOpen;
    globalThis.window.close = prevClose;
    globalThis.history = prevHistory;
  }
});

test('agent exposes Dependency graph commands, drives palette, and guards closing a pop-out', async () => {
  try {
    openDepGraph('p.d.stg');
    await tick();
    const snap = snapshot();
    assert.equal(snap.layer, 'depGraph');
    assert.equal(snap.depGraph.popout, false);
    assert.ok(snap.commands.some((c) => c.title === 'Dependency graph: pop out in new window'));

    const r = await act('palette', { query: 'show assertions', pick: 0 });
    assert.equal(r.ok, true);
    assert.equal(r.picked, 'Dependency graph: show assertions');
    assert.equal(GR.assertions, true);

    GR.popout = true;
    const closed = await act('closeOverlay');
    assert.equal(closed.ok, false);
    assert.match(closed.reason, /popped-out Dependency graph/);
    assert.ok(depGraphCommands().some((c) => c.title === 'Close dependency graph window'));
  } finally {
    globalThis.window.open = prevOpen;
    globalThis.window.close = prevClose;
    globalThis.history = prevHistory;
  }
});
