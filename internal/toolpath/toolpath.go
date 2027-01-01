// Package toolpath finds the programs installed while xf runs. A process
// keeps the PATH it was started with, so one that was running when Homebrew,
// Node.js or the Google Cloud CLI was installed can't see the folder they
// went to, though a new terminal can.
package toolpath

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"sync"
)

var mu sync.Mutex

// Refresh adds to this process's PATH the folders a terminal opened now
// would have and it lacks, after its own, so nothing found already changes.
// It says whether there were any. On macOS and Linux it starts the user's
// login shell, which takes up to a second or so: call it when a program is
// missing, not before each lookup.
func Refresh(ctx context.Context) bool {
	mu.Lock()
	defer mu.Unlock()
	now, err := userPath(ctx)
	if err != nil {
		return false
	}
	old := os.Getenv("PATH")
	merged := merge(old, now)
	if merged == old {
		return false
	}
	return os.Setenv("PATH", merged) == nil
}

// merge is path with the absolute folders of more it lacks after its own.
func merge(path, more string) string {
	dirs := filepath.SplitList(path)
	for _, d := range filepath.SplitList(more) {
		if filepath.IsAbs(d) && !slices.Contains(dirs, d) {
			dirs = append(dirs, d)
			if path != "" {
				path += string(os.PathListSeparator)
			}
			path += d
		}
	}
	return path
}
