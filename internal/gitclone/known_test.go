package gitclone

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/ashish10alex/xf/internal/gitclone/gitclonetest"
	"github.com/ashish10alex/xf/internal/project"
)

func TestPlaces(t *testing.T) {
	dir := t.TempDir()
	checkout := func(name, remote string) string {
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Join(path, "sub"), 0o755); err != nil {
			t.Fatal(err)
		}
		gitclonetest.Git(t, path, "init", "-q")
		gitclonetest.Git(t, path, "remote", "add", "upstream", remote)
		return path
	}
	https := checkout("https", "https://github.com/Acme/Orders")
	ssh := checkout("ssh", "git@github.com:acme/orders.git")
	other := checkout("other", "git@github.com:acme/orders-two.git")
	elsewhere := checkout("elsewhere", "https://gitlab.com/acme/orders.git")
	all := []string{https, filepath.Join(ssh, "sub"), other, elsewhere, filepath.Join(dir, "gone"), dir}
	places := Places(context.Background(), all)
	for _, raw := range []string{"https://github.com/acme/orders.git", "git@github.com:acme/orders", "ssh://git@github.com:22/acme/orders.git"} {
		if got, want := places[mustURL(t, raw).Place(context.Background())], []string{https, filepath.Join(ssh, "sub")}; !slices.Equal(got, want) {
			t.Errorf("places of %s = %q, want %q", raw, got, want)
		}
	}
	if got, want := project.RealPath(Top(context.Background(), filepath.Join(ssh, "sub"))), project.RealPath(ssh); got != want {
		t.Errorf("Top = %s, want %s", got, want)
	}
	if got := Top(context.Background(), dir); got != dir {
		t.Errorf("Top outside a checkout = %s", got)
	}
}
