package toolpath

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// New folders go after the process's own, once, and a relative one never.
func TestMerge(t *testing.T) {
	root := t.TempDir()
	a, b, c := filepath.Join(root, "a"), filepath.Join(root, "b"), filepath.Join(root, "c")
	list := func(dirs ...string) string { return strings.Join(dirs, string(os.PathListSeparator)) }
	for _, tt := range []struct{ path, more, want string }{
		{list(a, b), list(b, c, "bin", c, a), list(a, b, c)},
		{list(a, b), list(b, a), list(a, b)},
		{"", list(a, b), list(a, b)},
		{a, "", a},
	} {
		if got := merge(tt.path, tt.more); got != tt.want {
			t.Errorf("merge(%q, %q) = %q, want %q", tt.path, tt.more, got, tt.want)
		}
	}
}
