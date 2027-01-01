---
status: accepted
---

# xf web opens plain folders, to edit their files

xf web has a file tree, an editor, search, source control and a terminal, but only for a Dataform or dbt project.
A quick change to a file anywhere else meant another editor.
`xf web <folder>`, `xf web <file>` and the picker's `folder` row now open any folder with those parts alone.

- **It is for quick edits, not an IDE.**
  No debugger, no split panes and no language servers beyond the ones projects have: an agent in the terminal does the rest.
- **A folder is a tool name, `folder`, that `Detect` never returns.**
  It is opened only when asked for, so `xf web` outside a project still shows the picker, and the command line's checks still say there is no project.
  Its engine compiles nothing and reports no actions, so runs, checks and dry runs are off as they are for any project that can't do them.
- **A file opens in the Dataform or dbt project it is in**, however far up, so a model has its SQL and lineage; only a file in none opens its folder.
- **Pane 2 shows only for a Markdown file's preview**, and the palette and help leave out what needs an action.
- **The home folder and a disk's root are refused.**
  Everything in them would be listed and watched, and macOS would ask permission for each protected folder.
  So a dotfile in the home folder can't be opened, unless it links to a file kept elsewhere: that one opens where it is kept.
- **A folder of more than 20,000 files isn't watched**, since on a Mac each watched file takes a descriptor.
  Its tree is read again when the window gets focus.
- **TypeScript, Go, Rust, CSS, HTML and Dockerfile are coloured from `vendor/modes.mjs`**, fetched with the first such file.
  The first load has no room for languages most projects don't open.
