import { test } from 'node:test';
import assert from 'node:assert/strict';
import { F, rows, pill, key, shownTitle, hostsMatching, openFileInRemote, allHosts, hostOf, hostStatus, connectThis } from '../assets/forge.js';

const view = (pipeline, mr) => ({ state: 'ok', kind: 'gitlab', host: 'gitlab.example.com', path: 'g/p', branch: 'feat', base: 'develop',
  mr: mr || { number: 42, title: 'Feat', state: 'open', source: 'feat', target: 'develop', approvals: 0, required: 1, unresolved: 0, blockers: null },
  pipeline, checkedAt: 1 });

// A pipeline with only trigger jobs came with "stages": null from an older
// xf, and Source Control's list then threw, taking the view down.
test('a pipeline with no stages, or a stage with no jobs, lists without throwing', () => {
  F.v = view({ id: 1, status: 'success', url: 'u', stages: null });
  assert.deepEqual(rows().map((r) => r.kind), ['mr', 'mrnote', 'pipe']);
  F.v = view({ id: 1, status: 'failed', url: 'u', stages: [{ name: 'test', status: 'failed', jobs: null }] });
  assert.deepEqual(rows().map((r) => r.kind), ['mr', 'mrnote', 'pipe', 'stage']);
  assert.equal(pill().text, '!42 ✗');
});

// A trigger job opens like a stage, to the pipeline it started: there
// the work runs, while the parent holds only the trigger job.
test('a trigger job lists the stages and jobs of the pipeline it started', () => {
  const child = { id: 101, status: 'running', url: 'c', stages: [{ name: 'deploy', status: 'running', jobs: [{ name: 'deploy_staging', status: 'running', url: 'j' }] }] };
  F.v = view({ id: 100, status: 'success', url: 'u', stages: [{ name: 'triggers', status: 'running', jobs: [{ name: 'upload', status: 'running', url: 'c', downstream: child }] }] });
  const shown = () => rows().filter((r) => r.kind === 'stage' || r.kind === 'job').map((r) => r.kind + ' ' + (r.stage || r.job).name + ' ' + r.depth);
  assert.deepEqual(shown(), ['stage triggers 0', 'job upload 0', 'stage deploy 1', 'job deploy_staging 1']);
  const trigger = rows().find((r) => r.kind === 'job' && r.down);
  assert.equal(key('h', trigger), true);
  assert.deepEqual(shown(), ['stage triggers 0', 'job upload 0']);
  F.open = {};
  // Done and passed, it starts closed, as a stage does.
  child.status = 'success'; child.stages[0].status = 'success'; child.stages[0].jobs[0].status = 'success';
  F.v.pipeline.stages[0].status = 'success'; F.v.pipeline.stages[0].jobs[0].status = 'success';
  F.open['f:st:triggers'] = true;
  assert.deepEqual(shown(), ['stage triggers 0', 'job upload 0']);
  F.open = {};
  F.v = null;
});

// A draft says so once: its pill, not also a "Draft:" in its title or a
// blocker below it.
test('a draft\'s row drops the title\'s draft marker', () => {
  for (const t of ['Draft: Feat', 'draft:Feat', '[Draft] Feat', '(Draft) Feat', 'WIP: Feat', 'Draft:: Feat']) {
    assert.equal(shownTitle({ title: t, draft: true }), 'Feat', t);
  }
  assert.equal(shownTitle({ title: 'Draft: Feat', draft: false }), 'Draft: Feat', 'only a draft\'s');
  assert.equal(shownTitle({ title: 'Drafting the plan', draft: true }), 'Drafting the plan');
  assert.equal(shownTitle({ title: 'Draft:', draft: true }), 'Draft:', 'never empty');
});

test('a draft\'s notes list its blockers, and no draft blocker', () => {
  F.v = view(null, { number: 42, title: 'Draft: Feat', state: 'open', draft: true, source: 'feat', target: 'develop', approvals: 0, required: 1, unresolved: 0, blockers: ['needs a rebase'] });
  const notes = rows().filter((r) => r.kind === 'mrnote').map((r) => r.text);
  assert.deepEqual(notes, ['0/1 approvals · 0 unresolved', '⚠ needs a rebase', 'no pipeline']);
  assert.equal(pill().text, '!42 draft');
  F.v = null;
});

test('no merge request offers to create one, and none on the base branch', () => {
  F.v = { ...view(null), mr: null };
  assert.equal(pill().text, '+ MR');
  assert.equal(rows()[0].kind, 'mrcreate');
  F.v = { ...view(null), mr: null, branch: 'develop' };
  assert.equal(pill(), null);
  F.v = null;
});

// Source Control's rows: git's first, then the merge request's region
// (layout A, ADR 0020), which tab goes to and back from.
test('the merge request rows come last; tab goes there and back, G stays in its region', async () => {
  const sc = await import('../assets/scm.js');
  const { S } = await import('../assets/state.js');
  S.mode = 'project';
  sc.getDraft(); // restore() resets G the first time
  sc.G.st = { branch: 'feat', head: 'abc', conflicts: [], staged: [], changes: [{ path: 'a.sqlx', kind: 'M' }, { path: 'b.sqlx', kind: 'M' }], stashes: [] };
  sc.G.open = { ...sc.G.open, mr: true, changes: true, commits: false };
  F.v = view({ id: 1, status: 'failed', url: 'u', stages: [{ name: 'test', status: 'failed', jobs: [{ name: 'unit', status: 'failed', url: 'j' }] }] });
  const keys = sc.rows().map((r) => r.key);
  const at = keys.indexOf('s:mr');
  assert.ok(at > keys.indexOf('s:commits'), keys.join(' '));
  assert.ok(keys.slice(at).every((k) => k === 's:mr' || k.startsWith('f:')), keys.join(' '));
  assert.ok(keys.slice(0, at).every((k) => !k.startsWith('f:')), keys.join(' '));

  sc.G.cursor = 'changes:b.sqlx';
  sc.key('tab');
  assert.equal(sc.G.cursor, 's:mr');
  sc.key('G');
  assert.equal(sc.G.cursor, 'f:st:test:0', 'G goes to the bottom of the region');
  sc.key('tab');
  assert.equal(sc.G.cursor, 'changes:b.sqlx', 'back to the git row tab left');
  sc.key('shift+tab');
  assert.equal(sc.G.cursor, 'f:st:test:0', 'and back to the region\'s row');
  sc.key('g');
  assert.equal(sc.G.cursor, 's:mr', 'g goes to the top of the region');
  sc.G.cursor = 'changes:a.sqlx';
  sc.key('G');
  assert.equal(sc.G.cursor, 's:commits', 'G in git stays in git');
  sc.key('j');
  assert.equal(sc.G.cursor, 's:mr', 'j goes on into the region');
  F.v = null;
});

// text is what a vnode tree says, and kbds the keys it shows as <kbd>.
const text = (n) => (n == null || typeof n === 'boolean' ? '' : typeof n !== 'object' ? String(n) : Array.isArray(n) ? n.map(text).join('') : text(n.props && n.props.children));
const kbds = (n, out = []) => {
  if (Array.isArray(n)) n.forEach((c) => kbds(c, out));
  else if (n && typeof n === 'object' && n.props) { if (n.type === 'kbd') out.push(text(n)); kbds(n.props.children, out); }
  return out;
};

// The pipeline's row says its number, as a stage's and a job's say their
// names: its icon (and the tooltip) say how it stands.
test('the pipeline row names the pipeline, not its status, and its key is a kbd', async () => {
  const { ForgeRow } = await import('../assets/forge-view.js');
  const p = { id: 7, status: 'failed', url: 'u', stages: [] };
  const row = ForgeRow({ r: { key: 'f:pipe', kind: 'pipe', p }, cur: false, focused: false, onClick() {}, refEl() {} });
  const name = [].concat(row.props.children).find((c) => c && c.props && c.props.class === 'scm-name');
  assert.equal(text(name), 'pipeline #7');
  assert.match(row.props.title, /^pipeline failed/);
  assert.deepEqual(kbds(row), ['O']);
  F.v = { ...view(null), mr: null };
  const create = ForgeRow({ r: rows()[0], cur: false, focused: false, onClick() {}, refEl() {} });
  assert.deepEqual(kbds(create), ['m']);
  F.v = null;
});

// A search of the Settings for the section ("Git" / "Git hosting") or what it
// holds ("token") showed no host: the list hid while searching.
test('a search of the Settings finds the hosts by the section or by name', () => {
  F.hosts = { hosts: [{ host: 'github.com', kind: 'github' }, { host: 'gitlab.example.com', kind: 'gitlab' }] };
  const names = (q) => (hostsMatching(q) || []).map((h) => h.host);
  assert.deepEqual(names('git'), ['github.com', 'gitlab.example.com']);
  assert.deepEqual(names('git hosting'), ['github.com', 'gitlab.example.com']);
  assert.deepEqual(names('token'), ['github.com', 'gitlab.example.com']);
  assert.deepEqual(names('example'), ['gitlab.example.com']);
  assert.equal(hostsMatching('autosave'), null);
  F.hosts = null;
});

test('openHosts scrolls to set-git-hosts (or falls back to set-sec-git)', async () => {
  const { openHosts } = await import('../assets/forge.js');
  const orig = document.getElementById;
  let scrolled = '';
  document.getElementById = (id) => (id === 'set-git-hosts' ? { scrollIntoView() { scrolled = id; } } : null);
  try {
    openHosts();
    await new Promise((r) => setTimeout(r, 150));
    assert.equal(scrolled, 'set-git-hosts');
    scrolled = '';
    document.getElementById = (id) => (id === 'set-sec-git' ? { scrollIntoView() { scrolled = id; } } : null);
    openHosts();
    await new Promise((r) => setTimeout(r, 150));
    assert.equal(scrolled, 'set-sec-git');
  } finally {
    document.getElementById = orig;
  }
});

test('palette lists open file on remote for GitHub, GitLab (even without token), and detached git repos', async () => {
  const { S, hooks } = await import('../assets/state.js');
  const prevCaps = S.caps;
  const prevView = S.view;
  const prevSourceFile = hooks.sourceFile;
  try {
    S.caps = { ...(S.caps || {}), branches: true };
    S.view = null;
    hooks.sourceFile = () => 'definitions/orders.sqlx';

    // GitLab with no token (state: 'connect') still shows the command.
    F.v = { state: 'connect', kind: 'gitlab', host: 'gitlab.example.com', path: 'g/p', branch: 'feat', base: 'main' };
    let cmds = hooks.forgeCommands();
    let entry = cmds.find(([t]) => t.startsWith('Git: open file on remote'));
    assert.ok(entry);
    assert.equal(entry[0], 'Git: open file on remote (GitLab)');
    assert.equal(entry[3], 'gitlab.example.com');
    assert.equal(hooks.remoteSite(), 'GitLab');

    // GitHub configured.
    F.v = { state: 'ok', kind: 'github', host: 'github.com', path: 'o/r', branch: 'main', base: 'main' };
    cmds = hooks.forgeCommands();
    entry = cmds.find(([t]) => t.startsWith('Git: open file on remote'));
    assert.equal(entry[0], 'Git: open file on remote (GitHub)');
    assert.equal(entry[3], 'github.com');
    assert.equal(hooks.remoteSite(), 'GitHub');

    // Detached HEAD / forge off in a git repo still offers generic command.
    F.v = { state: 'off' };
    cmds = hooks.forgeCommands();
    entry = cmds.find(([t]) => t.startsWith('Git: open file on remote'));
    assert.equal(entry[0], 'Git: open file on remote');
    assert.equal(hooks.remoteSite(), 'Remote');

    // Library file outside the project is omitted.
    hooks.sourceFile = () => '/usr/lib/python3/os.py';
    assert.equal(hooks.forgeCommands().some(([t]) => t.startsWith('Git: open file on remote')), false);

    // Non-git project without forge shows nothing.
    hooks.sourceFile = () => 'definitions/orders.sqlx';
    S.caps = { ...(S.caps || {}), branches: false };
    assert.deepEqual(hooks.forgeCommands(), []);
    assert.equal(hooks.remoteSite(), '');
  } finally {
    F.v = null;
    S.caps = prevCaps;
    S.view = prevView;
    hooks.sourceFile = prevSourceFile;
  }
});

test('openFileInRemote requests /api/forge/file and opens the URL', async () => {
  const { S, hooks } = await import('../assets/state.js');
  const origFetch = globalThis.fetch;
  const origOpen = window.open;
  const prevSourceFile = hooks.sourceFile;
  const requests = [];
  const opened = [];
  try {
    hooks.sourceFile = () => 'definitions/orders.sqlx';
    window.open = (u) => { opened.push(u); };
    globalThis.fetch = async (url) => {
      requests.push(url);
      return {
        ok: true,
        async text() {
          return JSON.stringify({
            url: 'https://github.com/o/r/blob/main/definitions/orders.sqlx',
            message: 'opening definitions/orders.sqlx on github.com',
          });
        },
      };
    };

    await openFileInRemote();
    assert.equal(requests.length, 1);
    assert.match(requests[0], /\/api\/forge\/file\?file=definitions%2Forders\.sqlx$/);
    assert.deepEqual(opened, ['https://github.com/o/r/blob/main/definitions/orders.sqlx']);
    assert.equal(S.flash, 'opening definitions/orders.sqlx on github.com');

    // Explicit file (e.g. from file tree).
    await openFileInRemote('README.md');
    assert.match(requests[1], /\/api\/forge\/file\?file=README\.md$/);

    // Error message from server flashes without opening a tab.
    globalThis.fetch = async () => ({
      ok: true,
      async text() { return JSON.stringify({ message: "git.corp isn't a host xf knows: add it in Settings › Git" }); },
    });
    const before = opened.length;
    await openFileInRemote('README.md');
    assert.equal(opened.length, before);
    assert.equal(S.flash, "git.corp isn't a host xf knows: add it in Settings › Git");
  } finally {
    globalThis.fetch = origFetch;
    window.open = origOpen;
    hooks.sourceFile = prevSourceFile;
  }
});

// A branch on a host xf doesn't know said nothing at all: no pill, no
// region, and no command to connect it.
test('a host with no token offers to connect it, in the pill, Source Control and the palette', async () => {
  const { S, hooks } = await import('../assets/state.js');
  const prevCaps = S.caps;
  S.caps = { ...(S.caps || {}), branches: true };
  try {
    F.v = { state: 'unknown', kind: '', host: 'git.example.com', path: 'g/p', branch: 'feat', base: 'main' };
    assert.equal(pill().text, '⚿ connect git.example.com');
    assert.equal(pill().run, connectThis);
    assert.deepEqual(rows().map((r) => r.key), ['f:why', 'f:hosts', 'f:ignore']);
    assert.equal(hooks.remoteSite(), 'Remote', 'what it runs isn\'t known yet');
    const hint = () => hooks.forgeCommands().find(([t]) => t === 'Git: connect a host')[3];
    assert.equal(hint(), 'git.example.com isn\'t connected');
    assert.equal(hooks.forgeCommands().some(([t]) => t.startsWith('Git: create')), false);

    F.v = { ...F.v, state: 'connect', kind: 'gitlab' };
    assert.deepEqual(rows().map((r) => r.key), ['f:why', 'f:hosts'], 'a host xf knows isn\'t ignored');

    F.v = { state: 'off' };
    assert.equal(hint(), 'GitLab or GitHub', 'with no remote the palette still connects one');
  } finally { F.v = null; S.caps = prevCaps; }
});

test('the hosts to connect list first, this project\'s before the rest, then the connected', () => {
  F.hosts = { hosts: [{ host: 'gitlab.com', kind: 'gitlab', builtin: true }, { host: 'github.com', kind: 'github', builtin: true, token: 'ghp…1234', from: 'file' }] };
  F.found = [{ host: 'git.busy.example', projects: 5 }, { host: 'github.com', projects: 3 }, { host: 'git.example.com', projects: 1 }];
  F.v = { state: 'unknown', host: 'git.example.com' };
  try {
    assert.deepEqual(allHosts().map((h) => h.host), ['git.example.com', 'git.busy.example', 'github.com', 'gitlab.com']);
    assert.equal(hostStatus(allHosts()[0]).text, 'not connected · this project\'s host');
    assert.equal(hostStatus(allHosts()[2]).text, 'has a token · used by 3 of your projects');
    F.who = { 'github.com': { state: 'ok', user: 'sam' } };
    assert.match(hostStatus(allHosts()[2]).text, /^✓ signed in as sam/);
  } finally { F.hosts = null; F.found = []; F.who = {}; F.v = null; }
});

test('hostOf finds the host in a URL, a remote or a bare name', () => {
  for (const [typed, want] of [
    ['gitlab.example.com', 'gitlab.example.com'], ['GitLab.example.com/group/repo', 'gitlab.example.com'],
    ['https://user:pw@gitlab.example.com/g/r.git', 'gitlab.example.com'], ['http://127.0.0.1:8080/g/r', '127.0.0.1:8080'],
    ['git@gitlab.example.com:g/r.git', 'gitlab.example.com'], ['ssh://git@gitlab.example.com:2222/g/r.git', 'gitlab.example.com'],
    ['gitlab', ''], ['two words', ''], ['', ''],
  ]) assert.equal(hostOf(typed), want, typed);
});
