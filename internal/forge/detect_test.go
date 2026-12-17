package forge

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
)

func TestDetect(t *testing.T) {
	answer := func(status int, header, body string) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			if header != "" {
				w.Header().Set(header, "x")
			}
			w.WriteHeader(status)
			_, _ = w.Write([]byte(body))
		}
	}
	// on serves h at path, and 404 elsewhere as both hosts do.
	on := func(path string, h http.HandlerFunc) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			for _, k := range []string{"PRIVATE-TOKEN", "Authorization"} {
				if r.Header.Get(k) != "" {
					t.Errorf("detecting sent %s", k)
				}
			}
			if r.URL.Path != path {
				http.NotFound(w, r)
				return
			}
			h(w, r)
		}
	}
	for name, c := range map[string]struct {
		h    http.HandlerFunc
		want Kind
	}{
		"gitlab":                   {on("/api/v4/version", answer(401, "", `{"message":"401 Unauthorized"}`)), GitLab},
		"gitlab by its header":     {on("/api/v4/version", answer(403, "X-Gitlab-Meta", ``)), GitLab},
		"github":                   {on("/api/v3/meta", answer(200, "X-GitHub-Enterprise-Version", `{}`)), GitHub},
		"github in private mode":   {on("/api/v3/meta", answer(401, "X-GitHub-Request-Id", `{"message":"Must authenticate"}`)), GitHub},
		"gitea":                    {http.NotFound, ""},
		"a page for every address": {answer(200, "", `<html>sign in</html>`), ""},
		"a proxy wanting sign-in":  {answer(401, "", `{"message":"Unauthorized"}`), ""},
		"a redirect to sign-in": {func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/login" {
				t.Error("followed the redirect")
			}
			http.Redirect(w, r, "/login", http.StatusFound)
		}, ""},
	} {
		t.Run(name, func(t *testing.T) {
			srv := httptest.NewServer(c.h)
			defer srv.Close()
			got, err := Detect(context.Background(), srv.URL, nil)
			if got != c.want || (c.want == "") != errors.Is(err, ErrKind) {
				t.Errorf("got %q, %v; want %q", got, err, c.want)
			}
		})
	}

	srv := httptest.NewServer(http.NotFoundHandler())
	if _, err := Detect(context.Background(), bareName(srv.URL), nil); !errors.Is(err, ErrHTTP) {
		t.Errorf("only http: %v", err)
	}
	srv.Close()
	if _, err := Detect(context.Background(), srv.URL, nil); !Unreachable(err) {
		t.Errorf("down: %v", err)
	}
	if k, err := Detect(context.Background(), "github.com", nil); k != GitHub || err != nil {
		t.Errorf("github.com: %v, %v", k, err)
	}
}

func TestHostName(t *testing.T) {
	sshHosts.Store("work", "gitlab.example.com")
	sshHosts.Store("gitlab.example.com", "gitlab.example.com")
	sshHosts.Store("git.byaddress.example", "10.1.2.3")
	for in, want := range map[string]string{
		"gitlab.example.com":                              "gitlab.example.com",
		" GitLab.Example.com/ ":                           "gitlab.example.com",
		"gitlab.example.com:8443":                         "gitlab.example.com:8443",
		"gitlab.example.com/group/proj":                   "gitlab.example.com",
		"https://gitlab.example.com/group/proj/-/issues":  "gitlab.example.com",
		"https://gitlab.example.com:8443/group/proj.git":  "gitlab.example.com:8443",
		"https://me:s3cret@gitlab.example.com/g/proj.git": "gitlab.example.com",
		"http://127.0.0.1:3000/g/p":                       "http://127.0.0.1:3000",
		"git@gitlab.example.com:group/proj.git":           "gitlab.example.com",
		"ssh://git@gitlab.example.com:2222/group/p.git":   "gitlab.example.com",
		"git@work:group/proj.git":                         "gitlab.example.com",
		"git@git.byaddress.example:group/proj.git":        "git.byaddress.example",
		"git@ssh.github.com:o/r.git":                      "github.com",
		"":                                                "",
		"   ":                                             "",
		"my gitlab":                                       "",
		"https://":                                        "",
		"file:///srv/repo.git":                            "",
	} {
		if got := HostName(context.Background(), in); got != want {
			t.Errorf("HostName(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestOffer(t *testing.T) {
	s := &Store{Path: filepath.Join(t.TempDir(), FileName)}
	for host, want := range map[string]bool{"git.example.com": true, "bitbucket.org": false, "ssh.dev.azure.com": false,
		"git-codecommit.eu-west-1.amazonaws.com": false, "notbitbucket.org": true, "c": false} {
		if got := s.Offer(host); got != want {
			t.Errorf("Offer(%s) = %v", host, got)
		}
	}
	if err := s.Set(Host{Name: "gitlab.example.com", Kind: GitLab, Token: "glpat-x"}, false); err != nil {
		t.Fatal(err)
	}
	if err := s.Ignore("https://Git.example.com/"); err != nil {
		t.Fatal(err)
	}
	if s.Offer("git.example.com") {
		t.Error("offered once ignored")
	}
	// Other changes to the file keep it, and it keeps them.
	if err := s.Delete("other.example.com"); err != nil {
		t.Fatal(err)
	}
	if a, ok := s.Lookup("gitlab.example.com"); s.Offer("git.example.com") || !ok || a.Token != "glpat-x" {
		t.Errorf("after a change: %+v", a)
	}
	// Connected and taken out again, it is offered again.
	if err := s.Set(Host{Name: "git.example.com", Kind: GitLab, Token: "glpat-y"}, false); err != nil {
		t.Fatal(err)
	}
	if err := s.Delete("git.example.com"); err != nil {
		t.Fatal(err)
	}
	if !s.Offer("git.example.com") {
		t.Error("not offered after it was connected")
	}
}
