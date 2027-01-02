package web

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/ashish10alex/xf/internal/frontend"
)

// An xf web whose last window closed while a command ran in its terminal
// (or a run went on) waits for that to end before it stops (autoExit), and
// nothing on screen says so: an agent left at its prompt keeps it going
// for weeks. So each xf web keeps a file naming its address while it
// serves (Config.Instances), and the projects page of another asks those
// for what they wait for, to open or stop them (ADR 0052).

// instanceFile is what an xf web keeps on disk of itself: ID tells it
// from whatever else answers on Addr once it is gone.
type instanceFile struct {
	ID   string `json:"id"`
	PID  int    `json:"pid"`
	Addr string `json:"addr"`
}

// instanceView is what an xf web says of itself to another: the work it
// waits for with every window closed, none while a window is open.
type instanceView struct {
	ID string `json:"id"`
	// Closed is when its last window closed.
	Closed time.Time      `json:"closed"`
	Work   []instanceWork `json:"work"`
}

// instanceWork is one thing an xf web waits for.
type instanceWork struct {
	// Key, Name and Root are the project's it goes on in.
	Key  string `json:"key"`
	Name string `json:"name"`
	Root string `json:"root"`
	// What is the terminal's command, "a run" or "dependency queries".
	What string `json:"what"`
	// Term is the command's shell, and Output when that last showed
	// something; 0 and zero for work that isn't a terminal's.
	Term   int       `json:"term,omitempty"`
	Output time.Time `json:"output,omitzero"`
}

// leftoverView is another xf web that goes on with no window, as the
// projects page lists it.
type leftoverView struct {
	ID string `json:"id"`
	// URL opens it on the first of its work.
	URL string `json:"url"`
	// Closed is how long ago its last window closed.
	Closed string         `json:"closed"`
	Work   []leftoverWork `json:"work"`
	closed time.Time
}

type leftoverWork struct {
	Project string `json:"project"`
	Path    string `json:"path"`
	What    string `json:"what"`
	// Output is how long ago a terminal's command last showed something.
	Output string `json:"output,omitempty"`
}

// register keeps the server's file while it serves on l, and answers what
// removes it. One other devices reach (--allow-host) keeps none: it
// answers only with its token, and is meant to stay up.
func (s *Server) register(l net.Listener) (remove func()) {
	remove = func() {}
	if s.cfg.Instances == "" || s.remote() {
		return remove
	}
	data, err := json.Marshal(instanceFile{ID: s.id, PID: os.Getpid(), Addr: l.Addr().String()})
	if err == nil {
		err = os.MkdirAll(s.cfg.Instances, 0o700)
	}
	path := filepath.Join(s.cfg.Instances, s.id+".json")
	if err == nil {
		err = os.WriteFile(path, data, 0o600)
	}
	if err != nil {
		// Only another xf's list misses it.
		if s.cfg.Log != nil {
			s.cfg.Log("other xf windows won't list this one: " + err.Error())
		}
		return remove
	}
	return func() { _ = os.Remove(path) }
}

// newInstanceID is an xf web's name for itself while it runs.
func newInstanceID() (string, error) {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(b[:]), nil
}

// others are the files of the other xf webs, by path.
func (s *Server) others() map[string]instanceFile {
	out := map[string]instanceFile{}
	if s.cfg.Instances == "" {
		return out
	}
	entries, _ := os.ReadDir(s.cfg.Instances)
	for _, e := range entries {
		path := filepath.Join(s.cfg.Instances, e.Name())
		if filepath.Ext(path) != ".json" {
			continue
		}
		data, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		var f instanceFile
		if json.Unmarshal(data, &f) != nil || f.ID == "" || f.ID == s.id || !localHost(f.Addr) {
			continue
		}
		out[path] = f
	}
	return out
}

// instanceClient asks another xf web on this machine, never through a
// proxy.
var instanceClient = &http.Client{
	Timeout:       time.Second,
	Transport:     &http.Transport{DisableKeepAlives: true},
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

// ask is what the xf web f names says of itself. gone says it has
// stopped without removing its file (it was killed): nothing listens on
// its address, or something else does.
func (f instanceFile) ask() (v instanceView, gone bool, err error) {
	res, err := instanceClient.Get("http://" + f.Addr + "/api/instance")
	if err != nil {
		var op *net.OpError
		return v, errors.As(err, &op) && op.Op == "dial" && !op.Timeout(), err
	}
	defer func() { _ = res.Body.Close() }()
	err = json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(&v)
	if err != nil || res.StatusCode != http.StatusOK || v.ID != f.ID {
		return instanceView{}, true, errors.New("another program answers on " + f.Addr)
	}
	return v, false, nil
}

// leftoversNow are the other xf webs that go on with no window, the one
// closed last first. The file of one that is gone is removed.
func (s *Server) leftoversNow() []leftoverView {
	var mu sync.Mutex
	var wg sync.WaitGroup
	out := []leftoverView{}
	home, _ := os.UserHomeDir()
	now := time.Now()
	for path, f := range s.others() {
		wg.Go(func() {
			v, gone, err := f.ask()
			if gone {
				_ = os.Remove(path)
			}
			if err != nil || len(v.Work) == 0 {
				return
			}
			left := leftoverView{ID: f.ID, URL: f.url(v.Work[0]), Closed: frontend.RelTime(now, v.Closed), closed: v.Closed}
			for _, w := range v.Work {
				left.Work = append(left.Work, leftoverWork{Project: w.Name, Path: frontend.ShortPath(home, w.Root), What: w.What, Output: frontend.RelTime(now, w.Output)})
			}
			mu.Lock()
			defer mu.Unlock()
			out = append(out, left)
		})
	}
	wg.Wait()
	sort.Slice(out, func(i, j int) bool { return out[i].closed.After(out[j].closed) })
	return out
}

// url opens f's page on w: its project, with the shell it runs in.
func (f instanceFile) url(w instanceWork) string {
	q := url.Values{"project": {w.Key}}
	if w.Key == "" { // the projects page's own (fromgcp.go)
		q = url.Values{"from": {"google-cloud"}}
	}
	if w.Term != 0 {
		q.Set("term", strconv.Itoa(w.Term))
	}
	return "http://" + f.Addr + "/?" + q.Encode()
}

// leftovers is GET /api/leftovers: the xf webs left running with no
// window, for a page on this machine, the only one that could open them.
func (s *Server) leftovers(w http.ResponseWriter, r *http.Request) {
	if s.remote() || proxied(r) {
		writeJSON(w, []leftoverView{})
		return
	}
	writeJSON(w, s.leftoversNow())
}

// stopLeftover is POST /api/leftovers/stop: stop one of them.
func (s *Server) stopLeftover(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ID string `json:"id"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	for _, f := range s.others() {
		if f.ID != req.ID || s.remote() || proxied(r) {
			continue
		}
		if err := f.stop(); err != nil {
			writeError(w, err)
			return
		}
		break
	}
	writeJSON(w, okView{OK: true}) // stopped now, or already
}

// stop stops the xf web f names, if no window has opened it since.
func (f instanceFile) stop() error {
	body, _ := json.Marshal(map[string]string{"id": f.ID})
	res, err := instanceClient.Post("http://"+f.Addr+"/api/instance/stop", "application/json", bytes.NewReader(body))
	if err != nil {
		return err
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusOK {
		msg, _ := io.ReadAll(io.LimitReader(res.Body, 500))
		return errors.New(strings.TrimSpace(string(msg)))
	}
	return nil
}

// instance is GET /api/instance: what this xf web waits for with every
// window closed.
func (s *Server) instance(w http.ResponseWriter, r *http.Request) {
	v := instanceView{ID: s.id}
	if closed, ok := s.exit.waitingSince(); ok {
		v.Closed, v.Work = closed, s.work()
	}
	writeJSON(w, v)
}

// stopInstance is POST /api/instance/stop: stop this xf web, which goes on
// with no window. A window that has opened it since keeps it.
func (s *Server) stopInstance(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ID string `json:"id"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	if req.ID != s.id || s.cfg.Quit == nil {
		http.Error(w, "that xf web has stopped already", http.StatusConflict)
		return
	}
	if !s.exit.stopWaiting() {
		http.Error(w, "a window has opened it again, or its work has ended", http.StatusConflict)
		return
	}
	writeJSON(w, okView{OK: true})
	if s.cfg.Log != nil {
		s.cfg.Log("stopped from another xf window")
	}
	go func() {
		time.Sleep(200 * time.Millisecond) // let the answer go out
		s.cfg.Quit()
	}()
}

// work is what goes on in the open projects and holds off auto-exit: the
// terminals' commands, a run and the inspector's queries.
func (s *Server) work() []instanceWork {
	s.mu.Lock()
	ops := make([]*openProject, 0, len(s.open))
	for _, op := range s.open {
		ops = append(ops, op)
	}
	sort.Slice(ops, func(i, j int) bool { return ops[i].active.After(ops[j].active) })
	s.mu.Unlock()
	var out []instanceWork
	for _, op := range ops {
		p := op.p
		p.mu.Lock()
		in := instanceWork{Key: op.key, Name: p.name, Root: p.deps.Root}
		terms := append([]*terminal(nil), p.terms...)
		running, inspecting := p.run.running, p.inspectorRunningLocked()
		p.mu.Unlock()
		add := func(what string, term int, output time.Time) {
			w := in
			w.What, w.Term, w.Output = what, term, output
			out = append(out, w)
		}
		for _, t := range terms {
			if c := t.command(); c != "" {
				add(c, t.id, t.lastOutput())
			}
		}
		if running {
			add("a run", 0, time.Time{})
		}
		if inspecting {
			add("dependency queries", 0, time.Time{})
		}
	}
	if s.gcp != nil {
		out = append(out, s.gcp.work()...)
	}
	return out
}
