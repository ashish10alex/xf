package gitscm

import (
	"context"
	"path/filepath"
	"testing"
)

func TestDefaultBranch(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	want := func(when, in, set, branch, from string) {
		t.Helper()
		if b, f := DefaultBranch(ctx, in, set); b != branch || f != from {
			t.Errorf("%s: %q from %q, want %q from %q", when, b, f, branch, from)
		}
	}
	want("outside a repository", dir, "", "main", "default")
	want("no folder", "", "", "main", "default")

	gitIn(t, dir, "init", "-q", "-b", "master")
	gitIn(t, dir, "-c", "user.name=t", "-c", "user.email=t@example.com", "commit", "-q", "--allow-empty", "-m", "one")
	want("no origin/HEAD", dir, "", "main", "default")

	gitIn(t, dir, "update-ref", "refs/remotes/origin/master", "HEAD")
	gitIn(t, dir, "symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/master")
	want("origin/HEAD", dir, "", "master", FromOriginHEAD)
	want("the setting wins", dir, "develop", "develop", "")
	want("main set explicitly", dir, "main", "main", "")

	gitIn(t, dir, "update-ref", "refs/remotes/origin/release/v1", "HEAD")
	gitIn(t, dir, "symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/release/v1")
	want("a branch with a slash", dir, "", "release/v1", FromOriginHEAD)

	// The branch was renamed on origin and pruned here: origin/HEAD dangles.
	gitIn(t, dir, "update-ref", "-d", "refs/remotes/origin/release/v1")
	want("a dangling origin/HEAD", dir, "", "main", "default")
	want("a folder that isn't there", filepath.Join(dir, "nope"), "", "main", "default")
}
