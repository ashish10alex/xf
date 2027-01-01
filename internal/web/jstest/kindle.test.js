// The Kindle themes: their rules reach no other theme, their fonts are there,
// and the place along the foot.

import { test } from 'node:test';
import assert from 'node:assert/strict';
import { existsSync, readFileSync } from 'node:fs';
import { placeOf } from '../assets/kindle.js';

const css = readFileSync(new URL('../assets/kindle.css', import.meta.url), 'utf8').replace(/\/\*[\s\S]*?\*\//g, '');

test('every rule of kindle.css is the Kindle themes\' alone', () => {
  const rules = css.replace(/@font-face\s*\{[^}]*\}/g, '');
  const selectors = [...rules.matchAll(/([^{}]+)\{[^}]*\}/g)].map((m) => m[1].trim());
  assert.ok(selectors.length > 20);
  for (const s of selectors) {
    if (s === '.loc') continue; // hidden in the others
    assert.match(s, /^:root\[data-theme(\^="kindle"|="kindle-dark")\]/);
  }
});

test('kindle.css\'s fonts are in assets', () => {
  const urls = [...css.matchAll(/url\("([^"]+)"\)/g)].map((m) => m[1]);
  assert.ok(urls.length > 0);
  for (const u of urls) assert.ok(existsSync(new URL('../assets/' + u, import.meta.url)), u);
});

test('the place is how far down was read, and the last line on screen', () => {
  assert.deepEqual(placeOf({ scrollTop: 0, clientHeight: 500, scrollHeight: 1000 }, 40), { at: 0.5, line: 20 });
  assert.deepEqual(placeOf({ scrollTop: 500, clientHeight: 500, scrollHeight: 1000 }, 40), { at: 1, line: 40 });
  // A file that fits has all been read, as has an empty one.
  assert.deepEqual(placeOf({ scrollTop: 0, clientHeight: 500, scrollHeight: 500 }, 3), { at: 1, line: 3 });
  assert.equal(placeOf({ scrollTop: 0, clientHeight: 0, scrollHeight: 0 }, 1).at, 1);
  // The top of a very long file is still line 1.
  assert.equal(placeOf({ scrollTop: 0, clientHeight: 10, scrollHeight: 100000 }, 3).line, 1);
});
