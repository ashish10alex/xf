# xf with neovim

Add the plugin in the `nvim/` directory of the repo to your neovim config so that the `sqlx` filetype and `xf lsp` language server work in every neovim session.

With [lazy.nvim](https://github.com/folke/lazy.nvim):

```lua
{
  dir = "~/path/to/xf/nvim",
  config = function()
    vim.lsp.enable("xf")
  end,
}
```

Without a plugin manager, in `init.lua`:

```lua
nvim.opt.rtp:append("~/path/to/xf/nvim")
vim.lsp.enable("xf")
```

The plugin:

- registers the `sqlx` filetype,
- adds the `xf` language server (`xf lsp`), which gives go-to-definition on `ref()`, references of one (`grr` in Neovim 0.11 and later: everywhere the project refers to its table), hovers with table details, completion and diagnostics (including dry-run errors).
  It attaches to `.sqlx` and JavaScript files only inside a Dataform project, and to SQL files only inside a dbt project (see [dbt projects](dbt.md#dbt-projects)), so your usual JavaScript and SQL servers are left alone elsewhere.
- tells `xf web` which buffer is active, so `xf web` can follow your editor.

A neovim started inside `xf web`'s terminal tab loads this plugin and enables `xf lsp` automatically without changing your neovim config.

Restart neovim, open a `.sqlx` file in a Dataform project (or a model in a dbt project), and run `:checkhealth vim.lsp` to confirm `xf` is attached.

`xf web` and the language server share one background engine (`xf serve`) when they compile with the same `dataform` binary (or, for dbt, the same `dbt` binary and target).
It starts when either of them needs it and stops a few seconds after the last one quits, so a save is compiled once for both.
After an upgrade, the first xf of the new build to connect stops an engine of an older one and starts its own; `xf stop` stops every engine you run and lists the xf processes still running.
It also saves each clean compile, so xf starts with its SQL on screen instead of waiting for `dataform compile`: while nothing it was compiled from has changed (`definitions/`, `includes/`, the settings and package files, the Dataform CLI, the day), it isn't compiled again; otherwise it shows as `outdated` while a fresh compile replaces it.
Press `c` in `xf web` to recompile anyway. dbt compiles are saved the same way (see [dbt projects](dbt.md#dbt-projects)).
