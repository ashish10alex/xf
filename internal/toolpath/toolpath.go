// Package toolpath finds the programs installed while xf runs. A process
// keeps the PATH it was started with, so one that was running when Homebrew,
// Node.js or the Google Cloud CLI was installed can't see the folder they
// went to, though a new terminal can.
//
// The folders found are kept here, never put in xf's own environment:
// setting a variable while another thread reads one can crash the macOS app,
// whose AppKit and WebKit threads do. So a program that may be new is looked
// up with LookPath, and one that runs it, or that itself needs a new program
// (the Dataform CLI needs node), gets its environment from Environ.
package toolpath

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
)

var (
	mu sync.Mutex
	// extra are the folders a terminal opened now would have on its PATH
	// and xf lacks, as last looked.
	extra []string
	// looking is the look under way, nil for none.
	looking *look
)

// look is one reading of the user's PATH.
type look struct {
	done    chan struct{}
	changed bool // once done
}

// Refresh looks for the folders a terminal opened now would have on its PATH
// and xf lacks, in place of those found before. It says whether they
// changed. On macOS and Linux it starts the user's login shell, which takes
// up to a second or so: call it when a program is missing, not before each
// lookup. Callers at the same time share one shell.
func Refresh(ctx context.Context) bool { return refresh(ctx, userPath) }

func refresh(ctx context.Context, userPath func(context.Context) (string, error)) bool {
	mu.Lock()
	l := looking
	if l == nil {
		l = &look{done: make(chan struct{})}
		looking = l
		// Not ctx, which is one caller's; the shell has its own time limit.
		go func() {
			path, err := userPath(context.WithoutCancel(ctx))
			mu.Lock()
			defer mu.Unlock()
			if err == nil {
				now := missing(os.Getenv("PATH"), path)
				l.changed = !slices.Equal(now, extra)
				extra = now
			}
			looking = nil
			close(l.done)
		}()
	}
	mu.Unlock()
	select {
	case <-l.done:
		return l.changed
	case <-ctx.Done():
		return false
	}
}

// missing are the absolute folders of more that path lacks, each once.
func missing(path, more string) []string {
	seen := map[string]bool{}
	for _, d := range filepath.SplitList(path) {
		seen[folderKey(d)] = true
	}
	var out []string
	for _, d := range filepath.SplitList(more) {
		if k := folderKey(d); filepath.IsAbs(d) && !seen[k] {
			seen[k] = true
			out = append(out, filepath.Clean(d))
		}
	}
	return out
}

// folderKey is d as two spellings of one folder share it.
func folderKey(d string) string {
	d = filepath.Clean(d)
	if runtime.GOOS == "windows" {
		d = strings.ToLower(d)
	}
	return d
}

func folders() []string {
	mu.Lock()
	defer mu.Unlock()
	return extra // replaced, never changed
}

// LookPath is exec.LookPath, which then looks in the folders Refresh found.
func LookPath(name string) (string, error) {
	path, err := exec.LookPath(name)
	if err == nil || !errors.Is(err, exec.ErrNotFound) || filepath.Base(name) != name {
		return path, err
	}
	for _, d := range folders() {
		if p, err := exec.LookPath(filepath.Join(d, name)); err == nil {
			return p, nil
		}
	}
	return path, err
}

// Path is the PATH Environ gives: xf's own, then the folders Refresh found.
func Path() string { return extend(os.Getenv("PATH"), folders()) }

// Environ is env, a program's environment, with the folders Refresh found
// added to the end of its PATH: env itself when there are none.
func Environ(env []string) []string {
	more := folders()
	if len(more) == 0 {
		return env
	}
	for i := len(env) - 1; i >= 0; i-- { // the last of two counts
		k, v, _ := strings.Cut(env[i], "=")
		if k == "PATH" || runtime.GOOS == "windows" && strings.EqualFold(k, "PATH") {
			out := slices.Clone(env)
			out[i] = k + "=" + extend(v, more)
			return out
		}
	}
	return append(slices.Clone(env), "PATH="+extend("", more))
}

// extend is path with those of more it lacks at the end.
func extend(path string, more []string) string {
	const sep = string(os.PathListSeparator)
	add := missing(path, strings.Join(more, sep))
	if len(add) == 0 {
		return path
	}
	if path != "" {
		path += sep
	}
	return path + strings.Join(add, sep)
}
