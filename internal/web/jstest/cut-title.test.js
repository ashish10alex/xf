import { test } from 'node:test';
import assert from 'node:assert/strict';
import { cutTitle } from '../assets/state.js';

const box = (scrollWidth, clientWidth) => ({ scrollWidth, clientWidth, title: '' });

test('a text is its own hover only while it is cut off', () => {
  const el = box(200, 100);
  const move = cutTitle('p.mart.orders');
  move({ currentTarget: el });
  assert.equal(el.title, 'p.mart.orders');
  el.clientWidth = 200; // the pane is made wider
  move({ currentTarget: el });
  assert.equal(el.title, '');
});

test('a row goes by the part of it that can be cut', () => {
  const name = box(200, 100);
  const row = { ...box(300, 300), querySelector: (sel) => (sel === '.lin-name' ? name : null) };
  cutTitle('p.mart.orders', '.lin-name')({ currentTarget: row });
  assert.equal(row.title, 'p.mart.orders');
});
