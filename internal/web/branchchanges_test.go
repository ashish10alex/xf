package web

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/ashish10alex/xf/internal/changes"
	"github.com/ashish10alex/xf/internal/engine"
	"github.com/ashish10alex/xf/internal/frontend"
)

// branchState is a compile of testGraph whose Changed Actions have been
// worked out.
func branchState(c *changes.Result) engine.State {
	return engine.State{Graph: testGraph(), Compiles: 1, CompiledAt: time.Now(), Changes: c, ImpactSignature: "sig"}
}

// at is the comparison c's changes are of.
func at(c *changes.Result) *changes.Base {
	return &changes.Base{HeadRef: c.HeadRef, BaseRef: c.BaseRef, MergeBase: c.MergeBase}
}

func countedProject(c *changes.Result) *projectState {
	return &projectState{base: "main", st: branchState(c), comparing: at(c), headWatched: true, hub: newHub(), ctx: context.Background()}
}

func featChanges() *changes.Result {
	return &changes.Result{DefaultBranch: "main", BaseRef: "origin/main", MergeBase: "abc", HeadRef: "feat/orders", Head: changes.HeadWorktree,
		Diff: changes.Diff{Changed: []changes.Changed{{ID: "p.mart.orders"}, {ID: "p.mart.customers"}, {ID: "p.mart.orders_assertions_uniqueKey_0"}}}}
}

func TestBranchChangesOnlyWhenCurrent(t *testing.T) {
	p := countedProject(featChanges())
	if got := p.branchChangesLocked(); got == nil || *got != (branchChanges{Head: "feat/orders", Models: 2, Others: 1}) {
		t.Fatalf("changes = %+v", got)
	}
	for name, behind := range map[string]func(p *projectState){
		"no merge-base compiled": func(p *projectState) { p.st.Changes = nil },
		"graph replaced":         func(p *projectState) { p.st.ImpactSignature = "" },
		"compiling":              func(p *projectState) { p.st.Compiling = true },
		"stale":                  func(p *projectState) { p.st.Stale = true },
		"failed compile":         func(p *projectState) { p.st.Err = errors.New("broken") },
		"not watched":            func(p *projectState) { p.st.WatchErr = errors.New("too many files") },
		"another base":           func(p *projectState) { p.base = "develop" },
		"another branch": func(p *projectState) {
			p.comparing = &changes.Base{HeadRef: "feat/two", BaseRef: "origin/main", MergeBase: "abc"}
		},
		"merge-base moved": func(p *projectState) {
			p.comparing = &changes.Base{HeadRef: "feat/orders", BaseRef: "origin/main", MergeBase: "def"}
		},
		"git not read yet": func(p *projectState) { p.comparing = nil },
		"git not watched":  func(p *projectState) { p.headWatched = false },
		"git can't tell":   func(p *projectState) { p.comparing = &changes.Base{} },
	} {
		p := countedProject(featChanges())
		behind(p)
		if got := p.branchChangesLocked(); got != nil {
			t.Errorf("%s: a count that may be stale is shown: %+v", name, got)
		}
	}
}

func TestBranchChangesOnTheDefaultBranch(t *testing.T) {
	c := featChanges()
	c.HeadRef, c.OnDefaultBranch = "main", true
	p := countedProject(c)
	if got := p.branchChangesLocked(); got == nil || got.None != "" || got.Models != 2 {
		t.Errorf("edits on main = %+v", got)
	}
	c.Changed = nil
	if got := p.branchChangesLocked(); got == nil || got.None != c.OnDefaultMessage() || got.None == "" || got.Models != 0 {
		t.Errorf("nothing changed on main = %+v", got)
	}
}

// A checkout that moves without a file changing (a new branch, a fetch) has
// the engine work the changes out again, and the count goes meanwhile.
func TestFollowComparison(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "a.sqlx"), []byte("a"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitRepo(t, dir, "init", "-q", "-b", "main")
	gitRepo(t, dir, "add", ".")
	gitRepo(t, dir, "commit", "-q", "-m", "a")
	gitRepo(t, dir, "checkout", "-q", "-b", "feat/orders")
	base, err := changes.ResolveBase(context.Background(), dir, "main", changes.HeadWorktree)
	if err != nil {
		t.Fatal(err)
	}

	asked := make(chan changes.Request, 8)
	s, _, _ := newTest(t, frontend.Deps{Root: dir, DefaultBranch: "main", Engine: newFakeEngine(testGraph()),
		ChangedActions: func(_ context.Context, req changes.Request) (*changes.Result, error) {
			asked <- req
			return nil, nil
		}})
	p := s.only()
	waitFor(t, func() bool { p.mu.Lock(); defer p.mu.Unlock(); return p.st.Graph != nil })
	time.Sleep(50 * time.Millisecond) // the prime at open
	for len(asked) > 0 {
		<-asked
	}
	c := featChanges()
	c.HeadRef, c.BaseRef, c.MergeBase = base.HeadRef, base.BaseRef, base.MergeBase
	count := func() *branchChanges { p.mu.Lock(); defer p.mu.Unlock(); return p.branchChangesLocked() }
	p.mu.Lock()
	p.st = branchState(c)
	p.headWatched = true // as watchHead sets it
	p.mu.Unlock()

	p.followComparison()
	if count() == nil {
		t.Error("nothing moved, but the count went")
	}
	time.Sleep(50 * time.Millisecond)
	if len(asked) != 0 {
		t.Error("nothing moved, but the engine was asked")
	}

	// A new branch at the same commit: no file changed, so no compile is
	// waited for.
	gitRepo(t, dir, "checkout", "-q", "-b", "feat/two")
	p.followComparison()
	if got := count(); got != nil {
		t.Errorf("the last branch's count is shown: %+v", got)
	}
	select {
	case req := <-asked:
		if req.DefaultBranch != "main" || req.Compile {
			t.Errorf("asked %+v, want no compile of the merge-base", req)
		}
	case <-time.After(2 * time.Second):
		t.Error("the engine wasn't asked")
	}
	two := *c
	two.HeadRef = "feat/two"
	p.setState(branchState(&two))
	if got := count(); got == nil || got.Head != "feat/two" {
		t.Errorf("the new branch's count = %+v", got)
	}

	// A commit that brings other files: the graph is still of the old ones.
	gitRepo(t, dir, "commit", "-q", "--allow-empty", "-m", "b")
	p.followComparison()
	if got := count(); got != nil {
		t.Errorf("a count of the last commit's graph is shown: %+v", got)
	}
}

// git moves HEAD before the file watcher starts a compile, so the last
// commit's graph gets compared as the new branch's. That count never shows.
func TestBranchChangesWaitForACompileSinceTheMove(t *testing.T) {
	moved := time.Now()
	started := func(after time.Duration) engine.State {
		st := branchState(featChanges())
		st.Started = moved.Add(after)
		return st
	}
	p := countedProject(featChanges())
	p.movedAt = moved
	count := func() *branchChanges { return p.branchChangesLocked() }

	p.st = started(-time.Minute)
	if got := count(); got != nil {
		t.Errorf("the old graph's count under the new branch's name: %+v", got)
	}
	p.st = started(time.Second)
	p.st.Compiling = true
	if got := count(); got != nil {
		t.Errorf("shown while the compile runs: %+v", got)
	}
	p.st.Compiling = false
	if count() == nil {
		t.Error("not back after a compile begun since the move")
	}

	// A move that changed no file starts no compile: the graph still holds.
	p.st = started(-time.Minute)
	p.headSettled(moved.Add(-time.Second)) // an earlier move's
	if got := count(); got != nil {
		t.Errorf("shown before this move settled: %+v", got)
	}
	p.headSettled(moved)
	if count() == nil {
		t.Error("not back once no compile came")
	}
}

// followed serves a project in a real checkout on feat/orders, its changes
// counted, with the requests made of its engine.
func followed(t *testing.T) (p *projectState, dir string, asked chan changes.Request) {
	t.Helper()
	dir = t.TempDir()
	gitRepo(t, dir, "init", "-q", "-b", "main")
	gitRepo(t, dir, "commit", "-q", "--allow-empty", "-m", "a")
	gitRepo(t, dir, "checkout", "-q", "-b", "feat/orders")
	b, err := changes.ResolveBase(t.Context(), dir, "main", changes.HeadWorktree)
	if err != nil {
		t.Fatal(err)
	}
	asked = make(chan changes.Request, 8)
	c := featChanges()
	c.HeadRef, c.BaseRef, c.MergeBase = b.HeadRef, b.BaseRef, b.MergeBase
	p = countedProject(c)
	p.comparing = nil
	p.ctx, p.stop = context.WithCancel(t.Context())
	t.Cleanup(p.stop)
	p.deps = frontend.Deps{Root: dir, ChangedActions: func(_ context.Context, req changes.Request) (*changes.Result, error) {
		asked <- req
		return nil, nil
	}}
	if p.readComparison() || p.branchChangesLocked() == nil {
		t.Fatalf("not counted at first: %+v", p.comparing)
	}
	return p, dir, asked
}

// drainState reads the events sent so far and says how many were "state".
func drainState(ch <-chan event) (n int) {
	for {
		select {
		case ev := <-ch:
			if ev.name == "state" {
				n++
			}
		default:
			return n
		}
	}
}

// Closing a project ends what follows its checkout: a read that closing cut
// short isn't taken as a move, and a timer still set does nothing.
func TestClosedProjectStopsFollowing(t *testing.T) {
	p, dir, asked := followed(t)
	gitRepo(t, dir, "commit", "-q", "--allow-empty", "-m", "b")
	p.followComparison()
	moved, settle := p.movedAt, p.settle
	if moved.IsZero() || settle == nil {
		t.Fatal("the move wasn't seen")
	}
	events, _ := p.hub.subscribe()
	defer p.hub.unsubscribe(events)
	comparing, head := p.comparing, p.head

	p.close()
	if settle.Stop() {
		t.Error("closing left the timer set")
	}
	p.headSettled(moved) // had it fired already
	p.followComparison()
	p.primeChanges()
	p.applyBase("develop")
	p.followComparison() // after applyBase's own: they go one at a time
	if p.comparing != comparing || p.head != head || !p.movedAt.Equal(moved) || p.settle != settle {
		t.Errorf("a closed project moved: comparing %+v, head %q, moved at %s", p.comparing, p.head, p.movedAt)
	}
	if n := drainState(events); n != 0 {
		t.Errorf("a closed project sent its state %d times", n)
	}
	if len(asked) != 0 {
		t.Error("a closed project asked its engine")
	}
}

// Moving again stops the timer of the move before.
func TestMovingAgainStopsTheLastTimer(t *testing.T) {
	p, dir, _ := followed(t)
	gitRepo(t, dir, "commit", "-q", "--allow-empty", "-m", "b")
	p.followComparison()
	first := p.settle
	gitRepo(t, dir, "commit", "-q", "--allow-empty", "-m", "c")
	p.followComparison()
	if first.Stop() {
		t.Error("the first move's timer was left set")
	}
	if !p.settle.Stop() {
		t.Error("the second move set no timer")
	}
}

// git failing while the project is open (a timeout too) leaves the
// comparison unknown: no count, and no move of HEAD made up from it.
func TestUnreadableComparisonHidesTheCount(t *testing.T) {
	p, dir, _ := followed(t)
	head := p.head
	p.deps.Root = filepath.Join(dir, "gone")
	p.followComparison()
	if got := p.branchChangesLocked(); got != nil {
		t.Errorf("counted though git can't tell: %+v", got)
	}
	if !p.movedAt.IsZero() || p.head != head {
		t.Errorf("a failed read was taken as a move, to %q", p.head)
	}
	p.deps.Root = dir
	p.followComparison()
	if p.branchChangesLocked() == nil {
		t.Error("not back once git could tell")
	}
}

// closingBranches watches HEAD until its channel is closed.
type closingBranches struct {
	fakeBranches
	ch chan struct{}
}

func (c *closingBranches) Watch(context.Context, time.Duration) (<-chan struct{}, error) {
	return c.ch, nil
}

func TestNoCountOnceHeadIsNotWatched(t *testing.T) {
	p, _, _ := followed(t)
	w := &closingBranches{ch: make(chan struct{})}
	p.deps.Branches = w
	events, _ := p.hub.subscribe()
	defer p.hub.unsubscribe(events)
	done := make(chan struct{})
	go func() { defer close(done); p.watchHead(p.ctx) }()
	close(w.ch)
	<-done
	if got := p.branchChangesLocked(); got != nil {
		t.Errorf("counted with HEAD unwatched: %+v", got)
	}
	if drainState(events) < 2 { // the first read's, and the count gone
		t.Error("the pages weren't told")
	}
}
