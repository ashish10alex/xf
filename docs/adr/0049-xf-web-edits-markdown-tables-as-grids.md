---
status: accepted
---

# xf web can edit a Markdown file's tables as grids, in the source pane

A palette command, `View: Markdown tables as grids`, switches a table editor on and off. It is off at first, and the browser remembers it (localStorage, as inline blame is).
With it on, each GitHub table of a Markdown file in the source pane shows as a grid of cells, in the editor in place of the table's lines, as Obsidian's table editor does. Everything else in the file stays text.

- **The file's text is what is edited.** A cell typed into is one CodeMirror change to the table's text, so undo, autosave, the preview, git's changes and blame see an ordinary edit. `md-table.js` reads and writes the tables (no DOM, tested in node); `md-table-widget.js` draws them as CodeMirror block widgets and comes the first time a Markdown file shows, outside the first load.
- **An edit keeps the table's style.** A table whose pipes line up stays lined up, padded again whole, as prettier writes it. In any other table only the rows that changed are written again, and in those only the cells that changed, so the diff stays small.
- **A table typed as text stays text** until the cursor leaves it, so a table can still be written by hand and a pasted one is not taken away mid-edit.
- **The cursor going onto a table goes into its grid.** Without vim's keys, into the cell's text. With vim's keys, out of insert mode, onto the cell, with `h`/`j`/`k`/`l`, `i`/`a` to edit and `esc` to leave, as vim's modes.
- Rows, columns and alignment are on a bar over the table while a cell has the keys, and on `tab`/`enter` past the last cell and `o`/`O`.
- **Text and grid are a button apart.** The bar's `edit as text` turns the editor off. A table shown as text, with the editor off or typed as text with it on, has an `edit as grid` button over it while the cursor is in it, which turns it back into a grid with the cursor in the same cell.

## Why

A Markdown table's text is hard to edit: the pipes have to stay where they are, and a long cell pushes every row out of line.
A grid in the editor keeps what is typed and what it turns into in one place, and the preview (ADR 0027) still shows the file rendered beside it.
Editing the text, not a copy of the table, keeps everything that follows the editor's text working with nothing added to it.

## Considered options

- **Editable tables in the preview (pane 2).** Its HTML comes from the server and is drawn again after each edit, so a cell being typed into would be replaced under the caret.
- **Writing every edited table lined up.** A long cell then changes every row of the table in the diff. A table that was not lined up before should not become so on its first edit.
- **A key for the toggle.** Free keys are few, and a setting turned on once and left needs none: it is in the palette.
- **A whole-file switch between text and rendered** was turned down in ADR 0027; this switch only touches tables, and the preview is still beside it.
