# xf web

```bash
xf web
```

opens the project in your browser: actions, a target section, run, SQL with its columns and lineage, the log with its jobs and history, and overlays (`R`, `T`, `I`, `C`, `e`, `?`).
Press `?` for every key; with `vimMode` on, the SQL pane has read-only vim navigation.
`cmd+p` (`ctrl+p` on Linux and Windows) finds a file, and `#` typed in it an action; pressed again in the open palette it moves down the list, as in VS Code ([why](adr/0014-xf-web-cmd-p-finds-files.md)), but in an app window on Linux and Windows, where ctrl+p moves up and ctrl+n down.
`/` searches the focused pane as in vim (the SQL, zoomed or not, the columns or the source), so off a Mac ctrl+p moves up only in a box other than the palette and in an editor's completions ([why](adr/0005-xf-web-finds-actions-with-cmd-p.md)). ctrl+n moves down on a Mac, but on Linux and Windows a browser tab never gets it: the browser opens a new window instead, and the arrows move.
An app window does get it (below).
And `tab` (`shift+tab` back) goes round pane 2's `sql`, `columns` and `lineage` tabs, and `errors` when there are any, while one of them has focus, in place of `S` ([why](adr/0009-xf-web-switches-sql-and-columns-with-tab.md)); `O` shows the `lineage` tab, and again goes back to the SQL ([why](adr/0022-xf-web-pane-2-has-a-target-section.md)).
The log pane's tabs (log, jobs, history and the terminal) go round with `⌥⌘→` (`⌥⌘←` back; `ctrl+alt+→/←` on Linux and Windows), from inside the terminal too, where `tab` is the shell's ([why](adr/0023-xf-web-log-pane-tabs-go-round-with-cmd-option-arrows.md)).
`⌘j` (`ctrl+j` on Linux and Windows) shows and hides that pane, on the tab it showed last; `` ctrl+` `` (on a Mac too, where macOS keeps `` ⌘` `` for its next window) shows the terminal tab and gives it the keys, and again hides the pane ([why](adr/0039-xf-web-cmd-j-toggles-the-bottom-panel.md)).
Set `panelPosition` to `right` in Settings (or use *View: move panel / terminal to right* in the palette, or the dock button in the panel's title bar) to dock that panel — log, jobs, history, preview and terminal, and the Checks page's and settings' terminal — on the right-hand side instead of the bottom.
`` ctrl+shift+` `` (or the `+` beside the terminal's tab, or `>` *Terminal: new terminal*) opens another shell in a tab of its own, named after the command running in it (or the shell, such as `zsh`, at its prompt) and numbered by its place where two share a name (`zsh 1`, `dbt`, `zsh 3`), and `⌥⌘→/←` (or *Terminal: next terminal* / *Terminal: previous terminal*) goes through each in turn; `alt+w` in it (`⌥w` on a Mac, where `⌘w` closes the browser's tab), `×` on the one shown or *Terminal: close terminal* stops it, and closing the last hides the pane, leaving a new shell for next time. Each shell lives on in xf web, so a reload or another window shows the same ones.
In the terminal, `⌘`+click (`ctrl`+click on Linux and Windows) opens a link, such as the sign-in page `gcloud auth login` prints, in your browser. `⌘c` copies what is selected on a Mac; elsewhere `ctrl+c` does, and interrupts when nothing is selected, and `ctrl+shift+c` and `ctrl+shift+v` copy and paste. While a program has the mouse, hold `⌥` (`shift` on Linux and Windows) to select.
On the Checks page (`I`, `C`), `` ctrl+` `` shows the same shells under the report, with the keys, and again hides them; `⌘j` (`ctrl+j`) hides and shows them too, and `⌘z` (`alt+z`), `` ctrl+shift+` ``, `alt+w` and `⌥⌘→/←` zoom, open, close and go round them there as in the log pane. A click on the report gives its keys back, and the terminal stays shown for the next time the page opens.
The settings page (`ctrl+,`) of an open project has it too, under the settings, with the same keys.
`cmd+shift+p` (`ctrl+shift+p` elsewhere) opens the command palette on Checks' own commands (pop out, dock back, switch between Column impact and Query cost, recheck, copy Markdown, compare branch, toggle Dataform API / prod-only mode, terminal and panel position, theme, settings, and closing).
To keep Column impact or Query cost side by side with the project, drag the Checks top bar or either tab out of the window (or click `↗ pop out`, or run `>` *Checks: pop out in new window* / *Check: open query cost in new window* / *Check: open column impact in new window*): the report moves into a separate browser window while the original window returns to your project. In a popped-out Checks window, `ctrl+q` closes only that window (never the project in the other window), and `↙ dock` (or *Checks: dock back to project*) moves it back into the project window.
And `c` goes round pane 2's `sql`, `columns` and `lineage` tabs from any pane but the source and the file tree, and gives that section the keys, so `j`/`k` move through the columns (or the lineage); it doesn't compile: `cmd+s` (`ctrl+s` on Linux and Windows) does, from anywhere, saving the source pane first ([why](adr/0017-xf-web-shows-columns-with-c.md)).
And `ctrl+,` (on a Mac too, where `cmd+,` is the browser's) opens and closes the settings page from anywhere, the editors included, in place of `,`.
In a dbt project on Databricks, `K` checks the selected model on its SQL warehouse, which nothing else wakes; scratch queries, the dependency inspector and column impact (`I`) run there when you run them, with no dry run; query cost (`C`) is each changed model's last run, from Query History; and `u` and hover cards open Catalog Explorer ([Databricks](dbt.md#databricks)).
You can click, double-click and scroll as well.
Drag the line between two panes to resize them; a double-click on it gives the pane its own size back, and the sizes are kept in your browser per project.
It takes the same flags as `xf`; outside any project it lists the projects xf has opened before, and typing searches them by name, path or tool; `ctrl+y` copies the full path of the project (or folder) under the cursor, since `y` would type into the search.

xf web listens on 127.0.0.1 only, on a free port (`--port` picks one), and opens the URL it prints (`--no-open` just prints it).
`--app`, or `webBrowser` set to `app` in your user config, opens it in an app window of Chrome, Edge or Chromium (the first found; in WSL, Windows's own, from `/mnt/c`, unless WSL can't run Windows programs, when xf web says how to fix that and tries a Linux one) instead of a tab: a window with no tabs or address bar, which gets ctrl+n (down in lists), so on Linux and Windows ctrl+n moves there as it does on a Mac.
`webBrowser` can name the browser instead, by path or name (`msedge`, `/Applications/Chromium.app`); with none found, or when the browser won't start, xf web says so and opens a tab.
A link the app window opens (a merge request, a pipeline, a BigQuery job) goes to the system's browser, which Chrome gives to the profile it used last, opening a new window when that profile has none; set `webBrowserProfile` to a profile directory (`Profile 1`; chrome://version names it, at the end of *Profile Path*) and the app window opens in that profile, and its links open as tabs of that profile's window.
It answers only its own page: a request must name 127.0.0.1 or localhost, and the browser's `Origin` and `Sec-Fetch-Site` headers must say it came from xf web's page, or that you opened it, so another site can't drive it.
There is no token on this machine, so a reload, a restart on the same `--port`, and several xf webs at once all keep working.
Runs belong to xf web, not to a tab: a run carries on when you close the tab, every open tab shows it, and reloading picks it up again.
Each tab has its own selection.
`esc` in pane 2 (once a zoomed pane is unzoomed) asks to close the project, and `y` (or `enter`) closes it, cancelling any local run, and every open tab goes back to the list of projects, where you can open another; any other key stays.
`q` and `ctrl+c` don't close it.
The Scratch view, the settings page and the Checks page ask the same way before going back, and their × or ← in the top bar goes at once.
Closing any overlay or page (the palette, whether its pick ran or not, help, the Scratch view, the settings) gives the keys back to the source pane (in vim's normal mode with `vimMode` on, else ready to type), unless what ran gave them to the file tree, Search or the log.
In the lineage tab `enter` does nothing; a double-click jumps.
To open one xf hasn't opened before, type its path in the list's search (`~/…` or `/…`): the folders it completes to are listed (tab completes, or tap a folder to go into it), each one that is the root of a Dataform or dbt project labelled with its tool, and enter opens it.
Enter on a folder that is no project finds the projects in it instead, as `xf search` does (the list's *find the projects in a folder* link starts at `~/`, and so does the button when xf knows no projects yet): they list as the search finds them, each ticked unless xf lists it already; `space` (or a click) ticks and unticks one, `ctrl+a` ticks all or none, and enter (or *Add*) adds the ticked ones to the list, not opened yet, marked new.
`esc` stops a search still going, keeping what it found, and again goes back to the folder.
Started outside any project with none opened yet, xf web starts on that list, with two choices: *From Google Cloud*, below, and *From a folder*, to find the projects already on your computer.

*From Google Cloud* (`ctrl+g` in the list of projects, at any time) opens a Dataform repository you use in the Google Cloud console.
It first shows the setup steps left that it needs: Git, the Google Cloud CLI and a Google sign-in.
Then type or accept the Google Cloud project, and it lists the project's Dataform repositories, for which your account needs `dataform.repositories.list` (in *Dataform Viewer*).
Pick one, check the folder it will be saved to (`~/repos/<name>`, or type another), and *Download and open*.
xf web downloads it with `git clone` and the Git sign-in your computer has, and checks out the branch Dataform reads, or the default one, saying so, when the Git repository doesn't have it.
If the Git host refuses, it says how to sign in to that one, over HTTPS or SSH, then *Try again*.
A folder that exists is never written to, and a download that fails or is cancelled is removed; if that can't be done, the page says where it is.
A repository already among xf's projects opens from where it is, and one that isn't connected to Git can't be downloaded: the page links to it in the console.
When the project has compiled, xf web asks once where its prod is, suggesting the repository's release configurations.
It works only in a browser on the computer xf web runs on ([why](adr/0058-xf-web-downloads-a-repository-from-google-cloud.md)).

`xf web <folder>` opens a folder that is no project, to edit its files: the file tree, editor, search, source control and terminal, with no actions, and pane 2 only beside a Markdown file.
`xf web <file>` opens the file in the Dataform or dbt project it is in, or else in its folder.
In the list of projects, type the folder's path and pick its `folder` row (`↓` then enter); it is then listed with the projects.
`xf app` takes a folder or a file too.
Your home folder and a whole disk can't be opened, and a folder of more than 20,000 files shows changes made outside xf when you come back to the window, not as they happen ([why](adr/0054-xf-web-opens-plain-folders.md)).

To reach xf web from another device on your tailnet, proxy to it with `tailscale serve` and pass the Tailscale name to `--allow-host`: the URL xf web prints then carries a token, which every request needs, from this machine too.
A request a proxy forwarded without `--allow-host` (one with `X-Forwarded-For` or `Forwarded`) is turned away. ctrl+c in the terminal, or in the list of projects, stops xf web.
So does closing every browser window: once the last one has been closed for 45 seconds, xf web (and `xf scratch`) stops by itself, and opening the URL again before then carries on (a reload is back well within that).
A run going holds it off, and so does a command running in the terminal tab (an agent such as `claude` at its prompt counts); the 45 seconds start when it ends.
So an xf web can go on with no window.
The list of projects shows those under *Still running with no window*, with what each waits for, when its window closed and when its command last printed something: *Open* shows one again, on that terminal, and *Stop…* ends it and what runs in it, once confirmed.
With the keys, `ctrl+o` goes to them, `enter` opens (`shift+enter` in a new tab) and `del` stops.
A project's status line counts them (*2 left running*); a click there opens the list ([why](adr/0052-xf-web-lists-the-xf-webs-left-running.md)).
One started with `--allow-host` isn't listed, nor is one started by an xf from before this list.
The terminal says when it is counting down and when it stops.
Set `webAutoExitSeconds` in your user config, or `--web-auto-exit-seconds`, to change the wait; `0` turns it off.
With `--allow-host` it is off unless one of those sets it, as a phone's browser drops the page's stream when you switch apps.
`o` opens a file in the editor connected through `xf lsp`, or else with your editor setting.
A terminal editor (such as `nvim` from `$EDITOR`) can't open from a browser, so `o` then lets you pick one with a window (VS Code, Cursor, Zed and so on, or any command) and saves it to your config, or to the project's `.xf/config.json` if you choose; `>` *Open: choose the editor o uses* changes it at any time.

**Back to xf web from Raycast (Mac).**
An app window is a Chrome window, not an app, so Raycast's search doesn't list it.
The Mac app (`xf app install`, below) is an app, so Raycast lists it with nothing to set up; the script command here is for a Chrome `--app` window.
[`scripts/raycast/xf.sh`](../scripts/raycast/xf.sh) is a Raycast script command that does: typing `xf` in Raycast brings the xf web window you used last to the front (the project list or a project, skipping windows whose xf web has stopped), or starts `xf web --app` when none is open.
To set it up:

1. Copy it into a folder of Raycast scripts and make it executable (`chmod +x xf.sh`).
   In Raycast, Settings → Extensions → **+** → *Add Script Directory* adds that folder.
2. Run `xf` in Raycast once and click **Allow** when macOS asks whether Raycast may control Google Chrome.
   If it doesn't ask, turn on Google Chrome under Raycast in System Settings → Privacy & Security → Automation; if Raycast isn't listed there, `tccutil reset AppleEvents com.raycast.macos` makes macOS ask again.
3. Optionally, give the `xf` command a hotkey in Raycast's settings.

It looks only at Google Chrome's windows, which is what `--app` opens when Chrome is installed (it tries Chrome before Edge and Chromium).
Raycast runs scripts with a bare `PATH`, so the script takes your login shell's (zsh) before starting xf web; without it, xf web can't find `dataform`.
Asking the shell can take a second or more, so it keeps that `PATH` in `~/Library/Caches/xf-raycast.path`, starts xf web with it, and asks the shell again afterwards: a change to your `PATH` reaches xf web from the next start on.
It logs what it saw and did to `~/Library/Logs/xf-raycast.log`.
To keep two xf builds apart (a release and a nightly, say), set `bins=` at the top of the script, or give a second script command `XF_BINS=~/go/bin/xf exec "$(dirname "$0")/xf.sh"`: each then brings forward only windows whose xf web runs one of its binaries, and starts the first of them that exists.

**xf as a Mac app (`xf app`).**
`xf app` opens xf web in an app of its own: native windows (WebKit, as in Safari) with xf's icon in the Dock and ⌘Tab, a menu bar, and the Window menu listing each window.
`xf app install` writes `xf.app` in `~/Applications` (`--dir` for another folder), so Spotlight, Launchpad and Raycast list it; while it runs, right-click its Dock icon and choose *Options → Keep in Dock* to start it from there.
The app starts xf web itself, on a free port, in your home folder (so on the list of projects), with your login shell's environment, so it finds `dataform`, `dbt`, `git` and `gcloud` as your terminal does; what xf web would print goes to `~/.local/state/xf/app.log`.
It holds a copy of the `xf` that installed it, and when that `xf` changes (`brew upgrade`, `xf update`, a new build at the same path) the app takes the new one the next time it starts; `xf app uninstall` removes it.

- `⌘N` opens another window on the page the app started on (the list of projects, from the Dock), `⌘W` closes one, `⌘Q` quits, `⌘=` / `⌘-` / `⌘0` zoom every window (kept for the next start), and `⌘R` reloads.
  `⌘F` (or `ctrl+f` outside inputs and the terminal, and inside editors when `vimMode` is off) opens the floating find bar to search and highlight across the entire window (editors, results, settings, previews), with `⌘G` / `⇧⌘G` for next/previous match and `⌘E` for Use Selection for Find (also under **Edit → Find**).
  A project or Scratch opened "in a new tab" opens in a new window.
  That window, and a popped-out Scratch, Checks or Dependency graph, matches the one it came from: the same size, and full screen if that is. Drag a tab or top bar out and drop it outside the window for a smaller one there.
- **File → Open…** (`⌘O`) opens a folder or files: a Dataform or dbt project, a plain folder, or a file in the project it is in.
  **File → Open Recent** lists the 10 projects and folders you opened last.
  Either shows the window already on that project if there is one; else the list of projects, if you are on it, goes to the project, and from a project a new window opens.
- In Finder, right-click a text or code file and choose *Open With → xf*, or drop files or a folder on xf's Dock icon.
  A file opens in its Dataform or dbt project, or else in its folder, in the window already on that project if there is one.
  xf doesn't make itself the default app for any file another app opens.
  A file with no extension (`justfile`, `LICENSE`) may not list xf: choose *Other…* there.
- **xf → Check for Updates…** in the menu bar (or **Settings → Overview**, or `>` *xf: check for updates*) checks GitHub for a newer release, updates the underlying `xf` binary (release archive, Homebrew, or `go install`) and refreshes `xf.app`, then offers **Restart now** to relaunch onto the new version (confirming first if anything is unsaved or running).
- Closing a window, or quitting, with an unsaved file or setting asks first, as a browser's tab does.
- Links to other sites (a merge request, a pipeline, a BigQuery job) open in your browser, and an exported CSV goes to Downloads.
- Closing every window stops xf web after 45 seconds, as in a browser; until then, clicking xf in the Dock opens a window again.
- `xf app` from a terminal does the same for the project there (or `--dir`); it takes `xf web`'s project and setting flags and `--port`, but not `--no-open`, `--app` or `--allow-host`.

xf web's own tab and `--app` window keep working beside it: the app is one more way to open the page.

**Or as an installed Chrome app.**
Chrome can install the page as an app of its own, `xf.app`, with xf's icon, in the Dock, ⌘Tab, Spotlight and Raycast.
Chrome's menu, **Cast, save and share → Install page as app** (or the install icon in the address bar), does it.
The app is only a window onto `http://127.0.0.1:<port>` and cannot start xf web, so it needs two things:

1. **A fixed port.**
   An install belongs to one address, and xf web otherwise picks a free port each run, so run it with `--port 7777` (the page you install from must be that address).
2. **An xf web that is already running.**
   [`scripts/launchd/xf-web-agent.sh`](../scripts/launchd/xf-web-agent.sh) installs a launchd agent that keeps `xf web --port 7777 --no-open` running from your login, and starts it again if it stops:

```bash
scripts/launchd/xf-web-agent.sh install        # or: install 8080 for another port
```

Then open `http://127.0.0.1:7777` in Chrome and install the page.
From then on, opening `xf` anywhere starts at once, with nothing to launch first.
The agent turns the 45s auto-exit off (`--web-auto-exit-seconds 0`), takes your login shell's `PATH` so xf web finds `dataform`, `gcloud` and `dbt`, starts in your home folder (so it opens on the list of projects), and logs to `~/Library/Logs/xf-web.log`.
`print` shows the plist without installing it and `uninstall` stops and removes the agent.
`just install` restarts the agent on the new binary (by hand: `scripts/launchd/xf-web-agent.sh restart`; after a new build `launchctl kickstart` has macOS kill the first launch, as launchd pins the agent to the binary it loaded); re-run `install` if the path of `xf` changed.
With the agent installed, a Raycast `xf` script command and the installed app both show up as `xf`; keep one of them (the app brings its own window forward, the script finds a Chrome `--app` window).

**Browser windows (xf web only).**
With xf web open in more than one tab or window of a browser, the status line counts them (`⧉ 2 windows`).
A click on the count, or `>` *View: browser windows*, lists them, oldest first, each with what it shows (an action, the Scratch view, the projects); `enter` or a window's number brings that one forward.
Browsers seldom let a page bring another tab forward, so when yours refuses, that tab's title flashes `●` until you look at it, and the page you asked from says so.
The windows find each other inside the browser alone: xf web knows nothing of what each one shows, and the windows of another browser or another device aren't counted.

**Compile errors (xf web only).**
When a compile fails, the errors take the compiled SQL's place in pane 2, in an `errors` tab beside `sql (stale)` (the last good compile's) and `columns`; the page doesn't cover your work with an overlay.
They are grouped as syntax / root errors (open: they usually cause the rest), unresolved references and missing dependencies, with the code a syntax error quotes, the file and line, how long the failed compile took and the binary that ran it.
`e` focuses the tab, `j`/`k` move, `enter` opens a group or takes the source pane to the error's line with the editor's keys (`ctrl+o` comes back), `y` copies the errors and `tab` goes on to the stale SQL and the columns.
The tab goes once the project compiles.
With no compile errors, `e` shows the dry run errors as before.
It shows compile warnings too, which the status line counts (`⚠ 1 warning`) but which block nothing: a property graph's `graph.yaml` that a clean compile has no graph from, as Dataform CLIs before 3.0.65 compile one without an error.
The language server puts the same warning on the file's first line.

**Setting a computer up (xf web only).**
A Dataform project opens before its tools are installed, so you can read and edit its files, search them and use the terminal.
While something is missing, a list over the panes has the steps in order: Git, the Google Cloud CLI, the Google sign-in, Node.js and the Dataform CLI, each with what it is for, its command, and whether it is done, to do, or waiting for an earlier one.
**run in terminal** types that step's command into the log pane's terminal tab and runs it; nothing runs until you press it, and one step runs at a time, whichever project you press it in.
**copy** copies it, which is all there is where there is no terminal tab, on Windows.
A step with no one-line install for your computer, such as on a Mac without Homebrew, links to the official installer instead.
Over SSH, on a Linux without a display, or with `--allow-host`, the sign-in's command is the one that prints a link to open.
Once the command ends, xf web looks again, as it does when you come back to its window, and finds tools installed since it started.
A step that failed stays to do, with its output in the terminal.
The project compiles as soon as the Dataform CLI is there, and the list goes after the last step; `✕` hides it before that, and **Setup: finish setting up** in the command palette shows it again.
A sign-in that has expired shows in a banner instead, with the same **run in terminal** button.
In the terminal, `xf doctor` makes these checks and more.
See [ADR 0057](adr/0057-xf-web-lists-the-setup-steps.md).

**What a compile adds to the names (xf web only).**
Pane 2 has a **target** section between the actions and the SQL, open until you fold it with its caret (kept per project in your browser).
In a Dataform project it has the table prefix, schema suffix and database suffix Dataform adds to the name of every table, dataset and GCP project it builds, joined with an underscore: a schema suffix `ashish` builds `xf_example` into `xf_example_ashish`.
They are the settings `tablePrefix`, `schemaSuffix` and `databaseSuffix` (`--table-prefix`, `--schema-suffix`, `--database-suffix`), which xf passes to `dataform compile`, to `dataform run` and to the Dataform API's compile of an API run, so a run builds the tables the SQL names; unset, `workflow_settings.yaml`'s `namePrefix`, `datasetSuffix` and `projectSuffix` apply, as in any compile.
Type in a field and press `enter` (or leave it): the value is saved, and the project reopens to compile with it, keeping the action you were on; `esc` puts the field back, and an emptied field takes the key out.
The section saves to the file that already sets them, else to `.xf/config.json`, which the whole team shares once committed; to keep them in your own config, for every project, set them on the settings page's Global tab.
In a dbt project the section lists the targets of the profile in `profiles.yml` (`$DBT_PROFILES_DIR`'s, the project's or `~/.dbt`'s), with the project and dataset each builds into: picking one sets `dbtTarget` and reopens the project, and picking the profile's default takes the key out. dbt has no prefix or suffix of its own; its target names the datasets.
The settings page edits the same keys.
See [ADR 0022](adr/0022-xf-web-pane-2-has-a-target-section.md).

**The actions' right-click menu (xf web only).**
A right-click on an action in the Actions pane, or on a line of its details, selects it and shows a menu: open its table in BigQuery (`u`), its file in your editor (`o`) or on GitHub/GitLab (or Remote), its dependency graph (`M`), a new scratch query from it (`s`), and copy its full name (`y`), model name, compiled SQL or path (`Y`).
On a line of the details it copies that line's value too, such as the partition column or a failed dry run's error, and on selected text the selection.
In a file's declarations table the menu has Go to Line and Preview in Scratch as well.
It has no Run, as `r` runs every action the pane lists.
Shift+right-click gives the browser's own menu.

**A file's declarations (xf web only).**
A file that declares only external tables, two or more (a `sources.js` of `declare()`s, a dbt `sources.yml`), lists them in a table in the Actions pane, in the order the file names them, with when the selected one's table was last updated (only the selected declaration is looked up; a row keeps what an earlier selection found).
Moving the source pane's cursor onto a name selects its row; a click on a row puts the cursor on its name, and `j`/`k` move through the rows without moving the cursor.
Any declaration or source shows its table's columns, from BigQuery, in pane 2's columns tab and opens on it; a declared view opens on its SQL instead, as BigQuery has it.
A name a loop builds has no line to go to, so its row comes last, dim.
The box above the rows filters them, the caret folds the table away (kept in your browser), and the row under the mouse has buttons to copy its name, open it in the BigQuery console, and preview it: a `SELECT * … LIMIT 100` in a new scratch, which waits for you to run it.
See [ADR 0015](adr/0015-xf-web-lists-a-files-declarations-in-a-table.md).

**Scratch queries (xf web only).**
`s` on a model makes a scratch query from it: its compiled SQL, or a `SELECT` of the columns of the table it built (one to a line; the table must exist).
The scratch is a file, `.xf/tmp/scratch_<id>.sql`, whose first line says the model, project and location it runs in; `.xf/tmp/` ignores itself in git.
Right-click any scratch in the sidebar list or any scratch tab to edit its optional description and group tag (*Edit details…*), toggle deletion protection (*Protect* / *Unprotect*), or delete it (tabs also offer *Close* and *Close Others*; `>` has *Scratch: edit details* and *Scratch: protect/unprotect*).
Scratches have no description, tag, or protection by default; user-set metadata is kept in `meta.json` beside the scratches (`.xf/tmp/meta.json`, or in xf's user config folder for standalone `xf scratch`) and removed when cleared or when the scratch is deleted.
A description replaces the scratch's label in the sidebar and tab bar, a protected scratch shows a lock icon and refuses deletion (while staying editable) until unprotected, and once any scratch is tagged or protected a compact filter bar appears at the top of the sidebar to filter by group tag, untagged, or protected scratches.
`>` *Scratch: go to last query* goes back to the scratch you last had open (else the one edited last), with the keys in its editor.
The Scratch view lists your scratches beside a vim-keyed SQL editor (`ctrl+w` leaves it; `:w` saves, and it saves as you type).
A new scratch opens with the keys in its editor; outside the editor `↑`/`↓` go through the list.
Multiple scratch queries can stay open side by side in tabs above the editor, each with its own SQL, cursor and undo history, dry run, target project/location, query run, results, filters and sort, and queries can run in parallel across tabs (a background tab's spinner, checkmark or error shows in the tab bar).
Click `+` (or `⌥t` / `alt+t`, `t` outside the editor, or `:tabnew`) to open a new empty tab, click a scratch in the sidebar to open it in a tab (or focus it if already open), switch tabs with `⌥⌘←`/`⌥⌘→` (`ctrl+alt+←`/`→` off a Mac; `[`/`]` or `1`–`9` outside the editor; `<leader>[`/`<leader>]`, `:bn`/`:bp` in vim), and close a tab with `×`, middle-click, `⌥w` (`alt+w`), `x`, `<leader>x` or `:bd` (closing a tab with a running query asks before cancelling it; closing the last tab opens a fresh empty draft).
`ctrl+q` goes back to the project at once (it saves first), from the editor too; `esc` leaves nothing, so vim's normal mode keeps it.
A click on the project's name in the top bar goes back too.
To keep Scratch side by side with the project, drag a Scratch tab or the Scratch top bar out of the window (or click `↗ pop out`, or run `>` *Scratch: pop out in new window* / *Scratch: move tab to new window* / *Scratch: open in new window*): the Scratch tabs (including unsaved text, results, and in-flight runs) move into a separate browser window while the original window returns to your project.
In a popped-out Scratch window, `ctrl+q` closes only that window (never the project in the other window), and `↙ dock` moves its tabs back into the project window.
Its other ctrl keys are vim's (`ctrl+v` selects a block, `ctrl+d` scrolls half a page), not the browser's or a Mac's emacs keys, and yanks, deletes and pastes share the system clipboard, as with vim's `clipboard=unnamedplus` (local browsers read it directly through `xf web` without a browser permission prompt; remote `--allow-host` sessions use the browser's clipboard where allowed).
`cmd+enter` (`ctrl+enter` elsewhere) runs the selection, or the whole file (not a `ctrl+v` block), as a real BigQuery job labelled `xf-scratch`, billed to the project in the first line (else your credentials' quota project).
`cmd+shift+p` (`ctrl+shift+p` elsewhere) opens the palette on Scratch's own commands, from the editor too: run or cancel, a new or deleted scratch, its project or location, *Format*, refreshing what is known of tables, the recent results, the result's CSV, its job in BigQuery, clearing filters or sort, copying a cell or row, the scratch list and results, the theme, the settings, switching project and going back.
Cancelled, it gives the keys back to where they were.

While you edit, a dry run shows what the query would scan.
It turns amber at 20 GiB and red at 50 GiB, where running asks first; any statement that isn't a `SELECT` (DML, DDL, scripts) asks too, and so does one BigQuery can't size.
When the dry run fails, so the size isn't known, running dry runs it again and asks if that fails too; a lone `SELECT` BigQuery rejects (a typo, a table that isn't there) runs without asking, to show its error, as it scans nothing.
Set `scratchWarnGB` and `scratchConfirmGB` in `.xf/config.json` to change the sizes.
Results page in from BigQuery 500 rows at a time as you scroll; INT64, NUMERIC and BIGNUMERIC keep every digit, TIMESTAMPs show microseconds, and nested values show as the BigQuery console shows them: a STRUCT column as a column per field (`EVENT.ID`, `EVENT.AT`), and an array's elements as lines down its row, the row's other columns on its first line.
JSON, RANGE, GEOGRAPHY, INTERVAL and BYTES have their own cells; click any cell for its column's whole value as a tree.
A script shows its statements; pick one to see its rows.
The `SQL` tab beside `result` shows the SQL the job ran (the selection, when a selection ran), read only, to search and copy from with vim's keys.
`cmd+j` hides the results and gives the keys back to the editor, in normal mode.
`ctrl+c` cancels a running job, `export CSV` streams every row of the result, and the `job` link opens it in the BigQuery console.
Results are never written to disk.

**Recent results.** xf keeps the last 5 runs that returned rows, across your scratches, so you can go back to them: opening a scratch shows its latest one, and `h` (or `◷ recent` in the toolbar) lists all 5, newest first; `j`/`k` and `enter`, or a number, opens one, with its filters, sorts, search of all rows and CSV export as after a run.
What is kept is each run's BigQuery job (its id, the SQL that ran, when, and how many rows), in `runs.json` beside the scratches (`.xf/tmp/runs.json`, or `tmp/runs.json` in xf's user config folder for `xf scratch` outside a project); the rows are read again from BigQuery, which keeps a query's result for about 24 hours and doesn't bill reading it.
After that the result is gone, and the list marks it `expired`: run the query again.
Deleting a scratch forgets its runs.

**More in the Scratch view.**
Every column of the results has a filter box: type `uk` under `country` to keep the loaded rows whose country holds it (any case; several boxes combine, and nested values match their JSON).
A banner says how many of the loaded rows match.
While only some of the rows are loaded, a pause in typing searches every row in BigQuery, over the temporary table that holds the result (`enter` in a filter searches at once); above the same 20/50 GiB sizes it waits for `search all N rows` and asks first, and its bytes billed show.
Click a column's name to sort it (ascending, descending, off; NULLs first, as BigQuery orders): the loaded rows sort at once, keeping INT64 and NUMERIC exact, and `sort all N rows` has BigQuery order every row, together with any filters, in the same query.
BigQuery can't order STRUCT, ARRAY, JSON, GEOGRAPHY, INTERVAL or RANGE columns, so those don't sort.
In the editor, table and column names complete as you type (`ctrl+space` asks): the project's own models first, then datasets and tables from BigQuery as you type `project.` or `dataset.`, and columns of the tables the query reads, alias-aware (`o.` lists `orders`' columns).
A column several of those tables have is offered once, in the first table's spelling, with how many tables have it and their types (`INTEGER/STRING · 3 tables`); its info lists them.
Every other word in the editor completes too, so a CTE's columns and aliases do once they are written; table names complete after `FROM` and `JOIN`, and in statements that name a table, such as `DROP TABLE`, `TRUNCATE TABLE`, `ALTER TABLE`, `INSERT INTO`, `UPDATE`, `DELETE` and `MERGE INTO … USING`; after `FROM` or `JOIN` the statement's CTEs come first.
After a table or a subquery in `FROM` or `JOIN`, `PIVOT` and `UNPIVOT` complete as a snippet (`PIVOT(SUM(value_column) FOR column IN (values))`); in `PIVOT(` only aggregates are offered, their signature shows above as you type, and the columns a `PIVOT` or `UNPIVOT` makes complete in the rest of the statement, named as BigQuery names them (`'Q1'` gives `Q1`, `SUM(sales) AS total` with it `total_Q1`).
The same goes for a `.sqlx` file's SQL in the source pane.
When BigQuery names a place in an error (`[2:29]`), from the dry run or a run, that spot is underlined in the editor and its line tinted, with the message at the end of the line, as Error Lens shows it.
Hover a table name for its description, columns, partitioning, size and when it changed, with the model's own description. xf keeps what BigQuery says for 5 minutes, and forgets it when a scratch runs a CREATE, ALTER or DROP; `↻` or `:refresh` forgets it at once.
The project and location a scratch runs in sit in its toolbar, and change the first line of the file.

`xf scratch` opens xf web on a new empty scratch (its file is made when you first type).
In a project it works as above (pass `--warehouse bigquery|databricks` to open a standalone scratch instead).
Outside any project, `xf web`'s project picker (and the `⇄ projects` switcher) has a **Scratch** button (`ctrl+s`) that lets you choose **BigQuery** or **Databricks**; bare `xf scratch` outside a project opens directly on that chooser, while `--warehouse` (or `--project`/`--location` for BigQuery, `--databricks-profile`/`--databricks-warehouse` for Databricks) jumps straight in.
BigQuery scratches live in `tmp` in xf's user config folder (`~/.config/xf`, or `%AppData%\xf` on Windows) and Databricks scratches in `tmp/databricks` (with standalone Databricks profile and SQL warehouse picks saved in `tmp/databricks/connection.json`, leaving dbt projects' `profiles.yml` untouched).
Inside a standalone scratch, the top bar lets you switch directly between BigQuery and Databricks, open `⇄ projects`, or press `ctrl+q` to close the scratch session and return to the picker.

**The dependency inspector (xf web only).**
To follow one key (an order id, a date) through every table a model reads, and find where its rows go missing or wrong, `>` *Dependency inspector* in the palette opens a page on the selected model, as the Dataform Tools extension's Dependency Inspector does, for dbt projects too.
It lists the model and what it reads, then what that reads, to the depth set at the top (3 at first, up to 20), leaving out assertions and tests; a model with no table of its own (a dbt ephemeral model, an operation with no output) gets no row, but what it reads does.
Type a filter (`order_id = 'A1'`) and every row's query is `SELECT * FROM <table> WHERE <filter>`; untick *apply to all* to give each row its own.
Each row dry runs (its button, or `enter` in its filter box) and runs, and *Dry run all* and *Run all* do the ticked rows.
*Run all* always dry runs them first and asks, with what they scan and cost, marking any with no filter as a full scan; a single row with no filter asks too.
At most 4 queries run at once, labelled `xf-inspector` and billed to the Dataform project's `defaultProject`, else your credentials' quota project; `ctrl+c` cancels them.
They are xf web's, so leaving the page or reloading leaves them running.
The box beside the tabs searches the tables by name or table, showing only those that have it in the rows and fading the rest in the graph; the header's tick then ticks only those (`esc` in the box clears it); *ticked only* beside it shows just the ticked rows.
*+ add table* adds any other table of the project, picked as the palette picks an action, as a row marked `+` (and a node right of the model); it is kept with the model's page and its presets, and *remove* takes it off.
Pasting a filter (a list of ids from a spreadsheet, say) tidies its spaces and tabs outside quotes, and so does leaving the global box; the global box wraps a long filter over up to five lines, and `shift+enter` in a filter box starts a new line.
Above the result, the selected row's query shows highlighted as you type its filter, with its dry run's error in full when it fails.
The result's ‹ › (or `⌥⌘←/→`, `ctrl+alt+←/→` off a Mac) go round the results of the rows that have run.
`z` zooms the section you last clicked (the rows or graph, the result, the schema) to fill the page; `z` or `esc` puts the rest back.
Click a row (or a table in the `graph` tab, which `tab` shows) to see its result below, in the Scratch view's grid with its column filters; a row also opens its table's schema at the side, its query in a new scratch, its table in BigQuery or its file, and copies its query.
With defer to prod on, an upstream row reads what its dry run would, prod's table when it isn't built in dev, and says `→ prod`; the model itself is always read from dev.
What you typed and each row's last job are kept with the project's session, so the page comes back as you left it, reading its results again from BigQuery's copy of them (kept about a day).
*Save* keeps the filters as a preset of the model, with the description beside them; *Save as new* adds another, and the preset menu loads or deletes one.
Opening a model loads its latest.
Leaving the page keeps it as it was, its search, dry runs and results too, until xf web quits or the tab closes: the palette's *Dependency inspector: go back to …* returns to it, a reload opens it again, and each model the page showed keeps its own.
Presets are yours, not your team's: they are in `.xf/inspector/filters.json` at the main checkout's git root, which git ignores, shared by every worktree of the repository, and keyed by each action's name before dev settings, so a schema suffix, a table prefix or a dbt target doesn't lose them.
`ctrl+q` goes back.
See [ADR 0033](adr/0033-xf-web-inspects-a-models-upstream-tables.md).

**The dependency graph (xf web only).**
`M` (from any pane but the source and the tree), or `>` *Dependency graph* in the palette, opens a page that draws the selected action with what it reads and what reads it, as the Dataform Tools extension's dependency graph does, for dbt projects too; *Dependency graph: the whole project* draws every action.
Each action sits in a column right of everything it reads, coloured by its dataset (*hide datasets* turns the colours off); a declaration or source is dashed, and a target no action defines dotted.
The boxes are as wide as the longest name in the view needs, so names show whole; one past about 70 characters is cut, and shows in full on hover and in the line below.
Clicking an action (or `space`) adds what it reads and what reads it; `.` shows it alone with its neighbours, `H` and `L` everything upstream or downstream of it, `W` the whole project, and the tag picker the actions with a tag and what they read.
`backspace` (or *‹ back*) goes back to the view before, and the trail beside the title lists the views you came through, each a click away; showing the view already shown adds nothing to it.
Assertions and dbt tests are hidden at first: a path that runs through one is drawn dashed, naming it on hover; `a` (or the tick) shows them.
`hjkl` or the arrows move the selection, down a column or to the joined action in the next; `/` (or `⌘p`, `ctrl+p` off a Mac) finds any action as the palette's `#` does, its words in any order and `$kind` for one kind, and `enter` shows it; an assertion found while they are hidden shows them.
The selected action's line below opens its file (`enter`, leaving the page), its table in BigQuery (`u`), copies its name (`y`), and shows its columns at the side (`c`) as pane 2's columns tab does: from its dry run with its config's descriptions, so an action not built yet has them, with a box searching names and descriptions and one filtering the type, kept as you select other actions.
Drag to pan, scroll to zoom, `f` fits, `+` and `-` zoom.
The page keeps its view after a compile, and a reload opens it again if it was open; `ctrl+q` goes back.
`cmd+shift+p` (`ctrl+shift+p` elsewhere) opens the command palette on the dependency graph's own commands (pop out, dock back, find an action, expand, focus, upstream/downstream, whole project, assertions, dataset colours, columns, theme, settings, and closing).
To keep the dependency graph side by side with the project, drag its top bar out of the window (or click `↗ pop out`, or run `>` *Dependency graph: pop out in new window* / *Dependency graph: open this action in new window* / *Dependency graph: open whole project in new window*): the graph moves into a separate browser window while the original window returns to your project. In a popped-out dependency graph window, `enter` (or *open file*) opens the selected action in the project window without leaving the graph, `ctrl+q` closes only that window (never the project in the other window), and `↙ dock` (or *Dependency graph: dock back to project*) moves it back into the project window.
See [ADR 0047](adr/0047-xf-web-draws-the-dependency-graph.md).

**Settings (xf web only).**
The gear at the foot of the rail (below), or `ctrl+,`, opens the settings page.
It has two tabs, `o` and `s` switch between them, and it opens on the one it showed last.
The **Overview** is the project info, read-only: a line on top says how things stand (the tool and its version, the Google sign-in, the branch and what it compares with, the editor), an update bar checks for newer `xf` releases (updating in place for release, Homebrew and `go install` builds, with **Restart now** in `xf app`, or showing the CLI command for Scoop and winget; disabled when `--allow-host` is set), then each section lists its labels and values, in two columns on a wide window.
A click on a path copies it, and `r` reads it all again.
Outside a project it is **Tools & sign-in**: the tools xf found and the Google accounts.
The **Settings** are every key xf knows (those of the project's tool), organized into sidebar groups: **Tool** (Dataform, dbt), **Warehouse** (BigQuery — including `usdPerTiB` for BigQuery's price per TiB, applied live to query cost reports — Databricks, Snowflake) and **General** (Git, Editor, Appearance, App, Vim), with what each does. Inside a project, warehouses it doesn't build in are hidden unless a key is set in the file or by a flag, or matched by search.
The **Global** scope edits your user config (`~/.config/xf/config.json`), the **Project** scope the project's `.xf/config.json`, which wins over it, and the **Vim** section the keys of the editor's own vim commands (in your user config: `vimNextHunk` `]g`, `vimPrevHunk` `[g`, `vimUndoHunk` `guh`, `vimStageHunk` `gsh`, `vimNextError` `]e`, `vimPrevError` `[e`, `vimHover` `K`, `vimDefinition` `gd`, `vimReferences` `grr`, `vimMenu` `gm`, `vimBufferPrev` `<leader>[`, `vimBufferNext` `<leader>]`, `vimBuffers` `<leader>b`, `vimBufferDelete` `<leader>x`, `vimFiles` `<leader>f`, `vimFileTree` `<leader>nt`, `vimFormat` (no key unless you set one, e.g. `<leader>=`; see Formatting SQL), and `vimLeader` `<Space>`, which `<leader>` stands for), written as vim writes keys (`]c`, `<C-k>`), no two the same; each key says the value in use and where it comes from (a file, a flag given to xf web, or the default).
A field saves on its own when you press enter, leave it or pick a choice, with the check the file's value gets, and **reset** (`x`) takes the key out of the file.
The keys xf web reads as it goes (`sourceAutosaveMs`, the scratch sizes, `editor`, `theme`, `webTheme`, `webThemeLight`, `webThemeDark`, `webAutoExitSeconds`, `vimMode`, the vim keys) apply at once, in every open tab; the rest apply when the project reopens, which a banner offers (**Reopen now**, `R`).
The CLI and `xf lsp` read the same files, so a change there applies to them the next time they open the project.
Each setting shows its field on the right and, under it, where its value comes from; a field set in no file shows the value in use, dimmed.
A green bar marks a setting the file sets, with its default and **reset**.
**Changed** in the sidebar (`c`) shows only those.
The **JSON** view edits the scope's file as text and completes it as you type (`ctrl+space` asks): the keys the file doesn't set yet, each with what it does and its default, and the values of a key that takes a fixed set or has a default. `.xf/config.json` in the source pane completes the same way.
On the list of projects the gear's Settings edit the Global file alone.
See [ADR 0019](adr/0019-xf-web-settings-page-has-an-overview.md).

**Vim mode (xf web only).** xf web's editors (the source pane, Scratch, the commit message box, the settings' JSON, a difference) have the usual editor keys, as VS Code's, unless `vimMode` is `true` in your user config (Settings, Vim, at the top, or *View: toggle vim mode* in the palette; it applies at once, in every open tab).
Without vim: `esc` closes what is open (the completions, a card, the find panel, extra cursors, a selection) one press at a time, and with nothing open does nothing, as VS Code's: `ctrl+w` leaves the editor; `/` in the source pane opens the find panel, as `cmd+f` does; `cmd+s` (`ctrl+s`) saves, `cmd+z` undoes, and `ctrl+o` and `ctrl+i` still go back and forward through the jump list.
`cmd+option+↑` and `cmd+option+↓` (`ctrl+alt` on Windows and Linux; `ctrl+shift+↑`/`↓` everywhere) add a cursor on the line above the top one or below the bottom one, at the same column, as VS Code's add cursor above and below do, so what you type goes to every line; `esc` leaves one cursor again.
With shift too, `cmd+option+shift` and the arrows (`ctrl+alt+shift` on Windows and Linux) select a block, as VS Code's column select does: the same columns of each line, passing over lines too short to reach them.
What vim's keys and ex commands do has a place in the palette's `>` commands: *Go to: next git change in file* and *previous* (`]g`, `[g`), *Go to: next error in file* and *previous* (`]e`, `[e`), *Go to: file named under the cursor* (`gf`), *Open: link under the cursor in browser* (`gx`), *Go to: the file before* (`ctrl+^`), *Buffers: next buffer*, *previous buffer* and *remove the buffer shown*, and *File: discard unsaved changes* (`:e!`); the source pane's right-click menu has the next and previous change and error too.
With autosave on, the countdown starts at each keystroke rather than on leaving insert mode.
The SQL preview pane's vim cursor, visual selection and vim keys (`h`/`j`/`k`/`l`, `v`, `y`, `*/#`) are also enabled only with `vimMode` on; with it off, the SQL preview uses native text selection, arrow/page scrolling and `/` search. The other panes' `j`/`k` stay either way.
The rest of this page writes the vim keys.
See [ADR 0034](adr/0034-xf-web-editors-have-vim-keys-only-with-vim-mode.md).

**Editing the source (xf web only).**
`E` shows the selected action's file (`.sqlx`, `.js`, or a dbt model's `.sql`) in pane `5`, beside its compiled SQL; on a phone it takes the compiled SQL's place.
`enter` gives it the keys, in the same vim-keyed editor as the Scratch view, and `ctrl+w` (or `:q`) gives them back.
`:w` (`cmd+s`, `ctrl+s`) saves it, keeping its line endings and byte-order mark, and the compile that follows updates the compiled SQL beside it; `:e!` drops your changes.
`.sqlx` is coloured as the Dataform Tools extension colours it, with the JavaScript in `config { }`, `js { }` and `${ }` coloured as JavaScript.
After a `$` it completes `${ref("…")}` from the project's actions, by the start of any part of a name or of a few of its parts in order (`$0300_ROI` finds `0300_PROMOTIONS_DATA_ROI`, as Scratch finds tables), and in a config's `dependencies` and `tags` their names (in a dbt model: refs, sources and macros), where a config key goes the keys its action type takes (`bigquery { }` gets `partitionBy`, `clusterBy`, …; `assertions { }` gets `uniqueKey`, `nonNull`, …), and in a `type`, `onSchemaChange` or `incrementalStrategy` string its values, and anywhere in the SQL the columns of the tables the file refers to, each name once (after `alias.`, that table's; after a CTE's or a subquery's, the columns it selects, read from the file itself, with only the tables behind a `*` looked up).
Hovering a config key (or `K` on it) shows what it does, the values it takes and the action types that read it, and says so when the config's own type doesn't; xf lsp shows the same hover.
`tab` or `enter` takes the completion in focus, as VS Code's does (in the Scratch editor too).
**YAML**: a Dataform project's `workflow_settings.yaml`, and a dbt project's `dbt_project.yml`, `packages.yml`, `dependencies.yml`, `selectors.yml` and the `.yml` files of its models, seeds, snapshots, macros and tests complete their keys and the values a key takes, show what a key is on hover (or `K`), and mark as you type what isn't valid (an unknown key with the one you may have meant, a wrong value, a key written twice, text that isn't YAML), with no compile and nothing sent to the warehouse ([ADR 0051](adr/0051-yaml-is-checked-against-json-schemas.md)).
In a dbt project `ref('…')`, a unit test's `model:` and the `name:` of an entry of `models:`, `seeds:` or `snapshots:` also complete the project's own names.
`enter` starts the next line of any YAML file where a key can go: under `name` after `- name: orders`, and two in after `columns:`.
A dbt file is marked only for what neither dbt v1 nor v2 takes, so a key that one of them alone refuses goes unmarked; `profiles.yml` isn't checked.
In a `.sqlx` file's SQL (not its `config { }`, `js { }` or `${ }`) and a dbt model's (not its Jinja), the warehouse's functions complete below the columns: BigQuery's, or Databricks SQL's in a project on Databricks ([Databricks](dbt.md#databricks)), as snippets whose arguments `tab` moves through, and an argument of fixed values (`DATE_TRUNC`'s `DAY`, `WEEK`, …) offers them alone; the function's signatures show above a call as you type its arguments, with the one you are at in bold.
`K` on a ref shows its table's card, on a function its signatures, what it does and a link to its docs (BigQuery's, or the Databricks SQL reference), and on an includes name in the JavaScript (`constants.START_DATE` in a `${ }`, `config { }`, `js { }` or a `.js` file) its declaration as `includes/constants.js` writes it (a value's whole statement, a function's signature), the comment above it and a link to its line; the mouse shows the same cards.
A card lists a record's fields under it, indented, with their types (an `ARRAY<STRUCT>`'s too).
The card `K` shows has the keys, its frame lit (the context menu's **Show Card** too, and a card the mouse showed once you click in it): `f` filters a table's columns by name or description as you type (names matching first), `esc` or `enter` going back to the card with the filter kept; `u` opens the table or view in the BigQuery console; `y` copies its full name, back-quoted, as **⧉ name** does; `j`/`k` (the arrows, `ctrl+d`/`ctrl+u`, `g`/`G`) scroll it; `q` starts a scratch query of the table, as **▷ query** does; and `esc` or `K` (`q` too on a card with no **▷ query**) close it and give the keys back to the editor.
While a card is up the footer shows its keys in place of the pane's, only those that do something on it; for a card the mouse showed, it says first to click the card.
The includes card reads that one file when asked, so it costs nothing while you type.
`gd` goes to the definition of what is under the cursor, as an editor's go-to-definition with `xf lsp` does, and `cmd+click` (`ctrl+click` off a Mac) to that of what is under the mouse: on a ref the pane shows that action's file with the cursor on it, on an includes name (`constants.START_DATE`) the pane shows the includes file with the cursor on its declaration, and on a CTE's name the cursor moves to the CTE.
`grr` on a ref (Neovim's key for it; the context menu's **Peek References**, or the palette's *Peek: references of the ref under the cursor*) shows everywhere the project refers to its table, in a box under the line, as VS Code's peek does: the file around the reference selected on the left, the list on the right.
`j`/`k` or the arrows (or a click) select, `enter` or a double click goes there and `ctrl+o` comes back, `ctrl+d`/`ctrl+u` scroll the file, and `esc` or `q` close it; so does an edit.
It finds `ref()`, `resolve()`, `source()`, `self()` and `{{ this }}`, the table's id written out in SQL, and refs in JavaScript, dbt Python and dbt YAML (an exposure's `depends_on`, a unit test's input), in the files on disk and the open one as typed.
A file the last compile says depends on the table with none of those in it (a config's `dependencies`, a macro that holds the ref, a name built in code) is listed as **depends**, at the table's name when the file has it, else its first line; the tests and assertions of the table itself are left out.
`ctrl+o` goes back to where you were, from file to file, and `ctrl+i` forward again, through gd's jumps and vim's own (`G`, `gg`, `/`, `n`, `%`), one place per line as in vim; outside the editor, `backspace` goes back to the action before a gd.
The files the pane has shown are its buffers, as vim's, each with a number it keeps: `<leader>]` and `<leader>[` (`:bn`, `:bp`; the leader is Space unless `vimLeader` says otherwise) go to the next and previous one, wrapping around, and `<leader>b` (`:ls`, or **Buffers: show open buffers** in the palette's `>` commands) lists them to type into and pick from, `%` marking the file shown and `#` the one before; `:b 3` or `:b orders` goes to one, and `:bd` (`<leader>x`, or `del` in the list) removes one.
`<leader>f` finds a file to open, as the palette's `cmd+p` does, and `<leader>nt` shows or hides the file tree, as `cmd+b` does (from the file tree and other panes too).
Going to a buffer saves unsaved changes first (a save the file's changes on disk refuse keeps you where you are), selects the action it last showed, and leaves the jump list alone; a buffer whose file is gone is dropped.
The list is kept with the project's session.
See [ADR 0012](adr/0012-xf-web-source-pane-has-buffers.md).
A definition in a file that is no action's (an include, a dbt macro) opens there too.
A project opens again on the file it showed last, also in a new tab or after xf web restarts: the action you were on, or a file that is no action's (an include, the README) while it is still there; one deleted since leaves the action you were on before it.
As in vim, `gf` opens the file named under the cursor (or after it on the line), any file of the project: the name is looked for beside the file shown, then from the project's root, as written and then with `.js`, `.sqlx`, `.sql`, `.py`, `.yaml`, `.yml`, `.json` or `.md` added, so `require("includes/constants")` opens `includes/constants.js`; `gF` opens it at the line written after the name (`file.sqlx:12`), and `ctrl+o` comes back.
`gx` opens the web link under the cursor (or after it on the line, including Markdown inline and reference links, or the visual selection's) in the browser, in any editor.
`gc` comments lines out, or back in when they are all commented already, as vim-commentary's does: `gcc` the line, `gc` and a motion its lines (`gcj`, `gcip`), and in visual mode the selection; `.` repeats it and `u` undoes it.
`cmd+/` (`ctrl+/` off a Mac) does the same to the selection's lines, as VS Code's does, in insert mode too.
A `.sqlx` or `.sql` file (and the Scratch editor) comments out with `--`, a `.js` file and a `.sqlx` file's `config { }` and `js { }` with `//`, a `.py` file with `#`; lines commented with `--`, `#` or one `/* */` around them come back in.
In insert mode, `ctrl+x ctrl+f` completes a file name, as vim's does: the names in the folder typed so far, from the project's root (from the file's folder after `./` or `../`, and always in a Markdown file, as a link's path is), names starting with a dot only after a dot; `ctrl+n` and `ctrl+p` move through them, and picking a folder goes on into it.
The last compile's errors and the file's dry run errors are marked on the lines they come from; `]e` and `[e` jump to the next and previous one, wrapping around, and show its message (in the Scratch editor too).
A property graph is dry run too: a missing table or column is marked in its `graph.yaml`, on the entity, relationship or metric that names it.
The lines changed since git's index are marked beside the line numbers, as gitsigns marks them: a green bar for added lines, a blue one for changed lines, and a red notch where lines were taken out (a file git doesn't track yet is all added; one it ignores, or outside a repository, has no marks).
The marks follow your typing, and update when you come back to the page after a `git add` or a commit.
`]g` and `[g` jump to the next and previous change, wrapping around, and open its peek, as VS Code's does (a click on a mark opens it too): the lines it took out in a red block above the lines it put in, which are tinted green, with the characters that differ marked in both; it follows your typing and closes on `escape` or when the cursor leaves the change.
`guh`, or the peek's **undo**, undoes the change under the cursor, putting its lines back as the index has them (`u` brings the change back; `gu` followed by any other motion still lowercases).
The settings page's Vim section changes these keys, and `K`, `gd` and `grr`.
The palette's *View: inline git blame* shows, as GitLens does, faint after the cursor's line, who last changed it, how long ago and the commit's subject (*You* for your own commits, *You, Uncommitted changes* for a line changed since the last commit, saved or not). A hover on it opens a card with the commit, the author's mail and the date, and, when the project's remote is on GitLab or GitHub and xf has a token for it (Settings › Git), links to the commit's page and to the merge request (pull request) that brought the commit in, with its state; a commit pushed straight to its branch, or not pushed, has none. It is off at first, and stays as you set it in this browser. A file git doesn't track, or outside a repository, has none.
Only the files of the project's actions can be opened and saved.
A save is refused when the file changed on disk since the pane loaded it (a save in another editor, a `git checkout`, a formatter): you then choose to reload, overwrite or see the difference.
With no unsaved changes, the pane reloads by itself when the file changes.
While it has unsaved changes, following the editor waits, and actions of other files can't be selected until you save or drop them.
Set `sourceAutosaveMs` (in your user config or `.xf/config.json`, e.g. `1500`; less than 500 acts as 500) to save without `:w`: leaving insert mode, or the editor, or a normal-mode change (`dd`, `p`) starts the countdown, a further change restarts it, and going back into insert mode stops it, so half-typed SQL isn't compiled.
Selecting another file's action, following the editor or `q` then saves first.
A file changed on disk pauses autosave (the title says so) until `:w` settles it.

**Previewing an action's rows (xf web only).**
`⌘enter` (`ctrl+enter` on Linux and Windows) runs the selected action's query in BigQuery and shows its rows in the log pane's **preview** tab, in the Scratch view's grid: its column filters, sort, search of all rows, cell details, SQL tab and CSV export.
It works from the source editor (a `.sqlx` file, or a dbt model's `.sql`) and from any pane.
Unsaved changes are saved first, and the preview waits for the compile that follows, so it runs the SQL as you just wrote it; the keys stay where they were.
What runs is the SQL pane 2 shows (full or incremental, `i`; read from prod with defer to prod on): the pre_operations, then the query, as one script, never the post_operations.
An assertion or a dbt test previews the rows that fail it.
The job runs in the project's default project (as the dry runs do) and carries the label `xf-preview`.
It is dry run first: when it would scan more than `scratchConfirmGB`, BigQuery can't size it (a pre_operation makes a temporary table, say), or a pre_operation is anything other than `DECLARE`, `SET` or a temporary function or table (an incremental table's `DELETE`), the tab asks first, and `y` (or **preview anyway**) runs it, `n` doesn't.
`ctrl+c` cancels a preview that runs, and `⌘enter` again replaces it.
Operations and declarations aren't previewed.

**Check this branch (xf web only).**
The button over the panes, or *Check: this branch* in the palette, runs both checks of [what your branch changes](checks.md), column impact and query cost, side by side, and opens the Checks page; switch its tabs to see how far each has got.
Beside it is what will be checked: `3 models changed · feat/drop-coupon compared with main`.
The number is the tables, views and incremental tables column impact compares, and shows only while xf knows it: not until the base branch has been compiled that day (any check, or `R`, does that), and not while the project compiles or has errors, or for a moment after a commit or a switch of branch.
On the base branch with nothing changed, the line says there is nothing to check; edits there are checked as a branch's are.
On BigQuery the dry runs are free.
If the branch drops or retypes a column, or deletes a table, column impact also runs a small query, which BigQuery bills, to find the views that read it ([more](checks.md#external-and-bi-select-only-readers)).
On Databricks and Snowflake the line says which checks run on the warehouse.
Pressing it again leaves a check that is running or still current as it is, and runs one that failed or is out of date again, on every warehouse.
`I` and `C` still run one check each.

**The rail (xf web only).**
A thin column of icons on the far left opens, from top to bottom, the file tree, Search, Source Control (with how many files have changed), the open projects (with how many, when more than one), the Checks page (on the tab you last had open) and the terminal (the log, where there is no terminal tab), with the settings' gear at its foot.
Each does what its key does, and hovering one names it with that key.
The one showing is lit; a click on it again hides it.
The column's title names the view it shows (`0 source control`), with its count.
A zoomed pane hides the rail.
See [ADR 0035](adr/0035-xf-web-has-a-rail-of-icons.md).

**The file tree (xf web only).**
`⌘b` (`ctrl+b` on Linux and Windows) shows the project's files in a column on the far left, as VS Code's explorer does, from anywhere, the editors included (on Linux and Windows it takes the key from vim, whose `ctrl+b` pages up); with `vimMode` on, `<leader>nt` (`vimFileTree`) toggles it too; `ctrl+0` gives it the keys.
`⇧⌘e` (`ctrl+shift+e` on Linux and Windows), as VS Code's Show Explorer, shows the tree with the open file's row in the middle and gives it the keys, whichever view the column showed; pressed again while the tree has the keys, it gives them back to the editor and the tree stays ([why](adr/0036-xf-web-shows-the-open-file-with-cmd-shift-e.md)).
It lists every file in the project except `.git`, showing gitignored files and folders dimmed (expanding large ignored folders like `node_modules`, `.venv` and `target` on demand while keeping `⌘p` and Search free of gitignored noise), marks each with its git status, its compile errors and ● for unsaved changes, and follows files made or removed outside the page. Set `showHiddenFiles` to `false` in Settings (or use *View: hidden and ignored files in file tree* in the palette) to hide dotfiles, dot-folders and gitignored entries from the tree.
`j`/`k` move, `l` or `enter` opens a folder or a file, `h` closes a folder, `a` makes a file (end the name with `/` for a folder), `A` makes a folder, `r` renames or moves, `m` moves (the same box, with the folder selected to type another; a folder that isn't there is made), `d` moves to the system's trash, `y` copies the absolute path and `Y` the path in the project, `/` filters, `R` (or the refresh button in the `files` header) lists the files again.
A click on a file opens it and leaves the keys in the tree; a double-click gives them to the editor.
Drag a file or folder onto a folder (or the empty space below, for the project's root) to move it; hovering over a closed folder opens it.
Drop files or folders from Finder, Explorer or the desktop onto a folder (or the empty space below) to copy them in, up to 2,000 files of up to 100 MB each; when some are there already it asks: `y` replaces them (what was there goes to the trash), `n` copies only the rest, `esc` copies nothing.
A right-click shows a menu: New File… and New Folder… on a folder (or the empty space below the files, for the project's root), Copy Path, Copy Relative Path, Open on GitHub/GitLab (or Remote), Rename…, Move… and Delete.
Opening an action's file selects its action; any other file (an include, `workflow_settings.yaml`, a `schema.yml`) opens in the source pane on its own, with nothing selected, and `ctrl+^` goes back to the file before.
Renaming an action's file renames the action when it is named after its file; the confirmation says how many actions refer to it.
See [ADR 0006](adr/0006-xf-web-has-a-file-tree.md).

**Source Control (xf web only).**
`ctrl+g` (ctrl on a Mac too) swaps the file tree's column to Source Control, as VS Code's is; `⌘b` swaps back, and either key hides the column when its view already shows.
It lists the repository's Merge Changes (files in conflict), Staged, Changes, Stashes, Graph (a multi-lane commit graph of HEAD, its upstream and the default remote branch, with branch/remote pills, double-ring merge nodes and expandable changed files) and Blame (closed by default; for the open file: contributor share bars that act as a filter lens beside a vertical file minimap and file-order range list; clicking a range or minimap band jumps to its start and turns inline git blame on), with the commit card on top, leaving out Merge Changes, Staged and Stashes while they are empty (on a clean tree Changes says *nothing to commit, working tree clean*; its header's *stash* button stashes, as Stashes's does); Changes opens each time Source Control shows, and the other sections stay open or closed as you left them (vim keys, rulers at 50 and 72, `⌘↵` commits, escape twice goes back to the list).
The file sections show how each file changed and the lines put in and taken out (`+3 −1`; none for a binary file), and each section's total.
The commit card holds the message box, with the length of its subject on a line below it (amber past 50 characters, red past 72), and one button that does what comes next: **Commit 2 staged**, **Stage & commit all (5)** with nothing staged, **Amend**, **Commit merge** or **Continue rebase**; on a clean tree the box goes and the button is **Push 2 commits**, **Pull 1 commit** or **Publish branch** (for a branch with no upstream), dimmed when there is nothing to do or the branch and its upstream have diverged.
The `⌄` beside it has the rest: **Commit & push** (`⇧⌘↵` in the box; `ctrl+shift+↵` off a Mac), **Commit all changes**, amend, push, pull, stash and the git output, what can't be done dimmed with the reason.
With nothing staged, `⌘↵` asks whether to stage every change and commit (`y`).
The branch at the top opens the branch switcher, and the `↑2` and `↓1` beside it push and pull.
`j`/`k` move, `enter` shows a file's difference in the source pane, `space` stages or unstages (marks a conflict resolved, applies a stash), `a` stages all, `x` discards (a copy of the file goes to the trash first), `c` goes to the message box, `A` amends HEAD (not once it's pushed), `P` pushes, `p` pulls (fast-forward only; on a stash, pops it), `f` fetches, `s` stashes everything, `d` drops a stash, `n` makes a branch (at the commit under the cursor), `y` copies a commit's SHA, `/` filters.
A change shows inline, the lines taken out above the lines that replaced them, in the source pane's editor, which edits the file; with `diffStyle` set to `side-by-side` (in the settings, Git) it shows the index on the left beside it.
`t` (outside the editor) flips between the two, and a narrow pane shows inline.
A difference opens on its first change.
`gsh` stages the change under the cursor wherever the source pane shows git's changes (in a staged file's difference, it unstages it).
While a git command runs the card's button says which, with a ✕ beside it that stops it, and the status line says so too.
After any git command, here or in a terminal, the source pane reads its file and git's index again, so a pull shows the new text and a commit clears the change marks.
A failed command shows the last line of git's error in red, which opens the git output: every command Source Control ran. git never asks for a password here: use a credential helper or ssh-agent.
See [ADR 0007](adr/0007-xf-web-has-source-control.md).

**Merge requests and pipelines (xf web only).**
When the branch's push remote is on GitLab or GitHub, the status line shows its merge request (pull request on GitHub) and last pipeline beside the branch: `!42 ●` while the pipeline runs, `!42 ✓` or `!42 ✗` once it ends, `+ MR` when there is none, dimmed when the host can't be reached (a VPN that is off).
A click opens Source Control at its merge request region, docked at the bottom below a sash (drag it to resize, click its header to fold it; `tab` jumps between it and git's part), with the title, the target (`→ main`; its tooltip has source → target), a draft pill for a draft (its title's `Draft:` dropped), approvals, unresolved threads, what blocks the merge, and the pipeline's stages and jobs (a trigger job shows the status of the pipeline it started, and opens like a stage to that pipeline's stages and jobs; xf keeps asking while it runs, even once the parent has passed); `o` opens the merge request (on a job, the job), `O` the last pipeline, `m` creates one (it offers to push first, then opens the host's new merge request page), and `enter` opens the row (on a stage or a trigger job, opens or closes it).
The palette has Git: create MR, open MR, open file on remote (GitHub/GitLab, needing no token), open last pipeline, copy MR link and refresh MR. xf only reads, with a token of its own for each host.
On a branch whose host has none, the status line shows `⚿ connect <host>`, which opens the connect dialog; so do `m` in Source Control, the palette's "Git: connect a host" and Settings › Git.
Pick a host your projects push to, or paste a repository's URL: xf asks the host whether it runs GitLab or GitHub (you say so if it can't tell), links to its page for making a token (`read_api` on GitLab; `repo`, or read access to pull requests, actions and checks, on GitHub), and saves the token only once the host accepts it.
"Git: replace a host's token" changes one, and "don't ask for this host" in Source Control stops xf offering it.
Settings › Git lists the hosts, who each token signs in as and how many of your projects use each.
Tokens are kept in `tokens.json` beside your config, mode 0600; `$GITLAB_TOKEN` and `$GITHUB_TOKEN` win for gitlab.com and github.com, and stand in for another host of their kind with no token there.
While a pipeline runs xf asks again every `forgePollSeconds` (10 by default, 5 at least), only for projects a window shows.
See [ADR 0020](adr/0020-xf-web-shows-the-branchs-merge-request-and-pipeline.md).

**Markdown files (xf web only).**
Beside a `.md` file in the source pane, pane 2 shows the file rendered as GitHub would: tables, task lists, alerts (`> [!NOTE]`), footnotes, `:emoji:`, code blocks coloured as the SQL pane colours SQL, and the project's images.
A code block shows its language and a copy button while the pointer is on it.
In a shell block (`bash`, `sh`, `zsh`, `shell`), each command's name and its flags have their own colours.
In the source pane itself, a `sql` or `sqlx` code block is coloured as a `.sql` or `.sqlx` file is and another code block in one colour; the prose is coloured lightly: headings, list markers, rules, quotes, inline code, links, bold, italic and HTML comments.
It follows your typing, unsaved changes and all, and tracks the editor's scroll and cursor.
Raw HTML in the file is drawn as GitHub draws it (a centred logo, `<details>`, `<kbd>`, `<picture>`), with scripts, styles, event handlers and forms left out.
A link to a heading scrolls there, a link to a file of the project opens it in the source pane, and a web link opens in the browser.
With the keys in the preview, `ctrl+o` goes back to where it was before a link to a heading or to another Markdown file, and `ctrl+i` forward again.
In the editor, `ctrl+space` (in insert mode, with vim) completes a file name, as `ctrl+x ctrl+f` does, for a link's path: from the file's folder, as the link reads it.
`⌘z` or `ctrl+z` gives the preview the keys and zooms it to fill the window, from any pane, and again (or `esc`) puts it back; in the source pane's editor `⌘z` (`ctrl+z` off a Mac) still undoes.
`autoHidePane2` leaves pane 2 shown beside a Markdown file.
See [ADR 0027](adr/0027-xf-web-previews-markdown-in-pane-2.md) and [ADR 0048](adr/0048-xf-web-markdown-preview-keeps-safe-raw-html.md).

**Markdown tables as grids (xf web only).**
The palette's `View: Markdown tables as grids` (off at first, remembered by the browser) shows each table of a Markdown file in the source pane as a grid of cells, in place of its `| a | b |` lines; again shows them as text.
A cell typed into changes the file's text there and then, so undo, autosave, the preview and git's changes follow as for any edit.
A table whose pipes line up stays lined up, padded again whole; in any other table only the cells you change are written again, so its diff stays small. A `|` typed in a cell is written `\|`.
`tab` and `shift+tab` go to the next and previous cell (`tab` in the last one adds a row), `enter` and `shift+enter` down and up a row (`enter` in the last row adds one), the arrows from cell to cell, and `↑` past the first row or `↓` past the last gives the keys back to the editor, as `esc` does.
`⌘z` (`ctrl+z` off a Mac) undoes in the file, not in the cell.
The cursor going onto a table (the arrows, `j` and `k`, a search) goes into its grid.
With vim's keys, out of insert mode, it lands on a cell rather than in its text: `h`/`j`/`k`/`l` move, `i` or `a` (or `enter`) edit the cell, `esc` goes back to the cell and again leaves the grid, `o` and `O` add a row below and above, and `u` and `ctrl+r` undo and redo.
While a cell has the keys, a bar over the table adds and removes rows and columns, cycles the column's alignment (none, left, center, right) and has `edit as text`, which turns the grids off and puts the cursor at that cell's text.
A table you type or paste as text stays text until the cursor leaves it; a table in a fenced code block, and every table of a read-only file, stays text.
See [ADR 0049](adr/0049-xf-web-edits-markdown-tables-as-grids.md).

**Other languages (xf web only).**
TypeScript, JavaScript, Go, Rust, CSS, HTML and Dockerfiles are coloured in the source pane and in differences, as well as SQL, YAML, JSON, TOML, shell and Terraform; the CSS and scripts inside an HTML file are not.

**Image files (xf web only).**
Opening an image file (`.png`, `.jpg`, `.jpeg`, `.gif`, `.webp`, `.avif`, `.bmp`, `.ico`, `.svg`) from the file tree, `cmd+p`, or a Markdown link previews it in the source pane, with zoom (`+`/`-` or `ctrl`/`cmd` + scroll), fit (`0`/`f`), actual size (`1` or double-click), click-and-drag pan, background switching (`b`: checker, dark, light), and dimensions, format and size metadata.
Images update automatically when changed on disk.
`.svg` files open in preview with a `source` toggle (`s`) to view and edit their XML in the editor (and preview unsaved edits).

**Python files (xf web only).**
A `.py` file in the source pane is checked by [pyrefly](https://pyrefly.org)'s language server, which xf web starts the first time you open one in a project and stops when the project closes: its errors are marked as you type, `K` (or the mouse) shows its hover, `gd` goes to a definition (into a library, such as a venv's `site-packages` or the standard library, it shows the file read-only, and `ctrl+o` comes back), and completion and a call's signature show as you write.
Install it with `uv tool install pyrefly` (or into the project's venv); without it, xf web says so once and the file is highlighted only. pyrefly resolves imports with the project root's `.venv/` (or `venv/`) when there is one; the status line's `py:` indicator names both the active venv or interpreter and the config file (hover for paths and site-packages), and clicking it (or *Python: select interpreter* in the palette's commands) shows the active venv, Python path, config, site-packages and pyrefly version and lets you pick another interpreter, kept for you in the project's session rather than in a file the team shares. pyrefly reports no type errors without a config, so the first time a project without a `pyrefly.toml` (or `[tool.pyrefly]` in its `pyproject.toml`) shows a Python file, xf web offers to write one at the root, leaving out `target/`, `dbt_packages/`, virtual environments and the like; `n` declines for good, and *Python: create pyrefly config* writes it later.
The Settings page shows the project's config file (or a button to create one) and the interpreter under the `pythonLanguageServer` row; set to `off`, it turns it all off.
See [ADR 0018](adr/0018-xf-web-checks-python-with-pyrefly.md).

**Formatting SQL (xf web, and `xf lsp`).**
*Format: file* in the palette's commands, `:format` (`:fmt`) in the source pane's or Scratch's editor, and *Format File* in the source pane's right-click menu, and a key if you set `vimFormat` (e.g. `<leader>=`), run [sqlfluff](https://sqlfluff.com)'s `format` over the file's SQL; `xf lsp` answers an editor's *format document* the same way.
It runs only when you ask: nothing formats on save.
The result lands in the editor, unsaved, as one undo step (`u` undoes it), so you read it before `:w`.
In a `.sqlx` file it formats the main query and the body of each `pre_operations` and `post_operations` block, each where it sits, and the `config { }` block (in xf itself, no sqlfluff needed: one property to a line, 2-space indent, arrays on one line when they fit in 80 columns, no trailing comma, comments kept, any value that isn't a literal, array or object kept as written); `js { }`, the comments between blocks and the order of blocks stay as they were.
Each `${ … }` is hidden from sqlfluff while it runs, so `${when(incremental(), …)}` in a column's place, or `${ref("x")}` inside backticks, needs no templater setting in your `.sqlfluff`.
`format` runs only sqlfluff's layout and capitalisation rules, so it never changes what a query means (no added `AS`, no rewritten `GROUP BY`).
Dataform only: a dbt model's Jinja isn't hidden, so xf says so and leaves it.
It uses your own sqlfluff config (a `.sqlfluff`, `tox.ini`, `setup.cfg` or `pyproject.toml` in the file's folder or above it, up to the project's root), or `sqlfluffConfig` if set; with none, a style built into xf: the Dataform Tools extension's `.sqlfluff` (BigQuery, 2-space indent, leading commas, upper-case keywords and functions, aligned aliases), less the templater lines xf doesn't need, and with identifiers left as written.
`sqlfluffConfig` replaces the project's own config rather than adding to it. xf never writes a config into your repo. sqlfluff is found from `sqlfluffBin`, then the project's `.venv/` or `venv/`, then `PATH` (`uv tool install sqlfluff`); without it xf says so and formats only the config block.
SQL sqlfluff can't parse is left alone and the message names the line and column in your file, with no compile needed first.
See [ADR 0024](adr/0024-xf-formats-sql-with-sqlfluff.md).

**Search in files (xf web only).**
`⇧⌘f` (also `ctrl+shift+f`; `ctrl+shift+f` on Linux and Windows) shows Search in the same column, as VS Code's is, from anywhere in the project view, the editors included, with the box focused: on the editor's selection when it has one on one line, else on the last search.
`⌘b` hides it and `ctrl+g` swaps to Source Control.
It searches the files the tree lists as you type, skipping binary files and files over 2 MB, and stops at 5,000 matches.
`alt+c`, `alt+w` and `alt+r` toggle match case, whole word and regular expressions (RE2, with `$1` in a replacement); the `…` shows fields for files to include and exclude (`definitions/**`, `*.md, includes/`).
`enter` or `↓` goes to the matches: `j`/`k` show each one in the source pane, `enter` goes there, `h`/`l` close and open a file's matches, `x` dismisses one, `y`/`Y` copy its file's path, `/` goes back to the box.
A right-click on a match, a file or the list's empty space shows a menu: open, replace, dismiss, copy the line, the path or every match, reveal the file in the tree, collapse or expand all, search again and clear.
`F4` and `shift+F4` go to the next and previous match from anywhere.
The `▸` beside the box shows the replace field: each match then shows what it becomes, `r` replaces the match or file under the cursor, and `⌘⌥↵` (`ctrl+alt+↵`) replaces them all after asking.
Matches in the file the source pane shows change in its editor, where `u` undoes them; other files change on disk, and "undo replace" puts back the last replace's files that haven't changed since.
A match whose file changed after the search is skipped, not replaced elsewhere.
See [ADR 0016](adr/0016-xf-web-searches-files-with-cmd-shift-f.md).

xf web has themes of its own: xf Light and xf Dark (its own look), One Dark Pro, Dracula, GitHub Light, Dark and Dark Dimmed, Tokyo Night, Storm and Day, Catppuccin Latte, Frappé, Macchiato and Mocha, Night Owl and Light Owl, Nord, Ayu Light, Mirage and Dark, Monokai Pro Classic, Shades of Purple, and Kindle and Kindle Dark.
Each one colours the whole page, not only the code, with the theme's own palette; the focused pane is the theme's green and what is under way its yellow.
The two Kindle themes change the type and layout too, to read like a page on a Kindle: book and typewriter fonts, rules instead of boxes, code told apart by weight rather than colour, a Markdown preview set as a book's page, and how far down the file you are along the foot (see [ADR 0053](adr/0053-the-kindle-theme-sets-type-and-layout.md)).
The `◐` button, or `>` *View: colour theme*, lists them: moving through the list shows each one, enter keeps it (saved as `webTheme`) and esc goes back.
`auto` follows your browser's colour scheme: picking it goes on to ask for the theme to show while the browser is light (`webThemeLight`, xf Light by default) and then the one for dark (`webThemeDark`, xf Dark by default), each previewed as you move; esc on the way keeps what you had.
`webTheme` values from before, `light` and `dark`, still mean xf's own.
In a project the picker saves for every project, or for this project alone: `tab` switches, and it opens on this project when its `.xf/config.json` already sets a theme.
A project's own theme (any of `webTheme`, `webThemeLight`, `webThemeDark` in its `.xf/config.json`) wins over your user config for the keys it sets, shows as `· project` on the `◐` button, and the picker's *inherit* row takes it out again.
See [ADR 0021](adr/0021-xf-web-theme-can-be-a-projects.md).
