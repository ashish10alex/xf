// Package jstest runs xf web's JavaScript tests, the *.test.js files beside
// it. It is a package of its own, and imports nothing of xf's, so go test's
// cache keeps its result until a JavaScript file changes: the Go tests in
// internal/web run again whenever any package they use does.
package jstest

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// TestJS runs the page's JavaScript tests (*.test.js) with node, so
// go test ./... checks the page too. It is skipped where node isn't on PATH.
func TestJS(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is not on PATH")
	}
	// go test's cache only knows the files this process opens: reading
	// every file node will read makes a change to one run the tests again.
	var tests []string
	for _, dir := range []string{"assets", "jstest"} {
		err := filepath.WalkDir(filepath.Join("..", dir), func(path string, d os.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasSuffix(path, "js") && !strings.HasSuffix(path, ".json") {
				return err
			}
			if _, err := os.ReadFile(path); err != nil {
				return err
			}
			if strings.HasSuffix(path, ".test.js") {
				tests = append(tests, path)
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}

	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	defer cancel()
	// node runs a process per file, by default one fewer than the CPUs at a
	// time. go test runs other packages beside this one, so it takes a third.
	procs := max(2, runtime.NumCPU()/3)
	args := append([]string{"--import", "./setup.js", "--test", fmt.Sprintf("--test-concurrency=%d", procs)}, tests...)
	out, err := exec.CommandContext(ctx, node, args...).CombinedOutput()
	if err != nil {
		t.Fatalf("node --test: %v\n%s", err, out)
	}
}
