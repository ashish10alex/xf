package gitclone

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func write(t *testing.T, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestFolderName(t *testing.T) {
	for name, want := range map[string]string{
		"orders": "orders", "Orders Mart": "Orders Mart", "a/b": "a-b", `a\b:c`: "a-b-c", "..": "dataform", "": "dataform", "-x": "x",
		"con": "con-repo", "NUL.txt": "NUL-repo.txt", "aux .sql": "aux-repo.sql", "COM¹": "COM¹-repo", "-. x": "x", "..-a": "a", "com1": "com1-repo", "company": "company", "x. ": "x", ".hidden": "hidden", "a\nb": "a-b",
		strings.Repeat("é", 80): strings.Repeat("é", 50),
	} {
		if got := FolderName(name); got != want {
			t.Errorf("FolderName(%q) = %q, want %q", name, got, want)
		}
	}
}

// Whatever the name, every system takes the folder's, and naming a folder
// after it gives the same one.
func TestFolderNameIsAlwaysTaken(t *testing.T) {
	parts := []string{"", ".", " ", "-", "con", "NUL", "lpt1", "com²", "a", "é", ":", "\n", ".txt", "\xff", strings.Repeat("x", 97), strings.Repeat(" ", 99)}
	for _, a := range parts {
		for _, b := range parts {
			for _, c := range parts {
				name := a + b + c
				got := FolderName(name)
				if err := windowsNames(got); err != nil || got == "" || len(got) > maxName {
					t.Fatalf("FolderName(%q) = %q: %v", name, got, err)
				}
				if again := FolderName(got); again != got {
					t.Fatalf("FolderName(%q) = %q, and of that %q", name, got, again)
				}
			}
		}
	}
}

func TestSuggestSkipsTakenNames(t *testing.T) {
	dir := t.TempDir()
	if got := Suggest(dir, "orders"); got != filepath.Join(dir, "orders") {
		t.Errorf("free: %s", got)
	}
	if err := os.Mkdir(filepath.Join(dir, "orders"), 0o755); err != nil { // empty counts too
		t.Fatal(err)
	}
	write(t, filepath.Join(dir, "orders-2"), "a file")
	if got := Suggest(dir, "orders"); got != filepath.Join(dir, "orders-3") {
		t.Errorf("taken: %s", got)
	}
}

func TestResolve(t *testing.T) {
	home := t.TempDir()
	for typed, want := range map[string]string{
		"~/repos/orders": filepath.Join(home, "repos", "orders"), " ~/a/ ": filepath.Join(home, "a"), "~": home,
		filepath.Join(home, "x", "..", "y"): filepath.Join(home, "y"),
	} {
		if got, err := Resolve(home, typed); err != nil || got != want {
			t.Errorf("Resolve(%q) = %q, %v, want %q", typed, got, err, want)
		}
	}
	for typed, want := range map[string]string{
		"": "type the folder", "repos/orders": "~/repos/orders", "./orders": "~/orders", "~bob/x": "whole path", "~/a\nb": "line break",
	} {
		if got, err := Resolve(home, typed); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("Resolve(%q) = %q, %v, want an error with %q", typed, got, err, want)
		}
	}
	if _, err := Resolve("", "~/x"); err == nil {
		t.Error("~ with no home folder was resolved")
	}
}

func TestWindowsNames(t *testing.T) {
	for _, path := range []string{`\repos\a:b`, `\repos\what?`, `\repos\dot.`, `\repos\aux\x`, `\repos\nul.txt`, `\re|pos\x`} {
		if windowsNames(path) == nil {
			t.Errorf("%s was taken", path)
		}
	}
	if err := windowsNames(`\Users\someone\repos\orders`); err != nil {
		t.Error(err)
	}
}

func TestCheckFolder(t *testing.T) {
	dir := t.TempDir()
	write(t, filepath.Join(dir, "file"), "x")
	if err := CheckFolder(filepath.Join(dir, "a", "b", "c")); err != nil {
		t.Errorf("missing parents: %v", err)
	}
	var taken *TakenError
	if err := CheckFolder(filepath.Join(dir, "file")); !errors.As(err, &taken) {
		t.Errorf("a file's name: %v", err)
	}
	if err := CheckFolder(filepath.Join(dir, "file", "x")); err == nil || errors.As(err, &taken) {
		t.Errorf("in a file: %v", err)
	}
}

func TestClaimRemovesOnlyWhatItMade(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "a", "b", "orders")
	c, err := claimFolder(target)
	if err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(target, ".git", "x"), "x")
	if _, err := claimFolder(target); err == nil {
		t.Error("a folder was claimed twice")
	}
	// Something else went in a parent meanwhile.
	write(t, filepath.Join(dir, "a", "mine"), "keep")
	if err := c.remove(); err != nil {
		t.Fatal(err)
	}
	if exists(filepath.Join(dir, "a", "b")) || !exists(filepath.Join(dir, "a", "mine")) {
		t.Error("the parents weren't left as they were")
	}

	// A folder put in place of the one made isn't its to remove.
	target = filepath.Join(dir, "swapped")
	if c, err = claimFolder(target); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(target, filepath.Join(dir, "moved")); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(target, "mine"), "keep")
	if err := c.remove(); err != nil || !exists(filepath.Join(target, "mine")) {
		t.Errorf("another folder was removed (%v)", err)
	}
}

// A folder made between the check and the download isn't taken over, even an
// empty one.
func TestClaimAfterTheCheck(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "orders")
	if err := os.Mkdir(target, 0o755); err != nil {
		t.Fatal(err)
	}
	var taken *TakenError
	if c, err := makeFolder(target); !errors.As(err, &taken) || !exists(target) {
		t.Errorf("claim = %+v, %v", c, err)
	}
}

// A folder that can't be told from another is left, and said to be.
func TestClaimThatCantBeToldApart(t *testing.T) {
	target := filepath.Join(t.TempDir(), "orders")
	c, err := claimFolder(target)
	if err != nil {
		t.Fatal(err)
	}
	c.made[0].info = nil
	if err := c.remove(); err == nil || !exists(target) {
		t.Errorf("remove = %v", err)
	}
}

func TestClaimWithoutPermission(t *testing.T) {
	if runtime.GOOS == "windows" || os.Getuid() == 0 {
		t.Skip("needs a folder nothing can be made in")
	}
	dir := filepath.Join(t.TempDir(), "locked")
	if err := os.Mkdir(dir, 0o555); err != nil {
		t.Fatal(err)
	}
	if _, err := claimFolder(filepath.Join(dir, "orders")); err == nil || !strings.Contains(err.Error(), "permission denied") {
		t.Errorf("claim = %v", err)
	}
}
