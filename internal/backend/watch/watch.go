// Package watch reports changes to the files that affect a project's
// compilation. Each backend says which files those are with a Spec.
package watch

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/fsnotify/fsnotify"
)

// Spec says which files under a project's root affect its compilation.
type Spec struct {
	// Dirs are the directories watched recursively, including directories
	// created later. Nil watches every directory at the root except Skip.
	Dirs []string
	// Skip are root directories left out when Dirs is nil, such as build
	// output.
	Skip []string
	// Exts are the file types under the directories that count.
	Exts map[string]bool
	// RootFiles are the files directly in the root that count.
	RootFiles []string
	// AnyFile counts every file, and every folder made or removed, under
	// the directories and in the root, whatever Exts and RootFiles say.
	AnyFile bool
	// Hidden watches dot-folders and dotfiles (other than .git and Skip).
	Hidden bool
}

// counts says whether a file called name, under the directories, counts.
func (s Spec) counts(name string) bool {
	return s.AnyFile || s.Exts[strings.ToLower(filepath.Ext(name))]
}

// Watch reports changes to the files spec names: anything with one of its
// extensions under its directories, plus its root files. Bursts of events,
// such as an editor's save dance of backup, write and rename, are debounced
// into one notification. The channel is closed when ctx is done.
func Watch(ctx context.Context, root string, spec Spec, debounce time.Duration) (<-chan struct{}, error) {
	w, err := fsnotify.NewWatcher()
	if err != nil {
		return nil, err
	}
	if err := w.Add(root); err != nil {
		_ = w.Close()
		return nil, err
	}
	for _, d := range spec.dirs(root) {
		if err := spec.addTree(w, filepath.Join(root, d)); err != nil {
			_ = w.Close()
			return nil, err
		}
	}

	return watchEvents(ctx, root, spec, debounce, w.Events, w.Errors, func(dir string) error {
		return spec.addTree(w, dir)
	}, func() {
		_ = w.Close()
	}), nil
}

// watchEvents runs Watch's event and debounce loop on arbitrary event and
// error channels so timing behavior can be tested deterministically with
// virtual time instead of wall-clock sleeps against real OS disk I/O.
func watchEvents(ctx context.Context, root string, spec Spec, debounce time.Duration, events <-chan fsnotify.Event, errs <-chan error, addTree func(string) error, onClose func()) <-chan struct{} {
	out := make(chan struct{}, 1)
	go func() {
		defer close(out)
		if onClose != nil {
			defer onClose()
		}
		timer := time.NewTimer(debounce)
		timer.Stop()
		for {
			select {
			case <-ctx.Done():
				timer.Stop()
				return
			case ev, ok := <-events:
				if !ok {
					return
				}
				if ev.Has(fsnotify.Create) && spec.isWatchedDir(root, ev.Name) {
					if addTree != nil {
						_ = addTree(ev.Name)
					}
					// Files written before it was watched have no events.
					if spec.holdsWatchedFile(ev.Name) {
						timer.Reset(debounce)
					}
				}
				if spec.relevant(root, ev) {
					timer.Reset(debounce)
				}
			case _, ok := <-errs:
				if !ok {
					return
				}
			case <-timer.C:
				select {
				case out <- struct{}{}:
				default: // a notification is already pending
				}
			}
		}
	}()
	return out
}

// Walk visits every file under root that spec names, in a fixed order, with
// its path relative to root: the files a change to which Watch reports.
func (s Spec) Walk(root string, visit func(rel string, info fs.FileInfo)) error {
	for _, name := range s.RootFiles {
		if info, err := os.Stat(filepath.Join(root, name)); err == nil && !info.IsDir() {
			visit(name, info)
		}
	}
	dirs := slices.Clone(s.dirs(root))
	slices.Sort(dirs)
	for _, d := range dirs {
		top := filepath.Join(root, d)
		err := filepath.WalkDir(top, func(path string, e fs.DirEntry, err error) error {
			if err != nil {
				if errors.Is(err, fs.ErrNotExist) {
					return nil
				}
				return err
			}
			name := e.Name()
			if path != top && ignoredName(name) {
				if e.IsDir() {
					return filepath.SkipDir
				}
				return nil
			}
			if e.IsDir() || isEditorTempFile(name) || !s.counts(name) {
				return nil
			}
			info, err := e.Info()
			if err != nil {
				return nil // gone since it was listed
			}
			rel, _ := filepath.Rel(root, path)
			visit(rel, info)
			return nil
		})
		if err != nil {
			return err
		}
	}
	return nil
}

// dirs are the root directories to watch.
func (s Spec) dirs(root string) []string {
	if s.Dirs != nil {
		return s.Dirs
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		return nil
	}
	var out []string
	for _, e := range entries {
		if e.IsDir() && s.watchesAll(e.Name()) {
			out = append(out, e.Name())
		}
	}
	return out
}

// skipDir reports whether a directory named name is left out of watching.
func (s Spec) skipDir(name string) bool {
	if strings.EqualFold(name, ".git") || name == "node_modules" || slices.Contains(s.Skip, name) {
		return true
	}
	return !s.Hidden && strings.HasPrefix(name, ".")
}

// watchesAll reports whether top, a root directory, is watched when Dirs
// is nil.
func (s Spec) watchesAll(top string) bool {
	return !s.skipDir(top)
}

// addTree watches dir and every directory below it. A missing dir is fine:
// not every project has includes/. One unreadable or vanished subdirectory
// (or an OS watch limit) is skipped rather than stopping the watcher.
func (s Spec) addTree(w *fsnotify.Watcher, dir string) error {
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			if path == dir {
				return err
			}
			return nil
		}
		if !d.IsDir() {
			return nil
		}
		if path != dir && s.skipDir(d.Name()) {
			return filepath.SkipDir
		}
		_ = w.Add(path)
		return nil
	})
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

// holdsWatchedFile reports whether dir, or a directory below it, holds a
// file with one of the spec's extensions.
func (s Spec) holdsWatchedFile(dir string) bool {
	found := false
	_ = filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		switch {
		case err != nil:
			return nil
		case path != dir && d.IsDir() && s.skipDir(d.Name()):
			return filepath.SkipDir
		case path != dir && !d.IsDir() && ((!s.Hidden && ignoredName(d.Name())) || isEditorTempFile(d.Name())):
			return nil
		case !d.IsDir() && s.counts(d.Name()):
			found = true
			return filepath.SkipAll
		}
		return nil
	})
	return found
}

// isWatchedDir reports whether path is a directory inside one of the
// watched directories.
func (s Spec) isWatchedDir(root, path string) bool {
	rel, err := filepath.Rel(root, path)
	if err != nil || rel == "." || strings.HasPrefix(rel, "..") {
		return false
	}
	parts := strings.Split(filepath.ToSlash(rel), "/")
	if s.Dirs != nil {
		if !slices.Contains(s.Dirs, parts[0]) {
			return false
		}
		for _, part := range parts[1:] {
			if s.skipDir(part) {
				return false
			}
		}
	} else {
		for _, part := range parts {
			if s.skipDir(part) {
				return false
			}
		}
	}
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}

// relevant reports whether an event should trigger a recompile.
func (s Spec) relevant(root string, ev fsnotify.Event) bool {
	if ev.Op == fsnotify.Chmod {
		return false
	}
	// Windows reports a folder's timestamp updates as a Write on the
	// folder, sometimes long after its contents changed. Files raise their
	// own events, and folders made or removed come as Create, Remove or
	// Rename, so a Write on a folder never counts.
	if ev.Op == fsnotify.Write {
		if info, err := os.Stat(ev.Name); err == nil && info.IsDir() {
			return false
		}
	}
	base := filepath.Base(ev.Name)
	if isEditorTempFile(base) {
		return false
	}
	if samePath(filepath.Dir(ev.Name), filepath.Clean(root)) {
		if s.AnyFile {
			return !strings.EqualFold(base, ".git") && !slices.Contains(s.Skip, base)
		}
		return slices.Contains(s.RootFiles, base)
	}
	if strings.EqualFold(base, ".git") || base == "node_modules" || slices.Contains(s.Skip, base) {
		return false
	}
	if !s.Hidden && strings.HasPrefix(base, ".") {
		return false
	}
	return s.counts(base)
}

func ignoredName(name string) bool {
	return name == "node_modules" || strings.HasPrefix(name, ".")
}

// isEditorTempFile matches files editors create while saving: vim's 4913
// write probe, backups ending in ~, and swap files.
func isEditorTempFile(name string) bool {
	switch {
	case name == "4913", strings.HasSuffix(name, "~"):
		return true
	case strings.HasSuffix(name, ".swp"), strings.HasSuffix(name, ".swx"), strings.HasSuffix(name, ".swo"):
		return true
	}
	return false
}

// samePath compares two cleaned paths as the filesystem does: ignoring
// case on Windows, where c:\proj and C:\Proj are one directory.
func samePath(a, b string) bool {
	if runtime.GOOS == "windows" {
		return strings.EqualFold(a, b)
	}
	return a == b
}
