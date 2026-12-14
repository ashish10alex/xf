---
status: accepted
---

# xf web lists the xf webs left running with no window

xf web stops once its last window has been closed for 45 seconds, unless a run or a terminal's command is still going: closing a window mustn't kill work.
An agent left at its prompt is such a command, and it never ends.
Nothing on screen said so, and four xf webs, each holding a `claude`, were found still running up to two weeks after they were started, with no window.

So the list of projects shows the other xf webs that go on with no window, to open again or stop.

- **Each xf web keeps a file while it serves**, in `web` beside the sessions (`~/.local/state/xf/web`), with its address and an ID and nothing else.
  What it waits for is asked of it over loopback when a page wants the list, so nothing on disk goes stale.
  The file of one that was killed is removed by the next that asks: nothing listens on its address, or what does gives another ID.
- **Only one that waits with no window is listed.** One with a window open is on screen already, and one counting down is about to go.
- **Stop is refused once a window has opened it again**, since the list may be a minute old; the xf web being stopped decides that, not the one asking.
- **Opening one goes to it from the projects page in the same window**, and the xf web left behind stops by itself.
  Over a project it opens in a new tab, as this xf web would take the project's unsaved text with it.
- **One other devices reach (`--allow-host`) keeps no file** and lists none: it answers only with its token, and is meant to stay up.

## Considered options

- **Stopping when the command is idle**: an agent waiting for an answer and one that was forgotten look the same, and stopping the first loses work.
- **Finding them in the process list**: gives no port without `lsof`, and not what they wait for.
- **One xf web for all windows**, which a second `xf web` would join: no leftovers to list, but two builds (a release and a nightly), or two sets of flags, could no longer run side by side.
