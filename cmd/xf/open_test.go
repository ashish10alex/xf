package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/ashish10alex/xf/internal/remote"
)

// o opens files in the editor used last; with none, in the editor setting's;
// with none of them, it says there is no editor.
func TestEditorOpener(t *testing.T) {
	showing := func(err error) func(context.Context, string, int) error {
		return func(context.Context, string, int) error { return err }
	}
	boom := errors.New("the editor didn't open it")

	if _, err := editorOpener(showing(nil), "code", "/p")("/p/a.sqlx", 3); err != nil {
		t.Errorf("with an editor: %v", err)
	}
	if _, err := editorOpener(showing(boom), "code", "/p")("/p/a.sqlx", 3); !errors.Is(err, boom) {
		t.Errorf("when the editor fails: %v", err)
	}
	_, err := editorOpener(showing(remote.ErrNoEditor), "", "/p")("/p/a.sqlx", 3)
	if !errors.Is(err, remote.ErrNoEditor) || err.Error() != "no editor connected" {
		t.Errorf("with no editor at all: %v", err)
	}
	_, err = editorOpener(showing(remote.ErrNoEditor), "xf-no-such-editor", "/p")("/p/a.sqlx", 3)
	if err == nil || !strings.Contains(err.Error(), "xf-no-such-editor isn't on PATH") {
		t.Errorf("with an editor setting that isn't installed: %v", err)
	}
}

// fakeEditors puts empty programs with these names on PATH.
func fakeEditors(t *testing.T, names ...string) {
	t.Helper()
	dir := t.TempDir()
	for _, n := range names {
		if runtime.GOOS == "windows" {
			n += ".bat"
		}
		if err := os.WriteFile(filepath.Join(dir, n), []byte("#!/bin/sh\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", dir)
}

// Terminal editors (vim, nvim, ...) are returned in Opening.Run so xf web
// can tell the user to pick a GUI editor.
func TestOpenWith(t *testing.T) {
	fakeEditors(t, "vim", "nvim")
	root := t.TempDir()

	o, err := openWith("vim", root, "", 0)
	if err != nil || o.Run == nil || o.Run.Dir != root || !slices.Equal(o.Run.Args[1:], []string{root}) {
		t.Errorf("vim on a project: %+v, %v", o, err)
	}
	if o, err := openWith("nvim", root, filepath.Join(root, "a.sqlx"), 3); err != nil || o.Run == nil {
		t.Errorf("nvim: %+v, %v", o, err)
	}
}

// Without the editor setting, $VISUAL wins over $EDITOR, and VS Code is
// the default.
func TestDefaultEditor(t *testing.T) {
	env := map[string]string{}
	getenv := func(k string) string { return env[k] }
	if e, _ := defaultEditor(getenv); e != "code" {
		t.Errorf("with neither: %q", e)
	}
	env["EDITOR"] = "vim"
	if e, src := defaultEditor(getenv); e != "vim" || src != "$EDITOR" {
		t.Errorf("with $EDITOR: %q from %s", e, src)
	}
	env["VISUAL"] = " nvim "
	if e, src := defaultEditor(getenv); e != "nvim" || src != "$VISUAL" {
		t.Errorf("with both: %q from %s", e, src)
	}
}

// The editor setting's command gets the project's folder and, for editors
// xf knows, the file at its 1-based line; without a file, the folder alone.
func TestEditorArgs(t *testing.T) {
	for _, c := range []struct {
		editor, file string
		want         []string
		kind         editorKind
	}{
		{"code", "/p/a.sqlx", []string{"code", "/p", "--goto", "/p/a.sqlx:4"}, editorWindow},
		{"code --reuse-window", "/p/a.sqlx", []string{"code", "--reuse-window", "/p", "--goto", "/p/a.sqlx:4"}, editorWindow},
		{"/usr/local/bin/cursor", "/p/a.sqlx", []string{"/usr/local/bin/cursor", "/p", "--goto", "/p/a.sqlx:4"}, editorWindow},
		{"zed", "/p/a.sqlx", []string{"zed", "/p", "/p/a.sqlx:4"}, editorWindow},
		{"nvim", "/p/a.sqlx", []string{"nvim", "+4", "/p/a.sqlx"}, editorTerminal},
		{"vim", "/p/a.sqlx", []string{"vim", "+4", "/p/a.sqlx"}, editorTerminal},
		{"hx", "/p/a.sqlx", []string{"hx", "/p/a.sqlx:4"}, editorTerminal},
		{"idea", "/p/a.sqlx", []string{"idea", "/p/a.sqlx"}, editorWindow},
		{"code", "", []string{"code", "/p"}, editorWindow},
		{"idea", "", []string{"idea", "/p"}, editorWindow},
		{"nvim", "", []string{"nvim", "/p"}, editorTerminal},
		{"vim", "", []string{"vim", "/p"}, editorTerminal},
	} {
		got, kind := editorArgs(c.editor, "/p", c.file, 3)
		if !slices.Equal(got, c.want) || kind != c.kind {
			t.Errorf("editorArgs(%q, %q) = %q, kind %v; want %q, %v", c.editor, c.file, got, kind, c.want, c.kind)
		}
	}
}

// xf web offers only editors with a window of their own, on PATH.
func TestBrowserEditorErr(t *testing.T) {
	for _, editor := range []string{"nvim", "vim -u NONE", "hx", ""} {
		if browserEditorErr(editor) == nil {
			t.Errorf("%q: no error, want refused", editor)
		}
	}
	if err := browserEditorErr("xf-no-such-editor"); err == nil || !strings.Contains(err.Error(), "isn't on PATH") {
		t.Errorf("missing editor: %v", err)
	}
	if runtime.GOOS != "windows" {
		if err := browserEditorErr("true --flag"); err != nil {
			t.Errorf("a window editor on PATH: %v", err)
		}
	}
}
