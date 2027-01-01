package backend

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestFindUp(t *testing.T) {
	home := t.TempDir()
	file := func(rel string) {
		t.Helper()
		at := filepath.Join(home, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(at), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(at, nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	dir := func(rel string) string { return filepath.Join(home, filepath.FromSlash(rel)) }
	// A project above the repository, which must never be picked.
	file("dbt_project.yml")
	// A repository that is a project, with a dbt one inside it.
	file("shop/.git/HEAD")
	file("shop/workflow_settings.yaml")
	file("shop/definitions/staging/orders.sqlx")
	file("shop/dbt/dbt_project.yml")
	file("shop/dbt/models/a.sql")
	// A linked work tree, whose .git is a file, with no project.
	file("notes/.git")
	file("notes/a/b.md")
	// A project that isn't in git.
	file("loose/workflow_settings.yaml")
	file("loose/definitions/a.sqlx")
	// A folder that is both tools' project.
	file("both/.git/HEAD")
	file("both/workflow_settings.yaml")
	file("both/dbt_project.yml")
	file("both/models/a.sql")

	for _, c := range []struct{ name, dir, want, root, tool, fails string }{
		{name: "the root", dir: "shop", root: "shop", tool: Dataform},
		{name: "a subfolder", dir: "shop/definitions/staging", root: "shop", tool: Dataform},
		{name: "the nearest wins", dir: "shop/dbt/models", root: "shop/dbt", tool: DBT},
		{name: "a tool skips the other's", dir: "shop/dbt/models", want: Dataform, root: "shop", tool: Dataform},
		{name: "stops at the Git root", dir: "notes/a", fails: "up to " + dir("notes")},
		{name: "at the Git root", dir: "notes", fails: "has none of"},
		{name: "outside Git, the root", dir: "loose", root: "loose", tool: Dataform},
		{name: "outside Git, a subfolder", dir: "loose/definitions", fails: "has none of"},
		{name: "both", dir: "both/models", fails: "--backend"},
		{name: "both, one named", dir: "both/models", want: DBT, root: "both", tool: DBT},
	} {
		root, tool, err := FindUp(dir(c.dir), c.want)
		if c.fails != "" {
			if err == nil || !strings.Contains(err.Error(), c.fails) {
				t.Errorf("%s: root %q, %v; want an error with %q", c.name, root, err, c.fails)
			}
			if errors.Is(err, ErrNoProject) == (c.name == "both") {
				t.Errorf("%s: ErrNoProject is wrong for %v", c.name, err)
			}
			continue
		}
		if err != nil || root != dir(c.root) || tool != c.tool {
			t.Errorf("%s: root %q, tool %q, %v", c.name, root, tool, err)
		}
	}
	// Detect still looks in the folder alone.
	if _, err := Detect(dir("shop/definitions"), ""); !errors.Is(err, ErrNoProject) {
		t.Errorf("Detect looked above: %v", err)
	}
}
