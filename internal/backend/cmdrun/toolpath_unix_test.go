//go:build darwin || linux

package cmdrun

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ashish10alex/xf/internal/toolpath"
)

// A program installed since xf started runs, and finds the ones beside it,
// as the Dataform CLI needs node. xf's own PATH stays as it was.
func TestRunsWhatWasInstalledSince(t *testing.T) {
	home, bin := t.TempDir(), t.TempDir()
	for name, script := range map[string]string{"xf-test-cli": "xf-test-node \"$PWD\"", "xf-test-node": "echo node in $1"} {
		if err := os.WriteFile(filepath.Join(bin, name), []byte("#!/bin/sh\n"+script+"\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("HOME", home)
	t.Setenv("SHELL", "/bin/sh")
	t.Setenv("ENV", "")
	profile := filepath.Join(home, ".profile")
	t.Cleanup(func() { toolpath.Refresh(context.Background()) }) // drops the folder again
	if _, err := Command(t.Context(), "xf-test-cli").Output(); err == nil {
		t.Fatal("it ran before it was found")
	}
	own := os.Getenv("PATH")
	if err := os.WriteFile(profile, []byte("unset HISTFILE\nPATH=\"$PATH:"+bin+"\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if !toolpath.Refresh(t.Context()) {
		t.Fatal("the new folder wasn't found")
	}
	if err := os.Remove(profile); err != nil {
		t.Fatal(err)
	}
	dir, err := filepath.EvalSymlinks(home)
	if err != nil {
		t.Fatal(err)
	}
	want := "node in " + dir
	cmd := Command(t.Context(), "xf-test-cli")
	cmd.Dir = dir
	if out, err := cmd.Output(); err != nil || strings.TrimSpace(string(out)) != want {
		t.Errorf("Command: %q, %v, want %q", out, err, want)
	}
	for _, color := range []bool{false, true} {
		r, err := Start(t.Context(), filepath.Join(bin, "xf-test-cli"), "cli", dir, nil, color)
		if err != nil {
			t.Fatal(err)
		}
		var lines []string
		for l := range r.Lines {
			lines = append(lines, l)
		}
		if res := <-r.Done; res.ExitCode != 0 || strings.Join(lines, "\n") != want {
			t.Errorf("Start with color %v: %q, %+v, want %q", color, lines, res, want)
		}
	}
	if os.Getenv("PATH") != own {
		t.Error("xf's own PATH changed")
	}
}
