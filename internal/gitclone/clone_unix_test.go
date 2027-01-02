//go:build !windows

package gitclone

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ashish10alex/xf/internal/gitclone/gitclonetest"
)

// ssh has no terminal to ask for a password on, even when xf runs in one.
func TestCloneHasNoTerminal(t *testing.T) {
	gitclonetest.Use(t, gitclonetest.Terminal, "")
	_, err := Clone(context.Background(), Options{URL: mustURL(t, "git@git.example:acme/orders.git"), Dir: filepath.Join(t.TempDir(), "orders")})
	var f *Failure
	if !errors.As(err, &f) || !strings.Contains(f.Output, "no terminal") {
		t.Errorf("clone = %+v, %v", f, err)
	}
}
