# xf in Rex

A [Rex](https://www.superlogical.com/rex/docs) block that shows the models your branch changes, who downstream reads what they drop or retype, what they scan, and whether `xf check` would pass.
Claude Code in the pane beside it can ask the block what you have highlighted.

Rex doesn't document the API for custom blocks yet. This was made for Rex Server 1.1.0-preview.2, and a later version may break it.

## Install

Run all of this in a terminal inside Rex, on the Mac that Rex runs on.

**1. Check what it needs.**

```sh
xf --version          # xf is installed
rex server status     # the server's version is 1.1.0-preview.2
```

If `xf` is missing, or not signed in to your warehouse yet, follow [Installing xf](../../docs/install.md) first.
To be sure it works, run `xf check` in your project: the block shows what that finds.

**2. Download the plugin.** It is one file:

```sh
mkdir -p ~/.config/rex/plugins
curl -fsSL https://raw.githubusercontent.com/ashish10alex/xf/main/contrib/rex/xf.lua -o ~/.config/rex/plugins/xf.lua
```

**3. Tell Rex about it.** Add these lines at the end of `~/.config/rex/init.lua`, or make the file if you have none:

```lua
package.path = os.getenv("HOME") .. "/.config/rex/plugins/?.lua;" .. package.path
rex.plugin{ name = "xf", module = "xf" }
```

**4. Load it.** Your open sessions stay as they are:

```sh
rex config check                  # lists "xf: Lua module xf" under plugins
rex config reload
rex block types | grep dev.xf     # says "available"
```

**5. Open it** beside your terminal, in a Dataform or dbt project on a branch with changes:

```sh
rex block new dev.xf.checks
```

The check starts by itself. When the list appears, press `enter` on a model for its details, and `r` to check again after an edit.

### Add it to the command palette

Rex doesn't list a plugin's blocks in its command palette. To open xf from there, add these actions to `~/.config/rex/init.lua` too, below the lines of step 3, and run `rex config reload`:

```lua
for name, a in pairs{
  xf_checks = { title = "xf: Check This Branch" },
  xf_impact = { title = "xf: Column Impact", show = "impact" },
  xf_cost = { title = "xf: Query Cost", show = "cost" },
} do
  rex.action{
    name = name,
    title = a.title,
    category = "xf",
    run = function(ctx)
      local _, err = rex.session.new_split{
        block_id = ctx.block_id,
        direction = "horizontal",
        side = "after",
        layout = rex.layout.block{ flavor = "dev.xf.checks", options = { show = a.show } },
      }
      if err then error(err, 0) end
    end,
  }
end
```

Then press `⇧⌘P` in a pane of your project and search for "xf". The block opens on the right of that pane.
For a key as well, add a line such as `rex.bind("ctrl+b>i", "xf_checks")`.

### Update or remove it

To update, run the `curl` of step 2 again, then `rex api call server.plugin_restart '{"name":"xf"}'`. Press `r` in the blocks you have open.

To remove it, close its blocks, delete the lines you added to `init.lua`, run `rex config reload`, and delete `~/.config/rex/plugins/xf.lua`.

To work on the plugin, use your clone in step 3 instead of the download: `package.path = "/path/to/xf/contrib/rex/?.lua;" .. package.path`. Restart the plugin after each edit, as for an update.

### If it doesn't work

| You see | Do this |
| --- | --- |
| `unknown block flavor "dev.xf.checks"` | Rex hasn't loaded the plugin: do steps 3 and 4 again |
| `rex: command not found` | use a terminal inside Rex, or the `rex` in the app's server: `~/Library/Application Support/com.superlogical.rex/RexServer/Versions/<build>/Rex Server.app/Contents/MacOS/rex` |
| `No Dataform or dbt project in the pane beside this one` | open the block from a terminal in the project, or name it with `working_dir` |
| `Could not run xf` | `xf` isn't on the `PATH` of your login shell: give its full path in the option `xf` |
| access denied, or models "not checked" | run `xf check` in the project; [Troubleshooting](../../docs/troubleshooting.md) has more |

## Open it

From a terminal in a Dataform or dbt project, on the branch to check:

```sh
rex block new dev.xf.checks                                         # the project of the pane beside it
rex block new dev.xf.checks '{"working_dir":"/path/to/project"}'    # another one
rex block new dev.xf.checks '{"show":"impact"}'                     # column impact only
rex block new dev.xf.checks '{"show":"cost"}'                       # query cost only
```

| Option | Default | |
| --- | --- | --- |
| `working_dir` | the directory of the pane beside the block | the project, or a directory in it |
| `show` | `all` | `impact` runs `xf impact`, `cost` runs `xf cost`, and `all` runs `xf check`, which does both |
| `fail_on` | `critical` | `xf check --fail-on`: `critical`, `warning`, `unknown`, or `none` for no gate; not with `show` `cost` |
| `fail_over` | no limit | `xf check --fail-over`, such as `100GB`; not with `show` `impact` |
| `xf` | `xf` on your shell's `PATH` | the `xf` to run |

| Key | |
| --- | --- |
| `↑` `↓` `j` `k`, page up and down, `home`, `end`, wheel | move, or scroll the details |
| click | highlight a model |
| `enter`, double click | the model's details; `enter` or `esc` goes back |
| drag, double click in the details | select text, or a whole name or path, and copy it |
| `/` | filter by name, file or gate; `esc` clears it |
| `r` | check again |

The block copies as soon as you let go of the mouse; there is no selection left for `⌘C` to copy.
You can't select text in the list, where a click highlights a model.

## What it shows

The block runs `xf check --json`, which dry runs the changed models and compares them with the merge-base (see [Checking a branch](../../docs/checks.md)).

- **BLOCK**: a gate tripped, so `xf check` exits 1. A model is BLOCK when its own column changes trip `fail_on`; `fail_over` is about the whole branch, so it shows only in the header.
- **WARN**: something to look at, such as a reader that couldn't be looked up, a missing partition filter, or a run that grows by 1 GiB or more.
- **PASS**: neither.

It lists the changed models only, and downstream means the readers of what a model drops, retypes or deletes: `xf check` reports neither the unchanged models nor the readers a change doesn't affect.
On Databricks it shows no cost, as `xf` has past runs there rather than estimates.

With `show` `impact`, the list counts the columns each model drops and retypes. With `cost`, it has what a full rebuild of an incremental table scans.

A check starts when you open the block and when you refresh. A block that Rex restores waits for `r`.
Two xf blocks check one after the other.

## Use it from Claude Code

Any pane in the session can call the block:

```sh
xf_block=$(rex block ls --json | jq -r '[.. | objects | select(.flavor? == "dev.xf.checks") | .block_id][0]')
rex block call -b "$xf_block" selected   # the highlighted model
rex block call -b "$xf_block" models     # every changed model
rex block call -b "$xf_block" refresh    # check again; returns at once
```

`selected` answers with the state of the check and the model:

```json
{
  "show": "all",
  "phase": "ready",
  "gate": "BLOCK",
  "verdict": "🚨 1 dropped column still read · +237 B per run (≈ +$0.000) · 952 B total",
  "checked_at": "2026-12-22T00:41:42Z",
  "project_dir": "/path/to/project",
  "model": {
    "name": "acme-dev.shop.stg_customers",
    "file": "definitions/staging/stg_customers.sqlx",
    "path": "/path/to/project/definitions/staging/stg_customers.sqlx",
    "type": "view",
    "state": "changed",
    "status": "BLOCK",
    "reasons": ["critical column impact"],
    "column_changes": ["dropped country_code"],
    "added_columns": [],
    "downstream": [
      {
        "name": "acme-dev.shop.dim_customers",
        "file": "definitions/marts/dim_customers.sqlx",
        "columns": ["country_code"],
        "changed_on_branch": false
      }
    ],
    "cost": { "bytes": 211, "scan": "211 B", "usd": 1.2e-9, "accuracy": "PRECISE", "delta_bytes": -24, "delta": "-24 B" }
  }
}
```

`column_changes`, `added_columns` and `downstream` are left out of a model whose columns weren't checked, as with `show` `cost`, and `cost` is with `show` `impact`.
With more than one xf block open, the command above finds the first; `show` in the answer says which it is.

A reader outside the project, such as a dashboard, has `"external": true` and how much it queries in `usage`.

`phase` is `checking` while xf runs, with the last check's results still there, then `ready`, or `error` with the reason in `error`. After an edit, call `refresh`, then `selected` until `phase` is `ready`.

The [`xf-checks` skill](../../docs/checks.md#agent-skill-for-cost-and-impact) teaches this to Claude Code and other agents. With it installed, highlight a model and ask:

> Fix what blocks the model I highlighted in the xf block, then check that it passes.
