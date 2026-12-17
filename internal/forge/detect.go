package forge

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"slices"
	"strings"
	"sync"
)

// ErrKind is a host that answered, but as neither GitLab nor GitHub: it
// runs something else, or a sign-in page stands in front of its API.
var ErrKind = errors.New("the host didn't say whether it runs GitLab or GitHub")

// ErrHTTP is a host that only speaks http, over which a token travels
// unencrypted: named http://<host>, it is asked all the same.
var ErrHTTP = errors.New("the host only speaks http")

// Detect is what the host named host runs, as its API says without a
// token. ErrKind is a host that doesn't say, and an UnreachableError one
// that doesn't answer, ErrHTTP when it only does over http.
func Detect(ctx context.Context, host string, hc *http.Client) (Kind, error) {
	if i := slices.IndexFunc(builtin, func(b Host) bool { return b.Name == bareName(host) }); i >= 0 {
		return builtin[i].Kind, nil
	}
	// A redirect is to a sign-in page, which says nothing of the host.
	c := http.Client{Timeout: requestTimeout}
	if hc != nil {
		c = *hc
	}
	c.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }

	probes := []struct {
		kind Kind
		url  string
		is   func(*http.Response, []byte) bool
		yes  bool
		err  error
	}{
		{kind: GitLab, url: RepoAt(GitLab, host, "").API + "/version", is: isGitLab},
		{kind: GitHub, url: RepoAt(GitHub, host, "").API + "/meta", is: isGitHub},
	}
	var wg sync.WaitGroup
	for i := range probes {
		p := &probes[i]
		wg.Go(func() {
			req, err := http.NewRequestWithContext(ctx, http.MethodGet, p.url, nil)
			if err != nil {
				p.err = err
				return
			}
			req.Header.Set("User-Agent", "xf")
			resp, err := c.Do(req)
			if err != nil {
				p.err = err
				return
			}
			defer resp.Body.Close()
			body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
			p.yes = p.is(resp, body)
		})
	}
	wg.Wait()
	lab, hub := probes[0], probes[1]
	switch {
	// Both is something that gives every address the same answer.
	case lab.yes != hub.yes && lab.yes:
		return GitLab, nil
	case lab.yes != hub.yes:
		return GitHub, nil
	case lab.err != nil && hub.err != nil:
		if errors.Is(ctx.Err(), context.Canceled) {
			return "", ctx.Err()
		}
		err := shortNetErr(lab.err)
		if ctx.Err() != nil {
			err = errors.New("no answer in time")
		} else if errors.Is(lab.err, http.ErrSchemeMismatch) {
			err = ErrHTTP
		}
		return "", &UnreachableError{Host: bareName(host), Err: err}
	}
	return "", ErrKind
}

// isGitLab says r, with body, is GitLab's answer for its version, which
// wants a token: 401 as GitLab words it.
func isGitLab(r *http.Response, body []byte) bool {
	if r.Header.Get("X-Gitlab-Meta") != "" {
		return true
	}
	var m struct {
		Message string `json:"message"`
	}
	return r.StatusCode == http.StatusUnauthorized && json.Unmarshal(body, &m) == nil && strings.HasPrefix(m.Message, "401 ")
}

// isGitHub says r is from GitHub Enterprise's API, which names itself in
// its headers whether or not it wants a token.
func isGitHub(r *http.Response, _ []byte) bool {
	return r.Header.Get("X-GitHub-Enterprise-Version") != "" || r.Header.Get("X-GitHub-Request-Id") != ""
}
