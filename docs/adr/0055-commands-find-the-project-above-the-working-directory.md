---
status: accepted
---

# Commands find the project above the working directory

xf ran only in a project's root, and `backend.Detect` still looks in the one folder it is given.
People who open a terminal in `definitions/` got an error, so without `--dir` a command now looks in the folders above too, as git does.

- **The nearest project wins, and the search stops at the top of the Git work tree.**
  Outside a Git repository only the working directory is looked in, so a stray settings file in the home folder is never picked.
- **xf says which project it used**, on stderr, when it isn't the working directory; `--json` on stdout stays valid.
- **`--dir` keeps its meaning**: it names the project's root, and nothing above it is looked at.
  CI jobs and the engine pass it, and a wrong path there must fail.
- **`backend.FindUp` is a separate function.**
  `Detect`'s other callers mean one folder: `xf search` and the picker list roots, and `xf lsp` is given its root by the editor.
- **`xf web`, `xf app` and `xf scratch` open the project they are started in**, where a subfolder used to open the picker or a scratch of its own.
  `xf web <folder>` still opens that folder as a plain one (ADR 0054), since it was named.
- **`xf init` finds the project the same way**, and saves to the root it found: it names the project, and at a terminal asks before it writes (ADR 0056).
