package watch

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"testing/synctest"
	"time"

	"github.com/fsnotify/fsnotify"
)

const testDebounce = 50 * time.Millisecond

// dataformSpec is what the Dataform backend watches.
var dataformSpec = Spec{
	Dirs:      []string{"definitions", "includes"},
	Exts:      map[string]bool{".sqlx": true, ".js": true, ".sql": true, ".json": true, ".yaml": true, ".yml": true, ".ipynb": true},
	RootFiles: []string{"workflow_settings.yaml"},
}

func newProject(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	for _, d := range []string{"definitions/sub", "includes", "node_modules/x"} {
		if err := os.MkdirAll(filepath.Join(root, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	write(t, filepath.Join(root, "workflow_settings.yaml"), "defaultProject: p\n")
	return root
}

func write(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// countEvents collects notifications for the given window.
func countEvents(ch <-chan struct{}, window time.Duration) int {
	n := 0
	deadline := time.After(window)
	for {
		select {
		case <-ch:
			n++
		case <-deadline:
			return n
		}
	}
}

func startWatch(t *testing.T, root string) <-chan struct{} {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	ch, err := Watch(ctx, root, dataformSpec, testDebounce)
	if err != nil {
		t.Fatal(err)
	}
	return ch
}

func TestWatchNotifies(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name   string
		change func(t *testing.T, root string)
		want   int
	}{
		{"sqlx in definitions", func(t *testing.T, root string) {
			write(t, filepath.Join(root, "definitions", "a.sqlx"), "select 1")
		}, 1},
		{"nested js", func(t *testing.T, root string) {
			write(t, filepath.Join(root, "definitions", "sub", "b.js"), "//")
		}, 1},
		{"includes", func(t *testing.T, root string) {
			write(t, filepath.Join(root, "includes", "c.js"), "//")
		}, 1},
		{"workflow settings", func(t *testing.T, root string) {
			write(t, filepath.Join(root, "workflow_settings.yaml"), "defaultProject: q\n")
		}, 1},
		{"new directory is watched", func(t *testing.T, root string) {
			d := filepath.Join(root, "definitions", "new")
			if err := os.Mkdir(d, 0o755); err != nil {
				t.Fatal(err)
			}
			// At once, before the watcher has added it: the file is found
			// when it does.
			write(t, filepath.Join(d, "x.sqlx"), "select 1")
		}, 1},
		{"new directory, then a file in it later", func(t *testing.T, root string) {
			d := filepath.Join(root, "definitions", "later")
			if err := os.Mkdir(d, 0o755); err != nil {
				t.Fatal(err)
			}
			time.Sleep(3 * testDebounce)
			write(t, filepath.Join(d, "x.sqlx"), "select 1")
		}, 1},
		{"ignored: swap file, other ext, root file, node_modules, hidden", func(t *testing.T, root string) {
			write(t, filepath.Join(root, "definitions", ".a.sqlx.swp"), "")
			write(t, filepath.Join(root, "definitions", "notes.md"), "")
			write(t, filepath.Join(root, "package.json"), "{}")
			write(t, filepath.Join(root, "node_modules", "x", "y.js"), "")
			write(t, filepath.Join(root, "definitions", ".hidden.sqlx"), "")
		}, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			root := newProject(t)
			ch := startWatch(t, root)
			tt.change(t, root)
			if got := countEvents(ch, 6*testDebounce); got != tt.want {
				t.Errorf("got %d notifications, want %d", got, tt.want)
			}
		})
	}
}

func TestWatchClosesOnCancel(t *testing.T) {
	root := newProject(t)
	ctx, cancel := context.WithCancel(context.Background())
	ch, err := Watch(ctx, root, dataformSpec, testDebounce)
	if err != nil {
		t.Fatal(err)
	}
	cancel()
	select {
	case _, ok := <-ch:
		if ok {
			t.Error("got a notification instead of close")
		}
	case <-time.After(time.Second):
		t.Error("channel not closed after cancel")
	}
}

func TestRelevant(t *testing.T) {
	root := "/p"
	tests := []struct {
		name string
		op   fsnotify.Op
		want bool
	}{
		{"/p/definitions/a.sqlx", fsnotify.Write, true},
		{"/p/definitions/a.SQLX", fsnotify.Create, true},
		{"/p/definitions/a.sqlx", fsnotify.Rename, true},
		{"/p/definitions/a.sqlx", fsnotify.Remove, true},
		{"/p/definitions/a.sqlx", fsnotify.Chmod, false},
		{"/p/workflow_settings.yaml", fsnotify.Write, true},
		{"/p/other.yaml", fsnotify.Write, false},
		{"/p/definitions/a.sqlx~", fsnotify.Create, false},
		{"/p/definitions/4913", fsnotify.Create, false},
		{"/p/definitions/.a.sqlx.swp", fsnotify.Write, false},
		{"/p/definitions/readme.md", fsnotify.Write, false},
	}
	for _, tt := range tests {
		t.Run(tt.name+" "+tt.op.String(), func(t *testing.T) {
			if got := dataformSpec.relevant(root, fsnotify.Event{Name: tt.name, Op: tt.op}); got != tt.want {
				t.Errorf("got %v, want %v", got, tt.want)
			}
		})
	}
}

func TestRelevantEveryDir(t *testing.T) {
	t.Parallel()
	spec := Spec{Skip: []string{"target"}, Exts: map[string]bool{".sql": true, ".yml": true}, RootFiles: []string{"dbt_project.yml"}}
	root := t.TempDir()
	for _, d := range []string{"models/marts", "target/compiled", ".git", "seeds"} {
		if err := os.MkdirAll(filepath.Join(root, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if got := spec.dirs(root); len(got) != 2 || got[0] != "models" || got[1] != "seeds" {
		t.Errorf("dirs = %v, want [models seeds]", got)
	}
	for path, want := range map[string]bool{
		"models/marts":    true,
		"target/compiled": false,
		".git":            false,
	} {
		if got := spec.isWatchedDir(root, filepath.Join(root, path)); got != want {
			t.Errorf("isWatchedDir(%s) = %v, want %v", path, got, want)
		}
	}
	ch := startWatchSpec(t, root, spec)
	write(t, filepath.Join(root, "target", "compiled", "a.sql"), "select 1")
	if n := countEvents(ch, 5*testDebounce); n != 0 {
		t.Errorf("a write under target/ notified %d times", n)
	}
	write(t, filepath.Join(root, "models", "marts", "a.sql"), "select 1")
	if n := countEvents(ch, 5*testDebounce); n != 1 {
		t.Errorf("a write under models/ notified %d times, want 1", n)
	}
}

func startWatchSpec(t *testing.T, root string, spec Spec) <-chan struct{} {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	ch, err := Watch(ctx, root, spec, testDebounce)
	if err != nil {
		t.Fatal(err)
	}
	return ch
}

// A spec with AnyFile counts every file and folder, in the root too, but
// not git's own files, skipped folders or an editor's temporary files.
func TestRelevantAnyFile(t *testing.T) {
	t.Parallel()
	spec := Spec{Skip: []string{"target"}, AnyFile: true}
	for name, want := range map[string]bool{
		"/p/definitions/readme.md":  true,
		"/p/definitions/new-folder": true,
		"/p/README.md":              true,
		"/p/.gitignore":             true,
		"/p/.git":                   false,
		"/p/target":                 false,
		"/p/definitions/a.sqlx~":    false,
		"/p/definitions/.a.swp":     false,
	} {
		if got := spec.relevant("/p", fsnotify.Event{Name: name, Op: fsnotify.Create}); got != want {
			t.Errorf("relevant(%s) = %v, want %v", name, got, want)
		}
	}
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "docs"), 0o755); err != nil {
		t.Fatal(err)
	}
	ch := startWatchSpec(t, root, spec)
	write(t, filepath.Join(root, "docs", "notes.txt"), "x")
	if n := countEvents(ch, 5*testDebounce); n != 1 {
		t.Errorf("a new file notified %d times, want 1", n)
	}
	if err := os.Mkdir(filepath.Join(root, "docs", "empty"), 0o755); err != nil {
		t.Fatal(err)
	}
	if n := countEvents(ch, 5*testDebounce); n != 1 {
		t.Errorf("a new folder notified %d times, want 1", n)
	}
}

func TestWatchAnyFileHiddenAndNestedSkip(t *testing.T) {
	t.Parallel()
	spec := Spec{Skip: []string{".git", ".venv", "venv", "target"}, AnyFile: true, Hidden: true}
	root := t.TempDir()
	for _, d := range []string{".github/workflows", ".venv/lib", "sub/venv/lib", "definitions"} {
		if err := os.MkdirAll(filepath.Join(root, filepath.FromSlash(d)), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	ch := startWatchSpec(t, root, spec)

	// Dot-folders and dotfiles outside Skip notify.
	write(t, filepath.Join(root, ".github", "workflows", "ci.yml"), "name: ci\n")
	if n := countEvents(ch, 5*testDebounce); n != 1 {
		t.Errorf("write under .github/ notified %d times, want 1", n)
	}
	write(t, filepath.Join(root, "definitions", ".env"), "A=1\n")
	if n := countEvents(ch, 5*testDebounce); n != 1 {
		t.Errorf("dotfile under definitions/ notified %d times, want 1", n)
	}

	// Skipped folders at root and nested do not notify.
	write(t, filepath.Join(root, ".venv", "lib", "a.py"), "")
	write(t, filepath.Join(root, "sub", "venv", "lib", "b.py"), "")
	write(t, filepath.Join(root, "definitions", ".a.swp"), "")
	if n := countEvents(ch, 5*testDebounce); n != 0 {
		t.Errorf("writes in skipped/swap paths notified %d times, want 0", n)
	}
}

// Windows reports a folder's delayed timestamp update as a Write on the
// folder; it must not count as a change, while files and new folders do.
func TestRelevantIgnoresWriteOnFolder(t *testing.T) {
	spec := Spec{AnyFile: true}
	root := t.TempDir()
	sub := filepath.Join(root, "sub")
	if err := os.Mkdir(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(root, "a.txt")
	write(t, file, "a")
	for _, tt := range []struct {
		name string
		op   fsnotify.Op
		want bool
	}{
		{sub, fsnotify.Write, false},
		{sub, fsnotify.Create, true},
		{sub, fsnotify.Remove, true},
		{file, fsnotify.Write, true},
	} {
		if got := spec.relevant(root, fsnotify.Event{Name: tt.name, Op: tt.op}); got != tt.want {
			t.Errorf("relevant(%s %s) = %v, want %v", filepath.Base(tt.name), tt.op, got, tt.want)
		}
	}
}

// TestWatchDebounceDeterministic verifies watchEvents' debounce, vim save
// dance, Windows delayed folder-Write filtering, and cancel behavior under
// testing/synctest's virtual clock, avoiding Windows CI disk/Defender jitter
// (which flaked burst_debounced_to_one in runs 44514041498 and 45084156110).
func TestWatchDebounceDeterministic(t *testing.T) {
	t.Run("burst debounced to one", func(t *testing.T) {
		root := newProject(t)
		file := filepath.Join(root, "definitions", "a.sqlx")
		write(t, file, "select 1")
		synctest.Test(t, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			events := make(chan fsnotify.Event)
			errs := make(chan error)
			out := watchEvents(ctx, root, dataformSpec, 50*time.Millisecond, events, errs, nil, nil)

			for range 5 {
				events <- fsnotify.Event{Name: file, Op: fsnotify.Write}
				time.Sleep(20 * time.Millisecond)
				synctest.Wait()
				select {
				case <-out:
					t.Fatal("notification fired before burst settled")
				default:
				}
			}
			time.Sleep(30 * time.Millisecond)
			synctest.Wait()
			select {
			case <-out:
			default:
				t.Fatal("expected one notification after debounce window")
			}
			time.Sleep(200 * time.Millisecond)
			synctest.Wait()
			select {
			case <-out:
				t.Fatal("unexpected second notification after settled burst")
			default:
			}
		})
	})

	t.Run("vim style save: probe, backup, rename", func(t *testing.T) {
		root := newProject(t)
		d := filepath.Join(root, "definitions")
		file := filepath.Join(d, "a.sqlx")
		write(t, file, "select 1")
		synctest.Test(t, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			events := make(chan fsnotify.Event)
			errs := make(chan error)
			out := watchEvents(ctx, root, dataformSpec, 50*time.Millisecond, events, errs, nil, nil)

			// Initial write settles into notification 1.
			events <- fsnotify.Event{Name: file, Op: fsnotify.Write}
			time.Sleep(50 * time.Millisecond)
			synctest.Wait()
			select {
			case <-out:
			default:
				t.Fatal("expected initial notification")
			}

			// Vim save dance collapses into notification 2 (probes/backups ignored).
			for _, ev := range []fsnotify.Event{
				{Name: filepath.Join(d, "4913"), Op: fsnotify.Create},
				{Name: filepath.Join(d, "4913"), Op: fsnotify.Remove},
				{Name: filepath.Join(d, "a.sqlx~"), Op: fsnotify.Rename},
				{Name: file, Op: fsnotify.Write},
				{Name: filepath.Join(d, "a.sqlx~"), Op: fsnotify.Remove},
			} {
				events <- ev
				time.Sleep(5 * time.Millisecond)
			}
			time.Sleep(50 * time.Millisecond)
			synctest.Wait()
			select {
			case <-out:
			default:
				t.Fatal("expected second notification for vim save")
			}
			time.Sleep(200 * time.Millisecond)
			synctest.Wait()
			select {
			case <-out:
				t.Fatal("unexpected third notification")
			default:
			}
		})
	})

	t.Run("delayed folder write ignored", func(t *testing.T) {
		root := t.TempDir()
		sub := filepath.Join(root, "sub")
		if err := os.Mkdir(sub, 0o755); err != nil {
			t.Fatal(err)
		}
		synctest.Test(t, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			events := make(chan fsnotify.Event)
			errs := make(chan error)
			out := watchEvents(ctx, root, Spec{AnyFile: true}, 50*time.Millisecond, events, errs, nil, nil)

			events <- fsnotify.Event{Name: sub, Op: fsnotify.Write}
			time.Sleep(200 * time.Millisecond)
			synctest.Wait()
			select {
			case <-out:
				t.Fatal("folder Write event should not notify")
			default:
			}
		})
	})

	t.Run("cancel suppresses pending notification", func(t *testing.T) {
		root := newProject(t)
		file := filepath.Join(root, "definitions", "a.sqlx")
		write(t, file, "select 1")
		synctest.Test(t, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			events := make(chan fsnotify.Event)
			errs := make(chan error)
			out := watchEvents(ctx, root, dataformSpec, 50*time.Millisecond, events, errs, nil, nil)

			events <- fsnotify.Event{Name: file, Op: fsnotify.Write}
			time.Sleep(20 * time.Millisecond)
			cancel()
			synctest.Wait()
			if _, ok := <-out; ok {
				t.Fatal("got notification after cancel instead of closed channel")
			}
		})
	})
}
