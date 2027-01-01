//go:build darwin || linux

package toolpath

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// A program installed to a folder the login shell has since put on PATH is
// found, without restarting xf.
func TestRefreshFindsWhatWasInstalledSince(t *testing.T) {
	home, bin := t.TempDir(), t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("SHELL", "/bin/sh")
	t.Setenv("ENV", "")
	const tool = "xf-test-new-tool"
	if err := os.WriteFile(filepath.Join(bin, tool), []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", os.Getenv("PATH")) // put back after the test
	Refresh(context.Background())
	if _, err := exec.LookPath(tool); err == nil {
		t.Fatal("found before any shell knows of it")
	}
	if err := os.WriteFile(filepath.Join(home, ".profile"), []byte("PATH=\""+bin+":$PATH\"; export PATH\necho welcome\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if !Refresh(context.Background()) {
		t.Error("Refresh found no new folder")
	}
	if got, err := exec.LookPath(tool); err != nil || got != filepath.Join(bin, tool) {
		t.Errorf("found %q, %v", got, err)
	}
	if Refresh(context.Background()) {
		t.Error("the second Refresh found new folders again")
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
