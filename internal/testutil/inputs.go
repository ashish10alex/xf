package testutil

import (
	"io/fs"
	"os"
	"path/filepath"
	"testing"
)

// ReadInputs reads the files at paths, and every file under those that are
// folders. Call it for files of this repo that a test hands to another
// program: go test's cache only knows the files the test itself opens, so
// without it a change to one leaves the old result standing.
func ReadInputs(t testing.TB, paths ...string) {
	t.Helper()
	for _, p := range paths {
		err := filepath.WalkDir(p, func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return err
			}
			_, err = os.ReadFile(path)
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
	}
}

// moduleRoot is the folder of the go.mod above the test's own folder.
func moduleRoot(t testing.TB) string {
	t.Helper()
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir
		}
		up := filepath.Dir(dir)
		if up == dir {
			t.Fatal("no go.mod above the test's folder")
		}
		dir = up
	}
}
