package web

import (
	"cmp"
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/ashish10alex/xf/internal/forge"
	"github.com/ashish10alex/xf/internal/project"
	"github.com/ashish10alex/xf/internal/worktree"
)

// The hosts xf reads merge requests from and their tokens (ADR 0020):
// Settings › Git lists them, and the connect dialog (forge-connect.js) adds
// one. The dialog asks what the host runs, then saves a token only once the
// host takes it.

func (s *Server) forgeRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/forge/hosts", s.forgeHosts)
	mux.HandleFunc("GET /api/forge/hosts/found", s.forgeFoundHosts)
	mux.HandleFunc("POST /api/forge/hosts", s.forgeConnectHost)
	mux.HandleFunc("POST /api/forge/hosts/detect", s.forgeDetectHost)
	mux.HandleFunc("POST /api/forge/hosts/test", s.forgeTestHost)
	mux.HandleFunc("POST /api/forge/hosts/delete", s.forgeDeleteHost)
	mux.HandleFunc("POST /api/forge/hosts/ignore", s.forgeIgnoreHost)
}

// hostView is a host as Settings › Git lists it: its token
// masked, and where the token comes from ("file", an environment
// variable's name, or "" for none).
type hostView struct {
	Host      string     `json:"host"`
	Kind      forge.Kind `json:"kind"`
	Token     string     `json:"token"`
	From      string     `json:"from"`
	Builtin   bool       `json:"builtin,omitempty"`
	Entry     bool       `json:"entry,omitempty"`
	TokenPage string     `json:"tokenPage"`
}

type hostsView struct {
	// Path is tokens.json's.
	Path  string     `json:"path"`
	Hosts []hostView `json:"hosts"`
	Error string     `json:"error,omitempty"`
}

// errNoForge is an xf web with no hosts' file.
var errNoForge = errors.New("Git hosting isn't available here")

// hostStore is the hosts' file, nil for none.
func (s *Server) hostStore() *forge.Store {
	if s.cfg.Forge == nil {
		return nil
	}
	return s.cfg.Forge.Hosts
}

func (s *Server) hostsView() hostsView {
	store := s.hostStore()
	if store == nil {
		return hostsView{Hosts: []hostView{}, Error: errNoForge.Error()}
	}
	v := hostsView{Path: store.Path, Hosts: []hostView{}}
	all, err := store.Hosts()
	if err != nil {
		v.Error = err.Error()
	}
	for _, a := range all {
		v.Hosts = append(v.Hosts, hostView{Host: a.Name, Kind: a.Kind, Token: forge.Mask(a.Token), From: a.From,
			Builtin: a.Builtin, Entry: a.Entry, TokenPage: forge.TokenPage(a.Kind, a.Name)})
	}
	return v
}

func (s *Server) forgeHosts(w http.ResponseWriter, r *http.Request) { writeJSON(w, s.hostsView()) }

// foundHost is a host the user's projects push to.
type foundHost struct {
	Host     string `json:"host"`
	Projects int    `json:"projects"`
}

// foundTimeout bounds reading every project's remotes.
const foundTimeout = 10 * time.Second

// forgeFoundHosts answers with the hosts the projects xf knows push to,
// the most used first, without those known to run something else or that
// the user said not to offer. It asks no host.
func (s *Server) forgeFoundHosts(w http.ResponseWriter, r *http.Request) {
	store := s.hostStore()
	if store == nil {
		writeJSON(w, []foundHost{})
		return
	}
	// A worktree has its main checkout's remotes: it counts once.
	roots := map[string]bool{}
	add := func(root string) {
		if i, ok := worktree.Of(root); ok {
			root = i.MainRoot()
		}
		roots[project.RealPath(root)] = true
	}
	for _, pr := range s.projects() {
		add(pr.Root)
	}
	s.mu.Lock()
	open := s.openRootsLocked()
	s.mu.Unlock()
	for _, root := range open {
		add(root)
	}

	ctx, cancel := context.WithTimeout(r.Context(), foundTimeout)
	defer cancel()
	var (
		mu    sync.Mutex
		wg    sync.WaitGroup
		count = map[string]int{}
		slots = make(chan struct{}, 8)
	)
	for root := range roots {
		wg.Go(func() {
			slots <- struct{}{}
			defer func() { <-slots }()
			hosts := forge.RemoteHosts(ctx, store, root)
			mu.Lock()
			defer mu.Unlock()
			for _, h := range hosts {
				count[h]++
			}
		})
	}
	wg.Wait()
	out := []foundHost{}
	for h, n := range count {
		if _, known := store.Lookup(h); known || store.Offer(h) {
			out = append(out, foundHost{Host: h, Projects: n})
		}
	}
	slices.SortFunc(out, func(a, b foundHost) int {
		return cmp.Or(cmp.Compare(b.Projects, a.Projects), cmp.Compare(a.Host, b.Host))
	})
	writeJSON(w, out)
}

// hostReq names a host, to detect, connect, test, take out or ignore: to
// detect, as the user typed it (see forge.HostName).
type hostReq struct {
	Host  string     `json:"host"`
	Kind  forge.Kind `json:"kind"`
	Token string     `json:"token"`
}

// hostAnswer is what asking a host came to.
type hostAnswer struct {
	// State is "ok", or why not: "host" (there is no host in what was
	// typed), "kind" (it doesn't say what it runs), "token" (it refused the
	// token), "http" (it only speaks http), "unreachable" or "error".
	State   string     `json:"state"`
	Message string     `json:"message,omitempty"`
	Host    string     `json:"host,omitempty"`
	Kind    forge.Kind `json:"kind,omitempty"`
	// User is who the token signs in as.
	User      string `json:"user,omitempty"`
	TokenPage string `json:"tokenPage,omitempty"`
	// Hosts are the hosts once one is connected.
	Hosts *hostsView `json:"hosts,omitempty"`
}

// hostError is the answer err comes to.
func hostError(a hostAnswer, err error) hostAnswer {
	a.State, a.Message = "error", err.Error()
	switch {
	case errors.Is(err, forge.ErrToken):
		a.State = "token"
	case errors.Is(err, forge.ErrKind):
		a.State = "kind"
	case errors.Is(err, forge.ErrHTTP):
		a.State = "http"
	case forge.Unreachable(err):
		a.State = "unreachable"
	}
	return a
}

// detectTimeout is short, as a VPN that is off only times out.
const detectTimeout = 8 * time.Second

// forgeDetectHost answers with the host in what the user typed, what it
// runs, and its page for making a token.
func (s *Server) forgeDetectHost(w http.ResponseWriter, r *http.Request) {
	var req hostReq
	if !readJSON(w, r, &req) {
		return
	}
	store := s.hostStore()
	if store == nil {
		writeError(w, errNoForge)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), detectTimeout)
	defer cancel()
	a := hostAnswer{State: "ok", Host: forge.HostName(ctx, req.Host), Kind: req.Kind}
	if a.Host == "" {
		writeJSON(w, hostAnswer{State: "host", Message: "that isn't a host or a repository's URL"})
		return
	}
	if known, ok := store.Lookup(a.Host); ok {
		a.Host = known.Name
		if !a.Kind.Valid() {
			a.Kind = known.Kind
		}
	}
	if !a.Kind.Valid() {
		kind, err := forge.Detect(ctx, a.Host, s.cfg.Forge.HTTP)
		if err != nil {
			writeJSON(w, hostError(a, err))
			return
		}
		a.Kind = kind
	}
	a.TokenPage = forge.TokenPage(a.Kind, a.Host)
	writeJSON(w, a)
}

// forgeConnectHost saves a host and its token, once the host says who the
// token signs in as; a token it refuses isn't saved.
func (s *Server) forgeConnectHost(w http.ResponseWriter, r *http.Request) {
	var req hostReq
	if !readJSON(w, r, &req) {
		return
	}
	store := s.hostStore()
	if store == nil {
		writeError(w, errNoForge)
		return
	}
	a := s.whoami(r.Context(), req)
	if a.State == "ok" {
		if err := store.Set(forge.Host{Name: a.Host, Kind: a.Kind, Token: req.Token}, false); err != nil {
			writeError(w, err)
			return
		}
		s.forgeAll()
		v := s.hostsView()
		a.Hosts = &v
	}
	writeJSON(w, a)
}

// forgeTestHost says who the token xf has for a host signs in as.
func (s *Server) forgeTestHost(w http.ResponseWriter, r *http.Request) {
	var req hostReq
	if !readJSON(w, r, &req) {
		return
	}
	store := s.hostStore()
	if store == nil {
		writeError(w, errNoForge)
		return
	}
	known, _ := store.Lookup(req.Host)
	writeJSON(w, s.whoami(r.Context(), hostReq{Host: req.Host, Kind: known.Kind, Token: known.Token}))
}

// whoami asks req's host who its token signs in as.
func (s *Server) whoami(ctx context.Context, req hostReq) hostAnswer {
	a := hostAnswer{State: "ok", Host: forge.CleanName(req.Host), Kind: req.Kind}
	token := strings.TrimSpace(req.Token)
	switch {
	case a.Host == "":
		a.State, a.Message = "host", "no host"
		return a
	case !a.Kind.Valid():
		return hostError(a, forge.ErrKind)
	case token == "":
		a.State, a.Message = "token", "no token for "+a.Host
		return a
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	user, err := s.cfg.Forge.client(a.Kind, token).Whoami(ctx, forge.RepoAt(a.Kind, a.Host, ""))
	if err != nil {
		return hostError(a, err)
	}
	a.User = user
	return a
}

func (s *Server) forgeDeleteHost(w http.ResponseWriter, r *http.Request) {
	s.changeHosts(w, r, (*forge.Store).Delete)
}

// forgeIgnoreHost stops xf offering to connect a host.
func (s *Server) forgeIgnoreHost(w http.ResponseWriter, r *http.Request) {
	s.changeHosts(w, r, (*forge.Store).Ignore)
}

// changeHosts does change to the host a request names, and answers with
// the hosts after it.
func (s *Server) changeHosts(w http.ResponseWriter, r *http.Request, change func(*forge.Store, string) error) {
	var req hostReq
	if !readJSON(w, r, &req) {
		return
	}
	store := s.hostStore()
	if store == nil {
		writeError(w, errNoForge)
		return
	}
	if err := change(store, req.Host); err != nil {
		writeError(w, err)
		return
	}
	s.forgeAll()
	writeJSON(w, s.hostsView())
}
