package gitscm

import (
	"context"
	"strings"

	"github.com/ashish10alex/xf/internal/backend/cmdrun"
	"github.com/ashish10alex/xf/internal/config"
)

// FromOriginHEAD is DefaultBranch's from for a branch origin/HEAD names.
const FromOriginHEAD = "origin/HEAD"

// DefaultBranch is the branch to compare with for the repository that holds
// dir ("" for none), and where that came from. set, the defaultBranch
// setting, always wins, with from "": the caller knows where it was set.
// Without it, it is the branch origin/HEAD points to (FromOriginHEAD), else
// config.DefaultBranch ("default"). It reads refs alone: nothing is fetched,
// and a set branch runs no git.
func DefaultBranch(ctx context.Context, dir, set string) (branch, from string) {
	if set != "" {
		return set, ""
	}
	if dir != "" {
		if ref := originHEAD(ctx, dir); ref != "" {
			return strings.TrimPrefix(ref, "refs/remotes/"+remote+"/"), FromOriginHEAD
		}
	}
	return config.DefaultBranch, "default"
}

// originHEAD is the ref origin/HEAD points to, such as
// refs/remotes/origin/develop; "" when it isn't set, or names a branch that
// is gone (for-each-ref leaves a dangling one out).
func originHEAD(ctx context.Context, dir string) string {
	out, err := cmdrun.Git(ctx, dir, "for-each-ref", "--format=%(symref)", "refs/remotes/"+remote+"/HEAD").Output()
	if err != nil {
		return ""
	}
	ref := strings.TrimSpace(string(out))
	if !strings.HasPrefix(ref, "refs/remotes/"+remote+"/") {
		return ""
	}
	return ref
}
