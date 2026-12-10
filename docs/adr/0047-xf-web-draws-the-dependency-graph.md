---
status: accepted
---

# xf web draws the dependency graph on a page, with its own SVG

xf web has a Dependency graph page, a port of the Dataform Tools extension's dependency graph, for Dataform and dbt projects.
It takes the whole window, as the Checks page and the dependency inspector do (ADR 0010, 0033), and `ctrl+q` leaves it (ADR 0030).

**Opening it.**
`M` opens it on the selected action, from any pane whose keys aren't the editor's or the tree's; the palette's `>` *Dependency graph* commands open it on the action, on the whole project, or as it was left.

**What it shows.**
The extension's views, worked out the same way (its `graphFilters.ts`, ported to `internal/frontend/depgraph.go`):

- the whole project, an action with what it reads and what reads it, an action with everything upstream or downstream of it, or the actions with a tag and what they read;
- expanding an action adds what it reads and what reads it, and `backspace` goes back to the view before;
- assertions (and dbt tests) are hidden at first, each path through them drawn as one dashed edge that names them; shown, they are actions like the rest.
  With them hidden, a view on one moves to what it checks, or to the whole project when it checks more than one.

**The mouse.**
The extension expands on a single click; xf did too, and it confused (2026-12-10): a click meant to look at an action changed the graph, laid it out again and moved the camera.
So a click only selects: the action's lineage (everything it reads and that reads it, directly or not) lights up and the rest fades.
A double-click, `space`, or a `+N` badge on a box's corner (what the view leaves out on that side, counted by the server) expands it; in the whole project, where nothing is left out, a double-click focuses on it.
An expanded action keeps its place on screen, and the pan moves only as far as needed to bring its new neighbours into view.
Scrolling pans and a pinch (or ctrl/⌘ with the wheel) zooms, as in a map; a drag pans from anywhere, a box included, and a click on the background clears the selection.

Each action is coloured by its dataset, with a legend; the selected one's line below the graph opens its file, its table, copies its name and shows its columns at the side, as the extension's node buttons do.
The extension's PNG export is left out: a screenshot does as well.

**Keys.**
The page is for the keyboard too, as xf web is: `hjkl` move (down a column, or to the joined action in the next), `space` expands the selected action, `enter` opens its file, `.` focuses it, `H` and `L` show everything upstream or downstream, `W` the whole project, `a` toggles assertions, `/` (or the palette's key) finds an action with the palette's own `#` search, `f` fits, `u`, `y` and `c` are its table, name and columns, as in the panes.

## Why its own SVG, and the layout in Go

The extension draws with React Flow and lays out with dagre.
React Flow needs React: xf web is Preact with no build step, so it would come as a vendored bundle on Preact's compatibility layer, which React Flow doesn't support, or with React as a second framework (measured: 179 KB minified with `preact/compat`, 193 KB with React, plus dagre's 42 KB and 18 KB of CSS).
What the extension uses React Flow for (pan, zoom, fit, nodes and edges) is a few dozen lines of SVG, as the inspector's graph and Source Control's commit graph already are.

xf keeps logic in Go and the page draws what it is sent (ADR 0004), so the server works out each view and lays it out: a column per action after everything it reads and as near what reads it as that allows, a bend in each column an edge crosses so it goes round the actions there, columns ordered to cross less (kept only when the crossings drop), and rows moved level with their neighbours.
It is tested in Go, and a project of 3,000 actions lays out in about a tenth of a second.
Pan and zoom move one SVG group without drawing the page again, so a large graph follows the mouse.

The TUI doesn't get it.
