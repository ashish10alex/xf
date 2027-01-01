package main

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ashish10alex/xf/internal/backend"
	"github.com/ashish10alex/xf/internal/config"
	"github.com/ashish10alex/xf/internal/session"
)

func TestFindPath(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	write := func(rel string) string {
		at := filepath.Join(home, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(at), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(at, []byte("x: 1\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		return at
	}
	shop := filepath.Dir(write("shop/dbt_project.yml"))
	model := write("shop/models/staging/orders.sql")
	both := filepath.Dir(write("both/dbt_project.yml"))
	write("both/workflow_settings.yaml")
	note := write("notes/todo.md")
	notes := filepath.Dir(note)
	dotfile := write(".zshrc")

	for _, c := range []struct {
		name, path, tool       string
		root, wantTool, showed string
		fails                  bool
	}{
		{name: "a project", path: shop, root: shop, wantTool: backend.DBT},
		{name: "a folder", path: notes, root: notes, wantTool: backend.Folder},
		{name: "a folder in a project", path: filepath.Dir(model), root: filepath.Dir(model), wantTool: backend.Folder},
		{name: "a file in a project", path: model, root: shop, wantTool: backend.DBT, showed: "models/staging/orders.sql"},
		{name: "a file in a folder", path: note, root: notes, wantTool: backend.Folder, showed: "todo.md"},
		{name: "both tools", path: both, fails: true},
		{name: "both tools, one named", path: both, tool: backend.DBT, root: both, wantTool: backend.DBT},
		{name: "a folder, a tool named", path: notes, tool: backend.DBT, fails: true},
		{name: "a file, a tool named", path: note, tool: backend.DBT, fails: true},
		{name: "the home folder", path: home, fails: true},
		{name: "a file in the home folder", path: dotfile, fails: true},
		{name: "nothing", path: filepath.Join(home, "nope"), fails: true},
	} {
		root, tool, file, err := findPath(c.path, c.tool)
		if c.fails {
			if err == nil {
				t.Errorf("%s: opened %q as %q, want an error", c.name, root, tool)
			}
			continue
		}
		if err != nil || root != c.root || tool != c.wantTool || file != c.showed {
			t.Errorf("%s: root %q, tool %q, file %q, %v; want %q, %q, %q", c.name, root, tool, file, err, c.root, c.wantTool, c.showed)
		}
	}

	// A dotfile linked to from elsewhere opens where it is kept.
	link := filepath.Join(home, ".todo")
	if err := os.Symlink(note, link); err != nil {
		t.Skip("no symlinks here:", err)
	}
	root, tool, file, err := findPath(link, "")
	if err != nil || filepath.Base(root) != "notes" || tool != backend.Folder || file != "todo.md" {
		t.Errorf("a link: root %q, tool %q, file %q, %v", root, tool, file, err)
	}
}

func TestSettingsKeysOfFolder(t *testing.T) {
	keys := settingsKeys(backend.Folder)
	for _, k := range slices.Concat(dataformOnly, dbtOnly, []string{config.KeyUSDPerTiB, config.KeyDeferToProd, config.KeyQueryHistoryDays, config.KeyPane2Tab}) {
		if slices.Contains(keys, k) {
			t.Errorf("a folder's settings have %s", k)
		}
	}
	if !slices.Contains(keys, config.KeyVimMode) {
		t.Error("a folder's settings lack vimMode")
	}
}

// A folder in a repository shows its branch, and offers no o: there is no
// action's file to open.
func TestOpenWebFolder(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("XDG_STATE_HOME", filepath.Join(home, "state"))
	root := filepath.Join(home, "notes")
	if out, err := exec.Command("git", "init", "-q", "-b", "trunk", root).CombinedOutput(); err != nil {
		t.Fatalf("git init: %v\n%s", err, out)
	}
	p, err := openWebFolder(root, config.Loaded{})
	if err != nil {
		t.Fatal(err)
	}
	if g, err := p.Deps.Git(t.Context()); err != nil || g.Branch != "trunk" {
		t.Errorf("branch = %q, %v; want trunk", g.Branch, err)
	}
	if p.Deps.Open != nil || p.Editor != nil {
		t.Error("a folder offers to open an action's file")
	}
	if _, err := openWebFolder(home, config.Loaded{}); err == nil {
		t.Error("opened the home folder")
	}
}

// Files of one project share its page, and one that can't be opened
// doesn't keep the others from it.
func TestOpenPaths(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	write := func(rel string) string {
		at := filepath.Join(home, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(at), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(at, []byte("x: 1\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		return at
	}
	shop := filepath.Dir(write("shop/dbt_project.yml"))
	a, b := write("shop/models/a.sql"), write("shop/models/b.sql")
	note, dotfile, broken := write("notes/todo.md"), write(".zshrc"), write("broken/x.md")

	pages, err := openPaths([]string{a, dotfile, note, b, broken}, func(pr session.Project, files []string) (string, string, error) {
		name := filepath.Base(pr.Root)
		if name == "broken" {
			return "", "", errors.New("no engine")
		}
		if name == "shop" && (pr.Root != shop || pr.Backend != backend.DBT) {
			t.Errorf("shop opened as %+v", pr)
		}
		return name, "http://x/?project=" + name, nil
	})
	if len(pages) != 2 || pages[0].Key != "shop" || !slices.Equal(pages[0].Files, []string{"models/a.sql", "models/b.sql"}) ||
		pages[1].Key != "notes" || !slices.Equal(pages[1].Files, []string{"todo.md"}) {
		t.Errorf("pages = %+v", pages)
	}
	if err == nil || !strings.Contains(err.Error(), ".zshrc: ") || !strings.Contains(err.Error(), "x.md: no engine") {
		t.Errorf("error = %v, want .zshrc and x.md named", err)
	}
}

// Open Recent lists the projects opened last, each opened as the tool it
// was, and none that xf search only found.
func TestRecentProjects(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	var remembered []session.Project
	for i := range maxRecent + 2 {
		remembered = append(remembered, session.Project{Root: filepath.Join(home, fmt.Sprint("p", i)), Backend: backend.DBT, LastVisited: time.Now()})
	}
	remembered[1].LastVisited = time.Time{}

	got := recentProjects(remembered, func(pr session.Project) (string, string, error) {
		if filepath.Base(pr.Root) == "p2" {
			return "", "", errors.New("no engine")
		}
		return filepath.Base(pr.Root) + " " + pr.Backend, "http://x/", nil
	})
	if len(got) != maxRecent || got[0].Title != filepath.Join("~", "p0") || got[1].Title != filepath.Join("~", "p2") {
		t.Fatalf("recent = %+v", got)
	}
	if p, err := got[0].Open(); err != nil || p.Key != "p0 "+backend.DBT || p.URL != "http://x/" {
		t.Errorf("open = %+v, %v", p, err)
	}
	if _, err := got[1].Open(); err == nil || !strings.Contains(err.Error(), got[1].Title+": no engine") {
		t.Errorf("error = %v, want the project named", err)
	}
}
