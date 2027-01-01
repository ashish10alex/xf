---
status: accepted
---

# xf web can run as a Mac app of its own, in native windows

`xf app` serves xf web and shows its page in native windows of its own (WebKit's `WKWebView`), not in a browser.
`xf app install` writes `~/Applications/xf.app`, so Spotlight, Launchpad, Raycast and the Dock start it with no terminal.
It is macOS only. Linux and Windows keep `--app` (ADR 0013).

- **AppKit and WebKit are reached through purego's Objective-C runtime** (`internal/macapp`), not cgo, so the release still builds with `CGO_ENABLED=0` on Linux for every OS.
  purego is imported by darwin files only.
  xf's main goroutine is locked to the main thread on a Mac (`mainthread_darwin.go`), as AppKit needs.
- **The bundle holds a copy of xf, not a link.**
  macOS ties a process to the bundle its executable is in: with a link, Launch Services starts the file it points to, and the process is a bare program with no bundle, so the Dock shows no app icon and *Keep in Dock* has nothing to keep.
  The copy notes the xf it came from (`Resources/source.json`); each start from the Dock compares that xf's size and time, and when it changed (an upgrade) copies it in and execs the new copy, the same process, so macOS still counts it as the app.
- **A start from the bundle** is told by `__CFBundleIdentifier`, which Launch Services sets; xf removes it, so an `xf` typed in the app's terminal tab is a terminal's.
  It takes the login shell's environment (`$SHELL -l -i -c env -0`), as launchd's has a bare `PATH`, starts in the home folder, and writes what xf web would print to `app.log` beside the page log.
- **The app is a window onto xf web, as a browser is.**
  Closing every window starts xf web's auto-exit; xf web stopping, however it stopped, quits the app; quitting the app stops xf web as ctrl+c does.
  The page sees `window.xfApp` and counts it an app window, so links out go through `/api/open-url` to the system's browser and ctrl+n moves.
  `window.open` to xf web opens another app window (a project "in a new tab", a popped-out Scratch or Checks page); anywhere else opens in the system's browser.
  A window whose page asks for no size matches the one it came from, full screen too; the page asks for one only for a tab dropped outside its window.
  A download (the CSV export) goes to Downloads.
- **The menu bar** has what a browser's window would: ⌘N new window, ⌘W close, ⌘Q quit, ⌘R reload, ⌘= / ⌘- / ⌘0 zoom (every window, kept in the app's defaults), full screen, and Edit's cut, copy, paste and select all, without which a web view's boxes have no ⌘C or ⌘V.
  WebKit hands a key to the page first, so the page's own ⌘ keys (⌘P, ⌘S) win.
- **Finder's Open With and the Dock icon take files and folders** (added 2027-01-01).
  `Info.plist` lists the types, text and folders by type and by extension those macOS has no text type for (`.sqlx`, `.go`), all of rank `Alternate`, so xf takes no file from its default app.
  It doesn't claim `public.data`, which would cover files with no extension but put xf beside every image and archive too.
  A path opens as `xf app <path>` does (ADR 0054), in the window already on its project when the source pane is in view there; a launch by a file shows it in the first window.
  Launch Services keeps an old `Info.plist`'s types, so an upgrade that changes it registers the app again.
- **File → Open… (⌘O) and Open Recent open as Open With does** (added 2027-01-01), but from the list of projects they go to the project in that window.
  A window on a project keeps it, unlike VS Code's, so its terminal and running queries stay in view.
  Open Recent leaves out projects `xf search` only found, and has no *Clear Menu*: clearing would forget each project's session.
  There is no *Add Folder to Workspace*: a window is one project's.
- **An unsaved edit asks before a window closes or the app quits.**
  WebKit shows no beforeunload prompt, so the app fires the page's own `beforeunload` listeners (the source pane's and the settings page's) and asks when one cancels it.

## Why

The user's main complaint with `--app` on a Mac: Chrome's app window is one of Chrome's windows, so the Dock and ⌘Tab show Chrome, and getting back to xf means finding its window among Chrome's.
An app of its own fixes that, and starts xf web itself instead of needing a terminal.

Before building it, xf web was driven in Playwright's WebKit (palette, Source Control, settings, Scratch): it drew and ran with no errors, so WebKit was not the risk it might have been.

## Considered options

- **Chrome's installed app** (docs/xf-web.md, *Or as an installed Chrome app*): Chrome makes an app of its own, but it needs a fixed port and an xf web already running (the launchd agent), and it is still Chrome's page.
  It stays documented.
- **A link in the bundle to xf**, which would follow upgrades with nothing to do: macOS then doesn't count the process as the app (above).
- **cgo with a webview library (Wails, webview/webview)**: the release would need a Mac to build the Mac binaries, as the cross-compile from Linux needs `CGO_ENABLED=0`.
- **Electron**: Chromium everywhere, at over 100 MB and a Node layer, for a single Go binary.
- **The app as the default of `xf web` on a Mac**: a browser tab stays xf web's default; the app is asked for.

## Consequences

- xf on a Mac links purego's runtime shim, which starts threads as a cgo binary does.
- `xf.app` isn't signed or notarized. `xf app install` writes it on the user's Mac, so it carries no quarantine and Gatekeeper lets it run.
- The page runs in WebKit as well as Chromium, so a change that only works in Chromium breaks the app.
- A copy of xf (about 40 MB) sits in the bundle.
