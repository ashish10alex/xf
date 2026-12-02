// A Markdown file's ```sql blocks are coloured as SQL in the source pane,
// and its prose lightly.
import { test } from 'node:test';
import assert from 'node:assert/strict';
import * as cm from '../assets/vendor/codemirror.mjs';
import { languageFor } from '../assets/sqlx.js';

// tokens is each coloured piece of text with its token's name.
function tokens(text) {
  const state = cm.EditorState.create({ doc: text, extensions: languageFor('markdown', false) });
  const out = [];
  cm.syntaxTree(state).iterate({
    enter(n) {
      if (n.type.isTop) return;
      out.push([state.doc.sliceString(n.from, n.to), n.name]);
    },
  });
  return out;
}

test("a Markdown file's sql blocks are coloured as SQL", () => {
  const got = tokens(`# Validation

1. Select it from the table

\`\`\`sql
SELECT COUNT(DISTINCT id) cnt FROM \`proj.ds.tbl\`
WHERE kind = 'it' -- a note
\`\`\`

SELECT outside a block

~~~SQLX
SELECT \${ref("t")}
~~~

\`\`\`python
SELECT in python
\`\`\`
`);
  const nameOf = (text, nth = 0) => got.filter(([t]) => t === text)[nth]?.[1];
  assert.equal(nameOf('# Validation'), 'heading');
  assert.equal(nameOf('1.'), 'list');
  assert.equal(nameOf('```sql'), 'comment');
  assert.equal(nameOf('SELECT'), 'keyword');
  assert.equal(nameOf('COUNT'), 'variableName.function');
  assert.equal(nameOf('FROM'), 'keyword');
  assert.equal(nameOf('`proj.ds.tbl`'), 'variableName.function', "a table's name");
  assert.equal(nameOf("'it'"), 'string');
  assert.equal(nameOf('-- a note'), 'comment');
  assert.equal(nameOf('```', 0), 'comment', 'the fence closes');
  assert.equal(nameOf('SELECT outside a block'), undefined, 'text after the block is plain');
  assert.equal(nameOf('~~~SQLX'), 'comment');
  assert.equal(nameOf('SELECT', 1), 'keyword', 'a sqlx block, its language in any case');
  assert.equal(nameOf('ref'), 'variableName.function', "a sqlx block's ${ } is JavaScript");
  assert.equal(nameOf('SELECT in python'), 'monospace', "another language is code's colour");
});

test('an unclosed sql block runs to the end of the file', () => {
  const got = tokens('```sql\nSELECT 1\n');
  assert.deepEqual(got.find(([t]) => t === 'SELECT'), ['SELECT', 'keyword']);
});

test("a Markdown file's prose is coloured lightly", () => {
  const got = tokens(`## Lineage

1. [Orders](LINEAGE.md#orders) and ![logo](img/logo.png)
- run \`xf check\` or \`\`a \` b\`\`
  * a **bold** and *slanted* word, a snake_case_name and _this_
> a quote
---
See <https://example.com> or https://example.com/a_b. <!-- a
note --> ~~gone~~ \\*not emphasis*
`);
  const nameOf = (text) => got.find(([t]) => t === text)?.[1];
  assert.equal(nameOf('## Lineage'), 'heading');
  assert.equal(nameOf('1.'), 'list');
  assert.equal(nameOf('[Orders]'), 'link');
  assert.equal(nameOf('(LINEAGE.md#orders)'), 'url');
  assert.equal(nameOf('![logo]'), 'link');
  assert.equal(nameOf('(img/logo.png)'), 'url');
  assert.equal(nameOf('-'), 'list');
  assert.equal(nameOf('`xf check`'), 'monospace');
  assert.equal(nameOf('``a ` b``'), 'monospace');
  assert.equal(nameOf('  *'), 'list');
  assert.equal(nameOf('**bold**'), 'strong');
  assert.equal(nameOf('*slanted*'), 'emphasis');
  assert.equal(nameOf('_this_'), 'emphasis');
  assert.ok(!got.some(([t]) => t.includes('_case_')), 'snake_case stays plain');
  assert.equal(nameOf('> a quote'), 'quote');
  assert.equal(nameOf('---'), 'contentSeparator');
  assert.equal(nameOf('<https://example.com>'), 'url');
  assert.equal(nameOf('https://example.com/a_b'), 'url', 'a bare link, not its full stop');
  assert.equal(nameOf('<!-- a'), 'comment');
  assert.equal(nameOf('note -->'), 'comment', 'a comment runs over lines');
  assert.equal(nameOf('~~gone~~'), 'strikethrough');
  assert.equal(nameOf('*not emphasis*'), undefined, 'an escaped * is plain');
});
