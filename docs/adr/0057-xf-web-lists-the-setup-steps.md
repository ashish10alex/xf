---
status: accepted
---

# xf web lists the steps that set a computer up

People who know Dataform from the Google Cloud console have none of its tools on their computer.
xf web opened their project anyway, but then named one missing tool at a time: the errors tab had the Dataform CLI, a banner the sign-in, and nothing said that either needs something else first.
It now shows one list, in order: Git, Google Cloud CLI, Google sign-in, Node.js, Dataform CLI.

- **The list is for a setup that was never finished.**
  It shows while a step is left, over the panes, which keep working.
  A sign-in that was made and has expired is not one: it happens to a working setup every few hours, so alone it gets the banner, which can now run its command too.
- **A tool counts as done when nothing left needs it.**
  Node.js is there to install the Dataform CLI, and gcloud to sign in.
- **The page sends a step's name, and the server picks the command.**
  `check.Steps` decides what is missing and what installs it, from the commands `xf doctor` prints.
  One press runs one step, and one step runs at a time.
- **The server looks, and tells the pages.**
  It looks when the project opens, when a command in the terminal tab ends and, while a step is left, when the window gets the focus.
  Nothing is polled, and the page shows nothing until the first look is in.
- **xf asks a login shell for its `PATH` when a tool is missing.**
  A process keeps the `PATH` it started with, and an installer may add a folder to the shell's profile.
  xf web adds the new folders to the end of its own, as does `xf serve` before a compile with no `dataform` (on Windows they come from the registry).
  A shell already open in the terminal tab keeps its old `PATH`, so the next step gets a new one.
- **Only Dataform projects have the list.**
  dbt's setup depends on its adapter and its Python environment, and the banner there is as it was.
- **No command is shown that can't work.**
  Without Homebrew, and on Linux and Windows, a step links to the official installer; where there is no terminal tab, it is copied.
