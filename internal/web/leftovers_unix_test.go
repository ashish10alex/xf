//go:build darwin || linux

package web

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ashish10alex/xf/internal/frontend"
)

// serveInstance serves an xf web as xf does, on a port of its own, with
// its file in dir. quit is told when it stops.
func serveInstance(t *testing.T, dir string) (s *Server, base string, quit chan struct{}) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	quit = make(chan struct{})
	s, err := New(Config{
		Project:   &Project{Deps: frontend.Deps{Engine: newFakeEngine(testGraph()), Root: t.TempDir()}},
		Instances: dir,
		AutoExit:  func() time.Duration { return time.Minute },
		Quit:      cancel,
	})
	if err != nil {
		t.Fatal(err)
	}
	l, err := Listen(0)
	if err != nil {
		t.Fatal(err)
	}
	go func() {
		_ = s.Serve(ctx, l)
		close(quit)
	}()
	t.Cleanup(func() {
		cancel()
		<-quit
		s.Close()
	})
	return s, "http://" + l.Addr().String(), quit
}

func instanceFiles(t *testing.T, dir string) int {
	t.Helper()
	m, err := filepath.Glob(filepath.Join(dir, "*.json"))
	if err != nil {
		t.Fatal(err)
	}
	return len(m)
}

// An xf web whose window closed while a command ran in its terminal is
// listed by another, which can stop it; one with a window open isn't, nor
// can it be stopped from there.
func TestLeftoversAreListedAndStopped(t *testing.T) {
	t.Setenv("SHELL", "/bin/sh")
	dir := filepath.Join(t.TempDir(), "web")
	old, oldURL, oldQuit := serveInstance(t, dir)
	_, newURL, _ := serveInstance(t, dir)
	waitFor(t, func() bool { return instanceFiles(t, dir) == 2 })
	c := http.DefaultClient

	list := func() []leftoverView {
		t.Helper()
		var v []leftoverView
		getJSON(t, c, newURL+"/api/leftovers", &v)
		return v
	}
	stopOld := func() string {
		t.Helper()
		res, err := c.Post(newURL+"/api/leftovers/stop", "application/json", strings.NewReader(`{"id":"`+old.id+`"}`))
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = res.Body.Close() }()
		return res.Status
	}

	page := streamEvents(t, c, oldURL, "/api/events")
	term := old.only().terminal()
	_, ch, err := term.subscribe()
	if err != nil {
		t.Fatal(err)
	}
	go func() {
		for range ch {
		}
	}()
	_ = term.input([]byte("sleep 300\r"))
	waitFor(t, func() bool { return term.command() == "sleep" })
	if v := list(); len(v) != 0 {
		t.Fatalf("an xf web with a window open is listed: %+v", v)
	}
	if got := stopOld(); got == "200 OK" {
		t.Fatal("an xf web with a window open was stopped")
	}

	page.close()
	waitFor(t, func() bool { return len(list()) == 1 })
	v := list()[0]
	if v.ID != old.id || v.Closed != "just now" || len(v.Work) != 1 {
		t.Fatalf("listed as %+v", v)
	}
	if w := v.Work[0]; w.What != "sleep" || w.Project != old.only().name || w.Output == "" {
		t.Errorf("its work is %+v", w)
	}
	if want := oldURL + "/?project=" + old.startKey + "&term=1"; v.URL != want {
		t.Errorf("it opens at %s, want %s", v.URL, want)
	}

	// Opened again, it leaves the list.
	page = streamEvents(t, c, oldURL, "/api/events")
	waitFor(t, func() bool { return len(list()) == 0 })
	page.close()
	waitFor(t, func() bool { return len(list()) == 1 })

	if got := stopOld(); got != "200 OK" {
		t.Fatalf("stop answered %s", got)
	}
	select {
	case <-oldQuit:
	case <-time.After(5 * time.Second):
		t.Fatal("it didn't stop")
	}
	if v := list(); len(v) != 0 {
		t.Fatalf("a stopped xf web is listed: %+v", v)
	}
	waitFor(t, func() bool { return instanceFiles(t, dir) == 1 })
}

// The file of an xf web that was killed goes once nothing answers on its
// address, or another program does.
func TestLeftoversForgetsTheKilled(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "web")
	s, base, _ := serveInstance(t, dir)
	waitFor(t, func() bool { return instanceFiles(t, dir) == 1 })
	l, err := Listen(0)
	if err != nil {
		t.Fatal(err)
	}
	free := l.Addr().String()
	_ = l.Close()
	for id, addr := range map[string]string{"killed": free, "reused": strings.TrimPrefix(base, "http://")} {
		if err := os.WriteFile(filepath.Join(dir, id+".json"), []byte(`{"id":"`+id+`","addr":"`+addr+`"}`), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	// Only this machine's are asked.
	far := filepath.Join(dir, "far.json")
	if err := os.WriteFile(far, []byte(`{"id":"far","addr":"example.com:80"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if v := s.leftoversNow(); len(v) != 0 {
		t.Fatalf("listed %+v", v)
	}
	if n := instanceFiles(t, dir); n != 2 {
		t.Errorf("%d files left, want its own and the one elsewhere", n)
	}
}
