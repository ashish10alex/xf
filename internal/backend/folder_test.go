package backend

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDetectOrFolder(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	notes := filepath.Join(home, "notes")
	if err := os.Mkdir(notes, 0o755); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(notes, "a.md")
	if err := os.WriteFile(file, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if got, err := DetectOrFolder(notes, Folder); got != Folder || err != nil {
		t.Errorf("a folder = %q, %v", got, err)
	}
	// Only asked for by name: a folder is never what Detect finds.
	if got, err := DetectOrFolder(notes, ""); !errors.Is(err, ErrNoProject) {
		t.Errorf("with no tool named = %q, %v; want no project", got, err)
	}
	t.Chdir(notes)
	if err := CheckFolder("."); err != nil {
		t.Errorf("a relative folder: %v", err)
	}
	// On a disk that takes any case, home in another is home still.
	if upper := filepath.Join(filepath.Dir(home), strings.ToUpper(filepath.Base(home))); upper != home {
		if _, err := os.Stat(upper); err == nil && CheckFolder(upper) == nil {
			t.Errorf("opened the home folder as %s", upper)
		}
	}
	for _, c := range []struct{ name, dir, errHas string }{
		{"the home folder, relatively", "..", "whole home folder"},
		{"the home folder", home, "whole home folder"},
		{"a disk", filepath.VolumeName(home) + string(filepath.Separator), "whole disk"},
		{"a file", file, "not a folder"},
		{"nothing", filepath.Join(home, "nope"), "nope"},
	} {
		if _, err := DetectOrFolder(c.dir, Folder); err == nil || !strings.Contains(err.Error(), c.errHas) {
			t.Errorf("%s: err = %v, want %q", c.name, err, c.errHas)
		}
	}
}
