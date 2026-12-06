// Package nvim holds xf's neovim runtime (plugin/, lsp/ and lua/, embedded
// so a neovim started in xf web's terminal tab gets xf lsp and sqlx
// filetype without installing the plugin).
package nvim

import (
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
)

//go:embed plugin lsp lua site
var runtime embed.FS

// Install writes the embedded runtime into a directory under cache named
// for its contents, unless an earlier xf already did, and returns it.
func Install(cache string) (string, error) {
	sum := sha256.New()
	err := fs.WalkDir(runtime, ".", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := runtime.ReadFile(path)
		if err != nil {
			return err
		}
		_, _ = fmt.Fprintf(sum, "%s\x00%d\x00", path, len(b))
		_, _ = sum.Write(b)
		return nil
	})
	if err != nil {
		return "", err
	}
	dir := filepath.Join(cache, "nvim-"+hex.EncodeToString(sum.Sum(nil))[:12])
	if _, err := os.Stat(filepath.Join(dir, "lua", "xf.lua")); err == nil {
		return dir, nil
	}
	if err := os.MkdirAll(cache, 0o755); err != nil {
		return "", err
	}
	tmp, err := os.MkdirTemp(cache, "nvim-tmp-")
	if err != nil {
		return "", err
	}
	defer func() { _ = os.RemoveAll(tmp) }()
	err = fs.WalkDir(runtime, ".", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		target := filepath.Join(tmp, filepath.FromSlash(path))
		if d.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		b, err := runtime.ReadFile(path)
		if err != nil {
			return err
		}
		return os.WriteFile(target, b, 0o644)
	})
	if err != nil {
		return "", err
	}
	if err := os.Rename(tmp, dir); err != nil {
		if _, statErr := os.Stat(filepath.Join(dir, "lua", "xf.lua")); statErr == nil {
			return dir, nil // another xf installed it first
		}
		return "", err
	}
	return dir, nil
}

// TermEnv is what a shell in xf web's terminal tab gets added to its
// environment, so a neovim started there loads xf's plugin and language
// server from rt, the directory Install returned (site/…/xf_terminal.lua).
// lsp is the language server command.
func TermEnv(rt string, lsp []string) ([]string, error) {
	opts, err := json.Marshal(map[string]any{"runtime": rt, "lsp_cmd": lsp})
	if err != nil {
		return nil, err
	}
	// Set, XDG_DATA_DIRS replaces neovim's default rather than adding to it.
	dirs := os.Getenv("XDG_DATA_DIRS")
	if dirs == "" {
		dirs = "/usr/local/share" + string(os.PathListSeparator) + "/usr/share"
	}
	return []string{
		"XDG_DATA_DIRS=" + filepath.Join(rt, "site") + string(os.PathListSeparator) + dirs,
		"XF_NVIM=" + string(opts),
	}, nil
}
