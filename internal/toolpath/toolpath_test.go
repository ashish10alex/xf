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
	"sync/atomic"
	"testing"
	"testing/synctest"
)

func list(dirs ...string) string { return strings.Join(dirs, string(os.PathListSeparator)) }

// forget drops the folders a test found.
func forget(t *testing.T) {
	t.Helper()
	clear := func() { mu.Lock(); extra = nil; mu.Unlock() }
	clear()
	t.Cleanup(clear)
}

// found has Refresh find dirs.
func found(dirs ...string) bool {
	return refresh(context.Background(), func(context.Context) (string, error) { return list(dirs...), nil })
}

// What is missing is cleaned and comes once, and a relative folder never.
func TestMissing(t *testing.T) {
	root := t.TempDir()
	a, b, c := filepath.Join(root, "a"), filepath.Join(root, "b"), filepath.Join(root, "c")
	slash := string(filepath.Separator)
	for _, tt := range []struct {
		path, more string
		want       []string
	}{
		{list(a, b), list(b, c, "bin", c, a), []string{c}},
		{list(a, b), list(b, a), nil},
		{list(a+slash, b), list(a, b+slash, c+slash, c), []string{c}},
		{"", list(a, "", b), []string{a, b}},
		{a, "", nil},
	} {
		if got := missing(tt.path, tt.more); !slices.Equal(got, tt.want) {
			t.Errorf("missing(%q, %q) = %q, want %q", tt.path, tt.more, got, tt.want)
		}
	}
	if got := missing(a, strings.ToUpper(a)); (len(got) == 0) != (runtime.GOOS == "windows") {
		t.Errorf("another case of a folder: %q on %s", got, runtime.GOOS)
	}
}

// The folders found are for lookups and children, after xf's own, and go
// once a new terminal wouldn't have them. xf's environment never changes.
func TestFoldersFound(t *testing.T) {
	forget(t)
	own, first, second := t.TempDir(), t.TempDir(), t.TempDir()
	name := "xf-test-tool"
	file := name
	if runtime.GOOS == "windows" {
		file += ".exe"
	}
	for _, d := range []string{first, second} {
		if err := os.WriteFile(filepath.Join(d, file), nil, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", own)
	env := []string{"A=1", "PATH=" + own, "B=2"}
	if got := Environ(env); !slices.Equal(got, env) || Path() != own {
		t.Errorf("before any look: %q, %q", got, Path())
	}
	if _, err := LookPath(name); !errors.Is(err, exec.ErrNotFound) {
		t.Errorf("before any look: %v", err)
	}

	if !found(own, first) || found(own, first) {
		t.Error("want a change the first time alone")
	}
	if got, err := LookPath(name); err != nil || got != filepath.Join(first, file) {
		t.Errorf("found %q, %v", got, err)
	}
	if got, want := Environ(env), []string{"A=1", "PATH=" + list(own, first), "B=2"}; !slices.Equal(got, want) {
		t.Errorf("Environ = %q, want %q", got, want)
	}
	if got := Environ(Environ(env)); !slices.Equal(got, Environ(env)) {
		t.Errorf("added twice: %q", got)
	}
	if env[1] != "PATH="+own || os.Getenv("PATH") != own {
		t.Error("an environment was changed in place")
	}

	// Another look replaces them.
	if !found(second) {
		t.Error("another folder is no change")
	}
	if want := list(own, second); Path() != want {
		t.Errorf("Path = %q, want %q", Path(), want)
	}
	if found(own) != true || Path() != own {
		t.Errorf("with nothing more: %q", Path())
	}

	// What xf's own PATH has comes first.
	found(second)
	t.Setenv("PATH", first)
	if got, _ := LookPath(name); got != filepath.Join(first, file) {
		t.Errorf("found %q, want xf's own first", got)
	}
}

// A look that fails keeps what was found.
func TestFailedRefreshKeepsFolders(t *testing.T) {
	forget(t)
	dir := t.TempDir()
	found(dir)
	before := Path()
	if refresh(context.Background(), func(context.Context) (string, error) { return "", errors.New("no shell") }) || Path() != before {
		t.Errorf("Path = %q, want %q", Path(), before)
	}
}

// Callers at the same time share one shell, which goes on when the one that
// started it gives up.
func TestRefreshIsShared(t *testing.T) {
	forget(t)
	dir := t.TempDir()
	synctest.Test(t, func(t *testing.T) {
		var shells atomic.Int32
		release := make(chan struct{})
		read := func(context.Context) (string, error) {
			shells.Add(1)
			<-release
			return dir, nil
		}
		ctx, cancel := context.WithCancel(t.Context())
		gaveUp := make(chan bool)
		go func() { gaveUp <- refresh(ctx, read) }()
		synctest.Wait()
		var wg sync.WaitGroup
		var changed atomic.Int32
		for range 5 {
			wg.Go(func() {
				if refresh(t.Context(), read) {
					changed.Add(1)
				}
			})
		}
		synctest.Wait()
		cancel()
		if <-gaveUp {
			t.Error("the one that gave up says something changed")
		}
		close(release)
		wg.Wait()
		if shells.Load() != 1 || changed.Load() != 5 {
			t.Errorf("%d shells, %d told of the change, want 1 and 5", shells.Load(), changed.Load())
		}
	})
}
