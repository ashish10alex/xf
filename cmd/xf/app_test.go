package main

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// A folder given without --dir is refused, not taken as the default
// ~/Applications, where uninstall would remove the real app.
func TestAppArgs(t *testing.T) {
	for _, args := range [][]string{{"install", "/tmp/x"}, {"uninstall", "/tmp/x"}} {
		if err := runApp(args); err == nil || !strings.Contains(err.Error(), "unexpected arguments") {
			t.Errorf("xf app %v: %v", args, err)
		}
	}
	if err := runApp([]string{"--web-auto-exit-seconds", "soon"}); err == nil || !strings.Contains(err.Error(), "web-auto-exit-seconds") {
		t.Errorf("bad --web-auto-exit-seconds: %v", err)
	}
}

func TestParseEnv(t *testing.T) {
	out := []byte("Last login: today\nwelcome!\n__xf_env__PATH=/opt/homebrew/bin:/usr/bin\x00HOME=/Users/me\x00PWD=/\x00SHLVL=2\x00_=/usr/bin/env\x00MULTI=a\nb\x00junk\x00")
	env, ok := parseEnv(out, "__xf_env__")
	if !ok {
		t.Fatal("no environment")
	}
	if env["PATH"] != "/opt/homebrew/bin:/usr/bin" || env["HOME"] != "/Users/me" || env["MULTI"] != "a\nb" {
		t.Errorf("env = %v", env)
	}
	for _, k := range []string{"PWD", "SHLVL", "_", "junk"} {
		if _, ok := env[k]; ok {
			t.Errorf("%s kept", k)
		}
	}
	if _, ok := parseEnv([]byte("PATH=/x\x00"), "__xf_env__"); ok {
		t.Error("output without the mark read")
	}
}

func TestLoginEnvCache(t *testing.T) {
	dir := t.TempDir()
	home := filepath.Join(dir, "home")
	if err := os.MkdirAll(home, 0o755); err != nil {
		t.Fatal(err)
	}
	zshrc := filepath.Join(home, ".zshrc")
	if err := os.WriteFile(zshrc, []byte("export PATH=/a:$PATH\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cachePath := filepath.Join(dir, "cache", "login-env.json")
	files := shellRCFiles("/bin/zsh", home, "")
	stamps := stampEnvFiles(files)

	if _, ok := readLoginEnvCache(cachePath, "/bin/zsh", home, "me", stamps); ok {
		t.Fatal("missing cache file reported a hit")
	}

	want := loginEnvCache{
		Shell: "/bin/zsh",
		Home:  home,
		User:  "me",
		Files: stamps,
		Saved: time.Now().UTC().Truncate(time.Second),
		Env:   map[string]string{"PATH": "/a:/usr/bin", "FOO": "bar"},
	}
	if err := writeLoginEnvCache(cachePath, want); err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" {
		if fi, err := os.Stat(cachePath); err != nil || fi.Mode().Perm() != 0o600 {
			t.Errorf("cache mode = %v (%v), want 0600", fi.Mode().Perm(), err)
		}
	}
	got, ok := readLoginEnvCache(cachePath, "/bin/zsh", home, "me", stamps)
	if !ok || got.Env["PATH"] != "/a:/usr/bin" || got.Env["FOO"] != "bar" {
		t.Fatalf("cache hit = %v, %+v", ok, got)
	}
	if _, ok := readLoginEnvCache(cachePath, "/bin/bash", home, "me", stamps); ok {
		t.Error("different shell hit the cache")
	}
	if _, ok := readLoginEnvCache(cachePath, "/bin/zsh", home, "other", stamps); ok {
		t.Error("different user hit the cache")
	}

	// Editing .zshrc invalidates the cache immediately.
	if err := os.WriteFile(zshrc, []byte("export PATH=/a:/b:$PATH\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, ok := readLoginEnvCache(cachePath, "/bin/zsh", home, "me", stampEnvFiles(files)); ok {
		t.Error("edited .zshrc still hit the cache")
	}
}
