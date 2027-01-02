package gitclone

import (
	"context"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/ashish10alex/xf/internal/backend/cmdrun"
	"github.com/ashish10alex/xf/internal/forge"
)

// Place names where the repository is, however its address is written: its
// real host without a port, and its path, both in lower case as hosts take a
// path in any.
func (u URL) Place(ctx context.Context) string {
	r, ok := forge.ParseRemote(u.String())
	if !ok {
		return ""
	}
	return place(ctx, r)
}

func place(ctx context.Context, r forge.Remote) string {
	host, _, _ := strings.Cut(forge.RemoteHost(ctx, r), ":")
	return strings.ToLower(host + "/" + r.Path)
}

// Places are the folders of dirs, in their order, by the places of their
// checkouts' remotes. A folder in no checkout is left out.
func Places(ctx context.Context, dirs []string) map[string][]string {
	at := make([][]string, len(dirs))
	sem := make(chan struct{}, 8)
	var wg sync.WaitGroup
	for i, dir := range dirs {
		wg.Go(func() {
			sem <- struct{}{}
			defer func() { <-sem }()
			out, err := cmdrun.Git(ctx, dir, "remote", "-v").Output()
			if err != nil {
				return
			}
			for line := range strings.SplitSeq(string(out), "\n") {
				// origin<tab>git@host:path (fetch)
				_, raw, _ := strings.Cut(strings.TrimSpace(line), "\t")
				raw, fetch := strings.CutSuffix(raw, " (fetch)")
				if r, ok := forge.ParseRemote(raw); fetch && ok {
					if p := place(ctx, r); !slices.Contains(at[i], p) {
						at[i] = append(at[i], p)
					}
				}
			}
		})
	}
	wg.Wait()
	out := map[string][]string{}
	for i, places := range at {
		for _, p := range places {
			out[p] = append(out[p], dirs[i])
		}
	}
	return out
}

// Top is the top folder of the checkout dir is in, dir itself for none.
func Top(ctx context.Context, dir string) string {
	out, err := cmdrun.Git(ctx, dir, "rev-parse", "--show-toplevel").Output()
	if top := strings.TrimSpace(string(out)); err == nil && top != "" {
		return filepath.FromSlash(top)
	}
	return dir
}
