// The terminal tab's keys off a Mac (setup.js says the platform isn't
// one): alt+z zooms it, and ctrl+z stays the shell's.

import { test } from 'node:test';
import assert from 'node:assert/strict';
import { isTermKey, isTermZoomKey, termCopyKey, termKeyLabel, termLinkClick, termLinkLabel, termReserved } from '../assets/state.js';

const key = (k, mods = {}) => ({ key: k, code: 'Key' + k.toUpperCase(), ctrlKey: false, metaKey: false, altKey: false, shiftKey: false, ...mods });

test('alt+z zooms the terminal; ctrl+z and z are the shell\'s', () => {
  assert.equal(isTermZoomKey(key('z', { altKey: true })), true);
  assert.equal(termReserved(key('z', { altKey: true })), true);
  for (const e of [key('z'), key('z', { ctrlKey: true }), key('z', { metaKey: true }), key('z', { altKey: true, shiftKey: true })]) {
    assert.equal(termReserved(e), false, JSON.stringify(e));
  }
});

test('ctrl+` is the terminal off a Mac, ⌘` is not; xterm leaves it to xf; the label is ctrl+`', () => {
  const tick = (mods) => ({ key: '`', code: 'Backquote', ctrlKey: false, metaKey: false, altKey: false, shiftKey: false, ...mods });
  assert.equal(isTermKey(tick({ ctrlKey: true })), true);
  assert.equal(termReserved(tick({ ctrlKey: true })), true);
  assert.equal(termKeyLabel, 'ctrl+`');
  for (const e of [tick({}), tick({ metaKey: true }), tick({ ctrlKey: true, shiftKey: true }), tick({ ctrlKey: true, altKey: true })]) {
    assert.equal(isTermKey(e), false, JSON.stringify(e));
  }
});

test('off a Mac ctrl+c copies a selection and else interrupts; ctrl+shift+c only copies', () => {
  const c = (mods) => ({ ...key('c', mods), keyCode: 67 });
  assert.equal(termCopyKey(c({ ctrlKey: true }), true), true);
  assert.equal(termCopyKey(c({ ctrlKey: true }), false), false, 'nothing selected: the shell\'s interrupt');
  assert.equal(termCopyKey(c({ ctrlKey: true, shiftKey: true }), false), true, 'never the browser\'s developer tools');
  assert.equal(termCopyKey({ ...c({ ctrlKey: true }), key: 'с' }, true), true, 'a Cyrillic keyboard\'s c key');
  for (const e of [c({}), c({ shiftKey: true }), c({ metaKey: true }), c({ ctrlKey: true, altKey: true }), { ...key('v', { ctrlKey: true }), keyCode: 86 }]) {
    assert.equal(termCopyKey(e, true), false, JSON.stringify(e));
  }
});

test('on a Mac ctrl+c is the shell\'s even with a selection: ⌘c copies', () => {
  for (const mods of [{ ctrlKey: true }, { ctrlKey: true, shiftKey: true }, { metaKey: true }]) {
    assert.equal(termCopyKey({ ...key('c', mods), keyCode: 67 }, true, true), false, JSON.stringify(mods));
  }
});

test('a link opens on ctrl+click, ⌘+click on a Mac, and not on a plain click', () => {
  const click = (mods) => ({ ctrlKey: false, metaKey: false, ...mods });
  assert.equal(termLinkLabel, 'ctrl+click');
  assert.deepEqual([{}, { ctrlKey: true }, { metaKey: true }].map((m) => termLinkClick(click(m))), [false, true, false]);
  assert.deepEqual([{}, { ctrlKey: true }, { metaKey: true }].map((m) => termLinkClick(click(m), true)), [false, false, true]);
});
