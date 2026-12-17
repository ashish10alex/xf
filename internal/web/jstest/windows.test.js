// The windows list: which other windows this one knows of, how one that
// stops answering drops out, and the palette's next and previous window.
// The other windows are played over the same BroadcastChannel.

import { test, mock } from 'node:test';
import assert from 'node:assert/strict';
import { S, hooks } from '../assets/state.js';
import { W, track, windows, openWindows, closeWindows } from '../assets/windows.js';

globalThis.innerWidth = 1200;
globalThis.innerHeight = 800;

// A peer is another window: it answers when asked unless told not to,
// and keeps what this one sends.
function peer(id, since, label) {
  const ch = new BroadcastChannel('xf-web-windows');
  const p = { id, got: [], answers: true, close: () => ch.close() };
  const say = (t, extra) => ch.postMessage({ t, id, since, project: 'demo', label, ...extra });
  p.say = say;
  ch.onmessage = ({ data: m }) => {
    p.got.push(m);
    if (m.t === 'who' && p.answers) say('here');
  };
  return p;
}

// Messages go between channels as tasks, after the ones already queued.
const settle = () => new Promise((r) => setImmediate(r));
const settled = async () => { for (let i = 0; i < 4; i++) await settle(); };

test('windows learn of each other, drop one only when it misses two asks, and cycle', async () => {
  S.mode = 'picker';
  track();
  const later = performance.timeOrigin + 1000;
  const a = peer('a', later, 'demo · orders');
  const b = peer('b', later + 1, 'demo · customers');
  try {
    a.say('hello');
    b.say('hello');
    await settled();
    assert.deepEqual(windows().map((w) => w.self ? 'me' : w.id), ['me', 'a', 'b']);
    assert.ok(a.got.some((m) => m.t === 'here'), 'a hello is answered');

    // A window that dropped this one knows it again once it asks: an
    // ask says who is asking.
    W.peers.delete('a');
    a.say('who');
    await settled();
    assert.ok(W.peers.has('a'));

    mock.timers.enable({ apis: ['setTimeout'] });
    try {
      // b is slow to answer once: it stays.
      b.answers = false;
      openWindows();
      await settled();
      const who = a.got.filter((m) => m.t === 'who').at(-1);
      assert.equal(who.label, 'projects', 'the ask says what the asker shows');
      mock.timers.tick(1000);
      assert.ok(W.peers.has('b'));
      closeWindows();

      // Twice running: it was closed without a word.
      openWindows();
      await settled();
      mock.timers.tick(1000);
      assert.ok(!W.peers.has('b'));
      assert.ok(W.peers.has('a'));
      closeWindows();

      // Answering again puts it back, its misses forgotten.
      b.answers = true;
      openWindows();
      await settled();
      mock.timers.tick(1000);
      assert.ok(W.peers.has('b'));
      assert.equal(W.peers.get('b').missed, 0);
      closeWindows();

      // The palette's next and previous window, round the ends.
      const cmds = [];
      hooks.windowCommands((title, _key, run, state) => cmds.push({ title, run, state }));
      const next = cmds.find((c) => c.title === 'View: next window');
      const prev = cmds.find((c) => c.title === 'View: previous window');
      assert.equal(next.state, 'Window 2 · demo · orders');
      assert.equal(prev.state, 'Window 3 · demo · customers');
      next.run();
      prev.run();
      await settled();
      assert.ok(a.got.some((m) => m.t === 'focus' && m.to === 'a'));
      assert.ok(b.got.some((m) => m.t === 'focus' && m.to === 'b'));
      mock.timers.tick(2000);
    } finally {
      mock.timers.reset();
    }
  } finally {
    a.close();
    b.close();
  }
});

test('a lone window lists itself and no next window', () => {
  W.peers.clear();
  const cmds = [];
  hooks.windowCommands((title, _key, _run, state) => cmds.push({ title, state }));
  assert.deepEqual(cmds, [{ title: 'View: browser windows', state: '1 open' }]);
});
