package web

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/ashish10alex/xf/internal/backend"
	"github.com/ashish10alex/xf/internal/dataformapi"
	"github.com/ashish10alex/xf/internal/forge"
	"github.com/ashish10alex/xf/internal/frontend"
	"github.com/ashish10alex/xf/internal/gcpauth"
	"github.com/ashish10alex/xf/internal/gitclone"
	"github.com/ashish10alex/xf/internal/project"
	"github.com/ashish10alex/xf/internal/toolpath"
	"github.com/ashish10alex/xf/internal/worktree"
)

// From Google Cloud (ADR 0058): the projects page lists a Google Cloud
// project's Dataform repositories, downloads the chosen one with the Git
// sign-in already on the computer, and opens it. The page names a repository
// out of the list the server fetched; no address and no command come from it.
//
// It all happens on this computer, so only its own browser may ask
// (localOnly): not another device (--allow-host), nor through a proxy.

// GCP is what opening a repository from Google Cloud takes.
type GCP struct {
	// Setup looks at what this computer needs before the repositories can be
	// listed and downloaded, with no project open.
	Setup func(ctx context.Context) Setup
	// Projects are the Google Cloud projects to suggest, the likeliest first.
	Projects func(ctx context.Context) []GCPProject
	// QuotaProject is the project the Google sign-in's calls count against,
	// "" for none.
	QuotaProject func() string
	// Repositories lists a project's repositories, with the locations that
	// didn't answer, and Releases one's release configurations.
	Repositories func(ctx context.Context, project string) (repos []dataformapi.RepositoryGit, unreachable []string, err error)
	Releases     func(ctx context.Context, repo dataformapi.Repository) ([]dataformapi.ProdRelease, error)
}

// GCPProject is a Google Cloud project to suggest, and where xf read it.
type GCPProject struct {
	ID   string `json:"id"`
	From string `json:"from"`
}

const (
	// gcpSetupKey is what the projects page names its own terminal and setup
	// list by, where a project's page has the project's key. No project has
	// it: a key is a folder's name or an absolute path.
	gcpSetupKey = "google-cloud/setup"
	// gcpListLimit bounds listing a project's repositories, knownLimit the
	// look for copies already on the computer, and gcpFindLimit the look for
	// the Dataform project in a download.
	gcpListLimit = 45 * time.Second
	knownLimit   = 10 * time.Second
	gcpFindLimit = time.Minute
	// gcpCloseLimit is how long closing waits for a cancelled download to be
	// removed.
	gcpCloseLimit = 15 * time.Second
	// stepGitSignIn is the setup run's name for a host's sign-in.
	stepGitSignIn = "git-signin"
)

// gcpFlow is the server's side of it.
type gcpFlow struct {
	s   *Server
	cfg *GCP
	// host is where the setup list's commands run while no project is open: a
	// terminal in the home folder, and the events the projects pages get.
	host *projectState
	// ctx ends the download when the server closes.
	ctx  context.Context
	stop func()

	mu sync.Mutex
	// listed are the repositories listed so far, by project.
	listed map[string][]dataformapi.RepositoryGit
	// clone is the last download, nil for none, and lastID its number. The
	// numbers of each run of xf web begin at a random one: a page that stays
	// open over a restart must not take a new download for one it has seen.
	clone  *gcpClone
	lastID int64
	// chosen are the repositories the folders opened here are of, by their
	// real path.
	chosen map[string]dataformapi.Repository
}

func newGCPFlow(s *Server, cfg *GCP) *gcpFlow {
	home, _ := os.UserHomeDir()
	g := &gcpFlow{s: s, cfg: cfg, listed: map[string][]dataformapi.RepositoryGit{}, chosen: map[string]dataformapi.Repository{},
		lastID: int64(rand.Uint32()) << 20} // within what JavaScript counts exactly
	g.ctx, g.stop = context.WithCancel(context.Background())
	p := &projectState{hub: newHub(), name: "the projects page", projectsPage: true, termEnv: s.cfg.TermEnv, runEnded: s.exit.runEnded, credsCheck: s.credsChecked}
	p.deps.Root = home
	p.ctx, p.stop = context.WithCancel(g.ctx)
	p.setup.look, p.setup.run = cfg.Setup, &s.setupRun
	g.host = p
	return g
}

// close cancels the download, waits for what it wrote to be removed, and
// closes the terminal.
func (g *gcpFlow) close() {
	g.stop()
	g.mu.Lock()
	c := g.clone
	g.mu.Unlock()
	if c != nil {
		select {
		case <-c.done:
		case <-time.After(gcpCloseLimit):
		}
	}
	g.host.stop()
	g.host.mu.Lock()
	terms := g.host.terms
	g.host.mu.Unlock()
	for _, t := range terms {
		t.close()
	}
	g.host.hub.close()
}

// localOnly says r is from a browser on this computer, as far as xf can tell.
func (s *Server) localOnly(r *http.Request) bool { return !s.remote() && !proxied(r) }

// fromGCP is how the projects page shows From Google Cloud: "here", "local"
// when only this computer's own browser can, "" for not at all.
func (s *Server) fromGCP(r *http.Request) string {
	switch {
	case s.gcp == nil:
		return ""
	case !s.localOnly(r):
		return "local"
	}
	return "here"
}

// gcpHost is the projects page's own terminal and setup list when key names
// them, and r may use them.
func (s *Server) gcpHost(r *http.Request, key string) *projectState {
	if key != gcpSetupKey || s.gcp == nil || !s.localOnly(r) {
		return nil
	}
	return s.gcp.host
}

func (s *Server) gcpRoutes(mux *http.ServeMux) {
	route := func(pattern string, h func(g *gcpFlow, w http.ResponseWriter, r *http.Request)) {
		mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
			switch s.fromGCP(r) {
			case "here":
				h(s.gcp, w, r)
			case "local":
				http.Error(w, "xf downloads a repository only for a browser on the computer it runs on", http.StatusForbidden)
			default:
				http.NotFound(w, r)
			}
		})
	}
	route("GET /api/gcp/projects", (*gcpFlow).projects)
	route("POST /api/gcp/repos", (*gcpFlow).repos)
	route("GET /api/gcp/clone", (*gcpFlow).state)
	route("POST /api/gcp/clone", (*gcpFlow).start)
	route("POST /api/gcp/clone/cancel", (*gcpFlow).cancel)
	route("POST /api/gcp/clone/clear", (*gcpFlow).clear)
	route("POST /api/gcp/signin", (*gcpFlow).signIn)
	route("POST /api/gcp/open", (*gcpFlow).open)
}

// projects is GET /api/gcp/projects: those to suggest.
func (g *gcpFlow) projects(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), setupTimeout)
	defer cancel()
	found := []GCPProject{}
	for _, p := range g.cfg.Projects(ctx) {
		if p.ID != "" && !slices.ContainsFunc(found, func(q GCPProject) bool { return q.ID == p.ID }) {
			found = append(found, p)
		}
	}
	writeJSON(w, struct {
		Projects []GCPProject `json:"projects"`
	}{found})
}

// gcpRepo is a repository as the page lists it.
type gcpRepo struct {
	Name        string `json:"name"`
	DisplayName string `json:"displayName,omitempty"`
	Location    string `json:"location"`
	// Git is the Git repository it is connected to, as github.com/acme/orders.
	Git string `json:"git,omitempty"`
	// Why says why xf can't download it, "" when it can.
	Why string `json:"why,omitempty"`
	// Console is its page in the Google Cloud console.
	Console string `json:"console"`
	// Folder is where it would be saved.
	Folder string `json:"folder,omitempty"`
	// Known are the projects of it already on this computer.
	Known []foundProject `json:"known,omitempty"`
}

// gcpRepos is POST /api/gcp/repos' answer: the repositories, or a problem.
type gcpRepos struct {
	Project string    `json:"project"`
	Repos   []gcpRepo `json:"repos"`
	// Unreachable are the locations that didn't answer.
	Unreachable []string    `json:"unreachable,omitempty"`
	Problem     *gcpProblem `json:"problem,omitempty"`
}

// gcpProblem is why the repositories couldn't be listed.
type gcpProblem struct {
	// Kind is auth, api, permission, project, offline or other.
	Kind string `json:"kind"`
	Text string `json:"text"`
	Link string `json:"link,omitempty"`
	// LinkText names Link.
	LinkText string `json:"linkText,omitempty"`
}

// projectID is a Google Cloud project's ID, or its number.
var projectID = regexp.MustCompile(`^[a-z0-9][a-z0-9.:-]*$`)

// repos is POST /api/gcp/repos: the repositories of a project, which the
// server keeps to know which one the page means later.
func (g *gcpFlow) repos(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Project string `json:"project"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	id := strings.TrimSpace(req.Project)
	v := gcpRepos{Project: id, Repos: []gcpRepo{}}
	if !projectID.MatchString(id) {
		v.Problem = &gcpProblem{Kind: "project", Text: "Type the project's ID, such as acme-data-dev. It has only lower-case letters, digits and dashes; the project's name can be something else."}
		if id == "" {
			v.Problem.Text = "Type a Google Cloud project's ID, such as acme-data-dev."
		}
		writeJSON(w, v)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), gcpListLimit)
	defer cancel()
	found, unreachable, err := g.cfg.Repositories(ctx, id)
	if r.Context().Err() != nil {
		return // the page asked about another
	}
	if err != nil {
		quota := ""
		if g.cfg.QuotaProject != nil {
			quota = g.cfg.QuotaProject()
		}
		v.Problem = listProblem(err, id, quota)
		writeJSON(w, v)
		return
	}
	g.mu.Lock()
	g.listed[id] = found
	g.mu.Unlock()
	v.Unreachable = unreachable
	home, _ := os.UserHomeDir()
	known := g.known(r.Context(), found)
	for i, repo := range found {
		row := gcpRepo{Name: repo.Name, DisplayName: repo.DisplayName, Location: repo.Location, Console: repo.PageURL(), Known: known[i]}
		u, err := gitclone.ParseURL(repo.URL)
		switch {
		case err == nil:
			row.Git = u.Short()
			if home != "" {
				row.Folder = frontend.ShortPath(home, gitclone.Suggest(filepath.Join(home, "repos"), u.Name()))
			}
		case repo.URL != "":
			row.Why = "xf can't download it: " + err.Error() + "."
		case repo.Linked != "":
			row.Why = "Connected to Git through a Google Cloud connection, which doesn't give xf an address to download from."
		default:
			row.Why = "Not connected to Git, so xf can't download it yet."
		}
		v.Repos = append(v.Repos, row)
	}
	writeJSON(w, v)
}

// listProblem is what err, from listing project's repositories, asks the user
// to do. quota is the project their sign-in's calls count against.
func listProblem(err error, project, quota string) *gcpProblem {
	var api *dataformapi.APIError
	var netErr net.Error
	switch {
	case errors.Is(err, dataformapi.ErrAuth):
		return &gcpProblem{Kind: "auth", Text: "xf has no Google sign-in that works: " + gcpauth.AuthHint() + "."}
	case errors.Is(err, context.DeadlineExceeded):
		return &gcpProblem{Kind: "offline", Text: "Google Cloud didn't answer in time. Try again."}
	case errors.As(err, &api):
	case errors.As(err, &netErr):
		return &gcpProblem{Kind: "offline", Text: "xf couldn't reach Google Cloud. Check your connection, then try again."}
	default:
		line, _, _ := strings.Cut(err.Error(), "\n")
		return &gcpProblem{Kind: "other", Text: "Google Cloud's answer couldn't be read: " + line}
	}
	viaQuota := quota != "" && quota != project
	switch api.Reason {
	case dataformapi.ReasonServiceDisabled:
		in := strings.TrimPrefix(api.Consumer, "projects/")
		p := &gcpProblem{Kind: "api", LinkText: "Turn on the Dataform API",
			Link: "https://console.cloud.google.com/apis/library/dataform.googleapis.com?project=" + url.QueryEscape(cmp.Or(in, project))}
		p.Text = "The Dataform API is turned off in " + project + ", so it has no Dataform repositories, or its owner needs to turn it on."
		if viaQuota && in != project {
			p.Text = "The Dataform API is turned off in " + project + ", or in " + quota + ", the project your Google sign-in uses for its calls."
		}
		return p
	case dataformapi.ReasonUserProject:
		if viaQuota {
			return &gcpProblem{Kind: "permission", Text: "Your Google sign-in uses " + quota + " for its calls, and your account isn't allowed to (serviceusage.services.use). Ask an admin of " + quota + " for the Service Usage Consumer role."}
		}
	case dataformapi.ReasonConsumerInvalid:
		return &gcpProblem{Kind: "project", Text: "Google Cloud has no project " + project + ", or it was deleted. Check its ID."}
	}
	switch api.Status {
	case http.StatusForbidden:
		return &gcpProblem{Kind: "permission", Text: "Your Google account can't list the Dataform repositories in " + project + ": it needs the permission " + dataformapi.ListPermission +
			". Ask an admin of " + project + " for the Dataform Viewer role, or check the project's ID."}
	case http.StatusNotFound, http.StatusBadRequest:
		return &gcpProblem{Kind: "project", Text: "Google Cloud found no project " + project + ". Check its ID."}
	}
	line, _, _ := strings.Cut(api.Error(), "\n")
	return &gcpProblem{Kind: "other", Text: "Google Cloud answered: " + line}
}

// known are, for each of repos, the Dataform projects in the checkouts of it
// that xf knows already.
func (g *gcpFlow) known(ctx context.Context, repos []dataformapi.RepositoryGit) [][]foundProject {
	out := make([][]foundProject, len(repos))
	remembered := g.s.projects()
	if len(remembered) == 0 {
		return out
	}
	ctx, cancel := context.WithTimeout(ctx, knownLimit)
	defer cancel()
	tools := map[string]string{}
	var dirs []string
	for _, pr := range remembered {
		if _, seen := tools[pr.Root]; !seen || pr.Backend == backend.Dataform || pr.Backend == "" {
			tools[pr.Root] = cmp.Or(pr.Backend, backend.Dataform)
		}
		if !slices.Contains(dirs, pr.Root) {
			dirs = append(dirs, pr.Root)
		}
	}
	places := gitclone.Places(ctx, dirs)
	if len(places) == 0 {
		return out
	}
	home, _ := os.UserHomeDir()
	for i, repo := range repos {
		u, err := gitclone.ParseURL(repo.URL)
		if err != nil {
			continue
		}
		var roots, trees []string
		for _, dir := range places[u.Place(ctx)] {
			if _, ok := worktree.Of(dir); ok {
				trees = append(trees, dir)
			} else {
				roots = append(roots, dir)
			}
		}
		if len(roots) == 0 {
			roots = trees
		}
		seen := map[string]bool{}
		add := func(root string) {
			if real := project.RealPath(root); !seen[real] {
				seen[real] = true
				out[i] = append(out[i], foundProject{Root: root, Path: frontend.ShortPath(home, root), Name: filepath.Base(root), Backend: backend.Dataform, Known: true})
			}
		}
		for _, root := range roots {
			if _, err := backend.Detect(root, backend.Dataform); tools[root] == backend.Dataform && err == nil {
				add(root)
			}
		}
		if len(out[i]) > 0 {
			continue
		}
		// A dbt project of the same checkout, or its folder: the Dataform
		// project is elsewhere in it.
		for _, root := range roots {
			_ = frontend.SearchProjects(ctx, home, []string{gitclone.Top(ctx, root)}, backend.Dataform, func(f backend.Found) { add(f.Root) })
		}
	}
	return out
}

// gcpClone is one download.
type gcpClone struct {
	id   int64
	repo dataformapi.RepositoryGit
	url  gitclone.URL
	dir  string
	// cancel stops it, and done is closed once it has ended and what it wrote
	// is removed, or kept.
	cancel func()
	done   chan struct{}
	// v is what the pages show; the flow's mu guards it.
	v cloneView
}

// cloneView is a download as the pages show it: GET /api/gcp/clone's answer
// and the "clone" event.
type cloneView struct {
	ID int64 `json:"id"`
	// State is running, done or failed, "" when there is none.
	State string `json:"state"`
	// Project, Location and Name are the repository's, Git its Git
	// repository, Protocol what it goes over and Folder where to.
	Project  string            `json:"project,omitempty"`
	Location string            `json:"location,omitempty"`
	Name     string            `json:"name,omitempty"`
	Git      string            `json:"git,omitempty"`
	Protocol string            `json:"protocol,omitempty"`
	Folder   string            `json:"folder,omitempty"`
	Progress gitclone.Progress `json:"progress"`
	// Found are the Dataform projects in it once it is done, and Root its
	// folder, absolute.
	Found []foundProject `json:"found,omitempty"`
	Root  string         `json:"root,omitempty"`
	// NoBranch is the branch Dataform reads when the Git repository doesn't
	// have it, and its default one was checked out.
	NoBranch string `json:"noBranch,omitempty"`
	// Kind is why it failed (gitclone.Kind, or "folder"), Text says so, and
	// Output is git's own words. Left says some of it couldn't be removed.
	Kind   string `json:"kind,omitempty"`
	Text   string `json:"text,omitempty"`
	Output string `json:"output,omitempty"`
	Left   bool   `json:"left,omitempty"`
	// Steps sign Git in to the host, which Host is.
	Host  string          `json:"host,omitempty"`
	Steps []gitclone.Step `json:"steps,omitempty"`
	// Other is the protocol to offer instead, "" for none.
	Other string `json:"other,omitempty"`
	// Seq orders the views, as an answer can arrive after a later event.
	Seq int `json:"seq"`
}

// viewLocked is the download as it is now; g.mu is held.
func (g *gcpFlow) viewLocked() cloneView {
	if g.clone == nil {
		return cloneView{}
	}
	g.clone.v.Seq++
	return g.clone.v
}

// gcpState is GET /api/gcp/clone's answer: what a page starts from, a
// reloaded one too.
type gcpState struct {
	// Terminal says commands can run in the page's terminal.
	Terminal bool      `json:"terminal"`
	Clone    cloneView `json:"clone"`
}

func (g *gcpFlow) state(w http.ResponseWriter, _ *http.Request) {
	g.mu.Lock()
	v := g.viewLocked()
	g.mu.Unlock()
	writeJSON(w, gcpState{Terminal: termSupported, Clone: v})
}

// update changes c's view, and tells the pages.
func (g *gcpFlow) update(c *gcpClone, f func(v *cloneView)) {
	g.mu.Lock()
	f(&c.v)
	now := g.clone == c
	v := c.v
	if now {
		v = g.viewLocked()
	}
	g.mu.Unlock()
	if now {
		g.host.hub.send("clone", v)
	}
}

// cloneStart is POST /api/gcp/clone's answer: the download, or why it didn't
// start.
type cloneStart struct {
	Clone *cloneView `json:"clone,omitempty"`
	// Busy says Clone is another one, which must end first.
	Busy bool `json:"busy,omitempty"`
	// Error is what is wrong with the folder, and Folder a free one.
	Error  string `json:"error,omitempty"`
	Folder string `json:"folder,omitempty"`
	// Known are the copies that turned out to be here already.
	Known []foundProject `json:"known,omitempty"`
}

// repoRef names a repository the server listed.
type repoRef struct {
	Project  string `json:"project"`
	Location string `json:"location"`
	Name     string `json:"name"`
}

// find is the listed repository ref names.
func (g *gcpFlow) find(ref repoRef) (dataformapi.RepositoryGit, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	for _, r := range g.listed[ref.Project] {
		if r.Location == ref.Location && r.Name == ref.Name {
			return r, true
		}
	}
	return dataformapi.RepositoryGit{}, false
}

// start is POST /api/gcp/clone: download a listed repository. One goes at a
// time, so a second press, here or in another window, gets the first.
func (g *gcpFlow) start(w http.ResponseWriter, r *http.Request) {
	var req struct {
		repoRef
		Folder string `json:"folder"`
		// Protocol is HTTPS or SSH to use that one, "" for the one the
		// repository is connected with.
		Protocol string `json:"protocol"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	repo, ok := g.find(req.repoRef)
	if !ok {
		http.Error(w, "list the project's repositories again: xf doesn't know that one", http.StatusConflict)
		return
	}
	u, err := gitclone.ParseURL(repo.URL)
	if err != nil {
		writeError(w, err)
		return
	}
	if req.Protocol != "" && req.Protocol != u.Protocol() {
		if u, ok = u.Other(); !ok {
			http.Error(w, "that repository has no other address", http.StatusConflict)
			return
		}
	}
	if going := g.going(repo); going != nil {
		writeJSON(w, going)
		return
	}
	if known := g.known(r.Context(), []dataformapi.RepositoryGit{repo})[0]; len(known) > 0 {
		writeJSON(w, cloneStart{Known: known})
		return
	}
	home, _ := os.UserHomeDir()
	dir, err := gitclone.Resolve(home, req.Folder)
	if err != nil {
		writeJSON(w, cloneStart{Error: err.Error()})
		return
	}
	if err := gitclone.CheckFolder(dir); err != nil {
		v := cloneStart{Error: err.Error()}
		var taken *gitclone.TakenError
		if errors.As(err, &taken) {
			v.Folder = frontend.ShortPath(home, gitclone.Suggest(filepath.Dir(dir), filepath.Base(dir)))
			v.Error = takenText(home, dir)
		}
		writeJSON(w, v)
		return
	}

	ctx, cancel := context.WithCancel(g.ctx)
	c := &gcpClone{repo: repo, url: u, dir: dir, cancel: cancel, done: make(chan struct{})}
	c.v = cloneView{State: "running", Project: repo.Project, Location: repo.Location, Name: repo.Name, Git: u.Short(), Protocol: u.Protocol(),
		Host: u.HostName(), Folder: frontend.ShortPath(home, dir), Progress: gitclone.Progress{Phase: "Connecting", Percent: -1}}
	answer, mine := g.take(c)
	if !mine {
		cancel()
		writeJSON(w, answer)
		return
	}
	g.host.hub.send("clone", *answer.Clone)
	go g.download(ctx, c, home)
	writeJSON(w, answer)
}

// take makes c the download that goes now. Another press may have got there
// since start looked: then the answer is that one's.
func (g *gcpFlow) take(c *gcpClone) (cloneStart, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if going := g.goingLocked(c.repo); going != nil {
		return *going, false
	}
	if g.ctx.Err() != nil { // nobody would wait for it, or clean up
		return cloneStart{Error: "xf web is quitting"}, false
	}
	g.lastID++
	c.id, c.v.ID = g.lastID, g.lastID
	g.clone = c
	v := g.viewLocked()
	return cloneStart{Clone: &v}, true
}

func takenText(home, dir string) string {
	return frontend.ShortPath(home, dir) + " is there already, and xf never writes in a folder that is."
}

// running is the download that goes now.
func (g *gcpFlow) running() (cloneView, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.clone == nil || g.clone.v.State != "running" {
		return cloneView{}, false
	}
	return g.viewLocked(), true
}

// going is the answer to a press for repo while a download runs, nil when
// none does: busy unless it is repo's own.
func (g *gcpFlow) going(repo dataformapi.RepositoryGit) *cloneStart {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.goingLocked(repo)
}

func (g *gcpFlow) goingLocked(repo dataformapi.RepositoryGit) *cloneStart {
	if g.clone == nil || g.clone.v.State != "running" {
		return nil
	}
	v := g.viewLocked()
	return &cloneStart{Clone: &v, Busy: g.clone.repo.Repository != repo.Repository}
}

// download runs c to its end.
func (g *gcpFlow) download(ctx context.Context, c *gcpClone, home string) {
	defer c.cancel()
	asked, err := gitclone.Clone(ctx, gitclone.Options{URL: c.url, Dir: c.dir, Branch: c.repo.Branch,
		Progress: func(p gitclone.Progress) { g.update(c, func(v *cloneView) { v.Progress = p }) }})
	if err != nil {
		f := g.failure(err, c, home)
		g.update(c, func(v *cloneView) {
			v.State, v.Kind, v.Text, v.Output, v.Left, v.Steps, v.Other = "failed", f.Kind, f.Text, f.Output, f.Left, f.Steps, f.Other
		})
	} else {
		found := g.projectsIn(c.dir, home)
		if g.s.cfg.Add != nil {
			// Listed even when the page that asked has gone, or is left
			// without choosing one of several.
			for _, f := range found {
				_, _ = g.s.cfg.Add(f.Root, backend.Dataform)
			}
		}
		g.update(c, func(v *cloneView) {
			v.State, v.Found, v.Root = "done", found, c.dir
			if !asked {
				v.NoBranch = c.repo.Branch
			}
		})
	}
	close(c.done)
	g.s.exit.runEnded() // nothing of c's holds auto-exit off now
}

// projectsIn are the Dataform projects in the download at dir, by folder.
func (g *gcpFlow) projectsIn(dir, home string) []foundProject {
	ctx, cancel := context.WithTimeout(g.ctx, gcpFindLimit)
	defer cancel()
	found := []foundProject{}
	_ = frontend.SearchProjects(ctx, home, []string{dir}, backend.Dataform, func(f backend.Found) {
		rel, err := filepath.Rel(dir, f.Root)
		if err != nil {
			rel = f.Root
		}
		found = append(found, foundProject{Root: f.Root, Path: frontend.ShortPath(home, f.Root), Rel: filepath.ToSlash(rel), Name: filepath.Base(f.Root), Backend: backend.Dataform})
	})
	slices.SortFunc(found, func(a, b foundProject) int { return strings.Compare(a.Rel, b.Rel) })
	return found
}

// failure words err, why c failed, with what to do about it.
func (g *gcpFlow) failure(err error, c *gcpClone, home string) cloneView {
	var taken *gitclone.TakenError
	var f *gitclone.Failure
	switch {
	case errors.As(err, &taken):
		return cloneView{Kind: "folder", Text: takenText(home, c.dir)}
	case !errors.As(err, &f):
		return cloneView{Kind: "folder", Text: err.Error()}
	}
	v := cloneView{Kind: string(f.Kind), Text: f.Message, Output: f.Output}
	if v.Left = f.Left != ""; v.Left {
		v.Text += " xf couldn't remove all of what it had written: look in " + frontend.ShortPath(home, f.Left) + "."
	}
	switch f.Kind {
	case gitclone.SignIn, gitclone.NoAccess, gitclone.HostKey, gitclone.HostKeyChanged:
		ctx, cancel := context.WithTimeout(g.ctx, knownLimit)
		defer cancel()
		pc := gitclone.Computer{GOOS: runtime.GOOS, LookPath: toolpath.LookPath}.ReadComputer(ctx, home, c.url)
		v.Steps = pc.Steps(f, c.url, g.hostKind(ctx, c.url))
	case gitclone.Offline, gitclone.Certificate, gitclone.NoSSH:
	default:
		return v
	}
	if o, ok := c.url.Other(); ok {
		v.Other = o.Protocol()
	}
	return v
}

// hostKind is what u's host runs: as the user's hosts say, by its name, or by
// asking it.
func (g *gcpFlow) hostKind(ctx context.Context, u gitclone.URL) forge.Kind {
	f := g.s.cfg.Forge
	if f != nil && f.Hosts != nil {
		if a, ok := f.Hosts.Lookup(u.HostName()); ok {
			return a.Kind
		}
	}
	if kind := gitclone.HostKind(u); kind != "" || f == nil {
		return kind
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	host := u.Host // the web server's port with it
	if u.SSH {
		host = u.HostName() // ssh's port is another
	}
	kind, err := forge.Detect(ctx, host, f.HTTP)
	if err != nil {
		return ""
	}
	return kind
}

// cloneByID is the download the page means, nil when it isn't the last.
func (g *gcpFlow) cloneByID(w http.ResponseWriter, r *http.Request) *gcpClone {
	var req struct {
		ID int64 `json:"id"`
	}
	if !readJSON(w, r, &req) {
		return nil
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.clone == nil || g.clone.id != req.ID {
		http.Error(w, "that download has gone", http.StatusConflict)
		return nil
	}
	return g.clone
}

// cancel is POST /api/gcp/clone/cancel. It answers once what was written is
// removed.
func (g *gcpFlow) cancel(w http.ResponseWriter, r *http.Request) {
	c := g.cloneByID(w, r)
	if c == nil {
		return
	}
	c.cancel()
	select {
	case <-c.done:
	case <-r.Context().Done():
		return
	}
	g.mu.Lock()
	v := g.viewLocked()
	g.mu.Unlock()
	writeJSON(w, v)
}

// clear is POST /api/gcp/clone/clear: forget a download that has ended.
func (g *gcpFlow) clear(w http.ResponseWriter, r *http.Request) {
	c := g.cloneByID(w, r)
	if c == nil {
		return
	}
	g.mu.Lock()
	if g.clone == c && c.v.State != "running" {
		g.clone = nil
	}
	v := g.viewLocked()
	g.mu.Unlock()
	g.host.hub.send("clone", v)
	writeJSON(w, v)
}

// signIn is POST /api/gcp/signin: run one of a failed download's steps in the
// terminal. The page names the step, never the command.
func (g *gcpFlow) signIn(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ID   int64 `json:"id"`
		Step int   `json:"step"`
		Term int   `json:"term"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	if !termSupported {
		http.Error(w, "the terminal tab needs macOS or Linux", http.StatusNotFound)
		return
	}
	command := ""
	g.mu.Lock()
	if c := g.clone; c != nil && c.id == req.ID && req.Step >= 0 && req.Step < len(c.v.Steps) {
		command = c.v.Steps[req.Step].Command
	}
	g.mu.Unlock()
	if command == "" {
		http.Error(w, "that step has nothing to run", http.StatusConflict)
		return
	}
	if !g.host.setup.looked() { // so that the page is told when it ends
		g.host.lookSetup(false)
	}
	term, err := g.host.runStep(stepGitSignIn, command, req.Term)
	answerStep(w, term, err)
}

// open is POST /api/gcp/open: open a Dataform project of a listed repository,
// one downloaded or here already, and remember which repository it is of.
// With Plain it is a download with no Dataform project, as a folder.
func (g *gcpFlow) open(w http.ResponseWriter, r *http.Request) {
	var req struct {
		repoRef
		Root  string `json:"root"`
		Plain bool   `json:"plain"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	if g.s.cfg.Open == nil {
		http.Error(w, "this xf web can't open another project", http.StatusNotFound)
		return
	}
	tool := backend.Dataform
	if req.Plain {
		tool = backend.Folder
	}
	pr, ok := g.s.toOpen(req.Root, tool)
	if !ok {
		http.Error(w, "no such project", http.StatusNotFound)
		return
	}
	if _, err := backend.DetectOrFolder(pr.Root, tool); err != nil {
		writeError(w, err)
		return
	}
	if repo, ok := g.find(req.repoRef); ok && !req.Plain {
		g.mu.Lock()
		g.chosen[project.RealPath(pr.Root)] = repo.Repository
		g.mu.Unlock()
	}
	op, err := g.s.openRoot(pr)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, struct {
		OK  bool   `json:"ok"`
		Key string `json:"key"`
	}{true, op.key})
}

// suggestFrom has the prod form of the project at root suggest the release
// configurations of the repository it was opened from, when it was: its name
// and region needn't be the Git repository's then.
func (g *gcpFlow) suggestFrom(deps *frontend.Deps) {
	g.mu.Lock()
	repo, ok := g.chosen[project.RealPath(deps.Root)]
	g.mu.Unlock()
	if !ok || g.cfg.Releases == nil || deps.SuggestProd == nil {
		return
	}
	deps.SuggestProd = func(ctx context.Context, _ string) ([]dataformapi.ProdRelease, error) {
		return g.cfg.Releases(ctx, repo)
	}
}

// busy is what of it holds auto-exit off, "" for nothing.
func (g *gcpFlow) busy() string {
	if _, ok := g.running(); ok {
		return "the download"
	}
	if g.host.termCommand() != "" {
		return "the terminal command"
	}
	return ""
}

// work is what of it goes on, for another xf web's projects page.
func (g *gcpFlow) work() []instanceWork {
	in := instanceWork{Name: "Projects page", Root: g.host.deps.Root}
	var out []instanceWork
	if v, ok := g.running(); ok {
		w := in
		w.What = fmt.Sprintf("a download of %s", v.Name)
		out = append(out, w)
	}
	g.host.mu.Lock()
	terms := slices.Clone(g.host.terms)
	g.host.mu.Unlock()
	for _, t := range terms {
		if c := t.command(); c != "" {
			w := in
			w.What, w.Output = c, t.lastOutput()
			out = append(out, w)
		}
	}
	return out
}
