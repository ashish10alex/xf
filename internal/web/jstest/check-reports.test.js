// The Checks page's reports, whose module loads apart from the page's, draw
// what the server says on their own.

import { test } from 'node:test';
import assert from 'node:assert/strict';
import { ImpactReport, CostReport } from '../assets/check-reports.js';

// drawn is the text and markup of a node, its components called.
const drawn = (n) => {
  if (n == null || typeof n === 'boolean') return '';
  if (Array.isArray(n)) return n.map(drawn).join('');
  if (typeof n !== 'object') return String(n);
  if (typeof n.type === 'function' && n.type.name) return drawn(n.type(n.props));
  const raw = n.props.dangerouslySetInnerHTML;
  return raw ? raw.__html : drawn(n.props.children);
};

test('the impact report draws its rows, readers and notes', () => {
  const text = drawn(ImpactReport({ o: { report: { signature: 's', page: {
    Title: 'Impact', Verdict: 'fix', Summary: '1 to fix', Context: 'vs main',
    Access: { Text: 'no access', Request: 'please' },
    Rows: [{ Number: 1, Class: 'fix', Label: 'Fix', Model: 'orders', SchemaNote: 'from the SQL',
      Changes: [{ Label: 'dropped', HTML: '<b>total</b>', OnBase: 'main' }],
      Affected: [{ Kind: 'reader', TargetHTML: 'daily', Link: 'view', PassThrough: true, NoteHTML: 'breaks', ColumnsHTML: 'total' },
        { Kind: 'ownRun', TargetHTML: 'its own run', Badge: 'fails' }, { Kind: 'none', HTML: 'nobody' }, { Kind: 'more', HTML: '+3 more' }, { HTML: 'plain' }] }],
    ReadersTotal: 2, Readers: [{ Reader: 'weekly', Reads: 'total', Row: 1, Of: 'orders', Note: 'kept' }], MoreReaders: 1,
    Legend: [{ Class: 'fix', Label: 'Fix', Text: 'breaks a reader' }], Notes: ['checked columns only'],
  } } } }));
  for (const s of ['Impact', '1 to fix', 'no access', 'orders', 'from the SQL', '<b>total</b>', 'daily', 'pass-through', 'its own run', 'nobody', '+3 more', 'plain', 'weekly', 'breaks a reader', 'checked columns only']) {
    assert.ok(text.includes(s), `${s} in ${text}`);
  }
  assert.equal(ImpactReport({ o: {} }), null);
});

test('the cost report draws its table, risks and what has no estimate', () => {
  const fig = (scans) => ({ scans, cost: '$1' });
  const row = { name: 'orders', base: fig('1 GB'), head: fig('2 GB'), change: fig('+1 GB'), trend: 'up', warnings: ['no filter on day'], marks: [1], notes: 'full', standIns: [{ table: 'dev.orders', built: 'today' }] };
  const text = drawn(CostReport({ o: { report: { report: {
    summary: '2 GB', verdict: 'ok', compared: 'vs main', dryRunIn: 'acme', baseLabel: 'base', headLabel: 'branch',
    rows: [row], totalRow: { ...row, head: fig('9 GB') }, footnotes: ['a long note'], footnote: 'dry runs are free',
    prodRisks: [{ action: 'shop.daily', missing: 'shop.orders', hint: 'build it' }], prerequisites: [{ table: 'raw.orders', from: 'raw.old' }],
    notEstimated: { count: 2, chips: [{ kind: 'new', text: '2 new' }], roots: [{ table: 'shop.gone', kind: 'missing', status: 'missing', direct: ['shop.a'] }],
      columns: [{ column: 'tax', table: 'shop.orders', actions: [{ action: 'shop.b', type: 'view' }] }], other: [{ why: 'a script', actions: [{ action: 'shop.c', type: 'operations' }] }] },
  } } } }));
  for (const s of ['2 GB', 'vs main', 'acme', 'no filter on day', 'dev stand-in', '9 GB', 'a long note', 'daily', 'build it', 'raw.', '2 new', 'gone', 'tax', 'a script', 'dry runs are free']) {
    assert.ok(text.includes(s), `${s} in ${text}`);
  }
});

test('past runs draw in place of an estimate', () => {
  const text = drawn(CostReport({ o: { report: { report: { footnote: 'billed by time', past: { line: 'from Query History', rows: [
    { action: 'orders', type: 'table', when: 'today', took: '3s', read: '1 GB', readRows: '5', warehouse: 'small', queryUrl: 'https://example.com' }, { action: 'daily', type: 'view', note: 'never run' }] } } } } }));
  for (const s of ['from Query History', 'orders', 'small', 'never run', 'billed by time']) assert.ok(text.includes(s), s);
});
