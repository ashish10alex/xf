package nvim

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ashish10alex/xf/internal/testutil"
)

func nvimBin(t *testing.T) string {
	t.Helper()
	nvim, err := exec.LookPath("nvim")
	if err != nil {
		t.Skip("nvim not on PATH")
	}
	return nvim
}

func runLua(t *testing.T, dir string, args []string, lua string, into any) {
	t.Helper()
	out := filepath.Join(t.TempDir(), "out.json")
	script := filepath.Join(t.TempDir(), "run.lua")
	lua = fmt.Sprintf("local out = %q\nlocal function report(v) local f = assert(io.open(out, 'w')); f:write(vim.json.encode(v)); f:close() end\n", out) + lua
	if err := os.WriteFile(script, []byte(lua), 0o644); err != nil {
		t.Fatal(err)
	}
	all := append([]string{"--headless", "-i", "NONE", "-n", "-c", "luafile " + script}, args...)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, nvimBin(t), all...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "XDG_CONFIG_HOME="+t.TempDir(), "XDG_DATA_HOME="+t.TempDir(), "NVIM=")
	if b, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("nvim: %v\n%s", err, b)
	}
	data, err := os.ReadFile(out)
	if err != nil {
		t.Fatalf("the script reported nothing: %v", err)
	}
	if err := json.Unmarshal(data, into); err != nil {
		t.Fatalf("%v: %s", err, data)
	}
}

func TestInstall(t *testing.T) {
	cache := t.TempDir()
	a, err := Install(cache)
	if err != nil {
		t.Fatal(err)
	}
	b, err := Install(cache)
	if err != nil {
		t.Fatal(err)
	}
	if a != b {
		t.Errorf("installed twice: %s, %s", a, b)
	}
	for _, f := range []string{"plugin/xf.lua", "lsp/xf.lua", "lua/xf.lua"} {
		if _, err := os.Stat(filepath.Join(a, f)); err != nil {
			t.Error(err)
		}
	}
	entries, _ := os.ReadDir(cache)
	if len(entries) != 1 {
		t.Errorf("cache has %d entries, want 1", len(entries))
	}
}

// TestTermEnv starts neovim as xf web's terminal tab would have it, with
// no config of its own: it loads xf's plugin and enables the language
// server.
func TestTermEnv(t *testing.T) {
	rt, err := Install(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	fail := testutil.FakeCLI(t, "xf-fail")
	env, err := TermEnv(rt, []string{fail, "lsp"})
	if err != nil {
		t.Fatal(err)
	}
	for _, kv := range env {
		k, v, _ := strings.Cut(kv, "=")
		t.Setenv(k, v)
	}
	var got struct {
		Loaded  bool
		LSPCmd  []string
		Enabled bool
		Wins    int
	}
	lua := `
vim.api.nvim_create_autocmd("VimEnter", { once = true, callback = function()
  vim.schedule(function()
    report({
      Loaded = vim.g.loaded_xf == true,
      LSPCmd = vim.lsp.config.xf and vim.lsp.config.xf.cmd or {},
      Enabled = vim.lsp.is_enabled("xf"),
      Wins = #vim.api.nvim_tabpage_list_wins(0),
    })
    vim.cmd("qa!")
  end)
end })
`
	runLua(t, t.TempDir(), nil, lua, &got)
	if !got.Loaded || !got.Enabled || !slices.Equal(got.LSPCmd, []string{fail, "lsp"}) || got.Wins != 1 {
		t.Errorf("plugin loaded %v, language server %q enabled %v, %d windows; want true, [%s lsp], true, 1",
			got.Loaded, got.LSPCmd, got.Enabled, got.Wins, fail)
	}
}
