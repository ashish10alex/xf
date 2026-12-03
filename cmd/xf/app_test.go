package main

import (
	"strings"
	"testing"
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
