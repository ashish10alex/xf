// A Markdown file's ```sql blocks are coloured as SQL in the source pane.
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
  assert.equal(nameOf('# Validation'), undefined, 'prose is plain');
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
  assert.equal(nameOf('SELECT in python'), undefined, 'another language is plain');
});

test('an unclosed sql block runs to the end of the file', () => {
  const got = tokens('```sql\nSELECT 1\n');
  assert.deepEqual(got.find(([t]) => t === 'SELECT'), ['SELECT', 'keyword']);
});
