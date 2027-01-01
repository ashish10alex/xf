package main

import (
	"os"
	"path/filepath"
	"testing"
)

// The app's first start may be xf's first on this Mac, with no state
// folder yet; later ones add to the log.
func TestOpenAppLog(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "state", "xf")
	for _, line := range []string{"one\n", "two\n"} {
		f, err := openAppLog(dir)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.WriteString(line); err != nil {
			t.Fatal(err)
		}
		if err := f.Close(); err != nil {
			t.Fatal(err)
		}
	}
	if b, err := os.ReadFile(filepath.Join(dir, "app.log")); err != nil || string(b) != "one\ntwo\n" {
		t.Errorf("app.log = %q, %v", b, err)
	}
}
