package engine

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/ashish10alex/xf/internal/backend/dataform"
	"github.com/ashish10alex/xf/internal/changes"
	"github.com/ashish10alex/xf/internal/project"
)

// fakeChanges answers from a base that is "cached" once a request with
// Compile has been made.
type fakeChanges struct {
	mu       sync.Mutex
	compiled bool
	reqs     []changes.Request
	heads    [][]byte
	retries  int
	err      error
}

func (f *fakeChanges) Changes(_ context.Context, req changes.Request, head []byte) (*changes.Result, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.reqs = append(f.reqs, req)
	f.heads = append(f.heads, head)
	if f.err != nil {
		return nil, f.err
	}
	if req.Compile {
		f.compiled = true
	}
	if !f.compiled {
		return nil, nil
	}
	return &changes.Result{BaseRef: "origin/" + req.DefaultBranch, DefaultBranch: req.DefaultBranch, Head: req.Head,
		Diff: changes.Diff{Changed: []changes.Changed{{ID: project.ActionID("n" + string(rune('0'+len(f.reqs))))}}}}, nil
}

func (f *fakeChanges) Retry() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.retries++
}

func (f *fakeChanges) requests() []changes.Request {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]changes.Request(nil), f.reqs...)
}

func TestChangedActionsFollowCompiles(t *testing.T) {
	g := loadGraph(t, "basic.json")
	fc := &fakeChanges{}
	// Every compile makes a new graph, as a real one does.
	e := New(Config{Compile: func(context.Context) (*project.Graph, error) { return dataform.ParseCompileJSON(g.JSON) }, Changes: fc})
	ch, cancel := e.Subscribe()
	defer cancel()
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	_ = e.Start(ctx)
	next(t, ch, compiled(1))

	// Until a client names the branch, nothing is worked out.
	e.Recompile(ReasonFileChanged)
	next(t, ch, compiled(2))
	if reqs := fc.requests(); len(reqs) != 0 {
		t.Fatalf("worked out changes before anyone asked: %v", reqs)
	}

	// A request without Compile names the branch; the base isn't cached.
	res, err := e.ChangedActions(ctx, changes.Request{DefaultBranch: "main", Head: changes.HeadWorktree})
	if err != nil || res != nil {
		t.Fatalf("uncached: %v, %v", res, err)
	}
	// R compiles it; the result shows in the state.
	res, err = e.ChangedActions(ctx, changes.Request{DefaultBranch: "main", Head: changes.HeadWorktree, Compile: true})
	if err != nil || res == nil {
		t.Fatalf("compile: %v, %v", res, err)
	}
	if s := next(t, ch, func(s State) bool { return s.Changes != nil }); s.Changes != res {
		t.Errorf("state changes = %+v, want the result", s.Changes)
	}
	fc.mu.Lock()
	for _, h := range fc.heads {
		if string(h) != string(g.JSON) {
			t.Error("the head compared wasn't the current graph")
		}
	}
	fc.mu.Unlock()

	// Every later compile refreshes it from the cache, never compiling.
	e.Recompile(ReasonFileChanged)
	s := next(t, ch, func(s State) bool { return s.Compiles == 3 && s.Changes != nil && s.Changes != res })
	reqs := fc.requests()
	if last := reqs[len(reqs)-1]; last.Compile || last.DefaultBranch != "main" || last.Head != changes.HeadWorktree {
		t.Errorf("refresh asked %+v", last)
	}
	if s.Changes.BaseRef != "origin/main" {
		t.Errorf("state changes = %+v", s.Changes)
	}

	// The pushed commit is worked out on request only and never shown live.
	pushed, err := e.ChangedActions(ctx, changes.Request{DefaultBranch: "main", Head: changes.HeadPushed, Compile: true})
	if err != nil || pushed == nil || pushed.Head != changes.HeadPushed {
		t.Fatalf("pushed: %v, %v", pushed, err)
	}
	if live := e.State().Changes; live == pushed || live.Head != changes.HeadWorktree {
		t.Error("the pushed result replaced the live one")
	}
}

func TestChangedActionsRefuseStale(t *testing.T) {
	good := loadGraph(t, "basic.json")
	broken := loadGraph(t, "compile_error.json")
	graphs := []*project.Graph{good, broken}
	var mu sync.Mutex
	fc := &fakeChanges{}
	e := New(Config{Compile: func(context.Context) (*project.Graph, error) {
		mu.Lock()
		defer mu.Unlock()
		g := graphs[0]
		if len(graphs) > 1 {
			graphs = graphs[1:]
		}
		return g, nil
	}, Changes: fc})
	ch, cancel := e.Subscribe()
	defer cancel()
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	_ = e.Start(ctx)
	next(t, ch, compiled(1))
	e.Recompile(ReasonFileChanged)
	if s := next(t, ch, compiled(2)); !s.Stale {
		t.Fatalf("want a stale state: %+v", s)
	}
	if _, err := e.ChangedActions(ctx, changes.Request{DefaultBranch: "main", Head: changes.HeadWorktree, Compile: true}); !errors.Is(err, ErrStale) {
		t.Errorf("err = %v, want ErrStale", err)
	}
	// An API run compiles the pushed commit, so local errors don't matter.
	if _, err := e.ChangedActions(ctx, changes.Request{DefaultBranch: "main", Head: changes.HeadPushed, Compile: true}); err != nil {
		t.Errorf("pushed: err = %v", err)
	}
}

func TestChangedActionsRetryOnlyWhenAsked(t *testing.T) {
	g := loadGraph(t, "basic.json")
	fc := &fakeChanges{}
	e := New(Config{Compile: func(context.Context) (*project.Graph, error) { return g, nil }, Changes: fc})
	e.Recompile(ReasonFileChanged)
	if fc.retries != 0 {
		t.Error("a file change retried failed bases")
	}
	e.Recompile("")
	if fc.retries != 1 {
		t.Error("c didn't retry failed bases")
	}
}

func TestChangedActionsOff(t *testing.T) {
	e := New(Config{})
	if _, err := e.ChangedActions(context.Background(), changes.Request{DefaultBranch: "main"}); !errors.Is(err, ErrNoChanges) {
		t.Errorf("err = %v, want ErrNoChanges", err)
	}
}

// heldChanges answers each request when told to, in any order.
type heldChanges struct{ asked chan heldRequest }

type heldRequest struct {
	branch  string
	compile bool
	answer  func(*changes.Result, error)
}

func (h *heldChanges) Changes(_ context.Context, req changes.Request, _ []byte) (*changes.Result, error) {
	type answer struct {
		res *changes.Result
		err error
	}
	ch := make(chan answer, 1)
	h.asked <- heldRequest{req.DefaultBranch, req.Compile, func(res *changes.Result, err error) { ch <- answer{res, err} }}
	a := <-ch
	return a.res, a.err
}

func (h *heldChanges) Retry() {}

// Changed Actions can be worked out twice at once for one graph, by a
// compile and a client, or for two bases. What was read from git earlier
// never replaces what was read later, which may be that there is none.
func TestChangedActionsShowTheLatestRead(t *testing.T) {
	failed := errors.New("git failed")
	older, newer := &changes.Result{HeadRef: "old"}, &changes.Result{HeadRef: "new"}
	type end struct {
		second bool // the run that started second ends
		res    *changes.Result
		err    error
	}
	for _, c := range []struct {
		name string
		ends [2]end
		want *changes.Result
	}{
		{"in order", [2]end{{false, older, nil}, {true, newer, nil}}, newer},
		{"the older last", [2]end{{true, newer, nil}, {false, older, nil}}, newer},
		{"the older last, and failed", [2]end{{true, newer, nil}, {false, nil, failed}}, newer},
		{"the older last, its base not cached", [2]end{{true, newer, nil}, {false, nil, nil}}, newer},
		{"the newer failed", [2]end{{true, nil, failed}, {false, older, nil}}, nil},
		{"the newer's base not cached", [2]end{{true, nil, nil}, {false, older, nil}}, nil},
	} {
		// The older is a compile's refresh, or a client's request.
		for _, refresh := range []bool{true, false} {
			t.Run(fmt.Sprintf("%s/refresh=%t", c.name, refresh), func(t *testing.T) {
				h := &heldChanges{asked: make(chan heldRequest)}
				g := loadGraph(t, "basic.json")
				e := New(Config{Changes: h})
				e.update(func(s State) State { return s.Finish(g, nil, 0, time.Now()) })
				e.branch = "main"
				start := func(branch string, refresh bool) (heldRequest, chan struct{}) {
					done := make(chan struct{})
					go func() {
						defer close(done)
						if refresh {
							e.refreshChanges(t.Context(), g)
							return
						}
						_, _ = e.ChangedActions(t.Context(), changes.Request{DefaultBranch: branch, Head: changes.HeadWorktree})
					}()
					return <-h.asked, done
				}
				var runs [2]heldRequest
				var done [2]chan struct{}
				runs[0], done[0] = start("main", refresh)
				runs[1], done[1] = start("develop", false)
				if runs[0].branch != "main" || runs[1].branch != "develop" {
					t.Fatalf("asked about %q, then %q", runs[0].branch, runs[1].branch)
				}
				for _, end := range c.ends {
					i := 0
					if end.second {
						i = 1
					}
					runs[i].answer(end.res, end.err)
					<-done[i]
				}
				if got := e.State().Changes; got != c.want {
					t.Errorf("showing %+v, want %+v", got, c.want)
				}
			})
		}
	}
}

// A check that ends while a compile has staged its graph, or has failed and
// left it on show, leaves the changes to the next good compile: a staged
// graph's SQL isn't all compiled.
func TestChangedActionsLeaveAStagedGraph(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		good := func(s State) State { return s.Finish(loadGraph(t, "basic.json"), nil, 0, time.Now()) }
		staged := func(s State) State { return s.Stage(loadGraph(t, "basic.json"), "") }
		for _, c := range []struct {
			name  string
			next  []func(State) State
			looks bool
		}{
			{"compiled", []func(State) State{good}, true},
			{"staged", []func(State) State{staged}, false},
			{"staged, then failed", []func(State) State{staged, func(s State) State { return s.Finish(nil, errors.New("dbt failed"), 0, time.Now()) }}, false},
			{"staged, then with errors", []func(State) State{staged, func(s State) State {
				return s.Finish(loadGraph(t, "compile_error.json"), nil, 0, time.Now())
			}}, false},
			{"staged, then compiled", []func(State) State{staged, good}, true},
		} {
			h := &heldChanges{asked: make(chan heldRequest, 8)}
			e := New(Config{Changes: h})
			e.update(good)
			go func() {
				_, _ = e.ChangedActions(t.Context(), changes.Request{DefaultBranch: "main", Head: changes.HeadWorktree, Compile: true})
			}()
			check := <-h.asked
			for _, next := range c.next {
				e.update(next)
			}
			check.answer(&changes.Result{DefaultBranch: "main"}, nil)
			synctest.Wait()
			if looked := len(h.asked) > 0; looked != c.looks {
				t.Errorf("%s: looked again %t", c.name, looked)
			}
			for len(h.asked) > 0 {
				(<-h.asked).answer(nil, nil)
			}
			synctest.Wait()
		}
	})
}

// However the runs in flight end once the base or the checkout has moved,
// the engine follows the last base asked for without a compile, and shows
// that one's changes on the branch checked out now, or none. A run that
// compiles its base and ends too late has the cache looked in once more.
func TestChangedActionsSettle(t *testing.T) {
	type ask struct {
		base, head string
		compile    bool
	}
	const shown, none, failed = 0, 1, 2
	g := loadGraph(t, "basic.json")
	for name, asks := range map[string][3]ask{
		"base A B A":                {{"main", "feat", false}, {"develop", "feat", false}, {"main", "feat", false}},
		"base A B C":                {{"main", "feat", false}, {"develop", "feat", false}, {"release", "feat", false}},
		"branch A B A":              {{"main", "one", false}, {"main", "two", false}, {"main", "one", false}},
		"branch A B C":              {{"main", "one", false}, {"main", "two", false}, {"main", "three", false}},
		"base A B A, A compiling":   {{"main", "feat", true}, {"develop", "feat", false}, {"main", "feat", false}},
		"base A B C, A compiling":   {{"main", "feat", true}, {"develop", "feat", false}, {"release", "feat", false}},
		"base A B A, B compiling":   {{"develop", "feat", false}, {"develop", "feat", true}, {"main", "feat", false}},
		"branch A B A, B compiling": {{"main", "two", false}, {"main", "two", true}, {"main", "one", false}},
		"a check begun late":        {{"main", "feat", false}, {"develop", "feat", false}, {"main", "feat", true}},
	} {
		now := asks[2]
		if now.compile { // it doesn't move the base
			now = asks[1]
		}
		run := func(t *testing.T, order [3]int, ends [3]int, cached bool) {
			h := &heldChanges{asked: make(chan heldRequest, 8)}
			e := New(Config{Changes: h})
			e.update(func(s State) State { return s.Finish(g, nil, 0, time.Now()) })
			result := func(a ask) *changes.Result { return &changes.Result{DefaultBranch: a.base, HeadRef: a.head} }
			var runs [3]heldRequest
			for i, a := range asks {
				go func() {
					_, _ = e.ChangedActions(t.Context(), changes.Request{DefaultBranch: a.base, Head: changes.HeadWorktree, Compile: a.compile})
				}()
				synctest.Wait()
				runs[i] = <-h.asked
			}
			again, compiles := 0, 0
			for _, i := range order {
				switch ends[i] {
				case shown:
					runs[i].answer(result(asks[i]), nil)
				case none:
					runs[i].answer(nil, nil)
				case failed:
					runs[i].answer(nil, errors.New("git failed"))
				}
				if asks[i].compile && ends[i] != failed {
					compiles++
				}
				synctest.Wait()
				for len(h.asked) > 0 {
					r := <-h.asked
					if again++; r.branch != now.base || r.compile {
						t.Fatalf("looked again for %q, compile=%t", r.branch, r.compile)
					}
					if cached {
						r.answer(result(now), nil)
					} else {
						r.answer(nil, nil)
					}
					synctest.Wait()
				}
			}
			if again > compiles {
				t.Errorf("looked %d more times after %d compiles", again, compiles)
			}
			if e.branch != now.base {
				t.Errorf("the engine's base is %q, want %q", e.branch, now.base)
			}
			got := e.State().Changes
			if got != nil && (got.DefaultBranch != now.base || got.HeadRef != now.head) {
				t.Errorf("showing %s on %s, want %s on %s", got.HeadRef, got.DefaultBranch, now.head, now.base)
			}
			if got == nil && !asks[2].compile && ends[2] == shown && (again == 0 || cached) {
				t.Error("the last one's result doesn't show")
			}
			if got == nil && cached && asks[order[2]].compile && ends[order[2]] == shown {
				t.Error("a base compiled too late doesn't show")
			}
		}
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				for _, order := range [][3]int{{0, 1, 2}, {0, 2, 1}, {1, 0, 2}, {1, 2, 0}, {2, 0, 1}, {2, 1, 0}} {
					for n := range 27 * 2 {
						ends := [3]int{n % 3, n / 3 % 3, n / 9 % 3}
						if run(t, order, ends, n < 27); t.Failed() {
							t.Fatalf("ending in order %v, with %v (0 shown, 1 none, 2 failed), then cached=%t", order, ends, n < 27)
						}
					}
				}
			})
		})
	}
}
