-- Helper to attach xf's neovim plugin and language server when started
-- inside xf web's terminal tab (site/nvim/site/plugin/xf_terminal.lua).
local M = {}

-- attach loads the plugin from opts.runtime when the user's config
-- hasn't, and enables the language server with xf's own command when the
-- user's config hasn't. opts: { runtime, lsp_cmd }.
function M.attach(opts)
  if not vim.g.loaded_xf then
    vim.opt.rtp:prepend(opts.runtime)
    vim.cmd.source(vim.fn.fnameescape(opts.runtime .. "/plugin/xf.lua"))
  end
  local enabled
  if vim.lsp.is_enabled then
    enabled = vim.lsp.is_enabled("xf")
  else
    enabled = vim.lsp._enabled_configs ~= nil and vim.lsp._enabled_configs.xf ~= nil
  end
  if not enabled and vim.lsp.config then
    vim.lsp.config("xf", { cmd = opts.lsp_cmd })
    vim.lsp.enable("xf")
  end
end

return M
