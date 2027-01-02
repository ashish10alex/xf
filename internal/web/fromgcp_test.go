package web

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/ashish10alex/xf/internal/backend"
	"github.com/ashish10alex/xf/internal/config"
	"github.com/ashish10alex/xf/internal/dataformapi"
	"github.com/ashish10alex/xf/internal/forge"
	"github.com/ashish10alex/xf/internal/frontend"
	"github.com/ashish10alex/xf/internal/gitclone"
	"github.com/ashish10alex/xf/internal/gitclone/gitclonetest"
	"github.com/ashish10alex/xf/internal/project"
	"github.com/ashish10alex/xf/internal/session"
)

// gcpTest is an xf web with no project open, a home folder of its own, and a
// Google Cloud whose repositories are repos.
type gcpTest struct {
	t     *testing.T
	s     *Server
	c     *http.Client
	url   string
	home  string
	repos []dataformapi.RepositoryGit
	err   error
	// added are the projects listed, and released the repositories whose
	// release configurations were asked for.
	added    []session.Project
	released []dataformapi.Repository
}

func gcpRepoAt(name, remote, branch string) dataformapi.RepositoryGit {
	return dataformapi.RepositoryGit{Repository: dataformapi.Repository{Project: "acme-data-dev", Location: "europe-west2", Name: name}, URL: remote, Branch: branch}
}

func newGCPTest(t *testing.T, change func(cfg *Config)) *gcpTest {
	t.Helper()
	g := &gcpTest{t: t, home: t.TempDir()}
	t.Setenv("HOME", g.home)
	t.Setenv("USERPROFILE", g.home)
	g.repos = []dataformapi.RepositoryGit{
		gcpRepoAt("orders", "https://me:s3cret@git.example/acme/Orders-Mart.git", "release"),
		gcpRepoAt("sandbox", "", ""),
		gcpRepoAt("odd", "file:///etc", ""),
	}
	cfg := Config{
		Token:    "secret",
		Projects: func() []session.Project { return g.added },
		Add: func(root, tool string) (bool, error) {
			g.added = append(g.added, session.Project{Root: root, Backend: tool})
			return true, nil
		},
		Open: func(p session.Project) (*Project, error) {
			return &Project{Deps: frontend.Deps{Engine: newFakeEngine(testGraph()), Root: p.Root, Backend: p.Backend,
				Unset: config.KeyProdCompilerOptions, SaveProdOptions: func(context.Context, string) error { return nil },
				SuggestProd: func(context.Context, string) ([]dataformapi.ProdRelease, error) {
					return nil, errors.New("by its name")
				}}}, nil
		},
		GCP: &GCP{
			Setup: func(context.Context) Setup { return Setup{} },
			Projects: func(context.Context) []GCPProject {
				return []GCPProject{{"", "x"}, {"acme-data-dev", "gcloud"}, {"acme-data-dev", "sign-in"}}
			},
			Repositories: func(_ context.Context, project string) ([]dataformapi.RepositoryGit, []string, error) {
				return g.repos, []string{"asia-east1"}, g.err
			},
			Releases: func(_ context.Context, r dataformapi.Repository) ([]dataformapi.ProdRelease, error) {
				g.released = append(g.released, r)
				return []dataformapi.ProdRelease{{Name: "production"}}, nil
			},
		},
	}
	if change != nil {
		change(&cfg)
	}
	s, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(s.Handler())
	t.Cleanup(func() {
		ts.Close()
		s.Close()
	})
	jar := &tokenJar{}
	jar.set(ts.URL)
	g.s, g.c, g.url = s, ts.Client(), ts.URL
	g.c.Jar = jar
	return g
}

func (g *gcpTest) list() gcpRepos {
	g.t.Helper()
	var v gcpRepos
	postJSON(g.t, g.c, g.url+"/api/gcp/repos", map[string]string{"project": "acme-data-dev"}, &v)
	return v
}

func (g *gcpTest) start(name, folder, protocol string) cloneStart {
	g.t.Helper()
	var v cloneStart
	postJSON(g.t, g.c, g.url+"/api/gcp/clone", map[string]string{"project": "acme-data-dev", "location": "europe-west2", "name": name, "folder": folder, "protocol": protocol}, &v)
	return v
}

// ended waits for the download to end.
func (g *gcpTest) ended() cloneView {
	g.t.Helper()
	g.s.gcp.mu.Lock()
	c := g.s.gcp.clone
	g.s.gcp.mu.Unlock()
	<-c.done
	var v gcpState
	getJSON(g.t, g.c, g.url+"/api/gcp/clone", &v)
	return v.Clone
}

// status is the answer to a POST of body, with the headers given in pairs.
func (g *gcpTest) status(method, path, body string, headers ...string) (int, string) {
	g.t.Helper()
	req, err := http.NewRequest(method, g.url+path, strings.NewReader(body))
	if err != nil {
		g.t.Fatal(err)
	}
	for i := 0; i < len(headers); i += 2 {
		req.Header.Set(headers[i], headers[i+1])
	}
	res, err := g.c.Do(req)
	if err != nil {
		g.t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	b, _ := io.ReadAll(res.Body)
	return res.StatusCode, strings.TrimSpace(string(b))
}

// From no projects to an open one: list, download, open, and the prod form
// with the release configurations of the repository chosen.
func TestFromGoogleCloud(t *testing.T) {
	gitclonetest.Use(t, gitclonetest.Serve, gitclonetest.Repo(t, "workflow_settings.yaml"))
	g := newGCPTest(t, nil)
	var boot bootView
	getJSON(t, g.c, g.url+"/api/boot", &boot)
	if boot.FromGCP != "here" {
		t.Errorf("boot says %q", boot.FromGCP)
	}
	var suggested struct{ Projects []GCPProject }
	getJSON(t, g.c, g.url+"/api/gcp/projects", &suggested)
	if !slices.Equal(suggested.Projects, []GCPProject{{"acme-data-dev", "gcloud"}}) {
		t.Errorf("suggested %+v", suggested)
	}

	v := g.list()
	if len(v.Repos) != 3 || v.Problem != nil || !slices.Equal(v.Unreachable, []string{"asia-east1"}) {
		t.Fatalf("repositories = %+v", v)
	}
	repos := filepath.Join("~", "repos")
	if r := v.Repos[0]; r.Git != "git.example/acme/Orders-Mart" || r.Folder != filepath.Join(repos, "Orders-Mart") || r.Why != "" || len(r.Known) != 0 {
		t.Errorf("a connected repository = %+v", r)
	}
	if r := v.Repos[1]; !strings.HasPrefix(r.Why, "Not connected to Git") || !strings.Contains(r.Console, "console.cloud.google.com") || r.Folder != "" {
		t.Errorf("one that isn't connected = %+v", r)
	}
	if r := v.Repos[2]; r.Why == "" || strings.Contains(r.Why, "etc") {
		t.Errorf("one with a local path = %+v", r)
	}
	if b, _ := json.Marshal(v); strings.Contains(string(b), "s3cret") {
		t.Error("the page was given a password")
	}

	started := g.start("orders", v.Repos[0].Folder, "SSH")
	if started.Clone == nil || started.Clone.State == "" || started.Clone.Protocol != "SSH" {
		t.Fatalf("start = %+v", started)
	}
	done := g.ended()
	root := filepath.Join(g.home, "repos", "Orders-Mart")
	if done.State != "done" || len(done.Found) != 1 || done.Found[0].Root != root || done.Found[0].Rel != "." || done.NoBranch != "" {
		t.Fatalf("done = %+v", done)
	}
	if got := gitclonetest.Git(t, root, "symbolic-ref", "--short", "HEAD"); got != "release" {
		t.Errorf("on branch %s, want the one Dataform reads", got)
	}
	if !reflect.DeepEqual(g.added, []session.Project{{Root: root, Backend: backend.Dataform}}) {
		t.Errorf("listed %+v", g.added)
	}

	var opened struct{ Key string }
	postJSON(t, g.c, g.url+"/api/gcp/open", map[string]string{"project": "acme-data-dev", "location": "europe-west2", "name": "orders", "root": root}, &opened)
	if opened.Key != "Orders-Mart" {
		t.Errorf("key = %q", opened.Key)
	}
	var ask struct{ Ask bool }
	getJSON(t, g.c, g.url+"/api/prod", &ask)
	var suggest prodSuggestView
	getJSON(t, g.c, g.url+"/api/target/suggest", &suggest)
	if !ask.Ask || len(suggest.Releases) != 1 || len(g.released) != 1 || g.released[0].Name != "orders" {
		t.Errorf("prod: ask %v, %+v, of %+v", ask.Ask, suggest, g.released)
	}
	postJSON(t, g.c, g.url+"/api/prod", map[string]bool{"dismiss": true}, nil)
	if getJSON(t, g.c, g.url+"/api/prod", &ask); ask.Ask {
		t.Error("asked again after it was answered")
	}

	// It is on this computer now, over whichever protocol.
	if r := g.list().Repos[0]; len(r.Known) != 1 || r.Known[0].Root != root {
		t.Errorf("already downloaded = %+v", r.Known)
	}
	if again := g.start("orders", "~/other", ""); again.Clone != nil || len(again.Known) != 1 {
		t.Errorf("downloading it again = %+v", again)
	}
}

func TestDownloadWithSeveralOrNoProjects(t *testing.T) {
	for _, c := range []struct {
		name  string
		files []string
		rel   []string
	}{
		{"several", []string{"b/workflow_settings.yaml", "a/deep/dataform.json", "README.md"}, []string{"a/deep", "b"}},
		{"none", []string{"README.md"}, nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			gitclonetest.Use(t, gitclonetest.Serve, gitclonetest.Repo(t, c.files...))
			g := newGCPTest(t, nil)
			g.repos[0].Branch = "gone"
			g.list()
			g.start("orders", "~/orders", "SSH")
			v := g.ended()
			if v.NoBranch != "gone" {
				t.Errorf("the branch it doesn't have = %q", v.NoBranch)
			}
			var rel []string
			for _, f := range v.Found {
				rel = append(rel, f.Rel)
			}
			if v.State != "done" || !slices.Equal(rel, c.rel) || len(g.added) != len(c.rel) || !gitRepoExists(v.Root) {
				t.Errorf("done = %+v, listed %v", v, g.added)
			}
			// Left without choosing one, they are still found to be here.
			if here := g.list().Repos[0].Known; len(here) != len(c.rel) {
				t.Errorf("known after the download = %+v", here)
			}
			if c.name == "none" {
				var opened struct{ Key string }
				if postJSON(t, g.c, g.url+"/api/gcp/open", map[string]any{"root": v.Root, "plain": true}, &opened); opened.Key != "orders" {
					t.Errorf("opened as a folder: %+v", opened)
				}
			}
		})
	}
}

func gitRepoExists(dir string) bool {
	_, err := os.Stat(filepath.Join(dir, ".git"))
	return err == nil
}

// The page names a repository the server listed and a folder nothing has:
// anything else starts nothing and changes nothing.
func TestDownloadRefused(t *testing.T) {
	gitclonetest.Use(t, "must not run", "")
	g := newGCPTest(t, nil)
	if code, _ := g.status("POST", "/api/gcp/clone", `{"project":"acme-data-dev","location":"europe-west2","name":"orders","folder":"~/orders"}`); code != http.StatusConflict {
		t.Errorf("a repository that wasn't listed: %d", code)
	}
	g.list()
	for _, name := range []string{"odd", "sandbox"} {
		if code, text := g.status("POST", "/api/gcp/clone", `{"project":"acme-data-dev","location":"europe-west2","name":"`+name+`","folder":"~/x","url":"https://git.example/x"}`); code != http.StatusUnprocessableEntity || strings.Contains(text, "etc") {
			t.Errorf("%s: %d %s", name, code, text)
		}
	}
	mine := filepath.Join(g.home, "orders", "mine")
	if err := os.MkdirAll(filepath.Dir(mine), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(mine, []byte("keep"), 0o644); err != nil {
		t.Fatal(err)
	}
	if v := g.start("orders", "~/orders", ""); v.Clone != nil || v.Error == "" || v.Folder != filepath.Join("~", "orders-2") {
		t.Errorf("a taken folder: %+v", v)
	}
	for _, folder := range []string{"", "orders", "~/orders/mine/x"} {
		if v := g.start("orders", folder, ""); v.Clone != nil || v.Error == "" {
			t.Errorf("folder %q: %+v", folder, v)
		}
	}
	if b, err := os.ReadFile(mine); err != nil || string(b) != "keep" {
		t.Errorf("the folder changed: %q, %v", b, err)
	}
	if left, _ := os.ReadDir(g.home); len(left) != 1 {
		t.Errorf("home has %v", left)
	}
}

// One download at a time: a second press gets the first. Cancelling it, and
// closing xf web, remove what it wrote.
func TestDownloadCancelled(t *testing.T) {
	gitclonetest.Use(t, gitclonetest.Block, "")
	g := newGCPTest(t, nil)
	g.repos = append(g.repos, gcpRepoAt("other", "git@git.example:acme/other.git", ""))
	g.list()
	events, _ := g.s.gcp.host.hub.subscribe()
	first := g.start("orders", "~/a/orders", "SSH")
	for progress := 0; progress != 10; { // git is at it
		var v cloneView
		if ev := <-events; ev.name == "clone" {
			_ = json.Unmarshal(ev.data, &v)
		}
		progress = v.Progress.Percent
	}
	if v := g.start("orders", "~/b", "SSH"); v.Clone == nil || v.Clone.ID != first.Clone.ID || v.Busy {
		t.Errorf("pressed twice: %+v", v)
	}
	if v := g.start("other", "~/c", ""); v.Clone == nil || v.Clone.ID != first.Clone.ID || !v.Busy {
		t.Errorf("another repository meanwhile: %+v", v)
	}
	// Two windows that both looked before either began: the one that comes
	// second is told whose download it got.
	for name, busy := range map[string]bool{"orders": false, "other": true} {
		v, mine := g.s.gcp.take(&gcpClone{repo: gcpRepoAt(name, "", "")})
		if mine || v.Clone == nil || v.Clone.ID != first.Clone.ID || v.Busy != busy {
			t.Errorf("%s came second: %+v, %v", name, v, mine)
		}
	}
	if got := g.s.busy(); got != "the download" {
		t.Errorf("busy = %q", got)
	}
	if work := g.s.work(); len(work) != 1 || work[0].What != "a download of orders" {
		t.Errorf("work = %+v", work)
	}
	var v cloneView
	postJSON(t, g.c, g.url+"/api/gcp/clone/cancel", map[string]int64{"id": first.Clone.ID}, &v)
	if left, _ := os.ReadDir(g.home); v.State != "failed" || v.Kind != string(gitclone.Cancelled) || len(left) != 0 || g.s.busy() != "" {
		t.Errorf("cancelled = %+v, home has %v", v, left)
	}
	if code, _ := g.status("POST", "/api/gcp/clone/cancel", `{"id":99}`); code != http.StatusConflict {
		t.Errorf("another's cancel: %d", code)
	}
	if postJSON(t, g.c, g.url+"/api/gcp/clone/clear", map[string]int64{"id": first.Clone.ID}, &v); v.State != "" {
		t.Errorf("cleared = %+v", v)
	}

	if v := g.start("orders", "~/a/orders", "SSH"); v.Clone == nil {
		t.Fatalf("again: %+v", v)
	}
	g.s.Close()
	if left, _ := os.ReadDir(g.home); len(left) != 0 {
		t.Errorf("closing left %v", left)
	}
}

// A page that stays open while xf web starts again has the first run's
// download IDs, which must not be the second's.
func TestDownloadIDsDontRepeat(t *testing.T) {
	a, b := newGCPTest(t, nil).s.gcp, newGCPTest(t, nil).s.gcp
	va, _ := a.take(&gcpClone{})
	vb, _ := b.take(&gcpClone{})
	if va.Clone.ID == vb.Clone.ID || va.Clone.ID >= 1<<53 || vb.Clone.ID >= 1<<53 {
		t.Errorf("IDs %d and %d", va.Clone.ID, vb.Clone.ID)
	}
	a.clone, b.clone = nil, nil // never ran
}

// A host is asked what it runs where its web pages are, port and all.
func TestHostKindAsksOnItsPort(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v4/version" {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = io.WriteString(w, `{"message":"401 Unauthorized"}`)
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()
	g := newGCPTest(t, func(cfg *Config) { cfg.Forge = &Forge{HTTP: srv.Client()} })
	u, err := gitclone.ParseURL(srv.URL + "/acme/orders")
	if err != nil {
		t.Fatal(err)
	}
	if kind := g.s.gcp.hostKind(context.Background(), u); kind != forge.GitLab {
		t.Errorf("kind = %q", kind)
	}
}

// A host that refuses says which it is and how to sign in to it, and the
// download can be tried again.
func TestDownloadNeedsSignIn(t *testing.T) {
	gitclonetest.Use(t, "git@gitlab.example: Permission denied (publickey).", "")
	g := newGCPTest(t, nil)
	g.repos = []dataformapi.RepositoryGit{gcpRepoAt("orders", "git@gitlab.example:acme/orders.git", "")}
	g.list()
	g.start("orders", "~/orders", "")
	v := g.ended()
	if v.State != "failed" || v.Kind != string(gitclone.SignIn) || v.Host != "gitlab.example" || v.Other != "HTTPS" || len(v.Steps) == 0 ||
		v.Steps[0].Command != "ssh-keygen -t ed25519" || !strings.Contains(v.Text, "gitlab.example") {
		t.Errorf("refused = %+v", v)
	}
	// A step is run by its place in the list; there is no other command.
	if v.Steps[1].Command != "" {
		t.Errorf("step 1 has a command: %+v", v.Steps[1])
	}
	for _, body := range []string{fmt.Sprintf(`{"id":%d,"step":%d}`, v.ID, len(v.Steps)), fmt.Sprintf(`{"id":%d,"step":-1}`, v.ID),
		fmt.Sprintf(`{"id":%d,"step":0}`, v.ID+1), fmt.Sprintf(`{"id":%d,"step":1,"command":"echo no"}`, v.ID)} {
		if code, _ := g.status("POST", "/api/gcp/signin", body); code != refused() {
			t.Errorf("sign-in %s: %d", body, code)
		}
	}
	gitclonetest.Use(t, gitclonetest.Serve, gitclonetest.Repo(t, "dataform.json"))
	g.start("orders", "~/orders", "")
	if v := g.ended(); v.State != "done" || len(v.Found) != 1 {
		t.Errorf("tried again = %+v", v)
	}
}

// Another device, or a proxy, gets none of it: no list, download or terminal
// on this computer's projects page.
func TestFromGoogleCloudIsLocalOnly(t *testing.T) {
	check := func(t *testing.T, g *gcpTest, headers ...string) {
		t.Helper()
		for _, r := range [][2]string{{"GET", "/api/gcp/projects"}, {"POST", "/api/gcp/repos"}, {"GET", "/api/gcp/clone"}, {"POST", "/api/gcp/clone"},
			{"POST", "/api/gcp/clone/cancel"}, {"POST", "/api/gcp/clone/clear"}, {"POST", "/api/gcp/signin"}, {"POST", "/api/gcp/open"}} {
			if code, _ := g.status(r[0], r[1], "{}", headers...); code != http.StatusForbidden {
				t.Errorf("%s %s: %d", r[0], r[1], code)
			}
		}
		key := append([]string{projectHeader, gcpSetupKey}, headers...)
		for _, r := range [][2]string{{"GET", "/api/setup"}, {"GET", "/api/term/list"}, {"POST", "/api/term/new"}, {"POST", "/api/term/input"}, {"POST", "/api/term/fix"}} {
			if code, _ := g.status(r[0], r[1], "{}", key...); code != http.StatusConflict {
				t.Errorf("%s %s: %d", r[0], r[1], code)
			}
		}
		if code, _ := g.status("GET", "/api/term/stream?project="+url.QueryEscape(gcpSetupKey), "", headers...); code != http.StatusForbidden && code != http.StatusNotFound {
			t.Errorf("the terminal's stream: %d", code)
		}
		_, boot := g.status("GET", "/api/boot", "", headers...)
		if !strings.Contains(boot, `"fromGCP":"local"`) {
			t.Errorf("boot = %s", boot)
		}
	}
	t.Run("allow-host", func(t *testing.T) { check(t, newGCPTest(t, func(cfg *Config) { cfg.Hosts = []string{"box.example"} })) })
	t.Run("proxy", func(t *testing.T) { check(t, newGCPTest(t, nil), "X-Forwarded-For", "100.64.0.1") })
	t.Run("without it", func(t *testing.T) {
		g := newGCPTest(t, func(cfg *Config) { cfg.GCP = nil })
		if code, _ := g.status("POST", "/api/gcp/repos", "{}"); code != http.StatusNotFound {
			t.Errorf("list: %d", code)
		}
	})
}

// The projects page's setup list and terminal are its own, and no project's
// other routes answer to them.
func TestProjectsPageSetup(t *testing.T) {
	g := newGCPTest(t, func(cfg *Config) {
		cfg.GCP.Setup = func(context.Context) Setup { return steps("todo", "echo node") }
	})
	if n := len(g.s.openStates()); n != 0 {
		t.Errorf("%d places to look at before one was asked for", n)
	}
	code, text := g.status("GET", "/api/setup", "", projectHeader, gcpSetupKey)
	if code != http.StatusOK || !strings.Contains(text, `"unfinished":true`) || len(g.s.openStates()) != 1 {
		t.Errorf("setup: %d %s", code, text)
	}
	for _, r := range [][2]string{{"POST", "/api/run"}, {"GET", "/api/source"}, {"POST", "/api/source/save"}, {"GET", "/api/prod"}} {
		if code, _ := g.status(r[0], r[1], "{}", projectHeader, gcpSetupKey); code != http.StatusConflict {
			t.Errorf("%s %s: %d", r[0], r[1], code)
		}
	}
}

func TestListProblem(t *testing.T) {
	api := func(status int, reason, consumer string) error {
		return &dataformapi.APIError{Status: status, Message: "words of Google's", Reason: reason, Consumer: consumer}
	}
	for _, c := range []struct {
		name, quota string
		err         error
		kind        string
		want        []string
	}{
		{"signed out", "", dataformapi.ErrAuth, "auth", []string{"sign-in"}},
		{"offline", "", &url.Error{Op: "Get", URL: "https://dataform.googleapis.com", Err: errors.New("no such host")}, "offline", []string{"reach Google Cloud"}},
		{"slow", "", context.DeadlineExceeded, "offline", []string{"in time"}},
		{"api off", "", api(403, dataformapi.ReasonServiceDisabled, "projects/acme-data-dev"), "api", []string{"turned off in acme-data-dev,"}},
		{"api off somewhere", "acme-billing", api(403, dataformapi.ReasonServiceDisabled, "projects/123"), "api", []string{"acme-data-dev", "acme-billing"}},
		{"denied", "", api(403, dataformapi.ReasonPermissionDenied, ""), "permission", []string{"acme-data-dev", "dataform.repositories.list"}},
		{"denied, no reason", "", api(403, "", ""), "permission", []string{"acme-data-dev", "dataform.repositories.list"}},
		{"quota project", "acme-billing", api(403, dataformapi.ReasonUserProject, ""), "permission", []string{"acme-billing", "serviceusage.services.use"}},
		{"no project", "", api(403, dataformapi.ReasonConsumerInvalid, ""), "project", []string{"no project acme-data-dev"}},
		{"not found", "", api(404, "", ""), "project", []string{"acme-data-dev"}},
		{"down", "", api(503, "", ""), "other", []string{"words of Google's"}},
	} {
		p := listProblem(c.err, "acme-data-dev", c.quota)
		if p.Kind != c.kind || (c.kind == "api") != (p.Link != "") {
			t.Errorf("%s: %+v, want %s", c.name, p, c.kind)
		}
		for _, w := range c.want {
			if !strings.Contains(p.Text, w) {
				t.Errorf("%s: %q has no %q", c.name, p.Text, w)
			}
		}
	}
	g := newGCPTest(t, nil)
	for id, want := range map[string]string{"": "Type a Google Cloud", "Acme Data": "ID", "a/../b": "ID"} {
		var v gcpRepos
		postJSON(t, g.c, g.url+"/api/gcp/repos", map[string]string{"project": id}, &v)
		if v.Problem == nil || v.Problem.Kind != "project" || !strings.Contains(v.Problem.Text, want) {
			t.Errorf("project %q: %+v", id, v.Problem)
		}
	}
}

// A dbt project of the same checkout has its Dataform project found beside it.
func TestKnownCopyBesideAnotherTool(t *testing.T) {
	g := newGCPTest(t, nil)
	top := filepath.Join(t.TempDir(), "mono")
	for _, f := range []string{"dbt/dbt_project.yml", "dataform/workflow_settings.yaml"} {
		path := filepath.Join(top, filepath.FromSlash(f))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("name: x\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	gitRepo(t, top, "init", "-q")
	gitRepo(t, top, "remote", "add", "origin", "git@git.example:acme/orders-mart.git")
	g.added = []session.Project{{Root: filepath.Join(top, "dbt"), Backend: backend.DBT}, {Root: filepath.Join(g.home, "gone"), Backend: backend.Dataform}}
	known := g.list().Repos[0].Known
	if len(known) != 1 || project.RealPath(known[0].Root) != project.RealPath(filepath.Join(top, "dataform")) {
		t.Errorf("known = %+v", known)
	}
}
