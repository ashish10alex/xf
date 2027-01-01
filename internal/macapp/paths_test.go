package macapp

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestOutside(t *testing.T) {
	const host = "127.0.0.1:7910"
	for u, want := range map[string]bool{
		"http://127.0.0.1:7910/?project=x":      false,
		"http://127.0.0.1:7911/":                true,
		"https://gitlab.com/x/-/merge_requests": true,
		"mailto:me@example.com":                 true,
		"about:blank":                           false,
		"blob:http://127.0.0.1:7910/abc":        false,
		"data:text/plain,hi":                    false,
		"%zz":                                   false,
	} {
		if got := outside(host, u); got != want {
			t.Errorf("outside(%q) = %v, want %v", u, got, want)
		}
	}
}

func TestDownloadPath(t *testing.T) {
	dir := t.TempDir()
	if got := downloadPath(dir, "orders.csv"); got != filepath.Join(dir, "orders.csv") {
		t.Errorf("free name: %s", got)
	}
	for _, n := range []string{"orders.csv", "orders (1).csv"} {
		if err := os.WriteFile(filepath.Join(dir, n), nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if got := downloadPath(dir, "orders.csv"); got != filepath.Join(dir, "orders (2).csv") {
		t.Errorf("taken name: %s", got)
	}
	for _, n := range []string{"", ".", "..", "../../etc/passwd"} {
		got := downloadPath(dir, n)
		if filepath.Dir(got) != dir {
			t.Errorf("downloadPath(%q) = %s, outside %s", n, got, dir)
		}
	}
	// A folder it can't read (Downloads refused) gives up at once.
	if runtime.GOOS != "windows" && os.Getuid() != 0 {
		locked := filepath.Join(dir, "locked")
		if err := os.Mkdir(locked, 0o000); err != nil {
			t.Fatal(err)
		}
		defer os.Chmod(locked, 0o755)
		if got := downloadPath(filepath.Join(locked, "sub"), "a.csv"); got != "" {
			t.Errorf("unreadable folder: %q", got)
		}
	}
}

func TestOpenFilesJS(t *testing.T) {
	got := openFilesJS(Page{Key: `a"b`, Files: []string{"models/it's.sql"}})
	if want := `!!(window.xfOpenFiles && window.xfOpenFiles("a\"b", ["models/it's.sql"]))`; got != want {
		t.Errorf("openFilesJS = %s, want %s", got, want)
	}
	if got := openFilesJS(Page{Key: "shop"}); !strings.Contains(got, `("shop", [])`) {
		t.Errorf("no files: %s", got)
	}
}

func TestOpenProjectJS(t *testing.T) {
	if got, want := openProjectJS(Page{Key: `a"b`}), `!!(window.xfOpenProject && window.xfOpenProject("a\"b"))`; got != want {
		t.Errorf("openProjectJS = %s, want %s", got, want)
	}
}
