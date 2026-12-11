package web

import (
	"net/url"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ashish10alex/xf/internal/forge"
)

func TestForgeFile(t *testing.T) {
	_, ts, c, _, store, git := forgeTest(t)

	// GitLab (self-hosted, configured in Settings › Git): file + line + range,
	// including monorepo subdir prefix from scmRepo ("df/").
	var v fileURLView
	getJSON(t, c, ts.URL+"/api/forge/file?file=a.sqlx&line=12&endLine=18", &v)
	if v.Kind != forge.GitLab || v.Host != "gitlab.example.com" || v.Ref != "feat" || v.Path != "df/a.sqlx" {
		t.Fatalf("gitlab file view = %+v", v)
	}
	want := "https://gitlab.example.com/group/proj/-/blob/feat/df/a.sqlx#L12-18"
	if v.URL != want {
		t.Errorf("gitlab url = %q, want %q", v.URL, want)
	}

	// Opening a file works without a token (unlike API calls).
	if err := store.Set(forge.Host{Name: "gitlab.example.com", Kind: forge.GitLab}, true); err != nil {
		t.Fatal(err)
	}
	v = fileURLView{}
	getJSON(t, c, ts.URL+"/api/forge/file?file=a.sqlx&line=5", &v)
	if v.URL != "https://gitlab.example.com/group/proj/-/blob/feat/df/a.sqlx#L5" {
		t.Errorf("without token url = %q (view %+v)", v.URL, v)
	}

	// Switch origin to GitHub (builtin, no token needed): line range uses #L10-L20.
	git("remote", "set-url", "origin", "git@github.com:octo/data.git")
	v = fileURLView{}
	getJSON(t, c, ts.URL+"/api/forge/file?file=a.sqlx&line=10&endLine=20", &v)
	if v.Kind != forge.GitHub || v.Host != "github.com" || v.URL != "https://github.com/octo/data/blob/feat/df/a.sqlx#L10-L20" {
		t.Errorf("github view = %+v", v)
	}

	// Directory opens /tree/ and ignores line anchors.
	v = fileURLView{}
	getJSON(t, c, ts.URL+"/api/forge/file?file=&line=3", &v)
	if v.URL != "https://github.com/octo/data/tree/feat/df" {
		t.Errorf("dir url = %q", v.URL)
	}

	// Unpushed branch falls back to remote base branch when remote refs exist.
	headSHA := strings.TrimSpace(git("rev-parse", "HEAD"))
	git("update-ref", "refs/remotes/origin/main", headSHA)
	v = fileURLView{}
	getJSON(t, c, ts.URL+"/api/forge/file?file=a.sqlx", &v)
	if v.Ref != "main" || v.URL != "https://github.com/octo/data/blob/main/df/a.sqlx" || !strings.Contains(v.Message, "isn't pushed") {
		t.Errorf("unpushed fallback = %+v", v)
	}

	// Once remote has the branch ref, it uses the branch itself.
	git("update-ref", "refs/remotes/origin/feat", headSHA)
	v = fileURLView{}
	getJSON(t, c, ts.URL+"/api/forge/file?file=a.sqlx", &v)
	if v.Ref != "feat" || v.URL != "https://github.com/octo/data/blob/feat/df/a.sqlx" {
		t.Errorf("pushed branch = %+v", v)
	}

	// Detached HEAD uses the full commit SHA.
	git("checkout", "-q", "--detach", "HEAD")
	v = fileURLView{}
	getJSON(t, c, ts.URL+"/api/forge/file?file=a.sqlx&line=4", &v)
	if v.Ref != headSHA || v.URL != "https://github.com/octo/data/blob/"+headSHA+"/df/a.sqlx#L4" {
		t.Errorf("detached = %+v", v)
	}

	// Single non-origin remote still works.
	git("remote", "rename", "origin", "upstream")
	v = fileURLView{}
	getJSON(t, c, ts.URL+"/api/forge/file?file=a.sqlx", &v)
	if v.URL != "https://github.com/octo/data/blob/"+headSHA+"/df/a.sqlx" {
		t.Errorf("single non-origin remote = %+v", v)
	}

	// Unknown host tells the user where to add it.
	git("remote", "set-url", "upstream", "https://git.unknown.example/g/p.git")
	v = fileURLView{}
	getJSON(t, c, ts.URL+"/api/forge/file?file=a.sqlx", &v)
	if v.URL != "" || !strings.Contains(v.Message, "Settings › Git") {
		t.Errorf("unknown host = %+v", v)
	}

	// Path outside the project (e.g. a library file) is refused.
	outside := filepath.Join(t.TempDir(), "outside.py")
	v = fileURLView{}
	getJSON(t, c, ts.URL+"/api/forge/file?file="+url.QueryEscape(outside), &v)
	if v.URL != "" || !strings.Contains(v.Message, "not a file in the project") {
		t.Errorf("outside file = %+v", v)
	}
}
