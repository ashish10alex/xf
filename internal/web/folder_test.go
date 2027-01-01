package web

import (
	"context"
	"testing"
)

func TestLangOf(t *testing.T) {
	for file, want := range map[string]string{
		"a.sqlx": "sqlx", "a.mjs": "js", "a.jsx": "js", "src/a.TS": "typescript", "a.tsx": "typescript",
		"main.go": "go", "lib.rs": "rust", "site.css": "css", "site.scss": "css", "index.html": "html",
		"Dockerfile": "dockerfile", "build/Dockerfile.dev": "dockerfile", "api.dockerfile": "dockerfile",
		"a.txt": "", "Makefile": "",
	} {
		if got := langOf(file); got != want {
			t.Errorf("langOf(%q) = %q, want %q", file, got, want)
		}
	}
}

// A plain folder with more files than the tree lists isn't watched; what
// the watcher skips doesn't count.
func TestMoreFilesThan(t *testing.T) {
	root := t.TempDir()
	writeTree(t, root, map[string]string{
		"a.txt": "", "b/c.txt": "",
		"node_modules/a/i.js": "", "b/node_modules/a/i.js": "",
	})
	ctx, cancel := context.WithCancel(t.Context())
	// The root, a.txt, b and b/c.txt.
	if moreFilesThan(ctx, root, 4) {
		t.Error("more than 4, want the 4 there are")
	}
	if !moreFilesThan(ctx, root, 3) {
		t.Error("not more than 3, want 4")
	}
	cancel()
	if !moreFilesThan(ctx, root, 100) {
		t.Error("counted a folder after its project closed")
	}
}
