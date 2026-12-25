//go:build !windows

package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ashish10alex/xf/internal/config"
)

// TestDefaultRepoGitCalls: the default dataformRepo is worked out while a
// project opens in xf web, which the user waits for, so it runs git once,
// for the origin's URL. A git status here can take a second: with
// core.fsmonitor set, it starts git's daemon and waits for it.
func TestDefaultRepoGitCalls(t *testing.T) {
	git, err := exec.LookPath("git")
	if err != nil {
		t.Skip("no git")
	}
	root := t.TempDir()
	for _, args := range [][]string{{"init", "-q"}, {"remote", "add", "origin", "git@example.com:team/shop.git"}} {
		if out, err := exec.Command(git, append([]string{"-C", root}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	bin := t.TempDir()
	log := filepath.Join(bin, "calls")
	script := "#!/bin/sh\necho \"$*\" >> '" + log + "'\nexec '" + git + "' \"$@\"\n"
	if err := os.WriteFile(filepath.Join(bin, "git"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))

	value, from := defaultSetting(config.KeyDataformRepo, config.Loaded{}, root)
	if value != "shop" || from != "origin remote" {
		t.Errorf("dataformRepo = %q from %q, want shop from origin remote", value, from)
	}
	calls, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Split(strings.TrimSpace(string(calls)), "\n"); len(got) != 1 {
		t.Errorf("ran git %d times, want 1:\n%s", len(got), calls)
	}
	if value, from := defaultSetting(config.KeyDataformRepo, config.Loaded{}, t.TempDir()); value != "(unset)" || from != "no origin remote" {
		t.Errorf("outside a repository: %q from %q", value, from)
	}
}
