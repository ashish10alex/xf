//go:build unix

package config

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

// The umask limits a new file's permissions, and not those a file has.
func TestWriteFileUmask(t *testing.T) {
	defer syscall.Umask(syscall.Umask(0o077))
	path := filepath.Join(t.TempDir(), "config.json")
	for _, want := range []os.FileMode{0o600, 0o644} {
		if err := WriteFile(path, []byte("{}")); err != nil {
			t.Fatal(err)
		}
		if fi, err := os.Stat(path); err != nil || fi.Mode().Perm() != want {
			t.Errorf("permissions %v, %v; want %v", fi.Mode(), err, want)
		}
		if err := os.Chmod(path, 0o644); err != nil {
			t.Fatal(err)
		}
	}
}
